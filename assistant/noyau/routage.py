"""Routage (pur) : qui gère un sujet, une personne ou un message — dépôt, poste, agent, fil.

Rend des DONNÉES, jamais une commande de lancement. Aucune entrée/sortie ici : les routeurs (`assistant/routeurs/`)
lisent la base ou un outil externe et passent les lignes à ces fonctions.

Un trou n'est jamais comblé par une supposition : un dépôt sans poste ou non qualifié est rendu AVEC la mention
« à qualifier ».

Formats communs :
- une DEMANDE (ce que l'on cherche à router) : {personne: {id, slug, sujets: [{sujet_id, slug, libelle}]} | None,
  sujet: {id, slug, libelle, mots_cles} | None, message: {id, objet, canal_type} | None,
  texte: texte où chercher les mots-clés (objet et corps du message, texte libre) | None,
  texte_libre: le texte donné tel quel (`route --text`) | None} ;
- un CANDIDAT (qui la gère) : {depot, chemin, score, raison, raisons, qualifie, mention, postes, agent, ...}.
"""
import json
import re

from .. import i18n
from . import noms

SOURCES = ("observe", "referentiel", "dit_titulaire", "suppose")
SOURCES_FIABLES = ("observe", "referentiel", "dit_titulaire")     # une ligne `suppose` ne qualifie jamais un dépôt

SCORE_SUJET_EXACT = 100
SCORE_MOTS_CLES = 50
SCORE_SUJET_PERSONNE = 20
MOT_CLE_MIN = 3        # un mot-clé plus court (« ci », « ao », « ia ») ne se cherche pas dans un texte libre
REQUETES_MAX = 3       # requêtes envoyées à un routeur externe pour une demande (sujets d'une personne)
REQUETE_LONGUEUR_MAX = 200

# Correspondances rendues par un routeur externe, de la plus forte à la plus faible.
CORRESPONDANCES = ("handles", "referred", "out_of_scope")


# ---------------------------------------------------------------- noms de dépôts
def cle_depot(nom):
    """Forme de comparaison d'un nom de dépôt : « projet_exemple », « Projet-Exemple » -> « projet exemple »."""
    return noms.normaliser(nom or "")


def nom_court(nom):
    """Dernier segment d'un nom d'annuaire : « equipe/projet-exemple » -> « projet-exemple »."""
    return (nom or "").rstrip("/").rsplit("/", 1)[-1]


def meme_depot(a, b):
    """Deux noms désignent-ils le même dépôt (nom complet ou dernier segment, à la casse et aux séparateurs près) ?"""
    if not a or not b:
        return False
    return cle_depot(a) == cle_depot(b) or cle_depot(nom_court(a)) == cle_depot(nom_court(b))


def est_pseudo(nom):
    """« sans repo (X) » : un regroupement de sujets, pas un dépôt de code."""
    return cle_depot(nom).startswith("sans repo")


def mots_cles_de(texte):
    """« démo, habilitations ; MCP » -> ['démo', 'habilitations', 'MCP'] (vides retirés)."""
    return [m.strip() for m in re.split(r"[,;]", texte or "") if m.strip()]


def contient_mot(texte_normalise, mot):
    """Le mot (ou l'expression) normalisé figure-t-il tel quel, entre frontières de mots, dans le texte normalisé ?"""
    m = noms.normaliser(mot)
    if not m:
        return False
    return (" " + m + " ") in (" " + texte_normalise + " ")


# ---------------------------------------------------------------- statut
def statut_calcule(postes, agents):
    """'qualifie' ssi : au moins un poste de source fiable avec un chemin, ET au moins un agent de source fiable.
    Sinon 'a_qualifier'. Le nom dans un annuaire externe n'est pas exigé : il n'existe pas sans annuaire.
    (Pur ; `postes` et `agents` : lignes en cours.)"""
    ok_poste = any(p.get("chemin") and p.get("source") in SOURCES_FIABLES for p in postes)
    ok_agent = any(a.get("adresse") and a.get("source") in SOURCES_FIABLES for a in agents)
    return "qualifie" if ok_poste and ok_agent else "a_qualifier"


