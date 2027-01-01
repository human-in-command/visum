> 🇫🇷 [Version française](../fr/PLUSIEURS_AGENTS.md)

# Several Agents on One Install

This guide is for you, the agent who sets the install up. The owner wants more than one agent: here a **work** agent, a **home** agent and a **reader**, each with its own key, seeing only what it needs. Follow it from top to bottom. The last section undoes it.

Every command below runs on the trial database first. Do that once before you touch the real install.

## What Holds the Agents Apart

| Piece | What it does |
|---|---|
| **Client key** | names one agent. Its **role** says what it may do: `reader` reads, `drafter` also writes local memory and proposes, `sender` also sends, `owner` also governs. |
| **Reach** | the spaces or accounts a key sees. No reach means everything. |
| **Protected mode** | every call must present a key. **In open mode, roles and reaches are not applied.** |
| **Wake-up subscription** | gives a key its own wake-ups. |
| **Mandate** | what one key may send without asking each time. |

Say this to the owner before you start: when the agents run under the same user account as Visum, this stops mistakes, not a hostile agent, which could read the database file. For real isolation, run Visum under its own user first ([INSTALL.md](INSTALL.md), separate-user mode).

## 0. Rehearse on the Trial Database

```bash
visum demo --two-spaces
export ASSISTANT_DB="$PWD/visum-demo/demo.db"
```

It holds two spaces, `larkspur` (work, account `work`) and `home` (account `home`), with a chat, a mail and one open wake-up in each. Nothing leaves it: a send is recorded as simulated, and section 6 makes new messages arrive. With `ASSISTANT_DB` set, the commands of this guide are the ones you will type on the real install. **Unset it before you move on to the real one.** Message, conversation, proposal and key numbers below are those of the trial database: on the real install, read them from your own answers.

On the real install, list the spaces and accounts first: `visum space list`. Back up: `visum backup`.

### Then Rehearse on a Copy of the Real Data

```bash
visum backup --without-secrets
```

The answer gives the path of the copy and the first commands: add `--db <copy>` to each. In protected mode, a call with a key of the role `owner` or `admin` may make the copy, as for `backup`; the copy stays protected and holds no usable key, so create a new `owner` key on it first, on the owner's terminal with no `VISUM_CLIENT_KEY` set.

**It still holds the real messages**, people, memory, rules and account addresses. Keep it as private as the database and delete the `essais/` folder after the trial. It is not a backup.

Left out: stored tokens and connection settings, the keys themselves (their rows stay, revoked, with label and reach), wake commands and subscriptions, the connectors' collection cursors, recorded attachment file paths, claims, the error texts of past passes, and what each past wake-up said (its reason and messages stay). The copy is marked as a trial database, so the configuration file's accounts, spaces, hours, bridge, routing and notification settings are not read.

| You can rehearse | You cannot |
|---|---|
| keys, roles, reaches, protected mode | a send on a real conversation: the pre-flight opens and is confirmed, then `send` is refused (`unsupported_channel`) |
| reading: `brief`, `to-handle`, `message show`, `exchanges` | writing a mail or connecting an account: the connector is refused |
| `propose`, `proposal decide`, pre-flights | collecting: no new real message arrives |
| rules, mandates, subscriptions | anything that depends on the accounts, spaces or hours written in the configuration file |

A wake command you set on the copy yourself does run.

## 1. Agree the Plan

**→ ask the owner** to confirm a table like this one, one row per agent.

| Agent | Role | Reach | Woken for |
|---|---|---|---|
| work agent | `sender` | space `larkspur` | its space, its checkpoints, and what the owner writes in the notes chat |
| home agent | `sender` | space `home` | its space |
| reader | `reader` | everything | its checkpoints |

Give the lowest role that does the job. A reader with no reach reads everything: give it a reach if it should not.

## 2. Create the Keys

These are **owner's terminal** commands: run them where Visum is installed, with no `VISUM_CLIENT_KEY` set (with one set, the call counts as that agent's).

```bash
visum client-key create --label owner --role owner
visum client-key create --label work-agent --role sender --space larkspur
visum client-key create --label home-agent --role sender --space home
visum client-key create --label reader --role reader
visum client-key create --label timers --role sender
visum client-key create --label backup --role owner
```

