"""Groups of people: `group add | member | list | show`. A group names people once, for rules, styles and mandates.

The agent keeps its groups alone, and every change is traced. One exception: a group that a mode or a mandate uses, in
force or waiting for the owner. Changing who is in it changes what may leave without them: their approval is required.
"""
from . import i18n
from .erreurs import ErreurUsage, Refus
from .noyau import depot, noms
from .services_memoire import p
from .services_regles import trouver_groupe


# ---------------------------------------------------------------- pure
def a_changer(membres, demandes, retirer=False):
    """The people whose membership really changes, each once: the ones to add, or to take out (pur)."""
    return [i for i in dict.fromkeys(demandes) if (i in membres) == bool(retirer)]


def exige_parole(changes, usages):
    """Does the change need the owner's approval? Only a real one, in a group a mode or a mandate uses (pur)."""
    return bool(changes and usages)


# ---------------------------------------------------------------- reading
def membres(con, groupe_id):
    return depot.tous(con, "SELECT gm.id AS lien_id, gm.valide_du, pe.id, pe.slug, pe.nom FROM groupe_membre gm JOIN "
                           "personne pe ON pe.id=gm.personne_id WHERE gm.groupe_id=? AND gm.valide_au IS NULL "
                           "ORDER BY pe.nom, pe.id", (groupe_id,))


def usages(con, groupe_id, maintenant):
    """The lines of the mode matrix about this group: the system ones, those of active mandates, and of proposed ones
    (the owner is being asked about these very people)."""
    return depot.tous(con, "SELECT r.mandat_id, m.titre, m.etat, r.envoi FROM regle_mode r LEFT JOIN mandat m ON "
                           "m.id=r.mandat_id WHERE r.groupe_id=? AND (r.mandat_id IS NULL OR (m.etat IN ('actif','propose') "
                           "AND (m.expire_le IS NULL OR m.expire_le>?))) ORDER BY r.id", (groupe_id, maintenant))


def avec_membres(con, lignes):
    """Lines of the mode matrix, each one about a group with its slug and who is in it: what a mandate covers."""
    for l in lignes:
        if l.get("groupe_id") is not None:
            l["groupe"] = depot.un(con, "SELECT slug FROM groupe WHERE id=?", (l["groupe_id"],))["slug"]
            l["membres"] = [m["nom"] for m in membres(con, l["groupe_id"])]
    return lignes


def _usage(u):
    return {"mandat": u["mandat_id"], "titre": u["titre"], "etat": u["etat"], "envoi": u["envoi"]}


def _fiche(con, g, maintenant):
    from . import services_rule
    from .noyau import rule
    return {"id": g["id"], "slug": g["slug"], "nom": g["nom"],
            "membres": [{"id": m["id"], "slug": m["slug"], "nom": m["nom"], "depuis": p(m["valide_du"])}
                        for m in membres(con, g["id"])],
            "mandats": [_usage(u) for u in usages(con, g["id"], maintenant)],
            "regles": [r["id"] for r in services_rule.charger(con) if g["id"] in r["cibles"].get("groupe", ())
                       and rule.active(r, maintenant)]}


# ---------------------------------------------------------------- commands
def _personnes(con, refs):
    from . import services_rule
    return [services_rule.cible(con, "personne", x) for x in refs or ()]


def _ajouter_membre(con, ctx, groupe_id, personne_id, parole_id=None):
    lien = depot.inserer(con, "groupe_membre", {"groupe_id": groupe_id, "personne_id": personne_id, "parole_id": parole_id,
                                                "valide_du": ctx.maintenant()})
    depot.historiser(con, "groupe_membre", lien, "membre", None, personne_id, ctx.par, parole_id)


