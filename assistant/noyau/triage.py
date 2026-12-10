"""Derived processing state of a message (visum#24): pure, writes nothing, adds no column.

`processing_state(message, conversation, context)` says why a message is open (or why it is not) and what it needs:
`{state, cause, covered_by}`. One shared list (`services_triage.liste`) applies it for `to-handle`, `welcome`, the
checkpoint and the wake-up planner, so they can no longer disagree.

Precedence, from strongest to weakest: a proposal, `to_confirm` (a reply of the owner may cover the message, see
`regles.couverture`; the agent decides, visum#132), an explicit status (set by someone other than `code`), a case, urgency (a stored urgency whose rule is still active, or an `urgent` follow-up rule), a follow-up rule (#26), then the code defaults:
`informational`, `to_read`, `to_handle`. A message nothing was expected from (`informational`) never turns to
`to_confirm`. A closure written by `code` reads as a coverage
(`handled_by_owner` / `handled_auto`).

Source classification (#27): `context["classe_source"]` is the stored `message.source_class`; `other` from an unknown
sender -> `informational` (cause `promotion`), never from a known one.
Follow-up rules (#26): `context["niveau"]` is the level of the rule that applies (`context["regle_suivi"]` names it),
None when no rule applies: `mute` -> `informational`, `watch` -> `to_read`, `checkpoint` and `follow` -> `to_handle`.
Every state from the urgency step on carries `level` and `rule` (None for a code default).
"""
import re

from . import dossiers
from . import emetteur as em
from . import regles
from . import suivi

A_TRAITER, A_VALIDER, A_CONFIRMER = "to_handle", "to_validate", "to_confirm"
A_LIRE, INFORMATIF = "to_read", "informational"
TRAITE_TITULAIRE, TRAITE_AUTO, CLOS = "handled_by_owner", "handled_auto", "closed"
ETATS = (A_TRAITER, A_VALIDER, A_CONFIRMER, A_LIRE, INFORMATIF, TRAITE_TITULAIRE, TRAITE_AUTO, CLOS)
VISIBLES = (A_TRAITER, A_VALIDER)               # the main to-handle list
SECTIONS = (A_CONFIRMER, A_LIRE)                # their own sections in to-handle
EN_ATTENTE = (A_TRAITER, A_CONFIRMER, A_LIRE)   # still waits for someone (wake-up planner)

STATUTS_OUVERTS = ("nouveau", "a_lire", "a_repondre", "propose")
STATUTS_TERMINAUX = ("envoye", "clos", "ignore")
ETATS_DOSSIER_ACTIFS = ("ouvert", "attente_titulaire", "attente_tiers")
CANAUX_GROUPE = ("chat_groupe", "canal_equipe")


def _etat(state, cause, covered_by=None, **extra):
    return dict({"state": state, "cause": cause, "covered_by": covered_by}, **extra)


def role_titulaire(destinataires, adresses_titulaire):
    """The owner's place among a mail's recipients (pur): `to`, `cc`, or None when the owner is not listed (or the
    recipients are unknown). `destinataires` : [{mail, role}]."""
    moi = {a.lower() for a in adresses_titulaire or ()}
    roles = {d.get("role") for d in destinataires or () if (d.get("mail") or "").lower() in moi}
    if "to" in roles:
        return "to"
    return "cc" if "cc" in roles else None


def _terminal(message, context):
    """State of a message whose stored status is `envoye`, `clos` or `ignore`."""
    raison, par, statut = message.get("statut_raison"), message.get("statut_par"), message.get("statut")
    couvrant = regles.couvrant_de_raison(raison)
    if couvrant is not None:
        return _etat(TRAITE_TITULAIRE, "covered_by_reply", couvrant)
    dossier = dossiers.dossier_de_raison(raison)
    if dossier is not None:                         # visum#28: closed with its case
        return _etat(CLOS, "case_closed", case=dossier)
    envoi = _envoi_de_raison(raison)
    modes = context.get("modes_envoi") or {}
    if envoi is not None:
        auto = modes.get(envoi) == "auto"
        return _etat(TRAITE_AUTO if auto else TRAITE_TITULAIRE, "burst_of_send", None, send=envoi)
    if statut == "envoye":
        auto = (context.get("modes_envoi_message") or {}).get(message.get("id")) == "auto"
        return _etat(TRAITE_AUTO if auto else TRAITE_TITULAIRE, "sent")
    if (raison or "").strip() == "seen_per_owner":      # visum#29: the owner's bulk "seen" at the weekly review
        return _etat(CLOS, "seen_per_owner")
    if par == "code" and context.get("reaction_titulaire"):
        return _etat(TRAITE_TITULAIRE, "owner_reaction")
    if par == "code":
        return _etat(CLOS, "closed_by_code")
    return _etat(CLOS, "explicit_status")


