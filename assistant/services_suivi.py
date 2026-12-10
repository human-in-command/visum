"""Follow-up rules (visum#26): `follow list`, `follow set`, `follow remove`.

One table, `follow_rule`; the pure resolution is `noyau/suivi.py`. Writing a rule needs the owner's approval, as the
urgency rules did. `regle_urgence` is kept read-only for history.
"""
from . import i18n, paroles
from .erreurs import ErreurUsage
from .noyau import depot, suivi

SQL_REGLES = """SELECT f.*, p.nom AS personne, c.titre AS canal, s.slug AS sujet, k.slug AS compte FROM follow_rule f
    LEFT JOIN personne p ON p.id=f.personne_id LEFT JOIN canal c ON c.id=f.canal_id
    LEFT JOIN sujet s ON s.id=f.sujet_id LEFT JOIN compte k ON k.id=f.compte_id"""

# CLI option -> axis (exactly one per rule)
OPTIONS_AXE = (("personne", "sender"), ("changement", "event_change"), ("discussion", "conversation"),
               ("domaine", "domain"), ("equipe", "team"), ("sujet", "topic"), ("compte", "account"),
               ("type_source", "source_type"))


def regles_actives(con):
    """The active follow rules, plus the topic perimeter `ne_pas_traiter` read as implicit `mute` rules."""
    regles = depot.tous(con, "SELECT * FROM follow_rule WHERE valide_au IS NULL ORDER BY id")
    if any(r.get("remplace_id") for r in regles):
        parents = {r["id"]: r["remplace_id"] for r in depot.tous(con, "SELECT id, remplace_id FROM follow_rule")}
        regles = [dict(r, remplacees=suivi.lignee(r["id"], parents)) for r in regles]
    sujets = [r["id"] for r in depot.tous(con, "SELECT id FROM sujet WHERE perimetre='ne_pas_traiter'")]
    return regles + suivi.regles_implicites(sujets)


def lister(con, tous=False):
    sql = SQL_REGLES + (" WHERE 1=1" if tous else " WHERE f.valide_au IS NULL")
    return [_affichage(r) for r in depot.tous(con, sql + " ORDER BY f.id")]


def _affichage(r):
    """A rule as shown: id, axis, target (the person, channel, topic or account named), level, since, until."""
    cible = r.get("cible")
    for cle, nom in (("personne_id", "personne"), ("canal_id", "canal"), ("sujet_id", "sujet"), ("compte_id", "compte")):
        if r.get(cle) is not None:
            cible = "%s (#%s)" % (r.get(nom) or "", r[cle]) if r.get(nom) else "#%s" % r[cle]
    sortie = {"id": r["id"], "axe": r["axe"], "cible": cible, "niveau": r["niveau"], "valide_du": r["valide_du"],
              "parole_id": r.get("parole_id")}
    if r.get("valide_au"):
        sortie["valide_au"] = r["valide_au"]
    if r.get("regle_urgence_id"):
        sortie["regle_urgence_id"] = r["regle_urgence_id"]
    return sortie


def _trouver_compte(con, ref):
    from .services_regles import _unique
    if str(ref).isdigit():
        c = depot.un(con, "SELECT * FROM compte WHERE id=?", (int(ref),))
        if c:
            return c
    return _unique(depot.tous(con, "SELECT * FROM compte WHERE slug=? OR identifiant=?", (str(ref), str(ref))),
                   "compte", ref)


def cible_depuis_args(con, args):
    """{axe, cible, personne_id, canal_id, sujet_id, compte_id} from the one axis option given; ErreurUsage otherwise."""
    from .services_regles import trouver_canal, trouver_personne, trouver_sujet
    donnees = [(opt, axe) for opt, axe in OPTIONS_AXE if args.get(opt) not in (None, "")]
    if len(donnees) != 1:
        raise ErreurUsage(i18n.t("msg.services_suivi.one_axis"))
    opt, axe = donnees[0]
    valeur = str(args[opt]).strip()
    regle = {"axe": axe, "cible": None, "personne_id": None, "canal_id": None, "sujet_id": None, "compte_id": None}
    if axe == "sender":
        regle["personne_id"] = trouver_personne(con, valeur)["id"]
    elif axe == "conversation":
        regle["canal_id"] = trouver_canal(con, valeur)["id"]
    elif axe == "topic":
        regle["sujet_id"] = trouver_sujet(con, valeur)["id"]
    elif axe == "account":
        regle["compte_id"] = _trouver_compte(con, valeur)["id"]
    elif axe == "event_change":
        if valeur not in suivi.CHANGEMENTS:
            raise ErreurUsage(i18n.t("msg.services_suivi.bad_target", axe=axe, valeurs=", ".join(suivi.CHANGEMENTS)))
        regle["cible"] = valeur
    elif axe == "source_type":
        if valeur not in suivi.TYPES_SOURCE:
            raise ErreurUsage(i18n.t("msg.services_suivi.bad_target", axe=axe, valeurs=", ".join(suivi.TYPES_SOURCE)))
        regle["cible"] = valeur
    elif axe == "domain":
        regle["cible"] = valeur.lower().lstrip("@")
    else:                       # team
        regle["cible"] = valeur
    return regle


