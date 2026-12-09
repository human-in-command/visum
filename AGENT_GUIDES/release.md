# Release: Versions, Release Notes, Tags, Binaries, and Container Image

How changes are recorded, how a version is cut, and what the GitHub Actions release pipeline builds and publishes.

## Versioning

- [Semantic Versioning](https://semver.org/) (`MAJOR.MINOR.PATCH`). While Visum is `0.x`, a minor bump (`0.x.0`) may change the CLI or behavior; a patch bump (`0.x.y`) does not.
- **Pre-1.0 policy** ([ADR 0001](../docs/adr/0001-pre-1-0-no-compat-aliases.md)): no compatibility aliases. A rename or removal ships atomically with all callers, docs, tests, and a breaking pull request (`feat!:` / `fix!:` / `perf!:` title and a `## Breaking` migration section in its description).
- The Python package (`pyproject.toml` `version`, exposed by `visum --version`), standalone binaries, GitHub Release, and GHCR Docker image share one version carried by the Git tag `v<version>`.

## Release Notes and `changelog.json`

Release history lives in [GitHub Releases](https://github.com/human-in-command/visum/releases), generated from merged pull requests rather than a hand-edited changelog file.

- **Pull request titles are the source**: CI validates every pull request with `tools/release_notes.py check-pr` (`feat: … (#N)`, `fix: … (#N)`, `perf: … (#N)`, `feat!:` / `fix!:` / `perf!:` with a `## Breaking` section, or `refactor:` / `docs:` / `ci:` / `chore:` / `test:`) and sets the matching label (`feature`, `fix`, `perf`, `breaking`, `docs`, `internal`). See [development-workflow](development-workflow.md#branch-pull-request-and-ci-trunk-based).
- **GitHub Release notes**: `.github/release.yml` groups merged pull requests since the previous tag by label (`Breaking Changes`, `Features`, `Fixes`, `Performance`, `Documentation`, `Maintenance`, `Other Changes`) with each pull request link and the `compare/vA...vB` link.
- **Machine-readable `changelog.json`**: at release time, `tools/release_notes.py build` produces `changelog.json` (`version`, `previous`, `date`, `compare_url`, and per pull request: `number`, `type`, `breaking`, `issue`, `title`, `url`, plus `breaking_note` when present) and attaches it to the GitHub Release alongside `SHA256SUMS.txt`.
- **Nothing is committed to `main` at release time**: tagging triggers the workflow without writing back to the protected `main` branch.

## Cutting a Release (maintainers)

1. Bump `version` in `pyproject.toml` on a branch, open a pull request (`chore: release <version>`), wait for `Fast CI (ubuntu-latest, Python 3.12)` to pass, and merge it on GitHub. If new SQLite migrations were added in `assistant/noyau/schema.py`, test the upgrade on a copy of a populated database before merging.
2. Pull the updated `main`, create the tag `v<version>`, and push the tag (respecting any publication window defined in `AGENT.local.md`):

   ```bash
   git fetch origin && git switch main && git merge --ff-only origin/main
   git tag v<version>
   git push origin v<version>
   ```

3. Pushing `v*` triggers two workflows automatically:
   - `.github/workflows/ci.yml`: fast Ubuntu CI plus the 3-OS `release-matrix` (`ubuntu-latest`, `macos-latest`, `windows-latest`, Python 3.12).
   - `.github/workflows/release.yml`:
     1. **`build-wheel`**: runs the offline unit test suite in an isolated `HOME`, builds wheel and sdist (`python -m build`), and smoke-tests the built wheel in a clean virtual environment.
     2. **`build-binaries`**: builds single-file PyInstaller standalone binaries (`visum-linux-x86_64`, `visum-macos-arm64`, `visum-windows-x86_64.exe`) bundling `assistant/locales` and `tzdata`, and smoke-tests each with zero Python required.
     3. **`publish-release`**: builds `changelog.json` with `tools/release_notes.py`, generates `SHA256SUMS.txt` over all artifacts, and publishes the GitHub Release with generated release notes (`.github/release.yml`) and `changelog.json` attached.
     4. **`docker-ghcr`**: builds `Dockerfile` for `linux/amd64` and `linux/arm64` and pushes `ghcr.io/human-in-command/visum` tagged with `<version>`, `<major>.<minor>`, and `latest`.
4. Upgrade local or deployed instances as described in [deployment](deployment.md#backups-and-upgrades).

## Dry-Run Builds and Immutability

- To test the full release pipeline (including `changelog.json` generation) without publishing a GitHub Release or pushing a container image, trigger `.github/workflows/release.yml` manually via `workflow_dispatch`.
- Never move or rewrite a published tag or release: fix forward with a new patch version (withdrawing a release is reserved for verified privacy or security incidents).
