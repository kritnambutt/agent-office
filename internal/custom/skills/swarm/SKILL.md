---
name: swarm
description: Use when your brief says you are part of a /swarm run in Agent Office (a planner, builders working side by side, a lead, maybe checkers) - to know what your part hands off, how plan.json must look, and how to stay inside your files and the run's budget.
---

# Working in a swarm

A swarm is one goal split into parts that run side by side. Roles go in phases, and each phase
starts when the one before has handed off: **plan**, then **build** (all builders at once), then
**lead** (combines the work), then **verify** (checks it). Your brief says which part is yours.
On a git floor it is also in `BRIEFING.md` in your worktree: read it again after your context is
compacted.

## If you plan

Hand off `plan.json`, not prose, with `office-project < plan.json`:

```json
{
  "summary": "what will be built, in a few sentences",
  "criteria": ["what done looks like, as a check anyone can run or see"],
  "assignments": [
    {"role": "<a builder's role, exactly as named in your brief>", "task": "what to do",
     "files": ["the files it may change"], "tests": ["the checks it runs"]}
  ]
}
```

Every builder gets exactly one assignment and nobody else does; no file belongs to two
assignments. If the office says what's wrong, fix that and hand off again.

## If you build

- Change only the files your assignment names. If you need another builder's file, ask its owner
  on the board (`office-board post "@Name …"`) and `office-board wait` for the answer.
- Run the checks your assignment lists before you hand off.
- Write `handoff.md` (what you did, what's left, branch and files), then `office-project < handoff.md`.

## If you lead

Read the plan and every builder's handoff (`office-board swarm`), merge their branches into yours,
make the criteria pass, and hand off once. You may steer everyone with
`office-board post --control "…"`; use it for decisions that change the plan, not for chat.

## If you verify

Check the work against the plan's criteria. Hand off with `PASS` or `FAIL` alone on the first
line, then the evidence. On FAIL, list each problem, how to see it and what done looks like.

## Always

- `office-board swarm` shows the plan, each part and whether it handed off, the budget and what's
  spent. When the budget runs out the run stops, so don't start work you can't finish.
- A side task that would slow you down can go to a helper: `office-board fork <<'EOF' … EOF` (at
  most 2 at once). Its handoff comes back to you on the board.
- Hand off exactly once. The office posts it on the board for you.
