# Setup

Back to the [README](../README.md).

Some features need things that don't come with the app: Whisper for dictation, the downloaders for the web tools, Tailscale for the phone, and macOS's permissions for computer use. **Setup** checks for each one and installs what's missing for you, with its progress, so you never have to open a terminal for it.

![Setup installing Whisper and ffmpeg](images/setup-installing.png)

## Where it is

- **On the first run** the harness opens it by itself when something a feature needs is missing.
- **When a new version needs something new**, it opens again, once, for the new thing. (The browser remembers what it has shown you.)
- **Settings › Setup** has it any time.
- **From the feature itself**: the 🎤's **⌄** menu has **Set up**, which opens it at Dictation.
- **From a terminal**: `agent-office deps` lists the same things, and `agent-office deps install all` (or `install <id>…`) installs them, printing what each install prints.

Anyone signed in can look; only whoever runs the office installs.

## What it installs

| Feature | Need (id) | How it's installed |
| --- | --- | --- |
| Installing tools (Mac) | Homebrew (`homebrew`) | Its own installer, opened in Terminal, because it asks for your password |
| Dictation | Whisper (`whisper-server`) | Built from whisper.cpp 1.9.6's source (its SHA-256 checked) with cmake, about 1–2 minutes, into `~/.local/bin/whisper-server`. Homebrew's `whisper-cpp` leaves the server out, and whisper.cpp has no ready-made Mac build. cmake comes from Homebrew (or uv); a Mac without Apple's command line tools gets their installer opened |
| Dictation | Whisper's speech model (`whisper-model`) | large-v3-turbo, 550 MB from Hugging Face, into `.agent-office/voice/`; a stopped download picks up where it left off |
| Dictation | llama.cpp (`llama-server`), optional | With Homebrew (`brew install llama.cpp`), for **Fix misheard words** in the 🎤's ⌄ |
| Dictation | Typhoon 2.5 (4B), optional | SCB 10X's Thai and English model (Apache 2.0), 2.5 GB from Hugging Face at a fixed revision, SHA-256 checked, into `.agent-office/voice/`, for **Fix misheard words** |
| Dictation | Microphone | The window asks for it; when it's blocked, it says where to turn it on. In the desktop app macOS asks once for Hive Deck, and the app never asks again at each start (WebKit's own prompt is off for the app's window) |
| Downloads | yt-dlp (`yt-dlp`) | Homebrew, or yt-dlp's own build from its GitHub release (checked against its `SHA2-256SUMS`) into `~/.local/bin` |
| Downloads | ffmpeg (`ffmpeg`) | Homebrew (elsewhere: your system's packages) |
| Downloads | gallery-dl (`gallery-dl`) | Homebrew, else `uv tool install`, else `pipx install` |
| Phone and public links (optional) | Tailscale (`tailscale`) | Opens its download page, or the app to sign in |
| Computer use (Mac, optional) | Accessibility, Screen Recording | **Allow** shows macOS's request and opens the right pane of System Settings; the row turns to Allowed by itself, with no restart. Still not allowed after that (a switch left on from an earlier version of the app), **Ask again** clears the old entry and asks once more ([computer use](computer-use.md#what-macos-has-to-allow)) |

Optional ones never open the window by themselves and aren't in **Install everything missing**. Installs run one at a time (Homebrew can't run twice at once); **Cancel** stops one, and **Details** shows the last of what it printed. Homebrew runs with `HOMEBREW_NO_AUTO_UPDATE=1` so an install doesn't wait on an update first.

## Marketplace

**Settings › Marketplace** installs what a kind of work needs in one go. It keeps one line per entry so it stays short as the catalog grows: hover an entry (or the ⓘ by the title) for what it does, type in the search box to narrow it down, and use the tabs to see only presets, skills or MCP servers. Press **Install** on a preset for what it ticks to start with, or open it with › to see its tools, agent skills and MCP servers and untick what you don't want. Below the presets, every skill and MCP server can be installed (or removed) on its own.

![Settings › Marketplace](images/marketplace.png)

