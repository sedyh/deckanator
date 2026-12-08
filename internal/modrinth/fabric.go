package modrinth

import (
	"archive/zip"
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Fabric accepts any number of numeric components and an empty prerelease
// (e.g. ~26.3- includes 26.3 prereleases). Go module and npm ranges differ.
type fabricVersion struct {
	numbers []int
	pre     []string // nil denotes a release
}

func parseFabricVersion(s string) (fabricVersion, bool) {
	core, _, _ := strings.Cut(s, "+")
	core, pre, hasPre := strings.Cut(core, "-")
	var v fabricVersion
	for part := range strings.SplitSeq(core, ".") {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return v, false
		}
		v.numbers = append(v.numbers, n)
	}
	if hasPre {
		v.pre = strings.Split(pre, ".")
	}
	return v, true
}

func (v fabricVersion) component(i int) int {
	if i >= len(v.numbers) {
		return 0
	}
	return v.numbers[i]
}

func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return -1
	}
	if b == "" {
		return 1
	}
	x, xe := strconv.Atoi(a)
	y, ye := strconv.Atoi(b)
	switch {
	case xe == nil && ye == nil:
		return cmp.Compare(x, y)
	case xe == nil:
		return -1
	case ye == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

func (v fabricVersion) compare(w fabricVersion) int {
	for i := range max(len(v.numbers), len(w.numbers)) {
		if n := cmp.Compare(v.component(i), w.component(i)); n != 0 {
			return n
		}
	}
	if v.pre == nil && w.pre != nil {
		return 1
	}
	if v.pre != nil && w.pre == nil {
		return -1
	}
	return slices.CompareFunc(v.pre, w.pre, comparePrerelease)
}

func matchesWildcard(v fabricVersion, term string) (match, wildcard bool) {
	parts := strings.Split(term, ".")
	for i, part := range parts {
		if part != "*" && !strings.EqualFold(part, "x") {
			continue
		}
		if i == 0 {
			return true, true
		}
		prefix, ok := parseFabricVersion(strings.Join(parts[:i], "."))
		if !ok {
			return false, true
		}
		for j := range i {
			if prefix.component(j) != v.component(j) {
				return false, true
			}
		}
		return true, true
	}
	return false, false
}

func matchesTerm(actual, term string) bool {
	if term == "*" {
		return true
	}
	op := "="
	for _, prefix := range []string{">=", "<=", "<", ">", "=", "~", "^"} {
		if strings.HasPrefix(term, prefix) {
			op = prefix
			term = strings.TrimPrefix(term, prefix)
			break
		}
	}
	v, vOK := parseFabricVersion(actual)
	if op == "=" && vOK {
		if match, wildcard := matchesWildcard(v, term); wildcard {
			return match
		}
	}
	w, wOK := parseFabricVersion(term)
	if !vOK || !wOK {
		return actual == term && op != "<" && op != ">"
	}
	n := v.compare(w)
	switch op {
	case ">=":
		return n >= 0
	case "<=":
		return n <= 0
	case ">":
		return n > 0
	case "<":
		return n < 0
	case "~":
		return n >= 0 && v.component(0) == w.component(0) && v.component(1) == w.component(1)
	case "^":
		return n >= 0 && v.component(0) == w.component(0)
	default:
		return n == 0
	}
}

type predicates []string

func (p *predicates) UnmarshalJSON(b []byte) error {
	var single string
	if json.Unmarshal(b, &single) == nil {
		*p = predicates{single}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(p))
}
func (p predicates) matches(actual string) bool {
	return slices.ContainsFunc(p, func(terms string) bool {
		for _, term := range strings.Fields(terms) {
			if !matchesTerm(actual, term) {
				return false
			}
		}
		return true
	})
}

type fabricMod struct {
	ID, Name, Version, Environment string
	Provides                       []string
	Depends, Breaks                map[string]predicates
	Jars                           []struct{ File string }
}

type jarMods struct {
	root        *fabricMod
	quiltNative bool
	provided    []fabricMod
}

func readFabric(z *zip.Reader, out *jarMods, root bool, remaining *int64) error {
	f, err := z.Open("fabric.mod.json")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var entry json.RawMessage
	err = json.NewDecoder(f).Decode(&entry)
	_ = f.Close()
	if err != nil {
		return err
	}
	// Schema 0 has a different dependency grammar. Keep its identity for
	// resolving other mods and leave interpretation of its own rules to Fabric.
	var header struct {
		SchemaVersion           int
		ID, Name, Version, Side string
	}
	if err := json.Unmarshal(entry, &header); err != nil {
		return err
	}
	m := fabricMod{ID: header.ID, Name: header.Name, Version: header.Version, Environment: header.Side}
	if header.SchemaVersion == 1 {
		if err := json.Unmarshal(entry, &m); err != nil {
			return err
		}
	}
	if m.Name == "" {
		m.Name = m.ID
	}
	if m.ID == "" || m.Environment == "server" {
		return nil
	}
	if root {
		out.root = &m
	}
	out.provided = append(out.provided, m)
	for _, j := range m.Jars {
		if !fs.ValidPath(j.File) {
			continue
		}
		child, err := z.Open(j.File)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(child, *remaining+1))
		_ = child.Close()
		if err != nil {
			return err
		}
		*remaining -= int64(len(data))
		if *remaining < 0 {
			return fmt.Errorf("nested JARs exceed the archive limit")
		}
		nested, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return err
		}
		if err := readFabric(nested, out, false, remaining); err != nil {
			return err
		}
	}
	return nil
}

