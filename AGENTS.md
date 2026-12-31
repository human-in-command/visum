> 🇫🇷 [Version française](docs/fr/AGENTS.fr.md)

# AGENTS.md — Entry Point for AI Agents

Entry point for any AI agent (Claude Code, Codex, Gemini CLI, Cursor, GitHub Copilot, or any CLI-capable agent) working with **Visum**, on any machine.

**Vision**: the human is in command, the agent understands, Visum suggests and enforces what was decided, on certain facts and never on a resemblance. Read [docs/guides/VISION.md](docs/guides/VISION.md) first: it settles design choices.

**What Visum is**: a headless, zero-port, zero-LLM CLI (`visum`, a single Go 1.24+ binary built with `CGO_ENABLED=0` and local SQLite; see [README.md](README.md)) giving an AI agent guardrailed access to an owner's messaging, email, and calendar accounts — collection, local memory, SHA-256 pre-flight, and revocable mandates. Rules live in code, not in prompts: any violation exits with code `3` and explains why.

- **Operating Visum for an owner** (owner: you do not need to read this — hand this folder to your AI agent): lead setup and onboarding yourself by reading [docs/guides/GETTING_STARTED.md](docs/guides/GETTING_STARTED.md) → [docs/guides/INSTALL.md](docs/guides/INSTALL.md), then [docs/guides/ASSISTANT.md](docs/guides/ASSISTANT.md) and `visum welcome` at every session start. Only ask the owner for actions only they can perform (device-login code, app IDs, approvals, mandates, live-account actions, IT consent, privileged/scheduling scripts).
- **Developing or maintaining Visum**: pick the applicable guides in [AGENT_GUIDES/](AGENT_GUIDES/) below before writing code. Human contributors start with [.github/CONTRIBUTING.md](.github/CONTRIBUTING.md).

**Local rules**: if an `AGENT.local.md` exists at the root of the main checkout (gitignored), read it too: it holds what is specific to one machine or operator (publication window, local scheduler, operator preferences). It complements this file and never weakens a rule below. From a worktree: `"$(dirname "$(git rev-parse --path-format=absolute --git-common-dir)")/AGENT.local.md"`. Template: [AGENT_GUIDES/AGENT.local.example.md](AGENT_GUIDES/AGENT.local.example.md).

## Non-Negotiable Rules

1. **Propose by default, pre-flight before every write**: nothing sends automatically outside an active mandate; never commit the owner (staffing, numbers, budgets, meetings, owning topics) without their agreement on the exact text or an explicit commitment mandate; every outbound write goes through `visum preflight open` → `visum preflight confirm` → `--preflight PF-N`. Never call Microsoft Graph, Gmail, or IMAP/SMTP APIs directly bypassing Visum. → [security](AGENT_GUIDES/security.md), [docs/guides/ASSISTANT.md](docs/guides/ASSISTANT.md)
2. **Owner approval (`--approval`) and mandates**: mandates and writing styles are granted or validated by the owner alone. Say where and when the owner agreed; never declare an approval the owner did not give (`[approval] verify = notes | bridge` enforces verification). → [security](AGENT_GUIDES/security.md), [docs/reference/REFERENCE.md](docs/reference/REFERENCE.md)
3. **Read at the source and attribute accurately**: never act on a preview or summary (`visum wakeup show`, `visum message show`, `visum attachment read`); always read `sender`, never the display name; label every claim to the owner as measured, stated, or assumed. → [docs/guides/ASSISTANT.md](docs/guides/ASSISTANT.md)
4. **No live tests on owner accounts**: never run tests (even read-only) against live accounts outside agreed routines without explicit permission; repository tests are pure and offline. → [testing](AGENT_GUIDES/testing.md)
5. **Go 1.24+ and pure functional core**: the binary builds with `CGO_ENABLED=0` and keeps its dependencies minimal, as verified in `go.mod` (`modernc.org/sqlite` and `purego`); business rules and guardrails live in pure packages under `internal/core/`; read commands stay side-effect-free. → [architecture](AGENT_GUIDES/architecture.md)
6. **Immutable, numbered SQLite migrations**: never edit a released migration in `internal/store/` (chain declared in `schema.go`, `BaseSQL` included); add migration `N + 1` and update the schema tests (`internal/store/schema_test.go`). → [database](AGENT_GUIDES/database.md)
7. **English-only public surface and 1.0 policy**: CLI commands, options, JSON keys, error codes (`locales/errors.json` → [docs/reference/ERRORS.md](docs/reference/ERRORS.md)), commits, and public docs are English; from `1.0`, a rename or removal on this surface is a breaking change for a new major version. → [command-contract](AGENT_GUIDES/command-contract.md), [release](AGENT_GUIDES/release.md)
8. **Nothing private in Git or public text**: never place tokens, credentials, databases, logs, personal data, machine paths, or private tracker IDs in Git, logs, or outbound messages. Agent batches go through a branch, a pull request (`Closes #N`) with a normalized title (`feat: … (#N)`, `fix: … (#N)`, `perf: … (#N)`, `feat!:` / `fix!:` / `perf!:` with a `## Breaking` section, or `refactor:` / `docs:` / `ci:` / `chore:` / `test:`), and GitHub CI; an agent never merges its own pull request and `main` only moves through a pull request with the required check green. Run `python3 tools/leak_gate.py check` before every push and `python3 tools/leak_gate.py text` before posting any GitHub issue or pull request. → [workflow](AGENT_GUIDES/workflow.md)
9. **No unfixed vulnerability in public**: report and coordinate security weaknesses privately via GitHub Security Advisories, never in a public issue, PR, or commit message before the fix ships. → [security](AGENT_GUIDES/security.md)
10. **Host-specific state stays out of Git**: machine paths, local schedulers, publication windows, and operator preferences belong in `AGENT.local.md`. → [AGENT_GUIDES/AGENT.local.example.md](AGENT_GUIDES/AGENT.local.example.md)

