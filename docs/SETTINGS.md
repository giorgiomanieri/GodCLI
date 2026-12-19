# Settings and desktop: contract between server and interface

## Settings

One settings object per user, kept on the server so it follows the user on every
device (window, browser, phone). Unknown keys are dropped; wrong values fall back
to the default.

`GET /api/settings` → `Settings`; `PUT /api/settings` body: a partial `Settings`
(only the keys to change, nested objects merged) → the whole updated `Settings`.
400 `SETTINGS_INVALID` for a body that is not an object.

```json
{
  "appearance": {
    "theme": "system",          // system | light | dark
    "palette": "violet",        // violet | ivory | graphite | sage | night
    "accent": "",               // "" (palette accent) or "#rrggbb"
    "uiFont": "system",         // system | inter | plex-sans | source-serif
    "monoFont": "cascadia",     // cascadia | jetbrains | plex-mono | consolas
    "textSize": 14,             // 13..18 px, the chat and interface base size
    "chatWidth": "normal",      // narrow | normal | wide
    "showUsage": true           // tokens under each answer
  },
  "notifications": {
    "desktop": true,            // Windows notifications from the computer
    "phone": true,              // push to paired phones
    "permission": true,         // an agent asks for permission or a question
    "attention": true,          // an agent waits for you
    "turnDone": true,           // a turn longer than 20 s finished
    "sound": true               // play the Windows notification sound
  },
  "desktop": {
    "closeToTray": true,        // closing the window keeps GodCLI in the tray
    "startWithWindows": false   // start hidden in the tray when Windows starts
  }
}
```
The phone notifier and the desktop notifier both honour `notifications`.

## Desktop (Windows, window only; `GET` works everywhere, changes only from this computer)

`GET /api/desktop` →
```json
{ "available": true,              // false in --server mode or off Windows
  "version": "0.3.0",
  "installed": true,              // running from the installed copy
  "installDir": "C:\\Users\\me\\AppData\\Local\\Programs\\GodCLI",
  "startWithWindows": false }     // what the registry says now
```
- `POST /api/desktop/install` → copies the running program to the install folder,
  adds a Start menu shortcut and an entry in Windows' installed apps (current user,
  no administrator), then restarts from there: `{ "restarting": true }`.
  409 `ALREADY_INSTALLED`.
- `POST /api/desktop/reveal` body `{ "path": "..." }` → shows a file or folder in Explorer
  (selected, never opened). 404 if it does not exist.

Through the tunnel every `/api/desktop` route is refused, and `PUT /api/settings`
works (a phone may change the theme or turn off its notifications); the `desktop` keys
of a body sent through the tunnel are ignored (how GodCLI starts is changed only here).

Other answers: `install` and `reveal` give 403 from another computer and 404
`DESKTOP_UNAVAILABLE` without the window (`--server`, not Windows); `reveal` gives 404
`PATH_NOT_FOUND` and 400 `PATH_INVALID` for a path that is not absolute.

## Behaviour of the window (no API)

- **One GodCLI at a time** (per data folder, `GODCLI_HOME`): launching it again brings the open window to the front.
- **Tray icon** with the logo; menu: Open GodCLI, Open in browser, Start with Windows (✓),
  Check for updates, Quit. A click on the icon opens the window.
- **Closing the window** hides it in the tray when `desktop.closeToTray`; the first time,
  a notification says GodCLI is still running there. Quit from the tray exits.
- **Start with Windows**: a value in HKCU Run starting `godcli.exe --hidden` (tray only).
- **Desktop notifications**: Windows notifications (from the tray icon) for the events in
  `notifications`, only when the window is not in front. A click opens the window on
  that session: the server sends `{"type":"open_session","provider":"...","sessionId":"..."}`
  on the events WebSocket, and the interface opens it.
- **Uninstall** (from Windows' installed apps) runs `godcli.exe --uninstall`: removes the
  program, shortcut, Run value and uninstall entry; asks whether to also delete the data
  in `~/.godcli` (default: keep).
