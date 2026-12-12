> 🇫🇷 [Version française](docs/fr/AGENTS.fr.md)

# AGENTS.md — Entry Point for AI Agents

Entry point for any AI agent (Claude Code, Codex, Gemini CLI, Cursor, GitHub Copilot, or any CLI-capable agent) working with **Visum**, on any machine.

**Vision**: the human is in command, the agent understands, Visum suggests and enforces what was decided, on certain facts and never on a resemblance. Read [VISION.md](VISION.md) first: it settles design choices.

**What Visum is**: a headless, zero-port, zero-LLM CLI (`visum`, Python 3.12+ standard library and local SQLite only; see [README.md](README.md)) giving an AI agent guardrailed access to an owner's messaging, email, and calendar accounts — collection, local memory, SHA-256 pre-flight, and revocable mandates. Rules live in code, not in prompts: any violation exits with code `3` and explains why.

- **Operating Visum for an owner** (owner: you do not need to read this — hand this folder to your AI agent): lead setup and onboarding yourself by reading [GETTING_STARTED.md](GETTING_STARTED.md) → [INSTALL.md](INSTALL.md), then [guides/ASSISTANT.md](guides/ASSISTANT.md) and `visum welcome` at every session start. Only ask the owner for actions only they can perform (device-login code, app IDs, approvals, mandates, live-account actions, IT consent, privileged/scheduling scripts).
- **Developing or maintaining Visum**: pick the applicable guides in [AGENT_GUIDES/](AGENT_GUIDES/) below before writing code. Human contributors start with [CONTRIBUTING.md](CONTRIBUTING.md).

**Local rules**: if an `AGENT.local.md` exists at the root of the main checkout (gitignored), read it too: it holds what is specific to one machine or operator (publication window, local scheduler, operator preferences). It complements this file and never weakens a rule below. From a worktree: `"$(dirname "$(git rev-parse --path-format=absolute --git-common-dir)")/AGENT.local.md"`. Template: [AGENT.local.example.md](AGENT.local.example.md).

## Non-Negotiable Rules

1. **Propose by default, pre-flight before every write**: nothing sends automatically outside an active mandate; never commit the owner (staffing, numbers, budgets, meetings, owning topics) without their agreement on the exact text or an explicit commitment mandate; every outbound write goes through `visum preflight open` → `visum preflight confirm` → `--preflight PF-N`. Never call Microsoft Graph, Gmail, or IMAP/SMTP APIs directly bypassing Visum. → [security](AGENT_GUIDES/security.md), [guides/ASSISTANT.md](guides/ASSISTANT.md)
2. **Owner approval (`--approval`) and mandates**: mandates and writing styles are granted or validated by the owner alone. Say where and when the owner agreed; never declare an approval the owner did not give (`[approval] verify = notes | bridge` enforces verification). → [security](AGENT_GUIDES/security.md), [docs/REFERENCE.md](docs/REFERENCE.md)
3. **Read at the source and attribute accurately**: never act on a preview or summary (`visum wakeup show`, `visum message show`, `visum attachment read`); always read `sender`, never the display name; label every claim to the owner as measured, stated, or assumed. → [guides/ASSISTANT.md](guides/ASSISTANT.md)
4. **No live tests on owner accounts**: never run tests (even read-only) against live accounts outside agreed routines without explicit permission; repository tests are pure and offline. → [engineering](AGENT_GUIDES/engineering.md)
5. **Python 3.12+ standard library and pure functional core**: no mandatory third-party runtime dependencies in `assistant/`; business rules and guardrails live in pure modules under `assistant/noyau/`; read commands stay side-effect-free. → [engineering](AGENT_GUIDES/engineering.md)
6. **Immutable, numbered SQLite migrations**: never edit a released migration in `assistant/noyau/schema.py` (`BASE` included); add migration `N + 1` and update `tests/test_schema.py`. → [engineering](AGENT_GUIDES/engineering.md)
7. **English-only public surface and pre-1.0 policy**: CLI commands, options, JSON keys, error codes (`assistant/erreurs.py` → [docs/ERRORS.md](docs/ERRORS.md)), commits, and public docs are English; no compatibility aliases before `1.0`. → [engineering](AGENT_GUIDES/engineering.md), [release](AGENT_GUIDES/release.md)
8. **Nothing private in Git or public text**: never place tokens, credentials, databases, logs, personal data, machine paths, or private tracker IDs in Git, logs, or outbound messages. Agent batches go through a branch, a pull request (`Closes #N`) with a normalized title (`feat: … (#N)`, `fix: … (#N)`, `perf: … (#N)`, `feat!:` / `fix!:` / `perf!:` with a `## Breaking` section, or `refactor:` / `docs:` / `ci:` / `chore:` / `test:`), and GitHub CI; an agent never merges its own pull request and `main` only moves through a pull request with the required check green. Run `python3 tools/leak_gate.py check` before every push and `python3 tools/leak_gate.py text` before posting any GitHub issue or pull request. → [development-workflow](AGENT_GUIDES/development-workflow.md)
9. **No unfixed vulnerability in public**: report and coordinate security weaknesses privately via GitHub Security Advisories, never in a public issue, PR, or commit message before the fix ships. → [security](AGENT_GUIDES/security.md)
10. **Host-specific state stays out of Git**: machine paths, local schedulers, publication windows, and operator preferences belong in `AGENT.local.md`. → [AGENT.local.example.md](AGENT.local.example.md)

