"""Commande d'accueil (lot N6) : `visum welcome [--short]`.

Une session d'assistant neuve part de la base seule : tout ce qu'elle doit lire en entrée, tiré de la base, sans fichier
(hors le rôle en quelques lignes, fixe, qui renvoie à README.md et à AGENTS.md, plus un complément local facultatif : `[welcome] extra_file`).
Hors `--short`, enregistre la dernière version accueillie (`reglage.version_vue`) une fois par version ; `--short` est en lecture pure.
Aucun nom en dur : le titulaire est nommé par son compte (`/me`, réglage `titulaire_nom` posé par la collecte).
"""
import os
import subprocess
from datetime import timedelta

from . import i18n, services_memoire as mem
from .noyau import depot, nouveautes, preflight as pfl, temps, triage

p = mem.p

TITULAIRE_DEFAUT = "the owner"    # nom inconnu : la collecte le lit sur le compte (`/me`) et le pose en réglage


def titulaire(con):
    """Nom du titulaire du compte, tel que la collecte l'a lu sur `/me` (réglage `titulaire_nom`) ; jamais une constante."""
    return (depot.reglage(con, "titulaire_nom") or "").strip() or i18n.t("accueil.titulaire_defaut")


RACINE_INSTALLATION = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))    # dossier qui contient le paquet `assistant`


DEPOT_URL = "https://github.com/human-in-command/visum"
DOCS = {"readme": "README.md", "agents": "AGENTS.md", "guide": "guides/ASSISTANT.md"}


def chemins_docs(racine=None, existe=os.path.isfile, version=None):
    """Référence de chacun des trois documents cités par le rôle (pur : racine et test d'existence injectés).
    Le fichier existe sous la racine d'installation : son chemin absolu ; sinon (installation par wheel) son URL GitHub
    figée sur la version installée."""
    if version is None:
        from visum import __version__ as version
    racine = os.path.abspath(racine or RACINE_INSTALLATION)
    sortie = {}
    for cle, rel in DOCS.items():
        chemin = os.path.join(racine, *rel.split("/"))
        sortie[cle] = chemin if existe(chemin) else "%s/blob/v%s/%s" % (DEPOT_URL, version, rel)
    return sortie


def role(nom, racine=None, existe=os.path.isfile, version=None):
    """Le rôle en quelques lignes, au nom du titulaire ; les documents sont cités par chemin absolu ou, à défaut, par URL (pur)."""
    docs = chemins_docs(racine, existe, version)
    return [i18n.t("accueil.role.%d" % i, nom=nom, **docs) for i in range(1, 12)]


def complement_local(conf, avertir=None):
    """Consignes propres à une installation (non publiées) : réglage `[welcome] extra_file`, un fichier texte dont
    chaque ligne non vide (hors `#`) s'ajoute au rôle. Absent ou vide : rien. Illisible : un avertissement."""
    chemin = (conf.get("welcome", "extra_file", fallback="") or "").strip() if conf is not None else ""
    if not chemin:
        return []
    chemin = os.path.expanduser(chemin)
    try:
        with open(chemin, encoding="utf-8") as f:
            lignes = [l.strip() for l in f if l.strip() and not l.lstrip().startswith("#")]
    except OSError as e:
        if avertir is not None:
            avertir(i18n.t("msg.services_accueil.extra_file_unreadable", chemin=chemin, detail=e.strerror or e))
        return []
    return [i18n.t("accueil.complement")] + lignes if lignes else []


def preflight_lignes():
    """Rappel du flux pre-flight dans la langue active."""
    return [i18n.t("accueil.preflight.%d" % i) for i in range(1, 9)]


def phrases_envoi():
    return {k: i18n.t("accueil.envoi.%s" % k) for k in ("auto", "proposition", "jamais")}


def phrases_marque():
    return {k: i18n.t("accueil.marque.%s" % k) for k in ("marquee", "ninja")}


PREFLIGHT = preflight_lignes()
PHRASE_ENVOI = phrases_envoi()
PHRASE_MARQUE = phrases_marque()


def source_parole(ligne):
    """Référence de la parole du titulaire qui porte une décision ou une leçon (« fil 12 msg 34 », « notes 42 »,
    « déclarée : oral, 07/12 »), « (non vérifiée) » ajouté si elle ne l'est pas — un accord déclaré le dit déjà ;
    None sans parole (pur). `ligne` : colonnes `parole_*` jointes."""
    if not ligne.get("parole_id"):
        return None
    from . import paroles
    parole = {"source": ligne.get("parole_source"), "canal_fil": ligne.get("parole_fil"),
              "canal_msg": ligne.get("parole_msg"), "ref_externe": ligne.get("parole_ref"),
              "citation": ligne.get("parole_citation")}
    texte = paroles.libelle(parole)
    if ligne.get("parole_statut") != "verifiee" and not paroles.est_declaree(parole):
        texte += " (%s)" % i18n.t("accueil.parole_non_verifiee")
    return texte


