package modrinth

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Target is the game and loader selected in the profile.
type Target struct {
	Game, Loader, LoaderVersion string
}

type catalog struct {
	ctx  context.Context
	base string
}

func (c catalog) get(path string, params url.Values, out any) error {
	req, err := http.NewRequestWithContext(c.ctx, http.MethodGet, c.base+path+"?"+params.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "sedyh/deckanator (https://github.com/sedyh/deckanator)")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case http.StatusNotFound:
		return fmt.Errorf("%s: %w", path, fs.ErrNotExist)
	case http.StatusOK:
		return json.NewDecoder(response.Body).Decode(out)
	default:
		return fmt.Errorf("request to Modrinth %s returned HTTP %d", path, response.StatusCode)
	}
}

func jsonParam(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

// Search uses one OR group for the enabled loaders and pack formats, including
// mixed searches. The exact build is checked separately when a row is opened.
func Search(query, game, loader, sortBy string, offset int, mods, data, resources bool) (SearchResponse, error) {
	return (catalog{context.Background(), apiBase}).search(query, game, loader, sortBy, offset, mods, data, resources)
}

func (c catalog) search(query, game, loader, sortBy string, offset int, mods, data, resources bool) (SearchResponse, error) {
	empty := SearchResponse{Hits: []Result{}}
	var kinds, formats []string
	if mods && loader != loaderVanilla {
		kinds = append(kinds, "project_type:mod")
		for _, l := range (Target{Loader: loader}).formats(typeMod) {
			formats = append(formats, "categories:"+l)
		}
	}
	if data {
		kinds = append(kinds, "project_type:datapack")
		formats = append(formats, "categories:datapack", "project_type:datapack")
	}
	if resources {
		kinds = append(kinds, "project_type:resourcepack")
		formats = append(formats, "project_type:resourcepack")
	}
	if len(kinds) == 0 {
		return empty, nil
	}
	facets := [][]string{kinds}
	if len(formats) > 0 {
		facets = append(facets, formats)
	}
	if game != "" {
		facets = append(facets, []string{"versions:" + game})
	}
	if sortBy == "" {
		sortBy = "downloads"
		if query != "" {
			sortBy = "relevance"
		}
	}
	params := url.Values{"query": {query}, "index": {sortBy}, "facets": {jsonParam(facets)}, "limit": {"20"}, "offset": {strconv.Itoa(offset)}}
	err := c.get("/search", params, &empty)
	return empty, err
}

func (t Target) formats(kind string) []string {
	switch kind {
	case typeDatapack:
		return []string{typeDatapack}
	case typeResourcepack:
		return []string{minecraftID}
	default:
		if t.Loader == loaderQuilt {
			return []string{loaderQuilt, loaderFabric}
		}
		return []string{t.Loader}
	}
}

func (t Target) file(v Version, kind string) *File {
	if v.ID == "" || !slices.Contains(v.GameVersions, t.Game) {
		return nil
	}
	formats := t.formats(kind)
	if !slices.ContainsFunc(v.Loaders, func(l string) bool { return slices.Contains(formats, l) }) {
		return nil
	}
	ext := ".jar"
	if kind == typeDatapack || kind == typeResourcepack {
		ext = extZip
	}
	var first *File
	for i := range v.Files {
		f := &v.Files[i]
		if f.FileType != "" || !strings.EqualFold(filepath.Ext(f.Filename), ext) {
			continue
		}
		if f.Primary {
			return f
		}
		if first == nil {
			first = f
		}
	}
	return first
}

type projectInfo struct {
	ID, Title, Description string
	ProjectType            string   `json:"project_type"`
	IconURL                string   `json:"icon_url"`
	Loaders                []string `json:"loaders"`
}

func (c catalog) project(id string) (p projectInfo, err error) {
	err = c.get("/project/"+url.PathEscape(id), nil, &p)
	return
}

func (c catalog) version(id string) (v Version, err error) {
	err = c.get("/version/"+url.PathEscape(id), nil, &v)
	if err == nil && (v.ID != id || v.ProjectID == "") {
		err = fmt.Errorf("invalid Modrinth version %s", id)
	}
	return
}

func (c catalog) versions(project, game string, formats []string) ([]Version, error) {
	params := url.Values{"game_versions": {jsonParam([]string{game})}}
	if len(formats) > 0 {
		params.Set("loaders", jsonParam(formats))
	}
	var vs []Version
	err := c.get("/project/"+url.PathEscape(project)+"/version", params, &vs)
	return vs, err
}

func (c catalog) matching(id, kind string, t Target) ([]Version, error) {
	vs, err := c.versions(id, t.Game, t.formats(kind))
	return slices.DeleteFunc(vs, func(v Version) bool { return v.ProjectID != id || t.file(v, kind) == nil }), err
}

// Versions returns only installable files for this game and format.
func Versions(projectID, game, kind, loader string) ([]Version, error) {
	return (catalog{context.Background(), apiBase}).matching(projectID, kind, Target{Game: game, Loader: loader})
}

func formatName(name string) string {
	switch name {
	case loaderFabric:
		return "Fabric"
	case loaderQuilt:
		return "Quilt"
	case "forge":
		return "Forge"
	case loaderNeoForge:
		return "NeoForge"
	case minecraftID:
		return "Minecraft"
	default:
		return name
	}
}

func formatNames(names []string) string {
	display := make([]string, 0, len(names))
	for _, name := range names {
		display = append(display, formatName(name))
	}
	return strings.Join(display, ", ")
}

// Choices includes the actual platforms published for this game if none fit.
type Choices struct {
	Versions []Version `json:"versions"`
	Reason   string    `json:"reason"`
}

func (c catalog) choices(id, kind string, t Target) (Choices, error) {
	out := Choices{Versions: []Version{}}
	if t.Game == "" {
		out.Reason = "Select a Minecraft version for this profile."
		return out, nil
	}
	vs, err := c.versions(id, t.Game, nil)
	if err != nil {
		return out, err
	}
	var formats []string
	for _, v := range vs {
		if v.ProjectID != id || !slices.Contains(v.GameVersions, t.Game) {
			continue
		}
		if t.file(v, kind) != nil {
			out.Versions = append(out.Versions, v)
		}
		for _, f := range v.Loaders {
			if !slices.Contains(formats, f) {
				formats = append(formats, f)
			}
		}
	}
	if len(out.Versions) == 0 {
		out.Reason = fmt.Sprintf("No %s build for Minecraft %s.", formatNames(t.formats(kind)), t.Game)
		if len(formats) > 0 {
			slices.Sort(formats)
			out.Reason += " Published for " + formatNames(formats) + "."
		}
	}
	return out, nil
}

// VersionChoices lists builds and explains an empty result in the mod browser.
func VersionChoices(ctx context.Context, id, game, kind, loader string) (Choices, error) {
	return (catalog{ctx, apiBase}).choices(id, kind, Target{Game: game, Loader: loader})
}
