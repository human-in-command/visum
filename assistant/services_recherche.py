"""Recherche sémantique locale (lot N15) : `recherche "<texte>"`, `recherche indexer`, `recherche etat`,
`recherche installer`.

INDICATIF : la recherche ne décide rien et ne bloque jamais. Les vecteurs (table `embedding`, migration 13) sont calculés par
un processus enfant éphémère (voir embeddings.py), à la fin de chaque passe de collecte (`indexer`, budget borné) ou à la
main. Une donnée écrite par la CLI (rule ajouter, note ajouter, personne fait…) est reprise à la passe
suivante (hash du texte indexé) : pas de hook synchrone. Les règles pures vivent dans noyau/recherche.py.
"""
import json
import os
import re
import time

from . import embeddings as emb, i18n, services_collecte
from .erreurs import ErreurUsage
from .noyau import depot, recherche as rch, rule, temps
from .noyau import emetteur as em
from .services_memoire import apercu, p

DELAI_REPRISE_S = 15 * 60          # après un échec du moteur, la collecte n'insiste pas avant ce délai
EXTRAIT = 200
AVANT_MASQUE = 2000                # caractères de la source masqués avant la troncature de l'extrait (un secret coupé ne fuit pas)
CANDIDATS = 60                     # taille de chaque classement avant fusion


def extrait(texte, n=EXTRAIT):
    """Extrait affiché : les secrets reconnaissables sont masqués AVANT la troncature (le texte complet reste lisible à la source)."""
    return apercu(rch.masquer_secrets((texte or "")[:AVANT_MASQUE]), n)


def ids_automates(con):
    """Ids des messages dont l'auteur est une personne de nature `machine` ou `liste`, ou dont le nom ou l'adresse correspond au
    motif d'automate de regles.est_automate (noreply, notification, newsletter…)."""
    from .noyau import regles
    sortie = set()
    for r in con.execute("""SELECT m.id, m.auteur_nom, m.auteur_mail, pe.nature FROM message m
            LEFT JOIN personne pe ON pe.id=m.auteur_personne_id"""):
        if r["nature"] in ("machine", "liste") or regles.est_automate(r["auteur_nom"], r["auteur_mail"]):
            sortie.add(r["id"])
    return sortie


def ids_personnes_automates(con):
    """Ids des personnes de nature `machine` ou `liste` : leurs fiches sont déclassées comme leurs messages."""
    return {r[0] for r in con.execute("SELECT id FROM personne WHERE nature IN ('machine','liste')")}


# ====================================================================== documents
def _faits(con, personne_id):
    return [(r["attribut"], r["valeur"]) for r in depot.tous(
        con, "SELECT attribut, valeur FROM fait_personne WHERE personne_id=? AND valide_au IS NULL ORDER BY attribut, id",
        (personne_id,))]


