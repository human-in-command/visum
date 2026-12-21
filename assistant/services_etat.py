"""Services de lecture et de tenue : état, réveils, à-traiter, messages, pièces, contexte.

Le SQL vit ici ; la mise en forme est isolée en fonctions pures (testées dans tests/test_services_lecture.py).
Écritures : `depot.*` dans `depot.transaction`, seulement pour la prise en compte d'un réveil, le statut
d'un message, la marque « pièce lue », la remise à jour de l'id Graph d'un mail déplacé (:
`piece lire`, `piece lister`, `message voir --frais` sur un id périmé), les pièces listées à la demande (`piece lister`) et la clôture d'un point (`clore_point`). Une lecture ne
change jamais l'état (exceptions voulues : `reveil voir`, `piece lire`, `message voir --frais` sur un id Graph
périmé) ; le README les liste.
"""
import os
import re
from datetime import timedelta

from . import collecte, coupure, i18n, plateforme, services_brief, services_memoire as mem, services_rule, services_triage
from .connecteurs import registre
from .connecteurs.base import CORPS_MAX
from .erreurs import ErreurUsage
from . import services_memory_prompts, services_mise_en_service, services_qualification, services_sans_reponse, \
    services_suite
from .noyau import (a_savoir as pur_savoir, actions_requises as ar_pur, citation, conversations as conv, depot,
                    dossiers as dossiers_mod, lecture, nouveautes, points, qualification as qualif_pur, regles,
                    reglages, routage as routage_pur, temps, triage)
from .noyau import emetteur as em
from .noyau.texte import meme_corps

p = mem.p
apercu = mem.apercu

STATUTS_MESSAGE = ("nouveau", "a_lire", "a_repondre", "propose", "envoye", "clos", "ignore")
STATUTS_OUVERTS = ("nouveau", "a_lire", "a_repondre", "propose")
RAISON_REVEIL_CLOS = "wakeup_closed"
RANG_URGENCE = {"immediate": 0, "point": 1, "aucune": 2}
DOSSIER_PIECES = plateforme.dossier_pieces()      # Windows : %LOCALAPPDATA%\\assistant\\pieces


def chemin_ecritures():
    """`ecritures.log` : ASSISTANT_ECRITURES_LOG d'abord, sinon le défaut du système."""
    return os.environ.get("ASSISTANT_ECRITURES_LOG") or plateforme.chemin_ecritures_log()


def chemin_pieces():
    """Dossier des pièces téléchargées : ASSISTANT_PIECES d'abord, sinon le défaut du système."""
    return os.environ.get("ASSISTANT_PIECES") or DOSSIER_PIECES


# ---------------------------------------------------------------- aides pures
def cle_tri_a_traiter(m):
    """Urgence (immédiate d'abord), puis ancienneté (le plus vieux d'abord), puis id."""
    return (RANG_URGENCE.get(m.get("urgence"), 3), m.get("recu_le") or "", m.get("id") or 0)


def trier_a_traiter(messages):
    return sorted(messages, key=cle_tri_a_traiter)


def selectionner_messages_reveil_ouverts(messages, ids_reveil=None, statut_cible=None):
    """Messages d'un réveil encore ouverts (`STATUTS_OUVERTS`), prêts à être qualifiés à `statut_cible` (pur).

    - Si `ids_reveil` est fourni, ne retient que les messages dont l'`id` appartient à cet ensemble.
    - Ne retient que les messages dont le statut est dans `STATUTS_OUVERTS` (jamais clos, envoyés ou ignorés).
    - Si `statut_cible` est fourni, écarte les messages qui portent déjà ce statut (rien à réécrire).
    - Dédoublonne par `id` en gardant l'ordre d'arrivée.
    """
    autorises = set(ids_reveil) if ids_reveil is not None else None
    vus = set()
    sortie = []
    for m in messages or ():
        mid = m.get("id")
        if mid is None or mid in vus:
            continue
        if autorises is not None and mid not in autorises:
            continue
        vus.add(mid)
        statut = m.get("statut")
        if statut not in STATUTS_OUVERTS:
            continue
        if statut_cible is not None and statut == statut_cible:
            continue
        sortie.append(m)
    return sortie


def bornes_jour_paris(maintenant_iso):
    """(début, fin) UTC ISO du jour local qui contient `maintenant_iso`."""
    d = temps.vers_local(maintenant_iso).replace(tzinfo=None, hour=0, minute=0, second=0, microsecond=0)
    return temps.vers_utc_iso(temps.localiser(d)), temps.vers_utc_iso(temps.localiser(d + timedelta(days=1)))


def requete_fts(texte):
    """Texte libre -> requête FTS5 sûre : chaque mot entre guillemets (ET). Lève ErreurUsage si vide."""
    mots = re.findall(r"\w+", texte or "", flags=re.UNICODE)
    if not mots:
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_search"))
    return " ".join('"%s"' % m for m in mots)


def resume_mode(mode, parole=None):
    if not mode:
        return None
    return {"envoi": mode["envoi"], "marque": mode["marque"], "mandat": mode.get("mandat_id"),
            "regle_mode": mode.get("regle_mode_id"), "parole": parole}


def resume_message(m, canal=None, mode=None):
    """Forme courte d'un message pour l'agent (heures locales)."""
    return {
        "id": m["id"], "canal": (canal or {}).get("titre"), "canal_type": (canal or {}).get("type"),
        "auteur": m.get("auteur_nom") or m.get("auteur_mail"), "de_titulaire": bool(m.get("de_titulaire")),
        "emetteur": m.get("emetteur"), "etiquette": em.etiquette(m.get("emetteur")),
        "recu_paris": p(m.get("recu_le")), "objet": m.get("objet"), "apercu": apercu(m.get("corps_texte")),
        "statut": m.get("statut"), "urgence": m.get("urgence"), "pieces": bool(m.get("a_pieces")),
        "sujet_id": m.get("sujet_id"), "dossier_id": m.get("dossier_id"),
        "relance_paris": p(m.get("echeance_relance")), "mode": mode,
    }


def formater_octets(n):
    if n < 1024:
        return i18n.t("msg.services_etat.bytes", n="%d" % n)
    if n < 1024 ** 2:
        return i18n.t("msg.services_etat.kilobytes", n="%.1f" % (n / 1024))
    return i18n.t("msg.services_etat.megabytes", n="%.1f" % (n / 1024 ** 2))


def ligne_images(images):
    """Signalement des images d'un message pour l'agent (pur) : « 1 image : `assistant piece lire 812` »
    (une commande par image) ; None si aucune. L'image téléchargée s'EFFACE après lecture."""
    if not images:
        return None
    n = len(images)
    return i18n.t("msg.services_etat.images_one" if n == 1 else "msg.services_etat.images_many", n=n,
                  commandes=", ".join(i18n.m("msg.services_etat.read_attachment_cmd", id=i["id"]) for i in images))


def permissions_octal(mode):
    return oct(mode & 0o777)[2:].zfill(3)


# ---------------------------------------------------------------- aides base
def _connecteur():
    return registre.actif()


def _canaux(con):
    return {c["id"]: c for c in depot.tous(con, "SELECT * FROM canal")}


def _poser_curseur(con, systeme, cle, valeur, maintenant):
    ligne = depot.un(con, "SELECT id FROM curseur WHERE systeme=? AND cle=?", (systeme, cle))
    if ligne:
        depot.modifier(con, "curseur", ligne["id"], {"valeur": str(valeur), "maj_le": maintenant})
    else:
        depot.inserer(con, "curseur", {"systeme": systeme, "cle": cle, "valeur": str(valeur), "maj_le": maintenant})


def _curseur(con, systeme, cle):
    r = depot.un(con, "SELECT valeur FROM curseur WHERE systeme=? AND cle=?", (systeme, cle))
    return r["valeur"] if r else None


def mode_message(con, m, canal=None, matrice=None):
    """Mode d'envoi calculé par la matrice pour un message (None si on ne peut pas le calculer)."""
    try:
        canal = canal or depot.un(con, "SELECT * FROM canal WHERE id=?", (m["canal_id"],))
        if matrice is None:
            matrice = depot.matrice_a(con, depot.maintenant())
        pid = m.get("auteur_personne_id")
        groupes = [g["groupe_id"] for g in depot.tous(
            con, "SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL", (pid,))] if pid else []
        contexte = {"canal_id": m["canal_id"], "canal_type": canal["type"] if canal else None,
                    "sujet_id": m.get("sujet_id") if m.get("sujet_source") == "explicite" else None,
                    "interlocuteurs": [{"personne_id": pid, "groupes": groupes}]}
        from .services_regles import en_reponse
        mode = en_reponse(con, regles.resoudre_mode(matrice, contexte), canal, m)
        parole = None
        if mode.get("mandat_id"):
            ma = depot.un(con, "SELECT parole_id FROM mandat WHERE id=?", (mode["mandat_id"],))
            parole = mem._parole_ligne(con, ma["parole_id"]) if ma else None
        resume = resume_mode(mode, parole)
        si = regles.auto_si_qualifie(matrice, contexte, sujet_pressenti=m.get("sujet_id"))
        if si:      # « jamais » tant que le sujet n'est pas qualifié, pas une interdiction
            resume["sujet_a_qualifier"] = {
                "sujet_herite": m.get("sujet_id") if m.get("sujet_source") != "explicite" else None,
                "si_qualifie": si,
                "lecture": i18n.m("msg.services_etat.until_topic_qualified", envoi=mode["envoi"], sujet="#%s" % si[0]["sujet_id"],
                                  envoi_si=si[0]["envoi"], marque=si[0]["marque"], mandat=si[0]["mandat_id"])}
        return resume
    except Exception:       # le mode est un confort de lecture : ne casse jamais la commande
        return None


def _lus_source_messages(con, message_ids):
    """`{message_id: bool}` from `lien` (`type='lu_source'`), empty when none stored."""
    ids = sorted({int(i) for i in (message_ids or ()) if i is not None})
    if not ids:
        return {}
    lignes = depot.tous(con, "SELECT objet_id, valeur FROM lien WHERE objet_table='message' AND type='lu_source' "
                             "AND objet_id IN (%s) ORDER BY id" % ",".join("?" * len(ids)), ids)
    return {r["objet_id"]: (r["valeur"] == "1") for r in lignes}


def _non_lus_source_canaux(con, canal_ids):
    """`{canal_id: bool}` from `lien` (`type='non_lu_source'`), empty when none stored."""
    ids = sorted({int(i) for i in (canal_ids or ()) if i is not None})
    if not ids:
        return {}
    lignes = depot.tous(con, "SELECT objet_id, valeur FROM lien WHERE objet_table='canal' AND type='non_lu_source' "
                             "AND objet_id IN (%s) ORDER BY id" % ",".join("?" * len(ids)), ids)
    return {r["objet_id"]: (r["valeur"] == "1") for r in lignes}


def _messages_resumes(con, lignes, canaux=None):
    canaux = canaux or _canaux(con)
    matrice = depot.matrice_a(con, depot.maintenant())
    lus = _lus_source_messages(con, [m["id"] for m in lignes])
    sortie = []
    for m in lignes:
        r = dict(resume_message(m, canaux.get(m["canal_id"]), mode_message(con, m, canaux.get(m["canal_id"]), matrice)),
                 **_regle(con, m))
        if m["id"] in lus:
            r["source_read"] = lus[m["id"]]
        sortie.append(r)
    return sortie


def _regle(con, m):
    """{"regle_suivi": …} : la règle de suivi qui a rendu le message urgent (visum#137), sinon rien."""
    from . import services_suivi
    regle = services_suivi.regle_du_message(con, m)
    return {"regle_suivi": regle} if regle else {}


def _message(con, ident):
    return mem.trouver(con, "message", ident)


