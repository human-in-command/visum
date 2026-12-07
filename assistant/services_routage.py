"""Routage : `router`, `depot lister|voir|qualifier|completer`, `routage couverture`, `sujet depot`.

`router` demande au routeur actif (`assistant/routeurs/`, `[routage] routeur`) qui gère un sujet, une personne, un
message ou un texte, et rend des DONNÉES (dépôt, chemin, postes et replis, agent habituel, fil), JAMAIS une commande de
lancement : l'agent compose lui-même la commande avec l'outil du moment. Si le routeur échoue, le repli
(`[routage] repli`, `base` par défaut) répond, avec un avertissement.

Lectures pures (`router`, `depot lister|voir`, `routage couverture`, `depot completer --a-sec`) : aucune écriture.
`depot completer` remplit depuis le réel (l'inventaire du routeur, les dossiers git de `[routage] dossiers`) et ne
devine rien ; un champ qui vient du titulaire (`dit_titulaire`) n'est jamais écrasé par le remplissage.
"""
import glob
import os
import platform

from . import i18n, paroles
from .erreurs import ErreurExterne, ErreurUsage
from .noyau import depot, routage
from .routeurs import base as routeur_base, registre
from .services_memoire import resoudre_personne, trouver_sujet

SOURCES_ECRITURE = ("referentiel", "dit_titulaire", "suppose")


# ---------------------------------------------------------------- lecture des données
def _depot_par_nom(con, ref):
    ref = str(ref).strip()
    d = depot.un(con, "SELECT * FROM depot WHERE valide_au IS NULL AND id=?", (int(ref),)) if ref.isdigit() else \
        depot.un(con, "SELECT * FROM depot WHERE valide_au IS NULL AND nom=?", (ref,))
    if d is None:
        for x in depot.tous(con, "SELECT * FROM depot WHERE valide_au IS NULL"):
            if routage.cle_depot(x["nom"]) == routage.cle_depot(ref):
                return x
        raise ErreurUsage(i18n.t("msg.routage.repo_not_found", depot=ref), code="introuvable")
    return d


def _env(con, ctx, lanceur=None):
    return {"con": con, "conf": ctx.conf, "avertir": ctx.avertir, "lanceur": lanceur}


# ---------------------------------------------------------------- router
def _demande(con, args, ctx):
    """La demande à router, depuis --personne, --sujet, --message et --texte (format de `noyau/routage.py`)."""
    personne = sujet = message = None
    textes = []
    canal_type = None
    if args.get("message"):
        message = depot.un(con, "SELECT * FROM message WHERE id=?", (int(args["message"]),))
        if message is None:
            raise ErreurUsage(i18n.t("msg.routage.message_not_found", id=args["message"]), code="message_introuvable")
        canal = depot.un(con, "SELECT * FROM canal WHERE id=?", (message["canal_id"],))
        canal_type = canal["type"] if canal else None
        textes.append("%s %s" % (message["objet"] or "", (message["corps_texte"] or "")[:3000]))
        if message["sujet_id"]:
            sujet = depot.un(con, "SELECT * FROM sujet WHERE id=?", (message["sujet_id"],))
        if message["auteur_personne_id"]:
            personne = depot.un(con, "SELECT * FROM personne WHERE id=?", (message["auteur_personne_id"],))
            if personne and personne["est_titulaire"]:
                personne = None
    if args.get("personne"):
        personne = resoudre_personne(con, args["personne"], ctx)
    if args.get("sujet"):
        sujet = trouver_sujet(con, args["sujet"])
    texte_libre = (args.get("texte") or "").strip() or None
    if texte_libre:
        textes.append(texte_libre)
    if not (personne or sujet or textes):
        raise ErreurUsage(i18n.t("msg.routage.route_needs_input"))
    sujets_perso = depot.tous(con, """SELECT s.id AS sujet_id, s.slug, s.libelle FROM personne_sujet ps
        JOIN sujet s ON s.id=ps.sujet_id WHERE ps.personne_id=? AND ps.valide_au IS NULL""",
                              (personne["id"],)) if personne else []
    return {
        "personne": {"id": personne["id"], "slug": personne["slug"], "sujets": sujets_perso} if personne else None,
        "sujet": {"id": sujet["id"], "slug": sujet["slug"], "libelle": sujet["libelle"],
                  "mots_cles": sujet["mots_cles"] if "mots_cles" in sujet.keys() else None} if sujet else None,
        "message": {"id": message["id"], "objet": message["objet"], "canal_type": canal_type} if message else None,
        "texte": " ".join(textes) or None,
        "texte_libre": texte_libre,
    }


