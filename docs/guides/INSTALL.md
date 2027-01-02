> 🇫🇷 [Version française](../fr/INSTALLER.md)

# Installing Visum (Linux, macOS and Windows)

> **Account holder: you don't need to read this — hand this folder to your agent.**

Step-by-step guide for you, the account holder's agent: you run the installation after reading `AGENTS.md` and `GETTING_STARTED.md`.
Visum is a single binary: there is no language runtime or package to install first. Allow about 20 minutes. No application secret is needed: it is a public client.

- What you do on your own: unmarked. What you ask the account holder: **→ ask the account holder**.
- Before installing software or running a script that requests permissions (downloaded binary, PowerShell script, scheduler): explain to the account holder what it does and get their confirmation first.

## 1. Get the binary

On your own, check first what is already installed (`visum --version`).
**Stop here before you download anything: → ask the account holder**, and wait for their answer. Tell them what you will download, from where, and where it goes on their machine. "Install Visum" is a request, not this answer: they do not know yet what it puts there.

Tell them in the same message what Visum will do for them:
- their messages are collected and kept on this machine;
- you prepare, they decide;
- nothing leaves without their yes, or a mandate: a permission they give for one kind of message, and can take back.

### One-line install (recommended)

The installer detects your system and processor, downloads the latest stable release and `SHA256SUMS.txt`, verifies the checksum before touching anything, installs the binary (`~/.local/bin/visum` on macOS and Linux; `%LOCALAPPDATA%\visum\visum.exe` on Windows), and adds that folder to your user `PATH`:

- **macOS and Linux**:
  ```sh
  curl -fsSL https://human-in-command.github.io/visum/install.sh | sh
  ```
- **Windows** (PowerShell):
  ```powershell
  irm https://human-in-command.github.io/visum/install.ps1 | iex
  ```

Open a new terminal afterwards and run `visum --version`. If you continue in the same shell without opening a new terminal (for example, as an agent), call `~/.local/bin/visum` (or `export PATH="$HOME/.local/bin:$PATH"`) on macOS and Linux, and `& "$env:LOCALAPPDATA\visum\visum.exe"` (or `$env:PATH = "$env:LOCALAPPDATA\visum;$env:PATH"`) in Windows PowerShell.

To uninstall (removes the binary and the `PATH` line added by the installer; never deletes your database, settings, or backups):
- **macOS and Linux**: `curl -fsSL https://human-in-command.github.io/visum/install.sh | sh -s -- --uninstall`
- **Windows** (PowerShell): `& ([scriptblock]::Create((irm https://human-in-command.github.io/visum/install.ps1))) -Uninstall`

### Manual install

