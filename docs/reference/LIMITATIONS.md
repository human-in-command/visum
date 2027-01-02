> 🇫🇷 [Version française](../fr/LIMITES.md)

# Known limitations

This page says plainly what it does not do, or not yet. Planned work: [ROADMAP.md](ROADMAP.md).

## Security

- **A guardrail, not a vault.** Visum stops everyday mistakes and ordinary prompt injections while the agent keeps calling it. It does not hold against a hostile agent running with full access to your OS user account: such an agent can bypass the CLI or read the database. See [.github/SECURITY.md](../../.github/SECURITY.md).
- **Your approval is declared by default.** With `[approval] verify = none`, the agent states where and when you agreed, and Visum records it without checking. Turn on `verify = notes` or `verify = bridge` to have your “yes” checked against a message you wrote yourself. A small model sometimes takes your request for your approval. For a calendar write, `preflight approve` refuses a declared yes in the 3 seconds after the confirmation: this makes the mistake rare, it does not check that you said yes. With Claude Code and someone in front of the screen, an optional hook can ask you first: [APPROVAL_HOOK.md](../guides/APPROVAL_HOOK.md).
- **Visum runs under your own account by default**: whoever can read your files can read `assistant.db` and its tokens. To put them out of the agent's reach, run the agent as another system user and let it reach Visum through socket mode (`visum serve`, [#338](https://github.com/human-in-command/visum/issues/338)); see [Socket mode](REFERENCE.md#socket-mode-visum-serve).
- **A purge does not erase every trace.** Derived text (proposals, pre-flights, log entries, notes, styles, wake-up details, sealed-only cases) is hidden at read time as soon as a person is sealed and removed by `person seal --purge --apply` ([#695](https://github.com/human-in-command/visum/issues/695)), with these remaining limits:
  - Earlier backups (including the one `--apply` takes) and your provider keep their copies.
  - Recorded attachment files are deleted by `--apply`; only files downloaded before migration 46 stay untracked on disk ([#700](https://github.com/human-in-command/visum/issues/700)).
  - Quotes of a sealed person inside other people's messages stay, as they are those people's text.
  - Text the owner wrote stays visible: standing rules, mandates and mode rules (whose titles and targets may name the person), style notes about other people that mention them by name, and the words of an approval; nothing leaves for a sealed person without your approval, and nothing at all under a full seal. A key limited to spaces or accounts still reads the title of its own mandates, and the number of the person they aim at: to hide them, revoke the mandate.
  - A case shared with other people stays visible, with its title and states; only a case that exists solely for sealed people is hidden and purged.
  - Proposal statistics grouped by channel or person (`candidates`, mandate suggestions) hide a group only when its channel or person is sealed.
  - Send rows are kept (detached, without text) for the audit counts.
  - After `--apply`, run the dry run again until it shows zero: a conversation can become sealed once the purged mails were the only ones naming its other participants.
- **A seal closes things to you too**, whatever the key, until you lift it with `visum person unseal`:
  - The meetings this person organises, and your one-to-one meetings with them, keep their time slot and read “busy”: no title, no organiser, no reason of your decision, and `search` does not find them. In a larger meeting, the person is missing from the guests.
  - You no longer change or cancel your own meeting through Visum when this person is invited to it, nor answer their invitation, not even to decline: do it in your calendar.
  - A seal of the reading only (`--allow-writing`) opens new messages and new mails, nothing else: replying, forwarding and reacting stay refused.
  - Your drafts for this person, written before the seal, are no longer shown.
  - A pre-flight opened before the seal can no longer be confirmed or sent, even for someone else: open it again. You still read its summary, without its context.
  - `person merge` refuses to absorb a card into a less closed one, and `person identity-unlink` refuses to detach one of their addresses.
- **Visum cannot tell which text your approval is about.** With `[approval] verify = notes` or `bridge`, it checks that the message is yours, less than 24 hours old and used once, not what it answers. A text confirmed again after your yes leaves with that yes: read the text your agent shows you last.
- **A yes you take back still counts to suggest a mandate.** `visum proposal drop` withdraws a yes recorded and not sent, and it no longer counts as a right verdict, but the candidates Visum suggests for a mandate still count the answer. You approve any mandate yourself.
- **Hidden text in HTML messages is marked only for common HTML and CSS patterns.** When reading incoming HTML (IMAP, JMAP, Gmail and Microsoft 365: emails, Microsoft Teams messages and attached emails in Microsoft 365), Visum marks text hidden by common elements or styles (`[hidden in HTML: ...]`) and drops pure invisible preview padding. Visum does not run a full layout engine, so text hidden in less common ways may still reach the agent unmarked. Stored messages keep the text extracted when they were collected; `visum message show ID --fresh` re-reads from the source. Outbound writes stay guarded independently by pre-flight, approvals, seals and mandates.

## Automatic mode

- **Caps and the attachment block are off by default**: set `auto_cap_hourly`, `auto_cap_daily` (`0` means no cap) and `auto_block_attachments` with `visum setting set` ([#339](https://github.com/human-in-command/visum/issues/339)). Without them, only the forbidden-file checks of every send apply (`attachment_forbidden`).
- **No veto delay**: an automatic reply leaves as soon as it is allowed; there is no window to cancel it (not planned, [#340](https://github.com/human-in-command/visum/issues/340)). `visum auto suspend` stops all automatic sending at once.

## Several agents

- **A key holds an agent only in protected mode.** With `access_mode = open`, the default, a key limits nothing: every agent reads and writes everything ([SEVERAL_AGENTS.md](../guides/SEVERAL_AGENTS.md)).
- **A limited key records your approval itself**, like any other key, when `[approval] verify = none`: Visum does not check that you gave it. Choose `notes` or `bridge` to have it checked, never older than 24 hours nor used twice.
- **Some elements of a card have no origin.** Those written before 1.4, and those a call without a reach writes later with no `message:N` proof and no `--space`, are not shown to a key with a reach until the owner places them (`person place`) ([#930](https://github.com/human-in-command/visum/issues/930)). `person search` finds a person only by the aliases the key is shown, but `person alias` or `person identity-add` answer that an alias or a number is already there even when the key is not shown it. An element a key wrote keeps that origin: `person place` cannot make it common yet.
- **A merged person has one name for everyone.** When you merge the cards of two spaces, every key that reaches the person reads the name you kept, even if its own space knew the other one. The rules and the writing style of both cards are then read on both sides too, unless a rule was set for one space. The merge warns you: keep the card whose name can be read on both sides.
- **The write audit of a limited key can miss a gap**: when a send leaves no trace and another one leaves in the same minute, `visum state` may show the key no gap. A key without limits always sees it.
- **A topic is shared until you attach it to a space.** Any limited key that knows its exact name or its number can use it. Keep it to one space with `visum topic scope TOPIC --space SPACE --approval "…"` ([REFERENCE.md](REFERENCE.md#protected-mode-access_mode---client-key)).
- **What a limited key takes at its checkpoint leaves the main agent's.** If that agent no longer runs, remove its subscription or its key: everything comes back. Keep one key without a checkpoint subscription to read the shared checkpoint.
- **Accounts that share one Microsoft 365 connection share the narrowest level** chosen for mail, calendar and chat. Visum holds that level; the consent given at Microsoft may be wider until you revoke it.

## Follow-up rules

- **Rules never read words**: a rule tests facts (who wrote, the channel, the typed mail fields), never the text of a subject or a body ([Follow-up rules](REFERENCE.md); how to write one: [ASSISTANT.md](../guides/ASSISTANT.md#writing-a-follow-up-rule)).
- **Some facts depend on the connector**: a fact a connector does not fill satisfies no clause, so a rule on it decides nothing for that source. The mail fields are true of mails only ([Typed mail fields](REFERENCE.md#typed-mail-fields)).
- **On a Microsoft 365 mailbox, a rule on a field the sender sets decides nothing** (unsubscribe link, list identifier, automatic sending, importance): Visum reads no verdict there that proves the sender. To silence newsletters, set the rule on the person or the domain.
- **A rule of one agent creates no calendar alert.** A cancelled or moved meeting is stored unless a common rule sets it to `watch`. Any other change is stored only when a common rule keeps or mutes it: set a common rule then ([#961](https://github.com/human-in-command/visum/issues/961)).
- **A rule of one agent set after a message arrived does not give it back to the common checkpoint.** A message already waiting that this agent then mutes is counted at no checkpoint; it stays in `visum to-handle` of the main agent.
- **A conversation the common rules mute wakes no agent when you write in it**, not even an agent whose own rule follows it: remove the common rule, or set it for the other agents.
- **When you write in a conversation yourself, only a rule on that conversation, or on its topic, account or team, keeps it from waking an agent.** In a one-to-one chat, a rule on the person does too. A rule on a domain, or on a person in a mail, silences what they send, not your own reply.

## Checkpoints

- **A message stored in the same second as the read of a checkpoint is not news of the next one.** `to-handle --checkpoint` notes `read_at`, and `checkpoint close` (or `wakeup close` of a checkpoint; `--read-at` overrides it) moves the cursor to that instant, so what arrives after the read is news of the next checkpoint. Cursors and message dates keep whole seconds: a message stored in the second of `read_at` itself is not counted. It stays in `visum to-handle`, and in the waiting list given with the checkpoint.

## Connectors

- **Microsoft 365 reads no DMARC verdict, and IMAP reads one only once `IMAP_AUTHSERV_ID` names its provider's server**: without it, the mail fields the sender sets (list identifier, automatic sending, importance…) are ignored there too, in `message show` and in follow rules ([Typed mail fields](REFERENCE.md#typed-mail-fields); [IMAP setting](../guides/IMAP_CONNECTOR.md#naming-the-server-that-checks-dmarc)). For Microsoft 365, this holds until it is verified on a test tenant.
- **IMAP / SMTP has not been tried on a hosted provider mailbox yet**: tried end-to-end against a local Dovecot + Postfix server only. It starts in draft mode ([docs/guides/IMAP_CONNECTOR.md](../guides/IMAP_CONNECTOR.md)).
- **SMS (`sms_gateway`)**: classic SMS only (turn RCS chats off on the phone), and SMS typed by hand on the phone are not collected ([docs/guides/SMS_CONNECTOR.md](../guides/SMS_CONNECTOR.md)).
- **WhatsApp (`whatsapp`)**: GOWA is an unofficial client, outside Meta's terms, so a paired number may be restricted. History reaches only what GOWA has stored ([docs/guides/WHATSAPP_CONNECTOR.md](../guides/WHATSAPP_CONNECTOR.md)).
- **Google Messages (`gmessages`)**: the bridge is an unofficial client of Google Messages for web; Google can change the protocol or revoke the pairing. History reaches only what the paired session gives the bridge; a read state changed on the phone can show up to an hour late, and a phone that stops answering takes up to about 23 minutes to be reported ([docs/guides/GMESSAGES_CONNECTOR.md](../guides/GMESSAGES_CONNECTOR.md)).
- **JMAP (`jmap`)**: not tested on a real account yet; it starts in draft mode (`SEND_MODE=draft`) ([docs/guides/JMAP_CONNECTOR.md](../guides/JMAP_CONNECTOR.md)).
- **CalDAV (`caldav`)**: not tested on a real server yet; direct writing stays closed until `SEND_MODE=direct` ([docs/guides/CALDAV_CONNECTOR.md](../guides/CALDAV_CONNECTOR.md)).
- **Lark / Feishu (`lark`)**: not tested on a real account yet; direct sending stays closed until `SEND_MODE=direct`. Collection covers the group chats Lark lists, never 1-on-1 chats, and misses a reply when the message that opens its thread is older than the window being read ([docs/guides/LARK_CONNECTOR.md](../guides/LARK_CONNECTOR.md)).
- **Mattermost (`mattermost`)**: not tested on a real server yet; direct sending stays closed until `SEND_MODE=direct`, and `visum send` posts at the root of the channel ([docs/guides/MATTERMOST_CONNECTOR.md](../guides/MATTERMOST_CONNECTOR.md)).
- **Bluesky (`bluesky`)**: not tested on a real account yet; direct messages only (`SocialNetwork`), and direct sending stays closed until `SEND_MODE=direct` ([docs/guides/BLUESKY_CONNECTOR.md](../guides/BLUESKY_CONNECTOR.md)).
- **Slack (`slack`)**: not tested on a real workspace or sandbox yet; direct sending stays closed until `SEND_MODE=direct`, and `visum send` posts at the root of the conversation. Polling misses replies in old threads, and edits made after the cursor has passed ([docs/guides/SLACK_CONNECTOR.md](../guides/SLACK_CONNECTOR.md)).

## Maturity

- **Versions**: [Semantic Versioning](https://semver.org/); a change that breaks commands, options or configuration comes with a new major version. The exceptions are recorded in [ADR 0003](../adr/0003-1x-compatibility.md). Database migrations run automatically.
- **Semantic search** is not available on Intel Macs; exact-word search remains.