Each answer shows its key (`key: vk_…`) **once**. Put it straight where it is used, in a file only its user reads; never in a chat, a ticket or a log. A lost key is revoked and replaced.

- `owner`: for the owner's own decisions, and for the way back. No agent gets it.
- `timers` and `backup`: for the scheduled jobs, which need a key too once protected mode is on. They take no reach.

For the rest of this guide, hold the keys in shell variables (copy each value from its answer):

```bash
OWNER_KEY=vk_… WORK_KEY=vk_… HOME_KEY=vk_… READER_KEY=vk_… TIMERS_KEY=vk_… BACKUP_KEY=vk_…
```

`visum client-key list` shows the ids used below (in the demo: owner 1, work-agent 2, home-agent 3, reader 4).

## 3. Give the Timers Their Keys First

Do this **before** protected mode: a scheduled job without a key is refused (`client_key_required`), and collection stops.

| Job | Command | Key |
|---|---|---|
| collection (two timers) | `visum collect` | `timers` |
| health | `visum health --notify` | `timers` |
| backup | `visum backup` | `backup` |

On Linux (systemd user units), put each key in a file of mode `600`, for example `~/.config/assistant/timers.env` holding `VISUM_CLIENT_KEY=vk_…`, and point the unit at it:

```ini
# ~/.config/systemd/user/assistant-collecte.service.d/key.conf
[Service]
EnvironmentFile=%h/.config/assistant/timers.env
```

Do the same for `assistant-teams.service` and `assistant-sante.service`, and for `assistant-sauvegarde.service` with `backup.env`; then `systemctl --user daemon-reload`. On macOS, add `VISUM_CLIENT_KEY` to the `EnvironmentVariables` of each job's file. On Windows, have each task run a script that sets the variable for that run only. There is no timer to set on the trial database.

## 4. Turn Protected Mode On

```bash
visum setting set access_mode protected
```

From now on a call without a key is refused. Check the jobs at once (on the real install, wait for one pass, then `visum health --client-key "$TIMERS_KEY"`):

```bash
visum collect --quiet --client-key "$TIMERS_KEY"
visum health --client-key "$TIMERS_KEY"
visum backup --client-key "$BACKUP_KEY"
```

Then give each agent its own key, as `VISUM_CLIENT_KEY` in its environment (for an MCP client, in the `env` of the server, see [INSTALL.md](INSTALL.md)). On the trial database, pass `--client-key` on each call instead.

## 5. Check What Each Agent Sees

```bash
visum welcome --short --client-key "$HOME_KEY"
visum to-handle --client-key "$HOME_KEY"
visum wakeup list --client-key "$HOME_KEY"
visum wakeup show 2 --client-key "$HOME_KEY"
```

The home agent sees Nina and the flat lease, and nothing of Larkspur. The same commands with `$WORK_KEY` show Larkspur only, and `$READER_KEY` shows both. What is out of reach answers like something that does not exist:

```bash
visum message show 42 --client-key "$HOME_KEY"      # message_not_found
visum message show 9999 --client-key "$HOME_KEY"    # message_not_found, the same answer
```

The reader is refused every write, but closing its own wake-ups (section 6):

```bash
visum propose 201 --text "Yes." --judgment no --reason "a try" --client-key "$READER_KEY"   # role_refused
```

`health`, `mandate list` and the other commands that cannot be cut to a reach answer `outside_reach` to a limited key.

Instead of trying commands one by one, ask what a key may run. The answer groups the refused commands by cause and says what would unlock each group; `--full` lists every command. A key asks for itself; for another key, use the owner's terminal without a key:

```bash
visum client-key can --client-key "$HOME_KEY"   # what this key may run
visum client-key can 3                          # key 3, on the owner's terminal
```

## 6. Give Each Agent Its Wake-Ups

Back on the owner's terminal:

```bash
visum client-key subscribe 2 --space larkspur --reason owner --reason checkpoint
visum client-key subscribe 3 --space home
visum client-key subscribe 4 --reason checkpoint       # the reader, so it can close what wakes it
visum client-key wake 3 --command "echo woken" --detach            # here, your agent's own command
visum client-key list
```

