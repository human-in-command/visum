"""One shared triage list (visum#24): the derived processing state of messages, read in a fixed number of queries.

`to-handle`, `welcome`, the checkpoint and the wake-up planner all read `liste` (open messages), so they can no
longer disagree. `pourquoi` explains any message (`to-handle --why`). Read-only: nothing is written, no column is added;
the rule itself is the pure `noyau/triage.processing_state`.
"""
from . import i18n
from .connecteurs import registre
from .noyau import depot, reglages, suivi, triage

REPONSE_SQL = ("(%s.emetteur IN ('titulaire','assistant','assistant_presume') "
               "OR (%s.emetteur IS NULL AND %s.de_titulaire=1))")

SQL_MESSAGES = """SELECT m.*, c.type AS canal_type, c.ref_externe AS canal_ref, c.compte_id AS canal_compte_id, c.systeme AS canal_systeme,
    pe.nature AS auteur_nature, d.etat AS dossier_etat,
    s.par AS statut_par, s.raison AS statut_raison, s.le AS statut_le
    FROM message m
    LEFT JOIN canal c ON c.id=m.canal_id
    LEFT JOIN personne pe ON pe.id=m.auteur_personne_id
    LEFT JOIN dossier d ON d.id=m.dossier_id
    LEFT JOIN message_statut s ON s.id=(SELECT s2.id FROM message_statut s2 WHERE s2.message_id=m.id
                                        ORDER BY s2.le DESC, s2.id DESC LIMIT 1)
    WHERE %s"""

# Known people (validated definition, visum#24): the owner or the agent wrote to them at least once: a reply in a
# one-to-one chat with them, an owner mail with them in to/cc, or a reply in a conversation after one of their messages.
SQL_CONNUS = """WITH rep AS (SELECT canal_id, MAX(recu_le) AS der FROM message r WHERE %s GROUP BY canal_id)
    SELECT DISTINCT a.auteur_personne_id AS id FROM message a JOIN rep ON rep.canal_id=a.canal_id
      JOIN canal c ON c.id=a.canal_id
      WHERE a.auteur_personne_id IS NOT NULL AND (c.type='chat_1a1' OR a.recu_le < rep.der)
    UNION
    SELECT md.personne_id FROM message_destinataire md JOIN message r ON r.id=md.message_id
      WHERE md.personne_id IS NOT NULL AND %s""" % (REPONSE_SQL % ("r", "r", "r"), REPONSE_SQL % ("r", "r", "r"))

# The last message of the owner or the agent in each conversation (participation, `suivi.participe`, visum#134).
SQL_DERNIERS_ECRITS = ("SELECT canal_id, MAX(recu_le) AS le FROM message r WHERE " + REPONSE_SQL % ("r", "r", "r")
                       + " GROUP BY canal_id")

# The conversation of each candidate, from its oldest candidate on.
SQL_CONVERSATIONS = """WITH b AS (SELECT o.canal_id, MIN(o.recu_le) AS d FROM message o WHERE %s GROUP BY o.canal_id)
    SELECT m.id, m.canal_id, m.recu_le, m.emetteur, m.de_titulaire, m.statut, m.auteur_personne_id
    FROM message m JOIN b ON b.canal_id=m.canal_id AND m.recu_le>=b.d"""


def _ouverts(alias="m"):
    return "%s.statut IN (%s)" % (alias, ",".join("'%s'" % s for s in triage.STATUTS_OUVERTS))


def _par_ids(alias, ids):
    return "%s.id IN (%s)" % (alias, ",".join(str(int(i)) for i in ids)) if ids else "0"


def personnes_connues(con):
    """Ids of the known people, in one query (visum#24)."""
    return {r["id"] for r in depot.tous(con, SQL_CONNUS)}


def dernier_ecrit(con, canal_id):
    """When the owner or the agent last wrote in this conversation, or None."""
    r = depot.un(con, "SELECT MAX(recu_le) AS le FROM message r WHERE canal_id=? AND " + REPONSE_SQL % ("r", "r", "r"),
                 (canal_id,))
    return r["le"] if r else None


def _contexte_commun(con):
    from . import services_canal_membres as scm, services_suivi
    return {"connus": personnes_connues(con), "regles_suivi": services_suivi.regles_actives(con),
            "par_id": {r["id"]: r for r in depot.tous(con, "SELECT * FROM follow_rule")},
            "derniers_ecrits": {r["canal_id"]: r["le"] for r in depot.tous(con, SQL_DERNIERS_ECRITS)},
            "adresses": scm.adresses_titulaire_en_base(con)}


