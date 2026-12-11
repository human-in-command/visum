"""Recherche sémantique locale (lot N15) : `recherche "<texte>"`, `recherche indexer`, `recherche etat`,
`recherche installer`.

INDICATIF : la recherche ne décide rien et ne bloque jamais. Les vecteurs (table `embedding`, migration 13) sont calculés par
un processus enfant éphémère (voir embeddings.py), à la fin de chaque passe de collecte (`indexer`, budget borné) ou à la
main. Une donnée écrite par la CLI (rule ajouter, note ajouter, personne fait…) est reprise à la passe
suivante (hash du texte indexé), ou par la recherche elle-même (`_nouveautes`). Les règles pures vivent dans noyau/recherche.py.
"""
import contextlib
import json
import os
import re
import sqlite3
import time
from concurrent.futures import ThreadPoolExecutor

from . import embeddings as emb, i18n, services_collecte
from .erreurs import ErreurUsage
from .noyau import depot, recherche as rch, rule, temps
from .noyau import emetteur as em
from .services_memoire import apercu, p

DELAI_REPRISE_S = 15 * 60          # après un échec du moteur, la collecte n'insiste pas avant ce délai
EXTRAIT = 200
AVANT_MASQUE = 2000                # caractères de la source masqués avant la troncature de l'extrait (un secret coupé ne fuit pas)
PASSAGE = 350                      # the passage shown as the excerpt
SEPARE = "\u2029"
CANDIDATS = 200                    # messages looked at closely, by meaning, and as many again by their words
FICHES = 5                         # what is not a message, shown after the messages
AUTOMATIQUES = 3                   # automated messages, shown after the others


def extrait(texte, n=EXTRAIT):
    """Extrait affiché : les secrets reconnaissables sont masqués AVANT la troncature (le texte complet reste lisible à la source)."""
    return apercu(rch.masquer_secrets(rch.lisible(texte or "")[:AVANT_MASQUE]), n)


def ids_automates(con):
    """What a machine sent, and what the source itself calls a promotion (`source_class`) from someone unknown, as in the
    triage. Ids des messages dont l'auteur est une personne de nature `machine` ou `liste`, ou dont le nom ou l'adresse correspond au
    motif d'automate de regles.est_automate (noreply, notification, newsletter…)."""
    from .noyau import regles
    from .services_triage import personnes_connues
    sortie, connus = set(), personnes_connues(con)
    for r in con.execute("""SELECT m.id, m.auteur_nom, m.auteur_mail, m.auteur_personne_id, m.source_class, m.de_titulaire,
            pe.nature FROM message m
            LEFT JOIN personne pe ON pe.id=m.auteur_personne_id"""):
        promotion = r["source_class"] == "other" and not r["de_titulaire"] and r["auteur_personne_id"] not in connus
        if promotion or r["nature"] in ("machine", "liste") or regles.est_automate(r["auteur_nom"], r["auteur_mail"]):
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


