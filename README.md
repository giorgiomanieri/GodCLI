<p align="center">
  <img src="docs/logo.svg" width="96" alt="GodCLI logo">
</p>

<h1 align="center">GodCLI</h1>

<p align="center">
  <b>Claude Code and Codex in one chat window.</b><br>
  One small Windows program, your real CLIs underneath, your phone as a remote.
</p>

<p align="center">
  <a href="https://github.com/giorgiomanieri/GodCLI/releases/latest">Download</a> ·
  <a href="#features">Features</a> ·
  <a href="#remote-access-from-your-phone">Phone</a> ·
  <a href="#security">Security</a> ·
  <a href="README.it.md">Italiano</a>
</p>

![GodCLI with a Claude session](docs/screenshots/claude.png)

GodCLI is a desktop interface for the **Claude Code** and **Codex** command-line agents. It
runs the real `claude` and `codex` programs in terminals it owns and shows their work as a
clean chat: messages, tool steps, diffs, permission requests and questions, all with buttons
instead of keystrokes. Your settings, MCP servers, hooks, skills and accounts stay exactly
as the CLIs use them, because the CLIs are the ones doing the work.

It is a single 22.0 MB executable (Go server + WebView2 window), with no Node.js or other
runtime to install. Everything stays on your computer; nothing is sent anywhere except by
the CLIs themselves.

## Contents

