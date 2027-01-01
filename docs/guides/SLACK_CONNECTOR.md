> [Version française](../fr/CONNECTEUR_SLACK.md)

# Slack Connector (`slack`)

> **Verification status**: tried on a real Slack test workspace with two fictitious members: setup, first pass, collection (including a channel of more than 250 messages, 120 of them new between two passes), thread replies, mentions, links, history, one private send and errors. **Not tried**: group conversations, a large workspace, rate limits.

Connects Visum to a **Slack** workspace over the Slack Web API using only the Go standard library (`internal/connectors/slack/`), through the shared REST client (`internal/connectors/client.go`).

This connector is **optional**: it composes beside other connectors in the same Visum database and the same `assistant.ini`.

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates and writing styles. Plain text only, up to `4000` runes, and **direct sending stays closed until the owner sets `SEND_MODE=direct`** in the vault.

## Slack prerequisites

### 1. Create your own internal app

Visum ships no Slack app. Each owner creates their own internal app in their own workspace, at `api.slack.com/apps`.

This matters because Slack applies much lower limits on `conversations.history` and `conversations.replies` to an app that is not listed in its Marketplace and is installed outside the organization that built it (Tier 1: one request per minute and at most 15 messages per request). An internal app keeps the normal limits.

### 2. Grant user scopes

Add these scopes under **User Token Scopes** (not bot scopes):

| Use | Scopes |
|---|---|
| List conversations (all four are required: Visum asks for the four types in one call) | `channels:read`, `groups:read`, `im:read`, `mpim:read` |
| Read history and threads | `channels:history`, `groups:history`, `im:history`, `mpim:history` |
| Resolve display names (recommended; without it a person shows as `sl:<user_id>`) | `users:read` |
| Send, only when `SEND_MODE=direct` is set | `chat:write` |

A missing history scope stops the whole collection pass with an authentication error, not only the channels of that type.

Install the app to the workspace and copy the **User OAuth Token** (`xoxp-...`).

### Who can grant this

A member can create and install an app in their workspace if the workspace administrator does not restrict app installation. In a managed workspace, a workspace or organization administrator has to approve the app and its scopes.

## Step-by-step setup

### 1. Declare the space and account in `assistant.ini`

`assistant.ini` is `~/.config/assistant/assistant.ini` on Linux and macOS and `%APPDATA%\assistant\assistant.ini` on Windows ([install guide](INSTALL.md), section 5).

Multi-space and multi-account instances share one SQLite database and one `assistant.ini`:

```ini
[space.work]
name = Work
category = work
active = 1

[account.slack-work]
space = work
provider = slack
send_mode = draft
```

### 2. Store settings in the vault (never in `assistant.ini`)

```bash
visum connection --settings --connector slack
```

Accepted keys, one `KEY=value` per line on stdin:

- `SLACK_TOKEN` (required): your User OAuth Token. Stored only in the SQLite vault and never displayed or logged.
- `SLACK_API_URL` (optional, default `https://slack.com/api`): base URL of the Web API. Must use `https://` (or `http://` on local loopback, private network, or Tailscale), with no embedded credentials, query string, or fragment.
- `SEND_MODE` (optional): set to `direct` only when the owner deliberately opens direct sending; anything else keeps it closed.

Check the stored connection state (read-only, never prints the token; it does not call Slack):

```bash
visum connection --state --connector slack
```

### First collection

The chats are read by `visum collect --teams`: the option keeps its historical name and covers every chat connector. `visum collect` alone reads mail and calendars, which this connector does not have, and says that nothing was read. Agree with the owner how far back to look in the history, then run:

```bash
visum collect --teams --account slack-work
```

The scheduled chat pass of the [install guide](INSTALL.md) runs the same command every minute.

## Write safety and opening direct send

Direct sending is **closed by default**: the connector posts nothing until the owner sets `SEND_MODE=direct`. The pre-flight and `visum send` still read from Slack (account, members, conversation) before the refusal.

**Visum does not write in a channel** (public or private), neither a new message nor a reply: only one-to-one and group chats can be targeted, because a channel message is read by everyone in it.

Even with `SEND_MODE=direct`, a send goes through the usual guardrails: SHA-256 Pre-Flight (`visum preflight open`, `visum preflight confirm`), then `--approval` or an active mandate. Plain text is capped at `4000` runes.

**Replies land at the root of the conversation.** `visum send` passes the conversation reference (`sl:<channel_id>`) to the connector, so answering a message that sits in a Slack thread does not post into that thread. The connector itself accepts a `sl:<channel_id>:<thread_ts>` target (`thread_ts`), but no Visum command passes one today.

## Exact capabilities and current limits

- **Web API polling**: each pass calls `users.conversations`, `conversations.history`, and `conversations.replies` on parent messages that have new replies, with one cursor per conversation (`oldest_ts`, a ring of already seen references `vus`, and the newest reply read `fils_ts`). No Socket Mode and no real-time WebSocket.
- **Which conversations**: only the non-archived conversations the owner is a member of, as `users.conversations` returns them. Public channels the owner has not joined are not listed. The list stops after 10 pages of 200.
- **Bounded pages per pass**: each pass follows Slack pagination up to 5 pages of 100 messages per conversation, and 5 pages of 100 per thread, and warns when it stops there. A conversation read from its cursor goes on from where it stopped at the next pass; the first pass keeps the newest 500 messages only. The replies of a thread past 500 in one pass are not collected.
- **Threads watched**: a reply is collected on the next pass when its parent was posted less than three days before the newest message collected in the conversation **and** is among the 100 newest messages of the conversation. Those are read in one call. When they are all newer than the cursor, the pass also reads from the cursor (more calls for that conversation), so no message of the conversation is skipped. A reply to an older parent is not collected, unless it was also sent to the conversation. History backfill and live reads do not fetch thread replies.
- **Edits**: a message edited after the cursor has passed it is not collected again by polling.
- **Channel mapping**: `is_im` -> `chat_1a1`, `is_mpim` -> `chat_groupe`, `is_channel`, `is_group` or `is_private` -> `canal_equipe`, with `sl:` references. Archived channels are ignored.
- **Text**: a user mention reads as the person's name (the Slack ID when the name cannot be read), `<!channel>` as `@channel`, a channel as `#name` (its ID when the channel is not among yours), a link as its address, with its label in front when it has one. Emoji codes such as `:tada:` are kept as Slack sends them. In the field Visum reads, a `&lt;` or a `<@U…>` typed by hand cannot be told from a real one: the first reads as `<`, the second counts as a mention.
- **Senders**: the owner is recognized by Slack user ID only. A message with no user, or with a subtype other than `thread_broadcast`, `file_share` or `me_message` (system and `bot_message` entries among them), is skipped.
- **Personal mention detection**: `MentionsOwner` is set when a message mentions `<@USER_ID>` of the owner; broadcast mentions (here, channel, everyone) and user group mentions do not count as personal mentions.
- **History backfill, live reads, and members**: paginated history (`visum collection history --connector slack`) and on-demand reads (`visum message show --fresh`) cover one-to-one and group chats, **not channels**. The on-demand read does not find a thread reply again: "message not found at the provider" does not prove that the reply was deleted. No command lists the members: Visum reads them when it prepares a send (up to 5 pages of 200). The history creates no contact for Slackbot or for the owner's own chat.
- **Current limits**:
  - no attachments or images;
  - no reactions;
  - no HTML sending;
  - no opening of new conversations;
  - no mail or calendar;
  - no writing in channels;
  - **not tried on group conversations or a large workspace**.