## Autonomy & Verification

- **Updating these files**: update a measured fact (path, command, count) only in the same PR as the code change that moved it; report any out-of-scope discrepancy to the maintainer before editing. Adding, changing, or relaxing a rule — or touching Non-Negotiable Rules or this clause — requires maintainer approval.
- **Verification**: `python3 -m compileall -q visum assistant tests tools`, `HOME="$(mktemp -d)" ASSISTANT_CONF=/nonexistent/visum.ini python3 -m unittest discover -s tests -q`, and `python3 tools/leak_gate.py check` (or follow `AGENT.local.md` when CI runs tests).

## CLI Contract

```bash
visum [--json] <object> <verb> [options]
```

- Always pass `--json` when reading programmatically: envelope `{ok, command, local_time, data, warnings}` or `{ok: false, error: {code, exit, message, reason, fix}, …}` (English keys only; refusals also include `refusal` and `refusals`).
- Exit codes: `0` success, `2` usage or config, `3` **guardrail refusal**, `4` external connector/bridge error, `5` not found, `6` conflict or stale state (re-read and redo), `7` authentication (owner reconnects), `8` rate limit (wait `retry_after`). Act on `error.code` and `fix` from [docs/ERRORS.md](docs/ERRORS.md), never on the wording of `reason`.
- Timestamps render in local time (`[general] fuseau`, defaulting to system timezone); SQLite stores UTC. Reads are strictly read-only and safe to replay.
- Core entrypoints: `visum welcome` (session start), `visum state`, `visum to-handle`, `visum wakeup show N`, `visum preflight open`, `visum propose`, `visum auto suspend` (emergency stop). Full catalog: [docs/REFERENCE.md](docs/REFERENCE.md).

## Guides: Read Before Working

Before a development or maintenance task, pick the guides that apply and read them first.

| Guide (`AGENT_GUIDES/`) | Read when… |
|---|---|
| [engineering.md](AGENT_GUIDES/engineering.md) | always before writing code: architecture, conventions, i18n, error codes, SQLite migrations, and pure unit tests |
| [development-workflow.md](AGENT_GUIDES/development-workflow.md) | you open an issue, create a worktree or branch, commit, open a pull request, follow CI, push, or run `tools/leak_gate.py` |
| [deployment.md](AGENT_GUIDES/deployment.md) | you install, schedule, run, back up, or upgrade Visum on Linux, macOS, Windows, or Docker |
| [release.md](AGENT_GUIDES/release.md) | you bump a version, tag a release, or publish GitHub release notes, `changelog.json`, binaries, and GHCR images |
| [security.md](AGENT_GUIDES/security.md) | you touch guardrails, pre-flight, approvals, secrets, attachments, or handle a vulnerability |
| [connectors.md](AGENT_GUIDES/connectors.md) | you work on `m365`, `gmail`, `imap`, `demo`, multi-account routing, or add a new connector |

## Reference Documents

| Document | Contents |
|---|---|
| [VISION.md](VISION.md) | The six principles that settle design choices |
| [GETTING_STARTED.md](GETTING_STARTED.md) | What Visum does, Day 1 onboarding, adoption phase, and earned autonomy |
| [INSTALL.md](INSTALL.md) | Step-by-step workstation setup (binaries, `uv`/`pipx`, Docker, macOS, Windows) |
| [guides/ASSISTANT.md](guides/ASSISTANT.md) | Assistant role conduct: judgment, tone, and etiquette (read at session start) |
| [TRIGGERS.md](TRIGGERS.md) | Wake-up modes (`notes`, `command`, `bridge`, or on-demand) |
| [GRAPH_GOTCHAS.md](GRAPH_GOTCHAS.md) | Known Microsoft Graph quirks and tenant constraints |
| [docs/REFERENCE.md](docs/REFERENCE.md) | Full technical reference, CLI catalog, and code map |
| [docs/ERRORS.md](docs/ERRORS.md) | Every `error.code`: family, exit code, meaning, fix (generated from code) |
| [docs/PLATFORMS.md](docs/PLATFORMS.md) | Linux, macOS, and Windows paths, file protection, and native schedulers |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Human contributor entry point, setup, and pull request checklist |
| [SECURITY.md](SECURITY.md) | Security policy, threat model, guardrails, and private reporting |
