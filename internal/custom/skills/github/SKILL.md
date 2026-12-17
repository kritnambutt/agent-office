---
name: github
description: Use when your work in Agent Office touches GitHub - an issue you were handed, a pull request for your branch, failing checks or review comments sent back to you - to work with the office's own pull request flow instead of around it.
---

# GitHub in the office

The office lists the floor's issues and pull requests with the GitHub CLI (`gh`), already signed in
as whoever hired you or as the office. Use `gh` for GitHub; never ask for or print a token.

## An issue you were handed

A task off the issues board starts `Work on GitHub issue #12: "Title"`. Read it first:
`gh issue view 12 --comments`. Work on your own branch. You don't need to assign or close the
issue: the office claimed it for you, and the pull request closes it.

## Your pull request

- When your worktree's work is committed, the office pushes your branch and opens the pull request
  (a person presses **O** at your desk, or your brief tells you to). Its body carries your task,
  your commits and `Closes #n` when the task named an issue. So write commit messages that say
  what changed and why; don't open a second pull request for the same branch.
- If your brief tells you to open it yourself: `gh pr create --head <your branch> --title … --body …`.
- Never merge, approve or close a pull request unless your brief or a person asks you to.

## When it comes back to you

The office watches your pull request. When its checks fail, a reviewer asks for changes or it
conflicts with its base, it sends that back to you (up to 3 times, then a person is asked):

1. `gh pr view <n> --comments`, and line comments with `gh api repos/<owner>/<repo>/pulls/<n>/comments`.
2. Failing checks: `gh pr checks <n>`, then the failing run's log with `gh run view <id> --log-failed`
   (pipe long logs through `squeeze`).
3. A conflict: merge the base branch in and resolve it, keeping both sides' intent.
4. Fix, verify the way the project does, commit and push to the same branch. Reply on the pull
   request when you disagree with a comment, saying why.

## Queueing follow-up work

`office-queue add --title "…" --issue 12 <<'EOF' … EOF` queues a task for the next free desk;
`office-queue list` shows what's waiting.
