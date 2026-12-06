package modrinth

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"deckanator/internal/download"
)

func contentPath(id, kind, name string) string {
	switch installDir(id, kind, name) {
	case modsDir(id):
		return filepath.Join("mods", name)
	case resourcepacksDir(id):
		return filepath.Join("resourcepacks", name)
	default:
		return filepath.Join("datapacks", name)
	}
}

func ownedFiles(id string, m Installed) []string {
	var files []string
	if safeName(m.Filename) {
		files = append(files, contentPath(id, m.ProjectType, m.Filename))
	}
	for _, f := range m.ResourcePacks {
		if safeName(f) {
			files = append(files, filepath.Join("resourcepacks", f))
		}
	}
	return files
}

type installer struct {
	*resolver
	id, dir, work  string
	originalJars   map[string]string
	oldPaths       map[string]string
	oldMetas       map[string][]string
	orphanProjects map[string]string
	checked        map[string]bool
	jars           map[string]jarMods
	plan           *installPlan
}

type installPlan struct {
	writes  changes
	files   map[string]string
	jars    map[string]string
	changed map[string]bool
}

func (in *installer) stageFile(plan *installPlan, s selection, f File, dest string) error {
	if !safeName(f.Filename) || !safeName(s.version.ID) {
		return fmt.Errorf("invalid file for %s", s.label())
	}
	hash := strings.ToLower(f.Hashes["sha1"])
	b, err := hex.DecodeString(hash)
	if err != nil || len(b) != 20 {
		return fmt.Errorf("%s has no valid SHA-1 for %s", s.label(), f.Filename)
	}
	if other, exists := plan.files[dest]; exists {
		if hash == other && strings.HasPrefix(dest, "resourcepacks"+string(filepath.Separator)) {
			return nil
		}
		return conflict("two projects use the same file %s", dest)
	}
	plan.files[dest] = hash
	artifact := download.Artifact{URL: f.URL, Size: f.Size, SHA1: hash}
	path := filepath.Join(in.dir, dest)
	key := path + "\x00" + hash
	valid, known := in.checked[key]
	if !known {
		valid = artifact.Valid(path, time.Time{})
		in.checked[key] = valid
	}
	if !valid {
		if _, err := os.Lstat(path); err == nil && in.oldPaths[dest] == "" {
			return conflict("%s would overwrite an unmanaged file %s", s.label(), dest)
		}
		stage := filepath.Join(in.work, "files", s.version.ID, f.Filename)
		if !in.checked[stage] {
			if err := artifact.Fetch(in.ctx, stage); err != nil {
				return fmt.Errorf("download %s for %s: %w", f.Filename, s.label(), err)
			}
			in.checked[stage] = true
		}
		plan.writes[dest] = stage
		plan.changed[s.project.ID] = true
		path = stage
	}
	if filepath.Dir(dest) == "mods" && strings.EqualFold(filepath.Ext(dest), ".jar") {
		plan.jars[filepath.Base(dest)] = path
	}
	return nil
}

func (in *installer) stageProject(plan *installPlan, s selection) error {
	v, p := s.version, s.project
	if !safeName(p.ID) {
		return fmt.Errorf("invalid Modrinth project ID")
	}
	main := in.target.file(v, s.kind)
	dest := contentPath(in.id, s.kind, main.Filename)
	if err := in.stageFile(plan, s, *main, dest); err != nil {
		return err
	}
	previous, exists := in.installed[p.ID]
	m := Installed{ProjectID: p.ID, Title: p.Title, Description: p.Description, IconURL: p.IconURL, VersionID: v.ID, ProjectType: s.kind,
		Filename: main.Filename, Hash: main.Hashes["sha1"], Dependencies: s.rules,
		Automatic: p.ID != in.explicit && (!exists || previous.Automatic)}
	if s.kind == typeDatapack {
		for _, f := range v.Files {
			if f.FileType != "required-resource-pack" {
				continue
			}
			if err := in.stageFile(plan, s, f, filepath.Join("resourcepacks", f.Filename)); err != nil {
				return err
			}
			m.ResourcePacks = append(m.ResourcePacks, f.Filename)
		}
	}
	rel := filepath.Join(".meta", p.ID+".meta")
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	current, err := os.ReadFile(filepath.Join(in.dir, rel))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if !bytes.Equal(current, data) {
		stage := filepath.Join(in.work, "metadata", p.ID+".meta")
		if err := os.WriteFile(stage, data, 0o644); err != nil {
			return err
		}
		plan.writes[rel] = stage
	}
	if !exists || previous.VersionID != v.ID || plan.writes[dest] != "" {
		plan.changed[p.ID] = true
	}
	for _, name := range in.oldMetas[p.ID] {
		if name != p.ID+".meta" {
			plan.writes[filepath.Join(".meta", name)] = ""
		}
	}
	return nil
}

// Older versions could replace the .meta file and leave the previous JAR
// beside its successor. Only remove an untracked duplicate during repair
// when Modrinth identifies its exact bytes as the same managed project.
func (in *installer) previousCopies(plan *installPlan, owners map[string]string) error {
	managed := map[string]string{}
	for name, project := range owners {
		info, err := cachedJar(plan.jars[name], in.jars)
		if err == nil && info.root != nil {
			managed[info.root.ID] = project
		}
	}
	for name, path := range plan.jars {
		if _, tracked := owners[name]; tracked {
			continue
		}
		info, err := cachedJar(path, in.jars)
		if err != nil || info.root == nil {
			continue
		}
		project := managed[info.root.ID]
		if project == "" {
			continue
		}
		known, checked := in.orphanProjects[path]
		if !checked {
			hash := fileHash(path)
			var v Version
			err := in.get("/version_file/"+hash, url.Values{"algorithm": {"sha1"}}, &v)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			known = v.ProjectID
			in.orphanProjects[path] = known
		}
		if known == project {
			plan.writes[filepath.Join("mods", name)] = ""
			plan.changed[project] = true
			delete(plan.jars, name)
		}
	}
	return nil
}

