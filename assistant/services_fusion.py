"""Fusion de personnes (lot N13) : `personne fusionner|fusion-voir|doublons`.

La fusion est un geste de l'agent, jamais automatique : `personne doublons` ne fait que LISTER des candidats. Tout se passe
dans UNE transaction ; `--a-sec` fait le même calcul puis annule. Règles pures : `noyau/fusion.py`."""
import json

from . import i18n
from .erreurs import ErreurUsage, Refus
from .noyau import depot, fusion
from .services_memoire import resoudre_personne

SIMPLES = ("canal_membre", "message", "message_destinataire", "evenement", "journal",
           "message_reaction", "qualification_differee")      # seuls les ids comptent (l'auteur d'une réaction suit la personne)
PAQUET = 400


def colonnes_vers_personne(con):
    """{table.colonne} de toutes les clés étrangères vers personne(id), par PRAGMA (sert au test de couverture)."""
    trouvees = set()
    for t in con.execute("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").fetchall():
        for fk in con.execute("PRAGMA foreign_key_list(%s)" % t[0]).fetchall():
            if fk["table"] == "personne":
                trouvees.add("%s.%s" % (t[0], fk["from"]))
    return trouvees


def colonnes_traitees():
    """{table.colonne} déclarées traitées ou ignorées explicitement dans `noyau/fusion.py`."""
    s = {"%s.%s" % (t, c) for t, cols in fusion.TRAITEES.items() for c in cols}
    return s | set(fusion.IGNOREES)


def _lignes(con, table, pid):
    if table in fusion.POLYMORPHES:
        type_col, id_col = fusion.POLYMORPHES[table]
        return depot.tous(con, "SELECT * FROM %s WHERE %s='personne' AND %s=?" % (table, type_col, id_col), (pid,))
    cols = fusion.TRAITEES[table]
    champs = "id" if table in SIMPLES else "*"
    return depot.tous(con, "SELECT %s FROM %s WHERE %s" % (champs, table, " OR ".join("%s=?" % c for c in cols)),
                      [pid] * len(cols))


def charger(con, garde_id, absorbe_id):
    sortie = {}
    for table in list(fusion.TRAITEES) + list(fusion.POLYMORPHES):
        sortie[table] = {"garde": [] if table in SIMPLES else _lignes(con, table, garde_id),
                         "absorbe": _lignes(con, table, absorbe_id)}
    return sortie


def comptes_references(con, garde_id, absorbe_id):
    """{table.colonne: {garde: n, absorbe: n}} : lignes qui pointent sur chacune des deux personnes."""
    sortie = {}
    cibles = [(t, c, "%s=?" % c) for t, cols in fusion.TRAITEES.items() for c in cols]
    cibles += [(t, i, "%s='personne' AND %s=?" % (tc, i)) for t, (tc, i) in fusion.POLYMORPHES.items()]
    for t, c, cond in cibles:
        n = {}
        for nom, pid in (("garde", garde_id), ("absorbe", absorbe_id)):
            n[nom] = con.execute("SELECT COUNT(*) FROM %s WHERE %s" % (t, cond), (pid,)).fetchone()[0]
        if n["garde"] or n["absorbe"]:
            sortie["%s.%s" % (t, c)] = n
    return sortie


def _paquets(ids):
    for i in range(0, len(ids), PAQUET):
        yield ids[i:i + PAQUET]


