"""Erreurs métier de l'application et catalogue public de leurs codes.

Chaque échec d'une commande porte un code (`error.code` de l'enveloppe `--json`). Le catalogue `CATALOGUE` est l'unique
source de ces codes : famille, code de sortie, message générique et remède (`fix`, la commande à lancer quand il y en a
une). La référence publique `docs/ERRORS.md` en est générée (`python3 -m assistant.erreurs > docs/ERRORS.md`) ; le test
`tests/test_codes_erreur.py` parcourt le code source : aucun code émis hors du catalogue, aucun code du catalogue
jamais émis.

Le code interne reste en français (comme le reste du code) ; le code public est son nom anglais, le même que celui que
donne la table `values` de `locales/names.json`. Un code public ne se renomme jamais : un script appelant s'y fie.

Codes de sortie : 0 succès, 2 usage ou configuration, 3 refus d'un garde-fou, 4 système externe, 5 introuvable,
6 conflit ou état périmé, 7 authentification, 8 limite de débit. Un code Python non intercepté sort en 1 (défaut, sans
enveloppe).
"""
from typing import NamedTuple

CODE_SUCCES = 0
CODE_USAGE = 2
CODE_REFUS = 3
CODE_EXTERNE = 4
CODE_INTROUVABLE = 5
CODE_CONFLIT = 6
CODE_AUTH = 7
CODE_LIMITE = 8


class Famille(NamedTuple):
    public: str
    sortie: int
    sens: str


# famille interne -> (nom public, code de sortie, sens)
FAMILLES = {
    "usage": Famille("usage", CODE_USAGE, "Invalid call or configuration: fix the arguments or the setting, then retry."),
    "refus": Famille("guardrail", CODE_REFUS,
                     "A guardrail refused the action; nothing was sent. Do not work around it: read the reason, "
                     "and ask the owner when it needs their decision."),
    "externe": Famille("external", CODE_EXTERNE,
                       "An external system (connector, bridge, router) failed. After a write, `write_uncertain` means "
                       "it may have left: never replay it without checking."),
    "introuvable": Famille("not_found", CODE_INTROUVABLE,
                           "The referenced object does not exist (or no longer does): check the reference."),
    "conflit": Famille("conflict", CODE_CONFLIT,
                       "The state changed or the object is not in the state the action needs: re-read, then redo "
                       "the step."),
    "auth": Famille("auth", CODE_AUTH, "The connector is not connected, or its token expired and cannot be renewed."),
    "limite": Famille("rate_limit", CODE_LIMITE,
                      "The external system is rate limiting: wait `retry_after` seconds when given, then retry."),
}


class Code(NamedTuple):
    interne: str        # code émis dans le code (français)
    public: str         # `error.code` (anglais, stable)
    famille: str        # clé de FAMILLES
    message: str        # message générique (anglais) ; le détail de l'appel est dans `reason`
    fix: str = ""       # remède ; une commande entre accents graves quand il y en a une


_PF = "open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N`"
_PAROLE = "ask the owner for an approval, then pass `--approval \"notes <id>\"`"
_PAROLE_DECLAREE = ("ask the owner, then pass `--approval \"<where and when they agreed>\"`; with `[approval] verify`, "
                    "a reference Visum can verify (`notes <id>`)")
_INCERTAIN = "check at the source, then settle it: `visum delivery uncertain`, `visum delivery resolve`"

