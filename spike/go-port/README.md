# Go port spike

Throwaway code behind [docs/go-port.md](../../docs/go-port.md): it checks a Go terminal emulator,
the Go libraries and generated protocol types before the server is ported. It isn't part of the
office and nothing imports it. It goes away once PRs 3 and 6 have taken what they need.

Needs Go 1.26 and the repo's `pnpm install`.

| Path | What it does |
| --- | --- |
| `record.mjs` | Runs a program in a PTY and records what it writes: `node record.mjs [--cols 120] [--rows 40] [--keys keys.json] [--wait ms] out.jsonl -- cmd args...` |
| `stress.mjs` | Writes the escape sequences agent CLIs use, for recording |
| `traces/` | The recordings: Claude Code's first run, vim, tmux, less, `ls`, stress |
| `xterm.mjs` | The xterm.js side: the screen and snapshot `@xterm/headless` makes of a recording |
| `vtcheck/` | Go: feeds a recording to a Go emulator, prints its screen and its snapshot. `charm-vt.patch` and `patched.sh` build it with the four fixes; `gen-xterm-width.mjs` writes xterm.js's width table |
| `compare.mjs` | Compares them cell by cell: `node compare.mjs [--emu charm,unixshells,charm+fix] [--detail] traces/*.jsonl` |
| `libcheck/` | Go: runs go-pty, coder/websocket and the MCP go-sdk once each: `cd libcheck && go run .` |
| `typegen/` | Generates Go for the wire protocol from `src/shared` and round-trips every message: `typegen/run.sh` |
