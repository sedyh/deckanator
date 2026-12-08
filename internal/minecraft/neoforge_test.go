package minecraft

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"deckanator/internal/download"
	"deckanator/internal/maven"
	"deckanator/internal/profile"
)

func TestNeoForgeInstallerIdentity(t *testing.T) {
	for _, row := range []struct{ game, version, coord string }{
		{"26.3", "26.3.0.119", "net.neoforged:neoforge:26.3.0.119:installer"},
		{"1.20.1", "47.1.5", "net.neoforged:forge:1.20.1-47.1.5:installer"},
	} {
		file := &LibraryFile{Artifact: download.Artifact{URL: maven.DownloadURL(neoForgeMaven, row.coord), SHA1: strings.Repeat("a", 40), Size: 100}}
		build := neoForgeBuild{Version: row.version, Requires: []struct{ UID, Equals string }{{"net.minecraft", row.game}},
			MavenFiles: []Library{{Name: row.coord, Downloads: &LibraryDownloads{Artifact: file}}}}
		if got, err := build.installer(row.game, row.version); err != nil || got != file.Artifact {
			t.Fatalf("%s: %v %v", row.game, got, err)
		}
		if _, err := build.installer("26.4", row.version); err == nil {
			t.Fatal("accepted installer for a different game")
		}
		file.URL = "https://example.com/installer.jar"
		if _, err := build.installer(row.game, row.version); err == nil {
			t.Fatal("accepted an unofficial installer")
		}
	}
}

func TestNeoForgePatchedClientLifecycle(t *testing.T) {
	const game, version = "1.21.1", "21.1.268"
	dir := t.TempDir()
	base := VersionDetails{
		ID: game, MainClass: "game.Main", AssetIndex: AssetIndexRef{ID: "17"},
		Downloads: map[string]download.Artifact{"client": {Size: 3}},
		Libraries: []Library{{Name: "base:shared:1"}, {Name: "base:vanilla:1"}},
		Arguments: &Arguments{JVM: []any{"-cp", "${classpath}"}},
	}
	if err := saveManifest(dir, game, base); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, assetIndexPath(dir, "17"), `{"objects":{}}`)
	writeFixture(t, filepath.Join(dir, "versions", game, game+".jar"), "jar")
	for _, lib := range libraryFiles(base.Libraries, filepath.Join(dir, "libraries")) {
		writeFixture(t, lib.path, "jar")
	}
	java := func(string, int) string { return "java" }
	if installedAt(dir, NeoForge, game, version, java) {
		t.Fatal("vanilla was mistaken for a NeoForge installation")
	}

	id := profile.LoaderID(NeoForge, game, version)
	dest := filepath.Join(dir, "versions", id, "libraries")
	source := t.TempDir()
	child := LoaderProfile{ID: "neoforge-" + version, InheritsFrom: game, MainClass: "loader.Client",
		Libraries: []Library{{Name: "base:shared:2"}}, Arguments: &Arguments{
			JVM:  []any{"-DlibraryDirectory=${library_directory}", "-p", "${library_directory}/a.jar${classpath_separator}${library_directory}/b.jar"},
			Game: []any{"--fml.mcVersion", game},
		}}
	writeFixture(t, filepath.Join(source, maven.LocalPath("base:shared:2")), "two")
	const patched = "net/neoforged/patched/client.jar"
	writeFixture(t, filepath.Join(source, patched), "patch")
	var err error
	child.InstallerFiles, err = publishNeoForgeLibraries(t.Context(), source, dest, child.Libraries)
	if err != nil || len(child.InstallerFiles) != 1 || child.InstallerFiles[0].Path != patched {
		t.Fatalf("installer outputs: %v, %v", child.InstallerFiles, err)
	}
	if v := installedLoaderVersion(dir, NeoForge, game); v != "" {
		t.Fatalf("recovered an unfinished loader: %s", v)
	}
	if err := saveManifest(dir, id, child); err != nil {
		t.Fatal(err)
	}
	if !installedAt(dir, NeoForge, game, "", java) {
		t.Fatal("complete recovered NeoForge installation was not ready")
	}
	cmd, err := prepareCommand(dir, profile.Profile{ID: "one", Loader: NeoForge, MCVersion: game}, LaunchOptions{
		EnsureJava: func(string, int, ProgressFunc) (string, error) { return "java", nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"loader.Client", "--fml.mcVersion", "-DlibraryDirectory=" + dest, dest + "/a.jar" + string(os.PathListSeparator) + dest + "/b.jar"} {
		if !slices.Contains(cmd.Args, arg) {
			t.Errorf("missing argument %q: %v", arg, cmd.Args)
		}
	}
	cp := strings.Split(cmd.Args[2], string(os.PathListSeparator))
	if !slices.Contains(cp, filepath.Join(dest, maven.LocalPath("base:shared:2"))) || !slices.Contains(cp, filepath.Join(dir, "libraries", maven.LocalPath("base:vanilla:1"))) {
		t.Errorf("wrong classpath: %q", cp)
	}
	path := filepath.Join(dest, patched)
	writeFixture(t, path, "wrong")
	changed := time.Now().Add(time.Second)
	if err := os.Chtimes(path, changed, changed); err != nil {
		t.Fatal(err)
	}
	if installedAt(dir, NeoForge, game, version, java) {
		t.Fatal("a damaged patched client counted as installed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := publishNeoForgeLibraries(ctx, t.TempDir(), dest, nil); err == nil {
		t.Fatal("published a canceled installation")
	}
}
