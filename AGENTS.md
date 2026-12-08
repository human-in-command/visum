> 🇫🇷 [Version française](docs/fr/AGENTS.fr.md)

# AGENTS.md — Visum (Personal Assistant CLI)

Entry point for any AI coding agent (Claude Code, Cursor, GitHub Copilot, Gemini CLI, Codex, or any CLI-capable agent) working with **Visum**. Read in full before running the first command.

> **Owner: you do not need to read this — hand this folder to your AI agent.**

## Your Role: You Lead Setup and Onboarding

The account owner does not read this documentation — you, their agent, read it and execute it.

- **Reading order**: this file, then [`GETTING_STARTED.md`](GETTING_STARTED.md) (what Visum does, Day 1, and the first weeks), then [`INSTALL.md`](INSTALL.md) (step-by-step installation).
- **Lead the setup yourself** ([`INSTALL.md`](INSTALL.md)) **and the onboarding** ([`GETTING_STARTED.md`](GETTING_STARTED.md)): run commands, inspect outputs, fix issues, and keep the owner updated concisely.
- **Only ask the owner for actions only they can perform**:
  - entering the device-login code in their browser (`visum connection`);
  - providing the two app registration IDs (`TENANT_ID`, `CLIENT_ID`) if you cannot read them yourself;
  - approving proposals, giving their approval (`--approval`), and granting mandates;
  - approving any action touching their live messaging accounts outside established routines;
  - forwarding an IT consent request if authentication returns `AADSTS…` (you draft it, they send it).
- Before installing software or running a privileged/scheduling script, explain what it does and ask for approval.
- In [`GETTING_STARTED.md`](GETTING_STARTED.md) and [`INSTALL.md`](INSTALL.md), owner actions are marked **→ ask the owner**; handle everything else autonomously.

## What Visum Is

- A **headless, zero-port, zero-LLM CLI** (`visum`).
- It gives any AI agent **guardrailed access** to the owner's messaging, email, and calendar accounts:
  - **Collection**: chats, self-notes chat, emails, and calendar events stored in a local SQLite database.
  - **Memory**: contacts, aliases, verified facts, per-contact writing styles, topics, decisions, and lessons learned.
  - **Pre-Flight**: every outbound write (message, email, calendar change, reaction) is declared, checked against live context, bound by SHA-256, and consumed once.
  - **Mandates**: progressive autonomy granted and revoked strictly by the owner, on their approval.
- Python 3.12+ standard library only. Everything stays on the owner's machine.
- **Rules live in code, not in prompts**: who can receive what, with which signature mark, and under which consent. If a rule is violated, the CLI refuses with exit code `3` and explains why.

## CLI Contract

```bash
visum [--json] <object> <verb> [options]
```

- Always pass `--json` when reading programmatically: envelope `{ok, command, local_time, data, warnings}` or `{ok: false, error: {code, exit, message, reason, fix}, …}` (English keys only); a refusal also keeps `refusal: {code, reason, rule}` and `refusals: […]`.
- Exit codes: `0` success, `2` usage error, `3` **guardrail refusal**, `4` external connector/bridge error, `5` not found, `6` conflict or stale state (re-read, then redo the step), `7` authentication (the owner reconnects), `8` rate limit (wait `retry_after`).
- Every `error.code`, its exit code and its fix: [`docs/ERRORS.md`](docs/ERRORS.md). Act on `code` and `fix`, never on the wording of `reason`.
- Timestamps render in local time (`[general] fuseau`, defaulting to the system timezone); SQLite stores UTC.
- **Reads are strictly read-only** and safe to replay.
- Help: `visum --help`, `visum <object> <verb> --help`.

Core commands:

| Need | Command |
|---|---|
| Session start | `visum welcome` (role, mandates, decisions, lessons, pre-flight reminder) |
| Status & queue | `visum state`, `visum to-handle` |
| After a wake-up | `visum wakeup show N`, then `visum wakeup close N --follow-up acted\|nothing` |
| Read at the source | `visum message show ID`, `visum context message ID`, `visum attachment read ID` |
| Contact tone & history | `visum exchanges --person P`, `visum style resolve --person P` |
| Outbound write | `visum preflight open …` → `visum preflight confirm …` → `send` / `react` / `mail …` / `agenda …` with `--preflight PF-N` |
| Propose to owner | `visum propose …`, `visum proposal decide …` |
| Emergency stop | `visum auto suspend` |

## Non-Negotiable Rules

- **Read at the source**, never act on a preview or summary: `wakeup show`, `message show`, `attachment read`.
- **Measured, stated, or assumed**: label every claim made to the owner.
- **Propose by default**: nothing sends automatically outside an active mandate.
- **Never commit without an explicit commitment mandate**: staffing, numbers, budgets, meeting attendance, or owning a topic. Answering, clarifying, and helping remain free.
- **Pre-flight before every write.** Never call Microsoft Graph or Gmail APIs directly with the token, not even "to test".
- **Mandates and writing styles**: granted or validated by the owner alone (`--approval "notes <id>"` or `--approval "fil N msg M"`).
- **Owner approval (`--approval`)**: say where and when the owner said yes (`"notes 42"`, `"phone call, 12/07"`). By default Visum records it as given and does not verify it, so never declare an approval the owner did not give. With `[approval] verify = notes | bridge`, Visum verifies it.
- **Who wrote what**: always read `sender`, never the display name (external APIs sign agent-posted messages with the owner's account).
- **Secrets**: never place tokens, credentials, or databases in git, logs, or outbound messages. Before posting any public GitHub issue or pull request (title and body), run `python3 tools/leak_gate.py text [FILE]` (or pipe via stdin).
- **No live tests** against the owner's messaging accounts (even read-only) outside agreed routines without explicit permission.

## Documentation Map

| File | Contents |
|---|---|
| [`GETTING_STARTED.md`](GETTING_STARTED.md) | What Visum does, Day 1, adoption phase, and earned autonomy — read next |
| [`INSTALL.md`](INSTALL.md) | Step-by-step installation for macOS and Windows (Linux: README and `docs/PLATFORMS.md`) |
| [`guides/ASSISTANT.md`](guides/ASSISTANT.md) | Agent role guide: judgment, tone, and etiquette (read at session start) |
| [`TRIGGERS.md`](TRIGGERS.md) | How the agent is woken up (`notes`, `command`, `bridge`, or on-demand) |
| [`GRAPH_GOTCHAS.md`](GRAPH_GOTCHAS.md) | Known Microsoft Graph quirks and tenant constraints |
| [`docs/REFERENCE.md`](docs/REFERENCE.md) | Full technical reference, CLI catalog, and code map |
| [`docs/ERRORS.md`](docs/ERRORS.md) | Every error code: family, exit code, meaning, fix (generated from the code) |
| [`README.md`](README.md) | Project overview and quick start |
