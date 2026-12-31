> 🇫🇷 [Version française](../fr/DECLENCHEMENT.md)

# Triggers: How the Agent Is Woken Up

Collection runs on a schedule (systemd user timers on Linux, LaunchAgents on macOS, Task Scheduler on Windows). It syncs your messaging channels into SQLite and only wakes the agent for explicit reasons:

- `owner`: a message from the owner in their self-notes chat (Microsoft 365 accounts) or in the owner thread of a control bridge;
- `incoming_message`: a new incoming message from another person (during `adoption` phase);
- `urgent`: a matching `urgent` follow-up rule (`visum follow …`);
- `auto_channel`: a message covered by an active automation mandate of the agent that reads the wake-up (`incoming_message` for the others);
- `topic_to_scope`, `checkpoint` (scheduled digests at 8:00, 13:00, 17:00 when non-empty), `health` (collection health alert).

A wake-up carries **only a number and a reason** (`wakeup N: reason`), never a summary. The agent always reads the full source via `visum wakeup show N --json`.

Collection runs day and night; the active hours (nights and weekends excluded) only decide when the agent is woken. Outside them, only `owner` wake-ups, a `health` one for a dead collection, and an `urgent` one whose space is open go out.

The chats pass is `visum collect --teams`, also written `visum collect --chats` (the same pass, an alias kept for the 1.x line). It reads the chats and the notes chat of the accounts that have any, and skips the others. The mail and calendar pass is `visum collect`.

## Choosing the Mode

Set the wake-up channel in `assistant.ini` under `[notification] mode`. In order of recommendation:

1. **`command`, detached** (`detach = 1`): Visum starts a program of yours, typically a headless agent CLI, at each wake-up. It works with any account and needs neither a chat nor a bridge.
2. **`bridge`**: an external JSON stdin/stdout adapter you run, for a control thread.
3. **`notes`**: the owner's self-notes chat. This is the **Microsoft 365 case only**, not a default for every account.
4. **`none`**: nothing wakes the agent. The wake-ups stay open and are read on demand.

An absent mode is `notes` when a Microsoft 365 account is configured, and `none` otherwise. An unknown value is refused, with the list of accepted modes. `visum welcome` says so when the mode is `none`, and an unknown value is an error there too.

## 1. Mode `command` (Detached: a Headless Agent CLI)

```ini
[notification]
mode = command
wakeup_command = my-agent -p
detach = 1
```

- On each wake-up, Visum executes `wakeup_command` with the wake line (`wakeup N: reason`, ≤ 200 chars) as the **final argument**.
- Parsed with `shlex.split` and launched with **`shell=False`** (no shell injection, no `|`/`&&`; wrap complex logic in a small script). The key keeps its French name: `command` and `wake_command` are not read.
- **Use an absolute path** for the program (`/home/you/.local/bin/my-agent -p`), and inside your scripts: under `launchd` and `systemd` the scheduled passes run with a minimal `PATH`. `visum wakeup test` from a terminal uses the terminal's `PATH`, so it does not show this.
- Examples:
  - invoke a headless CLI agent (`claude -p`, `cursor-agent -p`, etc.) that reads `AGENTS.md` and runs `visum wakeup show N --json`;
  - send a desktop notification (macOS `terminal-notifier`, Linux `notify-send`, Windows PowerShell toast).
- **`detach = 1`** starts the command in a session of its own and does not wait for it: `timeout_s` does not apply, and the output goes to `wake.log`, next to the write journal. When the scheduled pass runs as a systemd service, the command gets a scope of its own (`systemd-run --user --scope`), or the end of the pass would kill it. If that fails, the wake-up is recorded as failed, never as started.
- **Without `detach`** (or `detach = 0`), Visum waits for the command and stops it after `timeout_s` seconds (default `30`); exit status and output are recorded in `reveil.notify_detail`. Fit for a short relay, not for an agent.
- **One agent at a time**: while the command started last still runs, a new wake-up stays open, and the next start announces it. A command that never ends therefore holds every wake-up: stop it. A program that hands its work to another process and exits is not followed.
- **Try the path before a real wake-up**: `visum wakeup test --dry-run` shows the argument list Visum would run; `visum wakeup test` runs the command once with the line `wakeup test`. The test reads the configuration as a real wake-up would, `detach` included.
- `visum help wake` prints the full page: ready command lines for the usual agent CLIs, and the first two calls a woken agent makes (`visum welcome --short`, then `visum wakeup show N --json`).
- No mode makes the code post a proposal card: the agent asks the owner on its own channel and records the answer with `visum proposal decide`. Automated-send reports are relayed to the agent (see *Reports of Automatic Sends* below).

