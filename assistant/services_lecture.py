"""Reading summary of `to_read` (visum#29): what a checkpoint shows, what has aged, and the owner's bulk "seen".

The pure rules live in `noyau/lecture.py`. The code groups, caps, counts and dates; it never closes a `to_read` on its
own. `reading seen` closes the `old_unread` messages only on the owner's approval, with reason `seen_per_owner`.
"""
from . import i18n, paroles, services_triage
from .erreurs import ErreurUsage
from .noyau import depot, lecture, temps

SQL_LECTURE = ("SELECT id, ligne_id, apres, le FROM historique WHERE table_nom='reveil' AND champ='%s' "
               "AND avant='reel'" % lecture.CHAMP_LECTURE)         # the checkpoints of the real family only
SQL_VUS = """SELECT m.canal_id, s.le FROM message_statut s JOIN message m ON m.id=s.message_id
    WHERE s.statut='clos' AND s.raison=?"""


def synthese(con, paires=None):
    """The reading summary of the shared list: {groupes, reste, anciens, ancien} (see `lecture.synthese`)."""
    paires = services_triage.liste(con) if paires is None else paires
    canaux = {c["id"]: c for c in depot.tous(con, "SELECT id, titre, type, ref_externe FROM canal")}
    groupes = lecture.grouper(paires, canaux, services_triage.personnes_connues(con))
    return lecture.synthese(groupes, lecture.fois_montres(depot.tous(con, SQL_LECTURE), groupes))


def ids_a_montrer(con, paires=None):
    """Ids of the `to_read` messages the next checkpoint shows (collection writes them with the checkpoint)."""
    return lecture.ids_montres(synthese(con, paires))


def revues_vues(con):
    """{conversation: distinct local days with `seen_per_owner` closures} (the "never read" suggestion)."""
    jours = {}
    for r in depot.tous(con, SQL_VUS, (lecture.RAISON_VU,)):
        jours.setdefault(r["canal_id"], set()).add(temps.jour_local(r["le"]))
    return {cid: len(j) for cid, j in jours.items()}


def _groupe_public(g):
    sortie = {"conversation": g["conversation"], "titre": g["titre"], "canal_type": g["canal_type"],
              "source": g["source"], "messages": g["messages"], "ids": g["ids"], "montre": g["montre"]}
    if g["connu"]:
        sortie["connu"] = True
    return sortie


def vue_point(con, paires, point, maintenant):
    """The reading block of `to-handle --checkpoint` (pure read): the fresh groups shown (at most 5), the rest as one
    count, the `old_unread` count with the date of the weekly review, and on the weekly review the grouped question
    material (`revue_hebdo`) with the conversations to suggest for `mute`."""
    s = synthese(con, paires)
    sortie = {"groupes": [_groupe_public(g) for g in s["groupes"]], "reste": s["reste"], "ancien": s["ancien"],
              "revue_hebdo_le": lecture.prochaine_revue(maintenant)}
    if s["reste"]["groupes"]:
        sortie["ligne_reste"] = i18n.t("msg.services_lecture.more_groups", groupes=s["reste"]["groupes"],
                                       messages=s["reste"]["messages"])
    if s["ancien"]["groupes"]:
        sortie["ligne_ancien"] = i18n.t("msg.services_lecture.old_unread", groupes=s["ancien"]["groupes"],
                                        messages=s["ancien"]["messages"], le=sortie["revue_hebdo_le"])
    if lecture.est_revue_hebdo(point, maintenant) and s["anciens"]:
        sortie["revue_hebdo"] = {
            "groupes": [_groupe_public(g) for g in s["anciens"]], "messages": s["ancien"]["messages"],
            "question": i18n.t("msg.services_lecture.weekly_question", messages=s["ancien"]["messages"],
                               groupes=s["ancien"]["groupes"]),
            "mute_a_proposer": lecture.suggerer_mute(s["anciens"], revues_vues(con))}
    return sortie


def cmd_lecture_vus(con, args, ctx):
    """`reading seen`: close the `old_unread` messages (all, or those of `--conversation`) on the owner's approval,
    reason `seen_per_owner`. `--dry-run`: the same plan, nothing written."""
    s = synthese(con)
    choisies = {int(c) for c in (args.get("discussion") or [])}
    groupes = [g for g in s["anciens"] if not choisies or g["conversation"] in choisies]
    if choisies and not groupes:
        raise ErreurUsage(i18n.t("msg.services_lecture.nothing_old", conversations=", ".join(map(str, sorted(choisies)))))
    ids = sorted(i for g in groupes for i in g["ids"])
    sortie = {"groupes": len(groupes), "messages": ids, "raison": lecture.RAISON_VU}
    if args.get("a_sec"):
        sortie["a_sec"] = True
        return sortie
    parole_id = paroles.exiger(con, ctx, args.get("parole"))
    maintenant = ctx.maintenant()
    with depot.transaction(con):
        for mid in ids:                 # the shared list holds open messages only
            depot.ajouter_etat(con, "message_statut", "message_id", mid, "clos", par=ctx.par,
                               raison=lecture.RAISON_VU, parole_id=parole_id, le=maintenant)
    return sortie


COMMANDES = [
    # fr-data
    {"nom": "lecture vus",
     "aide": "close the old unread messages (to_read shown at 2 checkpoints) on the owner's approval, reason seen_per_owner",
     "args": [("--discussion", {"action": "append", "type": int}), ("--a-sec", {"action": "store_true"}),
              ("--parole", {})], "fn": cmd_lecture_vus},
]
