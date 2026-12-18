# Artifacts

Back to the [README](../README.md).

An artifact is a page an agent makes for the people watching: a plan before a larger piece of work,
a walkthrough after it, a report, a comparison, a diagram, a prototype of a screen or a small game.
It's one file, HTML (anything that runs in a browser) or Markdown (laid out as a document), kept by
the office and opened under **Artifacts** in the harness. It can stay private to the office or be
shared with anyone by a link.

## How agents make them

Every worker has the `office-artifact` command on its PATH, and the built-in `artifacts` skill says
when a page beats terminal text and how to make one read well. Any CLI that can run a command can use
it (Claude Code, Codex, Antigravity, Gemini CLI, OpenCode and the rest).

```sh
office-artifact publish /tmp/plan.html --title "Plan: login page"   # prints its id and link
office-artifact publish /tmp/plan.html --id 3f9a1c07be                # a new version of that one
office-artifact list                                                  # every artifact
office-artifact get 3f9a1c07be                                        # its file, to change it
```

An HTML artifact is one self-contained file: CSS and JS inline or from a CDN, pictures as `data:`
URLs or links, at most 5 MB. Publishing again with `--id` replaces the page, so links people already
have keep working. A toast tells everyone in the office when one is made or updated.

## Seeing them

**Artifacts** on the strip along the harness's right edge lists them in the right panel, this
project's first, and opens the one you pick there. **Manage** (or **Open large** on one) opens the big
view: it lists them by project, newest first, with a search box. The one
you pick opens beside the list, running; **Open** puts it in a tab of its own (`/a/<id>`) and
**Download** saves it as an `.html` file.

Every artifact is served with `Content-Security-Policy: sandbox …` and no `allow-same-origin`: its
scripts, forms and pop-ups work, but in an origin of their own, so whatever an agent wrote can't read
the office's cookies or storage or call its API.

## Sharing

**Share** has two settings:

- **Private** (the default): only people signed in to this office (`/a/<id>`).
- **Public**: anyone with the link, signed in or not (`/p/<token>`). The token is random; making it
  private again turns the link off, and sharing it again later gives a new one.

A public link works wherever the office can be reached. An office on a server answers it at its own
address. On a Mac whose office listens on `127.0.0.1`, turn on **Tailscale Funnel** in the share box:
the office keeps a second listener, on loopback, that answers public links and nothing else, and
Funnel (free, part of [Tailscale](https://tailscale.com)) puts it on the internet at
`https://<this machine>.<your tailnet>.ts.net:8443`. The rest of the office stays closed: the Funnel
port can't reach the harness, the API or private artifacts. Port 8443 leaves 443 to `tailscale serve`
if you already use it for the office on your tailnet. The first time, Tailscale may ask the tailnet's
owner to allow Funnel; the share box shows the link to do that.

Funnel needs the Tailscale app (or its CLI) on the machine, signed in. The office uses the Mac app's
own command when it's there, then `tailscale` on PATH; `AGENT_OFFICE_TAILSCALE_CLI` points it elsewhere
(`internal/tscli`, shared with the phone switch).
Only admins can turn the Funnel on or off. It stays on across restarts (the listener keeps its port,
in `artifacts-public-port`) until someone turns it off.

## Cleaning up

Each artifact has **Delete** (asked once; a public link stops working with it). **Clear old** deletes
every private artifact nobody has opened or updated for 90 days; public ones stay. Nothing is deleted
on its own.

## Where they're kept

`<data>/artifacts/<id>/`: `meta.json` (title, kind, who made it on which project, when, the version,
the public token) and `index.html` or `index.md`. There's no history: a new version replaces the file.

## Routes

| Route | Who | What |
| --- | --- | --- |
| `GET /a/<id>` | signed in | the page, sandboxed; `?download=1` as a file |
| `GET /p/<token>` | anyone | a public artifact's page (also on the Funnel listener, alone) |
| `GET /api/artifacts` | signed in | every artifact (newest first) and the Funnel's state |
| `POST /api/artifacts/<id>` | signed in | `{"public": true}` or `false` |
| `DELETE /api/artifacts/<id>` | signed in | delete it |
| `POST /api/artifacts/clear` | signed in | delete the stale ones |
| `POST /api/artifacts/funnel` | admins | `{"on": true}` or `false` |
| `/office/artifacts` on the hook server | the worker itself | what `office-artifact` calls |

The code is `internal/artifacts` (the store, the pages, the command, the public listener and the
Funnel), `internal/httpapi/routes_artifacts.go`, `internal/office/artifacts.go` and
`src/client/harness/artifacts.ts`.
