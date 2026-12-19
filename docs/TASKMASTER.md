# TaskMaster: contract between server and interface

The tasks of a project kept by [task-master-ai](https://github.com/eyaltoledano/claude-task-master)
in `<project>/.taskmaster/tasks/tasks.json`: a board (kanban) and a list in the session's "Compiti" view,
the next task, details and edits, new tasks, and the setup (init, PRD, parse-prd) that runs the installed CLI.
Code: `internal/taskmaster` (file, model, CLI runs), `internal/server/taskmaster_routes.go`,
`web/src/TasksPane.tsx`, `taskmasterApi.ts`, `taskmasterPalette.ts`, `taskmaster.css`, `i18n/ext/taskmaster.ts`.

All routes need a signed-in user. Errors are `{"error": "...", "code": "..."}`. A JSON body must be sent with
`Content-Type: application/json` (else 415); unknown fields are refused (400). `root` is the absolute folder of
one of the user's projects (else 403 `ROOT_NOT_ALLOWED`; gone: 404 `PATH_NOT_FOUND`).

**Through the tunnel (phones)**: a phone reads the status, the board and the last run, and changes a task's
status (a `PATCH` with only `status`). Any other field, a new task, the PRD, init and parse-prd answer
403 `LOCAL_ONLY`; `/api/taskmaster/init`, `/api/taskmaster/parse-prd` and `/api/taskmaster/prd` are in
`TaskmasterLocalOnly`, which the gate answers with an empty 404.

## The file

- Read and written only at `.taskmaster/tasks/tasks.json`, links followed: a `.taskmaster` (or a folder below it)
  that leads outside the project is refused (400 `PATH_INVALID`); a file that is not regular too. At most 16 MB
  (413 `TOO_LARGE`).
- Three shapes, each written back in its own: tagged `{ "<tag>": { "tasks": [...], "metadata": {...} } }`
  (task-master's own), legacy `{ "tasks": [...] }` and a bare array. The current tag is the one asked for, else
  `currentTag` of `.taskmaster/state.json`, else `master`, else the first.
- A change reads the file again, changes only the fields asked for and writes it atomically (a temporary file
  in the same folder, then rename); keys keep their order and unknown fields stay, two-space indentation as
  `JSON.stringify(v, null, 2)`, `metadata.updated` of the tag follows. One write at a time per file. A file
  another program holds open: 409 `FILE_LOCKED`. Invalid JSON is never overwritten (422 `TASKS_INVALID`).
- Ids: tasks `"3"`, subtasks `"3.2"` (in the file a number local to the parent). In a subtask a numeric
  dependency is a sibling (`2` = `"3.2"`), as in task-master; any other is written as its full id (`"4.1"`, `"5"`).
- Statuses `pending in-progress review done blocked deferred cancelled` (400 `STATUS_INVALID`); priorities
  `critical high medium low` (400 `PRIORITY_INVALID`). Setting a task `done` sets its subtasks `done` too.
- Next task (as `task-master next`): first a pending or in-progress subtask, with its dependencies done, of a
  task in progress; else such a task; higher priority first, then fewer dependencies, then the lower id.

`Task`: `{ "id", "title", "description", "details", "testStrategy", "status", "priority", "dependencies": ["1", "2.3"],
"subtasks"?: Task[], "parentId"?: "3" }`

`Board`: `{ "exists": bool, "version": "<mtime-size>", "file": ".taskmaster/tasks/tasks.json", "tag": "master",
"tags": [{ "name", "tasks", "done" }], "tasks": Task[], "next": "2" | "" }` (`exists: false` and no tasks without a file).

## Routes

- `GET /api/taskmaster/status?root=` → `{ "installed", "version", "initialized" (.taskmaster exists), "hasTasks",
  "tasksVersion", "prds": [{ "name", "size", "mtime" }], "job": Job | null, "installCommand": "npm install -g task-master-ai",
  "docsUrl", "local" }`. `version` comes from `task-master --version` (kept 10 minutes; never run for a phone).
- `GET /api/taskmaster/tasks?root=&tag=&since=` → `Board`; with `since` equal to the file's version
  `{ "unchanged": true, "version" }` (the interface asks every 3 s while the view is shown). 404 `TAG_NOT_FOUND`,
  400 `TAG_INVALID` (1–64 of `A-Z a-z 0-9 _ . -`).
- `PATCH /api/taskmaster/tasks/{id}` body `{ "root", "tag"?, "status"?, "title"?, "description"?, "details"?,
  "testStrategy"?, "priority"?, "dependencies"? }` → `Board`. 404 `TASK_NOT_FOUND` / `TASKS_NOT_FOUND`,
  400 `TITLE_REQUIRED`, `FIELD_INVALID` (title 300, description 20 000, details and test 200 000 characters, no NUL),
  `DEPENDENCY_INVALID` (unknown, itself, more than 100).
- `POST /api/taskmaster/tasks` body `{ "root", "tag"?, "title", "description"?, "details"?, "testStrategy"?,
  "priority"? (medium), "dependencies"?, "parentId"? }` → 201 `{ "created": "4" | "2.3", "board": Board }`.
  Without a file it is made (tag `master`) when `.taskmaster` exists, else 409 `NOT_INITIALIZED`. Only from this computer.
- `GET /api/taskmaster/prd?root=&name=` → `{ "name", "content" }`; `PUT /api/taskmaster/prd` body
  `{ "root", "name", "content" }` → `{ "name", "size", "mtime" }`. A name is `[A-Za-z0-9][A-Za-z0-9 _.-]{0,99}`
  ending in `.txt` or `.md`, in `.taskmaster/docs`, no Windows device names (400 `PRD_NAME_INVALID`); at most 1 MB.
  Only from this computer.
- `POST /api/taskmaster/init` body `{ "root" }` → 202 `{ "job": Job }`. 409 `ALREADY_INITIALIZED`, `NOT_INSTALLED`,
  `JOB_RUNNING`. Only from this computer.
- `POST /api/taskmaster/parse-prd` body `{ "root", "name", "numTasks"? (1–200), "mode"? ("append" | "replace"),
  "research"?, "tag"? }` → 202 `{ "job": Job }`. With tasks in the list and no `mode`: 409 `TASKS_EXIST`.
  404 `PRD_NOT_FOUND`, 400 `OPTION_INVALID`. Only from this computer.
- `GET /api/taskmaster/job?root=` → `{ "job": Job | null }`: the last run in the project.

`Job`: `{ "id": "j<12 hex>", "kind": "init" | "parse-prd", "state": "running" | "done" | "failed", "exitCode",
"output": "<last 64 KB, colours removed>", "startedAt", "endedAt"? }`

## The CLI

- Only the installed `task-master` found on the PATH (on Windows npm's `task-master.cmd`; `task-master-ai` is the
  MCP server). Never `npx`, which would download it, and GodCLI never installs it: the interface shows the command.
- Started without a shell of the user's choosing, arguments in an array (a `.cmd` shim gets each argument escaped
  for cmd.exe, `internal/procutil`), window hidden, stdin empty, `NO_COLOR=1`, in the project folder. One run at a
  time per project; it ends with GodCLI (the whole process tree) and after its timeout.
- `init --yes --skip-install --no-aliases --no-git`, 3 minutes, with `HOME` and `USERPROFILE` set to an empty
  folder of GodCLI's own (deleted afterwards): task-master adds shell aliases to the rc files of the home even with
  `--yes`, and the user's own stay as they are.
- `parse-prd --input <abs path> [--num-tasks N] [--append | --force] [--research] [--tag T]`, 15 minutes, with the
  user's environment (task-master reads its API keys from there or from the project's `.env`).

## Interface

- `TasksPane` (the session's "Compiti" view, Alt+4, after Chat | Terminale | File | Git): header (tag, Bacheca |
  Elenco, Nuovo compito, PRD, refresh, help), next task with "Avvia in chat", filters (text, status, priority),
  board with drag and drop between columns (pending, in progress and done always; the others when used),
  sortable list. A card opens the details: status (also from a phone), priority, dependencies, title, texts,
  subtasks (tick to finish, add). "Avvia in chat" sends the task's text to the session's chat and moves a pending
  task to in progress.
- Setup when task-master is missing (install command, docs, check again), not set up (Inizializza) or the list is
  empty (PRD editor, Genera i compiti), with the output of the run.
- `TasksDialog` (dialog `{ kind: 'taskmaster', root }`, `openTasks(root)`): the same for a project without a session.
- `taskmasterItems()` (`taskmasterPalette.ts`): the palette's entry that shows the tasks view.
