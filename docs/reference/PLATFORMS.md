> 🇫🇷 [Version française](../fr/PLATEFORMES.md)

# Visum on Linux, macOS, and Windows

> One codebase. Linux (primary workstation): systemd user units and XDG paths. macOS: same paths as Linux, scheduling via `launchd`. Windows: paths under `%APPDATA%` and `%LOCALAPPDATA%`, `LockFileEx` file locks, NTFS ACLs, Task Scheduler. Every system runs the same native `visum` binary.
> Implementation: `internal/platform/` and `internal/core/platform_pure.go`.

## Paths by operating system

| What | Linux and macOS | Windows |
|---|---|---|
| Configuration (`assistant.ini`, no secrets) | `~/.config/assistant/` | `%APPDATA%\assistant\` |
| Old Microsoft 365 files (`app.env`, `token.json`): moved into the database at the first command, renamed `*.migre` | `~/.config/m365/` | `%APPDATA%\m365\` |
| Database `assistant.db` (connector tokens and settings included), locks `*.lock`, `sauvegardes/`, `pieces/` | `~/.local/state/assistant/` | `%LOCALAPPDATA%\assistant\` |
| Write audit log `ecritures.log` | beside the database (in its folder), or `~/.local/state/m365/` when the database is the default one | beside the database (in its folder), or `%LOCALAPPDATA%\m365\` when the database is the default one |
| Scheduler logs | systemd journal (Linux), `~/.local/state/assistant/journaux/` (macOS) | none (see Limitations) |
| Semantic search (ONNX Runtime, models) | `~/.local/share/assistant/` | `.local\share\assistant\` under the user profile |

Environment variables always take precedence: `ASSISTANT_CONF` (config file), `ASSISTANT_DB` (database), `ASSISTANT_ECRITURES_LOG`, `ASSISTANT_PIECES`. Next comes `[database] path` in `assistant.ini`, then the table default.

The write journal (`ecritures.log`) follows the database in use: `ASSISTANT_ECRITURES_LOG` when set; otherwise it stays at its historical default path when the database is the default one, and otherwise sits beside the database (in its folder).

On Windows, in `assistant.ini`, a literal `%` must be doubled (`%%`), and environment variables (`%LOCALAPPDATA%`) are **not** expanded. Write an absolute path, or leave the option unset to use the default.

## File protection

- **Linux, macOS**: database, token, backups, locks, and attachments are mode `600`; directories are mode `700`. `visum state` warns if the database is readable by others.
- **Windows**: `chmod` does not protect files. `installer.ps1` applies an NTFS ACL **restricted to the current user** on the four directories (config and state, `assistant` and `m365`): inheritance stripped, full control granted solely to the user's SID, inherited by everything created inside (`icacls <dir> /inheritance:r /grant:r "*<SID>:(OI)(CI)F" /T`).
  `visum state` re-reads those ACLs (`icacls`) and warns if another account has access or inheritance is still enabled (`base.protection`: `acl réservée au titulaire` or `acl à revoir`).
  Intended consequence: `SYSTEM` and `Administrators` no longer have access (an administrator can still take ownership); a backup agent running as `SYSTEM` will not read these folders.
- **Attachments** (`visum mail … --attach`): files inside secret or state directories are always refused.
  Linux and macOS: `~/.config`, `~/.ssh`, `~/.gnupg`, `~/.local/state/m365*`, `~/.local/state/assistant` (macOS: case-insensitive, matching APFS). Windows: all of `AppData\Roaming` (equivalent of `~/.config`), `AppData\Local\assistant`, `AppData\Local\m365*`, `.config`, `.ssh`, `.gnupg`, case-insensitive.

## Installing the scheduler

Schedulers run `collect` every 5 minutes, `collect --teams` every minute, `backup` once a day, and `health --notify` every 15 minutes (it alerts when collection stopped). The active time window (weekdays, 8:00–20:00 local time) is enforced in code, and each pass acquires a lock so two passes never overlap. No installer **activates** anything: activation is decided with the account holder.

### Linux (systemd user units)

`deploy/linux-systemd/installer.sh` installs the user units, then enable them with:

```sh
systemctl --user enable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer assistant-sante.timer
```

User timers stop when the last session closes. On a server without a permanently open session, run `loginctl enable-linger <user>` (the installer only prints this note). The backup timer is `Persistent=true`: a backup missed while the machine was off runs at the next start.

The health check (`assistant-sante.timer`, every 15 min, `Persistent=true`) runs `visum health --notify`. The collection and Teams services name it in `OnFailure=`, so the check runs at once after a failed pass; it alerts only if a verdict is degraded. The installer copies the units and enables nothing, as for the others.

Inspect and stop:

```sh
systemctl --user list-timers 'assistant-*'
journalctl --user -u assistant-collecte.service -n 50
systemctl --user disable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer assistant-sante.timer
```

### macOS (`launchd`)

Prerequisite: the `visum` binary (`~/.local/bin/visum`, `/usr/local/bin/visum`, `/opt/homebrew/bin/visum`, or in `PATH`).

```sh
sh deploy/macos/installer.sh                 # or VISUM_BIN=/path/to/visum sh deploy/macos/installer.sh
```

It creates `~/.config/assistant`, `~/.config/m365`, `~/.local/state/assistant/journaux`, and `~/.local/state/m365` with mode `700`, then installs four LaunchAgents into `~/Library/LaunchAgents` that run the chosen binary:

| Agent | Command | Interval |
|---|---|---|
| `local.assistant.collecte` | `collect` | every 5 min (`StartInterval` 300) |
| `local.assistant.teams` | `collect --teams` | every minute (`StartInterval` 60) |
| `local.assistant.sauvegarde` | `backup` | daily at 12:30 local time |
| `local.assistant.sante` | `health --notify` | every 15 min (`StartInterval` 900) |

Low priority (`Nice` 15, `LowPriorityIO`, `ProcessType` Background), matching the systemd units. Standard output is discarded; standard error goes to `~/.local/state/assistant/journaux/<agent>.log`.

Enable and stop:

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.assistant.collecte.plist   # same for teams, sauvegarde, sante
launchctl bootout gui/$(id -u)/local.assistant.collecte
```

