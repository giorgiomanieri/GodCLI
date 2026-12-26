# Extras: contract between server and interface

Queued, scheduled and draft messages; side questions; voice; the work queue;
API keys and the agent API; outgoing webhooks.

All routes need a signed-in user, except the agent API (an API key, below).
Errors are `{"error": "...", "code": "..."}`. Times are RFC 3339 in UTC.
A JSON body must be sent with `Content-Type: application/json` (else 415), the agent
API included: a page of another site cannot send that type without asking first.
A session is named by `provider` (`claude` | `codex`) and its `id` (letters, digits,
`.`, `_`, `-`; anything else is 404 `SESSION_NOT_FOUND`); it must be one GodCLI's
catalog knows.

**Through the tunnel (phones)**: everything works except `/api/extras/apikeys`,
`/api/extras/webhooks` and `/api/extras/agent`, which answer an empty 404 there
(only from this computer).

**Live updates**: after each change the server broadcasts on the events WebSocket
`{"type":"extras","topic":"queue"|"scheduled","provider":"...","sessionId":"...", "sent"?: id, "late"?: bool, "error"?: "..."}`.
Until the interface knows that event, the composer reads the lists again after its
own changes, when the session's activity changes, after a reconnect, and every
15 s while it shows something.

## Queue (messages sent while the agent works)

While the session works (or waits on a permission), the composer's Enter puts the
message in a server-side queue instead of the terminal. At the end of the turn the
first message is sent; the next waits for the turn that one starts. A failed send
goes back to the head of the queue, its reason in `error`, and is tried again
after a minute. A session whose id changes after `/clear` keeps its queue.

`Queued`: `{ "id": 1, "provider": "claude", "sessionId": "...", "text": "...", "images": [], "createdAt": "..." }`

- `GET /api/extras/sessions/{provider}/{id}/queue` → `{ "items": Queued[], "error": "", "busy": false }`
- `POST /api/extras/sessions/{provider}/{id}/queue` body `{ "text": "...", "images"?: ["<uploaded asset path>"] }`
  → 201 `Queued`. 400 `TEXT_EMPTY` / `TEXT_TOO_LONG` (100 000 characters), 409 `QUEUE_FULL` (50).
- `PUT /api/extras/sessions/{provider}/{id}/queue` body `{ "ids": [3, 1, 2] }` → `{ "items": Queued[] }`;
  every queued id exactly once, else 400 `ORDER_INVALID`.
- `PATCH /api/extras/queue/{qid}` body `{ "text": "..." }` → `Queued`. 404 `NOT_FOUND`.
- `DELETE /api/extras/queue/{qid}` → 204.

## Scheduled messages

Sent at their time, as soon as the session is not working (otherwise at the end of
the turn), even if no window is open. Kept in the database: a message whose time
passed while GodCLI was closed goes at the next start and is marked `late`; it stays
listed (with its notice) until dismissed. A send cut by an exit is not tried again
(it may have gone): it becomes `failed`.

`Scheduled`: `{ "id": 1, "provider": "claude", "sessionId": "...", "text": "...", "at": "...",
"status": "pending"|"sending"|"sent"|"failed"|"cancelled", "late": false, "error"?: "...",
"createdAt": "...", "sentAt"?: "..." }`

- `GET /api/extras/scheduled?provider=&sessionId=` → `{ "items": Scheduled[] }`: the session's pending
  messages and those that went late or failed and were not dismissed. Without a session:
  every pending message.
- `POST /api/extras/scheduled` body `{ "provider", "sessionId", "text", "at": "<RFC 3339 with zone>" }` → 201.
  400 `TIME_INVALID` (in the past, over a year ahead, no zone), 409 `TOO_MANY_SCHEDULED` (200 pending).
- `PATCH /api/extras/scheduled/{sid}` body `{ "text"?, "at"? }` → `Scheduled`; 409 `NOT_PENDING`.
- `DELETE /api/extras/scheduled/{sid}` → 204: cancels a pending one, dismisses a late or failed one.

