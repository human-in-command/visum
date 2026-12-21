> 🇫🇷 [Version française](../fr/PIEGES_GRAPH.md)

# Microsoft Graph & Tenant Gotchas

Observed in production and already handled in `internal/connectors/m365/`. Keep this reference handy when reading warnings from `visum state`.

## Teams Chats

- **`lastUpdatedDateTime` on chats is unreliable** (active chats can report timestamps months old). Visum reads `lastMessagePreview` via `$expand=lastMessagePreview,members&$top=50` (paginated, up to 30 pages).
- **Combining `$select` on `/me/chats` fails** (`400 BadRequest`): Visum uses the minimal URL without `$select`.
- **Previews only retain the last message**: if the owner replied last, a preceding message from someone else would be hidden. Whenever a chat moves, Visum reads all messages newer than the cursor. Beyond 100, the older ones are read on the next passes (250 per chat and 20 pages in all per pass), down to where the previous read stopped.
- **Chat messages only accept `lt` on `createdDateTime`**, with the matching descending `$orderby`.
- **Some chats return `403`**: skipped with a warning while collection continues.
- On some chats, `$select` on messages returns `400` or `500`: Visum falls back to an unfiltered call.
- **Phantom `@odata.nextLink` on the self-notes chat**: Graph sometimes returns a `nextLink` on an incomplete page whose next page fails with `500`. Visum treats any page shorter than `$top` as the last page and gracefully closes on `5xx` with a warning (repeated failures raise a `health` alert).
- **Self-notes chat (`48:notes`) is special**: `/members` returns `400`; it is collected separately by its well-known ID.
- Chat attachments are SharePoint/OneDrive share links; files not shared with the owner return `403`/`404` and are reported verbatim.

## Team Channels & Meetings

- **Teams team channels** (`/me/joinedTeams` → `/teams/{id}/channels` → `messages` and `replies`): collected read-only (standard, private, and shared channels where the owner is a member) with one cursor per channel and a 14-day initial window. Individual channels returning `403`/`404` are skipped and counted in warnings; an HTTP `429` yields the pass cleanly without failing collection. Writing or reacting to a team channel is not supported yet.
- **Meeting transcripts** are frequently disabled by tenant policy (`403`) and are not used.

## Who Wrote What (`sender`)

- **Graph signs every API-posted message with the owner's identity**, even when sent by an agent. Visum distinguishes the owner from the agent using its own `send` table, the `🤖 Assistant` prefix, and `ecritures.log`. Always read `sender`, never the display name.

## Email & Calendar

- Emails are collected from `/me/messages` (all folders), not just `/mailFolders/inbox`, so rules/folders do not hide notifications. Drafts, junk and deleted items are left out, with all their subfolders (read through `childFolders`). Each pass reads back to a known email or to the date already covered; beyond ten pages it warns and resumes from there on the next pass.
- **A mail taken out of junk keeps its old `receivedDateTime` and gets a new `id`**, so reading by date never sees it. Each pass lists the junk folders, remembers their mails (500 at most), and looks up by `internetMessageId` those that are gone.
- **An owner reply is only recognized in Sent Items** (`parentFolderId`): the sender address alone can be a draft or spoofed. A received copy of a mail that is also in Sent Items counts too.
- **`$search` on `/me/messages` cannot be combined with `$filter` or `$orderby`** (Graph returns `400`). Live mail search (`visum mail search`) quotes the query in `$search="…"` with `\` and `"` escaped, selects `bodyPreview` instead of `body`, filters out drafts, junk, and deleted items via folder IDs, and falls back to `/me/messages?$orderby=receivedDateTime desc` (`$top` 1..100, default 20) when the query is blank.
- Calendar requests send `Prefer: outlook.timezone="UTC"`: Graph returns timestamps without an explicit offset, in UTC.
- Meeting responses made directly in Outlook appear on the next collection pass.

## Rate Limits & Uncertain Writes

- On **`429 Too Many Requests`**, collection backs off automatically — do not retry manually in a tight loop.
- **Never replay an uncertain write** (POST, PATCH, DELETE): verify in Teams/Outlook first, then resolve the outcome with `visum delivery resolve`.

## Permissions & Admin Consent

- **Tenants that disable user consent** require an Entra administrator to grant admin consent; never attempt workarounds.
- Copy any `AADSTS…` error code **verbatim** into the IT support ticket.
- Inspect actual granted scopes from the local token (`visum connection --state`, `visum state`), never by probing APIs.
