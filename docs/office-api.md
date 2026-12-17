# The Office API and scheduled jobs

Scripts and other tools can drive the office over HTTP and JSON, and the office can hire a worker
on a schedule. Both are off until you give the office an API token.

## Turning it on

Start the office with a long random token in `AGENT_OFFICE_API_TOKEN`:

```sh
AGENT_OFFICE_API_TOKEN=$(openssl rand -hex 32) agent-office
```

Every call sends it as a bearer token. A call without it, or with the wrong one, gets `401`. A
browser's sign-in cookie doesn't count. Without the variable the whole API answers `404`, and
scheduled jobs you added earlier still run.

```sh
curl -H "Authorization: Bearer $AGENT_OFFICE_API_TOKEN" http://localhost:4600/api/v1/workers
```

The API hires and prompts workers as the office itself, so treat the token like the office
password. Behind a public address, serve the office over HTTPS.

## Calls

| Call | What it does |
| --- | --- |
| `GET /api/v1/floors` | The floors: `id`, `name`, `repo` and the agent CLIs installed there. |
| `GET /api/v1/providers` | Each agent CLI on the office's machine: `installed`, `signedIn` (`null` when the office can't tell), the `route` it signs in by and the command that signs it in ([docs/agents.md](agents.md#installed-and-signed-in)). A hire with a CLI that says it's signed out is refused with that command. |
| `GET /api/v1/workers[?floor=<id>]` | Every worker, with its floor, status, task and pull request. |
| `POST /api/v1/workers` | Hires a worker: `{"floor", "prompt", "provider", "model", "effort", "worktree", "desk"}`. Only `prompt` is needed; `floor` is the first floor when left out. |
| `POST /api/v1/workers/<name or id>/prompt` | Sends a worker a message: `{"prompt"}`. One that has stopped wakes up with it. |
| `GET /api/v1/schedules` | The scheduled jobs, with when each last ran, the worker it hired or why it couldn't, and when it runs next. |
| `POST /api/v1/schedules` | Adds a job: `{"cron", "prompt", "name", "floor", "provider", "model", "effort", "worktree"}`. |
| `PATCH /api/v1/schedules/<id>` | Pauses or resumes a job: `{"enabled": false}`. |
| `DELETE /api/v1/schedules/<id>` | Deletes a job. |

Errors come back as `{"error": "…"}` with a 4xx status.

## Scheduled jobs

A job is a cron line and a task. When the line comes round, the office hires a worker at the first
free desk on the job's floor with that task, as **The schedule** (with the job's name), and the
floor sees a toast. If every desk is taken, or its CLI isn't installed, the job records why and
tries again next time.

The cron line has five fields, minute, hour, day of the month, month and weekday, in the office
machine's time zone: `*`, numbers, lists (`1,15`), ranges (`1-5`) and steps (`*/15`). Sunday is 0
or 7. `@hourly`, `@daily`, `@weekly`, `@monthly` and `@yearly` work too. With both a day of the
month and a weekday given, either one matches, as in cron.

```sh
curl -X POST -H "Authorization: Bearer $AGENT_OFFICE_API_TOKEN" \
  -d '{"name":"triage","cron":"0 9 * * 1-5","prompt":"Triage the issues opened since yesterday"}' \
  http://localhost:4600/api/v1/schedules
```

The office looks for jobs that are due every 30 seconds. A run missed while the office was stopped
isn't made up later: the job next runs when its line next comes round. The office keeps up to 50
jobs, in `~/agent-office/.agent-office/schedules.json`.