def poser(con, ctx, regle, niveau, parole):
    """Write a rule (the owner's approval required). An active rule on the same target is replaced (closed, and the
    new one points to it with `remplace_id`). -> {regle, remplace}"""
    if niveau not in suivi.NIVEAUX:
        raise ErreurUsage(i18n.t("msg.services_suivi.bad_level", valeurs=", ".join(suivi.NIVEAUX)))
    parole_id = paroles.exiger(con, ctx, parole)
    cles = ("axe", "cible", "personne_id", "canal_id", "sujet_id", "compte_id")
    meme = [r for r in depot.tous(con, "SELECT * FROM follow_rule WHERE valide_au IS NULL AND axe=?", (regle["axe"],))
            if all(r.get(k) == regle.get(k) for k in cles)]
    maintenant = ctx.maintenant()
    with depot.transaction(con):
        for r in meme:
            depot.clore(con, "follow_rule", r["id"], maintenant)
            depot.historiser(con, "follow_rule", r["id"], "valide_au", None, maintenant, ctx.par, parole_id)
        valeurs = dict({k: regle.get(k) for k in cles}, niveau=niveau, parole_id=parole_id, valide_du=maintenant,
                       remplace_id=meme[-1]["id"] if meme else None)
        rid = depot.inserer(con, "follow_rule", valeurs, par=ctx.par, parole_id=parole_id, tracer=True)
    sortie = {"regle": _une(con, rid)}
    if meme:
        sortie["remplace"] = [r["id"] for r in meme]
    return sortie


def retirer(con, ctx, rid, parole):
    r = depot.un(con, "SELECT * FROM follow_rule WHERE id=?", (rid,))
    if not r:
        raise ErreurUsage(i18n.t("msg.services_suivi.not_found", id=rid), code="introuvable")
    if r["valide_au"]:
        raise ErreurUsage(i18n.t("msg.services_suivi.already_removed", id=rid), code="etat_conflit")
    parole_id = paroles.exiger(con, ctx, parole)
    maintenant = ctx.maintenant()
    with depot.transaction(con):
        depot.clore(con, "follow_rule", rid, maintenant)
        depot.historiser(con, "follow_rule", rid, "valide_au", None, maintenant, ctx.par, parole_id)
    return {"retiree": _une(con, rid)}


def regle_du_message(con, m):
    """The follow-up rule that gave `m` its urgency, as shown (`valide_au` when it has ended), or None (visum#137)."""
    return _une(con, m["regle_suivi_id"]) if m.get("regle_suivi_id") is not None else None


def _une(con, rid):
    return _affichage(depot.un(con, SQL_REGLES + " WHERE f.id=?", (rid,)))


def cmd_suivi_lister(con, args, ctx):
    regles = lister(con, tous=args.get("tous"))
    return {"regles": regles, "total": len(regles)}


def cmd_suivi_poser(con, args, ctx):
    return poser(con, ctx, cible_depuis_args(con, args), args["niveau"], args.get("parole"))


def cmd_suivi_retirer(con, args, ctx):
    return retirer(con, ctx, args["id"], args.get("parole"))


_PAROLE_REQ = ("--parole", {"required": True})
_AXES_ARGS = [
    ("--personne", {}),
    ("--changement", {}),
    ("--discussion", {}),
    ("--domaine", {}),
    ("--equipe", {}),
    ("--sujet", {}),
    ("--compte", {}),
    ("--type-source", {}),
]

COMMANDES = [
    {"nom": "suivi lister", "aide": "active follow-up rules (--tous: removed ones too)",
     "args": [("--tous", {"action": "store_true"})], "fn": cmd_suivi_lister},
    {"nom": "suivi poser", "aide": "set a follow-up rule on one axis (verified word required)",
     "args": _AXES_ARGS + [("--niveau", {"required": True, "choices": suivi.NIVEAUX}), _PAROLE_REQ],
     "fn": cmd_suivi_poser},
    {"nom": "suivi retirer", "aide": "remove a follow-up rule (verified word required)",
     "args": [("id", {"type": int}), _PAROLE_REQ], "fn": cmd_suivi_retirer},
]
