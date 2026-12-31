> [Version française](../fr/CONNECTEUR_MATTERMOST.md)

# Mattermost Connector (`mattermost`)

> **Verification status**: this connector has been verified **offline on synthetic fixtures and the Visum contract suite only, and has not yet been tested against a real Mattermost server**.

Connects Visum to a **Mattermost** server over the official REST API v4 using only the Go standard library (`internal/connectors/mattermost/`), through the shared REST client (`internal/connectors/client.go`).

This connector is **optional**: it composes freely beside Microsoft 365, Gmail, IMAP, JMAP, CalDAV, SMS, WhatsApp, Google Messages, and Lark accounts in the same Visum database and the same `assistant.ini`.

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates and writing styles. Plain text only (`TEXTE_BRUT = True`, `TEXTE_MAX = 4000`), no inline images, no attachments, no reactions, no mail, no calendar, no new channel creation (`OpenChat`), and **direct sending stays closed until the owner sets `ENVOI=direct`** in the vault.

## Server prerequisites

### 1. Enable Personal Access Tokens (Mattermost administrator)

In the Mattermost System Console:

1. Open **System Console -> Integrations -> Integration Management**.
2. Set **Enable Personal Access Tokens** to `true` and save.

### 2. Create a Personal Access Token (user account)

In your Mattermost user account:

1. Open **Profile -> Security -> Personal Access Tokens**.
2. Click **Create Token**, give it a description (for example `visum`), and copy the generated token (`MATTERMOST_TOKEN`).

## Step-by-step setup

### 1. Declare the space and account in `assistant.ini`

Multi-space and multi-account instances share one SQLite database and one `assistant.ini`:

```ini
[espace.work]
nom = Work
categorie = pro
actif = 1

[compte.mm-work]
espace = work
provider = mattermost
envoi_mode = brouillon
```

### 2. Store settings in the vault (never in `assistant.ini`)

```bash
visum connection --settings --connector mattermost
```

Accepted keys, one `KEY=value` per line on stdin:

- `MATTERMOST_URL` (required): base URL of your Mattermost server (trailing `/api/v4` is stripped if present). Must use `https://` (or `http://` on local loopback, private network, or Tailscale), with no embedded credentials, query string, or fragment.
- `MATTERMOST_TOKEN` (required): your Mattermost Personal Access Token. Stored only in the SQLite vault and never displayed or logged.
- `ENVOI` (optional): set to `direct` only when the owner deliberately opens direct sending; anything else keeps direct sending closed (`brouillon`).

Check the stored connection state (read-only, never prints secrets or tokens):

```bash
visum connection --state --connector mattermost
```

### First collection

The chats are read by `visum collect --teams`: the option keeps its historical name and covers every chat connector. `visum collect` alone reads mail and calendars, which this connector does not have, and says that nothing was read. Agree with the owner how far back to look in the history, then run:

```bash
visum collect --teams --account mm-work
```

The scheduled chat pass of the [install guide](INSTALL.md) runs the same command every minute.

## Write safety and opening direct send

Direct sending is **closed by default**. When closed, `visum send` refuses with zero HTTP calls until the owner enables direct sending with `ENVOI=direct` via `visum connection --settings --connector mattermost`.

Even with `ENVOI=direct`, every outbound message goes through `visum preflight open`, `visum preflight confirm`, and `visum send --proposal ID --preflight PF-N`, and `ReadChat` re-reads the channel live before sending.

**Replies land at the root of the channel.** `visum send` passes the conversation reference (`mm:<channel_id>`) to the connector, so answering a message that sits in a Mattermost thread does not post into that thread. The connector itself accepts a `mm:<channel_id>:<root_id>` target (`root_id`), but no Visum command passes one today. Plain text is capped at `4000` runes.

## Exact capabilities and current limits

- **REST API v4 polling collection**: polls `GET /api/v4/users/me/channels` and `GET /api/v4/channels/{id}/posts` using a per-channel `since` cursor in milliseconds (covering both new posts and edited posts). No real-time WebSocket connection is used.
- **Channel mapping**: Mattermost channel types map to Visum channel kinds as `D` -> `chat_1a1`, `G` -> `chat_groupe`, and `P` or `O` -> `canal_equipe`, using `mm:` references.
- **Personal mention detection**: `MentionsOwner` is set when a message mentions `@username` personally; broadcast mentions (`@all`, `@channel`, `@here`) do not wake as personal mentions.
- **History backfill and members**: paginated historical collection (`visum collection history --connector mattermost`, using `before`) and channel member listing (`ChatMembers`) are supported.
- **Current limits**:
  - no attachments or inline images;
  - no reactions;
  - no HTML sending (plain text only, up to `4000` runes);
  - no opening of new channels (`OpenChat`);
  - no mail or calendar;
  - **not yet tested against a real Mattermost server**.
