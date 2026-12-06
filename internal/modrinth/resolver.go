package modrinth

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
)

type constraintError struct {
	message  string
	projects map[string]bool
}

func (e *constraintError) because(ids ...string) *constraintError {
	if e.projects == nil {
		e.projects = map[string]bool{}
	}
	for _, id := range ids {
		if id != "" {
			e.projects[id] = true
		}
	}
	return e
}

func (e *constraintError) Error() string { return e.message }
func conflict(format string, args ...any) *constraintError {
	return &constraintError{message: fmt.Sprintf(format, args...)}
}

type requirement struct {
	project, version, kind, from, parent string
}

type selection struct {
	project projectInfo
	version Version
	kind    string
	rules   []Dependency
}

func (s selection) label() string { return s.project.Title + " " + s.version.VersionNumber }

type resolver struct {
	catalog
	target    Target
	installed map[string]Installed
	explicit  string
	repair    bool
	projects  map[string]projectInfo
	versions  map[string]Version
	options   map[[2]string][]Version
}

func newResolver(c catalog, t Target, installed []Installed) *resolver {
	r := &resolver{catalog: c, target: t, installed: map[string]Installed{}, projects: map[string]projectInfo{}, versions: map[string]Version{}, options: map[[2]string][]Version{}}
	for _, m := range installed {
		r.installed[m.ProjectID] = m
	}
	return r
}

func (r *resolver) getProject(id string) (projectInfo, error) {
	if p, ok := r.projects[id]; ok {
		return p, nil
	}
	p, err := r.project(id)
	if err == nil {
		if p.ID != id {
			return p, fmt.Errorf("wrong Modrinth project returned for %s", id)
		}
		r.projects[id] = p
	}
	return p, err
}

func (r *resolver) getVersion(id string) (Version, error) {
	if v, ok := r.versions[id]; ok {
		return v, nil
	}
	v, err := r.version(id)
	if err == nil {
		r.versions[id] = v
	}
	return v, err
}

func (r *resolver) projectKind(p projectInfo) string {
	switch p.ProjectType {
	case typeResourcepack, typeDatapack:
		return p.ProjectType
	}
	if slices.Contains(p.Loaders, typeDatapack) && !slices.ContainsFunc(r.target.formats(typeMod), func(l string) bool { return slices.Contains(p.Loaders, l) }) {
		return typeDatapack
	}
	return typeMod
}

func (r *resolver) available(p projectInfo, kind string) ([]Version, error) {
	key := [2]string{p.ID, kind}
	if vs, ok := r.options[key]; ok {
		return vs, nil
	}
	vs, err := r.matching(p.ID, kind, r.target)
	if err != nil {
		return nil, err
	}
	for _, v := range vs {
		r.versions[v.ID] = v
	}
	old := r.installed[p.ID]
	idx := slices.IndexFunc(vs, func(v Version) bool { return v.ID == old.VersionID })
	if idx > 0 {
		preferred := vs[idx]
		copy(vs[1:idx+1], vs[:idx])
		vs[0] = preferred
	}
	r.options[key] = vs
	return vs, nil
}

func (r *resolver) candidates(req requirement, p projectInfo, kind string) ([]Version, error) {
	old, installed := r.installed[p.ID]
	preserve := installed && !old.Automatic && !r.repair && r.explicit != p.ID
	if req.version != "" && (!preserve || old.VersionID == req.version) {
		v, err := r.getVersion(req.version)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, conflict("%s requires unavailable version %s of %s", req.from, req.version, p.Title).because(p.ID)
		}
		if err != nil {
			return nil, err
		}
		if v.ProjectID != p.ID || r.target.file(v, kind) == nil {
			return nil, conflict("%s requires %s version %s, which has no %s file for Minecraft %s", req.from, p.Title, req.version, r.target.Loader, r.target.Game).because(p.ID)
		}
		return []Version{v}, nil
	}
	vs, err := r.available(p, kind)
	if err != nil {
		return nil, err
	}
	if preserve && len(vs) > 0 && vs[0].ID == old.VersionID {
		vs = vs[:1]
	}
	if req.version != "" {
		idx := slices.IndexFunc(vs, func(v Version) bool { return v.ID == req.version })
		if idx < 0 {
			return nil, conflict("%s requires %s version %s, which conflicts with the installed or available versions for %s %s", req.from, p.Title, req.version, r.target.Loader, r.target.Game).because(p.ID)
		}
		return vs[idx : idx+1], nil
	}
	if len(vs) == 0 {
		return nil, conflict("%s requires %s, which has no %s build for Minecraft %s", req.from, p.Title, r.target.Loader, r.target.Game).because(p.ID)
	}
	return vs, nil
}

