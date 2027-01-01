# Deployment: Updating a Running Installation

How the maintainer updates a running installation, and the rules an agent follows on a host. Host-specific paths, active timers, and operator preferences belong in `AGENT.local.md`, never here.

| To know | Read |
|---|---|
| Install (binary, Docker, source), set up the accounts, schedule, upgrade | [Install guide](../docs/guides/INSTALL.md), then [Getting started](../docs/guides/GETTING_STARTED.md) |
| Paths, file protection, schedulers and limits of each system | [Platforms](../docs/reference/PLATFORMS.md) |
| How the agent is woken up | [Triggers](../docs/guides/TRIGGERS.md) |

## Runtime Checkout: Run the Published State Only

The installed binary and the schedulers follow the published state (the latest version tag, or `origin/main`) and move only when the maintainer decides, after CI passed on the exact commit.

- **Development happens elsewhere**: in separate clones or worktrees. A local merge or an uncommitted edit must never reach the running installation; changes reach it only through pull requests merged on GitHub.
- **Pull, never push**: the host pulls the update (a command run by the maintainer, or a scheduled job the owner enabled); CI never deploys to a host.
- **Choose what to follow**: release versions (the default) for a stable installation, or `origin/main` (`--main`, built from a clean checkout) to follow every merged pull request.

### Standalone binary update (`--binary`)

`tools/update_runtime.py` is a maintainer tool: it needs `python3` and an authenticated `gh` (read access is enough).

```sh
python3 tools/update_runtime.py --binary --dry-run   # latest release: CI verdict, artifact, planned steps; writes nothing
python3 tools/update_runtime.py --binary             # latest release, default path ~/.local/bin/visum (%LOCALAPPDATA%\visum\visum.exe on Windows)
python3 tools/update_runtime.py --binary --tag vX.Y.Z [--install-path PATH]
python3 tools/update_runtime.py --binary --main      # build ./cmd/visum from a clean checkout already at origin/main
```

CI must be green on the exact commit (`gh api`); the platform's artifact (`visum-linux-x86_64`, `visum-linux-arm64`, `visum-macos-arm64`, `visum-macos-x86_64`, `visum-windows-x86_64.exe`) is downloaded with `SHA256SUMS.txt` and its SHA-256 is checked strictly (a missing entry, a malformed line or a mismatch refuses the update before anything is replaced). Then `visum backup` (installed binary), collection passes kept out when a runtime checkout holds the lock files, the new binary staged next to the old one (mode `0755`), the old one kept as `<name>.previous`, one atomic replace, a `visum config migrate` dry run (a configuration file with former names stops here: the owner converts it), and `visum state`. Going back to 1.x is refused, before anything is replaced, while the configuration file holds no former name (1.x would ignore its safeguards, with no more than a warning): put the copy kept by `config migrate --write` back first. A failure after the backup or the swap says how to go back. Exit status: `0` updated or nothing to do, `1` refused, `2` a step failed. As with any scheduler, a scheduled update job is enabled only after the owner confirms.

## Backups and Upgrades

- **Backup**: `visum backup` creates a consistent SQLite snapshot in mode `0600` (keeps the last 5 copies, plus the first one of each of the last 7 days). Because the database holds connector tokens (`secret` table), treat every backup like a password file.
- **Upgrade**:
  1. Read the [GitHub Releases](https://github.com/human-in-command/visum/releases) notes from your installed version up, checking for CLI or config changes.
  2. Run `visum backup` (`tools/update_runtime.py --binary` does steps 2 to 4 itself, only on a CI-green commit).
  3. Replace the binary (verify `SHA256SUMS.txt`) or pull the Docker image.
  4. Coming from 1.x, convert the configuration file first: `visum config migrate`, then `--write`. Run `visum state` — pending schema migrations in `internal/store/` apply once automatically on first open.
  5. If scheduler unit templates changed, re-run the platform installer (`sh deploy/linux-systemd/installer.sh`, etc.) and reload.

## Rules for Agents

- Always explain what an installer or scheduler script does and get owner approval before running or enabling it.
- Never print, copy into the repository, or paste secrets, `assistant.db`, or backups into logs or public text.
- Never delete a database to "fix" an upgrade: restore from the backup and report the error.
- Never edit, commit, or develop in the runtime checkout: work in a separate clone or worktree, and let the update script move the runtime checkout.
- For throwaway experiments, use `visum demo` or `--db` pointing to a temporary directory.
