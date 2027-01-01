> 🇫🇷 [Version française](../fr/ECRIRE_UN_CONNECTEUR.md)

# Write Your Own Connector

This guide takes a contributor from an empty folder to a connector that is registered, tested offline and documented. It is written for a **chat or messaging source** (the usual case: a bridge or an API that gives conversations), and says where a mail or calendar connector differs.

Read first: [`AGENTS.md`](../../AGENTS.md) and [`AGENT_GUIDES/connectors.md`](../../AGENT_GUIDES/connectors.md) (design rules), [`AGENT_GUIDES/testing.md`](../../AGENT_GUIDES/testing.md) (offline tests only), [`AGENT_GUIDES/workflow.md`](../../AGENT_GUIDES/workflow.md) (branch, pull request, CI).

Examples to read beside this guide, from the smallest chat connector to the largest:

| Example | Package | Guide |
|---|---|---|
| SMS gateway | `internal/connectors/smsgateway/` | [SMS_CONNECTOR.md](SMS_CONNECTOR.md) |
| WhatsApp (bridge) | `internal/connectors/whatsapp/` | [WHATSAPP_CONNECTOR.md](WHATSAPP_CONNECTOR.md) |
| Google Messages (bridge) | `internal/connectors/gmessages/` | [GMESSAGES_CONNECTOR.md](GMESSAGES_CONNECTOR.md) |
| Mail: IMAP, Gmail | `internal/connectors/imap/`, `gmail/` | [IMAP_CONNECTOR.md](IMAP_CONNECTOR.md), [GMAIL_CONNECTOR.md](GMAIL_CONNECTOR.md) |
| Mail: JMAP | `internal/connectors/jmap/` | [JMAP_CONNECTOR.md](JMAP_CONNECTOR.md) |
| Calendar: CalDAV | `internal/connectors/caldav/` | [CALDAV_CONNECTOR.md](CALDAV_CONNECTOR.md) |
| Lark (Feishu) | `internal/connectors/lark/` | [LARK_CONNECTOR.md](LARK_CONNECTOR.md) |
| Mattermost | `internal/connectors/mattermost/` | [MATTERMOST_CONNECTOR.md](MATTERMOST_CONNECTOR.md) |
| Bluesky direct messages | `internal/connectors/bluesky/` | [BLUESKY_CONNECTOR.md](BLUESKY_CONNECTOR.md) |
| Slack | `internal/connectors/slack/` | [SLACK_CONNECTOR.md](SLACK_CONNECTOR.md) |

## 0. Rules that never bend

- **Standard library only**, no new dependency. HTTP goes through the shared client (`internal/connectors/client.go`).
- **An adapter executes and reports facts.** It never decides whether a write is allowed: the pure rules of `internal/core` do.
- **People keep control of their messages.** They go from the person's own account to the person's own computer. A connector never passes them through the servers of a third party, whatever that party promises. A bridge runs on the person's machine.
- **Nothing to buy, nothing closed.** A bridge or a tool that a connector needs is free software, which anyone can read and check, and costs nothing, to try it as to use it.
- **No test touches the network, a real account, a database or a server.** Fixtures are synthetic.
- **Secrets live in the SQLite vault only**, never in a file of the repository, a log or an error message.
- A new connector is a public contribution: follow the contribution rules of the organization (`CONTRIBUTING.md` and `AI_POLICY.md` in `human-in-command/.github`) and [`AGENT_GUIDES/workflow.md`](../../AGENT_GUIDES/workflow.md).

## 1. The contract

Three files in `internal/core/` are the whole contract:

| File | What it holds |
|---|---|
| `connector_ports.go` | `ConnectorCapabilities`, the read port `ConnectorRead`, the write port `ConnectorWrite`, and one small interface per optional ability |
| `connector_types.go` | The values exchanged: `CollectRequest`, `Collection`, `ConnectorCursors`, `SourceChannel`, `SourceMessage`, `ChatQuery`… |
| `connector_writes.go` | `WriteAuthorization`, `ChatMessageWrite`, `WriteReceipt`… |

