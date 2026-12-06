# Build assets

The root Taskfile builds the frontend and generates the Wails 3 bindings before
compiling the launcher. Desktop binaries and the macOS app go in `build/bin/`.

- `darwin/Info.plist` sets the macOS bundle identifier and executable. The app icon comes from `appicon.png`, and `dmg/` contains the release DMG background.
- `windows/` holds the executable icon, manifest, version information and NSIS installer. `go tool task build:windows:exe` builds the release executable. `go tool task build:windows` also builds the installer and requires `makensis` on PATH.
- `flatpak/` packages the Linux executable for Steam Deck. Published launchers look for the GitHub release asset `deckanator.flatpak` and install it over `io.github.sedyh.Deckanator`.
- `deck/` contains the on-device development build scripts.