# ---------------------------------------------------------------- chat de notes
def etat_notes(con, conf):
    """Collecte du chat de notes du titulaire (`collecte.chats_notes`) : canal connu ?, section amorcée ?, dernier message vu
    (heure locale, de qui), réveil `titulaire` ouvert. Lecture seule."""
    from . import collecte
    sortie = []
    curseurs = collecte.lire_curseurs(con, registre.systeme(), collecte.compte_actif(con, conf, registre.systeme()))
    for ref in collecte.refs_notes_configurees(conf.get("collecte", "chats_notes")):
        c = depot.un(con, "SELECT id, type FROM canal WHERE systeme=? AND ref_externe=?", (registre.systeme(), ref))
        ligne = {"ref": ref, "canal": c and c["id"], "canal_type": c and c["type"],
                 "section_amorcee": "notes" in curseurs, "messages": 0, "dernier_message_paris": None, "dernier_de": None,
                 "dernier_de_titulaire_paris": None}
        if c:
            ligne["messages"] = depot.un(con, "SELECT COUNT(*) AS n FROM message WHERE canal_id=?", (c["id"],))["n"]
            d = depot.un(con, "SELECT recu_le, de_titulaire FROM message WHERE canal_id=? ORDER BY recu_le DESC, id DESC LIMIT 1",
                         (c["id"],))
            if d:
                ligne["dernier_message_paris"] = p(d["recu_le"])
                ligne["dernier_de"] = "titulaire" if d["de_titulaire"] else "assistant"
            dl = depot.un(con, "SELECT MAX(recu_le) AS r FROM message WHERE canal_id=? AND de_titulaire=1 AND COALESCE(emetteur,'titulaire')='titulaire'", (c["id"],))
            ligne["dernier_de_titulaire_paris"] = p(dl["r"]) if dl and dl["r"] else None
        sortie.append(ligne)
    return sortie


# ---------------------------------------------------------------- etat
#  en service (16/10/2026 13h35 Paris) : avant, les envois passaient par m365.py et n'ont pas de ligne `envoi`
AUDIT_DEPUIS = "2026-10-16T11:35:00Z"


def audit_ecritures(con, maintenant):
    """`ecritures.log` contre `envoi` sur 24 h (lecture seule) ; None si le journal est illisible."""
    chemin = chemin_ecritures()
    depuis = temps.vers_utc_iso(temps.analyser(maintenant) - timedelta(hours=24))
    depuis = max(depuis, AUDIT_DEPUIS)
    try:
        with open(chemin, encoding="utf-8") as f:
            lignes = f.read().splitlines()
    except OSError:
        lignes = []
    n = depot.un(con, "SELECT COUNT(*) AS n FROM envoi WHERE simule=0 AND le>=?", (depuis,))["n"]
    from .noyau import preflight as pfl
    return pfl.comparer_journal_envois(lignes, n, depuis)


def etat(con, args, ctx):
    passe = depot.un(con, "SELECT * FROM passe ORDER BY id DESC LIMIT 1")
    echecs = depot.tous(con, "SELECT * FROM passe WHERE erreurs IS NOT NULL AND erreurs<>'' ORDER BY id DESC LIMIT 5")
    consecutifs = 0
    for r in depot.tous(con, "SELECT erreurs FROM passe ORDER BY id DESC LIMIT 20"):
        if r["erreurs"]:
            consecutifs += 1
        else:
            break

    def passe_resume(x):
        return {"id": x["id"], "debut": p(x["debut"]), "fin": p(x["fin"]), "connecteur": x["connecteur"],
                "nouveaux": x["nouveaux"], "mode": x["mode"], "erreurs": x["erreurs"]}

    mandats = depot.tous(con, "SELECT * FROM mandat WHERE etat='actif' AND (expire_le IS NULL OR expire_le>?) ORDER BY id",
                         (ctx.maintenant(),))
    reveils = depot.tous(con, "SELECT * FROM reveil WHERE suite IS NULL ORDER BY id")
    try:
        d = _connecteur().droits()
        droits = {"valide": d.get("valide"), "expire_paris": p(d.get("expire_le")),
                  "scopes": sorted(d.get("scopes") or []), "erreur": d.get("erreur")}
    except Exception as e:
        droits = {"valide": None, "expire_paris": None, "scopes": [], "erreur": i18n.t("msg.services_etat.rights_unreadable", erreur=type(e).__name__)}
        ctx.avertir(droits["erreur"])
    chemin = (depot.un(con, "PRAGMA database_list") or {}).get("file") or \
        next((r[2] for r in con.execute("PRAGMA database_list") if r[2]), None)
    base = {"chemin": chemin}
    windows = plateforme.systeme() == plateforme.WINDOWS
    if chemin and os.path.exists(chemin):
        st = os.stat(chemin)
        base["taille"] = formater_octets(st.st_size)
        if not windows:
            base["permissions"] = permissions_octal(st.st_mode)
            if st.st_mode & 0o077:
                ctx.avertir(i18n.t("msg.services_etat.db_permissions", permissions=base["permissions"]))
    if windows:
        # chmod ne protège rien sous Windows ; l'ACL réservée au titulaire est posée par installer.ps1 sur les
        # dossiers de configuration et d'état (les fichiers en héritent) : on dit si elle manque
        d = plateforme.dossiers()
        a_voir = [d["conf"], d["etat"], d["conf_m365"], d["etat_m365"]] + ([os.path.dirname(chemin)] if chemin else [])
        alertes = plateforme.alertes_protection(list(dict.fromkeys(a_voir)))
        base["protection"] = i18n.t("msg.services_etat.acl_to_review") if alertes else i18n.t("msg.services_etat.acl_owner_only")
        for dossier, probleme in alertes:
            ctx.avertir(i18n.t("msg.services_etat.folder_protection", dossier=dossier, probleme=probleme))
    audit = audit_ecritures(con, ctx.maintenant())
    if audit and not audit["coherent"]:
        ctx.avertir(i18n.t("msg.services_etat.write_audit", lignes=audit["lignes_journal"], envois=audit["envois_en_base"],
                           ecart="%+d" % audit["ecart"]))
    from visum import __version__ as visum_version
    return {
        "version_installee": nouveautes.normaliser_version(visum_version),
        "version_vue": nouveautes.normaliser_version(depot.reglage(con, nouveautes.CLE_VERSION_VUE)),
        "audit_ecritures": audit,
        "derniere_passe": passe_resume(passe) if passe else None,
        "echecs_recents": [passe_resume(x) for x in echecs], "echecs_consecutifs": consecutifs,
        "mode_collecte": depot.reglage(con, "mode_collecte"),
        "auto_suspendu": depot.reglage(con, "auto_suspendu") == "1",
        "phase": depot.reglage(con, "phase"),
        "mandats_actifs": [{"id": m["id"], "titre": m["titre"], "origine": m["origine"], "supervision": m["supervision"],
                            "actif_du": p(m["actif_du"]), "expire_le": p(m["expire_le"])} for m in mandats],
        "reveils_ouverts": [{"id": r["id"], "motif": r["motif"], "le": p(r["le"]), "pris_en_compte": bool(r["pris_en_compte_le"])}
                            for r in reveils],
        "chats_notes": etat_notes(con, ctx.conf),
        "canaux_reactifs": [{"canal": c["id"], "type": c["type"], "titre": c["titre"],
                             "reactif_jusqu_a": p(c["reactif_jusqu_a"])}
                            for c in collecte.canaux_reactifs(con, ctx.maintenant())],     # 
        "reveils_titulaire_ouverts": [r["id"] for r in reveils if r["motif"] == "titulaire" and not r["pris_en_compte_le"]],
        "droits": droits, "base": base,
    }


MAX_PRECEDENTS = 50         # earlier mails a quote is compared with, the latest first


def corps_lisible(con, m, canal):
    """{"corps_texte"}: the text of a message to read; for a mail whose end surely repeats an earlier one of the same
    conversation (so of the same space), only the new part, with `cite` saying how much is left out and where it is."""
    texte = m["corps_texte"]
    if not texte or (canal or {}).get("type") != "conversation_mail":
        return {"corps_texte": texte}
    trouve = citation.trouver(texte, m["objet"], depot.tous(
        con, "SELECT id, objet, corps_texte FROM message WHERE canal_id=? AND id<>? AND recu_le<? "
             "ORDER BY recu_le DESC LIMIT ?", (m["canal_id"], m["id"], m["recu_le"], MAX_PRECEDENTS)),
        coupe=len(texte) >= CORPS_MAX)
    if trouve is None:
        return {"corps_texte": texte}
    debut, source = trouve
    return {"corps_texte": texte[:debut].rstrip(), "cite": i18n.m(
        "msg.services_etat.quoted", n=len(texte[debut:].split()), source=source, id=m["id"])}


# ---------------------------------------------------------------- réveils
def _reveil(con, n):
    return mem.trouver(con, "reveil", n, i18n.t("msg.services_etat.wakeup_label"))


def reveil_voir(con, args, ctx):
    r = _reveil(con, args["numero"])
    canaux = _canaux(con)
    lignes = depot.tous(con, """SELECT m.* FROM reveil_message rm JOIN message m ON m.id=rm.message_id
        WHERE rm.reveil_id=? ORDER BY m.recu_le""", (r["id"],))
    messages = _messages_resumes(con, lignes, canaux)
    images_par_message = {}
    if lignes:
        for x in depot.tous(con, "SELECT id, message_id FROM piece WHERE genre='image' AND message_id IN (%s)"
                            % ",".join("?" * len(lignes)), [m["id"] for m in lignes]):
            images_par_message.setdefault(x["message_id"], []).append(x)
    from . import services_fusion       # visum#144 : « peut-être la même personne que… »
    suggestions = services_fusion.suggestions(con) if lignes else {}
    for res, m in zip(messages, lignes):
        if m["auteur_personne_id"] in suggestions:
            res["peut_etre"] = suggestions[m["auteur_personne_id"]]
        # décision du titulaire (16/10) : le code signale, l'agent lit TOUT à la source — texte intégral, pas d'aperçu
        res.pop("apercu", None)
        res.update(corps_lisible(con, m, canaux.get(m["canal_id"])))
        res["images"] = ligne_images(images_par_message.get(m["id"]))     # 
        res.update(_non_listees(con, m))
        recent = depot.tous(con, """SELECT id, canal_id, objet, auteur_nom, de_titulaire, emetteur, recu_le, corps_texte FROM message
            WHERE canal_id=? AND recu_le<? AND id<>? ORDER BY recu_le DESC LIMIT 3""", (m["canal_id"], m["recu_le"], m["id"]))
        res["avant"] = [{"auteur": em.auteur_affiche(x), "emetteur": x["emetteur"], "recu_paris": p(x["recu_le"]),
                         **corps_lisible(con, x, canaux.get(m["canal_id"]))} for x in reversed(recent)]
        res["liens"] = {"source_message": m["ref_message"], "source_conversation": m["ref_conversation"]}
    from . import services_suivi        # visum#134 : dit au premier réveil d'un groupe sans décision, jamais répété
    deja = {x["canal_id"] for x in depot.tous(con, """SELECT DISTINCT m.canal_id FROM reveil_message rm
        JOIN message m ON m.id=rm.message_id WHERE rm.reveil_id<?""", (r["id"],))}
    groupes = services_suivi.lignes_groupes_lus(con, {m["canal_id"] for m in lignes} - deja)
    vus = []        # visum#175 : les messages déjà vus de ces discussions, encore ouverts, sont comptés, pas répétés
    if lignes:
        propres = {m["id"] for m in lignes}
        for cid, rafale in sorted(collecte._rafales(con, lignes).items()):
            n = len(collecte.messages_vus(con, {x["id"] for x in rafale} - propres, avant=r["id"]))
            if n:
                vus.append({"canal_id": cid, "titre": (canaux.get(cid) or {}).get("titre"), "messages": n})
    premiere_fois = r["pris_en_compte_le"] is None
    if premiere_fois:
        with depot.transaction(con):
            depot.modifier(con, "reveil", r["id"], {"pris_en_compte_le": ctx.maintenant()}, par=ctx.par)
    savoir, montrees = _a_savoir_du_reveil(con, ctx, lignes, canaux, compact=not args.get("full_rules"))
    if premiere_fois:
        services_brief.tracer(con, ctx, montrees)
    sortie = {"reveil": r["id"], "motif": r["motif"], "detail": r["detail"], "le": p(r["le"]),
              "pris_en_compte_paris": p(r["pris_en_compte_le"] or ctx.maintenant()), "premier_appel": premiere_fois,
              "suite": r["suite"], **({"groupes_a_decider": list(groupes.values())} if groupes else {}),
              **({"deja_vus_ouverts": vus} if vus else {}), "messages": messages,
              **({"a_savoir": savoir} if savoir else {})}
    actions = _actions_requises(con, lignes, canaux, groupes_deja=groupes)
    if actions:
        sortie["required_actions"] = actions
    return sortie


