> 🇫🇷 [Version française](../fr/CONNECTEUR_GMESSAGES.md)

# Google Messages Connector (`gmessages`)

> **Thank you, `mautrix/gmessages`.** Protocol support in the companion bridge (`visum-gmessages-bridge`) is built on [**`mautrix/gmessages`**](https://github.com/mautrix/gmessages) (`pkg/libgm`, AGPL-3.0-or-later). All "Google Messages for web" protocol work is theirs; Visum itself stays with only the Go standard library and only consumes the bridge's loopback REST API.

Connects Visum to a self-hosted Google Messages bridge over loopback HTTP/HTTPS using only the Go standard library (`internal/connectors/gmessages/`), through the shared REST client (`internal/connectors/client.go`).

This connector is **100 % optional**: it composes freely beside Microsoft 365, Gmail, IMAP, SMS Gateway, and WhatsApp accounts in the same Visum database and the same `assistant.ini`. **The bridge runs beside Visum, never inside it** — Visum ships no Google Messages protocol code, no pairing session, and no media cache of its own.

Compared to the Android SMS Gateway connector (`sms_gateway`), `gmessages` collects **SMS, MMS, and RCS** conversations (1-on-1 and existing groups), reports **read/unread state** from the phone (`source_read`), collects **messages typed directly on the phone** (`de_titulaire = 1`), and supports **bounded historical backfill** (`visum collection history`).

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates and writing styles. Plain text only (`TEXTE_BRUT = True`, `TEXTE_MAX = 4096`), no inline images, no mail, no reactions, no group creation, and **direct sending stays closed until the owner sets `ENVOI=direct`** in the vault.

## ⚠️ Read this first: risks and privacy boundaries

Before pairing your phone, make sure you accept all three facts below:

1. **Unofficial client**: the companion bridge speaks the reverse-engineered "Google Messages for web" protocol (`mautrix/gmessages`); it is neither built nor endorsed by Google. Google can change the protocol, challenge the session, or revoke pairing at any time.
2. **Traffic goes through Google servers**: just like the official "Google Messages for web" interface, paired traffic transits through Google's servers and your phone (RCS end-to-end encryption terminates on the bridge host; SMS/MMS transit through your carrier and Google's pairing relay).
3. **The paired session opens access to all messages on the phone**: once paired, the bridge session can read your entire SMS, MMS, and RCS history and send messages from your phone. Keep the bridge bound to loopback (`127.0.0.1` / `::1`) only, protect its `0600` session file inside a `0700` directory, use a strong random Bearer token (at least 16 bytes), and never expose the bridge port on a LAN or the internet.

If any of these trade-offs is unacceptable for a phone number, do not pair it here.

## Step-by-step setup (human or AI agent, on any machine)

### 1. Pair and run `visum-gmessages-bridge` locally (loopback only)

Pairing uses a Google account cookie set and an interactive emoji tap on the phone, so it is exposed **only** through the bridge CLI (`visum-gmessages-bridge pair`), never over HTTP:

- Extract the Google cookies from **Firefox** in a dedicated isolated profile, then **close the profile without signing out** — or from an **isolated Chrome/Chromium profile with DBSC disabled** (launched with a disposable `--user-data-dir` and `--disable-features=DeviceBoundSessions,EnableBoundSessionCredentials`, then closed without signing out). **Never export cookies from a regular Chrome profile** (DBSC rotates `__Secure-1PSIDTS`, causing `HTTP 401` after ~20–30 minutes).
- Pair once on the bridge host (`visum-gmessages-bridge pair`), keeping cookies in a `0600` file (or piping on stdin) and storing the resulting session atomically in `0600` inside a `0700` directory.
- When cookies later need to be refreshed without re-pairing the phone, renew them with `visum-gmessages-bridge reauth` and restart `visum-gmessages-bridge serve`.
- See [`bridges/gmessages/README.md`](../../bridges/gmessages/README.md) for building and running the bridge, and [`bridges/gmessages/API.md`](../../bridges/gmessages/API.md) for the REST API contract.
- Start the bridge daemon bound strictly to loopback (`http://127.0.0.1:8765` or `http://[::1]:8765`), with a mandatory Bearer token of at least 16 bytes. Never publish the bridge port on a LAN or the public internet.
- The bridge never logs message text, subjects, filenames, contacts, phone numbers, conversation titles, IDs, cookies, tokens, or decryption keys.

### 2. Declare the account in Visum

In `~/.config/assistant/assistant.ini` (configure `default_country_code` so national numbers normalize cleanly to E.164):

```ini
[general]
default_country_code = 33

[espace.perso]
nom = Personal
categorie = perso
actif = 1

[compte.gm-perso]
espace = perso
provider = gmessages
envoi_mode = brouillon
```

### 3. Store the bridge settings in the vault (never in `assistant.ini`)

```bash
visum connection --settings --connector gmessages
```

Accepted keys, one `KEY=value` per line on stdin:

- `GMESSAGES_URL`: loopback bridge URL (e.g. `http://127.0.0.1:8765`). Plain `http://` is allowed only for loopback (`127.0.0.1`, `localhost`, `::1`), RFC 1918 private networks, `100.64.0.0/10`, and `*.ts.net`; any public host requires `https://`, and credentials in the URL are always refused (`rest.verifier_url` in `internal/connectors/client.go`).
- `GMESSAGES_TOKEN`: mandatory Bearer token (`Authorization: Bearer <token>`, at least 16 bytes on the bridge). Stored only in SQLite `secret`, never printed, logged, or included in error messages.
- `GMESSAGES_PHONE`: optional owner phone number in E.164 (e.g. `+33639980101`), used offline by `moi()` alongside SIM numbers reported by the bridge.
- `ENVOI`: set `ENVOI=direct` only when the owner deliberately opens direct sending; any other value keeps sending closed.

### 4. Verify the paired session (read-only)

```bash
visum connection --state --connector gmessages
```

This read-only check queries `GET /status` on the bridge and reports whether the session is paired, connected, and the phone is responding — showing setting *names* and scopes, never the Bearer token.

```bash
visum connection --connector gmessages
```

Succeeds when the bridge is paired, connected, and the phone is responding; returns exit `7` (`auth_required`) if the session is unpaired or revoked (refresh cookies via `visum-gmessages-bridge reauth`, or re-pair via `visum-gmessages-bridge pair`), or exit `4` if the bridge or phone is temporarily unreachable.

### 5. Attach phone identities and send via pre-flight

Attach an E.164 phone number to each usual contact:

```bash
visum person identity-add <person> --phone +33639980102
```

To start a new 1-on-1 message, target the Google Messages account explicitly with `--account`:

```bash
visum preflight open --action message --recipient <person> --account gm-perso --topic general --commitment no
visum propose --person <person> --account gm-perso --text "Hello" --judgment no --reason "owner check"
visum send --proposal ID --preflight PF-N
```

### First collection

The chats are read by `visum collect --teams`: the option keeps its historical name and covers every chat connector. `visum collect` alone reads mail and calendars, which this connector does not have, and says that nothing was read. Agree with the owner how far back to look in the history, then run:

```bash
visum collect --teams --account gm-perso
```

The scheduled chat pass of the [install guide](INSTALL.md) runs the same command every minute.

### 6. Optional bounded historical backfill

To import older SMS, MMS, and RCS history into Visum as closed historical messages (read-only, resumable, bounded, zero wake-ups):

```bash
visum collection history --connector gmessages --days 30 --dry-run
visum collection history --connector gmessages --days 30
visum collection history --connector gmessages --days 90 --resume
```

Messages newer than or equal to the live collection cursor are left to regular collection so they can still wake the agent.

## How collection, read state, and sending behave

