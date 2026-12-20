# Testing: Pure Offline Unit Tests

All repository tests use Python's standard `unittest` under `tests/`.

- **Pure offline tests only**: tests must never make live network requests or depend on any real user account, token, config file, or personal database.
- **Never run live tests against an owner's accounts** (even read-only) outside agreed routines without explicit permission.
- **Synthetic fixtures only**: use clearly fictitious names, `@example.com` / `@exemple.test` emails, and synthetic IDs. Never copy real names or message excerpts into test data.
- **Negative guardrail tests**: every new guardrail, policy rule, or connector must include negative tests proving invalid or unconfirmed actions are refused with exit code `3` (or `6` for stale state).

### Parity scenarios: one module per lot

Two port PRs must never edit `tools/parity/scenarios.py` at the same place. A lot puts its parity scenarios (and
their seed helpers) in its own module of `tools/parity/scenarios_lots/`, named after its issue (`i583.py` for #583), exporting a `SCENARIOS` tuple built
from the shared blocks of `tools/parity/scenario_blocks.py` (`from ..scenario_blocks import Scenario, _write, …` —
never from `scenarios.py`, which would be a circular import). `scenarios.py` gathers these modules in a stable
order (sorted by file name) and inserts their scenarios at the head of `_EPIC_3`; an underscore prefix excludes a
file and an empty folder is fine. Existing scenarios stay in `scenarios.py`: no move, no change of order.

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