CATALOGUE = (
    # ------------------------------------------------------------------ usage (2)
    Code("usage", "usage", "usage", "Invalid arguments or command.", "`visum --help`, `visum <object> <verb> --help`"),
    Code("config_invalide", "config_invalid", "usage",
         "A setting of the configuration file is missing or invalid.",
         "fix the setting named in `reason` in `assistant.ini` (or the file `ASSISTANT_CONF` names), then retry"),
    Code("reference_ambigue", "ambiguous_reference", "usage",
         "The reference matches several objects.", "pass the numeric id listed in `reason`"),
    # ------------------------------------------------------------------ not found (5)
    Code("introuvable", "not_found", "introuvable", "The referenced object does not exist.",
         "check the id; the `list` verb of the object shows the existing ones"),
    Code("message_introuvable", "message_not_found", "introuvable", "No such message.",
         "`visum message search`, or `visum collect` if it is recent"),
    Code("personne_introuvable", "person_not_found", "introuvable", "No such person.", "`visum person search`"),
    Code("preflight_introuvable", "preflight_not_found", "introuvable", "No such pre-flight.", "`visum preflight list`"),
    Code("proposition_introuvable", "proposal_not_found", "introuvable", "No such proposal.", "`visum proposal list`"),
    Code("evenement_introuvable", "event_not_found", "introuvable", "No such calendar event.", "`visum agenda list`"),
    Code("canal_introuvable", "channel_not_found", "introuvable", "No such channel (chat, mail thread).",
         "`visum channel list`"),
    Code("compte_inconnu", "account_unknown", "introuvable",
         "The account this item belongs to is not known: nothing was read.",
         "check the `[compte.*]` sections of `assistant.ini`, then `visum collection backfill-accounts`"),
    Code("mandat_introuvable", "mandate_not_found", "introuvable", "No such mandate.", "`visum mandate list`"),
    Code("sujet_introuvable", "topic_not_found", "introuvable", "No such topic.", "`visum topic list`"),
    # ------------------------------------------------------------------ conflict or stale state (6)
    Code("etat_conflit", "state_conflict", "conflit",
         "The object is not in the state this action needs (already closed, decided, removed…).",
         "re-read the object (`show` verb), then choose the action its state allows"),
    Code("deja_existant", "already_exists", "conflit", "An object with this name already exists.",
         "reuse it, or pick another name"),
    Code("discussion_a_bouge", "discussion_a_bouge", "conflit",
         "The conversation moved since the pre-flight: new messages from others arrived.",
         "read the new messages in `reason`, adapt the text, then `visum preflight confirm PF-N` again"),
    Code("titulaire_a_ecrit", "owner_wrote", "conflit",
         "The owner wrote in the conversation since the pre-flight was opened, or, for an automatic send, after the "
         "message being answered.",
         "read the messages in `reason`: the owner may have answered already; if a message is still needed, "
         "propose it (`visum propose`) when sending would be automatic, otherwise " + _PF),
    Code("discussion_non_relue", "conversation_not_reread", "conflit",
         "An automatic send was refused: the conversation could not be read again at its source first.",
         "retry later, or propose the message to the owner (`visum propose`)"),
    Code("preflight_expire", "preflight_expired", "conflit", "The pre-flight expired (20 minutes).", _PF),
    # ------------------------------------------------------------------ authentication (7)
    Code("auth_requise", "auth_required", "auth",
         "The connector has no valid token (absent, expired and not renewable) or no app settings.",
         "the owner signs in again: `visum connection`; `visum connection --state` shows the token"),
    # ------------------------------------------------------------------ rate limit (8)
    Code("limite_debit", "rate_limited", "limite", "The external system is rate limiting (HTTP 429).",
         "wait `retry_after` seconds (when given), then retry once"),
    # ------------------------------------------------------------------ external (4)
    Code("externe", "external", "externe", "An external system failed.", "read `reason`; retry later if transient"),
    Code("ecriture_incertaine", "write_uncertain", "externe",
         "A write may have reached the external system without proof (timeout, 5xx): its state is UNCERTAIN.",
         "never replay it blindly: " + _INCERTAIN),
    Code("pont_echec", "bridge_failed", "externe", "The control bridge command failed or is not configured.",
         "check `[bridge] cmd` in `assistant.ini`, then retry"),
    # ------------------------------------------------------------------ guardrail refusals (3)
    # pre-flight
    Code("preflight_absent", "preflight_missing", "refus", "No pre-flight was given: every write needs one.", _PF),
    Code("preflight_non_confirme", "preflight_not_confirmed", "refus", "The pre-flight is not confirmed.",
         "`visum preflight confirm PF-N` with the final text"),
    Code("preflight_deja_utilise", "preflight_already_used", "refus",
         "The pre-flight was already consumed: each one authorizes a single write.",
         "check the first write happened (`visum preflight show PF-N`); a new write needs a new pre-flight"),
    Code("preflight_alerte_bloquante", "preflight_blocking_alert", "refus",
         "A blocking alert of the pre-flight forbids confirming it. `subcode` is the alert "
         "(`mode_jamais`, `sujet_ne_pas_traiter`, `sujet_titulaire_seul`, `mail_hors_titulaire`, "
         "`destinataires_incoherents`).",
         "escalate to the owner with a draft: `visum propose`"),
    Code("preflight_action_differente", "preflight_action_different", "refus",
         "The write is not the action declared at pre-flight.", _PF),
    Code("preflight_canal_different", "preflight_channel_different", "refus",
         "The write targets another channel than the pre-flight.", _PF),
    Code("preflight_espace_different", "preflight_space_different", "refus",
         "The write targets another space than the pre-flight.", _PF),
    Code("preflight_compte_different", "preflight_account_different", "refus",
         "The write uses another account than the pre-flight.", _PF),
    Code("preflight_evenement_different", "preflight_event_different", "refus",
         "The write targets another calendar event than the pre-flight.", _PF),
    Code("preflight_message_different", "preflight_message_different", "refus",
         "The write targets another message than the pre-flight.", _PF),
    Code("preflight_destinataires_differents", "preflight_recipients_different", "refus",
         "The recipients differ from those declared at pre-flight.", _PF),
    Code("preflight_texte_different", "preflight_text_different", "refus",
         "The text does not match the confirmed SHA-256 hash.", "`visum preflight confirm PF-N` with the final text"),
    Code("preflight_membres_differents", "preflight_members_different", "refus",
         "The conversation membership changed since confirmation.", _PF),
    Code("preflight_pas_mail", "preflight_not_mail", "refus", "The pre-flight was not opened for a mail.",
         "`visum preflight open --action mail`"),
    Code("preflight_objet_different", "preflight_subject_different", "refus",
         "The mail subject differs from the pre-flight.", _PF),
    Code("preflight_pieces_differentes", "preflight_attachments_different", "refus",
         "The attachments differ from the pre-flight.", _PF),
    Code("preflight_mail_different", "preflight_mail_different", "refus",
         "The mail operation or source mail differs from the pre-flight.", _PF),
    Code("qualification_requise", "qualification_required", "refus",
         "A recipient or the topic must be qualified first (trust, role, framing).",
         "answer the questions in `reason` with the owner, record them, then reopen the pre-flight"),
    Code("engagement_sans_mandat", "commitment_without_mandate", "refus",
         "The text commits the owner, and neither their agreement on this exact send nor an active mandate allows it.",
         "show it to the owner (`visum propose`), record their answer (`visum proposal decide`), then `visum send --proposal`. For an email: "
         "`visum mail reply --proposal ID`, plus `--approval \"…\"` when it goes to anyone but the sender, or with "
         "another subject or files; a new email or a forward: `visum mail create` or `visum mail forward` with "
         "`--approval \"…\" --preflight PF-N`"),
    Code("engagement_sous_declare", "undeclared_commitment", "refus",
         "The text commits the owner but the pre-flight declared `--commitment no`.",
         "reopen the pre-flight with `--commitment yes`"),
    # owner approval
    Code("parole_absente", "approval_missing", "refus", "This action needs the owner's approval.", _PAROLE_DECLAREE),
    Code("parole_non_verifiee", "approval_unverified", "refus", "The owner's approval could not be verified.",
         "`visum approval verify`; cite a message the owner wrote"),
    Code("parole_non_verifiable", "approval_unverifiable", "refus",
         "The control bridge refused to read the cited approval.",
         "run from the session that takes part in the owner's thread"),
    Code("parole_hors_mode", "approval_outside_mode", "refus",
         "Only an approval from the notes chat is valid here (no control bridge, or `[approval] verify = notes`).",
         "cite `--approval \"notes <id>\"`"),
    Code("parole_hors_fil", "approval_outside_thread", "refus", "The approval is not in the owner's thread.", _PAROLE),
    Code("parole_anterieure", "approval_predates", "refus",
         "The approval is older than the question: it does not answer it.", _PAROLE),
    Code("parole_deja_utilisee", "approval_already_used", "refus",
         "This approval was already used for another decision.", _PAROLE),
    Code("auteur_faux", "wrong_author", "refus", "The cited message is not from the owner.", _PAROLE),
    # proposals, modes, mandates
    Code("proposition_absente", "proposal_missing", "refus", "Proposal mode needs an approved proposal.",
         "`visum propose`, then the owner decides: `visum proposal decide`"),
    Code("proposition_non_validee", "proposal_not_validated", "refus",
         "The proposal is not approved by the owner (open, refused or already sent).", "`visum proposal show ID`"),
    Code("proposition_autre_message", "proposal_for_other_message", "refus",
         "The proposal answers another message.", "`visum proposal list`"),
    Code("proposition_pas_mail", "proposal_not_an_email", "refus",
         "The proposal is not a reply to an email.", "`visum proposal show ID`"),
    Code("proposition_mail_different", "proposal_email_different", "refus",
         "The email is not exactly the approved proposal (text, recipients, subject, attachments).",
         "for a reply with the approved text, keep the proposal and add the owner's approval for the rest: "
         "`visum mail reply --message N --proposal ID --approval \"…\" --preflight PF-N`"),
    Code("proposition_avec_message", "proposal_with_message", "refus",
         "The proposal answers a message: it is sent as a reply, not as a new chat.", ""),
    Code("mode_jamais", "mode_never", "refus", "The action matrix forbids any reply in this context.",
         "escalate to the owner with a draft"),
    Code("mode_inconnu", "unknown_mode", "refus", "The send mode resolved by the matrix is unknown.",
         "`visum mode show`"),
    Code("mandat_inactif", "inactive_mandate", "refus", "Automatic sending needs an active mandate.",
         "`visum mandate list`; only the owner grants a mandate"),
    Code("mandat_sans_parole", "mandate_without_approval", "refus", "The mandate has no owner approval.",
         "`visum mandate list`"),
    Code("mandat_parole_non_verifiee", "mandate_approval_unverified", "refus",
         "The owner approval backing the mandate is not verified.", "`visum approval verify`"),
    Code("auto_suspendu", "auto_suspended", "refus", "The automatic-sending kill switch is on.",
         "`visum auto state`; only the owner resumes: `visum auto resume`"),
    Code("decision_dite_par_titulaire", "decision_stated_by_owner", "refus",
         "The owner stated this meeting decision: only the owner changes it.", "ask the owner"),
    # channel, members, text
    Code("canal_non_gere", "unsupported_channel", "refus", "The connector or channel type does not support this action.",
         ""),
    Code("canal_mail_absent", "mail_channel_missing", "refus", "No mail channel is known for this account.",
         "`visum collect`"),
    Code("canal_agenda_absent", "calendar_channel_missing", "refus", "No calendar channel is known for this account.",
         "`visum collect`"),
    Code("nouveau_chat_impossible", "cannot_create_chat", "refus", "A new chat cannot be created for these recipients.",
         ""),
    Code("membre_inattendu", "unexpected_member", "refus",
         "The chat members are not exactly the expected ones (or could not be re-read).",
         "read the members, then reopen the pre-flight"),
    Code("membres_non_confirmes", "unconfirmed_members", "refus",
         "The members of an unguarded group chat were not confirmed at pre-flight.", _PF),
    Code("terme_interdit", "forbidden_term", "refus", "The text contains a term forbidden in this conversation.",
         "rewrite the text"),
    Code("contenu_bloque", "content_blocked", "refus",
         "The draft has a blocking content defect (literal escape or unfilled placeholder). `subcode` is the finding code.",
         "fix the text, or pass `--despite-content CODE` to `visum preflight confirm PF-N` if intentional"),
    Code("message_trop_long", "message_too_long", "refus", "The message exceeds the chat size limit.",
         "shorten the text"),
    Code("message_sans_id_graph", "message_sans_id_graph", "refus",
         "The message has no remote id: it cannot be reacted to.", ""),
    Code("reaction_du_titulaire", "owner_reaction", "refus",
         "The owner already reacted to this message: no proposal is made.", ""),
    Code("pieces_non_lues", "attachments_unread", "refus", "Attachments were not read before replying.",
         "`visum attachment read ID` (no id yet: `visum attachment list MESSAGE`)"),
    # signature mark
    Code("marque_manuelle", "manual_mark", "refus", "The signature mark must never be written by hand.",
         "remove it: Visum adds it"),
    Code("marque_imposee", "forced_mark", "refus", "The signature mark is imposed in this conversation.",
         "drop `--mark`"),
    Code("marque_mail", "mail_mark", "refus", "A signature mark does not apply to mail.", "drop `--mark`"),
    # mail
    Code("mail_hors_titulaire", "mail_without_owner", "refus", "`send` only writes mail to the owner.",
         "use `visum mail forward`, `visum mail reply` or `visum mail create`"),
    Code("mail_auto_interdit", "auto_mail_forbidden", "refus", "Mail is never sent automatically.",
         "`visum propose`, or an owner approval"),
    Code("destinataire_absent", "recipient_missing", "refus", "The mail has no primary recipient.", "add `--to`"),
    Code("destinataire_interdit", "recipient_forbidden", "refus", "A recipient is on the blacklist.",
         "remove the recipient"),
    Code("destinataires_invalides", "invalid_recipients", "refus", "Recipients are missing or unreadable.",
         "give explicit addresses"),
    Code("copie_cachee", "blind_copy", "refus", "Blind copy (bcc) is not allowed.", "drop the blind-copy recipients"),
    Code("piece_interdite", "attachment_forbidden", "refus",
         "An attachment is refused (missing, link, secret-like, forbidden folder or extension, size).",
         "pick another file"),
    Code("image_refusee", "inline_image_refused", "refus",
         "An image in the body is refused (placeholder without --inline or the reverse, not PNG/JPEG/GIF, too big, "
         "or a connector without images in the body).",
         "match each [image: NAME] with --inline NAME=PATH, use a PNG, JPEG or GIF under 3 MB"),
    Code("pieces_origine_illisibles", "unreadable_source_attachments", "refus",
         "The attachments of the source mail cannot be read.", ""),
    Code("mode_brouillon", "draft_mode", "refus", "This connector does not send mail from drafts.", ""),
    Code("destinataires_ecart", "recipients_mismatch", "refus",
         "The draft re-read before sending does not have the declared recipients: nothing was sent.", _PF),
    Code("pieces_ecart", "attachments_mismatch", "refus",
         "The draft re-read before sending does not have the declared attachments: nothing was sent.", _PF),
    # single send
    Code("message_deja_envoye", "message_already_sent", "refus", "This message was already answered by Visum.", ""),
    Code("envoi_deja_reserve", "send_already_reserved", "refus", "A send is already reserved for this proposal.",
         _INCERTAIN),
    Code("envoi_incertain", "send_uncertain", "refus", "A previous send is uncertain: it may have left.", _INCERTAIN),
    Code("mail_incertain", "mail_uncertain", "refus", "A previous mail is uncertain: it may have left.", _INCERTAIN),
    Code("reaction_incertaine", "reaction_incertaine", "refus", "A previous reaction is uncertain.", _INCERTAIN),
    Code("agenda_incertain", "agenda_uncertain", "refus", "A previous calendar write is uncertain.", _INCERTAIN),
    # calendar blocking alerts
    Code("agenda_evenement_annule", "agenda_evenement_annule", "refus", "The event is cancelled.", ""),
    Code("agenda_titulaire_organisateur", "agenda_titulaire_organisateur", "refus",
         "The owner organizes this event: answering it makes no sense.", ""),
    Code("agenda_evenement_bloc", "agenda_evenement_bloc", "refus", "The event is a focus block, not an invitation.",
         ""),
    Code("agenda_pas_un_bloc", "agenda_pas_un_bloc", "refus",
         "The event is neither organized by the owner nor a focus block.", ""),
    Code("agenda_decision_contraire", "agenda_decision_contraire", "refus",
         "The answer contradicts a recorded meeting decision.", "`visum agenda decisions`"),
    # people merge
    Code("meme_personne", "same_person", "refus", "A person cannot be merged into itself.", ""),
    Code("titulaire", "owner", "refus", "The owner cannot be merged.", ""),
    Code("deja_fusionnee", "already_merged", "refus", "The person was already merged.", ""),
    Code("garde_archivee", "keep_archived", "refus", "The person kept by the merge is archived.", ""),
    Code("nature_differente", "nature_differente", "refus", "The two records are not of the same nature.", ""),
    Code("schema_non_couvert", "schema_not_covered", "refus",
         "The merge does not cover every column referring to a person (Visum update needed).", ""),
    # bridge
    Code("sans_pont", "sans_pont", "refus", "This feature needs a control bridge (`[notification] mode = bridge`).",
         ""),
)

