#!/bin/sh
set -eu

app=$1
bundle=$2
scratch=$(mktemp -d "$(dirname "$bundle")/dev-update.XXXXXXXX")
replacement=
cleanup() {
    if [ -n "$replacement" ]; then
        rm -f -- "$replacement"
    fi
    rm -rf -- "$scratch"
}
trap cleanup EXIT

# Read the exact release ref, commit and files from a private installation.
staged_flatpak() {
    FLATPAK_USER_DIR="$scratch/flatpak" flatpak "$@"
}
staged_flatpak install --user --noninteractive --no-related --no-deps "$bundle"
ref=$(staged_flatpak info --user --show-ref "$app")
release=$(staged_flatpak info --user --show-commit "$ref")
installed=$(flatpak info --user --show-commit --show-location "$ref" 2>/dev/null) || installed=

if [ "${installed%% *}" = "$release" ]; then
    # SSH deployment changes only this executable. Redeploying a running
    # copy of the same commit leaves old Flatpak unable to update it again.
    source=$(staged_flatpak info --user --show-location "$ref")/files/bin/Deckanator
    target="${installed#* }/files/bin/Deckanator"
    replacement=$(mktemp "$(dirname "$target")/.Deckanator.XXXXXXXX")
    install -m 755 -- "$source" "$replacement"
    mv -fT -- "$replacement" "$target"
    replacement=
else
    flatpak install --user --noninteractive --no-related --or-update "$bundle"
fi

if [ "$(flatpak info --user --show-commit "$ref")" != "$release" ]; then
    echo "The installed Flatpak changed during the update." >&2
    exit 1
fi