def documents(con, types=None):
    """Tous les documents indexables (voir `rch.document`), non-messages d'abord, messages du plus récent au plus ancien.

    Left out on purpose: `decision` and `lecon` (every one of them is a rule now), and the proposals that were sent and
    collected (the message is there)."""
    types = set(types or rch.TYPES)
    docs = []

    def ajouter(d):
        if d:
            docs.append(d)
    if "personne" in types:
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
    if "sujet" in types:
        for r in depot.tous(con, "SELECT id, libelle, mots_cles FROM sujet ORDER BY id"):
            ajouter(rch.doc_sujet(r))
    if "dossier" in types:
        for r in depot.tous(con, "SELECT d.id, d.titre, s.libelle AS sujet_libelle FROM dossier d LEFT JOIN sujet s ON s.id=d.sujet_id ORDER BY d.id"):
            ajouter(rch.doc_dossier(r))
    if "rule" in types:
        for r in depot.tous(con, "SELECT id, texte FROM rule WHERE retiree_le IS NULL AND (fin_le IS NULL OR fin_le>?) "
                                "ORDER BY id", (depot.maintenant(),)):
            ajouter(rch.doc_rule(r))
    if "note" in types:
        for r in depot.tous(con, "SELECT n.id, n.texte, p.nom AS piece FROM note n LEFT JOIN piece p ON "
                                 "n.objet_table='piece' AND p.id=n.objet_id WHERE n.valide_au IS NULL ORDER BY n.id"):
            ajouter(rch.doc_note(r))
    if "journal" in types:
        for r in depot.tous(con, "SELECT id, titre, texte FROM journal ORDER BY id"):
            ajouter(rch.doc_journal(r))
    if "proposition" in types:
        lignes = depot.tous(con, """SELECT id, destinataires, texte, message_id, canal_id, etat='envoyee' AS envoyee,
                EXISTS (SELECT 1 FROM envoi e JOIN message m ON m.ref_message=e.ref_message AND m.canal_id=e.canal_id
                        WHERE e.proposition_id=p.id AND e.simule=0) AS collectee
                FROM proposition p WHERE texte IS NOT NULL AND action<>'rien' ORDER BY id""")
        for r in rch.dernieres_versions(lignes):
            if not r["collectee"]:                                           # else its message is searched
                ajouter(rch.doc_proposition(r))
    if "evenement" in types:
        for r in depot.tous(con, "SELECT id, sujet, organisateur_nom FROM evenement WHERE annule=0 ORDER BY id"):
            ajouter(rch.doc_evenement(r))
    if "message" in types:
        for r in con.execute("SELECT m.id, m.objet, m.corps_texte FROM message m ORDER BY m.recu_le DESC, m.id DESC"):
            ajouter(rch.doc_message(r))
    return docs


def _existants(con, modele, tables=None):
    sql, params = "SELECT objet_table, objet_id, hash_texte FROM embedding WHERE modele=?", [modele]
    if tables:
        sql += " AND objet_table IN (%s)" % ",".join("?" * len(tables))
        params += list(tables)
    return {(r["objet_table"], r["objet_id"]): r["hash_texte"] for r in con.execute(sql, params)}


def _decoupes(con, modele):
    """{(table, id): which text its passages were made from}."""
    return {(r["objet_table"], r["objet_id"]): r["source"] for r in con.execute(
        "SELECT objet_table, objet_id, source FROM embedding_objet WHERE modele=?", (modele,))}


def _a_jour(d, decoupes):
    return decoupes.get((d["table"], d["id"])) == d["source"]


def _lisible(con, d):
    """The document without the quoted end of a mail that repeats an earlier one: those words have their own vectors."""
    if d["table"] != "message":
        return d
    m = depot.un(con, "SELECT m.id, m.canal_id, m.objet, m.corps_texte, m.recu_le, c.type FROM message m "
                      "JOIN canal c ON c.id=m.canal_id WHERE m.id=?", (d["id"],))
    if not m:
        return d
    from . import services_etat
    return dict(d, corps=rch.sans_bandeau(services_etat.corps_lisible(con, m, {"type": m["type"]})["corps_texte"] or ""))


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
    decoupes = _decoupes(con, reglages.modele)
    vus = {(d["table"], d["id"]) for d in a_faire}
    a_decouper = sum(1 for d in docs if (d["table"], d["id"]) not in vus and not _a_jour(d, decoupes))
    par_type = {}
    for d in docs:
        t = par_type.setdefault(d["table"], {"documents": 0, "indexes": 0, "en_attente": 0})
        t["documents"] += 1
    for d in a_faire:
        par_type[d["table"]]["en_attente"] += 1
    for t in par_type.values():
        t["indexes"] = t["documents"] - t["en_attente"]
    return {"par_type": par_type, "documents": len(docs), "indexes": len(docs) - len(a_faire),
            "en_attente": len(a_faire), "modifies": comptes["modifie"], "orphelins": len(orphelins),
            "a_decouper": a_decouper}


