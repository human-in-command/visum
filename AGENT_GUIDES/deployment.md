# Deployment: Generic Installation, Schedulers, and Upgrades

Generic ways to install, schedule, run, back up, and upgrade Visum on any host (Linux, macOS, Windows, or Docker). Host-specific paths, active timers, and operator preferences belong in `AGENT.local.md`, never here.

Owner onboarding walkthrough: [INSTALL.md](../INSTALL.md) and [GETTING_STARTED.md](../GETTING_STARTED.md). Per-OS internals (paths, ACLs, locks, limitations): [docs/PLATFORMS.md](../docs/PLATFORMS.md). Wake-up modes (`notes`, `command`, `bridge`): [TRIGGERS.md](../TRIGGERS.md).

## Ways to Install the `visum` CLI

| Method | Prerequisites | How |
|---|---|---|
| **From a Git checkout** | Python 3.12+ | Symlink `bin/visum` to `~/.local/bin/visum` (Linux/macOS, with `~/.local/bin` in `PATH`), or add `bin/` to user `PATH` on Windows (`bin/visum.cmd` runs `py -3.12 -m visum`). Also runnable directly via `python3 -m visum`. |
| **Package install (`uv` / `pipx`)** | Python 3.12+ | `uv tool install "git+https://github.com/human-in-command/visum.git"` or `pipx install visum-*.whl` (after verifying `SHA256SUMS.txt`). |
| **Standalone binary** | Zero Python | Download `visum-linux-x86_64`, `visum-macos-arm64`, or `visum-windows-x86_64.exe` from [GitHub Releases](https://github.com/human-in-command/visum/releases), verify `SHA256SUMS.txt`, and run `./visum --version`. Use `./visum watch --interval 300` for OS-independent polling. |
| **Docker (GHCR)** | Docker | Multi-arch (`linux/amd64`, `linux/arm64`), non-root `visum` user (uid `1000`), volumes `/config` (`XDG_CONFIG_HOME`) and `/data` (`XDG_STATE_HOME`). Pre-create host directories before mounting so they belong to your user, not `root`: `mkdir -p ~/.config/visum ~/.local/state/visum`. |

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

### Linux (systemd user units in `systemd/`)

The unit files under `systemd/` invoke `%h/.local/bin/visum` (place your launcher symlink, `pipx`/`uv` shim, or release binary there first):

```sh
sh systemd/installer.sh
```

`systemd/installer.sh` copies `assistant-collecte.{service,timer}`, `assistant-teams.{service,timer}`, and `assistant-sauvegarde.{service,timer}` into `~/.config/systemd/user/` and runs `systemctl --user daemon-reload` without enabling them.

Enable, inspect, and stop (only after owner confirmation):

```sh
systemctl --user enable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer
systemctl --user list-timers 'assistant-*'
journalctl --user -u assistant-collecte.service -n 50
systemctl --user disable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer
```

### macOS (`launchd` in `plateforme/macos/`)

Requires Python 3.12+ (Homebrew or python.org; Apple's built-in Python 3.9 is rejected):

```sh
sh plateforme/macos/installer.sh   # or ASSISTANT_PYTHON=/path/to/python3.12 sh plateforme/macos/installer.sh
```

Creates secured folders (`0700`) and installs three LaunchAgents in `~/Library/LaunchAgents/` (`local.assistant.collecte`, `local.assistant.teams`, `local.assistant.sauvegarde`), logging stderr to `~/.local/state/assistant/journaux/`. Enable and stop with:

```sh
launchctl bootstrap "gui/$(id -u)" ~/Library/LaunchAgents/local.assistant.collecte.plist
launchctl bootout "gui/$(id -u)/local.assistant.collecte"
```

### Windows (Task Scheduler in `plateforme/windows/`)

Requires Python 3.12 with the `py` launcher:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File plateforme\windows\installer.ps1
```

Checks Python 3.12 and `tzdata`, creates secured folders with user-SID NTFS ACLs, and registers disabled tasks under `\Assistant\` (`collecte`, `teams`, `sauvegarde`). Enable with `Enable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte` (same for `teams`, `sauvegarde`).

## Initial Account Setup Sequence

Recommended order on a fresh machine (see [INSTALL.md](../INSTALL.md) for owner-prompt markers):

1. Run the platform installer (creates secured folders without enabling timers).
2. Create `assistant.ini` (spaces, accounts, `[notification] mode = notes | command | bridge`; never put secrets in `assistant.ini`).
3. Store connector app settings in SQLite via `visum connection --settings` (hidden stdin → `secret` table).
4. Authenticate via `visum connection` (owner completes sign-in in their browser), then verify with `visum connection --state` and `visum state`.
5. Seed existing messages without waking on history: `visum collection seed`, then `visum collect`.
6. Enable schedulers only once the owner confirms.

## Backups and Upgrades

- **Backup**: `visum backup` creates a consistent SQLite snapshot in mode `0600` (keeps 5 copies). Because the database holds connector tokens (`secret` table), treat every backup like a password file.
- **Upgrade**:
  1. Read [CHANGELOG.md](../CHANGELOG.md) from your installed version up, checking for CLI or config changes.
  2. Run `visum backup`.
  3. Update the checkout (`git pull --ff-only`), wheel, standalone binary, or Docker image.
  4. Run `visum state` — pending schema migrations in `assistant/noyau/schema.py` apply once automatically on first open.
  5. If scheduler unit templates changed, re-run the platform installer (`sh systemd/installer.sh`, etc.) and reload.

## Rules for Agents

- Always explain what an installer or scheduler script does and get owner approval before running or enabling it.
- Never print, copy into the repository, or paste secrets, `assistant.db`, or backups into logs or public text.
- Never delete a database to "fix" an upgrade: restore from the backup and report the error.
- For throwaway experiments, use `visum demo` or `--db` pointing to a temporary directory.