_RE_RAISON_ENVOI = re.compile(r"^%s\s+#(\d+)\b" % regles.RAISON_RAFALE_ENVOI)


def _envoi_de_raison(raison):
    """Send id of a `burst_of_send #N` reason, or None."""
    m = _RE_RAISON_ENVOI.match((raison or "").strip())
    return int(m.group(1)) if m else None


def urgence_active(message, niveau, regles_suivi):
    """The stored urgency of `message` if a rule still in force carries it, else `aucune` (pur, visum#127): an urgency
    written at collection does not outlive its rule. `niveau`: the level the active rules give the message now
    (`services_triage.niveau_regle`); `regles_suivi`: the active follow-up rules.

    It counts when the rules of now give that urgency, when the rule recorded on the message (`regle_urgence_id`, the
    urgency rules copied by migration 30) is still active, or, for a calendar change with no recorded rule (its kind is
    not known again at read time), when an active `event_change` rule gives it. A calendar change that recorded its
    follow-up rule (`regle_suivi_id`, visum#137) follows that rule, or the one that replaced it."""
    urgence = message.get("urgence")
    if urgence not in ("immediate", "point"):
        return urgence
    if niveau == "urgent" or (niveau == "checkpoint" and urgence == "point"):
        return urgence
    regle, trace = message.get("regle_suivi_id"), message.get("regle_urgence_id")
    if regle is not None and message.get("canal_type") == "agenda":
        en_vigueur = any(suivi.porte_urgence(r, regle, urgence) for r in regles_suivi or ())
    elif trace is not None:
        en_vigueur = any(r.get("regle_urgence_id") == trace for r in regles_suivi or ())
    else:
        en_vigueur = message.get("canal_type") == "agenda" and any(
            r.get("axe") == "event_change" and suivi.urgence_de({"niveau": r.get("niveau"), "regle": r}) == urgence
            for r in regles_suivi or ())
    return urgence if en_vigueur else "aucune"


def processing_state(message, conversation=(), context=None):
    """Derived processing state of `message` (pur) -> `{"state", "cause", "covered_by"}` (+ `case`, `send`).

    `message` : id, statut, statut_par / statut_raison / statut_le (its latest status row), recu_le, emetteur,
    de_titulaire, auteur_personne_id, auteur_nom, auteur_mail, auteur_nature, urgence, dossier_id, dossier_etat,
    role_titulaire (`to` | `cc` | None, mails). `conversation` : the messages of its conversation from the oldest open
    one on (id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id).
    `context` : canal_type, connus (ids of known people), titulaire_participe (the owner or the agent wrote in this
    group lately, `suivi.participe`), niveau (#26), classe_source (#27), modes_envoi ({send id: mode}),
    modes_envoi_message ({message id: mode}), reaction_titulaire (bool), echo_de (the collected chat message this
    notification mail repeats, visum#69)."""
    context = context or {}
    statut = message.get("statut")
    if context.get("canal_type") == "notes" and statut in STATUTS_OUVERTS and em.est_de_titulaire(message):
        return _etat(A_TRAITER, "owner_note")        # the owner talks to the agent in the notes chat
    if regles._est_reponse(message):
        return _etat(TRAITE_AUTO if message.get("emetteur") in em.DE_AGENT else TRAITE_TITULAIRE, "own_message")
    if statut in STATUTS_TERMINAUX:
        return _terminal(message, context)
    if statut == "propose":         # a proposal waits for the owner whoever wrote its status
        return _etat(A_VALIDER, "proposal")
    etat = _etat_attendu(message, context)
    c = None if etat["state"] == INFORMATIF else regles.couverture(message, conversation, context.get("canal_type"))
    if c is None:
        return etat
    # visum#132: the owner may have answered. Nothing is closed: the agent reads the reply and decides. A status set
    # after the reply is that decision; one set before it waits for it again.
    return _etat(A_CONFIRMER, c["cause"], c["couvrant"], **{k: etat[k] for k in ("case", "case_state") if k in etat})