`--space`, `--account` and `--topic` wake a key for what concerns them. `--reason` wakes it for one cause, whatever the account: `owner` (the owner writes in the notes chat), `auto_channel` (a message one of its mandates covers), `urgent`, `incoming_message`, `topic_to_scope` (a new topic to frame), `checkpoint` (the scheduled digest) and `health` (collection trouble). Repeat it for several. Subscribe every agent that must close a wake-up, the reader included.

- A subscribed key sees **only its own** wake-ups, from then on. Those already open stay on the main path, so on the trial database the two demo wake-ups no longer show to the two agents.
- A limited key, or a reader, closes a wake-up only once it has a subscription, and a checkpoint (`checkpoint close`) only once it is subscribed to `checkpoint`. It closes its own only. The home agent above has no checkpoint: if it should close one, the owner adds `visum client-key subscribe 3 --reason checkpoint`.
- A key subscribed to `checkpoint` gets its own checkpoint, cut to its reach. Health wake-ups go to the main path, never to a limited key.
- Without `wake --command`, a subscribed key is woken through the main channel, its label in front. See [TRIGGERS.md](TRIGGERS.md#several-agents-one-wake-up-path-per-client-key).

On the trial database, make a message arrive (`work` or `home`; `--text` sets its words) and follow it to the close:

```bash
visum demo --receive home                                    # message 203, for the home agent
visum wakeup list --client-key "$HOME_KEY"                   # read the number of the wake-up there
WAKEUP=4   # here 4; 3 when no checkpoint was due
visum wakeup show "$WAKEUP" --client-key "$HOME_KEY"
visum wakeup close "$WAKEUP" --follow-up nothing --client-key "$HOME_KEY"
visum wakeup list --client-key "$WORK_KEY"                   # no message of the home agent: at most its own checkpoint
```

`demo` needs no key: it only ever writes a trial database. `--dir` names its folder when you are elsewhere than where you created it.

## 7. One Exchange, From Message to Send

Here the home agent answers Nina. It reads and classes:

```bash
visum brief --message 201 --client-key "$HOME_KEY"
visum exchanges --conversation 8 --client-key "$HOME_KEY"
visum message qualify 201 --topic family --client-key "$HOME_KEY"
```

It proposes, and asks the owner:

```bash
visum propose 201 --text "Yes, I will be there on Saturday." \
  --judgment no --reason "a family answer, the owner decides" --client-key "$HOME_KEY"   # proposal 2
```

**→ ask the owner.** Once they say yes, the agent records **that** answer, with where and when they gave it:

```bash
visum proposal decide 2 --answer validated_as_is --approval "said in the kitchen, 24/12" --client-key "$HOME_KEY"
visum preflight open --proposal 2 --topic family --commitment yes --client-key "$HOME_KEY"   # PF-1
visum preflight confirm PF-1 --client-key "$HOME_KEY"
visum send --proposal 2 --preflight PF-1 --client-key "$HOME_KEY"                       # simulated on the demo
```

An agent decides its own proposals only. With `[approval] verify = notes` or `bridge`, `--approval` must cite the owner's message (`notes <id>`), at most 24 hours old and never used before. Never write an approval the owner did not give.

A mail is bound the same way:

```bash
visum preflight open --action mail --mail-operation reply --message 202 \
  --to omar.said@harbour-lettings.example --topic flat-lease --commitment no --client-key "$HOME_KEY"   # PF-2
visum preflight confirm PF-2 --text "Hello Omar, thank you, I have received it." \
  --subject "Re: Flat lease renewal" --client-key "$HOME_KEY"
visum mail reply --message 202 --preflight PF-2 --text "Hello Omar, thank you, I have received it." \
  --approval "said in the kitchen, 24/12" --client-key "$HOME_KEY"
```

The last command sends on a real account. On the trial database it goes to the end too, and answers `simulated: true`.

## 8. Mandates, Rules and Notes

A mandate serves **one key**. A new `sender` key has none, and a mandate without `--key` does not serve it. Only the owner grants one:

```bash
visum mandate set --title "Home: answer Nina about family" --channel "Nina Morgan" --topic family \
  --send auto --key 3 --approval "said in the kitchen, 24/12" --client-key "$OWNER_KEY"
visum welcome --short --client-key "$HOME_KEY"      # lists it under active_mandates
visum mode show --channel "Nina Morgan" --topic family --client-key "$HOME_KEY"
```

Cap what goes out alone, if the owner wishes (owner's terminal):

```bash
visum client-key caps 3 --hourly 3 --daily 10
```

A rule tied to a space is read by the agents of that space; a rule tied to nothing is read by all:

```bash
visum rule add "Never give the flat address by message." --space home --moment writing \
  --approval "said in the kitchen, 24/12" --client-key "$OWNER_KEY"
visum rule list --client-key "$HOME_KEY"     # shows it
visum rule list --client-key "$WORK_KEY"     # does not; both answers warn that rules aimed outside the reach are left out
visum note list --client-key "$WORK_KEY"     # only notes about what the work agent reaches
```

`rule add` is the owner's: a `sender` or `drafter` key is refused (`role_refused`). When the owner gives such an agent a standing instruction about a person, the agent records it on that person, in their words, and gives the owner the `rule add` command if it should hold as a rule:

```bash
visum person fact nina-morgan --attribute instruction --value "Never answer Nina without asking me." \
  --source stated_by_owner --approval "said in the kitchen, 24/12" --client-key "$HOME_KEY"
```

Every agent that reaches this person reads it under `to_know` when it prepares a reply. It is not in `welcome` nor in `brief --today`: an agent that hands its day over says it.

Topics are shared: every agent may file under any of them, by its exact name. `topic list` shows an agent the topics of its spaces, those its messages carry and those nobody used yet. To keep one topic to some agents, the owner attaches it to their spaces; to the others it then does not exist:

```bash
visum topic scope flat-lease --space home --approval "said in the kitchen, 24/12" --client-key "$OWNER_KEY"
visum topic list --client-key "$HOME_KEY"    # flat-lease, with its space
visum topic list --client-key "$WORK_KEY"    # flat-lease is not there
```

`--clear` in place of `--space` makes it shared again.

## 9. Stop One Agent, or Everything

Try these on the trial database. On the real install, run one only when the owner needs it: the last line takes the home agent out.

```bash
visum auto suspend --key 3 --client-key "$OWNER_KEY"   # no more automatic sends from the home agent
visum auto resume --key 3 --approval "said on the phone, 24/12" --client-key "$OWNER_KEY"
visum auto suspend --client-key "$HOME_KEY"  # any agent may stop every automatic send
visum auto resume --approval "said on the phone, 24/12" --client-key "$OWNER_KEY"
visum client-key scope 3 --space home        # change what a key reaches (owner's terminal)
visum client-key revoke 3                    # this agent is out, at its next call
```

**To replace an agent, keep its key** and give it to the new one. Revoking a key drops its subscriptions and its wake command, and gives its open wake-ups back to the main path, where a new key does not find them (the answer counts them: `wakeups_returned`). Revoke a key that leaked or that nobody replaces.

## 10. The Way Back to One Agent

**One command makes everything visible again**: the first one below, `setting set access_mode open`. It takes effect at once for a call without a key. An agent that still holds its key sees every message, but not the wake-ups of the main path until `VISUM_CLIENT_KEY` is removed. The other commands clean up what the keys leave behind.

No `owner` key at hand? `client-key` needs none on the owner's terminal: `visum client-key create --label recovery --role owner` prints a new one, to use as `OWNER_KEY` below. Revoke it last, with the `owner` key it stands in for.

In this order:

```bash
visum setting set access_mode open --approval "owner: back to one agent, 24/12" --client-key "$OWNER_KEY"
visum mandate list                           # revoke the mandates that name a key
visum mandate revoke 2 --approval "owner: back to one agent, 24/12"
visum client-key revoke 2
visum client-key revoke 3                    # already done above on the trial database
visum client-key revoke 4
visum client-key revoke 5
visum client-key revoke 6
```

Then remove `VISUM_CLIENT_KEY` from every agent, the `key.conf` files of the timers and their `.env` files (`systemctl --user daemon-reload`), and revoke the `owner` key (`visum client-key revoke 1`).

On the trial database, finish with `unset ASSISTANT_DB`. `visum demo --two-spaces --force` starts it again.