def _appliquer(con, plan, ctx, now):
    gid = plan["garde"]
    groupes = {}
    for x in plan["actions"]:
        groupes.setdefault((x["table"], x["colonne"], x["action"]), []).append(x)
    # fermetures d'abord (libèrent les index uniques), puis reports
    for (table, colonne, action), xs in groupes.items():
        if action != "fermer":
            continue
        for x in xs:
            con.execute("UPDATE %s SET valide_au=? WHERE id=? AND valide_au IS NULL" % table, (now, x["id"]))
            depot.historiser(con, table, x["id"], "valide_au", None, now, par=ctx.par)
            depot.historiser(con, table, x["id"], "fermee_par", None, "fusion #%s : %s" % (plan["absorbe"], x["raison"]), par=ctx.par)
            if not x.get("reste"):      # la version fermée suit la gardée : son historique reste lisible là
                con.execute("UPDATE %s SET %s=? WHERE id=?" % (table, colonne), (gid, x["id"]))
    for (table, colonne, action), xs in groupes.items():
        if action != "reporter":
            continue
        ids = [x["id"] for x in xs]
        for lot in _paquets(ids):
            con.execute("UPDATE %s SET %s=? WHERE id IN (%s)" % (table, colonne, ",".join("?" * len(lot))), [gid] + lot)
    for a in plan["alias_a_ajouter"]:
        depot.inserer(con, "personne_alias", {"personne_id": gid, "alias": a["alias"], "alias_normalise": a["alias_normalise"],
                                              "origine": a["origine"]}, par=ctx.par, tracer=True)


class _ASec(Exception):
    pass


def verifier_couverture(con):
    """Garde-fou à l'exécution (remplace un test avec base) : toute clé vers `personne` doit être traitée ou ignorée
    explicitement dans noyau/fusion.py ; sinon une migration future ajouterait une table que la fusion oublierait."""
    non_couvertes = sorted(colonnes_vers_personne(con) - colonnes_traitees())
    if non_couvertes:
        raise Refus("schema_non_couvert", i18n.t("msg.services_fusion.schema_not_covered", colonnes=", ".join(non_couvertes)),
                    i18n.t("msg.services_fusion.rule_label"))


def personne_fusionner(con, args, ctx):
    verifier_couverture(con)
    garde = resoudre_personne(con, args["garde"], ctx, exact=True)
    absorbe = resoudre_personne(con, args["absorbe"], ctx, exact=True)
    refus = fusion.verifier_fusion(garde, absorbe, forcer_nature=bool(args.get("forcer_nature")))
    if refus:
        regle = i18n.t("msg.services_fusion.rule_label")
        raise Refus(refus[0]["code"], refus[0]["raison"], regle, refus=[dict(r, regle=regle) for r in refus])
    a_sec = bool(args.get("a_sec"))
    now = ctx.maintenant()
    resultat = {}
    try:
        with depot.transaction(con):
            avant = comptes_references(con, garde["id"], absorbe["id"])
            plan = fusion.planifier_fusion(garde, absorbe, charger(con, garde["id"], absorbe["id"]))
            _appliquer(con, plan, ctx, now)
            if plan["categorie"]:
                depot.modifier(con, "personne", garde["id"], {"categorie": plan["categorie"]}, par=ctx.par)
            depot.modifier(con, "personne", absorbe["id"], {"archive_le": now}, par=ctx.par)
            con.execute("UPDATE personne SET fusionnee_dans_id=? WHERE id=?", (garde["id"], absorbe["id"]))
            depot.historiser(con, "personne", absorbe["id"], "fusionnee_dans", None, garde["id"], par=ctx.par)
            apres = comptes_references(con, garde["id"], absorbe["id"])
            deplacements = {"actions": fusion.regrouper(plan["actions"]), "alias_ajoutes": plan["alias_a_ajouter"],
                            "categorie_reprise": plan["categorie"], "comptes_avant": avant, "comptes_apres": apres}
            fid = None
            if not a_sec:
                fid = depot.inserer(con, "fusion_personne", {
                    "garde_id": garde["id"], "absorbe_id": absorbe["id"], "par": ctx.par, "a_sec": 0,
                    "deplacements": json.dumps(deplacements, ensure_ascii=False)})
            resultat = {"fusion": fid, "a_sec": a_sec, "garde": _brief(garde), "absorbe": _brief(absorbe),
                        "comptes_actions": plan["comptes"], "comptes_avant": avant, "comptes_apres": apres,
                        "conflits": plan["conflits"], "alias_ajoutes": [a["alias"] for a in plan["alias_a_ajouter"]]}
            if a_sec:
                raise _ASec()
    except _ASec:
        pass
    if not a_sec:
        resultat["rejeu"] = i18n.m("msg.services_fusion.replay_refused", id=resultat["fusion"])
    else:
        resultat["note"] = i18n.t("msg.services_fusion.dry_run_nothing_written")
    return resultat


