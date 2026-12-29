# Cloud runs

A project can have one Claude Code cloud session that runs commands (tests, builds) on Anthropic's
machine instead of this computer. Code: `internal/cloudrun` (engine), `internal/server/cloudrun_routes.go`
(API, tools), `web/src/CloudRunsDialog.tsx` (window and sidebar row).

## How a run goes

1. A session calls the tool `cloud_run` (or the user types a command in the project's "Cloud runs"
   window). GodCLI copies the approved files from the last commit, plus the uncommitted ones named
   in the call and the `overlay` folders (a change kept apart, laid over the copy), at that moment, and puts the run in the project's queue.
2. The copy is pushed to a **private** GitHub repository as the branch `godcli/run-<id>`, with
   `.godcli-cloud/run.sh`, which does all the work: setup, command, time limit, result.
3. A message in the cloud session (`claude -p … --cloud <id>`) tells it to run that script. The model only
   starts it, so a run costs little.
4. The script pushes `output.txt` and `result.json` as `claude/result-<id>`. GodCLI looks for that branch
   every 20 s, reads it, deletes both branches and gives the result to the session that asked.

One run at a time per project. The cloud session is reused; a new one starts when it cannot be
reached, when a result never comes, after 30 runs, or when the user asks.

## What leaves the computer

Only files that match the patterns the user saved, from this computer (never from a phone, never by
a session). An overlay's file goes only if its place in the project matches them. `<project>/.godcli/cloud.json` (`{"repo","files","setup","model"}`) only fills the window in as a
proposal. Nothing is sent when a file seems to hold a key, an e-mail address or a user's folder, or when
the repository is not private (checked before each run).

## Needs

`gh` signed in, GitHub connected to the Claude account, and Claude Code signed in with a claude.ai plan.
The cloud session starts as soon as the user turns the feature on. The first time, Claude asks to trust the
folder (it holds only the copy of the approved files): the window shows the question with its choices, and the
user answers there with a click. GodCLI never answers it by itself.

## API

`GET /api/cloudruns?project=`, `GET /api/cloudruns/projects`, `GET /api/cloudruns/run?id=`,
`POST /api/cloudruns/{start,cancel,renew}`; only on this computer: `POST /api/cloudruns/{config,remove,repo}`.
Event: `cloud_runs`.
