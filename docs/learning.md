# Learning from mistakes

The office keeps the mistakes a floor's runs make, so later runs don't repeat them, and can rewrite a skill from them. Open it in the harness's **Settings › Learning**.

## What's kept

- **A checker's `FAIL`.** Each time a verifier in a [workflow](workflows.md) says `FAIL`, the office keeps its report, the goal and the workflow. When the run ends still failing, the case is marked **Run ended failing**.
- **A note.** An admin can write a mistake down in a line (**Write it down**).

Each case gets a one-line lesson at once: the first line of the report that says something. A small model (`claude -p --model haiku`, no tools, no project files) then writes a better one in the background, and it replaces the first if it comes back.

Cases are kept per floor, in `<floor data>/learn/cases.json`, the newest 200. **Set aside** stops one from being used without deleting it.

## Lessons in briefs

When a run starts, every worker's brief gets the workflow's guidance and then up to 6 lessons under "Mistakes made here before, so don't repeat them": the newest from runs of the same workflow, and notes that name no workflow.

## Rewriting a skill

Every skill the office gives workers is listed: the office's own (`agent-office`, `team-board`, the `swarm` ones, `github`, `agent-office-guide`), this computer's (`<data>/custom/skills`) and this project's (the same folder under the floor's data), as in **Settings › Skills**. An admin can have one rewritten from the floor's 12 newest cases, in one of two ways:

- **Rewrite and try now** (the fast path). The rewrite is live at once, on trial: new workers get it. **Keep** makes it the live version; **Undo** puts back the one before.
- **Rewrite and test first** (the eval loop). A judge compares the rewrite with what's live on each case, in turns with the two swapped so a judge that favours a side evens out. If the rewrite wins more cases than it loses it goes live; otherwise it waits as a candidate with its score, and **Use this one** makes it live anyway.

The rewrite is of the whole `SKILL.md`, never an appended list of lessons: lessons are merged into the section they belong to, wrong instructions are replaced and what they make redundant is dropped. The frontmatter stays as it was. A rewrite that comes back far longer than the skill (more than twice as long plus 4 KB) is refused. When none of the cases is about what the skill covers, it stays as it is.

Rewriting one of the office's own skills writes the new version to this computer's skills folder, where it takes the built-in's place. Every version is kept in `<data>/learn/skills/<name>/` (the newest 20, with whichever is live), so **Go back to this** can always return to an older one.

Only one rewrite runs on a floor at a time. Only admins can write notes, set cases aside, rewrite or change versions; anyone on the floor can read the pane.
