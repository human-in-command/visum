> [Version française](../fr/CONNECTEUR_SLACK.md)

# Slack Connector (`slack`)

> **Verification status**: this connector has been verified **offline on synthetic fixtures and the Visum contract suite only, and has not yet been tested against a real Slack workspace or sandbox**.

Connects Visum to a **Slack** workspace over the Slack Web API using only the Go standard library (`internal/connectors/slack/`), through the shared REST client (`internal/connectors/client.go`).

This connector is **optional**: it composes beside other connectors in the same Visum database and the same `assistant.ini`.

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates and writing styles. Plain text only, up to `4000` runes, and **direct sending stays closed until the owner sets `ENVOI=direct`** in the vault.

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
| Send, only when `ENVOI=direct` is set | `chat:write` |

A missing history scope stops the whole collection pass with an authentication error, not only the channels of that type.

Install the app to the workspace and copy the **User OAuth Token** (`xoxp-...`).

### Who can grant this

A member can create and install an app in their workspace if the workspace administrator does not restrict app installation. In a managed workspace, a workspace or organization administrator has to approve the app and its scopes.

## Step-by-step setup

### 1. Declare the space and account in `assistant.ini`

Multi-space and multi-account instances share one SQLite database and one `assistant.ini`:

```ini
[espace.work]
nom = Work
categorie = pro
actif = 1

[compte.slack-work]
espace = work
provider = slack
envoi_mode = brouillon
```

### 2. Store settings in the vault (never in `assistant.ini`)

```bash
visum connection --settings --connector slack
```

Accepted keys, one `KEY=value` per line on stdin:

- `SLACK_TOKEN` (required): your User OAuth Token. Stored only in the SQLite vault and never displayed or logged.
- `SLACK_API_URL` (optional, default `https://slack.com/api`): base URL of the Web API. Must use `https://` (or `http://` on local loopback, private network, or Tailscale), with no embedded credentials, query string, or fragment.
- `ENVOI` (optional): set to `direct` only when the owner deliberately opens direct sending; anything else keeps it closed.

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

Direct sending is **closed by default**: the connector refuses every send, without any HTTP call, until the owner sets `ENVOI=direct`.

Even with `ENVOI=direct`, a send goes through the usual guardrails: SHA-256 Pre-Flight (`visum preflight open`, `visum preflight confirm`), then `--approval` or an active mandate. Plain text is capped at `4000` runes.

**Replies land at the root of the conversation.** `visum send` passes the conversation reference (`sl:<channel_id>`) to the connector, so answering a message that sits in a Slack thread does not post into that thread. The connector itself accepts a `sl:<channel_id>:<thread_ts>` target (`thread_ts`), but no Visum command passes one today.

## Exact capabilities and current limits

- **Web API polling**: each pass calls `users.conversations`, `conversations.history`, and `conversations.replies` on parent messages that have replies, with one cursor per conversation (`oldest_ts` plus a ring of already seen references, `vus`). No Socket Mode and no real-time WebSocket.
- **Which conversations**: only the non-archived conversations the owner is a member of, as `users.conversations` returns them. Public channels the owner has not joined are not listed. The list stops after 10 pages of 200.
- **Bounded pages per pass**: each pass follows Slack pagination up to 5 pages of 100 messages per conversation, and 5 pages of 100 per thread. When more remain, the pass reports a warning; the cursor still moves forward, so some of those messages may never be collected by polling.
- **Old threads are missed**: `conversations.history` is asked from the channel cursor, so a reply posted in a thread whose parent message is older than that cursor is not collected. History backfill and live reads do not fetch thread replies either, so such a reply stays unseen unless it was also sent to the channel.
- **Edits**: a message edited after the cursor has passed it is not collected again by polling.
- **Channel mapping**: `is_im` -> `chat_1a1`, `is_mpim` -> `chat_groupe`, `is_channel`, `is_group` or `is_private` -> `canal_equipe`, with `sl:` references. Archived channels are ignored.
- **Senders**: the owner is recognized by Slack user ID only. A message with no user, or with a subtype other than `thread_broadcast`, `file_share` or `me_message` (system and `bot_message` entries among them), is skipped.
- **Personal mention detection**: `MentionsOwner` is set when a message mentions `<@USER_ID>` of the owner; broadcast mentions (here, channel, everyone) and user group mentions do not count as personal mentions.
- **History backfill, live reads, and members**: paginated history (`visum collection history --connector slack`), on-demand conversation reads, and member listing are supported. Member listing stops after 5 pages of 200.
- **Current limits**:
  - no attachments or images;
  - no reactions;
  - no HTML sending;
  - no opening of new conversations;
  - no mail or calendar;
  - **not yet tested against a real Slack workspace or sandbox**.
