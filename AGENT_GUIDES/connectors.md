# Connectors: Architecture, Multi-Account Routing, and Adding a Provider

Visum isolates every external messaging, mail, and calendar provider behind a modular connector layer under `internal/connectors/`. Core rules (`internal/core/`) never name a provider directly.

The contract, the connector table and the steps to add a provider are in [Write your own connector](../docs/guides/WRITE_A_CONNECTOR.md). What each connector covers, and how several accounts share one instance, is in the [reference](../docs/reference/REFERENCE.md#connectors).

## Built-In Connectors

A test keeps this table equal to the connector table of the code.

| Name | Label | Activation, limits |
|---|---|---|
| `m365` | Graph | [Install guide](../docs/guides/INSTALL.md), [Graph gotchas](../docs/reference/GRAPH_GOTCHAS.md) |
| `gmail` | Gmail | [Gmail](../docs/guides/GMAIL_CONNECTOR.md) |
| `imap` | IMAP/SMTP | [IMAP and SMTP](../docs/guides/IMAP_CONNECTOR.md) |
| `jmap` | JMAP (Fastmail) | [JMAP (Fastmail)](../docs/guides/JMAP_CONNECTOR.md) |
| `caldav` | CalDAV | [CalDAV](../docs/guides/CALDAV_CONNECTOR.md) |
| `sms_gateway` | SMS gateway | [SMS](../docs/guides/SMS_CONNECTOR.md) |
| `whatsapp` | WhatsApp (GOWA) | [WhatsApp](../docs/guides/WHATSAPP_CONNECTOR.md) |
| `gmessages` | Google Messages | [Google Messages](../docs/guides/GMESSAGES_CONNECTOR.md) |
| `lark` | Lark (Feishu) | [Lark (Feishu)](../docs/guides/LARK_CONNECTOR.md) |
| `mattermost` | Mattermost | [Mattermost](../docs/guides/MATTERMOST_CONNECTOR.md) |
| `bluesky` | Bluesky | [Bluesky](../docs/guides/BLUESKY_CONNECTOR.md) |
| `slack` | Slack | [Slack](../docs/guides/SLACK_CONNECTOR.md) |
| `demo` | demo | `visum demo`: calls nothing, sends nothing, stores no secret |

## Rules

**A connector is a source and a destination, never the owner's channel.** Connectors read messages and write to the people the owner talks to. The owner's wake-ups, the reports of automatic sends and the approvals go through `[notification] mode` (`command`, `bridge`, `notes` or `none`), not through a connector. The self-notes chat (`48:notes`) belongs to the `m365` connector only and is the Microsoft 365 case of `mode = notes`; no other connector provides it.

## Adding a New Connector

To add a channel (such as Slack, WhatsApp, Telegram, or Discord), read the full guide [docs/guides/WRITE_A_CONNECTOR.md](../docs/guides/WRITE_A_CONNECTOR.md) (French: [docs/fr/ECRIRE_UN_CONNECTEUR.md](../docs/fr/ECRIRE_UN_CONNECTEUR.md)); in short:

1. **Stay with the standard library**: implement `internal/connectors/<provider>/` with no new dependency.
2. **Keep parsing pure**: put payload normalization (UTC timestamps, sender attribution, attachments, recipients) in files with no network or database access, so it is fast and trivial to unit-test.
3. **Implement the contract**: satisfy the whole of `ConnectorRead` in `internal/core/connector_ports.go` (every method, including `ReadMail`, `ChatMembers`, `ListAttachments` and `ReadAttachment`: a source without them refuses with a `ConnectorError`), declare `ConnectorCapabilities`, and implement only the *extra* abilities beyond `ConnectorRead` that the provider actually supports, such as `ConnectorWrite` or `ConnectorReactions` (an absent one is refused by name; the registry refuses a declaration that does not match). The mail and attachment reads of `ConnectorRead` are not optional: a source without them still implements them and refuses.
4. **Store secrets only in SQLite**: accept settings and tokens through `visum connection --settings` / `visum connection` into the `secret` table. Never read/write unencrypted token files in the repo, and never leak tokens in logs or `ConnectorError` messages.
5. **Enforce write safety**:
   - Every outbound write function must take the `WriteAuthorization` of that write and call its `Permit` before anything else.
   - Default mail or high-impact connectors to draft-only (the `Drafts` capability) unless the owner explicitly enables direct send.
   - Report `core.CodeWriteUncertain` (`write_uncertain`) on timeout or `5xx` after a write request has left the machine so Visum locks the send reservation instead of retrying; never report it when failure is certain before send.
   - Return partial read failures (for example a single 403 chat) as warnings of the `Collect` result instead of aborting the whole pass.
   - **Kind of channel**: the kind of each channel comes from the type you give it (`chat_1a1`, `chat_groupe`, `canal_equipe` are instant messaging, `conversation_mail` a mailbox, `agenda` a calendar). A connector for a social network sets the `SocialNetwork` capability: a first contact there then waits for the checkpoint instead of waking the agent.
   - **Mention of the owner**: in a group or a channel, set `MentionsOwner` on each message: true when it names the owner personally, false when it does not (a mention of the whole channel is false), nil when the source does not tell. Never guess: only true wakes the agent where the level alone would not. A connector that fills it declares the `MentionsOwner` capability. Where the mention is unknown, a wake-up pace holds nothing back (visum#174). A direct message is a conversation of type `chat_1a1`: it always wakes whatever the pace.
6. **Register and document**: add **one entry** to the connector table `core.ConnectorCatalog` (`internal/core/connector_catalog.go`) and register the adapter in `newConnectorRegistry` (`cmd/visum/open_connector.go`); the lists that used to be hand-written derive from the entry. A few switches with real logic stay hand-written, and the locale keys are yours to write: the pure test `cmd/visum/connector_catalog_test.go` fails, naming the connector and the list, when something is missing. Follow the checklist of [docs/guides/WRITE_A_CONNECTOR.md](../docs/guides/WRITE_A_CONNECTOR.md#6-the-registration-checklist), and add an English activation guide under `docs/guides/` (plus its French twin under `docs/fr/`).
7. **Test offline with doubles**: add pure unit tests beside the adapter using synthetic fixtures, recorded exchanges, and the contract suite — including negative tests proving unauthorized or unconfirmed writes fail with exit code `3`. Never run tests against live user accounts.
