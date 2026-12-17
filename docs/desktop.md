# The desktop app

`desktop/` is Agent Office as an app on your computer: a window on the harness (`/harness`), with
the Go office running behind it. It is built with [Wails](https://wails.io) v3 and is all Go.

## What it does

- **Finds the office.** It runs the `agent-office` binary that sits beside it (or in
  `../Resources` inside a macOS `.app`), else the one on the `PATH`. Without one it says so in the
  window.
- **Starts it like your terminal would.** An app opened from the Dock or Finder doesn't get your
  shell's `PATH` and variables, so it asks your login shell for them once (`$SHELL -l -i -c 'env
  -0'`, 10 seconds at most) and starts the office with them. That is how the office finds
  `claude`, `codex`, `agy`, `gh` and the rest.
- **On a port of its own.** The office listens on `127.0.0.1` on a free port, with `--no-open`,
  and with `AGENT_OFFICE_DESKTOP=1` it prints one line, `agent-office desktop ready: <url>`, once
  it's listening. The window then opens that URL: the harness, or, when the office has a shared
  password, a sign-in link that goes on to the harness so you never type it.
- **Keeps it running.** If the office stops by itself the window says so and starts it again, a
  second later at first and backing off to 30 seconds, back to a second after it has run for a
  minute.
- **Stops it with the app.** Quitting the app sends the office `SIGINT`, as Ctrl+C in its terminal
  would, so its workers stop too, and kills what's left after 15 seconds.

Anything you pass the app goes to the office (`agent-office-desktop --password secret` or
`--data ~/office`). The office's output goes to the app's log.

## Build it

```sh
make desktop        # dist/go/agent-office and dist/go/agent-office-desktop, side by side
dist/go/agent-office-desktop
```

It needs Go 1.26 and a C compiler. On macOS that is all (it uses the system's WebKit). On Linux it
needs GTK 4 and WebKitGTK 6 (`apt install libgtk-4-dev libwebkitgtk-6.0-dev`). Under a virtual
display such as `xvfb-run`, set `GSK_RENDERER=cairo WEBKIT_DISABLE_COMPOSITING_MODE=1` or the
window won't repaint after its first page.

The supervising part (`internal/desktop`) is plain Go with its own tests (`go test
./internal/desktop`); `desktop/main.go` is only the window. `desktop/` is a Go module of its own,
so the office itself never pulls in Wails.

## Not yet

A signed and notarized macOS `.app` (and a Windows installer) come later. Until then, build it on
the machine you use it on, and put `agent-office` beside it or on your `PATH`.
