package download

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestFetchRepairsCacheAndPublishesOnlyVerifiedBytes(t *testing.T) {
	const good = "verified"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reply := good
		if requests.Add(1) == 1 {
			reply = "bad-data"
		}
		_, _ = io.WriteString(w, reply)
	}))
	defer server.Close()
	item := Artifact{URL: server.URL, SHA1: fmt.Sprintf("%x", sha1.Sum([]byte(good))), Size: int64(len(good))}
	dest := filepath.Join(t.TempDir(), "client.jar")
	if err := os.WriteFile(dest, []byte("old-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := item.Fetch(t.Context(), dest); err == nil {
		t.Fatal("accepted a response with the right length and the wrong hash")
	}
	old, err := os.ReadFile(dest)
	if err != nil || string(old) != "old-data" {
		t.Fatalf("failed repair replaced the previous file: %q, %v", old, err)
	}
	for range 2 {
		if err := item.Fetch(t.Context(), dest); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != good || requests.Load() != 2 {
		t.Fatalf("cache did not reuse the repaired file: %q, requests %d, %v", data, requests.Load(), err)
	}
	entries, err := os.ReadDir(filepath.Dir(dest))
	if err != nil || len(entries) != 1 {
		t.Fatalf("left temporary files: %v, %v", entries, err)
	}
}

func TestCancelDownloadCanRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 1 {
			_, _ = io.WriteString(w, "half")
			w.(http.Flusher).Flush()
			cancel()
			return
		}
		_, _ = io.WriteString(w, "complete")
	}))
	defer server.Close()
	dest := filepath.Join(t.TempDir(), "object")
	item := Artifact{URL: server.URL, Size: 8}
	if err := item.Fetch(ctx, dest); err == nil || item.Valid(dest, time.Time{}) {
		t.Fatalf("cancelled download became ready: %v", err)
	}
	if err := item.Fetch(t.Context(), dest); err != nil || !item.Valid(dest, time.Time{}) {
		t.Fatalf("retry failed: %v", err)
	}
}

func TestDamagedNativeDoesNotReplaceInstalledLibrary(t *testing.T) {
	dir := t.TempDir()
	var jar bytes.Buffer
	writer := zip.NewWriter(&jar)
	entry, err := writer.CreateHeader(&zip.FileHeader{Name: "linux/test.so", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(entry, "library-bytes"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Replace(jar.Bytes(), []byte("library-bytes"), []byte("damaged-bytes"), 1)
	path := filepath.Join(dir, "natives.jar")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(dir, "test.so")
	if err := os.WriteFile(lib, []byte("installed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ExtractNatives(path, dir); err == nil {
		t.Fatal("damaged native passed its ZIP checksum")
	}
	data, err := os.ReadFile(lib)
	if err != nil || string(data) != "installed" {
		t.Fatalf("replaced existing native on error: %q, %v", data, err)
	}
}
