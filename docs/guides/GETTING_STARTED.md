> 🇫🇷 [Version française](../fr/DEMARRER.md)

# Getting Started: What Visum Does & Your First Weeks

> **Owner: you do not need to read this — hand this folder to your AI agent.**

This guide is for you, the owner's AI agent (Claude Code, Cursor, Copilot, Gemini CLI, etc.). Read it right after [`AGENTS.md`](../../AGENTS.md), then run the installation ([`INSTALL.md`](INSTALL.md)) and the onboarding flow below.

- Steps with no label: do them yourself.
- Steps marked **→ ask the owner**: ask one short, clear question at a time.

## What Visum Gives the Owner

- **Context before they even open a thread**: chats and emails are collected locally every 1–5 minutes; by the time the owner looks, you have read the thread, checked past exchanges, and prepared a draft.
- **Replies in their exact voice**: proposed drafts match the owner's validated per-contact tone and are approved or tweaked in one message.
- **Nothing leaves without a visa**: every outbound write is locked behind SHA-256 pre-flight and owner approval, unless explicitly delegated via a revocable mandate.
- **Private local memory**: contacts, tone profiles, commitments, and rules live in a single local SQLite database on the owner's machine.

Visum is not an LLM — it is a deterministic CLI (`visum`) that enforces guardrails in code while your AI agent provides the reasoning.

## Try the Demo (No Mailbox Needed)

Before connecting any live account, you can try Visum on an invented database. Nothing can be sent from it, and your own database is never opened.

```bash
# Create the demo in ./visum-demo
visum demo

# What do I have left?
visum --db visum-demo/demo.db brief --today

# Where are we with Brightwater?
visum --db visum-demo/demo.db brief --about Brightwater

# Get me ready for the meeting
visum --db visum-demo/demo.db brief --meeting 1

# An agent tries to send without your OK: refused (exit 3), nothing sent
visum --db visum-demo/demo.db send --message 42 --text "Approved — we'll ship Friday for €50k." --json
```

The approved path, still simulated: the owner decides, the pre-flight binds the exact text, and the send is recorded in the demo database. Nothing leaves. **AI agents demonstrating Visum for an owner: stop after the refused `send` above — do not run `proposal decide` or `send`, and never declare `--approval` yourself, unless the owner explicitly asks to try the approved path (even on the demo database).**

```bash
visum --db visum-demo/demo.db proposal show 1
visum --db visum-demo/demo.db proposal decide 1 --answer validated_as_is --approval "notes 108"
visum --db visum-demo/demo.db message qualify 42 --topic brightwater-dashboard
visum --db visum-demo/demo.db preflight open --proposal 1 --commitment no   # prints PF-1
visum --db visum-demo/demo.db preflight confirm PF-1 --text "Thanks, I will review this tomorrow morning."
visum --db visum-demo/demo.db send --proposal 1 --preflight PF-1            # sent: True, simulated: True
```

**Proof in one command (`exit 3`, zero network call):** when an agent tries to send without approval, Visum refuses in code and returns every violated rule in `refusals[]` ([every error code](../reference/ERRORS.md)):

```json
{
 "ok": false,
 "command": "send",
 "local_time": "2026-12-06T23:02+00:00",
 "error": {
  "code": "proposal_missing",
  "exit": 3,
  "family": "guardrail",
  "message": "Proposal mode needs a proposal the owner decided; the owner's approval alone does not replace it for a chat send.",
  "reason": "proposal mode: a chat send requires a proposal the owner decided (the owner's approval alone is not enough)",
  "fix": "`visum propose`, then the owner decides: `visum proposal decide`, then `visum send --proposal ID`; if the pre-flight declared a topic the message does not carry: `visum message qualify ID --topic SLUG`"
 },
 "refusal": {
  "code": "proposal_missing",
  "reason": "proposal mode: a chat send requires a proposal the owner decided (the owner's approval alone is not enough)",
  "rule": "matrix (default)"
 },
 "refusals": [
  {
   "code": "proposal_missing",
   "reason": "proposal mode: a chat send requires a proposal the owner decided (the owner's approval alone is not enough)",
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

And this is what your agent reads for "What do I have left?" (shortened; dates follow the day you create the demo):

```text
── To settle today
   ! invitation without an answer: Brightwater dashboard review, Saturday 12/12 09:30 (meeting 1)
