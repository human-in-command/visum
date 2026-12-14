"""Reprise d'un envoi « incertain » (timeout ou 5xx après le POST : le message est peut-être parti).

La réservation d'envoi (ligne `envoi` sans id Graph ni code HTTP) bloque tout nouvel envoi de la même proposition
jusqu'à ce que l'agent ait VÉRIFIÉ dans le chat (lecture : `connecteur.lire_chat`) si le message est parti.
"""
from . import erreurs, i18n, services_envoi, services_qualification
from .noyau import depot, temps


def _incertains(con):
    return depot.tous(con, """SELECT e.id, e.type, e.operation, e.evenement_id, e.proposition_id, e.message_id, e.canal_id, e.le, e.mode, e.marque, e.taille,
        c.titre AS canal, c.ref_externe FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id
        WHERE e.simule=0 AND e.ref_message IS NULL AND e.http IS NULL ORDER BY e.id""")


def envoi_incertains(con, args, ctx):
    lignes = _incertains(con)
    for x in lignes:
        x["le_paris"] = temps.heure_locale(x.pop("le"))
        x["ref_externe"] = (x["ref_externe"] or "")[:40]
    return {"incertains": lignes,
            "conduite": i18n.m("msg.services_envoi_reprise.uncertain_guidance")}


def envoi_resoudre(con, args, ctx):
    e = depot.un(con, "SELECT * FROM envoi WHERE id=?", (args["id"],))
    if e is None or e["simule"] or e["ref_message"] is not None or e["http"] is not None:
        raise erreurs.ErreurUsage(i18n.t("msg.services_envoi_reprise.not_uncertain", id=args["id"]),
                                  code="etat_conflit")
    now = ctx.maintenant()
    rafale_close, differee = [], None
    with depot.transaction(con):
        if args["issue"] == "envoye":
            con.execute("UPDATE envoi SET ref_message=?, http=? WHERE id=?",
                        (args.get("ref_message") or "constate-a-la-main", 200, e["id"]))
            if e["proposition_id"] and e["type"] in ("message", "mail"):
                depot.modifier(con, "proposition", e["proposition_id"], {"etat": "envoyee", "action": "envoye"}, par=ctx.par)
            if e["message_id"] and e["type"] in ("message", "mail"):      # une réaction ne change pas le statut du message
                depot.ajouter_etat(con, "message_statut", "message_id", e["message_id"], "envoye", par=ctx.par,
                                   raison=i18n.t("msg.services_envoi_reprise.uncertain_confirmed_sent"), le=now)
                rafale_close = services_envoi.clore_rafale_envoi(
                    con, ctx, e["canal_id"], e["message_id"], e["id"], e["proposition_id"], now,
                    envoi_le=e.get("le") or now,
                )
            pf = depot.un(con, "SELECT id FROM preflight WHERE envoi_id=?", (e["id"],))
            if pf:
                differee = services_qualification.attacher_envoi(con, ctx, pf["id"], e["id"], now)
        else:
            # le pre-flight consommé par cette réservation (clé étrangère, index unique) est annulé : un nouvel envoi exige un
            # nouveau pre-flight (lot N10 : valable aussi pour une écriture d'agenda)
            con.execute("UPDATE preflight SET etat='annule', envoi_id=NULL WHERE envoi_id=?", (e["id"],))
            con.execute("DELETE FROM envoi WHERE id=?", (e["id"],))
            depot.historiser(con, "envoi", e["id"], "reservation", "incertaine", i18n.t("msg.services_envoi_reprise.deleted_not_sent"), ctx.par)
    sortie = {"envoi": e["id"], "issue": args["issue"]}
    if rafale_close:
        sortie["messages_clos_rafale"] = rafale_close
    if differee:
        sortie["qualification_differee"] = differee
    return sortie


COMMANDES = [
    {"nom": "envoi incertains", "aide": "send reservations with unknown outcome (message may have been sent)",
     "args": [], "fn": envoi_incertains},
    {"nom": "envoi resoudre", "aide": "close an uncertain send after verifying the conversation",
     "args": [("id", {"type": int}), ("--issue", {"required": True, "choices": ("envoye", "non_envoye")}),
              ("--ref-message", {"dest": "ref_message"})], "fn": envoi_resoudre},
]
