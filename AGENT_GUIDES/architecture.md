# Architecture: Repository Layout and Where Logic Goes

How code is organized in Visum, where each kind of logic belongs, and which rules to apply before writing code. Full system architecture and the CLI catalog live in [docs/reference/REFERENCE.md](../docs/reference/REFERENCE.md).

## Repository Layout

| Path | What it is | Read first |
|---|---|---|
| `cmd/visum/` | Entry point: argv, command handlers, JSON envelope, exit codes | [docs/reference/REFERENCE.md](../docs/reference/REFERENCE.md) |
| `internal/core/` | Pure functional core: guardrails (`guard_*.go`, `preflight_*.go`), domain logic (mail, agenda, chat, style, tone, search, routing), connector ports | [docs/reference/REFERENCE.md](../docs/reference/REFERENCE.md#code-map) |
| `internal/store/` | SQLite: connection, transactions, numbered migrations, the only database write path | [database](database.md) |
| `internal/connectors/` | Registry, transport, built-in adapters (`m365/`, `gmail/`, `imap/`, `smsgateway/`, `whatsapp/`, `gmessages/`, `demo/`), control bridge, notifier, external router | [connectors](connectors.md) |
| `internal/onnx/`, `internal/platform/` | Optional local semantic search (ONNX Runtime); configuration, locks, file protection | [docs/reference/PLATFORMS.md](../docs/reference/PLATFORMS.md) |
| `locales/` | Messages (`en.json`, `fr.json`), names, and the error catalogue (`errors.json`), embedded in the binary | [command-contract](command-contract.md) |
| `deploy/linux-systemd/`, `deploy/macos/`, `deploy/windows/` | Native schedulers: Linux systemd user units (`deploy/linux-systemd/`), macOS LaunchAgents (`deploy/macos/`), Windows Task Scheduler + ACLs (`deploy/windows/`) | [deployment](deployment.md), [docs/reference/PLATFORMS.md](../docs/reference/PLATFORMS.md) |
| `tools/` | `tools/leak_gate.py` and `tools/leak-gate-allow.txt`; `tools/update_runtime.py` (installation update); `tools/release_notes.py` (PR title check, type labels, `changelog.json`) | [workflow](workflow.md), [deployment](deployment.md), [release](release.md) |
| `docs/guides/`, `docs/`, `site/` | Assistant conduct guide (`docs/guides/ASSISTANT.md`), EN/FR documentation (`docs/`), showcase site (`site/`) | [AGENTS.md](../AGENTS.md) |

## Where Logic Goes

- **Standard library first, static binary**: Go 1.24+, `CGO_ENABLED=0`. The direct dependencies are `modernc.org/sqlite` and `github.com/ebitengine/purego`; a new one is an exception, accepted only when nothing else will do, with a compatible license recorded in `NOTICE`.
- **Pure functional core**: keep business rules, guardrails, and decision logic in pure packages under `internal/core/` — no I/O, no network, no clock reads, no database calls. Inject timestamps and state. Side effects belong in `cmd/visum/`, `internal/store/`, and connector adapters. `internal/architecture_test.go` enforces the layering.
- **The structure explains the code**: everything is typed, every name says what the thing is, and a file holds one main type or one responsibility and carries its name. Untyped values are forbidden, except for a named and justified exception.
- **Safety by code, not by prompt**: guardrails (`preflight`, `--approval`, policy matrix, mandates, commitment barrier, attachment blocks) must be enforced in Go code and covered by negative unit tests.
- **Prefer derived states to stored ones**: a state that can be computed from what is stored (the processing state of a message, `internal/core/triage.go`) is derived at read time, not stored in a new column. Every reader of the triage (`to-handle`, `welcome`, the checkpoint, the wake-up planner) goes through the one shared list, `internal/store/triage_list.go` (`TriageList`), never a query of its own.
- **No schedule constant in code**: checkpoint times, days and the weekly moments come from the configuration (`internal/core/checkpoints.go`, `[checkpoints]`, overridden per space and account). Code names "the first checkpoint of the day" or "the weekly review", never `8h` or Friday.
- **The code never closes `to_read`**: a message to read is closed by a reading signal the agent judges (a reply or reaction, a quote, the owner naming the group) or by the owner's bulk "seen" (`reading seen`, reason `seen_per_owner`), never by the code because it was shown or because it aged. The code groups, caps, counts and dates (`internal/core/reading.go`); what a checkpoint showed is recorded in `historique`, not as a wake-up link.
- **One rule model for what the owner wants to see**: follow-up rules (`follow_rule`, pure resolution in `internal/core/follow_rules.go`) are the one place where attention is set: a rule targets one axis and sets one of five levels. Resolution is by specificity (sender > event_change > conversation > domain > team > topic > account > source_type > code default), `urgent` always winning and ties going to the most attentive level. No rule reads the text of a message (visum#119). A new kind of attention setting is a new axis or a new level here, not a flag on a channel or a person. The send-mode rules (what the agent may send) stay a separate model.
- **Store a source fact that cannot be recomputed**: the exception to derived states. How the provider classified a mail (`message.source_class`, Gmail category tab or Microsoft 365 `inferenceClassification`) is known only at collection; dropping it means calling the provider again. Such a fact gets its own column, written once at collection and never updated; a backfill reads the provider read-only and fills only rows still `NULL`.
- **Read-only commands stay read-only**: every read command must be safely replayable without mutating SQLite state (the only documented exceptions are listed in [docs/reference/REFERENCE.md](../docs/reference/REFERENCE.md#pure-read-guarantee)).
- **JSON output contract**: every command supports `--json` with the English-only envelope `{ok: true, command, local_time, data, warnings}` or `{ok: false, command, error: {code, exit, family, message, reason, fix}}` (refusals also keep `refusal` and `refusals`).