def documents(con, types=None, seulement_notes=False):
    """Tous les documents indexables (liste de dicts {table, id, texte, hash}), non-messages d'abord, messages du plus
    récent au plus ancien. `seulement_notes` : les seuls messages des canaux de type `notes`."""
    types = set(types or rch.TYPES)
    docs = []

    def ajouter(d):
        if d:
            docs.append(d)
    if "personne" in types and not seulement_notes:
        v = {r["personne_id"]: r for r in depot.tous(con, "SELECT personne_id, fonction, organisation, confiance FROM v_index")}
        par = {k: {} for k in ("notes", "sujets", "rels", "faits", "alias", "groupes", "dossiers")}
        for r in depot.tous(con, "SELECT objet_id, texte FROM note WHERE objet_table='personne' AND valide_au IS NULL ORDER BY id"):
            par["notes"].setdefault(r["objet_id"], []).append(r["texte"])
        for r in depot.tous(con, """SELECT ps.personne_id, s.libelle, s.slug, ps.role FROM personne_sujet ps
                JOIN sujet s ON s.id=ps.sujet_id WHERE ps.valide_au IS NULL ORDER BY ps.personne_id, ps.id"""):
            par["sujets"].setdefault(r["personne_id"], []).append((r["libelle"], r["slug"], r["role"]))
        for r in depot.tous(con, """SELECT r.de_personne_id, r.vers_personne_id, r.type, a.nom AS de_nom, b.nom AS vers_nom
                FROM relation r JOIN personne a ON a.id=r.de_personne_id JOIN personne b ON b.id=r.vers_personne_id
                WHERE r.valide_au IS NULL ORDER BY r.id"""):
            par["rels"].setdefault(r["de_personne_id"], []).append(rch.texte_relation(r["type"], r["vers_nom"], True))
            par["rels"].setdefault(r["vers_personne_id"], []).append(rch.texte_relation(r["type"], r["de_nom"], False))
        for r in depot.tous(con, """SELECT personne_id, attribut, valeur FROM fait_personne WHERE valide_au IS NULL
                ORDER BY personne_id, id"""):
            par["faits"].setdefault(r["personne_id"], []).append((r["attribut"], r["valeur"]))
        for r in depot.tous(con, "SELECT personne_id, alias FROM personne_alias ORDER BY personne_id, id"):
            par["alias"].setdefault(r["personne_id"], []).append(r["alias"])
        for r in depot.tous(con, """SELECT gm.personne_id, g.nom FROM groupe_membre gm JOIN groupe g ON g.id=gm.groupe_id
                WHERE gm.valide_au IS NULL ORDER BY gm.personne_id, gm.id"""):
            par["groupes"].setdefault(r["personne_id"], []).append(r["nom"])
        for r in depot.tous(con, """SELECT dp.personne_id, d.titre FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id
                WHERE d.etat NOT IN ('clos','abandonne') ORDER BY dp.personne_id, d.id"""):
            par["dossiers"].setdefault(r["personne_id"], []).append(r["titre"])
        for r in depot.tous(con, "SELECT id, nom, nature FROM personne WHERE archive_le IS NULL AND fusionnee_dans_id IS NULL ORDER BY id"):
            x, i = v.get(r["id"]) or {}, r["id"]
            ajouter(rch.doc_personne({"id": i, "nom": r["nom"], "nature": r["nature"], "alias": par["alias"].get(i),
                                      "fonction": x.get("fonction"), "organisation": x.get("organisation"),
                                      "faits": par["faits"].get(i), "notes": par["notes"].get(i), "sujets": par["sujets"].get(i),
                                      "relations": par["rels"].get(i), "groupes": par["groupes"].get(i),
                                      "dossiers": par["dossiers"].get(i), "confiance": x.get("confiance")}))
    if "sujet" in types and not seulement_notes:
        for r in depot.tous(con, "SELECT id, libelle, mots_cles FROM sujet ORDER BY id"):
            ajouter(rch.doc_sujet(r))
    if "dossier" in types and not seulement_notes:
        for r in depot.tous(con, "SELECT d.id, d.titre, s.libelle AS sujet_libelle FROM dossier d LEFT JOIN sujet s ON s.id=d.sujet_id ORDER BY d.id"):
            ajouter(rch.doc_dossier(r))
    if "rule" in types and not seulement_notes:
        for r in depot.tous(con, "SELECT id, texte FROM rule WHERE retiree_le IS NULL AND (fin_le IS NULL OR fin_le>?) "
                                "ORDER BY id", (depot.maintenant(),)):
            ajouter(rch.doc_rule(r))
    if "note" in types and not seulement_notes:
        for r in depot.tous(con, "SELECT id, texte FROM note WHERE valide_au IS NULL ORDER BY id"):
            ajouter(rch.doc_note(r))
    if "evenement" in types and not seulement_notes:
        for r in depot.tous(con, "SELECT id, sujet, organisateur_nom FROM evenement WHERE annule=0 ORDER BY id"):
            ajouter(rch.doc_evenement(r))
    if "message" in types:
        filtre = " JOIN canal c ON c.id=m.canal_id WHERE c.type='notes'" if seulement_notes else ""
        for r in con.execute("SELECT m.id, m.objet, m.corps_texte FROM message m%s ORDER BY m.recu_le DESC, m.id DESC" % filtre):
            ajouter(rch.doc_message(r))
    return docs


def _existants(con, modele, tables=None):
    sql, params = "SELECT objet_table, objet_id, hash_texte FROM embedding WHERE modele=?", [modele]
    if tables:
        sql += " AND objet_table IN (%s)" % ",".join("?" * len(tables))
        params += list(tables)
    return {(r["objet_table"], r["objet_id"]): r["hash_texte"] for r in con.execute(sql, params)}


# ====================================================================== état
def _poser_etat(con, cle, valeur, now):
    con.execute("INSERT INTO embedding_etat (cle, valeur, maj_le) VALUES (?,?,?) ON CONFLICT(cle) DO UPDATE SET "
                "valeur=excluded.valeur, maj_le=excluded.maj_le", (cle, json.dumps(valeur, ensure_ascii=False), now))


def _lire_etat(con, cle):
    r = depot.un(con, "SELECT valeur, maj_le FROM embedding_etat WHERE cle=?", (cle,))
    return (json.loads(r["valeur"]), r["maj_le"]) if r else (None, None)


