package minecraft

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"deckanator/internal/config"
	"deckanator/internal/download"
	"deckanator/internal/maven"
	"deckanator/internal/profile"
)

const ruleAllow = "allow"

// IsInstalled also checks installations created by earlier launcher versions.
func IsInstalled(loader, mcVersion, loaderVersion string, findJava func(string, int) string) bool {
	return installedAt(config.GameDir(), loader, mcVersion, loaderVersion, findJava)
}

func installedAt(dir, loader, mcVersion, loaderVersion string, findJava func(string, int) string) bool {
	started := time.Now()
	versionDir := filepath.Join(dir, "versions", mcVersion)
	vanillaPath := filepath.Join(versionDir, mcVersion+".json")
	details, err := loadVersionDetailsFile(vanillaPath)
	if err != nil {
		return false
	}
	client, ok := details.Downloads["client"]
	if !ok {
		return false
	}
	indexPath := assetIndexPath(dir, details.AssetIndex.ID)
	manifests := []string{vanillaPath, indexPath}
	targetDir := versionDir
	libDir := filepath.Join(dir, "libraries")
	vanilla := FilterLibraries(details.Libraries)
	files := libraryFiles(vanilla, libDir)
	child, err := readInstalledLoader(dir, loader, mcVersion, loaderVersion)
	if err != nil {
		return false
	}
	if child.profile != nil {
		targetDir = filepath.Dir(child.manifestPath)
		manifests = append(manifests, child.manifestPath)
		files = append(files, libraryFiles(FilterLibraries(child.profile.Libraries), child.libDir)...)
		for _, file := range child.profile.InstallerFiles {
			files = append(files, gameFile{filepath.Join(child.libDir, file.Path), file.Artifact})
		}
	}
	marker := filepath.Join(targetDir, ".deckanator-verified")
	verified := lastVerification(marker, manifests)
	if !client.Valid(filepath.Join(versionDir, mcVersion+".jar"), verified) || !details.AssetIndex.Valid(indexPath, verified) || !filesValid(files, verified) {
		return false
	}
	for _, native := range nativeFiles(vanilla, libDir) {
		if !native.source.Valid(native.path, verified) || !download.NativesPresent(native.path, filepath.Join(versionDir, "natives")) {
			return false
		}
	}
	objects, err := assetFiles(dir, details.AssetIndex.ID)
	if err != nil || !filesValid(objects, verified) {
		return false
	}
	component, major := details.javaRequirement("")
	if findJava(component, major) == "" {
		return false
	}
	if verified.IsZero() {
		// Record the start so files modified during the pass get checked again.
		_ = os.WriteFile(marker, []byte(started.UTC().Format(time.RFC3339Nano)), 0o600)
	}
	return true
}

// A changed manifest or index invalidates previous hashes for this installation.
func lastVerification(marker string, manifests []string) time.Time {
	data, err := os.ReadFile(marker)
	if err != nil {
		return time.Time{}
	}
	verified, err := time.Parse(time.RFC3339Nano, string(data))
	if err != nil || verified.After(time.Now()) {
		return time.Time{}
	}
	for _, path := range manifests {
		info, err := os.Stat(path)
		if err != nil || !info.ModTime().Before(verified) {
			return time.Time{}
		}
	}
	return verified
}

