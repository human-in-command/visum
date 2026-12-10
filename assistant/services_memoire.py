"""Services de mémoire : personnes, dossiers, journal, leçons, notes, décisions, liens, sujets.

Toute écriture passe par `depot.*` dans `depot.transaction`. Une parole (« fil N msg M ») est vérifiée
AVANT d'ouvrir la transaction (la vérification peut appeler le pont de contrôle et écrire elle-même).
"""
import re
from .connecteurs import registre
from datetime import datetime

from . import coupure, i18n
from .erreurs import ErreurUsage
from .noyau import depot, dossiers as dossiers_mod, liens as liens_mod, noms, preflight as preflight_pur, temps, versions

SOURCES_FAIT = ("dit_titulaire", "referentiel", "observe", "deduit", "suppose")
SYSTEMES_LIEN_FIXES = liens_mod.SYSTEMES_FIXES
TYPE_LIEN_DEFAUT = liens_mod.TYPE_DEFAUT
TABLES_PORTEE = ("personne", "dossier", "sujet", "message", "canal")
SEUIL_RECHERCHE = 0.6


# ---------------------------------------------------------------- aides pures
def p(iso):
    """UTC ISO -> ISO local, None toléré."""
    return temps.heure_locale(iso) if iso else None


def apercu(texte, n=300):
    t = re.sub(r"\s+", " ", texte or "").strip()
    return t if len(t) <= n else t[: n - 1].rstrip() + "…"


def parse_portee(texte):
    """« personne:3 » -> ("personne", 3). Lève ErreurUsage si illisible."""
    m = re.fullmatch(r"\s*([a-z_]+)\s*[:#/]\s*(\d+)\s*", texte or "")
    if not m or m.group(1) not in TABLES_PORTEE:
        raise ErreurUsage(i18n.t("msg.services_memoire.bad_scope", texte=texte, tables="|".join(TABLES_PORTEE)))
    return m.group(1), int(m.group(2))


def parse_instant(texte, defaut_heure=9):
    """« 2026-10-20 » (jour local, 9h) ou ISO complet -> UTC ISO. Lève ErreurUsage."""
    t = (texte or "").strip()
    try:
        if re.fullmatch(r"\d{4}-\d{2}-\d{2}", t):
            d = temps.localiser(datetime.strptime(t, "%Y-%m-%d").replace(hour=defaut_heure))
            return temps.vers_utc_iso(d)
        return temps.vers_utc_iso(temps.analyser(t))
    except ValueError:
        raise ErreurUsage(i18n.t("msg.services_memoire.bad_date", texte=texte))


def cle_lien(systeme, type_):
    return type_ or TYPE_LIEN_DEFAUT.get(systeme) or ("message" if systeme in registre.noms() else "ref")


def systemes_lien():
    """Les systèmes qu'un lien peut désigner : les connecteurs connus, puis les autres."""
    return registre.noms() + SYSTEMES_LIEN_FIXES


def exiger_systeme_lien(systeme):
    """Only documented link systems (registered connectors + fixed systems); no legacy tolerance."""
    if systeme not in systemes_lien():
        raise ErreurUsage(i18n.t("msg.services_memoire.unknown_system", systeme=systeme, attendus="|".join(systemes_lien())))
    return systeme


# ---------------------------------------------------------------- aides base
def _parole(con, ctx, reference, requise=False):
    """parole_id ; `requise` : exige une parole vérifiée (module paroles du lot S2, importé paresseusement)."""
    if reference is None and not requise:       # absent; given empty or blank, the gate refuses it once
        return None
    from . import paroles
    return paroles.exiger(con, ctx, reference, verifier=True)


SEUIL_RESOLUTION = 0.8


def decider_resolution(scores, seuil=SEUIL_RESOLUTION):
    """Décision pure de résolution d'une référence floue. `scores` : [(id, score)].
    -> ("unique", id) | ("ambigu", [ids triés par score]) | ("aucun", [])."""
    bons = sorted(((i, s) for i, s in scores if s >= seuil), key=lambda x: (-x[1], x[0]))
    if not bons:
        return "aucun", []
    if len(bons) == 1:
        return "unique", bons[0][0]
    return "ambigu", [i for i, _ in bons]


def scorer_personnes(con, texte):
    """[{id, slug, nom, score, via, fonction, organisation, confiance, derniere_interaction}] : meilleur score du texte
    contre le nom, les alias et le slug de chaque personne (tous scores, non triés)."""
    alias = {}
    for a in depot.tous(con, "SELECT personne_id, alias FROM personne_alias"):
        alias.setdefault(a["personne_id"], []).append(a["alias"])
    out = []
    for pe in depot.tous(con, "SELECT * FROM v_index"):
        meilleur, via = noms.proximite(texte, pe["nom"]), pe["nom"]
        for cand in alias.get(pe["personne_id"], []) + [pe["slug"].replace("-", " ")]:
            s = noms.proximite(texte, cand)
            if s > meilleur:
                meilleur, via = s, cand
        out.append({"id": pe["personne_id"], "slug": pe["slug"], "nom": pe["nom"], "score": meilleur, "via": via,
                    "fonction": pe["fonction"], "organisation": pe["organisation"], "confiance": pe["confiance"],
                    "derniere_interaction": pe["derniere_interaction"]})
    return out


def _par_slug_du_nom(con, ref):
    """La personne dont le slug est celui du nom donné, si personne d'autre ne porte ce nom (visum#144). Des homonymes :
    None, et `resoudre_personne` les liste au lieu de prendre le premier."""
    r = depot.un(con, "SELECT * FROM personne WHERE slug=?", (noms.slug(ref),))
    if r is None:
        return None
    porteurs = depot.tous(con, "SELECT id, nom FROM personne WHERE archive_le IS NULL") + depot.tous(
        con, "SELECT a.personne_id AS id, a.alias AS nom FROM personne_alias a JOIN personne p ON p.id=a.personne_id "
             "WHERE p.archive_le IS NULL")
    return None if noms.homonymes(ref, porteurs, r["id"]) else r


def resoudre_personne(con, ref, ctx=None, exact=False):
    """Personne par id numérique, slug exact, sinon alias/nom : un seul résultat de score >= 0,8 est pris (avertissement
    « résolu depuis … » si `ctx`), plusieurs sont refusés en listant les candidats. ErreurUsage sinon."""
    ref = str(ref).strip()
    if ref.isdigit():
        r = depot.un(con, "SELECT * FROM personne WHERE id=?", (int(ref),))
    else:
        r = depot.un(con, "SELECT * FROM personne WHERE slug=?", (ref,)) or _par_slug_du_nom(con, ref)
    if r is not None:
        return r
    if ref.isdigit() or not noms.normaliser(ref):
        raise ErreurUsage(i18n.m("msg.services_memoire.person_not_found", ref=ref), code="personne_introuvable")
    cands = {c["id"]: c for c in scorer_personnes(con, ref)}
    verdict, valeur = decider_resolution([(i, c["score"]) for i, c in cands.items()])
    if exact and verdict == "unique" and cands[valeur]["score"] < 1.0:
        # écriture : jamais sur une correspondance approchée (un fait sur la mauvaise personne coûte plus qu'un refus)
        raise ErreurUsage(i18n.t("msg.services_memoire.fuzzy_write_refused", ref=ref, id=valeur, nom=cands[valeur]["nom"],
                                 slug=cands[valeur]["slug"]), code="reference_ambigue")
    if verdict == "unique":
        r = depot.un(con, "SELECT * FROM personne WHERE id=?", (valeur,))
        if ctx is not None:
            ctx.avertir(i18n.t("msg.services_memoire.resolved_from", ref=ref, id=r["id"], nom=r["nom"], slug=r["slug"]))
        return r
    if verdict == "ambigu":
        raise ErreurUsage(i18n.t("msg.services_memoire.ambiguous_person", ref=ref, candidats=i18n.sep_liste().join(
            "#%s %s [%s] (%.2f)" % (i, cands[i]["nom"], cands[i]["slug"], cands[i]["score"]) for i in valeur)),
                          code="reference_ambigue")
    raise ErreurUsage(i18n.m("msg.services_memoire.person_not_found", ref=ref), code="personne_introuvable")