def compter(con, reglages):
    """Documents / indexés / en attente par type (lecture pure)."""
    docs = documents(con)
    existants = _existants(con, reglages.modele)
    a_faire, comptes, orphelins = rch.plan_indexation(docs, existants)
    par_type = {}
    for d in docs:
        t = par_type.setdefault(d["table"], {"documents": 0, "indexes": 0, "en_attente": 0})
        t["documents"] += 1
    for d in a_faire:
        par_type[d["table"]]["en_attente"] += 1
    for t in par_type.values():
        t["indexes"] = t["documents"] - t["en_attente"]
    return {"par_type": par_type, "documents": len(docs), "indexes": len(docs) - len(a_faire),
            "en_attente": len(a_faire), "modifies": comptes["modifie"], "orphelins": len(orphelins)}


# ====================================================================== indexation
def indexer(con, reglages, budget_s=None, lot=None, tout=False, a_sec=False, seulement_notes=False, moteur=None,
            horloge=time.monotonic, dormir=time.sleep, maintenant=None, forcer=False):
    """Indexe les documents nouveaux ou modifiés, par lots, dans le budget. NE LÈVE JAMAIS à cause du moteur : un moteur
    absent ou en échec reporte l'indexation (rapport `reporte` + raison). `budget_s` None avec `tout` : sans limite.
    `moteur` : fabrique (reglages) -> Moteur, injectable."""
    maintenant = maintenant or depot.maintenant()
    debut = horloge()
    lot = lot or reglages.lot
    rapport = {"modele": reglages.modele, "indexes_cette_passe": 0, "reporte": False, "raison": None}
    if not reglages.actif and not forcer:
        return dict(rapport, reporte=True, raison=i18n.t("msg.services_recherche.disabled"))
    if budget_s is not None and budget_s <= 0 and not a_sec:
        return dict(rapport, raison=i18n.t("msg.services_recherche.zero_budget"))
    echec, quand = _lire_etat(con, "dernier_echec")
    if echec and not forcer and not a_sec and quand and \
            (temps.analyser(maintenant) - temps.analyser(quand)).total_seconds() < DELAI_REPRISE_S:
        return dict(rapport, reporte=True, raison=i18n.t("msg.services_recherche.recent_failure",
                                                             detail=echec.get("raison", "")[:120]))
    docs = documents(con, seulement_notes=seulement_notes)
    existants = _existants(con, reglages.modele, ["message"] if seulement_notes else None)
    a_faire, comptes, orphelins = rch.plan_indexation(docs, existants)
    rapport.update({"documents": len(docs), "nouveaux": comptes["nouveau"], "modifies": comptes["modifie"],
                    "inchanges": comptes["inchange"], "orphelins": len(orphelins), "en_attente_avant": len(a_faire)})
    if a_sec:
        return dict(rapport, a_sec=True)
    if orphelins and not seulement_notes:
        with depot.transaction(con):
            con.executemany("DELETE FROM embedding WHERE modele=? AND objet_table=? AND objet_id=?",
                            [(reglages.modele, t, i) for t, i in orphelins])
    if not a_faire:
        return rapport
    fabrique = moteur or (lambda r: emb.Moteur(r))
    fait = 0
    try:
        with fabrique(reglages) as m:
            for morceau in rch.decouper_lots(a_faire, lot):
                if rch.budget_restant(budget_s, horloge() - debut) <= 0:
                    break
                vecs = m.embarquer([d["texte"] for d in morceau], "document")
                with depot.transaction(con):
                    for d, v in zip(morceau, vecs):
                        con.execute("""INSERT INTO embedding (objet_table, objet_id, modele, dim, hash_texte, vecteur, maj_le)
                            VALUES (?,?,?,?,?,?,?) ON CONFLICT(objet_table, objet_id, modele) DO UPDATE SET dim=excluded.dim,
                            hash_texte=excluded.hash_texte, vecteur=excluded.vecteur, maj_le=excluded.maj_le""",
                                    (d["table"], d["id"], reglages.modele, len(v), d["hash"], rch.vers_octets(v), maintenant))
                fait += len(morceau)
                if reglages.pause_ms:
                    dormir(reglages.pause_ms / 1000.0)
            rapport["rss_ko"] = getattr(getattr(m, "proc", None), "rss_ko", lambda: None)()
    except emb.ErreurMoteur as e:
        rapport.update(reporte=True, raison=str(e)[:300])
        try:
            if isinstance(e, emb.NonInstalle):
                _poser_etat(con, "non_installe", {"raison": str(e)[:300]}, maintenant)
            else:
                _poser_etat(con, "dernier_echec", {"raison": str(e)[:300]}, maintenant)
        except Exception:                                                   # noqa: BLE001 : l'état ne bloque rien
            pass
    else:
        con.execute("DELETE FROM embedding_etat WHERE cle IN ('dernier_echec','non_installe')")
    duree = horloge() - debut
    rapport.update(indexes_cette_passe=fait, duree_s=round(duree, 2), debit_par_s=round(fait / duree, 2) if duree > 0 and fait else None,
                   en_attente_apres=len(a_faire) - fait)
    if fait:
        _poser_etat(con, "dernier_lot", {"le": maintenant, "documents": fait, "duree_s": rapport["duree_s"],
                                         "debit_par_s": rapport["debit_par_s"], "en_attente_apres": rapport["en_attente_apres"]},
                    maintenant)
    return rapport


