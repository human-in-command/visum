"""Wake-up paces (visum#174): `wakeup pace set`, `wakeup pace list`, `wakeup pace stop`.

The follow-up rules are the owner's and say what they want to see; a pace is the agent's own and says how often a group
wakes it. No approval. One table, `wake_pace`; the decision is pure (`regles.planifier`), read again at every pass:
setting, stopping or outliving a pace takes effect at once.
"""
from . import i18n, services_suivi
from .connecteurs import registre
from .erreurs import ErreurUsage
from .noyau import depot, regles, suivi, temps

OPTIONS_AXE = ("discussion", "equipe", "sujet", "compte")
CLES_CIBLE = ("axe", "cible", "canal_id", "sujet_id", "compte_id")

SQL_RYTHMES = """SELECT w.*, c.titre AS canal, s.slug AS sujet, k.slug AS compte FROM wake_pace w
    LEFT JOIN canal c ON c.id=w.canal_id LEFT JOIN sujet s ON s.id=w.sujet_id LEFT JOIN compte k ON k.id=w.compte_id
    WHERE w.arrete_le IS NULL AND w.fin_le>? ORDER BY w.id"""


def actifs(con, maintenant):
    return depot.tous(con, SQL_RYTHMES, (maintenant,))


def _groupes(con, ids=None):
    """The groups and channels as `suivi.touche` reads them, among the channels `ids` (all of them when None)."""
    filtre = "1=1" if ids is None else "c.id IN (%s)" % ",".join("?" * len(ids))
    return depot.tous(con, services_suivi.SQL_GROUPES % ("c.systeme AS systeme, 0", "", filtre), list(ids or ()))


def par_canal(con, maintenant, canaux, compte_id=None):
    """{channel id: the pace in force} among `canaux` (groups and channels only). A conversation without an account
    follows the account of the pass."""
    rythmes = actifs(con, maintenant) if canaux else []
    sortie = {}
    for g in _groupes(con, sorted(canaux)) if rythmes else ():
        r = suivi.rythme_de(rythmes, dict(g, compte_id=g["compte_id"] or compte_id))
        if r:
            sortie[g["canal_id"]] = r
    return sortie


def vue(con, maintenant):
    """The paces in force, as `wakeup pace list`, `welcome` and the checkpoint show them."""
    return [_affichage(r) for r in actifs(con, maintenant)]


def _affichage(r):
    cible = r["cible"]
    for cle, nom in (("canal_id", "canal"), ("sujet_id", "sujet"), ("compte_id", "compte")):
        if r.get(cle) is not None:
            cible = "%s (#%s)" % (r.get(nom) or "", r[cle])
    return {"id": r["id"], "axe": r["axe"], "cible": cible, "toutes_les_min": r["minutes"], "raison": r["raison"],
            "fin_le": temps.heure_locale(r["fin_le"])}


def _cible(con, args):
    if sum(1 for o in OPTIONS_AXE if args.get(o) not in (None, "")) != 1:
        raise ErreurUsage(i18n.t("msg.services_rythme.one_target"))
    regle = services_suivi.cible_depuis_args(con, {o: args.get(o) for o in OPTIONS_AXE})
    if regle["canal_id"] is not None:
        canal = depot.un(con, "SELECT type FROM canal WHERE id=?", (regle["canal_id"],))
        if canal["type"] not in suivi.CANAUX_GROUPE:
            raise ErreurUsage(i18n.t("msg.services_rythme.not_a_group"))
    return {k: regle[k] for k in CLES_CIBLE}


def cmd_poser(con, args, ctx):
    maintenant = ctx.maintenant()
    cible = _cible(con, args)
    raison = " ".join((args.get("raison") or "").split())
    if not raison:
        raise ErreurUsage(i18n.t("msg.services_rythme.reason_required"))
    try:
        minutes = regles.minutes_rythme(args["toutes_les"])
        fin = regles.fin_rythme(args.get("jusqu_a"), maintenant)
    except ValueError as e:
        raise ErreurUsage(str(e))
    meme = [r for r in actifs(con, maintenant) if all(r[k] == cible[k] for k in CLES_CIBLE)]
    with depot.transaction(con):
        for r in meme:
            depot.modifier(con, "wake_pace", r["id"], {"arrete_le": maintenant}, par=ctx.par)
        rid = depot.inserer(con, "wake_pace", dict(cible, minutes=minutes, raison=raison, fin_le=fin, par=ctx.par),
                            par=ctx.par, tracer=True)
    rythme = next(r for r in actifs(con, maintenant) if r["id"] == rid)
    groupes = [g for g in _groupes(con) if suivi.touche(rythme, g)]
    aveugles = sum(1 for g in groupes if not registre.signale_mentions(g["systeme"]))
    sortie = {"rythme": _affichage(rythme), "groupes": len(groupes)}
    if meme:
        sortie["remplace"] = [r["id"] for r in meme]
    if aveugles:        # every message of these groups wakes: their connector cannot tell a mention
        sortie["note"] = i18n.t("msg.services_rythme.no_effect" if aveugles == len(groupes) else
                                "msg.services_rythme.no_effect_some", n=aveugles, total=len(groupes))
    elif not groupes:
        sortie["note"] = i18n.t("msg.services_rythme.no_group")
    return sortie


def cmd_lister(con, args, ctx):
    rythmes = vue(con, ctx.maintenant())
    return {"rythmes": rythmes, "total": len(rythmes)}


def cmd_arreter(con, args, ctx):
    maintenant, rid = ctx.maintenant(), args.get("id")
    if (rid is None) == (not args.get("tous")):
        raise ErreurUsage(i18n.t("msg.services_rythme.id_or_all"))
    en_cours = [r for r in actifs(con, maintenant) if rid is None or r["id"] == rid]
    if rid is not None and not en_cours:
        raise ErreurUsage(i18n.t("msg.services_rythme.not_found", id=rid), code="introuvable")
    with depot.transaction(con):
        for r in en_cours:
            depot.modifier(con, "wake_pace", r["id"], {"arrete_le": maintenant}, par=ctx.par)
    return {"rythmes_arretes": [r["id"] for r in en_cours]}


COMMANDES = [
    {"nom": "reveil rythme poser", "aide": "wake at most every so often for a group (the agent's own choice)",
     "args": [("--discussion", {"help": "a group or channel (id, title or external ref)"}),
              ("--equipe", {"help": "a team id (the part before '/' of a team channel reference)"}),
              ("--sujet", {"help": "the groups of a topic (id, slug or label)"}),
              ("--compte", {"help": "the groups of an account (id, slug or identifier)"}),
              ("--toutes-les", {"required": True, "help": "the shortest time between two wake-ups, from 5m to 4h (30m, 2h, 1h30)"}),
              ("--jusqu-a", {"help": "the end, 7 days at most: a date (to the end of that day) or a time (default: the end of today)"}),
              ("--raison", {"required": True, "help": "why, shown in welcome and at checkpoints"})],
     "fn": cmd_poser},
    {"nom": "reveil rythme lister", "aide": "wake-up paces in force", "args": [], "fn": cmd_lister},
    {"nom": "reveil rythme arreter", "aide": "stop a wake-up pace",
     "args": [("id", {"type": int, "nargs": "?"}), ("--tous", {"action": "store_true"})], "fn": cmd_arreter},
]