| Preset | What it installs |
| --- | --- |
| Video editing and short films (`video-editing`) | ffmpeg, Node.js 22+, [HyperFrames](https://github.com/heygen-com/hyperframes)' skills (HTML to video, Apache-2.0), [Remotion](https://github.com/remotion-dev/skills)'s skills (React to video; free for one person or a company of up to three); yt-dlp unticked |
| Video generation (`video-generation`, Mac with Apple silicon) | uv, [mlx-video](https://github.com/Blaizzy/mlx-video) (MIT) at a fixed commit, [Wan 2.2 TI2V-5B](https://github.com/Wan-Video/Wan2.2) (Apache-2.0) converted to MLX at 8 bits ([Anes1032/Wan2.2-TI2V-5B-mlx-q8](https://huggingface.co/Anes1032/Wan2.2-TI2V-5B-mlx-q8), 19.6 GB, checked against its SHA-256 sums), ffmpeg, and the video generation skill from [hive-deck-skills](https://github.com/kritnambutt/hive-deck-skills). Agents make clips with `office-video` ([docs/video.md](video.md)); [Higgsfield](https://higgsfield.ai/mcp) unticked (paid) |
| 3D modelling (`3d-modelling`) | Blender (Homebrew cask), uv, Blender's MCP add-on (turned on with Blender closed; Blender has to have been opened once), and the [Blender MCP server](https://github.com/ahujasid/blender-mcp) with its usage data turned off; [Meshy](https://docs.meshy.ai/api/remote-mcp) and [Tripo](https://github.com/VAST-AI-Research/tripo-mcp) unticked (their generations use credits) |
| Building web apps (`web-app`) | Node.js 22+, [Superpowers](https://github.com/obra/superpowers) (MIT), [Vercel's skills](https://github.com/vercel-labs/agent-skills) (MIT), Anthropic's frontend design and builder skills ([anthropics/skills](https://github.com/anthropics/skills), Apache-2.0); OpenAI's developer skills ([openai/skills](https://github.com/openai/skills)) and [Gemini API skills](https://github.com/google-gemini/gemini-skills) unticked |
| Notion workspace (`notion`) | Notion's official connector (`https://mcp.notion.com/mcp`, any plan) and Notion's skills |
| Jira and Confluence (`jira`) | Atlassian's Rovo connector (`https://mcp.atlassian.com/v2/mcp`); each call uses Rovo credits |
| Documents and slides (`documents`) | Anthropic's docx, pdf, pptx and xlsx skills (Apache-2.0) |

- **Connectors** are official remote MCP servers (a URL). Installing one writes it into its plugin; the first time a worker uses it, the agent's CLI asks you to sign in to the service in the browser (in Claude Code, `/mcp`). Ones that cost money say so beside their name and start unticked. Slack, Google Drive and Microsoft Teams aren't in the catalog: their servers only take clients registered with them (a Slack app, a Google Cloud OAuth client, a Microsoft 365 tenant), so add them yourself in **Settings › MCP servers**.
- **Tools** install the way Setup's do, and need Homebrew on a Mac. They stay when a preset is removed, since other things may use them.
- **Skills** come from the newest commit of their GitHub repository, as a shallow, sparse clone of only their folders (git, from Apple's command line tools on a Mac), and **MCP servers** are written with their command's full path. Both go into a plugin per topic, `<office data>/custom/plugins/<preset>/`, so every new session gets them, and **Settings › Plugins** turns them off. **Remove** takes them out again, and the plugin once it's empty.
- From a terminal, `agent-office deps install video-editing` installs a preset as it's ticked to start with, and `agent-office deps install skills-remotion` one item.

The catalog comes with the app (`internal/deps/catalog.json`), and a newer one comes from the [hive-deck-catalog](https://github.com/kritnambutt/hive-deck-catalog) repository, so presets, skills and MCP servers can be added without a new release. Skills of our own live in [hive-deck-skills](https://github.com/kritnambutt/hive-deck-skills), which the catalog points at like any other repository. While the Marketplace is open the office fetches that repository's `catalog.json` in the background, at most once an hour, checks it like its own, keeps it as `~/agent-office/.agent-office/catalog.json` for the next start and uses it straight away. A catalog that can't be had, doesn't check out or has a lower `version` than the one in use is ignored. Set `AGENT_OFFICE_CATALOG` to another URL to take it from elsewhere, or to `off` for the app's own only. A preset that names a tool this app doesn't know yet (tools take code to install) leaves it out.

The catalog's format: `version` (a whole number that goes up with every change), `presets` (an id, a title, why, and its items, each a need's id and `"off": true` for unticked), `skills` (a GitHub repository and the skill folders in it) and `servers` (a command and its args and env, or an https url). Tools that take code to install (Blender, Node, uv) are needs in `internal/deps/presets.go`. `GET /api/setup/market` is the marketplace; `/api/setup/install` takes a preset's or an item's id, and `POST /api/setup/remove` (`{"ids": [...]}`) takes skills and servers away.

## Adding a need

A feature that needs something new adds a `Need` to `All()` in `internal/deps/needs.go`: its id, the feature it's for, why, how big, a `Check`, and an `Install` (or an `Open` with its label, for what the person does themselves). The window shows whatever the office lists, and opens by itself the first time someone sees the new one missing. `internal/deps/env.go` has the pieces an install is made of: `Run` (a command, its output and the percentages it prints as progress), `BrewInstall`, `Download` (resumable, SHA-256 checked), `Untar` and `Place`.

The routes are `GET /api/setup`, and `POST /api/setup/install` (`{"ids": [...]}` or `["all"]`), `/api/setup/cancel` and `/api/setup/open` (`{"id": "..."}`).