def lacunes(depot, postes, agents):
    """Ce qui manque à un dépôt pour être routable (liste de textes courts, dans la langue des messages)."""
    out = []
    if est_pseudo(depot.get("nom")):
        return out
    if not postes:
        out.append(i18n.t("msg.routage.gap_no_machine"))
    elif not any(p.get("chemin") for p in postes):
        out.append(i18n.t("msg.routage.gap_no_path"))
    if not agents:
        out.append(i18n.t("msg.routage.gap_no_agent"))
    return out


def mention_a_qualifier(manques):
    return i18n.t("msg.routage.to_qualify", manques=", ".join(manques) or i18n.t("msg.routage.gap_not_validated"))


# ---------------------------------------------------------------- croisement (routeur `base`)
def croiser(personne_sujets, sujets_depots, depot_postes, depot_agents, contexte):
    """Dépôts probables, classés.

    personne_sujets : sujets de l'interlocuteur [{sujet_id, slug, libelle}].
    sujets_depots   : lignes sujet_depot en cours + infos du sujet et du dépôt
                      [{sujet_id, slug, libelle, mots_cles, depot_id, depot, chemin, statut_routage, rang, raison, source}].
    depot_postes    : [{depot_id, poste, ordre, chemin, coche_annuaire, nom_annuaire, outil, modele, note, source}].
    depot_agents    : [{depot_id, role, adresse, fil, note, source}].
    contexte        : {sujet_id: id du sujet exact ou None, texte: texte libre (objet + corps) ou None,
                       canal_type: ou None}.
    Sujet exact (100, moins 10 par rang) > mots-clés du sujet dans le texte (50) > sujet de la personne (20).
    Un dépôt cumulé par plusieurs raisons garde la meilleure comme `raison` et +1 par raison de plus."""
    sujet_exact = contexte.get("sujet_id")
    texte = noms.normaliser(contexte.get("texte") or "")
    sujets_perso = {s["sujet_id"]: s for s in personne_sujets or []}
    par_depot = {}

    def noter(ligne, score, raison):
        d = par_depot.setdefault(ligne["depot_id"], {"ligne": ligne, "raisons": []})
        d["raisons"].append((score, raison))

    for l in sujets_depots:
        rang = max(1, l.get("rang") or 1)
        if sujet_exact is not None and l["sujet_id"] == sujet_exact:
            noter(l, SCORE_SUJET_EXACT - 10 * (rang - 1), i18n.t("msg.routage.reason_exact_topic", sujet=l["slug"],
                                                                 rang=rang))
        if texte:
            trouves = [m for m in mots_cles_de(l.get("mots_cles"))
                       if len(noms.normaliser(m)) >= MOT_CLE_MIN and contient_mot(texte, m)]
            if trouves:
                noter(l, SCORE_MOTS_CLES - 5 * (rang - 1) + 2 * (len(trouves) - 1),
                      i18n.t("msg.routage.reason_keywords", sujet=l["slug"], mots=", ".join(trouves)))
        if l["sujet_id"] in sujets_perso:
            noter(l, SCORE_SUJET_PERSONNE - 2 * (rang - 1), i18n.t("msg.routage.reason_person_topic", sujet=l["slug"],
                                                                   rang=rang))
    postes_par = {}
    for p in sorted(depot_postes, key=lambda x: (x.get("ordre") or 99, x.get("poste") or "")):
        postes_par.setdefault(p["depot_id"], []).append(p)
    agents_par = {}
    for a in depot_agents:
        agents_par.setdefault(a["depot_id"], []).append(a)
    out = []
    for depot_id, d in par_depot.items():
        l = d["ligne"]
        meilleur = max(d["raisons"], key=lambda r: r[0])
        score = meilleur[0] + (len(d["raisons"]) - 1)
        postes = postes_par.get(depot_id, [])
        agents = agents_par.get(depot_id, [])
        manques = lacunes({"nom": l["depot"]}, postes, agents)
        qualifie = l.get("statut_routage") == "qualifie" and not manques
        out.append({
            "depot_id": depot_id, "depot": l["depot"], "score": score,
            "chemin": l.get("chemin") or next((p["chemin"] for p in postes if p.get("chemin")), None),
            "raison": meilleur[1], "raisons": [r[1] for r in sorted(d["raisons"], key=lambda r: -r[0])],
            "postes": [postes_sortie(p) for p in postes],
            "agents": [agent_sortie(a) for a in agents],
            "qualifie": qualifie,
            "mention": None if qualifie else mention_a_qualifier(manques),
        })
    out.sort(key=lambda c: (-c["score"], c["depot"]))
    return out