## Drafts

The composer's text of each session, kept on the server (follows the user between
computer and phone), saved 0.7 s after typing stops and deleted when sent. Drafts
older than 90 days are removed at start.

- `GET /api/extras/drafts?key=<composer key>` → `{ "text": "", "updatedAt": "" }`
- `PUT /api/extras/drafts` body `{ "key": "...", "text": "..." }` → 204 (empty text deletes it).
  The key is the composer's session key (`claude:<id>`, or `claude:<cwd>:new`), at most 600 characters.

## Side questions

Ask something about a session without interrupting it or adding to it. The
provider's CLI runs once, non-interactive, in the session's folder, with the
question and the session's last 30 text messages (each cut at 3 000 characters,
40 000 in all) on its standard input:

- Claude: `claude -p --output-format stream-json --verbose --include-partial-messages
  --tools Read,Grep,Glob --permission-mode dontAsk --no-session-persistence --strict-mcp-config`
- Codex: `codex exec --json --sandbox read-only --skip-git-repo-check --ephemeral --color never -`

Neither saves a session (so nothing new appears in the sidebar). Started without a
shell, window hidden, stopped after 5 minutes or when the request ends; at most 2 at once.

- `POST /api/extras/side` body `{ "provider", "sessionId", "question" }` (8 000 characters) →
  `application/x-ndjson`, one object per line: `{"type":"text","text":"…"}` for each piece, then
  `{"type":"done","text":"<whole answer>"}` or `{"type":"error","error":"…"}`.
  Before the stream starts: 404 `SESSION_NOT_FOUND`, 400 `TEXT_EMPTY` / `TEXT_TOO_LONG`,
  429 `SIDE_BUSY`, 503 `CLI_NOT_FOUND`, 400 for a session folder that is missing or a network share.

## Voice

An OpenAI-compatible provider (`/audio/transcriptions`, `/audio/speech`, `/models`).
The key is kept on the server and never returned: only `apiKeySet`.
The server calls only http(s) addresses without user name or password, never
link-local ones (cloud metadata) also after DNS, and follows no redirects.
A `baseUrl` on another scheme, host or port drops the saved key, unless the same
request brings a new `apiKey`: the key was given for the old provider.
Through the tunnel (a phone) `baseUrl` may not be on this computer or its network
(loopback, private, carrier-grade NAT, unique-local, link-local, `localhost`): 400
`URL_NOT_ALLOWED`; test, transcribe and speech asked from a phone, and every call to a
`baseUrl` set from a phone, check that again when they connect. Errors carry the
provider's status and, from a JSON body, its error message (at most 300 characters),
never the body itself; a transcription must be JSON with `text`, and speech must
come back as audio.

`VoiceConfig`: `{ "baseUrl": "", "apiKeySet": false, "sttModel": "whisper-1", "ttsEnabled": false,
"ttsModel": "tts-1", "ttsVoice": "alloy", "ttsFormat": "mp3", "configured": false }`

- `GET /api/extras/voice` → `VoiceConfig`
- `PUT /api/extras/voice` body: some of `baseUrl`, `apiKey` (empty keeps the saved one), `clearApiKey`,
  `sttModel`, `ttsEnabled`, `ttsModel`, `ttsVoice`, `ttsFormat` (mp3|opus|aac|flac|wav|pcm) → `VoiceConfig`.
- `POST /api/extras/voice/test` → `{ "ok": true, "status": 200 }` or `{ "ok": false, "error": "..." }` (GET /models).
- `POST /api/extras/voice/transcribe` multipart field `file` (at most 25 MB) → `{ "text": "..." }`.
  409 `VOICE_NOT_CONFIGURED`, 502 `VOICE_PROVIDER_ERROR` (401/403 read as "check the API key").
