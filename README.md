<p>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/readme/logo-dark.png">
    <img src=".github/readme/logo-light.png" alt="Deckanator" height="64">
  </picture>
  <img src="cmd/installer/assets/icon.png" alt="" height="64" align="right">
</p>

The only controller-friendly Minecraft launcher for Steam Deck with modding support.

Choose Vanilla, Fabric, Quilt, or NeoForge in a profile’s **Loader** menu.
For NeoForge, select the Minecraft version and loader build, then choose
**Download**. Deckanator installs the matching Java runtime and applies the
official NeoForge client patches.

![](https://github.com/user-attachments/assets/3d0af53b-c5db-4872-aade-265fac174198)

## Install on Steam Deck

Open a terminal in Desktop Mode (Konsole) and run:

```bash
curl -fsSL https://github.com/sedyh/deckanator/releases/latest/download/install.sh | bash
```

The script will:
1. Download and install the Deckanator Flatpak bundle
2. Download the installer binary and configure Steam integration:
   - Install icon to `~/.local/share/deckanator/`
   - Create `.desktop` entries for launch and uninstall
   - Add Deckanator to Steam with artwork (`shortcuts.vdf`)
   - Copy grid / poster / hero artwork (existing artwork is preserved)
   - Restart Steam automatically

Deckanator will appear in your Steam library after restart.

### Controller layout

The launcher uses **X** for Settings and **Y** for Mods. In Gaming Mode,
the **Gamepad** template passes both sticks and analog triggers through to
Minecraft. Set your in-game actions in Controlify or your controller mod.

For a Steam shortcut created by an older installer, open Deckanator's
**Properties → Controller** in Steam and turn off **Use Desktop Configuration
in Launcher** once. If a custom layout sends mouse clicks on L2/R2, open the
shortcut's **Controller Layout → Templates → Gamepad → Apply Layout**, or
keep your layout and set both triggers' **Analog Output** to their respective
triggers and remove the mouse click bindings. In-app updates preserve your
Steam settings.

To install a specific version:

```bash
curl -fsSL https://github.com/sedyh/deckanator/releases/latest/download/install.sh | bash -s v1.0.0
```

## Uninstall

In Desktop Mode open the "Uninstall Deckanator" entry from the application menu, or run:

```bash
~/.local/share/deckanator/deckanator-installer --uninstall
```

This removes the binary, `.desktop` entries, and the Steam shortcut.

## Update

On Steam Deck, open Settings and select the available update. You can close
Settings during the download and reopen it to see progress. When installation
finishes, select **Restart to finish** and launch Deckanator again from Steam.
The stable channel offers published releases. The beta channel also offers
release candidates. Both download the Flatpak bundle from GitHub Releases.
Development Flatpaks (including SSH builds) offer the newest version on the
selected channel. For older development builds that always show **Up to date**,
download the channel's `deckanator.flatpak` and run
`flatpak install --user --reinstall ./deckanator.flatpak` in the download directory.
If Flatpak reports that this version is already installed while the launcher
still shows a dev build, quit Deckanator and restore the cached copy of the installed release.

```bash
ref=$(flatpak info --user --show-ref io.github.sedyh.Deckanator) &&
origin=$(flatpak info --user --show-origin "$ref") &&
flatpak install --user --no-related --no-pull --reinstall "$origin" "$ref"
```

You can also re-run the install command. It preserves existing Steam artwork.

## Mod dependencies

Open **Mods → Installed → Repair dependencies** to repair an existing profile.
Deckanator keeps compatible builds, downloads missing dependencies and replaces
incompatible files with builds for the profile’s Minecraft version and loader.
If two projects require conflicting builds, the launcher identifies them before
applying changes.

## Steam Artwork

Artwork is embedded in the installer binary from `cmd/installer/assets/`:

| File | Size | Usage |
|------|------|-------|
| `grid.png` | 920x430 | Library horizontal capsule |
| `poster.png` | 600x900 | Library vertical capsule |
| `hero.png` | 1920x620 | Game detail hero banner |
| `logo.png` | 1089x270 | Transparent logo overlaid on the hero |
| `icon.png` | 1024x1024 | Shortcut icon |

Vector masters live in `cmd/installer/assets/svg/`. Replace the PNG files before building the installer to use custom artwork. During install, existing artwork is never overwritten.

## Donate

TON - `UQAtK6y7S4kZNWVssNaoma3oD9WD0st7Nh2KmRRcXCHgaczd`

USDT TRC20 - `TDgzdVPub2tgUSvhhnLHoTagSpyhk7f179`

## Build

The desktop app uses Wails 3. Install the Go version listed in `go.mod` and
Node.js with npm. Linux builds use GTK 3 and WebKitGTK 4.1. On Ubuntu 22.04
the development packages are `libgtk-3-dev` and `libwebkit2gtk-4.1-dev`.

```bash
# macOS (Intel app, macOS 12 or later)
go tool task build:mac

# Linux / Steam Deck
go tool task build:linux

# Local development with live reload
go install -tags gtk3 tool
wails3 dev
```
