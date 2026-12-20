> 🇫🇷 [Version française](../fr/INSTALLER.md)

# Installing Visum (macOS and Windows)

> **Account holder: you don't need to read this — hand this folder to your agent.**

Step-by-step guide for you, the account holder's agent: you run the installation after reading `AGENTS.md` and `GETTING_STARTED.md`.
Allow about 20 minutes. No application secret is needed: it is a public client.

- What you do on your own: unmarked. What you ask the account holder: **→ ask the account holder**.
- Before installing software or running a script that requests permissions (Python installer, PowerShell script, scheduler): explain to the account holder what it does and get their confirmation first.

## Quick Alternatives: Standalone Binary (Zero Python), `uv tool` / `pipx`, & Docker (GHCR)

If you want to run Visum without installing Python or configuring OS-specific schedulers:

- **Standalone binary (zero Python required — Linux, macOS Apple Silicon, Windows)**:
  Download `visum-linux-x86_64`, `visum-macos-arm64`, or `visum-windows-x86_64.exe` from the [latest GitHub Release](https://github.com/human-in-command/visum/releases/latest), verify `SHA256SUMS.txt`, and run:
  ```bash
  sha256sum -c SHA256SUMS.txt --ignore-missing   # macOS: shasum -a 256 -c SHA256SUMS.txt --ignore-missing
  chmod +x visum-linux-x86_64
  mv visum-linux-x86_64 ~/.local/bin/visum      # or anywhere on your PATH
  visum --version
  visum demo                                    # try it with invented data, no account needed
  visum watch --interval 300                    # OS-independent background polling daemon
  ```
  The binaries are not code-signed yet. On macOS, if Gatekeeper blocks the file after checking its checksum: `xattr -d com.apple.quarantine visum-macos-arm64`. On Windows, SmartScreen may ask for confirmation ("More info" → "Run anyway").
- **One-shot install (`uv tool` / `pipx` / local clone)**:
  ```bash
  uv tool install "git+https://github.com/human-in-command/visum.git"
  # or: pipx install "git+https://github.com/human-in-command/visum.git"
  # or from a GitHub Release wheel (after checking SHA256SUMS.txt):
  # pipx install visum-*.whl
  # or editable install from a local clone:
  # python3 -m pip install -e .
  visum --version
  ```
- **Docker (GHCR, `linux/amd64` & `linux/arm64`)**: lightweight `python:3.12-slim` image running as non-root `visum` user (uid `1000`), with strict `0700` volumes `/config` (`XDG_CONFIG_HOME`) and `/data` (`XDG_STATE_HOME`):
  ```bash
  # create the folders first: if Docker creates them, they belong to root and Visum cannot write
  mkdir -p ~/.config/visum ~/.local/state/visum
  docker run --rm \
    -v ~/.config/visum:/config \
    -v ~/.local/state/visum:/data \
    ghcr.io/human-in-command/visum:latest --help
  ```
- **Optional extras & contributors**: `pip install -e ".[search]"` adds local ONNX semantic search; `tzdata` is needed on Windows when setting an explicit IANA timezone in `assistant.ini`; default language is English (set `VISUM_LANG=fr` or `[general] langue = fr` for French). Contributors working on the incremental Go migration ([ADR 0002](../adr/0002-go-incremental-migration.md)) need both Python 3.12+ and Go 1.24+; end users do not need Go.

For full workstation setup with native schedulers (`launchd` / Task Scheduler), follow steps 1–9 below.

Those links always point to the stable release. To try a test version (`-rc`) instead: download the binaries from the [GitHub Pre-releases](https://github.com/human-in-command/visum/releases) or pull `ghcr.io/human-in-command/visum:rc`.

## 1. Python 3.12

Start by checking what is already installed (`python3 --version`, or `py -3.12 --version` on Windows): safe to run on your own.
If Python needs to be installed: **→ ask the account holder** for permission (explain what, from where, and that it may prompt for an administrator password or Windows confirmation), then run the installer or guide them if clicks are required.

- **macOS**: Python **3.12 or newer**, and it must be the one answering `python3` in `PATH`: the `bin/visum` launcher calls `python3`, and Apple's built-in `python3` (3.9) is rejected.
  - Install: `brew install python@3.12` or the installer from python.org.
  - Verify: `python3 --version` must print 3.12 or higher. Otherwise put that Python's directory first in `PATH` (Homebrew: `/opt/homebrew/bin` on Apple Silicon), or invoke `python3.12 -m visum …` from the package root.
- **Windows**: Python **3.12** from python.org, **with the `py` launcher** (checked by default in the installer).
  Verify: `py -3.12 --version`.
  - Timezone: defaults to the system timezone. To enforce another one: `[general] fuseau = Europe/Paris` (IANA name) in `assistant.ini`. Windows ships no timezone database readable by Python: with this setting, the **`tzdata`** package (`pip install --user tzdata`) is required — the step 6 installer installs it if needed.
- No other dependency: the Python standard library is sufficient (except for optional semantic search in step 8).

## 2. Unpack

On your own. If the package is already unpacked where the account holder opened it, verify the folder is stable (not a temporary Downloads folder); otherwise propose moving it before step 6.

- Unpack the package into a stable folder, for example:
  - macOS: `~/visum`
  - Windows: `%USERPROFILE%\visum`
- At the root you will find: `AGENTS.md` (read first), `README.md`, `docs/guides/` (this file, `GETTING_STARTED.md`, `TRIGGERS.md`), `docs/reference/` (`GRAPH_GOTCHAS.md`, `PLATFORMS.md`), `assistant/` and `visum/` (the code), `bin/`, `deploy/` (native schedulers; Linux systemd units under `deploy/linux-systemd/`), `docs/fr/`, `tests/`.
  Schedulers run the application from this folder: do not move it after step 6 (or re-run the installer).
- Make the CLI available:
  - **macOS**: `ln -s ~/visum/bin/visum ~/.local/bin/visum` (with `~/.local/bin` in `PATH`).
  - **Windows**: add `%USERPROFILE%\visum\bin` to the user `PATH`; the CLI launcher is `bin\visum.cmd` (`py -3.12 -m visum`, UTF-8).
- Verify: `visum --help`. Optional: `python3 -m unittest discover -s tests` from the root, with no network or database (Windows: `py -3.12 -m unittest discover -s tests`, after step 6 installs `tzdata`).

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
- Windows without `PATH` configured: `bin\visum.cmd connection`.
- The token is stored in the database (`secret` table, readable by the account holder only); it is never printed.
- Check granted permissions: `visum connection --state` (reads the database, no network call).
- The token refreshes automatically. A new `visum connection` is only needed if the tool reports that a fresh sign-in is required.

## 5. `assistant.ini`: configuration without a control bridge

On your own. File:
- macOS: `~/.config/assistant/assistant.ini`
- Windows: `%APPDATA%\assistant\assistant.ini`

Minimal content:

```ini
[notification]
mode = notes

[collecte]
chats_notes = 48:notes
```

- `mode = notes`: wakes, proposals, and reports arrive in the **Teams self-chat** ("notes chat"). Other modes: see `TRIGGERS.md`.
- `48:notes` is the generic Teams identifier for the self-chat: identical for every account.
- No `[bridge]` section is needed outside `bridge` mode.
- Checkpoints (optional): 08:00, 13:00 and 17:00 on weekdays by default. To change them, or to give a personal space its own rhythm:

  ```ini
  [checkpoints]
  times = 08:00, 13:00, 17:00
  days = mon-fri
  weekly_report = fri 17:00
  weekly_review = fri 08:00

  [espace.personal]
  checkpoint_times = 19:00
  checkpoint_days = mon-sun
  checkpoint_weekly_review = sun 19:00
  ```

  An account overrides its space the same way (`[compte.<slug>] checkpoint_times = 12:30`). `visum checkpoint list` shows the result. The collection window stays `[collecte] heure_debut` / `heure_fin` (per space: `heure_debut`, `heure_fin`, `jours_ouvres_seulement`).
- Inspect effective config (no network): `python3 -c "from assistant import config; c = config.charger(); c.write(__import__('sys').stdout)"` (from the package root).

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

Two passes: Teams every minute (`visum collect --teams`), mail and calendar every 5 minutes (`visum collect`), plus a daily backup. The active window (weekdays, 8:00–20:00 local time) is enforced in code; two passes never overlap. **No installer activates anything**: activation is decided with the account holder.

- Running the installer: **→ ask the account holder** first (explain what it creates below; on Windows, explain that PowerShell runs with `-ExecutionPolicy Bypass` for this single script and sets ACLs on their folders).
- Activating the schedule: **→ ask the account holder** when they are ready, then activate.
The installer can also be run before step 3: it creates and secures the folders; re-running it later re-secures them including contents.

- **macOS**: `sh deploy/macos/installer.sh` (or `VISUM_BIN=/path/to/visum sh deploy/macos/installer.sh`)
  - Needs no Python: picks the first executable standalone `visum` among `~/.local/bin/visum`, `/usr/local/bin/visum`, `/opt/homebrew/bin/visum` and `PATH` (install it with `python3 tools/update_runtime.py --binary`);
  - Creates `~/.config/assistant`, `~/.config/m365`, `~/.local/state/assistant/journaux`, and `~/.local/state/m365` (mode `700`);
  - Copies three agents into `~/Library/LaunchAgents/` (`local.assistant.collecte`, `local.assistant.teams`, `local.assistant.sauvegarde` — daily at 12:30), each running the chosen `visum` binary;
  - Does not load them. Activate: `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.assistant.collecte.plist` (same for `teams`, `sauvegarde`); verify: `launchctl list | grep assistant`;
  - Pass error logs: `~/.local/state/assistant/journaux/<agent>.log`.
- **Windows**: `powershell -NoProfile -ExecutionPolicy Bypass -File deploy\windows\installer.ps1`, in the account holder's session (`-Visum C:\…\visum.exe` to pin the binary)
  - Needs no Python: finds `visum.exe` (`-Visum`, `VISUM_BIN`, `%LOCALAPPDATA%\visum\visum.exe`, then `PATH`);
  - Creates `%APPDATA%\assistant`, `%APPDATA%\m365`, `%LOCALAPPDATA%\assistant`, `%LOCALAPPDATA%\m365` and sets an ACL restricted to the account holder;
  - Creates, **disabled**, the tasks `\Assistant\collecte`, `\Assistant\teams`, and `\Assistant\sauvegarde` (12:30); they run `visum.exe …` (a console window may flash), only while logged in;
  - Activate: `Enable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte` (same for `teams`, `sauvegarde`);
  - Re-runnable: reapplies ACLs and recreates tasks in disabled state.
- Stop (on your own if the account holder asks or if there is a problem, while telling them): `launchctl bootout gui/$(id -u)/local.assistant.collecte` (same for the others) or `Disable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte`. `visum auto suspend` additionally cuts all automatic writes immediately.

## 7. Where files live

| What | macOS | Windows |
|---|---|---|
| Configuration | `~/.config/assistant/` | `%APPDATA%\assistant\` |
| Microsoft app, token | `~/.config/m365/` | `%APPDATA%\m365\` |
| Database, attachments, backups, logs | `~/.local/state/assistant/` | `%LOCALAPPDATA%\assistant\` |
| Write log (`ecritures.log`) | `~/.local/state/m365/` | `%LOCALAPPDATA%\m365\` |
| Scheduler logs | `~/.local/state/assistant/journaux/` | none (`visum state`, `visum collection state`) |
| Semantic search (venv, model) | `~/.local/share/assistant/` | — |

- Environment variables override these defaults: `ASSISTANT_CONF`, `ASSISTANT_DB`, `ASSISTANT_ECRITURES_LOG`, `ASSISTANT_PIECES`. On Windows, `assistant.ini` does not expand `%LOCALAPPDATA%`: write an absolute path or leave it unset.
- Per-OS details and limitations: `docs/reference/PLATFORMS.md`.
- Everything is local and readable only by the account holder. The database holds professional personal data: never copy it into a repository or an online service.

## 8. Semantic search: Linux and macOS (not Windows yet)

- `visum search install`: creates a venv, installs its packages, downloads a small model (~120 MB).
- Without it, everything works: search and pre-flight report "search unavailable", nothing fails.
- Windows: not supported yet; do not install it.
- **→ ask the account holder** before installing (downloads ~120 MB).

## 9. Microsoft permissions

### What is needed

- An **application registered in Entra**: public client, device code flow, no secret.
- The account holder listed among its **authorized users** (the app may be restricted to named users).
- **Admin consent** on the exact scope list requested by `visum connection`: `SCOPES_CONNEXION` in `assistant/connecteurs/m365/auth.py`, i.e. `SCOPES_DEFAUT` (read mail, chats, calendar, shared files, contacts, presence; write `Mail.Send`, `Chat.ReadWrite`) **plus `Calendars.ReadWrite` and `Mail.ReadWrite`** (calendar writes: responses, blocks, meetings; mail drafts: forward, reply, create).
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
- **Write scopes** (sending mail, chats, calendar, drafts) went through the same admin consent later. Today `SCOPES_CONNEXION` requests everything at once: a single request suffices.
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

- The permission list in the template matches `SCOPES_CONNEXION` as of this release: copy it from `assistant/connecteurs/m365/auth.py` if the code changed.
- After approval (usually a Microsoft Entra email "Access request … approved", which the account holder will mention): re-run `visum connection` (**→ ask the account holder** to enter the new code), then `visum connection --state` to inspect the granted permissions, and `visum state`.

## Other Connectors: Gmail & Standard IMAP / SMTP

Work and personal accounts can live side by side in the same `assistant.ini`, strictly isolated in separate spaces (`[espace.<slug>]`).

- **Google / Gmail & Google Calendar (Draft-First Default)**: add a `[compte.<slug>]` block with `provider = gmail` in `assistant.ini` (isolated in its own `[espace.<slug>]`, e.g. `personal`). Defaults to **draft-only mode** (`envoi_mode = brouillon`) until you explicitly enable direct sending. Supports Gmail threads, attachments, and Google Calendar sync/writes through the same SHA-256 pre-flight gate. Full OAuth desktop setup: [docs/guides/GMAIL_CONNECTOR.md](GMAIL_CONNECTOR.md).
- **Standard IMAP / SMTP (Fastmail, Proton Bridge, iCloud, Self-Hosted — Draft-First Default, Not Tested on a Real Mailbox Yet)**: *not tested on a real mailbox yet* — this connector passes automated tests against simulated servers only; start in draft mode and check the result in your mail client. Add a `[compte.<slug>]` block with `provider = imap` in `assistant.ini` and store credentials in the database with `visum connection --settings --connector imap` (never in a file). Pure Python stdlib (`imaplib` + `smtplib`), read-only inbox polling, strict MIME read-back verification, and **draft-only mode** (`ENVOI=brouillon`) by default. Full guide: [docs/guides/IMAP_CONNECTOR.md](IMAP_CONNECTOR.md).

## Updating

Your database, configuration, and tokens live outside the program in your user profile (`~/.local/state/assistant/`, `~/.config/assistant/`; see §7 above), so upgrading never touches them. The database schema migrates automatically the first time the new version opens it. Take a backup first if desired: `visum backup`.

The folder the CLI and the schedulers run from is a **runtime checkout**: nobody develops in it, it only follows the published state (the latest version tag, or `origin/main`) and moves when the account holder or the maintainer decides. Development, if any, happens in another clone. Details: [AGENT_GUIDES/deployment.md](../../AGENT_GUIDES/deployment.md#runtime-checkout-run-the-published-state-only).

- **Binary**: download the new file from the [latest release](https://github.com/human-in-command/visum/releases/latest), verify it against `SHA256SUMS.txt`, replace the old binary, and run `visum state`.
- **`uv tool` / `pipx`**: from git, run `uv tool upgrade visum` or `pipx upgrade visum`. From a release wheel, run `pipx install --force visum-<new version>-py3-none-any.whl` (or `uv tool install --force …`). Then run `visum state`.
- **Docker**: run `docker pull ghcr.io/human-in-command/visum:latest`, then run `visum state`.
- **Git checkout**: `python3 tools/update_runtime.py --dry-run` says what would happen; `python3 tools/update_runtime.py` then refuses local changes, picks the latest `vX.Y.Z` tag (`--main` for `origin/main`), checks that CI passed on that exact commit, runs `visum backup`, moves with `git merge --ff-only`, runs `visum state` (schema migrations), and reports the old and the new revision. It needs `git` and an authenticated `gh`. It stops on any doubt: read its report before trying again.
- **Unpacked archive** (no `.git` folder): run `visum backup`, unpack the new release next to the old folder, move it in place of the old one (same path, so the schedulers keep working), then run `visum state`.

Visum never checks for updates by itself (no network call you did not ask for): watch the repository's releases on GitHub to be notified. Before upgrading across a minor version (`0.x`), read the [GitHub Releases](https://github.com/human-in-command/visum/releases) notes for command-line and breaking changes. If the scheduler templates changed, re-run the step 6 installer: **→ ask the account holder** first, as for the first installation.

## After installation

- Continue with `GETTING_STARTED.md` (day 1, then progressive adoption): you lead the onboarding.
- At the start of every session: `AGENTS.md`, then `docs/guides/ASSISTANT.md`, then `visum welcome`.
- How you are woken up: `TRIGGERS.md`.
