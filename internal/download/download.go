// Package download provides atomic file download and jar native extraction.
package download

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"deckanator/internal/errs"
)

// Artifact describes a file in a game or runtime manifest. Older loader
// manifests may provide only the URL.
type Artifact struct {
	URL  string `json:"url,omitempty"`
	SHA1 string `json:"sha1,omitempty"`
	Size int64  `json:"size,omitempty"`
}

// Valid checks the size and SHA-1 supplied by the manifest. Files older
// than a completed verification only need their size checked on startup.
func (a Artifact) Valid(path string, verifiedBefore time.Time) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || (a.Size != 0 && info.Size() != a.Size) {
		return false
	}
	if a.SHA1 == "" || info.ModTime().Before(verifiedBefore) {
		return true
	}
	digest, err := fileSHA1(path)
	return err == nil && strings.EqualFold(digest, a.SHA1)
}

// Fetch verifies cached bytes and publishes a complete replacement atomically.
func (a Artifact) Fetch(ctx context.Context, dest string) (e error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.Valid(dest, time.Time{}) {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer errs.Close(&e, resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, a.URL)
	}

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(dest), ".download-*")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	hash := sha1.New()
	n, err := io.Copy(io.MultiWriter(f, hash), resp.Body)
	if err != nil {
		return err
	}
	if a.Size != 0 && n != a.Size {
		return fmt.Errorf("%s: expected %d bytes, received %d", dest, a.Size, n)
	}
	if a.SHA1 != "" && !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), a.SHA1) {
		return fmt.Errorf("%s: SHA-1 mismatch", dest)
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), dest)
}

func fileSHA1(path string) (_ string, e error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer errs.Close(&e, f)
	hash := sha1.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// LocalArtifact records integrity information for an installer-generated file.
func LocalArtifact(path string) (Artifact, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Artifact{}, err
	}
	digest, err := fileSHA1(path)
	return Artifact{SHA1: digest, Size: info.Size()}, err
}

// ExtractNatives copies the platform-native libraries out of jarPath into
// destDir, flattening any directory structure inside the archive.
func ExtractNatives(jarPath, destDir string) (e error) {
	r, err := zip.OpenReader(jarPath)
	if err != nil {
		return err
	}
	defer errs.Close(&e, r)

	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := f.Name
		if !isNativeLib(name) {
			continue
		}
		if strings.Contains(name, "/") {
			name = filepath.Base(name)
		}
		if err := copyZipEntry(f, filepath.Join(destDir, name)); err != nil {
			return err
		}
	}
	return nil
}

func isNativeLib(name string) bool {
	return strings.HasSuffix(name, ".so") ||
		strings.HasSuffix(name, ".dylib") ||
		strings.HasSuffix(name, ".dll")
}

// NativesPresent checks that the libraries extracted from an older install
// still exist in the directory used by the JVM.
func NativesPresent(jarPath, destDir string) bool {
	r, err := zip.OpenReader(jarPath)
	if err != nil {
		return false
	}
	defer func() { _ = r.Close() }()
	for _, entry := range r.File {
		if !entry.FileInfo().IsDir() && isNativeLib(entry.Name) {
			info, err := os.Stat(filepath.Join(destDir, filepath.Base(entry.Name)))
			if err != nil || !info.Mode().IsRegular() {
				return false
			}
		}
	}
	return true
}

func copyZipEntry(f *zip.File, dest string) (e error) {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer errs.Close(&e, rc)

	out, err := os.CreateTemp(filepath.Dir(dest), ".native-*")
	if err != nil {
		return err
	}
	defer func() { _ = out.Close(); _ = os.Remove(out.Name()) }()
	if _, err := io.Copy(out, rc); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(out.Name(), dest)
}
