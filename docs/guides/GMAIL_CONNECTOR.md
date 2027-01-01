> 🇫🇷 [Version française](../fr/CONNECTEUR_GMAIL.md)

# Gmail & Google Calendar Connector: Activation Guide

Accesses a Google account's emails through the Gmail API **and all accessible Google Calendars** (primary + shared calendars) through the Google Calendar API v3, using only the Go standard library. Same pre-flight gate, same owner approval (`--approval`), same mandates.
No email is sent unattended, and **by default nothing is sent at all**: the application only creates drafts.

Collection runs on a live Google account. The repository's tests run against an API double: they never call Google.

## 1. Unified Multi-Space / Multi-Account Configuration

Visum runs **all your spaces, accounts, and connectors in a single SQLite database (`assistant.db`) and a single `assistant.ini`**, with strict space-level Pre-Flight isolation and cross-calendar conflict detection. You no longer need a separate `gmail.db` instance.

`~/.config/assistant/assistant.ini`:

```ini
[space.pro]
name = Company A
category = work
active = 1

[space.perso]
name = Personal
category = personal
active = 1

[account.m365-pro]
space = pro
provider = m365
identifier = you@company-a.example
send_mode = direct

[account.google-perso]
space = perso
provider = gmail
identifier = you@gmail.com
send_mode = draft
; * = all non-hidden Google calendars (primary + shared); or comma-separated names/IDs
calendars = *

[notification]
; without a Microsoft 365 account there is no Teams notes chat: use none, or command with wakeup_command
mode = none
```

> **Backward compatibility**: single-connector configs (`[connector] module = gmail`) and simple multi-provider configs (`[connectors] active = m365, gmail`) remain 100% supported. You can also pause an entire space (e.g., during holidays) by setting `active = 0` under `[space.<slug>]`.

Target or filter any space/account/tool from the CLI:

```bash
visum connection --account google-perso
visum collect --account google-perso
visum collect                                  # collects all active accounts with per-account error isolation (the scheduled pass: no timer per account)
visum agenda list --days 14                   # unified view + cross-calendar pro/personal conflicts
visum agenda list --category personal --agenda "Family"
```

*(Existing objects such as `mail thread --message ID`, `mail reply`, `attachment read`, and `agenda modify` automatically route to the right account/connector without needing `--account` or `--connector`.)*

## 2. Google OAuth client (once, by the account holder)