func (in *installer) finish(chosen map[string]selection) error {
	plan := &installPlan{writes: changes{}, files: map[string]string{}, jars: maps.Clone(in.originalJars), changed: map[string]bool{}}
	for _, id := range sortedKeys(chosen) {
		if err := in.stageProject(plan, chosen[id]); err != nil {
			return err
		}
	}
	for dest := range in.oldPaths {
		if _, kept := plan.files[dest]; kept {
			continue
		}
		plan.writes[dest] = ""
		plan.changed[in.oldPaths[dest]] = true
		if filepath.Dir(dest) == "mods" {
			delete(plan.jars, filepath.Base(dest))
		}
	}
	owners := make(map[string]string, len(chosen))
	for id, pick := range chosen {
		if f := in.target.file(pick.version, pick.kind); pick.kind == typeMod {
			owners[f.Filename] = id
		}
	}
	if in.repair {
		if err := in.previousCopies(plan, owners); err != nil {
			return err
		}
	}
	if err := inspectProfile(in.target, plan.jars, in.jars, hasFabricOverrides(in.id), owners); err != nil {
		return err
	}
	if err := in.ctx.Err(); err != nil {
		return err
	}
	in.plan = plan
	return nil
}

func (in *installer) commit() error {
	plan := in.plan
	if err := in.ctx.Err(); err != nil {
		return err
	}
	if len(plan.writes) > 0 {
		if err := plan.writes.apply(in.dir); err != nil {
			return err
		}
	}
	for dest := range in.oldPaths {
		if _, kept := plan.files[dest]; kept {
			continue
		}
		removePackCopies(in.id, dest)
	}
	return nil
}

func removePackCopies(profileID, dest string) {
	name := filepath.Base(dest)
	switch filepath.Dir(dest) {
	case "datapacks":
		removeFromManagerDir(profileID, name)
		removeFromWorlds(profileID, name)
	case "resourcepacks":
		removeResourcePack(profileID, name)
	}
}

func (in *installer) resolve(root requirement) error {
	var todo []requirement
	packs := root.kind == typeDatapack || root.kind == typeResourcepack
	if root.project != "" {
		todo = append(todo, root)
	}
	for _, id := range sortedKeys(in.installed) {
		m := in.installed[id]
		if id != root.project {
			todo = append(todo, requirement{project: id, kind: m.ProjectType, from: "this profile"})
		}
		if in.repair && (m.ProjectType == typeDatapack || m.ProjectType == typeResourcepack) {
			packs = true
		}
	}
	if packs && in.target.Loader != loaderVanilla && in.installed[managerID].ProjectID == "" {
		// Global Packs is optional. Vanilla's per-world pack sync is the
		// fallback if its entire dependency tree cannot be installed.
		plus := append(slices.Clone(todo), requirement{project: managerID, kind: typeMod, from: "Global Packs integration"})
		if err := in.solve(plus, map[string]selection{}, in.finish); err == nil {
			return nil
		} else {
			log.Printf("[mods] optional Global Packs: %v", err)
		}
	}
	return in.solve(todo, map[string]selection{}, in.finish)
}

func modify(c catalog, id string, t Target, root requirement) (int, error) {
	if t.Game == "" || t.Loader == "" {
		return 0, fmt.Errorf("select Minecraft and a loader for this profile")
	}
	unlock, err := lockProfile(id)
	if err != nil {
		return 0, err
	}
	defer unlock()
	mods, err := readInstalled(id)
	if err != nil {
		return 0, err
	}
	r := newResolver(c, t, mods)
	r.explicit = root.project
	r.repair = root.project == ""
	in := &installer{resolver: r, id: id, dir: profileDir(id), work: filepath.Join(profileDir(id), workName),
		oldPaths: map[string]string{}, orphanProjects: map[string]string{}, checked: map[string]bool{}, jars: map[string]jarMods{}}
	in.originalJars, err = installedJars(id)
	if err != nil {
		return 0, err
	}
	in.oldMetas, err = metaFiles(id)
	if err != nil {
		return 0, err
	}
	for _, m := range mods {
		for _, path := range ownedFiles(id, m) {
			in.oldPaths[path] = m.ProjectID
		}
	}
	// No journal means an interrupted download never reached the profile.
	if err := os.RemoveAll(in.work); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Join(in.work, "metadata"), 0o755); err != nil {
		return 0, err
	}
	defer func() {
		if _, err := os.Stat(filepath.Join(in.work, "journal.json")); os.IsNotExist(err) {
			_ = os.RemoveAll(in.work)
		}
	}()
	if err := in.resolve(root); err != nil {
		return 0, err
	}
	if err := in.commit(); err != nil {
		return 0, err
	}
	syncDatapacks(id)
	return len(in.plan.changed), nil
}

// Install resolves the selected version by ID and commits the complete mod set.
func Install(ctx context.Context, id, projectID, versionID, kind string, t Target) error {
	if projectID == "" || versionID == "" {
		return fmt.Errorf("select a mod version")
	}
	_, err := modify(catalog{ctx, apiBase}, id, t, requirement{project: projectID, version: versionID, kind: kind, from: "your selection"})
	return err
}

// Repair re-resolves installed projects against the active profile and
// replaces missing or incompatible files, keeping valid versions when possible.
func Repair(ctx context.Context, id string, t Target) (int, error) {
	return modify(catalog{ctx, apiBase}, id, t, requirement{})
}
