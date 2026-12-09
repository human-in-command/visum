<p align="center">
  <img src="docs/assets/visum-banner.png" alt="Visum — It writes the way you do. Nothing leaves without your visa." width="100%">
</p>

<p align="center">
  <a href="https://github.com/human-in-command/visum/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/human-in-command/visum/ci.yml?branch=main&label=CI&style=flat-square&color=8f6f33" alt="CI status"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-8f6f33?style=flat-square" alt="AGPL-3.0 License"></a>
  <img src="https://img.shields.io/badge/python-3.12%2B-141618?style=flat-square" alt="Python 3.12+">
  <img src="https://img.shields.io/badge/core%20deps-stdlib%20only-141618?style=flat-square" alt="Zero external core dependencies">
  <a href="https://human-in-command.github.io/visum/"><img src="https://img.shields.io/badge/showcase-GitHub%20Pages-8f6f33?style=flat-square" alt="Interactive Showcase"></a>
</p>

<p align="center">
  <em>Local-first relational context, continuous learning from your corrections, and a mandatory human visa before every external action.<br>
  <strong>Keep your skills focused on your business</strong> — Visum handles the human layer.</em><br>
  <a href="https://human-in-command.github.io/visum/"><strong>Showcase (EN / FR)</strong></a> ·
  <a href="docs/REFERENCE.md">Full Technical Reference</a> ·
  <a href="docs/fr/README.fr.md">Documentation (FR)</a>
</p>

<p align="center">
  <img src="docs/assets/visum-overview-diagram.png" alt="Visum 3-Column Overview — Human Channels, Visum Core (Memory and Tone, Local Search, Visa Gate), and Any AI Agent" width="100%">
</p>

---

> **Visum lets an AI agent handle your messages without handing it the keys.** It remembers, it advises, and it enforces what was decided. It never decides in your place. → [Our vision, in six principles](VISION.md)

---

## Without Visum vs. With Visum

> **Prompts forget after three context compactions. Deterministic code does not.**

Giving an AI agent raw API credentials to your messages and asking it nicely in a system prompt *"please always ask me before sending"* is not a security boundary — and generic AI replies full of exclamation marks, emojis, and repeated `"Hi!"` greetings instantly give away that it wasn't you.

<p align="center">
  <img src="docs/assets/visum-before-after.png" alt="Without Visum vs With Visum — Robotic AI mistakes versus your private digital twin" width="100%">
</p>

---

## What Makes Visum a True Digital Twin

**Visum** is a **headless, zero-port, zero-LLM CLI** written in pure Python 3.12 standard library + SQLite. It connects **any CLI-capable AI agent** to your human channels while owning your private memory, hybrid search, and outbound safety gates.

### 1. Day-1 Onboarding & Your Real Writing Tone
Visum ingests your existing message history and walks through it with you so your digital twin maps:
- **Who people are** (teammates, external stakeholders, clients, close contacts, aliases, and roles),
- **Past exchanges & commitments made in messages**,
- **Your exact writing tone per contact** — formal or casual, terse with teammates, crisp with externals, zero exclamation marks, no repeated greeting the same day, banned AI clichés — so every draft genuinely sounds like **you**.

### 2. 100% Local Hybrid Search (SQLite FTS5 + Embedded ONNX)
Find any promise, past follow-up, or buried exchange from six months ago — by exact keyword **or** by semantic meaning:
- Fuses **SQLite FTS5** lexical search with **embedded local ONNX vector embeddings**,
- Runs **100% offline** on your machine (zero external vector database, zero cloud API),
- **Automatic secret redaction** before indexing so tokens and credentials never leak into search results.

### 3. Ready-to-Use Local Relational Memory & Proactive Learning
Everything lives in a single private SQLite database (`0600` on POSIX, user-SID-only ACLs on Windows) with a structured relational store ready out of the box:

