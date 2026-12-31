# Pre-flight alerts

<!-- Generated from locales/alerts.json: run `go run ./tools/alerts_doc` -->

`visum --json preflight open` answers the alerts of a pre-flight, and the calendar preview answers the same ones. Each alert has a `code`: its public English name, stable, which an agent looks up here as it does an `error.code`. Its severity is `blocking` (the confirmation is refused), `attention` or `info`. A blocking alert refuses the confirmation under `preflight_blocking_alert:<code>`.

| Code | Severity | Meaning |
|---|---|---|
| `mail_without_owner` | blocking | The mail is addressed to someone other than the owner. |
| `mode_never` | blocking | The action matrix forbids any reply in this context. |
| `unknown_mode` | blocking | The send mode resolved by the matrix is unknown. |
| `auto_suspended` | attention | The automatic-sending kill switch is on. |
| `topic_to_scope` | info | The declared free topic is unknown to the memory: it needs framing. |
| `guarded_channel` | info | The channel is guarded: its exact members or its forbidden terms are checked at send time. |
| `notes_forced_mark` | info | The owner's self-notes chat enforces the signature mark. |
| `case_never_follow_up` | attention | The open case is marked never to get a follow-up. |
| `validation_required` | attention | Proposal mode: the send needs a proposal the owner decided first. |
| `recipients_inconsistent` | blocking | The declared recipients differ from the channel's or the message's recipients: send refuses. |
| `topic_do_not_handle` | blocking | The declared topic, or the one set on the message, is excluded from replies: it only goes into the log context. |
| `topic_owner_only` | blocking | The declared topic, or the one set on the message, is reserved to the owner. |
| `topic_project_agent` | attention | The topic belongs to a project agent, not to this write. |
| `declared_topic_not_qualified` | attention | The declared topic is not qualified yet. |
| `unconfirmed_reserved_topic` | attention | The message carries a reserved topic nobody confirmed: it does not block the send. |
| `trust_to_qualify` | attention | A recipient's trust level is not qualified yet. |
| `uncertain_facts` | info | Some facts about a recipient are assumed or inferred, not certain: do not state them as certain. |
| `style_not_validated` | attention | The recipient's writing style is not validated yet. |
| `style_unknown` | attention | No writing style is known for the recipient. |
| `owner_reaction` | attention | The owner already reacted to this message: no proposal is made. |
| `owner_agreement_required` | attention | The text commits the owner: their agreement on this exact text is required. |
| `message_images` | info | The message carries images. |
| `commitment` | attention | The calendar answer would commit the owner. |
| `key_attendees` | attention | Key attendees are invited to the event. |
| `conflict_committed` | attention | This action would commit an overlap with another event. |
| `conflict_lifted` | info | This action would lift an existing overlap with another event. |
| `event_cancelled` | blocking | The event is cancelled. |
| `owner_organizes` | blocking | The owner organizes this event: they do not reply to their own meeting. |
| `event_is_block` | blocking | This is an assistant block, not an invitation: it cannot be answered. |
| `not_a_block` | blocking | Neither organized by the owner nor an assistant block: only the owner can modify or delete it, and someone else's meeting is declined. |
| `decision_contrary` | blocking | The answer contradicts a recorded meeting decision. |
| `decision_in_progress` | info | A current meeting decision applies to this event. |
| `formal_invitation` | attention | The write sends invitations on the owner's behalf to the listed invitees. |
| `attendees_outside_domain` | attention | Some invitees are outside the owner's domain, to confirm (not blocking). |
| `no_teams_link` | info | The meeting has no Teams link: a location is required. |
| `linked_block` | info | A focus block is linked to this event. |
| `block_linked_to_invitation` | info | This block is linked to an invitation: check the invitation is accepted before removing the block. |
| `cancels_for_attendees` | attention | Deleting the event cancels it for the attendees. |
| `updates_for_attendees` | attention | Modifying the event sends updates to the attendees. |
| `cross_channel_activity` | attention | Recent activity with the same people in other channels was found: the preview lists it before the write. |
| `stale_collection` | attention | The local collection may be stale: run collect before sending (a warning, it does not block). |
| `reply_already_sent` | attention | Since this proposal was decided, a reply to the same message was sent, or the owner replied in the conversation. |
