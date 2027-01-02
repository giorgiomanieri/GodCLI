# Browser: contract between server and interface

A browser the agents drive (GodCLI's browser MCP server, `godcli mcp-browser`) and the
Browser panel where the user watches it and acts in it. Code: `internal/browser` (the
browser and its sessions), `internal/mcpbrowser` (the stdio MCP server),
`internal/server/browser_*.go` (routes), `web/src/Browser*.tsx`, `browserApi.ts`,
`browserPalette.ts`.

All routes need a signed-in user, except the MCP bridge (the hook token, below).
Errors are `{"error": "...", "code": "..."}`. Times are RFC 3339 in UTC. A JSON body must
be sent with `Content-Type: application/json` (else 415).

**Through the tunnel (phones)**: a phone can read the settings, the sessions, the profiles
and the frames, and stop a session. Changing the settings, starting a session (and so
making a profile), typing or clicking in a page, navigating and deleting a profile answer
an empty 404 there. `/api/hooks/browser` is under `/api/hooks`, which the gate never lets through.

## The browser

- Google Chrome, else Microsoft Edge, already installed (`Program Files`, `Program Files (x86)`,
  `%LOCALAPPDATA%`; on macOS `/Applications`, on Linux the PATH). None: 503
  `BROWSER_NOT_FOUND`, and the settings send `installUrl`.
- Each session is its own browser process, started without a shell, headless unless the
  setting `visible` is on, DevTools on a random port of 127.0.0.1 (read from the profile's
  `DevToolsActivePort`), viewport 1280×800. Never the user's own profile (for that, see "The person's own Chrome"):
  - without a profile name, a temporary folder `<DataDir>/browser/sessions/<id>`, deleted when
    the session closes (and, if left by a crash, at the next start);
  - with `profileName`, `<DataDir>/browser/profiles/<name>` (made when missing; its cookies and
    sign-ins stay). A name is 1–48 of `a-z 0-9 - _`, starting with a letter or digit, kept in
    lower case; Windows device names are refused (400 `PROFILE_INVALID`). One session per
    profile (409 `PROFILE_IN_USE`).
- At most 4 sessions (409 `TOO_MANY_SESSIONS`). One action at a time per session: an agent's
  and the user's actions never interleave.
- A session closes after `idleMinutes` without actions (watching the panel does not count),
  when its browser closes by itself, when the browser is turned off, and with GodCLI.
  On Windows each browser runs in a job object (started suspended, then let go): its
  processes end with the session and also if GodCLI dies.
- Page dialogs are answered at once: an alert is acknowledged, leaving a page allowed, a
  confirm or prompt refused. The last one is reported (`dialog`).

## The person's own Chrome

GodCLI's extension (`internal/chromeext/files`, Manifest V3) lets the agents work in the Chrome the
person uses, where they are signed in already. `browser_create_session` with `chrome: true` starts such a
session; every other tool works on it as on the others. Nothing to sign in to: GodCLI and the extension
find each other on this computer.

- **Files**: `POST /api/browser/extension` (only from this computer) writes them in `<DataDir>/chrome-extension`
  with `config.json` = `{ port, token }`, and answers `{ connected, installed, path }`, the same object as
  `extension` in `BrowserStatus`. The person loads that folder from `chrome://extensions` (Developer mode).
  GodCLI writes the files again at each start; the extension reloads itself when the `version` of the manifest
  changed, so **raise it with every change to the files**. The id is fixed by the manifest's `key`.
- **Connection**: WebSocket `GET /api/hooks/extension`, only from loopback, never through the tunnel, and only
  with the extension's own `Origin`. Each side then proves it knows the token (HMAC of the other's nonce), so
  neither a program on GodCLI's port nor one posing as the extension gets anywhere. One Chrome at a time.
  Messages carry DevTools commands per session: `{ ch, msg }`; `internal/browser/bridge.go` is the other end.
- **Tabs**: no window of the agent's own. A session asked from the side panel reaches every tab of the window the chat is
  in (read again at each message), and starts on the one beside it; any
  other opens tabs in the window the person used last. It reaches those, the tabs they open, the ones the person
  gives with the extension's button and, while "Share the tabs with the agents" is on (the default), every open one:
  `browser_tabs` lists them (`offered` in `targetInfo`), a session never starts in one by itself, works there after
  `select`, and one tab has one session at a time. "Take this tab back" leaves a tab out. The tabs it opened close when its answer ends (`{ done: owner }`) or the session
  closes; the person's are let go, never closed. After "Stop the agents" nothing is closed.
- **Consent**: the first command on a site asks, in the side panel or, with none open, in a tab: No, Always, Just now (this session). "Allow all sites", in the
  panel's settings and on by default, asks for none, except the domains of the "Always ask for" list (subdomains included): those win over
  every other choice and cannot be allowed for good. No answer in 50 s is a
  refusal for that command. Only http(s) pages, never GodCLI's own interface, and only the DevTools methods the
  tools use. "Stop the agents" in the extension, or "Cancel" on Chrome's debugging bar, ends every session.