def _etat_attendu(message, context):
    """State of an open message of others, replies of the owner left aside."""
    statut = message.get("statut")
    explicite = message.get("statut_par") not in (None, "code")
    # 1. explicit status
    if explicite and statut == "a_repondre":
        return _etat(A_TRAITER, "explicit_to_reply")
    if explicite and statut == "a_lire":
        return _etat(A_LIRE, "explicit_to_read")
    # 2. case
    if message.get("dossier_id") is not None and message.get("dossier_etat") in ETATS_DOSSIER_ACTIFS:
        return _etat(A_TRAITER, "case", case=message["dossier_id"], case_state=message["dossier_etat"])
    # 3. a notification mail repeating a collected chat message (visum#69): the original carries the state
    if context.get("echo_de"):
        return _etat(INFORMATIF, "notification_echo", echo_of=context["echo_de"])
    # a meeting answer without a comment (visum#88): informational even when an urgency rule matches its sender,
    # the only exception to "urgency always wins"
    if regles.reponse_reunion_nue(dict(message, canal_type=context.get("canal_type"))):
        return _etat(INFORMATIF, "meeting_response")
    niveau, regle = context.get("niveau"), context.get("regle_suivi")
    trace_suivi = {"level": niveau, "rule": regle} if niveau else {}
    # 4. urgency: a stored urgency, or an `urgent` follow-up rule (urgent always wins, on any axis)
    if message.get("urgence") in ("immediate", "point") or niveau == "urgent":
        if niveau != "urgent":          # the urgency stored at collection, whatever rule applies now
            trace_suivi = {"level": "urgent" if message.get("urgence") == "immediate" else "checkpoint",
                     "rule": context.get("regle_urgence")}      # the rule recorded then, if any (visum#137)
        return _etat(A_TRAITER, "urgent", **trace_suivi)
    # 5. a follow-up rule (visum#26): the most specific rule wins over the code defaults below
    if niveau in NIVEAU_ETAT:
        etat, cause = NIVEAU_ETAT[niveau]
        return _etat(etat, cause, **trace_suivi)
    # 6. the code defaults, from the most quiet: informational (mute), to_read (watch), to_handle (checkpoint, follow)
    connu = message.get("auteur_personne_id") is not None and message["auteur_personne_id"] in (context.get("connus") or ())
    groupe_muet = context.get("canal_type") in CANAUX_GROUPE and not context.get("titulaire_participe")
    copie = message.get("role_titulaire") == "cc"
    if context.get("canal_type") == "agenda" and statut == "nouveau":       # visum#167 : a meeting moved or cancelled
        return _defaut(A_TRAITER, "meeting_change")
    if message.get("auteur_nature") in ("machine", "liste") or regles.est_automate(message.get("auteur_nom"),
                                                                                   message.get("auteur_mail")):
        return _defaut(INFORMATIF, "automated_sender")
    if not connu and context.get("classe_source") == "other":
        return _defaut(INFORMATIF, "promotion")
    if not connu and copie:
        return _defaut(INFORMATIF, "copy_unknown_sender")
    if not connu and groupe_muet:
        return _defaut(INFORMATIF, "group_unknown_sender")
    if copie:
        return _defaut(A_LIRE, "copy")
    if groupe_muet:
        return _defaut(A_LIRE, "group_owner_silent")
    if statut == "a_lire":
        return _defaut(A_LIRE, "to_read")
    if connu:
        return _defaut(A_TRAITER, "known_sender")
    # the level of a first contact is the collection's (visum#165): one function decides both
    niveau = suivi.niveau_defaut({"connu": False, "canal_type": context.get("canal_type"),
                                  "titulaire_participe": context.get("titulaire_participe"),
                                  "reseau_social": context.get("reseau_social")})
    return _defaut(A_TRAITER, "first_contact", niveau)


# visum#26: the state a follow-up rule's level gives, and the level each code default stands for
NIVEAU_ETAT = {"mute": (INFORMATIF, "mute"), "watch": (A_LIRE, "watch"), "checkpoint": (A_TRAITER, "checkpoint"),
               "follow": (A_TRAITER, "follow")}
NIVEAU_DEFAUT = {A_TRAITER: "follow", A_LIRE: "watch", INFORMATIF: "mute"}


def _defaut(state, cause, niveau=None):
    niveau = niveau or ("checkpoint" if cause == "first_contact" else NIVEAU_DEFAUT[state])
    return _etat(state, cause, level=niveau, rule=None)


def compter(etats):
    """{state: count} over every state (zeros included), from an iterable of `processing_state` results (pur)."""
    sortie = {e: 0 for e in ETATS}
    for e in etats:
        sortie[e["state"]] += 1
    return sortie
