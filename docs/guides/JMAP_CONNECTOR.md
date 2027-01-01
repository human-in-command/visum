> 🇫🇷 [Version française](../fr/CONNECTEUR_JMAP.md)

# JMAP (Fastmail) Connector: Activation Guide

> **Verified offline on synthetic test suites and the contract suite, not tested on a real account yet.** Session discovery, incremental sync (`Email/changes` and fallback), thread reading, search, attachments, `$flagged` marks, drafts, and submission have only been exercised against synthetic fixtures and recorded HTTP exchanges. Live behavior on Fastmail, Stalwart, or Cyrus has not been verified yet; feedback from tests against a real JMAP server is welcome. Start in draft mode and check the result in your mail client.

Accesses any RFC 8620 / RFC 8621 **JMAP** mailbox (Fastmail, Stalwart, Cyrus, or any compliant JMAP server) using only the Go standard library.

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates and writing styles.
No email is sent unattended, and **by default nothing is sent at all**: Visum only creates drafts (`Email/set` with `$draft`) without calling `EmailSubmission/set`.

## 1. Prerequisites

1. **Create a personal API token**:
   - **Fastmail**: open `Settings -> Privacy & Security -> Integrations -> API tokens`, create a token with **Mail** access, and copy it.
   - **Stalwart / Cyrus / other JMAP server**: generate a Bearer token with JMAP Core, Mail, and Submission capabilities.
2. **Note the session URL** if you do not use Fastmail: by default Visum uses `https://api.fastmail.com/jmap/session`. Any `https://` URL (or local loopback `http://`) is accepted via `JMAP_SESSION_URL`.

## 2. Unified Multi-Space / Multi-Account Configuration

Visum manages **all your spaces, accounts, and connectors in a single SQLite database (`assistant.db`) and a single `assistant.ini`**, with strict space-level Pre-Flight isolation.

`~/.config/assistant/assistant.ini` (Windows: `%APPDATA%\assistant\assistant.ini`):

```ini
[space.perso]
name = Personal
category = personal
active = 1

[account.fastmail]
space = perso
provider = jmap
identifier = you@example.com
send_mode = draft

[notification]
; without a Microsoft 365 account there is no Teams notes chat: use none, or command with wakeup_command
mode = none
```

Target this account from the CLI:

```bash
visum connection --account fastmail
visum collect --account fastmail
visum collect                      # collects all active accounts with per-account error isolation
```

*(Existing objects such as `mail thread --message ID`, `mail reply`, and `attachment read` automatically route to the right account and connector without needing `--account`.)*

## 3. Credentials in the Database

Run `visum connection --settings --connector jmap`, type each line (input is hidden), then an empty line. The credentials are stored in the `secret` table of `assistant.db` (mode `0600`), never in a file:

```ini
JMAP_TOKEN=your-personal-api-token
```

Optional keys (one `KEY=VALUE` per line, no comment on the line: everything after `=` is the value):

| Key | Default | Meaning |
|---|---|---|
| `JMAP_SESSION_URL` | `https://api.fastmail.com/jmap/session` | JMAP session discovery URL (`https://` or local loopback `http://`) |
| `FROM_EMAIL` | session identity | sender address when multiple identities exist in the JMAP session |
| `SEND_MODE` | `draft` | `draft` (safe default) or `direct` (only on explicit owner instruction) |

Running `--settings` again changes only the keys you type; an empty value (`SEND_MODE=`) removes a key. Unknown keys are refused.

> **Security**: `JMAP_TOKEN` is never returned by `visum connection --state` (which lists only the names of the stored keys), never logged, and never included in error messages; `visum backup` copies it with the rest of the database. Prefer a dedicated **API token** scoped to Mail rather than a broad account credential.

## 4. Verification & First Pass

```bash
visum connection --state --connector jmap     # offline config check (scopes & send mode, no network)
visum connection --state --account fastmail     # same check for a named account
visum collect --account fastmail                # initial mail collection (read-only)
visum state                                     # verify account health and cursor state
```

## 5. Send Safety & Pre-Flight

- **Draft mode by default**: when `SEND_MODE` is absent or set to `draft`, `visum send` (and direct reply/forward/new mail writes) creates a JMAP draft (`Email/set` with `$draft` in the Drafts mailbox) and never submits it.
- **Direct sending**: only the owner may enable direct sending by setting `SEND_MODE=direct` via `visum connection --settings --connector jmap` (and matching `send_mode = direct` in `assistant.ini` if configured).
- **SHA-256 Pre-Flight & draft read-back**: every outbound mail still requires `visum preflight open` -> `visum preflight confirm` -> `--preflight PF-N`. Before calling `EmailSubmission/set`, the connector creates the draft, reads it back via `Email/get`, and verifies that recipients (`To`, `Cc`, `Bcc`), subject, and attachments match the declared pre-flight. If anything differs, submission is aborted.

## 6. Capabilities and Limits

- **Reading & incremental sync**: `Mailbox/get`, `Email/query`, `Email/get`, and `Email/changes` for incremental sync, with automatic fallback to `Email/query` if the server returns `cannotCalculateChanges` (expired sync state).
- **Threads & search**: full thread reading (`ReadConversation`), server-side mail search (`SearchMail`, `FindMail`).
- **Attachments**: download and send attachments up to 25 MiB (`uploadUrl` / `downloadUrl` templates).
- **Marks**: flags messages with `$flagged` (`MarkFlag`).
- **Drafts & sending**: supports `To`, `Cc`, and `Bcc` on drafts and submissions.
- **Current limits**:
  - **No chats**: mail-only connector (`visum collect --teams` skips it).
  - **No calendar**: JMAP Calendars are not implemented (see CalDAV support if needed).
  - **No inline images**: inline image attachments in outbound mail are refused.
  - **Windowed history backfill**: recorded mail gaps can be filled with `visum collection fill-gaps`. `ReadBack` is enabled for windowed history.
  - **Not tested on a real account yet**: verified offline against synthetic fixtures and the contract suite only.