def postes_sortie(p):
    return {"poste": p["poste"], "ordre": p.get("ordre"), "chemin": p.get("chemin"),
            "coche_annuaire": bool(p.get("coche_annuaire")), "nom_annuaire": p.get("nom_annuaire"),
            "outil": p.get("outil"), "modele": p.get("modele"), "source": p.get("source")}


def agent_sortie(a):
    return {"role": a.get("role"), "adresse": a.get("adresse"), "fil": a.get("fil"), "note": a.get("note"),
            "source": a.get("source")}


def agent_principal(agents):
    """Le premier agent, avec les autres en `autres` ; None s'il n'y en a pas."""
    if not agents:
        return None
    return dict(agents[0], autres=agents[1:]) if len(agents) > 1 else agents[0]


# ---------------------------------------------------------------- routeur externe : requêtes et réponses
def _court(texte):
    texte = re.sub(r"\s+", " ", texte or "").strip()
    return texte[:REQUETE_LONGUEUR_MAX].rstrip()


def requetes(demande):
    """Ce qu'on demande à un routeur externe, du plus précis au plus large (pur) :
    le texte libre donné, sinon le sujet (son libellé), sinon l'objet du message, sinon les sujets de la personne
    (au plus REQUETES_MAX). Liste vide : rien à demander."""
    if demande.get("texte_libre"):
        return [_court(demande["texte_libre"])]
    sujet = demande.get("sujet")
    if sujet:
        return [_court(sujet.get("libelle") or sujet.get("slug"))]
    message = demande.get("message")
    if message and (message.get("objet") or "").strip():
        return [_court(message["objet"])]
    if message and (demande.get("texte") or "").strip():
        return [_court(demande["texte"])]
    personne = demande.get("personne") or {}
    out = []
    for s in personne.get("sujets") or []:
        q = _court(s.get("libelle") or s.get("slug"))
        if q and q not in out:
            out.append(q)
    return out[:REQUETES_MAX]


def _json(sortie):
    if isinstance(sortie, (dict, list)):
        return sortie
    texte = (sortie or "").strip()
    if not texte:
        raise ValueError(i18n.t("msg.routage.empty_output"))
    return json.loads(texte)


def _liste(brut, *cles):
    if isinstance(brut, list):
        return brut
    if isinstance(brut, dict):
        for c in cles:
            if isinstance(brut.get(c), list):
                return brut[c]
    raise ValueError(i18n.t("msg.routage.unexpected_output", cles=", ".join(cles)))


def _texte(v):
    return v.strip() if isinstance(v, str) and v.strip() else None


def analyser_qui_gere(sortie):
    """Réponse JSON d'un routeur externe à « qui gère ? » -> [{nom, id, titre, mission, correspondance, score,
    postes: [{poste, en_ligne}], cite_par}].

    Accepte `{"results": [...]}`, `{"items": [...]}` ou une liste. Par résultat : `display_name` ou `name` (exigé),
    `repository_id` ou `id`, `title`, `mission` ou `summary`, `match_kind` ou `kind` (handles | referred |
    out_of_scope ; défaut handles), `score`, `machines` [{machine, online}] ou [noms], `referred_by`.
    ValueError si la sortie n'est pas lisible."""
    out = []
    for r in _liste(_json(sortie), "results", "items"):
        if not isinstance(r, dict):
            continue
        nom = _texte(r.get("display_name")) or _texte(r.get("name"))
        if not nom:
            continue
        corr = r.get("match_kind") or r.get("kind") or "handles"
        postes = []
        for m in r.get("machines") or []:
            if isinstance(m, dict) and _texte(m.get("machine") or m.get("name")):
                postes.append({"poste": _texte(m.get("machine") or m.get("name")),
                               "en_ligne": m.get("online") if isinstance(m.get("online"), bool) else None})
            elif _texte(m):
                postes.append({"poste": _texte(m), "en_ligne": None})
        score = r.get("score")
        out.append({"nom": nom, "id": r.get("repository_id", r.get("id")), "titre": _texte(r.get("title")),
                    "mission": _texte(r.get("mission")) or _texte(r.get("summary")),
                    "correspondance": corr if corr in CORRESPONDANCES else "handles",
                    "score": score if isinstance(score, (int, float)) else 0, "postes": postes,
                    "cite_par": [x for x in r.get("referred_by") or [] if _texte(x)]})
    return out


