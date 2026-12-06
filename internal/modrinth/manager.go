package modrinth

import (
	"fmt"
	"os"
	"path/filepath"

	"strings"
)

// Global Packs loads datapacks from a global folder for every world,
// including at world creation, which makes worldgen datapacks work
// without the restart-after-creating-a-world dance. When it is
// available for the profile's (loader, game version) it is installed
// alongside the first datapack and takes over pack distribution.
const (
	managerID = "NRLPy2mk"
	// The game-dir folder Global Packs loads required datapacks from.
	managerDataDir = "global_packs/required_data"
)

// ManagerStatus describes the datapack manager mod for a profile.
type ManagerStatus struct {
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Available bool   `json:"available"`
}

// DatapackManagerStatus reports whether the manager mod is installed in
// the profile and whether a build exists for (loader, mcVersion).
func DatapackManagerStatus(profileID, loader, mcVersion string) ManagerStatus {
	st := ManagerStatus{Name: "Global Packs"}
	if loader == "" || loader == loaderVanilla {
		return st
	}
	unlock, err := lockProfile(profileID)
	if err != nil {
		return st
	}
	st.Installed = isManagerInstalled(profileID, managerID)
	unlock()
	if st.Installed {
		st.Available = true
		return st
	}
	vers, err := Versions(managerID, mcVersion, typeMod, loader)
	st.Available = err == nil && len(vers) > 0
	return st
}

func isManagerInstalled(profileID, projectID string) bool {
	mods, err := readInstalled(profileID)
	if err != nil {
		return false
	}
	for _, m := range mods {
		if m.ProjectID == projectID {
			return true
		}
	}
	return false
}

// SyncDatapacks distributes the profile's data and resource packs to
// wherever the game will pick them up. With the manager mod installed
// everything goes to its global folders (stale per-world datapack
// copies and options.txt entries are cleaned up so packs don't double
// load); without it datapacks are mirrored into every world and
// resource packs are enabled through options.txt.
func SyncDatapacks(profileID string) {
	unlock, err := lockProfile(profileID)
	if err != nil {
		return
	}
	defer unlock()
	syncDatapacks(profileID)
}

func syncDatapacks(profileID string) {
	if isManagerInstalled(profileID, managerID) {
		syncManagerPacks(profileID)
		return
	}
	syncWorldDatapacks(profileID)
	enableResourcePacksInOptions(profileID, trackedResourcePacks(profileID))
}

func syncManagerPacks(profileID string) {
	dir := profileDir(profileID)
	mirrorZips(
		filepath.Join(dir, "datapacks"),
		filepath.Join(dir, managerDataDir),
		func(name string) {
			// Migration: copies previously synced into worlds would
			// load twice next to the manager's global copy.
			removeFromWorlds(profileID, name)
		},
	)
	mirrorZips(
		filepath.Join(dir, "resourcepacks"),
		filepath.Join(dir, managerResourcesDir),
		func(name string) {
			// Same for packs previously enabled through options.txt.
			disableResourcePackInOptions(profileID, name)
		},
	)
}

func mirrorZips(src, dst string, migrated func(name string)) {
	packs, err := os.ReadDir(src)
	if err != nil || len(packs) == 0 {
		return
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return
	}
	for _, p := range packs {
		if p.IsDir() || !strings.HasSuffix(strings.ToLower(p.Name()), extZip) {
			continue
		}
		if err := copyIfDiffers(filepath.Join(src, p.Name()), filepath.Join(dst, p.Name())); err != nil {
			fmt.Printf("[mods] pack sync %s: %v\n", p.Name(), err)
			continue
		}
		migrated(p.Name())
	}
}

func removeFromManagerDir(profileID, filename string) {
	_ = os.Remove(filepath.Join(profileDir(profileID), managerDataDir, filename))
}