# ====================================================================== indexation
def indexer(con, reglages, budget_s=None, lot=None, tout=False, a_sec=False, moteur=None,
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
    docs = documents(con)
    existants = _existants(con, reglages.modele)
    a_faire, comptes, orphelins = rch.plan_indexation(docs, existants)
    decoupes = _decoupes(con, reglages.modele)
    tetes = {(d["table"], d["id"]) for d in a_faire}
    a_decouper = [d for d in docs if (d["table"], d["id"]) not in tetes and not _a_jour(d, decoupes)]
    rapport.update({"documents": len(docs), "nouveaux": comptes["nouveau"], "modifies": comptes["modifie"],
                    "inchanges": comptes["inchange"], "orphelins": len(orphelins), "en_attente_avant": len(a_faire), "a_decouper_avant": len(a_decouper)})
    if a_sec:
        return dict(rapport, a_sec=True)
    perdus = sorted(set(orphelins) | set(decoupes) - {(d["table"], d["id"]) for d in docs})
    if perdus:
        with depot.transaction(con):
            for table in ("embedding", "embedding_passage", "embedding_objet"):
                con.executemany("DELETE FROM %s WHERE modele=? AND objet_table=? AND objet_id=?" % table,
                                [(reglages.modele, t, i) for t, i in perdus])
    if not a_faire and not a_decouper:
        return rapport
    fabrique = moteur or (lambda r: emb.Moteur(r))
    fait = decoupe = 0
    reste = lambda: rch.budget_restant(budget_s, horloge() - debut)
    try:
        with fabrique(reglages) as m:
            for morceau in rch.decouper_lots(a_faire, lot):     # what has no vector yet comes first
                if reste() <= 0:
                    break
                _ecrire_tetes(con, reglages, morceau, m.embarquer([d["texte"] for d in morceau], "document"), maintenant)
                fait += len(morceau)
                if reglages.pause_ms:
                    dormir(reglages.pause_ms / 1000.0)
            for morceau in _lots_de_passages(con, (d for d in a_faire[:fait] + (a_decouper if fait == len(a_faire) else [])
                                                   if not _a_jour(d, decoupes)), lot):
                if reste() <= 0:
                    break
                _decouper_lot(con, reglages, m, morceau, lot, dormir)
                decoupe += len(morceau)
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
                   en_attente_apres=len(a_faire) - fait, decoupes_cette_passe=decoupe)
    if fait:
        _poser_etat(con, "dernier_lot", {"le": maintenant, "documents": fait, "duree_s": rapport["duree_s"],
                                         "debit_par_s": rapport["debit_par_s"], "en_attente_apres": rapport["en_attente_apres"]},
                    maintenant)
    return rapport


def _ecrire_tetes(con, reglages, docs, vecteurs, maintenant):
    with depot.transaction(con):
        for d, v in zip(docs, vecteurs):
            con.execute("""INSERT INTO embedding (objet_table, objet_id, modele, dim, hash_texte, vecteur, maj_le)
                VALUES (?,?,?,?,?,?,?) ON CONFLICT(objet_table, objet_id, modele) DO UPDATE SET dim=excluded.dim,
                hash_texte=excluded.hash_texte, vecteur=excluded.vecteur, maj_le=excluded.maj_le""",
                        (d["table"], d["id"], reglages.modele, len(v), d["hash"], rch.vers_octets(v), maintenant))


OBJETS_PAR_LOT = 200        # objects without passages written together, at most


def _lots_de_passages(con, docs, lot):
    """Groups of (document, passages) that make about one batch for the model. Read as they go: nothing waits."""
    groupe, n = [], 0
    for d in docs:
        ps = rch.passages_de(_lisible(con, d))
        groupe.append((d, ps))
        n += len(ps)
        if n >= lot or len(groupe) >= OBJETS_PAR_LOT:
            yield groupe
            groupe, n = [], 0
    if groupe:
        yield groupe


