package modrinth

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFabricVersionRequirements(t *testing.T) {
	for _, test := range []struct {
		version string
		ranges  predicates
		want    bool
	}{
		{"26.3", predicates{"~26.3-"}, true},
		{"26.4-rc.1", predicates{"~26.3-"}, false},
		{"26.3", predicates{"26.2.x", ">=26.3 <26.4"}, true},
		{"26.3-rc.2", predicates{"26.3.x"}, true},
		{"0.20.1", predicates{"^0.18"}, true},
		{"1.2.3.4", predicates{">=1.2.3.2 <1.2.3.5"}, true},
		{"3.9.7+26.3-fabric", predicates{"=3.9.7"}, true},
		{"snapshot-a", predicates{"snapshot-b", "snapshot-a"}, true},
	} {
		if got := test.ranges.matches(test.version); got != test.want {
			t.Errorf("%s %v = %v", test.version, test.ranges, got)
		}
	}
}

func TestNestedProvidersAndDeclaredConflicts(t *testing.T) {
	f := fixture(t)
	parent := f.add(t, "parent", "p", "26.3", loaderFabric)
	child := zipFiles(t, map[string][]byte{"fabric.mod.json": descriptor(t, "module", "2.1", map[string]any{"provides": []string{"alias"}})})
	parent.Files = []File{f.file("parent.jar", zipFiles(t, map[string][]byte{
		"fabric.mod.json": descriptor(t, "parent", "1", map[string]any{"jars": []map[string]string{{"file": "jars/nested.jar"}}}),
		"jars/nested.jar": child,
	}))}
	f.versions["p"] = parent
	other := f.add(t, "other", "o", "26.3", loaderFabric, need("parent", ""))
	other.Files = []File{f.file("other.jar", zipFiles(t, map[string][]byte{"fabric.mod.json": descriptor(t, "other", "1", map[string]any{
		"depends": map[string]any{"alias": []string{"~2.1", "3.x"}}, "conflicts": map[string]string{"parent": "*"},
	})}))}
	f.versions["o"] = other
	if err := f.install("other", "o"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(modsDir("test"), "manual.jar")
	writeTestFile(t, file, zipFiles(t, map[string][]byte{"fabric.mod.json": descriptor(t, "manual", "1", map[string]any{"breaks": map[string]string{"other": "*"}})}))
	if err := CheckProfile("test", deckTarget); err == nil || !strings.Contains(err.Error(), "breaks with other") {
		t.Fatal(err)
	}
}

func TestOlderMetadataCanCoexistWithCurrentMods(t *testing.T) {
	fixture(t)
	writeTestFile(t, filepath.Join(modsDir("test"), "legacy.jar"), zipFiles(t, map[string][]byte{"fabric.mod.json": []byte(`{"id":"legacy","version":"abc","requires":{"fabricloader":{}}}`)}))
	if err := CheckProfile("test", deckTarget); err != nil {
		t.Fatal(err)
	}
}

func TestBeforeLaunchRecognizesMissingTrackedFiles(t *testing.T) {
	fixture(t)
	m := Installed{ProjectID: "a", VersionID: "v", Title: "Test mod", Filename: "lost.jar", ProjectType: typeMod}
	writeTestFile(t, metaPath("test", m.ProjectID), mustJSON(t, m))
	if err := CheckProfile("test", deckTarget); err == nil || !strings.Contains(err.Error(), "lost.jar") {
		t.Fatal(err)
	}
}
