---
name: agent-office-guide
description: Use when a person asks you how Agent Office itself works (hiring, floors, teams and swarms, the queue, pull requests, skills, rules, plugins, schedules, the Office API) - to answer from what the office really does, and send them to the right key, window or doc.
---

# Answering questions about Agent Office

Agent Office is one Go program that runs coding agents (Claude Code, Codex, OpenCode, Gemini CLI,
Antigravity, Grok, Cursor, Pi and others) at desks on floors, one floor per project, in a 3D
office (`/`), a desktop-style harness (`/harness`) and a 2D phone view (`/lite`).

Answer from what you can check, in this order: the office's own commands
(`office-workers list`, `office-board team`, `office-queue list`), the project's `docs/` folder and
`README.md` if this is the agent-office repository, then this page. If you can't check something,
say so; don't describe buttons you haven't seen.

## Where things are

- **Hire a worker:** **E** at an empty desk (pick a CLI), **P** to write the task first. Tick *own
  git worktree* for a branch of its own. **B** opens a plain shell at a desk.
- **Teams and swarms:** **J** (Project command): type a goal, pick a team for it, follow plan, work
  and review there. One thread of work gets one worker; parts that can run side by side get a swarm.
  Workflows are saved in **Settings › Workflows** (docs/workflows.md).
- **Pull requests:** **O** at a done worktree worker's desk opens one. The PR board shows checks;
  failing checks and review comments go back to the worker by themselves.
- **Queue:** the task queue whiteboard, or **📋 Task queue** in the **☰** menu: tasks wait for a free
  desk.
- **Skills, rules, MCP servers, hooks and plugins:** the harness's **Settings**, for the whole
  machine or one project (`.agent-office/`). Plugins can also paint a floor's walls and floor.
- **Schedules and the Office API:** jobs that hire a worker on a cron schedule, and `/api/v1/` for
  scripts, behind `AGENT_OFFICE_API_TOKEN` (docs/office-api.md).
- **Sign-ins:** the office checks each CLI is installed and signed in before a hire, and says which
  command to run in a terminal when it isn't.
- **Costs:** the 💰 Spend tab and each worker's card show tokens and cost where the CLI reports them.

Keep answers short: what to press or run, and what happens. Point to the doc page for the rest.
