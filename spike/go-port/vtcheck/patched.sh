#!/usr/bin/env bash
# Builds vtcheck against github.com/charmbracelet/x/vt with charm-vt.patch applied, the fixes the
# office would carry in its own copy: SCORC (CSI u), no scrollback from a scroll region that
# doesn't start at the top, and a wide character at the last column wrapping like xterm.
#   ./patched.sh <output binary>
set -euo pipefail
cd "$(dirname "$0")"
dir=$(go mod download -json github.com/charmbracelet/x/vt | sed -n 's/.*"Dir": "\(.*\)".*/\1/p')
rm -rf .patched && mkdir -p .patched && cp -r "$dir" .patched/vt && chmod -R u+w .patched/vt
patch -s -d .patched/vt -p1 < charm-vt.patch
cp go.mod .patched/go.mod && cp go.sum .patched/go.sum
echo 'replace github.com/charmbracelet/x/vt => ./.patched/vt' >> .patched/go.mod
go build -modfile .patched/go.mod -o "$1" .
