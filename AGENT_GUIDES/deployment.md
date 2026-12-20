# Deployment: Generic Installation, Schedulers, and Upgrades

Generic ways to install, schedule, run, back up, and upgrade Visum on any host (Linux, macOS, Windows, or Docker). Host-specific paths, active timers, and operator preferences belong in `AGENT.local.md`, never here.

Owner onboarding walkthrough: [docs/guides/INSTALL.md](../docs/guides/INSTALL.md) and [docs/guides/GETTING_STARTED.md](../docs/guides/GETTING_STARTED.md). Per-OS internals (paths, ACLs, locks, limitations): [docs/reference/PLATFORMS.md](../docs/reference/PLATFORMS.md). Wake-up modes (`notes`, `command`, `bridge`): [docs/guides/TRIGGERS.md](../docs/guides/TRIGGERS.md).

## Ways to Install the `visum` CLI

| Method | Prerequisites | How |
|---|---|---|
| **From a Git checkout** | Python 3.12+ | Symlink `bin/visum` to `~/.local/bin/visum` (Linux/macOS, with `~/.local/bin` in `PATH`), or add `bin/` to user `PATH` on Windows (`bin/visum.cmd` runs `py -3.12 -m visum`). Also runnable directly via `python3 -m visum`. |
| **Package install (`uv` / `pipx`)** | Python 3.12+ | `uv tool install "git+https://github.com/human-in-command/visum.git"` or `pipx install visum-*.whl` (after verifying `SHA256SUMS.txt`). |
| **Standalone binary** | Zero Python | Download `visum-linux-x86_64`, `visum-macos-arm64`, or `visum-windows-x86_64.exe` from [GitHub Releases](https://github.com/human-in-command/visum/releases), verify `SHA256SUMS.txt`, and run `./visum --version`. Use `./visum watch --interval 300` for OS-independent polling. |
| **Docker (GHCR)** | Docker | Multi-arch (`linux/amd64`, `linux/arm64`), non-root `visum` user (uid `1000`), volumes `/config` (`XDG_CONFIG_HOME`) and `/data` (`XDG_STATE_HOME`). Pre-create host directories before mounting so they belong to your user, not `root`: `mkdir -p ~/.config/visum ~/.local/state/visum`. |

## Runtime Checkout: Run the Published State Only

When Visum runs from a Git checkout, the launcher and the schedulers must point to a **runtime checkout**: a clone used only to run Visum, never to develop it. It follows the published state (the latest version tag, or `origin/main`), and moves only when the maintainer decides, after CI passed on the exact commit it moves to. A package install (`uv` / `pipx`), a release binary, or a Docker image plays the same role: upgrade it on the same decision.

- **Development happens elsewhere**: in separate clones or worktrees, never in the runtime checkout. A local merge or an uncommitted edit must never reach the running installation; changes reach it only through pull requests merged on GitHub.
- **Keep it clean**: no local edits, no local branches with extra commits, no untracked files. The update refuses a dirty tree and any move that is not a fast-forward.
- **Pull, never push**: the host pulls the update (a command run by the maintainer, or a scheduled job the owner enabled); CI never deploys to a host.
- **Choose what to follow**: version tags (`vX.Y.Z`, the default) for a stable installation, or `origin/main` (`--main`) to follow every merged pull request.

Set it up once:

```sh
git clone https://github.com/human-in-command/visum.git <runtime-dir>
git -C <runtime-dir> checkout --detach "$(git -C <runtime-dir> tag --list 'v*' --sort=-v:refname | head -n 1)"   # or stay on main
ln -s <runtime-dir>/bin/visum ~/.local/bin/visum    # Linux/macOS; on Windows add <runtime-dir>\bin to PATH
```

Update it with `tools/update_runtime.py` (standard library, `git` and an authenticated `gh`; read access is enough):

```sh
python3 <runtime-dir>/tools/update_runtime.py --dry-run   # fetch, pick the target, check CI, say what it would do
python3 <runtime-dir>/tools/update_runtime.py             # latest vX.Y.Z tag
python3 <runtime-dir>/tools/update_runtime.py --main      # origin/main instead
```

### Standalone binary mode (`--binary`)

```sh
python3 tools/update_runtime.py --binary --dry-run   # latest release: CI verdict, artifact, planned steps; writes nothing
python3 tools/update_runtime.py --binary             # latest release, default path ~/.local/bin/visum (%LOCALAPPDATA%\visum\visum.exe on Windows)
python3 tools/update_runtime.py --binary --tag vX.Y.Z [--install-path PATH]
python3 tools/update_runtime.py --binary --main      # build ./cmd/visum from a clean checkout already at origin/main
```

Same discipline as the checkout mode: CI must be green on the exact commit (`gh api`); the platform's artifact (`visum-linux-x86_64`, `visum-linux-arm64`, `visum-macos-arm64`, `visum-macos-x86_64`, `visum-windows-x86_64.exe`) is downloaded with `SHA256SUMS.txt` and its SHA-256 is checked strictly (a missing entry, a malformed line or a mismatch refuses the update before anything is replaced). Then `visum backup` (installed binary), collection passes kept out when a runtime checkout holds the lock files, the new binary staged next to the old one (mode `0755`), the old one kept as `<name>.previous`, one atomic `os.replace`, and `visum state`. A failure after the backup or the swap says how to go back. `bin/visum` and `bin/visum.cmd` still run the Python code until the launcher switch (#490).

Checkout mode: it stops on any doubt and reports what it did:

1. refuses local changes in the runtime checkout;
2. `git fetch --tags origin`, then picks the target (latest `vX.Y.Z` tag, or `origin/main` with `--main`);
3. does nothing when the target is the current revision or behind it, refuses a target that is not a fast-forward;
4. checks through the GitHub API that CI passed on that exact commit (every non-ignored check run completed and successful, skipped or neutral, with at least one success; no failing or pending commit status), and refuses otherwise. The update depends only on checks that test the code: non-code check runs listed in `--ignore-check` (`deploy`, the GitHub Pages deployment, by default) are ignored. Pass `--ignore-check ''` to require every check run, or repeat/comma-separate `--ignore-check NAME` to customize the list. `.github/workflows/pages.yml` runs only when `site/**` or the workflow changes (so many commits on `main` carry no `deploy` check at all, which neither this script nor the `protect-main` ruleset needs), retries the deployment once after 30 seconds (the job is green if either attempt succeeds), and queues deployments (`cancel-in-progress: false`) so close merges on `main` do not cancel an in-flight deploy;
5. `visum backup`, then keeps collection passes out while the code moves (Linux and macOS): a pass that starts waits for the end, one already running is left to finish, 90 seconds at most (`--wait SECONDS`), after which nothing moves and the update is to be run again. Then `git merge --ff-only <target>`, then `visum state` (pending schema migrations apply);
6. reports the old and the new revision (`--json` for a machine-readable report).

Exit status: `0` updated or nothing to do, `1` refused, `2` a step failed (the report says which). By default it runs this checkout's own code for `visum backup` and `visum state`; `--visum '<command>'` replaces it. As with any scheduler, a scheduled update job is enabled only after the owner confirms.

## Paths and Environment Overrides

Everything stateful lives outside the repository, under user-profile directories (`0700` dirs, `0600` files on Linux/macOS; user-SID NTFS ACLs on Windows):

| Data | Linux and macOS | Windows | Env override |
|---|---|---|---|
| Config (`assistant.ini`, no secrets) | `~/.config/assistant/` | `%APPDATA%\assistant\` | `ASSISTANT_CONF` |
| SQLite DB (`assistant.db`, includes `secret` table), locks, `sauvegardes/`, `pieces/` | `~/.local/state/assistant/` | `%LOCALAPPDATA%\assistant\` | `ASSISTANT_DB`, `ASSISTANT_PIECES` |
| Write audit log (`ecritures.log`) | `~/.local/state/m365/` | `%LOCALAPPDATA%\m365\` | `ASSISTANT_ECRITURES_LOG` |
| Optional semantic search (`venv`, model) | `~/.local/share/assistant/` | not supported | — |

Environment variables always take precedence over `[base] chemin` in `assistant.ini` and over platform defaults.

## Background Schedulers

Native schedulers run three jobs: `visum collect` every 5 minutes (mail, calendar, indexing), `visum collect --teams` every minute (Teams chats and notes chat), and `visum backup` once a day. Working hours (weekdays 08:00–20:00 local time) and overlap locks are enforced in code. **No installer activates anything**: always confirm with the owner before enabling timers.

### Linux (systemd user units in `deploy/linux-systemd/`)

The unit files under `deploy/linux-systemd/` invoke `%h/.local/bin/visum` (place your launcher symlink, `pipx`/`uv` shim, or release binary there first):

```sh
sh deploy/linux-systemd/installer.sh
```

`deploy/linux-systemd/installer.sh` copies `assistant-collecte.{service,timer}`, `assistant-teams.{service,timer}`, and `assistant-sauvegarde.{service,timer}` into `~/.config/systemd/user/` and runs `systemctl --user daemon-reload` without enabling them.

Enable, inspect, and stop (only after owner confirmation):

```sh
systemctl --user enable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer
systemctl --user list-timers 'assistant-*'
journalctl --user -u assistant-collecte.service -n 50
systemctl --user disable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer
```

### macOS (`launchd` in `deploy/macos/`)

Runs the standalone `visum` binary (no Python): the installer takes the first executable one among `~/.local/bin/visum`, `/usr/local/bin/visum`, `/opt/homebrew/bin/visum` and `PATH`:

```sh
sh deploy/macos/installer.sh   # or VISUM_BIN=/path/to/visum sh deploy/macos/installer.sh
```

Creates secured folders (`0700`) and installs three LaunchAgents in `~/Library/LaunchAgents/` (`local.assistant.collecte`, `local.assistant.teams`, `local.assistant.sauvegarde`), logging stderr to `~/.local/state/assistant/journaux/`. Enable and stop with:

```sh
launchctl bootstrap "gui/$(id -u)" ~/Library/LaunchAgents/local.assistant.collecte.plist
launchctl bootout "gui/$(id -u)/local.assistant.collecte"
```

### Windows (Task Scheduler in `deploy/windows/`)

Runs the standalone `visum.exe` (no Python; `-Visum PATH`, `VISUM_BIN`, or `%LOCALAPPDATA%\visum\visum.exe` by default):

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File deploy\windows\installer.ps1
```

Finds `visum.exe`, creates secured folders with user-SID NTFS ACLs, and registers disabled tasks under `\Assistant\` (`collecte`, `teams`, `sauvegarde`). Enable with `Enable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte` (same for `teams`, `sauvegarde`).

## Initial Account Setup Sequence

Recommended order on a fresh machine (see [docs/guides/INSTALL.md](../docs/guides/INSTALL.md) for owner-prompt markers):

1. Run the platform installer (creates secured folders without enabling timers).
2. Create `assistant.ini` (spaces, accounts, `[notification] mode = notes | command | bridge`; never put secrets in `assistant.ini`).
3. Store connector app settings in SQLite via `visum connection --settings` (hidden stdin → `secret` table).
4. Authenticate via `visum connection` (owner completes sign-in in their browser), then verify with `visum connection --state` and `visum state`.
5. Seed existing messages without waking on history: `visum collection seed`, then `visum collect`.
6. Enable schedulers only once the owner confirms.

## Backups and Upgrades

- **Backup**: `visum backup` creates a consistent SQLite snapshot in mode `0600` (keeps the last 5 copies, plus the first one of each of the last 7 days). Because the database holds connector tokens (`secret` table), treat every backup like a password file.
- **Upgrade**:
  1. Read the [GitHub Releases](https://github.com/human-in-command/visum/releases) notes from your installed version up, checking for CLI or config changes.
  2. **Runtime checkout**: run `python3 tools/update_runtime.py` (see [Runtime Checkout](#runtime-checkout-run-the-published-state-only)); it performs steps 3 to 5 itself, only on a CI-green fast-forward.
  3. Otherwise run `visum backup`.
  4. Update the wheel, standalone binary, or Docker image (by hand, a checkout is updated only with `git fetch` and `git merge --ff-only <tag or origin/main>`, after checking CI on that commit).
  5. Run `visum state` — pending schema migrations in `assistant/noyau/schema.py` apply once automatically on first open.
  6. If scheduler unit templates changed, re-run the platform installer (`sh deploy/linux-systemd/installer.sh`, etc.) and reload.

## Rules for Agents

- Always explain what an installer or scheduler script does and get owner approval before running or enabling it.
- Never print, copy into the repository, or paste secrets, `assistant.db`, or backups into logs or public text.
- Never delete a database to "fix" an upgrade: restore from the backup and report the error.
- Never edit, commit, or develop in the runtime checkout: work in a separate clone or worktree, and let the update script move the runtime checkout.
- For throwaway experiments, use `visum demo` or `--db` pointing to a temporary directory.