def indexer_fin_de_passe(con, ctx, dans_creneau, seulement_notes, restant_s, **kw):
    """Appelée par la collecte après le commit du lot. Ne lève jamais."""
    try:
        r = emb.Reglages(ctx.conf)
        budget = rch.budget_passe(dans_creneau, seulement_notes, r.budget_passe_s, restant_s)
        if budget <= 0:
            return {"saute": True}
        return indexer(con, r, budget_s=budget, seulement_notes=seulement_notes and not dans_creneau, **kw)
    except Exception as e:                                                  # noqa: BLE001 : la collecte n'échoue jamais pour ça
        return {"reporte": True, "raison": "%s: %s" % (type(e).__name__, str(e)[:200])}


# ====================================================================== requête
def _ensemble_filtre(con, types, depuis, personne_id):
    """Ensembles d'ids autorisés par table quand un filtre est donné ({table: set(ids)}), sinon {}."""
    if not depuis and personne_id is None:
        return {}
    ok = {}
    if "message" in types:
        cond, par = [], []
        if depuis:
            cond.append("m.recu_le>=?")
            par.append(depuis)
        if personne_id is not None:
            cond.append("""(m.auteur_personne_id=? OR m.id IN (SELECT message_id FROM message_destinataire WHERE personne_id=?)
                OR m.canal_id IN (SELECT canal_id FROM canal_membre WHERE personne_id=?))""")
            par += [personne_id] * 3
        ok["message"] = {r[0] for r in con.execute("SELECT m.id FROM message m WHERE " + " AND ".join(cond), par)}
    sans_date = {}
    if personne_id is not None:
        sans_date["personne"] = "SELECT id FROM personne WHERE id=%d"
        sans_date["note"] = "SELECT id FROM note WHERE objet_table='personne' AND objet_id=%d"
        sans_date["rule"] = "SELECT rule_id FROM rule_target WHERE personne_id=%d"
        sans_date["dossier"] = "SELECT dossier_id FROM dossier_personne WHERE personne_id=%d"
        sans_date["sujet"] = "SELECT sujet_id FROM personne_sujet WHERE personne_id=%d AND valide_au IS NULL"
    for t in types:
        if t == "message":
            continue
        if depuis and t in ("personne", "sujet"):
            ok[t] = set()                      # pas de date : exclus quand on filtre par date
        elif t in sans_date:
            ok[t] = {r[0] for r in con.execute(sans_date[t] % personne_id)}
        elif personne_id is not None or depuis:
            ok[t] = set()
    return ok


def _lexical(con, texte, filtre_ids, automates=frozenset()):
    q = rch.requete_lexicale(texte)
    if not q:
        return []
    try:
        ids = [r[0] for r in con.execute("""SELECT message_fts.rowid FROM message_fts WHERE message_fts MATCH ?
            ORDER BY bm25(message_fts) LIMIT ?""", (q, CANDIDATS * 3))]
    except Exception:                                                       # noqa: BLE001 : requête FTS5 invalide => pas de lexical
        return []
    if filtre_ids is not None:
        ids = [i for i in ids if i in filtre_ids]
    cles = rch.deprioriser([("message", i) for i in ids], {("message", i) for i in automates})
    return cles[:CANDIDATS]


def _lexical_fiches(con, texte, types, ok, exclure):
    """Classement lexical (mots de la requête dans le texte indexé) des fiches : personnes, sujets, dossiers, règles,
    notes, événements. Le texte d'une fiche est long et le petit modèle dilue un mot unique (« famille ») : les mots exacts
    compensent. Pas d'index : ces documents sont peu nombreux."""
    mots = rch.mots_utiles(texte)
    if not mots or not types:
        return []
    docs = [((d["table"], d["id"]), d["texte"]) for d in documents(con, types=types)
            if (d["table"], d["id"]) not in exclure and (not ok or d["id"] in ok.get(d["table"], ()))]
    return rch.classer_lexical(mots, docs, CANDIDATS)


