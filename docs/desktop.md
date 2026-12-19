# The desktop app

`desktop/` is Hive Deck as an app on your computer: a window on the harness (`/harness`), with
the Go office running behind it. It is built with [Wails](https://wails.io) v3 and is all Go.

## What it does

- **Finds the office.** It runs the `agent-office` binary that sits beside it (or in
  `../Resources` inside a macOS `.app`); else, in a release build, the office built into it, which it
  unpacks into your cache folder (`~/Library/Caches/agent-office/desktop/<version>` on macOS,
  `~/.cache/…` on Linux, `%LocalAppData%\agent-office\desktop\…` on Windows); else the one on the
  `PATH`. Without one it says so in the window.
- **Starts it like your terminal would.** An app opened from the Dock or Finder doesn't get your
  shell's `PATH` and variables, so it asks your login shell for them once (`$SHELL -l -i -c 'env
  -0'`, 10 seconds at most) and starts the office with them. That is how the office finds
  `claude`, `codex`, `agy`, `gh` and the rest.
- **On a port of its own.** The office listens on `127.0.0.1`, on port 4319 when that's free and
  on any free port when it isn't, with `--no-open`,
  and with `AGENT_OFFICE_DESKTOP=1` it prints one line, `agent-office desktop ready: <url>`, once
  it's listening. The window then opens that URL: the harness, or, when the office has a shared
  password, a sign-in link that goes on to the harness so you never type it.
- **Keeps the window on the harness.** The window is the harness and nothing else. **Agent
  Office** under **More** at the foot of the harness (or **Go › Open Agent Office in Browser**, ⌘⇧O) opens the 3D
  office in your browser, already signed in as you: the page asks the office for a one-time pairing
  code, the same one **Pair a phone** makes, and hands `/login?pair#code=…` to the browser. The 2D
  view, the 2D/3D links on Replay, and links to other sites (a pull request on GitHub) open in the
  browser too. The page asks through the window's script bridge with one message,
  `hive-deck:open:<url>` (`src/client/shared/outside.ts`); the app (`desktop/outside.go`) only
  opens http and https URLs, and only for the office's own page in the main frame. If the window
  lands on the office's page anyway, the page sends itself to the browser and the window goes back
  to the harness. One more message, `hive-deck:focus`, brings the app's window to the front (same
  checks): **Settings › Sign-ins** sends it when a sign-in finished in the browser, so you land back
  in the app. **Go › Sessions** (⌘⇧H) and **Go › Back** (⌘[) bring the window back from
  anywhere else.
- **Adds projects with your own folder picker.** **New project** (the + beside Projects, or the
  composer's project menu) opens the computer's folder picker over the window, Finder's on a Mac,
  instead of the office's built-in one: pick one folder or several (⌘-click) and each becomes a
  project, used where it is. Any folder will do, a git checkout or not; a folder without git just
  gets no worktrees. The page asks with `hive-deck:pick-folders` (`src/client/shared/native-folders.ts`,
  same checks as above) and the app (`desktop/folders.go`) hands the chosen paths back to the page.
  In a browser, where a page can't learn a folder's path, the built-in picker is used instead.
- **Attaches files with your own file picker.** The **+** in the composer opens the computer's file
  picker (Finder's on a Mac) to attach files to a new session's prompt: pictures, videos (MP4),
  documents, anything. They stay where they are, since the office runs on the same computer, and
  each one's chip shows its name, type and folder (`~/Downloads`). Files dragged in from Finder are
  used where they are too, when WebKit says where they came from; otherwise they're sent to the
  office like in a browser. The page asks with `hive-deck:pick-files`
  (`src/client/shared/native-files.ts`, same checks as above) and the app (`desktop/files.go`)
  hands the chosen paths back.
- **Settings in one place.** **Hive Deck › Settings…** (⌘,) opens the harness's Settings from
  anywhere in the window, the same as **Settings** at the foot of the side.
- **Keeps it running.** If the office stops by itself the window says so and starts it again, a
  second later at first and backing off to 30 seconds, back to a second after it has run for a
  minute.
- **Stops it with the app.** Quitting the app sends the office `SIGINT`, as Ctrl+C in its terminal
  would, so its workers stop too, and kills what's left after 15 seconds.

Anything you pass the app goes to the office (`hive-deck-desktop --password secret` or
`--data ~/office`). The office's output goes to the app's log.

## Install it

Each release has the app for every platform, the office built in
([README](../README.md#download-the-app) has the links):

- **macOS:** `Hive-Deck-darwin-<arch>.dmg`. Drag Hive Deck to Applications. It is ad-hoc
  signed, not notarized, so the first open goes through **System Settings › Privacy & Security ›
  Open Anyway**. Gatekeeper only checks an app that carries the `com.apple.quarantine` mark,
  which browsers add to downloads, so two installs avoid it:
  - `install-app.sh` (`curl -fsSL https://raw.githubusercontent.com/kritnambutt/hive-deck/main/install-app.sh | bash`)
    downloads `hive-deck-desktop-darwin-<arch>.zip` with curl, which adds no mark, checks it
    against `SHA256SUMS`, and puts **Hive Deck.app** in `/Applications` (or `~/Applications`, or
    `HIVE_DECK_APP_DIR`). `HIVE_DECK_VERSION` picks a release; `HIVE_DECK_NO_OPEN=1` doesn't open it.
  - The Homebrew cask in [`Casks/hive-deck.rb`](../Casks/hive-deck.rb), with this repository as its
    tap (`brew tap kritnambutt/hive-deck https://github.com/kritnambutt/hive-deck`, then
    `brew install --cask kritnambutt/hive-deck/hive-deck`). Homebrew marks its downloads too, so
    the cask clears the mark after installing. After each desktop release the release workflow
    sets the cask's version and checksums (`scripts/update-cask.sh`) and commits it to `main`.
- **Windows:** `Hive-Deck-Setup-windows-<arch>.exe`, an installer (NSIS, `desktop/installer.nsi`)
  for the current user only: `%LocalAppData%\Programs\Hive Deck`, a Start menu and desktop
  shortcut, and an uninstaller under Settings › Apps. It isn't signed, so SmartScreen asks first.
  The office on Windows is new: it runs its terminals with ConPTY, and is less tested than on macOS
  and Linux.
- **Linux:** `hive-deck-desktop-linux-<arch>.tar.gz`, one binary. It needs GTK 4 and WebKitGTK 6
  at run time (`libgtk-4-1 libwebkitgtk-6.0-4`). On builds after v0.0.1, first put the binary
  where you will keep it. Run `./hive-deck-desktop --install-launcher` once to add Hive Deck and
  its icon to the applications menu for your user. Run it again if you move the binary.

## Updates

A release build updates itself from this repository's GitHub releases with Wails' updater
(`desktop/update.go`). A minute after it opens, and every six hours, it asks GitHub for the latest
release; when that's newer, the update window opens with the release notes, downloads the app's own
archive (`hive-deck-desktop-<os>-<arch>.zip` or `.tar.gz`), checks its SHA-256 against the
release's `SHA256SUMS`, and offers to restart into it. **Check for Updates…** in the app's menu does
the same at any time. The restart swaps the app in place (the whole `.app` on macOS, the one file
elsewhere), so it needs to be somewhere you can write: Applications, the installer's folder, or
wherever you unpacked it on Linux. Quitting to restart hands the office's workers over to the new
office (a plain kill, not Ctrl+C), so they keep running.

Versions are `0.0.x` for now; `0.1` comes once it's ready. A build from a checkout (`make desktop`)
has no office built in and doesn't update itself: `git pull` and `make desktop` again.

## Release approval

Pull requests and pushes to `main` run CI. A merge, a version edit or a tag push alone never publishes a release.

1. Open **Actions → Release → Run workflow** on `main`. Enter the next tag. Leave the approval box unchecked to see the changed components in the run summary without packaging anything.
2. For a desktop release, enter the new version as the tag, for example `v0.0.3`. There is no need to bump `package.json` first: the run builds with the tag's version and, once published, commits it to `package.json` on main along with the Homebrew cask. The tag must be newer than the last release and not older than `package.json`. For a 3D web release, enter an independent tag such as `office-v0.0.1`. Leave the desktop version alone.
3. Review the changes on main and rerun with approval checked to publish that version. The workflow takes the commit selected at dispatch, checks the version and creates the tag when publishing. Do not push the tag first.

The [planner](../scripts/release-plan.mjs) compares the entire diff since the last published version in that channel. The first web run uses the last desktop version. The plan skips packaging for outside docs, tests and version-only changes. The in-app guide is part of the harness. A 3D-only change skips desktop packaging. Shared code and backend changes count towards the desktop because it embeds the server and client. A mixed change can be released on each channel independently. Check that the web client and deployed server agree on the protocol before approving a web update.

### macOS release runner

One job builds both Apple silicon and Intel packages. With the repository variable `HIVE_MAC_RUNNER` set to `enabled`, a desktop release dispatched by the repository owner on `main` uses the release Mac. Keep the Mac awake and logged in. Select **Use GitHub-hosted macOS** when dispatching to bypass it. With the variable unset, or when a different maintainer starts the run, GitHub hosts the build. A queued job keeps its original runner selection.

The Mac needs Go (see `desktop/go.mod`), Xcode Command Line Tools and a local service that registers a one-job runner with the label `hive-deck-mac-<run_id>-<run_attempt>`. Check the repository, release workflow, main branch, event, owner and run attempt before accepting work. Labels route jobs but cannot authorize them. Keep the worker isolated from personal files and credentials. Never send fork or PR jobs to it. CI, Linux, Windows and publication stay on GitHub-hosted runners.

The desktop job builds the Go binaries and bundles them for macOS, Windows and Linux. The release also carries Hive Deck CLI, the office without the app window for servers, SSH and CI, as `hive-deck-cli-<os>-<arch>.tar.gz` (macOS and Linux; `install.sh` installs it). All 14 files must be present before publishing the installers, archives and `SHA256SUMS`. Temporary Actions artifacts expire after three days. Release downloads remain available. The next desktop build always includes the full current web client.

## Agent Office web

A web release builds just the 3D entry point and its dependencies (`pnpm run build:office-web`). It publishes `agent-office-web.tar.gz` and `SHA256SUMS` as a GitHub prerelease so it cannot replace the desktop download or trigger desktop updates.

On a self-hosted server with web bundle support (from this change onward, not v0.0.1), download both files from the same trusted release into an empty directory. These scripts run on your signed-in origin. Verify the checksum before installing.

```sh
shasum -a 256 -c SHA256SUMS
mkdir office-view
tar -xzf agent-office-web.tar.gz -C office-view
HIVE_DECK_OFFICE_WEB_DIR="$PWD/office-view" hive-deck
```

For an existing service, set the variable to the absolute directory and restart that service instead of starting another server. The same server serves the signed-in 3D page and its own `/assets/office-3d/` files. The harness, other pages, login and WebSocket API stay on their original paths. Unset the variable and restart to restore the bundled view. The desktop app ignores this setting. No extra server, watcher or polling process is required.

## Build it

```sh
make desktop        # dist/go/agent-office and dist/go/hive-deck-desktop, side by side
dist/go/hive-deck-desktop
```

It needs Go 1.26 and a C compiler. On macOS that is all (it uses the system's WebKit). On Linux it
needs GTK 4 and WebKitGTK 6 (`apt install libgtk-4-dev libwebkitgtk-6.0-dev`). Under a virtual
display such as `xvfb-run`, set `GSK_RENDERER=cairo WEBKIT_DISABLE_COMPOSITING_MODE=1` or the
window won't repaint after its first page.

The supervising part (`internal/desktop`) is plain Go with its own tests (`go test
./internal/desktop`); `desktop/main.go` is only the window. `desktop/` is a Go module of its own,
so the office itself never pulls in Wails.

## App icons

The [Hive Deck artwork](../src/client/hive-deck.svg) contains both the wordmark and the H.
After changing the H, run `node scripts/build-icons.mjs` on macOS with Chrome installed and
commit the generated files in `desktop/icons` and `src/client/public`. Normal builds use those
files directly. `make desktop-release` embeds the ICNS in the signed Mac bundle. Windows builds
require `llvm-rc` and `llvm-cvtres` on PATH (the `llvm` package) to link the ICO into the EXE.
Install NSIS for the setup executable. Linux uses the embedded PNG for its launcher.

## Not yet

- **Notarized and signed builds.** macOS is ad-hoc signed and Windows unsigned, so each warns on
  first open. Notarizing needs an Apple Developer ID and signing on Windows a code-signing
  certificate, both set up as repository secrets.
- **Signed updates.** An update is checked against the release's `SHA256SUMS`, which proves it
  arrived whole from the release, not who built it. Wails' updater can also check an Ed25519
  signature against a key built into the app.
- **A Linux package** (`.deb`, AppImage). The tarball is the one the app can update in place.
