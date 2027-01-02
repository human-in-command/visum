# How Visum Works

> **Visum lets an AI agent handle your messages without handing it the keys.** It remembers, it advises, and it enforces what was decided. It never decides in your place. → [Our vision, in six principles](../guides/VISION.md)

This guide covers the complete mechanics behind Visum: what you can ask, how progressive autonomy works, the three-stage SHA-256 pre-flight gate, the SQLite relational memory model, hybrid offline search, connectors, local runtime architecture, and the agent CLI contract.

---

## What you can ask

Visum links the agent you already use to your mail, Teams, and calendar. You ask in your own words:

- **“What do I have left?”** Who is waiting for an answer, which drafts wait for you, which invitations you have not answered (`visum brief --today`).
- **“Where are we with Brightwater?”** What was said by mail and in chat, and the meetings around it (`visum brief --about Brightwater`).
- **“Get me ready for the meeting.”** Who will be there, your last exchanges, what is still open (`visum brief --meeting 1`).

Your agent reads and writes. Visum has no AI inside and consumes zero tokens: it answers from local SQLite memory, speaks up when something matters, and holds what is not approved.

---

## What it does for you

Your agent can forget to ask. You can count on Visum even then.

### Visum answers

Your agent asks who Daniel is, what you said to each other, and how you write to him. Visum knows: formal with a client, one line with a colleague. When you correct a draft, your agent can suggest a new rule; it counts once you approve it.

### Visum speaks up

Daniel writes: Visum wakes your agent and already tells it who he is, what was said, and the rules you set. When several messages come in a row, it waits for the last one. A newsletter arrives: silence once you said so — through a follow rule, or the nature you declared on that contact's record — and the message stays searchable either way. Visum never sorts senders by itself; you choose who counts, person by person or group by group.

### Visum holds it