func (r *resolver) relations(v Version) ([]Dependency, error) {
	var rules []Dependency
	for _, d := range v.Dependencies {
		if d.DependencyType != depRequired && d.DependencyType != depIncompatible {
			continue
		}
		if d.ProjectID == "" && d.VersionID != "" {
			exact, err := r.getVersion(d.VersionID)
			if errors.Is(err, fs.ErrNotExist) {
				if d.DependencyType == depIncompatible {
					continue
				}
				return nil, conflict("%s requires unavailable version %s", v.Name, d.VersionID).because(v.ProjectID)
			}
			if err != nil {
				return nil, err
			}
			d.ProjectID = exact.ProjectID
		}
		if d.ProjectID == "" {
			if d.DependencyType == depRequired {
				return nil, conflict("%s requires external file %q with no Modrinth project or version", v.Name, d.FileName).because(v.ProjectID)
			}
			continue
		}
		rules = append(rules, d)
	}
	return rules, nil
}

func rejects(a, b selection) bool {
	return slices.ContainsFunc(a.rules, func(d Dependency) bool {
		return d.DependencyType == depIncompatible && d.ProjectID == b.project.ID && (d.VersionID == "" || d.VersionID == b.version.ID)
	})
}

func (r *resolver) try(s selection, remaining []requirement, chosen map[string]selection, finish func(map[string]selection) error) error {
	for _, other := range chosen {
		if rejects(s, other) || rejects(other, s) {
			return conflict("%s is incompatible with %s", s.label(), other.label()).because(s.project.ID, other.project.ID)
		}
	}
	var next []requirement
	for _, d := range s.rules {
		if d.DependencyType == depRequired {
			next = append(next, requirement{project: d.ProjectID, version: d.VersionID, from: s.label(), parent: s.project.ID})
		}
	}
	chosen[s.project.ID] = s
	defer delete(chosen, s.project.ID)
	return r.solve(append(next, remaining...), chosen, finish)
}

// solve keeps one version per project. If another branch introduces a pin or
// conflict, an unpinned dependency can try its next compatible candidate.
func (r *resolver) solve(todo []requirement, chosen map[string]selection, finish func(map[string]selection) error) (err error) {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if len(todo) == 0 {
		return finish(chosen)
	}
	req := todo[0]
	// A different version of the parent could remove or change this
	// requirement. Unrelated projects need not try every version they have.
	defer func() {
		var mismatch *constraintError
		if req.parent != "" && errors.As(err, &mismatch) && mismatch.projects[req.project] {
			mismatch.projects[req.parent] = true
		}
	}()
	if picked, ok := chosen[req.project]; ok {
		if req.version != "" && req.version != picked.version.ID {
			return conflict("%s requires %s version %s, but %s (%s) is already selected", req.from, picked.project.Title, req.version, picked.label(), picked.version.ID).because(req.project, req.parent)
		}
		return r.solve(todo[1:], chosen, finish)
	}
	p, err := r.getProject(req.project)
	if errors.Is(err, fs.ErrNotExist) {
		return conflict("%s requires unavailable project %s", req.from, req.project).because(req.project, req.parent)
	}
	if err != nil {
		return fmt.Errorf("%s needs %s: %w", req.from, req.project, err)
	}
	kind := req.kind
	if kind == "" {
		kind = r.installed[p.ID].ProjectType
	}
	if kind == "" {
		kind = r.projectKind(p)
	}
	vs, err := r.candidates(req, p, kind)
	if err != nil {
		return err
	}
	var first *constraintError
	for _, v := range vs {
		rules, err := r.relations(v)
		if err == nil {
			err = r.try(selection{p, v, kind, rules}, todo[1:], chosen, finish)
		}
		var mismatch *constraintError
		if err == nil || !errors.As(err, &mismatch) || mismatch.projects != nil && !mismatch.projects[p.ID] {
			return err
		}
		switch {
		case first == nil:
			first = mismatch
		case first.projects != nil && mismatch.projects != nil:
			maps.Copy(first.projects, mismatch.projects)
		default:
			first.projects = nil
		}
	}
	return first
}