def _completer_depuis_base(con, candidats):
    """Candidats d'un routeur externe : un dépôt aussi connu en base y prend son nom et son agent habituel (curé à la
    main, avec son fil), plutôt que le premier agent vu par l'annuaire. Lecture seule."""
    depots = depot.tous(con, "SELECT id, nom FROM depot WHERE valide_au IS NULL")
    for c in candidats:
        connu = next((d for d in depots if routage.meme_depot(d["nom"], c["depot"])), None)
        c["depot_base"] = connu["nom"] if connu else None
        if connu:
            agents = [routage.agent_sortie(a) for a in routeur_base.agents_en_cours(con, connu["id"])]
            if agents:
                c["agent"] = routage.agent_principal(agents)
                if not c["qualifie"] and c.get("chemin"):
                    c["qualifie"], c["mention"] = True, None


def router(con, args, ctx, lanceur=None):
    demande = _demande(con, args, ctx)
    env = _env(con, ctx, lanceur)
    routeur = registre.actif(ctx.conf)
    repli_de = None
    try:
        res = routeur.qui_gere(demande, env)
    except ErreurExterne as e:
        secours = registre.repli(ctx.conf, routeur)
        if secours is None:
            raise
        ctx.avertir(i18n.t("msg.routage.fallback", routeur=routeur.NOM, repli=secours.NOM, detail=e))
        repli_de, routeur = routeur.NOM, secours
        res = routeur.qui_gere(demande, env)
    candidats = res.get("candidats") or []
    if routeur.NOM != routeur_base.NOM:
        _completer_depuis_base(con, candidats)
    non_qualifie = list(res.get("non_qualifie") or [])
    for c in candidats:
        if not c["qualifie"]:
            non_qualifie.append({"type": "depot_a_qualifier", "ref": c["depot"], "detail": c["mention"]})
    if not candidats and not any(n["type"] in ("sujet_sans_depot", "personne_sans_sujet") for n in non_qualifie):
        non_qualifie.append({"type": "aucun_candidat", "ref": "-", "detail": i18n.t("msg.routage.no_candidate")})
    sortie = {
        "routeur": routeur.NOM, "repli_de": repli_de,
        "entree": {"personne": (demande["personne"] or {}).get("slug"), "sujet": (demande["sujet"] or {}).get("slug"),
                   "message": (demande["message"] or {}).get("id"),
                   "canal_type": (demande["message"] or {}).get("canal_type"), "texte": demande["texte_libre"]},
        "candidats": [{k: c.get(k) for k in ("depot", "depot_base", "titre", "mission", "correspondance", "chemin",
                                              "score", "raison", "raisons", "qualifie", "mention", "postes", "agent",
                                              "cite_par") if k in c} for c in candidats],
        "non_qualifie": non_qualifie,
        "rappel": i18n.t("msg.routage.data_only"),
    }
    if res.get("requetes"):
        sortie["requetes"] = res["requetes"]
    if res.get("hors_perimetre"):
        sortie["hors_perimetre"] = res["hors_perimetre"]
    return sortie


# ---------------------------------------------------------------- depot lister / voir
def _resume_depot(d, postes, agents):
    manques = routage.lacunes(d, postes, agents)
    return {"id": d["id"], "nom": d["nom"], "statut_routage": d["statut_routage"], "chemin": d["chemin"],
            "postes": ["%s:%s" % (p["ordre"], p["poste"]) for p in postes],
            "agents": [a["adresse"] for a in agents], "manque": manques,
            "pseudo": routage.est_pseudo(d["nom"])}


