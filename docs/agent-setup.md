# Agent setup

Back to the [README](../README.md).

Claude Code, Codex and Antigravity all work on this repo, so they share one set of rules, the same
skills, and the same quality gate. Nothing here needs setting up per computer except trusting
Codex's hooks once (below).

| | Claude Code | Codex | Antigravity |
| --- | --- | --- | --- |
| Rules | `CLAUDE.md` (imports `AGENTS.md`) | `AGENTS.md` | `AGENTS.md` |
| Skills | `.claude/skills/` | `.agents/skills/` | `.agents/skills/` |
| Hooks | `.claude/settings.json` | `.codex/hooks.json` | `.agents/hooks.json` |

## The quality gate

Every hook runs one script, [`scripts/agent-gate.mjs`](../scripts/agent-gate.mjs), so the three
agents keep the same rules.

- **Stop** (the agent wants to finish its turn). If the working tree differs from where the branch
  left `origin/main`, the gate runs what `make check` runs (type-check, tests, build, and the Go
  checks when Go files changed) and, when something fails, keeps the agent working with the
  failing test or error as the reason. It also refuses tests newly skipped or focused
  (`test.skip`, `.only`, `t.Skip`). After four "not done yet" answers in a row it lets the agent
  stop, and the agent has to say what still fails. A change to nothing (a question, a read)
  costs a fraction of a second.
- **Shell commands** (PreToolUse). `git commit`, `git push` and `gh pr create/merge` are refused
  until `make check` has passed on those exact files. Always refused: npm, npx and yarn (pnpm
  only), `--no-verify`, force-pushing main, and `git stash`, `git reset --hard` and `git clean -f`
  in the shared main checkout (worktrees are fine).

A pass is remembered by the hash of the working tree in `.git/hive-deck-gate/` (shared by every
worktree), so the same files are never checked twice: running `make check` yourself counts. The
last run's full output is in `.git/hive-deck-gate/last.log`.

The checks can take a minute or two, so the Stop hooks allow up to 15 minutes. The hooks need
`node` on the agent's `PATH`; when the gate itself breaks it lets the agent go rather than trap it.

### Turning it off

`HIVE_GATE=off` in the agent's environment turns the gate off for that session (for example
`HIVE_GATE=off claude`). Agents are told never to do that themselves.

### Codex: trust the hooks once

Codex runs a project's hooks only after you've reviewed them: open Codex in this repo and run
`/hooks`, and again whenever `.codex/hooks.json` changes. Hooks are on by default in current
Codex; `[features] hooks = false` in `~/.codex/config.toml` would turn them off.

### Antigravity and the office's own hook

While the office runs an Antigravity worker in a folder, it adds its own `"agent-office"` entry to
that folder's `.agents/hooks.json` and takes it out again afterwards (`internal/providers/antigravity.go`).
The gate's `"hive-deck-gate"` entry is written in the same JSON shape, so the file comes back
unchanged, and the commit hook refuses a commit that would include the office's entry.

## Skills

| Skill | When |
| --- | --- |
| `verify-change` | Before calling a change done, and when a check or the Stop hook fails |
| `ship-pr` | Committing, pushing and opening the PR (worktree, pnpm, docs, checks) |
| `add-feature` | Adding a feature, message, window or 3D object through the registries |

Change a skill in `.agents/skills/<name>/SKILL.md`, then copy it over:
`cp -R .agents/skills/. .claude/skills/`. `tests/agent-gate.test.ts` fails when they differ. The
copy is plain files, not a link, because Claude Code doesn't reliably find skills through symlinks.
