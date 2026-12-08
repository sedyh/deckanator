// Package internal exposes launcher operations to the Wails frontend.
package internal

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"deckanator/internal/actionset"
	"deckanator/internal/config"
	"deckanator/internal/icons"
	"deckanator/internal/java"
	"deckanator/internal/mclogs"
	"deckanator/internal/minecraft"
	"deckanator/internal/modrinth"
	"deckanator/internal/profile"
	"deckanator/internal/settings"
)

// App is the type bound to the Wails frontend. Methods exported on *App
// are callable from JavaScript.
type App struct {
	app     *application.App
	version string

	installMu sync.Mutex
	launchMu  sync.Mutex
	procMu    sync.Mutex
	gameProc  *os.Process
}

func (a *App) setGameProc(p *os.Process) {
	a.procMu.Lock()
	a.gameProc = p
	a.procMu.Unlock()
}

// StopGame force-kills the running game process, if any. Used when the
// game hangs and stops responding.
func (a *App) StopGame() {
	a.procMu.Lock()
	p := a.gameProc
	a.procMu.Unlock()
	if p != nil {
		_ = p.Kill()
	}
}

// SetOnScreenKeyboard asks Steam to show or hide its on-screen keyboard
// (the gamescope keyboard in Deck gaming mode). The webview offers no
// text-input path to it, so the search field summons it explicitly,
// passing the field's screen rect exactly like SDL does so Steam can
// anchor the floating keyboard to it. The canonical channel is Steam's
// command pipe (what SDL and chiaki-ng use); xdg-open is the fallback
// for sandboxed builds without access to it. A no-op off Linux or when
// Steam isn't around.
func (a *App) SetOnScreenKeyboard(open bool, x, y, w, h int) {
	if runtime.GOOS != "linux" {
		return
	}
	url := "steam://close/keyboard"
	if open {
		url = fmt.Sprintf("steam://open/keyboard?XPosition=%d&YPosition=%d&Width=%d&Height=%d&Mode=0", x, y, w, h)
	}
	if home, err := os.UserHomeDir(); err == nil {
		pipe := filepath.Join(home, ".steam", "steam.pipe")
		if f, err := os.OpenFile(pipe, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_, werr := f.WriteString(url + "\n")
			_ = f.Close()
			if werr == nil {
				return
			}
		}
	}
	_ = exec.Command("xdg-open", url).Start()
}

// IsDeckDesktop reports whether the launcher runs on a Steam Deck's
// desktop session (not gamescope). That is the one environment where
// Steam's global desktop layout pops the keyboard on X, fixable only by
// the user switching the action set; the UI shows a hint for it.
func (a *App) IsDeckDesktop() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	session := strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP") + os.Getenv("XDG_SESSION_DESKTOP"))
	if strings.Contains(session, "gamescope") || os.Getenv("GAMESCOPE_WAYLAND_DISPLAY") != "" {
		return false
	}
	for _, p := range []string{
		"/sys/devices/virtual/dmi/id/product_name",
		"/sys/class/dmi/id/product_name",
	} {
		if b, err := os.ReadFile(p); err == nil {
			name := strings.TrimSpace(string(b))
			if name == "Jupiter" || name == "Galileo" {
				return true
			}
		}
	}
	for _, p := range []string{
		"/sys/devices/virtual/dmi/id/board_vendor",
		"/sys/class/dmi/id/board_vendor",
	} {
		if b, err := os.ReadFile(p); err == nil {
			if strings.Contains(strings.TrimSpace(string(b)), "Valve") {
				return true
			}
		}
	}
	return false
}

// LogDebug prints a frontend diagnostic line to stderr: WebKitGTK does
// not forward console.log to the terminal, so beacons route through
// here to be visible in `flatpak run` output.
func (a *App) LogDebug(msg string) {
	fmt.Fprintln(os.Stderr, "[ui]", msg)
}

// QuitLauncher exits the app (used after an update so the next launch
// runs the new version). Deferred to a goroutine: quitting from inside
// a binding deadlocks the macOS main thread.
func (a *App) QuitLauncher() {
	go func() {
		time.Sleep(300 * time.Millisecond)
		a.app.Quit()
	}()
}