def trouver_personne(con, ref, ctx=None):
    """Alias de `resoudre_personne` (nom historique)."""
    return resoudre_personne(con, ref, ctx)


def libelle_table(table):
    """Nom lisible d'une table dans un message d'erreur (« case » en anglais, « dossier » en français), jamais le nom
    SQL brut quand le catalogue en a un."""
    return i18n.t_ou("label.table." + table, table)


def trouver(con, table, ident, nom=None):
    try:
        i = int(ident)
    except (TypeError, ValueError):
        raise ErreurUsage(i18n.t("msg.services_memoire.numeric_id_expected", nom=nom or libelle_table(table),
                                 valeur=ident))
    r = depot.un(con, "SELECT * FROM %s WHERE id=?" % table, (i,))
    if r is None:
        raise ErreurUsage(i18n.t("msg.services_memoire.not_found", nom=nom or libelle_table(table), id=i),
                          code=INTROUVABLE_PAR_TABLE.get(table, "introuvable"))
    return r


# Code d'erreur (catalogue public) d'un objet introuvable, par table ; les autres tables : `introuvable`.
INTROUVABLE_PAR_TABLE = {"message": "message_introuvable", "personne": "personne_introuvable"}


def trouver_sujet(con, ref):
    ref = str(ref).strip()
    r = depot.un(con, "SELECT * FROM sujet WHERE id=?", (int(ref),)) if ref.isdigit() else \
        depot.un(con, "SELECT * FROM sujet WHERE slug=?", (ref,))
    if r is None:
        raise ErreurUsage(i18n.m("msg.services_memoire.topic_not_found", ref=ref), code="sujet_introuvable")
    return r


def libelle_objet(con, table, ident):
    """Un nom lisible pour (table, id), pour les liens et les portées."""
    champ = {"personne": "nom", "dossier": "titre", "sujet": "libelle", "message": "objet", "canal": "titre"}.get(table)
    if not champ:
        return None
    r = depot.un(con, "SELECT %s AS l FROM %s WHERE id=?" % (champ, table), (ident,))
    return r["l"] if r else None


def _parole_ligne(con, parole_id):
    if not parole_id:
        return None
    r = depot.un(con, "SELECT canal_fil, canal_msg, statut_verif, source, ref_externe, citation FROM parole WHERE id=?",
                 (parole_id,))
    from . import paroles
    return paroles.libelle(r)


# ---------------------------------------------------------------- fiche personne
def _fusionnee_dans(con, personne):
    """Lot N13 : {id, slug, nom} de la personne qui a absorbé celle-ci, sinon None."""
    cible = personne.get("fusionnee_dans_id")
    return depot.un(con, "SELECT id, slug, nom FROM personne WHERE id=?", (cible,)) if cible else None


def fiche_personne(con, personne, historique=True):
    pid = personne["id"]
    faits = depot.tous(con, "SELECT * FROM fait_personne WHERE personne_id=? ORDER BY attribut, id", (pid,))

    def fait(f):
        return {"id": f["id"], "attribut": f["attribut"], "valeur": f["valeur"], "source": f["source"],
                "preuve": f["preuve"], "parole": _parole_ligne(con, f["parole_id"]),
                "du": p(f["valide_du"]), "au": p(f["valide_au"])}

    confs = depot.tous(con, "SELECT * FROM confiance WHERE personne_id=? ORDER BY id", (pid,))

    def conf(c):
        return {"niveau": c["niveau"], "raison": c["raison"], "source": c["source"],
                "parole": _parole_ligne(con, c["parole_id"]), "du": p(c["valide_du"]), "au": p(c["valide_au"])}

    rel = depot.tous(con, """SELECT r.*, a.nom AS de_nom, b.nom AS vers_nom FROM relation r
        JOIN personne a ON a.id=r.de_personne_id JOIN personne b ON b.id=r.vers_personne_id
        WHERE (r.de_personne_id=? OR r.vers_personne_id=?) AND r.valide_au IS NULL""", (pid, pid))
    derniere = depot.un(con, "SELECT le FROM v_derniere_interaction WHERE personne_id=?", (pid,))
    fiche = {
        "id": pid, "slug": personne["slug"], "nom": personne["nom"], "nature": personne["nature"],
        "categorie": personne["categorie"], "est_titulaire": bool(personne["est_titulaire"]),
        "archivee": bool(personne["archive_le"]),
        "fusionnee_dans": _fusionnee_dans(con, personne),
        "alias": [a["alias"] for a in depot.tous(con, "SELECT alias FROM personne_alias WHERE personne_id=? ORDER BY id", (pid,))],
        "identites": [{"id": i["id"], "systeme": i["systeme"], "compte": i["compte"], "type": i["type"],
                       "valeur": i["valeur"]} for i in depot.tous(
            con, "SELECT i.*, c.slug AS compte FROM identite i LEFT JOIN compte c ON c.id=i.compte_id "
                 "WHERE i.personne_id=? AND i.valide_au IS NULL", (pid,))],
        "faits_en_cours": [fait(f) for f in faits if f["valide_au"] is None],
        "confiance": next((conf(c) for c in reversed(confs) if c["valide_au"] is None), None),
        "relations": [{"de": r["de_nom"], "vers": r["vers_nom"], "type": r["type"], "source": r["source"]} for r in rel],
        "sujets": [{"slug": s["slug"], "libelle": s["libelle"], "role": s["role"]} for s in depot.tous(
            con, """SELECT s.slug, s.libelle, ps.role FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id
            WHERE ps.personne_id=? AND ps.valide_au IS NULL""", (pid,))],
        "notes": [{"id": n["id"], "texte": n["texte"], "auteur": n["auteur"], "du": p(n["valide_du"])} for n in depot.tous(
            con, "SELECT * FROM note WHERE objet_table='personne' AND objet_id=? AND valide_au IS NULL ORDER BY id", (pid,))],
        "derniere_interaction": p(derniere["le"]) if derniere else None,
    }
    from . import services_fusion        # visum#144 : « peut-être la même personne que… »
    peut_etre = services_fusion.suggestions_de(con, pid)
    if peut_etre:
        fiche["peut_etre"] = peut_etre
    if historique:
        fiche["faits_historique"] = [fait(f) for f in faits if f["valide_au"] is not None]
        fiche["confiance_historique"] = [conf(c) for c in confs if c["valide_au"] is not None]
    return fiche


# ---------------------------------------------------------------- personne
def personne_chercher(con, args, ctx):
    texte = args["texte"]
    if not noms.normaliser(texte):
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_search"))
    out = []
    for c in scorer_personnes(con, texte):
        if c["score"] >= SEUIL_RECHERCHE:
            c["derniere_interaction"] = p(c["derniere_interaction"])
            out.append(c)
    out.sort(key=lambda x: (-x["score"], x["nom"]))
    return {"requete": texte, "resultats": out[: args.get("limite") or 10]}


def personne_voir(con, args, ctx):
    return fiche_personne(con, resoudre_personne(con, args["ref"], ctx))


def personne_ajouter(con, args, ctx):
    nom = (args["nom"] or "").strip()
    if not noms.normaliser(nom):
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_name"))
    slug = args.get("slug") or noms.slug(nom)
    if depot.un(con, "SELECT id FROM personne WHERE slug=?", (slug,)):
        raise ErreurUsage(i18n.m("msg.services_memoire.slug_exists", slug=slug), code="deja_existant")
    for pe in depot.tous(con, "SELECT personne_id, nom FROM v_index"):
        if noms.proximite(nom, pe["nom"]) >= 0.85:
            ctx.avertir(i18n.t("msg.services_memoire.possible_duplicate", id=pe["personne_id"], nom=pe["nom"]))
    maintenant = ctx.maintenant()
    with depot.transaction(con):
        pid = depot.inserer(con, "personne", {
            "slug": slug, "nom": nom, "nature": args.get("nature") or "humain",
            "categorie": args.get("categorie")}, par=ctx.par, tracer=True)
        depot.inserer(con, "personne_alias", {
            "personne_id": pid, "alias": nom, "alias_normalise": noms.normaliser(nom), "origine": "signature"},
            par=ctx.par)
        depot.versionner(con, "confiance", {"personne_id": pid},
                         {"niveau": "a_qualifier", "raison": "nouvelle personne", "source": "suppose",  # fr-data
                          "parole_id": None}, le=maintenant, par=ctx.par)
    return {"id": pid, "slug": slug, "nom": nom}


