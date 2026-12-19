# Workflows: who the office hires for a goal

A workflow is a way of working on one kind of job. It says how many workers the job gets, what each one
looks at, whether a checker can send the work back, and a few lines on how to think about that kind of
job, which every worker in it reads after its brief. The office picks one from what a goal says, so the
team fits the work instead of being the same three roles every time.

## Picking a team for a goal

- **3D office**: press **J**, type the goal and press **✨ Pick a team for this goal**. The office matches
  the goal against every workflow's keywords (Thai or English) and fills the roster, with one line on why.
  **Draft one with AI** asks a small model (`claude -p --model haiku`) to write roles for this goal
  instead; when it can't run, you get the best saved workflow. You can still edit every role, or choose a
  workflow from the list.
- **Harness**: tick **Team** beside the CLI picker and start. The office picks the workflow (or uses the one
  you choose in the picker beside **Team**) and starts it as a project on this floor without asking
  anything else.

## Stages: one after another, like a flowchart

A workflow with the shape `stages` runs its roles stage by stage, in the order they're listed, the way
people draw a process: boxes for the work, diamonds for the decisions, and NO arrows that go back.

- **Stages.** Each role names its `stage`. Roles next to each other with the same stage work at the same
  time (up to 4); a role without one is a stage of its own. Each stage starts from the branches of the
  stage before (it merges them into its own worktree) and reads every earlier stage's handoff, and it
  keeps what it makes in files in the project (`docs/spec.md`, `storyboard/`, `assets/`…), so the next
  stage can open them. A stages run has no board.
- **Checks.** A stage of `verify` roles checks the stage of work before it and hands off PASS or FAIL. On
  a FAIL the run goes back, with what failed, up to `rounds` times; after that it ends marked failed.
- **Asks you.** `"ask": true` makes the role interview you in its session before it hands off: one
  question at a time, until you both agree there's enough ("grill me"). The office tells you when it has
  questions; open its session to answer.
- **You approve.** `"approve": true` makes the run wait once that stage has handed off. The run's card
  down the side of the harness (and the project window, **J**, in the 3D office) shows the handoff with
  **Approve and go on** and **Send back with notes**. A run waiting on you is kept across a restart.
- **Where NO goes.** A check goes back to the stage of work before it, and an approval to its own stage,
  unless the role names another with `"back": "<an earlier stage>"`, like a flowchart's NO arrow
  ("the client doesn't approve the concept" → back to brainstorming). The stage it goes back to is told
  why; every stage after it, up to the one that said NO, does its part again when its turn comes, and
  an approval on the way asks you again.

Pick one beside **Team** in the harness's composer (or let the office pick from the goal's words), and
watch it in the card under the project's name: where it stands, who has questions for you, each handoff,
and the whole run as a flowchart.

## Making your own: the workflow editor

**Settings › Workflows** shows every workflow as its diagram. **Open editor** (or double-click one)
opens it full-window in the workflow editor, a diagram app like draw.io:

- **Shapes** down the left: **Process** (one step one worker does: a **Title**, which is the stage,
  **Who does it** and a **Description**, which is what the worker is told to do), **Check** (a diamond: a
  worker checks the step before it, PASS goes on, FAIL goes back), **You approve?** (a diamond: the run
  waits for you, YES goes on, NO goes back), **Start**, **Done** and **Text** (a heading or a note the
  run doesn't read). Click a shape to put it in right after the selected one (what followed moves down),
  or drag it onto the diagram.
- **Arrows.** Hover a shape and drag one of the dots on its sides onto another shape to connect them, or
  into empty space to add a step there. Clicking the bottom dot adds the next step. An arrow out of a
  diamond is its YES (PASS); the second one is its NO (FAIL), drawn dashed in orange, and it has to go
  back to an earlier step of work. Select an arrow to switch which it is, or delete it.
- **Side by side.** Steps that come from the same step and point to the same next one work at the same
  time (up to 4), as one stage.
- **Properties** on the right edit the selected shape: its title, who does it, its description, what it
  does (Plans, Builds or Leads), the CLIs it prefers, **Talks with me first** (the "grill me"), and for a
  diamond where NO goes back to. With nothing selected they edit the workflow itself: label, name,
  keywords, how it runs, rounds, guidance and **Edit as JSON**.
- **Ask AI** is a chat beside the diagram: say what to change (*"add a design step after the spec and
  let me approve it"*) or tick **Make a new one** and say what kind of job it's for (*"editing YouTube
  videos: script, rough cut, captions, music"*). A model (`claude -p --model sonnet`, no tools, no API
  credits) redraws the diagram, keeping where you put the shapes it didn't change; Undo takes it back.
- Drag the background to move around, ⌘ + scroll (or a pinch) to zoom, **Fit** to see it all, **Tidy up**
  to lay it out again top to bottom, ⌘Z / ⇧⌘Z to undo and redo, Delete to remove what's selected.
- What keeps the drawing from running (a step nothing points to, arrows that go round in a circle, steps
  side by side that go different ways) is listed under the diagram with the shapes outlined in red, and
  it can't be saved until it's fixed. **Save for this project** or **Save for this computer**; where
  you put each shape and the text boxes are saved with it. Close it by mistake and your unsaved changes
  come back the next time you open it.

## One worker or a swarm

The pick decides by the job, not by a setting:

- A goal about one thread of work (a bug, a refactor, "keep the context", "ต่อจากเดิม") goes to **one
  worker** who carries it from start to end, so nothing is lost between hands, with a checker beside it.
- A goal with parts that can run side by side (a list of screens, "frontend and backend", "พร้อมกัน") goes
  to a **swarm**: a planner, one builder per part (up to eight) and a lead who combines their work.
- Anything else gets a **team**: a planner, a builder and a lead.

## A swarm's plan, briefs and budget

- **Size.** In the project command, a swarm's **Size 3 · 5 · 9** sets how many workers do the work: a
  planner, the builders and a lead (so 1, 3 or 7 builders). Builders added copy the last one's agent.
- **plan.json.** A swarm's planner hands off `plan.json` rather than prose: a summary, what done looks
  like, and one assignment per builder with its task, its files and its checks. The office checks it
  before anyone builds: it must be valid JSON in that shape, name every builder once and nobody else,
  and never give one file to two builders. When it doesn't, `office-project` says what to fix and the
  planner hands it off again. The plan then shows as a 📋 sign above the roles, and each builder's brief
  ends with its own assignment.
- **BRIEFING.md and handoff.md.** On a git floor, every worker of a team or swarm finds its brief in
  `BRIEFING.md` in its worktree, to read again after its context is compacted, and writes its handoff in
  `handoff.md` before `office-project < handoff.md`. The office adds both (and `plan.json`) to the
  repository's `info/exclude`, so they're never committed.
- **Budget.** **Budget $** (optional, $0.50 to $500) caps what the run's workers spend, added up from their
  event logs as the 💰 Spend tab counts it. The run shows what it has spent, and once that reaches the
  cap it stops: nobody else is hired, the board says so and the workers are left at their desks.

## Checkers

A role of kind `verify` runs after the builders and the lead. It reads the plan and their reports, checks
the work and starts its handoff with `PASS` or `FAIL`. On a `FAIL` the office sends its report back to
the lead (or the builders, when there's no lead) and runs the checkers again once they hand off. It does
this up to `rounds` times (2 unless the workflow says otherwise, at most 5). If the last round still
fails, the run ends marked as failed, and the project dialog says so beside the verdict.

## The built-in workflows

`general`, `web-app`, `mobile-app`, `bugfix`, `refactor`, `scope`, `project`, `film`, `animation`, `research` and
`monitor`. Open **Settings › Workflows** in the harness to read them. Three run in stages:

- `web-app`: Grill me (asks you) → Spec (you approve) → Plan → Check the plan → Build → Check the build →
  Code review (performance, security and practice side by side) → Enhance.
- `animation`: Story (with you) → Storyboard (you approve) → Design (characters, props and environments
  side by side) → Previz (you approve) → Previz review → Final (animation and sound side by side) → Edit →
  Final check.
- `project`: Brainstorm (with you) → Concept (you approve; NO goes back to Brainstorm) → Delegate tasks →
  Do the work → Initial evaluation (FAIL for major problems goes back to Concept) → Revise → Final
  evaluation → Deliver (you sign off; NO goes back to Revise).

## Writing your own

Admins save workflows in **Settings › Workflows** (the editor, or its **Edit as JSON**), for the whole machine (in the office's data
folder, `workflows.json`) or for one project (its `.agent-office/workflows.json`). A floor's workflow
replaces the machine's with the same name, and either replaces a built-in. **Copy as new** starts from the
one you're reading.

```json
{
  "name": "poems",
  "label": "Poems",
  "about": "Writing poems.",
  "keywords": ["poem", "กลอน"],
  "shape": "solo",
  "roles": [
    { "role": "Poet", "focus": "Write the poem.", "kind": "build" },
    { "role": "Editor", "focus": "Check the metre. PASS or FAIL.", "kind": "verify", "prefer": ["claude"] }
  ],
  "rounds": 2,
  "guidance": "Read the poem aloud before you hand it off."
}
```

- `name`: letters, digits and dashes. `shape`: `solo`, `team`, `swarm` or `stages`.
- `kind`: `plan`, `build`, `lead` or `verify`, in that order (any order for `stages`, where a stage is all
  `verify` or none, and the first one does the work). `stage`, `ask`, `approve` and `back` only count in a
  `stages` workflow; see [Stages](#stages-one-after-another-like-a-flowchart). `solo` has one doer, `team` two or three, `swarm`
  three or more, and there are at most two checkers.
- `prefer`: CLIs to try first for that role; otherwise the office's own worker.
- `guidance`: up to 2,000 characters.
- `layout` and `notes`: where the editor drew each shape (`role:<name>`, `approve:<stage>`, `start`,
  `end`) and its text boxes. Only the diagram reads them; leave them out and it's laid out for you.

## Watching a team

While a team or swarm runs, the office looks at its board every 30 seconds.

- **Lanes.** Each role in the project window says what its worker is doing beyond its status: **waiting for a mention** (in `office-board wait`), **quiet N min** (working, but nothing in its event log for 10 minutes) or **stopped without a handoff** (its turn ended, or it exited, 3 minutes ago with no report).
- **Monitor.** When a worker goes quiet or stops without a handoff, the office posts a `control` post on the board that mentions it, prompts it to post where it is or hand off, and shows a toast. It does this once each time it happens, and at most twice per worker.
- **Narrator.** Every 8 posts, or after 10 minutes once 3 have come in, a small model (`claude -p --model haiku`, no tools) sums the board up in a few lines and posts it as `narrator` with kind `summary`. Workers are told to read those rather than every post. The monitor's and the narrator's own posts don't count toward the next summary.

## Helpers and control posts

A team's or swarm's member can hand a side task to a helper with `office-board fork` (or the MCP `fork` tool). The helper works with the member's own agent and model, in a worktree of its own, joins the board as "Helper of …", and hands off with `office-project` like anyone: its handoff is posted on the board with an `@mention` of the member, so a member waiting in `office-board wait` wakes up. A helper never moves the run on. Each member may have 2 helpers going at once and a run 8 in all; helpers count toward the run's budget, and the project window lists them under **🧩 Helpers**. `office-board swarm` shows any member where the run stands. Only the planner and the lead may post `office-board post --control`: a control post wakes everyone. Names of more than one word (`@Worker 2`) wake their worker too. After a restart the office keeps a run's plan, budget, what it had spent and its helpers.
