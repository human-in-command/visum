<!--
Title format (checked by CI; becomes the squash commit on main and feeds GitHub Release notes):
  feat: <summary> (#N)              fix: <summary> (#N)         perf: <summary> (#N)
  feat!|fix!|perf!: <summary> (#N)  (breaking: add a ## Breaking section below)
  refactor: <summary>               docs: <summary>             ci: <summary>
  chore: <summary>                  test: <summary>             (issue number optional)
-->

## Summary

<!-- What does this change do, and why? Note any deviation from the issue. -->

Closes #

<!-- If this is a breaking change (`feat!:` / `fix!:`), add a `## Breaking` section explaining what callers must do. -->

## Verification

- [ ] CI is green: the required check `Go CI (ubuntu-latest)` (PR title check, leak gate, Go formatting/lint, Go and tools unit tests, binary smoke test) passed on this pull request. Agent batches are not tested locally; CI is the test run.
- [ ] The `pre-push` leak gate ran on the push, and `python3 tools/leak_gate.py text` passed on this title and body.
- [ ] Other checks run, with what you observed: ___

## Checklist

- [ ] The pull request title follows the normalized format (`feat:`/`fix:`/`perf:` with `(#N)`, or `refactor:`/`docs:`/`ci:`/`chore:`/`test:`).
- [ ] Breaking change? The title uses `!` (`feat!:`/`fix!:`/`perf!:`), a `## Breaking` section above explains what callers must do, and no compatibility alias was added.
- [ ] Docs are updated when behavior changes.
- [ ] AI or agent tools used (if any): ___. A human reviews and understands the change (see [AI_POLICY.md](https://github.com/human-in-command/.github/blob/main/AI_POLICY.md)).
- [ ] No secrets, tokens, machine paths or personal data in code, tests, commits or this description.
- [ ] An agent never merges its own pull request.
