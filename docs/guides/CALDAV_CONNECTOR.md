> 🇫🇷 [Version française](../fr/CONNECTEUR_CALDAV.md)

# CalDAV Connector: Activation Guide

> **Verified offline on synthetic test suites and the contract suite, not tested on a real account yet.** Principal and calendar-home discovery (`PROPFIND`), `REPORT` `calendar-query` reads (`VEVENT` and UTC `time-range`), recurring event expansion, calendar replies (`PARTSTAT`), event creation (`If-None-Match: *`), updates (`If-Match` ETag), and deletion have only been exercised against synthetic fixtures and recorded HTTP exchanges. Live behavior on Apple iCloud, Fastmail, Nextcloud, Infomaniak, Radicale, or Baikal has not been verified yet; feedback from tests against a real CalDAV server is welcome. Start with direct writing closed and check changes in your calendar client.

Accesses any RFC 4791 **CalDAV** calendar server (Apple iCloud Calendar, Fastmail, Nextcloud, Infomaniak, Radicale, Baikal, or any compliant CalDAV server) using only the Go standard library.

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates.
No event is created, modified, or deleted unattended, and **by default direct calendar writing is closed**: Visum reads calendars and blocks writes until the owner explicitly sets `SEND_MODE=direct`.

## 1. Prerequisites and Common Endpoints

Use an **app-specific password** (or dedicated CalDAV token) with your CalDAV endpoint:

| Provider / Server | CalDAV URL | Authentication |
|---|---|---|
| **Apple iCloud Calendar** | `https://caldav.icloud.com/` | Apple ID + app-specific password |
| **Fastmail** | `https://caldav.fastmail.com/` | Fastmail address + app password |
| **Nextcloud** | `https://<host>/remote.php/dav` | Nextcloud username + app password |
| **Infomaniak** | `https://sync.infomaniak.com/` | Infomaniak email + app password |
| **Radicale / Baikal** (self-hosted) | `https://<host>/...` (or local `http://` loopback/private network) | Account username + password |

Visum accepts any `https://` URL, or a local loopback / private-network `http://` URL without embedded credentials in the URL.

## 2. Unified Multi-Space / Multi-Account Configuration

Visum manages **all your spaces, accounts, and connectors in a single SQLite database (`assistant.db`) and a single `assistant.ini`**, with strict space-level Pre-Flight isolation.

`~/.config/assistant/assistant.ini` (Windows: `%APPDATA%\assistant\assistant.ini`):

```ini
[space.perso]
name = Personal
category = personal
active = 1

[account.caldav_perso]
space = perso
provider = caldav
identifier = you@example.com
calendars = Personal, Family
send_mode = draft

[notification]
; without a Microsoft 365 account there is no Teams notes chat: use none, or command with wakeup_command
mode = none
```

- `calendars`: optional comma-separated calendar names or identifiers to read (`*` reads every visible calendar; when omitted, `CALDAV_CALENDARS` or all visible calendars are read).
- Target this account from the CLI:

```bash
visum connection --account caldav_perso
visum collect --account caldav_perso
visum collect                      # collects all active accounts with per-account error isolation
```

*(Existing objects such as `agenda list`, `agenda reply`, `agenda modify`, and `agenda delete` automatically route to the right account and connector without needing `--account`.)*

## 3. Credentials in the Database

Run `visum connection --settings --connector caldav`, type each line (input is hidden), then an empty line. The credentials are stored in the `secret` table of `assistant.db` (mode `0600`), never in a file:

```ini
CALDAV_URL=https://caldav.icloud.com/
CALDAV_USER=you@example.com
CALDAV_PASSWORD=your-app-specific-password
```

Optional keys (one `KEY=VALUE` per line, no comment on the line: everything after `=` is the value):

| Key | Default | Meaning |
|---|---|---|
| `CALDAV_EMAIL` | `CALDAV_USER` (if email) | Owner email address used to match `ATTENDEE` invitations and `PARTSTAT` replies |
| `CALDAV_CALENDARS` | all visible calendars | Default comma-separated calendar filter when `calendars` is not set in `assistant.ini` |
| `SEND_MODE` | `draft` | `draft` (safe default, blocks writes) or `direct` (only on explicit owner instruction) |

Running `--settings` again changes only the keys you type; an empty value (`SEND_MODE=`) removes a key. Unknown keys are refused.

> **Security**: `CALDAV_PASSWORD` is never returned by `visum connection --state` (which lists only the names of the stored keys), never logged, and never included in error messages; `visum backup` copies it with the rest of the database. Always prefer an **app-specific password** over your main account password.

## 4. Verification & First Pass

```bash
visum connection --state --connector caldav    # offline config check (scopes & send mode, no network)
visum connection --state --account caldav_perso # same check for a named account
visum collect --account caldav_perso           # initial calendar collection (read-only)
visum state                                    # verify account health and cursor state
```

## 5. Write Guardrails & Pre-Flight

- **Writes closed by default**: when `SEND_MODE` is absent or set to `draft`, every calendar write (`agenda reply`, `agenda create`, `agenda meeting`, `agenda modify`, `agenda delete`) is refused with `msg.caldav.send_disabled`. Only the owner may enable direct writes by setting `SEND_MODE=direct` via `visum connection --settings --connector caldav`.
- **SHA-256 Pre-Flight**: every outbound calendar write requires `visum preflight open` -> `visum preflight confirm` -> `--preflight PF-N` (a commitment also needs an active commitment mandate; unless a mandate lets the write leave alone, the owner's yes is first recorded with `visum preflight approve PF-N`).
- **Optimistic concurrency (`If-None-Match` / `If-Match` ETag)**: event creation (`PUT`) sends `If-None-Match: *` to prevent overwriting an existing UID, while updates, replies, and deletions send the ETag observed at read time (`If-Match: "<etag>"`) when the server provides one. If the event changed on the CalDAV server (`412 Precondition Failed`), Visum refuses the write (`msg.caldav.etag_conflict`) so you re-read before retrying.
- **Uncertain writes**: timeouts, cut connections, and `5xx` responses after a write leaves the machine return `write_uncertain` so Visum locks the reservation instead of retrying automatically.

## 6. Capabilities and Limits

- **Reading**: WebDAV principal and `calendar-home-set` discovery (`PROPFIND`), calendar listing, RFC 4791 `REPORT` `calendar-query` filtered on `VEVENT` and a UTC `time-range` window (plus lookup by `UID` for `ReadEvent`).
- **Recurrence**: expands `RRULE` (`DAILY`, `WEEKLY`, `MONTHLY`, `YEARLY`), `EXDATE`, and `RECURRENCE-ID` overrides within bounded limits.
- **Writes**: `create`, `meeting`, `reply` (`PARTSTAT`), `modify`, and `delete`.
- **Current limits**:
  - **Calendar-only**: no email and no chats (`visum collect --teams` skips it; `mail` commands are refused).
  - **No free/busy scheduling endpoint**: availability checks rely on collected calendar events.
  - **Not tested on a real server yet**: verified offline against synthetic fixtures and the contract suite only.