def _sujets_connus_message(con, m):
    """Slugs of the topics already seen in this message's conversation, then of its author: what the missing one may be."""
    slugs = []
    if m.get("canal_id") is not None:
        slugs += [x["slug"] for x in depot.tous(
            con, "SELECT s.slug FROM message mm JOIN sujet s ON s.id=mm.sujet_id WHERE mm.canal_id=? GROUP BY s.id "
                 "ORDER BY MAX(mm.recu_le) DESC", (m["canal_id"],))]
    if m.get("auteur_personne_id") is not None:
        slugs += [x["slug"] for x in depot.tous(
            con, "SELECT s.slug FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id WHERE ps.personne_id=? AND "
                 "ps.valide_au IS NULL ORDER BY ps.id", (m["auteur_personne_id"],))]
    return pur_savoir.couper(list(dict.fromkeys(slugs)), pur_savoir.MAX_SUJETS)[0]


def _actions_requises(con, messages, canaux, groupes_deja=None):
    """The trailing `required_actions` block for `messages` (read-only): authors not qualified yet (with the exact
    `person trust` / `person fact` commands), groups still to decide, attachments unread or not listed, messages of
    others without a topic (with the known slugs and the command), topics whose repository is not qualified yet (from
    the database only, never an external router). Scoped to these messages; None when there is nothing to do.
    `groupes_deja`: the undecided-group lines already computed by the caller ({channel id: line}), reused as they are."""
    messages = list(messages or [])
    canaux = canaux or {}
    if not messages:
        return None
    a_qualifier, vus = [], set()
    for m in messages:
        pid = m.get("auteur_personne_id")
        if pid is None or pid in vus:
            continue
        vus.add(pid)
        pe = depot.un(con, "SELECT * FROM personne WHERE id=?", (pid,))
        if pe is None or pe["est_titulaire"] or pe["archive_le"]:
            continue
        vue = depot.un(con, "SELECT fonction, organisation FROM v_index WHERE personne_id=?", (pid,)) or {}
        conf = depot.un(con, "SELECT niveau FROM confiance WHERE personne_id=? AND valide_au IS NULL "
                             "ORDER BY id DESC LIMIT 1", (pid,))
        faits = depot.tous(con, "SELECT attribut, valeur FROM fait_personne WHERE personne_id=? AND valide_au IS NULL",
                           (pid,))
        if qualif_pur.est_personne_qualifiee({"nature": pe["nature"], "est_titulaire": pe["est_titulaire"],
                                               "confiance": conf["niveau"] if conf else None, "faits": faits,
                                               "fonction": vue.get("fonction"), "organisation": vue.get("organisation")}):
            continue
        mail = depot.un(con, "SELECT valeur FROM identite WHERE type='mail' AND personne_id=? AND valide_au IS NULL "
                             "ORDER BY id DESC LIMIT 1", (pid,))
        identifiant = mail["valeur"] if mail else pe["slug"]
        a_qualifier.append({"person_id": pid, "slug": pe["slug"], "nom": pe["nom"], "identifiant": identifiant,
                            "commandes_suivantes": qualif_pur.commandes_dette(
                                {"type": "personne", "personne_id": pid, "identifiant": identifiant,
                                 "slug": pe["slug"]})})
    if groupes_deja is not None:
        groupes = list(groupes_deja.values()) if isinstance(groupes_deja, dict) else list(groupes_deja)
    else:
        from . import services_suivi
        groupes = list(services_suivi.lignes_groupes_lus(con, {m["canal_id"] for m in messages}).values())
    non_lues, ids = {}, [m["id"] for m in messages]
    for x in depot.tous(con, "SELECT id, message_id FROM piece WHERE message_id IN (%s) AND lue_le IS NULL ORDER BY id"
                       % ",".join("?" * len(ids)), ids):
        non_lues.setdefault(x["message_id"], []).append(x["id"])
    pieces = []
    for m in messages:
        pids, note = non_lues.get(m["id"]) or [], mem.note_pieces_a_lister(con, m)
        if not pids and not note:
            continue
        entree = {"message_id": m["id"]}
        if pids:
            entree["pieces"] = pids
            entree["message"] = i18n.m("msg.a_savoir.unread_files", n=len(pids), ids=", ".join(map(str, pids)))
        if note:
            entree["to_list"] = note
        pieces.append(entree)
    sans_sujet = []
    for m in messages:
        canal = canaux.get(m["canal_id"]) or {}
        if m.get("sujet_id") is not None or m.get("emetteur") not in (None, "autrui") \
                or m.get("statut") in ("ignore", "clos") or canal.get("type") == "notes":
            continue
        sans_sujet.append({"message_id": m["id"], "sujets": _sujets_connus_message(con, m),
                           "commande": i18n.m("msg.a_savoir.topic_of_message", id=m["id"])})
    routage_a_qualifier, sujets = [], list(dict.fromkeys(m["sujet_id"] for m in messages if m.get("sujet_id") is not None))
    if sujets:
        from .routeurs import base as routeur_base
        lignes = depot.tous(con, "SELECT sd.sujet_id, s.slug, sd.depot_id, d.nom AS depot FROM sujet_depot sd "
                             "JOIN sujet s ON s.id=sd.sujet_id JOIN depot d ON d.id=sd.depot_id "
                             "WHERE sd.valide_au IS NULL AND d.valide_au IS NULL AND d.statut_routage<>'qualifie' "
                             "AND sd.sujet_id IN (%s) ORDER BY s.slug, sd.rang, sd.depot_id" % ",".join("?" * len(sujets)),
                            sujets)
        if lignes:
            postes, agents = {}, {}
            for x in routeur_base.postes_en_cours(con):
                postes.setdefault(x["depot_id"], []).append(x)
            for x in routeur_base.agents_en_cours(con):
                agents.setdefault(x["depot_id"], []).append(x)
            pourvus = set()
            for x in lignes:
                cle = (x["sujet_id"], x["depot_id"])
                if cle in pourvus:
                    continue
                pourvus.add(cle)
                routage_a_qualifier.append({
                    "sujet_id": x["sujet_id"], "slug": x["slug"], "depot_id": x["depot_id"], "depot": x["depot"],
                    "manque": routage_pur.lacunes({"nom": x["depot"]}, postes.get(x["depot_id"], []),
                                                  agents.get(x["depot_id"], [])),
                    "commande": i18n.m("msg.actions_requises.repo_qualify_command", repo=x["depot"])})
    return ar_pur.assembler(to_qualify=a_qualifier, groups_to_decide=groupes, unread_attachments=pieces,
                            topic_to_frame=sans_sujet, routing_to_qualify=routage_a_qualifier)


def _a_savoir_du_reveil(con, ctx, lignes, canaux, compact=True):
    """(one `to_know` block per conversation of the wake-up, the trace of the rules shown): its last message, and the
    people who wrote."""
    blocs, trace, par_canal = [], [], {}
    for m in lignes:
        par_canal.setdefault(m["canal_id"], []).append(m)
    for canal_id, messages in par_canal.items():
        canal = canaux.get(canal_id) or {}
        auteurs = list(dict.fromkeys(m["auteur_personne_id"] for m in reversed(messages) if m["auteur_personne_id"]))
        bloc, montrees = services_brief.a_savoir(
            con, ctx, ("message_received",), services_brief.situation(con, auteurs, canal, None, messages[-1],
                                                                      precedents=messages[:-1]), utile=False,
            a_verifier=not any(b.get("a_verifier") for b in blocs), compact_generales=compact)
        trace += montrees
        if bloc:
            blocs.append(dict({"canal_id": canal_id, "titre": canal.get("titre")}, **bloc))
    return blocs, trace


def cle_point(point, instant_iso):
    """Clé d'un point : « AAAA-MM-JJ 8h » (jour local de l'instant)."""
    return "%s %s" % (temps.jour_local(instant_iso), point)


def clore_point(con, ctx, point, instant_iso):
    """Clôt un point (UNE fonction, partagée par `point clore` et `reveil clore` d'un réveil `point`) : avance le curseur
    `point_precedent` à maintenant et marque rapportés les envois automatiques non rapportés (lien bridge/compte_rendu).
    Sans effet si ce point (jour local + heure) est déjà clos. Rend ce qui a été clos."""
    cle = cle_point(point, instant_iso)
    if _curseur(con, "assistant", "point_clos") == cle:
        return {"point": point, "cle": cle, "deja_clos": True, "envois_rapportes": [],
                "note": i18n.t("msg.services_etat.checkpoint_already_closed")}
    maintenant = ctx.maintenant()
    envois = depot.envois_auto_non_rapportes(con)
    avant = _curseur(con, "assistant", "point_precedent")
    with depot.transaction(con):
        for e in envois:   # même marque que `envoi compte-rendu` : une seule notion de « rapporté »
            depot.lier(con, "envoi", e["id"], "bridge", "compte_rendu", "quotidien")
        _poser_curseur(con, "assistant", "point_precedent", maintenant, maintenant)
        _poser_curseur(con, "assistant", "point_clos", cle, maintenant)
    return {"point": point, "cle": cle, "deja_clos": False,
            "curseur_avant_paris": p(avant), "curseur_apres_paris": p(maintenant),
            "envois_rapportes": [e["id"] for e in envois], "total_envois": len(envois)}


def _point_du_reveil(con, r):
    h = depot.un(con, "SELECT apres FROM historique WHERE table_nom='reveil' AND ligne_id=? AND champ='point' "
                      "ORDER BY id DESC LIMIT 1", (r["id"],))
    return (h and h["apres"]) or temps.point_courant(r["le"])


def _a_confirmer(con, message):
    """The message waits for the agent's decision about a reply (`to_confirm`, visum#132)."""
    (e,) = services_triage.pourquoi(con, [message["id"]])
    return e["state"] == triage.A_CONFIRMER


def _qualifier_statut_message(con, message, statut, ctx, *, raison=None, parole_id=None, le=None):
    """Chemin d'écriture unique du statut d'un message (`message_statut` + cache `message.statut`). Rend True si écrit.
    Le même statut ne se réécrit que s'il tranche un message `to_confirm` (visum#132)."""
    if not statut or (statut == message["statut"] and not _a_confirmer(con, message)):
        return False
    depot.ajouter_etat(con, "message_statut", "message_id", message["id"], statut, par=ctx.par,
                       raison=raison, parole_id=parole_id, le=le or ctx.maintenant())
    return True


def reveil_clore(con, args, ctx):
    r = _reveil(con, args["numero"])
    a_sec = bool(args.get("a_sec"))
    statut_messages = args.get("messages")
    lignes = depot.tous(con, """SELECT m.id, m.statut FROM reveil_message rm JOIN message m ON m.id=rm.message_id
        WHERE rm.reveil_id=? ORDER BY m.recu_le, m.id""", (r["id"],))
    ids_reveil = [m["id"] for m in lignes]
    ouverts = selectionner_messages_reveil_ouverts(lignes, ids_reveil)
    a_qualifier = (selectionner_messages_reveil_ouverts(lignes, ids_reveil, statut_cible=statut_messages)
                   if statut_messages else [])
    if statut_messages:     # visum#132 : redire le même statut tranche un message `to_confirm`
        choisis = {m["id"] for m in a_qualifier}
        a_qualifier += [m for m in ouverts if m["id"] not in choisis and _a_confirmer(con, m)]
    if not a_sec:
        maintenant = ctx.maintenant()
        changes = {"suite": args["suite"]}
        if r["pris_en_compte_le"] is None:
            changes["pris_en_compte_le"] = maintenant
        with depot.transaction(con):
            depot.modifier(con, "reveil", r["id"], changes, par=ctx.par)
            if statut_messages:
                for m in a_qualifier:
                    _qualifier_statut_message(con, m, statut_messages, ctx, raison=RAISON_REVEIL_CLOS, le=maintenant)
    restants_ouverts = len(ouverts) if (not statut_messages or statut_messages in STATUTS_OUVERTS) else 0
    sortie = {"reveil": r["id"], "suite": args["suite"], "messages_ouverts": restants_ouverts}
    if a_sec:
        sortie["a_sec"] = True
    if statut_messages:
        sortie["message_statut"] = statut_messages
        sortie["raison"] = RAISON_REVEIL_CLOS
        sortie["messages_qualifies"] = len(a_qualifier)
    regles_, montrees = services_brief.regles_du_moment(con, ctx, ("closing",), lambda: _situations_du_reveil(con, r["id"]))
    if regles_:
        sortie["regles"] = regles_
    if statut_messages != "ignore":
        sortie.update(services_brief.reste_a_faire(con, ctx, lambda: _situations_du_reveil(con, r["id"])))
    if not a_sec:
        services_brief.tracer(con, ctx, montrees)
    if not a_sec and r["motif"] == "point":
        sortie["point_clos"] = clore_point(con, ctx, _point_du_reveil(con, r), r["le"])
    sortie.update(services_brief._essayer(ctx, "memory_prompts", lambda: services_memory_prompts.pour_reveil(
        con, ctx, r["id"], suite=args["suite"], statut_messages=statut_messages, a_sec=a_sec), {}))
    return sortie