**`ConnectorRead` is not optional.** Every connector implements all of it, because the compiler checks it: `Capabilities`, `Rights`, `Owner`, `Collect`, `ReadChat`, `ReadMail`, `ChatMembers`, `ListAttachments` and `ReadAttachment`. A chat source that has no mail or no files still has these methods: it **refuses** them with a `core.ConnectorError` (see `unsupported()` in `internal/connectors/whatsapp/whatsapp.go`), never with a panic or an empty success. What is truly optional are the extra interfaces (`ConnectorWrite`, `ConnectorChatOpener`, `ConnectorReactions`, `ConnectorMailWrite`, `ConnectorSendMode`, `ConnectorHistoryChats`…): a caller asks for one, and an absent one is refused by name.

`connectors.Registry.Open` checks the declaration (`DeclarationGaps` in `internal/connectors/registry.go`) and refuses an adapter that:

- names itself differently from the name it was registered under (`Capabilities().Source`);
- has no `Label`, or `CanRead` false;
- implements `ConnectorWrite` without `CanWrite`, or the reverse; or declares `CanSend` without `CanWrite`;
- declares `Drafts` without `ConnectorMailWrite`.

Values are normalized by the adapter: UTC ISO timestamps, plain-text bodies, one stable reference per message and per conversation. **References are unique across the whole database, not per connector**: give them a prefix of your own (`RefPrefix`, for instance `wa`, `gm`, `sms`) and put in them whatever makes them unique across your accounts.

Capabilities worth a decision for a chat source: `Chats: true`; `RoutesByChannel` (the channel says which account sends); `PlainTextOnly` and `MaxTextRunes`; `SocialNetwork` (a first contact from a stranger waits for the checkpoint instead of waking the agent: set it where anyone can write to the owner); `MentionsOwner` (only if every group message really tells whether it names the owner; never guess).

## 2. Settings and secrets

- The adapter reads its settings from the vault through the `Environment` it is opened with (`Secrets`, `Config`, `Clock`, `Translator`, `Transport`). It reads **no environment variable, no file and no clock of its own**, and `Open` makes **no network call**.
- Settings are stored by `visum connection --settings --connector <name>`. The accepted keys are the `AppKeys` of your entry in the connector table (`internal/core/connector_catalog.go`, see the checklist).
- Redact everything: give your connector and settings types `String`, `GoString`, `Format` and `MarshalText` methods that print no field (see `whatsapp.Connector`), and never put a secret in a `ConnectorError` reason. The contract suite plants synthetic secrets (`Suite.SecretSettings`) and fails if one shows in an error or a log.
- `SEND_MODE` is the conventional setting that opens direct sending. A chat connector is **closed by default**: it sends only when the owner sets `SEND_MODE=direct` (see `DraftOnly` and the `SendClosedKey` of your table entry below).

## 3. Collect and cursors

