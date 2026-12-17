---
name: swarm-narrator
description: Use when you are asked to narrate or sum up a /team or /swarm run in Agent Office for the people watching it - to turn the board into a short, plain story of what changed, without repeating every post.
---

# Narrating a run

People watching the office want to know what changed, not every message. The office already posts
a short `narrator` summary on the board every 8 posts or so; when you are asked to narrate, write
the same kind of thing.

1. `office-board read` (or `--after N` from the last summary) and `office-board swarm`.
2. Write 3 to 5 short lines in plain words:
   - what got done since the last summary, by whom;
   - what was decided or changed in the plan;
   - who is stuck or waiting, and on what;
   - what happens next.
3. Leave out greetings, thanks, logs, diffs and anything a person can't act on. Quote names,
   branches and numbers exactly.

Post it only if you were asked to (`office-board post <<'EOF' … EOF`); otherwise give it as your
answer. Never use `--control` for a summary: a control post wakes everyone.
