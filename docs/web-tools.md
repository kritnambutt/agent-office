# Web tools: search, read, download

Workers can search the web, read pages and download pictures, videos and sound into the project. The tools are an MCP server in the office's own binary, `agent-office office-web mcp` (`internal/webtools`), which every Claude Code, Codex and OpenCode worker is given next to `office-workers`, `office-code`, `office-board` and `office-hands`. None of it needs an API key or a paid plan.

Each CLI keeps its own web tools too: Claude Code's WebSearch and WebFetch, Gemini CLI's Google search, Antigravity's search and browser. Codex searches a cached copy of the web unless told otherwise, so the office starts Codex workers with `-c web_search="live"` (a `--search` or `web_search` in `--agent-args` wins). `office-web` gives every CLI the same tools, including the ones with no search of their own, and it's the only one that downloads.

## Turning it on

```sh
agent-office office-web on              # new workers get the tools (off turns them off)
agent-office office-web status          # on or off, the cookies setting, and which downloaders are installed
agent-office office-web cookies chrome  # downloads use Chrome's cookies (or brave, edge, firefox, safari, chromium, opera, vivaldi; off for none)
```

The settings are the files `.agent-office/custom/web-tools` and `.agent-office/custom/web-cookies` in the office's home. Workers started before a change keep the old setting; start new ones.

Only workers on the machine owner's own sign-ins get the cookies. A worker that runs on an invited person's sign-ins gets the tools without them.

## What it uses

| For | Uses | Install |
| --- | --- | --- |
| Search | DuckDuckGo's plain-HTML results page | nothing |
| Reading a page | the page's HTML, turned into Markdown-ish text | nothing |
| Reading a YouTube video | its details and captions, through yt-dlp | `brew install yt-dlp` |
| Videos and sound (YouTube, TikTok, Vimeo, Facebook, SoundCloud…) | yt-dlp, mp4 up to 1080p by default | `brew install yt-dlp ffmpeg` |
| Picture posts and galleries (Instagram, Pinterest, X, Reddit, Tumblr, Flickr…) | gallery-dl | `brew install gallery-dl` |
| A file's own address, or a page's pictures | a plain download, judged by its first bytes | nothing |

The downloaders are found on `PATH`, then in `/opt/homebrew/bin`, `/usr/local/bin` and `~/.local/bin`, so the desktop app finds them even when started from the Dock.

Sites that need you signed in (a private Instagram, an age-gated video) work when `office-web cookies` names a browser you're signed in with. macOS may ask once for the Keychain password the first time Chrome's cookies are read.

## The tools

| Tool | What it does |
| --- | --- |
| `search` | DuckDuckGo results: title, link and snippet. `max` up to 20, `region` such as `th-th`. |
| `fetch` | A page as text, 12,000 characters at a time (`start` reads on). `media: true` also lists its pictures, videos and sound. A YouTube video gives its details and captions. |
| `download` | Saves into `downloads/` in the worker's folder (or `dir`). `kind` is `auto`, `file`, `video`, `audio` (mp3), or `images` (a post's, gallery's or page's pictures); `quality` is a height such as `720` or `best`; `max` caps a gallery, playlist or page; `playlist: true` takes a whole playlist. |
| `downloads` | The session's downloads: done, still going, or failed, with their files. |

A download that takes longer than 45 seconds answers that it's still going and carries on in the background, so a CLI's tool timeout never cuts it off; `downloads` says when it's done.

A plain download is judged by its own first bytes, never by its name or what the server says: a picture gets the extension it really has, and an error page saved under a picture's name is refused.

## Trying it by hand

```sh
agent-office office-web do search '{"query":"electric cars 2026"}'
agent-office office-web do fetch '{"url":"https://example.com","media":true}'
agent-office office-web do download '{"url":"https://www.youtube.com/watch?v=…","quality":"720"}'
agent-office office-web do download '{"url":"https://www.instagram.com/p/…","kind":"images"}'
```

Download only what you may use: a site's terms and the work's copyright still apply.
