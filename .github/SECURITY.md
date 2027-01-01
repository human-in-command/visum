# Security Policy — Visum

> **A guardrail, not a vault.**
>
> - **Protects against**: everyday mistakes (wrong recipient, unintended commitment, a thread that moved) and ordinary prompt injections, while the agent stays cooperative and calls Visum.
> - **Does not protect against**: a fully hostile agent running with full access to your OS user account. It can bypass the CLI, read `assistant.db` and its tokens, or spoof what it shows you, since it is your interface.
> - **Practical local hardening**: run the agent without root privileges, or inside a sandbox. Visum can also run under a separate system account, still 100% local (see "Separate-user isolation" below).
>
> What else is not done yet: [docs/reference/LIMITATIONS.md](../docs/reference/LIMITATIONS.md).

## Supported Versions

Security fixes for **Visum** ([github.com/human-in-command/visum](https://github.com/human-in-command/visum)) are applied to the `main` branch and shipped in the next release.

| Version | Supported |
|---|---|
| Latest release and `main` | Yes |
| Older releases | No: upgrade to the latest release |

## Reporting a Vulnerability

**Please do not report security vulnerabilities through public issues or pull requests.**

Instead, report them privately using GitHub's **Private Vulnerability Reporting** ([Security Advisories](https://github.com/human-in-command/visum/security/advisories)).

When reporting an issue, please include:

- A clear description of the vulnerability and its potential impact (e.g., guardrail bypass, token exposure, unauthorized outbound action, path traversal, or data leak).
- Minimal steps to reproduce (using synthetic/fictitious data only).
- Any suggested fix or mitigation, if you have one.

Maintainers aim to acknowledge receipt within **72 hours** and will coordinate remediation and disclosure with the reporter.

## Security Model & Guardrails

This application is designed to let an AI coding agent interact with a user's personal messaging, email, and calendar accounts **without trusting the agent with unrestricted write access**. All enforcement lives in the Go code of the `visum` binary and the local SQLite database — not in prompts.

### 1. Local-First, Zero-Port, Zero-LLM Architecture

- **No network listener**: the application exposes no HTTP server, no open port, and no web UI.
- **No built-in LLM**: at run time, outbound connections go only to the connector you configured (Microsoft Graph, Gmail API, your own IMAP/SMTP server, or a bridge you host yourself for SMS, WhatsApp or Google Messages). Two optional, explicit exceptions: `visum search install` downloads ONNX Runtime and a small embedding model once, each checked against a pinned SHA-256; a `bridge` or notification command you configure yourself is run as a local process.
- **Small dependency surface**: a Go binary (built with `CGO_ENABLED=0`) with two direct dependencies, `modernc.org/sqlite` (pure-Go SQLite) and `github.com/ebitengine/purego` (loads ONNX Runtime for optional search), minimizing supply-chain surface.

### 2. Mandatory Two-Step Pre-Flight (`preflight`)

Every outbound write (chat message, reaction, email draft/send, calendar change) must go through an explicit two-step pre-flight:

1. **`preflight open`**: declares the channel, recipients, topic, action type, and whether the action carries a commitment (`--commitment yes|no`). Returns full context (action rules, tone/style, recent exchanges, group members).
2. **`preflight confirm PF-N`**: binds the exact outbound payload (text, subject, attachments) via **SHA-256** and records a **group-membership fingerprint** for group chats.
3. **Execution (`send`, `react`, `mail …`, `agenda …`)**: requires `--preflight PF-N`. The pre-flight token is **single-use** (consumed inside the reservation transaction), valid for **20 minutes**, and refuses execution (exit code `3`; `6` for an expired pre-flight or a moved conversation, see [`docs/reference/ERRORS.md`](../docs/reference/ERRORS.md)) if:
   - the text, channel, recipients, or action differs from the confirmed hash;
   - the conversation moved since confirmation (`conversation_moved` live check);
   - group chat membership changed since confirmation (`membre_inattendu`, `preflight_membres_differents`).

### 3. Owner Approval (`--approval`) & Mandates

- **Default-safe mode**: every unconfigured channel/contact/topic defaults to `proposal` (human-in-the-loop) with the explicit `marked` signature mark (`[general] default_mark = marked|ninja`). Nothing is sent automatically unless an explicit, revocable **mandate** has been activated by the owner.
- **Owner approval (`--approval`)**: granting or modifying mandates, deciding proposals, changing operating phases, or bypassing default restrictions requires the owner's approval. By default (`[approval] verify = none`) the agent declares it: any non-empty text saying where and when the owner agreed, recorded as given in the trace (send, decision, mandate) and not verified; an empty one is refused. With `[approval] verify = notes` (or `bridge`), it must instead point to an explicit owner message (for example `--approval "notes <id>"` in the owner's self-notes chat, or a message in the owner's thread through the control bridge), which Visum verifies; a declared approval then authorizes nothing, mandates granted on one included.
- **Threat model**: with a declared approval, Visum protects against mistakes (sealed text, recipients, a thread that moved, a single send), not against a malicious agent. For that, turn on `[approval] verify`.
- **Commitment barrier**: actions declared with `--commitment yes` (staffing, budgets, costs, meetings, taking ownership of a topic) are blocked (`commitment_without_mandate`) unless an active mandate matching the context explicitly authorizes commitments, or the owner agreed to this exact text, for these recipients, once (and the winning mode rule is not `never`). With `[approval] verify = none`, that agreement is declared by the agent and not verified: use `notes` or `bridge` to have it checked.
- **Draft-first Gmail**: the Gmail connector defaults to `SEND_MODE=draft` (creates drafts only and refuses direct send unless the owner explicitly enables `SEND_MODE=direct`).
- **Kill switch**: `visum auto suspend` immediately halts all automated sends; `--key ID` halts those of one client key (#797). A key with a reach may pull it too, and never resumes.
- **`--dry-run` writes nothing, but may read**: to give a faithful answer it can still read from the connector (chat members, whether the thread moved, attachments of the original mail), and with `[approval] verify = bridge` the owner's approval through the bridge; the approval is checked but not recorded. Use the `demo` database to try commands with no account at all.

**Sealed persons** (`person seal`, owner's approval required) stops storing, showing and sending (with `--allow-writing`, only the reading is sealed: a new message or mail may still leave on the owner's approval of its text, never on a mandate, and no reply from that person is stored or shown, [#914](https://github.com/human-in-command/visum/issues/914)), and hides derived text (proposals, pre-flights, log entries, notes, styles, wake-up details, sealed-only cases) at read time ([#695](https://github.com/human-in-command/visum/issues/695)). Its `--purge --apply` option deletes the stored messages and derived-text stores from the live database, with limits (detailed in [`docs/reference/LIMITATIONS.md`](../docs/reference/LIMITATIONS.md#security)): earlier backups still hold them, including the one taken by `--apply`; the provider keeps its own copy; recorded attachment files are deleted too ([#700](https://github.com/human-in-command/visum/issues/700)), leaving only pre-migration-46 files untracked on disk; quotes in other people's messages, owner-authored rules, mandates and style notes on other people, shared cases, unsealed-group proposal statistics, and detached textless send audit rows stay; and a follow-up dry run should be re-run until zero when deleted mails were the only link naming a conversation's other participants. Overwriting of freed database space is requested, but nothing is guaranteed at the filesystem or disk level.

### 4. Secrets, File Permissions & Attachment Guards

- **Connector secrets live in the database, nowhere else**: OAuth tokens, app settings (tenant and client IDs, Google client secret) and IMAP/SMTP passwords are stored in the `secret` table of `assistant.db`, not in separate files. They are set with `visum connection` and `visum connection --settings` (standard input, hidden on a terminal), read only by the connectors, and never printed: `state`, `connection --state` and every `--json` output show at most the *names* of the stored settings.
- **Backups carry the secrets**: `visum backup` copies the whole database, tokens included, in mode `0600`. Treat every backup, and any copy of `assistant.db`, like a password file.
- **Upgrading from files**: on the default database, the first command moves the old `token.json` / `app.env` files into the database and renames them `*.migre` (kept for rollback, never overwritten). Delete those copies once everything works; to roll back, rename them back and use the previous version. Any other database (`--db`, `ASSISTANT_DB`) takes them only on `visum connection --import-files`. The trial database of `visum demo` never holds a secret.
- **Everything out of the repository**: SQLite databases (`assistant.db`), backups, write logs (`ecritures.log`), and downloaded attachments live exclusively in user profile directories (`~/.local/state/` on Linux/macOS; `%LOCALAPPDATA%` on Windows); the configuration (`assistant.ini`, no secret) in `~/.config/assistant/` (`%APPDATA%` on Windows).
- **Strict file permissions**:
  - Linux / macOS: directories `0700`, databases/tokens/attachments `0600`.
  - Windows: user-SID-only ACLs with inheritance removed (`icacls`), applied by `deploy/windows/installer.ps1`. The `.exe` does not set ACLs by itself: keep its folders under your own profile, or run the installer.
- **Attachment exfiltration guard**: `--attach` refuses to attach any file located under secret or state directories (`~/.config`, `~/.ssh`, `~/.gnupg`, `~/.local/state/assistant`, `~/.local/state/m365*`, or their Windows equivalents).
- **Read commands** do not change your messages, people, mandates or decisions; a few of them record that they were run (e.g. `wakeup show` marks the wake-up as acknowledged), as documented in `docs/reference/REFERENCE.md`.

### Separate-user isolation (optional, Linux and macOS)

Opt-in mode ([#338](https://github.com/human-in-command/visum/issues/338)): Visum runs under a dedicated `visum` OS user behind a local Unix socket (`visum serve`, no network port), and the agent user's calls are forwarded through it. It closes one specific gap: the OS user running the agent **cannot read `assistant.db` or the tokens directly** — no open on the files, no copy, no `--db` (file options are refused in a served call, exit `2`). On Linux the server logs the peer uid of every request for audit.

It does **not** protect against anything the CLI itself allows through the socket: a client in the socket's group can run every command its key's role allows (in open mode, every command but `client-key`), including `setting set` and writes under the usual pre-flight rules, and see whatever those commands return. It also does nothing against root, or an agent already running as the Visum user. Setup and verification checklist: [docs/guides/INSTALL.md](../docs/guides/INSTALL.md#separate-user-isolation-optional).

### Protected mode: per-client keys (optional, #360, #670–#673)

`setting set access_mode protected` (or `[general] access_mode` in `assistant.ini`) makes every database-backed call present a client key the owner issued with `visum client-key create`: the global `--client-key KEY` option or `VISUM_CLIENT_KEY`, verified locally against the stored SHA-256 hash (`client_key_required` / `client_key_invalid`, exit `7`; a revoked key and an unknown one are never told apart). Exempt paths: `demo`, `serve`, and `client-key` itself on the owner's terminal without a key; through the agent socket it needs an `admin` key. Writes record what authenticated them in the audit history's `historique.appelant` column (migration 47), beside `historique.par` which keeps the strict `--as` actor: the label and public prefix of the key, and the socket peer uid for served calls; the key itself and its hash never appear anywhere.

**Role of a key (#795)**: each key has a role (`reader`, `drafter`, `sender`, `owner`, `admin`) checked against the class of the command before anything is read (`role_refused`, exit `3`). An `admin` key manages the other keys, so give it only to an agent you would trust with the console: it can issue new keys, which outlive its own revocation.

**Mandates, caps and suspension of a key (#797)**: a mandate that names a key serves that key alone, and a new `reader`, `drafter` or `sender` key starts with none. A key may have its own automatic-send caps and its own suspension; the global ones stay above every key. None of this holds in open mode, where a presented key is not looked up: only the global suspension and the global caps stop an agent there.

**Reach of a key (#721)**: a key may also be limited to spaces and accounts (`client-key create --role R --space S --account A`, `client-key scope ID`). Such a key runs only the commands whose reads are cut to its reach (deny by default, `outside_reach`, exit `7`): the cut is installed on the database connection for the whole call, reads at the source go only through accounts in reach, rules and notes are cut to the reach (#910), but the rest of the owner's memory is not partitioned: a person who appears in a conversation in reach is shown with their whole card. **The text of a general rule or of a note about something in reach, and the owner's words a rule quotes, are shown as written, whatever they mention.** Of an approval, it reads only the kind (`declared`, `notes` or `bridge`). Such a key follows `[approval] verify` like any other; a verified approval it cites must be the owner's, at most 24 hours old and never used, with one refusal text. It records the owner's answer (`proposal decide`, role `sender` or above) only on a proposal it created (#909). Writes are opened one by one (#794), beside `message mark` on a mail in reach (#843): each goes only to a conversation of the reach and leaves only through an account of the reach, every guard still reads the whole database. The local writes of the owner's memory (#799: facts, trust, identities, notes, cases and register entries) go only to an object in reach, and an approval they need is checked like any other of such a key ([reference](../docs/reference/REFERENCE.md)). It classifies and confirms messages of its reach, reads past exchanges and `brief --about` from what the reach shows, reads the mode of a conversation in reach, and meets no sealed person or conversation there (#911), and names no topic the owner attached to other spaces only (`topic scope`, #929); a `reader` key closes its own wake-up, and nothing else. Every other write is refused, but for the bookkeeping of the reads it runs.

**Creating key (#796)**: a pre-flight and a proposal are used by the key that created them, by an `owner` or `admin` key, or by a call without a key (`created_by_another_key`, exit `3`); an approval that names one of them (`PF-N`, `proposal #N`), in its text or in the message it answers, is refused to any other key. **An approval that names none can be used by any key, one the owner gave to another agent included**: nothing is guessed from its wording ([reference](../docs/reference/REFERENCE.md)).

**Threat-model limits**: on a machine where the agent runs as the same OS user as Visum, protected mode is an accidental/cooperative guard. It stops a keyless script, harness, or mistaken call — it does **not** stop a hostile agent that can read `assistant.db` or `assistant.ini` directly (the hashes, the reaches and the mode setting live there), nor root; such an agent can also mint itself an unrestricted key with `client-key create`, which is free on the owner's terminal. Roles and reach become enforced limits only with separate-user isolation, where `client-key` through the socket needs an `admin` key. When filesystem isolation is needed, pair it with separate-user isolation ([above](#separate-user-isolation-optional-linux-and-macos), `visum serve`, #338): the socket transport then carries `VISUM_CLIENT_KEY` (allow-listed) so each client authenticates with its own key, and the server records the kernel-vouched peer uid.

### 5. Privacy & Release Hygiene

Before distributing a release or opening a pull request, all source files and test fixtures must remain strictly free of real personal data, email addresses, private domains, tenant/client IDs, tokens, databases, and logs.