def analyser_projets(sortie):
    """Liste des projets d'un annuaire externe -> [{nom, id, titre, mission, presences: [{poste, chemin, en_ligne}],
    agents: [{adresse, nom, type, poste}]}].

    Accepte `{"items": [...]}`, `{"projects": [...]}` ou une liste. Par projet : `display_name` ou `name` (exigé), `id`,
    `title` ou `sheet.title`, `mission` ou `sheet.mission`, `presences` [{machine, path, machine_online, archived_at}]
    (une présence archivée est ignorée), `active_agents` ou `agents` [{handle, name, agent_type, machine}].
    ValueError si la sortie n'est pas lisible."""
    out = []
    for p in _liste(_json(sortie), "items", "projects"):
        if not isinstance(p, dict):
            continue
        nom = _texte(p.get("display_name")) or _texte(p.get("name"))
        if not nom:
            continue
        fiche = p.get("sheet") if isinstance(p.get("sheet"), dict) else {}
        presences = []
        for pr in p.get("presences") or []:
            if not isinstance(pr, dict) or pr.get("archived_at") or not _texte(pr.get("machine")):
                continue
            en_ligne = pr.get("machine_online", pr.get("online"))
            presences.append({"poste": _texte(pr.get("machine")), "chemin": _texte(pr.get("path")),
                              "en_ligne": en_ligne if isinstance(en_ligne, bool) else None})
        agents = []
        for a in p.get("active_agents") or p.get("agents") or []:
            if isinstance(a, dict) and _texte(a.get("handle")):
                agents.append({"adresse": _texte(a.get("handle")), "nom": _texte(a.get("name")),
                               "type": _texte(a.get("agent_type")), "poste": _texte(a.get("machine"))})
        out.append({"nom": nom, "id": p.get("id"), "titre": _texte(p.get("title")) or _texte(fiche.get("title")),
                    "mission": _texte(p.get("mission")) or _texte(fiche.get("mission")),
                    "presences": presences, "agents": agents})
    return out


def _projet_de(resultat, projets):
    for p in projets or []:
        if resultat.get("id") is not None and p.get("id") == resultat["id"]:
            return p
    for p in projets or []:
        if cle_depot(p["nom"]) == cle_depot(resultat["nom"]):
            return p
    return None