def _situations_du_reveil(con, reveil_id):
    """The situation of each message of a wake-up."""
    lignes = depot.tous(con, "SELECT m.* FROM reveil_message rm JOIN message m ON m.id=rm.message_id WHERE rm.reveil_id=?",
                        (reveil_id,))
    canaux = _canaux(con)
    return [_situation(m, canaux.get(m["canal_id"])) for m in lignes]


def _situation(m, canal):
    return services_brief.situation(None, [m["auteur_personne_id"]] if m["auteur_personne_id"] else [], canal, None, m)


def _point_saisi(valeur, maintenant):
    """A `--checkpoint` value -> its label (visum#30): `current`, a configured time (`19:00`, `19h`) or one of the
    historical 8h|13h|17h. ErreurUsage otherwise."""
    point = points.accepte(valeur)
    if point is None:
        raise ErreurUsage(i18n.t("msg.points.unknown_checkpoint", valeur=valeur, heures=", ".join(
            points.texte_heure(hm) for hm in points.toutes_heures())))
    return temps.point_courant(maintenant) if point == "courant" else point


def point_clore(con, args, ctx):
    maintenant = ctx.maintenant()
    return clore_point(con, ctx, _point_saisi(args.get("point") or "courant", maintenant), maintenant)


def point_lister(con, args, ctx):
    """`checkpoint list`: the effective schedule per scope (pure read of the configuration)."""
    return {"horaires": [{"perimetre": nature, "slug": slug, "heures": [points.texte_heure(hm) for hm in h["times"]],
                         "jours": points.texte_jours(h["days"]), "compte_rendu_hebdo": points.texte_hebdo(h["weekly_report"]),
                         "revue_hebdo": points.texte_hebdo(h["weekly_review"]),
                         "prochains": points.prochains(ctx.maintenant(), h, 3),
                         "hebdo_hors_horaire": points.hebdo_hors_horaire(h)}
                        for (nature, slug), h in points.portees()]}


def reveil_lister(con, args, ctx):
    cond = "" if args.get("tous") else "WHERE suite IS NULL"
    lignes = depot.tous(con, "SELECT * FROM reveil %s ORDER BY id DESC LIMIT ?" % cond, (coupure.limite_sql(args, 30),))
    return {"reveils": [{"id": r["id"], "le": p(r["le"]), "motif": r["motif"], "detail": r["detail"],
                         "pris_en_compte": p(r["pris_en_compte_le"]), "suite": r["suite"],
                         "messages": depot.un(con, "SELECT COUNT(*) AS n FROM reveil_message WHERE reveil_id=?", (r["id"],))["n"]}
                        for r in lignes], **coupure.signaler(con, ctx, len(lignes), "reveil " + cond)}


# ---------------------------------------------------------------- a-traiter
def _relances(con, maintenant):
    """Messages qui attendent (à répondre, proposés, envoyés non clos) et dont l'échéance de relance est passée."""
    cand = depot.tous(con, """SELECT m.*, d.ne_jamais_relancer AS ne_jamais_relancer, d.etat AS dossier_etat
        FROM message m LEFT JOIN dossier d ON d.id=m.dossier_id
        WHERE m.statut IN ('a_repondre','propose','envoye')""")
    for m in cand:
        dossier = {"ne_jamais_relancer": m["ne_jamais_relancer"], "etat": m["dossier_etat"]} if m["dossier_id"] else None
        m["echeance_relance"] = regles.echeance_relance(m, dossier, maintenant, reglages.entier("reply_late_days"))
    return regles.relances_dues(cand, maintenant)


def borne_point(con, maintenant):
    """Since when « since the previous checkpoint » counts: the `point_precedent` cursor that `checkpoint close` advances
    (`temps.borne_depuis_point`, with its fallback)."""
    precedent = _curseur(con, "assistant", "point_precedent")
    creation = depot.un(con, "SELECT MIN(cree_le) AS d FROM (SELECT cree_le FROM reglage UNION ALL "
                             "SELECT cree_le FROM curseur UNION ALL SELECT cree_le FROM passe)")["d"]
    return temps.borne_depuis_point(precedent, maintenant, creation)


def _champs_etat(e):
    return {"etat": e["state"], "cause": e["cause"], "couvert_par": e.get("covered_by")}


def vue_a_traiter(paires, limite, tous=False, resumer=None):
    """`to-handle` from the shared list (pur but for `resumer`, visum#24): `messages` = to handle and to validate
    (urgency then age), `a_confirmer` and `a_lire` sections, `etats` = every count, `caches` = what is hidden and how to
    see it (`--all` adds `informatifs` and `traites`). Each message carries `etat`, `cause` and `couvert_par`."""
    resumer = resumer or (lambda lignes: [{"id": m["id"]} for m in lignes])
    compte = services_triage.comptes(paires)

    def section(etats, n=limite):
        choisis = [(m, e) for m, e in paires if e["state"] in etats]
        choisis.sort(key=lambda me: cle_tri_a_traiter(me[0]))
        res = resumer([m for m, _ in choisis[:n]])
        for r, (_, e) in zip(res, choisis):
            r.update(_champs_etat(e))
        return res

    visibles = sum(compte[e] for e in triage.VISIBLES)
    sortie = {"total": visibles, "etats": compte, "messages": section(triage.VISIBLES),
              "a_confirmer": section((triage.A_CONFIRMER,)), "a_lire": section((triage.A_LIRE,))}
    caches = services_triage.ligne_masques(compte)
    if caches:
        sortie["caches"] = caches
    if tous:
        sortie["informatifs"] = section((triage.INFORMATIF,))
        sortie["traites"] = section((triage.TRAITE_TITULAIRE, triage.TRAITE_AUTO))
    return sortie


def arrives_depuis(paires, borne, limite):
    """Checkpoint: messages of the shared list created since `borne` that still need someone (pur), oldest first."""
    b = temps.analyser(borne)
    choisis = [(m, e) for m, e in paires
               if e["state"] in triage.VISIBLES + triage.SECTIONS and m.get("cree_le") and temps.analyser(m["cree_le"]) > b]
    choisis.sort(key=lambda me: (me[0].get("recu_le") or "", me[0]["id"]))
    return choisis[:limite]


# ---------------------------------------------------------------- to-handle by conversation (visum#25)
SQL_DERNIERS = """WITH d AS (SELECT canal_id, MAX(recu_le) AS r FROM message WHERE recu_le >= ? GROUP BY canal_id)
    SELECT m.id, m.canal_id, m.emetteur, m.recu_le, m.meeting_response, c.titre, c.type AS canal_type,
        (SELECT e.mode FROM envoi e WHERE e.simule=0 AND e.ref_message=m.ref_message ORDER BY e.id DESC LIMIT 1) AS mode
    FROM d JOIN message m ON m.canal_id=d.canal_id AND m.recu_le=d.r JOIN canal c ON c.id=d.canal_id
    ORDER BY m.id"""
SQL_ECHEANCES_DOSSIER = """SELECT DISTINCT m.canal_id, d.id, d.echeance FROM message m JOIN dossier d ON d.id=m.dossier_id
    WHERE d.etat IN ('ouvert','attente_titulaire','attente_tiers') AND d.echeance IS NOT NULL
    ORDER BY d.echeance, d.id"""
SQL_DOSSIERS_ATTENTE = "SELECT id, titre, etat, echeance FROM dossier WHERE etat IN ('ouvert','attente_titulaire','attente_tiers')"
ATTENTE_REPONSE_JOURS = 30          # default window of `--awaiting-reply`: last words of the last 30 days


def _conversation_publique(c):
    """A conversation of `noyau/conversations.grouper` as the agent reads it (local times, no internal sort key)."""
    sortie = {"conversation": c["conversation"], "titre": c["titre"], "canal_type": c["canal_type"], "etat": c["etat"],
              "cause": c["cause"], "messages": c["messages"], "ids": c["ids"],
              "derniere_reception_paris": p(c["derniere_reception"]), "urgence": c["urgence"],
              "premier_contact": c["premier_contact"]}
    if c["a_valider"]:
        sortie["a_valider"] = c["a_valider"]
    if c["couvert_par"]:
        sortie["couvert_par"] = c["couvert_par"]        # visum#132 : la réponse à lire, puis la commande qui tranche
        sortie["voir"] = "%s message show %d" % (i18n.prog(), c["couvert_par"])
        sortie["commande"] = "%s message confirm %d --outcome settled|to_reply" % (i18n.prog(), c["conversation"])
    if c["a_confirmer"]:
        sortie["a_confirmer"] = c["a_confirmer"]
    return sortie


def _dossier_public(d):
    sortie = {"dossier": d["dossier"], "titre": d["titre"], "dossier_etat": d["dossier_etat"],
              "echeance_paris": p(d["echeance"]) if d["echeance"] else None, "jours_ouvres": d["jours_ouvres"]}
    if "raisons" in d:                  # visum#28: why the case is in the to-handle section
        sortie["raisons"] = d["raisons"]
        sortie["nouveaux"] = d["nouveaux"]
    return sortie


def nouveaux_par_dossier(paires):
    """{case id: open messages of the case still waiting} from the shared list (visum#28): the messages whose derived
    state is the case itself (cause `case`)."""
    sortie = {}
    for m, e in paires:
        if e.get("cause") == "case" and m.get("dossier_id") is not None:
            sortie[m["dossier_id"]] = sortie.get(m["dossier_id"], 0) + 1
    return sortie


def vue_conversations(paires, canaux, limite, maintenant, tous=False, dossiers=()):
    """`to-handle` by conversation (pure, visum#25): one entry per conversation, in sections (`a_traiter`,
    `premiers_contacts`, `a_confirmer`, `a_lire`; `--all` adds `informatifs` and `traites`), at most `limite` per
    section, then the cases waiting for the owner. `total` = conversations to handle (first contacts included),
    `conversations` = count per section, `etats` = message counts, `caches` = what is hidden."""
    groupes = conv.grouper(paires, canaux)
    comptes = conv.comptes_sections(groupes)
    sections = conv.par_section(groupes, tous)
    attente_titulaire = conv.dossiers_en_attente(dossiers, "attente_titulaire", maintenant)
    sortie = {"total": comptes[conv.A_TRAITER] + comptes[conv.PREMIERS_CONTACTS], "conversations": comptes,
              "etats": services_triage.comptes(paires)}
    sortie["dossiers_en_attente"] = len(attente_titulaire)
    caches = services_triage.ligne_masques(sortie["etats"])
    if caches:
        sortie["caches"] = caches
    for nom, liste in sections.items():
        sortie[nom] = [_conversation_publique(c) for c in liste[:limite]]
    # visum#28: the cases waiting for the owner, past their deadline, or with a new message in their conversation
    sortie["dossiers"] = [_dossier_public(d) for d in dossiers_mod.section(dossiers, nouveaux_par_dossier(paires),
                                                                           maintenant)]
    return sortie