// New returns an App ready to be handed to Wails. version is the build
// identifier injected via -ldflags (tag on CI releases, short commit
// hash on local builds, "dev" otherwise).
func New(app *application.App, version string) *App { return &App{app: app, version: version} }

// ServiceStartup starts the passive action-set watcher on a Deck desktop session.
func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if a.IsDeckDesktop() {
		actionset.Watch(ctx, func(gamepadSet bool) {
			fmt.Fprintln(os.Stderr, "[actionset] gamepad =", gamepadSet)
			a.app.Event.Emit("actionset", gamepadSet)
		})
	}
	return nil
}

// GetVersion returns the build identifier shown in the UI.
func (a *App) GetVersion() string { return a.version }

// GetSettings returns the persisted launcher settings.
func (a *App) GetSettings() settings.Settings { return settings.Load() }

// SaveSettings persists launcher settings.
func (a *App) SaveSettings(s settings.Settings) error { return settings.Save(s) }

// GetProfiles returns all stored profiles.
func (a *App) GetProfiles() []profile.Profile {
	p, _ := profile.Load()
	return p
}

// CreateProfile creates a new profile with defaults and returns it.
func (a *App) CreateProfile() profile.Profile { return profile.Create() }

// SaveProfile persists an existing or new profile.
func (a *App) SaveProfile(p profile.Profile) error { return profile.Save(p) }

// DeleteProfile removes the profile with the given ID and cleans up
// any now-unused game data.
func (a *App) DeleteProfile(id string) error { return profile.Delete(id) }

// CleanGameData wipes the entire game directory.
func (a *App) CleanGameData() error { return profile.CleanGameData() }

// GetIcons returns the curated icon set shown in the profile editor.
func (a *App) GetIcons() []icons.Icon { return icons.All }

// GetVanillaVersions returns all public release versions from Mojang.
func (a *App) GetVanillaVersions() ([]minecraft.VersionEntry, error) {
	return minecraft.FetchVanillaVersions()
}

// GetLoaderVersions returns loader versions available for the selected game and loader.
func (a *App) GetLoaderVersions(loader, mcVersion string) ([]minecraft.LoaderVersion, error) {
	return minecraft.FetchLoaderVersions(loader, mcVersion)
}

// GetLoaderGameVersions returns stable game versions supported by the selected loader.
func (a *App) GetLoaderGameVersions(loader string) ([]string, error) {
	return minecraft.FetchLoaderGameVersions(loader)
}

func javaForLoader(loader string) java.Runtime {
	return java.Runtime{ExactMajor: loader == minecraft.NeoForge}
}

// IsInstalled reports whether the given install is already on disk.
func (a *App) IsInstalled(loader, mcVersion, loaderVersion string) bool {
	return minecraft.IsInstalled(loader, mcVersion, loaderVersion, javaForLoader(loader).Find)
}

// Install downloads Minecraft and the selected loader and emits
// progress events to the frontend.
func (a *App) Install(ctx context.Context, loader, mcVersion, loaderVersion, javaComponent string) error {
	if !a.installMu.TryLock() {
		return fmt.Errorf("a game installation is already in progress")
	}
	defer a.installMu.Unlock()
	return minecraft.Install(
		ctx,
		loader, mcVersion, loaderVersion, javaComponent,
		func(component string, major int, p minecraft.ProgressFunc) (string, error) {
			return javaForLoader(loader).Ensure(ctx, component, major, java.ProgressFunc(p))
		},
		a.emitProgress,
	)
}