def _brief(p):
    return {"id": p["id"], "slug": p["slug"], "nom": p["nom"], "nature": p["nature"]}


def fusion_voir(con, args, ctx):
    ident = str(args["id"]).strip()
    if not ident.isdigit():
        raise ErreurUsage(i18n.m("msg.services_fusion.numeric_id_expected"))
    f = depot.un(con, "SELECT * FROM fusion_personne WHERE id=?", (int(ident),))
    if f is None:
        raise ErreurUsage(i18n.t("msg.services_fusion.merge_not_found", id=ident), code="introuvable")
    d = json.loads(f["deplacements"])
    detail = {}
    for cle, par_action in d.get("actions", {}).items():
        detail[cle] = {a: (len(v) if a == "reporter" and not args.get("ids") else v) for a, v in par_action.items()}
    noms_ = {p["id"]: _brief(p) for p in depot.tous(con, "SELECT * FROM personne WHERE id IN (?,?)", (f["garde_id"], f["absorbe_id"]))}
    return {"fusion": f["id"], "le": ctx_heure(f["cree_le"]), "par": f["par"], "a_sec": bool(f["a_sec"]),
            "garde": noms_.get(f["garde_id"]), "absorbe": noms_.get(f["absorbe_id"]),
            "alias_ajoutes": [a["alias"] for a in d.get("alias_ajoutes", [])],
            "actions": detail, "comptes_avant": d.get("comptes_avant"), "comptes_apres": d.get("comptes_apres"),
            "pour_defaire_a_la_main": i18n.t("msg.services_fusion.undo_by_hand")}


def ctx_heure(iso):
    from .noyau import temps
    return temps.heure_locale(iso) if iso else None


def fusions_faites(con):
    """{absorbée: gardée}"""
    return {r["id"]: r["dans"] for r in depot.tous(
        con, "SELECT id, fusionnee_dans_id AS dans FROM personne WHERE fusionnee_dans_id IS NOT NULL")}


def _candidats(con):
    """(personnes actives, paires candidates) : `fusion.candidats_doublons`, sans les paires que l'agent a écartées."""
    personnes = depot.tous(con, """SELECT p.id, p.slug, p.nom, p.nature, p.est_titulaire, (SELECT c.niveau FROM confiance c
        WHERE c.personne_id=p.id AND c.valide_au IS NULL ORDER BY c.id DESC LIMIT 1) AS confiance
        FROM personne p WHERE p.archive_le IS NULL AND p.fusionnee_dans_id IS NULL""")
    alias = depot.tous(con, "SELECT personne_id, alias_normalise FROM personne_alias")
    identites = depot.tous(con, "SELECT personne_id, type, valeur FROM identite WHERE valide_au IS NULL")
    membres = depot.tous(con, "SELECT DISTINCT mail, ref_compte FROM canal_membre WHERE mail IS NOT NULL "
                              "AND ref_compte IS NOT NULL AND parti_le IS NULL")
    ecartees = [(r["personne_a_id"], r["personne_b_id"]) for r in depot.tous(con, "SELECT * FROM personne_distincte")]
    return personnes, fusion.candidats_doublons(
        personnes, alias, identites, distinctes=fusion.distinctes_finales(ecartees, fusions_faites(con)),
        communs=fusion.membres_communs(membres, identites))


def _gestes(a, b):
    """Les deux gestes possibles sur une paire de fiches ({id, confiance}) : les réunir, ou les déclarer distinctes."""
    garde, absorbe = fusion.ordre_fusion(a, b)
    return {"pour_reunir": i18n.m("msg.fusion.merge_command", garde=garde["id"], absorbe=absorbe["id"]),
            "pour_ecarter": i18n.m("msg.fusion.distinct_command", a=a["id"], b=b["id"])}


