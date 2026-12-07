"""Qui a écrit un message (lot N8) : rétro-remplissage de `message.emetteur` et correction à la main.

`message emetteur-reprendre [--a-sec]` applique `noyau/emetteur.py` aux messages dont `emetteur` est NULL (lecture seule
d'`ecritures.log`), rend les comptes par valeur et liste les `assistant_presume` pour confirmation par l'agent. Rejouable,
jamais destructif : une valeur déjà posée (collecte ou correction manuelle) n'est jamais remplacée, sauf par `assistant`
quand l'id Graph du message est dans `envoi`. `message emetteur ID --valeur …` corrige (historique ; parole vérifiée
seulement pour `titulaire`).
"""
from . import collecte, i18n, paroles
from .erreurs import ErreurUsage, Refus
from .noyau import depot, emetteur as em
from .services_etat import _message, apercu, p

CORRIGEABLES = ("titulaire", "assistant", "autrui")


def _comptes(con):
    c = {v: 0 for v in em.VALEURS}
    c["non_etabli"] = 0
    for r in depot.tous(con, "SELECT emetteur, COUNT(*) AS n FROM message GROUP BY emetteur"):
        c[r["emetteur"] or "non_etabli"] = r["n"]
    return c


def _presumes(con):
    return [{"id": r["id"], "canal": r["titre"], "recu_paris": p(r["recu_le"]), "debut": apercu(r["corps_texte"], 60)}
            for r in depot.tous(con, """SELECT m.id, m.recu_le, m.corps_texte, c.titre FROM message m
                JOIN canal c ON c.id=m.canal_id WHERE m.emetteur='assistant_presume' ORDER BY m.recu_le, m.id""")]


def emetteur_reprendre(con, args, ctx):
    a_sec = bool(args.get("a_sec"))
    ecritures = collecte.lire_journal_ecritures()
    ids = {r["ref_message"] for r in depot.tous(
        con, "SELECT ref_message FROM envoi WHERE ref_message IS NOT NULL")}
    changes = {v: 0 for v in em.VALEURS}
    titres = {}
    # chat de notes : la collecte y a réécrit `de_titulaire` (0 pour l'assistant) ; côté Graph tout y est du titulaire
    lignes = depot.tous(con, """SELECT m.id, m.ref_message, m.corps_texte, m.recu_le, m.emetteur, m.canal_id,
        CASE WHEN c.type='notes' THEN 1 ELSE m.de_titulaire END AS de_titulaire
        FROM message m JOIN canal c ON c.id=m.canal_id ORDER BY m.id""")
    plan = []
    for m in lignes:
        if m["canal_id"] not in titres:
            r = depot.un(con, "SELECT titre FROM canal WHERE id=?", (m["canal_id"],))
            titres[m["canal_id"]] = r["titre"] if r else None
        if m["emetteur"] == "assistant":
            continue
        if m["emetteur"] is not None and not (m["ref_message"] in ids):
            continue            # valeur déjà posée (collecte ou main) : jamais écrasée
        v = collecte.decider_emetteur(m, ids, ecritures=ecritures, titre_canal=titres[m["canal_id"]])
        if v != m["emetteur"]:
            plan.append((m["id"], v))
            changes[v] += 1
    try:
        with depot.transaction(con):
            for mid, v in plan:
                depot.modifier(con, "message", mid, {"emetteur": v}, par=ctx.par)
            apres = _comptes(con)
            presumes = _presumes(con)
            if a_sec:
                raise _ASec()
    except _ASec:
        pass            # simulation : transaction annulée, comptes et liste calculés avant l'annulation
    sortie = {"a_sec": a_sec, "ecritures_lues": len(ecritures), "messages": len(lignes),
              "poses_ou_corriges": changes, "comptes": apres}
    sortie["assistant_presume"] = presumes
    if presumes:
        sortie["a_confirmer"] = i18n.m("msg.services_emetteur.to_confirm", n=len(presumes))
    return sortie


class _ASec(Exception):
    pass


def message_emetteur(con, args, ctx):
    m = _message(con, args["id"])
    valeur = args["valeur"]
    if valeur not in CORRIGEABLES:
        raise ErreurUsage(i18n.t("msg.services_emetteur.unknown_value", valeur=valeur))
    parole_id = None
    if valeur == "titulaire":
        parole_id = paroles.exiger(con, ctx, args.get("parole"))
        if not parole_id:
            raise Refus("parole_absente", i18n.t("refus.emetteur.parole_absente"),
                        i18n.t("regle.emetteur"))
    avant = m["emetteur"]
    if avant != valeur:
        with depot.transaction(con):
            depot.modifier(con, "message", m["id"], {"emetteur": valeur}, par=ctx.par, parole_id=parole_id)
    return {"id": m["id"], "avant": avant, "emetteur": valeur, "change": avant != valeur,
            "canal_id": m["canal_id"], "recu_paris": p(m["recu_le"])}


COMMANDES = [
    {"nom": "message emetteur-reprendre",
     "aide": "backfill `sender` on messages missing it (send, mark, ecritures.log), return counts and list "
             "`assistant_presume` items to confirm; idempotent, non-destructive",
     "args": [("--a-sec", {"action": "store_true", "help": "write nothing"})], "fn": emetteur_reprendre},
    {"nom": "message emetteur", "aide": "correct who wrote a message (verified owner approval required for `owner`)",
     "args": [("id", {}), ("--valeur", {"required": True, "choices": CORRIGEABLES}),
              ("--parole", {"help": "\"thread N msg M\" or \"notes ID\" (required for owner)"})], "fn": message_emetteur},
]
