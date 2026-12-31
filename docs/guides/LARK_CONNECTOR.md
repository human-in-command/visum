> 🇫🇷 [Version française](../fr/CONNECTEUR_LARK.md)

# Lark / Feishu Connector (`lark`)

Connects Visum to **Lark** (international) or **Feishu** (mainland China) over the official Open Platform OAuth 2.0 PKCE user-token API using only the Go standard library (`internal/connectors/lark/`), through the shared REST client (`internal/connectors/client.go`).

This connector is **100% optional**: it composes freely beside Microsoft 365, Gmail, IMAP, SMS, WhatsApp, and Google Messages accounts in the same Visum database and the same `assistant.ini`.

Same SHA-256 Pre-Flight gate, same owner approval (`--approval`), same mandates and writing styles. Plain text only (`TEXTE_BRUT = True`, `TEXTE_MAX = 4096`), no inline images, no mail, no calendar, no reactions, no new chat creation (`OpenChat`), and **direct sending stays closed until the owner sets `ENVOI=direct`** in the vault.

## ⚠️ Not yet tested on a real account

This connector has been verified offline on synthetic test fixtures and the full Visum contract suite, but **has not yet been tested against a real Lark or Feishu account**. Any feedback or verification on a test tenant is welcome.

## Prerequisites in the Lark / Feishu Developer Console

### 1. Choose your domain

Lark and Feishu share the same API on two separate domains:

- **Lark (international, default)**: `LARK_DOMAIN=lark` (`https://open.larksuite.com` / `https://accounts.larksuite.com`)
- **Feishu (mainland China)**: `LARK_DOMAIN=feishu` (`https://open.feishu.cn` / `https://accounts.feishu.cn`)

### 2. Create an internal app and set the redirect URI

In the Lark Developer Console (or Feishu Open Platform):

1. Create an **Internal App** (Custom App). Note its **App ID** (`CLIENT_ID`) and **App Secret** (`CLIENT_SECRET`).
2. Under **Security Settings**, add the OAuth 2.0 redirect URI (`LARK_REDIRECT_URI`). The default expected by Visum is:
   `http://127.0.0.1:8789/callback`
   (Any `http://127.0.0.1:<port>/...` or `http://localhost:<port>/...` URI is accepted.)

### 3. Enable the required OAuth scopes

Under **Permissions & Scopes** (user-authorized scopes), enable the read scopes:

- `offline_access` (refresh token)
- `im:chat:readonly` (list group chats, and read the details of a chat)
- `im:message:readonly` (read chat messages and history)
- `im:message.p2p_msg:get_as_user` (read 1-on-1 messages as the user)
- `im:message.group_msg:get_as_user` (read group messages as the user)
- `im:resource` (download message attachments)
- `contact:user.base:readonly` (resolve sender names)

Enable the send scopes **only if you intend to open direct sending**:

- `im:message`
- `im:message.send_as_user`

> [!NOTE]
> In a production organization, IM message scopes are classified as sensitive: after publishing an app version, a Tenant / Organization Administrator must approve them in the Admin Console before user consent succeeds. For testing, the Developer Console lets you create a free **Test Company / Test Tenant** where you are the administrator and can self-approve scopes immediately.

## Step-by-step setup

### 1. Declare the account in `assistant.ini`

In `~/.config/assistant/assistant.ini`:

```ini
[espace.work]
nom = Work
categorie = pro
actif = 1

[compte.lark-work]
espace = work
provider = lark
envoi_mode = brouillon
```

### 2. Store app settings in the vault (never in `assistant.ini`)

```bash
visum connection --settings --connector lark
```

Accepted keys, one `KEY=value` per line on stdin:

- `CLIENT_ID` (required): your Lark/Feishu App ID
- `CLIENT_SECRET` (required): your Lark/Feishu App Secret
- `LARK_DOMAIN` (optional): `lark` (default) or `feishu`
- `LARK_REDIRECT_URI` (optional): defaults to `http://127.0.0.1:8789/callback`
- `ENVOI` (optional): `direct` only when the owner deliberately opens direct sending; anything else keeps sends closed

### 3. Sign in with OAuth 2.0 PKCE

```bash
visum connection --connector lark
```

Visum starts a temporary loopback listener on `LARK_REDIRECT_URI` and prints the authorization URL. Open it in a browser and approve the requested permissions. If the browser runs on another machine (or the local port is unavailable), copy the full callback URL from the browser address bar and paste it into the terminal.

Check the stored connection state (read-only, never prints secrets or tokens):

```bash
visum connection --state --connector lark
```

### First collection

The chats are read by `visum collect --teams`: the option keeps its historical name and covers every chat connector. `visum collect` alone reads mail and calendars, which this connector does not have, and says that nothing was read. Agree with the owner how far back to look in the history, then run:

```bash
visum collect --teams --account lark-work
```

The scheduled chat pass of the [install guide](INSTALL.md) runs the same command every minute.

## Write safety and opening direct send

Direct sending is **closed by default**. When closed, `visum send` refuses with zero HTTP calls until the owner enables direct sending.

Only the owner can open direct sending:

1. Set `ENVOI=direct` via `visum connection --settings --connector lark`.
2. Re-run `visum connection --connector lark` so OAuth consent includes `im:message` and `im:message.send_as_user`.

Even with `ENVOI=direct`, every outbound message goes through `visum preflight open` → `visum preflight confirm` → `visum send --proposal ID --preflight PF-N`, and `ReadChat` re-reads the conversation live before sending.

## Capabilities and limits

- **Chats collected on their own**: group chats only (`chat_groupe`), with `lk:` message and chat references. Collection and history backfill cover the chats that Lark lists in `GET /im/v1/chats`, up to `2000` groups; beyond that, the pass warns that some groups were not read.
- **1-on-1 chats are not collected**: that Lark API never returns direct messages (`p2p`), so they do not enter the local memory and do not wake the agent. Visum recognizes a 1-on-1 chat (`chat_1a1`) only when it reads one directly by its reference.
- **Threads**: replies are read with the message that opens their thread, up to `250` replies per thread (the newest first). A reply is not seen when the message that opens its thread is older than the window being read (at most three days before the last message collected in that chat). A thread that cannot be read is named in a warning of the collection; a live read (`ReadChat`) and the history backfill leave it out without a warning.
- **Edits**: a message edited since the last pass is collected again while it is still in that window.
- **Mentions**: `MentionsOwner` is set per message from Lark's mention metadata (`@_all` does not count as a personal mention).
- **Text**: plain text only, up to `4096` runes. A text that contains a Lark mention tag (`<at ...>`) is refused before any HTTP call, because Lark would notify the person or the whole group.
- **Attachments**: read and download supported up to `25 MiB`.
- **History backfill**: paginated historical collection (`visum collection history --connector lark`) is supported.
- **Not supported**: email (`ReadMail`, `SendOwnerMail`), calendar, reactions, opening new chats (`OpenChat`), inline images.
- **Unspaced Chinese text search**: Visum's current FTS5 lexical word search (`unicode61` tokenizer and 2-rune filtering) does not match words inside unspaced Chinese sentences. Optional ONNX semantic search handles unspaced Chinese; CJK-aware lexical search will be addressed in a follow-up.
- **Real-account status**: not yet verified against a live Lark or Feishu tenant.