def ligne_accord(conf):
    """Le mode d'accord actif (`[approval] verify`) en une ligne : le mode tel qu'écrit dans la config (`none`, `notes`,
    `bridge`), puis ce qu'il veut dire (pur)."""
    from . import paroles
    return i18n.t("accueil.accord.%s" % paroles.verification(conf))


_COLONNES_PAROLE = ("pa.source AS parole_source, pa.canal_fil AS parole_fil, pa.canal_msg AS parole_msg, "
                    "pa.ref_externe AS parole_ref, pa.statut_verif AS parole_statut, pa.citation AS parole_citation")


def phrase_ligne(l):
    """Une ligne de matrice en langage clair (pur). l : dict avec canal, canal_type, personne, groupe, sujet, envoi, marque."""
    where = []
    if l.get("canal"):
        where.append(i18n.t("accueil.ligne.canal", canal=l["canal"]))
    elif l.get("canal_type"):
        where.append(i18n.t("accueil.ligne.canal_type", canal_type=l["canal_type"]))
    if l.get("personne"):
        where.append(i18n.t("accueil.ligne.personne", personne=l["personne"]))
    elif l.get("groupe"):
        where.append(i18n.t("accueil.ligne.groupe", groupe=l["groupe"]))
    if l.get("sujet"):
        where.append(i18n.t("accueil.ligne.sujet", sujet=l["sujet"]))
    cadre = " ".join(where) or i18n.t("accueil.ligne.partout")
    pe, pm = phrases_envoi(), phrases_marque()
    return "%s : %s, %s" % (cadre, pe.get(l["envoi"], l["envoi"]), pm.get(l["marque"], l["marque"]))


def _mandats(con, maintenant):
    sortie = []
    for m in depot.tous(con, "SELECT * FROM mandat WHERE etat='actif' AND (expire_le IS NULL OR expire_le>?) ORDER BY id",
                        (maintenant,)):
        lignes = depot.tous(con, """SELECT r.envoi, r.marque, r.canal_type, c.titre AS canal, pe.nom AS personne,
            g.slug AS groupe, s.libelle AS sujet FROM regle_mode r LEFT JOIN canal c ON c.id=r.canal_id
            LEFT JOIN personne pe ON pe.id=r.personne_id LEFT JOIN groupe g ON g.id=r.groupe_id
            LEFT JOIN sujet s ON s.id=r.sujet_id WHERE r.mandat_id=? ORDER BY r.id""", (m["id"],))
        sortie.append({"id": m["id"], "titre": m["titre"], "texte": m["texte"], "origine": m["origine"],
                       "supervision": m["supervision"],
                       "engagement": i18n.t("accueil.engagement_oui") if m["engagement"] else i18n.t("accueil.engagement_non"),
                       "expire_paris": p(m["expire_le"]), "regles": [phrase_ligne(l) for l in lignes]})
    return sortie


def reveils_rates(reveils):
    """The open wake-ups whose signal never got through and that nobody has acknowledged (pur, visum#127). A shadow
    wake-up is never signalled: not a failure."""
    return [r for r in reveils if not r["notify_ok"] and not r["pris_en_compte_le"] and r["detail"] != "ombre"]


def resume_a_traiter(paires):
    """Welcome counts from the shared triage list (pur, visum#24): what needs the owner (to handle and to validate) by
    urgency, plus the to_confirm / to_read sections and what to-handle hides."""
    visibles = [m for m, e in paires if e["state"] in triage.VISIBLES]
    n = {}
    for m in visibles:
        n[m.get("urgence")] = n.get(m.get("urgence"), 0) + 1
    compte = triage.compter(e for _, e in paires)
    return {"immediate": n.get("immediate", 0), "point": n.get("point", 0), "aucune": n.get("aucune", 0),
            "total": len(visibles), "a_confirmer": compte[triage.A_CONFIRMER], "a_lire": compte[triage.A_LIRE],
            "informatifs": compte[triage.INFORMATIF],
            "traites": compte[triage.TRAITE_TITULAIRE] + compte[triage.TRAITE_AUTO],
            "voir": "`%s to-handle`" % i18n.prog()}


def _a_traiter(con):
    from . import services_triage
    return resume_a_traiter(services_triage.liste(con))