### Windows (Task Scheduler)

Prerequisite: the release binary, by default at `%LOCALAPPDATA%\visum\visum.exe`.

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File deploy\windows\installer.ps1
```

It:
1. finds `visum.exe` (`-Visum C:\…\visum.exe`, `VISUM_BIN`, the default path, then `PATH`);
2. creates `%APPDATA%\assistant`, `%APPDATA%\m365`, `%LOCALAPPDATA%\assistant`, `%LOCALAPPDATA%\m365` and applies the ACL;
3. creates, **disabled** when new, the tasks under `\Assistant\` in Task Scheduler:

| Task | Command | Interval | Max duration |
|---|---|---|---|
| `\Assistant\collecte` | `collect` | every 5 min | 8 min |
| `\Assistant\teams` | `collect --teams` | every minute | 3 min |
| `\Assistant\sauvegarde` | `backup` | daily at 12:30 (runs on catch-up if off) | 30 min |
| `\Assistant\sante` | `health --notify` | every 15 min (runs on catch-up if off) | 2 min |

They run `visum.exe …` (a console window may flash), low priority, single instance, and only while the user is logged in. Enable and stop:

```powershell
Enable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte     # same for teams, sauvegarde, sante
Disable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte
```

The installer is re-runnable: it reapplies ACLs and recreates the tasks. An enabled task stays enabled, a new or disabled one stays disabled; a customised action (wrapper script) is replaced, with a warning.

## Connecting to Microsoft 365

1. Run `visum connection --settings` and type `TENANT_ID=…` and `CLIENT_ID=…` (obtained through a secure channel; input is hidden), then an empty line. They are stored in the database, never in a file.
2. Run `visum connection`: prints a URL (`https://microsoft.com/devicelogin`) and a code to enter in a browser with the account holder's account; waits up to 15 minutes and stores the token in the database.
3. Run `visum connection --state`: validity, expiration, granted scopes, and the names of the stored settings (reads the database, no network call; a connection the provider refused to renew is told as such, with the command to log in again).

