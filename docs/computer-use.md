# Computer use

Workers can use the Mac the way a person does: look at the screen, click, type, press shortcuts, scroll and open apps. The tools are an MCP server in the office's own binary, `agent-office office-hands mcp` (`internal/hands`), which every Claude Code, Codex and OpenCode worker is given next to `office-workers`, `office-code` and `office-board`. It needs no paid API and no extra app: whichever CLI the worker runs is the brain, on the sign-in it already has.

It works the way [Opensky](https://github.com/saadkamal/opensky) (MIT) drives a Mac: the system's own input events (Quartz `CGEvent`) and Accessibility API, called directly from Go through [purego](https://github.com/ebitengine/purego), so the office still builds without cgo. Screenshots come from macOS's `screencapture`, shrunk with `sips`.

## Turning it on

It's off until you turn it on, because a worker that can click can also send, buy and delete.

```sh
agent-office office-hands on      # new workers get the tools (off turns them off)
agent-office office-hands check   # asks macOS for the access below and says what it allows
agent-office office-hands status  # on or off, and what macOS allows
```

The setting is the file `.agent-office/custom/computer-use` in the office's home. Workers started before you turned it on don't have the tools; start new ones.

Only workers on the machine owner's own sign-ins get the tools. A worker that runs on an invited person's sign-ins never does, but anyone who can hire a worker on your sign-ins can have it use your screen, so turn it on only for an office you use alone.

## What macOS has to allow

macOS asks once, for the app the office runs under: **Hive Deck** when you use the desktop app, or the terminal you ran `make start` in.

| Access | Where | What it's for |
| --- | --- | --- |
| Accessibility | System Settings → Privacy & Security → Accessibility | clicking, typing, keys, and reading the front window's buttons |
| Screen & System Audio Recording | System Settings → Privacy & Security → Screen & System Audio Recording | screenshots of other apps' windows |

**Settings › Setup** shows whether each one is allowed, and **Allow** shows macOS's request and opens the pane. It asks a new process each time it looks, so a switch you turn on shows as allowed within a few seconds, with no restart: when macOS offers to **Quit & Reopen** Hive Deck after you allow screen recording, **Later** is fine. (A worker that was already running when you allowed it needs a new session to see the screen.)

macOS ties the access to the app's signature, and the desktop app is ad-hoc signed, so each update is a different app to macOS: the switch for Hive Deck stays on in the list but no longer counts. Setup then says it's still not allowed and the button becomes **Ask again**, which clears Hive Deck's old entry (`tccutil reset Accessibility com.github.kritnambutt.hive-deck`, or `ScreenCapture`), asks again, and opens the pane, where you turn the switch on once more. From a terminal, remove the terminal's entry with − and add it again with +.

## The tools

| Tool | What it does |
| --- | --- |
| `screenshot` | A PNG of the main display, at most 1280 pixels on its long side. Every `x`,`y` the other tools take is a pixel in it. |
| `elements` | The front window's buttons, links, fields and other controls, numbered, with where each one's middle is. |
| `press` | Presses a control from the last `elements` list by its number, through Accessibility: it doesn't move the pointer. If the control won't press itself, it's clicked in its middle. |
| `click` | Left or right, once, twice or three times. |
| `move`, `drag`, `scroll` | Hover, press-move-release, and the wheel (lines; negative is up or left). |
| `type` | Types text in any language as Unicode, so the keyboard layout doesn't matter. A newline presses Return. |
| `key` | Keys and shortcuts one after another: `cmd+t`, `cmd+shift+4`, `enter`, `down down enter`. |
| `open` | Opens an app by name, or brings it to the front. |
| `wait` | Up to 10 seconds, for something to load. |

Every tool that acts takes `look: true`, which sends a screenshot back with the answer and saves a call.

The server's instructions tell the agent to take a screenshot first, to prefer `elements` and `press`, and to stop and ask before anything that sends, posts, buys, pays, deletes, installs or accepts terms.

## Trying it by hand

```sh
agent-office office-hands do screenshot             # prints where it saved the PNG
agent-office office-hands do elements
agent-office office-hands do click '{"x":640,"y":400}'
agent-office office-hands do key '{"keys":"cmd+space"}'
```

On Linux and Windows the tools answer that they only work on macOS for now.