def depot_lister(con, args, ctx):
    postes, agents = {}, {}
    for p in routeur_base.postes_en_cours(con):
        postes.setdefault(p["depot_id"], []).append(p)
    for a in routeur_base.agents_en_cours(con):
        agents.setdefault(a["depot_id"], []).append(a)
    lignes = []
    for d in depot.tous(con, "SELECT * FROM depot WHERE valide_au IS NULL ORDER BY nom"):
        r = _resume_depot(d, postes.get(d["id"], []), agents.get(d["id"], []))
        if args.get("statut") and r["statut_routage"] != args["statut"]:
            continue
        lignes.append(r)
    return {"depots": lignes, "qualifies": sum(1 for r in lignes if r["statut_routage"] == "qualifie"),
            "a_qualifier": sum(1 for r in lignes if r["statut_routage"] != "qualifie")}


def depot_voir(con, args, ctx):
    d = _depot_par_nom(con, args["depot"])
    postes, agents = routeur_base.postes_en_cours(con, d["id"]), routeur_base.agents_en_cours(con, d["id"])
    sujets = depot.tous(con, """SELECT s.slug, sd.rang, sd.raison, sd.source FROM sujet_depot sd JOIN sujet s ON s.id=sd.sujet_id
        WHERE sd.depot_id=? AND sd.valide_au IS NULL ORDER BY s.slug""", (d["id"],))
    return {"depot": {k: d[k] for k in ("id", "nom", "chemin", "traite", "indices", "statut_routage")},
            "postes": postes, "agents": agents, "sujets": sujets, "manque": routage.lacunes(d, postes, agents)}


# ---------------------------------------------------------------- écriture : qualifier / completer
def _source_et_parole(con, ctx, args):
    source = args.get("source") or "suppose"     # sans précision : jamais présenté comme fiable
    if source not in SOURCES_ECRITURE:
        raise ErreurUsage(i18n.t("msg.routage.bad_source", choix=", ".join(SOURCES_ECRITURE)))
    parole_id = paroles.exiger(con, ctx, args.get("parole")) if source == "dit_titulaire" else None   # avant toute écriture
    if source == "dit_titulaire" and parole_id is None:
        raise ErreurUsage(i18n.t("msg.routage.source_needs_approval"))
    return source, parole_id


def _recalculer_statut(con, depot_id, par):
    st = routage.statut_calcule(routeur_base.postes_en_cours(con, depot_id), routeur_base.agents_en_cours(con, depot_id))
    depot.modifier(con, "depot", depot_id, {"statut_routage": st}, par=par)
    return st


def _poser_poste(con, depot_id, poste, valeurs, source, parole_id, par):
    """Nouvelle version d'une ligne depot_poste ; une ligne `dit_titulaire` n'est écrasée que par une autre parole."""
    courant = depot.un(con, "SELECT * FROM depot_poste WHERE depot_id=? AND poste=? AND valide_au IS NULL", (depot_id, poste))
    if courant and courant["source"] == "dit_titulaire" and source != "dit_titulaire":
        return "conserve_dit_titulaire"
    # les champs non fournis gardent leur valeur en cours
    base = {k: courant[k] for k in ("ordre", "chemin", "coche_annuaire", "nom_annuaire", "outil", "modele", "note")} \
        if courant else {"ordre": 1, "coche_annuaire": 0}
    base.update({k: v for k, v in valeurs.items() if v is not None})
    base.update({"source": source, "parole_id": parole_id})
    _, cree = depot.versionner(con, "depot_poste", {"depot_id": depot_id, "poste": poste}, base, par=par, parole_id=parole_id)
    return "ecrit" if cree else "inchange"


def _poser_agent(con, depot_id, adresse, valeurs, source, parole_id, par):
    courant = depot.un(con, "SELECT * FROM depot_agent WHERE depot_id=? AND adresse=? AND valide_au IS NULL",
                       (depot_id, adresse))
    if courant and courant["source"] == "dit_titulaire" and source != "dit_titulaire":
        return "conserve_dit_titulaire"
    base = {k: courant[k] for k in ("role", "fil", "note")} if courant else {}
    base.update({k: v for k, v in valeurs.items() if v is not None})
    base.update({"source": source, "parole_id": parole_id})
    _, cree = depot.versionner(con, "depot_agent", {"depot_id": depot_id, "adresse": adresse}, base, par=par,
                               parole_id=parole_id)
    return "ecrit" if cree else "inchange"