def suggestions(con):
    """{personne_id: [suggestion]} : « peut-être la même personne que… » (visum#144), avec la commande qui réunit les deux
    fiches et celle qui les déclare distinctes. Lecture pure : une suggestion n'a aucun effet."""
    personnes, paires = _candidats(con)
    par_id, sortie = {p["id"]: p for p in personnes}, {}
    for c in paires:
        raisons = fusion.raisons_suggestion(c)
        if not raisons:
            continue
        a, b = par_id[c["a"]["id"]], par_id[c["b"]["id"]]
        for pe, autre in ((a, b), (b, a)):
            sortie.setdefault(pe["id"], []).append({
                "id": autre["id"], "slug": autre["slug"], "nom": autre["nom"],
                "raison": i18n.sep_liste().join(i18n.t(fusion.SUGGESTIONS[r]) for r in raisons), **_gestes(a, b)})
    return sortie


def suggestions_de(con, personne_id):
    """Les suggestions qui touchent cette personne ([] si aucune)."""
    return suggestions(con).get(personne_id, []) if personne_id is not None else []


def nombre_suggestions(con):
    """Nombre de paires suggérées et pas encore tranchées."""
    return sum(1 for c in _candidats(con)[1] if fusion.raisons_suggestion(c))


def personne_distinguer(con, args, ctx):
    """Deux fiches sont deux personnes : la paire n'est plus proposée. Réunir les fiches reste possible."""
    a = resoudre_personne(con, args["personne"], ctx, exact=True)
    b = resoudre_personne(con, args["autre"], ctx, exact=True)
    if a["id"] == b["id"]:
        raise ErreurUsage(i18n.t("msg.fusion.two_people_expected", id=a["id"]))
    paire = {"personne_a_id": min(a["id"], b["id"]), "personne_b_id": max(a["id"], b["id"])}
    with depot.transaction(con):
        deja = depot.un(con, "SELECT id FROM personne_distincte WHERE personne_a_id=? AND personne_b_id=?",
                        tuple(paire.values()))
        if deja is None:
            depot.inserer(con, "personne_distincte", dict(paire, par=ctx.par), par=ctx.par, tracer=True)
    return {"personnes": [_brief(a), _brief(b)], "deja_distinctes": deja is not None}


def personne_doublons(con, args, ctx):
    personnes, paires = _candidats(con)
    par_id = {p["id"]: p for p in personnes}
    paires.sort(key=lambda c: not fusion.raisons_suggestion(c))      # les suggestions d'abord, l'ordre gardé ensuite
    paires = [dict(c, **_gestes(par_id[c["a"]["id"]], par_id[c["b"]["id"]])) for c in paires]
    limite = args.get("limite") or 30
    return {"total": len(paires), "affiches": min(limite, len(paires)), "candidats": paires[:limite],
            "note": i18n.m("msg.services_fusion.duplicates_note")}


COMMANDES = [
    {"nom": "personne fusionner",
     "aide": "transfer everything from the absorbed person to the kept one, archive the absorbed person (--a-sec = dry run)",
     "args": [("garde", {"help": "person kept"}), ("absorbe", {"help": "person absorbed (archived)"}),
              ("--a-sec", {"action": "store_true", "help": "same computation, transaction rolled back, returns the plan and the counts"}),
              ("--forcer-nature", {"action": "store_true", "help": "allow machine/list <-> human"})],
     "fn": personne_fusionner},
    {"nom": "personne fusion-voir", "aide": "inspect a merge (rows moved, closed, kept) to understand or manually undo it",
     "args": [("id", {"help": "merge id"}), ("--ids", {"action": "store_true", "help": "complete list of the postponed ids"})],
     "fn": fusion_voir},
    {"nom": "personne doublons", "aide": "duplicate person candidates (name, alias, similar slug, shared identity); read-only, nothing merged",
     "args": [("--limite", {"type": int, "default": 30})], "fn": personne_doublons},
    {"nom": "personne distinguer", "aide": "two records are two different people: the pair is no longer suggested",
     "args": [("personne", {"help": "one person"}), ("autre", {"help": "the other person"})], "fn": personne_distinguer},
]
