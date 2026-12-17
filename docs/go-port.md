# Moving the server to Go

The office's server moved from Node.js (TypeScript) to Go: one `agent-office` binary that does
everything the Node server did, hooks and MCP servers included, and serves the same browser client,
which stays TypeScript. The port is done and the Node server is gone (December 2026): `make start`,
the container and every deploy script run the Go binary. This page is the record of the port: what
each part became, what changed on the way, and what the first step (PR 1, a spike) tried and
decided before any of the server was ported. The spike's code has since gone; what it checked is
now the Go tests of the part it was for (the terminal emulator's are in `internal/pty`).

Where the tables below say "the Node office", they mean the server as it was before it was
deleted; its code is in the git history. The `testdata` it recorded for the Go tests stays.

## Where the port is

| Part | State |
| --- | --- |
| Command line: every flag and variable of [configuration.md](configuration.md), `--help`, `--reset-password`, `version` | Ported (`internal/config`) |
| The data folder: `config.json` (password verifier, salt, secret, claim) and `accounts.json`, read and written the same way | Ported, so the Node and Go offices can run on the same folder |
| Signing in: office password, accounts, invites, claim link, one-time sign-in links, rate limit, session cookies | Ported (`internal/auth`, `internal/accounts`, `internal/httpapi`). A cookie from either office works in the other |
| Serving the client: pages, hashed assets, built into the binary with `go:embed` | Ported (`internal/web`) |
| `--self-signed` TLS | Ported (same certificate files) |
| Message types: every message a browser and the office send, as Go types | Generated from `src/shared` (`internal/protocol`, below) |
| Contract tests: scenarios played on a running office, recorded and compared | Every scenario plays on the Go office (`make contract`); the fixtures were recorded from the Node office and are recorded again from the Go one after a deliberate change (`--update`) |
| The WebSocket (`/ws`): coming in, the welcome, the heartbeat, signing out anyone revoked, telling admins about accounts | Ported (`internal/office`) |
| People: walking about, emotes, name and look, what they have open, voice, WebRTC signalling, chat (kept in `chat.jsonl`) | Ported. Sitting, carrying issue cards and the rooftop's drinks and games wait for the 3D office's part |
| The building: `floors.json`, the checkout the office was started in as a floor, the elevator's list, going between floors and up to the roof, the workspace folder | Ported |
| Adding a floor (below): a repository cloned with the office machine's `gh` into the workspace folder, its progress in the elevator, stopping it, a clone that outlives a restart (`cloning.json`), a checkout already on the machine (admins), the folder picker (`floor.browse`), the repositories `gh` can see (`floor.repos`), and taking a floor off (`floor.remove`, everyone on it riding to the next one) | Ported (`internal/clone`, `internal/office/addfloor.go`, `internal/office/folders.go`). `agent-office setup` clones in its own terminal, with gh's progress shown |
| ⚙️ Settings' holiday theme (`theme.json`) and the sky: made-up weather wandering in the host's time zone, or `--city`'s live forecast from open-meteo.com (`sky-place.json`), and its clock (`sky-clock.json`) | Ported (`internal/office/sky.go`) |
| The machine: CPU and memory every 5 seconds for the wall monitor and a warning while it's under pressure, and the worker limit (`--max-workers`, or ⚙️ Settings' `machine.limit` in `machine.json`) that hiring, the queue and a project's team all keep under | Ported (`internal/office/machine.go`). On macOS the CPU is what `ps` says every process uses |
| Plan limits: the 5-hour session and weekly use of each Claude account, asked of `claude -p` (`get_usage`) at most every 20 seconds, per signed-in account | Ported (`internal/limits`, `internal/office/limits.go`) |
| Team notifications: a Slack, Discord or other webhook (`--webhook`, or ⚙️ Settings' `notify.webhook`) told when a worker is hired, finishes, needs you or leaves, and ⚙️'s test message | Ported (`internal/webhook`, `internal/office/notify.go`) |
| Push notifications to phones: `/lite` as a home-screen app (manifest, `sw.js`), web push signed with the office's own VAPID key to every browser that turned it on with 🔔, at the moments the webhook posts | New in Go (`internal/push`, `/api/push`, `src/client/push.ts`) |
| Pairing a phone: a 6-digit code made on a signed-in computer (`POST /api/pair`) that signs the phone in as the same person (`POST /api/pair/use`, from `/login?pair`), once, within 2 minutes | New in Go (`internal/auth/pair.go`, `internal/httpapi/routes_pair.go`, `src/client/ui/pairphone.ts`) |
| The building overview: every floor's workers and what each has been through since the office started (tool calls by tool, failed calls, hooks, turns, the stretches of its work, every subagent it spawned), told again 400 ms after a worker changes | Ported (`internal/insight`, `internal/office/overview.go`) |
| The 🔎 search (`/api/search`): chat lines and lines of a floor's terminals with the words in them | Ported (`internal/search`, `internal/pty/search.go`, `internal/office/files.go`). The Go emulator doesn't keep which rows the terminal wrapped, so a row filled to its last column is taken to go on into the next |
| Files dropped or pasted into a terminal (`/api/term/drop`), kept in `drops/<worker>/` until the worker leaves | Ported (`internal/workers/drops.go`) |
| The meeting room: calling a debate, lead & team, map-reduce, red / blue or review panel meeting, its rounds, stopping it and clearing the table; the output committed on the meeting's branch, or the panel's review posted on the PR (`meetings.json`) | Ported (`internal/meetings`, `internal/office/meetings.go`) |
| A floor's plan: signs over its desks (`desk.label`) and building the back office out and back (`floor.expand`, `floor.shrink`), in `floorplan.json` | Ported (`internal/office/floorplan.go`) |
| What the welcome says about parts not ported yet (boards, limits, most of the settings, the dog, the cars…) | Each as a new office has it (`internal/office/later.go`), until its part is ported |
| Workers' terminals: the host process that keeps them running across restarts (`agent-office ptyhost`), the office's side of it, and the copy of each screen a browser is shown | Ported (`internal/pty`). The Go and Node offices and hosts speak the same messages, so a terminal started under one office carries on under the other |
| Workers (below): hiring an agent or a shell at a desk, its terminal and screen, typing and prompting, sending it home, naming its task, and keeping every worker across a restart (`workers.json`) | Ported (`internal/workers`) |
| Providers (below): each CLI's own command line, settings and hooks files, model and effort checks, the model lists (`/api/agents/<provider>/models`), a worker that says it can't be used, and the hook helpers (`agent-office hook`) | Ported (`internal/providers`), and `dsh` over ACP (`internal/dsh`) |
| The hook server (below): each provider's route `/hooks/<provider>`, the token check, and what every provider's hooks do to a worker's card, its subagents and its feed | Ported (`internal/office/hooks.go`, `internal/workers`) |
| Usage (below): reading what each worker spends off its transcript (Claude Code, a custom `--agent`) or rollout (Codex), the prices per model, and the office's ledger (`usage.json`: all time and per day, 90 days kept, the daily `--budget` and `--budget-pause`) | Ported (`internal/usage`, `internal/workers/usage.go`) |
| The event log (below): what every worker does, a JSON line per event in `events/<worker>.jsonl`, each CLI's hooks in one vocabulary | New in the Go office (`internal/events`); the Node office has none |
| The guard (below): rules in `guard.json` checked before a worker's tool call runs, answered in each CLI's own terms | New in the Go office (`internal/guard`) |
| Replay (below): `/api/replay` (the workers with a log, a page of one, and one followed live) and the page at `/replay` that scrubs back through a worker's log; its 💰 tab, what the workers spent per worker, model and route and what squeeze and the code tools saved them (`/api/spend`); its 🐝 tab, Antigravity's own swarms on this machine, read-only (`/api/agy-swarms`, `internal/agyswarm`) | New in the Go office (`internal/httpapi/routes_replay.go`, `src/client/replay.ts`). The Node office serves the page, which says it needs the Go one |
| Squeeze (below): a worker's plain command that a filter covers runs through `squeeze`, which cuts its output down before the agent reads it and keeps the whole of it for `squeeze --full` | New in the Go office (`internal/squeeze`), with RTK's filters (Apache-2.0) |
| The code tools (below): `outline`, `symbol`, `refs`, `impls`, `diagnostics`, `read_range`, `grep`, `edit_symbol`, `insert_symbol` and `rename`, mostly through a language server, as the `office-code` MCP server for Claude Code, Codex and OpenCode and an `office-code` command on every worker's PATH, answered on `/office/code` | New in the Go office (`internal/code`, `internal/office/code.go`) |
| Worktrees (below): a worker hired in a git worktree of its own on `office/<name>-<id>`, from origin's latest; what it holds (`worker.worktree`); one deleted from under a worker (lost) and put back (`worker.rebuild`); what becomes of it when the worker goes home (keep, worktree, all, or auto) | Ported (`internal/worktrees`, `internal/workers/worktree.go`). A worker across several floors' repositories isn't yet: hiring one says so, and one kept from the Node office keeps its worktrees |
| The 📋 task queue (below): adding, moving, retrying and clearing tasks, its limit, seating a worker per task in a worktree of its own, finishing a task with its worker's turn, and `/office/queue` for the board agents | Ported (`internal/queue`, `internal/office/queue.go`), with a task's pull request linked and its issue taken on GitHub |
| `/solo`, `/team` and `/swarm` projects (below): a roster of roles hired in turn (planner, builders together, lead), each in a worktree of its own, handing off with `office-project` to `/office/project`; stopping, retrying a paused hire, and the run kept over a restart | Ported (`internal/project`, `internal/office/project.go`) |
| ⚙️ Settings' prompts: rewriting the prompts the office writes for workers by itself (`prompts.json`), and the worker, model and effort everyone starts on | Ported (`internal/prompts`, `internal/office/settings.go`). The ports that use a prompt use the rewritten one: the task namer's and the queue's worktree note so far, the rest with their parts. The rest of ⚙️ Settings still answers as a new office has it |
| Customization (below): rules, skills and MCP servers for the machine and for a floor, handed to each CLI as it starts, with the office's own skills | New in the Go office (`internal/custom`) |
| The harness page (`/harness`) and its ⚙️ Settings for rules, skills and MCP servers (`custom.get`, `custom.set`) | Both offices serve the page; only the Go office answers `custom.*` (`internal/office/custom.go`, `internal/custom/scope.go`), the Node one with a toast |
| Hiring a CLI that isn't installed: refused at once with what to do, instead of a terminal that dies | New in the Go office (`internal/workers`) |
| The desktop app (`desktop/`, `make desktop`): a Wails window on the harness that starts the office on a free port with the login shell's environment, restarts it when it dies, and stops it with the app (see [desktop.md](desktop.md)) | New with the Go office (`internal/desktop`, and `AGENT_OFFICE_DESKTOP=1` makes the office print the line it waits for). A signed macOS `.app` comes later |
| A team's board (below): a `/team` or `/swarm` run's workers read, post and wait for an `@mention` with `office-board` on `/office/board`, and the board shows on the 🐝 swarms tab | New in the Go office (`internal/board`) |
| GitHub (below): each floor's issues and pull requests boards (refreshed every 90 seconds while the floor is busy), a pull request's checks, reviews and diff, an issue's comments, merging, commenting, closing, labels, taking an issue when a worker is hired for it, and the 🎉 when a pull request merges | Ported (`internal/github`, `internal/office/github.go`), as whoever asks (their own GitHub sign-in, below) |
| The Changes window at a desk (below): what a worker changed against the floor's branch, a file's diff, a changed picture before and after (`/api/changes/file`), committing, discarding, and pushing the branch to open its pull request | Ported (`internal/changes`, `internal/office/changes.go`), committed and pushed as whoever asks. A worker across several floors' repositories isn't yet |
| A worker's pull request (below): the one it opens itself with `gh pr create`, the one someone says is its own, opening one from its desk (`worker.pr`) with a title and body drafted from its task, and ⚙️ Settings' "go home once merged" (`leave-on-merge.json`) | Ported (`internal/workers/pr.go`, `internal/office/landing.go`, `internal/office/workerpr.go`). A worker across several floors' repositories isn't yet |
| The 3D office's toys on every floor: the basketball (`ball.*`), the cars in the garage (`car.*`, nothing saved) and the lounge jukebox (`jukebox.*`, `jukebox.json`) | Ported (`internal/toys`, `internal/office/toys.go`). Where a car may drive, which throws count and how a pasted stream link is kept match the Node office's (`scripts/go-toys-vectors.ts`); contract scenario `toys` |
| The building's map (⚙️ Settings, `map.set`, `map.json`): the office, the castle and the space station, sitting down on a seat of the map you're on (`sit`, `sit.refused`), and the floor's dungeon (`jail.json`) where a map that keeps workers puts those sent home | Ported (`internal/office/maps.go`, `internal/toys/jail.go`); each built-in map's seats and whether it keeps workers come from the TypeScript maps (`Maps` in `internal/shared`). Maps of your own (`.agent-office/maps/`) are dropped: the Go office has only the built-in ones. Contract scenario `maps` |
| Pictures on a floor's walls (`decor.add`, `decor.update`, `decor.remove`, `decor.json`) and the office fetching them for the 3D view (`/api/image`: cached 30 minutes, up to 96 MB, 15 MB a picture, sniffed when the host doesn't say) | Ported (`internal/toys/decor.go`, `internal/toys/images.go`). Where a picture ends up on its wall matches the Node office's (`scripts/go-toys-vectors.ts`); contract scenario `decor` |
| A floor's whiteboard: who has it open (`wb.open`, `wb.close`, `wb.people`), Excalidraw elements merged by version (`wb.update`, kept whole as they were drawn), pointers and the laser (`wb.pointer`), the pictures on it (`/api/whiteboard/file`), saved in the floor's `whiteboard/` 2 s after the last stroke | Ported (`internal/toys/whiteboard.go`, `internal/office/whiteboard.go`). Contract scenario `whiteboard` |
| The bookshelf (`/api/docs`, `/api/docs/file`, `/api/docs/picture`): the project's Markdown files as git lists them (walked without git), each one's title from its front matter or first heading, reading one, and the pictures a doc shows | Ported (`internal/docs`). Titles match the Node office's (`scripts/go-docs-vectors.ts`); contract scenario `docs` |
| The arcade cabinet (`cabinet.play`, `cabinet.frame`, `cabinet.leave`): one player per floor, the office following every game frame by frame and putting scores on the building's table (`arcade.json`) itself | Ported (`internal/arcade`). Frame checks and clear points match the Node office's (`scripts/go-arcade-vectors.ts`); contract scenario `cabinet` |
| The dog on every floor (`dog.pet`, `dog.name`, `dog.breed`, `dog.coat`): its day (napping under busy desks, following people, barking at a worker that needs input) on the office floor's walking grid, and its name, breed and coat in the floor's `dog.json` | Ported (`internal/dog`). The grid is made in TypeScript (`shared.OfficeNav`); walkable spots, routes, legs and names match the Node office's (`scripts/go-dog-vectors.ts`); contract scenario `dog` |
| The board agents (`station.prompt`): asking the agent by a board hires it there with its brief ahead of the request (and again when it starts over with no session), or types the request into its session; `office-queue` on their PATH | Ported (`Manager.Station` in `internal/workers`, `internal/office/stations.go`; `agent-office office-queue` is `internal/officequeue`, matching `bin/office-queue.js` per `scripts/go-office-queue-vectors.ts`); contract scenario `stations` |
| The floor's workers for the agents (below): `agent-office office-workers` on every worker's PATH, the same as an MCP server for Claude Code, Codex and OpenCode, and `/office/workers` on the hook server (list, hire, send home, tell) | Ported (`internal/officeworkers`, `internal/office/officeworkers.go`), with saying which pull request is a worker's (`/pr`) and sending home everyone whose work merged (`home --merged`) |
| Accounts from ⚙️ Settings (`accounts.*`: listing, inviting, cancelling an invite, roles, revoking, the shared password) and `agent-office accounts` | Ported (`internal/accounts`, `internal/office/accounts.go`) |
| Everyone's own Claude and GitHub sign-ins (below): signing in from the office (`claude auth login`, `gh auth login --web`), a pasted token, an admin on the office's own, and their workers, commits, pull requests and GitHub clicks running as them | Ported (`internal/signins`, `internal/office/signins.go`). Each account's Claude plan limits aren't yet: everyone sees the office's |
| `agent-office prune`: worktrees and office/* branches no worker uses any more, keeping anything that holds work | Ported (`internal/prune`, `Trees.List`). Its output matches the Node office's line for line |
| `agent-office setup`: the workspace folder, checkouts already on the machine, signing `gh` in, and picking repositories to clone as floors; or, given `--projects`, `--project` or `--local`, just that and nothing asked | Ported (`internal/office/setup.go`). Its scripted output, files and exit codes match the Node office's |
| Upgrading the office from its UI (`upgrade.check`, `upgrade.start`): looking upstream every 15 minutes, building the newest version beside the running one (`corepack pnpm install`, then `make build-go`), swapping it in and restarting into it | Ported (`internal/upgrade`) |
| Team invites over SSH (`team.get`, `team.invite`, `team.remove`): GitHub users' keys installed by the helper `deploy/provision.sh` puts in place, and the SSH address teammates tunnel to | Ported (`internal/team`, `internal/office/team.go`) |
| The 🌐 Services board: the web servers workers start, found every 4 seconds and credited to the worker whose terminal started them; service tunnels (`localhost:5173` through the office's port, or the tailnet's `:5173`) relayed to them, WebSockets too, behind the sign-in; on a tailnet, Tailscale Serve kept pointing their ports at the office | Ported (`internal/services`, `internal/relay`, `internal/tailnet`, `internal/office/services.go`) |
| `agent-office tunnel`: every worker's web server opened on your own computer, over SSH or at the office's address, signed in like a browser with the session kept in `~/.config/agent-office/tunnel.json` | Ported (`internal/tunnel`) |
| Workers across repositories | Not yet: the Go office says so when one is asked for |

### Trying it

With Go 1.26 installed:

```sh
make start ARGS="--port 4700"   # builds the client, then the binary into dist/go/agent-office, and starts it
make check-go                   # gofmt, go vet and the Go tests
```

`make start`, `make dev`, the container image and every deploy script run the Go office. Go code
lives in `cmd/agent-office` and `internal/`; `go test ./...` would also walk `node_modules`, so the
Makefile names `./cmd/... ./internal/...`. A server set up before the switch needs Go: run its
deploy script (or `deploy/provision.sh`) again, which installs it.

Values the two servers must agree on (the help text, worker limit, weathers, agent providers, the
looks people pick from, emotes, where the elevator is) are
generated from `src/shared` and `src/server/config.ts` into `internal/shared/shared_gen.go` by
`node --import tsx scripts/gen-go-shared.ts`; `tests/go-shared.test.ts` fails when it's out of date.
`internal/auth/testdata/node.json` holds a password hash and cookies made by the Node office
(`scripts/go-auth-vectors.ts`), which the Go tests check it accepts.

## Decisions

| Question | Decision | Why |
| --- | --- | --- |
| Terminal emulator for the PTY host's screen copies | [`github.com/charmbracelet/x/vt`](https://github.com/charmbracelet/x/tree/main/vt) (MIT), our own copy with small patches (`internal/pty/vt`), and our own snapshot writer | With the patches it holds exactly the screen xterm.js holds on every trace tried (below) |
| PTY | [`github.com/aymanbagabas/go-pty`](https://github.com/aymanbagabas/go-pty) (MIT) | `creack/pty` underneath on macOS and Linux, ConPTY on Windows. `creack/pty` alone has no Windows. The office itself doesn't build for Windows (WSL works), so releases are macOS and Linux only |
| WebSocket | [`github.com/coder/websocket`](https://github.com/coder/websocket) (ISC) | Small, context-based, maintained |
| MCP servers (`office-workers`, queue, project, and later `office-code`) | Our own JSON-RPC on stdio for `office-workers`, as `bin/office-workers.js` has it; [`github.com/modelcontextprotocol/go-sdk`](https://github.com/modelcontextprotocol/go-sdk) (MIT, moving to Apache-2.0) still the pick for new ones | `office-workers` answers byte for byte as the Node one does (its tools, its instructions, its errors), which a test checks; it's small enough not to need the SDK |
| Go version | 1.26 | `coder/websocket` and the current `x/vt` need it |
| Protocol types | Generated from `src/shared` (TypeScript stays the source of truth) | Every one of the 189 message types round-trips through the generated Go |
| Fallback if the emulator had failed | Replay the raw bytes to xterm.js | Not needed: the emulator passed |

## The terminal emulator

The PTY host keeps a copy of every worker's screen, so a browser that opens a terminal, or an office
that restarts, gets the screen and its scrollback back. Today that copy is `@xterm/headless` and its
snapshot is the serialize addon's (`src/server/ptyhost.ts`, `src/server/screen.ts`). In Go it has to
be a Go emulator, and the browser (xterm.js) has to be shown the same screen.

**How it was checked.** `scripts/pty-record.mjs` (then `spike/go-port/record.mjs`) runs a program in a real PTY at 120×40 and records
every byte it writes, with the keys sent to it. The spike's `compare.mjs` fed a recording to xterm.js and to
each Go emulator, and at checkpoints through it compares, cell by cell (character, width, colours,
bold/dim/italic/underline/inverse/strike/hidden), plus the cursor, the alternate screen, the title and
the scrollback:

- **direct**: the Go emulator's own screen against xterm.js's,
- **replay**: a fresh xterm.js fed the Go snapshot against xterm.js fed the recording, which is what a
  browser attaching would see,
- **baseline**: a fresh xterm.js fed xterm.js's own snapshot, which is what the office does today.

**Recordings** (now in `internal/pty/testdata/traces/`): Claude Code's first-run screens (an Ink app: box
drawing, 256 colours, links, spinners, arrow keys), vim with a split and Thai and emoji typed in, tmux
with two panes, less, a coloured `ls`, and a stress program covering colours, styles, Thai, CJK and
emoji, tabs, OSC 8 links, OSC 9;4 progress, wrapping at the edge, insert/delete, insert mode, scroll
regions, 3,500 lines of scrollback, cursor save/restore, mouse and paste modes and the alternate
screen.

**Results** (cells that match, averaged over the checkpoints, worst checkpoint in brackets):

| Recording | Checkpoints | `x/vt` unpatched (direct / replay) | `x/vt` patched (direct / replay) | xterm.js snapshot today |
| --- | --- | --- | --- | --- |
| Claude Code first run | 19 | 100% / 100% | 100% / 100% | 100% |
| vim | 25 | 100% / 100% | 100% / 100% | 99.9% (98.8%), cursor wrong at 4 |
| tmux | 30 | 100% / 100% | 100% / 100% | 100%, cursor wrong at 22 |
| less | 18 | 100% / 100% | 100% / 100% | 100% |
| coloured `ls` | 5 | 100% / 100% | 100% / 100% | 100% |
| stress | 40 | 99.8% (90.9%), scrollback 91% | 100% / 100%, scrollback 100% | 100% |

The patched emulator matched xterm.js on every cell, cursor and scrollback line of every checkpoint.
Its snapshot even puts the cursor back where it was in vim and tmux, where today's xterm.js snapshot
doesn't.

**The four patches** the spike found (now in `internal/pty/vt/office.patch` with the ones below):

1. `CSI u` (restore the cursor saved by `CSI s`) was missing, so a program that saves and restores
   the cursor that way wrote in the wrong place.
2. A scroll region that doesn't start at the top of the screen pushed lines into the scrollback.
   xterm only does that for a region that starts at the top.
3. A wide character arriving at the last column was dropped. xterm moves it to the next line.
4. Character widths follow xterm.js instead of grapheme clusters. The browser's xterm.js (no
   Unicode 11 addon) gives every character its own cell with Unicode 6 widths, so 🙂 is one cell and
   Thai ำ (sara am) is a cell of its own. The emulator used clusters, so after Thai or emoji text the
   cursor was in a different column from the browser's. The width table is generated from xterm.js
   itself (`scripts/gen-go-pty.ts`), so if the client ever loads the Unicode 11 addon, the table
   is generated again from that.

Patches 1 to 3 are bugs worth sending upstream. Until they land, the office carries its own copy of
the package (MIT, with its licence) under `internal/pty/vt`, with the patches and the recordings as
its regression test.

**Things the Go side has to do itself**, found on the way:

- The emulator answers queries (device attributes, XTVERSION) by writing to an input pipe. Something
  must keep reading it, or `Write` blocks once the pipe fills.
- It keeps no public copy of the main screen while the alternate screen is up. The office's copy
  exposes the one it keeps.
- OSC 8 links are kept in the cells. xterm.js shows them underlined, and the Go snapshot writes them
  back as links, so they stay clickable after a reload (today's snapshot turns them into plain
  underlines).
- OSC 9;4 (Claude's busy/idle report) and the mouse encoding (`screen.ts`) are followed with handlers,
  as today.
- The serialize addon doesn't put back the scroll region (`DECSTBM`). The Go snapshot does (PR 6).

**As the office runs it (PR 5).** The checks above are now tests. `scripts/gen-go-pty.ts` feeds
every recording, plus made-up cases for resizing, titles, wide and combining text and a full reset,
to xterm.js and writes what it shows into `internal/pty/testdata/screens.json`, 153 checkpoints in
all. The Go tests (`make check-go`) feed the same bytes to the Go screen and require every cell, the
cursor, the alternate screen, the title and the scrollback to match at every checkpoint, both on
the Go screen and on a fresh one fed its snapshot. `tests/go-pty.test.ts` (in `pnpm test`, so CI
runs it without Go) replays the Go snapshots kept in `testdata/snapshots.json` in xterm.js and
requires the same, and fails when the generated files are out of date. Porting it turned up more to
fix, all in `office.patch`:

- Resizing: when the rows shrink below the cursor, xterm.js moves lines off the top into the
  scrollback, and when they grow with the cursor on the last row it brings them back. The emulator
  cut the bottom off and left blank rows. The copy now resizes like xterm.js, on both screens.
- Switching to the alternate screen moved the cursor to the top left; xterm.js leaves it.
- A title with a semicolon in it was dropped.
- The alternate screen kept a 10,000-line scrollback nobody reads.

One difference is left: xterm.js rewraps long lines when the width changes, and the copy doesn't, so
after a resize a browser that attaches later sees old lines wrapped at the old width. Programs
redraw their own screen on a resize, so this only touches the scrollback.

**Speed.** Feeding the stress recording 50 times: Go 18 MB/s, xterm.js 27 MB/s, snapshot included.
Agent CLIs write kilobytes a second, so either is far more than needed.

## Workers

`internal/workers` is a floor's workers (`src/server/workers/manager.ts`), and `internal/office/workers.go`
their messages: `worker.spawn`, `.resume`, `.kill`, `.attach`, `.detach`, `.prompt` and `term.input`,
`.typing` and `.resize`. Each floor has its own terminal host, as in the Node office. What it does:

- Hires at a desk (not one of the back office's until it's built, nor a board agent's kiosk or the
  meeting table), names the worker and gives it a colour, and starts the provider's CLI with the
  command line its adapter makes (Providers, below), or a login shell for a shell worker. A CLI not
  on the office's PATH starts through a login shell, as in the Node office.
- Mirrors each screen to the floor (`screen` frames, changed rows every 250 ms and the whole screen
  every 8 s), sends a terminal's output to whoever has it open, and a snapshot to anyone who fell
  behind once they catch up.
- Follows a provider's OSC 9;4 busy reports and terminal title, marks a Claude worker that stays
  quiet 12 s after starting as needing input (a trust or login prompt), and one whose screen says it
  can't be used (signed out, out of credit) as needing a human, with the reason.
- Names its task with `claude -p` and Haiku (`src/server/tasks.ts`), with the prompt as the label
  until then.
- Saves `workers.json` in the Node office's format. On a restart (SIGTERM) the terminals keep
  running in the host and the next office takes them back; on Ctrl+C they stop. A worker cut off
  mid-turn is resumed with the same "continue" prompt. Keys this office doesn't use yet (the usage
  tracker, a provider's saved session, the owner) are written back as they were read, so switching
  between the two offices loses nothing.

Its contract scenario (`workers`) plays on both offices. A terminal snapshot is compared by the text
it shows: the two offices write the same screen in different escape sequences, and the Go one's are
checked against xterm.js in `tests/go-pty.test.ts`.

## Providers

`internal/providers` is `src/server/agents/` and `src/server/models.ts`: one adapter per provider,
registered in the Node office's order, which the workers manager asks how to start a worker.

| Provider | What its adapter does |
| --- | --- |
| `claude` | Writes `claude-hooks.json` (the hooks and the read-only MCP tools it may use) and passes it with `--settings`, then `--model`, `--effort`, `--disallowedTools` at the queue's station, `--resume`, and the prompt after `--` |
| `codex` | Its hooks as `-c hooks.<Event>=…`, `--model` and the effort, `--no-alt-screen`, `resume <session>`, and a token of its own for each start |
| `antigravity` (`agy`) | Adds the office's entries to the folder's `.agents/hooks.json` while one of its workers runs there and takes them out after (kept out of git), then `--model`, `--effort`, `--conversation`, `--prompt-interactive` |
| `cursor` | The same with `.cursor/hooks.json`, keeping the file's own indent; `--trust`, `--resume=` or `--model` |
| `opencode` | A plugin file and `OPENCODE_CONFIG_CONTENT` merged with yours; `mini --standalone` for version 2 |
| `grok`, `muse` | A home of their own under the data folder with the hooks in it, linked to your sign-in |
| `pi` | Its extension file and a sessions folder per worker |
| `gemini`, `custom` | The model and the prompt; a custom command as you wrote it |
| `dsh` | Talks ACP, not a terminal (below): its profile and the patch that keeps its sessions under the floor's data folder |

### DeepSeek Harness over ACP

`internal/dsh` is `src/server/dsh.ts` and `src/server/workers/acp.ts`. A `dsh` worker has no
terminal: the office starts `dsh --profile acp`, speaks JSON-RPC to it over stdio, and draws its
answers, thinking, tool calls and approval cards on the worker's screen in DSH's own colours. Keys
typed into that screen are echoed and sent as a prompt on Enter; at an approval card Enter allows
once, Escape rejects and a number picks a choice. The usage it reports is saved with the worker.
On a restart its child can't outlive the office, so it comes back offline and resumes its session.

`internal/actions` is `src/shared/actions.ts` (what a tool call or a command is acted out as), which
the DSH renderer and the hooks use.

`scripts/go-dsh-vectors.ts` writes `internal/dsh/testdata/node.json` (what the Node renderer draws
for runs of updates, its approval cards, and whole sessions played against the fake ACP agent in
`tests/fakes/`) and `internal/actions/testdata/node.json`. The Go side has to match them exactly,
sessions included, which its tests play against the same fake agent when `node` is on the PATH.

`testdata/node.json` holds what the Node adapters make for 34 launches, the folder `hooks.json`
steps and the hook helpers' posts and answers (`node --import tsx scripts/go-provider-vectors.ts`
writes it again), and the Go adapters are tested against it.

The Node office runs a `.cjs` helper for each provider's hooks. The Go binary is its own helper:
`agent-office hook <provider> <event>` reads the hook's JSON, trims it the same way and posts it to
the office, so a Go office needs no Node. Antigravity's `hooks.json` is shared with the Node office
and names `$AGENT_OFFICE_NODE "$AGENT_OFFICE_AGY_HOOK"`, so the Go office points those at `/bin/sh`
and a two-line script that runs the binary. The helpers post to the hook server (below).

### The hook server

`internal/office/hooks.go` is `src/server/hooks/server.ts`: a server on 127.0.0.1 only, on the port
the last office used when it's free (`hook-port` in the data folder), since workers' terminals
outlive a restart with its address in their environment. Each worker gets it as
`AGENT_OFFICE_HOOK_URL`, with its own `AGENT_OFFICE_HOOK_TOKEN`. An event is taken only from a
running agent whose provider reports on that route (a custom `--agent` on Claude Code's), with its
token; a body that isn't JSON is turned away (400) except on Claude Code's route.

What each provider's hooks do to a worker is in `internal/workers`: `lifecycle.go` (the turn as
SessionStart, prompts, tool calls, permission prompts and Stop tell it, and the statuses OpenCode's
plugin and Pi's extension report), `inside.go` (subagents and the feed around the desk),
`hooks_claude.go` and `hooks_providers.go` (each provider's payloads checked and cut down the way
the Node office does). `scripts/go-hooks-vectors.ts` plays 12 runs of events through the Node
office's hooks against a handle that logs every call and writes `internal/workers/testdata/hooks.json`;
the Go tests play the same runs and have to match every call, the card, the handle and the
provider's own state after each event. The transcript Claude Code names is kept with the worker
for its usage to be read from (below); a pull request a worker opens itself is noted once pull
requests are ported.

### Usage

`internal/usage` is `src/server/usage.ts`. A Claude Code worker's hooks name its transcript; a
moment after they fire (300 ms, so a burst of tool calls is one read) the office reads what was
added to it and its subagents' transcripts since last time, prices each message by its model,
counts a message streamed in parts once, and takes Claude Code's own `cost-state` tally where it
has one. Where it read to is kept with the worker (`tracker` in `workers.json`), so the next office
carries on from there. Codex's usage is the last `token_count` in its rollout, read only from under
its own `sessions` folder. OpenCode, Pi and `dsh` report their own, which is saved with the worker.
Antigravity CLI (`agy`) is the Go office's own: its hooks name each conversation's transcript
(`<appData>/brain/<conversation>/.system_generated/logs/transcript.jsonl` under `~/.gemini`, a
subagent's too), and every model call there is a `PLANNER_RESPONSE` line with its model and its
input, cache-read and output tokens. The office reads only such files (their real path checked,
never through a link), a step once even when a transcript is written afresh, and keeps where it
read to with the worker (`agyUsage` in `workers.json`). agy says nothing of cost and the office
has no prices for its models, so its usage is tokens with `costKnown: false`. For this the office's
`.agents/hooks.json` entry asks for `PostInvocation` too (after every model call), and the hook
helper passes on `transcriptPath` and `modelName`; the Node office's helper answers a
`PostInvocation` with `{}` and posts nothing, so either office's workers still run with it.

What is new each time is booked in the office's ledger (`usage.json`, the same file as Node's):
all time and per day, the last 90 days kept, broadcast as `usage` a moment after it changes and at
midnight. With `--budget` the office warns once a day when the day's spend passes it, and with
`--budget-pause` no agent is hired for the rest of the day (a shell still is).
`scripts/go-usage-vectors.ts` records Node's prices, messages, a transcript read as it grows (a
message in parts, a half-written line, hooks, Claude Code's tally, a file cut short), trackers
restored from saved ones and Codex rollouts into `internal/usage/testdata/node.json`; the Go tests
match all of it.

### The event log

The Node office has no event log, so `internal/events` is new. Every worker of a floor has a file,
`events/<worker>.jsonl` in the floor's data folder (mode 0600), that is only ever appended to: one
JSON line per event, numbered from 1 (`seq`) and stamped (`at`, ms). A worker is the log's unit
rather than a CLI session, since a worker carries on across sessions (each event names its
`session`). What goes in:

- what the office does with it: `hire`, `ask` (a prompt sent from the office), `resume`, `exit`,
  `home`, and an `error` when its program won't start;
- every hook its CLI posts that the hook server takes, turned into the log's own words by
  `events.Convert`: `session.start`, `prompt`, `tool.start`, `tool.end` (with `ok`), `permission`,
  `notify`, `subagent.start` / `subagent.stop`, `turn.end`, `turn.fail`, `interrupt`, `compact`,
  `step.start` / `step.end` (agy's model calls within a turn, with the `model` it names),
  and `status` / `error` from OpenCode's and Pi's plugins and `dsh`; a hook it has no word for is
  `other`, with the CLI's own name in `raw`. Each CLI's names for the same thing (`session_id`,
  `sessionId`, `conversationId`; `tool_name`, `toolName`, `toolCall.name`; Antigravity's and
  Muse's subagent conversations) come out as one;
- `usage`: what it spent since the last one, read off its transcript or reported by its CLI, so
  summing a log's `usage` gives what it spent, with the model it ran on.

A tool call's arguments are kept as JSON up to 2 KB, and past that as the first 2 KB with
`argsCut` saying how long they were; a text (a prompt, an error) the same, with `textCut`. Secrets
are taken out first: the values of fields named like one (`token`, `password`, `api_key`,
`authorization`…) and text that looks like one (API keys, GitHub, GitLab, Slack and AWS tokens,
JWTs, private keys, bearer headers, a password in a URL, `SOMETHING_TOKEN=...`). Terminal
keystrokes are never logged. A line that isn't an event (cut short by a crash, not JSON, too
long) is passed over and counted when the log is read, and the next event never lands on the
end of one. Each line is one write, so writers never mix. A log nothing was written to for 90
days is deleted, when the office starts and once a day. A log that grows past 16 MB lets go of its
oldest events down to 8 MB, its hire kept and its numbering carried on, so a worker kept on for
months still has a log that's quick to read; what it spent before then stays in the ledger.

The feed of 14 lines on a worker's card is still made the way the Node office makes it, since
the contract tests hold the two offices to the same messages; it is read from the log once Node
is cut out (step 16). `internal/events/testdata/convert.json` is what every hook in the workers'
recorded runs (`internal/workers/testdata/hooks.json`, each CLI's) becomes.

### Replay

What a worker did can be gone back over at `/replay` (⏪ on the 2D view's bar), off its floor's event
log. The page lists the floors and, on each, the workers with a log (the one written to last first,
up to 200), at work now or sent home. Pick one and its whole log is loaded (up to 50,000 events);
then scrub back through it, step it one event at a time (← →, Home, End), or play it back
(Space) at 1 to 64 times the speed it happened, with no wait between two events longer than 1.5 s.
With "Follow live" on, a worker still at work streams its new events in as they're written. Beside
the list of events, the worker as it was at the one you're on: what it was doing and for how long
(working, waiting on someone, ready, stopped, sent home), the prompt and who gave it, what it was
asking for, the tools it had running and its subagents, the last thing that went wrong, and what it
had done and spent so far (turns, tool calls, failures, model calls, tokens, cost, the guard's
decisions, models). A strip above the scrubber shows those stretches along the whole log. All of
that is folded from the log by `src/client/replay/timeline.ts`, which keeps every 256th moment so
going back and forth in a long log stays quick.

| Route (signed in) | Answers |
|---|---|
| `GET /api/replay` | `{floors: [{id, name, workers: [{id, name, provider, live, since, last, bytes}]}]}` |
| `GET /api/replay/<floor>/<worker>?after=<seq>&since=<ms>&until=<ms>&limit=<n>` | a page of its log, `{events, skipped, more}`: up to `limit` (1000 unless asked, at most 5000) events after `after`, at or after `since` and before `until`; read the next page from the last `seq` |
| `GET /api/replay/<floor>/<worker>/stream?after=<seq>` | server-sent events: each event after `after` (or the browser's `Last-Event-ID` when it reconnects), then each new one as it's written (`id` is its `seq`), with a ping every 20 s; it ends when the office closes |

A worker's hire now carries its `name`, so a replay can call it by name once it has gone home.
Saving a stretch as a GIF (plan step 9f) was built and then taken out (2026-12-16): neither
Antigravity nor Capy has one, and it does nothing for commanding agents.

Playing a worker's moves back in the 3D office itself comes with the office's part of the port
(step 17).

### Agents

The replay page's **🧠 Agents** tab (`/replay?view=agents`, **Agents** in the harness's sidebar, 🧠 on
the 2D view) folds each worker's log into a profile (`internal/agentstats`): what it's on now and
the tools it has running, its latest prompts and who gave them, about how many tokens its last model
call read (its input and cache over its calls, when its CLI reports usage per call), its compactions
and sessions, its tokens over time (bucketed to 120 points, compactions marked), each tool's calls,
failures and time, its latest 30 calls, its turns and its subagents. A worker at work refreshes every
5 s. With no worker picked, the floor's workers sit side by side (the 40 written to last): tokens,
cost, context, tool calls and the share that failed, turns and compactions, with where the floor's
tokens went and the tools that fail most. It's all off the log, so it's there after a restart and
for workers sent home, ready to compare runs.

| Route (signed in) | Answers |
|---|---|
| `GET /api/profiles/<floor>` | `{workers: [{worker, name, provider, live, last, doing, tokens, cost, context, toolCalls, toolFails, turns, compacts}], tools, failing}` |
| `GET /api/profiles/<floor>/<worker>` | `{profile, live}`: one worker's profile |

### Spend

The replay page's **💰 Spend** tab (`/replay?view=spend`) adds up the `usage` events of every
worker's log: today, the last 7 or 30 days, or all of it. It shows the total, then each worker with
what it spent (input, output, read from the cache and the share of its prompt that was, tokens,
cost) and the models it ran on, the most costly first, and the same per model; a worker's row opens
its replay. Beside that, the office's ledger (`usage.json`): today against the `--budget`, all
time, and a bar for each of the last 30 days with the budget drawn across. The two differ where
they should: the ledger counts every day the office ran, the log only since it began being kept (and
only the 200 workers per floor last at work). A cost with ≥ had some of its tokens on a model with no
price, as Antigravity's have. `events.Store.Spent` reads a log once and then only what was written
since. It also adds the workers up per route, the CLI they run on (claude, codex, opencode,
antigravity).

Under that is what the office's token savers spared the workers (`internal/savings`). Each saving is
a line in the floor's `.agent-office/savings.jsonl`: `agent-office squeeze` writes one when a filter
cut a command's output (the log is `AGENT_OFFICE_SAVINGS`, which every worker is given), and
`/office/code` writes one for an answer of `outline`, `symbol`, `refs`, `impls`, `diagnostics` or
`read_range` with the size of the files the agent would have read without it. The log keeps its
newer half past 2 MB. The tab sums them per saver, per worker and per command, in bytes handed and
kept and in tokens saved (4 bytes to a token, an estimate). Then **Slipped through uncut**: Claude
Code's shell commands whose output, 2 kB or more, went into the context with no squeeze filter for
them, by command (`git log`, `pnpm test`), read off the log, where a `tool_end` event now carries
`out`, how long the tool's answer was. Those are the ones to write a filter for. The office's ☰ menu
has the same as **💰 Tokens and savings**, on its own: today, 7 or 30 days.

| Route (signed in) | Answers |
|---|---|
| `GET /api/spend?since=<ms>&until=<ms>` | `{total, models: [tally], routes: [{route, workers, total}], workers: [{floor, floorName, id, name, provider, live, total, models}], ledger: {total, today, day, budget, pauseHiring, days: [{day, …usage}]}, saved: {runs, raw, kept, saved, by, workers, commands: [{key, name, by, runs, raw, kept, saved}], slipped: [{command, runs, out, tokens}]}}`, a tally being `{model, input, output, cacheRead, cacheWrite, cost, calls, costUnknown}` |

### Antigravity's swarms

Antigravity runs swarms of its own (a coordinator and named workers on one message board), and
leaves each on disk in its coordinator's conversation folder:
`~/.gemini/<app>/brain/<conversation>/.system_generated/swarm/`, where `<app>` is `antigravity`
(the desktop app), `antigravity-cli` (`agy`) or `antigravity-ide`. The office reads them there and
shows them on the replay page's **🐝 swarms** tab (`/replay?view=swarms`), taking no part: it
never writes to them. The tab lists every swarm found, the one posted to last first, and shows the
one picked: its goal and the plan's threads, each agent (role, phase, model, what wakes it, how many
posts it made and how many it hasn't read, its task), and the board, with `@names` and `#n`
references picked out (a reference jumps to its post) and long posts folded. An open board is read
again every 4 s while the page is in view.

| File | What the office reads |
|---|---|
| `board.jsonl` | a post a line: `seq`, `agent`, `kind` (`brief` on the coordinator's briefs), `text`, `time` (`2006-01-02 15:04:05` on the machine's own clock) |
| `members.json` | `title`, and per agent: `conversation_id`, `role`, `phase`, `model` (or `applied_model`), `wake_mode`, `last_read_seq`, `killed` |
| `plan.json` | `goal` (`title`, `line`), `tasks` per agent, `threads` |
| `swarm.json` | `backend`, `created_at` |

The format was read off a real swarm (Antigravity 2.41, read-only, its content not kept); the tests
lay out a made-up one. A post's text goes through the event log's secret scrubbing and is cut at
16 KB; a field the office doesn't know is passed over, and a file it can't read is left out.

| Route (signed in) | Answers |
|---|---|
| `GET /api/agy-swarms` | `{swarms: [{id, app, title, goal, goalLine, backend, createdAt, lastAt, posts, agents, running}]}` |
| `GET /api/agy-swarms/<id>?after=<seq>&limit=<n>` | `{swarm: {…, members, threads}, posts: [{seq, agent, kind, at, text, textCut, mentions, refs}], more}` |

### The guard

`internal/guard` checks a worker's tool calls before they run, against rules in `guard.json`: the
floor's (in its data folder) first, then the office's (in the office's data folder). The first rule
that matches decides; with no rules nothing changes. A rule names the tool (a regular expression
for its whole name), what the call's text must contain (`match`, on `field` or else the first of
its command, path, URL or query), the CLIs it holds for (`providers`), and `allow` (run it without
asking), `ask` (ask the person first) or `deny`, with a `reason`. An `allow` or `ask` rule can also
change the call: `replace` rewrites what `match` matched, `set` puts arguments in place.

```json
{"rules": [
  {"tool": "Bash|run_command|shell", "match": "\\brm -rf /(\\s|$)", "action": "deny", "reason": "Not on this machine"},
  {"tool": "Bash", "match": "^npm ", "replace": "pnpm ", "action": "allow"},
  {"providers": ["codex"], "tool": "apply_patch", "action": "ask"}
]}
```

A file is read again when it changes; one that isn't JSON or has a rule the guard can't use
decides nothing (rather than half its rules). The decision goes back as the office's answer to the
CLI's PreToolUse hook, in that CLI's terms (`guard.Answer`), as far as it can take one:

| CLI | allow | ask | deny | changed arguments |
|---|---|---|---|---|
| Claude Code (and a custom `--agent`) | `permissionDecision: "allow"` | `"ask"` | `"deny"` | `updatedInput` |
| Codex | only with changed arguments | not supported | `"deny"` | `updatedInput`, with `allow` |
| Antigravity CLI (`agy`) | `decision: "auto_approve"` | `"force_ask"` | `"deny"` | `overwrite` |
| Cursor, Grok, Muse, OpenCode, Pi | not yet | | | |

For that, Claude Code's PreToolUse hook prints the office's answer (the Node office's discards it,
and answers `{}`), Codex's helper passes the call's arguments on (up to 64 KB) and prints a
decision, and agy's prints one (else nothing, as before). agy's helper passes on 2000 characters of
each argument, so a longer one is decided on but never rewritten. Every decision goes in the
worker's event log as `guard`, with the rule (`<file>#<n>`), and `ok: false` when its CLI couldn't
take it.

### Adding floors

`floor.add` takes a repository (owner/name, or its GitHub link) or a folder on the office's machine
(`~/code/app`, admins only). A repository is looked up with `gh repo view` (so the login can see it,
and its name has its real case), then cloned with `gh repo clone … -- --progress` into
`<workspace>/<owner>/<repo>` by `internal/clone`: in a session of its own with no terminal
(`GIT_TERMINAL_PROMPT=0`, `GH_PROMPT_DISABLED=1`), writing to `clones/<owner>__<repo>.log` in the
office's data folder, which is read every second for the elevator's progress (`clone` on the
floor's entry, `cloning: true`) and given up on after 3 minutes without a word. Why one failed is
put in terms of what to do on the office's machine (ssh host key, passphrase, key, password). A
clone under way is kept in `cloning.json`, so an office restarted mid-clone picks it up by its pid.
A checkout already where the clone would go is used as it is. Either way a new floor keeps its data
in the office's folder (`floors/<id>/`, marked with `floor.json`), unless its project already has
its own `.agent-office`. Taking a floor off leaves its checkout and data where they are; adding it
again moves back in. The checks against Node are `internal/clone/testdata/clone.json` and
`internal/office/testdata/labels.json` (`scripts/go-clone-vectors.ts`), and the contract scenarios
`building` and `desk-signs`.

### The floor's workers, for the agents

`agent-office office-workers` is `bin/office-workers.js` (`internal/officeworkers`): `list`, `hire`,
`home`, `tell` and `pr` from a worker's shell, and `office-workers mcp`, the same as an MCP server on
stdio with the tools `list_workers`, `hire_worker`, `send_home`, `tell_worker` and `link_pr`. Its
usage, tools and instructions are the Node command's own (`internal/officeworkers/node.json`, built
in), and `scripts/go-office-workers-vectors.ts` records what the Node command makes of 35 command
lines, the requests it sends, how it words the office's answers and what its MCP server answers to
24 messages against a stand-in office (`testdata/node.json`); the Go tests have to match all of it.

The office writes `<data>/bin/office-workers` (a two-line script that runs the binary) and puts that
folder first on every worker's PATH. Claude Code gets the MCP server with `--mcp-config`
(`agent-office-mcp.json`, and may list the workers without asking), Codex with
`-c mcp_servers.agent-office.*`, and OpenCode in its `mcp` config. Its calls go to `/office/workers`
on the hook server (`internal/office/officeworkers.go`), with the worker's own id and token: the
rows, hiring (the next free seat, the office's provider for a model or effort), sending home by
name or id (not yourself) and telling a worker something (a stopped one starts again with it).
`scripts/go-office-routes-vectors.ts` records how the Node office reads those requests, finds a
worker by name and shows one (`internal/office/testdata/officeworkers.json`). A hire gets a
worktree of its own unless it says `worktree: false` (on a floor that's a git checkout), and
sending home says what became of each worktree. Until pull requests are ported, a row shows the
pull request a worker was given as open, nobody's work has landed (so `home --merged` sends
nobody) and `/pr` says it can't yet.

### Worktrees

A worker hired with a worktree (the hire panel's checkbox, or `office-workers hire`, which asks
for one by default) works in `.agent-office/worktrees/<name>-<id>` of its floor's project (or in
`worktrees/` of the floor's data, when that's kept outside the project), on a new branch
`office/<name>-<id>`. It starts from origin's copy of the branch the project is on, fetched first
(a burst of hires shares one fetch, and offline it starts from what's here), so it has every pull
request merged there; when the project has commits origin doesn't, it says what it left out. When
the agent makes a branch of its own (`git checkout -b fix-x`), the office follows it, and keeps
its own branch in `made`.

The office looks at each worker's folder every 10 seconds. One deleted outside the office marks
the worker lost (with where its branch still is: here, only on origin, or nowhere), and it won't
start there; `worker.rebuild` puts it back on its branch (or origin's copy, or a new one from
where it began) and starts the worker again. Sending a worker home takes its worktree and branch
with it when they hold no work: uncommitted changes or commits no remote has keep them, unless
the person says keep, worktree (the folder only) or all. Git does the work, as `internal/worktrees`
asks it, and `internal/worktrees` runs the same cases as `tests/worktrees.test.ts`; the contract
scenario `worktrees` checks hiring, inspecting and sending home against the Node office.

### The task queue

Each floor's 📋 queue (`queue.json` in its data) holds tasks in order: free text, or a GitHub
issue. Whenever a desk or bean bag is free and fewer of its tasks are running than its limit (3 to
start with; 0 pauses it), the next task gets a worker, hired by `<who> (queue)` in a worktree of its
own (when the floor is a git checkout) and told to commit, push and open its pull request there. A
task is done when its worker ends its turn, stops short when it exits, and is over when it's sent
home; with no seat free, a finished worker of the queue's goes home to make room (one with a pull
request first). A spent budget holds the queue rather than failing its tasks. Tasks running when
the office stops come back as stopped, to retry. The board agents use it on `/office/queue`
(GET lists it, POST adds a task, DELETE `?task=` takes one off). The contract scenario `queue` plays
it against the Node office. An issue's task takes the issue on GitHub when it's seated, and a task
is linked to its pull request by branch, or else by the pull request that closes its issue.

### GitHub

Each floor with a GitHub repository keeps its issues and pull requests boards through `gh`
(`internal/github`): listed when the floor opens, again every 90 seconds while someone is on the
floor or a worker or a queue task is busy, and at least every 10 minutes. A label set shows at once
and outlasts a list that was already on its way. A pull request that merges while the office is up
rings the 🎉 once. `/api/gh/pull`, `/pull/diff`, `/issue` and `/labels` (`?floor=&number=`) answer
the boards' windows. A merge, comment, close or label change runs `gh` as whoever clicked (see
everyone's own sign-ins, below). `scripts/go-github-vectors.ts` records what the Node office makes of a fake `gh`'s answers
(`internal/github/testdata/node.json`), and the Go tests match it.

### Everyone's own sign-ins

In an office with accounts, each account gets a folder, `.agent-office/homes/<id>/`, with its own
Claude config (`CLAUDE_CONFIG_DIR`), `gh` config (`GH_CONFIG_DIR`) and git config
(`GIT_CONFIG_GLOBAL`, which includes the machine's own and uses `gh` for GitHub's credentials, with
their GitHub name and private email on commits once it's known), and whatever runs for that account
gets those in its environment in place of the office's: the workers it hires (also from the queue, a
project, or another of its workers), what the office does on GitHub when they click, and the commits
and pull requests from the Changes window and a worker's desk (`internal/signins`). They sign in from
☰ → 🔐 Your sign-ins: the office runs `claude auth login` in a terminal of its own and `gh auth login
--web` over pipes, and hands the browser the page to open (and GitHub's one-time code), or takes a
pasted token (`claude setup-token`, an Anthropic API key, a GitHub token). Admins may use the office
machine's own. Something that needs a sign-in they don't have looks once more, then tells them why
and opens their sign-ins (`signins.needed`). On the shared password, with no accounts, everything runs
on the machine's own, as before. The Go tests play it against fake `claude` and `gh` scripts, and the
contract scenario `accounts` checks ⚙️ Settings' accounts window on both offices.

### The Changes window

While someone has a worker's Changes window open, the office looks at its checkout (its worktree,
or the project folder) every 2 seconds and sends the list of changed files when it changes: against
the floor's branch (and origin's copy of it, whichever is newer), else the commit its worktree
started from, else what isn't pushed yet. A diff, a commit, a discard or a pull request is one at a
time per checkout, and everyone watching sees it in progress. `scripts/go-changes-vectors.ts` plays a
few checkouts on the Node office's `changes.ts` (`internal/changes/testdata/node.json`), the Go test
plays them again, and the contract scenario `changes` checks the window on both offices. Files are
listed in the order JavaScript's `localeCompare` puts them in, close enough for paths: punctuation,
digits, then letters whatever their case or accents.

### A worker's pull request

A worker's pull request is the one it was given from its desk (`worker.pr`, which pushes its branch
and drafts the title and body from its task), one it opened itself (`gh pr create` in a shell, read
off Claude Code's `PostToolUse`), one an agent said is its own (`office-workers pr`), its queue
task's, or the one from its worktree's branch. One still open wins, else one that merged: then its
work has landed. With ⚙️ Settings' "go home once merged" on, a worker whose work landed goes home by
itself a moment after the pull request list says so, once it's at rest and nobody has its terminal
open; what its merged pull request delivered doesn't count as work its worktree would lose. The
office's rows for the agents (`internal/office/testdata/officeworkers.json`) are recorded from the
Node office, and the contract scenarios `office-workers` and `prompts` play `pr --none` and the
setting on both offices.

The model lists come from each CLI (`opencode models --verbose`, `grok models`, `codex debug models`,
`cursor-agent models`), kept a minute and served stale while a new one loads, and the last good list
is kept if the CLI fails.

### Customization

A person shapes the workers in a folder of customization: `custom/` in the office's data for the
whole machine, and `custom/` in a floor's data (its `.agent-office/`) for that floor. Each holds
`rules.md` and `rules/*.md` (instructions every worker gets, in file name order), `skills/<name>/`
(a skill: `SKILL.md` with `name` and `description` in its frontmatter, and the files it uses) and
`mcp.json` (`{"mcpServers": {<name>: {command, args, env} or {url}}}`, as Claude Code writes it),
`hooks.json` (`{"hooks": {<event>: [{matcher, hooks: [{type: "command", command}]}]}}`, as Claude
Code writes it) and `plugins/<name>/`. A plugin is a folder with a `plugin.json` (`name`, which must
be its folder's, `description`, `version`, and a `theme` of `wall`, `floor` and `accent` colours like
`#3a5f7d`) and any of the above. Each plugin is on until it's turned off in **Settings › Plugins**,
which `plugins.json` beside them keeps (`{"<name>": false}`); one that's on comes before its folder's
own rules, skills, servers and hooks. Its theme paints the walls, the planks and the trim of every
floor (the machine's) or its floor, over the floor's palette, the last plugin that sets a colour
winning. The floor's come after the machine's: its rules follow, and its skill or MCP server of the same
name wins. The office's own skills (`internal/custom/skills`, built into the binary) come first and
give way to either: `agent-office` (the office's commands: `office-workers`, `squeeze`, `office-code`,
`office-project`), `team-board` (working on a `/team` or `/swarm` board), `swarm` (a swarm part's
handoff, `plan.json` and files), `swarm-overview` (where a run stands), `swarm-narrator` (summing a run
up for people), `swarm-monitor` (nudging a stuck worker, control posts), `github` (issues, the office's
pull requests and what comes back on them) and `agent-office-guide` (answering how the office works).
They're written for the office, in the shape Antigravity's swarm skills take; third-party skill packs
such as Chrome DevTools' aren't bundled, since their licences and updates are theirs: add one under
`skills/` or in a plugin. A skill whose folder name isn't lower case letters, digits and dashes,
or whose frontmatter doesn't name it so, is left out and logged, and so is an MCP server named like
one of the office's own.

**Importing a setup** (Settings › Plugins, admins): **Look for a setup to import** reads, on the office's
computer and without changing them, Claude Code's `~/.claude/CLAUDE.md`, `~/.claude/skills/`, the
`mcpServers` in `~/.claude.json` and the hooks in `~/.claude/settings.json`; Codex's `AGENTS.md`,
`skills/` and `[mcp_servers.*]` in `config.toml` (under `$CODEX_HOME`, or `~/.codex`); Cursor's
`~/.cursor/mcp.json`; and Gemini CLI's `~/.gemini/GEMINI.md` and the `mcpServers` in its
`settings.json`. It shows each CLI's files, skills, MCP servers (what they run and their env's names,
never the values), hooks and rules, and what it leaves out (rules the same as ones before them, a
skill or server whose name is taken, the first one winning, or one named like the office's own).
Nothing is written until **Create the plugin**, which lays it all out as
`plugins/<name>/` (`imported` unless you name it otherwise), on, in the machine's or this floor's
folder. Env values are copied into its `mcp.json` so the servers work, in the office's data folder.

As an agent starts (`internal/custom`), the office lays its set out once under
`<floor data>/custom-built/<hash>/`, a folder named for what's in it so a running worker's never
changes, and hands it over as its CLI takes it, for that session only:

| CLI | Rules | Skills | MCP servers | Hooks |
|---|---|---|---|---|
| Claude Code | `--append-system-prompt` | `--plugin-dir`, a plugin named `agent-office` (its skills show as `agent-office:<name>`) | in that plugin's `.mcp.json` | in that plugin's `hooks/hooks.json` |
| Codex | `-c developer_instructions=…` | `.agents/skills/` in its worktree | `-c mcp_servers.<name>.…` | not yet |
| OpenCode | `instructions` in its inline config | `skills` in its inline config | `mcp` in its inline config | not yet |
| The others | ahead of the first message | `.agents/skills/` in its worktree, and named ahead of the first message | not yet | not yet |

A CLI with no flag for rules (Cursor, Antigravity, Gemini CLI, Grok, Muse, Pi, DeepSeek Harness)
gets them, with the skills' names, descriptions and folder, ahead of the first message it's hired
with. One hired with no message, or resumed, gets none.

Only a worktree the office made gets `.agents/skills/` written into it (the person chose that over
writing into their own checkout): each skill folder carries an `.agent-office` marker, a skill the
project has itself is left alone, one the office no longer has goes, and each is listed in the
repository's `info/exclude` so it's never committed. A worker in the main checkout gets skills
only from Claude Code and OpenCode.

### Projects

`/solo`, `/team` and `/swarm` (the 🧭 project panel) start a run on a floor, kept in
`project-command.json` in its data: a goal and a roster of roles, each with its CLI, model, effort
and focus. The first role plans, the builders (one for a team, two to four for a swarm) start
together on its plan, each in a worktree of its own when the floor is a git checkout, and the last
role, the lead, starts when every builder has reported, with their branches and reports in its
brief. A worker hands off by piping its plan (up to 4000 characters) or report (up to 2000) to
`office-project`, which the office puts on every worker's PATH and which posts it to
`/office/project` with the worker's own token; the person who started the run, or an admin, can
hand off for it from the panel. A hire that can't happen (no seat, the budget, a CLI gone) pauses
the run until a retry. A restart keeps the run and never hires by itself. The briefs are Node's,
word for word (`scripts/go-project-vectors.ts`), and the contract scenario `project` plays a solo
run.

A team or a swarm (not a solo) also gets a board, new in the Go office (`internal/board`), laid out
as Antigravity lays out its swarms under `<office data>/swarms/brain/<id>/.system_generated/swarm/`
so the 🐝 swarms tab shows it as `office`. The office posts the goal and roster (a `brief`), each
worker as it joins, and each handoff (a `handoff`, the worker marked done); its id is kept in
`project-command.json`. Each worker's brief ends with a note on `office-board`, also on every
worker's PATH: `read [--after N]` is what's new since it last read, `post` (stdin or arguments, up
to 4000 bytes) leaves a note, and `wait [--timeout S]` (100 s by default, at most 600) holds the call
on `/office/board/wait` until a post mentions it by name (any case) or `@all`, so waiting costs no
tokens. Only a worker with a part in the floor's latest run reaches its board.

## The libraries

The spike ran each once, end to end, and built for Linux, macOS and Windows (go-pty and
coder/websocket are now in use and tested where they're used):

- **go-pty**: starts `sh` in a PTY sized 100×30, reads its output (colour and Thai intact), sees the
  size with `stty`, and gets its exit code back.
- **coder/websocket**: a server and a client exchange text frames.
- **MCP go-sdk**: a server with a `hire_worker` tool, whose input schema comes from a Go struct, is
  listed and called by an MCP client.

## Protocol types from `src/shared`

`src/shared` stays the one definition of the wire protocol. The Go types are generated from it, so
the browser and the server can't drift apart:

```sh
node --import tsx scripts/gen-go-protocol.ts   # internal/protocol/schema.json, from ClientMsg and ServerMsg
go generate ./internal/protocol                # internal/protocol/protocol_gen.go, from the schema
```

1. [`ts-json-schema-generator`](https://github.com/vega/ts-json-schema-generator) (a dev dependency,
   which brings its own TypeScript 6, since the repo's TypeScript 7 has no compiler API) turns
   `ClientMsg` and `ServerMsg` into JSON Schema. `PromptId` is `keyof typeof DEFS`, a type made from
   a value, which it can't read, so the script spells it out as the union of the prompt ids first.
   `tests/go-protocol.test.ts` fails when `schema.json` is stale, so a protocol change in a Node-only
   PR is caught by the Node CI.
2. `internal/protocol/internal/gogen` writes Go from the schema: a struct per message named from its
   `t` (`queue.add` → `QueueAddMsg`), the named types and string enums (with constants), and
   `ClientMsgs` / `ServerMsgs`, a table from each `t` to its Go type for decoding. The Go tests fail
   when `protocol_gen.go` is stale against the schema.
3. Optional fields are pointers tagged `omitzero` (Go 1.24+), not `omitempty`, so a field that's
   absent stays absent and an empty list the server sends stays `[]`. Numbers are `float64`, as in
   JavaScript: whole numbers and millisecond times print the same as JSON.stringify prints them.

Every shape in the protocol maps to a Go type, with nothing left as raw JSON:

| TypeScript | Go | Where |
| --- | --- | --- |
| A union of string literals, or of named ones (`ThemePick = Theme \| 'auto' \| 'off'`) | a string type with constants | `ThemePick`, `AgentProvider`, ... |
| A union of objects told apart by one field (`{ do: 'pack' } \| { do: 'say'; text } ...`) | one struct with every member's fields | `SendHomeStep` |
| `string \| string[]` | `StringOrList` | ICE server `urls`, `SendHomeStep.text` |
| String literals or one object (`'door' \| ... \| { x; z }`) | a struct holding a `Name` or an `Object` | `SendHomePlace` |
| A tuple (`[text, fg, bg, flags]`) | a struct that is an array on the wire | `Run`, `WorkerInsight.tools` |

The tests decode a made-up sample of all 189 message types (required fields only, then every
field), and every message in the contract fixtures, and check each encodes back to the same JSON.

## Contract tests

`tests/contract/` plays scenarios on a running office and records, step by step, what each person's
browser sent and got back over the WebSocket and HTTP. A scenario runs on a fresh office: a
throwaway home with two floors (git checkouts, `alpha` and `beta`) and a fake agent CLI standing in
for every real one, so nothing reaches the network or a real agent. The recordings are kept in
`tests/contract/fixtures/`, recorded from the Node office, and the Go office has to give the same.

| Scenario | What it does | Go office |
| --- | --- | --- |
| `sign-in` | health, sign-in options, redirects and 401s signed out, wrong and right password, bad bodies, a used-up link, signing out | Passes |
| `presence` | two people come in, walk, stop, wave, chat, change name and look, say what they're doing, turn the voice on, send a message the office doesn't know, leave | Passes |
| `floors` | riding the elevator to the other floor and back (to a spot), a floor that isn't there, up to the roof, moving the workspace folder and back, one that isn't a full path, coming back to a floor that has gone | Passes |
| `desk-signs` | hanging a sign over a desk, repainting it, one over a bean bag, taking it down, building the back office out twice and back | Passes |
| `sky-theme` | dressing the office up for Halloween, again, a theme there's none of, taking it down, the sky's real clock, again, a day every hour, someone coming in to see both | Passes |
| `worker-limit` | a limit that isn't one, setting it to 1, hiring a shell, one more over the limit, taking it off | Passes |
| `notify` | a webhook that isn't one, setting a Slack one, the test message, taking it off | Passes |
| `overview` | an empty building, a worker that reads a file and runs make, the overview after its turn, sending it home | Passes |
| `search-drop` | searching chat, a worker's terminal and a floor there's none of; dropping a file into a terminal, into a worker there's none of, and with GET | Passes |
| `meeting` | meetings it won't call (kind, prompt, PR, seats, parts, output, provider), a debate of two in its worktree, a second one while it's on, stopping it, clearing the table | Passes |
| `building` | the folder picker, one that isn't there, adding a folder that isn't a checkout and something that isn't a repository, adding a checkout as a floor and again, riding to it, stopping a clone that isn't there, taking it off (riding to the next floor) | Passes |
| `workers` | hiring a worker (the fake agent), opening its terminal, typing into it, closing it, sending it home | Passes |
| `providers` | a model and an effort a provider doesn't take, hiring Codex and Gemini with a model, a provider's model list that fails and one that has none, sending them home | Passes |
| `hooks` | hiring a Claude Code worker (starting until its session says it's up), its hooks posting to the hook server as its session starts, takes a prompt, reads a file, asks for permission and gets it, and its turn ends | Passes |
| `office-workers` | a worker hiring another with `office-workers hire`, telling it something with `tell` (by name) and sending it home with `home`. Screens are left out of the record, as they come when the office's timers say | Passes |
| `changes` | a worker in a worktree writes a file, the Changes window lists it, its diff, committing with no message and with one, a pull request with no remote | Passes |
| `accounts` | listing the accounts, asking for your sign-ins on the shared password, inviting Grace as an admin, her joining and coming in, making her a member, a member opening the accounts, switching off the shared password with no account of your own, revoking her | Passes |
| `dsh` | hiring a DeepSeek Harness worker (the fake ACP agent) with a prompt, its approval card, allowing once with Enter, typing a prompt into it, rejecting with Escape, sending it home | Passes |

What changes from run to run is normalized away before comparing: ids become `<id1>`, `<id2>`... in
the order they're first seen, times become one fixed time, the throwaway home becomes `<home>`, and
what's drawn at random or belongs to the machine (where the elevator lets someone out, a new worker's
colour, how many milliseconds it has worked, CPU and memory, the dog, the holiday) is masked, keeping its JSON type. The issues and pull
request boards are emptied, since they're whatever the machine's `gh` says. The messages that come on
a clock of their own (`dog`, `machine`) are left out. Within a step, each person's messages are
compared as a set, since the order two broadcasts go out in isn't part of the contract, and a
message's keys are compared in order of name, since the page doesn't care which order they come in
(an HTTP reply's keep the order they came in, which both offices write the same). A scenario fails
too if the office crashed, or, on a Go build with `-race`, raced.

```sh
make build contract              # the office against the fixtures (also part of pnpm test)
node --import tsx tests/contract/run.ts --update   # record the fixtures again, after a deliberate change
```

## Still to do on a Mac

These need CLIs and accounts the cloud machine doesn't have:

- **Recordings of Codex, OpenCode and Antigravity (`agy`).** On the office's machine, from the repo:

  ```sh
  pnpm install
  node scripts/pty-record.mjs internal/pty/testdata/traces/codex.jsonl -- codex
  node scripts/pty-record.mjs internal/pty/testdata/traces/opencode.jsonl -- opencode
  node scripts/pty-record.mjs internal/pty/testdata/traces/agy.jsonl -- agy
  node --import tsx scripts/gen-go-pty.ts                       # what xterm.js shows for them
  go test ./internal/pty -run ScreensMatchXterm -update         # the Go screen against it
  ```

  Add `--keys keys.json` to send keys (a list of `[delay ms, text]`) and `--wait ms` to keep
  recording after the last one. Check a recording holds nothing private before committing it.
- **Hiring, talking to and sending home each provider you have installed** (checkpoint B), on the
  Go office (`make build-go`, then `dist/go/agent-office --port 3100`): at least Codex, OpenCode and
  Cursor. The adapters are checked against the Node ones here, but not against the real CLIs.
- **Whether Antigravity's `PreToolUse` hook can rewrite a command.** This decides whether the token
  filter (PR 17) works for `agy` through its hook or only through the PATH shim. It can be checked
  now: the Go office writes the `agy` hooks since PR 7.
- **That each real CLI takes the guard's answer.** The answers follow each CLI's hooks docs, not a
  run: with a `guard.json` that denies `rm -rf /` and rewrites `npm` to `pnpm`, ask a Claude Code, a
  Codex and an `agy` worker to run both.
- **That a real `agy` worker's usage shows on its card.** The transcript format was read off real
  agy transcripts (`~/.gemini/antigravity-cli/brain`), but not yet that its hooks name
  `transcriptPath` as expected and that `PostInvocation` reaches the office: hire an `agy` worker on
  the Go office, give it a task, and watch its card's tokens.

### Squeeze

`internal/squeeze` cuts a command's output down to what an agent needs before it goes into the
agent's context: a passing `go test` is one line, `pnpm install` loses its progress bars, `make`
keeps the last 50 lines of a long run. It runs RTK's filters (`internal/squeeze/filters/rtk`, 62
files copied unchanged from RTK 0.49.0, Apache-2.0, see the NOTICE there) and the office's own
(`filters/office`: `go test`, `pnpm install`, `tsc`, `vitest` and `jest`, `git status`, `git log`,
`git diff` and `git show`, `grep` and `rg`). A filter is a TOML file with its own tests, which
`go test ./internal/squeeze` runs; `filter.go` is a port of RTK's runner, with its stages in the
same order (strip ANSI, replace, match whole output, strip or keep lines, cut long lines, head or
tail, a line limit, a line for empty output). The office adds one stage to RTK's, after stripping
or keeping lines: `group_by_file`, a pattern with `file` and `rest` groups, puts the lines it matches
under one heading a file with how many there are (`src/a.ts (2)`), an indented line straight after
one going with it, so `tsc` errors and `grep -n` matches read file by file.

`agent-office squeeze [--store dir] command args…` runs the command and prints what its filter
leaves. It never gets in the way:

- the exit code is the command's;
- stderr goes straight through, unless the filter is for it too;
- with no filter for the command, with stdout on a screen, or with `AGENT_OFFICE_SQUEEZE=off`, the
  output goes through as it is, and if a filter fails, all of it does;
- past 32 MB of output, the rest goes straight through.

When it cut something (not only lines a filter calls noise), it keeps the whole output in the
floor's data folder (`squeeze/`, the last 100 or 64 MB) and ends with
`[squeeze: cut from N lines; all of it: squeeze --full <id>]`.

Every worker has `squeeze` on its PATH, next to `office-workers`. When a Claude Code worker's Bash
call is one plain command a filter covers, the office's answer to its PreToolUse hook rewrites it
to `squeeze <command>` (`updatedInput` with no `permissionDecision`, so Claude Code asks about it or
not as it would have). A `cd dir &&` before it is kept. Anything with a pipe, a redirect, a list,
`$`, a glob or a subshell is left alone, as is a command asked for a format (`--json`, `--format`,
`--porcelain`, `--reporter`) and one run in the background. The rewrite goes in the event log as a
`guard` event with status `squeeze`. A guard rule that denies a call, or changes it, comes first.

Codex takes a changed command only with `allow`, which would also let it run without asking, so
every other agent (Codex, agy, Gemini, OpenCode and the rest) gets squeeze another way: the office
writes a script for each of a few commands into `shims/` in the floor's data folder and puts that
folder first on the agent's PATH. They're builds, tests, installs and plans, whose output is for
reading (`go`, `make`, `pnpm`, `npx`, `yarn`, `tsc`, `vitest`, `jest`, `terraform`, `tofu`, `gcc`,
`g++`, `swift`, `xcodebuild`, `dotnet`, `mix`, `poetry`, `uv`, `bundle`, `composer`), never `git`,
`grep` or another command whose output a script reads as a rule, because a shim can't tell when its
output goes into a pipe. A shim runs the real command, found on PATH past the shims (and so does
everything that command runs); with no filter for it (`go build`), or asked for a format a program
reads, its output goes through as it is. A CLI whose shell rebuilds PATH from scratch skips them.

`agent-office run -- <command>` is squeeze under the name the plan gives it, and
`agent-office recall [--store dir] <id>` is `squeeze --full <id>`; a worker's terminal has
`AGENT_OFFICE_SQUEEZE_STORE` set to its floor's `squeeze/`, so neither needs `--store` there. The
whole output stays in `squeeze/` rather than the event log, whose fields stop at 2 KB. A Claude Code permission rule written for the
command itself (`Bash(make:*)`) doesn't match `squeeze make`, so such a command is asked about; set
`AGENT_OFFICE_SQUEEZE=off` on the office to turn the rewriting off.

### The code tools

`internal/code` lets an agent read and change code by symbol instead of reading whole files: the
idea is Serena's, the code the office's own (Serena's tools are GPL; only its MIT language server
layer was read for how each server is started). Ten tools, each answer at most 20,000 characters
unless `max_chars` says more (past it, the agent is told to narrow the question):

| Tool | What it answers |
|---|---|
| `outline` | a file's symbols and their lines, without their code (`depth` 0 for the top level only; methods by default) |
| `symbol` | where a symbol is, found by name path (`Server/Start`, `Cart/total`, a leading `/` for the top of a file) anywhere in the project or in one `file`, and its code with `body` |
| `refs` | where a symbol is used, as `file:line:` and the line |
| `impls` | where an interface, abstract method or type is implemented, the same way |
| `diagnostics` | a file's errors and warnings |
| `read_range` | a file's lines `start` to `end` with their numbers (200 lines when `end` isn't given) |
| `grep` | lines matching a Go regular expression across the project, or in a `file` or folder, only in files like `glob` (`*.go`, `src/**/*.ts`), skipping what `.gitignore` leaves out and binary files; the first 200 |
| `rename` | renames a symbol and every use of it, across the project |
| `edit_symbol` | puts new text in place of a symbol's lines (as `symbol` with `body` shows them); `replace_symbol`, its old name, still works |
| `insert_symbol` | puts new code `before` or `after` (the default) a symbol |

Each CLI gets only the tools it has no own of: `office-code mcp --profile claude` and `opencode`
leave out `read_range` and `grep`, since Claude Code and OpenCode read and search files
themselves; Codex, which has only a shell, gets all ten. A Claude Code worker that reads or greps
files three times running is told, at most once every two minutes, that `outline`, `symbol`,
`refs` and `impls` answer for less: its PostToolUse hook hands the words to the model, and the
event log keeps a `guard` event with the status `nudge`. ⚙️ Settings › MCP servers turns the code
tools off (or back on) for the machine or for one floor, the floor's word beating the machine's
(a `code-tools` file in the folder that says `on` or `off`): new workers then start with
`AGENT_OFFICE_CODE_TOOLS=off`, their MCP server lists no tools, `/office/code` refuses, and
nobody is nudged.

The language servers are the ones installed: gopls (on PATH or in Go's bin folder), TypeScript 7's
own `tsc --lsp --stdio` when the project's (or PATH's) TypeScript is 7 or later, else
`typescript-language-server` (pointed at the TypeScript beside it when the project has none), and
basedpyright or pyright for Python. A tool says which to install when there's none. The office
keeps one server per working folder and language (`code.Pool`), starts it when a tool first needs
it, and stops it after 10 idle minutes; before each question it tells the server about files
changed on disk (agents change them with their own tools), and before a project-wide one it waits
for the server to finish loading.

A floor keeps the symbols of the files it has outlined in its data folder (`code-cache/`), keyed by
the file's path and a hash of what it holds, so `outline` (and `symbol` with a `file`) on a file
that hasn't changed needs no language server, not even after the office restarts; a changed file
is a new key, and past 4,000 files the oldest half go. Looking through the project (for the files a
server is told changed, or a first TypeScript file to open) leaves out `.git`, `node_modules`,
`vendor`, virtualenvs, build output and whatever the project's `.gitignore` files leave out, the
root's and each folder's own, with git's `*`, `**`, `?`, `[…]`, `!`, leading and trailing `/`.

A worker reaches them through the hook server, as itself: `POST /office/code?worker=<id>` with its
token, run on its own working folder (its worktree, when it has one). Claude Code, Codex and
OpenCode get the `office-code` MCP server (`agent-office office-code mcp`) beside `agent-office`;
any worker, Antigravity's too, has `office-code outline <file>`, `symbol <name path> [file]
[--body]`, `refs <name path> [file]`, `impls <name path> [file]`, `diagnostics <file>`,
`read_range <file> [start] [end]` and `grep <pattern> [file or folder]` on its PATH.

## What comes next

PR 2 started the Go module at the repo root with the command line, the config and signing in, and
PR 3 added the generated message types and the contract tests (above). From here the order puts the
harness first: commanding agents (terminals, workers and their providers, the event log, swarms,
skills, the desktop app) before the 3D office's own features, which come last. Each part runs the
contract scenarios that cover it on the Go office as it lands. PR 5 brought in the emulator copy,
its patches and the recordings as the PTY host's tests, and the spike folder went. PR 6 brought the
workers and PR 7 their providers, then `dsh` over ACP followed. Step 8 brought the hook server,
which turns the providers' hooks into what the office shows, and the floor's workers for the agents
(`office-workers` and its MCP server on `/office/workers`). The board agents' `/office/queue` and
`/office/project` come with the queue and swarms (step 11). Step 9 started with usage: what each
worker spends, read off its transcript, and the office's ledger and budget, then the event log
(`internal/events`), the guard (`internal/guard`), replay (`/replay`) and the spend
panel, and a read-only view of Antigravity's own swarms. That ended step 9. Step 10 brought squeeze
(cutting a command's output down for the agent) and the office's code tools. Step 11 ported
workers' worktrees, the task queue and `/solo` `/team` `/swarm` projects, and gave teams a board to
post to and wait on. Skipped as too much for now: a narrator, a monitor for stuck work, and workflow
scripts.
