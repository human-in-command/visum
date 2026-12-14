"""Identifiants des personnes (visum#144) : `personne identites|identite-confirmer|identite-retirer`.

Une personne se reconnaît à ses identifiants (id de compte, adresse), chacun noté avec le système et le compte où il a été
vu. Les rattachements faits par le nom seul, avant visum#144, restent valables : l'agent les relit ici, les confirme ou
retire ceux qui sont faux. Règles pures : `noyau/identites.py`."""
from . import i18n
from .erreurs import ErreurUsage
from .noyau import depot, identites as idn, telephone, temps
from .services_fusion import fusions_faites
from .services_memoire import resoudre_personne


def _par_nom(con):
    """{id d'identité: "confirme" ou None} des identités en cours rattachées par le nom."""
    ids = idn.rattachees_par_le_nom(
        depot.tous(con, "SELECT ligne_id, apres, le FROM historique WHERE table_nom='personne' AND champ=?", (idn.CHAMP,)),
        depot.tous(con, "SELECT id, personne_id, type, cree_le FROM identite WHERE valide_au IS NULL"), fusions_faites(con))
    decisions = {r["ligne_id"]: r["apres"] for r in depot.tous(
        con, "SELECT ligne_id, apres FROM historique WHERE table_nom='identite' AND champ=? ORDER BY id",
        (idn.CHAMP_DECISION,))}
    return {i: decisions.get(i) for i in ids}


def a_confirmer(con):
    """Ids des identités rattachées par le nom et pas encore confirmées."""
    return {i for i, d in _par_nom(con).items() if d != idn.CONFIRME}


def personne_identites(con, args, ctx):
    par_nom = _par_nom(con)
    sql = """SELECT i.id, i.systeme, i.type, i.valeur, i.cree_le, c.slug AS compte, p.id AS pid, p.slug, p.nom
        FROM identite i JOIN personne p ON p.id=i.personne_id LEFT JOIN compte c ON c.id=i.compte_id
        WHERE i.valide_au IS NULL"""
    params = []
    if args.get("personne"):
        sql += " AND i.personne_id=?"
        params.append(resoudre_personne(con, args["personne"], ctx)["id"])
    lignes = []
    for r in depot.tous(con, sql + " ORDER BY p.nom, i.id", params):
        confirme = par_nom.get(r["id"]) == idn.CONFIRME
        if args.get("par_nom") and (r["id"] not in par_nom or confirme):
            continue
        lignes.append({"id": r["id"], "personne": {"id": r["pid"], "slug": r["slug"], "nom": r["nom"]},
                       "systeme": r["systeme"], "compte": r["compte"], "type": r["type"], "valeur": r["valeur"],
                       "depuis_paris": temps.heure_locale(r["cree_le"]),
                       "par_nom": r["id"] in par_nom, "confirme": confirme})
    attente = len(a_confirmer(con))
    return {"identites": lignes, "total": len(lignes), "a_confirmer": attente,
            **({"note": i18n.m("msg.identites.by_name_note")} if attente else {})}


def _choisies(con, refs):
    """Les identités en cours désignées, toutes rattachées par le nom ; ErreurUsage sinon, avant toute écriture."""
    par_nom, sortie = _par_nom(con), []
    for ref in refs:
        texte = str(ref).strip().lstrip("#")
        r = depot.un(con, "SELECT * FROM identite WHERE id=? AND valide_au IS NULL", (int(texte),)) \
            if texte.isdigit() else None
        if r is None or r["id"] not in par_nom:
            raise ErreurUsage(i18n.m("msg.identites.not_by_name", ref=ref), code="introuvable")
        sortie.append(r)
    return sortie


def identite_confirmer(con, args, ctx):
    choisies = _choisies(con, args["identite"])
    with depot.transaction(con):
        for r in choisies:
            depot.historiser(con, "identite", r["id"], idn.CHAMP_DECISION, None, idn.CONFIRME, par=ctx.par)
    return {"confirmes": [r["id"] for r in choisies],
            "a_confirmer": len(a_confirmer(con))}