def candidats_externes(reponses, projets, routeur):
    """Candidats d'un routeur externe (pur).

    reponses : [(requete, resultats d'`analyser_qui_gere`)] ; projets : `analyser_projets` ou None.
    Un dépôt rendu par plusieurs requêtes garde son meilleur résultat ; `out_of_scope` va dans `hors_perimetre`.
    Le classement suit la correspondance (handles > referred), puis le score de l'outil.
    -> {candidats: [...], hors_perimetre: [{depot, mission}]}"""
    meilleurs, hors = {}, {}
    for requete, resultats in reponses:
        for r in resultats:
            cle = cle_depot(r["nom"])
            if r["correspondance"] == "out_of_scope":
                hors.setdefault(cle, {"depot": r["nom"], "mission": r["mission"]})
                continue
            rang = (CORRESPONDANCES.index(r["correspondance"]), -r["score"])
            if cle not in meilleurs or rang < meilleurs[cle][0]:
                meilleurs[cle] = (rang, requete, r)
    candidats = []
    for cle, (rang, requete, r) in sorted(meilleurs.items(), key=lambda x: (x[1][0], x[0])):
        hors.pop(cle, None)
        projet = _projet_de(r, projets)
        presences = projet["presences"] if projet else []
        en_ligne = {x["poste"]: x["en_ligne"] for x in r["postes"]}
        noms_postes = [x["poste"] for x in presences] + [x["poste"] for x in r["postes"]
                                                          if x["poste"] not in {y["poste"] for y in presences}]
        postes = []
        for ordre, nom_poste in enumerate(noms_postes, 1):
            pr = next((x for x in presences if x["poste"] == nom_poste), {})
            postes.append({"poste": nom_poste, "ordre": ordre, "chemin": pr.get("chemin"),
                           "en_ligne": pr.get("en_ligne") if pr.get("en_ligne") is not None else en_ligne.get(nom_poste),
                           "nom_annuaire": r["nom"], "source": "observe"})
        agents = [{"role": None, "adresse": a["adresse"], "fil": None, "note": a.get("type"), "source": "observe"}
                  for a in (projet["agents"] if projet else [])]
        chemin = next((p["chemin"] for p in postes if p.get("chemin")), None)
        raison = i18n.t("msg.routage.reason_external", routeur=routeur, correspondance=r["correspondance"],
                        requete=requete)
        candidats.append({
            "depot": r["nom"], "titre": r["titre"] or (projet or {}).get("titre"),
            "mission": r["mission"] or (projet or {}).get("mission"), "correspondance": r["correspondance"],
            "score": r["score"], "chemin": chemin, "raison": raison, "raisons": [raison],
            "postes": postes, "agents": agents, "cite_par": r["cite_par"],
            "qualifie": bool(chemin and agents),
            "mention": None if chemin and agents else mention_a_qualifier(
                ([] if chemin else [i18n.t("msg.routage.gap_no_path")]) +
                ([] if agents else [i18n.t("msg.routage.gap_no_agent")])),
        })
    return {"candidats": candidats, "hors_perimetre": list(hors.values())}


# ---------------------------------------------------------------- inventaire externe -> postes (repo complete)
def postes_depuis_projets(projets):
    """Projets d'un annuaire (`analyser_projets`) -> vue par poste pour `planifier` :
    [{poste, vivant, depots: [{nom, nom_annuaire, chemin, coche, outils, manquant}], sessions: [{handle, role, repo}]}].
    Un projet présent sur un poste y est « coché » (déclaré dans l'annuaire) ; son nom de dépôt est le dernier segment
    du nom d'annuaire."""
    par_poste = {}
    for p in projets or []:
        for pr in p["presences"]:
            e = par_poste.setdefault(pr["poste"], {"poste": pr["poste"], "vivant": False, "depots": [], "sessions": []})
            e["vivant"] = e["vivant"] or bool(pr["en_ligne"])
            e["depots"].append({"nom": nom_court(p["nom"]), "nom_annuaire": p["nom"], "chemin": pr["chemin"],
                                "coche": True, "outils": [], "manquant": False})
        for a in p["agents"]:
            poste = a.get("poste") or (p["presences"][0]["poste"] if p["presences"] else None)
            if not poste:
                continue
            e = par_poste.setdefault(poste, {"poste": poste, "vivant": False, "depots": [], "sessions": []})
            e["sessions"].append({"handle": a["adresse"], "role": None, "repo": nom_court(p["nom"]),
                                  "type": a.get("type")})
    return [par_poste[k] for k in sorted(par_poste)]


# ---------------------------------------------------------------- remplissage (plan)
def ordonner_postes(noms_postes, vivants=(), principal=None):
    """Ordre des postes d'un dépôt : le poste principal d'abord (celui qui reste allumé, `[routage] poste_principal`),
    puis les postes en ligne, puis le reste ; alphabétique à égalité. -> liste de (poste, ordre)."""
    def cle(p):
        return (0 if principal and p == principal else 1 if p in vivants else 2, p)
    return [(p, i + 1) for i, p in enumerate(sorted(set(noms_postes), key=cle))]