def _lire(con, filtre_m, filtre_o, commun=None):
    """(rows, results) for the messages selected by `filtre_m` (alias m) / `filtre_o` (same filter, alias o)."""
    lignes = depot.tous(con, SQL_MESSAGES % filtre_m)
    if not lignes:
        return [], []
    commun = commun or _contexte_commun(con)
    conversations = {}
    for r in depot.tous(con, SQL_CONVERSATIONS % filtre_o):
        conversations.setdefault(r["canal_id"], []).append(r)
    destinataires = {}
    mails = [m["id"] for m in lignes if m.get("canal_type") == "conversation_mail"]
    if mails:
        for d in depot.tous(con, "SELECT message_id, mail, role FROM message_destinataire WHERE message_id IN (%s)"
                            % ",".join(str(int(i)) for i in mails)):
            destinataires.setdefault(d["message_id"], []).append(d)
    terminaux = [m["id"] for m in lignes if m.get("statut") in triage.STATUTS_TERMINAUX]
    modes, modes_message, reactions = {}, {}, set()
    if terminaux:
        for e in depot.tous(con, "SELECT id, message_id, mode FROM envoi WHERE simule=0 ORDER BY id"):
            modes[e["id"]] = e["mode"]
            if e["message_id"] is not None:
                modes_message[e["message_id"]] = e["mode"]
        reactions = {r["message_id"] for r in depot.tous(
            con, "SELECT DISTINCT message_id FROM message_reaction WHERE emetteur='titulaire' AND retiree_le IS NULL "
                 "AND message_id IN (%s)" % ",".join(str(int(i)) for i in terminaux))}
    from . import services_echos        # visum#69 : the notification mails that repeat a collected chat message
    echos_de = services_echos.originaux(con, [m for m in lignes if m.get("canal_type") == "conversation_mail"])
    resultats = []
    for m in lignes:
        if m.get("canal_type") == "conversation_mail":
            m["role_titulaire"] = triage.role_titulaire(destinataires.get(m["id"]), commun["adresses"])
        contexte = {"canal_type": m.get("canal_type"), "connus": commun["connus"],
                    "titulaire_participe": suivi.participe(commun["derniers_ecrits"].get(m.get("canal_id")), m["recu_le"],
                                                           reglages.entier("group_active_days")),
                    "classe_source": m.get("source_class"),
                    "reseau_social": registre.reseau_social(m.get("canal_systeme")),
                    "modes_envoi": modes, "modes_envoi_message": modes_message,
                    "reaction_titulaire": m["id"] in reactions, "echo_de": echos_de.get(m["id"])}
        contexte.update(niveau_regle(commun["regles_suivi"], m))
        # visum#127: every reader of this list sees the urgency as it counts now, not as it was stored
        m["urgence"] = triage.urgence_active(m, contexte["niveau"], commun["regles_suivi"])
        contexte["regle_urgence"] = suivi.libelle_regle(commun["par_id"].get(m.get("regle_suivi_id")))
        resultats.append(triage.processing_state(m, conversations.get(m.get("canal_id")) or (), contexte))
    return lignes, resultats


def niveau_regle(regles_suivi, m):
    """{niveau, regle_suivi} of the follow-up rule that applies to a stored message (visum#26), both None when none
    does (the code defaults of `processing_state` then apply). A calendar change is not known again at read time: the
    urgency stored at collection carries it."""
    r = suivi.resoudre(regles_suivi, {
        "auteur_personne_id": m.get("auteur_personne_id"), "auteur_mail": m.get("auteur_mail"),
        "canal_id": m.get("canal_id"), "canal_type": m.get("canal_type"), "ref_externe": m.get("canal_ref"),
        "sujet_id": m.get("sujet_id"), "compte_id": m.get("compte_id") or m.get("canal_compte_id"),
        "source_class": m.get("source_class"),
        "reseau_social": registre.reseau_social(m.get("canal_systeme"))})
    return {"niveau": r["niveau"], "regle_suivi": suivi.libelle_regle(r["regle"])}


def liste(con):
    """THE shared triage list: every open message with its derived state -> [(row, state)], in id order. Feeds
    `to-handle`, `welcome`, the checkpoint and the wake-up planner's pending count."""
    lignes, etats = _lire(con, _ouverts("m"), _ouverts("o"))
    return list(zip(lignes, etats))


def pourquoi(con, ids):
    """`to-handle --why ID…`: the derived state of these messages, open or not -> [{id, state, cause, covered_by, …}]."""
    ids = [int(i) for i in ids or ()]
    lignes, etats = _lire(con, _par_ids("m", ids), "(%s AND %s)" % (_par_ids("o", ids), _ouverts("o")))
    par_id = {l["id"]: dict(e, id=l["id"], statut=l["statut"]) for l, e in zip(lignes, etats)}
    return [par_id.get(i) or {"id": i, "state": None, "cause": "not_found", "covered_by": None} for i in ids]


def comptes(paires):
    """{state: count} of a shared list (zeros included)."""
    return triage.compter(e for _, e in paires)


def ligne_masques(compte):
    """One line for what to-handle hides, or None: informational and handled-but-open messages, with how to see them."""
    caches = compte.get(triage.INFORMATIF, 0)
    traites = compte.get(triage.TRAITE_TITULAIRE, 0) + compte.get(triage.TRAITE_AUTO, 0)
    if not caches and not traites:
        return None
    return i18n.t("msg.services_triage.hidden", informatifs=caches, traites=traites, prog=i18n.prog())