Download the file for your system from the [latest GitHub Release](https://github.com/human-in-command/visum/releases/latest), with `SHA256SUMS.txt`:

| System | File |
|---|---|
| Linux x86_64 | `visum-linux-x86_64` |
| Linux arm64 | `visum-linux-arm64` |
| macOS, Apple Silicon | `visum-macos-arm64` |
| macOS, Intel | `visum-macos-x86_64` |
| Windows x86_64 | `visum-windows-x86_64.exe` |

Always check the checksum before running the file.

- **macOS and Linux**:
  ```bash
  sha256sum -c SHA256SUMS.txt --ignore-missing   # macOS: shasum -a 256 -c SHA256SUMS.txt --ignore-missing
  chmod +x visum-macos-arm64
  mkdir -p ~/.local/bin
  mv visum-macos-arm64 ~/.local/bin/visum
  ~/.local/bin/visum --version
  ```
  If `visum --version` alone answers "command not found", `~/.local/bin` is not in the `PATH` yet. Run the line for your system once, then open a new terminal:
  ```bash
  echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zprofile   # macOS (zsh)
  echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc     # Linux (bash)
  ```
- **Windows** (PowerShell): compare the hash with the line of `SHA256SUMS.txt`, then put the file where the scheduler installer looks for it and add that folder to the user `PATH`.
  ```powershell
  Get-FileHash .\visum-windows-x86_64.exe -Algorithm SHA256
  New-Item -ItemType Directory -Force "$env:LOCALAPPDATA\visum"
  Move-Item .\visum-windows-x86_64.exe "$env:LOCALAPPDATA\visum\visum.exe"
  # add the folder to the user PATH, once; no administrator right needed
  $dir = "$env:LOCALAPPDATA\visum"
  $path = [Environment]::GetEnvironmentVariable('Path', 'User')
  if (($path -split ';') -notcontains $dir) { [Environment]::SetEnvironmentVariable('Path', (@($path, $dir) -ne '' -join ';'), 'User') }
  visum --version   # in a new terminal
  ```

On Linux, the release file is dynamically linked against the system C library (`ldd` lists `libc.so.6`): the binary is built with `CGO_ENABLED=0`, but its optional semantic-search loader (`purego`) needs the dynamic loader. Distributions built on glibc (Debian, Ubuntu, Fedora, Arch…) have it, and nothing else is needed. On a musl system such as Alpine, use the Docker image.

The binaries are not code-signed yet. On macOS, if Gatekeeper blocks the file after checking its checksum: `xattr -d com.apple.quarantine ~/.local/bin/visum`. On Windows, SmartScreen may ask for confirmation ("More info" → "Run anyway").

Try it with invented data, no account needed: `visum demo`. Without a native scheduler, `visum watch --interval 300` polls in the foreground on any system.

Everything in this guide installs the default **single-user** mode: one OS user owns the binary, the database, and the tokens. To run Visum under its own OS user, with the agent talking to it only through a local socket, see [Separate-user isolation (optional)](#separate-user-isolation-optional) at the end of this guide.

Those links always point to the stable release. To try a test version (`-rc`) instead: download the binaries from the [GitHub Pre-releases](https://github.com/human-in-command/visum/releases) or pull `ghcr.io/human-in-command/visum:rc`.

The default language is English (set `VISUM_LANG=fr` or `[general] language = fr` for French). The timezone defaults to the system one; to enforce another, set `[general] timezone = Europe/Paris` (IANA name) in `assistant.ini`. The timezone database is built into the binary.

### Other ways to install

- **Docker (GHCR, `linux/amd64` and `linux/arm64`)**: a small image holding the binary, running as the non-root `visum` user (uid `1000`), with strict `0700` volumes `/config` (`XDG_CONFIG_HOME`) and `/data` (`XDG_STATE_HOME`):
  ```bash
  # create the folders first: if Docker creates them, they belong to root and Visum cannot write
  mkdir -p ~/.config/visum ~/.local/state/visum
  docker run --rm \
    -v ~/.config/visum:/config \
    -v ~/.local/state/visum:/data \
    ghcr.io/human-in-command/visum:latest --help
  ```
  The container writes to these folders as uid `1000`. On Linux, if your uid is not `1000` (`id -u`), either give the folders to uid `1000` (`sudo chown -R 1000:1000 ~/.config/visum ~/.local/state/visum`), or run the container as yourself with `--user "$(id -u):$(id -g)"`.
- **From source** (Go 1.24+ and `git`):
  ```bash
  git clone https://github.com/human-in-command/visum.git
  cd visum
  CGO_ENABLED=0 go build -o ~/.local/bin/visum ./cmd/visum
  ```
  A build with no version refuses a database that a published release already used, so that a program under development cannot migrate it. To move such an installation to source, check out a release tag and build with its version: `go build -ldflags "-X main.version=$(git describe --tags --exact-match)"`.

## 2. Get the guides and scheduler scripts

The binary is enough to run Visum. The agent guides and the native scheduler installers (`deploy/`) live in the repository: if the account holder has not already given you the folder, clone it or unpack the source archive of the same release into a stable folder (`~/visum`, `%USERPROFILE%\visum`), not a temporary downloads folder.

At its root: `AGENTS.md` (read first), `README.md`, `docs/guides/` (this file, `GETTING_STARTED.md`, `TRIGGERS.md`), `docs/reference/` (`GRAPH_GOTCHAS.md`, `PLATFORMS.md`), `deploy/` (native schedulers; Linux systemd units under `deploy/linux-systemd/`), `docs/fr/`.

## 3. App settings: the Microsoft application

Two values, **never shipped in the package**:
- `TENANT_ID`: the tenant identifier (Entra ID → Overview);
- `CLIENT_ID`: the application identifier (Entra ID → App registrations → the app → "Application (client) ID").

Read them in the Entra portal if you have access; otherwise **→ ask the account holder** to provide them (from the portal or from IT). No client secret: the app is a **public client** (device code flow).

Store them **in the database**, never in a file:

```
printf 'TENANT_ID=<to fill>\nCLIENT_ID=<to fill>\n' | visum connection --settings
```

- On a terminal, `visum connection --settings` alone asks for the lines with input hidden; finish with an empty line.
- The values land in the `secret` table of `assistant.db` (readable by the account holder only); no command prints them back: `visum connection --state` lists only the key names.
- `visum backup` copies them with the rest of the database: a backup is as sensitive as the database.
- An older install with `~/.config/m365/app.env` (Windows: `%APPDATA%\m365\app.env`): the first command moves it into the database and renames it `app.env.migre`; delete that copy once everything works.

## 4. Sign in: `visum connection`

```
visum connection
```

- **Device code** flow: the command prints a URL (`https://microsoft.com/devicelogin`) and a code.
  - **→ ask the account holder** to open the URL in their browser, enter the code, and sign in with their account. Give them the exact URL and code.
  - The command waits for approval (up to 15 minutes): run it so you can read its output while it waits.
- An `AADSTS…` error: see §9; you draft the IT ticket, the account holder sends it.
- Windows without `PATH` configured: `& "$env:LOCALAPPDATA\visum\visum.exe" connection`.
- The token is stored in the database (`secret` table, readable by the account holder only); it is never printed.
- Check granted permissions: `visum connection --state` (reads the database, no network call).
- The token refreshes automatically. A new sign-in is only needed if the tool reports it: run `visum connection --connector m365` (with no option, a valid token is only shown).

## 5. `assistant.ini`: configuration without a control bridge

On your own. File:
- Linux and macOS: `~/.config/assistant/assistant.ini`
- Windows: `%APPDATA%\assistant\assistant.ini`

Minimal content, to wake a headless agent CLI (the recommended mode; replace `my-agent -p` by your program, which takes the wake line as its last argument):

```ini
[notification]
mode = command
wakeup_command = my-agent -p
detach = 1
```

- Give the program of `wakeup_command` as an **absolute path** (`/home/you/.local/bin/my-agent -p`): under `launchd` and `systemd` the scheduled passes run with a minimal `PATH`.
- `detach = 1`: Visum starts the command without waiting, one agent at a time. Details in `visum help wake`; try the path with `visum wakeup test --dry-run`, then `visum wakeup test`.
- Other modes, and the reasons for this order: see `TRIGGERS.md`. Only a Microsoft 365 account has the Teams self-chat (`mode = notes`, with `notes_chats = 48:notes`); `mode = none` wakes nothing and leaves the wake-ups to be read on demand.
- No `[bridge]` section is needed outside `bridge` mode.
- Checkpoints (optional): 08:00, 13:00 and 17:00 on weekdays by default. To change them, or to give a personal space its own rhythm:

  ```ini
  [checkpoints]
  times = 08:00, 13:00, 17:00
  days = mon-fri
  weekly_report = fri 17:00
  weekly_review = fri 08:00

  [space.personal]
  checkpoint_times = 19:00
  checkpoint_days = mon-sun
  checkpoint_weekly_review = sun 19:00
  ```

  An account overrides its space the same way (`[account.<slug>] checkpoint_times = 12:30`). `visum checkpoint list` shows the result. The collection window stays `[collect] start_hour` / `end_hour` (per space: `start_hour`, `end_hour`, `working_days_only`).
- `visum setting list` shows each personal setting with its value, default and origin (no network).

## 6. First collection, then scheduling

### First collection

On your own.

```
visum collection seed
visum collect
visum state
```

- `collection seed`: marks existing messages as "already seen"; no wake is raised for history.
- `collect`: one pass (chats, notes chat, mail, calendar).
- `state`: token permissions, pass result, warnings.

Optional, to build the contact inventory (on your own): `visum collection history --days 120`, re-run with `--resume` until `finished: true` (read-only against Microsoft 365, no wakes).

### The notes-chat mandate

So you can reply to the account holder in their notes chat (tagged "🤖 Assistant"), the account holder grants the mandate **themselves**, on their own word:

1. **→ ask the account holder** to write in their notes chat something like "I authorize the assistant to reply to me here";
2. run `visum collect`, find the message ID (`visum to-handle`);
3. then: `visum mandate set --title "Notes chat" --channel-type notes --send auto --mark marked --approval "notes <id>"`.

Check exact options with `visum mandate set --help`, and verify the result with `visum mode show --channel-type notes`.

### Scheduling

Two passes: Teams every minute (`visum collect --teams`), mail and calendar every 5 minutes (`visum collect`), plus a daily backup and a health check every 15 minutes, which alerts when collection stopped. The active window (weekdays, 8:00–20:00 local time) is enforced in code; two passes never overlap. **No installer activates anything**: activation is decided with the account holder.

- Running the installer: **→ ask the account holder** first (explain what it creates below; on Windows, explain that PowerShell runs with `-ExecutionPolicy Bypass` for this single script and sets ACLs on their folders).
- Activating the schedule: **→ ask the account holder** when they are ready, then activate.
The installer can also be run before step 3: it creates and secures the folders; re-running it later re-secures them including contents.

- **Linux** (systemd user units): `sh deploy/linux-systemd/installer.sh` copies the units into `~/.config/systemd/user/` and enables nothing. The units run `~/.local/bin/visum`, so put the binary there first (the script warns if it is missing). Activate, once the account holder agrees: `systemctl --user enable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer assistant-sante.timer`; check with `systemctl --user list-timers`. The health timer runs `visum health --notify` every 15 minutes. On a server without a permanently open session, user timers stop at logout: **→ ask the account holder**, then `loginctl enable-linger <user>`.
- **macOS**: `sh deploy/macos/installer.sh` (or `VISUM_BIN=/path/to/visum sh deploy/macos/installer.sh`)
  - Picks the first executable `visum` among `~/.local/bin/visum`, `/usr/local/bin/visum`, `/opt/homebrew/bin/visum` and `PATH`; refuses a relative path (`VISUM_BIN` must start with `/`);
  - Creates `~/.config/assistant`, `~/.config/m365`, `~/.local/state/assistant/journaux`, and `~/.local/state/m365` (mode `700`);
  - Copies four agents into `~/Library/LaunchAgents/` (`local.assistant.collecte`, `local.assistant.teams`, `local.assistant.sauvegarde`, daily at 12:30, and `local.assistant.sante`, the health check, every 15 minutes), each running the chosen `visum` binary;
  - Does not load them. Activate: `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.assistant.collecte.plist` (same for `teams`, `sauvegarde`, `sante`); verify: `launchctl list | grep assistant`;
  - Pass error logs: `~/.local/state/assistant/journaux/<agent>.log`.
- **Windows**: `powershell -NoProfile -ExecutionPolicy Bypass -File deploy\windows\installer.ps1`, in the account holder's session (`-Visum C:\…\visum.exe` to pin the binary)
  - Finds `visum.exe` (`-Visum`, `VISUM_BIN`, `%LOCALAPPDATA%\visum\visum.exe`, then `PATH`);
  - Creates `%APPDATA%\assistant`, `%APPDATA%\m365`, `%LOCALAPPDATA%\assistant`, `%LOCALAPPDATA%\m365` and sets an ACL restricted to the account holder;
  - Creates, **disabled** when new, the tasks `\Assistant\collecte`, `\Assistant\teams`, `\Assistant\sauvegarde` (12:30), and `\Assistant\sante` (health check, every 15 minutes); they run `visum.exe …` (a console window may flash), only while logged in;
  - Activate: `Enable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte` (same for `teams`, `sauvegarde`, `sante`);
  - Re-runnable: reapplies ACLs and recreates the tasks; an enabled task stays enabled, a new or disabled one stays disabled; a customised action (wrapper script) is replaced, with a warning.
- Stop (on your own if the account holder asks or if there is a problem, while telling them): `launchctl bootout gui/$(id -u)/local.assistant.collecte` (same for the others) or `Disable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte`. `visum auto suspend` additionally cuts all automatic writes immediately.

## 7. Where files live

| What | Linux and macOS | Windows |
|---|---|---|
| Configuration | `~/.config/assistant/` | `%APPDATA%\assistant\` |
| Old Microsoft 365 files (`app.env`, `token.json`), moved into the database at the first command | `~/.config/m365/` | `%APPDATA%\m365\` |
| Database (app settings and tokens included), attachments, backups, logs | `~/.local/state/assistant/` | `%LOCALAPPDATA%\assistant\` |
| Write log (`ecritures.log`) | beside the database (in its folder), or `~/.local/state/m365/` when the database is the default one | beside the database (in its folder), or `%LOCALAPPDATA%\m365\` when the database is the default one |
| Scheduler logs | macOS: `~/.local/state/assistant/journaux/`; Linux: `journalctl --user -u assistant-collecte` (same for the other units) | none (`visum state`, `visum collection state`) |
| Semantic search (ONNX Runtime, model) | `~/.local/share/assistant/` | `.local\share\assistant\` under the user profile |

- Environment variables override these defaults: `ASSISTANT_CONF`, `ASSISTANT_DB`, `ASSISTANT_ECRITURES_LOG`, `ASSISTANT_PIECES`. On Windows, `assistant.ini` does not expand `%LOCALAPPDATA%`: write an absolute path or leave it unset.
- The write log (`ecritures.log`) follows the database in use: `ASSISTANT_ECRITURES_LOG` when set; otherwise it stays at its historical default path when the database is the default one, and otherwise sits beside the database (in its folder).
- Per-OS details and limitations: `docs/reference/PLATFORMS.md`.
- Everything is local and readable only by the account holder. The database holds professional personal data: never copy it into a repository or an online service.

## 8. Semantic search (optional)

- `visum search install` downloads ONNX Runtime and a small quantized model (about 120 MB for the model) and checks every file against a pinned SHA-256. It runs inside the `visum` binary: nothing else to install. `--dry-run` shows the plan first.
- Supported: Linux (x86_64, arm64), macOS on Apple Silicon, Windows. Not available on Intel Macs.
- Without it, everything works: exact-word search remains, and search and pre-flight report that semantic search is unavailable.
- **→ ask the account holder** before installing (it downloads files).

## 9. Microsoft permissions

### What is needed

- An **application registered in Entra**: public client, device code flow, no secret.
- The account holder listed among its **authorized users** (the app may be restricted to named users).
- **Admin consent** on the exact scope list requested by `visum connection`: `signInScopes` in `internal/connectors/m365/signin.go`, i.e. `defaultScopes` (read mail, chats, calendar, shared files, contacts, presence; write `Mail.Send`, `Chat.ReadWrite`) **plus `Calendars.ReadWrite` and `Mail.ReadWrite`** (calendar writes: responses, blocks, meetings; mail drafts: forward, reply, create).
- Nothing more: any scope outside admin consent blocks sign-in. Never manually strip a scope to "make login pass".
- Your job: read the error, draft the IT request (template below, filled in). The account holder's job (**→ ask the account holder**): review it, submit it to IT, and tell you once approval arrives.

### What happened for the first account holder

The same flow is likely to repeat — read it before the first sign-in.

- The app was **registered in Entra by IT**: public client, device code, restricted to named users.
- The tenant **blocks user consent**. Consequence on first sign-in:
  - the device code is issued and accepted on the Microsoft page;
  - but **no token is granted** until an administrator consents: `visum connection` returns an `AADSTS…` error.
- The sign-in page offers to submit an **approval request** to the administrator (Microsoft's admin consent workflow). It was submitted and **stayed pending** ("submitted") because nobody triaged it.
- What unblocked it:
  - an **IT support ticket** with the details IT asked for: app name and ID, public client, device code flow, requested scopes, purpose (a local agent that reads calendar and mail to assist the account holder);
  - the **Azure team** processed it;
  - Microsoft Entra sent an email "Access request … approved", reason "Admin consent granted";
  - sign-in succeeded immediately afterward (a new `visum connection`).
- **Write scopes** (sending mail, chats, calendar, drafts) went through the same admin consent later. Today sign-in requests everything at once: a single request suffices.
- Lessons:
  - do not wait on the sign-in page's approval request alone: open an IT support ticket **in parallel**;
  - quote the `AADSTS` code **verbatim**;
  - include the exact scope list and purpose up front: that is what IT asked for.

### An already-approved application may exist

- Before filing a new request: **→ ask the account holder** (or IT) whether an Entra app is already approved in their organization with these scopes, **including write scopes**, and whether they can be added to its authorized users.
- If yes: store its IDs with `visum connection --settings` (step 3); if the user is missing from authorized users, use case (a) of the template below.
- `visum connection --state` then lists the scopes actually granted.

### Reading the error

- The exact message and `AADSTS` code are returned by `visum connection`: copy them verbatim.
- A code mentioning an unassigned or unauthorized user for the app: case **(a)**.
- A code mentioning consent required or admin approval: case **(b)**.
- When in doubt, keep both in the request: IT will decide.
- **Do not work around it**: no alternate app, no removed scope, no API test with a token obtained elsewhere.

### IT request template

Fill in the `<…>` placeholders yourself (from the IDs you stored in step 3 and the error message; **→ ask the account holder** for the app name and account email if you don't have them); keep (a), (b), or both. Then **→ ask the account holder** to paste the text into an IT support ticket in their own name.

```
Subject: Entra application "<application name>": access for <first last>

Hello,

I use a local agent on my workstation that reads my calendar, emails, and Teams chats to help me
process them (draft replies that I validate myself). It connects through the following Entra
application:

- Application name: <application name>
- Application (client) ID: <CLIENT_ID>
- Tenant: <TENANT_ID>
- Type: public client, device code flow, no client secret
- Delegated permissions (on behalf of the signed-in user, never application-level):
  openid profile offline_access email User.Read User.ReadBasic.All
  Calendars.Read Calendars.ReadWrite Mail.Read Mail.ReadWrite Mail.Send
  Chat.Read Chat.ReadWrite ChannelMessage.Read.All Channel.ReadBasic.All Team.ReadBasic.All
  Files.Read.All Sites.Read.All Contacts.Read People.Read Tasks.Read Presence.Read Notes.Read

During sign-in, Microsoft rejects the token with the following error:
<AADSTS code and exact message>

Could you please:
(a) add me as an authorized user of this application (<account email address>);
(b) grant admin consent for the exact delegated permissions listed above,
    as user consent is disabled on the tenant.

The approval request submitted from the sign-in page is currently in "submitted" status.

Thank you,
<first last>
```

- The permission list in the template matches the sign-in scopes of this release: copy it from `internal/connectors/m365/auth.go` and `signin.go` if the code changed.
- After approval (usually a Microsoft Entra email "Access request … approved", which the account holder will mention): run `visum connection --connector m365` (**→ ask the account holder** to enter the new code), then `visum connection --state` to inspect the granted permissions, and `visum state`.

### Choosing what Visum may do: `mail`, `calendar`, `chat`

Three optional keys of a `[account.<slug>]` block with `provider = m365` choose, part by part, what Visum asks of Microsoft, reads and writes:

```ini
[account.work]
provider = m365
mail = draft
calendar = read
chat = off
```

| Key | Values | Rights asked (beyond sign-in: `openid profile offline_access email User.Read`) |
|---|---|---|
| `mail` | `off`, `read`, `draft`, `send` | `read`: `Mail.Read`; `draft` adds `Mail.ReadWrite`; `send` adds `Mail.Send` |
| `calendar` | `off`, `read`, `write` | `read`: `Calendars.Read`; `write` adds `Calendars.ReadWrite` |
| `chat` | `off`, `read`, `send` | `read`: `Chat.Read ChannelMessage.Read.All Channel.ReadBasic.All Team.ReadBasic.All Presence.Read User.ReadBasic.All Files.Read.All Sites.Read.All`; `send` adds `Chat.ReadWrite` |

- **Without any of the three keys, nothing changes.** Once one is set, a part without a key stays whole, and `Contacts.Read`, `People.Read`, `Tasks.Read` and `Notes.Read` are no longer asked: nothing reads them.
- **All Microsoft 365 accounts of an instance share one connection**: the narrowest level of each part holds for all of them, and `visum state` and `visum connection` say so when they differ. A paused account (`active = 0`, or its space) no longer limits the others while another one is in use; a write made through it still follows its own keys.
- A value that cannot be read, or one of these keys on an account that is not `m365`, stops the writes of that connector alone; `visum state` and `visum health` name the key.
- A part that is `off` is not collected, and is reported neither as stale by `health` nor as a gap by `collection state`.
- A write above a level is refused before any call (exit 3, `part_level`), and the `fix` names the key. With `mail = draft`, `mail reply`, `mail forward` and `mail create` take `--draft` and leave a draft in Outlook. Below `draft`, no mail is marked.
- With `chat` below `send`, nothing is written in the notes chat either: the lines a wake-up would leave there are not sent.
- **After changing a key, sign in again** (`visum connection --connector m365`). **Lowering a level does not withdraw a right already granted**: revoke it at the provider (the account's app permissions, or ask the IT administrator), then sign in again. In the `levels` block of `visum state`, `lock: visum` says the current token allows more (`wider_rights`); `lock: token` says it does not, which tells nothing of the consent kept by Microsoft.
- With `chat = off` the notes chat is not read, so an approval cannot be verified there: do not combine it with `[approval] verify = notes`.
- **Personal Microsoft accounts** (not tried on a real one yet): an application registration that accepts personal accounts, `TENANT_ID=consumers`, and `chat = off`; otherwise sign-in is refused before any call. Microsoft shows "Unverified" in place of the publisher until the application is verified.
- **What an account can do is the list its holder accepts** on the Microsoft page. Leaving `Mail.Send` out of the registration is not a lock: an application may ask for more rights at a later sign-in ([Microsoft](https://learn.microsoft.com/entra/identity-platform/consent-types-developer)). Tell the holder to refuse a page that asks for a right they did not expect.

## Other Connectors: Gmail & Standard IMAP / SMTP

Work and personal accounts can live side by side in the same `assistant.ini`, strictly isolated in separate spaces (`[space.<slug>]`).

- **Google / Gmail & Google Calendar (Draft-First Default)**: add a `[account.<slug>]` block with `provider = gmail` in `assistant.ini` (isolated in its own `[space.<slug>]`, e.g. `personal`). Defaults to **draft-only mode** (`send_mode = draft`) until you explicitly enable direct sending. Supports Gmail threads, attachments, and Google Calendar sync/writes through the same SHA-256 pre-flight gate. Full OAuth desktop setup: [docs/guides/GMAIL_CONNECTOR.md](GMAIL_CONNECTOR.md).
- **Standard IMAP / SMTP (Fastmail, Proton Bridge, iCloud, Self-Hosted — Draft-First Default)**: tried end-to-end on a local Dovecot + Postfix server, *not tried on a hosted provider mailbox yet* — start in draft mode and check the result in your mail client. Add a `[account.<slug>]` block with `provider = imap` in `assistant.ini` and store credentials in the database with `visum connection --settings --connector imap` (never in a file). Built into the binary (Go standard library only), read-only inbox polling, strict MIME read-back verification, and **draft-only mode** (`SEND_MODE=draft`) by default. Full guide: [docs/guides/IMAP_CONNECTOR.md](IMAP_CONNECTOR.md).
- **Additional connectors, arriving with 1.7.0**: [`jmap`](JMAP_CONNECTOR.md), [`caldav`](CALDAV_CONNECTOR.md), [`lark`](LARK_CONNECTOR.md), [`mattermost`](MATTERMOST_CONNECTOR.md), [`bluesky`](BLUESKY_CONNECTOR.md), [`slack`](SLACK_CONNECTOR.md). They are built into the binary, verified offline only, and not tested on real accounts yet.

## Separate-user isolation (optional)

Opt-in hardening for when the agent runs as a **different OS user** than the owner of the database and the tokens ([#338](https://github.com/human-in-command/visum/issues/338), [#681](https://github.com/human-in-command/visum/issues/681)). A dedicated `visum` system user owns everything; the agent user talks to Visum only through a local Unix socket (`visum serve` / socket mode, [#679](https://github.com/human-in-command/visum/issues/679)): no network port, and the agent user never needs read access to `assistant.db`, `assistant.ini`, or the tokens. Everything else in this guide (steps 3 to 6) still applies — run it **as the Visum user**; the agent user then reaches the result through the socket.

Not a vault either: anything the CLI itself allows through the socket stays allowed, `setting set` included, and a root user can always read the database. See `.github/SECURITY.md`.

**→ ask the account holder** before setting this up: it creates a system user, a group, and a system service on their machine.

### Linux (systemd)

The hardened templates live in [deploy/linux-systemd-separate-user/](../../deploy/linux-systemd-separate-user/README.md): a socket-activated `visum.service` running `visum serve` as the `visum` user under a strict sandbox, with `visum.socket` owning `/run/visum/visum.sock` (`0660`). Follow that README step by step (accounts, runtime directory, units); in short:

1. Create the service user and the client group, and add each agent user to it:
   ```sh
   sudo useradd --system --home-dir /var/lib/visum --create-home --shell /usr/sbin/nologin visum
   sudo groupadd --system visum-clients
   sudo usermod -aG visum-clients <agent-user>
   ```
2. State and config belong to the Visum user only: `/var/lib/visum` and `/etc/visum` mode `0700`, `assistant.db` and `assistant.ini` mode `0600` (the units and the README enforce this). The socket `/run/visum/visum.sock` is `0660`, owned by `visum:visum-clients`; its parent directory is **not** group-writable — `visum serve` refuses to create a socket otherwise.
3. Install `visum.socket` and `visum.service` from the README, then `systemctl enable --now visum.socket`. The daemon starts on the first connection, and the server logs one audit line per request on its standard error (`journalctl -u visum.service`): `visum serve: uid N pid P: <object> <verb>`.

Point the agent at the socket: `VISUM_SOCKET=/run/visum/visum.sock` (or the global option `visum --socket /run/visum/visum.sock state`). Every call is forwarded whole and runs as the Visum user; the exit code comes back as it is.

“As the Visum user” also means with the service's variables, or the tokens land in another database than the daemon's:

```sh
sudo -u visum env HOME=/var/lib/visum ASSISTANT_CONF=/etc/visum/assistant.ini ASSISTANT_DB=/var/lib/visum/assistant.db ASSISTANT_PIECES=/var/lib/visum/pieces visum connection
```

The step 6 installer does not apply here. Schedule collection, backup and health with **system** units with `User=visum` and the same variables, as the [README](../../deploy/linux-systemd-separate-user/README.md#schedule-collection-backup-and-health) shows. `detach = 1` does not work in these units (it needs `systemd-run --user`, and a system account has no user session): use `mode = none`, a `command` without `detach` acting as a short relay to a dedicated launcher, or a bridge. See [Wake-ups](../../deploy/linux-systemd-separate-user/README.md#wake-ups).

### macOS (LaunchDaemon)

There is no launchd socket activation in Visum: the daemon creates its own socket. A LaunchDaemon runs `visum serve` as the Visum user:

1. Create the user and the client group, and add the agent user to it:
   ```sh
   sudo sysadminctl -addUser visum -shell /usr/bin/false
   sudo dseditgroup -o create -r "Visum clients" visum-clients
   sudo dseditgroup -o edit -a <agent-user> -t user visum-clients
   ```
2. Directories (the socket's parent directory must be owned by the Visum user and **not** group-writable, or `visum serve` refuses to start):
   ```sh
   sudo mkdir -p /usr/local/var/visum
   sudo chown visum:visum-clients /usr/local/var/visum
   sudo chmod 0750 /usr/local/var/visum          # socket directory: group can traverse, not write
   sudo -u visum mkdir -p /usr/local/var/visum/etat /usr/local/var/visum/etc
   sudo -u visum chmod 0700 /usr/local/var/visum/etat /usr/local/var/visum/etc   # state and config: 0700
   ```
   The database and the config file inside them are `0600` (Visum's defaults). Put `assistant.ini` at `/usr/local/var/visum/etc/assistant.ini`, owned by `visum`.
3. `/Library/LaunchDaemons/local.visum.serve.plist` (adjust the binary path; `/usr/local/bin/visum` must be readable by the `visum` user):
   ```xml
   <?xml version="1.0" encoding="UTF-8"?>
   <!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
   <plist version="1.0">
   <dict>
       <key>Label</key><string>local.visum.serve</string>
       <key>UserName</key><string>visum</string>
       <key>ProgramArguments</key>
       <array>
           <string>/usr/local/bin/visum</string>
           <string>serve</string>
           <string>--socket</string>
           <string>/usr/local/var/visum/visum.sock</string>
       </array>
       <key>EnvironmentVariables</key>
       <dict>
           <key>ASSISTANT_DB</key><string>/usr/local/var/visum/etat/assistant.db</string>
           <key>ASSISTANT_CONF</key><string>/usr/local/var/visum/etc/assistant.ini</string>
       </dict>
       <key>RunAtLoad</key><true/>
       <key>KeepAlive</key><true/>
       <key>StandardErrorPath</key><string>/usr/local/var/visum/etat/serve.log</string>
   </dict>
   </plist>
   ```
   Check it (`plutil -lint`), then load it:
   ```sh
   sudo plutil -lint /Library/LaunchDaemons/local.visum.serve.plist
   sudo launchctl bootstrap system /Library/LaunchDaemons/local.visum.serve.plist
   ```
   The socket is created as `/usr/local/var/visum/visum.sock` with mode `0660` and group `visum-clients`. One limit, stated plainly: on macOS the server cannot know who called it, so it logs `uid ?` where Linux logs the peer uid.

Point the agent at the socket: `VISUM_SOCKET=/usr/local/var/visum/visum.sock`.

**Windows**: separate-user isolation is not available (no Unix-domain socket mode).

### Verification checklist

Run all of this as the **agent user**; every line must give the stated result. `<sock>` is the socket path above, `<db>` the database path.

```sh
# The database, the config, and their directories are out of reach:
cat <db>                      # -> Permission denied
cat /etc/visum/assistant.ini  # Linux; on macOS: /usr/local/var/visum/etc/assistant.ini -> Permission denied

# The socket answers, and the call runs with the Visum user's data:
VISUM_SOCKET=<sock> visum state        # -> normal output, exit 0
visum --socket <sock> state            # same

# A served call cannot smuggle a file option (the server would open it with its own rights):
VISUM_SOCKET=<sock> visum --db /tmp/x.db state ; echo $?   # -> exit 2 (socket_path_option)

# Without the server, nothing works:
sudo systemctl stop visum.socket visum.service    # Linux; macOS: sudo launchctl bootout system/local.visum.serve
VISUM_SOCKET=<sock> visum state ; echo $?          # -> exit 4 (socket_unavailable)
```

Restart afterwards (`systemctl start visum.socket` / `launchctl bootstrap …`): the next call reconnects.

### Composing with per-client keys

Per-client keys ([#360](https://github.com/human-in-command/visum/issues/360), [#672](https://github.com/human-in-command/visum/issues/672)/[#673](https://github.com/human-in-command/visum/issues/673)) compose with separate-user mode: the Visum owner issues one key per agent (`visum client-key create --label NAME --role R`, on the owner's terminal, or through the socket with an `admin` key) and sets `visum setting set access_mode protected`; each client then presents its key with `VISUM_CLIENT_KEY` (allow-listed through the socket) or `--client-key`, and a revoked key loses access at its next call, while the write audit names the key's label and prefix — and the socket peer uid — on every write (`historique.appelant`, beside the strict actor of `historique.par`). Details and threat-model limits: [REFERENCE](../reference/REFERENCE.md#protected-mode-access_mode---client-key) and [SECURITY](../../.github/SECURITY.md). Setting up several agents from start to end: [SEVERAL_AGENTS.md](SEVERAL_AGENTS.md).

## Connect an MCP client (optional)

Install Visum first: [get the binary](#1-get-the-binary), then [connect an account](#4-sign-in-visum-connection) from a terminal, because signing in is not an MCP tool.

`visum mcp` serves Visum's read and guarded write commands to an MCP client over standard input/output — stdio only, no network port. Every tool call runs the `visum` CLI itself as a child process, so every guardrail (SHA-256 pre-flight, approval checks, mandates, send caps) applies exactly as on the command line. A typical stdio client configuration:

```json
{
  "mcpServers": {
    "visum": {
      "command": "visum",
      "args": ["mcp"],
      "env": {
        "ASSISTANT_DB": "/path/to/assistant.db",
        "ASSISTANT_CONF": "/path/to/assistant.ini"
      }
    }
  }
}
```

- `ASSISTANT_DB` and `ASSISTANT_CONF` point the server at your database and your configuration file (there is no `--config` flag). `visum mcp` also accepts the global `--db` and `--as` options, before or after `mcp` (e.g. `visum mcp --db /path/to/assistant.db`).
- By default the server lists a short set of 30 tools (reading, the guarded sends and calendar writes, recording the yes on a calendar pre-flight, claiming a message), named after their commands (`wakeup show` is `wakeup_show`); `visum help mcp` lists them. Put `"args": ["mcp", "--all-tools"]` when the client must reach any other command (memory, rules, cases, upkeep): it then receives far more definitions. The [MCP server reference](../reference/REFERENCE.md#mcp-server-visum-mcp) says which commands are not tools. In protected mode, give the server its client key (`"env": {"VISUM_CLIENT_KEY": "..."}`): it then lists only the tools the role of that key allows. The result of each call is the CLI's JSON envelope; a non-zero exit surfaces as an error result with the exit and error codes.
- Unknown tool properties are refused with JSON-RPC `-32602` before anything runs, and the server refuses to start in socket client mode (`--socket` / `VISUM_SOCKET`).
- An MCP client fetches on demand: wake-ups and hooks still need the CLI and scheduler setup — see [TRIGGERS.md](TRIGGERS.md).

## Updating

Your database, configuration, and tokens live outside the program in your user profile (`~/.local/state/assistant/`, `~/.config/assistant/`; see §7 above), so upgrading never touches them. When the new version changes the database schema (its release notes say so), the database migrates automatically the first time that version opens it. On a large database (hundreds of thousands of messages) that first command takes several minutes: after a few seconds it says on stderr which step it is at, so let it finish, and give an agent that runs it a long enough timeout. The whole upgrade is one transaction: if it fails or is interrupted, the database stays as it was and the next command starts again. It needs free disk space to do so. **Take a backup first, with the version you have: `visum backup`.** An older binary cannot open a migrated database, so that copy is the only way back.

- **Binary**: run the one-line installer again (it runs `visum backup` with the installed version if a database exists, verifies `SHA256SUMS.txt`, and replaces the binary atomically), then run `visum state`. Or manually: run `visum backup`, download the new file from the [latest release](https://github.com/human-in-command/visum/releases/latest), verify it against `SHA256SUMS.txt`, replace the old binary, and run `visum state`. From a test version (`-rc`), only the manual way works: the one-line installer leaves a test version in place.
- **Docker**: run `visum backup`, then `docker pull ghcr.io/human-in-command/visum:latest`, then `visum state`.
- **From source**: run `visum backup`, pull the release tag in your clone, rebuild with `go build` as above, then `visum state`.
- **Maintainers' automated update**: `tools/update_runtime.py --binary` installs a release binary only when CI passed on that exact commit, after a backup, and keeps the previous one; see [AGENT_GUIDES/deployment.md](../../AGENT_GUIDES/deployment.md#standalone-binary-update---binary).

**Coming from a `0.x` installation**: your database, settings and tokens are reused. Run `visum backup`, remove the old package (or the old launcher link into a checkout) with the tool that installed it, install the binary, check that `visum --version` answers from it, then run `visum state`, and re-run the step 6 installer so the schedulers point to the binary. If semantic search was installed, run `visum search install` again; the old `~/.local/share/assistant/venv` folder can be deleted.

**Coming from `1.x`**: 2.0 renames the French sections, keys and values of `assistant.ini` to English, and reads no former name. Until the file is migrated, every command that reads it is refused with `config_invalid`, which says how many names there are to change and gives the first five (`visum config migrate` lists them all): the scheduled collection, backups and health notifications stop, as do `mcp`, `serve` and `demo`. Run `visum backup` with 1.x before installing, then run `visum config migrate`, which only shows the changes. **→ ask the account holder**: show them the changes and wait for their yes. Only then run `visum config migrate --write`, which keeps a copy of the former file next to it and leaves comments and layout as they are. End with `visum state`. 2.0 does not change the database (schema 76, as 1.11.0). The connection setting once typed `ENVOI` is now `SEND_MODE`, with `draft` or `direct`: accounts already set up keep their mode, only what you type changes. A file that holds both the former and the new name of one setting is left untouched until you remove one. An English name that 1.x ignored, such as `[general] language` or a `[space.<slug>]` section, now takes effect: read the changes before writing. To go back to 1.x, put the copy of the former file back first: 1.x ignores the English names, with no more than a warning, so settings such as `never_write` would no longer apply. The one-line installer never goes back to an older version, and `tools/update_runtime.py` refuses this case.

Visum never checks for updates by itself (no network call you did not ask for): watch the repository's releases on GitHub to be notified. Read the [GitHub Releases](https://github.com/human-in-command/visum/releases) notes for command-line and breaking changes. If the scheduler templates changed, re-run the step 6 installer: **→ ask the account holder** first, as for the first installation.

- **macOS**: the installer rewrites the plists, so `EnvironmentVariables` added by hand (`VISUM_CLIENT_KEY` for instance) are lost: note them before, add them again after. A loaded agent keeps its old definition until reloaded: `launchctl bootout gui/$(id -u) <plist>`, then `launchctl bootstrap gui/$(id -u) <plist>`.
- **Windows**: enabled tasks stay enabled, but every task action is rewritten to call `visum.exe` directly. If a task called a wrapper script (to set `VISUM_CLIENT_KEY`), set that action again.

## After installation

- Continue with `GETTING_STARTED.md` (day 1, then progressive adoption): you lead the onboarding.
- At the start of every session: `AGENTS.md`, then `docs/guides/ASSISTANT.md`, then `visum welcome`.
- How you are woken up: `TRIGGERS.md`.