// Install verifies game files and installs the Java runtime needed to launch them.
func Install(
	ctx context.Context, loader, mcVersion, loaderVersion, javaComponent string,
	ensureJava func(string, int, ProgressFunc) (string, error), progress ProgressFunc,
) error {
	if loader != "" && loader != "vanilla" && !HasLoaderVersion(loader) {
		return fmt.Errorf("unsupported loader %q", loader)
	}
	var installer download.Artifact
	if loader == NeoForge {
		var err error
		installer, err = neoForgeInstaller(ctx, mcVersion, loaderVersion)
		if err != nil {
			return fmt.Errorf("NeoForge: %w", err)
		}
	}
	dir := config.GameDir()
	progress("Fetching versions", 2, 100)
	manifest, err := fetchManifest(ctx)
	if err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	var versionURL string
	for _, v := range manifest.Versions {
		if v.ID == mcVersion {
			versionURL = v.URL
			break
		}
	}
	if versionURL == "" {
		return fmt.Errorf("version %s not found", mcVersion)
	}
	progress("Fetching metadata", 5, 100)
	details, err := fetchVersionDetails(ctx, versionURL)
	if err != nil {
		return fmt.Errorf("version details: %w", err)
	}

	versionDir := filepath.Join(dir, "versions", mcVersion)
	progress("Downloading client", 8, 100)
	if err := details.Downloads["client"].Fetch(ctx, filepath.Join(versionDir, mcVersion+".jar")); err != nil {
		return fmt.Errorf("client jar: %w", err)
	}
	libs := FilterLibraries(details.Libraries)
	libDir := filepath.Join(dir, "libraries")
	if err := downloadFiles(ctx, libraryFiles(libs, libDir), 8, "Downloading libraries", 10, 30, progress); err != nil {
		return err
	}

	progress("Extracting natives", 32, 100)
	nativesDir := filepath.Join(versionDir, "natives")
	if err := os.MkdirAll(nativesDir, 0o755); err != nil {
		return err
	}
	for _, f := range nativeFiles(libs, libDir) {
		if err := f.source.Fetch(ctx, f.path); err != nil {
			return fmt.Errorf("native library: %w", err)
		}
		if err := download.ExtractNatives(f.path, nativesDir); err != nil {
			return fmt.Errorf("natives: %w", err)
		}
	}

	progress("Fetching asset index", 35, 100)
	if err := details.AssetIndex.Fetch(ctx, assetIndexPath(dir, details.AssetIndex.ID)); err != nil {
		return fmt.Errorf("asset index: %w", err)
	}
	objects, err := assetFiles(dir, details.AssetIndex.ID)
	if err != nil {
		return fmt.Errorf("asset index: %w", err)
	}
	if err := downloadFiles(ctx, objects, 16, "Downloading assets", 37, 90, progress); err != nil {
		return err
	}

	var loaderProfile *LoaderProfile
	if IsFabricLike(loader) {
		progress("Fetching loader profile", 90, 100)
		loaderProfile, err = fetchLoaderProfile(ctx, loader, mcVersion, loaderVersion)
		if err != nil {
			return fmt.Errorf("%s: %w", loader, err)
		}
		if err := downloadFiles(ctx, libraryFiles(FilterLibraries(loaderProfile.Libraries), libDir), 8, "Downloading loader libraries", 90, 93, progress); err != nil {
			return err
		}
	}
	progress("Checking Java", 93, 100)
	component, major := details.javaRequirement(javaComponent)
	java, err := ensureJava(component, major, func(stage string, cur, total int) {
		if total > 0 {
			end := 99
			if loader == NeoForge {
				end = 94
			}
			progress(stage, 93+cur*(end-93)/total, 100)
		}
	})
	if err != nil {
		return fmt.Errorf("java: %w", err)
	}
	if loader == NeoForge {
		loaderProfile, err = installNeoForge(ctx, dir, mcVersion, loaderVersion, java, installer, progress)
		if err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Publish the launch metadata only after the files and runtime are ready.
	if err := saveManifest(dir, mcVersion, details); err != nil {
		return err
	}
	if loaderProfile != nil {
		if err := saveManifest(dir, profile.LoaderID(loader, mcVersion, loaderVersion), loaderProfile); err != nil {
			return err
		}
	}
	progress("Done", 100, 100)
	return nil
}

func saveManifest(dir, id string, value any) error {
	versionDir := filepath.Join(dir, "versions", id)
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(versionDir, ".manifest-*")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	encoder := json.NewEncoder(f)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(versionDir, id+".json"))
}

func (v *VersionDetails) javaRequirement(fallback string) (string, int) {
	if fallback == "" {
		fallback = "java-runtime-gamma"
	}
	if v.JavaVersion == nil {
		return fallback, 0
	}
	if v.JavaVersion.Component != "" {
		fallback = v.JavaVersion.Component
	}
	return fallback, v.JavaVersion.MajorVersion
}

type gameFile struct {
	path   string
	source download.Artifact
}

func libraryFiles(libs []Library, libDir string) []gameFile {
	out := make([]gameFile, 0, len(libs))
	for _, lib := range libs {
		if file, ok := libraryFile(lib, libDir); ok {
			out = append(out, file)
		}
	}
	return out
}

func libraryFile(lib Library, libDir string) (gameFile, bool) {
	if lib.Downloads != nil {
		f := lib.Downloads.Artifact
		if f == nil {
			return gameFile{}, false
		}
		return gameFile{filepath.Join(libDir, f.Path), f.Artifact}, true
	}
	rel := maven.LocalPath(lib.Name)
	if rel == "" {
		return gameFile{}, false
	}
	source := lib.Artifact
	if source.URL == "" {
		source.URL = "https://libraries.minecraft.net/"
	}
	source.URL = maven.DownloadURL(source.URL, lib.Name)
	return gameFile{filepath.Join(libDir, rel), source}, true
}

func nativeFiles(libs []Library, libDir string) []gameFile {
	var out []gameFile
	key := "natives-" + config.OSName()
	for _, lib := range libs {
		if lib.Downloads == nil {
			continue
		}
		if f := lib.Downloads.Classifiers[key]; f != nil {
			out = append(out, gameFile{filepath.Join(libDir, f.Path), f.Artifact})
		}
	}
	return out
}

func assetIndexPath(dir, id string) string {
	return filepath.Join(dir, "assets", "indexes", id+".json")
}

