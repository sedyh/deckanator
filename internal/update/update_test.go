package update

import (
	"os"
	"slices"
	"testing"
)

func TestReleaseForBuild(t *testing.T) {
	const stable, beta = "v0.4.84", "v0.4.85-rc.10"
	rels := []release{
		{TagName: "v0.4.85-rc.2", Prerelease: true},
		{TagName: stable},
		{TagName: "dev-5c0d2d1"},
		{TagName: beta, Prerelease: true},
		{TagName: "v0.4.83"},
	}
	for _, tt := range []struct {
		current, channel, want string
		offer                  bool
	}{
		{"dev-5c0d2d1", "beta", beta, true},
		{"dev-5c0d2d1", "", stable, true},
		{"5c0d2d1", "beta", beta, true},
		{"dev", "", stable, true},
		{"v0.4.83", "", stable, true},
		{stable, "", stable, false},
		{stable, "beta", beta, true},
		{"v0.4.85-rc.2", "beta", beta, true},
		{beta, "beta", beta, false},
		{beta, "", stable, false},
		{"v0.4.85", "beta", beta, false},
		{"unknown", "beta", beta, false},
	} {
		t.Run(tt.current+"/"+tt.channel, func(t *testing.T) {
			tag, offer := releaseForBuild(tt.current, tt.channel, rels)
			if tag != tt.want || offer != tt.offer {
				t.Fatalf("got (%q, %t), want (%q, %t)", tag, offer, tt.want, tt.offer)
			}
		})
	}
	if tag, offer := releaseForBuild("dev", "", rels[:1]); tag != "" || offer {
		t.Fatalf("stable channel offered a prerelease: (%q, %t)", tag, offer)
	}
}

func TestFlatpakInstallMode(t *testing.T) {
	t.Setenv("FLATPAK_ID", "io.github.sedyh.Deckanator")
	const path = "/home/deck/update/deckanator.flatpak"
	for _, tt := range []struct{ current, mode string }{
		{"dev-5c0d2d1", "--reinstall"},
		{"5c0d2d1", "--reinstall"},
		{"dev", "--reinstall"},
		{"v0.4.84", "--or-update"},
		{"v0.4.85-rc.4", "--or-update"},
	} {
		args := installCommand(tt.current, path).Args
		want := []string{"flatpak-spawn", "--host", "--env=LC_ALL=C", "flatpak", "install", "--user", "--noninteractive", "--no-related", tt.mode, path}
		if !slices.Equal(args, want) {
			t.Errorf("%s: got %q, want %q", tt.current, args, want)
		}
	}
}

// The Flatpak CI job runs this inside a deployment with an SSH-style binary swap.
func TestReinstallDevelopmentFlatpak(t *testing.T) {
	bundle := os.Getenv("DECKANATOR_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("requires a Flatpak fixture")
	}
	if err := installBundle("dev-5c0d2d1", bundle); err != nil {
		t.Fatal(err)
	}
}
