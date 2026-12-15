# Engineering: Architecture, Conventions, i18n, and Pure Unit Tests

How code is organized in Visum, where each kind of logic belongs, and how to test changes. Full system architecture and CLI catalog live in [docs/reference/REFERENCE.md](../reference/REFERENCE.md); this guide tells you which rules to apply before writing code.

## Repository Layout

| Path | What it is | Read first |
|---|---|---|
| `visum/` | Public CLI entry point (`visum`, `python3 -m visum`) | [docs/reference/REFERENCE.md](../reference/REFERENCE.md) |
| `assistant/noyau/` | Pure functional core: guardrails (`regles.py`, `preflight.py`), domain logic (`mail.py`, `agenda.py`, `chat.py`, `style.py`, `tone.py`, `recherche.py`, `routage.py`), schema migrations (`schema.py`), sole DB write layer (`depot.py`) | [docs/reference/REFERENCE.md](../reference/REFERENCE.md#code-map) |
| `assistant/connecteurs/` | Connector contract (`base.py`), registry (`registre.py`), multi-space/multi-account resolution (`__init__.py`), built-in adapters (`m365/`, `gmail/`, `imap/`, `demo/`) | [connectors](connectors.md) |
| `assistant/routeurs/` | Modular topic-to-repository routers (`registre.py`, `base.py`, `commande.py`) | [docs/reference/REFERENCE.md](../reference/REFERENCE.md#routing-who-handles-a-topic) |
| `assistant/` | CLI parser (`cli.py`), command handlers (`services_*.py`), collection (`collecte.py`), approvals (`paroles.py`), notifications/bridge (`notification.py`, `pont.py`), error catalogue (`erreurs.py`), i18n (`i18n.py`, `locales/`), platform helpers (`plateforme.py`) | [docs/reference/REFERENCE.md](../reference/REFERENCE.md) |
| `bin/` | Local CLI launchers (`bin/visum`, `bin/visum.cmd`) | [deployment](deployment.md) |
| `deploy/linux-systemd/`, `deploy/macos/`, `deploy/windows/` | Native schedulers: Linux systemd user units (`deploy/linux-systemd/`), macOS LaunchAgents (`deploy/macos/`), Windows Task Scheduler + ACLs (`deploy/windows/`) | [deployment](deployment.md), [docs/reference/PLATFORMS.md](../reference/PLATFORMS.md) |
| `tools/` | `tools/leak_gate.py` and `tools/leak-gate-allow.txt`; `tools/update_runtime.py` (runtime checkout update); `tools/release_notes.py` (PR title check, type labels, `changelog.json`) | [development-workflow](development-workflow.md), [deployment](deployment.md), [release](release.md) |
| `tests/` | Offline pure `unittest` suite and isolation/doc/i18n/error guards | [Pure Unit Testing](#pure-unit-testing) |
| `docs/guides/`, `docs/`, `site/` | Assistant conduct guide (`docs/guides/ASSISTANT.md`), EN/FR documentation (`docs/`), showcase site (`site/`) | [AGENTS.md](../../AGENTS.md) |

## Where Logic Goes

- **Python 3.12+ standard library only**: keep `dependencies = []` in `pyproject.toml`. Do not add mandatory third-party runtime dependencies to `assistant/` or `visum/` (optional extras: `[search]` for local ONNX embeddings and `[windows]` for `tzdata`).
- **Pure functional core**: keep business rules, guardrails, and decision logic in pure modules under `assistant/noyau/` — no I/O, no network, no clock reads, no database calls. Inject timestamps and state. Side effects belong in `assistant/services_*.py`, `assistant/noyau/depot.py`, and connector adapters.
- **Safety by code, not by prompt**: guardrails (`preflight`, `--approval`, policy matrix, mandates, commitment barrier, attachment blocks) must be enforced in Python code and covered by negative unit tests.
- **Prefer derived states to stored ones**: a state that can be computed from what is stored (the processing state of a message, `noyau/triage.processing_state`) is derived at read time, not stored in a new column. Every reader of the triage (`to-handle`, `welcome`, the checkpoint, the wake-up planner) goes through the one shared list, `assistant/services_triage.py` (`liste`), never a query of its own.
- **No schedule constant in code**: checkpoint times, days and the weekly moments come from the configuration (`noyau/points.py`, `[checkpoints]`, overridden per space and account). Code names "the first checkpoint of the day" or "the weekly review", never `8h` or Friday.
- **The code never closes `to_read`**: a message to read is closed by a reading signal the agent judges (a reply or reaction, a quote, the owner naming the group) or by the owner's bulk "seen" (`reading seen`, reason `seen_per_owner`), never by the code because it was shown or because it aged. The code groups, caps, counts and dates (`noyau/lecture.py`); what a checkpoint showed is recorded in `historique`, not as a wake-up link.
- **One rule model for what the owner wants to see**: follow-up rules (`follow_rule`, pure resolution in `noyau/suivi.py`) are the one place where attention is set: a rule targets one axis and sets one of five levels. Resolution is by specificity (sender > event_change > conversation > domain > team > topic > account > source_type > code default), `urgent` always winning and ties going to the most attentive level. No rule reads the text of a message (visum#119). A new kind of attention setting is a new axis or a new level here, not a flag on a channel or a person. The send-mode rules (what the agent may send) stay a separate model.
- **Store a source fact that cannot be recomputed**: the exception to derived states. How the provider classified a mail (`message.source_class`, Gmail category tab or Microsoft 365 `inferenceClassification`) is known only at collection; dropping it means calling the provider again. Such a fact gets its own column, written once at collection and never updated; a backfill reads the provider read-only and fills only rows still `NULL`.
- **Read-only commands stay read-only**: every read command must be safely replayable without mutating SQLite state (the only documented exceptions are listed in [docs/reference/REFERENCE.md](../reference/REFERENCE.md#pure-read-guarantee)).
- **JSON output contract**: every command supports `--json` with the English-only envelope `{ok: true, command, local_time, data, warnings}` or `{ok: false, command, error: {code, exit, family, message, reason, fix}}` (refusals also keep `refusal` and `refusals`).

## Conventions, i18n, and Error Codes

- **English-only public surface**: CLI commands, options, `--json` keys, enum values, error codes, commit messages, and root/English docs are English. No French command or option names remain on the CLI. No compatibility aliases before `1.0`: see [ADR 0001](../adr/0001-pre-1-0-no-compat-aliases.md).
- **User-facing i18n**: localized messages live in `assistant/locales/en.json` and `assistant/locales/fr.json`, loaded via `assistant/i18n.py` (`VISUM_LANG`). Do not hardcode French strings in exported code (`# fr-data` only for deliberate French lexical fixtures or patterns). `tests/test_garde_francais.py` enforces this on code, CLI `--help`, and English docs.
- **Error codes (`assistant/locales/errors.json`)**: every emitted `error.code` must be declared in `assistant/locales/errors.json` (shared by `assistant/erreurs.py` and Go: family, exit code, message, fix). After adding or editing an entry, regenerate the public reference:

  ```bash
  python3 -m assistant.erreurs > docs/reference/ERRORS.md
  ```

  Never rename a published `error.code`. `tests/test_codes_erreur.py` fails on any uncatalogued or unused code.
- **Closure reasons are stable codes**: when code closes a message (`message_status` by `code`), its reason is a stable English code with the id that justifies it (`burst_of_send #ID`, `covered_by_reply #ID`), built and parsed by a pure helper in `assistant/noyau/regles.py`, never translated free text, so it can be queried. Never rename a published reason code. Word lists a rule depends on (such as holding phrases) live in the locales, one list per language, and every language is checked.
- **French documentation**: translated user docs live under `docs/fr/`. `README.md` and `docs/fr/README.fr.md` must keep the same section outline (checked by `tests/test_commandes_publiques.py`).

## SQLite Migrations

Visum uses an embedded, zero-dependency, single-chain migration engine tracked via `PRAGMA user_version` in `assistant/noyau/schema.py`. A new database starts from `MIGRATIONS[BASE]` (the 0.3.2 schema) and receives every subsequent migration in order; an existing 0.3.2 database is recognized and renumbered `BASE` before applying later migrations.

- **Never modify a published migration**: once released, every migration (including `BASE`, whose fingerprint is tested) is immutable.
- **Always add migration `N + 1`** in `assistant/noyau/schema.py` for any table, column, index, or constraint change.
- **The Go store follows the same chain** (ADR 0002): the same migration `N + 1` is added to `internal/store` (`LatestVersion`, `chain`) with its parity references (`internal/store/testdata/README.md`). A Go binary refuses a database above its `LatestVersion`.
- **Zero-loss and idempotent**: backfill rows cleanly and preserve foreign keys (`PRAGMA foreign_key_check` must return `0` rows).
- **Required verification**: update the expected schema in `tests/test_schema.py` (runs `depot.migrer` against an in-memory SQL model). Before a release, also test the upgrade on a copy of a populated database.

## Pure Unit Testing

All repository tests use Python's standard `unittest` under `tests/`.

- **Pure offline tests only**: tests must never make live network requests or depend on any real user account, token, config file, or personal database.
- **Never run live tests against an owner's accounts** (even read-only) outside agreed routines without explicit permission.
- **Synthetic fixtures only**: use clearly fictitious names, `@example.com` / `@exemple.test` emails, and synthetic IDs. Never copy real names or message excerpts into test data.
- **Negative guardrail tests**: every new guardrail, policy rule, or connector must include negative tests proving invalid or unconfirmed actions are refused with exit code `3` (or `6` for stale state).

Run the full isolated test suite and syntax check before handing over any change:

```bash
python3 -m compileall -q visum assistant tests tools
HOME="$(mktemp -d)" ASSISTANT_CONF=/nonexistent/visum.ini python3 -m unittest discover -s tests -q
```

On Windows:

```powershell
py -3.12 -m unittest discover -s tests -q
```

Built-in guards that run inside the unit test suite (fix failures at the root, never silence them):

| Guard test | What it verifies |
|---|---|
| `tests/test_000_isolation.py`, `tests/test_zzz_isolation.py` | Audit hook (`tests/isolation.py`) ensures zero reads or writes under the real `$HOME` |
| `tests/test_schema.py` | Migration chain integrity, `BASE` fingerprint, expected tables/columns |
| `tests/test_codes_erreur.py` | Every emitted `error.code` is in `assistant/erreurs.py` and used |
| `tests/test_garde_francais.py` | No French leaks in exported code literals, CLI `--help`, or English docs |
| `tests/test_commandes_citees.py`, `tests/test_commandes_publiques.py` | Every cited `visum` command parses with the real CLI parser, every cited repo path exists, `docs/reference/ERRORS.md` matches the catalogue |
| `tests/test_leak_gate.py` | Leak-gate rule engine and allowlist behavior |
| `tests/test_update_runtime.py` | Runtime update decisions: target choice, fast-forward only, CI-green gate |
| `tests/test_release_notes.py` | PR title normalization, `## Breaking` check, label plan, and `changelog.json` assembly |

## Change Discipline

- **Read before editing**: inspect the relevant pure module under `assistant/noyau/`, its service handler, and nearby tests first.
- **One concern per commit**: avoid unrelated refactors or formatting churn in the same diff.
- **Docs move with behavior**: update `README.md`, `docs/`, and affected guides in the same change as any CLI, config, or behavior change.
- **Comments explain why**, not what the code already says.
