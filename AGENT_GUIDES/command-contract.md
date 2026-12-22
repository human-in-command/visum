# Command Contract: i18n, Error Codes, and the JSON Envelope

Rules for the public surface of commands: English-only names and keys, localized user messages, the error-code catalogue, and the `--json` output contract. Related: [architecture](architecture.md) for where logic goes, [database](database.md) for migrations, [testing](testing.md) for how tests enforce these rules.

## English-Only Public Surface

CLI commands, options, `--json` keys, enum values, error codes, commit messages, and root/English docs are English. No French command or option names remain on the CLI. Before `1.0` there were no compatibility aliases ([ADR 0001](../docs/adr/0001-pre-1-0-no-compat-aliases.md)); from `1.0`, a rename or removal on this surface is a breaking change for a new major version.

## User-Facing i18n

Localized messages live in `locales/en.json` and `locales/fr.json`, loaded by `internal/core/i18n.go` (`VISUM_LANG`). Do not hardcode French strings in code, CLI `--help`, or English docs, except deliberate French lexical fixtures or patterns. `internal/core/i18n_test.go` checks that the two catalogues are in parity.

## Error Codes (`locales/errors.json`)

Every emitted `error.code` must be declared in `locales/errors.json` (family, exit code, message, fix). A new code is added to `locales/errors.json` only; then regenerate the public reference, [docs/reference/ERRORS.md](../docs/reference/ERRORS.md), with `go run ./tools/errors_doc` (it keeps the hand-written introduction and rewrites the tables), and commit both in the same change. `internal/core`'s `TestReferencePageIsTheRender` fails when the page differs from the render and names this command.

Never rename a published `error.code`. `internal/core/errors_test.go` checks the catalogue.

## Closure Reasons Are Stable Codes

When code closes a message (`message_status` by `code`), its reason is a stable English code with the id that justifies it (`burst_of_send #ID`, `covered_by_reply #ID`), built and parsed by a pure helper in `internal/core/`, never translated free text, so it can be queried. Never rename a published reason code. Word lists a rule depends on (such as holding phrases) live in the locales, one list per language, and every language is checked.

## French Documentation

Translated user docs live under `docs/fr/`. `README.md` and `docs/fr/README.fr.md` must keep the same section outline.
