# Contributing to Visum

Thank you for your interest in contributing to **Visum** ([github.com/human-in-command/visum](https://github.com/human-in-command/visum)).

Start with **[docs/guides/VISION.md](../docs/guides/VISION.md)**: its six principles settle design choices.

For AI agents working in this repository, see **[AGENTS.md](../AGENTS.md)**.

## Organization Guide & Tracking

Visum follows the [Human in Command contribution guide](https://github.com/human-in-command/.github/blob/main/CONTRIBUTING.md), the [AI contribution policy](https://github.com/human-in-command/.github/blob/main/AI_POLICY.md), and the [Code of Conduct](CODE_OF_CONDUCT.md), and inherits issue and pull request templates from [`human-in-command/.github`](https://github.com/human-in-command/.github):

- **Work tracking**: bugs, features, and tasks live in [GitHub Issues](https://github.com/human-in-command/visum/issues).
- **Pull request titles & commits**: write commit messages in English referencing the issue (`#N: short summary`), and link pull requests with `Closes #N`. Pull request titles are checked by CI (`tools/release_notes.py`) and become the squash commit on `main` and the source of GitHub Release notes: use `feat: <summary> (#N)`, `fix: <summary> (#N)`, or `perf: <summary> (#N)`, add `!` (`feat!:`, `fix!:`, `perf!:`) plus a `## Breaking` section in the PR description for breaking changes, and `refactor:`, `docs:`, `ci:`, `chore:`, or `test:` when no issue number is needed. CI sets the matching type label (`feature`, `fix`, `perf`, `breaking`, `docs`, `internal`).
- **Compatibility**: [Semantic Versioning](https://semver.org/). From `1.0`, a rename or removal on the public surface is a breaking change for a new major version, and ships atomically with callers, docs, and tests.
- **Security**: never report unfixed vulnerabilities in public issues or pull requests; see [SECURITY.md](SECURITY.md).

**Want to take an issue?** Check first that nobody is assigned to it: we assign ourselves to the issues we work on. Then comment on it, and we will assign it to you for 14 days. Tell us if you need more time; otherwise we free it for someone else.

You can also open a pull request directly on an issue nobody is assigned to. In that case, you take the risk that someone else is working on it at the same time, and the person assigned goes first.

## Quick Development Setup

1. Clone the repository and check **Go 1.24+**. The repository tools (leak gate, release notes) also use `python3`; Visum itself does not.

   ```bash
   go version
   python3 --version
   ```

2. Install the leak-gate `pre-push` hook once per clone:

   ```bash
   python3 tools/leak_gate.py install-hook
   ```

   The same hook then checks the form of what you changed (`tools/form_check.py`: function limits when `golangci-lint` is installed, file length, `os` in `internal/core`).

3. Run the checks of Go CI (pure offline unit tests: no credentials, network, or local database required):

   ```bash
   gofmt -l .                       # must print nothing
   go vet ./...
   golangci-lint run
   CGO_ENABLED=0 go test ./...
   go test -race ./...              # the race detector needs cgo
   ```

## Pull Request Checklist

External contributors open a pull request from a fork targeting `main`. `main` is protected: it needs a pull request and passing required checks (`Go CI` runs the commands above), and merges are squash or rebase only. The pull request template lists what to fill in.

**Draft or ready?** Open your pull request as a draft while you are still working on it: we may comment, but we will not merge it. When it is finished, click "Ready for review". Only you decide that, never a maintainer. We then review it, and merge it or tell you what is missing.

Before opening a pull request, verify:

1. Formatting, `go vet`, `golangci-lint` and the offline unit tests pass (`go test ./...`).
2. No dependency was added to `go.mod` without its license checked and recorded in `NOTICE`; the binary still builds with `CGO_ENABLED=0`.
3. Any SQLite schema change adds a new numbered migration (`N + 1`) in `internal/store/` (see `schema.go`) without editing released migrations, and updates the schema tests.
4. Any new `error.code` is registered in `locales/errors.json` and documented the same way in `docs/reference/ERRORS.md`.
5. `python3 tools/leak_gate.py check` passes on the diff, and `python3 tools/leak_gate.py text` passes on your issue/PR title and body.
6. The pull request title follows the normalized format (with a `## Breaking` section when `!` is used), behavioral changes are documented in `README.md` and `docs/` as appropriate, and your contribution is compatible with the [GNU AGPL-3.0](../LICENSE) license.
