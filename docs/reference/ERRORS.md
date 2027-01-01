# Error codes

<!-- Generated from locales/errors.json -->

Every failed command carries an error code. With `--json`, the envelope is:

```json
{"ok": false, "command": "send", "error": {"code": "preflight_expired", "exit": 6, "family": "conflict",
 "message": "The pre-flight expired (20 minutes).", "reason": "pre-flight expired (…): open a new one",
 "fix": "open a new pre-flight: …"}, "refusal": {…}, "refusals": […]}
```

- `code`: stable; a published code changes only in a new major version.
- `exit`: the process exit code (table below).
- `message`: what the code means (English, stable); `reason`: what happened in this call (in the configured language).
- `fix`: what to do next, with the command to run when there is one (`null` when there is nothing to do but read `reason`).
- `subcode`: the precise cause when a code has several (the blocking alert of `preflight_blocking_alert`).
- `retry_after`: seconds to wait, for `rate_limited`, when the external system said so.
- Owner approval: by default (`[approval] verify = none`) the approval is declared, recorded as given and not verified. The codes that check where it comes from (`approval_unverified`, `approval_unverifiable`, `approval_outside_mode`, `approval_outside_thread`, `approval_predates`, `wrong_author`, `mandate_approval_unverified`) belong to `verify = notes` or `bridge`.
- `outside_reach`: only the owner changes the reach of a key, with `visum client-key scope ID --space …` or `--clear`.
- Refusals also keep `refusal` (the first one) and `refusals` (all of them, each with `code`, `reason`, `rule`); the first refusal gives `error` and the exit code.

## Exit codes

| Exit | Family | Meaning |
|---|---|---|
| `0` | — | Success. |
| `1` | — | Unexpected crash (a bug): no envelope, a panic trace on stderr. Please report it. |
| `2` | `usage` | Invalid call or configuration: fix the arguments or the setting, then retry. |
| `3` | `guardrail` | A guardrail refused the action; nothing was sent. Do not work around it: read the reason, and ask the owner when it needs their decision. |
| `4` | `external` | An external system (connector, bridge, router) failed. After a write, `write_uncertain` means it may have left: never replay it without checking. |
| `5` | `not_found` | The referenced object does not exist (or no longer does): check the reference. |
| `6` | `conflict` | The state changed or the object is not in the state the action needs: re-read, then redo the step. |
| `7` | `auth` | The connector is not connected, or its token expired and cannot be renewed. |
| `8` | `rate_limit` | The external system is rate limiting: wait `retry_after` seconds when given, then retry. |

## Codes

### `usage` — exit 2

| Code | Meaning | Fix |
|---|---|---|
| `ambiguous_reference` | The reference matches several objects. | pass the numeric id listed in `reason` |
| `config_invalid` | A setting of the configuration file is missing or invalid. | fix the setting named in `reason` in `assistant.ini` (or the file `ASSISTANT_CONF` names), then retry; for the control bridge, `visum help bridge` shows the whole block |
| `socket_path_option` | A call through the Visum socket cannot use an option that names a file of this machine. | run the call without that option: the server never opens a file the caller names |
| `usage` | Invalid arguments or command. | `visum --help`, `visum <object> <verb> --help` |

### `guardrail` — exit 3

