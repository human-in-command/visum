> 🇫🇷 [Version française](../fr/CONNECTEUR_IMAP.md)

# IMAP / SMTP Connector: Activation Guide

> **Tried on a local Dovecot + Postfix server, not on a hosted mailbox yet.** Connection (IMAPS/SMTPS and STARTTLS), DMARC via `IMAP_AUTHSERV_ID`, read-only collection, reading, search, attachments, drafts, direct send, and non-Latin messages were tried end-to-end against local Dovecot + Postfix; hosted providers (Fastmail, Proton Mail Bridge, iCloud, Infomaniak, OVH) have not been tried yet. Start with draft mode and check the result in your mail client.

Accesses any standard mailbox over **IMAP** and **SMTP** using only the Go standard library — designed for Fastmail, Proton Mail Bridge, iCloud Mail, Infomaniak, OVH, Postfix/Dovecot, and any RFC-5322 compliant mail provider.

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates and writing styles.
No email is sent unattended, and **by default nothing is sent at all**: Visum only appends drafts to your IMAP Drafts folder (`APPEND \Draft`).

## 1. Unified Multi-Space / Multi-Account Configuration

Visum manages **all your spaces, accounts, and connectors in a single SQLite database (`assistant.db`) and a single `assistant.ini`**, with strict space-level Pre-Flight isolation.

`~/.config/assistant/assistant.ini` (Windows: `%APPDATA%\assistant\assistant.ini`):

```ini
[espace.perso]
nom = Personal
categorie = perso
actif = 1

[compte.mail-perso]
espace = perso
provider = imap
identifiant = you@example.org
envoi_mode = brouillon

[notification]
; without a Microsoft 365 account there is no Teams notes chat: use none, or command with commande_reveil
mode = none
```

> **Backward compatibility**: single-connector configs (`[connecteur] module = imap`) and simple multi-provider configs (`[connecteurs] actifs = m365, gmail, imap`) are fully supported. Set `actif = 0` under `[espace.<slug>]` to pause an entire space.

Target this account from the CLI:

```bash
visum connection --account mail-perso
visum collect --account mail-perso
visum collect                      # collects all active accounts with per-account error isolation
```

*(Existing objects such as `mail thread --message ID`, `mail reply`, and `attachment read` automatically route to the right account/connector without needing `--account`.)*

## 2. Credentials in the Database

Run `visum connection --settings --connector imap`, type each line (input is hidden), then an empty line. The credentials are stored in the `secret` table of `assistant.db` (mode `0600`), never in a file:

```ini
IMAP_HOST=imap.example.org
IMAP_USER=you@example.org
IMAP_PASSWORD=your-app-specific-password
```

Optional keys (one `KEY=VALUE` per line, no comment on the line: everything after `=` is the value):

| Key | Default | Meaning |
|---|---|---|
| `IMAP_SSL` | `1` | `1` = IMAPS (993), `starttls` = STARTTLS (143), `0` = plaintext (not recommended) |
| `IMAP_PORT` | `993` | |
| `IMAP_FOLDER` | `INBOX` | |
| `IMAP_DRAFTS_FOLDER` | `Drafts` | |
| `IMAP_SENT_FOLDER` | empty | e.g. `Sent`: if set, also collected and receives copies of sent mail |
| `SMTP_HOST` | `IMAP_HOST` | |
| `SMTP_USER` | `IMAP_USER` | |
| `SMTP_PASSWORD` | `IMAP_PASSWORD` | |
| `SMTP_SSL` | `1` | `1` = SMTPS (465), `starttls` = STARTTLS (587), `0` = plaintext (not recommended) |
| `SMTP_PORT` | `465` | |
| `FROM_EMAIL` | `IMAP_USER` | |
| `IMAP_AUTHSERV_ID` | empty | the server that stamps your provider's mail; without it DMARC reads `absent`: see [Naming the server that checks DMARC](#naming-the-server-that-checks-dmarc) |
| `IMAP_CA_CERT` | empty | path to a PEM file holding a trusted CA certificate for IMAP TLS (and SMTP when `SMTP_CA_CERT` is empty) |
| `SMTP_CA_CERT` | empty | path to a PEM file holding a trusted CA certificate for SMTP TLS; falls back to `IMAP_CA_CERT` |
| `ENVOI` | `brouillon` | `brouillon` (safe default) or `direct` (only on explicit owner instruction) |

