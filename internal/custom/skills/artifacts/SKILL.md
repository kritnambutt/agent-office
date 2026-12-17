---
name: artifacts
description: Use when, inside Hive Deck, what you are about to hand a person is easier to take in as a page than as terminal text - a plan before the work, a walkthrough or report after it, a comparison, a diagram, a dashboard, a prototype or a small playable demo - and to update such a page later. Publishes it with `office-artifact`.
---

# Artifacts: pages for the people watching

People follow you in Hive Deck's harness. A long plan or report in the terminal is hard to read
there; a page with headings, tables, colour and diagrams is not. An artifact is that page: you
write one file, `office-artifact publish` keeps it in the office, and people open it under
Artifacts in the harness and can share it (privately with the office's members, or by a public link).

## When to make one

- **A plan before a larger piece of work**: goals, the steps, what changes where, risks, open
  questions. Make it, give its link, and wait for the go-ahead when the person asked to review plans.
- **A walkthrough after it**: what changed and why, how to try it, what's left.
- A comparison of options, a research summary, a report with numbers, a diagram of how something
  works, a prototype of a screen, a small game or interactive demo someone asked for.

Not for a short answer, a one-line status or anything that belongs in the repository (a README,
docs, code): those stay where they are.

## How

1. Write ONE self-contained file outside the repository (e.g. in `/tmp`):
   - **HTML** (`.html`) for anything visual or interactive. Inline its CSS and JS; libraries may come
     from a CDN (`https://cdn.jsdelivr.net/...`). Pictures as `data:` URLs or links. It runs
     sandboxed in its own origin: no cookies, no localStorage, no calls to the office.
   - **Markdown** (`.md`) for a plain document; the office lays it out (tables, code, task lists).
2. `office-artifact publish /tmp/plan.html --title "Plan: …"` prints its id and link. Tell the person
   the title and the link.
3. To change it, publish the new file with `--id <id>`: the same page is updated, so people's links
   keep working. Don't make a second artifact for a new version. `office-artifact list` shows them
   all, `office-artifact get <id>` prints one's file.

## Making it read well

- Write in the language the person writes to you in. For Thai text, use a font stack that has Thai
  (`"Noto Sans Thai", system-ui, sans-serif`).
- Lead with the answer or the decision needed; then the detail. Use headings, short paragraphs,
  tables for comparisons, a numbered list for steps, and a clear callout for what you need from them.
- Give it a calm, readable design: a max width of about 900px, generous spacing, a light and a dark
  scheme (`prefers-color-scheme`), and no walls of text. Diagrams as inline SVG or a CDN library.
- Keep it under 5 MB.
