# Agent Guides

Summary of the subject guides for anyone developing or maintaining Visum. Each guide holds the rules for one topic; a rule lives in exactly one guide. Read `AGENTS.md` first, then pick the guide that matches the task.

| Guide | Read when… |
|---|---|
| [architecture.md](architecture.md) | Always before writing code: repository layout, where each kind of logic belongs, domain and guardrails. |
| [database.md](database.md) | Local database and migrations: SQLite schema, immutable numbered migrations. |
| [command-contract.md](command-contract.md) | Command contract, i18n, error codes, JSON output envelope, closure reasons, French documentation. |
| [testing.md](testing.md) | Pure offline unit tests, negative guardrail tests, how to run the Go suite and the built-in guards. |
| [workflow.md](workflow.md) | Issues, worktrees, branches, pull requests, CI, leak gate, change discipline. |
| [deployment.md](deployment.md) | Install, schedule, run, back up, or upgrade Visum on Linux, macOS, Windows, or Docker. |
| [release.md](release.md) | Versions, release notes, `changelog.json`, tags, binaries, and the GHCR container image. |
| [agent-trials.md](agent-trials.md) | Trials played by agents on a new setup before each stable version, with their acceptance criteria. |
| [security.md](security.md) | Guardrails, pre-flight, approvals, secrets, attachments, vulnerability disclosure. |
| [connectors.md](connectors.md) | Connectors, multi-account routing, built-in providers, adding a new connector. |
| [AGENT.local.example.md](AGENT.local.example.md) | Template for the machine-local `AGENT.local.md` (gitignored, never versioned). |

No rule is added, removed, or relaxed here: this index only points to the guides. `docs/reference/`, `docs/guides/`, and `docs/adr/` stay in place.