def personne_alias(con, args, ctx):
    pe = resoudre_personne(con, args["ref"], ctx, exact=True)
    alias = (args["alias"] or "").strip()
    norm = noms.normaliser(alias)
    if not norm:
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_alias"))
    origine = args.get("origine") or "dictee"
    parole_id = _parole(con, ctx, args.get("parole"), requise=(origine == "correction_titulaire"))
    with depot.transaction(con):
        if depot.un(con, "SELECT id FROM personne_alias WHERE personne_id=? AND alias_normalise=?", (pe["id"], norm)):
            return {"personne": pe["slug"], "alias": alias, "cree": False}
        aid = depot.inserer(con, "personne_alias", {
            "personne_id": pe["id"], "alias": alias, "alias_normalise": norm, "origine": origine,
            "parole_id": parole_id}, par=ctx.par, parole_id=parole_id, tracer=True)
    autres = [x for x in depot.tous(con, "SELECT p.slug FROM personne_alias a JOIN personne p ON p.id=a.personne_id "
                                    "WHERE a.alias_normalise=? AND a.personne_id<>?", (norm, pe["id"]))]
    if autres:
        ctx.avertir(i18n.t("msg.services_memoire.alias_shared", slugs=", ".join(x["slug"] for x in autres)))
    return {"personne": pe["slug"], "alias": alias, "id": aid, "cree": True}


# Attributs de fait que le code lit (pre-flight : fonction, organisation ; lien au titulaire) : rendus sous leur nom
# anglais (`function`…), acceptés sous ce nom en entrée. Tout autre attribut est un texte libre, gardé tel quel.
ATTRIBUTS_CONNUS = ("fonction", "organisation", "entite", "lien_titulaire") + preflight_pur.ATTRIBUTS_CONSIGNE


def faits_dits_destinataire(con, personne):
    """Consignes et faits dits par le titulaire sur un destinataire (rien en base : lecture seule), voir `preflight.faits_dits`."""
    faits = depot.tous(con, "SELECT attribut, valeur, source FROM fait_personne WHERE personne_id=? AND valide_au IS NULL "
                            "AND source='dit_titulaire' ORDER BY attribut, id", (personne["id"],))
    return preflight_pur.faits_dits(faits, bool(personne["est_titulaire"]), personne.get("slug"))


def destinataires_faits_dits(con, personne_ids):
    """`[{nom, consignes, faits_dits}]` pour `proposer` : les destinataires sur qui le titulaire a dit quelque chose (les autres
    n'y figurent pas), à lire avant de rédiger."""
    sortie = []
    for pid in personne_ids:
        pe = depot.un(con, "SELECT id, slug, nom, est_titulaire FROM personne WHERE id=?", (pid,))
        dits = faits_dits_destinataire(con, pe) if pe else {}
        if dits:
            sortie.append(dict({"nom": pe["nom"]}, **dits))
    return sortie


def attribut_interne(nom):
    """`function` -> `fonction` ; un attribut libre passe tel quel (pur)."""
    return {i18n.nom_en("values", a): a for a in ATTRIBUTS_CONNUS}.get(nom, nom)


def personne_fait(con, args, ctx):
    pe = resoudre_personne(con, args["ref"], ctx, exact=True)
    args = dict(args, attribut=attribut_interne(args["attribut"]))
    source = args["source"]
    parole_id = _parole(con, ctx, args.get("parole"), requise=(source == "dit_titulaire"))
    with depot.transaction(con):
        fid, cree = depot.versionner(con, "fait_personne", {"personne_id": pe["id"], "attribut": args["attribut"]},
                                     {"valeur": args["valeur"], "source": source, "preuve": args.get("preuve"),
                                      "parole_id": parole_id}, le=ctx.maintenant(), par=ctx.par, parole_id=parole_id)
    return {"personne": pe["slug"], "fait": fid, "attribut": args["attribut"], "valeur": args["valeur"],
            "nouvelle_version": cree}


def personne_sujet_lier(con, args, ctx):
    """Relie une personne à un sujet (`personne_sujet`, versionnée, historisée) ou retire le lien (`--retirer`).
    Écriture exacte : la personne par id, slug ou nom exact ; le sujet par slug ou id."""
    pe = resoudre_personne(con, args["ref"], ctx, exact=True)
    su = trouver_sujet(con, args["sujet"])
    source = args.get("source") or "suppose"
    parole_id = _parole(con, ctx, args.get("parole"), requise=(source == "dit_titulaire"))
    with depot.transaction(con):
        courant = depot.un(con, "SELECT * FROM personne_sujet WHERE personne_id=? AND sujet_id=? AND valide_au IS NULL "
                                "ORDER BY id DESC LIMIT 1", (pe["id"], su["id"]))
        if args.get("retirer"):
            if courant is None:
                return {"personne": pe["slug"], "sujet": su["slug"], "retire": False,
                        "raison": i18n.t("msg.services_memoire.no_current_link")}
            depot.clore(con, "personne_sujet", courant["id"], ctx.maintenant())
            depot.historiser(con, "personne_sujet", courant["id"], "retire", "en cours", "retiré", ctx.par, parole_id)  # fr-data
            return {"personne": pe["slug"], "sujet": su["slug"], "retire": True}
        lid, cree = depot.versionner(con, "personne_sujet", {"personne_id": pe["id"], "sujet_id": su["id"]},
                                     {"role": args.get("role"), "source": source}, le=ctx.maintenant(), par=ctx.par,
                                     parole_id=parole_id)
    return {"personne": pe["slug"], "sujet": su["slug"], "role": args.get("role"), "source": source,
            "id": lid, "cree": cree}


def personne_nature(con, args, ctx):
    """Nature d'une personne (humain, machine, liste) : lue par le filtre des réveils `message_entrant` (colonne
    `personne.nature`, pas un fait). Écriture exacte seulement : un automate mal classé coûte un réveil ou en rate un."""
    pe = resoudre_personne(con, args["ref"], ctx, exact=True)
    if pe["est_titulaire"]:
        raise ErreurUsage(i18n.t("msg.services_memoire.owner_not_reclassifiable"))
    with depot.transaction(con):
        champs = depot.modifier(con, "personne", pe["id"], {"nature": args["nature"]}, par=ctx.par)
    return {"personne": pe["id"], "slug": pe["slug"], "nature": args["nature"], "change": bool(champs)}


def personne_confiance(con, args, ctx):
    pe = resoudre_personne(con, args["ref"], ctx, exact=True)
    parole_id = _parole(con, ctx, args.get("parole"))
    with depot.transaction(con):
        cid, cree = depot.versionner(con, "confiance", {"personne_id": pe["id"]},
                                     {"niveau": args["niveau"], "raison": args.get("raison"),
                                      "source": "dit_titulaire" if parole_id else "suppose", "parole_id": parole_id},
                                     le=ctx.maintenant(), par=ctx.par, parole_id=parole_id)
    return {"personne": pe["slug"], "confiance": args["niveau"], "id": cid, "nouvelle_version": cree}


# ---------------------------------------------------------------- dossier
ETATS_DOSSIER = ("ouvert", "attente_titulaire", "attente_tiers", "clos", "abandonne")


def resume_dossier(d):
    return {"id": d["id"], "titre": d["titre"], "etat": d["etat"], "echeance": p(d["echeance"]),
            "ne_jamais_relancer": bool(d["ne_jamais_relancer"]), "ouvert_le": p(d["ouvert_le"]),
            "clos_le": p(d["clos_le"])}