- **Collection** lists inbox conversations (`GET /chats?folder=inbox`, cursor-paginated and bounded) and stops at the first page that ends on a conversation that did not change, unless a conversation due for a new read, or a change the bridge reports, lies lower; the first pass, then one pass an hour, lists everything, and so does every pass while the messages of a conversation fail to read. It then fetches messages (`GET /chats/{conversation_id}/messages`, cursor-paginated with `since`) for new or changed conversations. The first pass is closed bootstrap (`sections_initiales = ["chats"]`), never waking anyone for old messages. Deleted, spam, blocked, and trash conversations, as well as tombstones and deleted messages, are skipped. One failing conversation warns and freezes only its own cursor; all others continue.
- **Read/unread state (`source_read` / `source_unread`)** is collected without ever marking conversations read on the phone (no `GET` route calls `POST /chats/{id}/read`). When the owner reads a conversation on the phone or marks it unread, Visum records the updated state (visible in `visum to-handle`, `visum wakeup show N`, `visum context message ID`, and `visum message show ID --json`) without closing the message automatically: reading a text is a fact, not a reply.
- **Messages sent from the phone** (`is_from_me`) are collected as the owner's (`de_titulaire = 1`, `emetteur = "titulaire"`), closed as owner messages without waking the agent, and recognized as owner replies covering preceding incoming messages.
- **Sender attribution and contact names** match on the identifier, never on display names: an E.164 phone number when the sender has one (`internal/core/memory_phone.go`), else the cleaned identifier itself as a messaging id (`gm:<id>`). No sender is sorted by its shape ([#355](https://github.com/human-in-command/visum/issues/355)): a short code, an alphanumeric sender or a toll-free number gets a contact record created `human` like any other; the agent proposes which records look like services and you decide (see below). When a contact display name is known by the phone (`participants[].name` / `first_name`, or `chat.name` on a 1-on-1 conversation when not a raw phone number), it is used to name the record while identity matching stays strictly on the identifier.
- **Attachments** (MMS/RCS photos, audio, documents) are collected as pieces and downloaded on demand (`GET /chats/{conversation_id}/messages/{message_id}/attachments/{part_id}`), decrypted by the bridge, capped at 25 MiB, and written via `rest.ecrire_piece` (`0600` files in `0700` directories, no overwrites, forbidden extensions refused).
- **Sending** executes a single `POST /send` per message (`conversation_id` for existing 1-on-1 or group chats, `phone` for new 1-on-1 chats) with an `Idempotency-Key` derived from the confirmed pre-flight, and never replays blindly. Sending is refused with zero HTTP calls until `ENVOI=direct` is set in the vault.
  - `200 OK` with a final `message_id` succeeds.
  - `202 Accepted` (`pending: true`, `message_id: null`), `5xx`, timeouts, or network cuts raise `ErreurEnvoiIncertain` (`write_uncertain`, exit `4`), locking the send reservation so Visum never double-sends; check on the phone and settle with `visum delivery uncertain` / `visum delivery resolve`.
  - `4xx` responses are certain failures (`401` -> exit `7`, `429` -> exit `8`).
- **Not supported**, refused in a classed way: mail operations, reactions, inline images, and creating new group conversations. Existing MMS/RCS groups are collected and can be replied to like any other chat.

## Phone battery: what wakes the phone

Every request the bridge sends to the phone wakes it. Bridge `0.2.0` or later keeps the inbox list in memory, follows it with the live events of the paired session, and answers `GET /chats` from that memory. It reads the list from the phone again at start, when events may have been missed (connection lost or recovered, phone silent or back, browser presence taken by another session, end of a phone database sync), and at least once an hour. It never serves the older list when that read fails: the request fails, and the next tries are spaced 1, 2, 4, 8 then 15 minutes until the phone or the connection shows a sign of life. The liveness ping of the protocol goes from one a minute to one every 15 minutes.

**Rebuild and reinstall the bridge to get this**: it is built and installed separately from Visum, so updating Visum does not update it.

```bash
cd bridges/gmessages
CGO_ENABLED=0 go build -o visum-gmessages-bridge ./cmd/visum-gmessages-bridge
```

Replace the installed binary, restart `visum-gmessages-bridge serve` (no new pairing), and check that `bridge_version` in `visum --json connection --state --account <slug>` is `0.2.0` or later; bridge `0.1.0` reports none.

The two halves can be updated in either order. A current Visum with bridge `0.1.0` already asks the phone for one page a minute instead of five. An older Visum with a current bridge is answered from memory.

## Phone identities & routing

Multi-account routing reuses the shared phone rules (`internal/core/memory_phone.go`): `gmessages` advertises `PREFIXE = "gm"`, `ENVOI_PAR_CANAL = True`, `TEXTE_BRUT = True`, and `TEXTE_MAX = 4096`. Existing 1-on-1 and group chats route by their stored `gm:<conversation_id>` channel; starting a brand-new 1-on-1 conversation requires a unique E.164 phone number on the person record (ambiguity or missing phone is refused, never guessed).

## Correcting already-created records

If an earlier collection (or a service sending from an ordinary 10-digit writable number) already created records that need cleanup, use the existing `person` commands — never edit SQLite by hand:

1. **List unverified human records to review:**

```bash
visum person inventory --status to_qualify --limit 0
visum person show <ref>
```

2. **Reclassify an automated sender (short code, service, or bot) created as `human`:**

```bash
visum person nature <ref> --nature machine
```

This stops wake-ups for that sender, classifies its messages as `informational` in `visum to-handle`, and removes it from `visum person inventory`.

3. **Replace a raw phone number name with the real contact name** (preserving all messages, channel memberships, and phone identities):
   - If the contact already has a named record in Visum, preview and merge the phone-named record into it:

```bash
visum person merge <kept> <absorbed> --dry-run
visum person merge <kept> <absorbed>
```

   - If no named record exists yet, create it and merge the raw-number record into it (or add a searchable alias without changing the record ID via `visum person alias <ref> "Full Name"`):

```bash
visum person add "Full Name"
visum person merge <new-slug> <raw-number-ref> --dry-run
visum person merge <new-slug> <raw-number-ref>
```

## Known limits

- **Read state seen late:** the protocol library drops the conversation events replayed when its listening stream reopens. A conversation read or marked unread on the phone in that short moment shows at the next list read, within an hour. With bridge `0.1.0`, or beyond the 200 most recent conversations, the same delay applies to a read state changed on an old conversation.
- **Phone switched off:** with the 15-minute ping, the bridge can take about 23 minutes to report a phone that stopped answering (about 8 before). Until then it answers with the list it had.
- **Late messages:** each read of a conversation starts 72 hours before its cursor, for a message delivered late; what is already stored is not added twice. A conversation the list calls unchanged is still read: once an hour while its last message is under 24 hours old, so its late message arrives within about an hour; once a day while it is under 72 hours old; an older conversation gets it with its next message. **Lost for good:** a message more than 72 hours late, and one stamped before the first pass or before the update that added this margin.