def _personnes_cles(con, maintenant, limite, avec_historique=True):
    depuis = temps.vers_utc_iso(temps.analyser(maintenant) - timedelta(days=14))
    rows = depot.tous(con, """SELECT * FROM v_index WHERE nom IS NOT NULL AND (dossiers_ouverts>0 OR a_repondre>0
        OR derniere_interaction>=?) AND personne_id NOT IN (SELECT id FROM personne WHERE est_titulaire=1) ORDER BY dossiers_ouverts DESC, a_repondre DESC,
        derniere_interaction DESC LIMIT ?""", (depuis, limite))
    hist = mem.historique_personnes(con, [r["personne_id"] for r in rows], ("fonction", "organisation")) if avec_historique else {}
    return [{"nom": r["nom"], "slug": r["slug"], "fonction": r["fonction"], "organisation": r["organisation"],
             "confiance": r["confiance"] or "a_qualifier", "dossiers_ouverts": r["dossiers_ouverts"],
             "a_repondre": r["a_repondre"], "derniere_interaction": p(r["derniere_interaction"]),
             **({"historique": hist[r["personne_id"]]} if r["personne_id"] in hist else {})} for r in rows]


def ligne_recherche(con, ctx):
    from . import services_recherche
    return services_recherche.ligne_etat(con, ctx)


def ligne_apprentissage(con, ctx, court=False):
    from . import services_apprentissage
    return services_apprentissage.bloc_proactif(con, ctx, seulement_si_du=False, court=court)


def version_installee():
    """Version installée de Visum (sans préfixe `v`)."""
    from visum import __version__
    return nouveautes.normaliser_version(__version__)


def titres_git(version_vue, version_courante, racine=None):
    """Sujets des commits locaux (`git log vA..vB --format=%s`) quand l'installation est un clone git.
    Aucun appel réseau ; rend None hors clone git ou si les tags ne sont pas disponibles localement."""
    dossier = os.path.abspath(racine or RACINE_INSTALLATION)
    if not os.path.exists(os.path.join(dossier, ".git")):
        return None
    tag_a = nouveautes.tag_version(version_vue)
    tag_b = nouveautes.tag_version(version_courante)
    if not tag_a or not tag_b:
        return None
    try:
        res = subprocess.run(
            ["git", "log", "%s..%s" % (tag_a, tag_b), "--format=%s"],
            cwd=dossier,
            capture_output=True,
            text=True,
            stdin=subprocess.DEVNULL,
            timeout=5,
        )
    except (OSError, subprocess.SubprocessError):
        return None
    if res.returncode != 0:
        return None
    return res.stdout.splitlines()


def gerer_version_vue(con, court, par="assistant", lire=None, ecrire=None, lire_git=None, version=None):
    """Construit la section `nouveautes` si la version installée est plus récente que la dernière accueillie,
    puis met à jour `reglage.version_vue` hors `--short` (seulement si la version change)."""
    lire = lire or depot.reglage
    ver_inst = nouveautes.normaliser_version(version or version_installee())
    ver_vue = nouveautes.normaliser_version(lire(con, nouveautes.CLE_VERSION_VUE))
    bloc = None
    if nouveautes.est_plus_recente(ver_inst, ver_vue):
        titres = (lire_git or titres_git)(ver_vue, ver_inst)
        bloc = nouveautes.section(ver_vue, ver_inst, titres=titres, court=court)
    if not court and ver_inst and ver_vue != ver_inst:
        if ecrire is not None:
            ecrire(con, nouveautes.CLE_VERSION_VUE, ver_inst, par)
        else:
            with depot.transaction(con):
                depot.poser_reglage(con, nouveautes.CLE_VERSION_VUE, ver_inst, par=par)
    return bloc


