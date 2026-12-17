"""Follow-up rules (visum#26), pure: one model, five levels, for what the owner wants to see.

A rule (`follow_rule`) targets one **axis** and sets a **level**:

- axes, from the most specific: `sender` (person), `event_change` (a calendar change: `cancelled`,
  `modified` or `any`), `conversation` (channel), `domain` (of the sender's address), `team` (derived from the channel
  reference, no column), `topic`, `account`, `source_type` (channel type, or the source classification of #27:
  `other` / `primary`);
- levels, from the most attentive: `urgent` (immediate wake-up, at the top), `follow` (the existing wake-ups,
  `to_handle`), `checkpoint` (no wake-up, `to_handle`, shown at the next checkpoint), `watch` (no wake-up, `to_read`),
  `mute` (no wake-up, counted only). Collection keeps everything at every level.

Resolution (`resoudre`): `urgent` always wins, on any axis; otherwise the most specific rule wins; at equal specificity
the most attentive level wins. No rule: the code default (`niveau_defaut`). The topic perimeter `ne_pas_traiter` reads as
an implicit `mute` rule on that topic.

The urgency rules of before (`regle_urgence`) were copied by migration 30 (`depuis_urgence`); that table is kept
read-only for history.

No rule reads the text of a message (visum#119): the `keyword` axis of before is kept in the closed rules, never evaluated.
"""
from datetime import timedelta

from . import regles, temps

NIVEAUX = ("urgent", "follow", "checkpoint", "watch", "mute")            # most attentive first
AXES = ("sender", "event_change", "conversation", "domain", "team", "topic", "account", "source_type")
CHANGEMENTS = {"cancelled": ("agenda_annule",), "modified": ("agenda_modifie",),
               "any": ("agenda_annule", "agenda_modifie")}