def vue_attente_reponse(derniers, echeances, dossiers, depuis, maintenant):
    """`to-handle --awaiting-reply` (pure, visum#25): conversations whose last word is the owner's or the assistant's
    since `depuis`, oldest first, then the cases waiting for a third party. The reminder is the deadline of the case
    the conversation belongs to: the only one stored today (#30 adds reminders of their own)."""
    vus = {}
    for d in derniers:                  # two messages at the same instant: the latest id is the last word
        vus[d["canal_id"]] = d
    lignes = conv.attente_reponse(list(vus.values()), depuis, maintenant, echeances)
    return {"depuis_paris": p(depuis), "total": len(lignes),
            "attente_reponse": [{
                "conversation": x["conversation"], "titre": x["titre"], "canal_type": x["canal_type"],
                "dernier_mot": x["dernier_mot"], "mode": x["mode"], "dernier_paris": p(x["dernier_le"]),
                "depuis_jours": x["depuis_jours"], "dossier": x["dossier"],
                "echeance_paris": p(x["echeance"]) if x["echeance"] else None, "jours_ouvres": x["jours_ouvres"]}
                for x in lignes],
            "dossiers": [_dossier_public(d) for d in conv.dossiers_en_attente(dossiers, "attente_tiers", maintenant)]}


def _echeances_par_conversation(con):
    sortie = {}
    for r in depot.tous(con, SQL_ECHEANCES_DOSSIER):
        sortie.setdefault(r["canal_id"], (r["id"], r["echeance"]))     # the nearest deadline
    return sortie


TYPES_COURTS = ("conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", "agenda")


def _type_court(t):
    return i18n.t("msg.services_etat.th_type_" + t) if t in TYPES_COURTS else (t or "-")


def _quand(iso, maintenant):
    if not iso:
        return "-"
    unite, n = conv.il_y_a(iso, maintenant)
    return i18n.t("msg.services_etat.th_ago_" + unite, n=n)


def _echeance_texte(jours):
    if jours is None:
        return "—"
    if jours < 0:
        return i18n.t("msg.services_etat.th_overdue", n=-jours)
    return i18n.t("msg.services_etat.th_due", n=jours)


def _cellule(texte, largeur):
    t = str(texte if texte not in (None, "") else "-")
    return (t[:largeur - 1] + "…") if len(t) > largeur else t.ljust(largeur)


def texte_a_traiter(donnees, maintenant):
    """The screen of `to-handle` (visum#25), or None for the views that keep the generic rendering (`--messages`,
    `--why`, `--checkpoint`)."""
    if "attente_reponse" in donnees:
        return _texte_attente(donnees, maintenant)
    if "conversations" not in donnees or "point" in donnees:
        return None
    c = donnees["conversations"]
    lignes = []
    bloc_mise = donnees.get("mise_en_service")          # visum#342 : l'amorçage d'abord, avant le résumé
    if bloc_mise:
        lignes.append("── " + i18n.t("msg.services_etat.th_section_mise_en_service"))
        lignes += ["   " + x for x in bloc_mise.get("lignes", ())]
    lignes.append(i18n.t("msg.services_etat.th_summary", a_traiter=donnees["total"], a_confirmer=c[conv.A_CONFIRMER],
                         a_lire=c[conv.A_LIRE], dossiers=donnees["dossiers_en_attente"]))
    if donnees.get("caches"):
        lignes.append(donnees["caches"])
    for nom in conv.SECTIONS_TOUS:
        liste = donnees.get(nom)
        if not liste:
            continue
        lignes.append("── " + i18n.t("msg.services_etat.th_section_" + nom))
        for x in liste:
            note = ""
            if x.get("a_valider"):
                note = i18n.t("msg.services_etat.th_to_validate", ids=", ".join("#%d" % i for i in x["a_valider"]))
            elif x["premier_contact"]:
                note = i18n.t("msg.services_etat.th_unknown_sender")
            elif nom != conv.A_TRAITER:
                note = x["cause"] or ""
            if nom == conv.A_CONFIRMER and x.get("couvert_par"):
                note = "%s #%d" % (note, x["couvert_par"])
            if x.get("a_confirmer"):
                note = (note + " · " if note else "") + i18n.t("msg.services_etat.th_plus_to_confirm",
                                                               n=len(x["a_confirmer"]))
            if "source_unread" in x:
                marque_lu = i18n.t("msg.services_etat.th_source_unread" if x["source_unread"]
                                   else "msg.services_etat.th_source_read")
                note = (note + " · " if note else "") + marque_lu
            lignes.append(" %s #%-6s %s %s %s %s  %s" % (
                "!" if x["urgence"] == "immediate" else " ", x["conversation"], _cellule(x["titre"], 28),
                _cellule(_type_court(x["canal_type"]), 7), _cellule(_quand_paris(x["derniere_reception_paris"],
                                                                                  maintenant), 12),
                _cellule(i18n.t("msg.services_etat.th_msgs", n=x["messages"]), 10), note))
            lignes += ["     → %s" % n for n in x.get("a_noter") or ()]
    if donnees.get("dossiers"):
        lignes.append("── " + i18n.t("msg.services_etat.th_section_dossiers"))
        for d in donnees["dossiers"]:
            note = ""
            if d.get("nouveaux"):
                note = " · " + i18n.t("msg.services_etat.th_case_new", n=d["nouveaux"])
            lignes.append("   #%-6s %s %s · %s%s" % (d["dossier"], _cellule(d["titre"], 28),
                                                      i18n.valeur(d["dossier_etat"]),
                                                      _echeance_texte(d["jours_ouvres"]), note))
    for nom in ("suites", "clos_sans_reponse"):
        if donnees.get(nom):
            lignes.append("── " + i18n.t("msg.services_etat.th_section_" + nom))
            for x in donnees[nom]:
                lignes.append("   %s · %s" % (i18n.t("msg.services_etat.th_message", id=x["message_id"], titre=_cellule(
                    x["titre"], 28).strip()), " · ".join(v for v in (x.get("a_faire"), x.get("ticket"), x.get("recu_paris")
                                                                     or x.get("relance_paris")) if v)))
                lignes.append("     → %s" % x["suite"])
    differee = donnees.get("qualification_differee")
    if differee:
        lignes.append("── " + i18n.t("msg.services_etat.th_section_qualification_differee"))
        noms = [x["nom"] for x in differee.get("contacts", []) + differee.get("sujets", [])]
        lignes.append("   " + ", ".join(noms))
        lignes += ["     → " + c for c in differee["commandes_suivantes"]]
    return lignes


def _quand_paris(local, maintenant):
    return _quand(local, maintenant)        # a local time with its offset reads as the same instant


def _depuis_saisi(valeur):
    try:
        return temps.saisie_vers_utc_iso(valeur)        # without a zone: local time, like the other typed dates
    except ValueError:
        raise ErreurUsage(i18n.t("msg.services_etat.th_bad_since", valeur=valeur)) from None


def _texte_attente(donnees, maintenant):
    lignes = [i18n.t("msg.services_etat.th_awaiting_summary", n=donnees["total"], depuis=donnees["depuis_paris"]),
              "%s %s %s %s %s" % (_cellule(i18n.t("msg.services_etat.th_col_conversation"), 36),
                                  _cellule(i18n.t("msg.services_etat.th_col_type"), 7),
                                  _cellule(i18n.t("msg.services_etat.th_col_last_word"), 18),
                                  _cellule(i18n.t("msg.services_etat.th_col_since"), 12),
                                  i18n.t("msg.services_etat.th_col_reminder"))]
    for x in donnees["attente_reponse"]:
        qui = i18n.t("msg.services_etat.th_word_" + x["dernier_mot"])
        if x["mode"]:
            qui = "%s (%s)" % (qui, x["mode"])
        lignes.append("%s %s %s %s %s" % (
            _cellule("#%s %s" % (x["conversation"], x["titre"] or ""), 36), _cellule(_type_court(x["canal_type"]), 7),
            _cellule(qui, 18), _cellule(_quand_paris(x["dernier_paris"], maintenant), 12),
            _echeance_texte(x["jours_ouvres"])))
    if donnees.get("dossiers"):
        lignes.append("── " + i18n.t("msg.services_etat.th_section_dossiers_tiers"))
        for d in donnees["dossiers"]:
            lignes.append("   #%-6s %s %s · %s" % (d["dossier"], _cellule(d["titre"], 28), d["dossier_etat"],
                                                    _echeance_texte(d["jours_ouvres"])))
    return lignes


def a_traiter(con, args, ctx):
    maintenant = ctx.maintenant()
    point = args.get("point")
    if point:
        point = _point_saisi(point, maintenant)     # visum#30
    if args.get("pourquoi"):          # visum#24 : l'état dérivé de ces messages, ouverts ou non
        return {"pourquoi": services_triage.pourquoi(con, args["pourquoi"])}
    if args.get("attente_reponse"):   # visum#25 : où le dernier mot est au titulaire ou à l'assistant
        depuis = (_depuis_saisi(args["depuis"]) if args.get("depuis")
                  else temps.vers_utc_iso(temps.analyser(maintenant) - timedelta(days=ATTENTE_REPONSE_JOURS)))
        return vue_attente_reponse(depot.tous(con, SQL_DERNIERS, (depuis,)), _echeances_par_conversation(con),
                                   depot.tous(con, SQL_DOSSIERS_ATTENTE), depuis, maintenant)
    canaux = _canaux(con)
    limite = args.get("limite") or 50
    paires = services_triage.liste(con)        # LA liste commune (to-handle, welcome, point, réveils)
    if args.get("messages"):                   # l'ancienne vue : une ligne par message
        sortie = vue_a_traiter(paires, limite, tous=bool(args.get("tous")),
                               resumer=lambda lignes: _messages_resumes(con, lignes, canaux))
    else:
        sortie = vue_conversations(paires, canaux, limite, maintenant, tous=bool(args.get("tous")),
                                   dossiers=depot.tous(con, SQL_DOSSIERS_ATTENTE))
        from . import services_brouillon
        convs_sortie = [x for v in sortie.values() if isinstance(v, list)
                        for x in v if isinstance(x, dict) and "conversation" in x]
        non_lus = _non_lus_source_canaux(con, [c["conversation"] for c in convs_sortie])
        for c in convs_sortie:
            if c["conversation"] in non_lus:
                c["source_unread"] = non_lus[c["conversation"]]
            if c.get("a_valider"):
                notes = services_brouillon.notes_de(con, c["conversation"])
                if notes:
                    c["a_noter"] = notes
    suites = services_suite.vue(con, maintenant)
    if suites:
        sortie["suites"] = suites
    differee = services_qualification.dettes_actives(con)
    if differee:
        sortie["qualification_differee"] = differee
    bloc_mise = services_brief._essayer(ctx, "mise_en_service",      # visum#342 : l'amorçage en tête, jamais bloquant
                                        lambda: services_mise_en_service.bloc(con, maintenant))
    if bloc_mise:
        sortie["mise_en_service"] = bloc_mise
    if not point or point == points.premier_point():        # "what is left?", and the first checkpoint of the day
        sans = services_sans_reponse.vue(con, maintenant)
        if sans:
            sortie["clos_sans_reponse"] = sans
    if not point:
        return sortie
    borne = borne_point(con, maintenant)
    sortie["point"] = point
    from . import services_rythme       # visum#174 : les rythmes de réveil en vigueur
    rythmes = services_rythme.vue(con, maintenant)
    if rythmes:
        sortie["rythmes_reveil"] = rythmes
    arrives = arrives_depuis(paires, borne, limite)
    resumes = _messages_resumes(con, [m for m, _ in arrives], canaux)
    for res, (_, e) in zip(resumes, arrives):
        res.update(_champs_etat(e))
    for res, (m, _) in zip(resumes, arrives):    # lot N12 : ce qui a déjà réveillé (réveil non-point lié, remis ou pris en compte) n'est pas redit comme neuf
        rv = depot.un(con, """SELECT r.id, r.motif, r.pris_en_compte_le FROM reveil_message rm JOIN reveil r ON r.id=rm.reveil_id
            WHERE rm.message_id=? AND r.motif<>'point' AND (r.notify_ok=1 OR r.pris_en_compte_le IS NOT NULL) ORDER BY r.id LIMIT 1""", (m["id"],))
        res["deja_signale"] = rv is not None
        if rv:
            res["signale_par_reveil"] = {"reveil": rv["id"], "motif": rv["motif"], "pris_en_compte": bool(rv["pris_en_compte_le"])}
    sortie["depuis_le_point_precedent"] = {
        "depuis_paris": p(borne), "deja_signales": sum(1 for r in resumes if r["deja_signale"]),
        "jamais_signales": sum(1 for r in resumes if not r["deja_signale"]), "messages": resumes}
    debut, fin = bornes_jour_paris(maintenant)
    sortie["agenda_du_jour"] = [
        {"id": e["id"], "debut_paris": p(e["debut"]), "fin_paris": p(e["fin"]), "sujet": e["sujet"],
         "organisateur": e["organisateur_nom"], "en_ligne": bool(e["en_ligne"])}
        for e in depot.tous(con, "SELECT * FROM evenement WHERE annule=0 AND debut>=? AND debut<? ORDER BY debut", (debut, fin))]
    if point and point == points.premier_point():       # lot N10 (visum#30 : le premier point du jour) : conflits d'agenda (jour + 2 suivants) et invitations sans réponse
        from . import services_agenda as sa
        sortie["agenda_8h"] = sa.point_8h(con, maintenant)
    from . import services_lecture      # visum#29 : la synthèse de lecture (groupée, plafonnée, datée ; rien n'est clos)
    sortie["synthese_lecture"] = services_lecture.vue_point(con, paires, point, maintenant)
    if lecture.est_revue_hebdo(point, maintenant):      # the upkeep of the week, never blocking
        from . import services_apprentissage
        revue = services_brief._essayer(ctx, "apprentissage", lambda: services_apprentissage.revue(con, ctx))
        if revue:
            sortie["apprentissage"] = revue
    sortie["relances_dues"] = _messages_resumes(con, _relances(con, maintenant), canaux)
    sortie["mandats_proposes"] = [
        {"id": m["id"], "titre": m["titre"], "origine": m["origine"], "justification": m["justification"],
         "propose_le": p(m["cree_le"])} for m in depot.tous(con, "SELECT * FROM mandat WHERE etat='propose' ORDER BY id")]
    envois = depot.envois_auto_non_rapportes(con)
    phase = depot.reglage(con, "phase")
    sortie["comptes_rendus_envois_auto"] = [
        {"envoi": e["id"], "le_paris": p(e["le"]), "canal": e["canal"], "marque": e["marque"],
         "mandat": e["mandat"], "message": e["message_id"], "simule": bool(e["simule"]), "http": e["http"],
         "rapport": regles.phase_compte_rendu(phase, e["supervision"])} for e in envois]
    sortie["lecture_pure"] = i18n.m("msg.services_etat.read_only_checkpoint")
    return sortie