func assetFiles(dir, id string) ([]gameFile, error) {
	data, err := os.ReadFile(assetIndexPath(dir, id))
	if err != nil {
		return nil, err
	}
	var index AssetIndex
	if err := json.Unmarshal(data, &index); err != nil {
		return nil, err
	}
	if index.Objects == nil {
		return nil, fmt.Errorf("asset index %q has no objects", id)
	}
	seen := make(map[string]bool, len(index.Objects))
	files := make([]gameFile, 0, len(index.Objects))
	for _, obj := range index.Objects {
		hash := obj.Hash
		if seen[hash] {
			continue
		}
		if b, err := hex.DecodeString(hash); err != nil || len(b) != sha1.Size {
			return nil, fmt.Errorf("invalid asset hash %q", hash)
		}
		seen[hash] = true
		path := hash[:2] + "/" + hash
		files = append(files, gameFile{filepath.Join(dir, "assets", "objects", path), download.Artifact{URL: "https://resources.download.minecraft.net/" + path, SHA1: hash, Size: obj.Size}})
	}
	return files, nil
}

func filesValid(files []gameFile, verified time.Time) bool {
	for _, f := range files {
		if !f.source.Valid(f.path, verified) {
			return false
		}
	}
	return true
}

func downloadFiles(ctx context.Context, files []gameFile, workers int, stage string, from, to int, progress ProgressFunc) error {
	group, work := errgroup.WithContext(ctx)
	group.SetLimit(workers)
	var mu sync.Mutex
	count, previous := 0, -1
	for _, f := range files {
		if work.Err() != nil {
			break
		}
		group.Go(func() error {
			if err := f.source.Fetch(work, f.path); err != nil {
				return fmt.Errorf("%s: %w", stage, err)
			}
			mu.Lock()
			defer mu.Unlock()
			count++
			percent := from + count*(to-from)/len(files)
			if percent != previous {
				progress(stage, percent, 100)
				previous = percent
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	return ctx.Err()
}

// FilterLibraries returns the subset of libs whose rules allow them on
// the current OS.
func FilterLibraries(libs []Library) []Library {
	out := make([]Library, 0, len(libs))
	for _, lib := range libs {
		if shouldInclude(lib) {
			out = append(out, lib)
		}
	}
	return out
}

func shouldInclude(lib Library) bool {
	if len(lib.Rules) == 0 {
		return true
	}
	allowed := false
	for _, rule := range lib.Rules {
		switch {
		case rule.OS == nil:
			allowed = rule.Action == ruleAllow
		case rule.OS.Name == config.OSName():
			allowed = rule.Action == ruleAllow
		}
	}
	return allowed
}

type loaderInstallation struct {
	profile              *LoaderProfile
	manifestPath, libDir string
}

func readInstalledLoader(dir, loader, game, version string) (loaderInstallation, error) {
	child := loaderInstallation{libDir: filepath.Join(dir, "libraries")}
	if loader == "" || loader == "vanilla" {
		return child, nil
	}
	if !HasLoaderVersion(loader) {
		return child, fmt.Errorf("unsupported loader %q", loader)
	}
	if version == "" {
		version = installedLoaderVersion(dir, loader, game)
	}
	if version == "" {
		return child, fmt.Errorf("%s loader not installed for %s", loader, game)
	}
	if !versionIDIsLocal(version) || !versionIDIsLocal(game) {
		return child, fmt.Errorf("invalid %s profile version", loader)
	}
	id := profile.LoaderID(loader, game, version)
	root := filepath.Join(dir, "versions", id)
	child.manifestPath = filepath.Join(root, id+".json")
	p, err := loadLoaderProfileFile(child.manifestPath)
	if err != nil {
		return child, fmt.Errorf("%s manifest: %w", loader, err)
	}
	if p.MainClass == "" || (p.InheritsFrom != "" && p.InheritsFrom != game) {
		return child, fmt.Errorf("invalid %s launch profile for Minecraft %s", loader, game)
	}
	if loader == NeoForge {
		if p.InheritsFrom == "" || len(p.InstallerFiles) == 0 {
			return child, fmt.Errorf("incomplete NeoForge installation for Minecraft %s", game)
		}
		child.libDir = filepath.Join(root, "libraries")
	}
	child.profile = p
	return child, nil
}

// InstalledLoaderVersion detects the loader version installed for
// (loader, mcVersion) by scanning the versions directory, or "" if
// none. Used to recover profiles whose saved loader version was lost.
func InstalledLoaderVersion(loader, mcVersion string) string {
	return installedLoaderVersion(config.GameDir(), loader, mcVersion)
}

func installedLoaderVersion(dir, loader, mcVersion string) string {
	entries, err := os.ReadDir(filepath.Join(dir, "versions"))
	if err != nil {
		return ""
	}
	prefix := loader + "-loader-"
	suffix := "-" + mcVersion
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() && strings.HasPrefix(name, prefix) && strings.HasSuffix(name, suffix) {
			if _, err := os.Stat(filepath.Join(dir, "versions", name, name+".json")); err != nil {
				continue
			}
			return strings.TrimSuffix(strings.TrimPrefix(name, prefix), suffix)
		}
	}
	return ""
}
