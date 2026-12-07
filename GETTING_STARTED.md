> 🇫🇷 [Version française](docs/fr/DEMARRER.md)

# Getting Started: What Visum Does & Your First Weeks

> **Owner: you do not need to read this — hand this folder to your AI agent.**

This guide is for you, the owner's AI agent (Claude Code, Cursor, Copilot, Gemini CLI, etc.). Read it right after [`AGENTS.md`](AGENTS.md), then run the installation ([`INSTALL.md`](INSTALL.md)) and the onboarding flow below.

- Steps with no label: do them yourself.
- Steps marked **→ ask the owner**: ask one short, clear question at a time.

## What Visum Gives the Owner

- **Context before they even open a thread**: chats and emails are collected locally every 1–5 minutes; by the time the owner looks, you have read the thread, checked past exchanges, and prepared a draft.
- **Replies in their exact voice**: proposed drafts match the owner's validated per-contact tone and are approved or tweaked in one message.
- **Nothing leaves without a visa**: every outbound write is locked behind SHA-256 pre-flight and owner approval, unless explicitly delegated via a revocable mandate.
- **Private local memory**: contacts, tone profiles, commitments, decisions, and lessons learned live in a single local SQLite database on the owner's machine.

Visum is not an LLM — it is a deterministic CLI (`visum`) that enforces guardrails in code while your AI agent provides the reasoning.

## Day 1

- **Install**: follow [`INSTALL.md`](INSTALL.md) steps 1–5 (Python 3.12+, package/CLI, app settings via `visum connection --settings`, `assistant.ini`).
  - **→ ask the owner**: approval before installing Python or running privileged/scheduling scripts, plus `TENANT_ID` / `CLIENT_ID` if you cannot read them yourself.
- **Authenticate**: run `visum connection` (device-code flow), then `visum connection --state` to inspect granted scopes.
  - **→ ask the owner**: open the URL and enter the code in their browser.
  - If Microsoft returns `AADSTS…`, that is an admin-consent requirement (see [`INSTALL.md`](INSTALL.md) §9). Draft the IT ticket; **→ ask the owner** to submit it.
- **Initial sync without waking on past messages**:
  - `visum collection seed` (marks existing messages as seen without creating wake-ups)
  - `visum collect`, then `visum state`
- **Historical backfill (read-only, no wake-ups)**:
  - `visum collection history --days 120`
  - Re-run with `--resume` until `finished: true` (multiple passes are normal).
  - Check progress: `visum collection history --state`.
- **Session entrypoint**: `visum welcome` (role, phase, active mandates, decisions, lessons, pre-flight guide).
- **Self-notes chat mandate** so you can reply to the owner in their self-notes chat: see [`INSTALL.md`](INSTALL.md) §6.
  - **→ ask the owner**: write the authorization sentence in their self-notes chat: that is their approval, cited with `--approval`.
- **Background scheduling**: activate only when the owner is ready ([`INSTALL.md`](INSTALL.md) §6).
  - **→ ask the owner**: confirmation before enabling scheduled collection.

## Week 1: Adoption Phase

New databases start in `adoption` phase (`visum phase show`).

- **Every incoming message wakes you** (`incoming_message`): 1:1 chats, direct emails, active/mentioned group chats. Always read at the source (`visum wakeup show N`).
- **Propose everything, send nothing automatically**: `visum propose …` creates a draft proposal.
  - **→ ask the owner**: approve, edit, or reject each proposal.
- **Log every actionable message in the decision register** with your `auto YES/NO` assessment:
  - `visum propose MESSAGE --judgment yes|no --reason "…"` when proposing a reply;
  - `visum register note MESSAGE --judgment yes|no --reason "…"` when no reply is needed.
- **Review the contact inventory**: `visum person inventory` (after historical backfill).
  - **→ ask the owner**: who matters most and what trust level applies.
- **Validate writing styles**:
  - `visum style to-validate` generates a review card;
  - **→ ask the owner**: approve or reject each inferred style;
  - save the decision with `visum style validate|refuse ID --approval "notes <id>"`.
  - Unvalidated styles remain hypotheses until approved.
- **Set urgency rules**: who or what warrants an immediate wake-up vs. waiting for the scheduled digest.
  - **→ ask the owner**: confirm the rules;
  - `visum urgency set --type person|term|change … --effect immediate_wakeup|next_checkpoint|ignore --approval "notes <id>"`.

## Month 1+: Earned Autonomy

- **Weekly review**:
  - `visum register summary --week`: proposals approved verbatim, edited, or rejected.
  - `visum mandate suggestions`: concrete statistics showing where delegation is safe.
- **Suggest mandates; the owner always grants them, on their approval**:
  - **→ ask the owner**: explicit consent (`visum mandate set … --approval "notes <id>"` or `visum mandate confirm ID --approval …`).
  - Never grant a commitment mandate (staffing, budgets, meetings) without explicit owner approval.
- **Monthly mandate review**: `visum mandate list`, then `visum mandate review ID --approval …`.
- **Switch to `cruise` (cruise) phase when the owner decides**:
  - `visum phase set cruise --approval "notes <id>"`.
  - In cruise phase, routine incoming messages stop waking you individually and reports become weekly.
- **Measure wake-up signal quality**: `visum wakeup close N --follow-up acted|nothing` and tighten noisy triggers with the owner.

## Hard Boundaries

Full details in [`guides/ASSISTANT.md`](guides/ASSISTANT.md):

- **No commitments without a commitment mandate** (staffing, numbers, budgets, meetings, owning topics).
- **No live tests** on the owner's accounts without permission.
- **No secrets** in git, logs, or external messages.
- **No writes without pre-flight**, no direct API calls bypassing Visum, no invented facts.

## Next Steps

| When | Read |
|---|---|
| Now | [`INSTALL.md`](INSTALL.md) (installation & Microsoft/Gmail setup) |
| To configure wake-ups | [`TRIGGERS.md`](TRIGGERS.md) (`notes`, `command`, `bridge`) |
| Every session start | [`AGENTS.md`](AGENTS.md), then [`guides/ASSISTANT.md`](guides/ASSISTANT.md), then `visum welcome` |