def cmd_ajouter(con, args, ctx):
    nom = " ".join((args["nom"] or "").split())
    slug = noms.slug(nom)
    if not slug:
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_slug"))
    existant = depot.un(con, "SELECT slug FROM groupe WHERE slug=?", (slug,))
    if existant:
        raise ErreurUsage(i18n.m("msg.services_groupe.exists", slug=slug), code="etat_conflit")
    personnes = a_changer((), _personnes(con, args.get("personne")))
    with depot.transaction(con):
        gid = depot.inserer(con, "groupe", {"slug": slug, "nom": nom}, par=ctx.par, tracer=True)
        for i in personnes:
            _ajouter_membre(con, ctx, gid, i)
    return _fiche(con, trouver_groupe(con, gid), ctx.maintenant())


def cmd_membre(con, args, ctx):
    """Puts people in a group, or takes them out (`--remove`)."""
    from .services_memoire import _parole
    g = trouver_groupe(con, args["ref"])
    maintenant, retirer = ctx.maintenant(), bool(args.get("retirer"))
    liens = {m["id"]: m["lien_id"] for m in membres(con, g["id"])}
    changes = a_changer(liens, _personnes(con, args["personne"]), retirer)
    usages_ = usages(con, g["id"], maintenant)
    requise = exige_parole(changes, usages_)
    if requise and args.get("parole") is None:
        raise Refus("parole_absente", i18n.t("msg.services_groupe.in_use", nom=g["nom"], usages=", ".join(
            "#%s %s" % (u["mandat_id"], u["titre"]) if u["mandat_id"] else i18n.valeur(u["envoi"]) for u in usages_)),
            i18n.t("regle.parole_titulaire"))
    parole_id = _parole(con, ctx, args.get("parole"), requise=requise)
    with depot.transaction(con):
        for i in changes:
            if retirer:
                depot.clore(con, "groupe_membre", liens[i], maintenant)
                depot.historiser(con, "groupe_membre", liens[i], "membre", i, None, ctx.par, parole_id)
            else:
                _ajouter_membre(con, ctx, g["id"], i, parole_id)
    return dict(_fiche(con, g, maintenant), change=bool(changes))


def cmd_lister(con, args, ctx):
    return {"groupes": [{"id": g["id"], "slug": g["slug"], "nom": g["nom"],
                         "membres": [m["nom"] for m in membres(con, g["id"])]}
                        for g in depot.tous(con, "SELECT * FROM groupe ORDER BY nom, id")]}


def cmd_voir(con, args, ctx):
    g = trouver_groupe(con, args["ref"])
    sortie = _fiche(con, g, ctx.maintenant())
    trace = depot.tous(con, "SELECT h.le, pe.nom AS personne, CASE WHEN h.apres IS NULL THEN 1 ELSE 0 END AS retire, h.par "
                            "FROM historique h JOIN groupe_membre gm ON gm.id=h.ligne_id JOIN personne pe ON "
                            "pe.id=gm.personne_id WHERE h.table_nom='groupe_membre' AND h.champ='membre' AND gm.groupe_id=? "
                            "ORDER BY h.id", (g["id"],))
    if trace:
        sortie["trace"] = [dict(t, le=p(t["le"]), retire=bool(t["retire"])) for t in trace]
    return sortie


COMMANDES = [
    {"nom": "groupe ajouter", "aide": "create a group of people, to name them once in rules and mandates",
     "args": [("nom", {"help": "its name; its slug comes from it"}),
              ("--personne", {"action": "append", "help": "a person to put in it (id, slug or exact name), repeatable"})],
     "fn": cmd_ajouter},
    {"nom": "groupe membre", "aide": "put people in a group, or take them out (the owner's approval when a mode or a mandate "
                                     "uses it)",
     "args": [("ref", {"help": "the group (id or slug)"}),
              ("--personne", {"action": "append", "required": True,
                              "help": "a person (id, slug or exact name), repeatable"}),
              ("--retirer", {"action": "store_true", "help": "take them out"}),
              ("--parole", {"help": "the owner's approval: where and when they said it"})], "fn": cmd_membre},
    {"nom": "groupe lister", "aide": "the groups and who is in them", "args": [], "fn": cmd_lister},
    {"nom": "groupe voir", "aide": "a group: who is in it, the mandates and rules that use it, its trace",
     "args": [("ref", {"help": "the group (id or slug)"})], "fn": cmd_voir},
]