def depot_qualifier(con, args, ctx):
    source, parole_id = _source_et_parole(con, ctx, args)
    d = _depot_par_nom(con, args["depot"])
    if args.get("poste") is None and any(args.get(k) is not None for k in ("ordre", "chemin", "nom_annuaire", "outil",
                                                                           "modele", "coche_annuaire")):
        raise ErreurUsage(i18n.t("msg.routage.machine_options_need_machine"))
    if args.get("adresse") is None and any(args.get(k) is not None for k in ("role", "fil")):
        raise ErreurUsage(i18n.t("msg.routage.agent_options_need_address"))
    if args.get("poste") is None and args.get("adresse") is None:
        raise ErreurUsage(i18n.t("msg.routage.nothing_to_qualify"))
    faits = []
    with depot.transaction(con):
        if args.get("poste"):
            coche = None if args.get("coche_annuaire") is None else int(args["coche_annuaire"])
            faits.append(("poste " + args["poste"], _poser_poste(con, d["id"], args["poste"], {
                "ordre": args.get("ordre"), "chemin": args.get("chemin"), "nom_annuaire": args.get("nom_annuaire"),
                "outil": args.get("outil"), "modele": args.get("modele"), "coche_annuaire": coche,
                "note": args.get("note")}, source, parole_id, ctx.par)))
        if args.get("adresse"):
            faits.append(("agent " + args["adresse"], _poser_agent(con, d["id"], args["adresse"], {
                "role": args.get("role"), "fil": args.get("fil"), "note": args.get("note")},
                source, parole_id, ctx.par)))
        statut = _recalculer_statut(con, d["id"], ctx.par)
    return {"depot": d["nom"], "faits": [{"quoi": q, "resultat": r} for q, r in faits], "statut_routage": statut,
            "manque": routage.lacunes(d, routeur_base.postes_en_cours(con, d["id"]),
                                      routeur_base.agents_en_cours(con, d["id"]))}


def sujet_depot(con, args, ctx):
    source, parole_id = _source_et_parole(con, ctx, args)
    s = trouver_sujet(con, args["sujet"])
    d = _depot_par_nom(con, args["depot"])
    rang = args.get("rang") or 1
    if rang < 1:
        raise ErreurUsage(i18n.t("msg.routage.rank_starts_at_one"))
    with depot.transaction(con):
        courant = depot.un(con, "SELECT * FROM sujet_depot WHERE sujet_id=? AND depot_id=? AND valide_au IS NULL",
                           (s["id"], d["id"]))
        if courant and courant["source"] == "dit_titulaire" and source != "dit_titulaire":
            return {"sujet": s["slug"], "depot": d["nom"], "resultat": "conserve_dit_titulaire"}
        valeurs = {"rang": rang, "raison": args.get("raison") if args.get("raison") is not None else
                   (courant["raison"] if courant else None), "source": source, "parole_id": parole_id}
        _, cree = depot.versionner(con, "sujet_depot", {"sujet_id": s["id"], "depot_id": d["id"]}, valeurs,
                                   par=ctx.par, parole_id=parole_id)
        if rang == 1:
            depot.modifier(con, "sujet", s["id"], {"depot_id": d["id"]}, par=ctx.par, parole_id=parole_id)
    return {"sujet": s["slug"], "depot": d["nom"], "rang": rang, "resultat": "ecrit" if cree else "inchange"}


def routage_couverture(con, args, ctx):
    sd = routeur_base.sujets_depots(con)
    avec = {l["sujet_id"] for l in sd}
    sujets_sans = [{"slug": s["slug"], "libelle": s["libelle"], "perimetre": s["perimetre"]} for s in depot.tous(
        con, "SELECT slug, libelle, perimetre FROM sujet ORDER BY slug") if s["slug"] not in
        {l["slug"] for l in sd}]
    postes = {p["depot_id"] for p in routeur_base.postes_en_cours(con)}
    agents = {a["depot_id"] for a in routeur_base.agents_en_cours(con)}
    depots = [d for d in depot.tous(con, "SELECT * FROM depot WHERE valide_au IS NULL ORDER BY nom")
              if not routage.est_pseudo(d["nom"])]
    sans_sujet = [d["nom"] for d in depots if d["id"] not in {l["depot_id"] for l in sd}]
    routeur = registre.actif(ctx.conf)
    secours = registre.repli(ctx.conf, routeur)
    return {
        "routeur": routeur.NOM, "repli": secours.NOM if secours else None,
        "sujets": {"total": len(avec) + len(sujets_sans), "avec_depot": len(avec), "sans_depot": sujets_sans},
        "depots": {"total": len(depots), "qualifies": sum(1 for d in depots if d["statut_routage"] == "qualifie"),
                   "sans_poste": [d["nom"] for d in depots if d["id"] not in postes],
                   "sans_agent": [d["nom"] for d in depots if d["id"] not in agents],
                   "sans_sujet": sans_sujet},
    }


