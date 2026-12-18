---
name: verify-change
description: Use before saying any code change in Hive Deck is done, and whenever a check, test, typecheck, build or the stop hook fails. Says what to run, how to read failures and what never to do to get green. Not for questions that change no files.
---

# Verify a change

A change is done only when `make check` passes on the files as they are now. The agent hooks
(`scripts/agent-gate.mjs`) enforce this: you can't finish a turn, commit, push or open a PR while
the working tree differs from `origin/main` and hasn't passed.

## Run

```sh
make check            # typecheck, tests, build, Go checks; remembers a pass for these exact files
```

While fixing, run only what failed, then `make check` once at the end:

| What failed | Re-run just that |
| --- | --- |
| typecheck | `pnpm run typecheck` |
| a TS test | `node --import tsx --import=#tests/css --test tests/<name>.test.ts` |
| build | `pnpm run build` |
| gofmt | `gofmt -w cmd internal` |
| go vet / go test | `go vet ./internal/<pkg>/` and `go test ./internal/<pkg>/ -run <Test>` |

The last full log is in the git dir: `$(git rev-parse --git-common-dir)/hive-deck-gate/last.log`.

## Read failures

- `tests/size.test.ts`: a file under `src/` grew past its line budget. Split it along the
  registries (`docs/code-layout.md`); never raise the ceiling.
- `tests/go-protocol.test.ts`, `go-shared`, `go-pty`: the generated Go files are stale. Run the
  matching `node --import tsx scripts/gen-go-*.ts` and `go generate ./internal/protocol`.
- `tests/client-structure.test.ts`: a feature's install function isn't called once from `main.ts`,
  or `/lite` imported 3D code.

## Never

- Skip, focus or delete a test (`.skip`, `.only`, `t.Skip`) or loosen an assertion to get green.
  The gate refuses added skips. If a test is truly wrong, fix the test and say why.
- Bypass hooks (`--no-verify`, `HIVE_GATE=off`) yourself. Only the person turns the gate off.
- Say the work is done while a check fails. If you can't fix it, say exactly which check fails and why.

## Visual changes

Also take a headless screenshot with the preinstalled Playwright (`src/client/lab/shot.mjs` is an
example) and look at it, rather than a manual playthrough.
