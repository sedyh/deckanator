package modrinth

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/gofrs/flock"

	"deckanator/internal/config"
)

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func safeName(s string) bool {
	return filepath.IsLocal(s) && s != "." && !strings.ContainsAny(s, "/\\:")
}

var profileDir = func(id string) string { return filepath.Join(config.GameDir(), "profiles", id) }

const workName = ".deckanator-mod-install"

func lockProfile(id string) (func(), error) {
	if !safeName(id) {
		return nil, fmt.Errorf("invalid profile ID %q", id)
	}
	dir := profileDir(id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, ".deckanator-mods.lock"))
	if err := lock.Lock(); err != nil {
		return nil, err
	}
	unlock := func() { _ = lock.Unlock() }
	if err := recoverTransaction(dir); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// Destinations are relative to the profile. A blank source removes an obsolete
// managed file. Backups and staged files are on the same filesystem.
type changes map[string]string
type move struct {
	Dest    string
	Existed bool
}

func recoverTransaction(dir string) error {
	work := filepath.Join(dir, workName)
	data, err := os.ReadFile(filepath.Join(work, "journal.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var journal []move
	if err := json.Unmarshal(data, &journal); err != nil {
		return err
	}
	for i := len(journal) - 1; i >= 0; i-- {
		item := journal[i]
		if !filepath.IsLocal(item.Dest) {
			return fmt.Errorf("invalid mod installation journal")
		}
		dst := filepath.Join(dir, item.Dest)
		backup := filepath.Join(work, "backups", strconv.Itoa(i))
		if !item.Existed {
			if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		if _, err := os.Stat(backup); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		}
		if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := os.Rename(backup, dst); err != nil {
			return err
		}
	}
	return os.RemoveAll(work)
}

func (c changes) apply(dir string) error {
	work := filepath.Join(dir, workName)
	backups := filepath.Join(work, "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		return err
	}
	var journal []move
	for _, rel := range sortedKeys(c) {
		dst := filepath.Join(dir, rel)
		if !filepath.IsLocal(rel) {
			return fmt.Errorf("invalid destination %q", rel)
		}
		info, err := os.Lstat(dst)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if info != nil && !info.Mode().IsRegular() {
			return fmt.Errorf("cannot replace %s: not a regular file", rel)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		journal = append(journal, move{rel, info != nil})
	}
	data, err := json.Marshal(journal)
	if err != nil {
		return err
	}
	path := filepath.Join(work, "journal.json")
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return err
	}
	for i, item := range journal {
		dst := filepath.Join(dir, item.Dest)
		if item.Existed {
			err = os.Rename(dst, filepath.Join(backups, strconv.Itoa(i)))
		}
		if err == nil && c[item.Dest] != "" {
			err = os.Rename(c[item.Dest], dst)
		}
		if err != nil {
			return errors.Join(err, recoverTransaction(dir))
		}
	}
	if err := os.Remove(path); err != nil {
		return errors.Join(err, recoverTransaction(dir))
	}
	return nil
}

func metaFiles(id string) (map[string][]string, error) {
	out := map[string][]string{}
	entries, err := os.ReadDir(metaDir(id))
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	for _, e := range entries {
		if e.IsDir() || (filepath.Ext(e.Name()) != ".meta" && filepath.Ext(e.Name()) != ".modmeta") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(metaDir(id), e.Name()))
		var m Installed
		if err == nil && json.Unmarshal(b, &m) == nil && m.ProjectID != "" {
			out[m.ProjectID] = append(out[m.ProjectID], e.Name())
		}
	}
	return out, nil
}
