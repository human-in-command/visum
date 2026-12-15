---
name: visum
description: Use Visum as your local-first relational memory and mandatory human visa gate before sending emails, chat messages, or calendar writes across spaces, accounts, and channels.
---

# Visum — Agent Skill

Visum is the human layer for AI agents: a local SQLite relational memory (`SPACE → ACCOUNT → CHANNEL → MESSAGE / EVENT` + `PERSON / IDENTITY`), continuous learning from human corrections, hybrid local `FTS5 + ONNX` search, and a mandatory cryptographic **Pre-Flight + Human Visa** before every external write.

## 1. Golden Rules

- **Always use `--json`** when calling `visum` so output is structured and deterministic.
- **Read first, never guess**: check `visum state --json`, `visum person search`, `visum exchanges`, or `visum search` before drafting anything.
- **Never bypass the Pre-Flight gate**: every external write (`mail`, `chat`, `agenda`) MUST follow the 3-step visa flow:
  1. `visum preflight open ... --json` → inspect `to_know` (people, rules, state), `style`, `mode` (`ninja` vs `mark`), `qualification_required`, and any human prompts (`to_ask_owner`).
  2. `visum preflight confirm PF-N --text "..." [--attach <file>] --json` (or `visum agenda confirm PF-N ...`) → binds the exact recipient, subject, text, and attachments by SHA-256.
  3. Execute the write with `--preflight PF-N --approval "<proof>"` (only after explicit human approval or under a matching active mandate). `<proof>` says where and when the human said yes (`"notes 42"`, `"phone call, 12/07"`): by default Visum records it as given without verifying it, so never cite an approval the human did not give; with `[approval] verify = notes | bridge` it must be a message Visum can verify.
- **Respect exit code `3`**: a code `3` refusal is a structural safety stop (missing visa, commitment without mandate, space mismatch, or `qualification_required`). Never work around it — surface the exact refusal/questions to the human.
- **Act on `error.code` and `error.fix`**: `5` not found (check the reference), `6` stale state (re-read, then redo the step: an expired pre-flight, a moved conversation), `7` the owner must reconnect (`visum connection`), `8` rate limit (wait `retry_after`). Every code: [`docs/reference/ERRORS.md`](../../docs/reference/ERRORS.md).

## 2. Just-in-Time Qualification (Zero-Setup Onboarding)

When `visum preflight open` detects an unknown/unqualified recipient or a new topic, it returns `qualification_required` containing:
- `prefilled_proposals` (deduced from email domain, shared surname, past `tu`/`vous` usage, and space category),
- concise `questions` to confirm with the human,
- ready-to-run `next_commands` (`visum person trust`, `visum person fact`, `visum topic set`).

Ask the human for a 1-line confirmation, record the confirmed facts with `--approval`, then reopen the Pre-Flight cleanly. Use `--qualify-later` only for genuine emergencies.

## 3. Multi-Space Isolation & Unified Calendars

- Filter any read or sync command by `--space <slug>`, `--category work|personal|other`, `--account <slug>`, `--tool <outlook|teams|gmail|gcal|outlook_cal>`, or `--agenda <name_or_id>`.
- Pre-Flights are strictly isolated per `space`: context from one company or personal space never leaks into another.
- `visum agenda list --days 14 --json` returns a unified chronological view across all accounts and shared calendars, with automatic cross-calendar conflict detection.

## 4. Portable Background Polling (No OS Scheduler Required)

Run Visum's built-in cross-platform daemon on Linux, macOS, Windows, or Docker:

```bash
visum watch --interval 300
# With fast chat polling on M365 accounts:
visum watch --interval 300 --with-teams --teams-interval 60
```

Each `[espace.<slug>]` in `assistant.ini` can define its own schedule (`heure_debut`, `heure_fin`, `jours_ouvres_seulement = 0|1`, `actif = 0|1`).

## 5. Connecting Any Human↔Agent Interface (`ChannelBridge`)

Visum is completely independent of any specific chat platform. Configure `[notification] mode = bridge` and `[bridge] cmd = /path/to/your-bridge` in `assistant.ini`.

Your bridge script receives one JSON object on **stdin** and returns one JSON object on **stdout**, implementing 4 actions:
- `{"action": "wake", "channel": "...", "text": "...", "meta": {...}}` — wake the agent on new inbound items.
- `{"action": "post", "channel": "...", "text": "..."}` — post a status update or report to the human.
- `{"action": "ask", "channel": "...", "text": "...", "options": [...]}` — ask the human for a decision.
- `{"action": "read", "channel": "...", "message_id": "..."}` — with `[approval] verify = bridge`, verify the owner's approval (`--approval "thread N msg M"`) before an outbound write.

## 6. Continuous Learning

Whenever the human corrects your tone, reveals a relationship, or states a standing rule, persist it immediately:
- `visum rule add "<rule>" --moment writing --approval "<proof>" --json`
- `visum person trust <slug> --level high|medium --reason "..." --approval "<proof>" --json`
- `visum person fact <slug> --attribute <key> --value "<value>" --source stated_by_owner --approval "<proof>" --json`
