package modrinth

import (
	"archive/zip"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"deps.dev/util/semver"
	"github.com/pelletier/go-toml/v2"
)

type neoDependency struct {
	ModID, Type, VersionRange, Side string
}

// Check the target constraints from the actual JAR, which can disagree with
// the Modrinth labels. NeoForge discovers bundled mods and service providers
// at runtime, so their absence from the top-level mods directory is valid.
func inspectNeoForgeProfile(id string, target Target, files, owners map[string]string) error {
	var config struct{ DependencyOverrides map[string][]string }
	if data, err := os.ReadFile(filepath.Join(profileDir(id), "config", "fml.toml")); err == nil {
		_ = toml.Unmarshal(data, &config)
	}
	descriptor := "META-INF/neoforge.mods.toml"
	switch target.Game {
	case "1.20.1", "1.20.2", "1.20.3", "1.20.4":
		descriptor = "META-INF/mods.toml"
	}
	for _, name := range sortedKeys(files) {
		deps, err := neoDependencies(files[name], descriptor)
		if err != nil {
			return conflict("%s: %v", name, err).because(owners[name])
		}
		for _, mod := range sortedKeys(deps) {
			for _, dep := range deps[mod] {
				if slices.Contains(config.DependencyOverrides[mod], "-"+dep.ModID) {
					continue
				}
				if err := dep.check(target, mod); err != nil {
					return err.because(owners[name])
				}
			}
		}
	}
	return nil
}

func neoDependencies(path, descriptor string) (map[string][]neoDependency, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = z.Close() }()
	f, err := z.Open(descriptor)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var metadata struct{ Dependencies map[string][]neoDependency }
	if err := toml.NewDecoder(f).Decode(&metadata); err != nil {
		return nil, fmt.Errorf("%s: %w", descriptor, err)
	}
	return metadata.Dependencies, nil
}

func (d neoDependency) check(t Target, mod string) *constraintError {
	if d.Side == "SERVER" || d.Type == "discouraged" {
		return nil
	}
	actual := ""
	switch d.ModID {
	case minecraftID:
		actual = t.Game
	case loaderNeoForge:
		actual = t.LoaderVersion
	case "forge":
		if t.Game == "1.20.1" {
			actual = t.LoaderVersion
		}
	}
	if actual == "" || strings.Contains(d.VersionRange, "${") {
		return nil
	}
	matches := true
	if d.VersionRange != "" {
		r, _ := semver.Maven.ParseConstraint(d.VersionRange)
		if r == nil {
			// Leave unfamiliar expressions and manifest substitutions to FML.
			return nil
		}
		matches = r.Match(actual)
	}
	switch {
	case d.Type == "incompatible" && matches:
		return conflict("%s is incompatible with %s %s (profile: %s)", mod, d.ModID, d.VersionRange, actual)
	case d.Type != "incompatible" && !matches:
		return conflict("%s requires %s %s (profile: %s)", mod, d.ModID, d.VersionRange, actual)
	default:
		return nil
	}
}