def fiche_dossier(con, d):
    did = d["id"]
    out = resume_dossier(d)
    sujet = depot.un(con, "SELECT slug, libelle, perimetre FROM sujet WHERE id=?", (d["sujet_id"],)) if d["sujet_id"] else None
    out["sujet"] = sujet
    out["etats"] = [{"etat": e["etat"], "le": p(e["le"]), "par": e["par"], "raison": e["raison"]}
                    for e in depot.tous(con, "SELECT * FROM dossier_etat WHERE dossier_id=? ORDER BY id", (did,))]
    out["personnes"] = depot.tous(con, """SELECT pe.id, pe.slug, pe.nom, dp.role FROM dossier_personne dp
        JOIN personne pe ON pe.id=dp.personne_id WHERE dp.dossier_id=?""", (did,))
    out["liens"] = [{"id": l["id"], "systeme": l["systeme"], "type": l["type"], "valeur": l["valeur"], "libelle": l["libelle"]}
                    for l in depot.tous(con, "SELECT * FROM lien WHERE objet_table='dossier' AND objet_id=?", (did,))]
    out["messages"] = [{"id": m["id"], "recu_paris": p(m["recu_le"]), "auteur": m["auteur_nom"], "objet": m["objet"],
                        "statut": m["statut"]} for m in depot.tous(
        con, "SELECT * FROM message WHERE dossier_id=? ORDER BY recu_le DESC LIMIT 10", (did,))]
    out["notes"] = [{"texte": n["texte"], "auteur": n["auteur"], "du": p(n["valide_du"])} for n in depot.tous(
        con, "SELECT * FROM note WHERE objet_table='dossier' AND objet_id=? AND valide_au IS NULL", (did,))]
    return out


def attente_titulaire_jours(ctx):
    """`[case] waiting_owner_days` (visum#28): working days before a case waiting for the owner is due (5)."""
    conf = getattr(ctx, "conf", None)
    try:
        jours = int(conf.get("case", "waiting_owner_days")) if conf is not None else dossiers_mod.ATTENTE_TITULAIRE_JOURS
    except Exception:
        jours = dossiers_mod.ATTENTE_TITULAIRE_JOURS
    return jours if jours > 0 else dossiers_mod.ATTENTE_TITULAIRE_JOURS


def _rafale_de(con, message_id):
    """Ids a case opened from this message attaches (visum#28): the message and the open burst of its conversation."""
    m = trouver(con, "message", message_id)
    conversation = depot.tous(con, "SELECT id, recu_le, statut, emetteur, de_titulaire, dossier_id FROM message "
                                   "WHERE canal_id=?", (m["canal_id"],))
    actifs = [r["id"] for r in depot.tous(con, "SELECT id FROM dossier WHERE etat IN ('ouvert','attente_titulaire',"
                                               "'attente_tiers')")]
    return dossiers_mod.rafale(conversation, m["id"], actifs)


def dossier_ouvrir(con, args, ctx):
    titre = (args["titre"] or "").strip()
    if not titre:
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_title"))
    sujet = trouver_sujet(con, args["sujet"]) if args.get("sujet") else None
    personnes = [resoudre_personne(con, r, ctx) for r in (args.get("personne") or [])]
    etat = args.get("etat") or "ouvert"
    maintenant = ctx.maintenant()
    echeance = parse_instant(args["echeance"]) if args.get("echeance") else None
    if echeance is None and etat == "attente_titulaire":
        echeance = dossiers_mod.echeance_attente_titulaire(maintenant, attente_titulaire_jours(ctx))
    rattaches = _rafale_de(con, args["depuis_message"]) if args.get("depuis_message") else []
    with depot.transaction(con):
        did = depot.inserer(con, "dossier", {
            "titre": titre, "sujet_id": sujet["id"] if sujet else None, "etat": etat, "echeance": echeance,
            "ne_jamais_relancer": 1 if args.get("ne_jamais_relancer") else 0, "ouvert_le": maintenant},
            par=ctx.par, tracer=True)
        depot.ajouter_etat(con, "dossier_etat", "dossier_id", did, etat, par=ctx.par, raison="ouverture", le=maintenant)  # fr-data
        for pe in personnes:
            depot.inserer(con, "dossier_personne", {"dossier_id": did, "personne_id": pe["id"]})
        for mid in rattaches:           # visum#28: the open burst of the conversation joins the case
            depot.modifier(con, "message", mid, {"dossier_id": did}, par=ctx.par)
    sortie = {"id": did, "titre": titre, "etat": etat}
    if echeance:
        sortie["echeance_paris"] = p(echeance)
    if args.get("depuis_message"):
        sortie["rattaches"] = rattaches
    return sortie


def dossier_voir(con, args, ctx):
    return fiche_dossier(con, trouver(con, "dossier", args["id"]))


def dossier_etat(con, args, ctx):
    """Change a case's state (visum#28): waiting for the owner sets a deadline (`--deadline`, else
    `[case] waiting_owner_days` working days); closing or abandoning closes its open messages (`case_closed #ID`).
    `--dry-run`: the same plan, nothing written."""
    d = trouver(con, "dossier", args["id"])
    etat = args["etat"]
    a_sec = bool(args.get("a_sec"))
    parole_id = None if a_sec else _parole(con, ctx, args.get("parole"))
    maintenant = ctx.maintenant()
    echeance = parse_instant(args["echeance"]) if args.get("echeance") else None
    if echeance is None and etat == "attente_titulaire" and d["etat"] != etat:
        echeance = dossiers_mod.echeance_attente_titulaire(maintenant, attente_titulaire_jours(ctx))
    a_clore = []
    if etat in dossiers_mod.FERMES:
        a_clore = dossiers_mod.a_clore(depot.tous(con, "SELECT id, recu_le, statut FROM message WHERE dossier_id=?",
                                                  (d["id"],)))
    sortie = {"id": d["id"], "avant": d["etat"], "etat": etat}
    if echeance:
        sortie["echeance_paris"] = p(echeance)
    if etat in dossiers_mod.FERMES:
        sortie["messages_clos"] = a_clore
        sortie["raison_messages"] = dossiers_mod.raison_dossier_clos(d["id"])
    if a_sec:
        sortie["a_sec"] = True
        return sortie
    with depot.transaction(con):
        if d["etat"] != etat:
            depot.ajouter_etat(con, "dossier_etat", "dossier_id", d["id"], etat, par=ctx.par,
                               raison=args.get("raison"), parole_id=parole_id, le=maintenant)
            depot.modifier(con, "dossier", d["id"], {"clos_le": maintenant if etat in ("clos", "abandonne") else None},
                           par=ctx.par, parole_id=parole_id)
        if echeance:
            depot.modifier(con, "dossier", d["id"], {"echeance": echeance}, par=ctx.par, parole_id=parole_id)
        for mid in a_clore:             # visum#28: the case's open messages close with it
            depot.ajouter_etat(con, "message_statut", "message_id", mid, "clos", par=ctx.par,
                               raison=dossiers_mod.raison_dossier_clos(d["id"]), parole_id=parole_id, le=maintenant)
    return sortie


def dossier_lister(con, args, ctx):
    cond, params = [], []
    if args.get("etat"):
        cond.append("etat=?")
        params.append(args["etat"])
    elif not args.get("tous"):
        cond.append("etat NOT IN ('clos','abandonne')")
    ou = "WHERE " + " AND ".join(cond) if cond else ""
    lignes = depot.tous(con, "SELECT * FROM dossier %s ORDER BY COALESCE(echeance,'9999'), id LIMIT ?" % ou,
                        params + [coupure.limite_sql(args, 50)])
    return {"dossiers": [resume_dossier(d) for d in lignes], **coupure.signaler(con, ctx, len(lignes), "dossier " + ou, params)}


def _lier(con, ctx, table, ident, args):
    systeme, type_ = exiger_systeme_lien(args["systeme"]), args.get("type")
    with depot.transaction(con):
        return depot.lier(con, table, ident, systeme, cle_lien(systeme, type_), args["valeur"], args.get("libelle"))


