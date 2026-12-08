package minecraft

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"deckanator/internal/download"
	"deckanator/internal/maven"
	"deckanator/internal/profile"
	"deckanator/internal/request"
)

const (
	// NeoForge identifies the NeoForged client loader in profiles and catalogs.
	NeoForge      = "neoforge"
	neoForgeMeta  = "https://meta.prismlauncher.org/v1/net.neoforged/"
	neoForgeMaven = "https://maven.neoforged.net/releases"
)

// Prism indexes the exact Minecraft requirement, including builds whose
// version numbers follow the old Forge scheme or the newer year-based scheme.
type neoForgeBuild struct {
	Version    string
	Requires   []struct{ UID, Equals string }
	MavenFiles []Library
}

func (b neoForgeBuild) game() string {
	for _, requirement := range b.Requires {
		if requirement.UID == "net.minecraft" {
			return requirement.Equals
		}
	}
	return ""
}

func neoForgeIndex() ([]neoForgeBuild, error) {
	var index struct{ Versions []neoForgeBuild }
	err := request.CachedJSON(neoForgeMeta+"index.json", &index, versionListTTL)
	return index.Versions, err
}

func neoForgeInstaller(ctx context.Context, game, version string) (download.Artifact, error) {
	if !versionIDIsLocal(version) {
		return download.Artifact{}, fmt.Errorf("invalid NeoForge version %q", version)
	}
	var build neoForgeBuild
	if err := request.CachedJSONContext(ctx, neoForgeMeta+url.PathEscape(version)+".json", &build, versionListTTL); err != nil {
		return download.Artifact{}, err
	}
	return build.installer(game, version)
}

func (b neoForgeBuild) installer(game, version string) (download.Artifact, error) {
	if b.Version != version || b.game() != game || game == "" {
		return download.Artifact{}, fmt.Errorf("NeoForge %s does not target Minecraft %s", version, game)
	}
	coord := "net.neoforged:neoforge:" + version + ":installer"
	if game == "1.20.1" {
		coord = "net.neoforged:forge:1.20.1-" + version + ":installer"
	}
	for _, lib := range b.MavenFiles {
		if lib.Name != coord || lib.Downloads == nil || lib.Downloads.Artifact == nil {
			continue
		}
		artifact := lib.Downloads.Artifact.Artifact
		hash, err := hex.DecodeString(artifact.SHA1)
		if err == nil && len(hash) == sha1.Size && artifact.Size > 0 && artifact.URL == maven.DownloadURL(neoForgeMaven, coord) {
			return artifact, nil
		}
	}
	return download.Artifact{}, fmt.Errorf("no verified NeoForge installer for %s", version)
}

// The official installer owns processor ordering, patches, embedded Maven
// files and mappings. Give it its own launcher_profiles.json and publish
// its files only after all client processors have succeeded.
func installNeoForge(ctx context.Context, dir, game, version, java string, installer download.Artifact, progress ProgressFunc) (*LoaderProfile, error) {
	work, err := os.MkdirTemp(dir, ".neoforge-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	progress("Downloading NeoForge installer", 94, 100)
	jar := filepath.Join(work, "installer.jar")
	if err := installer.Fetch(ctx, jar); err != nil {
		return nil, err
	}
	spec, err := readNeoForgeSpec(jar, game)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(work, "launcher_profiles.json"), []byte(`{"profiles":{}}`), 0o600); err != nil {
		return nil, err
	}
	client := filepath.Join("versions", game, game+".jar")
	if err := stageClient(filepath.Join(dir, client), filepath.Join(work, client)); err != nil {
		return nil, err
	}
	progress("Installing NeoForge client and applying patches", 95, 100)
	cmd := exec.CommandContext(ctx, java, "-Djava.awt.headless=true", "-jar", jar, "--installClient", work)
	cmd.Dir = work
	if out, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(out) > 4000 {
			out = out[len(out)-4000:]
		}
		return nil, fmt.Errorf("NeoForge installer: %w\n%s", err, strings.TrimSpace(string(out)))
	}
	child, err := loadLoaderProfileFile(filepath.Join(work, "versions", spec.Version, spec.Version+".json"))
	if err != nil {
		return nil, err
	}
	if child.ID != spec.Version || child.InheritsFrom != game || child.MainClass == "" {
		return nil, fmt.Errorf("NeoForge installer produced the wrong launch profile for Minecraft %s", game)
	}
	libs := filepath.Join(work, "libraries")
	patched := filepath.Join(libs, spec.patchedPath())
	if st, err := os.Stat(patched); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return nil, fmt.Errorf("NeoForge installer did not produce the patched Minecraft client")
	}
	progress("Verifying NeoForge libraries", 99, 100)
	dest := filepath.Join(dir, "versions", profile.LoaderID(NeoForge, game, version), "libraries")
	child.InstallerFiles, err = publishNeoForgeLibraries(ctx, libs, dest, child.Libraries)
	return child, err
}

type neoForgeSpec struct {
	Minecraft, Version string
	Data               struct{ Patched struct{ Client string } }
}

func (s neoForgeSpec) patchedPath() string {
	coord := strings.TrimSuffix(strings.TrimPrefix(s.Data.Patched.Client, "["), "]")
	return maven.LocalPath(coord)
}

func readNeoForgeSpec(jar, game string) (neoForgeSpec, error) {
	var spec neoForgeSpec
	z, err := zip.OpenReader(jar)
	if err != nil {
		return spec, err
	}
	defer func() { _ = z.Close() }()
	f, err := z.Open("install_profile.json")
	if err != nil {
		return spec, err
	}
	defer func() { _ = f.Close() }()
	if err := json.NewDecoder(f).Decode(&spec); err != nil {
		return spec, err
	}
	if spec.Minecraft != game || !versionIDIsLocal(spec.Version) || !filepath.IsLocal(spec.patchedPath()) {
		return spec, fmt.Errorf("invalid NeoForge client install profile for Minecraft %s", game)
	}
	return spec, nil
}

func versionIDIsLocal(id string) bool {
	return filepath.IsLocal(id) && id != "." && !strings.ContainsAny(id, `/\`)
}

func stageClient(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	// Removable game volumes may not support hard links.
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func publishNeoForgeLibraries(ctx context.Context, src, dest string, libraries []Library) ([]LibraryFile, error) {
	known := make(map[string]download.Artifact)
	for _, file := range libraryFiles(FilterLibraries(libraries), src) {
		if !file.source.Valid(file.path, time.Time{}) {
			return nil, fmt.Errorf("NeoForge library is missing or damaged: %s", filepath.Base(file.path))
		}
		known[file.path] = file.source
	}
	var extra []LibraryFile
	err := filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil || entry.IsDir() {
			return err
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected NeoForge library entry %s", entry.Name())
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		artifact, ok := known[path]
		if !ok {
			artifact, err = download.LocalArtifact(path)
			if err != nil {
				return err
			}
			extra = append(extra, LibraryFile{Path: filepath.ToSlash(rel), Artifact: artifact})
		}
		target := filepath.Join(dest, rel)
		if artifact.Valid(target, time.Time{}) {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.Rename(path, target)
	})
	return extra, err
}
