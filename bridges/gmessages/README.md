# Visum Google Messages Bridge (`visum-gmessages-bridge`)

Optional, standalone loopback REST daemon that bridges "Google Messages for web" (SMS, MMS, and RCS) to Visum.

> **Credit:** protocol implementation comes from [`mautrix/gmessages`](https://github.com/mautrix/gmessages) (`pkg/libgm`, AGPL-3.0-or-later) by Tulir Asokan and contributors. Visum ships this bridge as a separate Go module (`bridges/gmessages/go.mod`) so the core Visum binary and its `go.mod` stay untouched.

## Important Notice (Read Before Pairing)

- **Unofficial client:** this bridge speaks the "Google Messages for web" protocol via `libgm`; it is neither developed nor endorsed by Google.
- **Traffic goes through Google:** messages, metadata, and encrypted attachments transit Google's servers exactly as when using Google Messages for web in a browser.
- **Full message access:** the paired session file (`session.json`, stored in `0600`) gives access to all SMS, MMS, and RCS conversations on the paired phone. Protect it like a vault key and never commit, share, or copy it into logs or backups outside your encrypted storage.

## Security Guarantees

- **Loopback only & browser isolation:** `--listen` refuses any non-loopback address (only `127.0.0.1`, `::1`, or `localhost`), and every HTTP request with a non-loopback `Host` header (DNS rebinding) or browser `Origin` / `Sec-Fetch-Site` header is rejected with `403`.
- **Mandatory authentication:** every HTTP endpoint (including `/health` and `/status`) requires `Authorization: Bearer <token>` (constant-time check; minimum 16 bytes; refuses to start without one).
- **Owner-only storage (`0600`):** session files, token files, cookie inputs, and the idempotency store are verified and written atomically with `0600` permissions inside a `0700` directory.
- **Zero-leak logging:** `libgm` runs with `zerolog.Nop()`, and bridge logs record only technical events, static route patterns, HTTP status codes, durations, and safe error codes — never message bodies, contacts, phone numbers, conversation titles, IDs, cookies, tokens, or decryption keys.
- **Single-attempt idempotent sending:** `POST /send` requires `Idempotency-Key`, persists the send record (hash only, no content or phone number) before any upstream call, never retries `SendMessage`, and never replays an already-attempted key (even after a restart).
- **Explicit read-marking only:** no `GET` endpoint ever marks conversations or messages as read; read-marking happens only on explicit `POST /chats/{conversation_id}/read`.
- **Optional read-only mode:** start with `--read-only` to refuse all write endpoints (`POST /send`, `POST /chats/{id}/read`) at the bridge level.

## Phone Battery

The inbox list is answered from memory, followed by the live events, and read from the phone only at start, after a gap, and once an hour; the protocol ping is sent every 15 minutes (see [API.md](API.md)). After updating the sources, **rebuild and reinstall this binary, then restart `serve`**: updating Visum does not update the bridge.

## Compile From Source

```bash
cd bridges/gmessages
CGO_ENABLED=0 go build -o visum-gmessages-bridge ./cmd/visum-gmessages-bridge
```

## Setup & Usage

### 1. Generate a Bearer authentication token (`0600`)

```bash
./visum-gmessages-bridge token-gen --out ~/.config/visum-gmessages/bridge.token
```

### 2. Pair via Google account + emoji (no QR available)

Google Messages on Google-account-linked phones uses Google account (Gaia) emoji pairing rather than QR codes.

> **Important — export cookies from an isolated Firefox profile (or isolated Chrome with DBSC disabled):**
> - **Option A (Firefox):** sign into `https://messages.google.com/web/config` in an **isolated Firefox profile** (or dedicated Firefox window), export the Google cookies (`SID`, `HSID`, `OSID`, `SSID`, `APISID`, `SAPISID`, plus `__Secure-1PSIDTS` if present), and **close Firefox without clicking "Sign out"**.
> - **Option B (isolated Chrome/Chromium with DBSC disabled):** launch Chrome/Chromium with a disposable `--user-data-dir` and `--disable-features=DeviceBoundSessions,EnableBoundSessionCredentials`, sign into `https://messages.google.com/web/config`, export the Google cookies, and **close the browser without clicking "Sign out"**.
> - **Never export cookies from a regular Chrome/Chromium profile:** by default Chrome enables Google DBSC (Device Bound Session Credentials) and rotates short-lived `__Secure-1PSIDTS` cookies in the background, which `libgm` does not rotate. Cookies copied from a standard Chrome profile fail with `HTTP 401` after roughly 20–30 minutes even though the phone pairing remains intact.
> - Do not keep that isolated browser session open or sign out of it, or Google will invalidate the exported cookies.

Write the exported cookies into a `0600` file (or pipe them on stdin with `--cookies-file -`), then run:

```bash
./visum-gmessages-bridge pair \
  --session ~/.config/visum-gmessages/session.json \
  --cookies-file ~/.config/visum-gmessages/cookies.json
```

When the command prints `EMOJI=...`, open Google Messages on your phone, accept the pairing prompt, and tap the matching emoji. Once completed, the session is written atomically in `0600` and you can shred the temporary cookies file.

### 3. Refresh expired cookies without re-pairing (`reauth`)

If Google invalidates the cookies while the phone pairing is still intact (`GET /status` reports `state: "revoked"` / `session_revoked: true`), you can inject fresh cookies (from an isolated Firefox profile or DBSC-disabled isolated Chrome) without redoing emoji pairing on the phone:

```bash
./visum-gmessages-bridge reauth \
  --session ~/.config/visum-gmessages/session.json \
  --cookies-file ~/.config/visum-gmessages/cookies.json
```

The command validates the cookies against `/web/config`, verifies they match the paired Google account, confirms reconnection, and atomically updates `session.json` in `0600`. Restart `visum-gmessages-bridge serve` afterwards and shred the temporary cookies file.

### 4. Start the loopback REST daemon

```bash
./visum-gmessages-bridge serve \
  --listen 127.0.0.1:8765 \
  --session ~/.config/visum-gmessages/session.json \
  --token-file ~/.config/visum-gmessages/bridge.token
```

Pass `--read-only` during initial observation if you want to block outbound writes at the bridge layer as well.

## REST API Contract

See [API.md](API.md) (`bridges/gmessages/API.md`) for the complete specification of routes, fields, opaque cursors, authentication, idempotency, and error codes.