def dossier_lier(con, args, ctx):
    d = trouver(con, "dossier", args["id"])
    lid = _lier(con, ctx, "dossier", d["id"], args)
    return {"dossier": d["id"], "lien": lid, "systeme": args["systeme"], "valeur": args["valeur"]}


def dossier_delier(con, args, ctx):
    """Remove one link from a case (owner's approval required; logged in `historique`)."""
    l = depot.un(con, "SELECT * FROM lien WHERE id=?", (int(args["id"]),))
    if l is None:
        raise ErreurUsage(i18n.t("msg.services_memoire.link_not_found", id=args["id"]), code="introuvable")
    if l["objet_table"] != "dossier":
        raise ErreurUsage(
            i18n.t("msg.services_memoire.link_not_case", id=l["id"], objet="%s:%s" % (l["objet_table"], l["objet_id"]))
        )
    parole_id = _parole(con, ctx, args.get("parole"), requise=True)
    avant = "%s:%s:%s" % (l["systeme"], l["type"], l["valeur"])
    with depot.transaction(con):
        depot.delier(con, l["id"], par=ctx.par, parole_id=parole_id, avant=avant)
    return {
        "dossier": l["objet_id"],
        "lien": l["id"],
        "systeme": l["systeme"],
        "type": l["type"],
        "valeur": l["valeur"],
        "retire": True,
    }


# ---------------------------------------------------------------- journal, leçons, notes, décisions
TYPES_JOURNAL = ("interaction", "correction", "lecon", "operation", "audit")
CATEGORIES_LECON = ("outil", "tri", "ton", "fuseau", "verification", "pattern")


def journal_ajouter(con, args, ctx):
    titre = (args["titre"] or "").strip()
    if not titre:
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_title"))
    pe = resoudre_personne(con, args["personne"], ctx) if args.get("personne") else None
    doss = trouver(con, "dossier", args["dossier"]) if args.get("dossier") else None
    suj = trouver_sujet(con, args["sujet"]) if args.get("sujet") else None
    msg = trouver(con, "message", args["message"]) if args.get("message") else None
    parole_id = _parole(con, ctx, args.get("parole"))
    le = parse_instant(args["le"]) if args.get("le") else ctx.maintenant()
    with depot.transaction(con):
        jid = depot.inserer(con, "journal", {
            "le": le, "type": args.get("type") or "operation", "titre": titre, "texte": args.get("texte"),
            "personne_id": pe["id"] if pe else None, "dossier_id": doss["id"] if doss else None,
            "sujet_id": suj["id"] if suj else None, "message_id": msg["id"] if msg else None,
            "parole_id": parole_id, "ticket": args.get("ticket")}, par=ctx.par)
    return {"id": jid, "le": p(le)}


def journal_lister(con, args, ctx, signaler=True):
    cond, params = [], []
    if args.get("personne"):
        pe = resoudre_personne(con, args["personne"], ctx)
        cond.append("(j.personne_id=? OR j.id IN (SELECT journal_id FROM journal_personne WHERE personne_id=?))")
        params += [pe["id"], pe["id"]]
    if args.get("dossier"):
        cond.append("j.dossier_id=?")
        params.append(int(args["dossier"]))
    if args.get("type"):
        cond.append("j.type=?")
        params.append(args["type"])
    ou = "WHERE " + " AND ".join(cond) if cond else ""
    lignes = depot.tous(con, "SELECT j.* FROM journal j %s ORDER BY j.le DESC, j.id DESC LIMIT ?" % ou,
                        params + [coupure.limite_sql(args, 20)])
    sortie = {"entrees": [{"id": j["id"], "le": p(j["le"]), "type": j["type"], "titre": j["titre"], "texte": j["texte"],
                           "ticket": j["ticket"], "personne_id": j["personne_id"], "dossier_id": j["dossier_id"]}
                          for j in lignes]}
    if signaler:
        sortie.update(coupure.signaler(con, ctx, len(lignes), "journal j " + ou, params))
    return sortie


def lecon_ajouter(con, args, ctx):
    texte = (args["texte"] or "").strip()
    if not texte:
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_text"))
    parole_id = _parole(con, ctx, args.get("parole"))
    if args.get("journal"):
        trouver(con, "journal", args["journal"])
    with depot.transaction(con):
        lid = depot.inserer(con, "lecon", {
            "texte": texte, "categorie": args.get("categorie") or "pattern",
            "journal_id": int(args["journal"]) if args.get("journal") else None, "parole_id": parole_id}, par=ctx.par)
    return {"id": lid}


def lecon_ecarter(con, args, ctx):
    """Mark an active lesson as obsolete (nothing is deleted: statut='obsolete', obsolete_le + historique)."""
    l = depot.un(con, "SELECT * FROM lecon WHERE id=?", (int(args["id"]),))
    if l is None:
        raise ErreurUsage(i18n.t("msg.services_memoire.lesson_not_found", id=args["id"]), code="introuvable")
    if l["statut"] != "active" or l["obsolete_le"] is not None:
        raise ErreurUsage(i18n.t("msg.services_memoire.lesson_already_obsolete", id=l["id"]), code="etat_conflit")
    remp_id = int(args["remplacee_par"]) if args.get("remplacee_par") is not None else None
    if remp_id is not None:
        if remp_id == l["id"]:
            raise ErreurUsage(i18n.t("msg.services_memoire.lesson_self_replace", id=l["id"]))
        remp = depot.un(con, "SELECT * FROM lecon WHERE id=?", (remp_id,))
        if remp is None:
            raise ErreurUsage(i18n.t("msg.services_memoire.lesson_not_found", id=remp_id), code="introuvable")
        if remp["statut"] != "active" or remp["obsolete_le"] is not None:
            raise ErreurUsage(i18n.t("msg.services_memoire.lesson_already_obsolete", id=remp_id), code="etat_conflit")
    maintenant = ctx.maintenant()
    detail = ("lecon:%d" % remp_id) if remp_id is not None else "obsolete"
    with depot.transaction(con):
        depot.modifier(con, "lecon", l["id"], {"statut": "obsolete", "obsolete_le": maintenant})
        depot.historiser(con, "lecon", l["id"], "obsolete", "active", detail, ctx.par)
    out = {"id": l["id"], "statut": "obsolete", "obsolete_le": p(maintenant)}
    if remp_id is not None:
        out["remplacee_par_id"] = remp_id
    return out


def _remplacements_lecons(con, ids):
    """Map obsolete lesson id -> replacement lesson id from historique (`apres='lecon:<id>'`)."""
    if not ids:
        return {}
    marques = ",".join("?" for _ in ids)
    lignes = depot.tous(
        con,
        "SELECT ligne_id, apres FROM historique WHERE table_nom='lecon' AND champ='obsolete' "
        "AND ligne_id IN (%s) ORDER BY id ASC" % marques,
        list(ids),
    )
    out = {}
    for r in lignes:
        apres = r.get("apres") or ""
        if apres.startswith("lecon:") and apres[6:].isdigit():
            out[r["ligne_id"]] = int(apres[6:])
    return out


def lecon_lister(con, args, ctx):
    cond, params = [], []
    toutes = bool(args.get("toutes"))
    if not toutes:
        cond.append("statut='active'")
    if args.get("categorie"):
        cond.append("categorie=?")
        params.append(args["categorie"])
    ou = "WHERE " + " AND ".join(cond) if cond else ""
    lignes = depot.tous(con, "SELECT * FROM lecon %s ORDER BY id DESC LIMIT ?" % ou,
                        params + [coupure.limite_sql(args, None)])
    remps = _remplacements_lecons(con, [l["id"] for l in lignes if l["statut"] == "obsolete"]) if toutes else {}
    out = []
    for l in lignes:
        item = {"id": l["id"], "categorie": l["categorie"], "texte": l["texte"], "statut": l["statut"],
                "le": p(l["cree_le"])}
        if toutes:
            item["obsolete_le"] = p(l["obsolete_le"]) if l["obsolete_le"] else None
            item["remplacee_par_id"] = remps.get(l["id"])
        out.append(item)
    return {"lecons": out, **coupure.signaler(con, ctx, len(lignes), "lecon " + ou, params)}


