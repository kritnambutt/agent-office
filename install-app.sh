#!/usr/bin/env bash
# Install the Hive Deck desktop app on macOS from the terminal, so macOS opens it straight away:
#
#   curl -fsSL https://raw.githubusercontent.com/kritnambutt/hive-deck/main/install-app.sh | bash
#
# The app isn't notarized yet. A browser marks what it downloads as quarantined, and macOS then
# refuses to open an app it can't check with Apple ("Apple could not verify…"). curl doesn't mark
# anything, so an app installed this way opens like any other. It is still checked against the
# release's SHA256SUMS before it's installed.
#
# It installs Hive Deck.app into /Applications (or ~/Applications when /Applications isn't writable),
# replacing an older copy, and opens it. Run it again to reinstall; the app updates itself after that.
# Already installed from the .dmg and macOS won't open it? Run this, or:
#
#   xattr -dr com.apple.quarantine "/Applications/Hive Deck.app"
#
# Environment:
#   HIVE_DECK_VERSION   install this release (a tag like v0.0.2) instead of the newest
#   HIVE_DECK_APP_DIR   install into this folder instead of /Applications
#   HIVE_DECK_NO_OPEN   1: install, but don't open the app
#   HIVE_DECK_APP_ZIP   install this app archive (a local hive-deck-desktop-darwin-*.zip) instead of downloading one
set -euo pipefail

REPO="kritnambutt/hive-deck"
APP="Hive Deck.app"
STAGE=""

if [ -t 2 ]; then CYAN=$'\033[1;36m' YELLOW=$'\033[1;33m' RED=$'\033[1;31m' RESET=$'\033[0m'
else CYAN="" YELLOW="" RED="" RESET=""; fi
step() { printf '%s==>%s %s\n' "$CYAN" "$RESET" "$*" >&2; }
warn() { printf '%swarning:%s %s\n' "$YELLOW" "$RESET" "$*" >&2; }
die() { printf '%shive-deck:%s %s\n' "$RED" "$RESET" "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

cleanup() {
  if [ -n "$STAGE" ] && [ -d "$STAGE" ]; then rm -rf "$STAGE"; fi
}

# Apple silicon or Intel. A terminal running under Rosetta says x86_64, so ask the kernel too.
mac_arch() {
  case "$(uname -m)" in
    arm64 | aarch64) echo arm64 ;;
    x86_64)
      if [ "$(sysctl -in sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then echo arm64; else echo amd64; fi ;;
    *) die "there's no Hive Deck app for $(uname -m)." ;;
  esac
}

# The newest release's tag, from where github.com/<repo>/releases/latest redirects (no API rate limit).
latest_tag() {
  local url
  url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest" 2>/dev/null)" || return 0
  case "$url" in
    */releases/tag/*) printf '%s' "${url##*/releases/tag/}" ;;
  esac
}

sha256() {
  if have shasum; then shasum -a 256 "$1" | awk '{print $1}'; else sha256sum "$1" | awk '{print $1}'; fi
}

# Where the app goes: /Applications when this user can write to it (an admin can), else ~/Applications.
app_dir() {
  if [ -n "${HIVE_DECK_APP_DIR:-}" ]; then printf '%s' "$HIVE_DECK_APP_DIR"
  elif [ -w /Applications ]; then printf '/Applications'
  else printf '%s/Applications' "$HOME"; fi
}

main() {
  trap cleanup EXIT
  [ "$(uname -s)" = Darwin ] || die "this installs the macOS app. On Linux or Windows, see https://github.com/$REPO#download-the-app"
  have ditto || die "this needs ditto (part of macOS)."
  local arch asset zip dir dest tag=""
  arch="$(mac_arch)"
  asset="hive-deck-desktop-darwin-$arch.zip"
  STAGE="$(mktemp -d "${TMPDIR:-/tmp}/hive-deck-app.XXXXXX")"
  zip="$STAGE/$asset"

  if [ -n "${HIVE_DECK_APP_ZIP:-}" ]; then
    [ -f "$HIVE_DECK_APP_ZIP" ] || die "no such file: $HIVE_DECK_APP_ZIP"
    cp "$HIVE_DECK_APP_ZIP" "$zip"
  else
    have curl || die "this needs curl."
    if [ -n "${HIVE_DECK_VERSION:-}" ]; then tag="v${HIVE_DECK_VERSION#v}"; else tag="$(latest_tag)"; fi
    [ -n "$tag" ] || die "couldn't find the latest release at https://github.com/$REPO/releases"
    [[ "$tag" =~ ^v[0-9][0-9A-Za-z._+-]*$ ]] || die "not a release version: $tag"
    local base="https://github.com/$REPO/releases/download/$tag"
    step "Downloading Hive Deck $tag for macOS ($arch)"
    curl -fSL --progress-bar -o "$zip" "$base/$asset" ||
      die "couldn't download $asset from release $tag (is that a release of https://github.com/$REPO/releases ?)"
    curl -fsSL -o "$STAGE/SHA256SUMS" "$base/SHA256SUMS" || die "couldn't download the release's SHA256SUMS"
    local want got
    want="$(awk -v f="$asset" '$2 == f || $2 == "*" f {print $1}' "$STAGE/SHA256SUMS")"
    [ -n "$want" ] || die "SHA256SUMS of $tag doesn't list $asset"
    got="$(sha256 "$zip")"
    [ "$want" = "$got" ] || die "$asset doesn't match the release's SHA256SUMS (got $got); nothing was installed"
  fi

  mkdir -p "$STAGE/app"
  ditto -x -k "$zip" "$STAGE/app" || die "that isn't an app archive"
  [ -d "$STAGE/app/$APP/Contents/MacOS" ] || die "that archive doesn't contain $APP"
  # curl adds no quarantine mark, but an archive copied in from a browser download would carry one.
  xattr -dr com.apple.quarantine "$STAGE/app/$APP" 2>/dev/null || true

  dir="$(app_dir)"
  dest="$dir/$APP"
  mkdir -p "$dir" || die "can't create $dir"
  [ -w "$dir" ] || die "can't write to $dir (set HIVE_DECK_APP_DIR to install somewhere else)"
  step "Installing $APP into $dir"
  # Move the new copy beside the old one first, then swap, so a failure never leaves no app at all.
  rm -rf "$dir/.$APP.new" "$dir/.$APP.old"
  ditto "$STAGE/app/$APP" "$dir/.$APP.new"
  if [ -e "$dest" ]; then mv "$dest" "$dir/.$APP.old"; fi
  mv "$dir/.$APP.new" "$dest"
  rm -rf "$dir/.$APP.old"
  xattr -dr com.apple.quarantine "$dest" 2>/dev/null || true

  if have pgrep && pgrep -f "$APP/Contents/MacOS/" >/dev/null 2>&1; then
    warn "Hive Deck is open. Quit it and open it again to use the version just installed."
  elif [ "${HIVE_DECK_NO_OPEN:-}" != 1 ]; then
    step "Opening Hive Deck"
    open "$dest" || warn "couldn't open it; open $dest from Finder"
  fi
  step "Hive Deck${tag:+ $tag} is installed in $dir. It updates itself from now on."
}

main "$@"
