> [Version française](../fr/CONNECTEUR_BLUESKY.md)

# Bluesky Connector (`bluesky`)

> **Verification status**: this connector has been verified **offline on synthetic fixtures and the Visum contract suite only, and has not yet been tested on a real Bluesky account**.

Connects Visum to **Bluesky Direct Messages** over the AT Protocol XRPC API using only the Go standard library (`internal/connectors/bluesky/`), through the shared REST client (`internal/connectors/client.go`).

This connector is **optional**: it composes freely beside Microsoft 365, Gmail, IMAP, JMAP, CalDAV, SMS, WhatsApp, Google Messages, Lark, and Mattermost accounts in the same Visum database and the same `assistant.ini`.

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates and writing styles. Plain text only (`TEXTE_BRUT = True`, `TEXTE_MAX = 1000` runes, `10000` bytes), no inline images, no attachments, no reactions, no mail, no calendar, no public Bluesky feed (direct messages only), no new conversation creation (`OpenChat`), and **direct sending stays closed until the owner sets `ENVOI=direct`** in the vault.

## Prerequisites: create a Bluesky App Password

In your Bluesky account:

1. Open **Settings -> Privacy and Security -> App Passwords**.
2. Create a new App Password (for example `visum`).
3. **Check the "Allow access to your direct messages" option** before creating the App Password.
4. Copy the generated App Password (`BLUESKY_APP_PASSWORD`).

If direct message access is not enabled on the App Password, Bluesky rejects chat calls with `Bad token scope`. An existing App Password cannot be edited later: you must create a new one with direct message access enabled.

## Step-by-step setup

### 1. Declare the space and account in `assistant.ini`

Multi-space and multi-account instances share one SQLite database and one `assistant.ini`:

```ini
[espace.social]
nom = Social
categorie = perso
actif = 1

[compte.bsky-perso]
espace = social
provider = bluesky
envoi_mode = brouillon
```

### 2. Store settings in the vault (never in `assistant.ini`)

```bash
visum connection --settings --connector bluesky
```

Accepted keys, one `KEY=value` per line on stdin:

- `BLUESKY_HANDLE` (required): your Bluesky handle (or DID).
- `BLUESKY_APP_PASSWORD` (required): the Bluesky App Password created with direct message access enabled. Stored only in the SQLite vault and never displayed or logged.
- `BLUESKY_PDS_URL` (optional, default `https://bsky.social`): Personal Data Server base URL (any trailing `/xrpc` suffix is stripped). Must use `https://` (or `http://` on local loopback or private network), with no embedded credentials, query string, or fragment.
- `ENVOI` (optional): set to `direct` only when the owner deliberately opens direct sending; anything else keeps direct sending closed (`brouillon`).

Check the stored connection state (read-only, never prints secrets or App Passwords):

```bash
visum connection --state --connector bluesky
```

### 3. Session and AT Protocol routing

Authentication calls `com.atproto.server.createSession` on `BLUESKY_PDS_URL`. When the returned `didDoc` declares a `#atproto_pds` service endpoint, subsequent calls follow that PDS URL; chat XRPC calls are routed with the header `Atproto-Proxy: did:web:api.bsky.chat#bsky_chat`.

### First collection

The chats are read by `visum collect --teams`: the option keeps its historical name and covers every chat connector. `visum collect` alone reads mail and calendars, which this connector does not have, and says that nothing was read. Agree with the owner how far back to look in the history, then run:

```bash
visum collect --teams --account bsky-perso
```

The scheduled chat pass of the [install guide](INSTALL.md) runs the same command every minute.

## Social network behavior (`SocialNetwork: true`)

Bluesky declares `SocialNetwork: true` (`channel_kind: "social_network"`). First contacts from strangers on Bluesky wait at the checkpoint instead of immediately waking the agent.

## Write safety and opening direct send

Direct sending is **closed by default**. When closed, `visum send` refuses with zero HTTP calls until the owner enables direct sending with `ENVOI=direct` via `visum connection --settings --connector bluesky`.

Even with `ENVOI=direct`, every outbound message goes through `visum preflight open`, `visum preflight confirm`, and `visum send --proposal ID --preflight PF-N`, and `ReadChat` re-reads the conversation live before sending.

**Replies are not attached to a specific message.** `visum send` passes only the conversation reference (`bsky:<convoId>`) to the connector, so an answer arrives in the conversation without a `replyTo` target. The connector itself accepts a `bsky:<convoId>:<replyToMessageId>` target, but no Visum command passes one today. Plain text is capped at `1000` runes and `10000` bytes.

## Exact capabilities and current limits

- **Initial and incremental collection**: initial collection reads `chat.bsky.convo.listConvos` and `chat.bsky.convo.getMessages`, then incremental passes poll `chat.bsky.convo.getLog` (`logCreateMessage` entries) using an account-wide revision cursor. On `ExpiredToken` during read calls, the connector refreshes the session and retries once; write calls are never replayed.
- **Conversations and members**: supports direct (`chat_1a1`) and group (`chat_groupe`) conversations using `bsky:` references, paginated history backfill (`visum collection history --connector bluesky`, via `getMessages` and `cursor`), and conversation member listing (`ChatMembers` via `getConvo`).
- **Current limits**:
  - no attachments or inline images;
  - no reactions;
  - no HTML sending or rich-text facets (plain text only, up to `1000` runes / `10000` bytes);
  - no mention detection (`MentionsOwner` is not implemented);
  - no opening of new conversations (`OpenChat`);
  - no mail or calendar;
  - no public Bluesky feed (direct messages only);
  - **not yet tested on a real Bluesky account**.
