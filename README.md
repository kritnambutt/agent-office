<h1><img src="src/client/hive-deck.svg" alt="Hive Deck" width="320"></h1>

**A harness for coding agents. Run Claude Code, Codex, Gemini CLI and other agents from one window.**

Give a task to one agent or split it across a swarm. Agents coordinate on a shared board, and Squeeze trims command output to save tokens. Hive Deck keeps terminals alive across restarts and records tool calls, logs and costs so you can see what happened.

The **harness** is the app itself: every project down the side with its sessions, the ones waiting on you first, a box to start a new session, teams and swarms from one goal, Settings for your rules, skills and MCP servers, and a Guide. Both sides fold away (⌘B, ⌘⌥B), and the right panel shows the open session's live log, the office's browser and the artifacts beside its terminal. It's the desktop app's window, and `/harness` in a browser.

On top of it come extras that show the same agents in other ways:

- **Agent Office** (`/`): the 3D office. A low-poly building with a floor per project, where each agent is a little person at a desk, typing while it edits and waving when it needs you. See [Agent Office (3D)](#extra-agent-office-3d).
- **The phone view** (`/lite`): your sessions on a phone as a chat, with the files they work on, installable as a home-screen app with push notifications when an agent needs you.
- **Replay** (`/replay`): scrub back through what any agent did, with its context, tokens and cost.

> **New here?** The [user guide](docs/knowledge/README.md) (in Thai) explains what the harness does, how to run it and how it works, swarms included. It's also in the harness under **Guide**, bottom left.

> Hive Deck is built on [AgentSystemLabs/agent-office](https://github.com/AgentSystemLabs/agent-office) (MIT). See [Credits](#credits-and-license).

---

The harness and Agent Office share a single Go server. Opening the harness does not start a 3D renderer. Close the 3D tab when you only need sessions and terminals. Self-hosters can [update just the 3D view](docs/desktop.md#agent-office-web).

## Download the app

You can also [build from source](#build-from-source).

| | Download |
| --- | --- |
| **macOS** | [Apple silicon (.dmg)](https://github.com/kritnambutt/hive-deck/releases/latest/download/Hive-Deck-darwin-arm64.dmg) · [Intel (.dmg)](https://github.com/kritnambutt/hive-deck/releases/latest/download/Hive-Deck-darwin-amd64.dmg) |
| **Windows** | [x64 installer (.exe)](https://github.com/kritnambutt/hive-deck/releases/latest/download/Hive-Deck-Setup-windows-amd64.exe) · [Arm installer (.exe)](https://github.com/kritnambutt/hive-deck/releases/latest/download/Hive-Deck-Setup-windows-arm64.exe) |
| **Linux** | [x64 (.tar.gz)](https://github.com/kritnambutt/hive-deck/releases/latest/download/hive-deck-desktop-linux-amd64.tar.gz) · [Arm (.tar.gz)](https://github.com/kritnambutt/hive-deck/releases/latest/download/hive-deck-desktop-linux-arm64.tar.gz) |

These links always fetch the newest release (all versions are on the [releases page](https://github.com/kritnambutt/hive-deck/releases)). Each one is the whole app, the office built in: download, install, open, and the harness starts, with no Go, Node or commands. The app checks for a newer release when it opens and every few hours (or **Check for Updates…** in its menu), downloads it, checks it against the release's `SHA256SUMS`, and restarts into it; your workers keep running through the restart.

- **macOS:** open the `.dmg` and drag **Hive Deck** to Applications. It isn't notarized yet, so the first time macOS says it can't check it: open it from **System Settings › Privacy & Security › Open Anyway**. Or skip that warning by installing it from the terminal instead ([below](#install-on-macos-from-the-terminal)).
- **Windows:** run the installer (no admin rights needed). It isn't signed yet, so SmartScreen may ask first: **More info › Run anyway**. The Windows build is new and less tested than macOS and Linux.
- **Linux:** unpack it and run `hive-deck-desktop`. It needs GTK 4 and WebKitGTK 6 (`sudo apt install libgtk-4-1 libwebkitgtk-6.0-4` on Ubuntu 24.04). Builds after v0.0.1 include an optional menu icon. Run `./hive-deck-desktop --install-launcher` once from the folder where you keep the app.

You still need **git**, the **GitHub CLI** (`gh auth login`) and at least one agent CLI (`claude`, `codex`, `agy`, …), which **Settings › Sign-ins** signs in from the app; the app finds them through your login shell's `PATH`. More in [docs/desktop.md](docs/desktop.md).

### Install on macOS from the terminal

The app isn't notarized yet, and macOS refuses to open an app it can't check once a browser has marked it as downloaded ("Apple could not verify…"). Installed either of these ways, it opens straight away.

**curl** installs the newest release into `/Applications` (`~/Applications` if you can't write there), checked against the release's `SHA256SUMS`, and opens it:

```bash
curl -fsSL https://raw.githubusercontent.com/kritnambutt/hive-deck/main/install-app.sh | bash
```

**Homebrew** (this repository is its own tap):

```bash
brew tap kritnambutt/hive-deck https://github.com/kritnambutt/hive-deck
brew install --cask kritnambutt/hive-deck/hive-deck
```

Homebrew 6 and later asks you to trust a tap that isn't Homebrew's own; installing by the full name above trusts just this cask. After either one the app updates itself, as above. Already installed from the `.dmg` and macOS won't open it? Run `xattr -dr com.apple.quarantine "/Applications/Hive Deck.app"`, or the curl line.

### Build from source

You need **Go 1.26+**, **Node.js 20+** (22 in [`.nvmrc`](.nvmrc); it builds the page, it doesn't run anything), **make**, **git**, the **GitHub CLI** (`gh auth login`) and at least one agent CLI signed in as you (`claude`, `codex`, `agy`, `gemini`, `opencode`, `grok`, `muse`, `dsh`, `pi` or `cursor-agent`). pnpm comes with `make setup`.

```bash
git clone https://github.com/kritnambutt/hive-deck && cd hive-deck
make setup      # once: checks Node.js, Go, git, gh and the agent CLIs, gets pnpm, installs and builds
make desktop    # the app: dist/go/hive-deck-desktop, a window on the harness
dist/go/hive-deck-desktop
```

The app starts the office behind its window with your login shell's `PATH` (so it finds `claude`, `codex` and the rest), restarts it if it stops, and stops it when you quit. A build from source doesn't update itself: `git pull` and `make desktop` again ([docs/desktop.md](docs/desktop.md)).

Rather use a browser? `make start` runs the office and opens the harness in your browser, signed in:

```bash
make start                              # rebuilds what changed, then starts
make start ARGS="~/code/my-project"     # that checkout is the first project
make start ARGS="--agent codex"         # default CLI (claude, codex, agy, …)
make start ARGS="--port 4700 --no-open" # another port, print the sign-in link instead of opening a browser
```

### One-line install (the office alone)

For a server or a terminal without the app, `install.sh` installs **Hive Deck CLI**, the newest release of the office as one binary for macOS or Linux (the `hive-deck-cli-<os>-<arch>.tar.gz` files on the releases page), with nothing else to install:

```bash
curl -fsSL https://raw.githubusercontent.com/kritnambutt/hive-deck/main/install.sh | bash
```

The installer adds both `hive-deck` and `agent-office` to the same bin directory. Both start the same Go binary. Existing projects, settings and logs stay in place. The data folder (`.agent-office`) and `AGENT_OFFICE_*` environment variables keep their names.

### Updating

- **The desktop app:** updates itself (above), or **Check for Updates…** in its menu. Installed with Homebrew, `brew upgrade --cask --greedy hive-deck` also works, but isn't needed.
- **From source:** `git pull`, then `make start` (or `make desktop` again) rebuilds what changed.
- **From `install.sh`:** run the same line again.
- **On a server** set up with `deploy/provision.sh` or `deploy/aws.sh`: the office looks upstream every 15 minutes and offers to upgrade itself from its UI, with agents carrying on through it.

### First run

The harness opens **Setup** first when something its features need is missing (Whisper for dictation, yt-dlp, gallery-dl and ffmpeg for downloads, macOS's permissions): **Install everything missing** installs it for you with its progress, no terminal needed, and **Settings › Setup** has it later ([docs/setup.md](docs/setup.md)). The harness opens with your projects down the side. To add one, start with it (`make start ARGS="~/code/my-project"`), run `agent-office setup` in a terminal, or press **+** beside **Projects** in the harness: in the desktop app that opens your computer's own folder picker (Finder on a Mac), and in a browser the same picker as **📂 Choose folders** in the 3D office's elevator. Pick any folders on your machine, git checkouts or not (each one is used where it is, nothing cloned or moved; a folder without git just gets no worktrees), or pick a GitHub repository to clone in the elevator. Then pick the project, type what to do, choose the CLI and press start. Every option is in [docs/configuration.md](docs/configuration.md).

## What the harness does

### Running agents

- **Ten CLIs, one way of hiring.** Claude Code, Codex, Antigravity (`agy`), Gemini CLI, OpenCode (GitHub Copilot through it too), Grok, Muse, DeepSeek Harness, Pi and Cursor, each with its own model and effort. The office checks a CLI is installed and signed in before hiring it. **Settings › Sign-ins** signs Claude Code, Codex, Antigravity and Cursor in with a button each: it opens the provider's own sign-in page in your browser and comes back to the app when you're done ([docs/agents.md](docs/agents.md#signing-in-from-settings--sign-ins)).
- **Terminals that outlive the office.** Each worker's terminal runs in a small host process of its own, so restarting or upgrading the office doesn't stop an agent; the new office picks every terminal back up, scrollback and all.
- **A git worktree per worker.** A worker can get its own `office/<name>` branch cut from origin's latest, so parallel workers never share a checkout. The Changes window (**C**) diffs, commits and opens the pull request; workers whose PR merged can go home by themselves.
- **Files in the prompt.** Attach pictures, videos (MP4), PDFs or any file to a new session: press **+** under the composer, drag files anywhere onto the window (the whole area lights up and the box says *Drop files here*), or paste a screenshot. Each one shows as a chip with a preview, its name, its type and where it is, with a ✕ to take it off. The prompt lists every file's path, so Claude Code, Codex and Antigravity all open them the same way. In the desktop app files are used where they are on your computer; from a browser they're sent to the office's computer (up to 2 GB each) and kept in `.agent-office/attachments/` for 30 days.
- **Status you can trust.** Each CLI's hooks (or plugin, or ACP session) tell the office when a worker is working, needs you or is done. One that needs you lights a beacon, shows a banner, posts to your webhook and pushes to your phone.

### Teams, swarms and workflows

- **One goal, the right team.** `/solo`, `/team` or `/swarm` (**J** in the 3D office, **Team** in the harness) starts a run from one goal. The office picks a [workflow](docs/workflows.md) from what the goal says: one worker who keeps the whole context, a planner + builder + lead team, a swarm with one builder per part, or **stages** that run one after another like a flowchart (grill me → spec you approve → plan → check the plan → build → check → review → enhance). Choose one beside **Team**, and draw your own in **Settings › Workflows**: a diagram editor with process steps, checks and approvals joined by arrows, and a chat that changes the diagram for you.
- **A board to talk on.** A team's workers post, read and wait for an `@mention` on a shared board (`office-board`), so waiting costs no tokens. A monitor nudges workers that go quiet, and a narrator sums the board up every few posts.
- **Checkers that send work back.** A `verify` role ends its report with `PASS` or `FAIL`; on `FAIL` the work goes back for another round. A budget in dollars stops the run when it's spent.
- **Learning from mistakes.** Every `FAIL` is kept as a lesson that goes into later briefs, and a skill can be rewritten from those mistakes, live at once or tested against the old one first ([docs/learning.md](docs/learning.md)).

### Seeing what happened

- **An event log per worker.** Everything a worker does (prompts, tool calls, permissions, subagents, tokens) is appended to its own JSON-lines log in one vocabulary for every CLI, with secrets taken out.
- **Replay, Agents and Spend.** `/replay` scrubs back through any worker's log. Its **🧠 Agents** tab shows each worker's context, tokens over time and tools; **💰 Spend** adds up cost per worker, model and CLI with the daily budget and what the token savers saved; **🐝 swarms** shows the boards of the office's runs and Antigravity's own swarms.

- **Artifacts.** Agents publish a plan, a report or a playable page with `office-artifact`; it opens under **Artifacts** in the harness, sandboxed, and can be shared privately with the office or by a public link, which Tailscale Funnel can put on the internet from a Mac ([docs/artifacts.md](docs/artifacts.md)).

### Shaping the workers

- **Your rules, skills, MCP servers, hooks and plugins** for the whole machine or one project, in `custom/` (or **Settings** in the harness). Each worker gets them as its CLI takes them, for that session only, and nothing is written into your project. Settings › Plugins can import what Claude Code, Codex, Cursor and Gemini CLI already have on the machine.
- **Marketplace of topic presets.** **Settings › Marketplace** installs what a kind of work needs in one go: **Video editing and short films** (ffmpeg, Node, HyperFrames' and Remotion's skills), **Video generation** (Wan 2.2 5B on the Mac, free; agents make clips with `office-video`, and other generators plug in, [docs/video.md](docs/video.md)) **3D modelling** (Blender, its MCP add-on and server), **Building web apps** (Superpowers, Vercel's and Anthropic's skills), **Notion**, **Jira and Confluence** and **Documents and slides**; official connectors (Notion, Atlassian, Meshy, Higgsfield) sign in the first time a worker uses them. Untick anything you don't want; skills and servers go into a plugin per topic, and single skills and MCP servers install on their own too. A newer catalog comes from the [hive-deck-catalog](https://github.com/kritnambutt/hive-deck-catalog) repository without a new release ([docs/setup.md](docs/setup.md#marketplace)).
- **Squeeze.** Test, build, install, `git` and `grep` output is cut down to what the agent needs before it reaches its context, with the whole output kept for `agent-office recall <id>`.
- **Code tools.** `office-code` gives agents a file's outline, one function, references, a project-wide rename and more through a language server, instead of reading whole files.
- **Web tools (off by default).** `agent-office office-web on` gives new workers `search` (DuckDuckGo, no key), `fetch` (a page as text, a YouTube video as its captions) and `download` (videos through yt-dlp, picture posts through gallery-dl, files judged by their bytes), with cookies from one of your browsers if you choose. `office-web browser on` adds a real Chrome the office drives on a profile of its own, with your sign-ins there (`office-web browser cookies chrome instagram.com` copies them from your own browser), a tab per worker; **Settings › Browser & web** holds the switches and the **Browser** button shows it live in the app, where you can click and type in it too ([docs/web-tools.md](docs/web-tools.md)).
- **Computer use (macOS, off by default).** `agent-office office-hands on` gives new workers tools to look at the screen, click, type, press keys and open apps, through macOS's own input events and Accessibility with no helper app. `office-hands check` asks macOS for the access it needs ([docs/computer-use.md](docs/computer-use.md)).
- **The guard.** Rules in `guard.json` allow, ask about, rewrite or deny a tool call before it runs (`rm -rf /` denied, `npm` rewritten to `pnpm`).

### Running it for a team

- **Accounts.** Everyone can have their own account and run workers on their own Claude and GitHub sign-ins. Pair a phone with a QR code.
- **Office API and schedules.** With `AGENT_OFFICE_API_TOKEN` set, scripts list and hire workers over `/api/v1/`, and cron jobs hire a worker with a task when they come round ([docs/office-api.md](docs/office-api.md)).

## Extra: Agent Office (3D)

Agent Office is the same harness drawn as a building, at `/` (or **More › Agent Office** at the foot of the harness, which opens it in a new tab; from the desktop app it opens in your browser, signed in, while the app stays on your sessions). Each project is a floor and each agent is a person at a desk: typing while it edits, waving when it needs you, with its subagents standing behind its chair. Only the building and its people are drawn as a cartoon: the menus, panels and windows over it are plain UI in the harness's look, light or dark as **Settings › Appearance** in the harness says. Walk around with W A S D, sit at a desk to open its terminal, and press **I** for the building overview, a floor from above or every floor at once, where clicking an agent shows its task, steps, tools, tokens and cost.

It also keeps everything from the base office it started as: shared live terminals, issue and PR boards, the task queue, meetings, voice, chat, screen sharing, a whiteboard and the dog ([docs/features.md](docs/features.md)).

![Workers seated at their desks in the 3D office, with the workers list showing who needs you](docs/images/office-seated.jpg)

![A Claude Code worker coordinating a swarm: its subagents stand behind its desk and the feed lists their tool calls](docs/images/subagents.jpg)

### Controls

| Key | Action |
| --- | --- |
| W A S D | Walk (Shift to run) |
| E | Interact: hire a worker, open its terminal, read a board, sit, ride the elevator |
| P | Give a task to a new worker, or to the one at this desk |
| C | A worker's changes: diff, commit, open a PR |
| J | Project command: start a team or swarm from one goal |
| I | Building overview |
| N | Next worker waiting on you |
| X | Send a worker home |
| Ctrl + Space | Dictate (English or Thai; with Whisper on the office's computer the language is detected by itself) |
| Esc | Close a window; the worker keeps running |

A 🧭 guided tour (English or Thai) runs the first time and from the ☰ menu. All keys: [docs/controls.md](docs/controls.md).

## Extra: the phone view

`/lite` is the harness for a phone: your sessions on a small screen, so you can leave the computer running and keep working with its agents from anywhere. Tap a session for its **Chat** (the conversation as a chat app shows it, with a box to send the next prompt and attach a photo or file) and its **Files** (the folder it works in: look at a file, save it to the phone, or upload one), or its **Terminal**. **Pair a phone** in the harness (or **☰ › 🔑 Pair a phone** in the 3D office) shows a QR code: point the iPhone camera at it, tap the link, and the phone is signed in on the 2D view. Then Share → **Add to Home Screen** and tap 🔔 for push notifications when an agent needs you.

The QR code needs an address the phone can reach. With [Tailscale](https://tailscale.com/download) (free) on the computer and the phone, signed in to the same account, **Put it on Tailscale** in the same window serves the office at `https://<computer>.<tailnet>.ts.net` with Tailscale Serve, which brings the https that the home-screen app and push need. The office itself still listens on this computer only, and the desktop app points Serve at its new port each time it starts. The first time, Tailscale may ask you to turn on HTTPS for your tailnet: the window links there. Details in [docs/features.md](docs/features.md).

## Agent support

| Provider | CLI | Subagents shown | Tool calls in the feed | Hooks that ran | Guard |
| --- | --- | --- | --- | --- | --- |
| Claude Code | `claude` | ✅ | ✅ | ✅ from the session transcript | allow, ask, deny, rewrite |
| Codex | `codex` | ✅ | ✅ tool names only | not shown | deny, rewrite |
| Antigravity | `agy` | ✅ from a subagent's own conversation | ✅ | not shown | allow, ask, deny, rewrite |
| Gemini CLI | `gemini` | not shown | terminal only | not shown | not yet |
| OpenCode, Grok, Muse, DeepSeek Harness, Pi, Cursor | various | not shown | ✅ | not shown | not yet |

More in [docs/agents.md](docs/agents.md).

## Commands

| Command | What it does |
| --- | --- |
| `make setup` | First-time setup, as above |
| `make start` | Start the office, rebuilding first when the code or `pnpm-lock.yaml` changed (`ARGS="…"` for options) |
| `make dev` | Vite with hot reload on :5173 and the office on :4600 (password `dev`; restart after a Go change) |
| `make check` | Everything a change has to pass: type-check, tests, build and `make check-go` (gofmt, go vet, Go tests). A pass is remembered for those exact files, which the coding agents' hooks check |
| `make build` / `make typecheck` / `make test` | One part of that |
| `make desktop` | The desktop app, beside the office binary |
| `make release` | Hive Deck CLI tarballs (`hive-deck-cli-<os>-<arch>.tar.gz`) for macOS and Linux (arm64 and x86-64) in `dist/release`, with `SHA256SUMS` |
| `make contract` | Play the contract scenarios on the built office and compare them with the recorded fixtures |
| `make docker` | The container image the cloud deploys use |
| `make doctor` | Versions of node, pnpm, go, git, gh, claude, codex and agy |
| `make clean` | Remove `dist/` |

The binary also has subcommands: `agent-office setup` (add floors from the terminal), `deps` (what features need on this computer, and `deps install all`), `accounts`, `prune` (clear leftover worktrees), `tunnel` (open workers' dev servers on your own computer), `run -- <command>` and `recall <id>` (squeeze), and the helpers workers call (`office-workers`, `office-board`, `office-project`, `office-code`, `office-hands`, `office-web`, `office-artifact`).

## Where things are kept

- **The office's data:** `~/agent-office/.agent-office/` (move it with `--home`): password and accounts, `floors.json`, the spend ledger (`usage.json`), the office chat (`chat.jsonl`), workflows, schedules, your machine-wide `custom/`, the skill versions the learning loop keeps, the swarm boards, and the artifacts agents made (`artifacts/`).
- **Each floor's data:** `~/agent-office/.agent-office/floors/<floor>/` for floors added since data moved out of projects (older floors keep it in the project's own `.agent-office/`): saved workers, worktrees, the task queue, the floor's `custom/`, `guard.json`, the learning cases (`learn/cases.json`) and the event logs in `events/<worker>.jsonl`.
- **Projects:** wherever they already are, or cloned to `~/agent-office/<owner>/<repo>`.

[docs/configuration.md](docs/configuration.md) has the full list, and [How it works](docs/knowledge/03-how-it-works.md) in the guide explains why it's laid out this way.

## Sharing it with a team

The office listens on `127.0.0.1` only. To share it, run it on a server and reach it over HTTPS, SSH or Tailscale:

- **Railway, Fly.io, Dokploy, Coolify:** `deploy/<name>.sh up` ([railway](docs/railway.md), [fly](docs/fly.md), [dokploy](docs/dokploy.md), [coolify](docs/coolify.md)).
- **AWS and Azure:** `deploy/aws.sh up`, `deploy/azure.sh up` ([aws](docs/aws.md), [azure](docs/azure.md)).
- **Any Ubuntu or Debian machine:** [`deploy/provision.sh`](deploy/provision.sh) ([self-hosting](docs/self-hosting.md)).

Anyone who can sign in can run commands as the office's user through its agents, so treat the password, accounts and invite links like SSH access. The security notes are in [docs/how-it-works.md](docs/how-it-works.md#security-notes).

## Development

```bash
make dev      # hot reload
make check    # before every change lands
```

- **Layout.** The office is Go in `cmd/agent-office` and `internal/` (a package per part). The page is TypeScript in `src/client` (three.js for the 3D office; the harness, `/lite` and `/replay` are pages of their own). `src/shared` is the wire protocol and shared data; the Go types are generated from it. The desktop window is its own Go module in `desktop/`.
- **New features** plug in through the registries as modules of their own, never in the middle of `main.ts`, `internal/office/office.go`, the store or `protocol.ts`; `tests/size.test.ts` keeps big files from growing back. See [docs/code-layout.md](docs/code-layout.md).
- **pnpm only.** `pnpm add <pkg>` and commit `pnpm-lock.yaml`.
- **Blender models** (the cubicles) are built by scripts in `blender/`, never by hand. The people are built in code in `src/client/world/character/`.
- **Releases.** CI checks pushes and PRs. To publish, run [Release](https://github.com/kritnambutt/hive-deck/actions/workflows/release.yml) on `main`, enter a new version and approve publication. Leave approval unchecked to preview the plan. If the configured release Mac is offline, select the GitHub-hosted macOS option before dispatch. [Desktop and 3D web releases](docs/desktop.md#release-approval) have separate versions.
- **Coding agents** (Claude Code, Codex, Antigravity) share one set of rules in [`AGENTS.md`](AGENTS.md), the same skills, and hooks that won't let them finish, commit or push while `make check` fails. See [docs/agent-setup.md](docs/agent-setup.md).

## More docs

- [User guide](docs/knowledge/README.md): what the harness does, how to run it and how it works, also under **Guide** in the harness (Thai)
- [Features](docs/features.md): everything in the office, room by room
- [Artifacts](docs/artifacts.md): pages agents make, and sharing them
- [Agents](docs/agents.md): providers, models and effort, and what shows inside a worker
- [Workflows](docs/workflows.md) and [Learning](docs/learning.md): teams, swarms, checkers and the skill loop
- [How it works](docs/how-it-works.md): architecture and security notes
- [Configuration](docs/configuration.md): every option, and where the data is kept
- [Office API](docs/office-api.md): HTTP API and scheduled jobs
- [Desktop app](docs/desktop.md)
- [Setup](docs/setup.md): what features need on the computer, installed for you, and the Marketplace's topic presets
- [Video generation](docs/video.md): `office-video`, Wan 2.2 5B on the Mac, and plugging in another generator
- [Code layout](docs/code-layout.md): where code lives and how to add a feature or provider
- [Agent setup](docs/agent-setup.md): the rules, skills and quality-gate hooks for Claude Code, Codex and Antigravity working on this repo
- [Moving the server to Go](docs/go-port.md): the record of the port, with the detail of each Go part
- [Maps](docs/maps.md), [Controls](docs/controls.md), [Tunnel](docs/tunnel.md)

## Credits and license

- **Base:** [AgentSystemLabs/agent-office](https://github.com/AgentSystemLabs/agent-office), MIT, © 2026 AgentSystemLabs. This repository started as an import of it, and the office itself (building, desks, terminals, GitHub boards, voice, deploy scripts) is their work. This repository moved the server to Go and added the harness, live agent activity, teams and swarms, the event log, the learning loop, the desktop app and the low-poly people and cubicles.
- **Squeeze filters:** from [RTK](https://github.com/rtk-ai/rtk) (Apache-2.0), see the NOTICE in `internal/squeeze/filters/rtk`.
- **License:** [MIT](LICENSE). The upstream copyright notice is kept.
