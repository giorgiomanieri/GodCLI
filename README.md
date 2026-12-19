# GodCLI

A local-first interface for Claude Code and Codex, rewritten from CodeCLI to use a
fraction of the memory: one Go executable that holds the server, the window (WebView2)
and the tray icon. No Node.js at run time.

**Status:** early. The plan and what is done are in [docs/PLAN.md](docs/PLAN.md).

## Targets

| | CodeCLI 1.57 | GodCLI |
|---|---|---|
| RAM, app alone | ~1.1 GB | under 250 MB |
| Installer | ~180 MB | under 30 MB |
| Run-time dependencies | Node.js, node_modules | none (WebView2 ships with Windows 11) |

## Build

Needs Go 1.27+ and, to build the interface, Node.js (only at build time).

```bash
cd web && npm ci && npm run build && cd ..
go build -trimpath -ldflags "-s -w -H windowsgui" -o bin/godcli.exe ./cmd/godcli
```

`bin/godcli.exe` opens the window; `bin/godcli.exe --server` runs only the server on
http://127.0.0.1:3021. It listens on this computer only unless `GODCLI_LISTEN_LAN=1`.

## License

AGPL-3.0-or-later: see [LICENSE](LICENSE) and [NOTICE](NOTICE).
