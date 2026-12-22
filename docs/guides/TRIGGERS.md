> 🇫🇷 [Version française](../fr/DECLENCHEMENT.md)

# Triggers: How the Agent Is Woken Up

Collection runs on a schedule (systemd user timers on Linux, LaunchAgents on macOS, Task Scheduler on Windows). It syncs your messaging channels into SQLite and only wakes the agent for explicit reasons:

- `owner`: a message from the owner in their self-notes chat;
- `incoming_message`: a new incoming message from another person (during `adoption` phase);
- `urgent`: a matching `urgent` follow-up rule (`visum follow …`);
- `auto_channel`: a message covered by an active automation mandate;
- `topic_to_scope`, `checkpoint` (scheduled digests at 8:00, 13:00, 17:00 when non-empty), `health` (collection health alert).

A wake-up carries **only a number and a reason** (`wakeup N: reason`), never a summary. The agent always reads the full source via `visum wakeup show N --json`.

Collection runs day and night; the active hours (nights and weekends excluded) only decide when the agent is woken. Outside them, only `owner` wake-ups, a `health` one for a dead collection, and an `urgent` one whose space is open go out.

Configure the notification mode in `assistant.ini` under `[notification]`: **`notes`**, **`command`**, **`bridge`**, or **`none`**. An absent mode is `notes` when a Microsoft 365 account is configured and `none` otherwise: with `none` nothing wakes the agent, the wake-ups stay open and `welcome` says so, to be read on demand.

## 1. Mode `notes` (Default — Zero Extra Infrastructure)

```ini
[notification]
mode = notes

[collecte]
chats_notes = 48:notes
```

- Wake-ups, proposal cards, and automated-send reports are posted in the owner's **self-notes chat** (`48:notes`), prefixed with the signature mark (`🤖 Assistant`).
- The owner replies directly in that chat. Their reply:
  - wakes the agent (`owner`);
  - can be cited as the owner's approval (`--approval "notes <id>"`). By default (`[approval] verify = none`) the approval is declared and recorded as given; with `[approval] verify = notes` or `bridge`, it is verified locally in SQLite (must be authored by the owner, without the assistant prefix, and timestamped after the proposal card).
- No external server or bridge is required.

## 2. Mode `command` (Run a Local Script or Agent CLI)

```ini
[notification]
mode = command
commande_reveil = cursor-agent -p
delai_s = 30

[collecte]
chats_notes = 48:notes
```

- On each wake-up, Visum executes `commande_reveil` with the wake line (`wakeup N: reason`, ≤ 200 chars) as the **final argument**.
- Parsed with `shlex.split` and launched with **`shell=False`** (no shell injection, no `|`/`&&`; wrap complex logic in a small script).
- Examples:
  - invoke a headless CLI agent (`claude -p`, `cursor-agent -p`, etc.) that reads `AGENTS.md` and runs `visum wakeup show N --json`;
  - send a desktop notification (macOS `terminal-notifier`, Linux `notify-send`, Windows PowerShell toast).
- `delai_s`: maximum command timeout (default `30` s); exit status and output are recorded in `reveil.notify_detail`.
- Proposal cards and automated-send reports still go to the self-notes chat (`chats_notes`).

## 3. Mode `bridge` (`ChannelBridge` — External JSON Stdin/Stdout Adapter)

The same page ships in the binary: `visum help bridge` prints the block and the contract below, with no network and no checkout.

```ini
[notification]
mode = bridge

[bridge]
cmd = /path/to/my-control-bridge
channel = 11
owner_channel = 10
owner_author = owner@example.com
timeout_s = 60

[approval]
verify = bridge
```

