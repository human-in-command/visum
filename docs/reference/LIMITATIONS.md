> 🇫🇷 [Version française](../fr/LIMITES.md)

# Known limitations

This page says plainly what it does not do, or not yet. Planned work: [ROADMAP.md](ROADMAP.md).

## Security

- **A guardrail, not a vault.** Visum stops everyday mistakes and ordinary prompt injections while the agent keeps calling it. It does not hold against a hostile agent running with full access to your OS user account: such an agent can bypass the CLI or read the database. See [.github/SECURITY.md](../../.github/SECURITY.md).
- **Your approval is declared by default.** With `[approval] verify = none`, the agent states where and when you agreed, and Visum records it without checking. Turn on `verify = notes` or `verify = bridge` to have your “yes” checked against a message you wrote yourself.
- **Visum runs under your own account.** It has no separate system user yet: whoever can read your files can read `assistant.db` and its tokens ([#338](https://github.com/human-in-command/visum/issues/338)).
- **A purge does not erase every trace.** Derived text (proposals, pre-flights, log entries, notes, styles, wake-up details, sealed-only cases) is hidden at read time as soon as a person is sealed and removed by `person seal --purge --apply` ([#695](https://github.com/human-in-command/visum/issues/695)), with these remaining limits:
  - Earlier backups (including the one `--apply` takes) and your provider keep their copies.
  - Recorded attachment files are deleted by `--apply`; only files downloaded before migration 46 stay untracked on disk ([#700](https://github.com/human-in-command/visum/issues/700)).
  - Quotes of a sealed person inside other people's messages stay, as they are those people's text.
  - Text the owner wrote stays visible: standing rules, mandates and mode rules (whose titles and targets may name the person), and style notes about other people that mention them by name; sending to a sealed person is refused anyway.
  - A case shared with other people stays visible, with its title and states; only a case that exists solely for sealed people is hidden and purged.
  - Proposal statistics grouped by channel or person (`candidates`, mandate suggestions) hide a group only when its channel or person is sealed.
  - Send rows are kept (detached, without text) for the audit counts.
  - After `--apply`, run the dry run again until it shows zero: a conversation can become sealed once the purged mails were the only ones naming its other participants.

## Automatic mode

- **No cap on automatic sends yet**, per hour or per day ([#339](https://github.com/human-in-command/visum/issues/339)).
- **No specific attachment block in automatic mode yet**: the forbidden-file checks of every send apply (`attachment_forbidden`), nothing more ([#339](https://github.com/human-in-command/visum/issues/339)).
- **No veto delay**: an automatic reply leaves as soon as it is allowed; there is no window to cancel it ([#340](https://github.com/human-in-command/visum/issues/340)). `visum auto suspend` stops all automatic sending at once.

## Connectors

- **IMAP / SMTP is not tested on a real mailbox yet**: only against simulated servers. It starts in draft mode ([docs/guides/IMAP_CONNECTOR.md](../guides/IMAP_CONNECTOR.md)).
- **SMS (`sms_gateway`)**: classic SMS only (turn RCS chats off on the phone), and SMS typed by hand on the phone are not collected ([docs/guides/SMS_CONNECTOR.md](../guides/SMS_CONNECTOR.md)).
- **WhatsApp (`whatsapp`)**: GOWA is an unofficial client, outside Meta's terms, so a paired number may be restricted. History reaches only what GOWA has stored ([docs/guides/WHATSAPP_CONNECTOR.md](../guides/WHATSAPP_CONNECTOR.md)).
- **Google Messages (`gmessages`)**: the bridge is an unofficial client of Google Messages for web; Google can change the protocol or revoke the pairing. History reaches only what the paired session gives the bridge ([docs/guides/GMESSAGES_CONNECTOR.md](../guides/GMESSAGES_CONNECTOR.md)).
- **Sender sorting**: today the Google Messages connector treats short codes, bots and similar numbers as automated senders by their shape. This automatic sorting is due to go: every number will get a record, the agent proposes, you decide ([#355](https://github.com/human-in-command/visum/issues/355)).

## Maturity

- **Versions**: [Semantic Versioning](https://semver.org/); a change that breaks commands, options or configuration comes with a new major version. Database migrations run automatically.
- **Semantic search** is not available on Intel Macs; exact-word search remains.