// OpenProfileDir opens the profile directory in the system file manager.
func (a *App) OpenProfileDir(profileID string) error {
	dir := filepath.Join(config.GameDir(), "profiles", profileID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", dir)
	case "windows":
		cmd = exec.Command("explorer", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	return cmd.Start()
}

// SearchMods proxies to the Modrinth search API.
func (a *App) SearchMods(query, mcVersion, loader, sortBy string, offset int, showMods, showDatapacks, showResourcepacks bool) (modrinth.SearchResponse, error) {
	return modrinth.Search(query, mcVersion, loader, sortBy, offset, showMods, showDatapacks, showResourcepacks)
}

// GetModVersions returns only installable builds and explains an empty result.
func (a *App) GetModVersions(ctx context.Context, projectID, mcVersion, projectType, loader string) (modrinth.Choices, error) {
	return modrinth.VersionChoices(ctx, projectID, mcVersion, projectType, loader)
}

// InstallMod resolves all files from Modrinth for the active profile target.
func (a *App) InstallMod(ctx context.Context, profileID, projectID, versionID, projectType, loader, mcVersion, loaderVersion string) error {
	target, err := modTarget(profileID, loader, mcVersion, loaderVersion)
	if err != nil {
		return err
	}
	return modrinth.Install(ctx, profileID, projectID, versionID, projectType, target)
}

// RepairMods repairs the installed set, including files installed by old releases.
func (a *App) RepairMods(ctx context.Context, profileID, loader, mcVersion, loaderVersion string) (int, error) {
	target, err := modTarget(profileID, loader, mcVersion, loaderVersion)
	if err != nil {
		return 0, err
	}
	return modrinth.Repair(ctx, profileID, target)
}

func profileModTarget(p profile.Profile) modrinth.Target {
	lv := p.LoaderVersion
	if lv == "" && minecraft.HasLoaderVersion(p.Loader) {
		lv = minecraft.InstalledLoaderVersion(p.Loader, p.MCVersion)
	}
	return modrinth.Target{Game: p.MCVersion, Loader: p.Loader, LoaderVersion: lv}
}

func modTarget(id, loader, game, loaderVersion string) (modrinth.Target, error) {
	profiles, err := profile.Load()
	if err != nil {
		return modrinth.Target{}, err
	}
	for _, p := range profiles {
		if p.ID != id {
			continue
		}
		t := profileModTarget(p)
		if t.Loader != loader || t.Game != game || (loaderVersion != "" && loaderVersion != t.LoaderVersion) {
			return modrinth.Target{}, fmt.Errorf("profile target changed to %s %s; reopen Mods", t.Loader, t.Game)
		}
		return t, nil
	}
	return modrinth.Target{}, fmt.Errorf("profile %s no longer exists", id)
}

// GetDatapackManagerStatus reports whether the datapack manager mod is
// installed in the profile or available for its (loader, mcVersion).
func (a *App) GetDatapackManagerStatus(profileID, loader, mcVersion string) modrinth.ManagerStatus {
	return modrinth.DatapackManagerStatus(profileID, loader, mcVersion)
}

// GetLauncherLog returns the full launcher log, for copying complete
// crash output to the clipboard.
func (a *App) GetLauncherLog() string {
	data, err := os.ReadFile(filepath.Join(config.GameDir(), "launcher.log"))
	if err != nil {
		return ""
	}
	return string(data)
}

// InstalledLoaderVersion detects the loader version installed for
// (loader, mcVersion) from the versions directory, or "" if none.
// Recovers profiles whose saved loader version was lost.
func (a *App) InstalledLoaderVersion(loader, mcVersion string) string {
	return minecraft.InstalledLoaderVersion(loader, mcVersion)
}

// AnalyzeCrash runs the most relevant logs through mclo.gs' stateless
// analysis endpoint and returns detected problems with solutions.
// Sources, by recency: the profile's newest crash report, the game's
// latest.log, and the launcher log; the two freshest are analyzed and
// merged, since crash reports and game logs carry the structured
// formats the analyzer knows best.
func (a *App) AnalyzeCrash(profileID string) (mclogs.Analysis, error) {
	sources := crashLogSources(profileID)
	if len(sources) == 0 {
		return mclogs.Analysis{}, fmt.Errorf("no logs found")
	}
	return mclogs.AnalyzeFiles(sources)
}

// crashLogSources returns up to the two freshest crash-relevant logs.
func crashLogSources(profileID string) []string {
	type source struct {
		path string
		mod  int64
	}
	var sources []source
	add := func(path string) {
		if fi, err := os.Stat(path); err == nil {
			sources = append(sources, source{path, fi.ModTime().UnixNano()})
		}
	}
	if profileID != "" {
		add(newestFile(filepath.Join(config.GameDir(), "profiles", profileID, "crash-reports")))
		add(filepath.Join(config.GameDir(), "profiles", profileID, "logs", "latest.log"))
	}
	add(filepath.Join(config.GameDir(), "launcher.log"))
	sort.Slice(sources, func(i, j int) bool { return sources[i].mod > sources[j].mod })
	if len(sources) > 2 {
		sources = sources[:2]
	}
	paths := make([]string, len(sources))
	for i, s := range sources {
		paths[i] = s.path
	}
	return paths
}

// newestFile returns the most recently modified regular file in dir.
func newestFile(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	newest, newestMod := "", int64(0)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if m := info.ModTime().UnixNano(); m > newestMod {
			newest, newestMod = filepath.Join(dir, e.Name()), m
		}
	}
	return newest
}

// CountWorlds returns the number of created worlds in the profile.
func (a *App) CountWorlds(profileID string) int {
	entries, err := os.ReadDir(filepath.Join(config.GameDir(), "profiles", profileID, "saves"))
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			n++
		}
	}
	return n
}

