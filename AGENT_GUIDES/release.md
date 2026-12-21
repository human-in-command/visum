# Release: Versions, Release Notes, Tags, Binaries, and Container Image

How changes are recorded, how a version is cut, and what the GitHub Actions release pipeline builds and publishes.

## Versioning

- [Semantic Versioning](https://semver.org/) (`MAJOR.MINOR.PATCH`). From `1.0`, only a major bump may break the CLI, the JSON surface, or the configuration; the `0.x` line had no such promise ([ADR 0001](../docs/adr/0001-pre-1-0-no-compat-aliases.md)).
- **From `1.0`**, a rename or removal on the public surface waits for a new major version. It ships atomically with all callers, docs, tests, and a breaking pull request (`feat!:` / `fix!:` / `perf!:` title and a `## Breaking` migration section in its description).
- The static binaries (`visum --version`), GitHub Release, and GHCR Docker image share one version carried by the Git tag `v<version>`, injected at build time with `-ldflags "-X main.version=…"`.

## Test and Stable Cycle

Two release channels share the same pipeline (`.github/workflows/release.yml`):

- **Test (`vX.Y.Z-rc.N`)**: cut from green `main` as soon as a batch is ready. GitHub marks it a Pre-release and the container image is pushed as `:rc` only (never `:latest` or `:X.Y`). The default version in `cmd/visum/main.go` is aligned with it (and `cmd/visum/main_test.go`); the Git tag uses SemVer (`vX.Y.Z-rc.N`).
- **Stable (`vX.Y.Z`)**: at most one per week, after at least three days of real use without a serious problem (an urgent `vX.Y.Z+1` may ship sooner for a severe bug). The GitHub release notes and `changelog.json` cover everything since the previous stable. Upgrading from a test version to the matching stable loses no data.

### Milestones and Notifications

- **GitHub milestones**: one per stable version (`X.Y.Z`, without `v` or `-rc`), set on each closed issue as soon as its pull request merges (on the pull request itself when there is no issue), and moved if the issue is deferred.
- **Contributor notifications**: external human contributors only (neither bots nor maintainers); one message per version and per subject, posted after verifying the release is live online.
  - Test: `This is in the test version [vX.Y.Z-rc.N](<release-url>), if you want to try it now. It will be in the stable version X.Y.Z.` (for `-rc.2` and later, only to people concerned by the change).
  - Stable: `This is now available in [vX.Y.Z](<release-url>). Thank you for your help.`
- **Definition of done**: an issue is done when its milestone is set; a version is done when the people concerned have been notified and its milestone is closed.

## Release Notes and `changelog.json`

Release history lives in [GitHub Releases](https://github.com/human-in-command/visum/releases), generated from merged pull requests rather than a hand-edited changelog file.

- **Pull request titles are the source**: CI validates every pull request with `tools/release_notes.py check-pr` (`feat: … (#N)`, `fix: … (#N)`, `perf: … (#N)`, `feat!:` / `fix!:` / `perf!:` with a `## Breaking` section, or `refactor:` / `docs:` / `ci:` / `chore:` / `test:`) and sets the matching label (`feature`, `fix`, `perf`, `breaking`, `docs`, `internal`). See [workflow](workflow.md#branch-pull-request-and-ci-trunk-based).
- **GitHub Release notes**: `.github/release.yml` groups merged pull requests since the previous tag by label (`Breaking Changes`, `Features`, `Fixes`, `Performance`, `Documentation`, `Maintenance`, `Other Changes`) with each pull request link and the `compare/vA...vB` link. The workflow generates the notes with the GitHub API (`POST /repos/<owner>/<repo>/releases/generate-notes`) using the previous stable tag computed in `changelog.json`, so a test release and the following stable each cover everything since the previous stable (`tools/release_notes.py` already ignores `-rc` tags when picking `previous`).
- **Machine-readable `changelog.json`**: at release time, `tools/release_notes.py build` produces `changelog.json` (`version`, `previous`, `date`, `compare_url`, and per pull request: `number`, `type`, `breaking`, `issue`, `title`, `url`, plus `breaking_note` when present) and attaches it to the GitHub Release alongside `SHA256SUMS.txt`.
- **Nothing is committed to `main` at release time**: tagging triggers the workflow without writing back to the protected `main` branch.

## Cutting a Release (Maintainers)

1. Bump the version in `cmd/visum/main.go` and `cmd/visum/main_test.go` on a branch, open a pull request (`chore: release <version>`), wait for the required checks to pass, and merge it on GitHub. If new SQLite migrations were added in `internal/store/`, test the upgrade on a copy of a populated database before merging.
2. Pull the updated `main`, create the tag `v<version>`, and push the tag (respecting any publication window defined in `AGENT.local.md`):

   ```bash
   git fetch origin && git switch main && git merge --ff-only origin/main
   git tag v<version>
   git push origin v<version>
   ```

3. Pushing `v*` triggers the CI workflows and `.github/workflows/release.yml`, which:
   - builds the five static Go binaries with `CGO_ENABLED=0` (`visum-linux-x86_64`, `visum-linux-arm64`, `visum-macos-arm64`, `visum-macos-x86_64`, `visum-windows-x86_64.exe`) and smoke-tests them;
   - builds `changelog.json` with `tools/release_notes.py`, generates `SHA256SUMS.txt` over the artifacts, generates the release notes with the GitHub API since the previous stable, and publishes the GitHub Release with `changelog.json` attached;
   - builds `Dockerfile` for `linux/amd64` and `linux/arm64` and pushes `ghcr.io/human-in-command/visum` tagged with `<version>`, `<major>.<minor>`, and `latest` for a stable, or `rc` only for a test version.
4. Upgrade local or deployed instances as described in [deployment](deployment.md#backups-and-upgrades).

## Dry-Run Builds and Immutability

- To test the full release pipeline (including `changelog.json` generation) without publishing a GitHub Release or pushing a container image, trigger `.github/workflows/release.yml` manually via `workflow_dispatch`.
- Never move or rewrite a published tag or release: fix forward with a new patch version (withdrawing a release is reserved for verified privacy or security incidents).