| Relational Store Table | What it stores & why it matters |
|---|---|
| **People & Aliases** | Contacts across channels, roles, relationships, and cross-channel identity resolution |
| **Verified Facts** | Explicit facts vs. unverified hypotheses flagged before entering any draft |
| **Per-Contact Writing Styles** | Validated tone rules per person so drafts never drift into generic "AI voice" |
| **Past Exchanges** | Cross-channel message history indexed with FTS5 + local ONNX vectors |
| **Commitments & Lessons Learned** | Commitments made in messages and explicit behavioral lessons injected into future sessions |
| **Active Mandates** | Scoped autonomy rules (`channel × contact × topic`) with optional commitment authority |

- **Proactive Context-Enrichment Reminders**: Visum automatically detects learning signals (a new frequent contact, a missing writing style, an unmapped relationship) and prompts you to sharpen your twin's memory.
- **Burst Debouncing & Reactive Windows**: Rapid-fire chat messages are debounced until the conversation pauses so your agent isn't spammed with partial wake-ups.

### 4. Earned Autonomy — Grow at Your Own Pace

<p align="center">
  <img src="docs/assets/visum-earned-autonomy.png" alt="Visum Earned Autonomy — Day 1 Ingest and Map, Week 1 Approve and Learn, Month 1+ Earned Autonomy" width="100%">
</p>

### 5. Harness-Agnostic & Modular Human Channels (Open Roadmap)
- **Switch AI models anytime — keep 100% of your memory & guardrails**: works seamlessly with **Claude Code**, **Cursor**, **GitHub Copilot**, **Gemini**, **Codex**, or any CLI-capable agent.
- **Any human channel**: **Microsoft 365** (Teams 1:1/group/self-notes + team channels read-only, Outlook email, Calendar, reactions, attachments), **Google / Gmail & Calendar** (threads, search, multi-calendar, **draft-first safety by default**), and **standard IMAP / SMTP** (Fastmail, Proton Bridge, iCloud, self-hosted, **draft-first safety by default**, *not tested on a real mailbox yet*) ship today in pure Python stdlib.
- **Open Connector Roadmap**: The modular connector layer makes adding new channels straightforward — **Slack**, **WhatsApp**, **Telegram**, **Discord**, and an **MCP Server Wrapper** are open for PRs. See [CONTRIBUTING.md](CONTRIBUTING.md).

---

## How the Hard-Coded Visa Gate Works

<p align="center">
  <img src="docs/assets/visum-preflight-flow.png" alt="Visum Mandatory Two-Step Pre-Flight SHA-256 Flow" width="100%">
</p>

Every outbound write — message, reaction, email, or calendar change — must pass a **three-stage cryptographic gate** enforced in pure Python:

1. **Open Pre-Flight** — Declares channel, recipients, topic, and whether the message commits the owner (`--commitment yes|no`). Visum resolves the action matrix (`never`, `propose`, or `auto`), loads active mandates, validated writing style, recent cross-channel exchanges, and snapshots the thread & group members.
2. **Confirm & Seal (SHA-256)** — Computes and locks the **SHA-256 digest** of the exact outbound text (single-use, 20-minute TTL), runs a non-blocking **draft tone check** (`tone_check`) warning if the draft's form clearly departs from your usual style in that channel type, and rejects unresolved blocking alerts or unauthorized commitments.
3. **Execute + Live Re-Check** — Before touching any external API, Visum verifies:
   - Byte-for-byte **SHA-256 match** (any silent edit after approval is refused),
   - the **owner's approval** (`--approval`): declared by the agent and recorded as given by default; checked against a real message from the owner when `[approval] verify` is on,
   - **Live thread check** (refuses if someone replied while the agent was drafting),
   - **Live group membership check** (refuses if an unexpected participant joined the chat),
   - **Emergency kill switch** (`visum auto suspend` immediately halts all automated sends).