def cmd_accueil(con, args, ctx):
    court = bool(args.get("court"))
    maintenant = ctx.maintenant()
    bloc_nouveautes = gerer_version_vue(con, court, par=ctx.par)
    reveils = depot.tous(con, "SELECT * FROM reveil WHERE suite IS NULL ORDER BY id")
    rates = reveils_rates(reveils)
    incertains = depot.tous(con, "SELECT id, type, le, canal_id, message_id FROM envoi WHERE simule=0 AND http IS NULL AND "
                                 "ref_message IS NULL ORDER BY id")
    decisions = depot.tous(con, "SELECT d.*, " + _COLONNES_PAROLE + " FROM decision d LEFT JOIN parole pa ON "
                                "pa.id=d.parole_id WHERE d.valide_au IS NULL AND d.categorie IN "
                                "('conduite','organisation','outil') ORDER BY d.id")
    lecons = depot.tous(con, "SELECT l.id, l.categorie, l.texte, l.parole_id, " + _COLONNES_PAROLE + " FROM lecon l "
                             "LEFT JOIN parole pa ON pa.id=l.parole_id WHERE l.statut='active' ORDER BY l.id")
    styles = depot.un(con, "SELECT COUNT(*) AS n FROM style_titulaire WHERE statut='propose' AND valide_au IS NULL")["n"]
    from . import services_fusion       # visum#144 : suggestions « peut-être la même personne »
    doublons = services_fusion.nombre_suggestions(con)
    from . import services_suivi        # visum#26 : the follow-up rules replace the urgency rules
    suivi_regles = services_suivi.lister(con)
    groupes = services_suivi.ligne_groupes(services_suivi.groupes_sans_decision(con, maintenant))       # visum#134
    from . import services_rythme       # visum#174
    rythmes = services_rythme.vue(con, maintenant)
    texte_role = role(titulaire(con)) + complement_local(ctx.conf, ctx.avertissements.append)
    sortie = {
        "titulaire": titulaire(con),
        **({"nouveautes": bloc_nouveautes} if bloc_nouveautes is not None else {}),
        "role": (texte_role[:4] + texte_role[11:]) if court else texte_role,   # le complément local reste en court
        "phase": depot.reglage(con, "phase"),
        "interrupteur_auto": i18n.t("accueil.interrupteur_coupe") if depot.reglage(con, "auto_suspendu") == "1" else i18n.t("accueil.interrupteur_actif"),
        "verification_accord": ligne_accord(ctx.conf),
        "mandats_actifs": _mandats(con, maintenant),
        "reveils_ouverts": [{"id": r["id"], "motif": r["motif"], "le": p(r["le"]), "pris_en_compte": bool(r["pris_en_compte_le"])}
                            for r in reveils],
        **({"reveils_rates": [{"id": r["id"], "motif": r["motif"], "le": p(r["le"]),
                               "voir": "`%s wakeup show %d`" % (i18n.prog(), r["id"])} for r in rates]} if rates else {}),
        "a_traiter": _a_traiter(con),
        **({"fiches_a_rapprocher": "%d (`%s person duplicates`)" % (doublons, i18n.prog())} if doublons else {}),
        **({"groupes_a_decider": groupes} if groupes else {}),
        **({"rythmes_reveil": rythmes} if rythmes else {}),
        "styles_a_valider": styles,
        "envois_incertains": [{"envoi": e["id"], "type": e["type"], "le": p(e["le"]), "canal": e["canal_id"],
                               "message": e["message_id"]} for e in incertains],
        "recherche": ligne_recherche(con, ctx),
        "apprentissage": ligne_apprentissage(con, ctx, court=court),
        "preflight": preflight_lignes(),
        "rappel_engagement": pfl.RAPPEL_ENGAGEMENT,
    }
    if court:
        sortie.update({"decisions": len(decisions), "lecons_actives": len(lecons), "regles_suivi": len(suivi_regles),
                       "personnes_cles": len(_personnes_cles(con, maintenant, 15, avec_historique=False)),
                       "suite": i18n.t("accueil.suite")})
        return sortie
    hist_dec = mem.historique_decisions(con, [d["id"] for d in decisions if d.get("remplace_id") is not None])
    hist_lec = mem.historique_lecons(con, [l["id"] for l in lecons])
    sortie.update({
        "decisions": [{"id": d["id"], "categorie": d["categorie"], "texte": d["texte"], "dite_le": p(d["dite_le"]),
                       "portee": ("%s:%s" % (d["portee_table"], d["portee_id"])) if d["portee_table"] else None,
                       "parole": source_parole(d), "ticket": d["ticket"],
                       **({"historique": hist_dec[d["id"]]} if d["id"] in hist_dec else {})} for d in decisions],
        "lecons_actives": [{"id": l["id"], "categorie": l["categorie"], "texte": l["texte"],
                            "parole": source_parole(l),
                            **({"historique": hist_lec[l["id"]]} if l["id"] in hist_lec else {})} for l in lecons],
        "personnes_cles": _personnes_cles(con, maintenant, 15),
        "regles_suivi": [{"id": r["id"], "axe": r["axe"], "cible": r["cible"], "niveau": r["niveau"]} for r in suivi_regles],
    })
    return sortie


COMMANDES = [
    {"nom": "accueil",
     "aide": "everything a fresh session must read from the database (role, mandates, wake-ups, decisions, lessons, pre-flight)",
     "args": [("--court", {"action": "store_true", "help": "short version: counts instead of full lists"})],
     "fn": cmd_accueil},
]