def _decouper_lot(con, reglages, m, groupe, lot, dormir=None):
    """Writes the passages of these documents, each document whole: a stop loses nothing but the group at hand. The
    vector of a passage that did not change is kept."""
    textes = {}
    for d, ps in groupe:
        for x in ps:
            t = rch.texte_passage(d, x)
            textes[rch.hash_texte(t)] = t
    vecteurs = {}
    for d, ps in groupe:
        for r in con.execute("SELECT hash_texte, vecteur FROM embedding_passage WHERE modele=? AND objet_table=? AND "
                             "objet_id=?", (reglages.modele, d["table"], d["id"])):
            if r["hash_texte"] in textes:
                vecteurs[r["hash_texte"]] = r["vecteur"]
    manque = sorted((h for h in textes if h not in vecteurs), key=lambda h: len(textes[h]))      # alike lengths together
    for morceau in rch.decouper_lots(manque, lot):
        for h, v in zip(morceau, m.embarquer([textes[h] for h in morceau], "document")):
            vecteurs[h] = rch.vers_octets(v)
        if dormir and reglages.pause_ms:
            dormir(reglages.pause_ms / 1000.0)
    with depot.transaction(con):
        for d, ps in groupe:
            cle = (reglages.modele, d["table"], d["id"])
            con.execute("DELETE FROM embedding_passage WHERE modele=? AND objet_table=? AND objet_id=?", cle)
            hs = [rch.hash_texte(rch.texte_passage(d, x)) for x in ps]
            con.executemany("INSERT INTO embedding_passage (modele, objet_table, objet_id, rang, hash_texte, vecteur) "
                            "VALUES (?,?,?,?,?,?)", [cle + (i, h, vecteurs[h]) for i, h in enumerate(hs)])
            con.execute("INSERT OR REPLACE INTO embedding_objet (modele, objet_table, objet_id, source, passages) "
                        "VALUES (?,?,?,?,?)", cle + (d["source"], len(ps)))


def indexer_fin_de_passe(con, ctx, dans_creneau, restant_s, **kw):
    """Appelée par la collecte après le commit du lot. Ne lève jamais."""
    try:
        r = emb.Reglages(ctx.conf)
        budget = rch.budget_passe(dans_creneau, r.budget_passe_s, restant_s)
        if budget <= 0:
            return {"saute": True}
        return indexer(con, r, budget_s=budget, **kw)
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
        sans_date["note"] = """SELECT n.id FROM note n, (SELECT %d AS qui)
            WHERE (n.objet_table='personne' AND n.objet_id=qui) OR (n.objet_table='piece' AND n.objet_id IN (
                SELECT p.id FROM piece p JOIN message m ON m.id=p.message_id WHERE m.auteur_personne_id=qui))"""
        sans_date["rule"] = "SELECT rule_id FROM rule_target WHERE personne_id=%d"
        sans_date["dossier"] = "SELECT dossier_id FROM dossier_personne WHERE personne_id=%d"
        sans_date["sujet"] = "SELECT sujet_id FROM personne_sujet WHERE personne_id=%d AND valide_au IS NULL"
    for t, date, qui in (("journal", "le", "personne_id=%d OR id IN (SELECT journal_id FROM journal_personne WHERE personne_id=%d)"),
                         ("proposition", "cree_le", "message_id IN (SELECT id FROM message WHERE auteur_personne_id=%d) OR "
                          "canal_id IN (SELECT canal_id FROM canal_membre WHERE personne_id=%d)")):
        if t in types:
            cond = (["%s>=?" % date] if depuis else []) + (["(%s)" % qui.replace("%d", str(int(personne_id)))]
                                                           if personne_id is not None else [])
            ok[t] = {r[0] for r in con.execute("SELECT id FROM %s WHERE %s" % (t, " AND ".join(cond)),
                                               [depuis] if depuis else [])}
    for t in types:
        if t in ("message", "journal", "proposition"):
            continue
        if depuis and t in ("personne", "sujet"):
            ok[t] = set()                      # pas de date : exclus quand on filtre par date
        elif t in sans_date:
            ok[t] = {r[0] for r in con.execute(sans_date[t] % personne_id)}
        elif personne_id is not None or depuis:
            ok[t] = set()
    return ok


