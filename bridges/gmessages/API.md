# Google Messages Bridge REST API Contract (`visum-gmessages-bridge`)

Loopback-only, authenticated REST contract exposed by the optional `visum-gmessages-bridge` daemon (`bridges/gmessages/`) for the Visum `gmessages` connector.

> **Credit:** protocol support is provided by [`mautrix/gmessages`](https://github.com/mautrix/gmessages) (`pkg/libgm`, AGPL-3.0-or-later). This bridge is an **unofficial client** speaking the "Google Messages for web" protocol: traffic goes through Google servers just as with the web interface, and the paired session grants access to all messages on the paired phone.

## Design Alignment

The contract is designed to match Visum's shared stdlib REST client (`assistant/connecteurs/rest.py`) and mirror the conventions used by the `whatsapp` (GOWA) connector where applicable:

- **Loopback only:** the bridge refuses to bind to any non-loopback address (`127.0.0.1`, `::1`, `localhost` only).
- **Mandatory authentication:** every endpoint (including `/health` and `/status`) requires `Authorization: Bearer <token>`. The bridge refuses to start without a token of at least 16 bytes.
- **No redirects, no proxies, no replay:** every write maps cleanly to `assistant/connecteurs/rest.py`'s certain (`4xx`) vs uncertain (`5xx`) split.
- **Read-only by default on reads:** no `GET` endpoint ever marks conversations or messages as read. Read-marking happens only via explicit `POST /chats/{conversation_id}/read`.
- **Single-attempt idempotent send:** `POST /send` requires `Idempotency-Key`, persists the send record before any upstream RPC, never retries `SendMessage`, and never replays an already-attempted key (even across a bridge restart).
- **Zero-leak logging:** the bridge never logs message text, subjects, filenames, contacts, phone numbers, conversation titles, conversation or message IDs, Google cookies, auth headers, tokens, or decryption keys.

## Transport & Authentication

- **Base URL:** `http://127.0.0.1:<port>` (default `http://127.0.0.1:8765`) or `http://[::1]:<port>`.
- **Auth header (mandatory on all routes):**
  ```http
  Authorization: Bearer <token>
  ```
  Verified in constant time. Missing or invalid credentials return `401 Unauthorized` with `WWW-Authenticate: Bearer` and `error.code = "unauthorized"`.
- **DNS-rebinding & browser guards (enforced before auth):** requests whose `Host` header is not strictly loopback (`127.0.0.0/8`, `::1`, or `localhost`) return `403 forbidden_host`; requests carrying an `Origin` header or a `Sec-Fetch-Site` header other than `none` return `403 forbidden_origin`.
- **Path safety:** decoded path segments containing `/`, `\`, `..`, `.`, or control characters are rejected with `400 invalid_request`.
- **Content type:** JSON requests and responses use `application/json; charset=utf-8` (except binary attachment downloads).
- **Response headers:** all responses include `Cache-Control: no-store` and `X-Content-Type-Options: nosniff`.
- **Path encoding:** path parameters (`{conversation_id}`, `{message_id}`, `{part_id}`) are URL path-escaped.

## Response Envelopes

### Single Object or Action (`2xx`)

```json
{
  "ok": true,
  "results": { ... }
}
```

### Paginated List (`200`)

```json
{
  "ok": true,
  "results": {
    "data": [ ... ],
    "pagination": {
      "limit": 50,
      "count": 20,
      "total": 120,
      "has_more": true,
      "next_cursor": "<opaque-base64url>"
    }
  }
}
```

- `total` is included when Google Messages reports it (`GET /chats/{conversation_id}/messages`), and omitted when unknown (`GET /chats`).
- `next_cursor` is an opaque URL-safe base64 string (no padding) encoding Google's `{id, ts}` cursor verbatim. Pass it back unchanged in `?cursor=...`. Empty string when `has_more` is `false`.

### Error Envelope (all non-`2xx` responses)

```json
{
  "ok": false,
  "error": {
    "code": "session_unpaired",
    "message": "Google Messages session is not paired.",
    "certain": true
  }
}
```

- `error.code`: stable lowercase snake_case identifier. Never includes content, contacts, tokens, or raw upstream error text.
- `error.message`: short English diagnostic string, free of secrets and PII.
- `error.certain`: `true` when no external write could have taken effect; `false` when an outbound `POST /send` may have been accepted by Google or the phone.
- `error.retry_after`: optional integer seconds on `429` (mirrors the `Retry-After` HTTP header).

## Routes

| Method | Path | Purpose | Side effect |
|---|---|---|---|
| `GET` | `/health` | Bridge process liveness (no Google RPC) | None |
| `GET` | `/status` | Pairing, connection, phone liveness, and SIM metadata (no Google RPC) | None |
| `GET` | `/chats` | List conversations (SMS, MMS, RCS) with unread state and participants | None |
| `GET` | `/chats/{conversation_id}` | Fetch one conversation and its full participant roster | None |
| `GET` | `/chats/{conversation_id}/participants` | Fetch the participant list of one conversation | None |
| `GET` | `/chats/{conversation_id}/messages` | List messages of a conversation (newest first, cursor pagination + `since` filter) | None |
| `GET` | `/chats/{conversation_id}/messages/{message_id}/attachments/{part_id}` | Download and decrypt one attachment (raw binary, max 25 MiB) | None |
| `POST` | `/send` | Send one plain-text message (`Idempotency-Key` required, never replayed) | Sends message |
| `POST` | `/chats/{conversation_id}/read` | Explicitly mark a conversation read up to `message_id` | Marks read |

---

### 1. `GET /health`

Lightweight liveness probe (no Google RPC). Still requires `Authorization: Bearer <token>`.

**Response `200 OK`:**

```json
{
  "ok": true,
  "results": {
    "service": "visum-gmessages-bridge",
    "version": "0.2.0",
    "status": "ready"
  }
}
```

`results.status`: `"ready"` (connected and responding), `"starting"`, `"disconnected"`, `"unpaired"`, or `"revoked"`.

---

### 2. `GET /status`

Read-only session and connection status for `visum connection --state` (no Google RPC). Returns `200 OK` even when unpaired or disconnected so callers can render the state cleanly without treating it as an HTTP error.

**Response `200 OK`:**

```json
{
  "ok": true,
  "results": {
    "paired": true,
    "logged_in": true,
    "connected": true,
    "phone_responding": true,
    "phone_state": "responding",
    "state": "connected",
    "is_google_account": true,
    "session_revoked": false,
    "read_only_mode": false,
    "last_error_code": "",
    "sims": [
      {
        "participant_id": "1",
        "phone_number": "+33639980102",
        "formatted_number": "+33 6 39 98 01 02",
        "rcs_enabled": true,
        "is_default": true,
        "sim_number": 1
      }
    ],
    "is_default_sms_app": true,
    "started_at": "2026-12-14T21:00:00Z",
    "last_event_at": "2026-12-14T21:25:00Z",
    "version": "0.2.0"
  }
}
```

`results.state` values:
- `"unpaired"`: no session file loaded; owner must run the bridge `pair` command.
- `"connecting"`: session loaded, establishing Google Messages long-poll connection.
- `"connected"`: logged in, long-poll active, phone responding.
- `"phone_unreachable"`: logged in, long-poll active, phone stopped responding to pings.
- `phone_responding` is `false` also while the last read timed out waiting for the phone (`504` `phone_timeout`); the next read that succeeds sets it back to the phone's own state. The state stays `"connected"` then, and reads keep being tried.
- `phone_state`: `"responding"` (connected and phone responding), `"unreachable"` (connected and phone not responding or last read timed out), or `"unknown"` (bridge not connected to Google, so phone reachability cannot be observed; `phone_responding` stays `false`).
- `"disconnected"`: transient long-poll disconnect; bridge is reconnecting.
- `"revoked"`: phone unpaired, Gaia logged out, or credentials rejected; owner must re-pair.

`is_default_sms_app` is omitted when the phone has not sent settings yet. `last_event_at` is omitted until an event is received. `version` is the bridge version (from `0.2.0`; absent before).

---

### 3. `GET /chats`

Lists conversations from Google Messages, newest activity first.

**Freshness (`inbox`).** Every request to the phone wakes it, so the inbox is answered from memory: one read of up to 200 conversations, then kept true by the live conversation events. The phone is read again at start; after anything that can mean a missed event (connection error or recovery, phone silent or back, `browser_inactive` or `browser_active`, end of a phone database sync, account change, a timed-out read); when a message is newer than its conversation; and at least once an hour. A read that fails is an error, never the older list, and the next ones are spaced 1, 2, 4, 8 then 15 minutes, answering the same error, until a sign of life. `archive`, `spam_blocked`, and pages under what the memory holds are read from the phone each time. The memory is never written to disk or logs. The bridge pings the phone every 15 minutes.

**Query parameters:**
- `folder` (optional): `inbox` (default), `archive`, or `spam_blocked`. Any other value returns `400 invalid_request`.
- `limit` (optional): integer `1..200`, default `50`.
- `cursor` (optional): opaque cursor returned by a previous page's `results.pagination.next_cursor`.

`pagination.changed_below` (from `0.2.0`, omitted when false) says a conversation below this page changed in the last 10 minutes, or may have since a gap: a caller that stops at unchanged conversations should read on.

**Response `200 OK`:**

```json
{
  "ok": true,
  "results": {
    "data": [
      {
        "id": "101",
        "name": "Nadia Essai",
        "is_group": false,
        "protocol": "rcs",
        "status": "active",
        "read_only": false,
        "unread": true,
        "pinned": false,
        "last_message_id": "5002",
        "last_message_timestamp": "2026-12-14T21:10:00Z",
        "last_message_timestamp_us": 1797282600000000,
        "marked_unread_timestamp": "",
        "default_outgoing_id": "1",
        "participants": [
          {
            "id": "1",
            "number": "+33639980102",
            "formatted_number": "+33 6 39 98 01 02",
            "identifier_type": "phone",
            "name": "",
            "first_name": "",
            "is_me": true,
            "is_visible": true,
            "contact_id": "",
            "sim_number": 1
          },
          {
            "id": "42",
            "number": "+33639980199",
            "formatted_number": "+33 6 39 98 01 99",
            "identifier_type": "phone",
            "name": "Nadia Essai",
            "first_name": "Nadia",
            "is_me": false,
            "is_visible": true,
            "contact_id": "c-42"
          }
        ]
      }
    ],
    "pagination": {
      "limit": 50,
      "count": 1,
      "has_more": false,
      "next_cursor": ""
    }
  }
}
```

**Chat field notes:**
- `id`: bare Google Messages conversation ID (the Python connector prefixes it, e.g. `gm:<id>`).
- `is_group`: `true` for group MMS/RCS (`chat_groupe`), `false` for 1-on-1 (`chat_1a1`).
- `protocol`: `"sms"`, `"rcs"`, or `"unknown"`.
- `status`: `"active"`, `"archived"`, `"keep_archived"`, `"deleted"`, `"spam"`, `"blocked"`, `"cross_country"`, `"trash"`, or `"unknown"`.
- `unread`: authoritative read/unread state reported by the phone.
- `last_message_timestamp`: UTC RFC3339 derived from `last_message_timestamp_us` (microseconds). Preview text is intentionally omitted so consumers always read messages at the source.
- `participants[].identifier_type`: lowercase enum name from Google Messages (`"phone"`, `"email"`, `"bot"`, `"alpha_short_no_country"`, `"alpha_short_with_country"`, `"phone_short_no_country"`, `"phone_short_with_country"`, `"phone_with_country"`, `"phone_with_plus"`, `"phone_national"`, `"phone_local_with_country"`, `"phone_local_no_country"`, `"phone_toll_free"`, `"unknown"`, etc.). Consumers must derive an E.164 phone identity only from phone-like numbers, never from `name`.

---

### 4. `GET /chats/{conversation_id}`

Fetches one conversation and its full participant list via `GetConversation`.

**Response `200 OK`:** `{"ok": true, "results": <Chat>}`.
Returns `404 not_found` if Google Messages returns no conversation for `{conversation_id}`.

---

### 5. `GET /chats/{conversation_id}/participants`

Convenience route returning the participant roster of `{conversation_id}`.

**Response `200 OK`:**

```json
{
  "ok": true,
  "results": {
    "conversation_id": "101",
    "data": [
      {
        "id": "42",
        "number": "+33639980199",
        "formatted_number": "+33 6 39 98 01 99",
        "identifier_type": "phone",
        "name": "Nadia Essai",
        "first_name": "Nadia",
        "is_me": false,
        "is_visible": true,
        "contact_id": "c-42"
      }
    ]
  }
}
```

---

### 6. `GET /chats/{conversation_id}/messages`

Fetches messages of one conversation, **newest first** (matching Google Messages and GOWA). Never marks messages read.

**Query parameters:**
- `limit` (optional): integer `1..200`, default `50`.
- `cursor` (optional): opaque cursor from previous `results.pagination.next_cursor` to page backwards into older history.
- `since` (optional): UTC RFC3339 timestamp (e.g. `2026-12-14T20:00:00Z`). Only messages with `timestamp >= since` are returned. When a raw page crosses below `since`, `has_more` becomes `false` and `next_cursor` becomes `""` so incremental collection stops cleanly.

**Response `200 OK`:**

```json
{
  "ok": true,
  "results": {
    "conversation_id": "101",
    "data": [
      {
        "id": "5002",
        "conversation_id": "101",
        "tmp_id": "",
        "timestamp": "2026-12-14T21:10:00Z",
        "timestamp_us": 1797282600000000,
        "protocol": "rcs",
        "direction": "incoming",
        "is_from_me": false,
        "is_tombstone": false,
        "is_deleted": false,
        "status": "INCOMING_COMPLETE",
        "sender_participant_id": "42",
        "sender_number": "+33639980199",
        "sender_formatted_number": "+33 6 39 98 01 99",
        "sender_identifier_type": "phone",
        "sender_name": "Nadia Essai",
        "subject": "",
        "text": "Hello from RCS",
        "reply_to_id": "",
        "attachments": [
          {
            "id": "part-5002-0",
            "filename": "photo.jpg",
            "mime_type": "image/jpeg",
            "size": 12480,
            "width": 1200,
            "height": 900,
            "available": true,
            "is_thumbnail_only": false,
            "download_path": "/chats/101/messages/5002/attachments/part-5002-0"
          }
        ],
        "reactions": [
          {
            "emoji": "👍",
            "participant_ids": ["1"]
          }
        ],
        "link_preview": null
      }
    ],
    "pagination": {
      "limit": 50,
      "count": 1,
      "total": 120,
      "has_more": true,
      "next_cursor": "<opaque-base64url>"
    }
  }
}
```

**Message field notes:**
- `id`: bare Google Messages message ID.
- `tmp_id`: client temporary ID when present (allows correlating messages sent via `POST /send` or from another web session).
- `protocol`: `"sms"` (type 1), `"mms"` (types 2 and 3), `"rcs"` (type 4), or `"unknown"`.
- `direction`: `"outgoing"` (status `1..99`), `"incoming"` (status `100..199`), `"system"` (tombstones `200..299`), `"deleted"` (status `300`), or `"unknown"`.
- `is_from_me`: `true` for outgoing messages (including messages typed directly on the phone) and for `STATUS_UNKNOWN` when the resolved sender participant has `is_me: true`.
- `is_tombstone`: `true` for system events (group creation, member changes, protocol switches); consumers typically skip these as non-human messages.
- `is_deleted`: `true` when `status == "MESSAGE_DELETED"`.
- `status`: exact Google Messages `MessageStatusType` name (e.g. `INCOMING_COMPLETE`, `INCOMING_DISPLAYED`, `OUTGOING_COMPLETE`, `OUTGOING_DELIVERED`, `OUTGOING_DISPLAYED`).
- `sender_*`: populated from `msg.SenderParticipant` when present, else resolved by `participant_id` against the conversation's cached participant roster (handling alternate invisible participant entries by `participant_id`). `sender_name` is a display label only, never an identity key.
- `subject`: MMS subject when present.
- `text`: plain-text parts (`MessageContent` and `LocationContent` text) joined with `\n`.
- `reply_to_id`: bare message ID being replied to (RCS replies), or `""`.
- `attachments[]`: each media part exposes its `id` (guaranteed free of `:`, `/`, `\`, spaces, and control characters so callers can safely compose composite keys with `::`), sanitized `filename`, `mime_type`, `size`, optional dimensions, `available` (`false` for undownloaded MMS), `is_thumbnail_only`, and same-bridge `download_path`. Decryption keys never leave the bridge.

---

### 7. `GET /chats/{conversation_id}/messages/{message_id}/attachments/{part_id}`

Downloads and decrypts one attachment directly from Google Messages. Capped at **25 MiB** (`26214400` bytes, matching `rest.PIECE_MAX` in `assistant/connecteurs/rest.py`).

**Response `200 OK`:**
- Raw decrypted bytes.
- Headers:
  - `Content-Type: <mime_type>`
  - `Content-Length: <bytes>`
  - `Content-Disposition: attachment; filename="<sanitized-ascii>"`
  - `X-Attachment-Filename: <sanitized-name>`
  - `X-Content-Type-Options: nosniff`
  - `Cache-Control: no-store`

**Error cases:**
- `404 not_found`: unknown conversation/message/part.
- `413 payload_too_large`: attachment exceeds 25 MiB (checked both from metadata and during streaming).
- `422 attachment_unavailable`: media has neither downloadable media ID, thumbnail ID, nor inline bytes (e.g. undownloaded MMS).

---

### 8. `POST /send`

Sends **one** plain-text message. Never retries `SendMessage` internally.

**Mandatory header:**
- `Idempotency-Key`: printable ASCII (`[A-Za-z0-9._:-]+`, length `1..255`). Derived by Visum from the confirmed pre-flight ID. Missing or malformed -> `400 idempotency_key_required`.

**Request body (max 64 KiB):**

Target an existing conversation (1-on-1 or group):
```json
{
  "conversation_id": "101",
  "text": "Hello",
  "reply_to_id": ""
}
```

Or target a new/existing 1-on-1 conversation by E.164 phone number (`+[1-9][0-9]{6,14}`):
```json
{
  "phone": "+33639980199",
  "text": "Hello"
}
```

- Exactly one of `conversation_id` or `phone` must be provided; providing both or neither returns `400 invalid_request`.
- `text` is required, must be non-blank after trimming, and at most `4096` Unicode characters.
- `reply_to_id` is optional (only applicable to RCS conversations).

**Idempotency semantics (persisted atomically in `0600` before any upstream send; already-known keys are resolved before connection checks so a momentary disconnect never masks a prior send as `412`):**
1. **New key:** persisted as `in_flight` (storing only `key`, SHA-256 of normalized request payload, `tmp_id`, status, and metadata — never message text or phone numbers) before calling `libgm.SendMessage` once.
2. **Duplicate key, different payload:** returns `409 idempotency_conflict` without calling `libgm`.
3. **Duplicate key, still `in_flight`:** returns `409 idempotency_in_flight` without calling `libgm`.
4. **Duplicate key, previous `succeeded`:** returns the cached `200` or `202` payload with `"idempotent_replay": true`, without calling `libgm` (even if the bridge is momentarily disconnected).
5. **Certain pre-send or `4xx` rejection (nothing sent):** releases the `in_flight` key so the owner can retry the same Visum pre-flight after fixing the condition.
6. **Duplicate key, previous `uncertain` (or bridge restarted while `in_flight`):** returns `502 send_uncertain` without calling `libgm` (never replays an uncertain write, even if the bridge is momentarily disconnected).

**Response `200 OK` (phone accepted and remote echo or single read-back returned the final `message_id`):**

```json
{
  "ok": true,
  "results": {
    "conversation_id": "101",
    "message_id": "5003",
    "tmp_id": "tmp-send-0001",
    "status": "sent",
    "message_status": "OUTGOING_COMPLETE",
    "timestamp": "2026-12-14T21:12:00Z",
    "pending": false,
    "idempotent_replay": false
  }
}
```

**Response `202 Accepted` (phone returned `SUCCESS`, but final `message_id` did not echo within `--echo-wait` + 1 read-back):**

```json
{
  "ok": true,
  "results": {
    "conversation_id": "101",
    "message_id": null,
    "tmp_id": "tmp-send-0001",
    "status": "pending",
    "message_status": "OUTGOING_SENDING",
    "timestamp": "2026-12-14T21:12:00Z",
    "pending": true,
    "idempotent_replay": false
  }
}
```

Note: Google Messages' `SendMessageResponse` only returns a status enum (no message ID); the final `message_id` arrives asynchronously as a remote echo matched by `tmp_id`. The bridge waits up to `--echo-wait` (default `5s`) for the echo and performs at most one `FetchMessages` read-back before returning `202 Accepted` with `message_id: null` and `pending: true`.

---

### 9. `POST /chats/{conversation_id}/read`

Explicitly marks `{conversation_id}` as read up to `message_id`. Never called automatically by any read route.

**Request body:**

```json
{
  "message_id": "5002"
}
```

**Response `200 OK`:**

```json
{
  "ok": true,
  "results": {
    "conversation_id": "101",
    "message_id": "5002",
    "marked_read": true
  }
}
```

Refused with `403 bridge_read_only` when the bridge runs with `--read-only`.

---

## Error Codes & HTTP Status Mapping

Aligned with `assistant/connecteurs/rest.py` (`401` -> `auth_requise` / exit `7`, `429` -> `limite_debit` / exit `8`, other `4xx` -> certain `ErreurConnecteur`, `5xx` on writes -> `ErreurEnvoiIncertain`):

| HTTP | `error.code` | `certain` | Meaning |
|---|---|---|---|
| `400` | `invalid_request` | `true` | Malformed JSON, unknown field, invalid query param/cursor/timestamp/phone, empty or overlong text, ambiguous target |
| `400` | `idempotency_key_required` | `true` | Missing or invalid `Idempotency-Key` header on `POST /send` |
| `401` | `unauthorized` | `true` | Missing or invalid `Authorization: Bearer <token>` |
| `401` | `session_unpaired` | `true` | No paired Google Messages session loaded |
| `401` | `session_revoked` | `true` | Google Messages session unpaired, logged out, or rejected by Google |
| `403` | `bridge_read_only` | `true` | Write attempted while bridge is started with `--read-only` |
| `403` | `forbidden_host` | `true` | `Host` header is not strictly loopback (DNS-rebinding guard) |
| `403` | `forbidden_origin` | `true` | Browser `Origin` or `Sec-Fetch-Site` header refused |
| `404` | `not_found` | `true` | Unknown route, conversation, message, or attachment part |
| `405` | `method_not_allowed` | `true` | HTTP method not supported on this route |
| `409` | `idempotency_conflict` | `true` | `Idempotency-Key` reused with a different payload |
| `409` | `idempotency_in_flight` | `true` | Another request with the same `Idempotency-Key` is still running |
| `412` | `bridge_not_connected` | `true` | Write refused before any upstream call because the bridge is not connected |
| `413` | `payload_too_large` | `true` | Request body > 64 KiB or attachment > 25 MiB |
| `422` | `conversation_read_only` | `true` | Target conversation is read-only |
| `422` | `not_default_sms_app` | `true` | Phone reports Google Messages is not the default SMS app (`FAILURE_4`) |
| `422` | `account_switch_required` | `true` | Phone requested a Google account switch before sending |
| `422` | `attachment_unavailable` | `true` | Attachment has no downloadable media (e.g. undownloaded MMS) |
| `422` | `upstream_rejected` | `true` | Upstream Google/phone rejected request before send (4xx or missing conversation) |
| `429` | `rate_limited` | `true` | Upstream rate limit (`Retry-After` header included when provided) |
| `500` | `internal_error` | `true` (reads) / `false` (`POST /send`) | Unexpected internal handler error (isolated without leaking details) |
| `502` | `upstream_error` | `true` (reads) | Upstream Google Messages failure on a read operation |
| `502` | `send_uncertain` | `false` | `POST /send` disconnected, got no response, upstream 5xx, or ambiguous phone failure — do not replay blindly |
| `503` | `bridge_disconnected` | `true` | Read request while bridge is disconnected from Google Messages |
| `503` | `phone_unreachable` | `true` | Read request while paired phone is not responding |
| `504` | `phone_timeout` | `true` (reads) / `false` (`POST /send`) | Timed out waiting for the phone |

## Pairing (CLI Only — No HTTP Pairing Endpoint)

Google Messages pairing requires a Google account cookie set and an interactive emoji tap on the phone (QR pairing is no longer available on Google-account-linked devices). Because cookies are highly sensitive and pairing is a one-time owner gesture, pairing is exposed **only** through the bridge CLI (`visum-gmessages-bridge pair`), never over HTTP:

- Reads Google cookies from a `0600` file (or stdin `--cookies-file -`) and optional BotGuard JSON (`--botguard-file`).
- Emits the pairing emoji for the owner to tap on the phone.
- Writes the paired session atomically with `0600` permissions inside a `0700` directory.