PAR_INTERNE = {c.interne: c for c in CATALOGUE}
PAR_PUBLIC = {c.public: c for c in CATALOGUE}
SEPARATEUR_SOUS_CODE = ":"       # « preflight_alerte_bloquante:mode_jamais » : le code, puis le sous-code


def scinder(code):
    """« code:sous_code » -> (code, sous_code) ; (code, None) sans sous-code (pur)."""
    code = code or "usage"
    base, sep, sous = code.partition(SEPARATEUR_SOUS_CODE)
    return base, (sous if sep else None)


def entree(code):
    """L'entrée du catalogue d'un code interne (sous-code compris) ; un code inconnu (défaut) vaut `usage`."""
    return PAR_INTERNE.get(scinder(code)[0]) or PAR_INTERNE["usage"]


def sortie(code):
    """Code de sortie de la CLI pour un code interne (pur)."""
    return FAMILLES[entree(code).famille].sortie


def bloc_erreur(code, raison, retry_after=None, fix=None):
    """`error` de l'enveloppe (clés et code publics, anglais) : code, exit, message, fix, reason, family ; subcode et
    retry_after quand ils sont connus (pur)."""
    base, sous = scinder(code)
    e = PAR_INTERNE.get(base)
    if e is None:                  # défaut : un code hors catalogue (le test l'interdit) garde son nom
        e = Code(base, base, PAR_INTERNE["usage"].famille, PAR_INTERNE["usage"].message, PAR_INTERNE["usage"].fix)
    bloc = {"code": e.public, "exit": FAMILLES[e.famille].sortie, "family": FAMILLES[e.famille].public,
            "message": e.message, "reason": raison, "fix": (fix if fix is not None else e.fix) or None}
    if sous:
        bloc["subcode"] = sous
    if retry_after is not None:
        bloc["retry_after"] = retry_after
    return bloc


