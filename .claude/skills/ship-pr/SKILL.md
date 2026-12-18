---
name: ship-pr
description: Use when a Hive Deck change is ready to hand over, or the person asks to commit, push or open a pull request. Covers the worktree, branch, checks, docs and PR steps this repo requires. Not for merging other people's PRs.
---

# Ship a change as a PR

Every code change ships as a PR branched from freshly fetched `origin/main`. End with the PR URL,
not a local commit and not a question.

1. **Work in a worktree.** The main checkout is shared with other sessions and board agents: never
   switch its branch, stash, hard-reset or clean it (the hooks refuse those there).
   ```sh
   git fetch origin main
   git worktree add -b <type>/<short-topic> ../hive-deck-<short-topic> origin/main
   cd ../hive-deck-<short-topic> && pnpm install --frozen-lockfile
   ```
2. **pnpm only.** `pnpm add <pkg>` for dependencies, and commit `pnpm-lock.yaml`. Never npm, npx or yarn.
3. **Docs.** When the change affects how people run, deploy or use the office, update `README.md`
   and the matching `docs/*.md` page in the same PR.
4. **Check.** `make check` must pass (see the verify-change skill). The commit and push hooks
   refuse files that haven't passed.
5. **Commit and push** with a message that says what changed and why. Stage files by name; never
   commit `.agents/hooks.json` while it holds the office's runtime `"agent-office"` entry.
   ```sh
   git push -u origin <branch>
   ```
6. **Open the PR** against `main` (`gh pr create --fill`, or the API), saying what changed, why,
   and how it was checked. Reply with the PR URL.