## 2. Mode `bridge` (`ChannelBridge` — External JSON Stdin/Stdout Adapter)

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
- `owner_channel`: the owner's thread, a whole number: the auto-send reports are posted there, and an approval cited from another thread is accepted with a warning, when the bridge confirms its thread and its author. Required with the bridge.
- `owner_author`: who the owner is, as the bridge writes it in `author` (case and accents ignored); an approval from anyone else is refused (`wrong_author`). Required with `[approval] verify = bridge`.
- `timeout_s`: seconds to wait for the bridge (default `60`, at least `1`).
- `channel`: the thread wake-ups go to, sent as `channel` in the `wake` request; without it the request has no `channel` and the bridge chooses. It is not checked: a bridge may name its threads. Reports and approvals use `owner_channel`.
- When a call needs the bridge and keys are missing, one `config_invalid` error lists all of them.
- A section or a key that Visum does not read is ignored but reported as a warning (stderr; in `warnings` of the JSON envelope of `welcome` and `state`), with the key probably meant.

The bridge is run once per action, with **one JSON object on stdin** and **one JSON object on stdout** (`internal/connectors/bridge/`). The reply is a success only with `"ok": true`; fields not named below are ignored:

  1. `{"action": "wake", "channel": "...", "text": "..."}` → `{"ok": true}`. `channel` is `[bridge] channel` as text, only sent when set. `text` is one line of 1 to 200 characters (refused before any call otherwise); an optional `detail` string in the reply is recorded with the wake-up.
  2. `{"action": "post", "channel": "...", "text": "...", "summary": "...", "reply_to": ...}` → `{"ok": true, "message_id": ...}`. `channel` is `owner_channel` as text; `summary` (at most 200 characters) and `reply_to` are only sent when set (`reply_to` is set by no command today); `message_id` may be any JSON value and is kept as the reference of the message.
  3. `{"action": "ask", "channel": "...", "text": "...", "options": [...], "recommended": 1, "summary": "...", "to": "..."}` → `{"ok": true, "message_id": ...}`. The client supports it; no command of this version sends it yet.
  4. `{"action": "read", "channel": "...", "message_id": ...}` → `{"ok": true, "message": {"channel": "...", "author": "...", "text": "...", "created_at": "..."}}`, or `"message": null` when it does not exist. Read: `author` (a string, or an object with `handle`), `text` (or `content`, or `body`), `created_at`; `channel` (or `thread_id`) must be the thread asked when present, and is required when the approval comes from another thread than `owner_channel`: without it, the approval is refused as not found.
- A failure is a non-zero exit code (the reason is what the bridge wrote on stderr, else on stdout), or `{"ok": false, "error": "..."}`; also no output, output that is not a JSON object, an executable not found, or no answer within `timeout_s`. It is reported as `bridge_failed` (exit `4`) where a command needs the bridge. A `read` failure whose text holds `denied` or `refus` is reported as an approval that cannot be verified.
- With `[approval] verify = bridge`, approvals can cite `--approval "fil N msg M"`, `--approval "thread N msg M"`, or `--approval "channel N msg M"`, verified via action `read` against `[bridge] owner_author`. By default (`verify = none`) the approval is declared and nothing is read.
- A trial database (`visum demo`) never uses these settings.

## 3. Mode `notes` (Microsoft 365 Accounts Only)

```ini
[notification]
mode = notes

[collect]
notes_chats = 48:notes
```

