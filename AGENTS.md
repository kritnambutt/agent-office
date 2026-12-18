# Hive Deck

- Ship every code change as a PR branched from freshly fetched `origin/main`, and end with the PR URL instead of stopping at a local commit or asking first.
- The main checkout is shared with other live sessions and board agents, so do branch work in a worktree and never stash, reset or commit anyone else's changes there.
- Use pnpm, never npm or yarn: `pnpm add` for dependencies, and commit `pnpm-lock.yaml`. The `Makefile` has the shortcuts (`make setup`, `make start`, `make dev`, `make check`).
- Verify with `make check` (`pnpm run typecheck`, `pnpm test`, `pnpm run build` and `make check-go`), plus a headless-browser screenshot for visual changes, rather than slow manual playthroughs. The office is the Go binary in `cmd/` and `internal/`; the client is TypeScript in `src/`.
- When a change affects how people run, deploy or use the office, update `README.md` and the matching `docs/*.md` page in the same PR.
- New features plug in through the registries as modules of their own (see `docs/code-layout.md`), never by adding their code to `main.ts`, `internal/office/office.go`, the state store, `protocol.ts` or another feature's files, and `tests/size.test.ts` must stay green.
- Only the 3D scene is cartoony: menus, windows and the harness look like a normal web app, and the desktop app always opens the harness (Agent Office opens in the browser, never inside the app).
- Every modal needs a top-right ✕, and closing it by ✕ or Esc must put the player straight back into mouse-look with no extra click.
- When asked to merge PRs, merge only webdevcody's (anyone else's only when linked, after a security review), resolve conflicts so both sides survive, and squash-merge.

## Quality gate and skills

These rules are read by Claude Code (through `CLAUDE.md`), Codex and Antigravity alike. Hooks in `.claude/settings.json`, `.codex/hooks.json` and `.agents/hooks.json` run `scripts/agent-gate.mjs` for all three (see `docs/agent-setup.md`):

- A turn can't end while the files differ from `origin/main` and haven't passed `make check`; the hook runs the checks and sends back what failed. Fix the cause. Never skip, focus or delete a test, loosen an assertion, or bypass hooks (`--no-verify`, `HIVE_GATE=off`) to get green. If you can't make it pass, stop and say exactly which check fails and why; never call the work done while it fails.
- `git commit`, `git push` and `gh pr create` are refused until `make check` has passed on those exact files, and npm, npx, yarn, force-pushing main, and stashing, hard-resetting or cleaning the shared main checkout are always refused.
- Skills live in `.agents/skills/` (Codex and Antigravity) with a copy in `.claude/skills/` (Claude Code): change both together (`cp -R .agents/skills/. .claude/skills/`); `tests/agent-gate.test.ts` checks they match. Use `verify-change` before calling anything done, `ship-pr` to hand it over and `add-feature` for new features.