`Collect` runs one pass and returns a `Collection`: channels, messages (sorted, the owner's included), warnings and the **next cursors**.

- `visum collect` runs the **mail and calendar** pass (`PassKindMails`); it does not read chats. `visum collect --teams` runs the **chats** pass (chats, notes chat, hot chats) for every account whose connector declares `Chats`; the name is historical. The complete pass (every section) exists only to seed an account for the first time. A chat connector is therefore read by the chats pass and by the seeding, and its `chats` cursor is written by those two.
- **The store keeps only the cursor sections that the pass owns.** The list is fixed in `core.CursorSectionsForPass` (`internal/core/collect_cursors.go`):
  - chat pass: `chats`, `canaux_equipe`, `canaux_equipe_le`, `canaux_equipe_incomplet`, `canaux_equipe_pause_jusqu_a`, `canaux_equipe_reprise_depuis`, `notes`;
  - mail pass: `mails_vus`, `mails_reprise`, `mails_indesirables`, `agenda`;
  - complete pass (seeding only): all of them.
  
  `v` and `limites_signalees` are always kept. **Any other key you return is silently dropped**: your next pass would start from nothing and read the same data forever. Put the cursor of a chat connector under `chats`, as an object keyed by conversation reference (`wire.ParseChatCursors` and `wire.SetChatCursors` in `internal/connectors/wire/people.go` do this for you).
- A pass that returns `Cursors == nil` writes nothing.
- **Rollback is per conversation.** When the store fails to ingest a conversation, it restores that conversation's entry in `chats` (and `canaux_equipe`, `notes`) to its previous value so the next pass reads it again. It cannot restore anything for a source with **one global offset** (a queue where confirming the offset deletes the data at the source): such a connector must keep one entry per conversation of the page it read, so that a failed conversation holds its own entry back, and must not confirm the global offset at the source before the pass is stored.
- A section that fails is named in `FailedSections` and a warning, and its cursor does not move; the pass fails only when every section failed or the connection is dead. A partial failure (one forbidden chat) is a warning, not an error.
- `FirstPass` and `InitialSections` tell the store that nothing read there may wake the agent.

## 4. `ReadChat` before a send, and sources without history

Before `preflight confirm` and `send`, Visum re-reads the conversation live through `ReadChat` (see `rereadSend` in `cmd/visum/write_send_moved.go` and `EvaluateMoved` in `internal/core/preflight_moved.go`) to be sure nothing new arrived since the pre-flight. The answer has two meanings:

| `ReadChat` answers | Visum understands | Effect |
|---|---|---|
| the messages after `query.After` (possibly none) | the conversation was read, nothing else arrived | the send goes on |
| an error | the conversation could not be read again | an **automatic** send is refused (`conversation_not_reread`); a send the owner approved goes through with a warning |

So **an empty list is a claim**: "I looked, and nothing is new". A source that cannot look back (a bot with a queue that only shows unread updates, a webhook, a write-only gateway) must **not** answer an empty list. It answers the new messages it can see, and returns a `ConnectorError` when it cannot tell, which turns an automatic send into a proposal for the owner. Say so in your activation guide. Document the remaining hole: messages already confirmed at the source are never re-read, and the local check (`LocalActivity` in `internal/store/preflight_activity.go`) only covers other conversations.

`ReadMail`, `ChatMembers`, `ListAttachments` and `ReadAttachment` of a source with none of those refuse in the same way: a clear `ConnectorError`, with a translated message.

## 5. Writes

A connector that sends implements `ConnectorWrite` (`SendChat`, `SendOwnerMail`) and declares `CanWrite` and `CanSend`.

1. **The first line of every write method is `authorization.Permit(action, target, tr)`.** No request leaves without it. The suite checks it, for each write, with an authorization for another target and with none.
2. Refuse what the connector does not do (a mail, an inline image, an attachment) before any request, with a translated message.
3. **Never replay a write.** When the request may have left the machine and the answer is unknown (timeout, cut connection, `5xx`), return a `ConnectorError` of code `core.CodeWriteUncertain` (the helpers of `internal/connectors/failure.go` classify a failure for you). Visum then locks the send reservation. Never use it when the failure is certain before the send (a `4xx`).
4. Close direct sending until the owner opts in, and return `DraftOnly` accordingly (`ConnectorSendMode`).
5. Every send also goes through the write journal (`ecritures.log`) written by the core, not by the adapter. The journal names the connector of the send: Microsoft 365 keeps its kinds exactly (`teams-chat`, `teams-groupe`, `teams-canal-auto`, `teams-reaction`, `mail`, and the `-incertain` suffix); any other connector writes `<connector>-chat`, `<connector>-groupe`, `<connector>-reaction` (same `-incertain` suffix), `<connector>` being the stored connector name of the channel's account (`whatsapp`, `gmessages`, `sms_gateway`, …). Mail stays `mail` for every connector.
6. A connector that can flag or star a mail implements `ConnectorMarks` (`SetMark`) and declares the same `Marks` in its descriptor and its `Capabilities`. `SetMark` calls `Permit` with action `core.PreflightActionMark` and the mail reference first, reads the current mark, writes only when it differs, and answers `Already` otherwise.

## 6. The registration checklist

A connector is declared **once**, in the connector table `core.ConnectorCatalog` (`internal/core/connector_catalog.go`): one `ConnectorDescriptor` per name. The lists that used to be written by hand derive from it (`VaultProviders`, `BuiltInConnectors`, `IntegratedConnectors`, the accepted setting keys, the sentence of a closed send, `routedConnectors`, `routedSendConnectors`, `plainTextConnectors`, the plain-text limits, the chat capabilities of `chatMetaFor`, the dispatch of `ConnectionState` and `ConnectorRights`). `<name>` is the stored name (like `sms_gateway`), `<pkg>.Name` its constant.

| # | Where | What to add |
|---|---|---|
| 1 | `internal/connectors/<pkg>/` | the adapter: `Name`, `Label`, `RefPrefix`, `Open`, `Register(registry, tr)` (it calls `RegisterWithCapabilities(Name, Open, capabilities, tr)` so the registry can answer `SupportsChats` without opening an account) |
| 2 | `cmd/visum/open_connector.go`: `newConnectorRegistry` | `<pkg>.Register` in the list |
| 3 | `internal/core/connector_catalog.go`: `ConnectorCatalog` | **one entry**: `Name`, `Label`, `State` (how the connection state and the rights are read), `Chats`, `ChatPrefix`, `CanCreateGroup`, `Mentions`, `InVault` and `AppKeys` (the keys `connection --settings` accepts), `Routed`, `RoutedSend`, `PlainText` and `MaxTextRunes`, `ReactionNames`, `SendClosedKey` (the sentence a send gives when direct sending is closed, `msg.<name>.send_disabled`, for a connector that has `SEND_MODE`) |
| 4 | `locales/en.json` and `locales/fr.json` | every `msg.<name>.*` key you use, in both files, same keys: `settings_missing`, `send_disabled`, `unsupported`, `invalid_target`, the planned-call and connection messages |
| 5 | the contract suite test of your package | see below |
| 6 | `docs/guides/<NAME>_CONNECTOR.md`, `docs/fr/CONNECTEUR_<NAME>.md`, `AGENT_GUIDES/connectors.md` (table of built-in connectors), `docs/reference/REFERENCE.md` (Connectors) | the activation guide and the lines that list the connectors |

Some lists keep a real logic and stay hand-written; you add your case there only when its `State` asks for it:

- `internal/store/vault_rights.go`: `appRights`, the case that reads the rights of stored settings (`<name>:read`, `<name>:send` when `SEND_MODE=direct`), for a `State` of `StateIMAP`, `StateSMS` or `StateBridge`;
- `internal/store/vault_connection.go`: `bridgeConnectionState`, the required settings and the URL check (`connection --state`) of a connector configured by URL and token (`StateBridge`);
- `cmd/visum/connection.go`: `renderConnectionState` and `settingsConnectionRights`, only if the connection answer of your connector must differ from the generic one;
- `cmd/visum/read_agenda.go`: `connectorLabelFor`, which matches the configured name by substring and answers the `Label` of the table.

The build does not fail when one of these is missed, but a pure test does: `cmd/visum/connector_catalog_test.go` fails, naming the connector and the list, when a connector the registry knows is missing from the table, when a derived list disagrees with its entry, when a hand-written switch above lacks its case, or when a locale key the table names is absent from `locales/en.json` or `locales/fr.json`. Run it in CI (the pull request), and add the missing piece the message names.

## 7. Tests (offline, in CI)

- **Unit tests beside the adapter**, on pure parsing first (payload to `SourceMessage`: timestamps, sender, attachments). Fixtures are synthetic: `@example.com`, fictitious names, made-up ids and tokens.
- **The contract suite** (`internal/connectors/contracttest/`): one `contracttest.Run(t, contracttest.Suite{...})` in your package, as in `whatsapp_test.go` or `smsgateway_test.go`. You give the factory, synthetic `Settings`, the `SecretSettings` keys, one `ReadCase` per read and one `WriteCase` per write, each with a **tape** of recorded HTTP exchanges (`contracttest.LoadExchanges` and a JSON fixture; the exchange that carries the send has `"commits": true`). The suite replays each case as recorded, then derives the failures the contract settles: a write without authorization, `4xx`, `429`, `5xx`, silence, a cut connection, secrets in an error or a log. You write none of those.
- Add negative tests for what is yours: a refused mail, an invalid target, direct sending closed.
- Run `gofmt`, `go vet` and the tests of your packages and of the ones you touched (`internal/core`, `internal/store`, `cmd/visum`). The architecture test (`internal/architecture_test.go`) bounds file size (600 lines), and the comments test (`internal/comments_test.go`) bounds the comment lines of each package.
- Isolate any run that goes beyond unit tests: `ASSISTANT_DB`, `ASSISTANT_CONF` and `ASSISTANT_PIECES` into a temporary directory, and `ASSISTANT_ECRITURES_LOG` too if the write journal must go elsewhere than beside the database. Never run Visum against an owner's installation.

## 8. An offline end-to-end check

The suite proves the adapter alone, not that Visum keeps your cursor or gates your send. Prove it once, against a fake server of your own (an `httptest` server or a tape), with a throw-away database, from a Go test under `cmd/visum` that exists only on your branch (the project does not keep tests that start a server):

1. `connection --settings` stores the synthetic settings; `connection --state` shows valid rights and no secret.
2. `collect --teams` twice: the second call must start from the cursor of the first (your fake server sees the new offset or date), and the chats and messages are stored once.
3. `propose` a reply, `proposal decide`, `preflight open`, `preflight confirm`, `send`: the send reaches the fake server exactly once and `message_ref` carries your prefix. Replaying the same `send` is refused.
4. With direct sending closed (`SEND_MODE` unset), the send is refused with the sentence named by the `SendClosedKey` of the table entry.
5. With the network cut, every error is clear and shows no secret.
6. `visum state` reports no write-journal gap.

## 9. The activation guide

Add `docs/guides/<NAME>_CONNECTOR.md` in English and its French twin `docs/fr/CONNECTEUR_<NAME>.md`, modelled on [WHATSAPP_CONNECTOR.md](WHATSAPP_CONNECTOR.md): what the connector needs beside Visum (a bridge, a bot, an account), the step-by-step setup with `connection --settings --connector <name>`, the `[account.<slug>]` block of `assistant.ini`, the send mode and how the owner opens it, what the source cannot do (history, attachments, groups, reactions), what `ReadChat` answers, and the risks (an unofficial client, a terms-of-service limit). Then:

- add the connector to the table of [`AGENT_GUIDES/connectors.md`](../../AGENT_GUIDES/connectors.md) and to the Connectors section of [REFERENCE.md](../reference/REFERENCE.md#connectors);
- before you push, run `python3 tools/leak_gate.py check` and `python3 tools/leak_gate.py text <file>` on the new documents: a public repository contains no real name, number, token or machine path.

## 10. Before the pull request

- A branch per issue, a pull request `Closes #N`, commits in English. The CI runs the tests and the static checks.
- A connector that cannot be tested on a real account says so in its guide (as IMAP did), and a first version may ship read-only.
- Describe in the pull request which of the rows of section 6 you touched, and which ones you decided did not apply, with the reason.
