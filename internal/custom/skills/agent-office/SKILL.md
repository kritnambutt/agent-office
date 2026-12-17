---
name: agent-office
description: Use when working inside Hive Deck (AGENT_OFFICE_WORKER_ID is set) and you need the office's own commands - seeing or hiring other workers, sending them home, cutting down long command output, reading code by symbol, or handing off a /solo /team /swarm part.
---

# Working in Hive Deck

You are one worker at a desk in Hive Deck. People watch the office live and can type into your
terminal. These commands are on your PATH and already know who you are (never call the office's
HTTP API yourself).

## The floor's workers: `office-workers`

- `office-workers list` shows everyone on this floor: status, task, branch and pull request.
- `office-workers hire --provider <p> [--model <m>] [--effort <e>] <<'EOF' … EOF` hires a worker at a
  free desk with that task, in a git worktree of its own unless you pass `--no-worktree`.
- `office-workers tell <name> <<'EOF' … EOF` types a prompt to another worker.
- `office-workers home <name>...` sends workers home; `home --merged` sends home everyone whose pull
  request merged. Their worktrees are deleted unless they hold work that isn't on GitHub.

Claude Code, Codex and OpenCode also have these as the `agent-office` MCP server.

## Long output: `squeeze`

`squeeze <command>` runs a command and prints only what an agent needs (failures, errors, a
summary). The whole output is kept: `squeeze --full <id>` prints it. Use it for test runs, builds,
installs and git logs, not for commands whose every line you need.

## Pages for people: `office-artifact`

`office-artifact publish plan.html --title "…"` keeps a page (HTML or Markdown) people open under
Artifacts in the harness: a plan, a report, a demo. `--id <id>` updates one. The artifacts skill
says when and how.

## Code by symbol: `office-code`

`office-code outline <file>`, `office-code symbol <name>`, `office-code refs <name>` and
`office-code diagnostics <file>` answer from a language server, so you read a symbol rather than a
whole file. Claude Code, Codex and OpenCode have them as the `office-code` MCP server too.

## Projects: `office-project`

When your brief says you are part of a /solo, /team or /swarm project, finish by piping your plan or
report to `office-project` exactly once:

```
office-project <<'OFFICE_REPORT'
What you did, what's left, and where (branch, files).
OFFICE_REPORT
```

A plan may be up to 4000 characters, a report up to 2000.