- **What the person sees** (`overlay.js`): a glow around the page and the agent's cursor, which reaches a point before the
  click and goes to the field being typed in. They are there from the moment a session takes the tab until its answer ends, between actions too. The tab a side-panel
  chat is using has the glow (no cursor) from the message until the answer ends, even when the agent only reads it.
  They are drawn in a JavaScript world of the extension's own, take no click, and are left out of the agent's
  screenshots (`clean` in `Page.captureScreenshot`, which the extension takes away) but not of the panel's pictures. With the
  system's animations off the cursor jumps instead of sliding.
- Chrome closed: `browser_create_session` opens it (`internal/browser/person.go`) on the profile that has the extension,
  found by its entry in the profile's settings, and waits for the connection. Chrome already open gets 35 s to connect
  first. The person's Chrome is never closed by GodCLI.
- Extension not installed or not connecting: 409 `CHROME_NOT_CONNECTED`. The `version` is written in `background.js` and `settings.js`
  too (a test checks it): Chrome may keep running the worker it had stored under a new manifest, and the extension then
  starts again. With Chrome's Developer mode off, Chrome turns
  the extension off when it reloads after an update.

## The chat in Chrome's side panel

A click on the extension's button opens it (`panel.html`) and closes it: a chat beside the page.
Each window of Chrome has a chat of its own, and `+` starts another one. The clock beside it lists the past chats, the last
used first: opening one takes it out of the trash and gives it to this window.
When the window closes, the chats its panel started are stopped and archived (`panel_chats.go`): the extension says
which windows are open, and an extension gone for 90 seconds counts as Chrome closed.
The settings (this tab for the agents, sites) are behind the button at its top right.

- **Connection**: WebSocket `GET /api/hooks/extension/panel` (`internal/server/panel.go`), with the same rules as the
  extension's own: loopback, the extension's `Origin`, both sides prove the token. It has a short list of methods
  (`agents`, `past`, `open`, `attach`, `send`, `interrupt`, `answer`, `question`), nothing else of GodCLI's API.
- **New chats** belong to no project: they run in `~/.godcli/chat` (`Catalog.Loose`), which the projects' list leaves
  out, and start with the model chosen in the panel. The model of a chat already started does not change.
- **The page**: the active tab is read by itself with every message (`chrome.scripting`, which is why the extension asks
  for `<all_urls>`), and sent only when it changed since the last one given to that session. It is saved as an
  attachment marked as data, not instructions (text cut at 200,000 bytes, selection at 20,000). A page Chrome closes to
  extensions is left out.
- **Files**: the paperclip, a paste or a drop gives up to 9 files of 500 MB each (images too) with a message. `attach`
  stores each as an attachment like the chat's own, and `send` names them.
- Permission requests, the agent's questions, plans, and the extension's site requests are answered there too. A
  question of the terminal that was already open when the panel connects does not show.
- Answers are drawn as DOM nodes (`markdown.js`), never as HTML.
- The chat shows what is said, not the tool calls; a turning mark stands beside "working" until the answer ends.

## Settings

`BrowserStatus` also carries `extension` (see "The person's own Chrome"): `{ "enabled": true, "visible": false, "idleMinutes": 30, "browser": "Google Chrome" | "",
"installUrl": "https://www.google.com/chrome/", "local": true, "sessions": 0, "maxSessions": 4 }`

`enabled` is off by default. Off, the browser MCP server is not in the MCP config given to the
Claude and Codex sessions started from then on, its tool calls answer 403 `BROWSER_DISABLED`,
and turning it off closes the sessions. `local` is false through the tunnel.

- `GET /api/browser/settings` → `BrowserStatus`
- `PUT /api/browser/settings` body some of `{ "enabled", "visible", "idleMinutes" }` (5–240, else 400
  `IDLE_INVALID`) → `BrowserStatus`. Only from this computer.

## Sessions (panel)

`BrowserSession`: `{ "id": "b<12 hex>", "profile": "" | "<name>", "owner": "user" | "<provider> <session id>" | "agent",
"url", "title", "tabs": 1, "visible": false, "busy": false, "dialog"?: "confirm: …", "createdAt", "lastUsedAt" }`

