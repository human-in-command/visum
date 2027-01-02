# Release: Versions, Release Notes, Tags, Binaries, and Container Image

How changes are recorded, how a version is cut, and what the GitHub Actions release pipeline builds and publishes.

## Versioning

- [Semantic Versioning](https://semver.org/) (`MAJOR.MINOR.PATCH`). From `1.0`, only a major bump may break the CLI, the JSON surface, or the configuration; the `0.x` line had no such promise ([ADR 0001](../docs/adr/0001-pre-1-0-no-compat-aliases.md)).
- **From `1.0`**, a rename or removal on the public surface waits for a new major version. It ships atomically with all callers, docs, tests, and a breaking pull request (`feat!:` / `fix!:` / `perf!:` title and a `## Breaking` migration section in its description).
- The static binaries (`visum --version`), GitHub Release, and GHCR Docker image share one version carried by the Git tag `v<version>`, injected at build time with `-ldflags "-X main.version=…"`.

## Test and Stable Cycle

Two release channels share the same pipeline (`.github/workflows/release.yml`):

- **Test (`vX.Y.Z-rc.N`)**: cut from the green release branch as soon as a batch is ready (see [Release Branches](#release-branches)). GitHub marks it a Pre-release and the container image is pushed as `:rc` only (never `:latest` or `:X.Y`). The source carries no release number (the pipeline injects the tag); the Git tag uses SemVer (`vX.Y.Z-rc.N`).
- **Stable (`vX.Y.Z`)**: proposed as soon as the test version is tried, checked and trusted, with no minimum wait and no weekly limit. It ships with the owner's agreement. The GitHub release notes and `changelog.json` cover everything since the previous stable. Upgrading from a test version to the matching stable loses no data. Every [agent trial](agent-trials.md) has passed on the test version (an urgent fix plays fewer: see that guide), and their table is part of the request to publish.

### Release Branches

`main` always carries the next version. Each minor version has one short-lived branch, `release/X.Y` (without `v`):

- It is cut from green `main` when the version is frozen for its first test version. The test versions, the stable `vX.Y.0` and any urgent `vX.Y.Z+1` are tagged on it, while `main` moves on. `release/1.5` is the exception: it was cut at the commit of `v1.5.0`.
- A fix lands on `main` first, then reaches the release branch through a short pull request that targets `release/X.Y`, with the same title form and the same checks. Never push a cherry-pick directly: the release notes and `changelog.json` only see merged pull requests.
- The branch is deleted once `vX.(Y+1).0` is published. Its tags stay.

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

1. If new SQLite migrations were added in `internal/store/` since the previous release, test the upgrade on a copy of a populated database first.
2. For the first test version of a minor, cut `release/X.Y` from green `main` and push it. Then update that branch, create the tag `v<version>` on it, and push the tag (respecting any publication window defined in `AGENT.local.md`):

   ```bash
   git fetch origin
   git push origin origin/main:refs/heads/release/X.Y   # first test version of X.Y only
   git fetch origin && git tag v<version> origin/release/X.Y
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

## MCP Registry Entry

- `deploy/mcp-registry/server.json` is the entry of the [official MCP registry](https://registry.modelcontextprotocol.io). It holds no package: it points to the [MCP section of the install guide](../docs/guides/INSTALL.md#connect-an-mcp-client-optional), because a new user must connect an account from a terminal first.
- `.github/workflows/mcp-registry.yml` is started by hand, never by a tag. Without `publish` it validates the entry; with `publish`, from `main` only, it publishes it. It signs in through GitHub Actions (OIDC), with no stored secret.
- A published version cannot be changed: to change the entry, raise its `version` first. It does not have to follow every Visum release.