# ---------------------------------------------------------------- message
def destinataires_mail(con, m):
    """To / cc enregistrés d'un mail, le titulaire repéré.  le titulaire n'était jamais enregistré : s'il n'y
    figure pas, l'absence ne prouve RIEN (relire à Graph avec `--frais`), et la vue le dit."""
    from . import services_canal_membres as scm
    moi = scm.adresses_titulaire_en_base(con)
    lignes = depot.tous(con, "SELECT nom, mail, role, personne_id FROM message_destinataire WHERE message_id=? "
                             "ORDER BY role DESC, id", (m["id"],))
    liste = [{"role": x["role"], "nom": x["nom"], "mail": x["mail"], "titulaire": (x["mail"] or "").lower() in moi}
             for x in lignes]
    note = None
    if not any(x["titulaire"] for x in liste):
        note = i18n.m("msg.services_etat.owner_not_in_recipients")
    return {"liste": liste, "note": note}


def sans_texte(corps):
    """visum#163 : le corps enregistré (ou relu) est-il vide ? Affichage seulement, la base n'en garde rien."""
    return not (corps or "").strip()


def _non_listees(con, m):
    note = mem.note_pieces_a_lister(con, m)
    return {"pieces_non_listees": note} if note else {}


def _pieces_connues(con, m, canal):
    """The attachments known for a message, read in the database only. A mail that has some, none of them listed, says
    so: `pieces` is then None, never an empty list that reads as "no attachment"."""
    a_lister = mem.note_pieces_a_lister(con, m)
    if a_lister:
        return {"pieces": None, "pieces_non_listees": a_lister, "images": None}
    pieces = [{"id": x["id"], "nom": x["nom"], "type": x["type"], "taille": x["taille"], "genre": x["genre"],
               "lue_paris": p(x["lue_le"]), **_resume_agent(con, x["id"])}
              for x in depot.tous(con, "SELECT * FROM piece WHERE message_id=? ORDER BY id", (m["id"],))]
    return {"pieces": pieces, **a_resumer(pieces, bool(canal) and canal["type"] == "conversation_mail"),
            "images": ligne_images([x for x in pieces if x["genre"] == "image"])}


def texte_message_voir(donnees, maintenant=None):
    """Text screen for `message show`: flag a `--fresh` mismatch at the top, otherwise use generic rendering."""
    frais = donnees.get("frais") if isinstance(donnees, dict) else None
    if not isinstance(frais, dict) or frais.get("identique") is not False:
        return None
    from . import cli, sortie as sortie_mod
    lignes = ["! Warning: live source differs from stored message (see fresh block below)."]
    lignes.extend(cli.rendre_texte(sortie_mod.traduire(donnees)))
    return lignes


def message_voir(con, args, ctx):
    m = _message(con, args["id"])
    canal = depot.un(con, "SELECT * FROM canal WHERE id=?", (m["canal_id"],))
    sortie = dict(resume_message(m, canal, mode_message(con, m, canal)), **_regle(con, m))
    sortie["auteur_mail"] = m["auteur_mail"]
    sortie["auteur_personne"] = (depot.un(con, "SELECT id, slug, nom FROM personne WHERE id=?", (m["auteur_personne_id"],))
                                 if m["auteur_personne_id"] else None)
    if canal and canal["type"] == "conversation_mail":
        sortie["destinataires"] = destinataires_mail(con, m)
    sortie.update({"corps_texte": m["corps_texte"]} if args.get("entier") else corps_lisible(con, m, canal))
    if sans_texte(m["corps_texte"]):
        sortie["sans_texte"] = i18n.m("msg.services_etat.no_text_stored")
    sortie["source_class"] = m.get("source_class")
    lus = _lus_source_messages(con, [m["id"]])
    if m["id"] in lus:
        sortie["source_read"] = lus[m["id"]]
    from . import services_echos
    echo = services_echos.originaux(con, [m]).get(m["id"]) if canal and canal["type"] == "conversation_mail" else None
    if echo:            # visum#69 : ce mail de notification reprend un message de chat déjà collecté
        sortie["echo_de"] = echo
    from . import services_fusion       # visum#144 : « peut-être la même personne que… »
    peut_etre = services_fusion.suggestions_de(con, m["auteur_personne_id"])
    if peut_etre:
        sortie["peut_etre"] = peut_etre
    from . import services_suivi        # visum#134 : groupe sans décision de suivi
    groupe = services_suivi.lignes_groupes_lus(con, [m["canal_id"]]).get(m["canal_id"])
    if groupe:
        sortie["groupe_a_decider"] = groupe
    sortie["liens"] = {"source_message": m["ref_message"], "source_conversation": m["ref_conversation"],
                       "internet_message": m["internet_message_id"]}
    sortie.update(_pieces_connues(con, m, canal))
    sortie["historique_statut"] = [{"statut": s["statut"], "le": p(s["le"]), "par": s["par"], "raison": s["raison"]}
                                   for s in depot.tous(con, "SELECT * FROM message_statut WHERE message_id=? ORDER BY id", (m["id"],))]
    sortie["reactions"] = [{"reaction": x["reaction"], "nom": x["nom"], "emetteur": x["emetteur"], "le": p(x["le"]),
                            "retiree": p(x["retiree_le"])} for x in depot.tous(
        con, "SELECT * FROM message_reaction WHERE message_id=? ORDER BY le, id", (m["id"],))]      # 
    sortie["discussion"] = discussion_recente(con, m, 8)
    if args.get("frais"):
        sortie["frais"] = _relire(con, ctx, m, canal)
    return sortie


def _relire(con, ctx, m, canal):
    """Relit le message chez son compte (lecture seule) ; erreurs externes remontées telles quelles (code 4).:
    un mail dont l'id distant ne répond plus (déplacé) est retrouvé par son internet_message_id, la base prend le
    nouvel id (message et pièces, trace `message_statut`) et la relecture est refaite UNE fois."""
    if not m["ref_message"]:
        raise ErreurUsage(i18n.t("msg.services_etat.no_graph_id"))
    from . import connecteurs
    c, compte = connecteurs.source_du_canal(con, ctx.conf, canal)
    with connecteurs.avec_compte(compte):
        brut = _message_source(con, ctx, c, m, canal)
    retour = {"objet": brut.get("objet"), "auteur": brut.get("auteur_nom"), "recu_paris": p(brut.get("recu_le")),
              "corps_texte": brut.get("corps_texte"), "pieces": brut.get("pieces") or [],
              "images": brut.get("images") or [], "destinataires": brut.get("destinataires"),
              "identique": meme_corps(m["corps_texte"], brut.get("corps_texte")),
              "sans_texte": i18n.m("msg.services_etat.no_text_source") if sans_texte(brut.get("corps_texte")) else None}
    if brut.get("lu") is not None:
        retour["source_read"] = bool(brut["lu"])
    return retour


def _message_source(con, ctx, c, m, canal):
    if canal["type"] == "conversation_mail":
        from . import services_mail
        brut, _ = services_mail.lire_mail_avec_rattrapage(con, ctx, m, c, c.lire_mail)
        if not brut:
            raise ErreurUsage(i18n.t("msg.services_etat.not_found_in_graph"), code="message_introuvable")
    elif canal["type"] == "canal_equipe":
        parent_ref = None
        if m.get("repond_a_id"):
            parent = depot.un(con, "SELECT ref_message FROM message WHERE id=?", (m["repond_a_id"],))
            parent_ref = parent["ref_message"] if parent else None
        brut = c.lire_message_canal_equipe(canal["ref_externe"], m["ref_message"], parent_ref=parent_ref)
        if not brut:
            raise ErreurUsage(i18n.t("msg.services_etat.not_found_in_graph"), code="message_introuvable")
    else:
        apres = temps.vers_utc_iso(temps.analyser(m["recu_le"]) - timedelta(seconds=1))
        trouves = [x for x in c.lire_chat(canal["ref_externe"], apres_iso=apres, top=20)
                   if x.get("ref_message") == m["ref_message"]]
        if not trouves:
            raise ErreurUsage(i18n.t("msg.services_etat.not_found_in_graph"), code="message_introuvable")
        brut = trouves[0]
    return brut


def discussion_recente(con, m, n=8):
    lignes = depot.tous(con, """SELECT * FROM message WHERE canal_id=? AND id<>? ORDER BY recu_le DESC LIMIT ?""",
                        (m["canal_id"], m["id"], n))
    return [{"id": x["id"], "auteur": em.auteur_affiche(x), "emetteur": x["emetteur"],
             "recu_paris": p(x["recu_le"]), "apercu": apercu(x["corps_texte"], 200), "statut": x["statut"]}
            for x in reversed(lignes)]


