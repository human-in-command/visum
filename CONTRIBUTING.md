# Contributing to Visum

Thank you for your interest in contributing to **Visum** ([github.com/human-in-command/visum](https://github.com/human-in-command/visum)).

## Organization Guide & Tracking

Visum follows the [Human in Command contribution guide](https://github.com/human-in-command/.github/blob/main/CONTRIBUTING.md) and [AI contribution policy](https://github.com/human-in-command/.github/blob/main/AI_POLICY.md), and inherits the organization's issue and pull request templates from [`human-in-command/.github`](https://github.com/human-in-command/.github):

- **Work tracking**: bugs, features, and tasks are tracked in [GitHub Issues](https://github.com/human-in-command/visum/issues) (single source of truth).
- **Commits**: write commit messages in English and reference the issue (`#N: short summary`), and link pull requests with `Closes #N`.
- **Pre-1.0 policy**: no compatibility aliases — see the organization guide for details.

The sections below cover the rules specific to Visum.

## Core Principles

- **Python 3.12+ standard library only** for the core application (`assistant/`). Do not add mandatory third-party runtime dependencies.
- **Pure functional core**: keep business rules, guardrails, and decision logic in pure modules under `assistant/noyau/` (no I/O, no network, no clock reads, no database calls). Side effects belong in services and connector adapters.
- **Safety by code, not by prompt**: guardrails (`preflight`, `--approval`, mode matrix, mandates, read-only guarantees) must be enforced in code and covered by unit tests.
- **Read-only commands stay read-only**: any read command must be safely replayable without mutating SQLite state.
- **Strict privacy**: never commit real names, email addresses, private domains, tenant/client IDs, tokens, databases, or logs.

## Development Setup

1. Clone the repository and ensure **Python 3.12+** is available:

   ```bash
   python3 --version
   ```

2. Run the full unit test suite (offline, no credentials or local database required):

   ```bash
   python3 -m unittest discover -s tests -q
   ```

   On Windows:

   ```powershell
   py -3.12 -m unittest discover -s tests -q
   ```

## Writing Tests

- Use Python's built-in `unittest` module under `tests/`.
- **Pure tests only**: tests must not make live network requests or depend on any real user account, token, or personal database.
- **Synthetic fixtures only**: use clearly fictitious names, emails (`@example.com` / `@exemple.test`), and identifiers in test fixtures.
- When adding a new connector or guardrail, include negative tests proving that invalid or unconfirmed actions are rejected with exit code `3`.
- **Error codes**: a new `error.code` goes into the catalogue (`CATALOGUE` in `assistant/erreurs.py`: family, exit code, message, fix), then `python3 -m assistant.erreurs > docs/ERRORS.md`. `tests/test_codes_erreur.py` fails on a code emitted outside the catalogue; a published code is never renamed.

## Privacy & Repository Hygiene

- **Never commit** `.db`, `.sqlite*`, `.ini`, `.env`, `app.env`, `token*.json`, `*.migre`, `.lock`, `.log`, or `pieces/`.
- Keep all test fixtures and documentation examples strictly synthetic (fictitious names, `@example.com` / `@exemple.test` emails, and synthetic identifiers).
- Verify that no secrets, personal data, or machine-specific paths appear in `git diff` before opening a pull request.
- **Install the leak gate once per clone**: `python3 tools/leak_gate.py install-hook`. Before every push, it checks
  what the push would publish (each new file, its path, and the author, committer and message of each new commit)
  against generic rules (keys, tokens, forbidden files, image metadata), this machine's identity (user, home folder,
  host), the blacklist built from your local Visum database when there is one (people, addresses, channel titles,
  machines, ticket keys; read-only, never printed), and your own terms in `~/.config/assistant/leak-gate.txt`
  (`label<TAB>regex[<TAB>files]`, never versioned). Findings print `path:line [category]`, never the value.
  `python3 tools/leak_gate.py check` checks the whole tree; CI runs `check --ci` (generic rules only).
- **Check issue and pull request text before posting**: run `python3 tools/leak_gate.py text [FILE]` (or pipe the title and body on stdin) before opening or editing a public issue or pull request. It applies the same rules as `check` (`--ci` for generic rules only) and reports `line N [category]` without echoing matched text.
- A public mention that a rule catches is allowed one by one in `tools/leak-gate-allow.txt`, with its reason.

## Code Style & Conventions

- Keep functions small, readable, and explicit.
- Prefer structured JSON output (`--json`) with stable envelopes (`{ok, commande, heure_locale, donnees, avertissements}` or `{ok: false, refus: {code, raison, regle}}`).
- Document behavioral changes in `README.md` and/or `docs/`.
- Follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## Database Migrations & Upgrades

Visum uses an embedded, zero-dependency, versioned SQLite migration engine tracked via `PRAGMA user_version` (`assistant/noyau/schema.py`). There is **one chain of migrations** for every installation: a new database starts from `MIGRATIONS[BASE]` (the schema Visum 0.3.2 shipped) and receives every later migration in order; a database created by 0.3.2 is recognised by its tables and renumbered `BASE` before the later migrations. Every user upgrading Visum must keep 100% of their relational memory, history, and guardrails intact:

- **Never modify a published migration** — once a schema version has been released, treat it as immutable (`BASE` included: its fingerprint is tested).
- **Always add a new numbered migration (`N + 1`)** in `assistant/noyau/schema.py` when changing tables, columns, indexes, or constraints.
- **Zero-loss & idempotent**: backfill existing rows cleanly, preserve foreign keys (`PRAGMA foreign_key_check` must return `0` rows), and ensure upgrades work safely on populated databases from previous versions.
- **Required test**: update the expected tables and columns in `tests/test_schema.py`. That test runs the real `depot.migrer` against an in-memory model of the SQL statements (a new database, a 0.3.2 one, an up-to-date one): no database is opened in the test suite. Try the upgrade itself on a copy of a populated database before release.

## Pull Requests

Before opening a pull request, please verify:

1. `python3 -m unittest discover -s tests -q` passes completely.
2. No external dependencies were added to the core.
3. Any SQLite schema change includes a new numbered migration (`N + 1`) and its expected shape in `tests/test_schema.py`.
4. No personal data, secrets, or environment-specific paths appear in the diff (`python3 tools/leak_gate.py check`).
5. Your contribution is compatible with the project's [GNU AGPL-3.0](LICENSE) license.
