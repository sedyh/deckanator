package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSteamShortcutKeepsGameInputOnInstallAndUpgrade(t *testing.T) {
	dir := t.TempDir()
	const user = "100"
	configDir := filepath.Join(dir, "userdata", user, "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(configDir, "shortcuts.vdf")
	root, shortcuts := newMap(), newMap()
	root.set("shortcuts", shortcuts)
	other := buildShortcut(1, "Other game", "other", "", "", "")
	other.set("AllowDesktopConfig", newInt(1))
	shortcuts.set("0", other)
	id := computeAppID("/usr/bin/flatpak", appName)
	for _, mode := range []string{"new", "upgrade"} {
		if mode == "upgrade" {
			legacy := buildShortcut(id, appName, "/usr/bin/flatpak", "", "", "run "+flatpakAppID)
			legacy.set("AllowDesktopConfig", newInt(1))
			shortcuts.set("1", legacy)
		}
		if err := os.WriteFile(path, writeVDF(root), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := addToShortcuts(dir, user, "/usr/bin/flatpak", "run "+flatpakAppID, "", "", id); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		result := readVDF(data).sub["shortcuts"]
		if len(result.order) != 2 || result.sub["0"].sub["AllowDesktopConfig"].num != 1 {
			t.Fatalf("%s changed another shortcut", mode)
		}
		ours := result.sub[result.order[1]].sub
		if uint32(ours["appid"].num) != id || ours["AllowDesktopConfig"].num != 0 {
			t.Fatalf("%s enabled the desktop layout or changed the shortcut ID", mode)
		}
	}
}

func TestGamepadTemplateRespectsDeviceAndExistingLayout(t *testing.T) {
	dir := t.TempDir()
	const user = "100"
	config := filepath.Join(dir, "steamapps", "common", "Steam Controller Configs", user, "config")
	if err := os.MkdirAll(config, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config", "config.vdf"), []byte(`"SteamDeckRegisteredSerialNumber" "DECK123"`), 0o644); err != nil {
		t.Fatal(err)
	}
	custom := "\"controller_config\"\n{\n\t\"deckanator\"\n\t{\n\t\t\"template\" \"my_layout.vdf\"\n\t}\n}\n"
	for _, device := range []string{"controller_neptune", "controller_ps5"} {
		if err := os.WriteFile(filepath.Join(config, "configset_"+device+".vdf"), []byte(custom), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := selectControllerTemplate(dir, user, 123); err != nil {
			t.Fatal(err)
		}
	}
	for _, device := range []string{"controller_neptune", "DECK123", "controller_ps5"} {
		data, err := os.ReadFile(filepath.Join(config, fmt.Sprintf("configset_%s.vdf", device)))
		if err != nil {
			t.Fatal(err)
		}
		s := string(data)
		switch device {
		case "controller_ps5":
			if s != custom {
				t.Fatal("installer overwrote an external controller layout")
			}
		case "controller_neptune":
			if s != custom {
				t.Fatal("installer replaced the selected Deck layout")
			}
		case "DECK123":
			if strings.Count(s, gamepadTemplate) != 2 || !strings.Contains(s, `"123"`) || !strings.Contains(s, `"deckanator"`) {
				t.Fatal("missing or duplicate Deck shortcut bindings")
			}
		}
	}
}
