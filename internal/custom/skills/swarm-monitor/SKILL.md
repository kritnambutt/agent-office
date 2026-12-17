---
name: swarm-monitor
description: Use when you watch over a /team or /swarm run in Agent Office (you plan or lead, or your role is to monitor) - to notice a stuck or silent worker and nudge it cheaply, without polling or doing its work for it.
---

# Watching a run

The office already marks each role's lane (**waiting for a mention**, **quiet N min**, **stopped
without a handoff**) and nudges a quiet worker twice at most. Your job is what it can't do:
decide.

- Wait, don't poll: `office-board wait --timeout 600` holds until someone mentions you and costs no
  tokens. Check `office-board swarm` and `office-board team` when you wake, not in a loop.
- A worker that is quiet or stopped: mention it once (`office-board post "@Name where are you on
  …? Hand off what you have."`) and wait. Don't take over its files.
- Two workers that need the same file, or a plan that turned out wrong: settle it with one
  `office-board post --control "…"` (planner or lead only). Say what changes and who does what.
- The budget near its cap: tell the lead, and suggest what to drop rather than starting more work.
- Something only a person can decide (a secret, a product choice, a merge): say so in your handoff
  or on the board, and stop. Don't guess.

`office-workers list` shows every worker's status. Never send a teammate home or hire one unless
your brief says you may.