def _mots(con, texte):
    """The words of the question, each weighing by how rare it is in the messages."""
    mots = rch.mots_utiles(texte)
    total = depot.un(con, "SELECT COUNT(*) AS n FROM message")["n"]
    return rch.Mots(rch.poids_des_mots({m: _compte_mot(con, m) for m in mots}, total)), mots


def _compte_mot(con, mot):
    try:
        return con.execute("SELECT COUNT(*) FROM message_fts WHERE message_fts MATCH ?",
                           (rch.requete_lexicale([mot]),)).fetchone()[0]
    except sqlite3.Error:
        return 0


def _lexical(con, mots):
    """The messages that hold words of the question, the best first."""
    if not mots:
        return []
    try:
        return [("message", r[0]) for r in con.execute("""SELECT message_fts.rowid FROM message_fts WHERE message_fts MATCH ?
            ORDER BY bm25(message_fts) LIMIT ?""", (rch.requete_lexicale(mots), CANDIDATS * 3))]
    except sqlite3.Error:                                                    # FTS5 refuses the query: no words
        return []


def _textes(doc, cosinus):
    """{rank or None: text} of the passages of a document, the head under None; the passages that have a vector, or all of
    them when the object has none yet."""
    if not doc:
        return {}
    ps = {i: rch.texte_passage(doc, x) for i, x in enumerate(rch.passages_de(doc))}
    vecteurs = {k for k in cosinus if k is not None}
    if vecteurs:
        ps = {i: x for i, x in ps.items() if i in vecteurs}
    return {None: doc["texte"], **ps}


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
                "agent": m["emetteur"] in em.DE_AGENT, "extrait": extrait(rch.sans_bandeau(m["corps_texte"]) or m["objet"]),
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
            meta["lien"] = "note list --on %s:%d" % (i18n.nom_en("keys", r["objet_table"]), r["objet_id"])
            if r["objet_table"] == "personne":
                x = depot.un(con, "SELECT nom FROM personne WHERE id=?", (r["objet_id"],))
                meta.update(personne=x["nom"] if x else None, personne_id=r["objet_id"])
            elif r["objet_table"] == "piece":       # what the agent says of an attachment: the message holds the real one
                x = depot.un(con, "SELECT p.nom, p.message_id, m.auteur_nom, m.auteur_personne_id FROM piece p "
                                  "JOIN message m ON m.id=p.message_id WHERE p.id=?", (r["objet_id"],))
                if x:
                    meta.update(piece=x["nom"], message_id=x["message_id"], auteur=r["auteur"],
                                personne=x["auteur_nom"], personne_id=x["auteur_personne_id"],
                                lien="message show %d" % x["message_id"])
        else:
            x = depot.tous(con, "SELECT p.id, p.nom FROM rule_target t JOIN personne p ON p.id=t.personne_id "
                                "WHERE t.rule_id=?", (oid,))
            if len(x) == 1:
                meta.update(personne=x[0]["nom"], personne_id=x[0]["id"])
        return meta
    if table == "journal":
        r = depot.un(con, "SELECT * FROM journal WHERE id=?", (oid,))
        return r and {"date": p(r["le"]), "extrait": extrait(" · ".join(x for x in (r["titre"], r["texte"]) if x)),
                      "lien": "log list", "personne_id": r["personne_id"]}
    if table == "proposition":
        r = depot.un(con, "SELECT p.*, (SELECT reponse FROM reponse_titulaire WHERE proposition_id=p.id ORDER BY id DESC "
                          "LIMIT 1) AS reponse FROM proposition p WHERE id=?", (oid,))
        return r and {"date": p(r["cree_le"]), "personne": r["destinataires"], "etat": r["etat"], "reponse": r["reponse"],
                      "extrait": extrait(r["texte"]), "lien": "proposal show %d" % oid}
    if table == "evenement":
        r = depot.un(con, "SELECT * FROM evenement WHERE id=?", (oid,))
        return r and {"date": p(r["debut"]), "personne": r["organisateur_nom"],
                      "extrait": extrait(r["sujet"]), "lien": "agenda list"}
    return None