def message_qualifier(con, args, ctx):
    m = _message(con, args["id"])
    args = dict(args)
    for k, vide in (("sujet", "aucun"), ("dossier", "aucun"), ("relance", "aucune")):
        if args.get(k) == "none":       # the word the help gives
            args[k] = vide
    sans_reponse = bool(args.get("sans_reponse"))
    if not sans_reponse and not any(args.get(k) is not None for k in ("statut", "sujet", "dossier", "relance", "a_faire", "ticket")):
        raise ErreurUsage(i18n.t("msg.services_etat.nothing_to_qualify"))
    if sans_reponse and args.get("statut") not in (None, "clos"):
        raise ErreurUsage(i18n.t("msg.services_etat.no_reply_closes"))
    a_faire, ticket = (args.get("a_faire") or "").strip() or None, (args.get("ticket") or "").strip() or None
    deja = services_suite.courante(con, m["id"])
    date_choisie = services_suite.date_par_defaut(args.get("relance"), a_faire, deja and m["echeance_relance"],
                                                  ctx.maintenant())
    if date_choisie:
        args["relance"] = date_choisie
    services_suite.controler("clos" if sans_reponse else args.get("statut") or m["statut"], args.get("relance"), a_faire, deja)
    changements = {}
    if args.get("sujet") is not None:
        changements["sujet_id"] = None if args["sujet"] == "aucun" else mem.trouver_sujet(con, args["sujet"])["id"]
        changements["sujet_source"] = "explicite"
    if args.get("dossier") is not None:
        changements["dossier_id"] = None if args["dossier"] == "aucun" else mem.trouver(con, "dossier", args["dossier"])["id"]
    if args.get("relance") is not None:
        changements["echeance_relance"] = None if args["relance"] == "aucune" else mem.parse_instant(args["relance"])
    parole_id = mem._parole(con, ctx, args.get("parole"))
    with depot.transaction(con):
        modifies = depot.modifier(con, "message", m["id"], changements, par=ctx.par, parole_id=parole_id) if changements else []
        if sans_reponse:        # written even on a message already closed: it answers the checkpoint
            depot.ajouter_etat(con, "message_statut", "message_id", m["id"], "clos", par=ctx.par, parole_id=parole_id,
                               raison=services_sans_reponse.raison(args.get("raison")), le=ctx.maintenant())
            modifies.append("statut")
        elif _qualifier_statut_message(con, m, args.get("statut"), ctx, raison=args.get("raison"), parole_id=parole_id):
            modifies.append("statut")
        services_suite.noter(con, ctx, dict(m, **changements), args.get("relance"), a_faire, ticket, parole_id)
    apres = depot.un(con, "SELECT statut, sujet_id, dossier_id, echeance_relance FROM message WHERE id=?", (m["id"],))
    message_apres = dict(m, **apres)
    sortie = {"id": m["id"], "modifies": modifies, "statut": apres["statut"], "sujet_id": apres["sujet_id"],
              "dossier_id": apres["dossier_id"], "relance_paris": p(apres["echeance_relance"]),
              **({"a_faire": a_faire} if a_faire else {}),
              **({"a_noter": i18n.m("msg.services_suite.date_chosen", le=date_choisie, id=m["id"])} if date_choisie else {}),
              **({"ticket": ticket} if ticket else {}),
              **_a_savoir_qualifie(con, ctx, message_apres, args)}
    actions = _actions_requises(con, [message_apres], _canaux(con))
    if actions:
        sortie["required_actions"] = actions
    return sortie


def _a_savoir_qualifie(con, ctx, m, args):
    """After `message qualify`: the rules of the topic just set and its project's agent; the closing rules when the
    message is closed. Compact (`--full-rules` off, the default): the general rules are one line of ids."""
    situations = lambda: [_situation(m, _canaux(con).get(m["canal_id"]))]
    sortie, montrees, gen_ids = {}, [], []
    compact = not args.get("full_rules")
    if args.get("sujet") is not None and m["sujet_id"] is not None:
        regles_, gen_, trace = services_brief.regles_du_moment_compactes(
            con, ctx, ("message_received", "writing"), situations, garder="sujet", compact=compact)
        montrees += trace
        gen_ids += gen_
        if regles_:
            sortie["regles"] = regles_
        agent = services_brief.agent_du_sujet(con, ctx, m["sujet_id"])
        if agent:
            sortie["agent_projet"] = agent
    if args.get("statut") in ("clos", "ignore"):
        regles_, gen_, trace = services_brief.regles_du_moment_compactes(
            con, ctx, ("closing",), situations, compact=compact)
        montrees += trace
        gen_ids += gen_
        if regles_:
            sortie["regles"] = sortie.get("regles", []) + regles_
    ligne = pur_savoir.ligne_regles_generales(gen_ids)
    if ligne:
        sortie["general_rules_applied"] = ligne
    if args.get("statut") == "clos":
        sortie.update(services_brief.reste_a_faire(con, ctx, situations))
    services_brief.tracer(con, ctx, montrees)
    return sortie


RAISON_REPONSE_LUE = "settled_by_reply"         # visum#132: the agent read the reply and closed (`settled_by_reply #ID`)


def message_confirmer(con, args, ctx):
    """`message confirm CONVERSATION --outcome settled|to_reply` (visum#132): the agent read the owner's reply and decides
    for every `to_confirm` message of the conversation at once. Messages received after the reply are not touched."""
    canal_id = args["discussion"]
    choisis = [(m, e) for m, e in services_triage.liste(con)
               if m["canal_id"] == canal_id and e["state"] == triage.A_CONFIRMER]
    clore = args["issue"] == "conclu"
    maintenant = ctx.maintenant()
    with depot.transaction(con):
        for m, e in choisis:
            depot.ajouter_etat(con, "message_statut", "message_id", m["id"], "clos" if clore else "a_repondre",
                               par=ctx.par, raison="%s #%d" % (RAISON_REPONSE_LUE, e["covered_by"]) if clore else None,
                               le=maintenant)
    return {"conversation": canal_id, "statut": "clos" if clore else "a_repondre", "total": len(choisis),
            "ids": [m["id"] for m, _ in choisis], "couvert_par": sorted({e["covered_by"] for _, e in choisis})}


def message_chercher(con, args, ctx):
    q = requete_fts(args["texte"])
    lignes = depot.tous(con, """SELECT m.*, snippet(message_fts, 1, '[', ']', '…', 12) AS extrait
        FROM message_fts JOIN message m ON m.id=message_fts.rowid WHERE message_fts MATCH ?
        ORDER BY m.recu_le DESC LIMIT ?""", (q, args.get("limite") or 10))
    canaux = _canaux(con)
    return {"requete": args["texte"], "resultats": [
        dict(resume_message(m, canaux.get(m["canal_id"])), extrait=m["extrait"]) for m in lignes]}


# ---------------------------------------------------------------- pièces
def _resume_agent(con, pid):
    note = mem.resume_piece(con, pid)
    return {"resume_agent": note["texte"]} if note else {}


def a_resumer(pieces, mail, lue=False):
    """{"a_resumer": one sentence} when the agent has not yet said what an attachment holds, else {} (pur). An image of a
    mail may be a logo or a signature: it counts once read, never before."""
    ids = [x["id"] for x in pieces if not x.get("resume_agent")
           and (lue or x.get("lue_paris") or not (mail and x["genre"] == "image"))]
    return {"a_resumer": i18n.m("msg.services_etat.to_summarise", id=ids[0], ids=", ".join(map(str, ids)))} if ids else {}


def piece_lister(con, args, ctx):
    """Reads the attachments of this one message at the source and records them, as the collection does. Never called by a
    read command. Replayable: an attachment already known keeps its id and its read mark."""
    m = _message(con, args["id"])
    if not m["ref_message"]:
        raise ErreurUsage(i18n.t("msg.services_etat.no_graph_id"))
    canal = depot.un(con, "SELECT * FROM canal WHERE id=?", (m["canal_id"],))
    from . import connecteurs
    conn, compte = connecteurs.source_du_canal(con, ctx.conf, canal)
    with connecteurs.avec_compte(compte):
        brut = _message_source(con, ctx, conn, m, canal)
    if not brut:
        raise ErreurUsage(i18n.t("msg.services_etat.not_found_in_graph"), code="message_introuvable")
    with depot.transaction(con):
        collecte.enregistrer_pieces(con, m["id"], brut)
    sortie = {"message": m["id"], "objet": m["objet"], **_pieces_connues(con, _message(con, m["id"]), canal)}
    if not sortie["pieces"]:
        sortie["note"] = i18n.t("msg.services_etat.no_attachment_at_source")
    return sortie


def piece_lire(con, args, ctx):
    pc = mem.trouver(con, "piece", args["id"], i18n.t("msg.services_etat.attachment_label"))
    m = _message(con, pc["message_id"])
    if not m["ref_message"] or not pc["ref_piece"]:
        raise ErreurUsage(i18n.t("msg.services_etat.attachment_no_graph_id", id=pc["id"]))
    dossier = chemin_pieces()
    os.makedirs(dossier, mode=0o700, exist_ok=True)
    plateforme.proteger(dossier)
    canal = depot.un(con, "SELECT * FROM canal WHERE id=?", (m["canal_id"],))
    from . import connecteurs
    conn, compte = connecteurs.source_du_canal(con, ctx.conf, canal)
    mail_joint = None
    with connecteurs.avec_compte(compte):
        kw_parent = {}
        if canal and canal["type"] == "canal_equipe" and m.get("repond_a_id"):
            parent = depot.un(con, "SELECT ref_message FROM message WHERE id=?", (m["repond_a_id"],))
            if parent and parent["ref_message"]:
                kw_parent["parent_ref"] = parent["ref_message"]
        if pc.get("genre") == "image" and canal and canal["type"] != "conversation_mail":
            # image collée Teams (contenu hébergé du HTML), téléchargée par son chemin dédié
            chemin = conn.telecharger_image_chat(canal["ref_externe"], m["ref_message"],
                                                 pc["ref_piece"], dossier, pc["nom"], **kw_parent)
        elif registre.capacite("voie_piece", conn)(canal and canal["type"]) == "chat":     # fichier partagé dans un chat/canal Teams
            chemin = conn.telecharger_piece_chat(canal["ref_externe"], m["ref_message"], pc["ref_piece"],
                                                 dossier, pc["nom"], **kw_parent)
        else:
            try:
                chemin, mail_joint = conn.telecharger_piece_detail(m["ref_message"], pc["ref_piece"], dossier)
            except Exception as e:      # noqa: BLE001 : seul l'id Graph périmé se rattrape, le reste remonte tel quel
                if not registre.capacite("id_perime", conn)(e):
                    raise
                # mail déplacé, ancien (la collecte ne le reverra pas) : retrouvé par son internet_message_id,
                # ids du message ET de ses pièces remis à jour en base (trace message_statut), puis UNE seconde tentative
                from . import services_mail
                m = services_mail.rafraichir_ref_message(con, ctx, m, conn)
                pc = depot.un(con, "SELECT * FROM piece WHERE id=?", (pc["id"],))     # l'id de la pièce a changé aussi
                chemin, mail_joint = conn.telecharger_piece_detail(m["ref_message"], pc["ref_piece"], dossier)
    with depot.transaction(con):
        depot.modifier(con, "piece", pc["id"], {"lue_le": ctx.maintenant()}, par=ctx.par)
    sortie = {"piece": pc["id"], "nom": pc["nom"], "message": m["id"], "chemin": chemin, "lue_paris": p(ctx.maintenant()),
              "rappel": i18n.t("msg.services_etat.delete_after_reading", chemin=chemin)}
    if mail_joint:      # mail joint à un mail, lisible sans ouvrir le .eml (donnée : jamais écrite au journal)
        mail_joint = dict(mail_joint)
        mail_joint["date_paris"] = p(mail_joint.pop("date")) if mail_joint.get("date") else None
        sortie["mail_joint"] = mail_joint
    sortie.update(_resume_agent(con, pc["id"]))
    sortie.update(a_resumer([dict(id=pc["id"], genre=pc["genre"], resume_agent=sortie.get("resume_agent"))], False, lue=True))
    return sortie


# ---------------------------------------------------------------- contexte (D8)
def _mandats_applicables(con, canal_id, canal_type, personne_ids, sujet_id):
    """Règles de la matrice qui visent ce canal, ce type, ces personnes (ou leurs groupes) ou ce sujet."""
    groupes = set()
    for pid in personne_ids:
        groupes.update(g["groupe_id"] for g in depot.tous(
            con, "SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL", (pid,)))
    sortie = []
    for r in depot.matrice_a(con, depot.maintenant()):
        vise = ((canal_id is not None and r["canal_id"] == canal_id) or (canal_type and r["canal_type"] == canal_type)
                or r["personne_id"] in personne_ids or (r["groupe_id"] in groupes if r["groupe_id"] else False)
                or (sujet_id is not None and r["sujet_id"] == sujet_id))
        if vise or (r["defaut_systeme"] and not any((r["canal_id"], r["canal_type"], r["personne_id"], r["groupe_id"], r["sujet_id"]))):
            sortie.append({"regle": r["id"], "envoi": r["envoi"], "marque": r["marque"], "mandat": r["mandat_id"],
                           "titre": r["mandat_titre"], "defaut_systeme": bool(r["defaut_systeme"]),
                           "parole": mem._parole_ligne(con, r["mandat_parole_id"])})
    return sortie


