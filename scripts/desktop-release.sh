#!/usr/bin/env bash
# Builds the desktop app for one platform as a release carries it, with the office built in, into
# dist/release (make desktop-release runs it; so does the release workflow, once per platform):
#
#   scripts/desktop-release.sh <os> <arch> <office binary for that os/arch>
#
# What it makes, by platform (the hive-deck-desktop-* archive is what the app updates from):
#   darwin   hive-deck-desktop-darwin-<arch>.zip (Hive Deck.app) and Hive-Deck-darwin-<arch>.dmg
#   linux    hive-deck-desktop-linux-<arch>.tar.gz (one binary, hive-deck-desktop)
#   windows  hive-deck-desktop-windows-<arch>.zip (hive-deck-desktop.exe) and
#            Hive-Deck-Setup-windows-<arch>.exe (an installer, when makensis is there)
#
# macOS and Linux need a C compiler and build on their own OS (macOS builds both arches); Windows
# needs none and builds anywhere. The app is ad-hoc signed on macOS, not notarized.
set -euo pipefail

os="${1:?os}" arch="${2:?arch}" office="${3:?office binary}"
root="$(cd "$(dirname "$0")/.." && pwd)"
# A release passes its tag's version; otherwise the app takes package.json's.
version="${HIVE_DECK_VERSION:-$(sed -n 's/^  "version": "\(.*\)",$/\1/p' "$root/package.json")}"
out="$root/dist/release"
work="$(mktemp -d)"
trap 'rm -rf "$work" "$root/desktop/bundle/agent-office"' EXIT
mkdir -p "$out"

[ -f "$office" ] || { echo "no office binary at $office" >&2; exit 1; }
cp "$office" "$root/desktop/bundle/agent-office"

ldflags="-s -w -X github.com/kritnambutt/hive-deck/internal/version.Version=$version"
exe=hive-deck-desktop
cgo=1
case "$os" in
  windows)
    ldflags="$ldflags -H windowsgui"; exe=hive-deck-desktop.exe; cgo=0
    case "$arch" in
      amd64) machine=x64 ;;
      arm64) machine=arm64 ;;
      *) echo "unsupported Windows architecture: $arch" >&2; exit 1 ;;
    esac
    # Go links the architecture-specific COFF resource into the executable (Explorer and shortcuts).
    resource="$root/desktop/hivedeck_windows_$arch.syso"
    trap 'rm -rf "$work"; rm -f "$root/desktop/bundle/agent-office" "$resource"' EXIT
    echo '1 ICON "icons/HiveDeck.ico"' >"$work/icon.rc"
    (cd "$root/desktop" && llvm-rc /no-preprocess /fo "$work/icon.res" "$work/icon.rc")
    llvm-cvtres /machine:"$machine" /timestamp:0 /out:"$resource" "$work/icon.res"
    ;;
esac
echo "  desktop $os/$arch $version"
(cd "$root/desktop" && CGO_ENABLED=$cgo GOOS=$os GOARCH=$arch go build -tags bundled -trimpath -ldflags "$ldflags" -o "$work/$exe" .)

name="hive-deck-desktop-$os-$arch"
case "$os" in
  darwin)
    app="$work/Hive Deck.app"
    mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
    mv "$work/$exe" "$app/Contents/MacOS/$exe"
    cp "$root/desktop/icons/HiveDeck.icns" "$app/Contents/Resources/"
    cat >"$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>Hive Deck</string>
  <key>CFBundleDisplayName</key><string>Hive Deck</string>
  <key>CFBundleIdentifier</key><string>com.github.kritnambutt.hive-deck</string>
  <key>CFBundleExecutable</key><string>$exe</string>
  <key>CFBundleIconFile</key><string>HiveDeck.icns</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$version</string>
  <key>CFBundleVersion</key><string>$version</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSMicrophoneUsageDescription</key><string>Hive Deck listens while you dictate a task with the microphone button.</string>
  <key>NSSpeechRecognitionUsageDescription</key><string>Hive Deck turns what you dictate into text.</string>
</dict>
</plist>
EOF
    codesign --force --deep --sign - "$app"
    rm -f "$out/$name.zip"
    (cd "$work" && ditto -c -k --keepParent "Hive Deck.app" "$out/$name.zip")
    mkdir "$work/dmg"
    mv "$app" "$work/dmg/"
    ln -s /Applications "$work/dmg/Applications"
    hdiutil create -quiet -volname "Hive Deck" -srcfolder "$work/dmg" -ov -format UDZO "$out/Hive-Deck-darwin-$arch.dmg"
    ;;
  linux)
    tar -czf "$out/$name.tar.gz" -C "$work" "$exe"
    ;;
  windows)
    rm -f "$out/$name.zip"
    (cd "$work" && zip -q "$out/$name.zip" "$exe")
    if command -v makensis >/dev/null 2>&1; then
      makensis -V2 -DVERSION="$version" -DEXE="$work/$exe" -DOUT="$out/Hive-Deck-Setup-windows-$arch.exe" "$root/desktop/installer.nsi"
    else
      echo "  no makensis: skipped the Windows installer" >&2
    fi
    ;;
  *) echo "no desktop app for $os" >&2; exit 1 ;;
esac