def _extrait_passage(doc, rang):
    """The passage of this document that answers best, its secrets hidden, or None. A label may end the passage before
    ("password:") and its value start this one: both are read together to hide it."""
    ps = rch.passages_de(doc) if doc else []
    if rang is None or rang >= len(ps):
        return None
    avant, texte = (rch.lisible(x).replace(SEPARE, " ") for x in (ps[rang - 1] if rang else "", ps[rang]))
    return apercu(rch.masquer_secrets(avant + SEPARE + texte).split(SEPARE, 1)[-1], PASSAGE)


NOUVEAUTES = 24             # passages a search makes by itself, at most
NOUVEAUTES_S = 1.0          # and no longer than that


def _nouveautes(con, reglages, m, fiches, types):
    """[(key, None, vector)] of the little things written since the last indexing, made here while the engine is open: a
    rule or a note can be found at once. A few, quickly, kept if the database can be written: it never fails a search."""
    sortie = []
    try:
        t0, existants = time.monotonic(), _existants(con, reglages.modele)
        docs = [d for d in fiches if existants.get((d["table"], d["id"])) != d["hash"]]
        if "message" in types:
            docs += [d for d in (rch.doc_message(r) for r in con.execute(
                "SELECT m.id, m.objet, m.corps_texte FROM message m WHERE NOT EXISTS (SELECT 1 FROM embedding e WHERE "
                "e.objet_table='message' AND e.objet_id=m.id AND e.modele=?) ORDER BY m.id DESC LIMIT ?",
                (reglages.modele, NOUVEAUTES))) if d]
        for morceau in rch.decouper_lots(docs[:NOUVEAUTES], reglages.lot):
            if time.monotonic() - t0 > NOUVEAUTES_S:
                break
            vecs = m.embarquer([d["texte"] for d in morceau], "document")
            sortie += [((d["table"], d["id"]), None, rch.vers_octets(v)) for d, v in zip(morceau, vecs)]
            _garder(con, reglages, morceau, vecs)
    except Exception:                                                       # noqa: BLE001 : a search never fails for this
        pass
    return sortie


