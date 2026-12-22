# Pre-flight alerts

<!-- Generated from locales/alerts.json: run `go run ./tools/alerts_doc` -->

`visum --json preflight open` answers the alerts of a pre-flight, and the calendar preview answers the same ones. Each alert has a `code`: its public English name, stable, which an agent looks up here as it does an `error.code`. Its severity is `blocking` (the confirmation is refused), `attention` or `info`. A blocking alert refuses the confirmation under `preflight_blocking_alert:<code>`.

| Code | Severity | Meaning |
|---|---|---|
| `mail_without_owner` | blocking | A mail is addressed to someone other than the owner: the owner must decide. |
| `mode_never` | blocking | The action matrix forbids any reply in this context. |
| `unknown_mode` | blocking | The send mode resolved by the matrix is unknown. |
| `auto_suspended` | attention | The automatic-sending kill switch is on. |
| `topic_to_scope` | info | The message needs a topic scoped before it can be handled. |
| `guarded_channel` | info | The channel is guarded: its members are checked before any write. |
| `notes_forced_mark` | info | The signature mark is imposed by the notes of this conversation. |
| `case_never_follow_up` | attention | The open case is marked never to follow up. |
| `validation_required` | attention | The owner must validate this text before it is sent. |
| `recipients_inconsistent` | blocking | The declared recipients do not match the real ones. |
| `topic_do_not_handle` | blocking | The topic is marked not to be handled. |
| `topic_owner_only` | blocking | The topic is reserved to the owner. |
| `topic_project_agent` | attention | The topic belongs to the project agent, not to this write. |
| `declared_topic_not_qualified` | attention | The declared topic is not qualified yet. |
| `trust_to_qualify` | attention | A recipient's trust level is still to be qualified. |
| `uncertain_facts` | info | Some facts about a recipient are assumed or inferred, not certain. |
| `style_not_validated` | attention | The writing style of a recipient is not validated. |
| `style_unknown` | attention | No writing style is known for a recipient. |
| `owner_reaction` | attention | The owner already reacted to this message. |
| `owner_agreement_required` | attention | The text commits the owner: their agreement is required. |
| `message_images` | info | The message carries images. |
| `commitment` | attention | The calendar answer commits the owner. |
| `key_attendees` | attention | Key attendees are invited to the event. |
| `conflict_committed` | attention | A calendar conflict was committed by the owner. |
| `conflict_lifted` | info | A calendar conflict was lifted. |
| `event_cancelled` | blocking | The event is cancelled. |
| `owner_organizes` | blocking | The owner organizes this event: answering it makes no sense. |
| `event_is_block` | blocking | The event is a focus block, not an invitation. |
| `not_a_block` | blocking | The event is neither organized by the owner nor a focus block. |
| `decision_contrary` | blocking | The answer contradicts a recorded meeting decision. |
| `decision_in_progress` | info | A meeting decision is in progress. |
| `formal_invitation` | attention | The event is a formal invitation. |
| `attendees_outside_domain` | attention | Some attendees are outside the owner's domain. |
| `no_teams_link` | info | The online meeting has no Teams link. |
| `linked_block` | info | A focus block is linked to this event. |
| `block_linked_to_invitation` | info | A focus block is linked to this invitation. |
| `cancels_for_attendees` | attention | Deleting the event cancels it for the attendees. |
| `updates_for_attendees` | attention | Modifying the event updates it for the attendees. |
