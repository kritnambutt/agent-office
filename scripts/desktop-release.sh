#!/usr/bin/env bash
# Builds the desktop app for one platform as a release carries it, with the office built in, into
# dist/release (make desktop-release runs it; so does the release workflow, once per platform):
#
#   scripts/desktop-release.sh <os> <arch> <office binary for that os/arch>
#
# What it makes, by platform (the agent-office-desktop-* archive is what the app updates from):
#   darwin   agent-office-desktop-darwin-<arch>.zip (Agent Office.app) and Agent-Office-darwin-<arch>.dmg
#   linux    agent-office-desktop-linux-<arch>.tar.gz (one binary, agent-office-desktop)
#   windows  agent-office-desktop-windows-<arch>.zip (agent-office-desktop.exe) and
#            Agent-Office-Setup-windows-<arch>.exe (an installer, when makensis is there)
#
# macOS and Linux need a C compiler and build on their own OS (macOS builds both arches); Windows
# needs none and builds anywhere. The app is ad-hoc signed on macOS, not notarized.
set -euo pipefail

os="${1:?os}" arch="${2:?arch}" office="${3:?office binary}"
root="$(cd "$(dirname "$0")/.." && pwd)"
version="$(sed -n 's/^  "version": "\(.*\)",$/\1/p' "$root/package.json")"
out="$root/dist/release"
work="$(mktemp -d)"
trap 'rm -rf "$work" "$root/desktop/bundle/agent-office"' EXIT
mkdir -p "$out"

[ -f "$office" ] || { echo "no office binary at $office" >&2; exit 1; }
cp "$office" "$root/desktop/bundle/agent-office"

ldflags="-s -w -X github.com/kritnambutt/agent-office/internal/version.Version=$version"
exe=agent-office-desktop
cgo=1
case "$os" in
  windows) ldflags="$ldflags -H windowsgui"; exe=agent-office-desktop.exe; cgo=0 ;;
esac
echo "  desktop $os/$arch $version"
(cd "$root/desktop" && CGO_ENABLED=$cgo GOOS=$os GOARCH=$arch go build -tags bundled -trimpath -ldflags "$ldflags" -o "$work/$exe" .)

name="agent-office-desktop-$os-$arch"
case "$os" in
  darwin)
    app="$work/Agent Office.app"
    mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
    mv "$work/$exe" "$app/Contents/MacOS/$exe"
    cat >"$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>Agent Office</string>
  <key>CFBundleDisplayName</key><string>Agent Office</string>
  <key>CFBundleIdentifier</key><string>com.github.kritnambutt.agent-office</string>
  <key>CFBundleExecutable</key><string>$exe</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$version</string>
  <key>CFBundleVersion</key><string>$version</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
EOF
    codesign --force --deep --sign - "$app"
    rm -f "$out/$name.zip"
    (cd "$work" && ditto -c -k --keepParent "Agent Office.app" "$out/$name.zip")
    mkdir "$work/dmg"
    mv "$app" "$work/dmg/"
    ln -s /Applications "$work/dmg/Applications"
    hdiutil create -quiet -volname "Agent Office" -srcfolder "$work/dmg" -ov -format UDZO "$out/Agent-Office-darwin-$arch.dmg"
    ;;
  linux)
    tar -czf "$out/$name.tar.gz" -C "$work" "$exe"
    ;;
  windows)
    rm -f "$out/$name.zip"
    (cd "$work" && zip -q "$out/$name.zip" "$exe")
    if command -v makensis >/dev/null 2>&1; then
      makensis -V2 -DVERSION="$version" -DEXE="$work/$exe" -DOUT="$out/Agent-Office-Setup-windows-$arch.exe" "$root/desktop/installer.nsi"
    else
      echo "  no makensis: skipped the Windows installer" >&2
    fi
    ;;
  *) echo "no desktop app for $os" >&2; exit 1 ;;
esac
