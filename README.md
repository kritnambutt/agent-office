# 🏢 Agent Office

**A live low-poly 3D office that shows what your coding agents are really doing.**

Every agent you run sits at a desk as a little person. You can see it typing while it works, its subagents gathered behind its chair, and the tool calls and hooks from its session scrolling past in the workers list. It works with **Claude Code**, **Codex** and **Antigravity** (`agy`), and with the other CLIs the base office already supported.

![Workers seated at their desks in the 3D office, with the workers list showing who needs you](docs/images/office-seated.jpg)

> Agent Office is built on [AgentSystemLabs/agent-office](https://github.com/AgentSystemLabs/agent-office) (MIT).
> That project gives us the office itself: the building, desks, terminals, GitHub boards, voice and deploy scripts.
> This repository adds live agent activity (subagents, swarms, tool calls and hooks), the Antigravity provider, and the low-poly people and cubicles.
> See [Credits](#credits-and-license).

---

## What you see

- **Start a project with one prompt.** Press **J** on a project floor and type or dictate a goal. Pick **Solo**, **Team** or **Swarm**. The office finds installed agents, suggests roles and hires at free desks as each stage starts. Pick a different model per role, including GitHub Copilot through OpenCode, or let the office pick a [workflow](docs/workflows.md) from the goal: one worker who keeps the whole context, a team or a swarm, with checkers that send the work back on `FAIL`. Write your own workflows in the harness's **Settings › Workflows**. The office keeps each checker's `FAIL`, puts its lesson into later briefs and can rewrite a skill from those mistakes, tested against the old one first if you like ([Learning](docs/learning.md)). [Project command](docs/features.md#project-command) explains the handoffs.
- **A person at every desk.** Each worker, board agent and subagent is a low-poly person, built in code and different for each one: its own face, hair, build and clothes, with one thing it wears (a tie, a jumper, a lanyard) in the worker's colour. The same worker is always the same person. It walks in and out, and at its desk it acts out what the worker is doing: typing while it edits, chin in hand while it reads, sat back with its arms folded while its tests run, its head in its hands when they keep failing, an arm up and waving when it needs you, and slumped asleep when its session has ended.
- **Subagents and swarms behind the chair.** When a worker spawns subagents, they stand behind its chair for as long as they run. Each one is smaller than the worker and shows its type (`Explore`, `Plan`, `code-reviewer`…) and whether it's working or done over its head. A finished one stays for 20 seconds so you see it go. Up to nine stand at a desk, and the workers list shows all of them (up to 24).
- **Replay a worker**. `/replay` (⏪ on the 2D view) goes back over what any worker did, event by event, off the office's event log: scrub, step or play it back, or follow it live, with what it was doing, the tools it had running and what it had spent at each point. Its **💰 Spend** tab adds up what every worker spent, per worker, model and route (the CLI), beside the daily ledger and budget, and the tokens squeeze and the code tools saved them, with the shell commands that went in uncut (also in the office as ☰ › **💰 Tokens and savings**), and its **🐝 swarms** tab shows the boards of the office's own `/team` and `/swarm` runs and the swarms Antigravity runs on the same machine (their agents, plan and message board). Its **🧠 Agents** tab shows what each worker is on now, about how big its context is, its tokens over time and the tools it used and how they went, and sets a floor's workers side by side. See [docs/go-port.md](docs/go-port.md#replay).
- **The harness, at `/harness`.** The office as a desktop app for running agents, without the 3D: every project down the side with its sessions (the ones waiting on you first), the one you pick open in its terminal on the right, and with none open, a box to say what to do and which CLI does it. Light, dark, or as your computer is (**Settings**, **Appearance**). `make desktop` builds it as an app that starts the Go office for you ([docs/desktop.md](docs/desktop.md)). **Settings** there has the default worker, the office's prompts, and the rules, skills and MCP servers below. See [docs/features.md](docs/features.md).
- **Your rules, skills and MCP servers for every worker**. Put them in `.agent-office/custom/` (for the machine, in the office's data) or in a floor's `.agent-office/custom/`: `rules.md`, `skills/<name>/SKILL.md`, `mcp.json`, Claude Code `hooks.json`, and plugins (`plugins/<name>/plugin.json` bundling any of those with a wall, floor and trim theme, turned on and off in **Settings › Plugins**, where you can also import what Claude Code, Codex, Cursor and Gemini CLI already have on the machine as a plugin, after seeing it), or edit the rules and MCP servers in the harness's **Settings**. Each worker gets them as its CLI takes them for that session, with the office's own skills (`agent-office`, `team-board`, `swarm`, `swarm-overview`, `swarm-narrator`, `swarm-monitor`, `github`, `agent-office-guide`), and nothing is written into your project. See [docs/go-port.md](docs/go-port.md#customization).
- **Shorter tool output**. A worker's test, build, install, type-check, `git` or `grep` command runs through `squeeze`, which cuts its output down to what the agent needs (a passing `go test` is one line, `tsc` errors and `grep` matches come grouped by file) with RTK's filters and the office's own, keeps the exit code, and keeps the whole output for `squeeze --full <id>` (or `agent-office recall <id>`). Claude Code's commands are rewritten by its hook; every other CLI gets builds and tests through it by commands of the same name first on its PATH. Run one yourself with `agent-office run -- <command>`. Turn it off with `AGENT_OFFICE_SQUEEZE=off`. See [docs/go-port.md](docs/go-port.md#squeeze).
- **Code tools for agents**. Every worker can ask for a file's outline, one function's code, where a symbol is used or implemented, a file's errors, a project-wide rename, or a search that follows `.gitignore`, through a language server (gopls, TypeScript, pyright), instead of reading whole files: as the `office-code` MCP server for Claude Code, Codex and OpenCode (each gets only the tools it has no own of), and an `office-code` command for any worker. Claude Code is nudged toward them after three file reads in a row; ⚙️ Settings › MCP servers turns them off for the machine or a floor. See [docs/go-port.md](docs/go-port.md#the-code-tools).
- **A live feed for each worker.** Under each worker in the workers list (and on its card in the 2D view at `/lite`) you see its latest tool calls 🔧, the hooks that ran in its session 🪝, and subagents coming and going 🤖. A failed tool call or hook shows in red.
- **The whole building at a glance.** Press **I** for the building overview, full screen: the floor you're on seen from high above, as it really is (the same room, furniture and people as walking round it, with the walls cut low so you look into every corner). Drag or WASD to move over it, the wheel to come down close to a desk, right-drag or **Q**/**E** to turn round it. **🏢 All floors** shows every floor at once as a model, with each worker and the subagents it spawns standing where they sit, so you see what each floor is on without walking into it; going to a floor from there lands you over it from above. Click a floor or an agent and the panel on the right says what it's doing: its task, where it is in its work step by step, the tools it called and how many times, the tokens it read and wrote, what it cost (and who has spent the most), and its engine and model. A subagent pops in when it's spawned and fades out once it's done and you've looked at the work, like temporary staff. See [docs/features.md](docs/features.md).
- **An API and scheduled jobs.** With `AGENT_OFFICE_API_TOKEN` set, scripts can list floors and workers, hire a worker with a task and message it over HTTP and JSON at `/api/v1/`, and add cron jobs that hire a worker with a task when they come round ("triage the new issues at 9 every weekday"). See [docs/office-api.md](docs/office-api.md).
- **Who needs you.** A worker waiting on you lights a red beacon over its desk, puts a banner on screen and sounds an alarm. One that's finished jumps and dings. Press **N** to go to the next one waiting.
- **Cubicles.** The desk pods have fabric partitions, dividers, drawer pedestals and a copier. They're modelled in Blender by a script (`blender/scripts/build_cubicle.py`), not by hand.
- **Everything from the base office.** There's a floor per GitHub repo, a live terminal on every laptop that anyone can open and type into, issue and PR boards, worktrees, queues, voice, chat, screen sharing, a whiteboard and the 2D `/lite` view for phones, which you can add to your home screen to get push notifications when a worker needs you. **🔑 Pair a phone** signs a phone in with a 6-digit code that works once, for 2 minutes. See [docs/features.md](docs/features.md).

![A Claude Code worker coordinating a swarm: its subagents stand behind its desk and the feed lists their tool calls](docs/images/subagents.jpg)

## Agent support

| Provider | CLI | Subagents shown | Tool calls in the feed | Hooks that ran |
| --- | --- | --- | --- | --- |
| Claude Code | `claude` | ✅ from `SubagentStart` / `SubagentStop` and the `agent_id` its hooks carry | ✅ | ✅ read from the session transcript (hooks that print, fail or block) |
| Codex | `codex` | ✅ from `SubagentStart` / `SubagentStop` and the `agent_id` its hooks carry | ✅ tool names only | not shown |
| Antigravity | `agy` | ✅ from a subagent's own conversation, which names the worker's conversation as its root | ✅ | not shown |
| Gemini CLI | `gemini` | not shown | terminal only | not shown |
| OpenCode, Grok, Muse, DeepSeek Harness, Pi, Cursor | various | not shown | ✅ | not shown |

None of this is stored. When the office restarts, every feed starts empty. More detail is in [docs/agents.md](docs/agents.md#inside-a-worker).

### How the activity gets to the office

```
agent CLI ──hooks──▶ loopback endpoint (127.0.0.1, per-worker token)
                       └─ provider adapter (internal/providers/<id>.go)
                            └─ internal/workers (inside.go)  →  WorkerInfo.subagents, WorkerInfo.feed
                                 └─ WebSocket ──▶ browser: figures behind the desk + workers-list feed
```

- **Claude Code** workers start with `--settings .agent-office/claude-hooks.json`. Those hooks are merged with your own Claude settings, not used in place of them.
- **Codex** uses a generated hook helper with its own authenticated endpoint.
- **Antigravity** reads hooks from `.agents/hooks.json` in the folder it runs in. When an `agy` worker starts, the office adds one named hook, `agent-office`, next to any hooks the project already has there. It takes the hook out again when the last Antigravity worker in that folder ends. If the office had to create the file, it also lists it in `.git/info/exclude`. The hook only sends ids, your prompt, and tool names and arguments, cut short. It never sends tool output or the assistant's messages. `~/.gemini/config` is never touched.

The architecture and security notes are in [docs/how-it-works.md](docs/how-it-works.md).

## Requirements

- **Go 1.26+** to build the office, which is one Go binary
- **Node.js 20+** (22 recommended, pinned in [`.nvmrc`](.nvmrc)) to build the page with Vite
- **pnpm**, at the version `packageManager` in `package.json` names. You don't need it installed first: `make setup` gets it for you.
- **make** (built into macOS with the Xcode command line tools, and into most Linux distributions)
- At least one agent CLI, signed in as the user that runs the office: `claude`, `codex`, `agy`, `gemini`, or any of `opencode` (including GitHub Copilot), `grok`, `muse`, `dsh`, `pi` (0.87.1+) or `cursor-agent`
- **git**, plus the **GitHub CLI** (`gh auth login`) for cloning repos and the issue and PR boards

## Run it

Nothing is released yet, so run it from your checkout. Once there's a release (a `v*` tag builds one for macOS and Linux, see below), `install.sh` installs the office as one binary, with nothing else to install for it:

```bash
curl -fsSL https://raw.githubusercontent.com/kritnambutt/agent-office/main/install.sh | bash
```

From your checkout:

```bash
make setup    # once: checks Node.js and Go, gets pnpm, checks git/gh and the agent CLIs, installs and builds
make start    # start the office (dist/go/agent-office)
```

`make setup` does the following, telling you as it goes:

1. **Node.js.** It checks for Node.js 20 or newer. If it's missing or too old and you have [nvm](https://github.com/nvm-sh/nvm), it installs the version in `.nvmrc`. Otherwise it tells you how to install it.
2. **pnpm.** It turns pnpm on through Node's own corepack. On Node 25 and newer, which come without corepack, it uses pnpm's standalone installer. Either way, pnpm then runs the exact version `package.json` pins.
3. **Go.** It checks for the Go that `go.mod` names, and tells you how to install it if it's missing.
4. **Tools.** It checks for git, the GitHub CLI (and whether it's signed in), and the Claude Code, Codex and Antigravity CLIs. It tells you what's missing and how to get it.
5. **Dependencies.** It runs `pnpm install --frozen-lockfile`, which also builds the page and the office binary (`dist/go/agent-office`, with the page built in).

Run `make` on its own to list every command:

| Command | What it does |
| --- | --- |
| `make setup` | First-time setup, as above |
| `make install` | Install dependencies from `pnpm-lock.yaml` (also builds) |
| `make start` | Start the office. It builds it again first when the code changed since the last build (after a `git pull`, say), and installs the dependencies again when `pnpm-lock.yaml` changed. Pass options with `ARGS`: `make start ARGS="--port 4700"` |
| `make dev` | Vite with hot reload on :5173 and the office on :4600 (password: `dev`; restart it after changing Go code) |
| `make build` / `make typecheck` / `make test` | Build, type-check, run the tests |
| `make check` | Type-check, test, build and the Go checks: everything a change has to pass |
| `make doctor` | Show the versions of node, pnpm, go, git, gh, claude, codex and agy |
| `make clean` | Remove the build output (`dist/`) |
| `make docker` | Build the container image the cloud deploys use |
| `make desktop` | Build the desktop app (needs Go 1.26, and GTK 4 and WebKitGTK 6 on Linux): a window on the harness that runs the Go office behind it. See [docs/desktop.md](docs/desktop.md) |
| `make check-go` | The Go checks: gofmt, go vet and the Go tests. The office is one Go binary (Go 1.26), `dist/go/agent-office`, that `make build` builds with the client inside. See [docs/go-port.md](docs/go-port.md) |
| `make contract` | Play the contract scenarios (sign-in, people, floors, workers, the toys and the rest) on the built office and compare them with the recorded fixtures |

The same commands work without make as `pnpm install`, `pnpm start`, `pnpm dev`, `pnpm test` and so on.

It asks nothing in the terminal: it opens the office in your browser, already signed in. With no projects yet, the office opens on its elevator. Press **📂 Choose folders**, look through the folders on your machine and tick the projects that are already there (any number, wherever they are), and each becomes a floor as it is, with nothing cloned or moved. Or pick one of your GitHub repositories for the office to clone. Each floor's workers, chat and worktrees are kept in `~/agent-office/.agent-office/floors/<project>/`, not in your project. (`agent-office setup` does the same from the terminal.) The terminal also prints the office password so you can sign in from another browser.

Walk to an empty desk, press **E** and hire a worker. Pick **Claude Code**, **Codex** or **Antigravity**, and optionally a model and effort. The office checks first that the CLI is installed and signed in, and says which command signs it in when it isn't ([docs/agents.md](docs/agents.md#installed-and-signed-in)).

```bash
make start ARGS="~/code/my-project"     # use a project you already have as the first floor
make start ARGS="--agent agy"           # make Antigravity the default worker (also: claude, codex, …)
make start ARGS="--port 4700 --password 'correct horse'"
make start ARGS="--no-open"             # print the sign-in link instead of opening a browser
```

Every option is in [docs/configuration.md](docs/configuration.md). Choosing providers, models and effort per worker is in [docs/agents.md](docs/agents.md).

> **Antigravity notes.** `agy` has no hook for a permission prompt, so while it waits on one the worker shows as *working* until you answer in its terminal. Its usage and cost stay in its terminal; the office doesn't meter them. The building overview still counts its tool calls and shows its subagents; only its tokens and cost are blank. **R** resumes a worker's conversation with `--conversation <id>`.

## Controls

The first time you come in, a **🧭 guided tour** walks you round the office in two minutes, in English or Thai: what everything is and which keys do what, with the camera taking you to each thing it's about. Take it again any time from the ☰ menu (**🧭 Guided tour**).

| Key | Action |
| --- | --- |
| W A S D | Walk (hold Shift to run) |
| E | Interact: hire a worker, open its terminal, read a board, sit down, ride the elevator |
| P | Give a task to a new worker, or to the one at this desk |
| C | See a worker's changes: diff, commit, open a PR |
| J | Project command · start a team from one goal, read handoffs or open a team member's terminal |
| I | Building overview: your floor from above (zoom and turn round it), every floor at once, and what each agent is doing |
| N | Go to the next worker waiting on you |
| X | Send a worker home |
| Ctrl + Space | Dictate into a terminal or prompt box |
| Tab | The ☰ menu |
| Esc | Close any window. Closing a terminal only hides it; the worker keeps running |

Choose **ไทย** or **ไทย Offline** next to the microphone to dictate in Thai. See [Dictation](docs/features.md) for details.

The full list is in [docs/controls.md](docs/controls.md).

## Sharing it with a team

The office listens on `127.0.0.1` only. To share it, run it on a server:

- **Railway, Fly.io and Dokploy** build the container from your checkout ([`deploy/container/Dockerfile`](deploy/container/Dockerfile)), so they deploy this fork as it is. **Coolify** builds whatever commit you've pushed. See `deploy/<name>.sh up` and [docs/railway.md](docs/railway.md), [docs/fly.md](docs/fly.md), [docs/dokploy.md](docs/dokploy.md) and [docs/coolify.md](docs/coolify.md).
- **AWS and Azure** (`deploy/aws.sh up`, `deploy/azure.sh up`) install the GitHub repo your checkout's `origin` points to, or the one you pass with `--app-repo <url>`. With no `origin`, they fall back to the upstream repo, so push this fork to GitHub first. See [docs/aws.md](docs/aws.md) and [docs/azure.md](docs/azure.md).
- **The one-line Ubuntu/Debian setup** ([`deploy/provision.sh`](deploy/provision.sh)) clones upstream unless you set `APP_REPO=<your fork's URL>`. See [docs/self-hosting.md](docs/self-hosting.md).

Everyone can have their own account (**☰ → 🔑 Accounts**, or `agent-office accounts invite <name>`) and run workers on their own Claude and GitHub sign-ins. For teammates who need to reach a server, use **☰ → 👥 Invite teammates**. [docs/tunnel.md](docs/tunnel.md) explains how to open workers' dev servers on your own computer.

## Development

```bash
make dev      # Vite with hot reload on :5173, the server on :4600 (password: dev)
make check    # typecheck, tests and build (or one at a time: make typecheck, make test, make build)
```

The project uses **pnpm only**. Add a dependency with `pnpm add <pkg>` (`pnpm add -D` for a dev one), and commit `pnpm-lock.yaml` with it. pnpm runs no dependency's install scripts unless it's listed under `allowBuilds` in [`pnpm-workspace.yaml`](pnpm-workspace.yaml) (only `esbuild` is).

Where this fork's pieces live:

| Area | Files |
| --- | --- |
| Subagents and feed (office) | `internal/workers`, `src/shared/protocol/workers.ts` (the Go types come from it) |
| Subagents and feed (client) | `src/client/features/inside/`, `src/client/ui/inside.ts`, `src/client/ui/workers-panel.ts` |
| Antigravity provider | `internal/providers/antigravity.go`, `internal/agyswarm` |
| Claude Code / Codex subagent hooks | `internal/providers/claude.go`, `internal/providers/codex.go`, `internal/providers/hook.go` |
| Low-poly people | `src/client/world/character/figure*.ts`, `src/client/features/figures/`, `tests/figures.test.ts` |
| Cubicles | `blender/scripts/build_cubicle.py` → `src/client/models/cubicle.glb`, `src/client/world/office/cubicles.ts` |

- New features plug in through the registries as modules of their own. See [docs/code-layout.md](docs/code-layout.md) and keep `tests/size.test.ts` green.
- Models made in Blender are built by scripts and never edited by hand. See [blender/README.md](blender/README.md).
- The people are built in code, in `src/client/world/character/figure-*.ts`: `figure-look.ts` (who each one is), `figure-body.ts` and `figure-head.ts` (their shapes), `figure-pose.ts` (how they move). Look at them in the people lab (`pnpm exec vite`, then `http://localhost:5173/lab/people.html`; its params are at the top of `src/client/lab/people.ts`).
- Rules for coding agents working on this repo are in [`AGENTS.md`](AGENTS.md). `CLAUDE.md` just imports it.
- **Releases.** `make release` builds the office for macOS and Linux (arm64 and x86-64) into `dist/release`, one tarball each with a `SHA256SUMS`. Pushing a `v*` tag that matches `package.json`'s version runs the checks and publishes those as a GitHub release ([`.github/workflows/release.yml`](.github/workflows/release.yml)), which is what `install.sh` downloads. Nothing else publishes one.

## More docs

- [Features](docs/features.md): everything in the office, room by room
- [Agents](docs/agents.md): providers, models and effort, Antigravity, and what shows inside a worker
- [How it works](docs/how-it-works.md): the architecture and security notes
- [Configuration](docs/configuration.md): every command-line option, and where the office keeps its data
- [Office API](docs/office-api.md): driving the office over HTTP, and scheduled jobs
- [Maps](docs/maps.md): the castle and the space station
- [Code layout](docs/code-layout.md): where the code lives, and how to add a feature or an agent provider
- [Moving the server to Go](docs/go-port.md): what is ported so far and how to try it

## Credits and license

- **Base:** [AgentSystemLabs/agent-office](https://github.com/AgentSystemLabs/agent-office), MIT, © 2026 AgentSystemLabs. This repository started as an import of it, and most of the office is their work.
- **License:** [MIT](LICENSE). The upstream copyright notice is kept.
