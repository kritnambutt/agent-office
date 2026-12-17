#!/usr/bin/env bash
# Points the Homebrew cask (Casks/hive-deck.rb) at a desktop release: its version and the SHA-256
# of both Mac app archives, read from that release's SHA256SUMS. The release workflow runs it after
# publishing and commits the result to main.
#
#   scripts/update-cask.sh v0.0.3 path/to/SHA256SUMS
set -euo pipefail

tag="${1:?usage: update-cask.sh TAG SHA256SUMS}"
sums="${2:?usage: update-cask.sh TAG SHA256SUMS}"
cask="$(cd "$(dirname "$0")/.." && pwd)/Casks/hive-deck.rb"
[[ "$tag" =~ ^v([0-9]+\.[0-9]+\.[0-9]+)$ ]] || { echo "not a desktop release tag: $tag" >&2; exit 1; }
version="${BASH_REMATCH[1]}"

sum() {
  local s
  s="$(awk -v f="hive-deck-desktop-darwin-$1.zip" '$2 == f || $2 == "*" f {print $1}' "$sums")"
  [[ "$s" =~ ^[0-9a-f]{64}$ ]] || { echo "$sums has no SHA-256 for hive-deck-desktop-darwin-$1.zip" >&2; exit 1; }
  printf '%s' "$s"
}
arm="$(sum arm64)"
intel="$(sum amd64)"

tmp="$cask.tmp.$$"
sed -E \
  -e "s/^(  version )\"[^\"]*\"/\1\"$version\"/" \
  -e "s/^(  sha256 arm: +)\"[0-9a-f]*\"/\1\"$arm\"/" \
  -e "s/^( +intel: )\"[0-9a-f]*\"/\1\"$intel\"/" \
  "$cask" >"$tmp"
grep -q "\"$version\"" "$tmp" && grep -q "\"$arm\"" "$tmp" && grep -q "\"$intel\"" "$tmp" ||
  { rm -f "$tmp"; echo "couldn't update $cask" >&2; exit 1; }
mv "$tmp" "$cask"
echo "Casks/hive-deck.rb: $version"
