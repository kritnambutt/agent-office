# internal/pty/vt

A copy of [github.com/charmbracelet/x/vt](https://github.com/charmbracelet/x/tree/main/vt)
(MIT, see [LICENSE](LICENSE)) at commit `67644eea694a`, the terminal emulator behind the office's
copy of each worker's screen. It's a copy rather than a dependency because the office changes it to
put every character where xterm.js, the terminal its browsers run, puts it. `office.patch` is
every change from upstream except `xterm_width.go`:

- `CSI u` restores the cursor (SCORC), as in xterm.js.
- Lines scrolled out of a region that doesn't start at the top don't go to the scrollback.
- A wide character that doesn't fit in the last column wraps to the next line.
- Character widths are xterm.js's Unicode 6 table (`xterm_width.go`, written by
  `scripts/gen-go-pty.ts`), so a skin-tone modifier gets a cell of its own, as `utf8_test.go` now
  expects.
- A window title may hold semicolons.
- Switching to the alternate screen leaves the cursor where it was.
- `office.go`: what the office's snapshots read (modes, the main screen behind the alternate one),
  no scrollback on the alternate screen, and resizing the way xterm.js does where rows change.
- The scrollback counts the lines ever pushed to it (`Pushed`), so a line can be told by number as
  old ones drop off the top, as an xterm.js marker is.

To take a newer upstream: copy its `.go` files and `LICENSE` here, `patch -p1 < office.patch`, run
`node --import tsx scripts/gen-go-pty.ts` and `go test ./internal/pty/...`.