GENRES = ("instant_messaging", "mailbox", "social_network", "calendar")      # the kind of a channel (visum#165)
TYPES_SOURCE = ("conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "agenda", "other", "primary") + GENRES
REVEILLENT = ("urgent", "follow")              # the levels that keep the agent's wake-ups
CANAUX_GROUPE = ("chat_groupe", "canal_equipe")

# urgency rules of before -> follow rules (migration 30 only). `mot` ->
# `keyword` is for migration 30 only: migration 32 ends those rules (visum#119).
AXE_DEPUIS_TYPE_URGENCE = {"personne": "sender", "mot": "keyword", "changement": "event_change"}
NIVEAU_DEPUIS_EFFET = {"reveil_immediat": "urgent", "point_suivant": "checkpoint", "ignorer": "mute"}


def changement_depuis_motif(motif):
    """`cancelled` | `modified` | `any` from the pattern of an old `changement` urgency rule (pure): "agenda annulé"
    targets cancellations only, "modifié" modifications only, anything else both."""
    m = regles.normaliser(motif or "*").strip()
    if m in ("annulation", "annule", "agenda_annule") or ("annul" in m and "modif" not in m):
        return "cancelled"
    if m in ("modification", "modifie", "agenda_modifie") or ("modif" in m and "annul" not in m):
        return "modified"
    return "any"


def depuis_urgence(r):
    """The follow rule a row of `regle_urgence` becomes (pure): axis, target and level, same approval and validity."""
    axe = AXE_DEPUIS_TYPE_URGENCE[r["type"]]
    cible = None
    if axe == "keyword":
        cible = r.get("motif")
    elif axe == "event_change":
        cible = changement_depuis_motif(r.get("motif"))
    return {"axe": axe, "cible": cible, "personne_id": r.get("personne_id") if axe == "sender" else None,
            "niveau": NIVEAU_DEPUIS_EFFET.get(r.get("effet") or "reveil_immediat", "urgent"),
            "parole_id": r.get("parole_id"), "valide_du": r.get("valide_du") or r.get("cree_le"),
            "valide_au": r.get("valide_au"), "regle_urgence_id": r["id"]}


def genre(canal_type, reseau_social=False):
    """The kind of a channel (pure, visum#165), from its `canal.type`; a connector that declares itself a social
    network (module attribute `SOCIAL_NETWORK`) makes its conversations `social_network`. None for any other type."""
    if canal_type == "agenda":
        return "calendar"
    if canal_type in ("chat_1a1", "chat_groupe", "canal_equipe", "conversation_mail"):
        return "social_network" if reseau_social else "mailbox" if canal_type == "conversation_mail" \
            else "instant_messaging"
    return None


def equipe_de(canal_type, ref_externe):
    """The team of a team channel, from its reference `<team id>/<channel id>` (pure); None elsewhere."""
    if canal_type != "canal_equipe" or not ref_externe or "/" not in str(ref_externe):
        return None
    return str(ref_externe).split("/", 1)[0] or None


def domaine_de(adresse):
    a = (adresse or "").strip().lower()
    return a.rpartition("@")[2] or None if "@" in a else None


def touche(regle, m):
    """Does `regle` apply to the message features `m` (pure)? `m`: auteur_personne_id, type (calendar message
    type), canal_id, auteur_mail, canal_type, ref_externe, sujet_id, compte_id, source_class, reseau_social (bool)."""
    axe, cible = regle.get("axe"), regle.get("cible")
    if axe == "sender":
        return regle.get("personne_id") is not None and regle["personne_id"] == m.get("auteur_personne_id")
    if axe == "event_change":
        return m.get("type") in CHANGEMENTS.get(cible or "any", ())
    if axe == "conversation":
        return regle.get("canal_id") is not None and regle["canal_id"] == m.get("canal_id")
    if axe == "domain":
        return bool(cible) and domaine_de(m.get("auteur_mail")) == str(cible).strip().lower()
    if axe == "team":
        return bool(cible) and equipe_de(m.get("canal_type"), m.get("ref_externe")) == cible
    if axe == "topic":
        return regle.get("sujet_id") is not None and regle["sujet_id"] == m.get("sujet_id")
    if axe == "account":
        return regle.get("compte_id") is not None and regle["compte_id"] == m.get("compte_id")
    if axe == "source_type":
        return bool(cible) and cible in (m.get("canal_type"), m.get("source_class"),
                                         genre(m.get("canal_type"), m.get("reseau_social")))
    return False


def _rang_axe(r):
    return AXES.index(r["axe"]) if r.get("axe") in AXES else len(AXES)


def _rang_precision(r):
    """At equal axis, a narrow `source_type` value (a channel type) comes before a kind (visum#165)."""
    return 1 if r.get("axe") == "source_type" and r.get("cible") in GENRES else 0


def _rang_niveau(r):
    return NIVEAUX.index(r["niveau"]) if r.get("niveau") in NIVEAUX else len(NIVEAUX)


def resoudre(liste, m, defaut=None):
    """{niveau, regle} for the message features `m` (pure). `urgent` always wins, on any axis; otherwise the most
    specific rule wins (order of `AXES`); at equal specificity the most attentive level. No rule: `defaut` (the code
    default, `niveau_defaut`), with `regle` None."""
    touchees = [r for r in liste or () if touche(r, m)]
    urgentes = [r for r in touchees if r.get("niveau") == "urgent"]
    candidates = urgentes or touchees
    if not candidates:
        return {"niveau": defaut, "regle": None}
    choisie = min(candidates, key=lambda r: (_rang_axe(r), _rang_precision(r), _rang_niveau(r), r.get("id") or 0))
    return {"niveau": choisie["niveau"], "regle": choisie}


def niveau_defaut(m):
    """The code default level when no rule applies (pure). `m`: auteur_nature, automate (bool), connu (bool),
    source_class, role_titulaire (`to` | `cc` | None), canal_type, titulaire_participe (bool), reseau_social (bool).

    - an automated sender, a list, or a promotion (`other`) from an unknown sender: `mute`;
    - a known correspondent in copy, or a group of known people the owner does not take part in: `watch`;
    - an unknown sender in copy or in a group the owner does not take part in: `mute`;
    - an unknown sender writing one to one on an instant messaging channel (visum#165): `follow`, a first contact wakes;
    - an unknown sender writing directly elsewhere, or in a group the owner takes part in: `checkpoint`;
    - a known correspondent writing directly, or in a group the owner takes part in: `follow`."""
    connu = bool(m.get("connu"))
    if m.get("automate") or m.get("auteur_nature") in ("machine", "liste"):
        return "mute"
    if not connu and m.get("source_class") == "other":
        return "mute"
    copie = m.get("role_titulaire") == "cc"
    groupe = m.get("canal_type") in CANAUX_GROUPE
    groupe_muet = groupe and not m.get("titulaire_participe")
    if not connu and (copie or groupe_muet):
        return "mute"
    if not connu:
        if m.get("canal_type") == "chat_1a1" and genre("chat_1a1", m.get("reseau_social")) == "instant_messaging":
            return "follow"
        return "checkpoint"
    if copie or groupe_muet:
        return "watch"
    return "follow"


def participe(dernier_ecrit, recu_le, jours=regles.JOURS_PARTICIPATION):
    """Does the owner take part in the group a message arrived in (pure, visum#134)? THE definition, for collection
    and for the triage list: they or their agent wrote in it (`dernier_ecrit`, the last time) within
    `jours` days (setting `group_active_days`) before the message (`recu_le`), or since. It only stands in for a decision: a
    follow-up rule wins over it."""
    if not dernier_ecrit or not recu_le:
        return False
    return temps.analyser(dernier_ecrit) >= temps.analyser(recu_le) - timedelta(days=jours)


def reveille(resolution, canal_type=None, mentionne=False):
    """May a message wake the agent (pure)? Its level decides (`REVEILLENT`). One exception: in a group, a message that
    names the owner (`mentionne` True; None means the connector cannot tell, and does not count) wakes with no rule, even
    when they never write there (visum#134), and under a `checkpoint` rule (visum#175). `watch` and `mute` stay silent."""
    if resolution["niveau"] in REVEILLENT:
        return True
    return mentionne is True and canal_type in CANAUX_GROUPE \
        and (resolution.get("regle") is None or resolution["niveau"] == "checkpoint")


NIVEAUX_MUETS = ("mute", "watch")            # the levels that stay silent, whatever is written (visum#416)


def conversation_peut_reveiller(regles_suivi, canal, defaut="follow"):
    """May this conversation wake the agent on the owner's own exchange (pure, visum#416)? `canal` : the conversation
    features `touche` reads (canal_id, canal_type, ref_externe, sujet_id, compte_id) — a rule of a person or of an
    event never decides a conversation, so a sender rule does not silence it. A follow rule settled at `mute` or
    `watch` keeps it silent; otherwise it wakes (the owner is a known participant: the code default is `follow`)."""
    return resoudre(regles_suivi, canal, defaut)["niveau"] not in NIVEAUX_MUETS


def interlocuteur_peut_reveiller(regles_suivi, interlocuteur_id, canal):
    """In a one-to-one chat, does the exchange with this interlocutor still wake the agent (pure, visum#416)? A sender
    rule holding the interlocutor (`mute`/`watch`) makes the conversation silent both ways — the owner's messages and
    theirs. `canal` : the conversation features; `interlocuteur_id` : None when nobody is known (no evidence of a
    held interlocutor, so it wakes). A conversation rule is already settled by `conversation_peut_reveiller`."""
    if interlocuteur_id is None:
        return True
    caractere = dict(canal or {})
    caractere["auteur_personne_id"] = interlocuteur_id
    return resoudre(regles_suivi, caractere)["niveau"] not in NIVEAUX_MUETS


def rythme_de(rythmes, canal):
    """The wake-up pace of a group (pure, visum#174): the most specific one that targets it, the latest at equal axis;
    None when none does."""
    touches = [r for r in rythmes if touche(r, canal)]
    return min(touches, key=lambda r: (_rang_axe(r), -r["id"])) if touches else None


def groupe_decide(regles_suivi, canal):
    """Is a group decided (pure, visum#134): does a follow-up rule apply to all that is written in it, whoever writes
    (a rule on the conversation, its team, its topic, its account or its type)? `canal`: canal_id, canal_type,
    ref_externe, sujet_id, compte_id."""
    return resoudre(regles_suivi, canal)["regle"] is not None


def urgence_de(resolution):
    """The `message.urgence` written at collection (pure): `immediate` for an `urgent` rule, `point` for an explicit
    `checkpoint` rule (the `point_suivant` of before), else `aucune`. A code default never sets an urgency."""
    regle = resolution.get("regle")
    if not regle:
        return "aucune"
    return {"urgent": "immediate", "checkpoint": "point"}.get(resolution["niveau"], "aucune")


def regle_d_urgence(resolution):
    """Id of the follow-up rule to record on the message (pure, visum#137): the one that gives it its urgency, else None."""
    return resolution["regle"].get("id") if urgence_de(resolution) != "aucune" else None


def porte_urgence(regle, rid, urgence):
    """Does the active `regle` still carry the `urgence` that rule `rid` gave (pure)? It is that rule, or one that replaced
    it (`remplacees`, see `lignee`), at a level at least as urgent."""
    return (regle.get("id") == rid or rid in (regle.get("remplacees") or ())) and \
        (regle.get("niveau") == "urgent" or urgence_de({"niveau": regle.get("niveau"), "regle": regle}) == urgence)


def lignee(rid, parents):
    """The rules that rule `rid` replaced, directly or not (pure). `parents`: {id: id of the rule it replaced}."""
    sortie, p = [], parents.get(rid)
    while p is not None and p not in sortie:
        sortie.append(p)
        p = parents.get(p)
    return sortie


def regles_implicites(sujets_ne_pas_traiter):
    """The topic perimeter `ne_pas_traiter` as implicit `mute` rules on those topics (pure, no row, no id)."""
    return [{"id": None, "axe": "topic", "sujet_id": s, "niveau": "mute", "implicite": "do_not_handle"}
            for s in sujets_ne_pas_traiter]


def libelle_regle(regle):
    """`rule 12 (domain shop.example)` material for `--why`: {id, axis, target} or the implicit perimeter (pure)."""
    if not regle:
        return None
    cible = regle.get("cible")
    for cle in ("personne_id", "canal_id", "sujet_id", "compte_id"):
        if regle.get(cle) is not None:
            cible = regle[cle]
    sortie = {"id": regle.get("id"), "axe": regle.get("axe"), "cible": cible}
    if regle.get("implicite"):
        sortie["implicite"] = regle["implicite"]
    return sortie
