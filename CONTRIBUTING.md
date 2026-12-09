# Contributing to Visum

Thank you for your interest in contributing to **Visum** ([github.com/human-in-command/visum](https://github.com/human-in-command/visum)).

Start with **[VISION.md](VISION.md)**: its six principles settle design choices.

For architecture boundaries, coding conventions, pure unit testing, SQLite migrations, connectors, and leak-gate rules (shared by human and AI contributors alike), read **[AGENTS.md](AGENTS.md)** and the topic guides in **[AGENT_GUIDES/](AGENT_GUIDES/)**.

## Organization Guide & Tracking

Visum follows the [Human in Command contribution guide](https://github.com/human-in-command/.github/blob/main/CONTRIBUTING.md), the [AI contribution policy](https://github.com/human-in-command/.github/blob/main/AI_POLICY.md), and the [Code of Conduct](CODE_OF_CONDUCT.md), and inherits issue and pull request templates from [`human-in-command/.github`](https://github.com/human-in-command/.github):

- **Work tracking**: bugs, features, and tasks live in [GitHub Issues](https://github.com/human-in-command/visum/issues).
- **Pull request titles & commits**: write commit messages in English referencing the issue (`#N: short summary`), and link pull requests with `Closes #N`. Pull request titles are checked by CI (`tools/release_notes.py`) and become the squash commit on `main` and the source of GitHub Release notes: use `feat: <summary> (#N)`, `fix: <summary> (#N)`, or `perf: <summary> (#N)`, add `!` (`feat!:`, `fix!:`, `perf!:`) plus a `## Breaking` section in the PR description for breaking changes, and `refactor:`, `docs:`, `ci:`, `chore:`, or `test:` when no issue number is needed. CI sets the matching type label (`feature`, `fix`, `perf`, `breaking`, `docs`, `internal`).
- **Pre-1.0 policy**: no compatibility aliases — renames ship atomically with callers, docs, and tests.
- **Security**: never report unfixed vulnerabilities in public issues or pull requests; see [SECURITY.md](SECURITY.md) and [AGENT_GUIDES/security.md](AGENT_GUIDES/security.md).

## Quick Development Setup

1. Clone the repository and check **Python 3.12+**:

   ```bash
   python3 --version
   ```

2. Install the leak-gate `pre-push` hook once per clone:

   ```bash
   python3 tools/leak_gate.py install-hook
   ```

3. Run the offline pure unit test suite (no credentials, network, or local database required):

   ```bash
   HOME="$(mktemp -d)" ASSISTANT_CONF=/nonexistent/visum.ini python3 -m unittest discover -s tests -q
   ```

   On Windows:

   ```powershell
   py -3.12 -m unittest discover -s tests -q
   ```

## Topic Guides

| Topic | Guide |
|---|---|
| Architecture, stdlib-only core, i18n, error codes, migrations, and pure unit tests | [AGENT_GUIDES/engineering.md](AGENT_GUIDES/engineering.md) |
| Issue tracking, commit style, worktrees, and `tools/leak_gate.py` (`check`, `text`) | [AGENT_GUIDES/development-workflow.md](AGENT_GUIDES/development-workflow.md) |
| Adding or modifying a connector (M365, Gmail, IMAP, Slack, etc.) | [AGENT_GUIDES/connectors.md](AGENT_GUIDES/connectors.md) |
| Generic installation, schedulers, and upgrades | [AGENT_GUIDES/deployment.md](AGENT_GUIDES/deployment.md) |
| Versioning, release notes, and releases | [AGENT_GUIDES/release.md](AGENT_GUIDES/release.md) |
| Guardrails, sensitive areas, and private vulnerability reporting | [AGENT_GUIDES/security.md](AGENT_GUIDES/security.md) |

## Pull Request Checklist

External contributors open a pull request from a fork targeting `main` (agent batches use a branch in the repository with the same pull request flow; see [AGENT_GUIDES/development-workflow.md](AGENT_GUIDES/development-workflow.md)). `main` is protected: it needs a pull request and the passing `Fast CI (ubuntu-latest, Python 3.12)` check, and merges are squash or rebase only. The pull request template lists what to fill in. Before opening a pull request, verify:

1. The offline pure unit test suite passes completely (`python3 -m unittest discover -s tests -q`).
2. No mandatory third-party runtime dependencies were added to `assistant/`.
3. Any SQLite schema change adds a new numbered migration (`N + 1`) in `assistant/noyau/schema.py` without editing released migrations, and updates `tests/test_schema.py`.
4. Any new `error.code` is registered in `assistant/erreurs.py` and `docs/ERRORS.md` is regenerated (`python3 -m assistant.erreurs > docs/ERRORS.md`).
5. `python3 tools/leak_gate.py check` passes on the diff, and `python3 tools/leak_gate.py text` passes on your issue/PR title and body.
6. The pull request title follows the normalized format (with a `## Breaking` section when `!` is used), behavioral changes are documented in `README.md` and `docs/` as appropriate, and your contribution is compatible with the [GNU AGPL-3.0](LICENSE) license.
