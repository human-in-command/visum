# Release: Versions, CHANGELOG, Tags, Binaries, and Container Image

How changes are recorded, how a version is cut, and what the GitHub Actions release pipeline builds and publishes.

## Versioning

- [Semantic Versioning](https://semver.org/) (`MAJOR.MINOR.PATCH`). While Visum is `0.x`, a minor bump (`0.x.0`) may change the CLI or behavior; a patch bump (`0.x.y`) does not.
- **Pre-1.0 policy**: no compatibility aliases. A rename or removal ships atomically with all callers, docs, tests, and a `CHANGELOG.md` entry.
- The Python package (`pyproject.toml` `version`, exposed by `visum --version`), standalone binaries, GitHub Release, and GHCR Docker image share one version carried by the Git tag `v<version>`.

## CHANGELOG

- Every user-visible, CLI, schema, guardrail, or breaking change adds an entry under `## Unreleased` in [CHANGELOG.md](../CHANGELOG.md), using [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) sections (`Added`, `Changed`, `Fixed`, `Removed`, and `Breaking` when applicable).
- Describe what changes for the user or calling script and name the command, flag, error code, or config key involved. Cite public GitHub issues (`#N`) when relevant; never include private tracker IDs, hosts, or personal data.
- Pure refactors, test-only additions, and internal contributor docs need no entry unless they affect users.

## Cutting a Release (maintainers)

1. Start from up-to-date local `main` with all checks green:
   - `python3 -m compileall -q visum assistant tests tools`
   - `HOME="$(mktemp -d)" ASSISTANT_CONF=/nonexistent/visum.ini python3 -m unittest discover -s tests -q`
   - `python3 tools/leak_gate.py check`
   - If new SQLite migrations were added in `assistant/noyau/schema.py`, test the upgrade on a copy of a populated database.
2. Bump `version` in `pyproject.toml`.
3. In [CHANGELOG.md](../CHANGELOG.md), move the `## Unreleased` entries under `## <version>` and open a fresh `## Unreleased` section above it.
4. Commit the version bump and CHANGELOG update on `main`, create the tag `v<version>`, and push the commit and tag (respecting any publication window defined in `AGENT.local.md`):

   ```bash
   git tag v<version>
   git push origin main v<version>
   ```

5. Pushing `v*` triggers two workflows automatically:
   - `.github/workflows/ci.yml`: fast Ubuntu CI plus the 3-OS `release-matrix` (`ubuntu-latest`, `macos-latest`, `windows-latest`, Python 3.12).
   - `.github/workflows/release.yml`:
     1. **`build-wheel`**: runs the offline unit test suite in an isolated `HOME`, builds wheel and sdist (`python -m build`), and smoke-tests the built wheel in a clean virtual environment.
     2. **`build-binaries`**: builds single-file PyInstaller standalone binaries (`visum-linux-x86_64`, `visum-macos-arm64`, `visum-windows-x86_64.exe`) bundling `assistant/locales` and `tzdata`, and smoke-tests each with zero Python required.
     3. **`publish-release`**: generates `SHA256SUMS.txt` over all artifacts and publishes the GitHub Release with generated release notes.
     4. **`docker-ghcr`**: builds `Dockerfile` for `linux/amd64` and `linux/arm64` and pushes `ghcr.io/human-in-command/visum` tagged with `<version>`, `<major>.<minor>`, and `latest`.
6. Upgrade local or deployed instances as described in [deployment](deployment.md#backups-and-upgrades).

## Dry-Run Builds and Immutability

- To test the full release pipeline without publishing a GitHub Release or pushing a container image, trigger `.github/workflows/release.yml` manually via `workflow_dispatch`.
- Never move or rewrite a published tag or release: fix forward with a new patch version (withdrawing a release is reserved for verified privacy or security incidents).