- Wake-ups and automated-send reports are posted in the owner's **self-notes chat** (`48:notes`, the Teams self-chat), prefixed with the signature mark (`🤖 Assistant`). `48:notes` is the Microsoft Teams identifier of that chat: it exists only for a Microsoft 365 account.
- The owner replies directly in that chat. Their reply:
  - wakes the agent (`owner`);
  - can be cited as the owner's approval (`--approval "notes <id>"`). By default (`[approval] verify = none`) the approval is declared and recorded as given; with `[approval] verify = notes` or `bridge`, it is verified locally in SQLite (must be authored by the owner, without the assistant prefix, and timestamped after the proposal card).
- No external server or bridge is required.
- Without a Microsoft 365 account there is no self-notes chat to post to: use `command`, `bridge` or `none`.

## 4. Mode `none` (No Wake-Up Channel)

```ini
[notification]
mode = none
```

- No channel wakes the agent. The wake-ups are kept in SQLite and listed by `visum welcome` and `visum to-handle`; `welcome` says that nothing wakes the agent.
- The agent is started on demand (see below) and reads them then.
- Reports of automatic sends are relayed to the agent (see below), never posted to a chat.

## Several Agents: One Wake-Up Path per Client Key

An install may run several agents, each with its own client key (`visum client-key create --label NAME --role ROLE`). By default they all share one wake-up path, the **main** one. Subscribing a key gives it a path of its own:

```sh
visum client-key subscribe 3 --space lab           # also --account A, --topic T; each repeatable
visum client-key subscribe 3 --reason owner        # woken whenever the owner writes
visum client-key wake 3 --command "lab-agent -p" --detach
visum client-key unsubscribe 3 --space lab         # or --all
```