class ErreurUsage(Exception):
    """Mauvais appel -> code `usage` (sortie 2) par défaut ; `code` : un code plus précis du catalogue (introuvable 5,
    conflit 6, configuration 2…)."""
    code_defaut = "usage"

    def __init__(self, *args, code=None):
        super().__init__(*args)
        self.code_erreur = code or type(self).code_defaut


class Refus(Exception):
    """Un garde-fou refuse -> code 3 (ou 6 pour un état périmé, selon le catalogue). `refus` peut porter plusieurs
    refus simultanés ; le premier fait le code de sortie."""

    def __init__(self, code, raison, regle=None, refus=None):
        super().__init__(raison)
        self.code, self.raison, self.regle = code, raison, regle
        self.refus = refus or [{"code": code, "raison": raison, "regle": regle}]


class ErreurExterne(Exception):
    """Un système externe (connecteur, pont de contrôle) a échoué -> code `externe` (sortie 4) par défaut. Un statut
    HTTP 401 donne `auth_requise` (7), 429 `limite_debit` (8, avec `retry_after` s'il est connu) ; `code` force un code
    du catalogue."""
    code_defaut = "externe"

    def __init__(self, *args, code=None, retry_after=None):
        super().__init__(*args)
        self._code_erreur, self.retry_after = code, retry_after

    @property
    def code_erreur(self):
        if self._code_erreur:
            return self._code_erreur
        statut = getattr(self, "statut", None)
        if statut == 401:
            return "auth_requise"
        if statut == 429:
            return "limite_debit"
        return type(self).code_defaut