Your agent wants to send: the message waits for your approval. Visum then checks that the words are the ones you approved, that nobody unexpected has joined the chat, and that nobody has replied in the meantime. If anything has changed, it refuses. [How a message leaves](#how-a-message-leaves) gives the details.

### More freedom, one contact at a time

At first, every message waits for you. Then you choose who your agent can reply to alone, and about what. It never starts a conversation alone: an automatic message always answers someone. Emails always wait for your approval. `visum auto suspend` stops all automatic sending immediately.

<p align="center">
  <img src="../assets/visum-earned-autonomy.png" alt="At first, every message waits for you. Then you correct, and Visum keeps the rules you approve. When you choose, your agent replies alone, to one person, about one topic." width="100%">
</p>

---

## Under the hood

<p align="center">
  <img src="../assets/visum-overview-diagram.png" alt="Visum reads your messages and remembers who people are, what was said, how you write, and what you allow. Your AI agent asks and drafts; Visum sends with your visa." width="100%">
</p>

### How a message leaves

<p align="center">
  <img src="../assets/visum-preflight-flow.png" alt="Your agent asks, the words are sealed, you say yes, Visum checks again. The message leaves once, or Visum refuses it." width="100%">
</p>

Every outbound write — message, reaction, email, or calendar change — must pass a **three-stage cryptographic gate** enforced in pure Go code:

1. **Open Pre-Flight** — Declares channel, recipients, topic, and whether the message commits the owner (`--commitment yes|no`). Visum resolves the action matrix (`never`, `propose`, or `auto`), loads active mandates, validated writing style, and recent cross-channel exchanges, and snapshots the thread and group members.
2. **Confirm & Seal (SHA-256)** — Computes and locks the **SHA-256 digest** of the exact outbound text (single-use, 20-minute TTL), blocks malformed drafts (`content_blocked`, exit `3`: unfilled `{name}` placeholders or literal `\n` escapes) and forbidden attachments (`attachment_forbidden`, exit `3`: `~/.ssh`, `.env`, symlinks, secret-like files), runs a zero-LLM Bayesian **voice/style-consistency check** ([`tone_check`](../../internal/core/tone_check.go) — compares the draft's shape to your own sent messages to keep your usual voice, not to hide the tool; non-blocking, 100% local, zero cloud call), and rejects unresolved blocking alerts or unauthorized commitments.
3. **Execute + Live Re-Check** — Before touching any external API, Visum verifies:
   - Byte-for-byte **SHA-256 match** (any silent edit after approval is refused, exit `3`),
   - The **owner's approval** (`--approval`): declarative by default (`[approval] verify = none`), or verified in code against a real message written by the owner (`[approval] verify = notes | bridge`),
   - **Live thread check** (`conversation_moved`, exit `6`: refuses if someone replied while the agent was drafting),
   - **Live group membership check** (refuses if an unexpected participant joined the chat),
   - **Emergency kill switch** (`visum auto suspend` immediately halts all automated sends).

**Two-tier threat model:** with the default `[approval] verify = none`, Visum protects against mistakes (sealed text, recipients, a thread that moved, a single send), not against a compromised agent. Turn on `[approval] verify = notes | bridge` to defend against a compromised or prompt-injected agent (see [Owner Approval](REFERENCE.md#owner-approval---approval) and [.github/SECURITY.md](../../.github/SECURITY.md)).

#### Technical trace: pre-flight sequence diagram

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

#### Example CLI flow: open pre-flight → confirm SHA-256 → owner consent → simulate → send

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
#    On the trial database nothing leaves: the send is recorded locally, `simulated: true`,
#    with its statuses, its write journal line and the closure of the conversation.
visum --db visum-demo/demo.db send --proposal 1 --preflight PF-1
```

---

## What it remembers

Everything lives in a single private SQLite database (`0600` on POSIX, user-SID-only ACLs on Windows) with a structured relational store ready out of the box:

| Relational Store Table | What it stores & why it matters |
|---|---|
| **People & Aliases** | Contacts across channels, roles, relationships, and cross-channel identity resolution |
| **Verified Facts** | Explicit facts vs. unverified hypotheses flagged before entering any draft |
| **Per-Contact Writing Styles** | Validated tone rules per person so that each draft sounds like you |
| **Past Exchanges** | Cross-channel message history indexed with FTS5 + local ONNX vectors |
| **Commitments & Rules** | Commitments made in messages, and the rules the agent must remember, shown when they matter |
| **Active Mandates** | Scoped autonomy rules (`channel × contact × topic`) with optional commitment authority |

- **Proactive Context-Enrichment Reminders**: Visum automatically detects learning signals (a new frequent contact, a missing writing style, an unmapped relationship) and suggests what to add.
- **Burst Debouncing & Reactive Windows**: Rapid-fire chat messages are debounced until the conversation pauses so your agent is not spammed with partial wake-ups.

---

## How it searches

Find any promise, past follow-up, or buried exchange from six months ago by exact word **or** by meaning:

- Fuses **SQLite FTS5** lexical search with **embedded local ONNX vector embeddings**,
- Runs **offline** on your machine (zero external vector database, zero cloud API),
- **Automatic secret redaction** before indexing so tokens and credentials never leak into search results.

---

## What it connects to

- **Switch AI models anytime and keep your memory and rules**: works with **Claude Code**, **Codex**, **Gemini**, **Cursor**, **OpenCode**, **GitHub Copilot**, **Pi**, **Mistral Vibe**, local models (**Ollama**, **vLLM**), or any agent that runs a command (`visum --json`) or speaks MCP (`visum mcp`).
- **Channels**: **Microsoft 365** (Teams 1:1/group/self-notes + team channels read-only, Outlook email, Calendar, reactions, attachments), **Google / Gmail & Calendar** (threads, search, multi-calendar, **draft-first safety by default**), and **standard IMAP / SMTP** (Fastmail, Proton Bridge, iCloud, self-hosted, **draft-first safety by default**; tried end-to-end on local Dovecot + Postfix, *not tried on a hosted mailbox yet*) ship today, built into the binary.
- **More mail, calendar and chat**: **JMAP**, **CalDAV**, **Slack**, **Mattermost**, **Bluesky** (direct messages) and **Lark** (Feishu) are built in too; what each one does and what was tried is in [LIMITATIONS.md](LIMITATIONS.md).
- **Phone messaging (optional, through bridges you host)**: **SMS** via [android-sms-gateway](https://github.com/capcom6/android-sms-gateway) (capcom6), **WhatsApp** via [GOWA](https://github.com/aldinokemal/go-whatsapp-web-multidevice), and **Google Messages** (SMS, MMS, RCS) via `visum-gmessages-bridge`, built on [mautrix/gmessages](https://github.com/mautrix/gmessages). Plain text, direct sending closed until the owner opens it; WhatsApp and Google Messages rely on unofficial clients ([LIMITATIONS.md](LIMITATIONS.md)).
- **Open Connector Roadmap**: The modular connector layer makes adding new channels straightforward: see [WRITE_A_CONNECTOR.md](../guides/WRITE_A_CONNECTOR.md) and [.github/CONTRIBUTING.md](../../.github/CONTRIBUTING.md).

---

## Where it runs

<p align="center">
  <img src="../assets/visum-architecture.png" alt="Your AI agent runs Visum over CLI or stdio MCP. Visum and its SQLite file stay on your machine; Visum connects to mail, chat, calendar, and phone accounts, and sends with your visa." width="100%">
</p>

- **Zero-Port, Zero-LLM Core**: no open TCP port, no background web server, no model weights inside the core, and zero third-party mail SaaS storing your inbox. A single Go binary (`CGO_ENABLED=0`) with SQLite built in: nothing else to install.
- **Strict Multi-Space Isolation**: keep work and personal spaces (`work`, `personal`, `other`) strictly sealed inside one database, each with its own accounts, schedules, and pause switch (`active = 0`).
- **Portable Daemon & Native Schedulers**: run `visum watch` anywhere with zero OS scheduler setup, or use native templates for **Linux** (`systemd --user`), **macOS** (`launchd`), and **Windows** (Task Scheduler). See [PLATFORMS.md](PLATFORMS.md).

---

## AI Agent Contract (`visum --json`)

Structured JSON interface for AI agents (see also [skills/visum/SKILL.md](../../skills/visum/SKILL.md)). Every `error.code`, its family, exit code, and fix is generated from code in [ERRORS.md](ERRORS.md).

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

### Core Agent Commands

| Phase | Command | Guarantee |
|---|---|---|
| **Session bootstrap** | `visum welcome --json` | Loads role state, active mandates, pending wake-ups, rules, open pre-flights, `new_since` after an upgrade (records the last welcomed version once; `--short` is pure read), and persistent `to_review` items until handled or set aside (`visum review ignore` / `reset`). |
| **Inspect inbox** | `visum to-handle --json` · `visum exchanges --person <person> --json` | Pure read — never mutates database state or marks messages read remotely (`to-handle --checkpoint` notes only the read instant for closing, never closes a message). |
| **Hybrid search** | `visum search "<query>" --json` | Pure read — fuses SQLite FTS5 + local ONNX vectors across memory and exchanges. |
| **Propose to owner** | `visum propose <message-id> --text "..." --json` | Freezes mode, transitions message to `propose`, awaits the owner's approval. |
| **Pre-flight & send** | `visum preflight open` → `preflight confirm PF-N` → `send --preflight PF-N [--approval "..."]` (calendar: `agenda confirm` → `preflight approve` → the write) | Mandatory SHA-256 binding (text, attachments, calendar), 20-min single-use TTL, live thread & member re-checks. |
| **Dry-run any write** | Add `--dry-run` to `send`, `react`, or calendar writes | Evaluates every guardrail and returns planned actions with zero external side effects. |
| **Portable daemon** | `visum watch --interval 300` | OS-independent polling loop respecting per-space schedules (no `systemd`/`cron` needed). |
| **Checkpoints** | `visum checkpoint list` · `visum to-handle --checkpoint 13:00` | Times, days, and the two weekly moments (report, review of old unread) per space or account in `assistant.ini`; 08:00, 13:00, 17:00 on weekdays by default. |
| **Follow-up rules** | `visum follow set --domain shop.example --level mute --approval "..."` · `visum follow list` | Five levels (`urgent`, `follow`, `checkpoint`, `watch`, `mute`) on one axis each (sender, calendar change, conversation, domain, team, topic, account, source type); collection keeps everything, only what wakes the agent and what `to-handle` shows changes. |
| **Emergency kill switch** | `visum auto suspend` / `visum auto resume --approval "..."` | Immediately halts all automated sends across every channel. |

---

## Further Reading

| Document | Description |
|---|---|
| [README.md](../../README.md) | Project overview and 30-second quickstart |
| [docs/guides/VISION.md](../guides/VISION.md) | Six principles that settle design choices |
| [docs/guides/TRIGGERS.md](../guides/TRIGGERS.md) | Wake-up modes (`notes`, `command`, `bridge` JSON contract) and scheduling |
| [GRAPH_GOTCHAS.md](GRAPH_GOTCHAS.md) | Known Microsoft Graph & tenant caveats |
| [AGENTS.md](../../AGENTS.md) & [docs/guides/ASSISTANT.md](../guides/ASSISTANT.md) | AI agent entry point and role conduct rules |
| [docs/guides/GMAIL_CONNECTOR.md](../guides/GMAIL_CONNECTOR.md) | Gmail & Google Calendar setup, OAuth scopes, draft-first mode, and limits |
| [docs/guides/IMAP_CONNECTOR.md](../guides/IMAP_CONNECTOR.md) | Standard IMAP / SMTP setup, TLS/STARTTLS presets, draft-first mode, and limits |
| [docs/guides/SMS_CONNECTOR.md](../guides/SMS_CONNECTOR.md), [docs/guides/WHATSAPP_CONNECTOR.md](../guides/WHATSAPP_CONNECTOR.md), [docs/guides/GMESSAGES_CONNECTOR.md](../guides/GMESSAGES_CONNECTOR.md) | SMS, WhatsApp, and Google Messages setup through self-hosted bridges, risks, and limits |
| [docs/guides/JMAP_CONNECTOR.md](../guides/JMAP_CONNECTOR.md), [docs/guides/CALDAV_CONNECTOR.md](../guides/CALDAV_CONNECTOR.md), [docs/guides/LARK_CONNECTOR.md](../guides/LARK_CONNECTOR.md), [docs/guides/MATTERMOST_CONNECTOR.md](../guides/MATTERMOST_CONNECTOR.md), [docs/guides/BLUESKY_CONNECTOR.md](../guides/BLUESKY_CONNECTOR.md), [docs/guides/SLACK_CONNECTOR.md](../guides/SLACK_CONNECTOR.md) | JMAP mail, CalDAV calendar, Lark, Mattermost, Bluesky, and Slack setup and limits (verified offline only) |
| [LIMITATIONS.md](LIMITATIONS.md) & [ROADMAP.md](ROADMAP.md) | What is not done yet, and what is planned |
| [PLATFORMS.md](PLATFORMS.md) | Linux, macOS, and Windows paths, user-only ACLs, and schedulers |
| [.github/ACCESSIBILITY.md](../../.github/ACCESSIBILITY.md) | Accessibility commitments, supported environments, and barrier reporting |
| [.github/CONTRIBUTING.md](../../.github/CONTRIBUTING.md) | Contribution guidelines, connector roadmap, pure testing rules, and privacy hygiene |
| [.github/CODE_OF_CONDUCT.md](../../.github/CODE_OF_CONDUCT.md) | Contributor Covenant Code of Conduct |
