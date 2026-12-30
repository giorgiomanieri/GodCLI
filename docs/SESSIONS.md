# Sessions: contract between server and interface

Rename, pin, archive and delete sessions and projects; search the text of every
conversation; show how full the context is and when the prompt cache expires.

All routes need a signed-in user. Through the tunnel (phones) they work too,
except DELETE, which only the computer can do (the gate refuses it).
Errors are `{"error": "...", "code": "..."}`.

## Projects

`Project`:
```json
{ "path": "C:\\Projects\\shop", "name": "shop", "customName": "", "sessionCount": 3,
  "lastActivity": "2026-12-19T10:00:00Z", "pinned": false, "archived": false }
```
`name` is what to show: `customName` when set, otherwise the folder name.

- `GET /api/projects` — projects that are not archived; pinned first (most recently
  pinned first), then by last activity.
- `PATCH /api/projects` body `{ "path": "...", "name"?: "...", "pinned"?: bool, "archived"?: bool }`
  → the updated `Project`. `name: ""` goes back to the folder name. 404 `PROJECT_NOT_FOUND`.
  Archiving a project puts it in the trash: it and its sessions leave the lists; after 30 days its
  sessions are deleted for good (the project folder itself is never touched).

## Sessions

`Session` gains `pinned`, `archived` and `customTitle` (`title` already shows the
custom title when there is one):
```json
{ "provider": "claude", "id": "...", "title": "...", "customTitle": "", "cwd": "...",
  "model": "...", "firstTimestamp": "...", "lastActivity": "...", "pinned": false, "archived": false }
```

- `GET /api/projects/sessions?path=...` — sessions of the folder that are not archived;
  pinned first, then by last activity.
- `GET /api/archived` → `{ "projects": Project[], "sessions": Session[], "keepDays": 30 }`: the
  trash (archived projects, and archived sessions of every project, most recent first, at most
  500); each item carries `trashedAt` (Unix ms). An item stays `keepDays` days, then a purge that
  runs a minute after start and every six hours deletes it for good (a session open in a terminal
  waits for the next round). Items archived before the trash existed count from the update.
- `POST /api/trash/empty` → `{ "sessions": n, "projects": n, "kept": n }`: deletes everything in
  the trash now, except sessions open in a terminal (`kept`).
- `PATCH /api/sessions/{provider}/{id}` body `{ "title"?: "...", "pinned"?: bool, "archived"?: bool }`
  → the updated `Session`. `title: ""` goes back to the title from the transcript.
  Titles are trimmed and cut at 200 characters. 404 `SESSION_NOT_FOUND`.
- `DELETE /api/sessions/{provider}/{id}` → 204. Deletes the session's transcript files for
  good (for Claude also its subagents folder), and what GodCLI keeps about it.
  Only files inside `~/.claude/projects` or `~/.codex/sessions` are touched.
  A session open in GodCLI is closed first, also during a turn; 409 `SESSION_RUNNING` when it could not be. 404 `SESSION_NOT_FOUND`.

## Requests nobody answers

The permissions of a nested session go at once to the session it is nested under (`internal/chat/parent.go`),
which gets the whole command in a message and decides with the tool `answer_permission`; the server checks that
the asking session is nested under it. When the session above runs without confirmations, it answers in the
person's place: they are asked only if it does not in 5 minutes, or cannot be reached. Otherwise both are asked
and the first answer counts. An approval Codex asks on its screen goes the same way. Each decision is in
`godcli.log`.

A request that waits for the person does so for 5 minutes (`internal/chat/absent.go`). Then a permission is
refused, and the session is told to do the rest and report what it left out; a question is postponed and its
answer arrives later as a message. An approval on Codex's screen and a plan to approve always wait. The switch is
in Settings, Claude, Permissions: `GET/PUT /api/agents/unattended` `{enabled}`.

## Search

- `GET /api/search?q=...&limit=30` (q at least 2 characters, limit at most 100) →
```json
{ "results": [ { "provider": "claude", "id": "...", "title": "...", "cwd": "...",
    "projectName": "shop", "lastActivity": "...", "archived": false,
    "snippet": "…the <U+E000>dark mode<U+E001> switch…" } ],
  "indexing": false }
```
  Matches titles and the text of user and assistant messages (not tool output), accents
  and case ignored, each word as a prefix. In `snippet` the matched words are between the
  private-use characters U+E000 and U+E001 (shown above as <U+E000> and <U+E001>); empty
  when only the title matched. Title matches come first, then by relevance. `indexing`
  is true while the first index is still being built.

## Context and cache (in the messages page)

`GET /api/sessions/{provider}/{id}/messages` also returns:
```json
{ "context": { "used": 124000, "total": 200000 },
  "cache": { "lastRequestAt": 1766140000000, "ttlMs": 3600000 },
  "serverNow": 1766140123000 }
```
- `context`: tokens in the context window after the newest response. Claude: input +
  cache read + cache creation of the newest main-thread response with a real model;
  `total` 1,000,000 when the model name has `[1m]` or `used` is above 200,000, else 200,000.
  Codex: its latest `token_count`. Absent when unknown.
- `cache` (Claude only): when the newest response was made and how long its prompt cache
  lives: 5 minutes if that response wrote only 5-minute cache (or wrote none and the last
  write was 5-minute), otherwise 1 hour. The interface shows the time left using
  `serverNow` to correct the clock.
- Each message may already carry `responseUsage` (input, output, cache read, cache creation):
  the interface shows it small under the answer.
