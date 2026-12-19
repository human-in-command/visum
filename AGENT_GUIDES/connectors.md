# Connectors: Architecture, Multi-Account Routing, and Adding a Provider

Visum isolates every external messaging, mail, and calendar provider behind a modular connector layer under `assistant/connecteurs/`. Core rules (`assistant/noyau/`) never name a provider directly.

## Layer Overview

| File | Role |
|---|---|
| `assistant/connecteurs/base.py` | Module contract (`FONCTIONS_CONTRAT`, `FONCTIONS_ECRITURE`), normalized neutral dicts (`Canal`, `Message`, `Evenement` — UTC ISO timestamps, plain text bodies), and error classes (`ErreurConnecteur`, `ErreurEnvoiIncertain`, `ErreurMembresEcart`, `ErreurAutorisation`, `ErreurBrouillon`) |
| `assistant/connecteurs/registre.py` | Built-in registry (`INTEGRES`), lazy import on demand, `enregistrer` / `charger` / `capacite`, and `verrouiller` (locks trial databases to `demo` so no real connector can load) |
| `assistant/connecteurs/__init__.py` | Multi-space (`[espace.<slug>]`) and multi-account (`[compte.<slug>]`) resolution; per-account error isolation during `visum collect`; automatic routing of existing objects (replies, attachments, events) to their owning account |
| `assistant/connecteurs/rest.py` | Shared stdlib REST client (`verifier_url`, `requete` with no redirects/proxy and strict `ErreurEnvoiIncertain` write classification, safe `ecrire_piece`) |

## Built-In Connectors

| Name | Package | Scope | Notes & docs |
|---|---|---|---|
| `m365` | `assistant/connecteurs/m365/` | Teams 1:1/group chats, notes chat (`48:notes`), read-only team channels, Outlook mail, Calendar | Default provider; device-code OAuth; see [docs/reference/GRAPH_GOTCHAS.md](../docs/reference/GRAPH_GOTCHAS.md) |
| `gmail` | `assistant/connecteurs/gmail/` | Gmail mail and Google Calendar (primary + shared) | OAuth PKCE; draft-first by default (`envoi_mode = brouillon`); see [docs/guides/GMAIL_CONNECTOR.md](../docs/guides/GMAIL_CONNECTOR.md) |
| `imap` | `assistant/connecteurs/imap/` | Any RFC-5322 mailbox via `imaplib` / `smtplib` | **Not tested on a real mailbox yet**; draft-first by default (`APPEND \Draft`); see [docs/guides/IMAP_CONNECTOR.md](../docs/guides/IMAP_CONNECTOR.md) |
| `sms_gateway` | `assistant/connecteurs/sms_gateway/` | Self-hosted SMS gateway | SMS/MMS chats (`CHATS`, `ENVOI_PAR_CANAL`, `TEXTE_BRUT`, `PREFIXE = "sms"`); see [docs/guides/SMS_CONNECTOR.md](../docs/guides/SMS_CONNECTOR.md) |
| `whatsapp` | `assistant/connecteurs/whatsapp/` | Self-hosted WhatsApp bridge (GOWA) | Chats and plain-text messages via the GOWA REST API (`CHATS`, `ENVOI_PAR_CANAL`, `TEXTE_BRUT`, `PREFIXE = "wa"`); direct sending only with `ENVOI=direct`; see [docs/guides/WHATSAPP_CONNECTOR.md](../docs/guides/WHATSAPP_CONNECTOR.md) |
| `gmessages` | `assistant/connecteurs/gmessages/` | Self-hosted Google Messages bridge | SMS/MMS/RCS chats, read/unread state, phone-sent messages, and bounded history backfill via the loopback REST bridge (`CHATS`, `ENVOI_PAR_CANAL`, `TEXTE_BRUT`, `PREFIXE = "gm"`); direct sending only with `ENVOI=direct`; see [docs/guides/GMESSAGES_CONNECTOR.md](../docs/guides/GMESSAGES_CONNECTOR.md) |
| `demo` | `assistant/connecteurs/demo/` | Trial database (`visum demo`) | Calls nothing, sends nothing, stores no secrets |

Multi-account instances share one SQLite database and one `assistant.ini`. Note a current boundary documented in [docs/reference/REFERENCE.md](../docs/reference/REFERENCE.md#connectors): `ref_message` and `event_ref` are unique across the whole database, not scoped per connector.

## Adding a New Connector

To add a channel (such as Slack, WhatsApp, Telegram, or Discord):

1. **Stay stdlib-only**: implement `assistant/connecteurs/<provider>/` using Python 3.12+ standard library only (`auth.py`, pure `analyse.py`, `connecteur.py`).
2. **Keep parsing pure**: put payload normalization (UTC timestamps, sender attribution, attachments, recipients) in `analyse.py` with zero network or DB calls, so it is fast and trivial to unit-test.
3. **Implement the contract**: satisfy `FONCTIONS_CONTRAT` in `assistant/connecteurs/base.py`, declare `NOM` and `LIBELLE`, and expose only the optional capabilities the provider actually supports (`registre.capacite` refuses unsupported actions cleanly).
4. **Store secrets only in SQLite**: accept settings and tokens through `visum connection --settings` / `visum connection` into the `secret` table. Never read/write unencrypted token files in the repo, and never leak tokens in logs or `ErreurConnecteur` messages.
5. **Enforce write safety**:
   - Every outbound write function must require a valid `autorisation` from pre-flight and raise `ErreurAutorisation` if missing.
   - Default mail or high-impact connectors to draft-only (`BROUILLONS = True`, `refus_envoi()`) unless the owner explicitly enables direct send.
   - Raise `ErreurEnvoiIncertain` on timeout or `5xx` after a write request has left the machine so Visum locks the send reservation instead of retrying; raise `ErreurBrouillon` (never `5xx`) when failure is certain before send.
   - Return partial read failures (for example a single 403 chat) in `collecter()["avertissements"]` instead of aborting the whole pass.
   - **Kind of channel**: the kind of each channel comes from the `type` you give it (`chat_1a1`, `chat_groupe`, `canal_equipe` are instant messaging, `conversation_mail` a mailbox, `agenda` a calendar). A connector for a social network sets the module attribute `SOCIAL_NETWORK = True`: a first contact there then waits for the checkpoint instead of waking the agent.
   - **Mention of the owner**: in a group or a channel, set `mentionne_titulaire` on each message: `True` when it names the owner personally, `False` when it does not (a mention of the whole channel is `False`), `None` (or leave it out) when the source does not tell. Never guess: only `True` wakes the agent where the level alone would not. A connector that fills it declares the module attribute `MENTIONS = True`. Where the mention is unknown, a wake-up pace holds nothing back (visum#174). A direct message is a conversation of type `chat_1a1`: it always wakes whatever the pace.
6. **Register and document**: add the provider to `INTEGRES` in `assistant/connecteurs/registre.py`, and add an English activation guide under `docs/` (plus optional French translation under `docs/fr/`).
7. **Test offline with doubles**: add pure unit tests under `tests/` using synthetic fixtures and fake HTTP/API clients — including negative tests proving unauthorized or unconfirmed writes fail with exit code `3`. Never run tests against live user accounts.
