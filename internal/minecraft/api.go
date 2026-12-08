package minecraft

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"deckanator/internal/request"
)

// versionListTTL is how long version lists (Mojang manifest, loader and
// game version lists) are served from cache before re-fetching.
const versionListTTL = time.Hour

const manifestURL = "https://launchermeta.mojang.com/mc/game/version_manifest_v2.json"

// loaderEndpoints describes the meta API of a fabric-like loader (Quilt
// deliberately mirrors Fabric's API and profile JSON format).
type loaderEndpoints struct {
	loadersByGame string
	game          string
	profile       string
}

var fabricLike = map[string]loaderEndpoints{
	"fabric": {
		loadersByGame: "https://meta.fabricmc.net/v2/versions/loader/%s",
		game:          "https://meta.fabricmc.net/v2/versions/game",
		profile:       "https://meta.fabricmc.net/v2/versions/loader/%s/%s/profile/json",
	},
	"quilt": {
		loadersByGame: "https://meta.quiltmc.org/v3/versions/loader/%s",
		game:          "https://meta.quiltmc.org/v3/versions/game",
		profile:       "https://meta.quiltmc.org/v3/versions/loader/%s/%s/profile/json",
	},
}

// IsFabricLike reports whether loader uses a Fabric-style meta API and
// launch profile.
func IsFabricLike(loader string) bool {
	_, ok := fabricLike[loader]
	return ok
}

// HasLoaderVersion reports whether this loader installs a child game manifest.
func HasLoaderVersion(loader string) bool {
	return IsFabricLike(loader) || loader == NeoForge
}

// FetchVanillaVersions returns only "release" versions from Mojang's
// manifest, preserving manifest order (newest first).
func FetchVanillaVersions() ([]VersionEntry, error) {
	m, err := fetchManifest(context.Background())
	if err != nil {
		return nil, err
	}
	releases := make([]VersionEntry, 0, len(m.Versions))
	for _, v := range m.Versions {
		if v.Type == "release" {
			releases = append(releases, v)
		}
	}
	return releases, nil
}

// FetchLoaderGameVersions returns stable game versions supported by the
// selected loader.
func FetchLoaderGameVersions(loader string) ([]string, error) {
	if loader == NeoForge {
		index, err := neoForgeIndex()
		if err != nil {
			return nil, err
		}
		games := make([]string, 0)
		seen := make(map[string]bool)
		for _, build := range index {
			if game := build.game(); game != "" && !seen[game] {
				seen[game] = true
				games = append(games, game)
			}
		}
		return games, nil
	}
	ep, ok := fabricLike[loader]
	if !ok {
		return nil, fmt.Errorf("unsupported loader %q", loader)
	}
	var raw []struct {
		Version string `json:"version"`
		Stable  bool   `json:"stable"`
	}
	if err := request.CachedJSON(ep.game, &raw, versionListTTL); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		if v.Stable {
			out = append(out, v.Version)
		}
	}
	return out, nil
}

// FetchLoaderVersions lists compatible builds, with the newest stable first.
func FetchLoaderVersions(loader, mcVersion string) ([]LoaderVersion, error) {
	if loader == NeoForge {
		index, err := neoForgeIndex()
		if err != nil {
			return nil, err
		}
		var versions []LoaderVersion
		for _, build := range index {
			if build.game() == mcVersion && mcVersion != "" {
				versions = append(versions, LoaderVersion{Version: build.Version, Stable: !isPrerelease(build.Version)})
			}
		}
		return sortLoaderVersions(versions), nil
	}
	ep, ok := fabricLike[loader]
	if !ok {
		return nil, fmt.Errorf("unsupported loader %q", loader)
	}
	var entries []struct {
		Loader LoaderVersion `json:"loader"`
	}
	if err := request.CachedJSON(fmt.Sprintf(ep.loadersByGame, mcVersion), &entries, versionListTTL); err != nil {
		return nil, err
	}
	all := make([]LoaderVersion, len(entries))
	for i, e := range entries {
		all[i] = e.Loader
	}
	return sortLoaderVersions(all), nil
}

func sortLoaderVersions(all []LoaderVersion) []LoaderVersion {
	// Meta servers return loader lists in no guaranteed order (Quilt's
	// per-game list is effectively shuffled): sort newest-first ourselves
	// so [0] is genuinely the latest.
	sort.SliceStable(all, func(i, j int) bool {
		return versionLess(all[j].Version, all[i].Version)
	})
	// Stable versions first (newest stable becomes the default pick),
	// pre-releases after them: Quilt ships support for new game versions
	// in betas, so hiding them entirely can leave no working loader.
	stable := make([]LoaderVersion, 0, len(all))
	pre := make([]LoaderVersion, 0, len(all))
	for _, v := range all {
		if isPrerelease(v.Version) {
			pre = append(pre, v)
		} else {
			stable = append(stable, v)
		}
	}
	return append(stable, pre...)
}

func parseVersion(v string) ([]int, string) {
	base, pre, _ := strings.Cut(v, "-")
	parts := strings.Split(base, ".")
	nums := make([]int, len(parts))
	for i, p := range parts {
		nums[i], _ = strconv.Atoi(p)
	}
	return nums, pre
}

// versionLess reports whether a is older than b. Numeric components are
// compared position-wise; equal cores rank releases above pre-releases.
func versionLess(a, b string) bool {
	an, ap := parseVersion(a)
	bn, bp := parseVersion(b)
	for i := 0; i < len(an) || i < len(bn); i++ {
		av, bv := 0, 0
		if i < len(an) {
			av = an[i]
		}
		if i < len(bn) {
			bv = bn[i]
		}
		if av != bv {
			return av < bv
		}
	}
	if (ap == "") != (bp == "") {
		return ap != ""
	}
	return ap < bp
}

func isPrerelease(version string) bool {
	for _, marker := range []string{"-beta", "-pre", "-rc", "-alpha"} {
		if strings.Contains(version, marker) {
			return true
		}
	}
	return false
}

func fetchManifest(ctx context.Context) (*VersionManifest, error) {
	var m VersionManifest
	if err := request.CachedJSONContext(ctx, manifestURL, &m, versionListTTL); err != nil {
		return nil, err
	}
	return &m, nil
}

func fetchVersionDetails(ctx context.Context, url string) (*VersionDetails, error) {
	var d VersionDetails
	if err := request.JSONContext(ctx, url, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

func fetchLoaderProfile(ctx context.Context, loader, mcVersion, loaderVersion string) (*LoaderProfile, error) {
	ep, ok := fabricLike[loader]
	if !ok {
		return nil, fmt.Errorf("unsupported loader %q", loader)
	}
	var p LoaderProfile
	if err := request.JSONContext(ctx, fmt.Sprintf(ep.profile, mcVersion, loaderVersion), &p); err != nil {
		return nil, err
	}
	return &p, nil
}