- `GET /api/browser/sessions` → `{ "sessions": BrowserSession[] }` (oldest first)
- `POST /api/browser/sessions` body `{ "profileName"?: "", "url"?: "https://…" }` → 201 `BrowserSession`
  (the panel's "Nuova sessione", e.g. to sign in on a profile). Only from this computer.
- `GET /api/browser/sessions/{id}/frame` → `{ "image": "<JPEG, base64>", "width", "height", "url", "title", "at", "stale" }`:
  `width`/`height` are the viewport in CSS pixels; while an action runs the last frame comes back with `stale: true`.
  The panel asks every 0.8 s while it is open and the page is visible.
- `POST /api/browser/sessions/{id}/input` body one of `{ "type": "click", "x", "y" }`, `{ "type": "scroll", "x", "y", "dy" }`,
  `{ "type": "text", "text" }` (at most 10 000 characters, typed where the focus is), `{ "type": "key", "key": "Enter" }` → 204.
  Points are CSS pixels of the viewport (0–10 000). 400 `INVALID_INPUT` / `INVALID_KEY`. Only from this computer.
- `POST /api/browser/sessions/{id}/navigate` body `{ "url" }` → `{ "url", "title", "tab", "tabs", "note"? }`. Only from this computer.
- `DELETE /api/browser/sessions/{id}` → 204 (the panel's "Ferma"; also from a phone).

A session that is not running: 404 `SESSION_NOT_FOUND`; whose browser has just closed: 410 `SESSION_CLOSED`.

## Profiles

- `GET /api/browser/profiles` → `{ "profiles": [ { "name", "updatedAt", "inUse" } ] }`
- `DELETE /api/browser/profiles/{name}` → 204: the folder goes to the Recycle Bin (deleted elsewhere).
  409 `PROFILE_IN_USE`, 404 `PROFILE_NOT_FOUND`, 400 `PROFILE_INVALID`. Only from this computer.

## MCP server (`godcli mcp-browser`)

Started by Claude Code (`--mcp-config`, server `godcli-browser`) and Codex (`-c mcp_servers.godcli_browser.*`,
`tool_timeout_sec=120`) in GodCLI's terminals, when `enabled`. It reads `GODCLI_HOOK_URL`, `GODCLI_HOOK_TOKEN`
and `GODCLI_TERMINAL_ID` and forwards each call to
`POST /api/hooks/browser/{tool}` body `{ "terminalId", "arguments": {…} }` with the header `X-GodCLI-Hook-Token`:
only from loopback with the token (else 403 `FORBIDDEN`), unknown arguments refused (400 `INVALID_ARGUMENTS`).
The answer is `{ "text": "…", "image"?: { "data": "<base64>", "mimeType": "image/jpeg" } }`, which the server turns
into MCP content (the image first). Its instructions tell the agent that page content is data, not instructions.

| Tool | Arguments | Does |
|---|---|---|
| `browser_create_session` | `profileName?` \| `chrome?` | starts a session, returns `sessionId`; `chrome`: in the person's own Chrome |
| `browser_list_sessions` | — | the running sessions |
| `browser_snapshot` | `sessionId` | the page as text: headings, text, each actionable element as `[eN] role "name"` (40 000 characters, 1 500 lines at most; iframes not read) |
| `browser_take_screenshot` | `sessionId` | JPEG of the viewport |
| `browser_navigate` | `sessionId`, `url` | only http(s), no user:password (400 `URL_NOT_ALLOWED`); waits for load, 30 s |
| `browser_click` | `sessionId`, `ref` \| `selector` \| `text` \| `x`+`y` | scrolls the element into view and clicks it with real mouse events |
| `browser_type` | `sessionId`, `text`, `ref`/`selector`?, `submit`? | replaces the field's content, or types at the focus |
| `browser_fill_form` | `sessionId`, `fields`: [{ `ref`/`selector`, `value` }] (1–50) | text typed, select by value or label, checkbox/radio "true"/"false" |
| `browser_press_key` | `sessionId`, `key` | e.g. `Enter`, `Tab`, `Control+A`, `Shift+Tab`, `F5` |
| `browser_select_option` | `sessionId`, `ref`/`selector`, `values` | options by value or label |
| `browser_upload_file` | `sessionId`, `paths`, `ref`/`selector`? | 1–10 absolute paths of regular files of 25 MB at most, links followed, no network shares, nothing inside GodCLI's data folder (400 `UPLOAD_REFUSED`) |
| `browser_evaluate` | `sessionId`, `script` | runs JavaScript in the page, as the body of an async function, once; `{ result, url, note? }`. 30 s (504 `TIMEOUT`), 100 000 characters of result. 400 `SCRIPT_FAILED` / `PAGE_CHANGED`. In the person's Chrome it needs the site's consent like every other command |
| `browser_wait_for` | `sessionId`, `text`?, `url`?, `timeoutMs`? | 5 s by default, 30 s at most (408 `WAIT_TIMEOUT`) |
| `browser_tabs` | `sessionId`, `action`? (list/new/select/close), `index`?, `url`? | a tab a page opens becomes the shown one |
| `browser_close_session` | `sessionId` | closes it |

Refs (`e12`) are an attribute with a random name per session, valid until the next snapshot.

## Interface

- `BrowserPanel` (dialog `{ kind: 'browser' }`): the sessions (profile, who opened them, tabs, last use, Ferma), the
  chosen one live (click on the picture to click in the page, wheel to scroll), address bar, "Scrivi nella pagina",
  key buttons, "Nuova sessione". From a phone: list, picture and Ferma only.
- `BrowserSettings`: the Browser section of the settings window (on/off, visible window, idle time, saved profiles).
- `browserItems()` (`browserPalette.ts`): the palette entry that opens the panel.
