# Remote access: contract between server, interface and Android app

GodCLI is reached from a phone through a Cloudflare tunnel of the user's own domain
(named tunnel, cloudflared on the PC). The tunnel leads to a second listener on
127.0.0.1 (the "tunnel gate"), never to the main one. Only paired phones get through;
to anyone else every path answers 404 with an empty body.

## Pairing

1. The PC shows a QR code with `godcli://pair?host=<hostname>&code=<22 chars base64url>`.
   The code lasts 5 minutes; a new one replaces the old one.
2. The app calls `POST https://<host>/api/phones/claim` `{"code","name"}` and gets
   `{"data":{"key":"<43 chars>","phoneId":"<uuid>"}}`. Wrong/expired code: 403
   `{"error":"...","code":"PHONE_CODE_INVALID"}`; too many attempts: 429 `"code":"PHONE_TOO_MANY_ATTEMPTS"`.
3. From then on every request (page, API, WebSocket) carries the cookie
   `godcli_phone=<key>` (Secure; HttpOnly; SameSite=Strict, set by the app in the WebView's CookieManager).
   Through the gate that cookie *is* the sign-in: the interface sees the user as signed in
   (`GET /api/auth/status` → `signedIn: true`), no password asked.

## Phone-only routes (through the tunnel only; 404 elsewhere)

- `GET /api/phones/self` → `{"data":{"vapidPublicKey":"<base64url, uncompressed P-256>"}}`.
  A key the PC does not know → 404 with an empty body (the app then shows "disconnected").
- `PUT /api/phones/push` `{"endpoint":"https://fcm.googleapis.com/...","keys":{"p256dh","auth"},"canDismiss":true}` → `{"data":{"saved":true}}`.
  Only endpoints on fcm.googleapis.com are accepted.

## Notifications (Web Push, RFC 8291 aes128gcm + VAPID)

Payload JSON:
- show: `{"title":"...","body":"...","data":{"sessionId":"...","provider":"claude|codex","tag":"provider:sessionId:kind"}}`
- dismiss (seen on the PC): `{"type":"dismiss","data":{"sessionId":"..."}}`
Sent when an agent asks for permission, needs an answer in its terminal, or ends a turn.

## Management routes (signed-in user, from this computer only; refused through the tunnel)

Tunnel:
- `GET /api/remote/tunnel` → `{"state":"not-installed|signed-out|no-address|off|connecting|on","hostname?","actionUrl?","canInstall","isInstalling","hasInstallFailed","lastError?"}`
- `POST /api/remote/tunnel/install` (winget, Windows) → status
- `POST /api/remote/tunnel/signin` `{"useOtherDomain":false}` → status (actionUrl = Cloudflare's page to open)
- `POST /api/remote/tunnel/address` `{"name":"godcli.example.com"}` → status. Errors: 400 `CLOUDFLARE_INVALID_NAME`, 409 `CLOUDFLARE_NAME_TAKEN`, `CLOUDFLARE_WRONG_DOMAIN`, 502 `CLOUDFLARE_COMMAND_FAILED`.
- `POST /api/remote/tunnel/enable`, `POST /api/remote/tunnel/disable` → status
- `DELETE /api/remote/tunnel` → status (also disconnects every phone)

Phones:
- `GET /api/phones` → `[{"id","name","createdAt","lastSeenAt","hasNotifications"}]`
- `POST /api/phones/pairing` → `{"uri":"godcli://pair?...","expiresAt":<unix ms>}` (409 `PHONE_NO_ADDRESS` without a hostname)
- `DELETE /api/phones/{id}` → the new list
- `POST /api/phones/test` → sends a test notification to every phone with notifications → `{"sent":n}`

Errors everywhere: `{"error":"<message>","code":"<CODE>"}` with the HTTP status.

## Android app

Package `com.godcli.android`, scheme `godcli://pair`, cookie `godcli_phone`. The APK is
`release/android/GodCLI-Android.apk`, signed with the key in `~/.codecli-signing/android.properties`
(the same developer key as CodeCLI; never committed).