# ---------------------------------------------------------------- depot completer
def motifs_dossiers(conf):
    """`[routage] dossiers` : motifs glob séparés par des virgules (vide : aucun dossier parcouru)."""
    brut = registre.reglage(conf, "dossiers")
    return [m.strip() for m in brut.split(",") if m.strip()]


def poste_principal(conf):
    """`[routage] poste_principal` : le nom de ce poste, rangé en premier ; défaut : le nom d'hôte."""
    return registre.reglage(conf, "poste_principal") or platform.node() or None


def trouver_dossiers_git(motifs):
    """Dossiers correspondant aux motifs qui portent un `.git` (fichier ou dossier). Lecture seule."""
    vus, out = set(), []
    for motif in motifs:
        for chemin in sorted(glob.glob(os.path.expanduser(motif))):
            if chemin in vus or not os.path.isdir(chemin):
                continue
            vus.add(chemin)
            if os.path.exists(os.path.join(chemin, ".git")):
                out.append({"nom": os.path.basename(chemin.rstrip(os.sep)), "chemin": chemin})
    return out


def _inventaire(con, ctx, lanceur=None):
    """Vue par poste de l'annuaire du routeur actif ; [] s'il n'en a pas, ou s'il échoue (avertissement)."""
    routeur = registre.actif(ctx.conf)
    lire = getattr(routeur, "inventaire", None)
    if not callable(lire):
        return []
    try:
        return lire(_env(con, ctx, lanceur)) or []
    except ErreurExterne as e:
        ctx.avertir(i18n.t("msg.routage.inventory_unavailable", routeur=routeur.NOM, detail=e))
        return []


def depot_completer(con, args, ctx, lanceur=None, dossiers=None):
    postes_externes = _inventaire(con, ctx, lanceur)
    if dossiers is None:
        dossiers = trouver_dossiers_git(motifs_dossiers(ctx.conf))
    principal = poste_principal(ctx.conf)
    existants = depot.tous(con, "SELECT nom, chemin FROM depot WHERE valide_au IS NULL")
    plan = routage.planifier(existants, postes_externes, dossiers, principal)
    home = os.path.expanduser("~")
    resume = {"dossiers_git": len(dossiers), "postes_annuaire": [p["poste"] for p in postes_externes],
              "poste_principal": principal, "a_sec": bool(args.get("a_sec"))}
    totaux = {"depots_crees": 0, "postes": 0, "agents": 0, "inchanges": 0, "conserves_dit_titulaire": 0}
    detail = []

    def compter(res):
        if res == "ecrit":
            return 1
        if res == "conserve_dit_titulaire":
            totaux["conserves_dit_titulaire"] += 1
        else:
            totaux["inchanges"] += 1
        return 0

    if args.get("a_sec"):
        for e in plan["depots"].values():
            detail.append({"depot": e["nom"], "nouveau": e["nouveau"], "postes": sorted(e["postes"]),
                           "agents": sorted(e["agents"]), "sources": sorted(set(e["sources"]))})
    else:
        with depot.transaction(con):
            for e in plan["depots"].values():
                d = depot.un(con, "SELECT * FROM depot WHERE nom=? AND valide_au IS NULL", (e["nom"],))
                chemin_depot = e["chemin_depot"]
                if chemin_depot and home and chemin_depot.startswith(home + os.sep):
                    chemin_depot = "~" + chemin_depot[len(home):]
                if d is None:
                    did = depot.inserer(con, "depot", {"nom": e["nom"], "chemin": chemin_depot, "valide_du": ctx.maintenant()},
                                        par=ctx.par, tracer=True)
                    totaux["depots_crees"] += 1
                else:
                    did = d["id"]
                    if chemin_depot and not d["chemin"]:
                        depot.modifier(con, "depot", did, {"chemin": chemin_depot}, par=ctx.par)
                for poste, v in e["postes"].items():
                    totaux["postes"] += compter(_poser_poste(con, did, poste, {
                        k: v.get(k) for k in ("ordre", "chemin", "coche_annuaire", "nom_annuaire", "outil", "note")},
                        "referentiel", None, ctx.par))
                for adresse, a in e["agents"].items():
                    totaux["agents"] += compter(_poser_agent(con, did, adresse, {"role": a["role"], "note": a["note"]},
                                                              "observe", None, ctx.par))
                detail.append({"depot": e["nom"], "nouveau": d is None, "statut_routage": _recalculer_statut(con, did, ctx.par)})
        # un poste absent du réel reste tel quel : jamais effacé ici
    bilan = None
    if not args.get("a_sec"):
        r = depot_lister(con, {}, ctx)
        bilan = {"qualifies": r["qualifies"], "a_qualifier": r["a_qualifier"],
                 "a_qualifier_noms": [x["nom"] for x in r["depots"] if x["statut_routage"] != "qualifie"
                                      and not x["pseudo"]]}
    return {"resume": resume, "totaux": totaux, "bilan": bilan, "detail": detail,
            "ignores": [{"depot": n, "raison": r} for n, r in plan["ignores"]],
            "manquants_sur_poste": [{"poste": p, "depot": n} for p, n in plan["manquants"]]}