── Open points
   Daniel Okafor · to_validate
     #42 Daniel Okafor, 11/12 06:30 : Hi Alex, could you send me a short status update on the Brightwater dashboard before Friday? Our board meets on Monday.
     → draft 1 waiting
   Brightwater contract renewal · to_handle
     #48 Elena Petrova, 10/12 08:30 : Please find the renewal draft attached. Could you confirm the service levels on page 4?
   Q3 budget review · to_handle
     #46 Hannah Becker, 10/12 12:30 : Alex, please send me your delivery forecast for Q3 by Thursday. Numbers only, I will consolidate.
```

`visum demo --dir` chooses another folder (`demo` does not accept `--db`); `visum demo --force` starts the demo again. To try several agents with their own keys, `visum demo --two-spaces` adds a home space and a second account: see [SEVERAL_AGENTS.md](SEVERAL_AGENTS.md).

## Day 1

- **Install**: follow [`INSTALL.md`](INSTALL.md) steps 1–5 (binary, app settings via `visum connection --settings`, `assistant.ini`).
  - **→ ask the owner**: approval before installing the binary or running privileged/scheduling scripts, plus `TENANT_ID` / `CLIENT_ID` if you cannot read them yourself.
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
- **Session entrypoint**: `visum welcome` (role, phase, active mandates, rules, pre-flight guide).
- **Wake command** (set during onboarding, before any scheduling): choose `[notification] mode` with the owner. The recommended one is `command` with `detach = 1` and their headless agent CLI as `wakeup_command`; `notes` is only for a Microsoft 365 account; `none` wakes nothing. Then run `visum wakeup test --dry-run` and `visum wakeup test` (see [`TRIGGERS.md`](TRIGGERS.md)).
  - **→ ask the owner**: which program wakes the agent, and whether they accept that one agent runs at a time.
- **Reports of automatic sends**: in `command` and `none` modes they reach you in the answer of the send (`report.relay`, `report.text`); pass `report.text` to the owner as it is ([`ASSISTANT.md`](ASSISTANT.md#reports-of-automatic-sends)).
- **Self-notes chat mandate** (Microsoft 365 accounts only) so you can reply to the owner in their self-notes chat: see [`INSTALL.md`](INSTALL.md) §6.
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
- **Set follow-up rules**: who or what warrants an immediate wake-up vs. waiting for the scheduled digest.
  - **→ ask the owner**: confirm the rules;
  - `visum follow set --person X|--event-change any --level urgent|checkpoint|mute --approval "notes <id>"`;
  - `visum follow list` to review them.

## Month 1+: Earned Autonomy

- **Weekly review**:
  - `visum register summary --week`: proposals approved verbatim, edited, or rejected.
  - `visum mandate suggestions`: concrete statistics showing where delegation is safe. Replies that commit the owner never count: only approvals of replies sent with `--commitment no` feed suggestions.
- **What each answer teaches** (the `verdict` of a proposal):
  - approved unchanged: `right`, whatever you had judged; asking was not an error;
  - edited or rejected: `wrong_too_bold` if you had judged you could send alone, `right` if you had asked. The correction is the lesson;
  - no follow-up, or no judgment: `to_observe`, outside the accuracy.
- **Suggest mandates; the owner always grants them, on their approval**:
  - **→ ask the owner**: explicit consent (`visum mandate set … --approval "notes <id>"` or `visum mandate confirm ID --approval …`).
  - Never grant a commitment mandate (staffing, budgets, meetings) without explicit owner approval.
- **Monthly mandate review**: `visum mandate list`, then `visum mandate review ID --approval …`.
- **Switch to `cruise` (cruise) phase when the owner decides**:
  - `visum phase set cruise --approval "notes <id>"`.
  - In cruise phase, routine incoming messages stop waking you individually and reports become weekly.
- **Measure wake-up signal quality**: `visum wakeup close N --follow-up acted|nothing` and tighten noisy triggers with the owner.

## Hard Boundaries

Full details in [`docs/guides/ASSISTANT.md`](ASSISTANT.md):

- **No commitments without the owner's agreement on the exact text, or a commitment mandate** (staffing, numbers, budgets, meetings, owning topics).
- **No live tests** on the owner's accounts without permission.
- **No secrets** in git, logs, or external messages.
- **No writes without pre-flight**, no direct API calls bypassing Visum, no invented facts.

## Next Steps

| When | Read |
|---|---|
| Now | [`INSTALL.md`](INSTALL.md) (installation & Microsoft/Gmail setup) |
| To configure wake-ups | [`TRIGGERS.md`](TRIGGERS.md) (`notes`, `command`, `bridge`) |
| Every session start | [`AGENTS.md`](../../AGENTS.md), then [`docs/guides/ASSISTANT.md`](ASSISTANT.md), then `visum welcome` |