def _garder(con, reglages, docs, vecteurs):
    """Keeps these vectors, unless the database is busy or read-only: the next indexing makes them."""
    if con.in_transaction:
        return
    attente = con.execute("PRAGMA busy_timeout").fetchone()[0]
    try:
        con.execute("PRAGMA busy_timeout=100")
        _ecrire_tetes(con, reglages, docs, vecteurs, depot.maintenant())
    except sqlite3.Error:
        pass
    finally:
        con.execute("PRAGMA busy_timeout=%d" % attente)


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
             timeout_s=None, avec_automates=False, repli_lexical=False, separer=True):
    """Recherche hybride. Rend {resultats, fiches, personnes, ...}. Lève emb.ErreurMoteur si le moteur est absent (l'appelant
    décide), sauf `repli_lexical` : la recherche par mots exacts répond seule, marquée `semantique: indisponible`.

    One score per object, that of its best passage: what it means (its cosine, brought to the scale of this question)
    plus the words it holds (`rch.noter`). The messages come first; the rest (people, rules, notes…) in `fiches`, five at
    most, unless no message was asked for, or with `separer` False. exclure : ensemble de (table, id) retirés des
    résultats. Les messages d'automates (voir ids_automates) sont à part dans `automatiques` (trois au plus), ou avec
    `separer` False déclassés (score × 0,5) ; `avec_automates` les laisse parmi les autres."""
    types = [t for t in (types or rch.TYPES_REQUETE) if t in rch.TYPES_REQUETE]
    if not types:
        raise ErreurUsage(i18n.t("msg.services_recherche.no_valid_type", types=", ".join(rch.TYPES_REQUETE)))
    if not rch.nettoyer(texte):
        raise ErreurUsage(i18n.t("msg.services_recherche.empty_query"))
    t0 = time.monotonic()
    q, panne, neuves, fiches = None, None, [], None
    try:
        n = depot.un(con, "SELECT COUNT(*) AS n FROM embedding WHERE modele=?", (reglages.modele,))["n"]
        if n == 0:
            raise emb.ErreurMoteur(i18n.m("msg.services_recherche.empty_index"))
        fabrique = moteur or (lambda r: emb.Moteur(r))
        with contextlib.ExitStack() as pile, ThreadPoolExecutor(1) as fil:      # the model starts while the base is read
            m = fabrique(reglages)
            pile.push(m)
            pret = fil.submit(lambda: m.__enter__().embarquer([texte[:rch.MAX_CHARS]], "requete"))
            fiches = documents(con, types=set(types) - {"message"})
            q = pret.result()[0]
            neuves = _nouveautes(con, reglages, m, fiches, types)
    except emb.ErreurMoteur as e:
        if not repli_lexical:
            raise
        fiches = documents(con, types=set(types) - {"message"}) if fiches is None else fiches
        panne = str(e)       # partie sémantique indisponible : la recherche par mots exacts (FTS5) répond seule
    t_requete = time.monotonic() - t0
    t1 = time.monotonic()
    ok = _ensemble_filtre(con, set(types), depuis, personne_id)
    marques = ",".join("?" * len(types))
    admis = lambda cle: (not ok or cle[1] in ok.get(cle[0], ())) and cle not in exclure
    lignes = []
    if q is not None:
        frais = {c for c, _, _ in neuves}
        lignes = [x for x in neuves if admis(x[0])]
        for sql in ("SELECT objet_table, objet_id, NULL, vecteur FROM embedding WHERE modele=? AND objet_table IN (%s)",
                    "SELECT objet_table, objet_id, rang, vecteur FROM embedding_passage WHERE modele=? AND objet_table IN (%s)"):
            lignes += [((r[0], r[1]), r[2], r[3]) for r in con.execute(sql % marques, [reglages.modele] + types)
                       if admis((r[0], r[1])) and (r[0], r[1]) not in frais]
    sens = rch.cosinus(q, lignes) if q is not None else {}
    meilleurs = {c: max(x.values()) for c, x in sens.items()}
    auto = set() if avec_automates or "message" not in types else {("message", i) for i in ids_automates(con)}
    if not avec_automates and "personne" in types:
        auto |= {("personne", i) for i in ids_personnes_automates(con)}
    facteur = lambda cle: rch.FACTEUR_AUTOMATE if cle in auto else 1.0
    poids, mots = _mots(con, texte)
    docs = {(d["table"], d["id"]): d for d in fiches if admis((d["table"], d["id"]))}
    candidats = [c for a_machine in (False, True) for _, c in rch.ordonner(
        {c: s for c, s in meilleurs.items() if c[0] == "message" and (c in auto) is a_machine}, CANDIDATS)]
    if "message" in types:
        candidats += [c for c in _lexical(con, mots) if admis(c)]
        docs.update(_docs_messages(con, {i for _, i in candidats}))
    echelle = rch.echelle(list(meilleurs.values()))
    notes, rangs, par_mots = {}, {}, set()
    for cle, doc in docs.items():
        textes = {}
        if poids.part(rch.texte_entier(doc)):            # no word of the question: no need to cut it
            par_mots.add(cle)
            textes = _textes(doc, sens.get(cle, {}))
        note, rangs[cle] = rch.noter(sens.get(cle, {}), textes, poids, echelle)
        if note > 0:
            notes[cle] = note
    t_cos = time.monotonic() - t1
    resultats, a_part, automatiques, personnes = [], [], [], {}
    limite = max(1, limite)
    separer = separer and "message" in types
    for _, cle in rch.ordonner(notes, len(notes), facteur):
        liste, place = resultats, limite
        if separer and cle[0] != "message":
            liste, place = a_part, FICHES
        elif separer and cle in auto:
            liste, place = automatiques, AUTOMATIQUES
        if len(liste) >= place:
            continue
        meta = _meta(con, cle[0], cle[1])
        if not meta:
            continue
        score = meilleurs.get(cle)
        sortie = {"type": cle[0], "id": cle[1], "score": round(score, 4) if score is not None else None,
                  "lexical": cle in par_mots}
        if cle in auto:
            sortie["automate"] = True
        passage = _extrait_passage(docs[cle], rangs[cle])
        if passage:
            meta["extrait"] = passage
        for k in ("date", "personne", "personne_id", "canal", "emetteur", "agent", "etat", "reponse", "piece",
                  "message_id", "auteur", "extrait", "lien"):
            if meta.get(k) is not None:
                sortie[k] = meta[k]
        liste.append(sortie)
        if liste is automatiques:
            continue
        if cle[0] == "message":
            for pid, nom in _interlocuteurs(con, meta):
                e = personnes.setdefault(pid, {"personne_id": pid, "nom": nom, "messages": 0, "meilleur_score": 0})
                e["messages"] += 1
                e["meilleur_score"] = max(e["meilleur_score"], sortie["score"] or 0)
        elif cle[0] == "personne":
            e = personnes.setdefault(cle[1], {"personne_id": cle[1], "nom": meta["personne"], "messages": 0, "meilleur_score": 0})
            e["fiche"] = True
            e["meilleur_score"] = max(e["meilleur_score"], sortie["score"] or 0)
    if not resultats:               # nothing but these: they are the answer
        resultats, a_part, automatiques = (automatiques, a_part, []) if automatiques else (a_part, [], [])
    sortie = {"requete_chars": len(texte), "types": types, "resultats": resultats, 
              **{k: v for k, v in (("automatiques", automatiques), ("fiches", a_part)) if v},
              "personnes": sorted(personnes.values(), key=lambda e: (-e["messages"], -e["meilleur_score"]))[:10],
              "mesures": {"candidats_classes": len(docs), "demarrage_et_embedding_requete_s": round(t_requete, 2),
                          "classement_s": round(t_cos, 2), "automates_declasses": len(auto)},
              "indicatif": True}
    return marquer_semantique(sortie, panne)