- `cmd`: the executable and its arguments, run directly (quotes and backslashes read the POSIX way, a leading `~` expanded, **no shell**). Required as soon as `[notification] mode` or `[approval] verify` is `bridge`.
- `owner_channel`: the owner's thread, a whole number: the auto-send reports are posted there, and an approval cited from another thread is accepted with a warning (only its author is checked). Required with the bridge.
- `owner_author`: who the owner is, as the bridge writes it in `author` (case and accents ignored); an approval from anyone else is refused (`wrong_author`). Required with `[approval] verify = bridge`.
- `timeout_s`: seconds to wait for the bridge (default `60`, at least `1`).
- `channel`: the thread wake-ups go to, sent as `channel` in the `wake` request; without it the request has no `channel` and the bridge chooses. It is not checked: a bridge may name its threads. Reports and approvals use `owner_channel`.
- When a call needs the bridge and keys are missing, one `config_invalid` error lists all of them.
- A section or a key that Visum does not read is ignored but reported as a warning (stderr; in `warnings` of the JSON envelope of `welcome` and `state`), with the key probably meant. The wake command of `command` mode is `[notification] commande_reveil` (`command` or `wake_command` are not read).

The bridge is run once per action, with **one JSON object on stdin** and **one JSON object on stdout** (`internal/connectors/bridge/`); the reply is a success only with `"ok": true`, and fields not named below are ignored:

  1. `{"action": "wake", "channel": "...", "text": "..."}` → `{"ok": true}`. `channel` is `[bridge] channel` as text, only sent when set. `text` is one line of 1 to 200 characters (refused before any call otherwise); an optional `detail` string in the reply is recorded with the wake-up.
  2. `{"action": "post", "channel": "...", "text": "...", "summary": "...", "reply_to": ...}` → `{"ok": true, "message_id": ...}`. `channel` is `owner_channel` as text; `summary` (at most 200 characters) and `reply_to` are only sent when set (`reply_to` is set by no command today); `message_id` may be any JSON value and is kept as the reference of the message.
  3. `{"action": "ask", "channel": "...", "text": "...", "options": [...], "recommended": 1, "summary": "...", "to": "..."}` → `{"ok": true, "message_id": ...}`. The client supports it; no command of this version sends it yet.
  4. `{"action": "read", "channel": "...", "message_id": ...}` → `{"ok": true, "message": {"channel": "...", "author": "...", "text": "...", "created_at": "..."}}`, or `"message": null` when it does not exist. Read: `author` (a string, or an object with `handle`), `text` (or `content`, or `body`), `created_at`; `channel` (or `thread_id`), when present, must be the thread asked.
- A failure is a non-zero exit code (the reason is what the bridge wrote on stderr, else on stdout), or `{"ok": false, "error": "..."}`; also no output, output that is not a JSON object, an executable not found, or no answer within `timeout_s`. It is reported as `bridge_failed` (exit `4`) where a command needs the bridge. A `read` failure whose text holds `denied` or `refus` is reported as an approval that cannot be verified.
- With `[approval] verify = bridge`, approvals can cite `--approval "fil N msg M"`, `--approval "thread N msg M"`, or `--approval "channel N msg M"`, verified via action `read` against `[bridge] owner_author`. By default (`verify = none`) the approval is declared and nothing is read.
- A trial database (`visum demo`) never uses these settings.

## On-Demand Usage (No Wake-Up Needed)

- Keep collection running in the background and open your AI agent whenever you want ("catch me up").
- The agent runs `visum welcome --short`, then `visum to-handle`, and reads each item at the source before proposing drafts.
- An MCP client ([INSTALL.md](INSTALL.md), "Connect an MCP client") is another on-demand surface: `visum mcp` serves reads and guarded writes over stdio, but it never pushes. Wake-ups and hooks remain tied to the CLI and scheduler setup described above; an MCP session simply starts by calling `welcome` / `to_handle`.

## Built-In Safety Guards (Self-Notes Writes)

The self-notes notification is the only write performed by code without an agent, and it is strictly constrained:

- **Single target**: only the owner's private self-notes chat; no other channel is reachable.
- **Always marked** (`🤖 Assistant`): prevents self-triggering wake-up loops.
- **Full pre-flight & audit trail**: recorded in `preflight`, `send`, and `ecritures.log`.
- **Hourly rate limit**: `plafond_heure` (default `20`); excess wake-ups stay in SQLite and are summarized on the next notification.
- **Kill switch**: `visum auto suspend` immediately halts all automated sends and notifications (`visum auto state`, `visum auto resume`).

To silence `incoming_message` wake-ups without changing phase: `visum wakeup incoming disable --approval "notes <id>"`.