// DeleteMod removes a mod's file and metadata from a profile.
func (a *App) DeleteMod(profileID, projectID string) error {
	return modrinth.Delete(profileID, projectID)
}

// ListMods returns the installed mods for profileID.
func (a *App) ListMods(profileID string) ([]modrinth.Installed, error) {
	return modrinth.List(profileID)
}

// FetchModInfo returns fresh description/icon for a mod.
func (a *App) FetchModInfo(profileID, projectID string) (modrinth.Info, error) {
	return modrinth.FetchInfo(profileID, projectID)
}

// Launch starts Minecraft for the given profile and quits the launcher.
func (a *App) Launch(profileID string) error {
	if !a.launchMu.TryLock() {
		return fmt.Errorf("a game is already starting or running")
	}
	defer a.launchMu.Unlock()
	profiles, err := profile.Load()
	if err != nil {
		return err
	}
	for _, p := range profiles {
		if p.ID != profileID {
			continue
		}
		if err := modrinth.CheckProfile(profileID, profileModTarget(p)); err != nil {
			return fmt.Errorf("mod compatibility: %w. Open Mods → Installed → Repair dependencies", err)
		}
		// Worlds created since the last sync need the profile's datapacks
		// copied in before the game starts.
		modrinth.SyncDatapacks(profileID)
		cfg := settings.Load()
		opts := minecraft.LaunchOptions{
			EnsureJava: func(component string, major int, pf minecraft.ProgressFunc) (string, error) {
				return javaForLoader(p.Loader).Ensure(a.app.Context(), component, major, java.ProgressFunc(pf))
			},
			OnStarted:   a.setGameProc,
			MemoryMinMB: cfg.MemoryMinMB,
			MemoryMaxMB: cfg.MemoryMaxMB,
			Fullscreen:  cfg.Fullscreen,
		}
		var hidden application.Window
		if cfg.CloseAfterLaunch {
			opts.StartupGrace = 15 * time.Second
			// Steam tracks the shortcut process, and Flatpak tracks its main
			// process. Keep both alive until Java exits so the game's input
			// layout stays active even after the launcher window disappears.
			if runtime.GOOS == "linux" && (os.Getenv("FLATPAK_ID") != "" || os.Getenv("SteamGameId") != "" || os.Getenv("SteamAppId") != "") {
				if w, ok := a.app.Window.GetByName("launcher"); ok {
					opts.OnBackground = func() { hidden = w.Hide() }
				}
			}
		}
		defer a.setGameProc(nil)
		if err := minecraft.Launch(p, opts); err != nil {
			if hidden != nil {
				hidden.Show().Focus()
			}
			return err
		}
		// Quit from a goroutine after the binding has returned: quitting
		// while a binding is in flight deadlocks the macOS main thread.
		if cfg.CloseAfterLaunch {
			go func() {
				time.Sleep(500 * time.Millisecond)
				a.app.Quit()
			}()
		}
		return nil
	}
	return fmt.Errorf("profile not found: %s", profileID)
}

// InstallProgress is the progress of the active Minecraft installation.
type InstallProgress struct {
	Stage   string `json:"stage"`
	Current int    `json:"current"`
	Total   int    `json:"total"`
}

func (a *App) emitProgress(stage string, current, total int) {
	a.app.Event.Emit("install:progress", InstallProgress{Stage: stage, Current: current, Total: total})
}
