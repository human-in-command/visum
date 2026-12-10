"""`visum setting`: personal settings the agent or the owner reads and changes (visum#166). What may be set, and the order
of precedence, live in `noyau/reglages.py` (pure)."""
from . import i18n
from .erreurs import ErreurUsage
from .noyau import depot, points, reglages


def poses(con):
    """The values set with `setting set`: {(name, space or None): value}."""
    return reglages.depuis_cles({r["cle"]: r["valeur"] for r in depot.tous(
        con, "SELECT cle, valeur FROM reglage WHERE substr(cle, 1, ?)=?", (len(reglages.PREFIXE), reglages.PREFIXE))})


def appliquer(con, ctx):
    """Puts the set values in use for what follows: `ctx.conf`, the checkpoint schedules and `reglages.entier`."""
    valeurs = poses(con)
    reglages.configurer(valeurs)
    if valeurs or ctx.conf is not ctx.conf_fichier:
        ctx.conf = reglages.appliquer(ctx.conf_fichier, valeurs)
        points.configurer(points.lire(ctx.conf))


def _visee(ctx, args):
    """(setting, space or None) a command names, or ErreurUsage."""
    reglage, espace = reglages.PAR_NOM.get(args["nom"]), args.get("espace")
    if reglage is None:
        raise ErreurUsage(i18n.t("msg.reglages.unknown", nom=args["nom"], noms=", ".join(reglages.PAR_NOM)))
    if espace:
        if not reglage.ini_espace:
            raise ErreurUsage(i18n.t("msg.reglages.no_space", nom=reglage.nom))
        declares = reglages.espaces_declares(ctx.conf_fichier)
        if espace not in declares:
            raise ErreurUsage(i18n.t("msg.reglages.unknown_space", espace=espace, espaces=", ".join(declares) or "-"))
    return reglage, espace or None


def _affichage(con, ctx, reglage=None):
    return [{"nom": r.nom, "espace": espace, "valeur": valeur, "defaut": r.defaut, "origine": origine,
             "meaning": i18n.t(r.phrase)}
            for r, espace, valeur, origine in reglages.lignes(ctx.conf_fichier, poses(con))
            if reglage is None or r == reglage]


def cmd_lister(con, args, ctx):
    return {"reglages": _affichage(con, ctx)}


def cmd_poser(con, args, ctx):
    reglage, espace = _visee(ctx, args)
    try:
        valeur = reglages.analyser(reglage, args["valeur"])
    except ValueError as e:
        raise ErreurUsage(i18n.t("msg.reglages.invalid", nom=reglage.nom, valeur=args["valeur"], attendu=e))
    with depot.transaction(con):
        depot.poser_reglage(con, reglages.cle(reglage.nom, espace), valeur, par=ctx.par)
    return {"reglages": _affichage(con, ctx, reglage)}


def cmd_reinitialiser(con, args, ctx):
    reglage, espace = _visee(ctx, args)
    with depot.transaction(con):
        depot.retirer_reglage(con, reglages.cle(reglage.nom, espace), par=ctx.par)
    return {"reglages": _affichage(con, ctx, reglage)}


_ESPACE = ("--espace", {"help": "only for this space (slug)"})

COMMANDES = [
    {"nom": "reglage lister", "aide": "personal settings: value, default and where the value comes from",
     "args": [], "fn": cmd_lister},
    {"nom": "reglage poser", "aide": "change a personal setting, from the next pass on",
     "args": [("nom", {}), ("valeur", {}), _ESPACE], "fn": cmd_poser},
    {"nom": "reglage reinitialiser", "aide": "drop a value set with `setting set`: back to assistant.ini or the default",
     "args": [("nom", {}), _ESPACE], "fn": cmd_reinitialiser},
]