def _meta(con, table, oid):
    """Métadonnées d'un résultat : date, personne liée, canal, émetteur, extrait (≤ 200 caractères), lien."""
    if table == "message":
        m = depot.un(con, """SELECT m.*, c.titre AS canal_titre, c.type AS canal_type FROM message m JOIN canal c ON c.id=m.canal_id
            WHERE m.id=?""", (oid,))
        if not m:
            return None
        pers = m["auteur_nom"]
        return {"date": p(m["recu_le"]), "personne": pers, "personne_id": m["auteur_personne_id"],
                "canal": m["canal_titre"], "canal_type": m["canal_type"], "emetteur": m["emetteur"],
                "agent": m["emetteur"] in em.DE_AGENT, "extrait": extrait(m["corps_texte"] or m["objet"]),
                "lien": "message show %d" % oid, "_m": m}
    if table == "personne":
        r = depot.un(con, "SELECT * FROM v_index WHERE personne_id=?", (oid,))
        if not r:
            return None
        return {"date": p(r["derniere_interaction"]), "personne": r["nom"], "personne_id": oid,
                "extrait": extrait(" · ".join(x for x in (r["nom"], r["fonction"], r["organisation"]) if x)),
                "lien": "person show %d" % oid}
    if table == "sujet":
        r = depot.un(con, "SELECT * FROM sujet WHERE id=?", (oid,))
        return r and {"date": p(r["cree_le"]), "extrait": extrait(r["libelle"]), "lien": "topic list (slug %s)" % r["slug"]}
    if table == "dossier":
        r = depot.un(con, "SELECT * FROM dossier WHERE id=?", (oid,))
        return r and {"date": p(r["cree_le"]), "extrait": extrait("%s (%s)" % (r["titre"], r["etat"])),
                      "lien": "case show %d" % oid}
    if table in ("rule", "note"):
        r = depot.un(con, "SELECT * FROM %s WHERE id=?" % table, (oid,))
        if not r or (table == "rule" and not rule.active(r, depot.maintenant())):      # no longer in force
            return None
        meta = {"date": p(r["cree_le"]), "extrait": extrait(r["texte"]), "lien": "rule show %d" % oid}
        if table == "note":
            meta["lien"] = "note list --on %s:%d" % (r["objet_table"], r["objet_id"])
            if r["objet_table"] == "personne":
                x = depot.un(con, "SELECT nom FROM personne WHERE id=?", (r["objet_id"],))
                meta.update(personne=x["nom"] if x else None, personne_id=r["objet_id"])
        else:
            x = depot.tous(con, "SELECT p.id, p.nom FROM rule_target t JOIN personne p ON p.id=t.personne_id "
                                "WHERE t.rule_id=?", (oid,))
            if len(x) == 1:
                meta.update(personne=x[0]["nom"], personne_id=x[0]["id"])
        return meta
    if table == "evenement":
        r = depot.un(con, "SELECT * FROM evenement WHERE id=?", (oid,))
        return r and {"date": p(r["debut"]), "personne": r["organisateur_nom"],
                      "extrait": extrait(r["sujet"]), "lien": "agenda list"}
    return None


def _interlocuteurs(con, meta):
    """Personnes à créditer pour un message : l'auteur s'il est tiers, sinon l'autre membre d'un 1-à-1."""
    m = meta["_m"]
    if m["emetteur"] == "autrui" and m["auteur_personne_id"]:
        return [(m["auteur_personne_id"], m["auteur_nom"])]
    if meta["canal_type"] == "chat_1a1":
        return [(r["personne_id"], r["nom"]) for r in depot.tous(
            con, """SELECT cm.personne_id, pe.nom FROM canal_membre cm JOIN personne pe ON pe.id=cm.personne_id
            WHERE cm.canal_id=? AND pe.est_titulaire=0 AND pe.archive_le IS NULL""", (m["canal_id"],))]
    return []


