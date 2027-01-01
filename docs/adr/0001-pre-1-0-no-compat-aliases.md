# ADR 0001: No compatibility aliases before 1.0

Status: accepted — the pre-1.0 rule ended with `1.0` and is superseded by [ADR 0003](0003-1x-compatibility.md); the parts below that carry no version deadline (no aliases for a published name, immutable migrations, one public error code per meaning) still apply.

> Note (visum#767): this record was written during the Python era and cites files of that time. Today the equivalent lives in the Go module: the error and name catalogues are `locales/errors.json` and `locales/names.json`, embedded by `embed.go`, and the schema moves by the numbered migrations of `internal/store/` (chain declared in `schema.go`, tested by `internal/store/schema_test.go`).

## Context

Visum is pre-1.0. Its public surface (CLI commands and options, JSON keys, error codes, configuration keys) is still being shaped, and callers are few and known. Every alias kept "just in case" doubles what the code, the docs and the tests must describe, and nothing ever forces its removal. The rule existed only as a line in `AGENTS.md`, `.github/CONTRIBUTING.md` and `AGENT_GUIDES/release.md`; this record gives it a reason and a scope.

## Decision

Before `1.0`, a rename or a removal of a public name ships in **one change** that updates every caller, the docs and the tests, and the old name stops working. The pull request uses a `feat!:` / `fix!:` / `perf!:` title and lists the change under `## Breaking`, so it reaches the release notes.

- No second name for the same command, option, JSON key, configuration key or error code.
- Persisted data is changed by a numbered, immutable migration in `internal/store/` (formerly the Python schema module), never by code that reads both the old and the new shape.
- Error codes are the strictest case: a published code is never renamed (scripts act on `error.code`), and the catalogue holds one public code per meaning. `tests/test_codes_erreur.py` fails if the catalogue, the names table (`assistant/locales/names.json`) or the source gives a code a second name.

> Note (2.0): a published code changes only in a new major version ([ADR 0003](0003-1x-compatibility.md)); 2.0 is one and renames the last French codes.

Not covered by the rule: aliases of *people* (`personne_alias`, which is data the owner manages) and migrations already released (they are immutable).

## Consequences

- Upgrading can break a script or a configuration file; the `## Breaking` section is what tells the owner how to migrate.
- Reviewers refuse a pull request that adds an alias, a fallback key or a dual read.
- The compatibility aliases that predated this record were removed in one breaking change (visum#123). A removed setting or mode is refused with a message naming its replacement, never ignored.