def code_de(exc):
    """Code interne d'une erreur de l'application (Refus : le premier refus)."""
    if isinstance(exc, Refus):
        return exc.refus[0]["code"] if exc.refus else exc.code
    return getattr(exc, "code_erreur", None) or "usage"


# ====================================================================== référence publique (docs/ERRORS.md)

def reference_markdown():
    """La référence publique des codes, en Markdown (pur) : `python3 -m assistant.erreurs > docs/ERRORS.md`."""
    l = ["# Error codes", "",
         "<!-- Generated from `assistant/erreurs.py` (`python3 -m assistant.erreurs > docs/ERRORS.md`): do not edit. -->",
         "",
         "Every failed command carries an error code. With `--json`, the envelope is:", "",
         "```json",
         '{"ok": false, "command": "send", "error": {"code": "preflight_expired", "exit": 6, "family": "conflict",',
         ' "message": "The pre-flight expired (20 minutes).", "reason": "pre-flight expired (…): open a new one",',
         ' "fix": "open a new pre-flight: …"}, "refusal": {…}, "refusals": […]}',
         "```", "",
         "- `code`: stable; a published code is never renamed. Some older codes keep their original internal name "
         "(`discussion_a_bouge`).",
         "- `exit`: the process exit code (table below).",
         "- `message`: what the code means (English, stable); `reason`: what happened in this call (in the "
         "configured language).",
         "- `fix`: what to do next, with the command to run when there is one (`null` when there is nothing to "
         "do but read `reason`).",
         "- `subcode`: the precise cause when a code has several (the blocking alert of "
         "`preflight_blocking_alert`).",
         "- `retry_after`: seconds to wait, for `rate_limited`, when the external system said so.",
         "- Owner approval: by default (`[approval] verify = none`) the approval is declared, recorded as given and not "
         "verified. The codes that check where it comes from (`approval_unverified`, `approval_unverifiable`, "
         "`approval_outside_mode`, `approval_outside_thread`, `approval_predates`, `wrong_author`, "
         "`mandate_approval_unverified`) belong to `verify = notes` or `bridge`.",
         "- Refusals also keep `refusal` (the first one) and `refusals` (all of them, each with `code`, `reason`, "
         "`rule`); the first refusal gives `error` and the exit code.",
         "", "## Exit codes", "", "| Exit | Family | Meaning |", "|---|---|---|",
         "| `0` | — | Success. |",
         "| `1` | — | Unexpected crash (a bug): no envelope, a Python traceback on stderr. Please report it. |"]
    for f in sorted(FAMILLES.values(), key=lambda f: f.sortie):
        l.append("| `%d` | `%s` | %s |" % (f.sortie, f.public, f.sens))
    l += ["", "## Codes", ""]
    for cle, f in sorted(FAMILLES.items(), key=lambda kv: kv[1].sortie):
        codes = sorted((c for c in CATALOGUE if c.famille == cle), key=lambda c: c.public)
        l += ["### `%s` — exit %d" % (f.public, f.sortie), "", "| Code | Meaning | Fix |", "|---|---|---|"]
        for c in codes:
            l.append("| `%s` | %s | %s |" % (c.public, c.message.replace("|", "\\|"),
                                           (c.fix or "—").replace("|", "\\|")))
        l.append("")
    return "\n".join(l)


if __name__ == "__main__":
    print(reference_markdown(), end="")