Sign-in requests a **fixed** list of scopes (`internal/connectors/m365/signin.go`): the renewal scopes plus `Calendars.ReadWrite` and `Mail.ReadWrite`, nothing more (corporate tenants often disable user consent: any scope outside admin consent blocks sign-in). The [`mail`, `calendar` and `chat` keys](../guides/INSTALL.md#choosing-what-visum-may-do-mail-calendar-chat) of an account narrow that list. Access tokens, refresh tokens, and device codes are never printed or returned; a Microsoft refusal returns its `AADSTS…` code and message.
The token refreshes automatically afterward; if it expires permanently or Microsoft refuses it, run `visum connection --connector m365`.

Recommended order: installer (secured folders) → `assistant.ini` → `connection --settings` → `connection` → `state` (scopes, file protection) → enable scheduling.

## Separate-user isolation (optional)

Opt-in mode where Visum runs under a dedicated OS user and the agent talks to it only through a local Unix socket (`visum serve`, no network port). Full setup and verification: [docs/guides/INSTALL.md](../guides/INSTALL.md#separate-user-isolation-optional); hardened Linux templates in `deploy/linux-systemd-separate-user/`.

- **Linux**: systemd socket activation (`visum.socket` creates the `0660` socket, `visum.service` runs the sandboxed daemon as the `visum` user). The server logs one audit line per request with the peer uid (`journalctl -u visum.service`).
- **macOS**: no launchd socket activation in Visum — a LaunchDaemon runs `visum serve --socket PATH` as the `visum` user in a directory owned by that user, group-shared with the agent users, not group-writable. The peer uid is **not** logged on macOS (`uid ?`).
- **Windows**: not available (no Unix-domain socket mode).

## Limitations

- **Semantic search**: not available on Intel Macs (no pinned ONNX Runtime build for them); exact-word search remains.
- **Windows logs**: the output of scheduled tasks is not kept. Failed passes remain visible in the database via `visum collection state` and `visum state` (`recent_failures`).
- **Windows session**: tasks only run while the user is logged in (same as a macOS user LaunchAgent).
- **Windows token under `%APPDATA%`**: with an enterprise roaming profile, this folder syncs to the domain server; on a standalone or non-roaming Azure AD machine, nothing leaves the host.
- **Windows redirected `AppData`**: attachment-blocked directories are checked under `%USERPROFILE%`; redirection outside the profile is not covered.
- **macOS**: `StartInterval` does not replay passes missed during sleep (the next pass catches up); a missed daily backup runs on wake, not if the Mac was powered off. Error logs (`journaux/*.log`) do not rotate automatically. macOS displays a "Background Items Added" notification on activation.
- **Without a control bridge**: set `[notification] mode = command` (with `detach = 1`) in `assistant.ini`, or `none`; `notes` only with a Microsoft 365 account.

## Verification status across platforms

Development and CI run on Linux (pure unit tests with simulated systems). The release workflow also builds the macOS and Windows binaries. Items to verify on a real macOS / Windows machine:

- **macOS**: `installer.sh` (`plutil -lint`, `launchctl bootstrap`), the four LaunchAgents (intervals, `Nice`, error logs), `collect` under `launchd`.
- **Windows**:
  - `installer.ps1` under Windows PowerShell 5.1 (unbounded repetition without `-RepetitionDuration`);
  - SID-based ACL creation and read-back in `visum state` (`icacls` output under OEM code page, `AzureAD\name` accounts);
  - file locking across concurrent passes (`collect --teams` concurrency and blocking lock during token refresh);
  - accented characters in the console, and the scheduled tasks;
  - re-running `icacls /inheritance:r /grant:r "*<SID>:(OI)(CI)F" /T` over files already present (they must stay readable and writable by the account holder);
  - `visum search install`.
- **Both**: live `visum connection` against Microsoft (tested with a fake HTTP client).
