package minecraft

import (
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"deckanator/internal/download"
)

func writeFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSharedAssetsAndLegacyInstallation(t *testing.T) {
	dir := t.TempDir()
	const mc, content = "1.21.1", "same sound"
	hash := fmt.Sprintf("%x", sha1.Sum([]byte(content)))
	object := AssetObject{Hash: hash, Size: int64(len(content))}
	index, err := json.Marshal(AssetIndex{Objects: map[string]AssetObject{"sounds/a": object, "sounds/b": object}})
	if err != nil {
		t.Fatal(err)
	}
	// Older launchers saved the index URL and ID without its size or checksum.
	details := VersionDetails{
		ID: mc, MainClass: "game.Main", AssetIndex: AssetIndexRef{ID: "17"},
		Downloads: map[string]download.Artifact{"client": {Size: 3}},
		Libraries: []Library{{Name: "game:lib:1"}},
	}
	if err := saveManifest(dir, mc, details); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, "versions", mc, mc+".jar"), "jar")
	writeFixture(t, assetIndexPath(dir, "17"), string(index))
	hasJava := func(string, int) string { return "java" }
	if installedAt(dir, "vanilla", mc, "", hasJava) {
		t.Fatal("declared an installation ready with missing libraries and assets")
	}
	writeFixture(t, filepath.Join(dir, "libraries/game/lib/1/lib-1.jar"), "library")
	files, err := assetFiles(dir, "17")
	if err != nil || len(files) != 1 {
		t.Fatalf("shared asset queued %d times: %v", len(files), err)
	}
	if installedAt(dir, "vanilla", mc, "", hasJava) {
		t.Fatal("declared the missing object ready")
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, content)
	}))
	defer server.Close()
	files[0].source.URL = server.URL
	for range 2 {
		if err := downloadFiles(t.Context(), files, 16, "assets", 0, 100, func(string, int, int) {}); err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 1 || !installedAt(dir, "vanilla", mc, "", hasJava) {
		t.Fatal("a completed older installation should now be ready from cache")
	}
	if installedAt(dir, "quilt", mc, "", hasJava) || installedAt(dir, "vanilla", mc, "", func(string, int) string { return "" }) {
		t.Fatal("missing loader or runtime counted as ready")
	}
	writeFixture(t, files[0].path, "wrong data")
	changed := time.Now().Add(time.Second)
	if err := os.Chtimes(files[0].path, changed, changed); err != nil {
		t.Fatal(err)
	}
	if installedAt(dir, "vanilla", mc, "", hasJava) {
		t.Fatal("a modified, same-size asset bypassed verification")
	}
	if err := downloadFiles(t.Context(), files, 16, "assets", 0, 100, func(string, int, int) {}); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 || !installedAt(dir, "vanilla", mc, "", hasJava) {
		t.Fatal("repair did not restore the shared asset")
	}
}