# ---------------------------------------------------------------- registre des commandes
_PAROLE = ("--parole", {"help": "the owner's approval, e.g. \"notes <id>\" (required by --source stated_by_owner)"})

COMMANDES = [
    {"nom": "router", "aide": "who handles a topic, person, message or text: repository, machines, agent (DATA only, "
                              "never a launch command)",
     "args": [("--personne", {}), ("--sujet", {"help": "slug or id"}), ("--message", {"help": "message row id"}),
              ("--texte", {"help": "free text to route (asked as is to an external router)"})],
     "fn": router},
    {"nom": "depot lister", "aide": "repositories, their routing status, machines and agents",
     "args": [("--statut", {"choices": ("qualifie", "a_qualifier")})], "fn": depot_lister},
    {"nom": "depot voir", "aide": "one repository: machines (order, fallbacks), agents, topics, what is missing",
     "args": [("depot", {"help": "name or id"})], "fn": depot_voir},
    {"nom": "depot qualifier", "aide": "set a machine and/or an agent of a repository (stated_by_owner requires an "
                                       "approval)",
     "args": [("depot", {}), ("--poste", {"help": "machine name"}), ("--ordre", {"type": int}),
              ("--chemin", {}), ("--nom-annuaire", {"help": "the repository's name in the project directory"}),
              ("--coche-annuaire", {"type": int, "choices": (0, 1)}), ("--outil", {}),
              ("--modele", {}), ("--note", {}), ("--role", {}), ("--adresse", {"help": "agent address, e.g. "
                                                                                     "repo-agent@machine"}),
              ("--fil", {"type": int}), ("--source", {"choices": SOURCES_ECRITURE}), _PAROLE],
     "fn": depot_qualifier},
    {"nom": "depot completer", "aide": "fill repositories from live sources (the router's directory, git folders of "
                                       "[routage] dossiers) without guessing",
     "args": [("--a-sec", {"action": "store_true", "help": "show what would be done, write nothing"})],
     "fn": depot_completer},
    {"nom": "routage couverture", "aide": "active router; topics without a repository, repositories without a machine, "
                                          "an agent or a topic",
     "args": [], "fn": routage_couverture},
    {"nom": "sujet depot", "aide": "link a topic to a repository (rank 1 = primary; several repositories possible)",
     "args": [("sujet", {}), ("depot", {}), ("--rang", {"type": int, "default": 1}), ("--raison", {}),
              ("--source", {"choices": SOURCES_ECRITURE}), _PAROLE], "fn": sujet_depot},
]
