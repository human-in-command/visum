# Deployment: Generic Installation, Schedulers, and Upgrades

Generic ways to install, schedule, run, back up, and upgrade Visum on any host (Linux, macOS, Windows, or Docker). Host-specific paths, active timers, and operator preferences belong in `AGENT.local.md`, never here.

Owner onboarding walkthrough: [docs/guides/INSTALL.md](../docs/guides/INSTALL.md) and [docs/guides/GETTING_STARTED.md](../docs/guides/GETTING_STARTED.md). Per-OS internals (paths, ACLs, locks, limitations): [docs/reference/PLATFORMS.md](../docs/reference/PLATFORMS.md). Wake-up modes (`notes`, `command`, `bridge`): [docs/guides/TRIGGERS.md](../docs/guides/TRIGGERS.md).

## Ways to Install the `visum` CLI

| Method | Prerequisites | How |
|---|---|---|
| **Release binary** | None | Download `visum-linux-x86_64`, `visum-linux-arm64`, `visum-macos-arm64`, `visum-macos-x86_64`, or `visum-windows-x86_64.exe` from [GitHub Releases](https://github.com/human-in-command/visum/releases), verify `SHA256SUMS.txt`, and put it in `PATH` as `visum` (`visum.exe`). Use `visum watch --interval 300` for OS-independent polling. |
| **Docker (GHCR)** | Docker | Multi-arch (`linux/amd64`, `linux/arm64`), static binary, non-root `visum` user (uid `1000`), volumes `/config` (`XDG_CONFIG_HOME`) and `/data` (`XDG_STATE_HOME`). Pre-create host directories before mounting so they belong to your user, not `root`: `mkdir -p ~/.config/visum ~/.local/state/visum`. |
| **From source** | Go 1.24+, `git` | `CGO_ENABLED=0 go build -o ~/.local/bin/visum ./cmd/visum` |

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

CI must be green on the exact commit (`gh api`); the platform's artifact (`visum-linux-x86_64`, `visum-linux-arm64`, `visum-macos-arm64`, `visum-macos-x86_64`, `visum-windows-x86_64.exe`) is downloaded with `SHA256SUMS.txt` and its SHA-256 is checked strictly (a missing entry, a malformed line or a mismatch refuses the update before anything is replaced). Then `visum backup` (installed binary), collection passes kept out when a runtime checkout holds the lock files, the new binary staged next to the old one (mode `0755`), the old one kept as `<name>.previous`, one atomic replace, and `visum state`. A failure after the backup or the swap says how to go back. Exit status: `0` updated or nothing to do, `1` refused, `2` a step failed. As with any scheduler, a scheduled update job is enabled only after the owner confirms.

## Paths and Environment Overrides

Everything stateful lives outside the repository, under user-profile directories (`0700` dirs, `0600` files on Linux/macOS; user-SID NTFS ACLs on Windows):

| Data | Linux and macOS | Windows | Env override |
|---|---|---|---|
| Config (`assistant.ini`, no secrets) | `~/.config/assistant/` | `%APPDATA%\assistant\` | `ASSISTANT_CONF` |
| SQLite DB (`assistant.db`, includes `secret` table), locks, `sauvegardes/`, `pieces/` | `~/.local/state/assistant/` | `%LOCALAPPDATA%\assistant\` | `ASSISTANT_DB`, `ASSISTANT_PIECES` |
| Write audit log (`ecritures.log`) | beside the database (in its folder), or `~/.local/state/m365/` when the database is the default one | beside the database (in its folder), or `%LOCALAPPDATA%\m365\` when the database is the default one | `ASSISTANT_ECRITURES_LOG` |
| Optional semantic search (ONNX Runtime, model) | `~/.local/share/assistant/` | `.local\share\assistant\` under the user profile | — |

Environment variables always take precedence over `[base] chemin` in `assistant.ini` and over platform defaults.

The write journal (`ecritures.log`) follows the database in use: `ASSISTANT_ECRITURES_LOG` when set; otherwise, when the database actually used is the default one of the system, the historical default journal (Linux/macOS: `~/.local/state/m365/ecritures.log`; Windows: `%LOCALAPPDATA%\m365\ecritures.log`) is kept; otherwise the journal sits beside the database (in its folder).

## Background Schedulers

Native schedulers run four jobs: `visum collect` every 5 minutes (mail, calendar, indexing), `visum collect --teams` every minute (Teams chats and notes chat), `visum backup` once a day, and `visum health --notify` every 15 minutes (the dead-man's switch: it alerts the owner when collection stopped or degraded, even if no pass ran). Working hours (weekdays 08:00–20:00 local time) and overlap locks are enforced in code. **No installer activates anything**: always confirm with the owner before enabling timers.

### Linux (systemd user units in `deploy/linux-systemd/`)

The unit files under `deploy/linux-systemd/` invoke `%h/.local/bin/visum` (place the release binary or a symlink to it there first):

```sh
sh deploy/linux-systemd/installer.sh
```

`deploy/linux-systemd/installer.sh` copies `assistant-collecte.{service,timer}`, `assistant-teams.{service,timer}`, `assistant-sauvegarde.{service,timer}`, and `assistant-sante.{service,timer}` into `~/.config/systemd/user/` and runs `systemctl --user daemon-reload` without enabling them.

Enable, inspect, and stop (only after owner confirmation):

```sh
systemctl --user enable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer assistant-sante.timer
systemctl --user list-timers 'assistant-*'
journalctl --user -u assistant-collecte.service -n 50
systemctl --user disable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer assistant-sante.timer
```

### macOS (`launchd` in `deploy/macos/`)

The installer takes the first executable one among `~/.local/bin/visum`, `/usr/local/bin/visum`, `/opt/homebrew/bin/visum` and `PATH`:

```sh
sh deploy/macos/installer.sh   # or VISUM_BIN=/path/to/visum sh deploy/macos/installer.sh
```

Creates secured folders (`0700`) and installs four LaunchAgents in `~/Library/LaunchAgents/` (`local.assistant.collecte`, `local.assistant.teams`, `local.assistant.sauvegarde`, `local.assistant.sante`, the last one every 15 min), logging stderr to `~/.local/state/assistant/journaux/`. Enable and stop with:

```sh
launchctl bootstrap "gui/$(id -u)" ~/Library/LaunchAgents/local.assistant.collecte.plist
launchctl bootout "gui/$(id -u)/local.assistant.collecte"
```

### Windows (Task Scheduler in `deploy/windows/`)

Runs `visum.exe` (`-Visum PATH`, `VISUM_BIN`, or `%LOCALAPPDATA%\visum\visum.exe` by default):

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File deploy\windows\installer.ps1
```

Finds `visum.exe`, creates secured folders with user-SID NTFS ACLs, and registers disabled tasks under `\Assistant\` (`collecte`, `teams`, `sauvegarde`, `sante`: `health --notify` every 15 min). Enable with `Enable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte` (same for `teams`, `sauvegarde`, `sante`).

## Initial Account Setup Sequence

Recommended order on a fresh machine (see [docs/guides/INSTALL.md](../docs/guides/INSTALL.md) for owner-prompt markers):

1. Run the platform installer (creates secured folders without enabling timers).
2. Create `assistant.ini` (spaces, accounts, `[notification] mode = command | bridge | notes | none` (`notes` for Microsoft 365 only); never put secrets in `assistant.ini`).
3. Store connector app settings in SQLite via `visum connection --settings` (hidden stdin → `secret` table).
4. Authenticate via `visum connection` (owner completes sign-in in their browser), then verify with `visum connection --state` and `visum state`.
5. Seed existing messages without waking on history: `visum collection seed`, then `visum collect`.
6. Enable schedulers only once the owner confirms.

## Backups and Upgrades

- **Backup**: `visum backup` creates a consistent SQLite snapshot in mode `0600` (keeps the last 5 copies, plus the first one of each of the last 7 days). Because the database holds connector tokens (`secret` table), treat every backup like a password file.
- **Upgrade**:
  1. Read the [GitHub Releases](https://github.com/human-in-command/visum/releases) notes from your installed version up, checking for CLI or config changes.
  2. Run `visum backup` (`tools/update_runtime.py --binary` does steps 2 to 4 itself, only on a CI-green commit).
  3. Replace the binary (verify `SHA256SUMS.txt`) or pull the Docker image.
  4. Run `visum state` — pending schema migrations in `internal/store/` apply once automatically on first open.
  5. If scheduler unit templates changed, re-run the platform installer (`sh deploy/linux-systemd/installer.sh`, etc.) and reload.

## Rules for Agents

- Always explain what an installer or scheduler script does and get owner approval before running or enabling it.
- Never print, copy into the repository, or paste secrets, `assistant.db`, or backups into logs or public text.
- Never delete a database to "fix" an upgrade: restore from the backup and report the error.
- Never edit, commit, or develop in the runtime checkout: work in a separate clone or worktree, and let the update script move the runtime checkout.
- For throwaway experiments, use `visum demo` or `--db` pointing to a temporary directory.
