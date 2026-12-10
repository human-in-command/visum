"""Réparation du compte d'origine des lignes (visum#135) : `collecte comptes-reprendre [--a-sec] [--appliquer]`.

Les liens d'un message ou d'un envoi portent le système de son canal ; un canal, un événement ou un envoi sans compte prend
celui de son canal, ou le seul de son système. À sec par défaut. Règles pures : `noyau/comptes.py`."""
from . import i18n
from .erreurs import ErreurUsage
from .noyau import comptes as cpt, depot

TABLES = {"canaux": "canal", "evenements": "evenement", "envois": "envoi"}


def _plan(con):
    return cpt.plan_reprise(
        depot.tous(con, "SELECT id, provider, espace_id FROM compte"),
        depot.tous(con, "SELECT id, systeme, ref_externe, compte_id, espace_id FROM canal"),
        depot.tous(con, "SELECT id, canal_id, compte_id, espace_id FROM evenement"),
        depot.tous(con, "SELECT id, canal_id, compte_id, espace_id FROM envoi"),
        depot.tous(con, "SELECT l.id, l.objet_table, l.objet_id, l.type, l.valeur, l.systeme, m.canal_id FROM lien l "
                        "JOIN message m ON l.objet_table='message' AND m.id=l.objet_id "
                        "UNION ALL SELECT l.id, l.objet_table, l.objet_id, l.type, l.valeur, l.systeme, e.canal_id FROM lien l "
                        "JOIN envoi e ON l.objet_table='envoi' AND e.id=l.objet_id ORDER BY 1"))


def _ecrire(con, plan, par):
    for nom, table in TABLES.items():
        for i, valeurs in plan[nom].items():
            depot.modifier(con, table, i, valeurs, par=par)
    for i, systeme in plan["liens"].items():
        if systeme is None:
            avant = depot.un(con, "SELECT systeme, type, valeur FROM lien WHERE id=?", (i,))
            depot.delier(con, i, par=par, avant="%(systeme)s/%(type)s/%(valeur)s" % avant)
        else:
            depot.modifier(con, "lien", i, {"systeme": systeme}, par=par)


def comptes_reprendre(con, args, ctx):
    if args.get("a_sec") and args.get("appliquer"):
        raise ErreurUsage(i18n.t("msg.services_comptes.dry_run_or_apply"))
    appliquer = bool(args.get("appliquer"))
    if appliquer:
        with depot.transaction(con):
            plan = _plan(con)
            _ecrire(con, plan, ctx.par)
    else:
        plan = _plan(con)
    n = {nom: len(plan[nom]) for nom in ("canaux", "evenements", "envois", "liens")}
    return {"a_sec": not appliquer, "corriges": n, "sans_compte": plan["sans_compte"],
            "message": i18n.t("msg.services_comptes.applied" if appliquer else "msg.services_comptes.dry_run",
                              n=sum(n.values()))}


COMMANDES = [
    {"nom": "collecte comptes-reprendre",
     "aide": "correct the account and the system recorded on past channels, events, sends and links; dry run by default, "
             "--apply writes",
     "args": [("--a-sec", {"action": "store_true", "help": "dry run: count the rows without writing (default)"}),
              ("--appliquer", {"action": "store_true", "help": "correct the rows; each change is kept in the history"})],
     "fn": comptes_reprendre},
]