With the default declared approval, Visum protects against mistakes (sealed text, recipients, a thread that moved, a single send), not against a malicious agent: for that, turn on `[approval] verify` (see [Owner approval](docs/REFERENCE.md#owner-approval---approval)).

<details>
<summary><strong>Technical trace: what happens when an agent tries to send without a visa? (exit 3 JSON + sequence)</strong></summary>

Real output, on the trial database created by `visum demo` (see [Try it without connecting an account](#2-try-it-without-connecting-an-account)):

```bash
$ visum --db visum-demo/demo.db send --message 42 --text "Approved — we'll ship Friday for €50k." --json
```

```json
{
 "ok": false,
 "command": "send",
 "local_time": "2026-12-06T23:02+00:00",
 "error": {
  "code": "proposal_missing",
  "exit": 3,
  "family": "guardrail",
  "message": "Proposal mode needs an approved proposal.",
  "reason": "proposal mode requires an approved proposal",
  "fix": "`visum propose`, then the owner decides: `visum proposal decide`"
 },
 "refusal": {
  "code": "proposal_missing",
  "reason": "proposal mode requires an approved proposal",
  "rule": "matrix (default)"
 },
 "refusals": [
  {
   "code": "proposal_missing",
   "reason": "proposal mode requires an approved proposal",
   "rule": "matrix (default)"
  },
  {
   "code": "preflight_missing",
   "reason": "no pre-flight: run `visum preflight open`, then `preflight confirm`, then pass `--preflight <ref>`",
   "rule": "pre-flight"
  }
 ]
}
```

**Exit code `3`.** Zero network calls made. Every violated rule is returned together in `refusals[]` so both human and agent know *exactly* why the gate stayed shut; `error` names the first one with its fix ([every error code](docs/ERRORS.md)).

```mermaid
sequenceDiagram
    autonumber
    participant Agent as AI Agent
    participant Visum as Visum CLI (Pure Guardrail Core)
    participant API as M365 / Gmail / IMAP-SMTP

    Agent->>Visum: visum preflight open --message 42 --recipient daniel-okafor --topic brightwater-dashboard --commitment no --json
    Visum-->>Agent: PF-1 (mode matrix, mandates, tone, recent exchanges, member snapshot)
    Agent->>Visum: visum preflight confirm PF-1 --text "Thanks, I will review this tomorrow morning." --json
    Visum-->>Agent: PF-1 locked (sha256:9def...d56e · TTL 20 min · single-use)
    Agent->>Visum: visum proposal decide 1 --answer validated_as_is --approval "notes 108" --json
    Agent->>Visum: visum send --proposal 1 --preflight PF-1 --json
    alt SHA-256 mismatch · thread moved · unexpected member · missing consent
        Visum-->>Agent: EXIT 3 { ok: false, refusal: {...}, refusals: [...] } (nothing sent)
    else All checks green
        Visum->>API: Dispatch message / create Gmail draft
        API-->>Visum: 200 OK (provider message id)
        Visum-->>Agent: EXIT 0 { ok: true, data: {...} } (PF-1 consumed + audited)
    end
```

</details>

---

## Local-First Architecture

<p align="center">
  <img src="docs/assets/visum-architecture.png" alt="Visum Local-First Multi-Channel Architecture" width="100%">
</p>

- **Zero-Port, Zero-LLM Core**: no open TCP port, no background web server, no model weights inside the core. Single standalone binary or pure Python 3.12+ standard library + SQLite.
- **Strict Multi-Space Isolation**: keep work and personal spaces (`work`, `personal`, `other`) strictly sealed inside one database, each with its own accounts, schedules, and pause switch (`actif = 0`).
- **Portable Daemon & Native Schedulers**: run `visum watch` anywhere with zero OS scheduler setup, or use native templates for **Linux** (`systemd --user`), **macOS** (`launchd`), and **Windows** (Task Scheduler). See [docs/PLATFORMS.md](docs/PLATFORMS.md).

---

## Quick Start

### 1. Install

#### Standalone Binary (Zero Python Required — Linux, macOS Apple Silicon, Windows)

Download the single executable for your OS from the [latest GitHub Release](https://github.com/human-in-command/visum/releases) (`visum-linux-x86_64`, `visum-macos-arm64`, or `visum-windows-x86_64.exe`), verify `SHA256SUMS.txt`, and run:

```bash
sha256sum -c SHA256SUMS.txt --ignore-missing   # macOS: shasum -a 256 -c SHA256SUMS.txt --ignore-missing
chmod +x visum-linux-x86_64
mv visum-linux-x86_64 ~/.local/bin/visum      # or anywhere on your PATH
visum --version
visum demo                                    # try it with fictional data, no account needed (step 2)
```

The binaries are not code-signed yet. On macOS, if Gatekeeper blocks the file after you checked its checksum: `xattr -d com.apple.quarantine visum-macos-arm64`. On Windows, SmartScreen may ask for confirmation ("More info" → "Run anyway"). Once a connector is configured (step 3), `visum watch --interval 300` runs the collection in the background on any OS.

Hand [skills/visum/SKILL.md](skills/visum/SKILL.md) to your AI agent (Claude Code, Cursor, Gemini, Codex, GitHub Copilot) so it immediately adopts the Pre-Flight + Visa workflow.

<details>
<summary><strong>Alternative installs: <code>uv tool</code> / <code>pipx</code> / source &amp; Docker (GHCR)</strong></summary>

#### One-shot install (`uv tool` / `pipx`)

```bash
# With uv (recommended) — from a GitHub Release wheel or directly from git
uv tool install "git+https://github.com/human-in-command/visum.git"

# Or with pipx
pipx install "git+https://github.com/human-in-command/visum.git"

# Or from a downloaded release wheel (verify with SHA256SUMS.txt first)
pipx install visum-*.whl

# Or editable install from a local clone
python3 -m pip install -e .

# Verify installation & run the offline pure test suite
visum --version
python3 -m unittest discover -s tests -q
```

#### Docker (GHCR — `linux/amd64`, `linux/arm64`)

Lightweight `python:3.12-slim` image running as non-root user `visum` (uid `1000`), with strict `0700` volumes `/config` (`XDG_CONFIG_HOME`) and `/data` (`XDG_STATE_HOME`):

```bash
# create the folders first: if Docker creates them, they belong to root and Visum cannot write
mkdir -p ~/.config/visum ~/.local/state/visum
docker run --rm \
  -v ~/.config/visum:/config \
  -v ~/.local/state/visum:/data \
  ghcr.io/human-in-command/visum:latest --help
```

*(Optional extras: `pip install -e ".[search]"` for local ONNX semantic search; `tzdata` on Windows when setting an explicit IANA timezone in `assistant.ini`. Default language is English; set `VISUM_LANG=fr` or `[general] langue = fr` for French.)*

</details>

#### Upgrading

Your database, configuration and tokens live outside the program, in your profile (`~/.local/state/assistant/`, `~/.config/assistant/`; see [INSTALL.md](INSTALL.md)), so upgrading never touches them. The database schema is migrated automatically the first time the new version opens it. Take a copy first if you like: `visum backup`.

- **Binary**: download the new file from the [latest release](https://github.com/human-in-command/visum/releases/latest), check it against `SHA256SUMS.txt`, and replace the old one.
- **uv / pipx, installed from git**: `uv tool upgrade visum` or `pipx upgrade visum`. **Installed from a wheel**: `pipx install --force visum-<new version>-py3-none-any.whl` (or `uv tool install --force …`).
- **Docker**: `docker pull ghcr.io/human-in-command/visum:latest`.

Visum never checks for updates by itself (no network call you did not ask for): watch the repository's releases on GitHub to be notified. Read the [GitHub Releases](https://github.com/human-in-command/visum/releases) notes before upgrading across a minor version (`0.x`): they list command-line and breaking changes.

### 2. Try it without connecting an account

`visum demo` creates a **trial database** in its own folder (`./visum-demo/demo.db`; `--dir` to choose another). Everything in it is fictional: an invented company, ten people, a client chat, a team chat, a few mails, a meeting, one mandate and one "do not handle" topic. A database marked as a trial always uses the `demo` connector, whatever configuration is on the machine: it calls no service and **nothing can be sent from it**. Your own database is never opened.

```bash
# Create the trial database (refuses to touch your real database)
visum demo

# What needs handling? (pure read)
visum --db visum-demo/demo.db to-handle

# Everything about message #42: a client asking for a status update before Friday
visum --db visum-demo/demo.db context message 42

# The reply the agent already proposed, waiting for the owner's decision
visum --db visum-demo/demo.db proposal show 1

# An agent trying to send without a visa: refused (exit 3), nothing sent
visum --db visum-demo/demo.db send --message 42 --text "Approved — we'll ship Friday for €50k."  # exit 3
```

```text
$ visum --db visum-demo/demo.db to-handle
4 conversation(s) to handle · 0 to confirm · 0 to read · 0 case(s) waiting for you
hidden: 3 informational, 0 already handled by a reply (`visum to-handle --all`, `visum to-handle --why ID`)
── to handle
   #2      Daniel Okafor                chat    2 h ago      1 msg(s)    to validate (#42)
── first contacts
   #5      Brightwater contract renewal mail    1 d ago      1 msg(s)    unknown sender
   #4      Q3 budget review             mail    18 h ago     1 msg(s)    unknown sender
   #6      An opportunity you might li… mail    7 h ago      1 msg(s)    unknown sender
```

One line per conversation, in sections. `to-handle --messages` lists one line per message; `to-handle --awaiting-reply` lists the conversations where you, or the assistant, had the last word.

Then walk through the visa gate below ([Dry-Run & Safe Outbound Flow](#4-dry-run--safe-outbound-flow)). `visum demo --force` recreates the trial database from scratch.

### 3. Configure a Connector

<details>
<summary><strong>Microsoft 365 (Teams, Outlook, Calendar)</strong></summary>

1. Create `~/.config/assistant/assistant.ini` (Windows: `%APPDATA%\assistant\assistant.ini`):

   ```ini
   [notification]
   mode = notes

   [collecte]
   chats_notes = 48:notes
   ```

2. Store the app settings **in the database** (no secret file on disk): run `visum connection --settings`, type each line (input is hidden), then an empty line:

   ```ini
   TENANT_ID=<your-entra-tenant-id>
   CLIENT_ID=<your-public-client-app-id>
   ```

   Tokens and settings live in the `secret` table of `assistant.db` (mode `600`); no command ever prints them, and `visum backup` carries them. Upgrading from an older version: the first command moves `~/.config/m365/app.env` and `token.json` into the database and renames them `*.migre` (delete those copies once everything works).

3. Authenticate via device code and run the initial sync (marks existing messages as seen without triggering wake-ups):

   ```bash
   visum connection
   visum connection --state
   visum collection seed
   visum collect
   visum state --json
   ```

</details>

<details>
<summary><strong>Google / Gmail &amp; Google Calendar (Unified Multi-Space, Draft-First Default)</strong></summary>

Add a `[compte.<slug>]` block with `provider = gmail` inside the same `assistant.ini` (isolated in its own `[espace.<slug>]`, e.g. `personal`), defaulting to **draft-only mode** (`envoi_mode = brouillon`) until you explicitly enable direct sending. Supports Gmail threads, attachments, and Google Calendar sync/writes through the same SHA-256 Pre-Flight gate.

Follow the full OAuth desktop setup in [docs/GMAIL_CONNECTOR.md](docs/GMAIL_CONNECTOR.md).

</details>

<details>
<summary><strong>Standard IMAP / SMTP (Fastmail, Proton Bridge, iCloud, Self-Hosted — Draft-First Default, Not Tested on a Real Mailbox Yet)</strong></summary>

> **Not tested on a real mailbox yet.** This connector passes its automated tests against simulated servers only. Start with draft mode and check the result in your mail client.

Add a `[compte.<slug>]` block with `provider = imap` inside `assistant.ini` and store the credentials in the database with `visum connection --settings --connector imap` (never in a file). Pure Python stdlib (`imaplib` + `smtplib`), read-only inbox polling, strict MIME read-back verification, and **draft-only mode** (`ENVOI=brouillon`) by default.

Follow the full setup guide in [docs/IMAP_CONNECTOR.md](docs/IMAP_CONNECTOR.md).

</details>

### 4. Dry-Run & Safe Outbound Flow

<details>
<summary><strong>Example CLI flow: open pre-flight → confirm SHA-256 → owner consent → simulate → send</strong></summary>

These commands run as-is on the trial database (`visum demo`); on your own install, drop `--db visum-demo/demo.db`.

```bash
# 1. Open a pre-flight to inspect rules, style, recent exchanges, and recipients
visum --db visum-demo/demo.db preflight open --message 42 --recipient daniel-okafor \
  --topic brightwater-dashboard --commitment no

# 2. Bind the exact outbound text with SHA-256
visum --db visum-demo/demo.db preflight confirm PF-1 --text "Thanks, I will review this tomorrow morning."

# 3. Record the owner's decision on the proposal: their consent is message #108 of their self-notes chat
visum --db visum-demo/demo.db proposal decide 1 --answer validated_as_is --approval "notes 108"

# 4. Simulate without calling any external API
visum --db visum-demo/demo.db send --proposal 1 --preflight PF-1 --dry-run

# 5. Execute for real (single-use PF-1 token is consumed transactionally).
#    On the trial database the demo connector refuses: nothing is ever sent.
visum --db visum-demo/demo.db send --proposal 1 --preflight PF-1  # exit 4
```

</details>

---

## AI Agent Contract (`visum --json`)

Structured JSON interface for AI agents (see also [skills/visum/SKILL.md](skills/visum/SKILL.md)): exit `0` success, `2` usage, **`3` guardrail refusal (nothing sent)**, `4` external error, `5` not found, `6` conflict or stale state, `7` authentication, `8` rate limit. Every `error.code` with its exit code and fix: [`docs/ERRORS.md`](docs/ERRORS.md).

<details>
<summary><strong>Technical reference: exit codes &amp; core agent commands</strong></summary>

### Exit Codes

| Code | Meaning | JSON Shape |
|---|---|---|
| `0` | Success | `{ "ok": true, "command": "...", "local_time": "...", "data": {...}, "warnings": [...] }` |
| `2` | Usage / invalid arguments or configuration | `{ "ok": false, "command": "...", "error": { "code": "usage", "exit": 2, "message", "reason", "fix" } }` |
| `3` | **Guardrail refusal** | `{ "ok": false, "command": "...", "error": {...}, "refusal": { "code", "reason", "rule" }, "refusals": [...] }` |
| `4` | External API error (Graph / Gmail / IMAP-SMTP, bridge) | `"error": { "code": "external" \| "write_uncertain" \| "bridge_failed", ... }` |
| `5` | Not found (message, person, pre-flight…) | `"error": { "code": "message_not_found", ... }` |
| `6` | Conflict or stale state (pre-flight expired, conversation moved) | `"error": { "code": "preflight_expired", ... }` |
| `7` | Authentication (token absent or expired: reconnect) | `"error": { "code": "auth_required", ... }` |
| `8` | Rate limit | `"error": { "code": "rate_limited", "retry_after": 30, ... }` |

Every code, its family, exit code and fix: [`docs/ERRORS.md`](docs/ERRORS.md) (generated from the code).

### Core Agent Commands

| Phase | Command | Guarantee |
|---|---|---|
| **Session bootstrap** | `visum welcome --json` | Loads role state, active mandates, pending wake-ups, decisions, lessons, open pre-flights, and `new_since` after an upgrade (records the last welcomed version once; `--short` is pure read). |
| **Inspect inbox** | `visum to-handle --json` · `visum exchanges --person <person> --json` | Pure read — never mutates database state or marks messages read remotely. |
| **Hybrid search** | `visum search "<query>" --json` | Pure read — fuses SQLite FTS5 + local ONNX vectors across memory and exchanges. |
| **Propose to owner** | `visum propose <message-id> --text "..." --json` | Freezes mode, transitions message to `propose`, awaits the owner's approval. |
| **Pre-flight & send** | `visum preflight open` → `preflight confirm PF-N` → `send --preflight PF-N [--approval "..."]` | Mandatory SHA-256 binding (text, attachments, calendar), 20-min single-use TTL, live thread & member re-checks. |
| **Dry-run any write** | Add `--dry-run` to `send`, `react`, or calendar writes | Evaluates every guardrail and returns planned actions with zero external side effects. |
| **Portable daemon** | `visum watch --interval 300` | OS-independent polling loop respecting per-space schedules (no `systemd`/`cron` needed). |
| **Checkpoints** | `visum checkpoint list` · `visum to-handle --checkpoint 13:00` | Times, days and the two weekly moments (report, review of old unread) per space or account in `assistant.ini`; 08:00, 13:00, 17:00 on weekdays by default. |
| **Follow-up rules** | `visum follow set --domain shop.example --level mute --approval "..."` · `visum follow list` | Five levels (`urgent`, `follow`, `checkpoint`, `watch`, `mute`) on one axis each (sender, calendar change, conversation, domain, team, topic, account, source type); collection keeps everything, only what wakes the agent and what `to-handle` shows changes. |
| **Emergency kill switch** | `visum auto suspend` / `visum auto resume --approval "..."` | Immediately halts all automated sends across every channel. |

</details>

---

## Documentation

| Document | Description |
|---|---|
| [Showcase (EN / FR)](https://human-in-command.github.io/visum/) | Visual walkthrough of Visum's five real-world situations, memory dossier, and visa gate |
| [skills/visum/SKILL.md](skills/visum/SKILL.md) | Ready-to-use Agent Skill for Claude Code, Cursor, Gemini, Codex, and GitHub Copilot |
| [docs/REFERENCE.md](docs/REFERENCE.md) | Full technical reference, complete CLI catalog, and internal architecture ([FR](docs/fr/REFERENCE.fr.md)) |
| [GETTING_STARTED.md](GETTING_STARTED.md) | Day-1 onboarding, progressive adoption, and mandate workflow ([FR](docs/fr/DEMARRER.md)) |
| [INSTALL.md](INSTALL.md) | Step-by-step installation for macOS & Windows + Entra ID IT request template ([FR](docs/fr/INSTALLER.md)) |
| [TRIGGERS.md](TRIGGERS.md) | Wake-up modes (`notes`, `command`, `bridge` JSON contract) and scheduling ([FR](docs/fr/DECLENCHEMENT.md)) |
| [GRAPH_GOTCHAS.md](GRAPH_GOTCHAS.md) | Known Microsoft Graph & tenant caveats ([FR](docs/fr/PIEGES_GRAPH.md)) |
| [AGENTS.md](AGENTS.md) & [guides/ASSISTANT.md](guides/ASSISTANT.md) | AI agent entry point and role conduct rules ([FR](docs/fr/AGENTS.fr.md) · [FR](docs/fr/ASSISTANT.fr.md)) |
| [docs/GMAIL_CONNECTOR.md](docs/GMAIL_CONNECTOR.md) | Gmail & Google Calendar connector setup, OAuth scopes, draft-first mode, and limits ([FR](docs/fr/CONNECTEUR_GMAIL.md)) |
| [docs/IMAP_CONNECTOR.md](docs/IMAP_CONNECTOR.md) | Standard IMAP / SMTP connector setup, TLS/STARTTLS presets, draft-first mode, and limits; not tested on a real mailbox yet ([FR](docs/fr/CONNECTEUR_IMAP.md)) |
| [docs/PLATFORMS.md](docs/PLATFORMS.md) | Linux, macOS, and Windows paths, user-only ACLs, and schedulers ([FR](docs/fr/PLATEFORMES.md)) |
| [SECURITY.md](SECURITY.md) | Security model, hard-coded guardrails, and private vulnerability reporting |
| [ACCESSIBILITY.md](ACCESSIBILITY.md) | Accessibility commitments, supported environments, and barrier reporting |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Contribution guidelines, connector roadmap, pure testing rules, and privacy hygiene |
| [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) | Contributor Covenant Code of Conduct |

---

## License

**Visum** is licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0)** — see [LICENSE](LICENSE) for the full text.