def note_ajouter(con, args, ctx):
    table, ident = parse_portee(args["sur"])
    trouver(con, table, ident)
    texte = (args["texte"] or "").strip()
    if not texte:
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_text"))
    auteur = args.get("auteur") or "assistant"
    parole_id = _parole(con, ctx, args.get("parole"), requise=(auteur == "titulaire"))
    with depot.transaction(con):
        nid = depot.inserer(con, "note", {
            "objet_table": table, "objet_id": ident, "texte": texte, "auteur": auteur, "source": args.get("source"),
            "parole_id": parole_id, "valide_du": ctx.maintenant()}, par=ctx.par, parole_id=parole_id)
    return {"id": nid, "sur": "%s:%d" % (table, ident)}


def note_lister(con, args, ctx):
    ou, p = ["1=1"], []
    if args.get("sur"):
        table, ident = parse_portee(args["sur"])
        ou.append("objet_table=? AND objet_id=?")
        p += [table, ident]
    if not args.get("tous"):
        ou.append("valide_au IS NULL")
    lignes = depot.tous(con, "SELECT id, objet_table, objet_id, texte, auteur, source, valide_du, valide_au "
                             "FROM note WHERE %s ORDER BY id DESC LIMIT ?" % " AND ".join(ou),
                        p + [coupure.limite_sql(args, 30)])
    info = coupure.signaler(con, ctx, len(lignes), "note WHERE " + " AND ".join(ou), p)
    for x in lignes:
        x["texte"] = apercu(x["texte"], 300)
        x["valide_du"], x["valide_au"] = temps.heure_locale(x["valide_du"]), (temps.heure_locale(x["valide_au"]) if x["valide_au"] else None)
    return {"notes": lignes, **info}


def note_retirer(con, args, ctx):
    """Ferme une note (rien n'est effacé : valide_au + historique). La parole du titulaire est exigée : une note
    est un savoir de la base, la retirer est une correction."""
    n = depot.un(con, "SELECT * FROM note WHERE id=?", (args["id"],))
    if n is None:
        raise ErreurUsage(i18n.t("msg.services_memoire.note_not_found", id=args["id"]), code="introuvable")
    if n["valide_au"] is not None:
        return {"id": n["id"], "deja_retiree": True}
    parole_id = _parole(con, ctx, args.get("parole"), requise=True)
    with depot.transaction(con):
        depot.clore(con, "note", n["id"], ctx.maintenant())
        depot.historiser(con, "note", n["id"], "retiree", "en cours",
                         "retirée : %s" % (args.get("raison") or "(sans raison)"), ctx.par, parole_id)  # fr-data
    return {"id": n["id"], "sur": "%s:%d" % (n["objet_table"], n["objet_id"]), "retiree": True}


def decision_noter(con, args, ctx):
    texte = (args["texte"] or "").strip()
    if not texte:
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_text"))
    table = ident = None
    if args.get("portee"):
        table, ident = parse_portee(args["portee"])
        trouver(con, table, ident)
    parole_id = _parole(con, ctx, args.get("parole"), requise=True)
    ancienne = None
    if args.get("remplace") is not None:
        ancienne = depot.un(con, "SELECT * FROM decision WHERE id=?", (int(args["remplace"]),))
        if ancienne is None:
            raise ErreurUsage(i18n.t("msg.services_memoire.decision_not_found", id=args["remplace"]), code="introuvable")
        if ancienne["valide_au"] is not None:
            raise ErreurUsage(i18n.t("msg.services_memoire.decision_already_closed", id=ancienne["id"]), code="etat_conflit")
    ligne = depot.un(con, "SELECT dite_le FROM parole WHERE id=?", (parole_id,)) or {}
    maintenant = ctx.maintenant()
    with depot.transaction(con):
        if ancienne is not None:
            depot.clore(con, "decision", ancienne["id"], maintenant)
        did = depot.inserer(con, "decision", {
            "texte": texte, "categorie": args.get("categorie") or "conduite", "portee_table": table,
            "portee_id": ident, "parole_id": parole_id, "ticket": args.get("ticket"),
            "dite_le": ligne.get("dite_le") or maintenant, "valide_du": maintenant,
            "remplace_id": ancienne["id"] if ancienne is not None else None},
            par=ctx.par, parole_id=parole_id, tracer=True)
        if ancienne is not None:
            depot.historiser(con, "decision", ancienne["id"], "remplacee", "en cours",
                             "remplacée par decision:%d" % did, ctx.par, parole_id)  # fr-data
    out = {"id": did, "parole": _parole_ligne(con, parole_id)}
    if ancienne is not None:
        out["remplace_id"] = ancienne["id"]
    return out


def lignes_decisions(con, filtres=None, toutes=False):
    """Décisions en cours (ou historique complet si `toutes=True`) ; `filtres` : liste de (table, id)."""
    sql = "SELECT * FROM decision %s ORDER BY id DESC" % ("" if toutes else "WHERE valide_au IS NULL")
    lignes = depot.tous(con, sql)
    if filtres is not None:
        permis = set(filtres)
        lignes = [d for d in lignes if d["portee_table"] is None or (d["portee_table"], d["portee_id"]) in permis]
    out = []
    for d in lignes:
        item = {"id": d["id"], "texte": d["texte"], "categorie": d["categorie"],
                "portee": ("%s:%s" % (d["portee_table"], d["portee_id"])) if d["portee_table"] else None,
                "dite_le": p(d["dite_le"]), "parole": _parole_ligne(con, d["parole_id"]), "ticket": d["ticket"]}
        if toutes:
            item["valide_au"] = p(d["valide_au"]) if d["valide_au"] else None
            item["remplace_id"] = d["remplace_id"]
        out.append(item)
    return out


def decision_lister(con, args, ctx):
    filtres = None
    if args.get("portee"):
        filtres = [parse_portee(args["portee"])]
    return {"decisions": lignes_decisions(con, filtres, toutes=bool(args.get("toutes")))}


# ---------------------------------------------------------------- repères de versions (visum#19)
def _nom_attribut_historique(attribut):
    """Public key name for a person fact attribute in `history` (known attributes in English, free ones as-is)."""
    return i18n.nom_en("values", attribut) if attribut in ATTRIBUTS_CONNUS else attribut


def historique_personnes(con, personne_ids, attributs=None):
    """Thin SQL read: {personne_id: {field: marker}} for trust and facts with >= 3 versions (`remplace_id`).
    `attributs`: fact attributes to include (e.g. ('fonction', 'organisation')); None = every fact of the person."""
    ids = sorted({int(i) for i in (personne_ids or ()) if i is not None})
    if not ids:
        return {}
    marques = ",".join("?" for _ in ids)
    out = {}

    confs = depot.tous(
        con,
        "SELECT id, personne_id, niveau, valide_au, remplace_id FROM confiance "
        "WHERE personne_id IN (%s) ORDER BY id DESC" % marques,
        ids,
    )
    confs_par_pers = {}
    for r in confs:
        confs_par_pers.setdefault(r["personne_id"], []).append(r)
    for pid, rows in confs_par_pers.items():
        cur = next((r for r in rows if r["valide_au"] is None), None)
        if cur is None or cur["remplace_id"] is None:
            continue
        par_id = {r["id"]: r for r in rows}
        chaine = versions.chaine_remplace(cur["id"], par_id, lambda r: i18n.nom_en("values", r["niveau"]))
        m = versions.marqueur(chaine)
        if m:
            out.setdefault(pid, {})["trust"] = m

    if attributs is None:
        faits = depot.tous(
            con,
            "SELECT id, personne_id, attribut, valeur, valide_au, remplace_id FROM fait_personne "
            "WHERE personne_id IN (%s) ORDER BY id DESC" % marques,
            ids,
        )
    else:
        attrs = list(attributs)
        if not attrs:
            return out
        faits = depot.tous(
            con,
            "SELECT id, personne_id, attribut, valeur, valide_au, remplace_id FROM fait_personne "
            "WHERE personne_id IN (%s) AND attribut IN (%s) ORDER BY id DESC"
            % (marques, ",".join("?" for _ in attrs)),
            ids + attrs,
        )
    faits_par_pers = {}
    for r in faits:
        faits_par_pers.setdefault(r["personne_id"], []).append(r)
    ordre_base = ("fonction", "organisation")
    for pid, rows in faits_par_pers.items():
        par_id = {r["id"]: r for r in rows}
        courants = {}
        for r in rows:
            if r["valide_au"] is None and r["attribut"] not in courants:
                courants[r["attribut"]] = r
        cles = sorted(courants, key=lambda a: (0, ordre_base.index(a)) if a in ordre_base else (1, a))
        for attr in cles:
            cur = courants[attr]
            if cur["remplace_id"] is None:
                continue
            chaine = versions.chaine_remplace(cur["id"], par_id, lambda r: r["valeur"])
            m = versions.marqueur(chaine)
            if m:
                out.setdefault(pid, {})[_nom_attribut_historique(attr)] = m
    return out