def chercher(con, reglages, texte, types=None, limite=10, depuis=None, personne_id=None, exclure=(), moteur=None,
             timeout_s=None, avec_automates=False, repli_lexical=False):
    """Recherche hybride. Rend {resultats, personnes, ...}. Lève emb.ErreurMoteur si le moteur est absent (l'appelant décide),
    sauf `repli_lexical` : la recherche par mots exacts répond seule, marquée `semantique: indisponible`.
    exclure : ensemble de (table, id) retirés des résultats. Les messages d'automates (voir ids_automates) sont DÉCLASSÉS
    (cosinus × 0,5 avant le tri, rang lexical après les autres) sauf `avec_automates` ; le résultat porte alors `automate`."""
    types = [t for t in (types or rch.TYPES_REQUETE) if t in rch.TYPES_REQUETE]
    if not types:
        raise ErreurUsage(i18n.t("msg.services_recherche.no_valid_type", types=", ".join(rch.TYPES_REQUETE)))
    if not rch.nettoyer(texte):
        raise ErreurUsage(i18n.t("msg.services_recherche.empty_query"))
    t0 = time.monotonic()
    q, panne = None, None
    try:
        n = depot.un(con, "SELECT COUNT(*) AS n FROM embedding WHERE modele=?", (reglages.modele,))["n"]
        if n == 0:
            raise emb.ErreurMoteur(i18n.m("msg.services_recherche.empty_index"))
        fabrique = moteur or (lambda r: emb.Moteur(r))
        with fabrique(reglages) as m:
            q = m.embarquer([texte[:rch.MAX_CHARS]], "requete")[0]
    except emb.ErreurMoteur as e:
        if not repli_lexical:
            raise
        panne = str(e)       # partie sémantique indisponible : la recherche par mots exacts (FTS5) répond seule
    t_requete = time.monotonic() - t0
    ok = _ensemble_filtre(con, set(types), depuis, personne_id)
    marques = ",".join("?" * len(types))
    lignes = [] if q is None else con.execute(
        "SELECT objet_table, objet_id, vecteur FROM embedding WHERE modele=? AND objet_table IN (%s)" % marques,
        [reglages.modele] + types)
    t1 = time.monotonic()
    auto = set() if avec_automates or "message" not in types else ids_automates(con)
    facteur = (lambda cle: rch.FACTEUR_AUTOMATE if cle[0] == "message" and cle[1] in auto else 1.0) if auto else None
    cands = [((r[0], r[1]), r[2]) for r in lignes if (not ok or r[1] in ok.get(r[0], ())) and (r[0], r[1]) not in exclure]
    # deux classements sémantiques : les messages (très nombreux, courts, cosinus plus hauts) et les fiches (personnes, sujets,
    # dossiers, règles, notes, événements), fusionnés ensuite : sinon la meilleure fiche est noyée sous les messages.
    sem_msg = rch.classer(q, (c for c in cands if c[0][0] == "message"), CANDIDATS, facteur)
    pauto = set() if avec_automates or "personne" not in types else ids_personnes_automates(con)
    facteur_f = (lambda cle: rch.FACTEUR_AUTOMATE if cle[0] == "personne" and cle[1] in pauto else 1.0) if pauto else None
    sem_fiches = rch.classer(q, (c for c in cands if c[0][0] != "message"), CANDIDATS, facteur_f)
    t_cos = time.monotonic() - t1
    sem_cles = [c for _, c in sem_msg]
    fiches_cles = [c for _, c in sem_fiches]
    scores = {c: (s / facteur(c) if facteur else s) for s, c in sem_msg}      # score affiché : cosinus brut
    scores.update({c: (s / facteur_f(c) if facteur_f else s) for s, c in sem_fiches})
    lex = _lexical(con, texte, ok.get("message") if ok else None, auto) if "message" in types else []
    lex = [c for c in lex if c not in exclure]
    lex_fiches = _lexical_fiches(con, texte, set(types) - {"message"}, ok, exclure)
    if pauto:
        lex_fiches = rch.deprioriser(lex_fiches, {("personne", i) for i in pauto})
    fusion = fusion_classements(sem_cles, fiches_cles, lex, lex_fiches)
    lex = lex + lex_fiches                                    # « lexical » : trouvé par les mots exacts (message ou fiche)
    resultats, personnes = [], {}
    for cle, rrf in fusion:
        if len(resultats) >= max(1, limite):
            break
        meta = _meta(con, cle[0], cle[1])
        if not meta:
            continue
        if cle not in scores and q is None:
            scores[cle] = None
        elif cle not in scores:           # trouvé seulement par le lexical : son cosinus quand même
            r = depot.un(con, "SELECT vecteur FROM embedding WHERE modele=? AND objet_table=? AND objet_id=?",
                         (reglages.modele, cle[0], cle[1]))
            scores[cle] = rch.produit_scalaire(q, rch.depuis_octets(r["vecteur"])) if r else None
        sortie = {"type": cle[0], "id": cle[1], "score": round(scores[cle], 4) if scores[cle] is not None else None,
                  "rrf": round(rrf, 5), "lexical": cle in lex}
        if (cle[0] == "message" and cle[1] in auto) or (cle[0] == "personne" and cle[1] in pauto):
            sortie["automate"] = True
        for k in ("date", "personne", "personne_id", "canal", "emetteur", "agent", "extrait", "lien"):
            if meta.get(k) is not None:
                sortie[k] = meta[k]
        resultats.append(sortie)
        if cle[0] == "message":
            for pid, nom in _interlocuteurs(con, meta):
                e = personnes.setdefault(pid, {"personne_id": pid, "nom": nom, "messages": 0, "meilleur_score": 0})
                e["messages"] += 1
                e["meilleur_score"] = max(e["meilleur_score"], sortie["score"] or 0)
        elif cle[0] == "personne":
            e = personnes.setdefault(cle[1], {"personne_id": cle[1], "nom": meta["personne"], "messages": 0, "meilleur_score": 0})
            e["fiche"] = True
            e["meilleur_score"] = max(e["meilleur_score"], sortie["score"] or 0)
    sortie = {"requete_chars": len(texte), "types": types, "resultats": resultats,
              "personnes": sorted(personnes.values(), key=lambda e: (-e["messages"], -e["meilleur_score"]))[:10],
              "mesures": {"candidats_classes": len(scores), "demarrage_et_embedding_requete_s": round(t_requete, 2),
                          "classement_s": round(t_cos, 2), "automates_declasses": len(auto)},
              "indicatif": True}
    return marquer_semantique(sortie, panne)


