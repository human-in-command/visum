# Command Contract: i18n, Error Codes, and the JSON Envelope

Rules for the public surface of commands: English-only names and keys, localized user messages, the error-code catalogue, and the `--json` output contract. Related: [architecture](architecture.md) for where logic goes, [database](database.md) for migrations, [testing](testing.md) for how tests enforce these rules.

## English-Only Public Surface

CLI commands, options, `--json` keys, enum values, error codes, commit messages, and root/English docs are English. No French command or option names remain on the CLI. No compatibility aliases before `1.0`: this gives the rule a reason and a scope, see [ADR 0001](../docs/adr/0001-pre-1-0-no-compat-aliases.md).

## User-Facing i18n

Localized messages live in `assistant/locales/en.json` and `assistant/locales/fr.json`, loaded via `assistant/i18n.py` (`VISUM_LANG`). Do not hardcode French strings in exported code (`# fr-data` only for deliberate French lexical fixtures or patterns). `tests/test_garde_francais.py` enforces this on code, CLI `--help`, and English docs.

## Error Codes (`assistant/locales/errors.json`)

Every emitted `error.code` must be declared in `assistant/locales/errors.json` (shared by `assistant/erreurs.py` and Go: family, exit code, message, fix). After adding or editing an entry, regenerate the public reference:

```bash
python3 -m assistant.erreurs > docs/reference/ERRORS.md
```

Never rename a published `error.code`. `tests/test_codes_erreur.py` fails on any uncatalogued or unused code.

## Closure Reasons Are Stable Codes

When code closes a message (`message_status` by `code`), its reason is a stable English code with the id that justifies it (`burst_of_send #ID`, `covered_by_reply #ID`), built and parsed by a pure helper in `assistant/noyau/regles.py`, never translated free text, so it can be queried. Never rename a published reason code. Word lists a rule depends on (such as holding phrases) live in the locales, one list per language, and every language is checked.

## French Documentation

Translated user docs live under `docs/fr/`. `README.md` and `docs/fr/README.fr.md` must keep the same section outline (checked by `tests/test_commandes_publiques.py`).