- `POST /api/extras/voice/speech` body `{ "text": "..." }` (cut at 4 096) → the audio (`audio/*`). 400 while reading aloud is off.

## Work queue (Coda)

Reads `<project>/.codecli/coda/*.json` of the open projects (the 100 most recent): one
file per session (`<session id>.json`, `{"nome","aggiornata","compiti":[{"id","testo","stato"}],"attesa":[]}`,
`stato` = `inCorso` | `inCoda` | `inPausa`) and the coordinator's `progetto.json`
(`{"aggiornata","utente":[],"domani":{"<name>":[]}}`). Files are read only when they are
regular files (no links) of at most 256 KB inside a queue folder that does not lead
outside the project; texts are cut at 300 characters, lists at 50.

- `GET /api/extras/coda` → `{ "projects": [ { "path", "name", "updatedAt", "user": [], "later": {},
  "entries": [ { "sessionId", "name", "updatedAt", "tasks": [{ "id", "text", "state" }], "waiting": [],
  "error"?: "...", "provider": "claude"|"codex"|"", "title": "..." } ] } ] }` (only projects that have a queue).
- `GET /api/coda?project=` (the panel beside the chat) merges those files with what GodCLI sees of the sessions
  running in that folder, of every agent: the request of the turn with the step of its plan (`inCorso`, no id), the
  messages still waiting (`inCoda`, no id) and `asks` (questions and permissions). A file's `inCorso` tasks are
  left out for a running session: agents write only what was put off and what waits for the person. The panel shows
  the session of the tab and those nested under it.
  Reading it also deletes the session files nobody needs: of a session not running, not written for a day, that is
  archived or has nothing put off and nothing waiting; a week for one GodCLI does not know.
- `POST /api/extras/coda/task` body `{ "projectPath", "sessionId", "taskId", "action": "pause"|"resume" }` →
  `{ "ok": true, "message": "[GodCLI queue] pause c1" }`: sends that message to the session that owns the
  file (like a chat message). The project must be one the catalog knows, the session one of its sessions,
  the task in its file: else 404 `PROJECT_NOT_FOUND` / `SESSION_NOT_FOUND` / `TASK_NOT_FOUND`.
- `POST /api/extras/coda/hide` body `{ "projectPath", "source": "<session id>"|"utente", "item": "..." }` →
  `{ "ok": true }`: hides a "waiting for you" item (in `.codecli/coda/nascoste/voci.json`, as CodeCLI);
  forgotten once its session drops it.