def identite_retirer(con, args, ctx):
    """Ferme un rattachement faux. Les messages déjà reçus gardent leur auteur ; le prochain crée sa propre fiche."""
    choisies, now = _choisies(con, args["identite"]), ctx.maintenant()
    with depot.transaction(con):
        for r in choisies:
            depot.clore(con, "identite", r["id"], now)
            depot.historiser(con, "identite", r["id"], "valide_au", None, now, par=ctx.par)
            depot.historiser(con, "identite", r["id"], idn.CHAMP_DECISION, None, idn.RETIRE, par=ctx.par)
            # le membre de chat qui porte cet identifiant n'est plus cette personne : la collecte le rattachera
            colonne = "lower(mail)" if r["type"] == "mail" else "lower(ref_compte)"
            con.execute("UPDATE canal_membre SET personne_id=NULL WHERE personne_id=? AND %s=lower(?)" % colonne,
                        (r["personne_id"], r["valeur"]))
    return {"retires": [r["id"] for r in choisies], "note": i18n.t("msg.identites.unlinked_note")}


def identite_ajouter(con, args, ctx):
    """Ajoute un numéro de téléphone normalisé (E.164) à une personne existante (`systeme='visum'`, `type='telephone'`).
    Refusé si déjà porté par une autre fiche ; idempotent sur la même fiche."""
    pe = resoudre_personne(con, args["personne"], ctx, exact=True)
    try:
        numero = telephone.normaliser(args.get("telephone"))
    except telephone.NumeroInvalide as e:
        raise ErreurUsage(str(e))
    existant = depot.un(con, "SELECT id, personne_id, systeme FROM identite WHERE type='telephone' AND valeur=? "
                             "AND valide_au IS NULL ORDER BY id DESC LIMIT 1", (numero,))
    if existant is not None:
        if existant["personne_id"] != pe["id"]:
            autre = depot.un(con, "SELECT id, nom FROM personne WHERE id=?", (existant["personne_id"],))
            raise ErreurUsage(i18n.t("msg.services_identites.phone_taken", numero=numero,
                                     nom=autre["nom"] if autre else "?", id=existant["personne_id"]),
                              code="deja_existant")
        return {"id": existant["id"], "personne": {"id": pe["id"], "slug": pe["slug"], "nom": pe["nom"]},
                "systeme": existant["systeme"], "type": "telephone", "valeur": numero, "cree": False}
    now = ctx.maintenant()
    with depot.transaction(con):
        ident_id, cree = depot.versionner(
            con, "identite",
            {"personne_id": pe["id"], "systeme": "visum", "type": "telephone", "valeur": numero},
            {}, le=now, par=ctx.par,
        )
    return {"id": ident_id, "personne": {"id": pe["id"], "slug": pe["slug"], "nom": pe["nom"]},
            "systeme": "visum", "type": "telephone", "valeur": numero, "cree": cree}


_IDS = ("identite", {"nargs": "+", "help": "identity ids (see `person identities`)"})

COMMANDES = [
    {"nom": "personne identites",
     "aide": "identifiers of the people (address, account id), each with its system and account; read-only",
     "args": [("personne", {"nargs": "?", "help": "only this person"}),
              ("--par-nom", {"action": "store_true", "help": "only those linked by name alone and not confirmed yet"})],
     "fn": personne_identites},
    {"nom": "personne identite-ajouter",
     "aide": "attach a phone number (E.164) to a known person; idempotent on the same person",
     "args": [("personne", {"help": "person (id, slug, or exact name)"}),
              ("--telephone", {"required": True, "help": "phone number (normalized to E.164)"})],
     "fn": identite_ajouter},
    {"nom": "personne identite-confirmer", "aide": "confirm identifiers that were linked to a person by name alone",
     "args": [_IDS], "fn": identite_confirmer},
    {"nom": "personne identite-retirer",
     "aide": "unlink identifiers that were linked to the wrong person by name alone (past messages keep their author)",
     "args": [_IDS], "fn": identite_retirer},
]
