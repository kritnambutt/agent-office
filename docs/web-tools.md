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
| Reading a YouTube video | its details and captions, through yt-dlp | [Setup](setup.md), or `brew install yt-dlp` |
| Videos and sound (YouTube, TikTok, Vimeo, Facebook, SoundCloud…) | yt-dlp, mp4 up to 1080p by default | [Setup](setup.md), or `brew install yt-dlp ffmpeg` |
| Picture posts and galleries (Instagram, Pinterest, X, Reddit, Tumblr, Flickr…) | gallery-dl | [Setup](setup.md), or `brew install gallery-dl` |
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

## The browser

Some pages can't be read with `fetch`: ones you have to be signed in for, ones that draw themselves with JavaScript, Google's and YouTube's own search. For those the office has a browser of its own (`internal/chrome`): a real Chrome, Edge, Brave or Chromium found on the machine, running on a profile of its own in `.agent-office/browser/profile`, driven over the Chrome DevTools Protocol the way Antigravity drives its browser. Chrome 136 and later refuse to be driven on your everyday profile, so it never touches that one.

```sh
agent-office office-web browser on            # the owner's new workers get the browser_* tools
agent-office office-web browser app chrome    # or edge, brave, chromium, a path to the program, or auto (the first installed)
agent-office office-web browser window on     # show it in a window of its own (off: it runs out of sight)
agent-office office-web browser status        # which program, whether it's running, where its profile is
agent-office office-web browser quit          # close it; the next browser tool starts it again
```

The setting is `.agent-office/custom/browser.json`. One browser serves every worker: it starts the first time a worker needs it, keeps running after, and each worker gets a tab of its own, found again when the worker's session restarts (`.agent-office/browser/tabs.json` says whose each tab is). Sign in to sites in it once (`browser window on`, then sign in) and workers use those sign-ins. Only workers on the machine owner's own sign-ins get the browser, since it holds the owner's sign-ins.

### Your sign-ins in it

Rather than signing in to every site again, bring the sign-ins of a browser you use into it:

```sh
agent-office office-web browser cookies chrome instagram.com x.com   # only those sites' cookies
agent-office office-web browser cookies brave                         # every site's
agent-office office-web browser cookies "chrome:Profile 1"            # another Chrome profile
```

yt-dlp reads the browser's cookies (it knows Chrome's encryption and Keychain entry, Firefox's and Safari's stores; macOS asks for your password once, and Safari's need Full Disk Access for the app that runs the office), writes them out as a cookies.txt in a private temporary folder, and the office puts them into its browser over DevTools (`Storage.setCookies`) and deletes the file. It's a copy taken once: sign-ins made later need bringing in again. A cookies.txt has no SameSite, so a site that signs in across domains may still ask you to sign in once in the office's browser. Settings › Browser & web does the same with the browser picked under **Your sign-ins** and a list of sites.

Out of sight it says it's a normal Chrome rather than HeadlessChrome, which sites answer with bot checks. Its DevTools port listens on 127.0.0.1 only.

| Tool | What it does |
| --- | --- |
| `browser_open` | Opens a page and reads it. |
| `browser_read` | The page's text, its links, buttons and fields numbered, and with `media: true` its pictures and videos (as they are now, lazy-loaded ones included once scrolled to). |
| `browser_click` | Clicks a control by number (`ref`), or a point in a screenshot. |
| `browser_type` | Types into a field by number, or where the cursor is; `clear` empties it first, `submit` presses Enter. |
| `browser_key` | Keys and chords: `enter`, `tab`, `escape`, `down down enter`, `ctrl+a`. |
| `browser_scroll` | Scrolls by screens; negative goes up. |
| `browser_back` | Goes back a page. |
| `browser_screenshot` | A JPEG of what the tab shows, in the same pixels `browser_click` takes. |

The server's instructions tell the agent to act by number, read again after each step that changes the page, and stop and ask before anything that sends, posts, buys, pays, deletes or accepts terms.

## In the harness

**Settings › Browser & web** has the same switches as the commands above: web tools on or off, whose browser's cookies to use, the office browser on or off, which program, and whether it shows a window. It also says which of yt-dlp, gallery-dl and ffmpeg the machine has, with the `brew install` line for the missing ones; **Settings › Setup** installs them for you ([setup.md](setup.md)).

The **Browser** icon on the strip along the harness's right edge opens the office browser right inside the app, in the right panel beside the session you're in (Settings › Browser & web's **Open the browser** opens it in a window of its own): every tab with whose it is (a worker's name, or yours), back, forward, reload, an address bar (an address opens, anything else searches Google), and the page itself, live. Click, scroll, type and paste in it as in any browser, to watch what a worker does, to help it past a sign-in or a captcha, or to browse yourself. The page comes as a stream of frames from Chrome's screencast over `/api/browser/live`, and your clicks and keys go back the same way. ✕ folds the panel (Esc closes the window); the browser keeps running.

Both are for the machine owner only (the office password, not an invited account), as the browser holds the owner's sign-ins. `GET /api/browser` reads the settings and `POST /api/browser` changes them (`{"on":true}`, `{"app":"brave"}`, `{"window":true}`, `{"web":true}`, `{"cookies":"chrome"}`, `{"quit":true}`, `{"import":"chrome","sites":"instagram.com x.com"}`).

## Trying it by hand

```sh
agent-office office-web do search '{"query":"electric cars 2026"}'
agent-office office-web do fetch '{"url":"https://example.com","media":true}'
agent-office office-web do download '{"url":"https://www.youtube.com/watch?v=…","quality":"720"}'
agent-office office-web do download '{"url":"https://www.instagram.com/p/…","kind":"images"}'
agent-office office-web do browser_open '{"url":"https://www.google.com/search?q=ev+2026&tbm=isch"}'
agent-office office-web do browser_read '{"media":true}'
```

`do browser_*` uses a tab of its own, kept between runs.

Download only what you may use: a site's terms and the work's copyright still apply.