1. Open [Google Cloud Console](https://console.cloud.google.com/) and create a project.
2. Go to **APIs & Services** → enable **Gmail API** and **Google Calendar API**.
3. OAuth consent screen: type **External**, add your email address as a test user, scopes `gmail.readonly`, `gmail.compose`, and `https://www.googleapis.com/auth/calendar`.
4. Go to **Credentials** → **OAuth client ID** → type **Desktop app**.

These scopes are "restricted/sensitive" at Google: for personal use, clicking through the "unverified app" warning is expected. While the app stays in "Testing" status, Google expires refresh tokens after 7 days; moving it to "Production" avoids that expiration.

> **Upgrading an existing token**: if you already signed in before Google Calendar support was added, mail collection keeps working cleanly with a single warning. Run `visum connection --connector gmail` once to grant the `calendar` scope and activate multi-calendar sync.

**Inbox marking** (off by default) adds a star, which needs `gmail.modify`. That scope is requested at sign-in only once you have turned marking on (`visum setting set marking 1`): add it to the consent screen, then run `visum connection --connector gmail` again, once per account. Until then the mails wait to be marked.

## 3. Settings in the database

Run `visum connection --settings --connector gmail`, type each line (input is hidden), then an empty line:

```
CLIENT_ID=…
CLIENT_SECRET=…
SEND_MODE=draft
```

The settings and the OAuth token are stored in the `secret` table of `assistant.db` (mode `600`), never in a file; no command prints them and `visum backup` carries them. A second Gmail account (`[account.<slug>]` with its own `folder`) gets its own rows: add `--account <slug>`. An empty value removes a key (`SEND_MODE=` goes back to draft mode).

Upgrading from an older version: the first command moves `~/.config/assistant/gmail/app.env` and `token.json` (or those of an account's `folder`, or of `ASSISTANT_GMAIL_DIR`) into the database and renames them `*.migre`; delete those copies once everything works.

## 4. Sign in and first pass

```bash
visum connection          # prints a URL to open in a browser
visum connection --state   # granted scopes and send mode, offline
visum collection seed   # marks existing messages as "closed", no wakes
visum collect          # runs one pass (no --teams pass here)
```

If the browser is on a different device than the workstation: after granting consent, the `http://127.0.0.1:…` redirect page will not load; copy its full URL from the address bar and paste it into the terminal.

No systemd unit is shipped for a second instance: copy the 5-minute collection service and timer under a new name with the two environment variables above.

## 5. Reading and writing

```bash
visum mail search "from:paul@example.test newer_than:7d"   # live query
visum mail thread --message ID                                  # full thread
visum preflight open --action mail --mail-operation reply --message ID --topic "…" --commitment no
visum preflight confirm PF-N --text "…"
visum mail reply --message ID --text "…" --preflight PF-N --approval "notes <id>" --draft
```

| Action | Requires | Effect |
|---|---|---|
| `… --dry-run` | nothing | shows refusals and planned calls, writes nothing |
| `… --draft` | confirmed pre-flight **and** validated proposal or authorization | draft created, read back, and compared — **not sent**; single-use per pre-flight |
| without `--draft`, `SEND_MODE=draft` | — | refused with `draft_mode` |
| without `--draft`, `SEND_MODE=direct` | confirmed pre-flight and validated proposal or authorization | draft, read-back, send; never replayed |

`SEND_MODE=direct` is only enabled on explicit instruction from the account holder.

### Multi-calendar Google Calendar commands

```bash
visum agenda list --days 14                                   # shows calendar name for shared calendars
visum agenda list --agenda "Family"                            # filter by calendar name or ID
visum preflight open --action agenda --operation create --agenda "Family" \
  --start 2026-12-10T10:00 --end 2026-12-10T11:00 --commitment yes
visum agenda confirm PF-N --topic "Dentist" --agenda "Family" \
  --start 2026-12-10T10:00 --end 2026-12-10T11:00
# show the summary to the owner and wait for their yes
visum preflight approve PF-N --approval "notes <id>"
visum agenda create --topic "Dentist" --agenda "Family" \
  --start 2026-12-10T10:00 --end 2026-12-10T11:00 --preflight PF-N
```

All calendar writes (`create`, `meeting`, `modify`, `delete`, `reply`) enforce the exact same pre-flight SHA-256 binding, mandate/commitment rules, and owner approval (`preflight approve`) as Microsoft 365. `--agenda` defaults to `primary`.

## 6. Limitations

- Email & Google Calendar only: no Google Chat, no message reactions.
- No historical backfill (`collection history`).
- Promotions, Social, Updates, and Forums tabs: collected, without raising wakes. The tab is stored as the message's source classification (`source_class` `other`; Primary is `primary`); mails collected before it was stored can be filled with `message refetch-source-class` (read-only, `format=minimal`, dry run by default).
- A `gmail.com` mailbox has no "internal" domain: every recipient is flagged as external, with no name-based matching.
- Maximum draft size: 5 MB including attachments.
- Send-as aliases (`sendAs`) count as the owner's addresses. Collection resumes from the Gmail history position, so no new mail is skipped after a long pause; if Gmail no longer holds that history, the pass lists recent mails instead and warns, naming the account, that the oldest may be missing.
- Forwarding quotes the original **in plain text** and carries over attachments, not inline images embedded in the body.
- Replies do not quote the original message; changing the subject splits the message out of the thread.
- Some core refusal messages still refer to "Outlook" or "Microsoft 365".