def _historique_envois(con, canal_ids, message_ids, limite=10):
    if not canal_ids and not message_ids:
        return {"propositions": [], "envois": []}
    cc, mm = ",".join("?" * len(canal_ids)) or "NULL", ",".join("?" * len(message_ids)) or "NULL"
    props = depot.tous(con, """SELECT pr.*, r.reponse, r.verdict FROM proposition pr
        LEFT JOIN reponse_titulaire r ON r.proposition_id=pr.id
        WHERE pr.canal_id IN (%s) OR pr.message_id IN (%s) ORDER BY pr.id DESC LIMIT ?""" % (cc, mm),
                      list(canal_ids) + list(message_ids) + [limite])
    envois = depot.tous(con, """SELECT * FROM envoi WHERE canal_id IN (%s) OR message_id IN (%s)
        ORDER BY id DESC LIMIT ?""" % (cc, mm), list(canal_ids) + list(message_ids) + [limite])
    return {
        "propositions": [{"id": x["id"], "le": p(x["cree_le"]), "message": x["message_id"], "texte": apercu(x["texte"], 200),
                          "jugement_auto": x["jugement_auto"], "action": x["action"], "etat": x["etat"],
                          "reponse_titulaire": x["reponse"], "verdict": x["verdict"]} for x in props],
        "envois": [{"id": x["id"], "le": p(x["le"]), "mode": x["mode"], "marque": x["marque"], "simule": bool(x["simule"]),
                    "message": x["message_id"], "type": x["type"]} for x in envois]}


def contexte_message(con, args, ctx):
    m = _message(con, args["id"])
    canal = depot.un(con, "SELECT * FROM canal WHERE id=?", (m["canal_id"],))
    pe = depot.un(con, "SELECT * FROM personne WHERE id=?", (m["auteur_personne_id"],)) if m["auteur_personne_id"] else None
    doss = depot.un(con, "SELECT * FROM dossier WHERE id=?", (m["dossier_id"],)) if m["dossier_id"] else None
    suj = depot.un(con, "SELECT * FROM sujet WHERE id=?", (m["sujet_id"],)) if m["sujet_id"] else None
    resume = resume_message(m, canal, mode_message(con, m, canal))
    resume.pop("apercu", None)                               # the whole text follows
    lus = _lus_source_messages(con, [m["id"]])
    if m["id"] in lus:
        resume["source_read"] = lus[m["id"]]
    sortie = {
        "message": dict(resume, **corps_lisible(con, m, canal), **_regle(con, m), **_non_listees(con, m)),
        "discussion_recente": discussion_recente(con, m, 10),
        "personne": mem.fiche_personne(con, pe, historique=False) if pe else None,
        "dossier": mem.fiche_dossier(con, doss) if doss else None,
        "sujet": {"slug": suj["slug"], "libelle": suj["libelle"], "perimetre": suj["perimetre"]} if suj else None,
        "mandats_applicables": _mandats_applicables(con, m["canal_id"], canal["type"] if canal else None,
                                                    [pe["id"]] if pe else [], m["sujet_id"]),
        "historique_reponses": _historique_envois(con, [m["canal_id"]], [m["id"]], 3),
        "journal_recent": [dict(e, texte=apercu(e["texte"], 200)) for e in mem.journal_lister(
            con, {"personne": pe["id"], "limite": 3}, ctx, signaler=False)["entrees"]] if pe else [],
    }
    if pe and len(sortie["personne"].get("notes") or ()) > 1:
        sortie["personne"]["notes"] = sortie["personne"]["notes"][:1]
        sortie["personne"]["autres_notes"] = i18n.m("msg.services_etat.more_notes", slug=pe["slug"])
    return dict({k: v for k, v in sortie.items() if v not in (None, [], {})},
                suite=i18n.m("msg.services_etat.rules_in_brief", id=m["id"]))


def contexte_personne(con, args, ctx):
    pe = mem.resoudre_personne(con, args["id"], ctx)
    msgs = depot.tous(con, "SELECT * FROM message WHERE auteur_personne_id=? ORDER BY recu_le DESC LIMIT 10", (pe["id"],))
    canaux = _canaux(con)
    canal_ids = sorted({m["canal_id"] for m in msgs})
    mandats = _mandats_applicables(con, None, None, [pe["id"]], None)
    doss = depot.tous(con, """SELECT d.* FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id
        WHERE dp.personne_id=? AND d.etat NOT IN ('clos','abandonne')""", (pe["id"],))
    return {
        "personne": mem.fiche_personne(con, pe),
        "messages_recents": _messages_resumes(con, msgs, canaux),
        "dossiers_ouverts": [mem.resume_dossier(d) for d in doss],
        "regles": services_rule.du_contexte(con, ctx, services_rule.contexte(
            con, [pe["id"]], dossiers=[d["id"] for d in doss])),
        "mandats_applicables": mandats,
        "historique_reponses": _historique_envois(con, canal_ids, [m["id"] for m in msgs]),
        "journal_recent": mem.journal_lister(con, {"personne": pe["id"], "limite": 10}, ctx, signaler=False)["entrees"],
    }


def contexte_dossier(con, args, ctx):
    d = mem.trouver(con, "dossier", args["id"])
    msgs = depot.tous(con, "SELECT * FROM message WHERE dossier_id=? ORDER BY recu_le DESC LIMIT 10", (d["id"],))
    personnes = depot.tous(con, "SELECT personne_id FROM dossier_personne WHERE dossier_id=?", (d["id"],))
    pids = [x["personne_id"] for x in personnes]
    return {
        "dossier": mem.fiche_dossier(con, d),
        "personnes": [mem.fiche_personne(con, mem.trouver(con, "personne", i), historique=False) for i in pids],
        "messages_recents": _messages_resumes(con, msgs),
        "regles": services_rule.du_contexte(con, ctx, services_rule.contexte(
            con, pids, sujet_id=d["sujet_id"], dossiers=[d["id"]])),
        "mandats_applicables": _mandats_applicables(con, None, None, pids, d["sujet_id"]),
        "historique_reponses": _historique_envois(con, sorted({m["canal_id"] for m in msgs}), [m["id"] for m in msgs]),
        "journal_recent": mem.journal_lister(con, {"dossier": d["id"], "limite": 10}, ctx, signaler=False)["entrees"],
    }


# ---------------------------------------------------------------- registre des commandes
COMMANDES = [
    {"nom": "etat", "aide": "application status: collection, auto mode, phase, mandates, wake-ups, token scopes, database",
     "args": [], "fn": etat},
    {"nom": "reveil voir", "aide": "first call after a wake-up: reason, messages, short context; marks as acknowledged",
     "args": [("numero", {}), ("--full-rules", {"action": "store_true",
                                              "help": "expand general global rules in full instead of a compact ID line"})],
     "fn": reveil_voir},
    {"nom": "reveil clore", "aide": "close a wake-up (acted or nothing to do); optionally qualify its open messages",
     "args": [("numero", {}), ("--suite", {"required": True, "choices": ("agi", "rien")}),
              ("--messages", {"choices": STATUTS_MESSAGE,
                              "help": "qualify open messages of this wake-up with this status (reason: wakeup_closed)"}),
              ("--a-sec", {"action": "store_true", "help": "dry run: show the counts without writing"})],
     "fn": reveil_clore},
    {"nom": "point clore", "aide": "close a checkpoint (a configured time such as 13:00, or current, the default): "
                                   "advances `point_precedent` and marks automatic sends as reported; no-op if already closed",
     "args": [("--point", {"default": "courant", "metavar": "HH:MM|current"})], "fn": point_clore},
    {"nom": "point lister", "aide": "the effective checkpoint schedule per scope (default, spaces, accounts)",
     "args": [], "fn": point_lister},
    {"nom": "reveil lister", "aide": "open wake-ups (or --tous)",
     "args": [("--tous", {"action": "store_true"}), ("--limite", {"type": int, "help": "at most N wake-ups (default 30; 0: all)"})], "fn": reveil_lister},
    {"nom": "a-traiter", "aide": "conversations that need the owner, one line each, in sections (to handle, first contacts, to confirm, to read, cases); --messages: one line per message; --awaiting-reply: where the last word is yours or the assistant's; --checkpoint adds the check-in summary",
     "args": [("--point", {"nargs": "?", "const": "courant", "metavar": "HH:MM|current",
                           "help": "checkpoint summary: a configured time (13:00) or current (no value); read-only, "
                                   "`checkpoint close` closes it"}),
              ("--limite", {"type": int, "default": 50}),
              ("--tous", {"action": "store_true", "help": "also list the hidden messages (informational, handled)"}),
              ("--pourquoi", {"type": int, "nargs": "+", "metavar": "ID",
                              "help": "explain the derived state of these messages (open or not)"}),
              ("--messages", {"action": "store_true", "help": "one line per message (the view before visum#25)"}),
              ("--attente-reponse", {"action": "store_true",
                                     "help": "conversations where the last word is the owner's or the assistant's, "
                                             "and the cases waiting for a third party"}),
              ("--depuis", {"help": "with --awaiting-reply: last words on or after this date (default: the last 30 "
                                    "days)"})],
     "fn": a_traiter, "texte": texte_a_traiter},
    {"nom": "message voir", "aide": "message details, conversation, links; --frais re-reads from the connector",
     "args": [("id", {}), ("--frais", {"action": "store_true"}),
              ("--entier", {"action": "store_true", "help": "the whole text, with the quoted history of a mail"})],
     "fn": message_voir, "texte": texte_message_voir},
    {"nom": "message qualifier", "aide": "set status, topic, case, or follow-up on a message (logged in the message status history)",
     "args": [("id", {}), ("--statut", {"choices": STATUTS_MESSAGE}), ("--sujet", {"help": "slug, id or `none`"}),
              ("--sans-reponse", {"action": "store_true", "help": "no answer is needed: close it, and never list it as closed without a reply"}),
              ("--dossier", {"help": "id or `none`"}), ("--relance", {"help": "YYYY-MM-DD, ISO or `none`"}),
              ("--a-faire", {"help": "what is left to do at that date, even on a closed message: the checkpoint brings it back"}),
              ("--ticket", {"help": "the ticket noted for this message"}),
              ("--raison", {}), ("--parole", {"help": "the owner's approval (optional)"}),
              ("--full-rules", {"action": "store_true",
                                "help": "expand general global rules in full instead of a compact ID line"})],
     "fn": message_qualifier},
    {"nom": "message confirmer", "aide": "settle the messages of a conversation that a reply of the owner may cover "
                                         "(`to_confirm`), after reading that reply",
     "args": [("discussion", {"type": int, "help": "conversation id, as listed by `to-handle`"}),
              ("--issue", {"required": True, "choices": ("conclu", "a_repondre"),
                           "help": "settled: the reply answers, close them; to_reply: something is still expected "
                                   "(when in doubt)"})], "fn": message_confirmer},
    {"nom": "message chercher", "aide": "full-text search (subject and body)",
     "args": [("texte", {}), ("--limite", {"type": int, "default": 10})], "fn": message_chercher},
    {"nom": "piece lister", "aide": "list the attachments of one message at the source and record them, to read them next "
                                    "(an old mail shows \"attachments not listed\")",
     "args": [("id", {"help": "message id"})], "fn": piece_lister},
    {"nom": "piece lire", "aide": "download an attachment (mail or chat file) or pasted image, mark it read; "
                                  "delete after reading",
     "args": [("id", {})], "fn": piece_lire},
    {"nom": "contexte message", "aide": "dig into a message: its conversation, the person, past replies (the rules: `brief --message ID`)",
     "args": [("id", {})], "fn": contexte_message},
    {"nom": "contexte personne", "aide": "everything needed to dig into a person, in one call",
     "args": [("id", {"help": "id or slug"})], "fn": contexte_personne},
    {"nom": "contexte dossier", "aide": "everything needed to dig into a folder, in one call",
     "args": [("id", {})], "fn": contexte_dossier},
]