The rules each Claude session gets in its system prompt: `coda.Rules(project, sessionID, name)`
(internal/coda), which also makes the folder with a `.gitignore` of `*`.
What a session is doing is the `titolo` its agent writes with the plan of the turn (never the person's message).
Codex gets the same rules as `developer_instructions` (`coda.CodexRules`), unless its `config.toml` sets its own.

## API keys (only from this computer)

A key is `gdk_` and 43 random characters, shown once at creation and stored as its
SHA-256. A key may be limited to some project folders.

`APIKey`: `{ "id", "name", "prefix": "gdk_abcdef", "projects": [], "active": true, "createdAt", "lastUsedAt"? }`

- `GET /api/extras/apikeys` → `{ "keys": APIKey[] }`
- `POST /api/extras/apikeys` body `{ "name": "...", "projects"?: ["C:\\..."] }` → 201 `{ "key": APIKey, "secret": "gdk_..." }`.
  400 `NAME_INVALID` (1–80 characters), `PROJECTS_INVALID` (absolute local folders, at most 50); 409 `TOO_MANY_KEYS` (20).
- `PATCH /api/extras/apikeys/{kid}` body `{ "name"?, "active"?, "projects"? }` → `APIKey`
- `DELETE /api/extras/apikeys/{kid}` → 204

## Agent API (Authorization: Bearer gdk_…, only from this computer)

For programs and agents on this computer. Limits: 60 requests a minute per key
(429 `RATE_LIMITED`), 4 runs at once (429 `TOO_MANY_RUNS`), only projects GodCLI
knows and the key allows (403 `PROJECT_NOT_ALLOWED`). Nothing is approved by the API:
the agent's permission requests show in GodCLI as for any chat turn. A user session
token is not an API key, and an API key opens no other route.

- `GET /api/extras/agent/capabilities` → `{ "providers", "maxConcurrentRuns", "requestsPerMinute", "maxMessageLength", "restrictedToProjects", "permissions" }`
- `GET /api/extras/agent/projects` → `{ "projects": ["C:\\..."] }`
- `POST /api/extras/agent/runs` body `{ "projectPath", "message", "provider"?: "claude", "sessionId"?, "model"?, "effort"? }`
  → 202 `Run` (502 with `status: "failed"` when the message could not be delivered). Without `sessionId`
  a new session starts. 409 `SESSION_BUSY`, 400 `SESSION_OTHER_PROJECT`, 404 `SESSION_NOT_FOUND`.
- `GET /api/extras/agent/runs/{runId}` → `Run`: `{ "id": "run_…", "provider", "sessionId", "projectPath",
  "status": "running"|"done"|"failed"|"timeout", "reply"?: "<agent's last answer>", "error"?, "createdAt", "finishedAt"? }`.
  Only runs started with the same key; kept in memory (the last 200), lost at restart. A run ends with the
  turn (`done`), when the CLI closes (`failed`), or after 2 hours (`timeout`).
- `GET /api/extras/agent/sessions/{provider}/{id}` → `{ "provider", "sessionId", "projectPath", "open", "busy", "lastReply" }`

Errors without a key: 401 `API_KEY_REQUIRED`; wrong or disabled key: 401 `API_KEY_INVALID`.

## Webhooks (only from this computer)

GodCLI posts the notifications (the same as the phone's: `permission`, `attention`,
`turnDone` for turns over 20 s) to each active webhook of the owner (the user GodCLI's
window signs in, whose sessions they are) that wants their kind.
Body: `{ "event", "title", "body", "provider"?, "sessionId"?, "at" }`. Headers:
`X-GodCLI-Event`, `X-GodCLI-Delivery` (random id), `X-GodCLI-Timestamp` (Unix seconds) and
`X-GodCLI-Signature: sha256=<hex HMAC-SHA256 of "<timestamp>.<body>" with the secret>`.
10 s timeout, no redirects followed, link-local addresses refused.

`Webhook`: `{ "id", "name", "url", "kinds": ["permission","attention","turnDone"], "active", "createdAt",
"lastAt"?, "lastStatus"?, "lastError"? }` (never the secret).

- `GET /api/extras/webhooks` → `{ "webhooks": Webhook[], "kinds": [...] }`
- `POST /api/extras/webhooks` body `{ "url", "name"?, "kinds"? }` → 201 `{ "webhook", "secret": "whsec_…" }` (shown once).
  400 `URL_INVALID`, `KINDS_INVALID`.
- `PATCH /api/extras/webhooks/{wid}` body `{ "name"?, "url"?, "kinds"?, "active"?, "rotateSecret"?: true }` →
  `{ "webhook", "secret"? }`
- `DELETE /api/extras/webhooks/{wid}` → 204
- `POST /api/extras/webhooks/{wid}/test` → `{ "ok": true, "status": 200 }` or `{ "ok": false, "error": "..." }`
  (sends `event: "test"`).

## Interface

- **Composer** (`Composer.tsx`): queue strip and scheduled strip above the box; while the agent works
  Enter queues (button "Accoda" next to Stop); the clock schedules what is typed; the microphone
  (shown when voice is configured) records with MediaRecorder and puts the transcription at the cursor.
- `SideQuestionPanel` (side panel), `QueuePanel` (dialog or embedded), `SpeakButton` (reads an answer),
  `VoiceSettings`, `ApiKeysSettings`, `WebhookSettings` (sections of the settings window).