func inspectJar(path string) (jarMods, error) {
	var out jarMods
	z, err := zip.OpenReader(path)
	if err != nil {
		return out, err
	}
	defer func() { _ = z.Close() }()
	if f, err := z.Open("quilt.mod.json"); err == nil {
		out.quiltNative = true
		_ = f.Close()
	}
	budget := int64(256 << 20)
	err = readFabric(&z.Reader, &out, true, &budget)
	return out, err
}

func cachedJar(path string, cache map[string]jarMods) (jarMods, error) {
	if info, ok := cache[path]; ok {
		return info, nil
	}
	info, err := inspectJar(path)
	if err == nil {
		cache[path] = info
	}
	return info, err
}

func inspectProfile(profileID string, t Target, paths map[string]string, cache map[string]jarMods, owners map[string]string) error {
	if t.Loader == loaderNeoForge {
		return inspectNeoForgeProfile(profileID, t, paths, owners)
	}
	if t.Loader != loaderFabric && t.Loader != loaderQuilt || hasFabricOverrides(profileID) {
		return nil
	}
	providers := map[string][]string{minecraftID: {t.Game}}
	if t.LoaderVersion != "" && t.Loader == loaderFabric {
		providers[fabricLoaderID] = []string{t.LoaderVersion}
	}
	roots := map[string]string{}
	sources := map[string][]string{}
	var mods []fabricMod
	for _, filename := range sortedKeys(paths) {
		path := paths[filename]
		info, err := cachedJar(path, cache)
		if err != nil {
			return conflict("cannot read mod %s: %v", filename, err).because(owners[filename])
		}
		if info.root == nil || t.Loader == loaderQuilt && info.quiltNative {
			continue
		}
		m := *info.root
		if other, duplicate := roots[m.ID]; duplicate {
			return conflict("%s and %s both provide the mod %s", other, filename, m.ID).because(owners[filename], owners[other])
		}
		roots[m.ID] = filename
		mods = append(mods, m)
		for _, provider := range info.provided {
			sources[provider.ID] = append(sources[provider.ID], filename)
			providers[provider.ID] = append(providers[provider.ID], provider.Version)
			for _, alias := range provider.Provides {
				sources[alias] = append(sources[alias], filename)
				providers[alias] = append(providers[alias], provider.Version)
			}
		}
	}
	for _, m := range mods {
		if problem := checkFabricRules(m, t, providers); problem != nil {
			involved := []string{owners[roots[m.ID]]}
			for _, filename := range sources[problem.dependency] {
				involved = append(involved, owners[filename])
			}
			return problem.err.because(involved...)
		}
	}
	return nil
}

type fabricProblem struct {
	err        *constraintError
	dependency string
}

func checkFabricRules(m fabricMod, t Target, providers map[string][]string) *fabricProblem {
	for _, id := range sortedKeys(m.Depends) {
		allowed := m.Depends[id]
		values := providers[id]
		// Quilt can provide additional mods and its own Fabric compatibility
		// layer. The Java runtime is selected separately by the launcher.
		if len(values) == 0 && (t.Loader == loaderQuilt || id == "java" || id == fabricLoaderID && t.LoaderVersion == "") {
			continue
		}
		if slices.ContainsFunc(values, allowed.matches) {
			continue
		}
		found := strings.Join(values, ", ")
		if found == "" {
			found = "missing"
		}
		return &fabricProblem{conflict("%s %s requires %s %s (profile: %s)", m.Name, m.Version, id, strings.Join(allowed, " or "), found), id}
	}
	for _, id := range sortedKeys(m.Breaks) {
		values := providers[id]
		if len(values) > 0 && !slices.ContainsFunc(values, func(v string) bool { return !m.Breaks[id].matches(v) }) {
			return &fabricProblem{conflict("%s %s breaks with %s %s", m.Name, m.Version, id, strings.Join(values, ", ")), id}
		}
	}
	return nil
}

func installedJars(profileID string) (map[string]string, error) {
	files := map[string]string{}
	dir := modsDir(profileID)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".jar") {
			files[e.Name()] = filepath.Join(dir, e.Name())
		}
	}
	return files, nil
}

func hasFabricOverrides(profileID string) bool {
	_, err := os.Stat(filepath.Join(filepath.Dir(modsDir(profileID)), "config", "fabric_loader_dependencies.json"))
	return err == nil
}

// CheckProfile checks installed JAR metadata before Java starts, including
// profiles created by earlier launchers. It makes no network requests.
func CheckProfile(profileID string, t Target) error {
	unlock, err := lockProfile(profileID)
	if err != nil {
		return err
	}
	defer unlock()
	files, err := installedJars(profileID)
	if err != nil {
		return err
	}
	if err := inspectProfile(profileID, t, files, map[string]jarMods{}, nil); err != nil {
		return err
	}
	return checkInstalledRecords(profileID)
}

func checkInstalledRecords(profileID string) error {
	mods, err := readInstalled(profileID)
	if err != nil {
		return err
	}
	installed := make(map[string]Installed, len(mods))
	for _, m := range mods {
		installed[m.ProjectID] = m
	}
	for _, m := range mods {
		for _, rel := range ownedFiles(profileID, m) {
			info, err := os.Stat(filepath.Join(profileDir(profileID), rel))
			if err != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("%s is missing %s", m.Title, rel)
			}
		}
		for _, rule := range m.Dependencies {
			other, found := installed[rule.ProjectID]
			matches := found && (rule.VersionID == "" || rule.VersionID == other.VersionID)
			switch {
			case rule.DependencyType == depRequired && !matches:
				return fmt.Errorf("%s requires project %s %s", m.Title, rule.ProjectID, rule.VersionID)
			case rule.DependencyType == depIncompatible && matches:
				return fmt.Errorf("%s is incompatible with %s", m.Title, other.Title)
			}
		}
	}
	return nil
}
