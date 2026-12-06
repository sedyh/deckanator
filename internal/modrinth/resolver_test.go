package modrinth

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

var deckTarget = Target{Game: "26.3", Loader: "fabric", LoaderVersion: "0.20.1"}

type registryFixture struct {
	catalog
	versions  map[string]Version
	byProject map[string][]string
	files     map[string][]byte
}

func fixture(t *testing.T) *registryFixture {
	t.Helper()
	root := t.TempDir()
	original := profileDir
	profileDir = func(id string) string { return filepath.Join(root, id) }
	t.Cleanup(func() { profileDir = original })
	f := &registryFixture{versions: map[string]Version{}, byProject: map[string][]string{}, files: map[string][]byte{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(path) == 2 && path[0] == "file" {
			data, ok := f.files[path[1]]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(data)
			return
		}
		switch {
		case len(path) == 2 && path[0] == "version_file":
			for _, v := range f.versions {
				for _, file := range v.Files {
					if file.Hashes["sha1"] == path[1] {
						_ = json.NewEncoder(w).Encode(v)
						return
					}
				}
			}
			http.NotFound(w, r)
		case len(path) == 2 && path[0] == "version":
			v, ok := f.versions[path[1]]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(v)
		case len(path) == 2 && path[0] == "project":
			if _, ok := f.byProject[path[1]]; !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(projectInfo{ID: path[1], Title: path[1], ProjectType: typeMod})
		case len(path) == 3 && path[0] == "project" && path[2] == "version":
			if r.URL.Query().Get("game_versions") != `["26.3"]` {
				t.Errorf("missing game filter: %s", r.URL)
			}
			// Include cross-loader and cross-game entries as well, so the
			// binding and resolver must check the actual version metadata.
			var out []Version
			for _, id := range f.byProject[path[1]] {
				out = append(out, f.versions[id])
			}
			_ = json.NewEncoder(w).Encode(out)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	f.catalog = catalog{context.Background(), server.URL}
	return f
}

func zipFiles(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	z := zip.NewWriter(buf)
	for _, n := range sortedKeys(files) {
		f, err := z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(files[n]); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func descriptor(t *testing.T, id, version string, extra map[string]any) []byte {
	t.Helper()
	raw := map[string]any{"schemaVersion": 1, "id": id, "name": id, "version": version}
	for k, v := range extra {
		raw[k] = v
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *registryFixture) file(name string, data []byte) File {
	f.files[name] = data
	sum := sha1.Sum(data)
	return File{Filename: name, URL: f.base + "/file/" + name, Size: int64(len(data)), Hashes: map[string]string{"sha1": hex.EncodeToString(sum[:])}, Primary: true}
}

func (f *registryFixture) add(t *testing.T, project, id, game, loader string, rules ...Dependency) Version {
	t.Helper()
	data := zipFiles(t, map[string][]byte{"fabric.mod.json": descriptor(t, project, "1.0", map[string]any{"depends": map[string]string{"minecraft": game}})})
	v := Version{ID: id, ProjectID: project, Name: project, VersionNumber: id, GameVersions: []string{game}, Loaders: []string{loader},
		Dependencies: rules, Files: []File{f.file(id+".jar", data)}}
	f.versions[id] = v
	f.byProject[project] = append(f.byProject[project], id)
	return v
}

func need(p, v string) Dependency {
	return Dependency{ProjectID: p, VersionID: v, DependencyType: depRequired}
}

func (f *registryFixture) install(p, v string) error {
	_, err := modify(f.catalog, "test", deckTarget, requirement{project: p, version: v, kind: typeMod, from: "your selection"})
	return err
}

func installedVersions(t *testing.T) map[string]string {
	t.Helper()
	list, err := readInstalled("test")
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]string{}
	for _, m := range list {
		versions[m.ProjectID] = m.VersionID
	}
	return versions
}

func TestDependenciesUseProfileAndHonorPins(t *testing.T) {
	f := fixture(t)
	f.add(t, "api", "neoforge", "26.3", "neoforge")
	f.add(t, "api", "future", "26.4", "fabric")
	f.add(t, "api", "good", "26.3", "fabric")
	f.add(t, "yacl", "yacl-good", "26.3", "fabric", need("", "good"))
	f.add(t, "control", "control-good", "26.3", "fabric", need("yacl", ""), need("api", ""),
		Dependency{ProjectID: "absent", DependencyType: "optional"}, Dependency{ProjectID: "included", DependencyType: "embedded"})
	if err := f.install("control", "control-good"); err != nil {
		t.Fatal(err)
	}
	if mods := installedVersions(t); len(mods) != 3 || mods["api"] != "good" || mods["yacl"] != "yacl-good" {
		t.Fatal(mods)
	}
	if err := Delete("test", "api"); err == nil || !strings.Contains(err.Error(), "required by") {
		t.Fatal(err)
	}
	if err := f.install("api", "future"); err == nil {
		t.Fatal("accepted explicit build from another game")
	}
	if err := f.install("control", "good"); err == nil {
		t.Fatal("accepted a different project's file")
	}
	if err := CheckProfile("test", deckTarget); err != nil {
		t.Fatal(err)
	}
}

func TestDependencyConflictsAndBacktracking(t *testing.T) {
	f := fixture(t)
	f.add(t, "api", "latest", "26.3", "fabric")
	f.add(t, "api", "older", "26.3", "fabric", need("root", "root-v"))
	f.add(t, "library", "lib", "26.3", "fabric", need("api", "older"))
	f.add(t, "root", "root-v", "26.3", "fabric", need("api", ""), need("library", ""))
	if err := f.install("root", "root-v"); err != nil {
		t.Fatal(err)
	}
	if got := installedVersions(t)["api"]; got != "older" {
		t.Fatal(got)
	}

	f.add(t, "other", "bad", "26.3", "fabric", Dependency{VersionID: "older", DependencyType: "incompatible"})
	if err := f.install("other", "bad"); err == nil || !strings.Contains(err.Error(), "incompatible") {
		t.Fatal(err)
	}
	if got := installedVersions(t); len(got) != 3 || got["api"] != "older" {
		t.Fatal(got)
	}
	f.add(t, "other", "pinned", "26.3", "fabric", need("api", "latest"))
	if err := f.install("other", "pinned"); err == nil {
		t.Fatal("accepted conflicting exact pins")
	}
	f.add(t, "other", "scoped", "26.3", "fabric", Dependency{VersionID: "latest", DependencyType: "incompatible"})
	if err := f.install("other", "scoped"); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadFailureLeavesProfileUntouchedAndCanRetry(t *testing.T) {
	f := fixture(t)
	v := f.add(t, "lib", "lib-v", "26.3", "fabric")
	f.add(t, "root", "root-v", "26.3", "fabric", need("lib", ""))
	name := v.Files[0].Filename
	good := f.files[name]
	delete(f.files, name)
	if err := f.install("root", "root-v"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatal(err)
	}
	f.files[name] = bytes.Repeat([]byte{0}, len(good))
	if err := f.install("root", "root-v"); err == nil || !strings.Contains(err.Error(), "SHA-1") {
		t.Fatal(err)
	}
	if mods := installedVersions(t); len(mods) != 0 {
		t.Fatal(mods)
	}
	files, _ := installedJars("test")
	if len(files) != 0 {
		t.Fatal(files)
	}
	f.files[name] = good
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := f.install("root", "root-v"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(installedVersions(t)) != 2 {
		t.Fatal("incomplete install")
	}
}

func TestRepairOlderProfileWithMissingAndWrongGameFiles(t *testing.T) {
	f := fixture(t)
	wrong := f.add(t, "api", "wrong", "26.4", "fabric")
	f.add(t, "api", "right", "26.3", "fabric")
	f.add(t, "control", "root", "26.3", "fabric", need("api", ""))
	for _, v := range []Version{wrong, f.versions["root"]} {
		m := Installed{ProjectID: v.ProjectID, VersionID: v.ID, ProjectType: typeMod, Filename: v.Files[0].Filename, Title: v.Name}
		writeTestFile(t, filepath.Join(metaDir("test"), v.ProjectID+".modmeta"), mustJSON(t, m))
	}
	writeTestFile(t, filepath.Join(modsDir("test"), "wrong.jar"), f.files["wrong.jar"])
	manual := zipFiles(t, map[string][]byte{"fabric.mod.json": descriptor(t, "manual", "1.0", nil)})
	writeTestFile(t, filepath.Join(modsDir("test"), "own.jar"), manual)
	if err := CheckProfile("test", deckTarget); err == nil || !strings.Contains(err.Error(), "26.4") {
		t.Fatal(err)
	}

	n, err := modify(f.catalog, "test", deckTarget, requirement{})
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if _, err := os.Stat(filepath.Join(modsDir("test"), "wrong.jar")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(metaDir("test"), "api.modmeta")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(modsDir("test"), "own.jar")); !bytes.Equal(manual, data) {
		t.Fatal("manual mod changed")
	}
	if err := CheckProfile("test", deckTarget); err != nil {
		t.Fatal(err)
	}
	if n, err := modify(f.catalog, "test", deckTarget, requirement{}); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestPackTypesAndReasonForWrongLoader(t *testing.T) {
	f := fixture(t)
	f.add(t, "theurgy", "neo", "26.3", "neoforge")
	choices, err := f.choices("theurgy", typeMod, deckTarget)
	if err != nil || len(choices.Versions) != 0 || !strings.Contains(choices.Reason, "NeoForge") || !strings.Contains(choices.Reason, "Fabric") {
		t.Fatal(choices, err)
	}
	if err := f.install("theurgy", "neo"); err == nil {
		t.Fatal("accepted NeoForge on Fabric")
	}
	f.add(t, "lib", "native-quilt", "26.3", "quilt")
	f.add(t, "lib", "fabric", "26.3", "fabric")
	choices, err = f.choices("lib", typeMod, Target{Game: "26.3", Loader: "quilt"})
	if err != nil || len(choices.Versions) != 2 {
		t.Fatal(choices, err)
	}
	main := f.file("pack.zip", []byte("datapack"))
	side := f.file("resource.zip", []byte("resources"))
	side.FileType = "required-resource-pack"
	v := Version{ID: "pack-v", ProjectID: "pack", GameVersions: []string{"26.3"}, Loaders: []string{"datapack"}, Files: []File{side, main}}
	f.versions[v.ID] = v
	f.byProject["pack"] = []string{v.ID}
	_, err = modify(f.catalog, "test", Target{Game: "26.3", Loader: "vanilla"}, requirement{project: "pack", version: "pack-v", kind: typeDatapack, from: "selection"})
	if err != nil {
		t.Fatal(err)
	}
	mods, _ := readInstalled("test")
	if len(mods) != 1 || mods[0].Filename != "pack.zip" || !slices.Equal(mods[0].ResourcePacks, []string{"resource.zip"}) {
		t.Fatal(mods)
	}
	if body, err := os.ReadFile(filepath.Join(resourcepacksDir("test"), "resource.zip")); err != nil || string(body) != "resources" {
		t.Fatal(string(body), err)
	}
}

func TestManifestBeatsCatalogLabel(t *testing.T) {
	f := fixture(t)
	root := f.add(t, "root", "root", "26.3", "fabric", need("lib", ""))
	bad := f.add(t, "lib", "mislabeled", "26.3", "fabric")
	bad.Files = []File{f.file("bad.jar", zipFiles(t, map[string][]byte{"fabric.mod.json": descriptor(t, "lib", "2", map[string]any{"depends": map[string]string{"minecraft": "~26.4-"}})}))}
	f.versions[bad.ID] = bad
	if err := f.install(root.ProjectID, root.ID); err == nil || !strings.Contains(err.Error(), "26.4") {
		t.Fatal(err)
	}
	if len(installedVersions(t)) != 0 {
		t.Fatal("published conflicting files")
	}
	f.add(t, "lib", "working", "26.3", "fabric")
	if err := f.install(root.ProjectID, root.ID); err != nil {
		t.Fatal(err)
	}
	if installedVersions(t)["lib"] != "working" {
		t.Fatal(installedVersions(t))
	}
}

func TestTransactionRecovery(t *testing.T) {
	for _, interrupted := range []bool{false, true} {
		t.Run(fmt.Sprint(interrupted), func(t *testing.T) {
			dir := t.TempDir()
			work := filepath.Join(dir, workName)
			writeTestFile(t, filepath.Join(dir, "a.jar"), []byte("old"))
			if interrupted {
				writeTestFile(t, filepath.Join(work, "backups", "0"), []byte("old"))
				writeTestFile(t, filepath.Join(dir, "a.jar"), []byte("new"))
				writeTestFile(t, filepath.Join(dir, "b.jar"), []byte("partial"))
				writeTestFile(t, filepath.Join(work, "journal.json"), mustJSON(t, []move{{"a.jar", true}, {"b.jar", false}}))
				if err := recoverTransaction(dir); err != nil {
					t.Fatal(err)
				}
			} else {
				stage := filepath.Join(work, "staged")
				writeTestFile(t, stage, []byte("new"))
				if err := (changes{"a.jar": stage, "b.jar": filepath.Join(work, "missing")}).apply(dir); err == nil {
					t.Fatal("expected rename failure")
				}
			}
			if data, err := os.ReadFile(filepath.Join(dir, "a.jar")); err != nil || string(data) != "old" {
				t.Fatal(string(data), err)
			}
			if _, err := os.Stat(filepath.Join(dir, "b.jar")); !os.IsNotExist(err) {
				t.Fatal(err)
			}
		})
	}
}

func writeTestFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0644); err != nil {
		t.Fatal(err)
	}
}
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRepairRemovesOnlyIdentifiedDuplicateJars(t *testing.T) {
	f := fixture(t)
	f.add(t, "api", "working", "26.3", loaderFabric)
	old := f.add(t, "api", "old", "26.4", loaderFabric)
	if err := f.install("api", "working"); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(modsDir("test"), "extra.jar")
	writeTestFile(t, extra, f.files[old.Files[0].Filename])
	if err := CheckProfile("test", deckTarget); err == nil {
		t.Fatal("expected duplicate mod")
	}
	if _, err := modify(f.catalog, "test", deckTarget, requirement{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(extra); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	custom := zipFiles(t, map[string][]byte{"fabric.mod.json": descriptor(t, "api", "custom", nil)})
	writeTestFile(t, extra, custom)
	if _, err := modify(f.catalog, "test", deckTarget, requirement{}); err == nil || !strings.Contains(err.Error(), "extra.jar") {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(extra); !bytes.Equal(data, custom) {
		t.Fatal("overwrote a manual mod")
	}
}

func TestMixedSearchFiltersTheProfileLoaderAndKeepsPacks(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var facets [][]string
		if err := json.Unmarshal([]byte(r.URL.Query().Get("facets")), &facets); err != nil {
			t.Error(err)
		}
		want := []string{"categories:quilt", "categories:fabric", "categories:datapack", "project_type:datapack", "project_type:resourcepack"}
		if len(facets) != 3 || !slices.Equal(facets[1], want) || !slices.Equal(facets[2], []string{"versions:26.3"}) {
			t.Errorf("facets: %v", facets)
		}
		_, _ = w.Write([]byte(`{"hits":[],"total_hits":0}`))
	}))
	defer server.Close()
	c := catalog{context.Background(), server.URL}
	if _, err := c.search("", "26.3", "quilt", "follows", 0, true, true, true); err != nil {
		t.Fatal(err)
	}
	if _, err := c.search("", "26.3", "quilt", "follows", 0, false, false, false); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