def fusion_classements(sem_messages, sem_fiches, lex_messages, lex_fiches):
    """Fusion RRF des classements (pur). Un classement vide (partie sémantique indisponible) ne compte pas : les
    classements lexicaux répondent seuls, dans leur ordre."""
    return rch.fusion_rrf([c for c in (sem_messages, sem_fiches, lex_messages, lex_fiches) if c])


def marquer_semantique(sortie, panne):
    """`semantique` : `disponible`, ou `indisponible` avec sa raison quand seule la recherche par mots exacts a répondu
    (pur)."""
    marque = {"semantique": "disponible" if panne is None else "indisponible"}
    if panne is not None:
        marque["raison_semantique"] = panne
    return {**sortie, **marque}


# ====================================================================== commandes
def _parse_depuis(texte):
    if not texte:
        return None
    m = re.fullmatch(r"(\d{1,2})/(\d{1,2})(?:/(\d{4}))?", texte.strip())
    if m:
        from datetime import datetime
        an = int(m.group(3)) if m.group(3) else temps.vers_local(depot.maintenant()).year
        try:
            return temps.vers_utc_iso(temps.localiser(datetime(an, int(m.group(2)), int(m.group(1)))))
        except ValueError:
            pass
    from .services_memoire import parse_instant
    return parse_instant(texte, 0)


def cmd_recherche(con, args, ctx):
    mots = args.get("texte") or []
    sous_commandes = {"index": cmd_indexer, "state": cmd_etat, "install": cmd_installer}
    if len(mots) == 1 and mots[0] in sous_commandes:
        return sous_commandes[mots[0]](con, args, ctx)
    texte = " ".join(mots).strip()
    if not texte:
        raise ErreurUsage(i18n.m("msg.services_recherche.usage"))
    r = emb.Reglages(ctx.conf)
    types = [t.strip() for t in args["types"].split(",")] if args.get("types") else None
    if types:
        types = ["rule" if t == "regle" else t for t in types]      # the table keeps the English name
        mauvais = [t for t in types if t not in rch.TYPES_REQUETE]
        if mauvais:
            raise ErreurUsage(i18n.t("msg.services_recherche.unknown_types", types=", ".join(mauvais),
                                         allowed=",".join(rch.TYPES_REQUETE)))
    pid = None
    if args.get("personne"):
        from .services_memoire import resoudre_personne
        pid = resoudre_personne(con, args["personne"], ctx)["id"]
    exclure = set()
    if any(args.get(k) for k in ("espace", "categorie", "compte", "outil")):
        from . import services_echanges as se_
        canaux_ok = se_._canaux_par_filtres(con, args) or set()
        exclure |= {("message", r["id"]) for r in depot.tous(con, "SELECT id, canal_id FROM message")
                    if r["canal_id"] not in canaux_ok}
        exclure |= {("evenement", r["id"]) for r in depot.tous(con, "SELECT id, canal_id FROM evenement")
                    if r["canal_id"] not in canaux_ok}
    depuis = _parse_depuis(args.get("depuis"))
    res = chercher(con, r, texte, types, int(args.get("limite") or 10), depuis, pid,
                   exclure=exclure, avec_automates=bool(args.get("avec_automates")), repli_lexical=True)
    if res.get("semantique") == "indisponible":
        ctx.avertir(i18n.t("msg.services_recherche.lexical_only", raison=res.get("raison_semantique")))
    from . import services_echos         # visum#69 : marquer les échos, signaler une lecture partielle
    echos_de = services_echos.originaux_par_ids(
        con, [x["id"] for x in res.get("resultats") or () if x.get("type") == "message"])
    for x in res.get("resultats") or ():
        if x.get("type") == "message" and echos_de.get(x["id"]):
            x["echo_de"] = echos_de[x["id"]]
    if pid and exclure:
        from . import services_echanges as se_
        from .services_memoire import resoudre_personne
        pe = resoudre_personne(con, args["personne"], ctx)
        tous = se_.selection(con, pe, depuis)
        ligne = services_echos.indice(con, tous, [m for m in tous if ("message", m["id"]) not in exclure], pe)
        if ligne:
            res["lecture_partielle"] = ligne
    if not types or "message" in types:
        couv = services_collecte.bloc_couverture(con, ctx, depuis_utc=depuis, filtres=args)
        if couv:
            res["couverture"] = couv
    return res


