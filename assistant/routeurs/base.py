"""Routeur `base` (défaut) : qui gère un sujet, d'après les tables de la base, sans service externe.

Tables lues (versionnées, lignes en cours) : `sujet_depot` (sujet ↔ dépôt, rang 1 = principal), `depot_poste` (où vit le
dépôt : poste, ordre, chemin), `depot_agent` (agent habituel : adresse, fil), `personne_sujet` (sujets d'une personne).
Elles se remplissent par `topic repo`, `repo qualify` et `repo complete`. Lecture seule.
"""
from .. import i18n
from ..noyau import depot, routage

NOM = "base"


def postes_en_cours(con, depot_id=None):
    sql = "SELECT * FROM depot_poste WHERE valide_au IS NULL"
    return depot.tous(con, sql + (" AND depot_id=?" if depot_id else "") + " ORDER BY depot_id, ordre, poste",
                      (depot_id,) if depot_id else ())


def agents_en_cours(con, depot_id=None):
    sql = "SELECT * FROM depot_agent WHERE valide_au IS NULL"
    return depot.tous(con, sql + (" AND depot_id=?" if depot_id else "") + " ORDER BY depot_id, adresse",
                      (depot_id,) if depot_id else ())


def sujets_depots(con):
    return depot.tous(con, """SELECT sd.sujet_id, s.slug, s.libelle, s.mots_cles, sd.depot_id, d.nom AS depot, d.chemin,
        d.statut_routage, sd.rang, sd.raison, sd.source
        FROM sujet_depot sd JOIN sujet s ON s.id=sd.sujet_id JOIN depot d ON d.id=sd.depot_id
        WHERE sd.valide_au IS NULL AND d.valide_au IS NULL ORDER BY s.slug, sd.rang""")


def qui_gere(demande, env):
    con = env["con"]
    sujet, personne = demande.get("sujet"), demande.get("personne")
    sujets_perso = (personne or {}).get("sujets") or []
    sd = sujets_depots(con)
    candidats = routage.croiser(sujets_perso, sd, postes_en_cours(con), agents_en_cours(con),
                                {"sujet_id": sujet["id"] if sujet else None, "texte": demande.get("texte"),
                                 "canal_type": (demande.get("message") or {}).get("canal_type")})
    non_qualifie = []
    if sujet and not any(l["sujet_id"] == sujet["id"] for l in sd):
        non_qualifie.append({"type": "sujet_sans_depot", "ref": sujet["slug"],
                             "detail": i18n.t("msg.routage.topic_without_repo", sujet=sujet["slug"])})
    if personne and not sujets_perso and not sujet and not demande.get("texte"):
        non_qualifie.append({"type": "personne_sans_sujet", "ref": personne["slug"],
                             "detail": i18n.t("msg.routage.person_without_topic")})
    for c in candidats:
        c["agent"] = routage.agent_principal(c.pop("agents"))
    return {"candidats": candidats, "non_qualifie": non_qualifie}