Running `--settings` again changes only the keys you type; an empty value (`ENVOI=`) removes a key. Unknown keys are refused.

> **Security**: `IMAP_PASSWORD` and `SMTP_PASSWORD` are never returned by `visum connection --state` (which lists only the names of the stored keys), never logged, and never included in error messages; `visum backup` copies them with the rest of the database. Always prefer an **app-specific password** over your main account password.
>
> **Upgrading from an older version**: the first command moves `~/.config/imap/app.env` (or the file named by `VISUM_IMAP_ENV` / `IMAP_ENV`) into the database and renames it `app.env.migre`; delete that copy once everything works.

### Common Provider Presets

| Provider | `IMAP_HOST` / `IMAP_SSL` / `IMAP_PORT` | `SMTP_HOST` / `SMTP_SSL` / `SMTP_PORT` | Notes |
|---|---|---|---|
| **Fastmail** | `imap.fastmail.com` / `1` / `993` | `smtp.fastmail.com` / `1` / `465` | Use an App Password (`Settings → Privacy & Security`) |
| **iCloud Mail** | `imap.mail.me.com` / `1` / `993` | `smtp.mail.me.com` / `starttls` / `587` | App-specific password required; `IMAP_SENT_FOLDER=Sent Messages` |
| **Infomaniak** | `mail.infomaniak.com` / `1` / `993` | `mail.infomaniak.com` / `1` / `465` | `IMAP_SENT_FOLDER=Sent` |
| **Proton Mail Bridge** | `127.0.0.1` / `starttls` / `1143` | `127.0.0.1` / `starttls` / `1025` | Local bridge password & port from Proton Bridge; a paid Proton subscription is required |
| **Self-hosted (Dovecot/Postfix)** | `mail.yourdomain.org` / `1` / `993` | `mail.yourdomain.org` / `starttls` / `587` | Standard TLS certificate validation |

### Custom TLS CA certificate (Proton Mail Bridge and private CAs)