- **What a key gets**: the messages of the accounts, spaces and topics it subscribed to, whatever the reason, and every wake-up of the reasons it subscribed to. A message two keys subscribed to wakes both. What no key subscribed to stays on the main path, so nothing is lost. `owner` wake-ups go by the `owner` reason alone. With no subscription at all, everything works as with a single agent.
- **Reach**: a key is never woken for a message outside its reach (`client-key scope`), read again at each pass; a subscription outside it wakes nothing, and `subscribe` says so. **Who counts a conversation at a checkpoint**: each key subscribed to `checkpoint` takes the conversations of its reach or, with no reach, those its account, space and topic subscriptions name. A key with no reach, and the main path, count what they take and what no other key takes. `to-handle --checkpoint` lists everything and says which agent takes what (`taken_by`). A key with a reach that subscribes to `--reason checkpoint` gets its own checkpoint, at the hours of its accounts and counted from its reach alone, and none when nothing waits there; a `health` wake-up goes only to a key without a reach. If the agent of a key stops running, remove its subscription or revoke the key and everything comes back. Sends waiting on the shared checkpoint still wake the main path.
- **Each path has its own** open wake-up, pace and reminders: a conversation held back for one key still wakes another.
- **Wake command of a key**: the program Visum runs for its wake-ups, whatever `[notification] mode` says; the line, `--detach` and `timeout_s` work as in mode `command`. Each key has its own "one agent at a time", with its log beside `wake.log` (`wake-key-3.log`). `--clear` removes it. Since it is a program Visum runs, **only the owner's terminal writes it**: a call through the socket or with any client key is refused (`console_only`). `client-key list` shows it.
- **A key without a wake command** is woken through the main channel, its label in front of the line: `[lab-agent] wakeup 12: urgent`. The reports of automatic sends that a subscribed key makes carry the same label, so the owner knows which agent writes in their thread.
- **Reads**: with its key, a subscribed agent sees only its own wake-ups in `wakeup list|show|close`, `welcome`, `state`, `to-handle` and `brief --today`; an agent without a subscription sees those of the main path. The key is needed for that in open mode too (`--client-key` or `VISUM_CLIENT_KEY`), and a wrong one is refused. On the owner's terminal, without a key, `wakeup list` and `wakeup show` give all of them, with `client_key` naming whose each is.
- **When a key stops**: revoking it, or removing its last subscription, gives its open wake-ups back to the main path, which announces those nobody had read. Revoking it, or removing its `checkpoint` subscription, also gives what it had not reported back to the shared checkpoint.
- **Each key subscribed to `checkpoint` has its own checkpoints**: it lists and marks its own sends only, everything else staying on the shared checkpoint, so no agent hides anything from another ([REFERENCE.md](../reference/REFERENCE.md#protected-mode-access_mode---client-key)). The keys are told apart in protected mode only. Always keep one key that is not subscribed to `checkpoint` (or a call without a key, in open mode) to read the shared checkpoint. A limited key without that subscription sees its to-read groups age with the main agent's checkpoints: subscribe it when its agent reads them.
- **Who acknowledges and closes**: only the key a wake-up belongs to acknowledges it, by its first `wakeup show`; the owner's terminal looking at it does not. A key closes its own wake-ups and no other, with or without a reach (role `drafter` or above). The owner's terminal may close any.
- **A checkpoint that joins an open wake-up** is named in its detail, with its numbers of now. Closing that wake-up does not close the checkpoint: the answer says so and gives the command. `checkpoint close` takes the last checkpoint already due: an hour named before it has come today (`--checkpoint 17h` in the morning), or no hour during the night, closes the day before's.

Two limits:

- Narrowing the reach of a key does not take back the messages already in its open wake-ups; what the key reads is cut to the new reach at once.
- A message is handled once for everyone: when one key closes it (`wakeup close --messages`, `message qualify`) while the pace of another still holds it back, the other is no longer woken for it.

## When a Checkpoint Wakes

- **The first checkpoint of the day** wakes for everything that waits.
- **The next ones wake only for something new** since the previous one: a message that arrived, an automatic send to report, or a follow-up now due. The detail says both: `13h checkpoint: new non_urgent=1 (waiting in all: non_urgent=3)`. Cases due and proposed mandates are counted, but do not wake on their own after the first.
- **Its numbers may differ from the list of `to-handle --checkpoint`**, which shows every waiting conversation: the wake-up counts messages, not conversations, and leaves out those another wake-up already announced, those another agent takes and those of an account that does not ring at this hour. `to-handle --checkpoint current` reads the whole list at any time.
- **A conversation to read ages** only with a checkpoint the agent saw: its wake-up read or closed, or `checkpoint close` run since. A checkpoint that passed unseen does not count.

## Reports of Automatic Sends

An automatic send (a mandate lets Visum send without a pre-flight by the owner) produces a report. Where it goes depends on the mode:

- `bridge`: the bridge's owner thread (`owner_channel`);
- `notes`: the self-notes chat;
- `command` and `none`: no chat is tried. The answer of the send is JSON with `report.relay: true` and `report.text`, the text composed by the code and already marked, to pass on to the owner; there is no warning. The send stays in `visum report deliveries` until a checkpoint closes it.

The agent passes `report.text` to the owner **as it is**, without rewording it: it is the code's account of the send. See [ASSISTANT.md](ASSISTANT.md#reports-of-automatic-sends).

## On-Demand Usage (No Wake-Up Needed)

- Keep collection running in the background and open your AI agent whenever you want ("catch me up").
- The agent runs `visum welcome --short`, then `visum to-handle`, and reads each item at the source before proposing drafts.
- An MCP client ([INSTALL.md](INSTALL.md), "Connect an MCP client") is another on-demand surface: `visum mcp` serves Visum's commands over stdio, but it never pushes. Wake-ups and hooks remain tied to the CLI and scheduler setup described above; an MCP session simply starts by calling `welcome` / `to_handle`.

## Built-In Safety Guards (Self-Notes Writes)

The self-notes notification is the only write performed by code without an agent, and it is strictly constrained:

- **Single target**: only the owner's private self-notes chat; no other channel is reachable.
- **Always marked** (`🤖 Assistant`): prevents self-triggering wake-up loops.
- **Full pre-flight & audit trail**: recorded in `preflight`, `send`, and `ecritures.log`.
- **Hourly rate limit**: `hourly_cap` (default `20`); excess wake-ups stay in SQLite and are summarized on the next notification.
- **Kill switch**: `visum auto suspend` immediately halts all automated sends and notifications (`visum auto state`, `visum auto resume`).

To silence `incoming_message` wake-ups without changing phase: `visum wakeup incoming disable --approval "notes <id>"`.
