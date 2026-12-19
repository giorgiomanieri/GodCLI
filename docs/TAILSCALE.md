# Remote access through Tailscale: contract

An alternative to the Cloudflare tunnel (docs/REMOTE.md). `tailscale serve` shares, on the
user's own tailnet only, `https://<machine>.<tailnet>.ts.net` (port 443). Funnel (public
internet) is never used. The address leads to a loopback listener of GodCLI of its own,
behind the same phone gate as the tunnel; the main listener is never Tailscale's target.

## How a request goes

phone (Tailscale app on, same account) → tailscaled on the PC (HTTPS, certificate from
Tailscale) → `http://127.0.0.1:<gate port>` → `tailscaleGate` → `Gate` → the same handler
as the window.

- `tailscaleGate` answers 404 with an empty body to a request with `Tailscale-Funnel-Request`
  or without `Tailscale-User-Login` (set by tailscaled for people signed in to the tailnet).
  `Cf-Connecting-Ip` is replaced by the last `X-Forwarded-For` hop tailscaled added, so the
  claim counts wrong codes by the real caller.
- `Gate` then applies everything of docs/REMOTE.md: the `godcli_phone` cookie is the
  sign-in, `POST /api/phones/claim` is the only way in without it, the computer-only paths are 404.
- `fromTunnel` is also true for any request that carries tailscaled's headers
  (`Tailscale-User-Login`, `-User-Name`, `-User-Profile-Pic`, `-Funnel-Request`, `-Headers-Info`):
  if the user points `tailscale serve` at the main port by hand, those requests come from
  loopback but are never treated as this computer's own (no session, no local-only route).

The gate port is chosen once and saved in `~/.godcli/tailscale.json` (`{"port":N}`, 0600),
so the rule Tailscale remembers keeps working across restarts. If another program holds
that port at start, GodCLI listens on a new one and moves its rule there.

## Routes (signed-in user, from this computer only; 404 through any gate)

- `GET /api/remote/tailscale` →
  `{"state","machine?","hostname?","tailnet?","ips?":[],"url?","actionUrl?","portBusy","downloadUrl","lastError?"}`
  - `state`: `not-installed` (no tailscale binary), `not-running` (tailscaled does not answer),
    `signed-out` (actionUrl = Tailscale's sign-in page when it gives one), `needs-approval`
    (actionUrl = the admin console), `stopped`, `starting`, `no-https` (no MagicDNS name),
    `off`, `on` (url = the address for the phone).
  - `portBusy`: port 443 already shares something of the user's; GodCLI never replaces it.
  - `actionUrl` is only ever a `https://login.tailscale.com/...` page.
- `POST /api/remote/tailscale/enable` → status. Runs
  `tailscale serve --bg --yes --https=443 http://127.0.0.1:<gate port>`. When Tailscale asks
  to allow HTTPS addresses, the answer is `off` with that page in `actionUrl`; once allowed,
  the same call shares it. Errors: 409 `TAILSCALE_NOT_INSTALLED`, `TAILSCALE_NOT_CONNECTED`,
  `TAILSCALE_NO_HTTPS`, `TAILSCALE_PORT_BUSY`; 502 `TAILSCALE_COMMAND_FAILED`.
- `POST /api/remote/tailscale/disable` → status. Removes only GodCLI's rule (port 443, path
  `/`, proxy = GodCLI's gate): `serve --yes --https=443 off`, or with `--set-path=/` when the
  user has other paths on that address. Paired phones stay paired.
- `POST /api/remote/tailscale/pairing` → `{"uri":"godcli://pair?host=<machine>.<tailnet>.ts.net&code=…","expiresAt":<unix ms>}`;
  409 `TAILSCALE_NOT_ON` while not shared. Same code as `POST /api/phones/pairing` (one at a time).

Errors: `{"error":"<message>","code":"<CODE>"}`.

## Commands

Always an argument array (never a shell), hidden window, the whole tree ended at the
timeout: 10 s for `status --json --peers=false` and `serve status --json`, 30 s to remove,
10 min for `serve` while the user is on Tailscale's page. GodCLI never runs `up`, `login`,
`logout`, `funnel` or `set`: signing in is done by the user in the Tailscale app.

Binary: `%ProgramFiles%\Tailscale\tailscale.exe` (or ProgramW6432), the macOS app, `/usr/bin`,
`/usr/local/bin`, then PATH. Download: https://tailscale.com/download.