Proton Mail Bridge serves its own TLS certificate, signed by a CA that is not in the system trust store. To connect, export the Bridge certificate ("Export TLS certificates" in Bridge's advanced settings) and store its path:

```ini
IMAP_CA_CERT=/path/to/proton-bridge-ca.pem
```

`SMTP_CA_CERT` is optional: when empty, `IMAP_CA_CERT` is reused for SMTP too. Set it only when IMAP and SMTP use different certificates. A paid Proton subscription is required to use Bridge. Proton Mail Bridge has not been verified against a live Bridge instance yet.

### Naming the server that checks DMARC

Visum reads the DMARC verdict of a received mail only in an `Authentication-Results` header written by the server of your provider, the one named by `IMAP_AUTHSERV_ID`. Without that setting, `dmarc` reads `absent` and the follow rules ignore what the sender sets (list identifier, automatic sending, importance…). To find the name:

1. Have a mail sent to the account from another address, or open one received from outside your organization.
2. Show its full headers and take the topmost `Authentication-Results:` line. The name after the colon, before the first `;`, is the server, for example `mx.example.org`. A version number after it (`mx.example.org 1`) is not part of the name.
3. Run `visum connection --settings --connector imap` again and add `IMAP_AUTHSERV_ID=mx.example.org`.

Only a header carrying exactly that name is read: one written under another name is ignored, and a wrong name reads `absent`, as no setting does. `visum health` shows `authserv_id_set` for each IMAP account: `true` once the setting is present.

The setting applies to the mail collected after it is set. A mail already stored keeps the verdict it was read with: `message refetch-mail-fields` rereads only the mails stored without their typed fields or with fields from an older parser version.

**Trust limit**: a sender can write an `Authentication-Results` header under your provider's name. Visum reads the topmost one under that name, so the setting is safe only if your provider stamps that header on every mail it receives.

## 3. Connection & First Pass

```bash
visum connection --state --account mail-perso   # offline config check (scopes & send mode, no network)
visum connection --account mail-perso          # tests IMAP login & folder access (read-only)
visum collection seed --account mail-perso   # marks existing messages as "closed", no wake-ups
visum collect --account mail-perso          # collects new UIDs without ever marking messages read
```

Collection opens IMAP folders with `SELECT ... (READ-ONLY)` so unread flags on your mailbox are never altered.

The network delay (30 s) runs while nothing arrives, not over a whole mail.

**One mail never stops an account.** The size of a mail is asked before its content. Over 25 MiB, it is collected cut: its headers and the first 1 MiB of it (its headers alone if the server has no partial fetch). Its body ends with a line saying so, and its attachments cannot be downloaded or forwarded. A mail that the server refuses to give, or that is empty or cannot be read, is set aside: the pass goes on, warns naming it, and records an `unreadable_message` gap. A lost connection still stops the pass, which reads the same mails again.

A pass whose `IMAP_FOLDER` the server refuses to open fails: its mark does not move and `health` counts it. A refused `IMAP_SENT_FOLDER` is a warning. A folder never read makes its first pass the first time it opens.

## 4. Reading, Searching & Writing

```bash
visum mail search "invoice" --account mail-perso            # live IMAP SEARCH TEXT query
visum mail thread --message ID                                  # full thread (References / In-Reply-To)
visum preflight open --action mail --mail-operation reply --message ID --topic "…" --commitment no
visum preflight confirm PF-N --text "…"
visum mail reply --message ID --text "…" --preflight PF-N --approval "notes <id>" --draft
```

Every write builds the RFC-5322 / MIME payload, **parses it back in memory**, and strictly verifies recipients (including blacklist checks), attachments, and subject **before** any IMAP `APPEND` or SMTP `sendmail` call. A blind copy (`--bcc`) is kept in the draft and in the `IMAP_SENT_FOLDER` copy, sent through the SMTP envelope only, and stripped from the delivered message (checked again before `sendmail`): other recipients never see it.

| Action | Requires | Effect |
|---|---|---|
| `… --dry-run` | nothing | evaluates guardrails and shows planned calls, writes nothing |
| `… --draft` | confirmed pre-flight **and** validated proposal or consent (`--approval`) | MIME verified, appended to `IMAP_DRAFTS_FOLDER` (`\Draft`) — **not sent**; single-use per pre-flight |
| without `--draft`, `ENVOI=brouillon` | — | refused with `mode_brouillon` |
| without `--draft`, `ENVOI=direct` | confirmed pre-flight **and** validated proposal or consent (`--approval`) | MIME verified, sent via SMTP (and appended to `IMAP_SENT_FOLDER` if configured); never replayed on uncertain error. If the server refuses some of the recipients, the send is recorded as sent, `refused_recipients` lists them and the original message goes back to `to_reply` |

`ENVOI=direct` should only be enabled on explicit instruction from the account owner.

**Inbox marking** (off by default, `setting set marking 1`, or `message mark`): sets `\Flagged`. The flag is read under `EXAMINE`; only when it differs is the folder opened with `SELECT`, for that one `UID STORE`.

## 5. Limitations

- **Email only**: no chat, no message reactions, no calendar (standard IMAP/SMTP only).
- **No historical backfill** (`collection history`). The first pass reads the latest mails of each folder; after that, only mails that arrive later are collected, never the older ones. A folder added later (`IMAP_SENT_FOLDER`) starts with its latest mails too.
- **A mail moved into the inbox** counts as new, unless Visum already has it.
- **A folder renumbered by its server** (`UIDVALIDITY`) starts again from that moment, with a warning and a `uidvalidity_reset` gap. The same `collect` reads the folder back over that window, one hour wider at each end; a mail dated further off than that by the server can still be missing. A gap closed without a mail read says so (`nothing_read`), and `health` lists the gaps not filled.
- **Public mail domains** (`gmail.com`, `fastmail.com`, `icloud.com`, `proton.me`, `outlook.com`, etc.) have no "internal" domain: every recipient is flagged as external. Custom company/personal domains are automatically recognized as internal.
- **Maximum MIME payload**: 20 MB including attachments.
- **Single primary address** (`FROM_EMAIL`, defaulting to `IMAP_USER`): emails addressed only to unconfigured aliases do not trigger direct-recipient wakes.
- **Forwarding** quotes the original message in plain text and carries over file attachments (not inline HTML-embedded images).
- **Replies** set `In-Reply-To` and `References` headers for proper threading without quoting the original body.
