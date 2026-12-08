package modrinth

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestNeoForgeResolvesUsingLoaderAndJarRequirements(t *testing.T) {
	f := fixture(t)
	target := Target{Game: "26.3", Loader: loaderNeoForge, LoaderVersion: "26.3.0.119"}
	f.add(t, "theurgy", "root", target.Game, loaderNeoForge, need("lib", ""))
	f.add(t, "lib", "fabric", target.Game, loaderFabric)
	for _, build := range []struct{ version, bounds string }{{"mislabeled", "[26.4,)"}, {"compatible", "[26.3,26.4)"}} {
		version := build.version
		v := f.add(t, "lib", version, target.Game, loaderNeoForge)
		metadata := fmt.Sprintf(`[[dependencies.lib]]
modId = "minecraft"
type = "required"
versionRange = %q
side = "BOTH"
[[dependencies.lib]]
modId = "neoforge"
type = "required"
versionRange = "[26.3.0.76,)"
side = "CLIENT"
`, build.bounds)
		v.Files = []File{f.file(version+".jar", zipFiles(t, map[string][]byte{"META-INF/neoforge.mods.toml": []byte(metadata)}))}
		f.versions[version] = v
	}
	if _, err := modify(f.catalog, "test", target, requirement{project: "theurgy", version: "root", kind: typeMod, from: "your selection"}); err != nil {
		t.Fatal(err)
	}
	if got := installedVersions(t)["lib"]; got != "compatible" {
		t.Fatalf("installed %s", got)
	}
	target.LoaderVersion = "26.3.0.10-beta"
	if err := CheckProfile("test", target); err == nil || !strings.Contains(err.Error(), "requires neoforge") {
		t.Fatalf("did not catch the incompatible loader offline: %v", err)
	}
	writeTestFile(t, filepath.Join(profileDir("test"), "config/fml.toml"), []byte(`dependencyOverrides = { lib = ["-neoforge"] }`))
	if err := CheckProfile("test", target); err != nil {
		t.Fatalf("ignored NeoForge dependency override: %v", err)
	}
}