| Code | Meaning | Fix |
|---|---|---|
| `agenda_opposite_decision` | The answer contradicts a recorded meeting decision. | `visum agenda decisions`; a key limited to spaces or accounts asks the owner |
| `agenda_event_cancelled` | The event is cancelled. | — |
| `agenda_event_is_block` | The event is a focus block, not an invitation. | — |
| `agenda_not_a_block` | The event is neither organized by the owner nor a focus block. | — |
| `agenda_owner_organizes` | The owner organizes this event: answering it makes no sense. | — |
| `agenda_uncertain` | A previous calendar write is uncertain. | check at the source, then settle it: `visum delivery uncertain`, `visum delivery resolve`; a key limited to spaces or accounts cannot, so it asks the owner |
| `admin_key_reach` | An admin client key takes no reach: it could give another key more than it reads itself. | give the key another role, or remove its reach: `visum client-key scope ID --clear` |
| `role_refused` | The role of the client key does not reach this command. | call with a key of the role named in `fix`, or ask the owner: `fix` names what they run |
| `created_by_another_key` | The pre-flight or proposal was created by another client key, or by none: this key does not use it, nor an approval that names it. | call with the key `fix` names, or ask the owner to do it |
| `last_admin_key` | The last active admin key is neither demoted nor revoked through the Visum socket. | make another key `admin` first, or ask the owner to do it on their console |
| `already_merged` | The person was already merged. | — |
| `approval_already_used` | This approval was already used for another decision or write. | ask the owner for an approval, then pass `--approval "notes <id>"` |
| `approval_missing` | This action needs the owner's approval. | ask the owner, then pass `--approval "<where and when they agreed>"`; with `[approval] verify`, a reference Visum can verify (`notes <id>`) |
| `approval_outside_mode` | Only an approval from the notes chat is valid here (no control bridge, or `[approval] verify = notes`). | cite `--approval "notes <id>"` |
| `approval_outside_thread` | The approval is not in the owner's thread. | ask the owner for an approval, then pass `--approval "notes <id>"` |
| `answer_not_awaited` | This calendar write was confirmed a moment ago, too recently for the owner to have read what would leave (title, date, people, text): nothing was recorded. | show the owner what would leave (`to_show`: title, date, people, text) and wait for their answer, then run this same command again: the confirmed pre-flight still stands, redo nothing |
| `approval_predates` | The approval is older than the question, or than the 24-hour freshness window: it does not authorize this write. | ask the owner for an approval, then pass `--approval "notes <id>"` |
| `approval_unverifiable` | The control bridge refused to read the cited approval. | run from the session that takes part in the owner's thread |
| `approval_unverified` | The owner's approval could not be verified. | cite a message the owner wrote; `visum approval verify`, run by the owner or a key not limited to spaces or accounts, shows the cause |
| `attachment_forbidden` | An attachment is refused (missing, link, secret-like, forbidden folder or extension, size). | pick another file |
| `attachments_mismatch` | The draft re-read before sending does not have the declared attachments: nothing was sent. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `attachments_unread` | Attachments were not read before replying. | `visum attachment read ID` (no id yet: `visum attachment list MESSAGE`) |
| `auto_attachment_blocked` | Attachments and inline files are blocked in automatic mode (`auto_block_attachments`). | propose (`visum propose`), send with a validated proposal, or ask the owner to turn `auto_block_attachments` off (`visum setting set auto_block_attachments false --approval "…"`) |
| `auto_mail_forbidden` | Mail is never sent automatically. | `visum propose`, or an owner approval |
| `auto_send_cap_reached` | The configured hourly or daily automatic-send cap is reached. | wait until the rolling window frees a slot (shown in `reason`), propose (`visum propose`), or send with owner approval (`--approval`) |
| `auto_suspended` | Automatic sending is suspended. | `visum auto state`; only the owner resumes: `visum auto resume` |
| `blind_copy` | Blind copy (bcc) is not supported by this mail connector. | drop --bcc, or send from an account whose connector supports blind copy (Microsoft 365, Gmail, IMAP) |
| `calendar_channel_missing` | No calendar channel is known for this account. | `visum collect`, run by the owner or a key not limited to spaces or accounts |
| `cannot_create_chat` | A new chat cannot be created for these recipients. | — |
| `commitment_without_mandate` | The text commits the owner, and neither their agreement on this exact send nor an active mandate allows it. | show it to the owner (`visum propose`), record their answer (`visum proposal decide`), then `visum send --proposal`. For an email: `visum mail reply --proposal ID`, plus `--approval "…"` when it goes to anyone but the sender, or with another subject or files; a new email or a forward: `visum mail create` or `visum mail forward` with `--approval "…" --preflight PF-N` |
| `console_only` | Only the owner's terminal may make this call: it came through the Visum socket or presented a client key, whatever its role. | ask the owner to run it on their terminal, without `--client-key` or `VISUM_CLIENT_KEY` |
| `content_blocked` | The draft has a blocking content defect (literal escape or unfilled placeholder). `subcode` is the finding code. | fix the text, or pass `--despite-content CODE` to `visum preflight confirm PF-N` if intentional |
| `decision_stated_by_owner` | The owner stated this meeting decision: only the owner changes it. | ask the owner |
| `draft_mode` | This connector does not send mail from drafts. | — |
| `forbidden_term` | The text contains a term forbidden in this conversation. | rewrite the text |
| `forced_mark` | The signature mark is imposed in this conversation. | drop `--mark` |
| `inactive_mandate` | Automatic sending needs an active mandate. | only the owner grants a mandate; `visum mandate list` shows them to a key not limited to spaces or accounts |
| `inline_image_refused` | An image in the body is refused (placeholder without --inline or the reverse, not PNG/JPEG/GIF, too big, or a connector without images in the body). | match each [image: NAME] with --inline NAME=PATH, use a PNG, JPEG or GIF under 3 MB |
| `invalid_recipients` | Recipients are missing or unreadable. | give explicit addresses |
| `keep_archived` | The person kept by the merge is archived. | — |
| `mail_channel_missing` | No mail channel is known for this account. | `visum collect`, run by the owner or a key not limited to spaces or accounts |
| `mail_mark` | A signature mark does not apply to mail. | drop `--mark` |
| `mail_uncertain` | A previous mail is uncertain: it may have left. | check at the source, then settle it: `visum delivery uncertain`, `visum delivery resolve`; a key limited to spaces or accounts cannot, so it asks the owner |
| `mail_without_owner` | `send` only writes mail to the owner. | use `visum mail forward`, `visum mail reply` or `visum mail create` |
| `mandate_approval_unverified` | The owner approval backing the mandate is not verified. | ask the owner; `visum approval verify`, run by a key not limited to spaces or accounts, shows the cause |
| `mandate_without_approval` | The mandate has no owner approval. | ask the owner; `visum mandate list` shows the mandates to a key not limited to spaces or accounts |
| `manual_mark` | The signature mark must never be written by hand. | remove it: Visum adds it |
| `message_already_sent` | This message was already answered by Visum. | — |
| `message_without_remote_id` | The message has no remote id: it cannot be reacted to. | — |
| `message_too_long` | The message exceeds the chat size limit. | shorten the text |
| `mode_never` | The action matrix forbids any reply in this context. | escalate to the owner with a draft |
| `nature_mismatch` | The two records are not of the same nature. | — |
| `owner` | The owner cannot be merged. | — |
| `owner_reaction` | The owner already reacted to this message: no proposal is made. | — |
| `person_sealed` | This person is sealed: no message may be read, stored, or sent. | — |
| `part_level` | The level chosen for this part of the account does not allow this. | `visum state` shows the levels; raise `mail`, `calendar` or `chat` in `[account.<slug>]` only if the owner asks, then sign in again (`visum connection --account <account>`) |
| `preflight_account_different` | The write uses another account than the pre-flight. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_action_different` | The write is not the action declared at pre-flight. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_already_used` | The pre-flight was already consumed: each one authorizes a single write. | check the first write happened (`visum preflight show PF-N`); a new write needs a new pre-flight |
| `preflight_attachments_different` | The attachments differ from the pre-flight. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_blocking_alert` | A blocking alert of the pre-flight forbids confirming it. `subcode` is the alert (`mail_without_owner`, `mode_never`, `unknown_mode`, `recipients_inconsistent`, `topic_do_not_handle`, `topic_owner_only`, `event_cancelled`, `owner_organizes`, `event_is_block`, `not_a_block`, `decision_contrary`). | escalate to the owner with a draft: `visum propose` |
| `preflight_channel_different` | The write targets another channel than the pre-flight. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_event_different` | The write targets another calendar event than the pre-flight. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_mail_different` | The mail operation or source mail differs from the pre-flight. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_members_different` | The conversation membership changed since confirmation. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_message_different` | The write targets another message than the pre-flight. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_missing` | No pre-flight was given: every write needs one. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_not_confirmed` | The pre-flight is not confirmed. | `visum preflight confirm PF-N` with the final text |
| `preflight_not_mail` | The pre-flight was not opened for a mail. | `visum preflight open --action mail` |
| `preflight_recipients_different` | The recipients differ from those declared at pre-flight. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_space_different` | The write targets another space than the pre-flight. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_subject_different` | The mail subject differs from the pre-flight. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `topic_missing` | The message answered has no qualified topic. | `visum message qualify ID --topic SLUG`, or pass `--topic`; `visum topic list` shows the known slugs |
| `preflight_text_different` | The text does not match the confirmed SHA-256 hash. | `visum preflight confirm PF-N` with the final text |
| `proposal_email_different` | The email is not exactly the approved proposal (text, recipients, subject, attachments). | for a reply with the approved text, keep the proposal and add the owner's approval for the rest: `visum mail reply --message N --proposal ID --approval "…" --preflight PF-N` |
| `proposal_for_other_message` | The proposal answers another message. | `visum proposal list` |
| `proposal_missing` | Proposal mode needs a proposal the owner decided; the owner's approval alone does not replace it for a chat send. | `visum propose`, then the owner decides: `visum proposal decide`, then `visum send --proposal ID`; if the pre-flight declared a topic the message does not carry: `visum message qualify ID --topic SLUG` |
| `proposal_not_an_email` | The proposal is not a reply to an email. | `visum proposal show ID` |
| `proposal_not_validated` | The proposal is not approved by the owner (open, refused or already sent). | `visum proposal show ID` |
| `proposal_with_message` | The proposal answers a message: it is sent as a reply, not as a new chat. | — |
| `qualification_required` | A recipient or the topic must be qualified first (trust, role, framing). | answer the questions in `reason` with the owner, record them, then reopen the pre-flight |
| `reaction_uncertain` | A previous reaction is uncertain. | check at the source, then settle it: `visum delivery uncertain`, `visum delivery resolve`; a key limited to spaces or accounts cannot, so it asks the owner |
| `recipient_forbidden` | A recipient is on the blacklist. | remove the recipient |
| `recipient_missing` | The mail has no primary recipient. | add `--to` |
| `recipients_mismatch` | The draft re-read before sending does not have the declared recipients: nothing was sent. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `same_person` | A person cannot be merged into itself. | — |
| `send_report_required` | This automatic send must be reported to the owner right after it: `--no-bridge` is refused. | send again without `--no-bridge`; the owner changes the supervision of the mandate, not the agent |
| `without_bridge` | This feature needs a control bridge (`[notification] mode = bridge`). | — |
| `schema_not_covered` | The merge does not cover every column referring to a person (Visum update needed). | — |
| `send_already_reserved` | A send is already reserved for this proposal. | check at the source, then settle it: `visum delivery uncertain`, `visum delivery resolve`; a key limited to spaces or accounts cannot, so it asks the owner |
| `send_uncertain` | A previous send is uncertain: it may have left. | check at the source, then settle it: `visum delivery uncertain`, `visum delivery resolve`; a key limited to spaces or accounts cannot, so it asks the owner |
| `unconfirmed_members` | The members of an unguarded group chat were not confirmed at pre-flight. | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `undeclared_commitment` | The text commits the owner but the pre-flight declared `--commitment no`. | reopen the pre-flight with `--commitment yes` |
| `unexpected_member` | The chat members are not exactly the expected ones (or could not be re-read). | read the members, then reopen the pre-flight |
| `mark_not_set_by_visum` | Visum only removes a mark it set itself. | leave the mark as it is; the owner removes their own marks |
| `unknown_mode` | The send mode resolved by the matrix is unknown. | `visum mode show` |
| `unreadable_source_attachments` | The attachments of the source mail cannot be read. | — |
| `unsupported_capability` | This connector does not support this ability. | use another account or connector that supports this ability |
| `unsupported_channel` | The connector or channel type does not support this action. | — |
| `wrong_author` | The cited message is not from the owner. | ask the owner for an approval, then pass `--approval "thread N msg M"` with a control bridge or `--approval "notes <id>"` |

### `external` — exit 4

| Code | Meaning | Fix |
|---|---|---|
| `bridge_failed` | The control bridge command failed or is not configured. | check `[bridge] cmd` in `assistant.ini`, then retry; `visum help bridge` shows the configuration and the JSON contract |
| `external` | An external system failed. | read `reason` when there is one; retry later if transient; `visum health` shows the accounts whose collection fails |
| `phone_unreachable` | The bridge cannot reach the paired phone: its messages cannot be read until it answers again. | keep the paired phone switched on, connected to the internet, with Google Messages open on it; then check the bridge with `visum connection --state` |
| `phone_timeout` | The paired phone did not answer in time: the read was not completed. | keep the paired phone switched on, connected to the internet, with Google Messages open on it; the next pass reads again what was not read |
| `socket_unavailable` | The Visum server on the local socket could not be reached, or refused the call. | check that `visum serve` runs and that your user may open the socket named in `reason` (`--socket` or `VISUM_SOCKET`) |
| `write_uncertain` | A write may have reached the external system without proof (timeout, 5xx): its state is UNCERTAIN. | never replay it blindly: check at the source, then settle it: `visum delivery uncertain`, `visum delivery resolve`; a key limited to spaces or accounts cannot, so it asks the owner |
| `disk_full` | The disk is full: what was being saved was not. | free some space on the disk that holds the database, then retry; before replaying a send, check `visum delivery uncertain` (a key limited to spaces or accounts asks the owner) |

### `not_found` — exit 5

| Code | Meaning | Fix |
|---|---|---|
| `account_unknown` | The account this item belongs to is not known: nothing was read. | check the `[account.*]` sections of `assistant.ini`, then `visum collection backfill-accounts` |
| `channel_not_found` | No such channel (chat, mail thread). | `visum channel list` |
| `event_not_found` | No such calendar event. | `visum agenda list` |
| `mandate_not_found` | No such mandate. | `visum mandate list` |
| `message_not_found` | No such message. | `visum message search`; a recent message may not be collected yet: the owner, or a key not limited to spaces or accounts, runs `visum collect` |
| `not_found` | The referenced object does not exist. | check the id; the `list` verb of the object shows the existing ones |
| `person_not_found` | No such person. | `visum person search` |
| `preflight_not_found` | No such pre-flight. | `visum preflight list` |
| `proposal_not_found` | No such proposal. | `visum proposal list` |
| `topic_not_found` | No such topic. | `visum topic list` |

### `conflict` — exit 6

| Code | Meaning | Fix |
|---|---|---|
| `message_claimed` | Another caller holds the claim on this message. | leave the message to its holder, or wait until the expiry `reason` gives; the owner releases any claim from the console: `visum message claim N --release` |
| `already_exists` | An object with this name already exists. | reuse it, or pick another name |
| `conversation_not_reread` | An automatic send was refused: the conversation could not be read again at its source first. | retry later, or propose the message to the owner (`visum propose`) |
| `conversation_moved` | The conversation moved since the pre-flight: new messages from others arrived. | read the new messages in `reason`, adapt the text, then `visum preflight confirm PF-N` again |
| `owner_wrote` | The owner wrote in the conversation since the pre-flight was opened, or, for an automatic send, after the message being answered. | read the messages in `reason`: the owner may have answered already; if a message is still needed, propose it (`visum propose`) when sending would be automatic, otherwise open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `preflight_expired` | The pre-flight expired (20 minutes). | open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N` |
| `state_conflict` | The object is not in the state this action needs (already closed, decided, removed…). | re-read the object (`show` verb), then choose the action its state allows |
| `database_newer` | The database was upgraded by a newer Visum than this one: it is left untouched. | install the newer Visum (the release that upgraded the database, or later), or restore the backup taken before the upgrade |

### `auth` — exit 7

| Code | Meaning | Fix |
|---|---|---|
| `client_key_invalid` | The presented client key matches no active key: wrong, unknown, or revoked, never told apart. | present the client key the owner issued for this agent; a revoked key has to be replaced by a new one |
| `outside_reach` | The client key has a reach (spaces and accounts), and the command or its target lies outside it: the command is not cut to a reach yet, or the space or account named is not in the reach. | run a command the key may run (`visum client-key can` lists them), or ask the owner to run this one |
| `value_not_shown` | The card already holds a value this key does not read: a write would replace it. | ask the owner to place it (`visum person place`) or to write it |
| `client_key_required` | The call requires a client key and none was presented. | pass the client key the owner issued for this agent |
| `auth_required` | The connector has no valid token (absent, expired and not renewable) or no app settings. | the owner signs in again: `visum connection --account <account>` or `--connector <name>`; a connector set up with a token replaces it with `visum connection --settings --connector <name>`; `visum connection --state` shows the token |

### `rate_limit` — exit 8

| Code | Meaning | Fix |
|---|---|---|
| `rate_limited` | The external system is rate limiting (HTTP 429). | wait `retry_after` seconds (when given), then retry once |
