package minecraft

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"deckanator/internal/profile"
)

func TestSteamSessionWaitsForMinecraft(t *testing.T) {
	const child = "DECKANATOR_TEST_GAME_PROCESS"
	if os.Getenv(child) == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(23)
	}
	for _, beforeGrace := range []bool{false, true} {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSteamSessionWaitsForMinecraft$")
		cmd.Env = append(os.Environ(), child+"=1")
		input, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		grace := time.Millisecond
		if beforeGrace {
			grace = time.Hour
			_ = input.Close()
		}
		hidden := false
		hung, detached, err := waitWithWatchdog(cmd, "", grace, func() {
			hidden = true
			_ = input.Close()
		})
		var exit *exec.ExitError
		if hung || detached || hidden == beforeGrace || !errors.As(err, &exit) || exit.ExitCode() != 23 {
			t.Fatalf("early exit %t: hidden=%t hung=%t detached=%t err=%v", beforeGrace, hidden, hung, detached, err)
		}
	}
}

func TestPreparedGameCommands(t *testing.T) {
	const mc = "1.21.1"
	for _, loader := range []string{"vanilla", "fabric", "quilt"} {
		t.Run(loader, func(t *testing.T) {
			dir := t.TempDir()
			base := VersionDetails{
				MainClass: "game.Main", Libraries: []Library{{Name: "example:shared:1"}, {Name: "example:shared:1:natives"}},
				Arguments: &Arguments{JVM: []any{"-cp", "${classpath}"}, Game: []any{"--username", "${auth_player_name}"}},
			}
			if err := saveManifest(dir, mc, base); err != nil {
				t.Fatal(err)
			}
			p := profile.Profile{ID: "one", MCVersion: mc, Loader: loader, PlayerName: "Player One"}
			mainClass := base.MainClass
			const flag = "-XX:-UseBASE64Intrinsics"
			if IsFabricLike(loader) {
				mainClass = loader + ".KnotClient"
				// Fabric/Quilt profile JSON adds JVM arguments to the base manifest.
				inherited := LoaderProfile{MainClass: mainClass, Libraries: []Library{{Name: "example:shared:2"}},
					Arguments: &Arguments{JVM: []any{"-XX:+UnlockDiagnosticVMOptions", flag}, Game: []any{"--loaderArg"}}}
				if err := saveManifest(dir, profile.LoaderID(loader, mc, "1"), inherited); err != nil {
					t.Fatal(err)
				}
				// Exercise recovery of the loader version on an existing profile.
			}
			opts := LaunchOptions{Fullscreen: true, MemoryMaxMB: 4096,
				EnsureJava: func(string, int, ProgressFunc) (string, error) { return filepath.Join(dir, "java"), nil }}
			cmd, err := prepareCommand(dir, p, opts)
			if err != nil {
				t.Fatal(err)
			}
			mainAt := slices.Index(cmd.Args, mainClass)
			if mainAt < 1 || cmd.Dir != filepath.Join(dir, "profiles", p.ID) {
				t.Fatalf("wrong entry point: %v in %s", cmd.Args, cmd.Dir)
			}
			jvm, game := cmd.Args[1:mainAt], cmd.Args[mainAt+1:]
			if !slices.Contains(jvm, "-Xmx4096M") || !slices.Contains(game, "Player One") || !slices.Contains(game, "--fullscreen") {
				t.Fatalf("lost base or launcher arguments: %q", cmd.Args)
			}
			if slices.Contains(jvm, flag) != IsFabricLike(loader) || slices.Contains(game, "--loaderArg") != IsFabricLike(loader) {
				t.Fatalf("wrong loader arguments: %q", cmd.Args)
			}
			paths := strings.Split(jvm[1], string(os.PathListSeparator))
			wantVersion := "1"
			if IsFabricLike(loader) {
				wantVersion = "2"
			}
			want := []string{
				filepath.Join(dir, "libraries", "example", "shared", wantVersion, "shared-"+wantVersion+".jar"),
				filepath.Join(dir, "libraries/example/shared/1/shared-1-natives.jar"),
				filepath.Join(dir, "versions", mc, mc+".jar"),
			}
			if !slices.Equal(paths, want) {
				t.Fatalf("classpath %v, want %v", paths, want)
			}
		})
	}
}

func TestLoaderArgumentsWithLegacyMinecraftManifest(t *testing.T) {
	base := VersionDetails{MainClass: "game.Main", MinecraftArguments: "--username ${auth_player_name}"}
	loader := LoaderProfile{MainClass: "loader.Main", Arguments: &Arguments{
		JVM: []any{"-Dloader=true"}, Game: []any{"--loader"},
	}}
	args := assembleArgs("fabric", LaunchOptions{}, &base, &loader, map[string]string{
		"classpath": "game.jar", "auth_player_name": "Deck Player",
	})
	mainAt := slices.Index(args, "loader.Main")
	if mainAt < 1 || !slices.Contains(args[:mainAt], "game.jar") || !slices.Contains(args[:mainAt], "-Dloader=true") {
		t.Fatalf("lost legacy JVM args: %q", args)
	}
	if !slices.Equal(args[mainAt+1:], []string{"--username", "Deck Player", "--loader"}) {
		t.Fatalf("lost legacy game args: %q", args)
	}
}
