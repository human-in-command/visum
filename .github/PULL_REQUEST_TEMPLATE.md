## Summary

<!-- Briefly describe what this pull request changes and why. -->

## Related Issue

<!-- Link any related issue, e.g. Closes #123 -->

## Type of Change

- [ ] Bug fix
- [ ] New feature / connector
- [ ] Guardrail / security hardening
- [ ] Documentation / i18n
- [ ] Accessibility improvement
- [ ] Refactor / tests / CI

## Verification

<!-- List the exact commands you ran and their observed output. -->

- [ ] `HOME=/tmp/empty-home python3 -m unittest discover -s tests -q` passes with 0 failures
- [ ] `python3 -m compileall -q visum assistant tests` passes cleanly
- [ ] CLI `--json` contract and exit codes (`0`, `2` to `8`) preserved; a new error code is added to `assistant/erreurs.py` and `docs/ERRORS.md` is regenerated

## Privacy, Security & Quality Checklist

- [ ] No secrets, tokens, real personal data, or internal host/account identifiers introduced
- [ ] Any new outbound write path enforces pre-flight (`--preflight PF-N`) and explicit authorization (`--approval` or active mandate)
- [ ] Pure business logic stays in `assistant/noyau/` with deterministic unit tests (no live network calls)
- [ ] Any SQLite schema change adds a new immutable migration (`N + 1` in `assistant/noyau/schema.py`) + a zero-loss upgrade test with `PRAGMA foreign_key_check = 0`
- [ ] User-facing docs updated in English (and French mirror in `docs/fr/` when applicable)
