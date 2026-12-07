"""Essai du réveil tiré : `reveil tire` à chaque échéance du réveil périodique d'essai, `reveil tire-bilan`.

Le signe de la collecte ne change pas ; l'essai mesure ce qu'un réveil tiré toutes les 10 min aurait rattrapé. Sans
migration : chaque échéance est une ligne `historique` (table_nom='reveil_tire', ligne_id = n° du message du canal de contrôle de
l'échéance ou 0, champ='issue', apres = JSON du classement). La logique est pure (`noyau/tire.py`).
`reveil tire` écrit (la trace de l'échéance), ne change aucun réveil : la prise en compte reste `reveil voir`.
"""
import json
from datetime import timedelta

from . import i18n, services_memoire as mem
from .noyau import depot, temps, tire

p = mem.p
TABLE = "reveil_tire"


def _echeances(con, depuis=None):
    lignes = depot.tous(con, "SELECT ligne_id, le, apres FROM historique WHERE table_nom=? AND champ='issue' %s ORDER BY le, id"
                             % ("AND le>=?" if depuis else ""), (TABLE, depuis) if depuis else (TABLE,))
    sortie = []
    for l in lignes:
        d = json.loads(l["apres"])
        sortie.append({"le": l["le"], "message": l["ligne_id"] or None, "issue": d["issue"], "reveils": d["reveils"]})
    return sortie


def reveil_tire(con, args, ctx):
    maintenant = ctx.maintenant()
    echeances = _echeances(con)
    deja = [r["id"] for e in echeances for r in e["reveils"]]
    debut = tire.debut_fenetre(echeances, maintenant)
    reveils = depot.tous(con, "SELECT id, le, motif, notify_ok, pris_en_compte_le FROM reveil "
                              "WHERE COALESCE(detail,'')<>'ombre' AND le>=? ORDER BY id", (debut,))
    res = tire.classer(reveils, deja, debut, maintenant)
    with depot.transaction(con):
        depot.inserer(con, "historique", {"table_nom": TABLE, "ligne_id": int(args.get("message") or 0), "champ": "issue",
                                          "avant": None, "apres": json.dumps({"issue": res["issue"], "reveils": res["reveils"]}),
                                          "par": ctx.par, "le": maintenant})
    ouverts = depot.tous(con, "SELECT id, le, motif FROM reveil WHERE suite IS NULL AND pris_en_compte_le IS NULL "
                              "AND COALESCE(detail,'')<>'ombre' ORDER BY id")
    return {"issue": res["issue"],
            "reveils": [dict(r, age_min=r["age_s"] // 60) for r in res["reveils"]],
            "en_attente": res["en_attente"],
            "a_lire": [{"id": r["id"], "motif": r["motif"], "le": p(r["le"])} for r in ouverts],
            "suite": (i18n.t("msg.services_tire.nothing_to_do") if not ouverts else
                      i18n.m("msg.services_tire.read_each"))}


def reveil_tire_bilan(con, args, ctx):
    depuis = None
    if args.get("depuis"):
        depuis = temps.saisie_vers_utc_iso(args["depuis"] if "T" in args["depuis"] else args["depuis"] + "T00:00")
    b = tire.bilan(_echeances(con, depuis))
    b["premiere"], b["derniere"] = p(b["premiere"]), p(b["derniere"])
    for r in b["rates"]:
        r["echeance"] = p(r["echeance"])
    for t in b["trous"]:
        t["de"], t["a"] = p(t["de"]), p(t["a"])
    return b


def etat_essai(con, maintenant):
    """Pour `assistant accueil` : la dernière échéance notée et si le réveil d'essai semble tourner (lecture pure)."""
    e = depot.un(con, "SELECT le FROM historique WHERE table_nom=? AND champ='issue' ORDER BY le DESC, id DESC LIMIT 1",
                 (TABLE,))
    if not e:
        return None
    muet = (temps.en_creneau(temps.analyser(maintenant))
            and temps.analyser(maintenant) - temps.analyser(e["le"]) > timedelta(seconds=tire.TROU_S))
    return {"derniere_echeance": p(e["le"]),
            "a_verifier": bool(muet),
            "rappel": i18n.m("msg.services_tire.reminder")}


COMMANDES = [
    {"nom": "reveil tire",
     "aide": "pulled wake-up trial: run FIRST at each tick; classifies the tick (nothing, seen via signal, "
             "missed via signal) and returns open wake-ups",
     "args": [("--message", {"type": int, "help": "number of the control-channel message of the tick (trace)"})], "fn": reveil_tire},
    {"nom": "reveil tire-bilan",
     "aide": "pulled wake-up trial summary (outcomes, misses and lag, signal delay, missed ticks)",
     "args": [("--depuis", {"help": "YYYY-MM-DD or YYYY-MM-DDTHH:MM, local time"})], "fn": reveil_tire_bilan},
]