## Autonomy & Verification

- **Updating these files**: update a measured fact (path, command, count) only in the same PR as the code change that moved it; report any out-of-scope discrepancy to the maintainer before editing. Adding, changing, or relaxing a rule — or touching Non-Negotiable Rules or this clause — requires maintainer approval.
- **One place per information**: [docs/README.md](docs/README.md) says where each kind of document goes and what is kept up to date. An agent guide states rules and where to look. It names code only inside a rule or a step, never to describe it.
- **An issue's origin says what to check, not who is right**: first confirm the problem in the current code, and ask before changing the product's logic when nothing says the maintainer accepted it. → [issues](AGENT_GUIDES/issues.md)
- **Verification**: `gofmt -l .` (prints nothing), `go vet ./...`, `golangci-lint run`, `go test ./...`, and `python3 tools/leak_gate.py check` (or follow `AGENT.local.md` when CI runs tests). User-facing messages live in `locales/`, rules in `internal/core/`, storage in `internal/store/`.

## CLI Contract

```bash
visum [--json] <object> <verb> [options]
```

- Always pass `--json` when reading programmatically: envelope `{ok, command, local_time, data, warnings}` or `{ok: false, error: {code, exit, message, reason, fix}, …}` (English keys only; refusals also include `refusal` and `refusals`).
- Exit codes: `0` success, `2` usage or config, `3` **guardrail refusal**, `4` external connector/bridge error, `5` not found, `6` conflict or stale state (re-read and redo), `7` authentication (owner reconnects), `8` rate limit (wait `retry_after`). Act on `error.code` and `fix` from [docs/reference/ERRORS.md](docs/reference/ERRORS.md), never on the wording of `reason`.
- Timestamps render in local time (`[general] timezone`, defaulting to system timezone); SQLite stores UTC. Reads are strictly read-only and safe to replay.
- Core entrypoints: `visum welcome` (session start), `visum state`, `visum to-handle`, `visum wakeup show N`, `visum preflight open`, `visum propose`, `visum auto suspend` (emergency stop). Full catalog: [docs/reference/REFERENCE.md](docs/reference/REFERENCE.md).

## Guides: Read Before Working

Before a development or maintenance task, pick the guides that apply and read them first.

| Guide (`AGENT_GUIDES/`) | Read when… |
|---|---|
| [architecture.md](AGENT_GUIDES/architecture.md) | always before writing code: repository layout, where logic goes, domain and guardrails |
| [database.md](AGENT_GUIDES/database.md) | local database and migrations: SQLite schema, immutable numbered migrations |
| [command-contract.md](AGENT_GUIDES/command-contract.md) | command contract, i18n, error codes, JSON output envelope |
| [testing.md](AGENT_GUIDES/testing.md) | pure offline unit tests, negative guardrail tests, running the suite |
| [issues.md](AGENT_GUIDES/issues.md) | write, label, assign or take an issue |
| [workflow.md](AGENT_GUIDES/workflow.md) | worktrees, branches, pull requests, CI, leak gate, change discipline |
| [deployment.md](AGENT_GUIDES/deployment.md) | install, schedule, run, back up, or upgrade on Linux, macOS, Windows, Docker |
| [release.md](AGENT_GUIDES/release.md) | versions, release notes, `changelog.json`, tags, binaries, GHCR image |
| [agent-trials.md](AGENT_GUIDES/agent-trials.md) | trials played by agents before a stable version, with their acceptance criteria |
| [security.md](AGENT_GUIDES/security.md) | guardrails, pre-flight, approvals, secrets, attachments, vulnerability disclosure |
| [connectors.md](AGENT_GUIDES/connectors.md) | connectors, multi-account routing, adding a provider |

## Reference Documents

| Document | Contents |
|---|---|
| [docs/README.md](docs/README.md) | Where each kind of document goes, and what is kept up to date |
| [docs/guides/VISION.md](docs/guides/VISION.md) | The six principles that settle design choices |
| [docs/guides/GETTING_STARTED.md](docs/guides/GETTING_STARTED.md) | What Visum does, Day 1 onboarding, adoption phase, and earned autonomy |
| [docs/guides/INSTALL.md](docs/guides/INSTALL.md) | Step-by-step workstation setup (binary, Docker, source build, Linux, macOS, Windows) |
| [docs/guides/ASSISTANT.md](docs/guides/ASSISTANT.md) | Assistant role conduct: judgment, tone, and etiquette (read at session start) |
| [docs/guides/TRIGGERS.md](docs/guides/TRIGGERS.md) | Wake-up modes (`notes`, `command`, `bridge`, or on-demand) |
| [docs/reference/GRAPH_GOTCHAS.md](docs/reference/GRAPH_GOTCHAS.md) | Known Microsoft Graph quirks and tenant constraints |
| [docs/reference/REFERENCE.md](docs/reference/REFERENCE.md) | Full technical reference, CLI catalog, and code map |
| [docs/reference/ERRORS.md](docs/reference/ERRORS.md) | Every `error.code`: family, exit code, meaning, fix (generated from code) |
| [docs/reference/PLATFORMS.md](docs/reference/PLATFORMS.md) | Linux, macOS, and Windows paths, file protection, and native schedulers |
| [.github/CONTRIBUTING.md](.github/CONTRIBUTING.md) | Human contributor entry point, setup, and pull request checklist |
| [.github/SECURITY.md](.github/SECURITY.md) | Security policy, threat model, guardrails, and private reporting |