- [Features](#features)
- [Screenshots](#screenshots)
- [Install](#install)
- [Remote access from your phone](#remote-access-from-your-phone)
- [Updates](#updates)
- [Security](#security)
- [Performance](#performance)
- [Build from source](#build-from-source)
- [Releasing](#releasing)
- [License](#license)

## Features

### Projects and sessions
- **Every session you ever had**, from `~/.claude/projects` and `~/.codex/sessions`, grouped
  by project folder in the sidebar, newest first, with the time of the last activity.
- **Instant search**: filter projects and sessions as you type, or open the command palette
  (**Ctrl+K**) to jump to any session, project or command.
- **Home screen** with the recent sessions of every project and one click to start a new
  Claude or Codex session in a folder you pick.
- **Organise**: rename, pin to the top and archive sessions and projects from a menu on
  each row (or a right-click); archived items wait in **Archived**, ready to be restored.
  Deleting a session erases its transcript for good, after a confirmation.
- **Search inside conversations**: from two letters on, the sidebar and the palette also
  find the words in every message ever exchanged, accents ignored, with the matching
  passage highlighted. The index is built in the background and kept up to date.
- **Context and cache at a glance**: the session header shows how full the context window
  is and how long the prompt cache stays warm; every answer shows its tokens in and out.
- **Settings** (gear icon or Ctrl+,): five palettes in light and dark, your own accent
  colour, fonts, text size and chat width; which notifications reach the computer and the
  phone. Saved on the computer, so every device follows them.
- **Lives in the tray**: one GodCLI at a time, closing the window keeps it running in the
  tray, optional start with Windows, Windows notifications that open the right session.
  "Install GodCLI" copies it to your programs with a Start menu entry, and it uninstalls
  from Windows' installed apps like any other program.
- **Tabs**: keep several sessions open; each tab shows whether it is working or needs your
  reply. Ctrl+N opens a new one, Ctrl+W or a middle-click closes it.
- **Long transcripts open at once**: transcripts are read from the end, a page at a time,
  and only the messages on screen are in the page. Earlier parts load as you scroll up,
  including the parts before a `/clear`.

### The chat
- **Real CLIs, chat on top**: new messages are typed into the real interactive `claude` or
  `codex` running in a terminal; the chat mirrors the transcript, the hooks and the screen.
- **Tool steps grouped and readable**: reads, searches, edits, commands and plans fold into
  one line ("5 steps · Read · Grep · Edit · Bash") that opens into each step, with the command,
  its output and the diff of every edit.
- **Markdown** with code blocks, tables, lists and links, and a copy button on messages.
- **Permission cards**: when the agent wants to run a command or edit a file, you get *Allow*,
  *Always allow* and *Deny* (with an optional reason), with the exact command or diff.
- **Question cards**: when the agent asks you something, its choices become buttons
  (single or multiple choice, plus a free answer).
- **Terminal questions in the chat**: the sign-in menus, theme choice
  and any other menu the CLI shows on its screen become a card with buttons or a text field.
  Sign-in links and device codes are shown with a copy button. You never need to look at
  the terminal, but it is one click away (**Chat / Terminal** switch) when you want it.
  Trust of the session's folder and, for Codex, its new hooks and its default sandbox are
  confirmed by GodCLI: a new session does not stop to ask.
- **Composer**: Enter sends, Shift+Enter adds a line, bulleted and numbered lists continue on
  their own, `/clear` clears the context, and the model and reasoning effort are chosen
  from a menu.
- **Attachments and images**: drop or paste files and screenshots; images in the transcript
  are shown inline and open full size.
- **Subagents**: work done by subagents is listed under the step that started it and opens
  with its own messages.
- **Live status**: *Idle*, *Working*, *Waiting for you* on every session and tab, so you see
  at a glance which one needs an answer.

### Four agents, one place
- **Claude Code, Codex, Cursor and OpenCode side by side**, each with its colour, in the same
  list; an agent that is not installed shows a link to its official page.
- **Switch agent with handoff**: move a conversation from one agent to another; GodCLI
  writes a summary of the work so far and starts the other agent with it, in the same folder.
- **Agents panel**: see which CLIs are installed and their version, install or update them
  with one click, and see the models each one offers.
- **Accounts**: several Claude and Codex accounts, each in a folder of its own; new sessions
  start with the active one, old ones resume with the account they began in.
- **Permissions, MCP servers and skills** of each agent, for you or for one project, edited
  in place without touching the rest of the CLI's configuration (a .bak copy is kept).
- **Code Mode** for Claude, for every new session or one session at a time, and Claude
  **plugins** (skills, commands, MCP servers, mods) listed and turned on and off from the panel.
- **Sessions MCP server**: every session can list projects and sessions, open or start
  another one and hand it a message (no deletions).

### Workspace
- **Files**: the project tree with a filter, new files and folders, rename, Recycle Bin,
  uploads, copy path and *Show in Explorer*.
- **Editor**: CodeMirror with syntax colours, Ctrl+S, unsaved marks, conflict warnings when
  the file changes on disk, Markdown and image previews. Paths in the chat open the file at
  the right line.
- **Search**: Ctrl+P opens a file by name, Ctrl+Shift+F searches the contents (ripgrep when
  installed), respecting .gitignore.
- **Tasks**: the project's task-master board (Alt+4), with drag and drop between columns, a
  sortable list, the next task to do and *Start in the chat*; set-up and PRD parsing run the
  task-master you installed.
- **Git**: changes with coloured diffs, stage, unstage, discard, commit, paged history with
  each commit's diff, branches, fetch, fast-forward pull and push (never forced). GodCLI runs
  no git hooks and no command from the repository's own config.

### More in the chat
- **Queued messages**: write while the agent works; messages wait above the box, can be
  edited and reordered, and go in order when the turn ends. Drafts follow you between devices.
- **Scheduled messages** for a date and time; one due while GodCLI was closed goes at the
  next start, marked as late.
- **Side questions**: ask something about a session without interrupting it; the agent
  answers read-only and the question stays out of the conversation.
- **Voice**: dictation and reading answers aloud through any OpenAI-compatible service.
- **Work queue**: what every session of a project is doing and what waits for you, with
  pause and resume of each task.
- **API keys and agent API**: programs on this computer can start a message in a session and
  read its answer. **Webhooks** send notifications, signed with HMAC-SHA256.
- **Plugins** installed from a git address, shown in a sandboxed frame, with their own server.
- **Browser for the agents**: Claude and Codex can open and drive the Chrome or Edge already
  installed (navigate, read the page, click, type, fill forms, upload, screenshots), each
  session with a profile apart from yours. The Browser panel shows the page live; you can
  click and type in it, for instance to sign in yourself, and stop any session.
- **Image editor before sending**: crop, rotate, draw, arrows, boxes, highlighter, text, blur
  or pixelate what should stay private, with undo. The viewer zooms, pans, copies and
  downloads, and moves between the pictures of a message.

### Phone, notifications and updates
- **Remote access** through a Cloudflare tunnel on your own domain, set up from a panel in
  three steps, or through **Tailscale**, visible only in your own tailnet (never Funnel); see
  [below](#remote-access-from-your-phone).
- **Import from CodeCLI and CloudCLI**: names, pins, archive, added projects, appearance,
  language, pending scheduled messages, webhooks and voice settings, read without touching
  the old program's files. Doing it twice adds nothing.
- **Android app** paired with a QR code, with **push notifications** when an agent asks for
  permission, needs you, or finishes a long turn.
- **Automatic updates** for the program and for the Android app, signed and verified.

### Comfort
- **Light and dark theme**, following Windows.
- **Five languages**: English, Italiano, Français, Español, Deutsch.
- **Keyboard first**: Ctrl+K palette, Ctrl+N new session, **?** shows every shortcut.
- **Responsive**: the same interface works in the window, in a browser and on a phone.

## Screenshots

| | |
|---|---|
| ![Home](docs/screenshots/home.png) | ![Codex session, light theme](docs/screenshots/codex-light.png) |
| **Home**: every project and recent session. | **Codex** in the light theme, with its steps opened. |
| ![Command palette](docs/screenshots/palette.png) | ![Remote access](docs/screenshots/remote.png) |
| **Command palette** (Ctrl+K): sessions, projects, commands. | **Remote access**: tunnel set-up in three steps. |
| ![Files](docs/screenshots/files.png) | ![Git](docs/screenshots/git.png) |
| **Files**: the project tree and the editor. | **Git**: changes, history and branches. |

*The screenshots use made-up projects.*

## Install

1. Download `godcli-windows-amd64.exe` from the
   [latest release](https://github.com/giorgiomanieri/GodCLI/releases/latest).
2. Run it: it installs GodCLI for your Windows user, with a desktop and a Start menu shortcut,
   and opens it. Windows may ask to confirm, since the program is not signed with a Microsoft
   certificate.
3. On first start, create the local account that protects GodCLI (it is only on this computer).

Requirements:
- Windows 10 or 11 (64-bit). WebView2 is part of Windows 11; on Windows 10 it is installed
  with Edge.
- Your own Claude and/or ChatGPT account. What the agents need and is missing (Git for Windows,
  [Claude Code](https://code.claude.com/docs/en/setup), [Codex](https://github.com/openai/codex))
  GodCLI downloads from its makers at the first start and installs by itself, without
  administrator rights.

Data lives in `%USERPROFILE%\\.godcli` (a SQLite database, attachments, settings).
Options: `--portable` runs GodCLI from where it is, without installing it; `GODCLI_SETUP=0`
installs nothing for the agents; `--server` runs only the server (http://127.0.0.1:3021); `GODCLI_HOME` and
`GODCLI_PORT` change the folder and the port.

## Remote access from your phone

GodCLI can be reached from your phone anywhere, without opening ports on your router:

1. Open **Remote access** (phone icon at the bottom of the sidebar).
2. **Install** `cloudflared` (one click, through winget), **sign in** to Cloudflare, and
   choose an **address** under a domain you own there, such as `godcli.example.com`.
3. Install **GodCLI for Android** (`GodCLI-Android.apk` from the release) and scan the QR
   code shown in the panel. The pairing code is valid for 5 minutes.

What the phone gets:
- The full interface: sessions, chat, permission cards, terminal questions.
- **Notifications** when an agent asks for permission, waits for you or finishes a turn
  longer than 20 seconds; they disappear by themselves once you answer on the computer.

Each paired phone is listed in the panel with its last activity, and can be disconnected
at any time. Technical details are in [docs/REMOTE.md](docs/REMOTE.md).

## Updates

- **Computer**: GodCLI checks the GitHub releases a few seconds after start and then every
  6 hours. A new version is downloaded in the background and **verified with an Ed25519
  signature** before it is kept. A banner offers *Restart now*; otherwise it is installed
  when you close GodCLI. The previous executable is kept until the next start.
- **Phone**: the app checks at start (at most once an hour), downloads the new APK, checks its
  SHA-256, and Android installs it only if it is signed with the same certificate. It can be
  turned off in the app's settings.

## Security

- The server listens on **127.0.0.1 only**. The window signs in with a one-time launch token;
  any browser needs the account password (5 wrong attempts → 1-minute pause).
- **Phones** reach GodCLI only through the tunnel and a separate gate: without a paired phone
  key every request gets an empty 404. Through the tunnel, internal routes (hooks, launch,
  account creation) and the remote-access settings are refused, and window cookies are not
  accepted. Phone keys are stored as hashes.
- **Strict Content-Security-Policy**, same-origin WebSockets, and every file path the API
  touches is checked against the project folders.
- **Updates are signed**: the program refuses any executable not signed by the release key,
  and downloads only from GitHub.
- GodCLI never answers CLI questions, permission requests or sign-ins on its own: it only
  shows them to you.

## Performance

| | CodeCLI 1.57 (Electron + Node) | GodCLI |
|---|---|---|
| RAM with the window open | ~1.1 GB | ~236 MB (server ~55 MB + WebView2) |
| Download | ~180 MB installer | 22.0 MB executable |
| Run-time dependencies | Node.js, node_modules | none |

Transcripts are never loaded whole: GodCLI keeps only an index of offsets and reads the
page you look at.

## Build from source

Needs Go 1.27+ and Node.js (only to build the interface).

```bash
cd web && npm ci && npm run build && cd ..
go build -trimpath -ldflags "-s -w -H windowsgui" -o bin/godcli.exe ./cmd/godcli
go test ./...
```

The Android app is in `android/` (Kotlin, Gradle); `node scripts/build-android.mjs` builds
the signed APK. The interface is Solid + TypeScript (`web/`), embedded in the executable.

| Folder | What it holds |
|---|---|
| `cmd/godcli` | entry point, window, icon |
| `internal/chat` | sessions over the real CLIs, hooks, permissions, terminal questions |
| `internal/screen` | terminal emulator that reads menus, fields and links off the screen |
| `internal/transcript`, `internal/catalog` | transcripts read by page, project and session index |
| `internal/terminals` | ConPTY terminals |
| `internal/cloudrun` | commands run in a project's Claude cloud session ([docs](docs/CLOUD-RUNS.md)) |
| `internal/remote`, `internal/phones` | Cloudflare tunnel, phone pairing, Web Push |
| `internal/update` | signed self-update |
| `internal/server` | HTTP and WebSocket API, tunnel gate |
| `web/` | the interface |
| `android/` | the phone app |

## Releasing

`node scripts/release.mjs 0.2.0 --notes "What changed"` tests, builds and signs the
executable, builds the Android app, and publishes a GitHub release with
`godcli-windows-amd64.exe`, its `.sig`, `GodCLI-Android.apk`, `GodCLI-Android.json` and
`SHA256SUMS.txt`. The release key lives outside the repository
(`~/.godcli-signing`, created by `scripts/release-key.mjs`).

## License

GodCLI is free software under the **GNU AGPL-3.0-or-later**: see [LICENSE](LICENSE) and
[NOTICE](NOTICE). Claude Code and Codex are products of Anthropic and OpenAI; GodCLI is an
independent project and is not affiliated with either.
