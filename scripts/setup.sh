#!/usr/bin/env bash
# `make setup`: gets a fresh checkout ready to run. It checks Node.js and Go, gets pnpm at the version
# package.json's packageManager names, looks for git, the GitHub CLI and the agent CLIs, then
# installs the dependencies (which also builds the client and the office).
#
# It installs nothing system-wide without saying so first, and never uses sudo. What it can't fix
# itself (a missing Node.js with no nvm, a CLI you sign in to) it tells you how to fix.
set -euo pipefail

cd "$(dirname "$0")/.."

BOLD=$'\033[1m' GREEN=$'\033[32m' YELLOW=$'\033[33m' RED=$'\033[31m' RESET=$'\033[0m'
[ -t 1 ] || { BOLD='' GREEN='' YELLOW='' RED='' RESET=''; }
step() { printf '%s==>%s %s\n' "$BOLD" "$RESET" "$*"; }
ok() { printf '  %s✓%s %s\n' "$GREEN" "$RESET" "$*"; }
warn() { printf '  %s!%s %s\n' "$YELLOW" "$RESET" "$*"; }
die() { printf '  %s✗ %s%s\n' "$RED" "$*" "$RESET" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }

MIN_NODE=20
WANT_NODE="$(tr -d ' \nv' <.nvmrc)"
PNPM_VERSION="$(node -p 'require("./package.json").packageManager.split("@")[1]' 2>/dev/null || true)"

# --- Node.js ----------------------------------------------------------------------------------
step "Node.js (${MIN_NODE}+, ${WANT_NODE} recommended: .nvmrc)"
node_major() { node -p 'process.versions.node.split(".")[0]' 2>/dev/null || echo 0; }
if ! have node || [ "$(node_major)" -lt "$MIN_NODE" ]; then
  have node && warn "this is Node.js $(node -v), and Agent Office needs ${MIN_NODE} or newer."
  NVM_SH="${NVM_DIR:-$HOME/.nvm}/nvm.sh"
  if [ -s "$NVM_SH" ]; then
    step "Installing Node.js ${WANT_NODE} with nvm"
    # shellcheck disable=SC1090
    . "$NVM_SH"
    nvm install "$WANT_NODE"
    nvm use "$WANT_NODE" >/dev/null
    warn "nvm switched Node.js for this script only. In your shell, run: nvm use"
  elif have brew; then
    die "install Node.js ${WANT_NODE} (brew install node@${WANT_NODE}, or nvm: https://github.com/nvm-sh/nvm), then run make setup again."
  else
    die "install Node.js ${WANT_NODE} (https://nodejs.org, or nvm: https://github.com/nvm-sh/nvm), then run make setup again."
  fi
fi
ok "Node.js $(node -v)"
[ -n "$PNPM_VERSION" ] || PNPM_VERSION="$(node -p 'require("./package.json").packageManager.split("@")[1]')"

# --- pnpm -------------------------------------------------------------------------------------
step "pnpm ${PNPM_VERSION}"
if ! have pnpm; then
  if have corepack; then
    # Node 20 to 24 come with corepack, which puts a pnpm on the PATH that runs the pinned version.
    if corepack enable pnpm 2>/dev/null; then
      ok "turned on pnpm through corepack"
    else
      warn "corepack couldn't link pnpm next to node (a system Node.js needs sudo for that)."
      warn "run: sudo corepack enable pnpm   (or install pnpm: https://pnpm.io/installation)"
    fi
  fi
fi
if ! have pnpm; then
  # Node 25 and newer come without corepack: pnpm's own standalone installer, into ~/.local/share/pnpm.
  have curl || die "pnpm isn't installed and there's no curl to fetch it. Install pnpm: https://pnpm.io/installation"
  step "Installing pnpm ${PNPM_VERSION} with its standalone installer (https://get.pnpm.io)"
  curl -fsSL https://get.pnpm.io/install.sh | env PNPM_VERSION="$PNPM_VERSION" SHELL="${SHELL:-/bin/bash}" sh -
  export PNPM_HOME="${PNPM_HOME:-$HOME/.local/share/pnpm}"
  export PATH="$PNPM_HOME:$PATH"
  have pnpm || die "pnpm still isn't on the PATH. Open a new terminal and run make setup again."
  warn "open a new terminal (or source your shell's rc file) so pnpm is on your PATH."
fi
# pnpm switches itself to the version packageManager names, so any pnpm will do from here.
export COREPACK_ENABLE_DOWNLOAD_PROMPT=0
ok "pnpm $(pnpm --version)"

# --- Go -----------------------------------------------------------------------------------------
# The office itself is a Go binary that the install builds (make build).
GO_WANT="$(awk '$1 == "go" { print $2; exit }' go.mod)"
step "Go (${GO_WANT}+: go.mod)"
if ! have go; then
  if have brew; then die "install Go (brew install go), then run make setup again."
  else die "install Go ${GO_WANT} or newer (https://go.dev/dl), then run make setup again."; fi
fi
ok "$(go version | awk '{print $3}')"

# --- Tools the office uses ----------------------------------------------------------------------
step "Tools"
if have git; then ok "git $(git --version | awk '{print $3}')"; else warn "git isn't installed: the office needs it for projects and worker worktrees."; fi
if have gh; then
  if gh auth status >/dev/null 2>&1; then ok "GitHub CLI, signed in"
  else warn "GitHub CLI isn't signed in: run gh auth login (for cloning repos and the issue and PR boards)."; fi
else
  warn "no GitHub CLI: install it (https://cli.github.com, or brew install gh), then gh auth login."
fi

step "Agent CLIs (at least one)"
agents=0
check_agent() { # bin, name, how to get it
  if have "$1"; then ok "$2 ($1)"; agents=$((agents + 1)); else printf '  - %s (%s): not found. %s\n' "$2" "$1" "$3"; fi
}
check_agent claude 'Claude Code' 'curl -fsSL https://claude.ai/install.sh | bash'
check_agent codex 'Codex' 'https://github.com/openai/codex'
check_agent agy 'Antigravity' "Install Google's Antigravity CLI and sign in."
[ "$agents" -gt 0 ] || warn "no Claude Code, Codex or Antigravity CLI found. Workers need at least one, signed in."

# --- Dependencies -----------------------------------------------------------------------------
step "Installing dependencies (this also builds the client and the office)"
pnpm install --frozen-lockfile
ok "ready"

printf '\n%sDone.%s Start the office with %smake start%s (or %smake dev%s to work on it).\n' "$BOLD" "$RESET" "$BOLD" "$RESET" "$BOLD" "$RESET"
