> 🇫🇷 [Version française](fr/REFERENCE.fr.md)

# Visum — Technical Reference & CLI Catalog

*(CLI command: `visum` or `python3 -m visum`; the internal Python package `assistant` is retained for compatibility.)*

> **Role of this file**: complete operating reference and code map for Visum.
> For agent conduct and judgment, read [`guides/ASSISTANT.md`](../guides/ASSISTANT.md).
> **Action rules** (who may receive what, with what mark, on what user authorization) live in the code and local SQLite database — never in prose guides: the tool refuses and explains why.

Visum is a **headless, zero-port, zero-LLM** application. Its operator is a coding/assistant agent; the account holder interacts through their Teams self-chat ("notes chat") or an optional external control bridge (`ChannelBridge`). Written in Python 3.12 using only the standard library and SQLite.

**The account holder** (`owner` in the code, schema, and CLI) is the person whose messaging and calendar Visum manages. **A control bridge (`ChannelBridge`)** is an optional external messaging/thread CLI configured under `[bridge]` (`[notification] mode = bridge`); an account holder without a control bridge uses `[notification] mode = notes` (or `command`).

## Core Architecture

1. **Two scheduled passes**: `assistant-teams.timer` (**every minute**, 24/7) runs `visum collect --teams` (Teams chats + notes chat + hot chats); `assistant-collecte.timer` (every 5 minutes) runs `visum collect` (mail + calendar + indexing). Each pass has its own lock, 429 backoff, and cursor sections. `visum collect` reads every active account, so no account needs a timer of its own; the Teams pass skips accounts without chats (Gmail, IMAP). Passes older than 7 days are removed, except those a message came from and the latest ones of each reader. During the window (weekdays 8:00–20:00 local time by default, or the hours of the account's space), Visum reads Microsoft 365, stores everything in SQLite, evaluates urgency rules, and **only wakes the agent for 6 reasons**: `owner` (account holder message in notes chat), `auto_channel`, `urgent`, `topic_to_scope`, `checkpoint` (8:00, 13:00, 17:00 — only if items exist), and `health` (health alert). Outside the weekday window, an **urgent** message still wakes the agent whenever its space is open (`[espace.<slug>] heure_debut`, `heure_fin`, `jours_ouvres_seulement`), every day; other messages wait for the next checkpoint. When the space is closed too, only the notes chat is polled (single Graph call, every 5 minutes) and only `owner` wakes are emitted (`collecte.notes_hors_creneau = 0` disables even that); an urgent message waits for the opening. **Conversation wakes wait for calm** (2 minutes of silence, max 1 deferral of 4 minutes, except in reactive mode).
2. **Signal-only wakes**: a wake notification carries only a wake ID and a reason (`wake N: reason`), never a summary. The code signals; the agent always reads the full source text.
3. **Full source reading**: the agent runs `visum wakeup show N --json` to retrieve full message text, context, and computed send mode.
4. **Notes chat (`48:notes`)**: the account holder's Teams self-chat is their direct channel to the assistant. Microsoft Graph signs every message in it under the account holder's name: messages prefixed with `🤖 Assistant` (or whose Graph ID is in `envoi.ref_message`) are classified as assistant (`from_owner=0`, closed, never wake); everything else is the account holder (`from_owner=1`, status `new`, immediate `owner` wake). A message from the account holder in `48:notes` can also be cited as their approval: `--approval "notes <id>"`, verified with `[approval] verify = notes` or `bridge` (see [Owner Approval](#owner-approval---approval)).
5. **Proposal & send pipeline**: `visum propose` → `visum proposal decide` → `visum send`. Nothing leaves the machine without passing both the policy matrix (`regles.controler_envoi`) **and** a confirmed pre-flight.
6. **Pre-flight write gate**: every external write (Teams message, reaction, email, calendar) is first **declared** (`preflight open`: channel, recipients, subject, `--commitment yes|no`, all mandatory). Visum returns all relevant context: applicable mode/mandate/mark, validated communication style, and what to know (`to_know`, see [What to know](#what-to-know)): the people, the rules, the state, what may have been forgotten. The exchanges themselves are one command away (`visum exchanges --person P`). The agent drafts its text and **confirms** (`preflight confirm PF-N --text …`), binding the exact payload via **SHA-256**. `send`, `react`, `mail …`, and `agenda …` require `--preflight PF-N` (valid 20 minutes, **single-use**, atomically consumed in the send reservation transaction).
   - **Group chat member fingerprint**: for unguarded group chats, `preflight open` fetches live members (`GET /chats/{id}/members`) and displays them; `preflight confirm` fetches them again and binds their SHA-256 fingerprint. Any member joining or leaving before send triggers a refusal (`membre_inattendu` or `preflight_membres_differents`).
   - **Thread moved mid-draft (`discussion_a_bouge`)**: at `preflight confirm`, `send`, and `react`, Visum re-reads the channel live (read-only) and refuses with exit code 6 + full text of any unseen incoming messages from others since pre-flight opened, forcing reconfirmation. If the owner wrote in the conversation after the pre-flight was opened, their messages are shown and a new pre-flight is required (`owner_wrote`); under an `auto` mode, a reply or a reaction is also refused, even with a new pre-flight, when the owner wrote after the message being answered (the tool's own messages do not count): propose it instead. The conversation is read from the account of its channel, whatever the connector. When it cannot be read again, an automatic send is refused (`conversation_not_reread`), and a send the owner approved goes through with a warning. A proposal the owner approved is not concerned by these automatic refusals.
   - **Commitments (`--commitment yes|no`)**: never commit on the account holder's behalf (staffing, numbers, costs, meetings, ownership) without **their agreement on this exact send**, or an active mandate matching the context that explicitly enables `commitment` (`mandate set --commitment`). The send mode still comes from the winning rule (specificity, then caution); commitment is allowed when any active rule matching the context carries a commitment mandate, unless the winning rule says `never` (with multiple contacts, each contact must be covered). The pre-flight explanation names the rule and mandate that grant the commitment; without one, a message or a mail reply can still be prepared: `preflight open` and `confirm` pass with the alert `owner_agreement_required`, and the send is refused (`commitment_without_mandate`) until the owner has decided the proposal, `validated_as_is` or `corrected`. Their agreement covers that text, those recipients, once: another text, someone else, an added image, or a group whose members neither a guard nor the confirmed pre-flight holds, and the send is refused. It never covers a reaction, the calendar, a new mail, a forward, nor the mode `never`; an approval given alone (`mail reply --approval`) does not cover it either, being bound to no text. The send keeps the approval it rests on. What that approval is worth follows `[approval] verify`: with `none`, the agent declares it and Visum does not check it, so **an agent that declared an agreement never given could commit the owner**; `notes` or `bridge` closes that. Nor can Visum see a commitment declared `--commitment no`: under an automatic mandate, such a message leaves.
   - **Just-in-time qualification (`qualification_required`)**: whenever `preflight open` targets an unknown/unqualified recipient (missing trust level or role/relationship fact) or an unframed topic, Visum automatically deduces pre-filled proposals from existing signals (internal vs. external email domain, shared surname, observed `tu`/`vous` in prior exchanges, `pro`/`personal` space) and returns `qualification_required` (pre-filled fields, factual clues, concise human confirmation questions, and ready-to-run commands). When `[preflight] qualification_a_chaud = 1` (or per-space under `[espace.<slug>]`), `preflight open` blocks with exit code `3` (`code: "qualification_requise"`) until confirmed — with `--qualify-later` as an explicit escape hatch that logs a warning.
   - **Version history marker (`history`)**: optional single-line field (`v3 (n-1: …, n-2: …)`, previous values truncated to 50 characters) shown only when an entity has 3 or more versions along native replacement links (`remplace_id`; inverted `remplacee_par_id` links for rules, where merging several rules counts as one step). Shown in `preflight open` (target person trust and every fact, resolved style, rules) and `welcome` (rules, key people: trust, function, organisation); nothing is added to `welcome --short`, enumerated fields such as `trust` stay untouched, and mandates are excluded. Full history stays in `person show`, `rule show`, and `style show`. Pure module: `assistant/noyau/versions.py`.
   - **Draft tone check (`tone_check`)**: non-blocking, language-agnostic form check run at `preflight confirm` (for `message` and `mail`, excluding `notes`) and `propose`. Scores structural and typographic features (bullets, `:` followed by a list, bold, headings, semicolons, exclamation marks, emoji, relative length) against the owner's own past messages (`sender = owner`) in the same channel type, with a Bayesian prior when history is thin, adjusted by validated `style_titulaire` rules. A past message longer than `FLATTENED_MIN_LENGTH` (200 characters) with no line break has unknown structure (Microsoft 365 bodies were stored flattened before #67): it is left out of the bullets, colon-list, and headings rates, but still counts for length and the other features. Returns `tone_check` (`score`, `threshold`, `alert`, `features`, `contributions`, `sample_size`), emits a one-line warning when `alert` is `true`, and stores the JSON object on `proposition.tone_check` (migration 27) so owner outcomes (kept, edited, dropped) calibrate the threshold (`ALERT_THRESHOLD`). Pure module: `assistant/noyau/tone.py`.
   - **What the owner said about a recipient (`instructions`, `stated_facts`)**: on each person of a `to_know` block (`brief`, `propose`, `preflight open`, `wakeup show`; not the owner), the facts of source `stated_by_owner` that are not already shown elsewhere. `instructions` carries, word for word and never truncated, the value of every current fact whose attribute is `instruction` (`consigne`) or `assistant_rules` (`regles_assistant`): a standing instruction is recognised by its attribute, never by its words. `stated_facts` carries the other stated facts briefly (`attribute: value`, cut with `…` at 300 characters, 8 shown; beyond that a last line gives the total and the command that reads them all, `person show`), leaving out what the card and `style` already render (function, organisation, `style_tutoiement`, `style_ton`, `style_moment`). Distinct from `uncertain_facts` (assumed or inferred). Read-only, no migration. Pure rule: `faits_dits` in `assistant/noyau/preflight.py`.
   - **Draft content check (`content_check`)**: pure defect check run at `preflight confirm` (for `message` and `mail`) and in `propose` (mail and chat) on the final text, returning findings `{code, excerpt, position, blocking}`. Blocking findings (`literal_escape`: literal `\n`, `\r`, `\t`, `\"`, `\'`, `\uXXXX` outside code and Windows paths; `unfilled_placeholder`: unfilled English or French template placeholders such as `{name}`, `{{var}}`, `<NAME>`, `[TO COMPLETE]`, `TODO`) refuse `preflight confirm` with `content_blocked` (exit `3`), unless the agent passes repeatable `--despite-content CODE` (recorded in `preflight.contexte` as `content_overrides` with a warning). Non-blocking warnings (`unrendered_markup`, driven by a per-target table matching `assistant/noyau/texte.py` for Teams HTML, mail HTML, and plain-text owner mail; `truncated_text` for mid-sentence endings or unbalanced quotes/brackets) emit warnings without blocking. `propose` returns all findings and warnings without blocking. Visum's own markers (`[image: NAME]`, `[Bloc assistant]`, signature marks) are never flagged. Pure module: `assistant/noyau/contenu.py`.
7. **Stateless session bootstrap**: `visum welcome [--short]` loads everything a fresh agent session needs strictly from the database (role, phase, kill switch, approval mode (`approval_verify`: `[approval] verify`), plain-language mandates, wakes, pending items, rules, key people, styles pending validation, uncertain sends, urgency rules, pre-flight instructions, plus optional `history` markers from v3 onwards when not `--short`). When the installed version is newer than the last welcomed version stored in `reglage` (`version_vue`), it includes a `new_since` section with GitHub compare and release-notes links — plus up to 15 local `git log vA..vB --format=%s` PR titles (`feat`, `fix`, `perf`, and any `!` breaking change first) when running from a git clone, with zero network calls. Full `welcome` records `version_vue` once per version; `welcome --short` shows a one-line notice without writing to the database. Pure module: `assistant/noyau/nouveautes.py`.

## Using the CLI

```
visum [--json] <object> <verb> [options]
```

(`--json` may appear anywhere in the command.)

**Exit codes**:
- `0` — success
- `2` — usage / configuration error
- `3` — **guardrail refusal** (policy, pre-flight, members, missing authorization, etc.)
- `4` — external connector or bridge error (Microsoft Graph, Gmail, IMAP/SMTP, or `ChannelBridge`); `write_uncertain`: a write may have left
- `5` — not found (message, person, pre-flight, proposal…)
- `6` — conflict or stale state (pre-flight expired, conversation moved, object not in the needed state)
- `7` — authentication (token absent or expired: the owner reconnects with `visum connection`)
- `8` — rate limit (`retry_after` when the service gave it)

Every `error.code`, with its family, exit code and fix: [`ERRORS.md`](ERRORS.md) (generated from `assistant/erreurs.py`).

With `--json`, every command emits a uniform envelope:
- Success: `{ok: true, command, local_time, data, warnings}`
- Failure: `{ok: false, command, error: {code, exit, family, message, reason, fix[, subcode, retry_after]}}`
- Refusal: the same `error`, plus `refusal: {code, reason, rule}` (the first) and `refusals: […]` (all)
- Keys and enumeration values are always English; there is no setting that returns the internal names.

All timestamps are displayed in local time (`[general] fuseau` in `assistant.ini`, IANA name, or system timezone if empty); SQLite stores UTC.

### Command Catalog

| Area | Commands |
|---|---|
| **Status & summarys** | `state` (installed and last welcomed versions, live token scopes, collection status, mandates, wakes), `to-handle [--checkpoint [HH:MM\|current]] [--all] [--why ID…] [--messages] [--awaiting-reply [--since DATE]]` (pure read; one line per conversation, derived processing states, below), `checkpoint close [--checkpoint HH:MM\|current]`, `checkpoint list` |
| **Before drafting** | `brief [--message ID] [--person P] [--conversation C] [--topic T] [--space S] [--moment M]`: what to know, with the last three messages of the conversation, read-only. See [What to know](#what-to-know) |
| **Wakes** | `wakeup show N` (marks acknowledged on first call; returns full text, and `to_know` per conversation), `wakeup close N --follow-up acted\|nothing [--messages ignored\|closed\|…] [--dry-run]` (reports `open_messages`; with `--messages`, qualifies still-open messages of the wake-up using the same statuses and history path as `message qualify --status`, with reason `wakeup_closed`; reversible per message), `wakeup list` |
| **Reading** | `message show ID [--fresh] [--full]`, `message search TEXT`, `attachment read ID`, `context message\|person\|case ID` |
| **The day, a meeting** | `brief --today`: the day and the time, what asks for a gesture (a send nobody knows the fate of, a source no longer read, an approved draft not sent, a wake-up not seen, a mandate to validate, automatic sends to report, a late answer, an invitation without an answer), the cases due or waiting for the owner, when each source was last read, the meetings left today (cancelled, overlapping, what was decided about them), the open points (the beginning of the last message, the last word of the owner, the draft waiting, what was noted to do and its ticket), the follow-ups, what was closed without a reply, the last five conversations waiting for others, the rules of `resuming`. `brief --meeting ID` (an id of `agenda list`; `--topic` for the rules of a topic): is it on, who is there and their answer, the last exchanges in the space of the meeting (the organiser, or the other one of two: five of each side in seven days, their own chat first; six people at most, the others the last message of the month), what is open with them, the rules of `meeting`. Read-only, under a second; nothing is scored; what is left out is counted, with its command. |
| **What an attachment holds** | `note add attachment:ID "…"`: the agent says in a sentence what it saw in it (a new one takes the place of the last). `search` then finds it, with the attachment, its message and `author: assistant`: the agent's words, not the attachment. Visum reads and sums up nothing itself: `attachment read` and `message show` only say `to_summarise` when it is missing; an image of a mail, perhaps a logo or a signature, counts once read. |
| **Closed without a reply** | `to-handle`, and `to-handle --checkpoint` at the first checkpoint of the day, list under `closed_without_reply` the messages of a person closed within seven days, with a ticket noted on them or their case, when neither the owner nor the agent for them wrote, sent or reacted since, and no follow-up is declared. One line per conversation; not for groups. `message qualify ID --no-reply` says that no answer is needed: the line does not come back |
| **Follow-up** | `message qualify ID --status closed --retry DATE --todo "…" --ticket T`: the message is settled, something is left to do. From that day, `to-handle` and every checkpoint list it under `follow_ups`, until `--retry none`. Without `--retry`, the day of the next weekly review. Only a follow-up declared with `--todo` comes back. After a send declared `--commitment yes`, `to_note` asks whether there is one |
| **Quoted mail** | `message show`, `wakeup show` and `context message` leave out the quoted end of a mail when it is certain: a complete Outlook header, then, word for word, an earlier mail of the same conversation. A mail cut short at 20,000 characters needs only its beginning. `quoted` says how many words and in which message; `message show ID --full` gives everything. At the least doubt (an answer inside the quote, a link or an image added, the earlier mail not collected), and for a forward (`TR:`, `FW:`), the whole text shows. The stored text does not change |
| **Classification** | `message qualify ID --status … --topic … --case … --retry … [--todo … --ticket …] [--no-reply]`, `message backfill-bursts [--dry-run] [--apply]` (read-only by default; with `--apply`, closes `proposed` burst messages left open after a completed send as `sent`, reason `burst_of_send #ID`), `message confirm CONVERSATION --outcome settled\|to_reply` (settles at once the `to_confirm` messages of a conversation, after reading the owner's reply) |
| **People & contacts** | `person search TEXT` (phonetic/dictation tolerant), `show`, `add`, `alias`, `fact`, `trust`, `topic PERSON TOPIC [--role …] [--source …] [--remove]` |
| **Groups of people** | `group add NAME [--person P]…`, `group member GROUP --person P… [--remove] [--approval …]`, `group list`, `group show GROUP`: people named once, for `rule … --group` and `mandate set --group`. Changing who is in a group that a mode or a mandate uses (in force, or proposed) needs the owner's approval; the rest is the agent's own, and traced |
| **Inventory & dedup** | `person inventory [--sort volume\|recent\|name] [--status …] [--min-messages N] [--limit N]`, `person duplicates [--limit N]`, `person merge KEEP ABSORB [--dry-run] [--force-nature]`, `person merge-preview ID [--ids]`, `person distinct A B`, `person identities [PERSON] [--by-name]`, `person identity-confirm N…`, `person identity-unlink N…` (see [People and identifiers](#people-and-identifiers)) |
| **Exchanges** | `exchanges --person P [--n N \| --since 7d\|30d\|YYYY-MM-DD] [--channel ID\|TITLE\|TYPE]` (chronological full-text history across all channels, secrets redacted; includes `coverage` + warning when local coverage is partial or recent) |
| **Memory & topics** | `case open\|show\|state\|list\|link` (strict link systems: configured connectors, `bridge`, `tracker`, `forge`, `web`, `fichier`), `case unlink ID --approval …` (removes one link of a case, owner's approval required), `log`, `rule add\|list\|show\|attach\|remove` (see [Rules](#rules)), `note`, `note list [--on table:id] [--all]`, `note remove ID --approval …`, `link search`, `topic` |
| **Pre-flight (required for all writes)** | `preflight open [--channel C] --recipient P --topic S --commitment yes\|no [--message ID] [--action message\|reaction\|mail\|agenda]`, `preflight confirm PF-N --text T [--seen …] [--despite-content CODE]`, `preflight show\|cancel\|list`, `welcome [--short]` |
| **Messaging & reactions** | `register note`, `propose [--exact]`, `propose --person P`, `send --person P`, `proposal decide\|list\|show`, `proposal drop ID… [--messages closed\|to_reply] [--reason …]` (puts away a draft no longer wanted: nothing is sent, no approval; its messages go back to handle), `send --preflight PF-N [--inline NAME=PATH] [--dry-run] [--mark]`, `react --message ID --reaction 👍 --preflight PF-N [--remove] [--approval …] [--dry-run]` |
| **Email** | `preflight open --action mail --mail-operation forward\|reply\|create --to ADDR\|PERSON [--cc …] [--attach F] [--inline NAME=PATH] --topic S --commitment yes\|no [--message ID]`, `preflight confirm PF-N --text T --subject O [--attach F] [--inline NAME=PATH]`, `mail forward\|reply --message ID` / `mail create --to … --subject O` (with `--text\|--file [--attach F] [--inline NAME=PATH] --preflight PF-N (--proposal ID \| --approval …) [--draft] [--dry-run]`), `mail search QUERY`, `mail thread --message ID`, `mail refetch-bodies [--since DATE] [--limit N] [--apply]` (Microsoft 365: restores line breaks and lists of emails stored flattened before #67; read-only `body` reads, throttled; dry run by default, `--apply` backs up the database first and never touches a body whose content changed at the source), `message refetch-source-class [--account SLUG] [--since DATE] [--limit N] [--apply]` (fills `source_class` of mails collected before #27 across every configured account whose connector supports it, or one with `--account`; read-only, dry run by default) |
| **Calendar** | Reads: `agenda list [--days 7] [--from --to] [--conflicts] [--no-reply] [--read-source]`, `agenda conflicts [--days 14]`, `agenda pending`, `agenda decisions`, `agenda blocks [--all]`. Local decisions: `agenda decision EVT --decision … [--reason] [--approval] [--series]`, `agenda block link\|propose-removal`. M365 writes (pre-flight required): `preflight open --action agenda --operation reply\|create\|meeting\|modify\|delete …`, `agenda confirm PF-N …`, `agenda reply\|create\|meeting\|modify\|delete`, `agenda block remove` |
| **Policy & mandates** | `mode show`, `mode matrix`, `mandate set\|confirm\|refuse\|revoke\|review\|list\|suggestions`, `follow list\|set\|remove`, `auto suspend\|resume\|state`, `setting list\|set NAME VALUE\|reset NAME [--space S]` (below), `phase`, `wakeup incoming state\|enable\|disable`, `wakeup pace set\|list\|stop` |
| **Style** | `style import --file props.json [--dry-run]`, `style seed`, `style to-validate`, `style validate\|refuse ID --approval …`, `style list\|show\|resolve --person X [--channel Y\|--channel-type T] [--topic S]` |
| **Reactive channels & members** | `channel make-reactive CANAL [--minutes 30] [--remove]`, `channel reactive`, `channel list [--type T] [--search TEXT] [--limit 30]` (returns `total` and `truncated`, with a one-line `showing N of M, use --limit` hint when capped), `channel attach-members [--dry-run]` |
| **Sender attribution** | `message sender-backfill [--dry-run]`, `message sender ID --value owner\|assistant\|other_party [--approval …]` |
| **Hybrid search** | `search "<query>" [--types …] [--limit 10] [--since DD/MM] [--person P] [--with-automated]` (includes `coverage` + warning when local coverage is partial or recent), `search index [--budget-seconds N] [--all] [--dry-run]`, `search state`, `search install [--dry-run] [--force]` |
| **Proactive learning** | `learning signals [--limit N] [--window J] [--family F] [--all]`, `learning mark-done`, `learning postpone\|ignore\|reset KEY` |
| **Routing** | `route --person P\|--topic S\|--message ID\|--text "…"`, `repo list\|show\|qualify\|complete`, `routing coverage`, `topic repo TOPIC REPO [--rank N]` (see [Routing](#routing-who-handles-a-topic)) |
| **Authorization & ops** | `approval verify CHANNEL MSG`, `collection seed\|history\|state` (`state` reports `covered_since` per account), `collection backfill-accounts [--dry-run] [--apply]` (read-only by default), `collect [--teams]`, `connection [--state]`, `backup`, `delivery uncertain\|resolve`, `register show\|summary`, `candidates`, `report deliveries [--reading]` |

### Pure-Read Guarantee

**Cut lists (visum#172).** A list command with a limit (`case list`, `log`, `rule list`, `note list`, `agenda decisions`, `wakeup list`, `preflight list`, `style list`, `approval list`, `proposal list`, `register show`) returns the true `total` and `truncated`, and warns `showing N of M, use --limit N (--limit 0: all)` when it shows only part of the list. `--limit 0` lists everything. `rule list` has no default limit: it lists every rule. Not covered: `to-handle` (a cap per section, `--limit`), `message search` and `search` (ranked results, not lists). Pure helper: `assistant/coupure.py`.

Every read command (`state`, `to-handle`, `wakeup list`, `message show|search`, `context *`, `person *`, `case show|list`, `mode show|matrix`, `mandate list|suggestions`, `register show|summary`, `proposal list|show`, `channel list|reactive`, `report deliveries --reading`, `approval list`, `auto state`, `phase show`, `collection state`, `exchanges`, `search`) is **100% side-effect-free** and infinitely replayable.

Intentional exceptions (the only ones):
- `welcome` (without `--short`): records the installed version in `reglage` (`version_vue`) once when it changes (`welcome --short` is strictly read-only).
- `wakeup show N`: the first call records `acknowledged_at`.
- `attachment read ID`: downloads the attachment (mail `fileAttachment`, `.eml` `itemAttachment`, Teams shared drive item, or inline `hostedContents`/`cid:` image) into `~/.local/state/assistant/pieces/` (`0600`, max 100 MB) and records `read_at`. If an email was moved to another folder (404), Visum resolves it once via `internetMessageId` and updates the stored Graph ID.
- `message show ID --fresh`: only writes if updating a stale Graph ID of a moved email.
- `report deliveries` (without `--reading`): marks auto-sends as reported.
- Opening a database from an older schema version applies pending migrations once (`PRAGMA user_version`). Migration 33 renames the tracker-project column of `topic` (`sujet`) to `projet_tracker` when an older database holds it under another `projet_*` name, values kept. Migration 35 adds the follow-up rule that made a message urgent (empty on the messages already there). Migration 36 adds the wake-up paces (`wake_pace`). Migration 34 records the account of each identifier, filled in for the known ones when their messages name only one account.
- **Removed settings** (visum#123): a configuration file that still holds `[general] lang` (use `[general] langue`), `[notification] bridge_cmd` (use `[bridge] cmd`) or `[notification] mode = commande` (use `command`) is refused with `config_invalide`, naming the new setting; nothing is read under the old name.

## Hardcoded Guardrails (`assistant/noyau/regles.py`)

- **Policy matrix**: `channel × person × topic → send_mode (auto | proposal | never) + mark (marquee | ninja)`. An explicit `never` (on a person, group, channel or topic) always wins, except over a narrower row of the same mandate; otherwise the most specific matching row wins; ties go to the most conservative rule. A mandate row with an empty scope, an unknown channel type, or `auto` without any scope is refused. Default when no rule matches: `proposition`, `marked` (configurable via `[general] marque_defaut = marquee|ninja`). Overriding `marked` to `ninja` requires explicit user authorization and is forbidden on channels with a mandatory mark.
- **Mandates**: the only way to unlock `auto` mode. Lifecycle: `propose → actif → revoque | expire | refuse`. Activated only by the owner's approval (`--approval`, see [Owner Approval](#owner-approval---approval)). Monthly review via `mandate review`.
- **Single-send guarantee**: before any external write POST, Visum reserves a unique row in `send`. Certain 4xx failures release the reservation; uncertain failures (timeout, 5xx) keep the reservation locked and block any retry until the operator inspects Teams/Outlook and resolves it with `visum delivery resolve ID --outcome sent|not_sent`.
- **Incoming-message wakes**: during `adoption` phase with `reveil_message_entrant = 1`, every new message from a human (1-on-1 chat, direct `to` email, a group that wakes (see *Groups* below) — excluding bots/automates and Outlook `other`) raises a `incoming_message` wake.
- **No wake-up lost in silence (visum#127)**: a wake-up that was not delivered is retried until acknowledged (10 min, then doubling up to 1 h); one delivered but not acknowledged is reminded after 1 h, then 2, 4… (24 h at most). Both stop after 7 days, or when its messages are handled; at most 3 per pass, inside the window (an urgent message: while its space is open). A failed wake-up does not take its messages out of the next checkpoint, and `welcome` lists it under `failed_wakeups`. The same warning 5 passes in a row raises one `health` wake per streak.
- <a id="people-and-identifiers"></a>**People and identifiers (visum#144)**: a person is recognised by a **stable identifier** (account id, address), **never by a name**. Each identifier keeps the system and the account it was seen in. An unknown account or address becomes a separate person, `to_qualify`; when the members of a chat give both the account and the address, that links them. A resemblance (same name, shared alias, shared identifier, same chat member) is only a **suggestion**: `maybe_same_as` in `message show`, `wakeup show`, `person show` and `context`, with the command that merges the two records (`if_same`) and the one that keeps them apart (`if_different`: `person distinct A B`, the suggestion then never comes back); `people_to_match` in `welcome` counts the pairs left. **A suggestion blocks nothing and triggers nothing**; the agent settles it. Links made by name alone before this rule stay in force: `person identities --by-name` lists them, `person identity-confirm N…` keeps the right ones, `person identity-unlink N…` removes the wrong ones (past messages keep their author). A name that several people bear is refused with the list of candidates; a calendar attendee known only by name gets a label "(by name)" and no identity. In the member check of a group chat, a member without an address is shown with their account id, and so is a member of another organization, whose address is marked `(unverified address)`: that address alone never satisfies a check. A new chat started with an address alone is held to the same rule.
- **Automated senders** are recognised by technical mailboxes (`no-reply`, `mailer-daemon`, `postmaster`…) and by the person's nature (`person nature`), never by an ordinary word in a name or an address.
- **Burst calm deferral & send closure**: candidate messages in a thread are held if the latest message from another person is less than 2 minutes old (single deferral, capped at 4 minutes), then grouped into one wake covering the entire burst. Messages of the burst already in an acknowledged wake are not repeated (visum#175): the wake's `detail` counts them, and `wakeup show` gives `earlier_open_messages` (`channel_id`, `title`, `messages`). Bypassed for `48:notes` and for channels in **reactive mode** (`visum channel make-reactive CANAL --minutes 30`). `propose` targets the last message of the same person's burst and marks earlier open messages of that burst as `proposed` (`--exact` disables this). On a successful `send`, `mail reply`, or `delivery resolve --outcome sent`, every `proposed` message covered by the proposal moves to `sent` with reason `burst_of_send #ID` (`regles.messages_rafale_envoi`), unless its latest `proposed` status points to an `open` or `decided` proposal created after that send; `visum message backfill-bursts [--dry-run] [--apply]` fixes historical rows (read-only by default).
- **Hot chat right after send**: on a successful send to a Teams chat (`chat_1a1`, `chat_groupe`), `canal.chaud_jusqu_a` is set to `now + conversation_minutes` (default 15 min) without waiting for the next collection pass, and never shortens an already longer window (`regles.chaud_apres_envoi`). Mail, team channels, `--dry-run` / simulated sends, and failed sends are unaffected.
- **Teams reactions read-back**: the Teams pass periodically re-reads the last 10 messages of active chats (`reactions_par_passe = 2`, every 10 min) and closes messages that the account holder already reacted to (`emetteur = titulaire`), preventing redundant proposals.
- **Messages covered by an owner reply**: a reply the account holder wrote directly (`sender = owner`) **never closes anything on its own** (visum#132). The open messages of others received before it in the same conversation become `to_confirm` (a state derived at read time, `regles.couverture`; nothing is written): the agent reads the reply and decides. Words are never read; the cause only says who answered, where and when:

  | Cause | When |
  |---|---|
  | `owner_reply` | less than 7 days later in a one-to-one chat or a mail thread; less than 1 hour later, with nobody else in between, in a group chat or a team channel |
  | `late_reply` | later than that |
  | `group_interleaved` | someone else wrote in between, in a group |
  | `agent_without_send` | an agent message without a traced send (`assistant_presume`) |

  A traced send (`send`, `mail reply`) still closes at send time (`burst_of_send #ID`, above), and so does a reaction of the account holder. `message confirm CONVERSATION --outcome settled|to_reply` settles every `to_confirm` message of the conversation at once: `settled` closes them (reason `settled_by_reply #ID`), `to_reply` keeps them to handle; messages received after the reply are not touched. Any status the agent sets after the reply holds, even an unchanged one (`message qualify ID --status to_reply`); a later reply asks again. A message answered soon after (`owner_reply`) raises no immediate wake and no reminder: it waits for the checkpoint. Messages nothing was expected from (`informational`) stay so. Closures written before (`covered_by_reply #ID`) stay closed.
- **Historical backfill** (`collection history`): stores past messages closed, so it leaves to collection anything received since its last pass (`messages.left_to_collection`), which collection then picks up and can wake on. `--until DATE` limits it to messages received strictly before that date (a date without a time is local midnight); such a run keeps its own resume cursors.
- **Derived processing state & one shared triage list**: a pure function, `noyau/triage.processing_state(message, conversation, context)`, returns `{state, cause, covered_by}` for any message. **It writes nothing and adds no column**: states are derived at read time. One shared list (`services_triage.liste`) feeds `to-handle`, `welcome` (`to_handle` counts), the checkpoint (`to-handle --checkpoint`, new since the previous checkpoint) and the wake-up planner's pending count, so they agree.

  | State | Meaning | In `to-handle` |
  |---|---|---|
  | `to_handle` | a message from someone else that expects action from the owner (`known_sender`, `first_contact`, `meeting_change`, `urgent`, `case`, `explicit_to_reply`, `owner_note`) | `messages` |
  | `to_validate` | a proposal is waiting for the owner (`proposed`); their answer ends it: `no_follow_up` closes its messages, `refused` puts them back to `to_reply` | `messages` |
  | `to_confirm` | a reply of the owner may cover it (`owner_reply`, `late_reply`, `group_interleaved`, `agent_without_send`); `covered_by` names that reply. Nothing is closed: the agent decides | `to_confirm` |
  | `to_read` | nothing to do, but from a real correspondent: a copy, or a group the owner has not written in for 120 days, from a known sender (`copy`, `group_owner_silent`, `explicit_to_read`, `to_read`) | `to_read` |
  | `informational` | automated sender, list, or a copy / silent group **from an unknown sender** (`automated_sender`, `copy_unknown_sender`, `group_unknown_sender`), or an answer to a meeting invitation without a comment (`meeting_response`) | hidden: count in `hidden`, list with `--all` |
  | `handled_by_owner` / `handled_auto` | covered by a reaction, a send, or a reply closed before visum#132 (`covered_by_reply`, `owner_reaction`, `burst_of_send`, `sent`), from the covering message or `send.mode` | hidden: count in `hidden`, list with `--all` |
  | `closed` | any other closure (`explicit_status`, `closed_by_code`) | no |

  Precedence, from strongest to weakest: a proposal; `to_confirm` (unless nothing was expected: `informational`); an explicit status (set by someone other than `code`; one set after the reply settles `to_confirm`); a case (`case`); a meeting answer without a comment; urgency (a stored urgency or an `urgent` follow-up rule); a follow-up rule (visum#26); then the code defaults: `informational`; `to_read`; `to_handle`. Urgency always wins over `informational` and `to_read`, with one exception: a meeting answer without a comment (Accepted / Declined / Tentative, empty body) is `informational` even when an urgency rule matches its sender, since it writes nothing. An answer with a comment is an ordinary message. A closure written by `code` (`covered_by_reply`, `burst_of_send`, a reaction) reads as a coverage. **Known sender**: the owner or the agent wrote to them at least once (a reply in a one-to-one chat with them, an owner mail with them in to/cc, or a reply in a conversation after one of their messages); computed in one query per call. `to-handle` returns `total` (to handle + to validate), `states` (every count), `messages`, `to_confirm`, `to_read` and `hidden` (one line: what is hidden and how to see it); each message carries `state`, `cause` and `covered_by`. `--all` adds `informational` and `handled`; `--why ID…` explains the state of any message, open or not. Source classification (#27): `other` from an unknown sender -> `informational` (cause `promotion`); from a known sender it never hides a message. Reserved input, empty until its batch ships: the follow-up level (`watch` -> `to_read`, `mute` -> `informational`, #26).
- **Notification echoes (visum#69, `noyau/echos.py`, pure)**: a chat platform also mails a notification for a message Visum already collected from the chat ("X sent a message", "X mentioned you", missed-activity summaries). A mail from a known notification sender of a platform whose chats are collected (Microsoft Teams: its no-reply notification sender) is linked to its **original** when a collected chat message of that platform matches: received from 24 h before the mail to 10 min after it, its text starting with the mail's first line (letters and digits only: spaces, punctuation, emoji and invisible characters are ignored), from the person the subject or the sender name names (English or French subjects such as "X sent a message", or a sender name such as "X in Teams"; a summary that names nobody needs an excerpt of at least 8 letters). The closest one in time wins. The link is **derived at read time, nothing is written**: the echo is `informational`, cause `notification_echo`, `echo_of: <original id>` in `to-handle --why`, and `message show`, `search` and `exchanges` mark it with `echo_of`; the original carries the real state. A notification with no collected original stays an ordinary message.
- **Partial reading**: `exchanges` filtered on a channel, a space, an account or a tool, and `search --person P` with such a filter, add `partial_reading`, one line, when the same person has a more recent exchange outside the filter ("newer exchange with X in one_on_one_chat (…) outside this filter: see `exchanges --person X`"). The filtered reading is not refused.
- **Configurable checkpoints (visum#30, `noyau/points.py`, pure)**: nothing about the checkpoint rhythm is hard-coded. In `assistant.ini`:
  - `[checkpoints]` holds the defaults: `times = 08:00, 13:00, 17:00`, `days = mon-fri`, `weekly_report = fri 17:00` (the weekly report of automatic sends), `weekly_review = fri 08:00` (the weekly review of old unread messages, #29). With no configuration the schedule is exactly the one before.
  - `[espace.<slug>]` and `[compte.<slug>]` override any of them with `checkpoint_times`, `checkpoint_days`, `checkpoint_weekly_report`, `checkpoint_weekly_review`. The most specific scope wins: **account > space > defaults**. There is no channel scope: a channel follows its account.
  - A collection pass emits the checkpoints of its account's schedule, and a checkpoint counts the messages of the accounts whose schedule has that checkpoint today: a message is shown at the checkpoints of its own scope. The pass must run inside its collection window, which is not set here: `[collecte] heure_debut` / `heure_fin`, and per space `heure_debut`, `heure_fin`, `jours_ouvres_seulement`.
  - A missed checkpoint (no pass within 12 minutes of its time) is caught up by the first pass that follows inside the window: the latest one due today, once.
  - A checkpoint is named by its local time (`8h`, `13h`, `12h30`). `--checkpoint` takes a configured time (`19:00` or `19h`), `current`, or one of the historical `8h`, `13h`, `17h`.
  - `checkpoint list` shows the effective schedule per scope (`schedules`: `scope`, `slug`, `times`, `days`, `weekly_report`, `weekly_review`, the next 3 checkpoints in `next`), and `weekly_off_schedule` when a weekly moment is not one of the scope's checkpoints (it would never fire there).
  - Deadlines counted in working days (a case waiting for the owner, follow-up reminders) use the `days` of the default schedule.
- **Personal settings (visum#166, `noyau/reglages.py`, pure)**: `setting list` shows each setting in plain words with its value, its default and its origin (`set`, `assistant.ini` or `default`); `setting set NAME VALUE` checks the value and applies it from the next pass; `setting reset NAME` drops it. The agent may use them without an approval. A value set this way wins over the same value in `assistant.ini`, which wins over the default; it is stored in `reglage` (key `setting.NAME`, `setting.NAME@SPACE`), every change kept in `historique`.

  | Setting | Value | Default | In `assistant.ini` |
  |---|---|---|---|
  | `wake_hours` | `8-20` (whole hours) | `8-20` | `[collecte] heure_debut`, `heure_fin` |
  | `wake_days` | `mon-fri` or `mon-sun` | `mon-fri` | `[collecte] jours_ouvres_seulement` (1 or 0) |
  | `checkpoint_times` | `"08:00, 13:00"` | `08:00, 13:00, 17:00` | `[checkpoints] times` |
  | `quiet_minutes` | 0 to 30 | 2 | - |
  | `group_active_days` | 1 to 3650 | 120 | - |
  | `reply_late_days` | 1 to 60 working days | 2 | - |
  | `case_late_days` | 1 to 60 working days | 5 | `[case] waiting_owner_days` |
  | `meeting_change_days` | 1 to 14 | 7 | - |

  - The first three take `--space SLUG`, for a space declared in `assistant.ini`. A value set without `--space` holds for every space, whatever `assistant.ini` says of it, except a space with its own set value; `reset` gives the file's values back. Outside the general hours and days, a wider space still only lets `urgent` through, plus its checkpoints.
  - Nothing that widens what may be sent (send modes, mandates, phase, suspended sending), no account and no secret is a setting: an unknown name is refused.
  - A deadline already stored on a case or a message keeps the delay it was given.
- **Reading summary of `to_read` (visum#29, `noyau/lecture.py`, pure)**: the code groups, caps, counts and dates; **it never closes a `to_read` on its own**, and neither acknowledging a checkpoint nor age is a reading signal.
  - Groups: one per conversation, with its source (the team of a team channel, otherwise the senders); a known sender first, then the most recent.
  - `to-handle --checkpoint` gives `reading_summary`: at most **5 groups** (`groups`, each with `shown`, the number of checkpoints that showed it), the rest as one line (`remaining`, `more_line`), and the old unread as a count (`old_unread_total`, `old_unread_line`) with the date of the weekly review.
  - What a checkpoint showed: when collection emits a checkpoint, it writes one `historique` row (`table_nom='reveil'`, `champ='lecture'`, next to the existing `champ='point'` row) whose value is a JSON array of the ids of the `to_read` messages it showed. These rows are not wake-up links (`reveil_message` stays "what woke the agent"), so `already_signaled`, the checkpoint count, `wakeup show` and `wakeup close` do not change; closing a checkpoint wake-up never closes a `to_read`. **Limit: with no checkpoint emitted (outside the window, nothing pending), nothing is counted.** Only the real family counts, not shadow passes.
  - A group shown at **2 checkpoints** without a signal is **old unread**: still open, only counted. A new message in the conversation makes the group fresh again.
  - **Weekly review**: the checkpoint set by `weekly_review` (default Friday 08:00, see configurable checkpoints). `reading_summary.weekly_review` carries the old unread groups, one grouped `question` for the owner, and `suggest_mute`: the conversations already closed as seen at two earlier reviews, to propose moving from `watch` to `mute`.
  - `reading seen [--conversation ID …] --approval "…" [--dry-run]` closes the old unread messages (all, or those of the conversations given) with reason `seen_per_owner`, read back by `to-handle --why` as `closed`, cause `seen_per_owner`. It is the only bulk closure of `to_read`.
- **Cases in triage (visum#28, `noyau/dossiers.py`, pure)**: a case says who handles a conversation, with no new column: `open` (the assistant), `waiting_owner` (the owner handles it, or a decision of theirs is expected), `waiting_third_party` (someone else must act), `closed` / `abandoned`.
  - `case open TITLE --from-message ID [--state open|waiting_owner|waiting_third_party] [--deadline …]` attaches the message and the **open burst** of its conversation: every other open message that is not the owner's or the assistant's and not already in another active case (`attached`). Later messages of the conversation join the case at collection, as before.
  - A case set to `waiting_owner` (at opening or with `case state ID --state waiting_owner`) is due in `[case] waiting_owner_days` working days (5 by default, in `assistant.ini`) unless `--deadline` is given. Once that date passes, the checkpoint wake-up counts it among what it reminds.
  - `case state ID --state closed|abandoned` closes the case's messages that are **still open**, with the coded reason `case_closed #ID` (`closed_messages`, `message_reason`); `to-handle --why` reads them as `closed`, cause `case_closed`, with `case`. `--dry-run` gives the same plan and writes nothing.

  ```ini
  [case]
  waiting_owner_days = 5     ; working days before a case waiting for the owner is due
  ```
- **Follow-up rules (visum#26, `noyau/suivi.py`, pure; `follow_rule`, migration 30)**: one model for what the owner wants to see. A rule targets one **axis** and sets one of five **levels**. Collection keeps every message at every level: memory and search keep everything.

  | Level | Agent wake-up | `to-handle` | Checkpoint |
  |---|---|---|---|
  | `urgent` | immediate | `to_handle`, at the top | reminded until handled |
  | `follow` | the existing wake-ups (incoming message, topic to frame), after the calm delay | `to_handle` | reminded when late |
  | `checkpoint` | none | `to_handle` | shown at the next checkpoint (its scope comes with #30) |
  | `watch` | none | `to_read` | read summary |
  | `mute` | none | `informational`: count only (`--all`) | nothing |

  Axes, from the most specific: `sender` (a person), `event_change` (a calendar change: `cancelled`, `modified` or `any`), `conversation` (a channel), `domain` (of the sender's address), `team` (the team of a team channel, from its reference), `topic`, `account`, `source_type` (a channel type, a kind of channel, or the source classification `other` / `primary`; at equal axis a channel type comes before a kind). Resolution: `urgent` always wins, on any axis; otherwise the most specific rule wins; at equal specificity, the most attentive level. A topic whose perimeter is `do_not_handle` reads as an implicit `mute` rule on that topic (`implicit: do_not_handle`). With no rule, the code defaults apply: a known correspondent writing directly, or in a group the owner takes part in: `follow`; a known correspondent in copy, or a group the owner does not take part in: `watch`; an unknown sender writing one to one on an instant messaging channel (a first contact): `follow`, it wakes the agent; an unknown sender writing directly on another kind of channel (a mailbox, a social network): `checkpoint`; an automated sender, a list, a promotion from an unknown sender, or an unknown sender in copy or in a silent group: `mute`; an unknown sender in a group the owner takes part in: `checkpoint`. Every channel has one kind, from its `canal.type`: `instant_messaging` (`chat_1a1`, `chat_groupe`, `canal_equipe`), `mailbox` (`conversation_mail`), `calendar` (`agenda`), or `social_network` for the conversations of a connector that declares `SOCIAL_NETWORK = True`; collection and triage read the same default. `to-handle --why ID` gives `level` and `rule` (`{id, axis, target}`, null for a code default).

  **A meeting that someone else moves or cancels** (visum#167) becomes a message that gives the old and the new time. With no rule, or with a `follow` rule, it wakes the agent like an incoming message when the old or the new time is within the next 7 days (setting `meeting_change_days`); further away, the next checkpoint shows it (`to_handle`, cause `meeting_change`). Nothing is said of a change by the owner or the agent, a past meeting, a meeting the owner declined, or an edit that moves no time; a change to a whole series gives one message. Any other calendar change becomes a message only when a rule gives it the level `urgent` or `checkpoint` (an `event_change` rule, or a rule on its organizer); a rule always wins, and `watch` or `mute` silences a moved meeting. A known upcoming meeting that a complete reading of the calendar no longer shows is read again by its id (read-only, 10 per pass, once a day each): it comes back with another time (moved), cancelled ("no longer on the calendar"), or is not found (marked removed, nothing said).

  `follow list [--all]`, `follow set --person|--event-change|--conversation|--domain|--team|--topic|--account|--source-type X --level L --approval "..."` (one axis; an active rule on the same target is replaced) and `follow remove ID --approval "..."`; writing a rule needs the owner's approval. Migration 30 copied the urgency rules into `follow_rule` (`personne` → `sender`, `mot` → `keyword`, `changement` → `event_change`; `reveil_immediat` → `urgent`, `point_suivant` → `checkpoint`, `ignorer` → `mute`), closed ones included, with their approval and validity; `regle_urgence` is kept read-only for history (triggers refuse any write). No rule reads the text of a message (visum#119): migration 32 ended the word rules still in force (axis `keyword`); `follow list --all` still lists them, nothing evaluates them. The `urgency` commands were removed (visum#123): use `follow list|set|remove`. The send-mode rules (what the agent may send) and the temporary reactive mode are unchanged.
- **Groups (visum#134)**: the owner decides group by group what they want to see, with their agent; Visum applies it. In a decided group, the rule decides alone, for `to-handle` and for the wake-up: participation changes nothing (a rule on the sender stays more specific). One exception (visum#175): under a `checkpoint` rule, a message that names the owner personally still wakes the agent; `watch` and `mute` stay silent. In an undecided one, the code defaults stand in, with one definition of "takes part" on both sides: the owner or their agent wrote in it within 120 days before the message, or since; a mention of the owner always wakes. A group is decided when a rule applies to all that is written in it (conversation, team, topic, account or channel type). The undecided groups where somebody wrote in the last 14 days are told to the agent, with the command that decides: `groups_to_decide` in `welcome` (one line) and at the first wake-up of a group (`wakeup show`), `group_to_decide` in `message show`. Bots never wake, in any group.
- **Meeting answers (`message.meeting_response`, migration 29)**: the Microsoft 365 connector marks an item of type `eventMessageResponse` at collection (`accepted`, `declined`, `tentative`, or `unknown` when Graph gives no kind); a bare answer gets no urgency and raises no wake. A mail collected before the column is recognised by its subject prefix (Outlook's, English or French: `Accepted:`, `Declined:`, `Tentative:`, `Accepté :`, `Refusé :`, `Provisoire :`) and its empty body, with no call to the provider.
- **Wake-up pace (visum#174, `wake_pace`, migration 36)**: the rules say **what** the owner wants to see; a pace says **how often** a group or channel wakes the agent. The agent sets it alone, without approval.

  `wakeup pace set --conversation ID|--team T|--topic S|--account A --every 2h [--until DATE] --reason "…"` (one target; a pace in force on the same target is replaced), `wakeup pace list`, `wakeup pace stop ID|--all`.
  - **Bounds**: `--every` from 5 minutes to 4 hours; `--until` a date (to the end of that day), a time (`20:00`: the next one) or both (`2026-12-12T20:00`), 7 days at most, the end of the local day by default. When several paces match, the most specific wins (conversation, team, topic, account).
  - **Interval**: it runs from the last wake-up of that conversation that reached the agent; a conversation with none wakes at once. Once it is over, all the held messages leave in one wake-up. Outside the wake window nothing leaves, as before: what was held leaves when it opens.
  - **Always at once, with everything held in that conversation**: a message that mentions the owner personally, or whose connector cannot tell; a message under an `urgent` rule. A direct message, a mail, the calendar and the notes chat are never held. A conversation in reactive mode ignores the pace.
  - **Nothing is lost**: a held message keeps its status, stays in `to-handle` and at checkpoints, and is kept in the database (`postponed_wakeup_info`). The pace is read at every pass: setting it, stopping it or its end takes effect at the next one. A message handled, or answered by the owner, in the meantime no longer wakes.
  - **No effect** where the connector does not tell mentions (module attribute `MENTIONS`): `pace set` says so in `note`.
  - The paces in force, with their reason and end, appear in `wakeup_paces` (`welcome`, `to-handle --checkpoint`).
- **Stored urgency**: the urgency written at collection counts only while a rule in force gives it; once its rule is closed, the message follows the other rules and the code defaults. The row itself is not changed. The rule that gave the urgency is recorded with it (visum#137): `message show`, `wakeup show` and `context message` show it as `follow_rule` (`id`, `axis`, `target`, `level`, and `valid_to` once it has ended), and `to-handle --why` in `rule`. A message collected before has none.
- **`to-handle` by conversation** (visum#25, `noyau/conversations.py`, pure): the shared list grouped by conversation, one entry each. A conversation takes the strongest state of its open messages (`to_handle`, `to_validate`, `to_confirm`, `to_read`, then the hidden ones) and goes in one section: `to_handle` (to handle or to validate), `first_contacts` (every message to handle in it comes from a sender the owner never exchanged with), `to_confirm`, `to_read`; `--all` adds `informational` and `handled`. Within a section: the most urgent first, then the oldest waiting message. At most `--limit` (50) per section. Each entry: `conversation`, `title`, `channel_type`, `state`, `cause`, `messages` (count), `ids`, `last_received_local`, `urgency`, `first_contact`, plus `to_validate` (ids), `covered_by` (the latest reply to read, with `show`, the command that reads it, and `command`, the one that settles) and `to_confirm` (ids of messages to confirm in a conversation listed in a stronger section: still the agent's to decide). The data also carries `total` (conversations to handle, first contacts included), `conversations` (count per section), `states` (message counts), `hidden` and `cases`: one line per active case that needs a look (visum#28): waiting for the owner, past its deadline, or with a new message in its conversation (`reasons`: `waiting_owner`, `due`, `new_messages`; `new_messages` also gives the count), with its deadline in working days (`working_days_left`, negative when overdue). Out of `--json`, the command prints its own screen (a summary line, then the sections); `--messages`, `--why` and `--checkpoint` keep the key/value rendering.
- **`to-handle --awaiting-reply`**: the conversations whose last message is the owner's or the assistant's (`last_word`: `owner` or `assistant`, with the send `mode` when traced), last word in the last 30 days (`--since DATE` to change it), oldest first, then the cases waiting for a third party (`waiting_third_party`). The reminder column is the deadline of the case the conversation belongs to, the only reminder stored today; a reminder of its own comes with #30. Notes and calendar channels are left out.
- **`to-handle --messages`**: the previous view, one line per message (`messages`, `to_confirm`, `to_read`).
- **Source classification (`message.source_class`)**: how the source classified a mail, stored once at collection and never changed: `other` for a Gmail category tab other than Primary (Promotions, Social, Updates, Forums) or a Microsoft 365 `inferenceClassification` of `other`; `primary` otherwise; `NULL` when the source has none (chats, IMAP) and for mails collected before migration 28. Connector contract: a collected Message may carry `classe_source` (`primary` | `other` | absent); a connector that can read it again exposes `lire_classe_source(ref)`, read-only. `message show` returns `source_class`. Backfill: `message refetch-source-class [--account SLUG] [--since DATE] [--limit N] [--apply]`, covering every configured account whose connector exposes `lire_classe_source` by default (or one account with `--account SLUG`), read-only at the provider (Gmail `format=minimal`, labels only; Microsoft 365 `$select=inferenceClassification`), throttled like `mail refetch-bodies`; dry run by default, `--apply` backs up the database first and writes only rows still `NULL`. Output: totals and counts per account (`by_account`), skipped accounts with their reason (`skipped`), and ids, never message text.
- **Teams Markdown & size limit**: simple Markdown (`**bold**`, `*italic*`, `- ` lists, links, headings, tables, blockquotes, `---`) is rendered to escaped HTML. Messages exceeding 28,000 bytes of rendered HTML are refused (`message_trop_long`); warning above 24,000 bytes.

## Email Guardrails (`assistant/noyau/mail.py`, `assistant/services_mail.py`)

- **Never automatic**: no mandate can enable automatic email sending (`mail_auto_interdit`). Every email requires a validated proposal or the owner's approval (`--approval`).
- **A proposal covers only the approved reply**: with `--proposal`, `mail reply` sends the approved text (`--text` may be left out) to the sender of the original email, with the subject of a reply and nothing attached. Anything else (a forward, a new email, another recipient or a copy, another subject, an attachment or image) is refused (`proposal_email_different`, `proposal_not_an_email`): it needs the owner's approval for that email (`--approval`). An approval already used to decide a proposal cannot authorize an email.
- **Text from a file (`--file`)**: the attachment path rules apply (blocked folders, links, secret-looking names): `attachment_forbidden`.
- **`mandate set` ignores no option**: a scope (`--channel`, `--channel-type`, `--person`, `--group`, `--topic`) or a mark without `--send` is refused; with `--line`, write them in the line. The lines about a group say who is in it (`members`), in `mandate …` and `mode matrix`.
- **Explicit recipients only**: `--to` and `--cc` declared at pre-flight are the exact recipients; original email recipients are never copied implicitly, and BCC is always empty.
- **Draft read-back before send**: every email (`forward`, `reply`, `create`) creates a draft, attaches files (single POST up to 3 MB, Graph upload session up to 150 MB; warning above 20 MB), **reads the draft back from Graph**, compares normalized recipients and attachments against the pre-flight declaration, and aborts + deletes the draft on any mismatch (`destinataires_ecart`, `pieces_ecart`).
- **Images in the body (visum#77, Microsoft 365 and Gmail; Teams: see below)**: put a placeholder `[image: chart.png]` in the text and give `--inline chart.png=/path/to/chart.png` (repeatable) to `preflight open` (or `preflight confirm`) and to the `mail` command. The body is sent as HTML, the placeholder replaced by `<img src="cid:…">`.
  - Microsoft 365: an inline `fileAttachment` (`isInline`, `contentId`) on the same draft, read back before sending. Gmail: a `multipart/related` part (the HTML and the image, `Content-ID`, disposition `inline`), read back from the draft.
  - **Refused before any call**: a placeholder without its `--inline`, an `--inline` without its placeholder, a malformed `NAME=PATH`, a name given twice (`image_refusee`).
  - **PNG, JPEG and GIF only**, recognised by their first bytes (not the file extension), **3 MB at most per image**; the attachment path checks apply too (blocked folders, secret-looking names). Another connector refuses an image in the body.
  - **Sealed**: the confirmation binds each image (name, size, sha256, `cid`) into `mail_sha256`, next to the text hash; an image changed after approval is refused at sending. Without an image the seal is the one it was.
  - The pre-flight shows `inline_images` (`name`, `size`, `mime`, `sha256`, `cid`) next to `attachments`; `--dry-run` shows them in the planned calls.
- **Images in a Teams chat message (visum#113, Microsoft 365)**: the same placeholder `[image: chart.png]` and `--inline chart.png=/path/to/chart.png` (repeatable), on `preflight open --action message` (or `preflight confirm`) and on `send` (one-to-one chat, group chat, reply to a message, first message with `--person`).
  - Graph: the message body is HTML and each image goes in `hostedContents` of the same `POST /chats/{id}/messages` (`@microsoft.graph.temporaryId` `1`, `2`…, base64 `contentBytes`, `contentType`), called at the placeholder by `<img src="../hostedContents/N/$value">`. No OneDrive upload.
  - **Same checks as a mail**: refused before any call (`image_refusee`) for a placeholder without its `--inline` or the reverse; PNG, JPEG and GIF only, by their first bytes, 3 MB at most each; the attachment path checks apply. A connector other than Microsoft 365 refuses an image in a Teams message.
  - **Sealed**: `preflight confirm` reads each image again and binds its name, size and sha256 to the confirmation; at `send`, an added, removed or changed image is refused (`preflight_attachments_different`). The content check (#110) never flags the placeholder.
  - **After the send**: the posted message is read again (`GET /chats/{id}/messages/{id}/hostedContents`). Fewer hosted images than declared, or a failed re-read, is a warning and `inline_images_check` (`declared`, `hosted`, `gap`) in the result; the message is never sent again.
- **Blocked attachments**: files under `~/.config`, `~/.ssh`, `~/.gnupg`, `~/.local/state/m365*`, `~/.local/state/assistant` (or Windows equivalents), secret-looking filenames (`token`, `.env`, `id_rsa`, `*.key`, `*.pem`, `credentials`), and executable extensions (`[mail] extensions_interdites`) are strictly refused (`piece_interdite`).
- **Never marked on email**: the `🤖 Assistant` prefix is Teams-only; emails are always sent clean (`ninja`).

## Calendar (`assistant/noyau/agenda.py`, `assistant/services_agenda.py`)

- **Conflict detection**: strict overlap between active, non-declined, non-free events; all-day events count only when `busy` or `oof`.
- **On-demand reads go to the item's own account** (visum#159): reading an event, a mail (`message show --fresh`, `mail thread`), an attachment or an image again uses the connector and the account of its channel. When that account is not known, nothing is read: error `account_unknown`, or a warning when an event's stored row can still be used. An event that is not in the database has no known account: only the default one is read, and the error says so. `agenda list --read-source` reads the account chosen by `--account` (or the other filters), else the default one.
- **On-demand lookup beyond 14 days**: events outside the 14-day collection window are fetched read-only on demand (`GET /me/events/{id}` or `iCalUId`) along with same-day events for conflict checking.
- **Explicit decisions**: `agenda decision` records `attending`, `skip_without_reply`, `declining`, `delegating`, `to_decide`, or `tentative`. Any write contradicting a user-stated decision (including "do not reply") is refused.
- **Blocks vs. meetings**: `agenda create` creates a `[Bloc assistant]` hold with **zero attendees** (supports `--private` and `--day YYYY-MM-DD[..YYYY-MM-DD]`). `agenda meeting` creates a real meeting with explicit `--invitee` / `--optional` attendees and a Teams link by default (`--no-teams` for in-person). Accepting, tentative, creating a block, or creating a meeting always counts as `engagement = oui`.

## Owner Approval (`--approval`)

Writes that need the owner's word (deciding a proposal, a mail or a reaction without a proposal, granting, confirming or revoking a mandate, overriding the mark, a meeting decision, a rule or a style stated by the owner, `auto resume`) take `--approval "<text>"`. What Visum does with it is set in `assistant.ini`:

```ini
[approval]
verify = none           ; none (default) | notes | bridge
```

- **`none` (default): declared.** Any non-empty text saying where and when the owner agreed (`--approval "thread 12 msg 34"`, `--approval "phone call, 12/07"`) is recorded as given and not verified: one `approval` row per declaration (`source: declared`, `check_status: unverified`, the text in `citation`), cited by the send, the decision or the mandate it authorizes, and written to `ecritures.log` as `declared: <text>`. An empty `--approval` is refused (`approval_missing`). This also holds for a text that commits the owner: in this mode, the safeguard rests on the agent's honesty.
- **`notes`: verified in the notes chat.** Only `notes <id>`: a message the owner wrote in their self-notes chat, checked in the local database (owner author, no `🤖 Assistant` mark, not sent by Visum, later than the proposal). Thread references are refused (`approval_outside_mode`).
- **`bridge`: verified through the control bridge.** `notes <id>` as above, and, with `[notification] mode = bridge`, `fil N msg M` / `thread N msg M`, read through the bridge `read` action and checked against `[bridge] owner_author` (in the owner's thread, later than the question, used once).

In a verified mode, only a verified approval authorizes a write: an approval declared earlier no longer counts, and a mandate granted on one stops opening `auto` (`mandate_approval_unverified`) until it is granted again. `visum approval verify CHANNEL MSG` verifies a bridge message whatever the setting.

**Threat model**: with a declared approval, Visum protects against mistakes (sealed text, recipients, a thread that moved, a single send), not against a malicious agent. For that, turn on `verify`.

## Notification Modes & `ChannelBridge` (`assistant/notification.py`, `assistant/pont.py`)

Configured in `~/.config/assistant/assistant.ini`:

```ini
[notification]
mode = notes            ; notes | command | bridge
commande_reveil =       ; command mode: executable + args (no shell)
delai_s = 30            ; command mode: timeout in seconds
plafond_heure = 20      ; notes / command modes: max writes/hour to notes chat
```

| Action | `notes` | `command` | `bridge` |
|---|---|---|---|
| Agent wake | `🤖 Assistant` line in `48:notes` | runs `commande_reveil … "<wake line>"` | `ChannelBridge` `wake` action |
| Proposal (`propose`) | no card posted (`bridge: null`) — the agent asks the owner on its own channel and logs the answer with `proposal decide` | same | same |
| Auto-send report | in `48:notes` | in `48:notes` | `ChannelBridge` `post` action |
| Verified approval (`[approval] verify = notes \| bridge`) | `notes <id>` only | `notes <id>` only | with `verify = bridge`: `fil N msg M` (via `bridge` `read`) or `notes <id>` |
| `[bridge]` config required | No | No | Yes |

In `bridge` mode, `assistant/pont.py` invokes an external executable (`[bridge] cmd`) with a JSON request on stdin and reads a JSON response on stdout supporting 4 actions: `wake`, `post`, `ask`, and `read`. See [`TRIGGERS.md`](../TRIGGERS.md) for the exact JSON contract.

## Hybrid Local Search (`assistant/noyau/recherche.py`, `assistant/embeddings.py`)

100% local semantic + lexical search across messages, people, topics, folders, rules, notes, events, the log, and proposals:
- **Model**: quantized ONNX `multilingual-e5-small` (~118 MB, 384-dim float32 unit vectors), executed in a short-lived child process (`nice -n 15`, 2 threads, JSON-lines stdin/stdout) inside `~/.local/share/assistant/venv` — zero background daemon, zero open port, zero network calls after install.
- **Passages (`noyau/passages.py`, pure; migration 40)**: an object has one vector for its head (the first 1,500 characters, table `embedding`) and one for each passage of its whole text (about 350 characters, cut at empty lines, list items and ends of sentences, title in front; tables `embedding_passage` and `embedding_objet`). An object's score is that of its best passage, which is the `excerpt` shown: one result per object. The quoted end of a mail that repeats an earlier one is not indexed twice. Left out: decisions and lessons (they are rules), a proposal whose sent message was collected, the versions of a proposal except the one sent or else the last, attachments and the body of meetings (not stored). A text over 20,000 characters is stored, so searched, only up to there. The security banner a mail filter adds is left out (what stands between its own two marks).
- **Catch-up**: `visum search index --all` (low priority, resumable, whole objects). Meanwhile search works with the vectors there are; `search state` gives `to_split`. New rules, notes or messages are found at once: a search makes the few vectors missing (24 and one second at most) while the model is open.
- **Install**: `visum search install` (Linux & macOS; optional — Visum runs cleanly without it using FTS5).
- **Ranking**: each object has one score, that of its best passage: its meaning (the cosine, brought between the median and the best of this question) plus the words of the question it holds, a rare word weighing more than an ordinary one, whatever the accents, plurals and empty words. The messages come first, in `results`; the rest (people, rules, notes…), five at most, in `records`. With `--types` and no message, or when no message is found, they are the `results`. Automated messages are apart, three at most, in `automated` (`--with-automated` leaves them among the others); they are excluded from `maybe_useful` in a `to_know` block.
- **Secret redaction**: `masquer_secrets` masks passwords, tokens, bearer headers, JWTs, API keys, and 32+ char hex/base64 strings (`••••`) in all search snippets and pre-flight excerpts before truncation.
- **Local coverage**: local `search` and `exchanges` only cover messages stored since collection started (`covered_since` per account in `collection state`, oldest stored message). When an account's `covered_since` is later than `--since` (or recent, under 90 days, when no `--since` bound is given), the result adds a `coverage` block (`accounts`, `warning`) and emits a one-line warning pointing to `mail search` at the provider for older history.

## Rules

A rule is what the agent must remember: one sentence, when it matters, what it concerns. It is read; it never allows nor blocks anything. Rules took the place of decisions and lessons, which had no link to the moment they were needed.

| Command | What it does |
| :--- | :--- |
| `rule add "<text>" --moment M` | Adds a rule. `--approval` says the owner stated it (else it is inferred); `--quote` keeps their own sentence and needs `--approval`; `--replaces ID` (repeatable) replaces one or several rules, all or none. |
| `rule list` | Rules in force, the newest first; `--moment`, the targets, `--to-sort`, `--all` (removed and ended ones too), `--limit`. |
| `rule show ID` | The rule, the words it came from, every rule it replaced back to the first one, and the trace of its changes. |
| `rule attach ID` | Changes when it matters and what it concerns. Each axis given is replaced, the others stay; `--clear AXIS` empties one. |
| `rule confirm ID --approval …` | The owner agrees with a rule you inferred: it becomes one they stated, words and targets unchanged. |
| `rule remove ID` | Removes it. Nothing is deleted. |

- **Moments** (`--moment`, repeatable, at least one): `message_received`, `writing`, `owner_card`, `closing`, `meeting`, `resuming`, `delegating`, `owner_word`. `delegating` and `owner_word` are accepted but not read yet; [What to know](#what-to-know) says where the others show.
- **Targets** (all optional, repeatable): `--person`, `--group`, `--topic`, `--conversation`, `--conversation-type`, `--account`, `--space`. An unknown target is refused. A rule comes out when the situation holds one target of **each** axis it fills: two people means either of them; a person and a topic means both. No target: it is general.
- **End** (`--until`): a date counts through the end of that day; past it, the rule no longer comes out.
- **Order**: the most precise first (number of axes, then the most precise axis), then `--rank`, then the newest.
- **What adding returns**: `same_targets`, the rules with the same targets and a common moment (certain), and `similar`, the three closest by local search (marked `uncertain`; exact-word ranking when the model is not installed). Merge them with `--replaces`. A text over 25 words is kept as given, with an `advice`. Nothing here blocks.
- **Who may change what**: rewording (`--replaces`), ending or removing a rule **the owner stated** takes `--approval`. Where a rule belongs is the agent's choice, traced in full (`trace` in `rule show`); when in doubt, the agent asks the owner.
- **Coming from decisions and lessons** (migration 37): each became a rule, its text and its approval kept, removed ones included. The ones in force arrive **to sort** (`to_sort`) and keep coming out where they did (`preflight open`, `welcome`, `context`; ten former lessons at most in a pre-flight, with a warning when some are left out) until `rule attach ID --moment …` gives them a place. The former entries stay in the database, read-only, and `rule show` gives them as `origin`.

Pure core: `assistant/noyau/rule.py`; commands: `assistant/services_rule.py`; tables `rule` and `rule_target`.

## What to know

One block, `to_know`, says what to have in mind before acting. Read-only; a part that cannot be read is left out with a warning, and never stops the command.

| Part | What it holds |
| :--- | :--- |
| `people` | Function, organisation, trust, what the owner said (`instructions` word for word, `stated_facts`), `uncertain_facts`, the latest note. Five at most, the author first. |
| `rules` | Every rule attached to the situation, then seven general ones for each moment: their number and text (`rule show` for the rest). |
| `state` | `already_replied` (after this message, in the same conversation), `open_proposal` (`outdated_proposal` when the owner, or the agent for them, answered after it was written: a fact, with the command that puts it away; in a group it stays `open_proposal`, with `to_note`), `last_exchange`, `next_meeting` (within seven days). |
| `maybe_forgotten` | No topic (with the ones already seen with this person or conversation), unread files, no ticket noted although the topic has a tracker project. Topic and ticket: only for a message from someone else. |
| `to_verify` | One line of upkeep at most, about a rule just shown (see [Keeping the rules in order](#keeping-the-rules-in-order)). |
| `maybe_useful` | Three messages or meetings at most that look related, `uncertain`. |

An empty part is left out. `cut_parts` says what was cut, with the command that gives the rest. Nothing crosses spaces: the space comes from the message, the conversation or `--space`; when several exist and none is known, the last exchange, the meetings and the search are left out, and the block says so.

| Command | Moments of the rules | What it returns |
| :--- | :--- | :--- |
| `brief` | `writing`, or `--moment`; `writing` too for the rules of a known topic | `to_know`, in short (everything about the first person, only who the others are and the owner's `instructions` about them; nothing said twice), `recent_messages`, and `meeting_at_stake` when a rule of the moment `meeting` holds here |
| `wakeup show` | `message_received` | `to_know` per conversation, without `maybe_useful` |
| `propose` | `writing`, `owner_card` | `to_know`, and `card`: the message received word for word, then the proposed reply, ready to show the owner |
| `preflight open` | `writing`; `meeting` too for the calendar | `to_know`, with the rules still to sort |
| `message qualify --topic` | `message_received`, `writing` | `rules` of the topic, and `project_agent` |
| `message qualify --status closed\|ignored`, `wakeup close` | `closing` | `rules`; `what_is_left` when the topic has a tracker project and no ticket is noted (not for the owner's own messages, nor ignored ones) |
| `proposal decide`, corrected or refused | | `rules_shown` for this proposal, and the question to ask oneself |
| `welcome` | `resuming` | `rules`, and `rules_to_sort`, their number |

`context message` is for digging: the whole text, ten messages, the person's card, the last three replies and log entries (their first words; `log list` for the rest). It gives no rules, and points to `brief`.

The table `rule_shown` (migration 38) records each rule shown: the moment, the date, the proposal if there is one. Only commands that write anyway record it: never `brief`, nor a second `wakeup show`.

Pure core: `assistant/noyau/a_savoir.py`; reading: `assistant/services_brief.py`.

## Keeping the rules in order

The family `rule` of `learning signals` says which rules need care. A signal changes nothing: it gives the command. Everything is counted on dates, links and the trace `rule_shown`; only `duplicate` relies on the words, and says it is uncertain. Rules still to sort give one signal, their number.

| Signal (key) | When |
| :--- | :--- |
| `rule:misfollowed:ID` | An attached rule, shown for two proposals the owner corrected or refused in 30 days |
| `rule:correction:PROPOSAL` | The owner corrected or refused, and no rule, fact nor style was written within 24 hours (last 30 days) |
| `rule:ended:ID` | Its end date has passed |
| `rule:too_many:MOMENT` | More than seven general rules for a moment |
| `rule:pointless:ID` | All its people are archived, or all its topics silent for 60 days |
| `rule:unconfirmed:ID` | Inferred, not stated by the owner |
| `rule:duplicate:ID-ID` | Two rules of the same moment look alike (needs the search model) |
| `rule:unused:ID` | Never shown in 30 days, although its moment came up |
| `rule:to_sort:all` | Rules carried over, not attached yet |

- **Where**: `to_know.to_verify`, one line, not the same one twice in seven days; `learning` in the weekly review checkpoint, five signals of all families at most, with the total; `learning signals`, `welcome`. The best signal of each kind comes first.
- **Answers**: keep (`learning postpone KEY --days 90`), attach (`rule attach`), replace (`rule add --replaces`), confirm (`rule confirm ID --approval …`), remove (`rule remove`).

## Database & Storage

- **SQLite database**: `~/.local/state/assistant/assistant.db` (WAL mode, `0600`, versioned schema with FTS5 on messages, in `assistant/noyau/schema.py`).
- **Backups**: daily consistent SQLite backup (`visum backup`, keeps the last 5 copies plus the first one of each of the last 7 days in `~/.local/state/assistant/sauvegardes/`: manual or upgrade backups never evict the previous nights).
- **Config & secrets**: `~/.config/assistant/assistant.ini` (no secrets); connector tokens and settings (M365, Gmail, IMAP) in the `secret` table of the database, set by `connection` and `connection --settings`, never printed; backups carry them. Old `app.env` / `token.json` files are moved in at the first command and renamed `*.migre`.
- **Per-OS paths & installers**: see [`docs/PLATFORMS.md`](PLATFORMS.md).

## Connectors

The default connector is the provider of the first `[compte.*]`, else `[connecteur] module`, else Microsoft 365 (`m365`). Connectors are isolated behind `assistant/connecteurs/base.py` (contract), `assistant/connecteurs/registre.py` (known connectors) and `assistant/connecteurs/__init__.py` (spaces, accounts, the connector of an account):
- **Microsoft 365** (`m365`): Teams 1-on-1/group chats, notes chat, Outlook mail (read, reply, forward, create, drafts, attachments), Calendar (read, conflicts, respond, blocks, meetings).
- **Gmail** (`gmail`): Gmail mail and Google Calendar (the calendars chosen by `agendas`, `*` for every visible one; reads, and writes through the same pre-flight), draft-only by default (`envoi_mode = brouillon`). See [`docs/GMAIL_CONNECTOR.md`](GMAIL_CONNECTOR.md).
- **IMAP / SMTP** (`imap`): standard mailboxes, draft-only by default. **Not tested on a real mailbox yet.** See [`docs/IMAP_CONNECTOR.md`](IMAP_CONNECTOR.md).
- **Demo** (`demo`): the trial database of `visum demo` only; calls nothing, sends nothing.
- **Several accounts and connectors in one instance**: one database and one `assistant.ini`, with `[espace.<slug>]` (category, hours, pause with `actif = 0`) and `[compte.<slug>]` (`espace`, `provider`, `identifiant`, `envoi_mode`). Collection passes every active account with per-account error isolation; `--space`, `--category`, `--account`, `--tool` and `--connector` filter it. An operation on an existing object (reply, attachment, event) goes to the account that holds it. A single-connector configuration (`[connecteur] module = m365|gmail`) is still read.
- **The account a row comes from** (visum#135): every channel, event and send keeps its account, and the links of a message or a send carry the system of its channel. A calendar read outside a pass, a new meeting and `collection history` record the account too, and the hot-chat loop follows the checkpoint schedule of the account it reads. `collection backfill-accounts` corrects older rows from their channel (`corrected`; `--apply` writes, each change kept in `historique`): a recorded account is never replaced, and a row whose account is not certain stays empty (`without_account`).
- **Not done yet**: `ref_message` and `event_ref` are unique across the whole database, not per connector.

## Routing: who handles a topic?

`visum route` answers, for a topic, a person, a message or a free text, with the repositories that handle it: their
machines (order 1 = main, then fallbacks), paths and usual agent. It returns **data only**, never a launch command.
Routers are modular, like connectors (`assistant/routeurs/registre.py`), and chosen in `[routage]`:

```ini
[routage]
routeur = base          ; base (default) | commande | a module path | any other name: a `commande` router of that name
repli = base            ; fallback router when the active one fails (empty: none)
; `commande` router: an external project directory, called without a shell, JSON on stdout
commande =              ; "who handles" command; the query replaces a `{query}` argument, otherwise it is appended
commande_projets =      ; optional: project list (paths, machines, agents; read by `repo complete`)
delai_s = 15            ; timeout of each call, in seconds
; `repo complete`
dossiers =              ; glob patterns of git folders on this machine, comma-separated (empty: none)
poste_principal =       ; this machine's name, ranked first (default: host name)
```

- **`base`** (default, no external service): the database tables `sujet_depot` (topic ↔ repository, rank 1 = primary),
  `depot_poste` (machine, order, path), `depot_agent` (usual agent, thread), filled by `topic repo`, `repo qualify` and
  `repo complete`. Exact topic > topics of the person. The text itself is never matched; an external router receives it.
- **`commande`**: an external directory of projects. Expected JSON (synonyms accepted, see `assistant/routeurs/commande.py`):
  `{"results": [{"display_name", "repository_id", "title", "mission", "match_kind": "handles"|"referred"|"out_of_scope",
  "score", "machines": [{"machine", "online"}], "referred_by"}]}` and, for the project list,
  `{"items": [{"id", "display_name", "presences": [{"machine", "path", "machine_online"}], "active_agents": [{"handle"}]}]}`.
  `out_of_scope` results are listed apart; a repository also known in the database takes its usual agent from there.
  If the tool is missing, fails, times out or returns unreadable JSON, the fallback router answers with a warning.
- **Commands**: `route --person P|--topic S|--message ID|--text "…"`, `repo list|show`, `repo qualify REPO --machine M
  [--order N] [--path …] [--directory-name …] [--directory-listed 0|1] [--address A] [--role …] [--thread N]
  [--source …] [--approval …]`, `repo complete [--dry-run]`, `routing coverage` (active router, gaps), `topic repo TOPIC REPO
  [--rank N]`. Reads never write; `repo complete` never overwrites a row stated by the owner.

## Code Map

```text
visum/                         Public CLI entry point (`visum`, `python3 -m visum`)
assistant/noyau/               Pure functional core (no I/O):
                                 schema.py (migrations), depot.py (sole DB write layer),
                                 regles.py, preflight.py, mail.py, agenda.py, chat.py,
                                 reactions.py, triage.py, conversations.py, dossiers.py, echos.py, lecture.py, points.py, reglages.py, suivi.py, echanges.py, style.py, tone.py, contenu.py, recherche.py,
                                 apprentissage.py, fusion.py, inventaire.py, routage.py,
                                 emetteur.py, comptes.py, texte.py, temps.py, noms.py, versions.py, nouveautes.py
assistant/connecteurs/         __init__.py (spaces, accounts, connector of an account), base.py (contract),
                               registre.py (known connectors, default connector)
assistant/routeurs/            registre.py (active router, contract), base.py (database), commande.py (external)
assistant/connecteurs/m365/    auth, connexion, graph, analyse (pure), connecteur
assistant/connecteurs/gmail/   auth, connexion (OAuth PKCE), api, agenda, analyse (pure), connecteur
assistant/connecteurs/imap/    auth, analyse (pure), connecteur
assistant/connecteurs/demo/    trial-database connector (`visum demo`): calls nothing, sends nothing
assistant/                     cli.py, collecte.py, historique.py, pont.py, notification.py,
                               paroles.py, sauvegarde.py, plateforme.py, embeddings.py,
                               i18n.py, locales/{en,fr}.json, services_*.py (command handlers)
bin/                           visum, visum.cmd (CLI launchers)
systemd/                       Linux systemd user units + installer.sh
plateforme/macos/              macOS launchd agents + installer.sh
plateforme/windows/            Windows Task Scheduler + ACL installer.ps1
tests/                         Pure unit test suite (`python3 -m unittest discover -s tests`)
```

## Known Limitations

- **Pre-flight boundary**: Visum enforces pre-flight across all its own commands and connector methods, and `visum state` audits `ecritures.log` against DB `send` rows over 24 h. It cannot stop an external script that reads the token from the database directly and calls Graph bypassing Visum.
- **Teams team channel writes**: team channel messages and replies are collected read-only (14-day initial window, per-channel cursor); posting or reacting in a team channel is not supported yet.
- **Meeting transcripts**: disabled by most tenants; not collected.
- **Reactive mode**: accelerates Teams thread wakes only (emails remain on the 5-minute pass; inactive outside business hours).
- **Notes chat (`48:notes`)**: Graph `/members` returns 400 on self-chats; send verification uses the exact `N:notes` identifier, and sender attribution relies on the `🤖 Assistant` prefix plus `envoi.ref_message`.