def _docs_messages(con, ids):
    sortie = {}
    for lot in rch.decouper_lots(sorted(ids), 500):
        for r in con.execute("SELECT id, objet, corps_texte FROM message WHERE id IN (%s)" % ",".join("?" * len(lot)), lot):
            d = rch.doc_message(r)
            if d:
                sortie["message", r["id"]] = d
    return sortie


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
        exclure |= {(t, r["id"]) for t, sql in (         # no conversation known: no space known, so not shown
            ("proposition", "SELECT id, canal_id FROM proposition"),
            ("journal", "SELECT j.id, m.canal_id FROM journal j LEFT JOIN message m ON m.id=j.message_id"),
            ("note", "SELECT n.id, m.canal_id FROM note n LEFT JOIN piece p ON n.objet_table='piece' AND p.id=n.objet_id "
                     "JOIN message m ON m.id=CASE n.objet_table WHEN 'message' THEN n.objet_id ELSE p.message_id END "
                     "WHERE n.objet_table IN ('message', 'piece')"))
            for r in depot.tous(con, sql) if r["canal_id"] not in canaux_ok}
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
              "indexes": c["indexes"], "en_attente": c["en_attente"], "a_decouper": c["a_decouper"], "modifies_a_reindexer": c["modifies"],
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
     "aide": "INDICATIVE local semantic search (messages, people, topics, cases, rules, notes, log, proposals) fused with "
             "lexical search: `search \"<query>\"`, `search index`, `search state`, `search install`",
     "args": [("texte", {"nargs": "*", "help": "the query, or index | state | install"}),
              ("--types", {"help": "comma-separated list among message,person,topic,case,rule,note,event,log,proposal (default: all)"}),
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