def historique_decisions(con, decision_ids):
    """Thin SQL read: {decision_id: marker} for decisions with >= 3 versions (`remplace_id`)."""
    ids = [int(i) for i in (decision_ids or ()) if i is not None]
    if not ids:
        return {}
    rows = depot.tous(con, "SELECT id, texte, remplace_id FROM decision")
    par_id = {r["id"]: r for r in rows}
    out = {}
    for did in ids:
        cur = par_id.get(did)
        if cur is None or cur["remplace_id"] is None:
            continue
        m = versions.marqueur(versions.chaine_remplace(did, par_id, lambda r: r["texte"]))
        if m:
            out[did] = m
    return out


def historique_lecons(con, lecon_ids):
    """Thin SQL read: {lecon_id: marker} for lessons with >= 3 versions (inverted links in `historique`)."""
    ids = [int(i) for i in (lecon_ids or ()) if i is not None]
    if not ids:
        return {}
    liens = depot.tous(
        con,
        "SELECT ligne_id, apres FROM historique WHERE table_nom='lecon' AND champ='obsolete' "
        "AND apres LIKE 'lecon:%' ORDER BY id ASC",
    )
    if not liens:
        return {}
    preds = versions.predecesseurs_lecons(liens)
    if not any(lid in preds for lid in ids):
        return {}
    textes = {r["id"]: r["texte"] for r in depot.tous(con, "SELECT id, texte FROM lecon")}
    out = {}
    for lid in ids:
        if lid not in preds:
            continue
        m = versions.marqueur(versions.chaine_lecon(lid, textes, preds))
        if m:
            out[lid] = m
    return out


def historique_style(con, ligne_ids):
    """Thin SQL read: one-line marker for a resolved style's contributing rows with >= 3 versions (`remplace_id`)."""
    ids = [int(i) for i in (ligne_ids or ()) if i is not None]
    if not ids:
        return None
    rows = depot.tous(
        con,
        "SELECT id, tutoiement, registre, longueur, emojis, ouverture, cloture, langue, notes, statut, remplace_id "
        "FROM style_titulaire",
    )
    par_id = {r["id"]: r for r in rows}
    marqueurs = []
    for lid in ids:
        cur = par_id.get(lid)
        if cur is None or cur["remplace_id"] is None:
            continue
        m = versions.marqueur(versions.chaine_remplace(lid, par_id, versions.resume_style))
        if m:
            marqueurs.append((lid, m))
    return versions.marqueur_style(marqueurs)


