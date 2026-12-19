# GodCLI plan

GodCLI does what CodeCLI does, in one Go executable with no Node.js at run time.
The full list of features to match is in [SPEC.md](SPEC.md).

## Architecture

- **One process** (`cmd/godcli`): HTTP + WebSocket server, WebView2 window, tray icon.
- **Terminals**: ConPTY through `golang.org/x/sys/windows`; one per session, shared by every device.
- **Data**: SQLite (pure Go, `modernc.org/sqlite`) in `~/.godcli`. Transcripts stay on disk: they are
  read from the end, a page at a time, and only an index (offsets, counts) is kept in memory.
- **Interface** (`web/`): Solid + TypeScript, built by Vite and embedded with `go:embed`. Only the
  messages on screen are in the page.
- **Security**: listens on 127.0.0.1 unless the network is turned on; login required for any
  other device; strict CSP; every path the API touches is checked against the project folders.

## Phases

| Phase | Content | State |
|---|---|---|
| 0 | Repository, build, window, health check | done |
| 1 | Login, projects and sessions from ~/.claude and ~/.codex, transcripts by page, chat over the real `claude` terminal, permission and question cards | done |
| 2 | Codex, agent switch with handoff, /clear, session tabs, subagents, images, updates, 5 languages | done |
| 3 | Android app, Cloudflare tunnel, phone notifications (done, see REMOTE.md); mods, usage, Code Mode | in progress |

## Budgets checked on every release

- RAM of GodCLI alone, with 4 sessions open: under 250 MB.
- Installer: under 30 MB.
- Cold start to a usable window: under 1 s.