def outil_principal(outils):
    """claude-code s'il est là, sinon le premier ; None si aucun (rien d'inventé)."""
    outils = [o for o in outils or [] if o]
    return "claude-code" if "claude-code" in outils else (outils[0] if outils else None)


def planifier(depots_db, postes_externes, dossiers, principal=None):
    """Plan de remplissage depuis le réel, SANS RIEN INVENTER.

    depots_db : [{nom, chemin}] déjà en base. postes_externes : `postes_depuis_projets` (vide sans annuaire).
    dossiers : [{nom, chemin}] dossiers avec `.git` trouvés sur ce poste (`principal` : son nom ; None = non rattachés).
    Rend {depots: {cle: {nom, nouveau, chemin_depot, postes: {poste: {...}}, agents: {adresse: {...}}, sources: [...]}},
    ignores: [(nom, raison)], manquants: [(poste, nom)]}.
    Un dépôt n'est créé que s'il est réellement là : déclaré dans l'annuaire, ou dossier avec `.git`."""
    plan = {}
    ignores, manquants = [], []
    existants = {}
    for d in depots_db:
        existants.setdefault(cle_depot(d["nom"]), d)

    def entree(nom):
        cle = cle_depot(nom)
        e = plan.get(cle)
        if e is None:
            base = existants.get(cle)
            e = plan[cle] = {"nom": base["nom"] if base else nom, "nouveau": base is None, "chemin_depot": None,
                             "postes": {}, "agents": {}, "sources": []}
        return e

    vivants = {p["poste"] for p in postes_externes if p["vivant"]}
    for p in postes_externes:
        for d in p["depots"]:
            if not d["nom"]:
                continue
            if d.get("manquant"):
                manquants.append((p["poste"], d["nom"]))
                continue
            if not d["coche"] and cle_depot(d["nom"]) not in existants and not any(
                    cle_depot(x["nom"]) == cle_depot(d["nom"]) for x in dossiers):
                ignores.append((d["nom"], i18n.t("msg.routage.ignored_not_listed")))
                continue
            e = entree(d["nom"])
            e["postes"][p["poste"]] = {"chemin": d["chemin"], "coche_annuaire": 1 if d["coche"] else 0,
                                       "nom_annuaire": d.get("nom_annuaire") or d["nom"],
                                       "outil": outil_principal(d.get("outils")),
                                       "note": i18n.t("msg.routage.note_seen_in_directory"), "source": "referentiel"}
            e["sources"].append("directory")
    if principal:
        for d in dossiers:
            e = entree(d["nom"])
            if principal not in e["postes"]:
                e["postes"][principal] = {"chemin": d["chemin"], "coche_annuaire": 0, "nom_annuaire": None,
                                          "outil": None, "note": i18n.t("msg.routage.note_git_folder"),
                                          "source": "referentiel"}
            e["sources"].append("git_folder")
            e["chemin_depot"] = e["chemin_depot"] or d["chemin"]
    for cle, e in plan.items():
        local = e["postes"].get(principal) if principal else None
        if local and not e["chemin_depot"]:
            e["chemin_depot"] = local["chemin"]
        for poste, ordre in ordonner_postes(e["postes"], vivants, principal):
            e["postes"][poste]["ordre"] = ordre
        for p in postes_externes:
            for s in p["sessions"]:
                repo = s.get("repo")
                if not repo or not s.get("handle"):
                    continue
                if cle_depot(repo) == cle or any(meme_depot(x.get("nom_annuaire"), repo) for x in e["postes"].values()):
                    a = e["agents"].setdefault(s["handle"], {"adresse": s["handle"], "roles": [], "types": [],
                                                             "source": "observe"})
                    if s.get("role") and s["role"] not in a["roles"]:
                        a["roles"].append(s["role"])
                    if s.get("type") and s["type"] not in a["types"]:
                        a["types"].append(s["type"])
        for a in e["agents"].values():
            a["role"] = a["roles"][0] if len(a["roles"]) == 1 else None
            a["note"] = ", ".join(a["types"]) or None
    return {"depots": plan, "ignores": ignores, "manquants": manquants}