# ---------------------------------------------------------------- liens, sujets
def lien_chercher(con, args, ctx):
    systeme, valeur = exiger_systeme_lien(args["systeme"]), (args["valeur"] or "").strip()
    if not valeur:
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_value"))
    liens = depot.tous(con, "SELECT * FROM lien WHERE systeme=? AND (valeur=? OR valeur LIKE ? ESCAPE '\\') ORDER BY id",
                       (systeme, valeur, "%" + valeur.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_") + "%"))
    out = []
    for l in liens:
        out.append({"lien": l["id"], "valeur": l["valeur"], "type": l["type"], "libelle": l["libelle"],
                    "objet": "%s:%s" % (l["objet_table"], l["objet_id"]),
                    "objet_libelle": libelle_objet(con, l["objet_table"], l["objet_id"])})
    complements = {}
    for l in liens:
        if l["objet_table"] == "dossier":
            complements.setdefault("messages", []).extend(
                {"id": m["id"], "recu_paris": p(m["recu_le"]), "objet": m["objet"], "statut": m["statut"]}
                for m in depot.tous(con, "SELECT id, recu_le, objet, statut FROM message WHERE dossier_id=? ORDER BY recu_le DESC LIMIT 10",
                                    (l["objet_id"],)))
            complements.setdefault("journal", []).extend(
                {"id": j["id"], "le": p(j["le"]), "titre": j["titre"]}
                for j in depot.tous(con, "SELECT id, le, titre FROM journal WHERE dossier_id=? ORDER BY le DESC LIMIT 10",
                                    (l["objet_id"],)))
    if systeme == "tracker" or any(l["type"] == "ticket" for l in liens):
        complements.setdefault("journal", []).extend(
            {"id": j["id"], "le": p(j["le"]), "titre": j["titre"]}
            for j in depot.tous(con, "SELECT id, le, titre FROM journal WHERE ticket=? ORDER BY le DESC LIMIT 10", (valeur,)))
    return {"systeme": systeme, "valeur": valeur, "liens": out, **complements}


def sujet_lister(con, args, ctx):
    cond, params = [], []
    if args.get("perimetre"):
        cond.append("s.perimetre=?")
        params.append(args["perimetre"])
    lignes = depot.tous(con, """SELECT s.*, d.nom AS depot_nom FROM sujet s LEFT JOIN depot d ON d.id=s.depot_id %s
        ORDER BY s.slug""" % ("WHERE " + " AND ".join(cond) if cond else ""), params)
    return {"sujets": [{"id": s["id"], "slug": s["slug"], "libelle": s["libelle"], "perimetre": s["perimetre"],
                        "depot": s["depot_nom"], "projet_tracker": s["projet_tracker"], "mots_cles": s["mots_cles"]}
                       for s in lignes]}


def sujet_poser(con, args, ctx):
    slug = noms.slug(args["slug"])
    if not slug:
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_slug"))
    depot_id = None
    if args.get("depot"):
        d = depot.un(con, "SELECT id FROM depot WHERE nom=?", (args["depot"],))
        if d is None:
            raise ErreurUsage(i18n.t("msg.services_memoire.unknown_repo", depot=args["depot"]), code="introuvable")
        depot_id = d["id"]
    champs = {k: v for k, v in (("libelle", args.get("libelle")), ("perimetre", args.get("perimetre")),
                                ("projet_tracker", args.get("projet")), ("mots_cles", args.get("mots_cles")),
                                ("depot_id", depot_id)) if v is not None}
    existant = depot.un(con, "SELECT * FROM sujet WHERE slug=?", (slug,))
    with depot.transaction(con):
        if existant:
            changes = depot.modifier(con, "sujet", existant["id"], champs, par=ctx.par) if champs else []
            return {"id": existant["id"], "slug": slug, "cree": False, "modifies": changes}
        if not champs.get("libelle"):
            raise ErreurUsage(i18n.t("msg.services_memoire.caption_required"))
        sid = depot.inserer(con, "sujet", dict(champs, slug=slug), par=ctx.par, tracer=True)
    return {"id": sid, "slug": slug, "cree": True}


# ---------------------------------------------------------------- registre des commandes
_PAROLE = ("--parole", {"help": "the owner's approval: where and when they said yes"})
_LIMITE = ("--limite", {"type": int, "default": 20})

COMMANDES = [
    {"nom": "personne chercher", "aide": "fuzzy search (names, aliases, phonetics)",
     "args": [("texte", {"help": "name, alias or dictated fragment"}), ("--limite", {"type": int, "default": 10})],
     "fn": personne_chercher},
    {"nom": "personne voir", "aide": "full profile: facts (current and history), trust, relations, notes",
     "args": [("ref", {"help": "id or slug"})], "fn": personne_voir},
    {"nom": "personne ajouter", "aide": "create a person (trust level: unverified)",
     "args": [("nom", {}), ("--slug", {}), ("--nature", {"choices": ("humain", "machine", "liste")}),
              ("--categorie", {})], "fn": personne_ajouter},
    {"nom": "personne alias", "aide": "add an alias (dictation, owner correction...)",
     "args": [("ref", {}), ("alias", {}),
              ("--origine", {"choices": ("dictee", "annuaire", "signature", "correction_titulaire", "import")}), _PAROLE],
     "fn": personne_alias},
    {"nom": "personne fait", "aide": "new version of a fact (stated_by_owner requires a verified approval)",
     "args": [("ref", {}), ("--attribut", {"required": True}), ("--valeur", {"required": True}),
              ("--source", {"required": True, "choices": SOURCES_FAIT}), ("--preuve", {}), _PAROLE],
     "fn": personne_fait},
    {"nom": "personne sujet", "aide": "link a person to a topic (or --retirer); versioned",
     "args": [("ref", {}), ("sujet", {"help": "topic slug or id"}), ("--role", {}),
              ("--source", {"choices": SOURCES_FAIT, "default": "suppose"}), ("--retirer", {"action": "store_true"}),
              _PAROLE], "fn": personne_sujet_lier},
    {"nom": "personne nature", "aide": "person nature (human|machine|list): read by the wake-up filter; an automated sender = machine",
     "args": [("ref", {}), ("--nature", {"required": True, "choices": ("humain", "machine", "liste")})],
     "fn": personne_nature},
    {"nom": "personne confiance", "aide": "set trust level (new version)",
     "args": [("ref", {}), ("--niveau", {"required": True, "choices": ("a_qualifier", "moyenne", "haute")}),
              ("--raison", {"required": True}), _PAROLE], "fn": personne_confiance},
    {"nom": "note lister", "aide": "active notes (--tous: include retired notes)",
     "args": [("--sur", {"help": "table:id (e.g. person:27)"}), ("--tous", {"action": "store_true"}),
              ("--limite", {"type": int, "default": 30})], "fn": note_lister},
    {"nom": "note retirer", "aide": "retire a false or outdated note (owner's verified word required; nothing is deleted)",
     "args": [("id", {"type": int}), ("--raison", {}), _PAROLE], "fn": note_retirer},
    {"nom": "dossier ouvrir", "aide": "open a new folder (--from-message: with the open burst of its conversation)",
     "args": [("titre", {}), ("--sujet", {"help": "slug or id"}), ("--echeance", {"help": "YYYY-MM-DD or ISO"}),
              ("--personne", {"action": "append", "help": "id or slug, repeatable"}),
              ("--depuis-message", {"help": "message id: attach it and the open burst of its conversation"}),
              ("--etat", {"choices": dossiers_mod.ACTIFS, "default": "ouvert"}),
              ("--ne-jamais-relancer", {"action": "store_true"})], "fn": dossier_ouvrir},
    {"nom": "dossier voir", "aide": "folder details, status history, people, links, recent messages",
     "args": [("id", {})], "fn": dossier_voir},
    {"nom": "dossier etat", "aide": "change a case's status (status log)",
     "args": [("id", {}), ("--etat", {"required": True, "choices": ETATS_DOSSIER}), ("--raison", {}),
              ("--echeance", {"help": "YYYY-MM-DD or ISO"}), ("--a-sec", {"action": "store_true"}), _PAROLE],
     "fn": dossier_etat},
    {"nom": "dossier lister", "aide": "open cases (or --tous / --etat)",
     "args": [("--etat", {"choices": ETATS_DOSSIER}), ("--tous", {"action": "store_true"}),
              ("--limite", {"type": int, "default": 50})], "fn": dossier_lister},
    {"nom": "dossier lier", "aide": "link a folder to an external object (issue tracker ticket, control channel...)",
     "args": [("id", {}), ("systeme", {"help": "|".join(systemes_lien())}), ("valeur", {}), ("--type", {}),
              ("--libelle", {})], "fn": dossier_lier},
    {"nom": "dossier delier", "aide": "remove a link from a case (owner's approval required)",
     "args": [("id", {"type": int, "help": "link id (from case show or link search)"}),
              ("--parole", {"required": True, "help": "the owner's approval: where and when they said yes"})],
     "fn": dossier_delier},
    {"nom": "journal ajouter", "aide": "add an entry to the log",
     "args": [("titre", {}), ("--type", {"choices": TYPES_JOURNAL}), ("--texte", {}), ("--personne", {}),
              ("--dossier", {}), ("--sujet", {}), ("--message", {}), ("--ticket", {}), ("--le", {"help": "YYYY-MM-DD or ISO"}),
              _PAROLE], "fn": journal_ajouter},
    {"nom": "journal lister", "aide": "recent log entries",
     "args": [("--personne", {}), ("--dossier", {}), ("--type", {"choices": TYPES_JOURNAL}), _LIMITE],
     "fn": journal_lister},
    {"nom": "lecon ajouter", "aide": "save a lesson learned",
     "args": [("texte", {}), ("--categorie", {"choices": CATEGORIES_LECON}), ("--journal", {}), _PAROLE],
     "fn": lecon_ajouter},
    {"nom": "lecon lister", "aide": "active lessons (--toutes: include obsolete ones)",
     "args": [("--categorie", {"choices": CATEGORIES_LECON}), ("--toutes", {"action": "store_true"}),
              ("--limite", {"type": int, "help": "at most N lessons (default: all)"})], "fn": lecon_lister},
    {"nom": "lecon ecarter", "aide": "retire an active lesson (mark it obsolete)",
     "args": [("id", {"type": int}), ("--remplacee-par", {"type": int, "help": "id of the active lesson replacing this one"})],
     "fn": lecon_ecarter},
    {"nom": "note ajouter", "aide": "add a note on a person, folder, topic, message, or channel",
     "args": [("sur", {"help": "<table>:<id>, e.g. person:3"}), ("texte", {}),
              ("--auteur", {"choices": ("assistant", "titulaire")}), ("--source", {}), _PAROLE], "fn": note_ajouter},
    {"nom": "decision noter", "aide": "log a decision from the owner (owner's approval required)",
     "args": [("texte", {}), ("--categorie", {"choices": ("conduite", "organisation", "outil", "relation")}),
              ("--portee", {"help": "<table>:<id>"}), ("--ticket", {}),
              ("--remplace", {"type": int, "help": "id of the active decision this one supersedes"}),
              ("--parole", {"required": True, "help": "the owner's approval: where and when they said yes"})],
     "fn": decision_noter},
    {"nom": "decision lister", "aide": "current decisions (--toutes: include superseded ones)",
     "args": [("--portee", {"help": "<table>:<id>: the ones of this scope plus the general ones"}),
              ("--toutes", {"action": "store_true"})],
     "fn": decision_lister},
    {"nom": "lien chercher", "aide": "find everything linked to an external object (e.g. tracker PROJECT-42)",
     "args": [("systeme", {"help": "|".join(systemes_lien())}), ("valeur", {})], "fn": lien_chercher},
    {"nom": "sujet lister", "aide": "known topics and their scope",
     "args": [("--perimetre", {"choices": ("assistant", "agent_de_projet", "titulaire_seul", "ne_pas_traiter")})],
     "fn": sujet_lister},
    {"nom": "sujet poser", "aide": "create or update a topic",
     "args": [("slug", {}), ("--libelle", {}),
              ("--perimetre", {"choices": ("assistant", "agent_de_projet", "titulaire_seul", "ne_pas_traiter")}),
              ("--depot", {"help": "repository name"}), ("--projet", {"help": "tracker project"}),
              ("--mots-cles", {})], "fn": sujet_poser},
]
