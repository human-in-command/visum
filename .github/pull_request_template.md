## Summary

<!-- What does this change do, and why? Note any deviation from the issue. -->

Closes #

## Verification

- [ ] CI is green: the required check `Fast CI (ubuntu-latest, Python 3.12)` (unit suite, leak gate, CLI smoke test) passed on this pull request. Agent batches are not tested locally; CI is the test run.
- [ ] The `pre-push` leak gate ran on the push, and `python3 tools/leak_gate.py text` passed on this title and body.
- [ ] Other checks run, with what you observed: ___

## Checklist

- [ ] Docs are updated when behavior changes; proposed changelog line: ___ (maintainers edit `CHANGELOG.md`).
- [ ] Breaking change? It is listed under **Breaking** in the changelog, with the migration step. No compatibility alias was added.
- [ ] AI or agent tools used (if any): ___. A human reviews and understands the change (see [AI_POLICY.md](https://github.com/human-in-command/.github/blob/main/AI_POLICY.md)).
- [ ] No secrets, tokens, machine paths or personal data in code, tests, commits or this description.
- [ ] An agent never merges its own pull request.
