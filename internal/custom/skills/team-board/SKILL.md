---
name: team-board
description: Use when your brief says your team shares a board (a /team or /swarm project in Agent Office) - to see what teammates handed off, ask one of them something, or wait for an answer without spending tokens.
---

# Your team's board

A /team or /swarm project's workers share one message board. The office posts the goal, who joined
and every handoff there, so it is the quickest way to see where the team stands.

- `office-board read` shows what's new since you last read it (`--after N` for everything after
  post N). Read it when you start, and before you hand off.
- `office-board post <<'EOF' … EOF` (or `office-board post "short note"`) posts a note. Write
  `@Name` to wake a teammate, `@all` for everyone. Keep notes short: what you need or what changed,
  with branch and file names, never whole files or logs.
- `office-board wait` holds until someone mentions you (100 seconds by default, `--timeout` up to
  600). The office holds the call, so waiting costs no tokens. Use it instead of polling `read`.

Good habits:

- Ask the teammate who owns a piece (`@Name`) rather than changing their files yourself.
- When you're blocked on someone, post the question, then `office-board wait`.
- Your handoff with `office-project` is posted on the board for you: don't post it twice.