def cmd_indexer(con, args, ctx):
    r = emb.Reglages(ctx.conf)
    budget = args.get("budget_secondes")
    if budget is None and not args.get("tout"):
        budget = r.budget_passe_s
    return indexer(con, r, budget_s=budget, tout=bool(args.get("tout")), a_sec=bool(args.get("a_sec")), forcer=True,
                   maintenant=ctx.maintenant())


def cmd_etat(con, args, ctx):
    from . import recherche_installation as inst
    r = emb.Reglages(ctx.conf)
    c = compter(con, r)
    lot, quand = _lire_etat(con, "dernier_lot")
    echec, q_echec = _lire_etat(con, "dernier_echec")
    taille = depot.un(con, "SELECT COALESCE(SUM(LENGTH(vecteur)),0) AS o, COUNT(*) AS n FROM embedding WHERE modele=?", (r.modele,))
    sortie = {"installation": inst.etat_installation(r), "modele": r.modele, "documents": c["documents"],
              "indexes": c["indexes"], "en_attente": c["en_attente"], "modifies_a_reindexer": c["modifies"],
              "orphelins": c["orphelins"], "par_type": c["par_type"], "octets_vecteurs": taille["o"],
              "dernier_lot": dict(lot, le_paris=p(lot["le"])) if lot else None}
    if echec:
        sortie["dernier_echec"] = dict(echec, le_paris=p(q_echec))
    return sortie


def cmd_installer(con, args, ctx):
    from . import recherche_installation as inst
    return inst.installer(emb.Reglages(ctx.conf), a_sec=bool(args.get("a_sec")), forcer=bool(args.get("forcer")))


def ligne_etat(con, ctx):
    """Une ligne d'état de l'index pour `accueil` (lecture pure, sans moteur)."""
    try:
        r = emb.Reglages(ctx.conf)
        manque = emb.verifier_installation(r)
        c = compter(con, r)
        if manque:
            return i18n.m("msg.services_recherche.status_not_installed")
        _, quand = _lire_etat(con, "dernier_lot")
        return i18n.t("msg.services_recherche.status", indexed=c["indexes"], documents=c["documents"],
                      pending=c["en_attente"], model=r.modele,
                      last=i18n.t("msg.services_recherche.status_last_batch", when=p(quand)) if quand else "")
    except Exception as e:                                                  # noqa: BLE001
        return i18n.t("msg.services_recherche.status_unreadable", detail=type(e).__name__)


COMMANDES = [
    {"nom": "recherche",
     "aide": "INDICATIVE local semantic search (messages, people, topics, cases, rules, notes) fused with "
             "lexical search: `search \"<query>\"`, `search index`, `search state`, `search install`",
     "args": [("texte", {"nargs": "*", "help": "the query, or index | state | install"}),
              ("--types", {"help": "comma-separated list among message,person,topic,case,rule,note,event (default: all)"}),
              ("--limite", {"type": int, "default": 10}),
              ("--depuis", {"help": "DD/MM (or YYYY-MM-DD): messages and notes since this local day"}),
              ("--personne", {"help": "limit to objects linked to this person"}),
              ("--espace", {"help": "target or filter space (slug or name)"}),
              ("--categorie", {"choices": ("perso", "pro", "autre"), "help": "space category (personal|work|other)"}),
              ("--compte", {"help": "target or filter account (slug or identifier)"}),
              ("--outil", {"help": "target or filter tool (e.g. outlook, teams, gmail, gcal)"}),
              ("--avec-automates", {"action": "store_true", "help": "do not demote automated messages (newsletters, alerts, notifications, `machine` or `list` people)"}),
              ("--budget-secondes", {"type": float, "help": "index: stop cleanly beyond this many seconds"}),
              ("--tout", {"action": "store_true", "help": "index: until everything is indexed (no per-pass cap)"}),
              ("--a-sec", {"action": "store_true", "help": "index / install: count or announce, write nothing"}),
              ("--forcer", {"action": "store_true", "help": "install: reinstall even if already installed"})],
     "fn": cmd_recherche},
]
