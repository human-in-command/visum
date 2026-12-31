> 🇫🇷 [Version française](../fr/CONNECTEUR_WHATSAPP.md)

# WhatsApp Connector (`whatsapp`) via GOWA

> **Thank you, GOWA.** This connector talks to [**aldinokemal/go-whatsapp-web-multidevice** (`GOWA`)](https://github.com/aldinokemal/go-whatsapp-web-multidevice) (MIT), the open-source WhatsApp REST API this integration is built on. All WhatsApp protocol work is theirs; Visum only consumes their REST API.

Connects Visum to a self-hosted WhatsApp bridge over HTTP/HTTPS using only the Go standard library (`internal/connectors/whatsapp/`), through the shared REST client (`internal/connectors/client.go`).

This connector is **100 % optional**: it composes freely beside Microsoft 365, Gmail, IMAP, and SMS accounts in the same Visum database and the same `assistant.ini`. **GOWA runs beside Visum, never inside it** — Visum ships no WhatsApp daemon, no media store, and no pairing session of its own.

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates and writing styles. Plain text only (`TEXTE_BRUT = True`, `TEXTE_MAX = 4096`), no inline images, no mail, no group creation (reactions can be sent, see below), and **direct sending stays closed until the owner sets `ENVOI=direct`** in the vault.

## ⚠️ Read this first: an unofficial client, outside Meta's terms

GOWA is an **unofficial WhatsApp Web client** (it speaks the WhatsApp Web protocol against WhatsApp servers; it is not built or endorsed by Meta). Using it sits **outside Meta's consumer terms of service**, so a number paired through it carries a **residual risk of restriction or suspension by WhatsApp/Meta** that Visum cannot remove. Mitigations that are in your control: run GOWA as a stable, always-on local daemon on a residential connection (no rapid reconnect/pairing churn, no blasts, no automation patterns at scale), keep every send behind Visum's human-validated pre-flight, and be ready to fall back to the phone app if WhatsApp ever challenges the session. If that risk is unacceptable for a number, do not pair it here.

## Step-by-step setup (human or AI agent, on any machine)

Prefer a secondary number: WhatsApp may restrict a number linked to an unofficial client.

### 1. Run GOWA locally, loopback only

Option A — Docker (compose file on your own disk; pin a release tag from the upstream releases page instead of a floating tag):

```yaml
services:
  gowa:
    image: aldinokemal2104/go-whatsapp-web-multidevice:latest
    container_name: gowa
    restart: unless-stopped
    environment:
      # Inside the container the server must listen on all interfaces for the
      # published port to reach it; the HOST side below is loopback-only.
      APP_HOST: "0.0.0.0"
      APP_PORT: "3000"
      APP_BASIC_AUTH: "visum:<choose-a-password>"
      APP_STATICS_REQUIRE_AUTH: "true"
    ports:
      - "127.0.0.1:3000:3000"
    volumes:
      - ./gowa-data:/app/storages
      - ./gowa-statics:/app/statics
```

Start it with `docker compose up -d`, then check the health probe from the same machine: `curl -u visum:<choose-a-password> http://127.0.0.1:3000/health`. Never publish the GOWA port on a LAN or the public internet: a reachable port means anyone who guesses the Basic Auth password owns your WhatsApp session. On a multi-device machine, restrict it by host firewall/`127.0.0.1` binding exactly as shown.

Option B — single binary: download a release binary from the upstream project, then run it with `APP_HOST=127.0.0.1`, `APP_PORT=3000`, the same `APP_BASIC_AUTH`, and `APP_STATICS_REQUIRE_AUTH=true` in its environment. The single-host shortcut keeps it loopback-only by construction. Keep its data directory backed up like a database: it holds the WhatsApp session keys.

Either way: **one GOWA server per phone number** you pair through Visum, stable storage on disk (never in-memory), and debug logging off in normal use (GOWA warns that debug traces can include phone numbers).

### 2. Declare the account in Visum

In `~/.config/assistant/assistant.ini` (a phone number is needed so Visum recognizes you as the owner; see "Phone identities & routing" below):

```ini
[general]
default_country_code = 33

[espace.perso]
nom = Personal
categorie = perso
actif = 1

[compte.wa-perso]
espace = perso
provider = whatsapp
envoi_mode = brouillon
```

### 3. Store the bridge settings in the vault (never in `assistant.ini`)

```bash
visum connection --settings --connector whatsapp
```

Accepted keys, one `KEY=value` per line on stdin: `WHATSAPP_URL` (e.g. `http://127.0.0.1:3000`), `WHATSAPP_USER`, `WHATSAPP_PASSWORD`, `WHATSAPP_DEVICE` (the GOWA device-slot id, sent as the `X-Device-Id` header; leave empty with a single GOWA slot), `WHATSAPP_PHONE` (your number in E.164, e.g. `+33639980102`), and `ENVOI` (`direct` only when you deliberately open direct sending; anything else keeps sends closed). Plain `http://` is allowed only for loopback (`127.0.0.1`, `localhost`, `::1`), RFC 1918 private networks, `100.64.0.0/10`, and `*.ts.net`; any public host requires `https://`. The connector verifies the URL with `rest.verifier_url` (`internal/connectors/client.go`) before every call.

### 4. Pair by code — no QR scan

```bash
visum connection --connector whatsapp
```

Visum asks GOWA to start phone-number pairing for the configured device slot and shows you a one-time pairing code (never stored in the vault or the database). On the phone: **WhatsApp > Linked devices > Link a device > Link with phone number instead**, then type the code. If the device is already paired, the command simply reports the connected state instead of asking again. Check the stored state, read-only, with:

```bash
visum connection --state --connector whatsapp
```

That state view shows setting *names*, scopes, and whether sending is open — never the password, never a pairing code.

### 5. Attach phone identities

Attach an E.164 phone number to an existing person (WhatsApp targets use a known `wa:` messaging identifier or derive `<digits>@s.whatsapp.net` from a unique phone number):

```bash
visum person identity-add <person> --phone +33639980102
```

Do this for yourself (from `WHATSAPP_PHONE`) and for each usual contact. When starting a 1-on-1 message, target the WhatsApp account explicitly with `--account`:

```bash
visum preflight open --action message --recipient <person> --account wa-perso --topic general --commitment no
visum propose --person <person> --account wa-perso --text "Hello" --judgment no --reason "owner check"
visum send --proposal ID --preflight PF-N
```

### First collection

The chats are read by `visum collect --teams`: the option keeps its historical name and covers every chat connector. `visum collect` alone reads mail and calendars, which this connector does not have, and says that nothing was read. Agree with the owner how far back to look in the history, then run:

```bash
visum collect --teams --account wa-perso
```

The scheduled chat pass of the [install guide](INSTALL.md) runs the same command every minute.

### 6. Optional bounded historical backfill

To import older WhatsApp messages stored by GOWA into Visum as closed historical messages (read-only, resumable, bounded, zero wake-ups):

```bash
visum collection history --connector whatsapp --days 30 --dry-run
visum collection history --connector whatsapp --days 30
visum collection history --connector whatsapp --days 90 --resume
```

Messages newer than or equal to the live collection cursor are left to regular collection so they can still wake the agent.

**How far back GOWA can go:** GOWA's `GET /chats` (all active and archived chats) and `GET /chat/{chat_jid}/messages` (`limit` / `offset`, up to 100 messages per page) query GOWA's local storage database without triggering on-demand WhatsApp history sync. Depth is therefore whatever WhatsApp pushed during multi-device pairing (`HistorySync`) plus messages seen since GOWA has been running: a few days to a few weeks with GOWA's default browser-like sync, or up to a year or more when GOWA is paired with `WHATSAPP_FULL_HISTORY_SYNC=true` (`WHATSAPP_FULL_HISTORY_DAYS`).

## How collection and sending behave

- **Collection** first reads the session state of the device (`GET /devices/{device_id}/status`, or `GET /devices` without `WHATSAPP_DEVICE`): GOWA serves chats from its own store, so a device that is no longer logged in would otherwise look like a quiet day; such a pass fails with `auth_required` (exit `7`), which the health of the collection counts. It then lists chats (`GET /chats`) and fetches the messages (`GET /chat/{chat_jid}/messages`) of each non-ignored chat whose `last_message_time` is after its cursor (a chat without that time is always read), with bounded pagination and a per-chat cursor. The first pass is closed history (`sections_initiales = ["chats"]`): it marks each chat without waking anyone for old messages. One chat failing warns and freezes only that chat's cursor; the others still collect. `status@broadcast` and `@newsletter` chats are ignored. Historical backfill (`visum collection history --connector whatsapp`) walks active and archived chats page by page (`limit`/`offset`), writes older messages as closed history with zero wake-ups, and leaves messages at or above the live collection cursor untouched.
- **Page limit:** a pass reads at most 3 pages of 100 messages per chat, from the chat's cursor. GOWA answers **newest first**, so when the third page is full the older messages are never read: the pass warns and records a `page_limit` gap for that chat, from the cursor to the oldest message read (an unknown start is completed with the time of the last read when that is not after the oldest message read, and stays unknown otherwise). Were a bridge to answer oldest first, nothing would be skipped: the pass only warns, and the next one reads on. The first pass records no gap.
- **Sender attribution** is by JID, never by display name. Device suffixes (`:4` and friends) are stripped. A phone number is derived only from an `@s.whatsapp.net` JID or an explicit phone field from GOWA. **`@lid` identities are opaque**: a contact known only as `something@lid` keeps that identifier (`wa:something@lid`) and is *never* merged with another person because of a shared push name; attach a phone number explicitly (step 5) to link them. Your own messages (`is_from_me`) are marked as the owner's.
- **Attachments** (images, documents, voice notes/audio) are collected as pieces and downloaded on demand (`GET /message/{message_id}/download?phone=<chat_jid>`), with size checks before and after transfer and a safe-path check on the server-reported file path. Writes always go through the safe attachment writer (`rest.ecrire_piece` in `internal/connectors/client.go`): `0600` files, no overwrites, forbidden extensions refused.
- **Sending** is a single `POST /send/message` per message, with an `Idempotency-Key` derived from the confirmed pre-flight; it is never retried blindly. A timeout, a `5xx`, or a `2xx` reply without a message id is classified uncertain (`ErreurEnvoiIncertain`) so the send reservation locks instead of double-sending. `4xx` replies are certain failures. Sending is refused outright (zero network calls) until `ENVOI=direct` is set in the vault by the owner.
- **Reactions** are collected on the existing message read: GOWA exposes them in the `reactions` field of each `GET /chat/{chat_jid}/messages` message payload (`emoji`, `sender_jid`, `sender_display_name`, `is_from_me`, `timestamp`), parsed into normalized `SourceReaction` entries (emoji, author JID/name, owner attribution via `is_from_me`, UTC timestamp when GOWA tells it). No extra call, no extra cursor: when a message carries no reactions, collection and cursors are unchanged.
- **Sending a reaction** (or taking it away) is one `POST /message/{message_id}/reaction` per reaction, with the chat JID and the emoji (`""` to remove it), behind the same SHA-256 pre-flight (`reaction` action on that chat), an `Idempotency-Key` derived from the confirmed pre-flight, and `ENVOI=direct`: until the owner sets it, the write is refused outright (zero network calls). The emoji is normalized the same way as Microsoft 365: a known name (`like`, `heart`, `laugh`, `surprised`, `sad`, `angry`) becomes its emoji, a literal emoji passes as it is, anything else is a classed usage refusal. As for messages, a timeout or a `5xx` is an uncertain write (`ErreurEnvoiIncertain`) so nobody retries before looking; a `4xx` is a certain failure.
- **Not supported**, refused in a classed way: mail operations and group creation. WhatsApp groups you already belong to are collected read-only or written to like any other chat.

## Phone identities & routing

Multi-account routing reuses the shared phone rules (`internal/core/memory_phone.go`): the `whatsapp` connector advertises `PREFIXE = "wa"`, so a known `wa:` messaging id wins, otherwise `<digits>@s.whatsapp.net` is derived from the person's unique E.164 phone. Because collection can surface `@lid` senders with no phone at all, such a person can still receive a *reply in the same chat* — but a brand-new 1-on-1 requires a `wa:` id or a phone on the person record, exactly as for SMS. Ambiguity (several `wa:` ids, several phones) is a refusal, never a guess.

## Known limits

- **Late messages:** each read of a conversation starts 72 hours before its cursor, for a message delivered late; what is already stored is not added twice. A conversation the list calls unchanged is still read: once an hour while its last message is under 24 hours old, so its late message arrives within about an hour; once a day while it is under 72 hours old; an older conversation gets it with its next message. **Lost for good:** a message more than 72 hours late, and one stamped before the first pass or before the update that added this margin.
