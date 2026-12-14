"""Mails écrits par l'outil (lot N19) : `mail transferer | repondre | creer`, et `mail dedoublonner`
(nettoyage des doublons laissés par les mails déplacés).

Sur proposition validée par le titulaire (ou parole vérifiée du titulaire) l'outil écrit à qui il faut ; SEUL le mode automatique garde
ses limites (aucun mandat n'ouvre l'envoi automatique d'un mail). Chaîne : `preflight ouvrir --action mail --mail-operation …`
(destinataires EXACTS, alertes de domaine, pièces) -> `preflight confirmer PF-N --texte … --objet …` (lie texte, objet, to/cc/bcc,
pièces) -> `mail … --preflight PF-N (--proposition ID | --parole …)`.

Les règles pures sont dans `noyau/mail.py`, la construction des corps Graph et le Markdown dans `connecteurs/m365/analyse.py`,
les appels Graph dans `connecteurs/m365/connecteur.py` (brouillon -> relu -> comparé -> envoyé). Ce module lit la base, réserve
l'envoi (une seule fois, jamais de rejeu après incertain), appelle le connecteur et trace.
"""
import json
import mimetypes
import os
import sqlite3

from . import collecte, i18n, notification, paroles, services_brief, services_envoi as se, services_memory_prompts, services_preflight as sp, services_regles as sr
from . import services_qualification
from .connecteurs import base as base_connecteur, registre
from .connecteurs.base import ErreurDestinatairesEcart, ErreurPiecesEcart
from .erreurs import ErreurExterne, ErreurUsage, Refus
from .noyau import depot, mail as mp, preflight as pfl, recherche as rch, regles, temps, texte as mise_en_forme
from .services_memoire import p, resoudre_personne

CANAL_NOUVEAU_REF = "mail-nouveau"
CANAL_NOUVEAU_TITRE = "Nouveaux mails (assistant)"


# ====================================================================== lecture en base et configuration

def canal_nouveau(con, creer=False, systeme=None, compte_id=None, espace_id=None):
    """Canal pseudo des mails sans message d'origine (`creer`) : type `conversation_mail`, ref `mail-nouveau`. Créé par
    `preflight ouvrir` seulement (écriture)."""
    sys_nom = systeme or registre.systeme()
    if compte_id is not None:
        c = depot.un(con, "SELECT * FROM canal WHERE systeme=? AND compte_id=? AND ref_externe=?",
                     (sys_nom, compte_id, CANAL_NOUVEAU_REF))
    else:
        c = depot.un(con, "SELECT * FROM canal WHERE systeme=? AND ref_externe=? ORDER BY id LIMIT 1",
                     (sys_nom, CANAL_NOUVEAU_REF))
    if c is None and creer:
        from .noyau import espaces as esp_pur
        cid = depot.inserer(con, "canal", {
            "systeme": sys_nom, "type": "conversation_mail", "ref_externe": CANAL_NOUVEAU_REF,
            "titre": CANAL_NOUVEAU_TITRE, "compte_id": compte_id, "espace_id": espace_id,
            "outil": esp_pur.outil_de(sys_nom, "conversation_mail"),
        }, par="code", tracer=True)
        c = depot.un(con, "SELECT * FROM canal WHERE id=?", (cid,))
    return c


def reglages(ctx):
    """(liste noire, extensions interdites) depuis assistant.ini ([mail])."""
    return (mp.lire_liste_noire(ctx.conf.get("mail", "jamais_ecrire", fallback="")),
            mp.lire_extensions(ctx.conf.get("mail", "extensions_interdites", fallback="")))


def adresses_de_titulaire(con, conn, ctx):
    """Adresses du compte du titulaire : `connecteur.moi()` (lecture `/me`, une fois par processus), sinon les identités mail de sa
    fiche. Rend (adresses, domaine ou None)."""
    adresses = []
    try:
        moi = getattr(conn, "moi", None)
        adresses = list((moi() or {}).get("adresses") or []) if callable(moi) else []
    except ErreurExterne as e:
        ctx.avertir(i18n.t("msg.services_mail.account_address_not_read", erreur=e))
    if not adresses:
        adresses = [r["valeur"].lower() for r in depot.tous(
            con, "SELECT i.valeur FROM identite i JOIN personne pe ON pe.id=i.personne_id WHERE pe.est_titulaire=1 AND "
                 "i.type='mail' AND i.valide_au IS NULL")]
    if not adresses:
        ctx.avertir(i18n.t("msg.services_mail.owner_address_unknown"))
    propre = getattr(conn, "domaine_interne", None)        # boîte grand public = aucun domaine interne
    if callable(propre):
        try:
            return adresses, propre()
        except ErreurExterne:
            return adresses, None
    return adresses, (mp.domaine(adresses[0]) if adresses else None)


def _personne_de_adresse(con, adresse):
    r = depot.un(con, "SELECT i.personne_id, pe.nom FROM identite i JOIN personne pe ON pe.id=i.personne_id "
                      "WHERE i.type='mail' AND lower(i.valeur)=? AND i.valide_au IS NULL AND pe.archive_le IS NULL "
                      "ORDER BY i.id LIMIT 1", (adresse,))
    return (r["personne_id"], r["nom"]) if r else (None, None)


def resoudre_destinataire(con, ref):
    """Un `--to` / `--cc` : une ADRESSE (contient @) ou une PERSONNE (id, slug, nom exact) -> son identité mail. Une personne sans
    adresse connue est une erreur claire, jamais devinée. Rend {"adresse","personne_id","nom"}."""
    ref = str(ref).strip()
    if "@" in ref:
        a = mp.normaliser_adresse(ref)
        if a is None:
            raise ErreurUsage(i18n.t("msg.mail.unreadable_address", adresse=repr(ref)))
        pid, nom = _personne_de_adresse(con, a)
        return {"adresse": a, "personne_id": pid, "nom": nom or a}
    pe = resoudre_personne(con, ref, None, exact=True)
    adresses = sorted({r["valeur"].strip().lower() for r in depot.tous(
        con, "SELECT valeur FROM identite WHERE personne_id=? AND type='mail' AND valide_au IS NULL", (pe["id"],))})
    if not adresses:
        raise ErreurUsage(i18n.t("msg.services_mail.person_without_address", nom=pe["nom"], id=pe["id"]))
    if len(adresses) > 1:
        raise ErreurUsage(i18n.t("msg.services_mail.person_several_addresses", nom=pe["nom"], id=pe["id"],
                                 adresses=", ".join(adresses)), code="reference_ambigue")
    return {"adresse": adresses[0], "personne_id": pe["id"], "nom": pe["nom"]}


def resoudre_listes(con, to, cc):
    """Les références --to / --cc -> (adresses to, adresses cc, détail par adresse {adresse: {personne_id, nom}})."""
    detail, a_to, a_cc = {}, [], []
    for refs, cible in ((to, a_to), (cc, a_cc)):
        for ref in refs or []:
            r = resoudre_destinataire(con, ref)
            detail[r["adresse"]] = r
            cible.append(r["adresse"])
    return a_to, a_cc, detail


def resoudre_bcc(con, refs):
    """Les références --bcc (adresse ou personne, comme --to) -> (adresses, détail par adresse). Vide sans --bcc : la copie
    cachée n'est jamais héritée."""
    detail, adresses = {}, []
    for ref in refs or []:
        r = resoudre_destinataire(con, ref)
        detail[r["adresse"]] = r
        adresses.append(r["adresse"])
    return adresses, detail


def copie_cachee_possible(conn):
    """Le connecteur sait poser une copie cachée et la relire dans le brouillon avant l'envoi (`COPIE_CACHEE`)."""
    return bool(getattr(conn, "COPIE_CACHEE", False))


def refus_copie_cachee(calc, conn, prov):
    """Refus (liste) d'une copie cachée déclarée vers un connecteur qui ne sait pas l'envoyer (fail closed)."""
    if not calc.get("bcc") or copie_cachee_possible(conn):
        return []
    return [{"code": "copie_cachee", "regle": "destinataires",
             "raison": i18n.t("msg.services_mail.bcc_not_supported", connecteur=prov)}]


def _avec_bcc(calc):
    """Argument `bcc` des écritures de mail, passé au connecteur seulement quand une copie cachée est déclarée."""
    return {"bcc": list(calc["bcc"])} if calc.get("bcc") else {}


def inspecter_piece(chemin, extensions, home=None, avec_contenu=True):
    """UNE pièce locale -> (info, octets ou None, refus). info : chemin, nom, taille, sha256, mime. Le contenu est lu UNE fois :
    le sha256 est celui des octets qui partiront."""
    home = home or os.path.expanduser("~")
    absolu = os.path.abspath(os.path.expanduser(str(chemin)))
    existe = os.path.lexists(absolu)
    reel = os.path.realpath(absolu) if existe else absolu
    info = {"chemin": absolu, "reel": reel, "nom": os.path.basename(absolu), "existe": existe,
            "est_lien": existe and os.path.islink(absolu), "est_fichier": existe and os.path.isfile(reel),
            "taille": os.path.getsize(reel) if existe and os.path.isfile(reel) else 0}
    refus = mp.controler_piece(info, home, extensions)
    octets = None
    if not refus and avec_contenu:
        try:
            with open(absolu, "rb") as f:
                octets = f.read(mp.PIECE_MAX + 1)
        except OSError as e:
            refus.append({"code": "piece_interdite", "regle": i18n.t("msg.mail.rule_attachments"),
                          "raison": i18n.t("msg.services_mail.attachment_unreadable", chemin=absolu, erreur=e)})
        else:
            if len(octets) > mp.PIECE_MAX:
                refus.append({"code": "piece_interdite", "regle": i18n.t("msg.mail.rule_attachments"),
                              "raison": i18n.t("msg.services_mail.attachment_too_big", chemin=absolu)})
    if refus:
        return info, None, refus
    mime = mimetypes.guess_type(info["nom"])[0] or "application/octet-stream"
    return {"chemin": absolu, "nom": info["nom"], "taille": len(octets) if octets is not None else info["taille"],
            "sha256": mp.sha256_octets(octets) if octets is not None else None, "mime": mime}, octets, []


def lire_texte_fichier(chemin, home=None):
    """The text of a `--file`, under the path rules of an attachment (visum#138): a file in a forbidden folder, a link or
    a secret-looking name is refused (Refus); the caller's usage error covers a missing or non UTF-8 file (OSError,
    ValueError)."""
    absolu = os.path.abspath(os.path.expanduser(str(chemin)))
    if not os.path.lexists(absolu):
        raise FileNotFoundError(i18n.t("msg.mail.file_not_found"))
    _, octets, refus = inspecter_piece(absolu, (), home)
    _refus_dur(refus)
    return octets.decode("utf-8").replace("\r\n", "\n")


def inspecter_pieces(chemins, extensions, home=None):
    """Toutes les pièces -> (infos, contenus {nom: octets}, refus). Un nom de fichier en double est refusé."""
    infos, contenus, refus = [], {}, []
    for c in chemins or []:
        info, octets, r = inspecter_piece(c, extensions, home)
        refus += r
        if not r:
            if info["nom"] in contenus:
                refus.append({"code": "piece_interdite", "regle": i18n.t("msg.mail.rule_attachments"),
                              "raison": i18n.t("msg.services_mail.duplicate_attachment_name", nom=info["nom"])})
            else:
                infos.append(info)
                contenus[info["nom"]] = octets
    if not refus:
        refus += mp.controler_total_pieces([i["taille"] for i in infos])
    return infos, contenus, refus


def inspecter_images(valeurs, extensions, home=None):
    """Les `--inline nom=chemin` -> (infos, contenus {nom: octets}, refus) (visum#77). Mêmes contrôles de chemin qu'une
    pièce jointe, puis le type (PNG, JPEG, GIF, à leurs premiers octets) et le plafond `IMAGE_MAX`. Chaque info porte
    `cid` : c'est ce qui la distingue d'une pièce jointe."""
    paires, refus = mp.lire_inline(valeurs)
    infos, contenus = [], {}
    for nom, chemin in paires:
        info, octets, r = inspecter_piece(chemin, extensions, home)
        if not r:
            r = mp.controler_image(nom, octets)
        refus += r
        if not r:
            infos.append(dict(info, nom=nom, mime=mp.type_image(octets), cid=mp.cid_image(nom, info["sha256"])))
            contenus[nom] = octets
    return infos, contenus, refus


def inspecter_tout(joindre, inline, extensions, home=None):
    """Pièces jointes et images en ligne -> (infos, contenus, refus) ; un même nom des deux côtés est refusé."""
    infos, contenus, refus = inspecter_pieces(joindre, extensions, home)
    images, octets_images, refus_images = inspecter_images(inline, extensions, home)
    refus += refus_images
    for i in images:
        if i["nom"] in contenus:
            refus.append({"code": "piece_interdite", "regle": i18n.t("msg.mail.rule_attachments"),
                          "raison": i18n.t("msg.services_mail.duplicate_attachment_name", nom=i["nom"])})
    return infos + images, dict(contenus, **octets_images), refus


def _public(x):
    """Ce que l'agent voit d'une pièce ou d'une image (jamais le contenu)."""
    return {k: x[k] for k in ("nom", "taille", "sha256", "mime", "cid") if k in x}


def jointes(infos):
    return [_public(x) for x in infos if not mp.est_en_ligne(x)]


def images_en_ligne(infos):
    return [_public(x) for x in infos if mp.est_en_ligne(x)]


def exiger_reperes(texte, inline):
    """Avant tout appel : un repère sans `--inline`, ou un `--inline` sans repère, est refusé (ErreurUsage)."""
    paires, refus = mp.lire_inline(inline)
    refus += mp.controler_reperes(texte, [n for n, _ in paires])
    if refus:
        raise ErreurUsage(i18n.sep_liste().join(r["raison"] for r in refus), code="image_refusee")


def _refus_dur(refus):
    if refus:
        raise Refus(refus[0]["code"], refus[0]["raison"], refus[0].get("regle"), refus=refus)


def rafraichir_ref_message(con, ctx, m, conn):
    """`m` (ligne de `message`) porte un id distant qui ne répond plus (404/ErrorItemNotFound : le mail a
    changé de dossier et, ancien, la collecte ne le reverra jamais). Par `conn`, le connecteur de son compte, il est retrouvé en LECTURE SEULE par son
    `internet_message_id` (`connecteur.retrouver_mail` puis `lire_mail`), et la base prend le nouvel id Graph —
    message et pièces — exactement comme la collecte (`collecte._deplacer_mail` : trace `message_statut`, ni urgence
    ni réveil). Rend la ligne `message` relue. `ErreurExterne` claire si le mail ne peut pas être retrouvé : sans
    internet message id en base, ou 0 ou plusieurs résultats — jamais de devinette."""
    if not (m["internet_message_id"] or "").strip():
        raise ErreurExterne(i18n.t("msg.services_mail.stale_id_no_internet_id", id=m["id"]))
    bruts = conn.retrouver_mail(m["internet_message_id"])
    try:
        nouveau = registre.capacite("mail_retrouve", conn)(bruts).get("id")
    except ValueError as e:
        raise ErreurExterne("mail #%s : %s (internet message id %s)" % (m["id"], e, m["internet_message_id"])) from e
    if not nouveau:
        raise ErreurExterne(i18n.t("msg.services_mail.no_id_for_found_mail", id=m["id"],
                                   internet_id=m["internet_message_id"]))
    frais = conn.lire_mail(nouveau)
    with depot.transaction(con):
        collecte._deplacer_mail(con, m["id"], frais, ctx.maintenant())
    return depot.un(con, "SELECT * FROM message WHERE id=?", (m["id"],))


def lire_mail_avec_rattrapage(con, ctx, m, conn, lecture):
    """rend (résultat, ligne `message` à jour). `lecture(ref_message)`, par `conn`, est exécutée ; si l'id distant ne
    répond plus (404/ErrorItemNotFound : mail déplacé), le mail est retrouvé par son internet_message_id, la base prend
    le nouvel id (`rafraichir_ref_message`) et `lecture` est refaite UNE seule fois avec. Toute autre erreur remonte telle
    quelle."""
    try:
        return lecture(m["ref_message"]), m
    except Exception as e:      # noqa: BLE001 : seul l'id Graph périmé déclenche le rattrapage
        if not registre.capacite("id_perime", conn)(e):
            raise
    frais = rafraichir_ref_message(con, ctx, m, conn)
    return lecture(frais["ref_message"]), frais


def pieces_origine(con, ctx, conn, message):
    """Pièces (hors images inline) du mail d'origine, relues à Graph : ([{"nom","taille"}], ligne `message` à jour).
: id Graph périmé (mail déplacé) → mail retrouvé par son internet_message_id, base mise à jour, listage
    refait UNE fois ; l'envoi qui suit part du nouvel id."""
    def lister(gid):
        return [{"nom": x.get("nom"), "taille": x.get("taille")} for x in conn.lister_pieces(gid)]
    return lire_mail_avec_rattrapage(con, ctx, message, conn, lister)


def mode_mail(con, ctx, canal, message, personnes_ids):
    """Mode de la matrice pour un mail : interlocuteurs = les DESTINATAIRES déclarés (personnes connues), sujet explicite du
    message d'origine, défaut `conversation_mail -> jamais` écarté. Rend le mode brut (`auto` possible : jamais exécuté)."""
    sr.expirer_echus(con, ctx)
    sujet_id = message.get("sujet_id") if message and message.get("sujet_source") == "explicite" else None
    inter = [{"personne_id": i, "groupes": sr.groupes_de(con, i)} for i in personnes_ids] or \
        [{"personne_id": None, "groupes": []}]
    return regles.sans_marque_mail(regles.resoudre_mode(regles.sans_defaut_mail(sr.charger_matrice(con)), {
        "canal_id": canal["id"], "canal_type": canal["type"], "sujet_id": sujet_id, "interlocuteurs": inter}))


def _message_mail(con, args, operation):
    """(message, canal) d'origine d'un transfert / d'une réponse : un mail reçu, avec son identifiant distant."""
    if not args.get("message"):
        raise ErreurUsage(i18n.t("msg.services_mail.message_required", operation=i18n.nom_en("commands", operation)))
    m, canal = se._message(con, args["message"])
    if canal["type"] != "conversation_mail":
        raise ErreurUsage(i18n.t("msg.services_mail.not_a_mail", id=m["id"], type=canal["type"]))
    if not m.get("ref_message"):
        raise ErreurUsage(i18n.t("msg.services_mail.no_remote_id_forward" if operation == "transferer"
                                 else "msg.services_mail.no_remote_id_reply", id=m["id"]))
    return m, canal


def _connecteur_pour(con, ctx, *, canal=None, args=None):
    """Résout `(conn, provider, compte_cfg)` par routage automatique (canal -> compte -> options CLI -> défaut)."""
    from . import connecteurs
    prov, cpt_cfg = connecteurs.compte_de_objet(con, ctx.conf, canal=canal, args=args)
    if canal is None and not (args and any(args.get(k) for k in ("compte", "connecteur", "espace", "categorie", "outil"))):
        return se._connecteur(), registre.systeme(), cpt_cfg
    return registre.charger(prov), prov, cpt_cfg


# ====================================================================== pre-flight (appelé par services_preflight)

def preparer_ouverture(con, ctx, args, message, canal):
    """Déclaration d'un pre-flight de mail : destinataires EXACTS, alertes de domaine, liste noire (refus dur), pièces. Rend un
    dict (voir plus bas). Lecture distante : `moi()` et, pour un transfert, `lister_pieces` (lecture seule)."""
    from . import connecteurs
    operation = args["mail_operation"]
    if operation in ("transferer", "repondre"):
        message, canal = _message_mail(con, dict(args, message=args.get("message") or (message and message["id"])), operation)
        conn, prov, cpt_cfg = _connecteur_pour(con, ctx, canal=canal)
    elif args.get("message"):
        raise ErreurUsage(i18n.t("msg.services_mail.create_without_message"))
    else:
        conn, prov, cpt_cfg = _connecteur_pour(con, ctx, args=args)
        cpt_id = esp_id = None
        if cpt_cfg:
            sync = connecteurs.synchroniser_base(con, ctx.conf)
            row = sync["comptes"].get(cpt_cfg["slug"])
            if row:
                cpt_id, esp_id = row["id"], row["espace_id"]
        canal = canal_nouveau(con, creer=True, systeme=prov, compte_id=cpt_id, espace_id=esp_id)
    with connecteurs.avec_compte(cpt_cfg):
        moi, domaine_titulaire = adresses_de_titulaire(con, conn, ctx)
    a_to, a_cc, detail = resoudre_listes(con, args.get("to"), args.get("cc"))
    a_bcc, detail_bcc = resoudre_bcc(con, args.get("bcc"))
    detail = {**detail_bcc, **detail}
    calc = mp.calculer_destinataires(operation, message and {"auteur_mail": message.get("auteur_mail"),
                                                             "de_titulaire": bool(message.get("de_titulaire"))},
                                     a_to, a_cc, moi, a_bcc)
    if calc["erreurs"]:
        raise ErreurUsage(i18n.t("msg.services_mail.recipients_errors", erreurs=i18n.sep_liste().join(calc["erreurs"])))
    _refus_dur(refus_copie_cachee(calc, conn, prov))
    for a in calc["to"] + calc["cc"] + calc["bcc"]:
        if a not in detail:
            pid, nom = _personne_de_adresse(con, a)
            detail[a] = {"adresse": a, "personne_id": pid, "nom": nom or a}
    noirs, extensions = reglages(ctx)
    _refus_dur(mp.refus_liste_noire(mp.liste_noire(calc, noirs)))
    infos, _, refus_pieces = inspecter_tout(args.get("joindre"), args.get("inline"), extensions)
    _refus_dur(refus_pieces)
    origine = []
    avert = []
    if operation == "transferer":
        try:
            with connecteurs.avec_compte(cpt_cfg):
                origine, message = pieces_origine(con, ctx, conn, message)     # ligne à jour si le mail a bougé
        except Exception as e:                      # noqa: BLE001 : lecture seule ; le message dit ce qui manque
            avert.append(i18n.t("msg.services_mail.stale_id_check", detail=registre.capacite("MESSAGE_ID_PERIME", conn))
                         if registre.capacite("id_perime", conn)(e)
                         else i18n.t("msg.services_mail.original_attachments_not_read_check",
                                     erreur=str(e)[:200] if isinstance(e, ErreurExterne) else type(e).__name__))
    gros = mp.avertissement_total([i["taille"] for i in infos])
    if gros:
        avert.append(gros)
    alertes = mp.alertes_domaine(calc, domaine_titulaire)
    for a in alertes:
        avert.append(_avertissement_domaine(a))
    return {"canal": canal, "message": message, "operation": operation, "destinataires": calc, "detail": detail,
            "alertes_domaine": alertes, "pieces": infos, "pieces_origine": origine, "avertissements": avert,
            "objet_defaut": mp.objet_final(operation, None, message and message.get("objet")),
            "depasse_proposition": operation == "repondre" and (bool(infos) or not mp.a_l_expediteur_seul(message, calc, moi)),
            "domaine_titulaire": domaine_titulaire}


def _avertissement_domaine(alerte):
    """Avertissement d'un destinataire hors du domaine du titulaire (texte de la langue active)."""
    return i18n.t("msg.services_mail.recipient_outside_domain", adresse=alerte["adresse"], role=alerte["role"])


def pids_et_destinataires(prep):
    """(ids de personnes connues hors le titulaire -> pour le mode, lignes `preflight.destinataires`, personnes pour le contexte).
    La copie cachée y entre : ses destinataires passent les mêmes règles, la même qualification et la même confiance."""
    lignes, pids, vus = [], [], set()
    for a in prep["destinataires"]["to"] + prep["destinataires"]["cc"] + (prep["destinataires"].get("bcc") or []):
        d = prep["detail"][a]
        lignes.append({"personne_id": d["personne_id"], "nom": d["nom"] if d["personne_id"] is not None else a, "adresse": a})
        if d["personne_id"] is not None and d["personne_id"] not in vus:
            vus.add(d["personne_id"])
            pids.append(d["personne_id"])
    return pids, lignes


def rendu_ouverture(prep):
    """Bloc `mail` du pre-flight rendu à l'agent : listes EXACTES d'abord, alertes, pièces."""
    d = prep["destinataires"]
    domaine = {_avertissement_domaine(a) for a in prep["alertes_domaine"]}
    return {"operation": prep["operation"],
            "AVERTISSEMENTS_DESTINATAIRES": [a for a in prep["avertissements"] if a in domaine],
            "partiront_a": {"to": d["to"], "cc": d["cc"], "bcc": d["bcc"]},
            "jamais_repris": i18n.t("msg.services_mail.never_reused"),
            "retires": d["retires"], "objet_par_defaut": prep["objet_defaut"],
            "pieces_jointes": jointes(prep["pieces"]),
            "images_en_ligne": images_en_ligne(prep["pieces"]),
            "pieces_du_mail_d_origine": [x["nom"] for x in prep["pieces_origine"]] if prep["operation"] == "transferer" else [],
            "autres_avertissements": [a for a in prep["avertissements"] if a not in domaine]}


def donnees_pf(prep):
    return {"mail_operation": prep["operation"],
            "destinataires_mail": json.dumps({"to": prep["destinataires"]["to"], "cc": prep["destinataires"]["cc"],
                                              "bcc": prep["destinataires"]["bcc"]}),
            "pieces_jointes": json.dumps(prep["pieces"], ensure_ascii=False)}


def preparer_confirmation(con, ctx, ligne, args):
    """Confirmation d'un pre-flight de mail : objet, pièces relues (sha256 À CET INSTANT), liste noire. Rend les colonnes à
    écrire en plus du texte et un rendu pour l'agent."""
    operation = ligne["mail_operation"]
    decl = ligne["destinataires_mail"] and json.loads(ligne["destinataires_mail"]) or {"to": [], "cc": [], "bcc": []}
    message = depot.un(con, "SELECT * FROM message WHERE id=?", (ligne["message_id"],)) if ligne["message_id"] else None
    noirs, extensions = reglages(ctx)
    _refus_dur(mp.refus_liste_noire(mp.liste_noire(decl, noirs)))
    objet = mp.objet_final(operation, args.get("objet"), message and message.get("objet"))
    if not objet:
        raise ErreurUsage(i18n.t("msg.services_mail.subject_required"))
    declarees = json.loads(ligne["pieces_jointes"]) if ligne.get("pieces_jointes") else []
    chemins = args.get("joindre") or [x["chemin"] for x in declarees if not mp.est_en_ligne(x)]
    inline = args.get("inline") or ["%s=%s" % (x["nom"], x["chemin"]) for x in declarees if mp.est_en_ligne(x)]
    texte = args.get("_texte")
    if texte is not None:
        exiger_reperes(texte, inline)        # visum#77 : avant toute lecture de fichier
    infos, _, refus_pieces = inspecter_tout(chemins, inline, extensions)
    _refus_dur(refus_pieces)
    rendu = {"objet": objet, "partiront_a": decl, "pieces_jointes": jointes(infos)}
    if images_en_ligne(infos):
        rendu["images_en_ligne"] = images_en_ligne(infos)
    return {"objet_confirme": objet, "pieces_jointes": json.dumps(infos, ensure_ascii=False),
            "mail_sha256": mp.hash_mail(objet, decl, infos)}, rendu


# ====================================================================== l'envoi

def _liaison_pf(ligne_pf):
    """Ligne `preflight` décodée pour `mp.verifier_liaison` (JSON des colonnes de mail décodés)."""
    if ligne_pf is None:
        return None
    d = dict(ligne_pf)
    d["destinataires_mail"] = json.loads(d["destinataires_mail"]) if isinstance(d.get("destinataires_mail"), str) else \
        d.get("destinataires_mail")
    d["pieces_jointes"] = json.loads(d["pieces_jointes"]) if isinstance(d.get("pieces_jointes"), str) else d.get("pieces_jointes")
    return d


def _incertain(con, cle):
    return depot.un(con, "SELECT * FROM envoi WHERE type='mail' AND simule=0 AND http IS NULL AND cle_mail=? "
                         "ORDER BY id DESC LIMIT 1", (cle,))


def _a_envoyer(x, contenus):
    """Une pièce ou une image telle que le connecteur la reçoit ; une image porte `cid` (en ligne)."""
    p = {"nom": x["nom"], "mime": x["mime"], "contenu": contenus[x["nom"]]}
    if mp.est_en_ligne(x):
        p["cid"] = x["cid"]
    return p


def _brouillon_attendu(operation, objet, calc, pieces, origine):
    return {"sujet": objet, "to": calc["to"], "cc": calc["cc"], "bcc": list(calc.get("bcc") or []),
            "pieces": [{"nom": x["nom"], "taille": x["taille"]} for x in pieces if not mp.est_en_ligne(x)] +
                      [{"nom": x["nom"], "taille": x["taille"], "origine": True} for x in origine],
            "images_en_ligne": [{"nom": x["nom"], "taille": x["taille"], "cid": x["cid"]}
                                for x in pieces if mp.est_en_ligne(x)]}


def _appels_prevus(operation, message, calc, objet, html, pieces, conn=None):
    """Les appels que `--simuler` MONTRE sans les faire (le contenu des pièces n'est pas affiché)."""
    return registre.capacite("requetes_mail", conn)(operation, calc, objet, html, pieces)


def _type_canal(con, prop, message, canal):
    """Type du canal d'une proposition ; celui du mail d'origine quand c'est le même message."""
    if message is not None and prop["message_id"] == message["id"]:
        return canal["type"]
    c = depot.un(con, "SELECT type FROM canal WHERE id=?", (prop["canal_id"],)) if prop.get("canal_id") else None
    return c and c["type"]


def trace_paroles(*lignes):
    """The approvals a mail rests on, as the journal shows them, each once; "-" when there is none (pure)."""
    return " + ".join(dict.fromkeys(paroles.libelle(x) for x in lignes if x)) or "-"


def cmd_mail(con, args, ctx, operation):
    from . import connecteurs
    maintenant = ctx.maintenant()
    if args.get("proposition") and paroles.donnee(args.get("parole")) and operation != "repondre":
        raise ErreurUsage(i18n.t("msg.services_mail.proposal_or_approval"))
    texte = se._texte_arg(args)
    prop = reponse = None
    texte_valide = None
    if args.get("proposition"):     # le texte qui part est celui que le titulaire a validé, comme pour `envoyer`
        prop = se._proposition(con, args["proposition"])
        reponse = depot.un(con, "SELECT * FROM reponse_titulaire WHERE proposition_id=? ORDER BY id DESC LIMIT 1", (prop["id"],))
        texte_valide = ((reponse and reponse.get("texte_final")) or prop.get("texte") or "").strip()
        texte = texte or texte_valide
    if not texte:
        raise ErreurUsage(i18n.t("msg.services_mail.body_required"))
    exiger_reperes(texte, args.get("inline"))        # visum#77 : avant tout appel
    if operation == "creer":
        if not args.get("objet"):
            raise ErreurUsage(i18n.t("msg.services_mail.subject_required"))
        conn, prov, cpt_cfg = _connecteur_pour(con, ctx, args=args)
        cpt_id = None
        if cpt_cfg:
            row = depot.un(con, "SELECT id FROM compte WHERE slug=?", (cpt_cfg["slug"],))
            cpt_id = row["id"] if row else None
        message, canal = None, canal_nouveau(con, systeme=prov, compte_id=cpt_id)
    else:
        message, canal = _message_mail(con, args, operation)
        conn, prov, cpt_cfg = _connecteur_pour(con, ctx, canal=canal)
    refus = []
    if canal is None:
        refus.append({"code": "canal_mail_absent", "regle": "pre-flight",
                      "raison": i18n.m("msg.services_mail.no_new_mail_channel")})
    a_to, a_cc, detail = resoudre_listes(con, args.get("to"), args.get("cc"))
    a_bcc, detail_bcc = resoudre_bcc(con, args.get("bcc"))
    detail = {**detail_bcc, **detail}
    moi, domaine_titulaire = adresses_de_titulaire(con, conn, ctx)
    calc = mp.calculer_destinataires(operation, message and {"auteur_mail": message.get("auteur_mail"),
                                                             "de_titulaire": bool(message.get("de_titulaire"))}, a_to, a_cc, moi,
                                     a_bcc)
    for e in calc["erreurs"]:
        refus.append({"code": "destinataires_invalides", "raison": e, "regle": i18n.t("msg.services_mail.rule_explicit_recipients")})
    for a in calc["to"] + calc["cc"] + calc["bcc"]:
        if a not in detail:
            pid, nom = _personne_de_adresse(con, a)
            detail[a] = {"adresse": a, "personne_id": pid, "nom": nom or a}
    noirs, extensions = reglages(ctx)
    refus += mp.refus_liste_noire(mp.liste_noire(calc, noirs))
    infos, contenus, refus_pieces = inspecter_tout(args.get("joindre"), args.get("inline"), extensions)
    refus += refus_pieces
    if images_en_ligne(infos) and not getattr(conn, "IMAGES_EN_LIGNE", False):
        refus.append({"code": "image_refusee", "regle": i18n.t("msg.mail.rule_inline_images"),
                      "raison": i18n.t("msg.services_mail.inline_not_supported", connecteur=prov)})
    objet = mp.objet_final(operation, args.get("objet"), message and message.get("objet"))
    pids = []
    for a in calc["to"] + calc["cc"] + calc["bcc"]:
        pid = detail[a]["personne_id"]
        if pid is not None and pid not in pids and not depot.un(con, "SELECT est_titulaire FROM personne WHERE id=?", (pid,))["est_titulaire"]:
            pids.append(pid)
    mode = mode_mail(con, ctx, canal, message, pids) if canal is not None else \
        {"envoi": "proposition", "marque": "ninja", "texte_marque": None, "regle_mode_id": None, "mandat_id": None,
         "explication": []}
    # ---- autorisation : proposition décidée par le titulaire, ou parole vérifiée
    parole = None
    parole_id, parole_refusee = None, False
    accord_mail = None          # reply with both: the proposal binds the text, this approval covers what it does not show
    if prop:
        if reponse:
            parole = depot.un(con, "SELECT * FROM parole WHERE id=?", (reponse["parole_id"],))
            parole_id = reponse["parole_id"]
        if paroles.donnee(args.get("parole")):
            try:
                accord_mail = paroles.exiger_ligne(con, ctx, args["parole"], simuler=bool(args.get("simuler")))
                parole_id = accord_mail["id"]       # the proposal keeps its own approval (`reponse_titulaire`)
                refus += mp.refus_parole_mail(accord_mail, notification.fil_titulaire(ctx.conf),
                                              se.parole_deja_utilisee(con, parole_id, prop["id"]))
            except Refus as r:
                refus += r.refus
        refus += mp.verifier_proposition(prop, _type_canal(con, prop, message, canal), operation, message, texte,
                                         texte_valide, objet, calc, infos, moi,
                                         accord=regles.parole_acceptee(accord_mail, paroles.verification(ctx.conf)))
    elif paroles.donnee(args.get("parole")):        # given, even empty: the gate decides (one refusal)
        try:
            parole = paroles.exiger_ligne(con, ctx, args["parole"], simuler=bool(args.get("simuler")))   # dry run: rien d'écrit
            parole_id = parole["id"]
            refus += mp.refus_parole_mail(parole, notification.fil_titulaire(ctx.conf),
                                          se.parole_deja_utilisee(con, parole_id))
        except Refus as r:
            refus += r.refus
            parole_refusee = True
    demande = {"operation": operation, "mode": mode, "auto_suspendu": depot.reglage(con, "auto_suspendu", "0") == "1",
               "proposition": prop and {"etat": prop["etat"], "reponse": reponse and reponse["reponse"]},
               "parole": parole, "parole_refusee": parole_refusee, "destinataires": calc, "liste_noire": [],
               "pieces_non_lues": se.nb_pieces_non_lues(message["a_pieces"], se._pieces(con, message)) if message else 0,
               "verification": paroles.verification(ctx.conf), "copie_cachee_possible": copie_cachee_possible(conn)}
    refus += mp.controler_mail(demande)
    # ----: brouillon sans envoi (mêmes contrôles), ou envoi fermé par le connecteur
    brouillon = bool(args.get("brouillon"))
    if brouillon and not getattr(conn, "BROUILLONS", False):
        raise ErreurUsage(i18n.t("msg.services_mail.draft_not_supported", connecteur=prov))
    ferme = getattr(conn, "refus_envoi", None)
    if not brouillon and callable(ferme) and ferme():
        refus.append({"code": "mode_brouillon", "regle": "connecteur", "raison": ferme()})
    marque = mode["marque"]
    if marque != "marquee" and texte.lstrip().startswith(regles.MARQUE_PAR_DEFAUT):
        refus.append({"code": "marque_manuelle", "regle": i18n.t("regle.marque_manuelle"),
                      "raison": i18n.t("msg.services_mail.manual_tag", marque=regles.MARQUE_PAR_DEFAUT)})
    # ---- pre-flight
    ligne_pf = None
    if canal is not None and (args.get("preflight") or not args.get("simuler")):
        # an approval alone (`--approval`) is bound to no text; `verifier_proposition` binds the rest of the mail, files
        # included
        accord = pfl.ecarts_accord(prop, reponse, parole, demande["verification"], texte,
                                   ajouts=bool(infos) and accord_mail is None) \
            if operation == "repondre" else pfl.ecarts_accord_parole(parole, demande["verification"])
        ligne_pf, refus_pf = sp.verifier(con, args.get("preflight"), {
            "accord": accord, "operation_mail": operation,
            "action": "mail", "canal_id": canal["id"], "compte_id": canal.get("compte_id"),
            "espace_id": canal.get("espace_id"),
            "texte_sha256": pfl.hash_texte(texte), "destinataires_ids": [],
            "ignorer_ids": [], "message_id": message["id"] if message else None,
            "mandat_engagement": sp.engagement_du_mandat(con, mode), "maintenant": maintenant})
        refus += refus_pf
        if ligne_pf is not None:
            refus += mp.verifier_liaison(_liaison_pf(ligne_pf), operation, objet, calc, infos)
    bouge = None
    if ligne_pf is not None and message is not None and pfl.etat_effectif(ligne_pf, maintenant) == "confirme":
        bouge = sp.controle_bouge(con, ctx, ligne_pf, ligne_pf["cree_le"], simule=bool(args.get("simuler")))
        refus += bouge["refus"]
    cle = mp.cle_reservation(operation, message["id"] if message else None, calc, objet, pfl.hash_texte(texte))
    inc = _incertain(con, cle)
    if inc:
        refus.append({"code": "mail_incertain", "regle": i18n.t("msg.services_mail.rule_single_send"),
                      "raison": i18n.m("msg.services_mail.uncertain_send_pending", id=inc["id"])})
    deja_parti = depot.un(con, "SELECT id FROM envoi WHERE type='mail' AND simule=0 AND http IS NOT NULL AND cle_mail=? "
                               "ORDER BY id DESC LIMIT 1", (cle,))
    if deja_parti:
        ctx.avertir(i18n.t("msg.services_mail.identical_already_sent", id=deja_parti["id"]))
    marque_texte = (mode.get("texte_marque") or regles.MARQUE_PAR_DEFAUT) if marque == "marquee" else None
    html = mp.html_avec_images(mise_en_forme.markdown_vers_html(texte, marque_texte), images_en_ligne(infos))
    origine, erreur_origine = [], None
    if operation == "transferer":
        try:
            with connecteurs.avec_compte(cpt_cfg):
                origine, message = pieces_origine(con, ctx, conn, message)     # ligne à jour si le mail a bougé
        except Exception as e:      # noqa: BLE001 : fail closed — on ne sait pas ce que le brouillon doit contenir
            erreur_origine = e
            if not args.get("simuler"):
                refus.append({"code": "pieces_origine_illisibles", "regle": i18n.t("msg.services_mail.rule_draft_reread"),
                              "raison": i18n.t("msg.services_mail.stale_id_no_forward",
                                               detail=registre.capacite("MESSAGE_ID_PERIME", conn))
                              if registre.capacite("id_perime", conn)(e)
                              else i18n.t("msg.services_mail.original_attachments_not_read_no_forward",
                                          erreur=str(e)[:200] if isinstance(e, ErreurExterne) else type(e).__name__)})
    resume = {"marque_calculee": regles.phrase_marque(marque, mode.get("texte_marque"), mail=True),
              "autorise": not refus, "simule": bool(args.get("simuler")), "operation": operation, "brouillon": brouillon,
              "destinataires": {"to": calc["to"], "cc": calc["cc"], "bcc": calc["bcc"]},
              "alertes_domaine": mp.alertes_domaine(calc, domaine_titulaire),
              "objet_final": objet, "corps_html": html, "marque": marque, "mode": mode["envoi"],
              "pieces_jointes": jointes(infos), "images_en_ligne": images_en_ligne(infos),
              "pieces_du_mail_d_origine": [x["nom"] for x in origine],
              "brouillon_attendu": _brouillon_attendu(operation, objet, calc, infos, origine),
              "comparaison_attendue": i18n.t("msg.services_mail.expected_comparison"),
              "appels_graph_prevus": _appels_prevus(operation, message, calc, objet, html, infos, conn=conn),
              "refus": refus, "explication_mode": mode["explication"],
              "preflight": args.get("preflight") or i18n.m("msg.services_mail.preflight_absent")}
    if erreur_origine is not None:
        resume["avertissement_pieces_origine"] = i18n.t("msg.services_mail.not_read_from_graph", erreur=type(erreur_origine).__name__)
    gros = mp.avertissement_total([x["taille"] for x in infos])
    if gros:
        resume["avertissement_pieces"] = gros
        ctx.avertir(gros)
    if bouge is not None and bouge["nouveaux"]:
        resume["discussion_a_bouge"] = bouge["nouveaux"]
    if args.get("simuler"):
        return resume
    if refus:
        raise Refus(refus[0]["code"], refus[0]["raison"], refus[0].get("regle"), refus=refus)
    autorisation = sp.autorisation_envoi(ligne_pf, "mail:%s" % operation, maintenant)
    ref_parole = trace_paroles(parole, accord_mail) + " ; %s" % sp.libelle_reference(ligne_pf["id"])

    if brouillon:
        pieces_brouillon = [_a_envoyer(x, contenus) for x in infos]
        with connecteurs.avec_compte(cpt_cfg):
            return _deposer_brouillon(con, ctx, conn, operation, message, calc, objet, html, texte, pieces_brouillon, origine,
                                      noirs, autorisation, ligne_pf, ref_parole, resume)
    # ---- RÉSERVATION atomique AVANT l'écriture : un seul envoi par cible, jamais de rejeu
    try:
        with depot.transaction(con):
            envoi_id = depot.inserer(con, "envoi", {
                "type": "mail", "operation": operation, "proposition_id": prop["id"] if prop else None,
                "message_id": message["id"] if message else None, "canal_id": canal["id"],
                "compte_id": canal.get("compte_id"), "espace_id": canal.get("espace_id"),
                "ref_message": None,
                "mode": "valide", "marque": marque, "mandat_id": None, "regle_mode_id": mode.get("regle_mode_id"),
                "parole_id": parole_id, "taille": len(texte), "http": None, "le": maintenant, "simule": 0, "cle_mail": cle},
                par=ctx.par)
            sp.consommer(con, ligne_pf, pfl.hash_texte(texte), maintenant, envoi_id)
    except sqlite3.IntegrityError:
        raise Refus("mail_incertain", i18n.t("msg.services_mail.uncertain_reservation"),
                    i18n.t("msg.services_mail.rule_single_send"))
    # ---- écriture distante : seulement ici
    type_journal = mp.TYPES_JOURNAL[operation]
    cible_journal = "msg-%s" % message["id"] if message else "creation"
    pieces_envoi = [_a_envoyer(x, contenus) for x in infos]
    try:
        with connecteurs.avec_compte(cpt_cfg):
            if operation == "transferer":
                res = conn.transferer_mail(message["ref_message"], calc["to"], calc["cc"], html, objet,
                                           autorisation=autorisation, pieces=pieces_envoi, pieces_origine=origine, interdits=noirs,
                                           **_avec_bcc(calc))
            elif operation == "repondre":
                res = conn.repondre_mail(message["ref_message"], calc["to"], calc["cc"], html, objet,
                                         autorisation=autorisation, pieces=pieces_envoi, interdits=noirs, **_avec_bcc(calc))
            else:
                res = conn.creer_mail(calc["to"], calc["cc"], objet, html, autorisation=autorisation, pieces=pieces_envoi,
                                      interdits=noirs, **_avec_bcc(calc))
        http = (res or {}).get("http")
        if http and http >= 300:
            if http >= 500:
                raise se.ErreurEnvoiIncertain(i18n.t("msg.services_mail.http_on_send", fournisseur=registre.libelle(prov),
                                                     http=http), statut=http)
            raise ErreurExterne(i18n.t("msg.services_mail.http_on_send", fournisseur=registre.libelle(prov), http=http))
    except Exception as e:
        if se.echec_certain(e):
            se._liberer(con, envoi_id)      # la réservation (et le pre-flight consommé) est libérée : rien n'est parti
            if isinstance(e, ErreurDestinatairesEcart):
                regle_relecture = i18n.t("msg.services_mail.rule_draft_reread_before_send")
                raise Refus("destinataires_ecart", str(e), regle_relecture, refus=[{
                    "code": "destinataires_ecart", "raison": str(e), "regle": regle_relecture,
                    "declares": e.attendus, "brouillon_relu": e.reels, "ecarts": e.ecarts,
                    "brouillon_supprime": e.brouillon_supprime}])
            if isinstance(e, ErreurPiecesEcart):
                regle_relecture = i18n.t("msg.services_mail.rule_draft_reread_before_send")
                raise Refus("pieces_ecart", str(e), regle_relecture, refus=[{
                    "code": "pieces_ecart", "raison": str(e), "regle": regle_relecture,
                    "ecarts": e.ecarts, "brouillon_supprime": e.brouillon_supprime}])
            raise
        se._journaliser(ctx, se._chemin_journal(), maintenant, type_journal + "-incertain", cible_journal, ref_parole, texte)
        raise ErreurExterne(i18n.t("msg.services_mail.uncertain_send", id=envoi_id, type=type(e).__name__,
                                   erreur=str(e)[:200]), code="ecriture_incertaine")
    ref_envoyee = (res or {}).get("ref_message")
    se._journaliser(ctx, se._chemin_journal(), maintenant, type_journal, cible_journal, ref_parole, texte)
    rafale_close = []
    refuses = list((res or {}).get("destinataires_refuses") or [])      # visum#140 : parti, mais pas pour tous
    statut, raison = statut_apres_envoi(envoi_id, operation, refuses)
    with depot.transaction(con):
        con.execute("UPDATE envoi SET ref_message=?, http=?, le=? WHERE id=?",
                    (ref_envoyee, (res or {}).get("http") or 202, maintenant, envoi_id))
        if prop:
            depot.modifier(con, "proposition", prop["id"], {"action": "envoye", "etat": "envoyee"}, par=ctx.par)
        if message:
            depot.ajouter_etat(con, "message_statut", "message_id", message["id"], statut, par=ctx.par,
                               raison=raison, le=maintenant)
            if operation == "repondre" or prop is not None:
                rafale_close = se.clore_rafale_envoi(
                    con, ctx, canal["id"], message["id"], envoi_id, prop["id"] if prop else None, maintenant
                )
        if ref_envoyee:
            depot.lier(con, "envoi", envoi_id, canal["systeme"], "message", ref_envoyee)
        if refuses:
            depot.historiser(con, "envoi", envoi_id, "destinataires_refuses", None, ", ".join(refuses), par=ctx.par)
        differee = services_qualification.attacher_envoi(con, ctx, ligne_pf["id"], envoi_id, maintenant)
    if refuses:
        resume["destinataires_refuses"] = refuses
        ctx.avertir(i18n.t("msg.services_mail.partial_refusal", id=envoi_id, adresses=", ".join(refuses)))
    resume.update({"envoye": True, "envoi_id": envoi_id, "http": (res or {}).get("http"), "parole": ref_parole,
                   "message_statut": statut if message else None, "journal": se._chemin_journal(),
                   "verification_brouillon": (res or {}).get("verification"),
                   **se.services_suite.apres_envoi(con, envoi_id, message["id"] if message else None)})
    if rafale_close:
        resume["messages_clos_rafale"] = rafale_close
    if differee:
        resume["qualification_differee"] = differee
    bruts = [a for a in calc["to"] + calc["cc"] + calc["bcc"] if detail[a]["personne_id"] is None]
    resume.update(services_brief._essayer(ctx, "memory_prompts", lambda: services_memory_prompts.pour_envoi(
        con, ctx, canal=canal, message=message, preflight=ligne_pf, destinataires_ids=pids,
        destinataires_bruts=bruts, exclure_non_qualifies=bool(
            (resume.get("qualification_differee") or {}).get("contacts"))), {}))
    return resume


def statut_apres_envoi(envoi_id, operation, refuses):
    """(statut du mail d'origine, raison) après un envoi (pur). Refusé pour une partie des destinataires : le mail reste à
    traiter, quelqu'un ne l'a pas reçu."""
    if refuses:
        return "a_repondre", i18n.t("msg.services_mail.status_reason_partial", id=envoi_id)
    return "envoye", i18n.t("msg.services_mail.status_reason_sent", id=envoi_id, operation=operation)


def _deposer_brouillon(con, ctx, conn, operation, message, calc, objet, html, texte, pieces, origine, noirs, autorisation,
                       ligne_pf, reference, resume):
    """crée un brouillon relu, SANS envoi. Mêmes contrôles qu'un envoi (pre-flight confirmé, proposition ou
    parole) ; le pre-flight est consommé (une fois). Ni ligne `envoi`, ni statut « envoyé » : rien n'est parti."""
    maintenant = ctx.maintenant()
    with depot.transaction(con):
        sp.consommer(con, ligne_pf, pfl.hash_texte(texte), maintenant, None)
    communs = {"autorisation": autorisation, "pieces": pieces, "interdits": noirs, "envoyer": False, **_avec_bcc(calc)}
    try:
        if operation == "transferer":
            res = conn.transferer_mail(message["ref_message"], calc["to"], calc["cc"], html, objet,
                                       pieces_origine=origine, **communs)
        elif operation == "repondre":
            res = conn.repondre_mail(message["ref_message"], calc["to"], calc["cc"], html, objet, **communs)
        else:
            res = conn.creer_mail(calc["to"], calc["cc"], objet, html, **communs)
    except Exception:
        with depot.transaction(con):       # aucun brouillon utilisable, rien n'est parti : le pre-flight redevient confirmé
            con.execute("UPDATE preflight SET etat='confirme', consomme_le=NULL WHERE id=? AND envoi_id IS NULL",
                        (ligne_pf["id"],))
        raise
    se._journaliser(ctx, se._chemin_journal(), maintenant, "mail-brouillon",
                    "msg-%s" % message["id"] if message else "creation", reference, texte)
    with depot.transaction(con):
        depot.historiser(con, "preflight", ligne_pf["id"], "brouillon", None, res["brouillon_id"], par=ctx.par)
    resume.update({"envoye": False, "brouillon_id": res["brouillon_id"], "parole": reference,
                   "verification_brouillon": res.get("verification"),
                   "suite": i18n.t("msg.services_mail.draft_nothing_sent")})
    return resume


# ====================================================================== recherche et fil à la source

def _pieces_du_fil(con, m, local):
    """The attachments of a mail read in its thread. A provider that only says the mail has some (Microsoft 365): those
    already known here, else "not listed"; never an empty list."""
    if not mp.pieces_a_lister(m.get("a_pieces"), m.get("pieces") or m.get("images")):
        return {"pieces": m.get("pieces")}
    connues = depot.tous(con, "SELECT id, nom, type, taille FROM piece WHERE message_id=? ORDER BY id",
                         (local["id"],)) if local else []
    if connues:
        return {"pieces": connues}
    return {"pieces": None, "pieces_non_listees":
            i18n.m("msg.services_memoire.attachments_not_listed", id=local["id"]) if local
            else i18n.t("msg.services_mail.attachments_not_collected")}


def _apercu_source(con, m, entier=False):
    local = depot.un(con, "SELECT id, a_pieces FROM message WHERE ref_message=?", (m["ref_message"],))
    texte_ = m.get("corps_texte") or ""
    return {"message_id": local["id"] if local else None, "ref_message": m["ref_message"],
            "ref_conversation": m.get("ref_conversation"), "auteur": m.get("auteur_nom"), "mail": m.get("auteur_mail"),
            "recu_le": m.get("recu_le"), "objet": m.get("objet"),
            **({"corps_texte": texte_, "destinataires": m.get("destinataires"),
                **_pieces_du_fil(con, m, local)} if entier
               else {"extrait": se.apercu(rch.masquer_secrets(texte_))})}


def cmd_chercher(con, args, ctx):
    from . import connecteurs
    conn, prov, cpt_cfg = _connecteur_pour(con, ctx, args=args)
    with connecteurs.avec_compte(cpt_cfg):
        trouves = registre.capacite("chercher_mails", conn)(args["requete"], args.get("max") or 20)
    return {"requete": args["requete"], "connecteur": prov, "resultats": [_apercu_source(con, m) for m in trouves]}


def cmd_fil(con, args, ctx):
    from . import connecteurs
    m, canal = _message_mail(con, args, "repondre")
    if not m.get("ref_conversation"):
        raise ErreurUsage(i18n.t("msg.services_mail.no_known_thread", id=m["id"]))
    conn, compte = connecteurs.source_du_canal(con, ctx.conf, canal)
    with connecteurs.avec_compte(compte):
        lus = registre.capacite("lire_conversation", conn)(m["ref_conversation"])
    return {"message": m["id"], "connecteur": canal["systeme"], "messages": [_apercu_source(con, x, entier=True) for x in lus]}


# ====================================================================== doublons de mails déplacés

def paires_doublons(lignes):
    """ (pur) : paires de doublons d'un mail déplacé parmi des lignes de `message` (internet_message_id
    non null, statut <> `ignore`). Rend, par internet_message_id (le groupe du plus ancien message d'abord) :
    {"internet_message_id", "garde" (id du PLUS ANCIEN), "doublons" ([ids, du plus ancien au plus récent]),
    "nouvel_id" (id Graph du plus récent, pour `garde`), "deplacable"} — `deplacable` suit les critères de
    prudence de `collecte.decider_mail_deplace` (même canal ou même conversation, même `recu_le`) : une paire non
    déplacable (mail envoyé à soi-même : un exemplaire dans Envoyés, un dans la Boîte de réception) est listée
    mais jamais traitée par `--appliquer`."""
    groupes = {}
    for l in lignes:
        if l.get("internet_message_id") and l.get("statut") != "ignore" and l.get("ref_message"):
            groupes.setdefault(l["internet_message_id"], []).append(l)
    sortie = []
    for iid, ls in sorted(groupes.items(), key=lambda kv: min(l["recu_le"] for l in kv[1])):
        if len(ls) < 2:
            continue
        ls = sorted(ls, key=lambda l: (l["recu_le"], l["id"]))
        garde, autres = ls[0], ls[1:]
        meme = all((l["canal_id"] == garde["canal_id"]
                    or (garde.get("ref_conversation")
                        and l.get("ref_conversation") == garde["ref_conversation"]))
                   and l["recu_le"] == garde["recu_le"] for l in autres)
        sortie.append({"internet_message_id": iid, "garde": garde["id"], "doublons": [l["id"] for l in autres],
                       "nouvel_id": ls[-1]["ref_message"], "deplacable": meme})
    return sortie


def _id_court(gid):
    """Id Graph tronqué pour l'affichage (les ids de mails sont longs, en base64)."""
    return (gid or "")[:18] + ("…" if gid and len(gid) > 18 else "")


def _absorber_doublon(con, ctx, paire, par_id, maintenant):
    """Traitement d'une paire déplacable, dans la transaction du nettoyage. Rien n'est supprimé : le doublon
    reste en base, clôt « ignore » (raison « doublon de N »), sans id Graph ; le plus ancien garde sa ligne et
    reçoit l'id Graph le plus récent (pièces comprises). Registre et propositions ne sont NI déplacés NI
    fusionnés : la commande les liste pour décision à la main."""
    garde = par_id[paire["garde"]]
    for i in paire["doublons"]:
        depot.modifier(con, "message", i, {"ref_message": None}, par=ctx.par)    # libère l'id pour `garde`
        depot.ajouter_etat(con, "message_statut", "message_id", i, "ignore", par=ctx.par,
                           raison=i18n.t("msg.services_mail.duplicate_of", id=garde["id"]), le=maintenant)
    dernier = par_id[paire["doublons"][-1]]
    depot.modifier(con, "message", garde["id"], {"ref_message": paire["nouvel_id"],
                                                 "a_pieces": dernier["a_pieces"]}, par=ctx.par)
    canal = depot.un(con, "SELECT systeme FROM canal WHERE id=?", (garde["canal_id"],))
    depot.lier(con, "message", garde["id"], canal["systeme"], "message_id", paire["nouvel_id"])
    fraiches = [{"id": x["ref_piece"], "nom": x["nom"], "type": x["type"], "taille": x["taille"],
                 "genre": x["genre"]} for x in depot.tous(
        con, "SELECT ref_piece, nom, type, taille, genre FROM piece WHERE message_id=?", (dernier["id"],))]
    collecte._maj_pieces_deplacees(con, garde["id"], fraiches)
    depot.ajouter_etat(con, "message_statut", "message_id", garde["id"], garde["statut"], par=ctx.par,
                       raison=collecte.RAISON_ID_MAJ, le=maintenant)


def cmd_dedoublonner(con, args, ctx):
    """doublons laissés par les mails déplacés avant le correctif de collecte. À SEC par défaut : la
    commande liste les paires (même `internet_message_id`, deux messages) et n'écrit rien ; `--appliquer` traite
    les paires déplacables uniquement (voir `paires_doublons`)."""
    maintenant = ctx.maintenant()
    lignes = depot.tous(con, """SELECT m.id, m.recu_le, m.statut, m.internet_message_id, m.ref_message,
        m.canal_id, m.ref_conversation, m.a_pieces,
        (SELECT COUNT(*) FROM proposition p WHERE p.message_id=m.id) AS propositions,
        (SELECT COUNT(*) FROM envoi e WHERE e.message_id=m.id AND e.simule=0) AS envois,
        (SELECT COUNT(*) FROM reveil_message rm JOIN reveil r ON r.id=rm.reveil_id
           WHERE rm.message_id=m.id AND r.pris_en_compte_le IS NULL) AS reveils_ouverts
        FROM message m WHERE m.internet_message_id IS NOT NULL AND m.statut<>'ignore'
        ORDER BY m.internet_message_id, m.recu_le, m.id""")
    par_id = {l["id"]: l for l in lignes}
    paires = paires_doublons(lignes)
    rendu = [{"internet_message_id": paire["internet_message_id"],
              "garde": {"id": paire["garde"], "recu_le": par_id[paire["garde"]]["recu_le"],
                        "ref_courte": _id_court(par_id[paire["garde"]]["ref_message"])},
              "doublons": [{"id": i, "statut": par_id[i]["statut"], "ref_courte": _id_court(par_id[i]["ref_message"]),
                            "propositions": par_id[i]["propositions"], "envois": par_id[i]["envois"],
                            "reveils_ouverts": par_id[i]["reveils_ouverts"],
                            "charges_a_decider": bool(par_id[i]["propositions"] or par_id[i]["envois"]
                                                      or par_id[i]["reveils_ouverts"])}
                           for i in paire["doublons"]],
              "nouvelle_ref_courte": _id_court(paire["nouvel_id"]), "deplacable": paire["deplacable"]}
             for paire in paires]
    appliquees = []
    if args.get("appliquer"):
        with depot.transaction(con):
            for paire, r in zip(paires, rendu):
                if not paire["deplacable"]:
                    continue
                _absorber_doublon(con, ctx, paire, par_id, maintenant)
                r["appliquee"] = True
                appliquees.append(paire["garde"])
    a_sec = not bool(args.get("appliquer"))
    return {"a_sec": a_sec, "paires": rendu,
            "deplacables": sum(1 for r in rendu if r["deplacable"]),
            "non_deplacables": sum(1 for r in rendu if not r["deplacable"]),
            "appliquees": appliquees,
            "message": i18n.t("msg.services_mail.dedupe_dry_run", n=sum(1 for r in rendu if r["deplacable"])) if a_sec
            else i18n.t("msg.services_mail.dedupe_applied", n=len(appliquees))}


# ====================================================================== corps de mails aplatis (visum#70)

RELIRE_LOT = 20                 # mails par transaction (une reprise ne refait au plus qu'un lot)
RELIRE_PAUSE_S = 0.25           # entre deux lectures Graph
RELIRE_PAUSE_429_S = 30.0       # plancher de la pause après un 429 que la couche Graph n'a pas absorbé
RELIRE_ECHECS_MAX = 5           # erreurs de suite (réseau, jeton) -> arrêt


def selection_corps_a_relire(lignes, depuis=None, limite=None, maxi=base_connecteur.CORPS_MAX):
    """Mails à relire (pur, visum#70) : corps non vide SANS retour à la ligne (stocké à plat avant #67), id Graph connu,
    reçu à `depuis` (ISO, inclus) ou après ; un corps coupé à `maxi` est écarté (sa fin manque : la comparaison ne
    prouverait rien). Les plus récents d'abord, au plus `limite`. Un mail déjà restauré a des retours à la ligne : une
    reprise le saute."""
    choisis = [x for x in lignes
               if x.get("ref_message") and (x.get("corps_texte") or "").strip()
               and "\n" not in x["corps_texte"] and len(x["corps_texte"]) < maxi
               and (not depuis or (x.get("recu_le") or "") >= depuis)]
    choisis.sort(key=lambda x: (x.get("recu_le") or "", x.get("id") or 0), reverse=True)
    return choisis[:limite] if limite else choisis


def parcourir_corps(choisis, lire, id_perime, decider, sortie, ecrire, dormir):
    """Boucle de `mail relire-corps`, sans base (testable) : `lire(ref)` lit un corps à la source, `decider(stocke, body)`
    rend (décision, texte), `ecrire(lot)` reçoit à chaque lot les `(texte, id, ancien texte)` à réécrire. Une pause
    `RELIRE_PAUSE_S` entre deux lectures ; un 429 est retenté UNE fois après `Retry-After` (au moins
    `RELIRE_PAUSE_429_S`), puis la passe s'arrête (`arret=limite_429`) ; un id périmé (mail déplacé) compte comme
    introuvable ; `RELIRE_ECHECS_MAX` erreurs de suite arrêtent la passe (`arret=echecs`). Remplit `sortie`."""
    retente_429, echecs_de_suite, lus = False, 0, 0
    for debut in range(0, len(choisis), RELIRE_LOT):
        lot = []
        for x in choisis[debut:debut + RELIRE_LOT]:
            if sortie["arret"]:
                break
            while True:
                if lus:
                    dormir(RELIRE_PAUSE_S)
                lus += 1
                try:
                    body = lire(x["ref_message"])
                except Exception as e:      # noqa: BLE001 : chaque erreur est classée et comptée
                    statut = getattr(e, "statut", None)
                    if statut == 429 and not retente_429:
                        retente_429 = True
                        dormir(max(float(getattr(e, "retry_after", None) or 0), RELIRE_PAUSE_429_S))
                        continue
                    if statut == 429:
                        sortie["arret"] = "limite_429"
                    elif id_perime(e):
                        sortie["introuvables"] += 1
                        sortie["ids_introuvables"].append(x["id"])
                    else:
                        sortie["erreurs"] += 1
                        sortie["echecs"].append({"id": x["id"], "statut": statut})
                        echecs_de_suite += 1
                        if echecs_de_suite >= RELIRE_ECHECS_MAX:
                            sortie["arret"] = "echecs"
                    break
                retente_429, echecs_de_suite = False, 0
                decision, texte = decider(x["corps_texte"], body)
                if decision == "reecrit":
                    sortie["reecrits"] += 1
                    lot.append((texte, x["id"], x["corps_texte"]))
                elif decision == "inchange":
                    sortie["inchanges"] += 1
                else:
                    sortie["modifies_a_la_source"] += 1
                    sortie["ids_modifies_a_la_source"].append(x["id"])
                break
        ecrire(lot)
        if sortie["arret"]:
            break
    return sortie


def _depuis_iso(valeur):
    if not valeur:
        return None
    try:
        return temps.saisie_vers_utc_iso(valeur)        # sans fuseau : heure locale, comme les autres dates saisies
    except ValueError:
        raise ErreurUsage(i18n.t("msg.services_mail.refetch_bad_since", valeur=valeur)) from None


def cmd_relire_corps(con, args, ctx, dormir=None):
    """`mail relire-corps` : restaure lignes et listes des mails Microsoft 365 stockés à plat (visum#70). À SEC par défaut :
    lit à Graph (LECTURE SEULE, champ `body` seul, une lecture à la fois, pause entre deux, `Retry-After` respecté) et
    compte ; `--appliquer` sauvegarde d'abord la base, puis réécrit `corps_texte` quand le texte relu ne diffère que par
    la structure (`decision_corps_relu`). Un mail dont le contenu a changé à la source n'est jamais touché : il est
    signalé. Sortie : des comptes et des ids, jamais de texte de message."""
    import time
    from datetime import datetime, timezone
    from . import sauvegarde
    dormir = dormir or time.sleep
    conn = registre.actif()
    if not hasattr(conn, "lire_corps_mail"):
        raise ErreurExterne(i18n.t("msg.services_mail.refetch_m365_only", connecteur=registre.systeme()))
    limite = args.get("limite")
    if limite is not None and limite < 1:
        raise ErreurUsage(i18n.t("msg.services_mail.refetch_bad_limit"))
    lignes = depot.tous(con, """SELECT m.id, m.ref_message, m.recu_le, m.corps_texte FROM message m
        JOIN canal c ON c.id=m.canal_id
        WHERE c.systeme=? AND c.type='conversation_mail' AND m.ref_message IS NOT NULL
          AND m.corps_texte IS NOT NULL AND instr(m.corps_texte, char(10))=0""", (registre.systeme(),))
    choisis = selection_corps_a_relire(lignes, _depuis_iso(args.get("depuis")), limite)
    appliquer = bool(args.get("appliquer"))
    sortie = {"a_sec": not appliquer, "sauvegarde": None, "selectionnes": len(choisis), "reecrits": 0, "inchanges": 0,
              "modifies_a_la_source": 0, "introuvables": 0, "erreurs": 0, "ids_modifies_a_la_source": [],
              "ids_introuvables": [], "echecs": [], "arret": None, "reste": 0}
    if appliquer and choisis:
        sortie["sauvegarde"] = sauvegarde.sauvegarder(con, None, datetime.now(timezone.utc))["chemin"]

    def ecrire(lot):
        if appliquer and lot:
            with depot.transaction(con):
                # garde : la ligne n'a pas bougé depuis la lecture (une collecte concurrente gagne)
                con.executemany("UPDATE message SET corps_texte=? WHERE id=? AND corps_texte=?", lot)

    parcourir_corps(choisis, conn.lire_corps_mail, registre.capacite("id_perime"),
                    registre.capacite("decision_corps_relu"),
                    sortie, ecrire, dormir)
    vus = (sortie["reecrits"] + sortie["inchanges"] + sortie["modifies_a_la_source"] + sortie["introuvables"]
           + sortie["erreurs"])
    sortie["reste"] = len(choisis) - vus
    sortie["message"] = (i18n.t("msg.services_mail.refetch_dry_run", n=sortie["reecrits"]) if not appliquer
                         else i18n.t("msg.services_mail.refetch_applied", n=sortie["reecrits"]))
    return sortie


# ---------------------------------------------------------------- message relire-classe-source (visum#27)

def selection_classe_a_relire(lignes, depuis=None, limite=None):
    """Mails dont la classe de la source manque (pur, visum#27) : `source_class` NULL, id à la source connu, reçu à
    `depuis` (ISO, inclus) ou après. Les plus récents d'abord, au plus `limite`. Une ligne déjà remplie n'est jamais
    reprise : une reprise saute ce qui est fait."""
    choisis = [x for x in lignes
               if x.get("ref_message") and x.get("source_class") is None
               and (not depuis or (x.get("recu_le") or "") >= depuis)]
    choisis.sort(key=lambda x: (x.get("recu_le") or "", x.get("id") or 0), reverse=True)
    return choisis[:limite] if limite else choisis


def parcourir_classes(choisis, lire, id_perime, ecrire, dormir):
    """Boucle de `message relire-classe-source`, sans base (testable) : la cadence, le 429, les ids périmés et l'arrêt
    sur échecs de `parcourir_corps`. `lire(ref)` rend `primary` | `other` | None (la source n'a pas classé : rien
    n'est écrit) ; `ecrire(lot)` reçoit les `(classe, id)` à poser. Rend la sortie (comptes et ids seulement)."""
    sortie = {"reecrits": 0, "inchanges": 0, "modifies_a_la_source": 0, "introuvables": 0, "erreurs": 0,
              "ids_modifies_a_la_source": [], "ids_introuvables": [], "echecs": [], "arret": None}
    par_classe = {"primary": 0, "other": 0}

    def decider(_stocke, classe):
        if classe in par_classe:
            par_classe[classe] += 1
            return "reecrit", classe
        return "inchange", None

    parcourir_corps([dict(x, corps_texte=None) for x in choisis], lire, id_perime, decider, sortie,
                    lambda lot: ecrire([(classe, i) for classe, i, _ in lot]), dormir)
    vus = sortie["reecrits"] + sortie["inchanges"] + sortie["introuvables"] + sortie["erreurs"]
    return {"remplis": sortie["reecrits"], "par_classe": par_classe, "sans_classe": sortie["inchanges"],
            "introuvables": sortie["introuvables"], "ids_introuvables": sortie["ids_introuvables"],
            "erreurs": sortie["erreurs"], "echecs": sortie["echecs"], "arret": sortie["arret"],
            "reste": len(choisis) - vus}


def selection_comptes_classe(conf, compte=None, charger_connecteur=None):
    """Comptes actifs à relire pour `message relire-classe-source` (pur, visum#90) : tous les comptes configurés par
    défaut, ou le seul compte `--compte`. Sépare les comptes dont le connecteur expose `lire_classe_source` des comptes
    sautés (avec leur raison). Rend `(retenus, sautes)` où `retenus` est `[(compte_cfg, conn), ...]`. Refuse par
    `introuvable` si aucun compte actif ne correspond."""
    from .noyau import espaces as esp_pur
    esps, cpts = esp_pur.lire_config(conf)
    esp_map = {e["slug"]: e for e in esps}
    filt = esp_pur.filtrer_comptes(cpts, esp_map, compte=compte, seulement_actifs=True)
    if not filt:
        raise ErreurUsage(i18n.t("msg.connecteurs.no_active_account_matches"), code="introuvable")
    charger = charger_connecteur or registre.charger
    retenus, sautes = [], []
    for cpt in filt:
        conn = charger(cpt["provider"])
        if hasattr(conn, "lire_classe_source"):
            retenus.append((cpt, conn))
        else:
            sautes.append({"compte": cpt["slug"], "connecteur": cpt["provider"],
                           "raison": i18n.t("msg.services_mail.source_class_unsupported", connecteur=cpt["provider"])})
    return retenus, sautes


def agreger_bilans_classe(par_compte, sautes):
    """Regroupe les bilans par compte (liste ordonnée d'objets `{"compte", "connecteur", ...}`, pour ne jamais traduire
    un slug de compte comme clé JSON) et la liste des comptes sautés de `message relire-classe-source` (pur, visum#90)."""
    primary = sum((b.get("par_classe") or {}).get("primary", 0) for b in par_compte)
    other = sum((b.get("par_classe") or {}).get("other", 0) for b in par_compte)
    return {
        "selectionnes": sum(b.get("selectionnes", 0) for b in par_compte),
        "remplis": sum(b.get("remplis", 0) for b in par_compte),
        "par_classe": {"primary": primary, "other": other},
        "sans_classe": sum(b.get("sans_classe", 0) for b in par_compte),
        "introuvables": sum(b.get("introuvables", 0) for b in par_compte),
        "erreurs": sum(b.get("erreurs", 0) for b in par_compte),
        "reste": sum(b.get("reste", 0) for b in par_compte),
        "par_compte": list(par_compte),
        "skipped": list(sautes),
    }


def _lignes_classe_a_relire(con, cpt):
    """Mails sans `source_class` du compte visé (lecture seule) : filtre sur `c.systeme` du compte, et sur
    `c.compte_id` quand le compte existe en base (en incluant les canaux historiques à `compte_id` NULL)."""
    row = depot.un(con, "SELECT id FROM compte WHERE slug=?", (cpt["slug"],))
    if row is not None:
        return depot.tous(con, """SELECT m.id, m.ref_message, m.recu_le, m.source_class FROM message m
            JOIN canal c ON c.id=m.canal_id
            WHERE c.systeme=? AND (c.compte_id=? OR c.compte_id IS NULL)
              AND c.type='conversation_mail' AND m.ref_message IS NOT NULL
              AND m.source_class IS NULL""", (cpt["provider"], row["id"]))
    return depot.tous(con, """SELECT m.id, m.ref_message, m.recu_le, m.source_class FROM message m
        JOIN canal c ON c.id=m.canal_id
        WHERE c.systeme=? AND c.type='conversation_mail' AND m.ref_message IS NOT NULL
          AND m.source_class IS NULL""", (cpt["provider"],))


def cmd_relire_classe_source(con, args, ctx, dormir=None):
    """`message relire-classe-source` (visum#27, visum#90) : remplit `message.source_class` des mails collectés avant
    la colonne, compte par compte (tous les comptes configurés dont le connecteur sait lire la classe par défaut, ou un
    seul avec `--compte`). À SEC par défaut : relit à la source en LECTURE SEULE (Gmail `format=minimal`, libellés
    seuls ; Microsoft 365 `$select=inferenceClassification`), une lecture à la fois, pause entre deux, `Retry-After`
    respecté, et compte ; `--appliquer` sauvegarde d'abord la base, puis n'écrit que dans les lignes encore à NULL.
    Sortie : des comptes et des ids par compte, les comptes sautés avec leur raison, jamais de texte de message."""
    import time
    from datetime import datetime, timezone
    from . import connecteurs, sauvegarde
    dormir = dormir or time.sleep
    limite = args.get("limite")
    if limite is not None and limite < 1:
        raise ErreurUsage(i18n.t("msg.services_mail.refetch_bad_limit"))
    depuis = _depuis_iso(args.get("depuis"))
    retenus, sautes = selection_comptes_classe(ctx.conf, compte=args.get("compte"))
    selections = []
    vus_ids = set()
    for cpt, conn in retenus:
        lignes = [l for l in _lignes_classe_a_relire(con, cpt) if l["id"] not in vus_ids]
        choisis = selection_classe_a_relire(lignes, depuis, limite)
        vus_ids.update(x["id"] for x in choisis)
        selections.append((cpt, conn, choisis))
    appliquer = bool(args.get("appliquer"))
    sauve = None
    if appliquer and any(choisis for _, _, choisis in selections):
        sauve = sauvegarde.sauvegarder(con, None, datetime.now(timezone.utc))["chemin"]

    def ecrire(lot):
        if appliquer and lot:
            with depot.transaction(con):
                # seules les lignes encore à NULL : une collecte concurrente, ou une passe précédente, gagne
                con.executemany("UPDATE message SET source_class=? WHERE id=? AND source_class IS NULL", lot)

    par_compte = []
    for cpt, conn, choisis in selections:
        with connecteurs.avec_compte(cpt):
            bilan = parcourir_classes(choisis, conn.lire_classe_source, registre.capacite("id_perime", conn),
                                      ecrire, dormir)
        par_compte.append({"compte": cpt["slug"], "connecteur": cpt["provider"], "selectionnes": len(choisis),
                           **bilan})

    synthese = agreger_bilans_classe(par_compte, sautes)
    sortie = {"a_sec": not appliquer, "sauvegarde": sauve, **synthese}
    sortie["message"] = i18n.t("msg.services_mail.source_class_dry_run" if not appliquer
                               else "msg.services_mail.source_class_applied", n=synthese["remplis"])
    return sortie


# ====================================================================== déclaration

def cmd_transferer(con, args, ctx):
    return cmd_mail(con, args, ctx, "transferer")


def cmd_repondre(con, args, ctx):
    return cmd_mail(con, args, ctx, "repondre")


def cmd_creer(con, args, ctx):
    return cmd_mail(con, args, ctx, "creer")


_COMMUNS = [("--to", {"action": "append", "help": "primary recipient: address or person (repeatable); EXPLICIT, never "
                                                  "taken from the original email"}),
            ("--cc", {"action": "append", "help": "CC: address or person (repeatable)"}),
            ("--bcc", {"action": "append", "help": "BCC: address or person (repeatable); explicit, never inherited from the "
                                                   "original email; bound to the pre-flight like --to and --cc"}),
            ("--texte", {"help": "body in simple Markdown (paragraphs, \"- \" lists, **bold**, *italic*, [text](url))"}),
            ("--fichier", {}),
            ("--objet", {"help": "email subject (editable, including on a reply or a forward)"}),
            ("--joindre", {"action": "append", "help": "local file to attach (repeatable); bound to the pre-flight by its sha256"}),
            ("--inline", {"action": "append", "metavar": "NAME=PATH",
                          "help": "image shown in the body at the placeholder [image: NAME] (PNG, JPEG, GIF; repeatable); "
                                  "bound to the pre-flight by its sha256"}),
            ("--preflight", {"help": "CONFIRMED pre-flight reference (PF-12): required unless --dry-run"}),
            ("--proposition", {"type": int, "help": "proposal decided by the owner (authorization)"}),
            ("--parole", {"help": "OR the owner's approval (where and when they said yes), only once"}),
            ("--simuler", {"action": "store_true", "help": "shows the draft, the expected comparison and the refusals; writes "
                                                           "NOTHING at the mail provider"}),
            ("--brouillon", {"action": "store_true", "help": "creates the read-back draft WITHOUT sending it (same pre-flight "
                                                             "and approval); Gmail connector"}),
            ("--sans-pont", {"action": "store_true", "help": "no effect (no report to the owner)"})]

_FILTRES_MAIL = [
    ("--espace", {"help": "target space (slug or name)"}),
    ("--categorie", {"choices": ("perso", "pro", "autre"), "help": "space category"}),
    ("--compte", {"help": "target account (slug or identifier)"}),
    ("--outil", {"help": "target tool (e.g. outlook, gmail)"}),
    ("--connecteur", {"help": "target connector (e.g. m365, gmail)"}),
]

COMMANDES = [
    {"nom": "mail transferer", "aide": "forward a received email to explicit recipients with an introductory note",
     "args": [("--message", {"type": int, "required": True, "help": "the email to forward (database id)"}), *_COMMUNS],
     "fn": cmd_transferer},
    {"nom": "mail repondre", "aide": "reply by email (explicit recipients, optional CC, editable subject)",
     "args": [("--message", {"type": int, "required": True, "help": "the email being answered (database id)"}), *_COMMUNS],
     "fn": cmd_repondre},
    {"nom": "mail creer", "aide": "create and send a new email to explicit recipients",
     "args": [*_COMMUNS, *_FILTRES_MAIL], "fn": cmd_creer},
    {"nom": "mail chercher", "aide": "search at the source (provider syntax), read-only; Gmail connector",
     "args": [("requete", {"help": "e.g. \"from:paul@example.test newer_than:7d\""}), ("--max", {"type": int, "default": 20}),
              *_FILTRES_MAIL],
     "fn": cmd_chercher},
    {"nom": "mail fil", "aide": "read the full thread of a known email from the source (read-only)",
     "args": [("--message", {"type": int, "required": True, "help": "an email of the thread (database id)"})], "fn": cmd_fil},
    {"nom": "mail dedoublonner",
     "aide": "deduplicate moved emails (same internet_message_id, two rows); dry run by default, --apply keeps "
             "the oldest (latest external id) and closes the duplicate as ignored",
     "args": [("--appliquer", {"action": "store_true",
                               "help": "handle the movable pairs (same channel/conversation and same recu_le); "
                                       "without this flag: list only, nothing is written"})],
     "fn": cmd_dedoublonner},
    {"nom": "mail relire-corps",
     "aide": "restore line breaks and lists of Microsoft 365 emails stored flattened: reads each body again from the "
             "source (read-only, body only, throttled); dry run by default, --apply backs up the database first and "
             "rewrites only the bodies that differ by structure alone",
     "args": [("--depuis", {"help": "only emails received on or after this date (e.g. 2026-09-01)"}),
              ("--limite", {"type": int, "help": "at most N emails, the most recent first"}),
              ("--appliquer", {"action": "store_true",
                               "help": "back up the database, then rewrite; without this flag nothing is written"})],
     "fn": cmd_relire_corps},
    {"nom": "message relire-classe-source",
     "aide": "fill the source classification (primary or other) of emails collected before it was stored, across every "
             "configured account whose connector supports it (or one with --account): reads each one again from the "
             "source (read-only, labels or inferenceClassification only, throttled); dry run by default, --apply "
             "backs up the database first and writes only rows still empty",
     "args": [("--compte", {"help": "target account (slug or identifier)"}),
              ("--depuis", {"help": "only emails received on or after this date (e.g. 2026-09-01)"}),
              ("--limite", {"type": int, "help": "at most N emails per account, the most recent first"}),
              ("--appliquer", {"action": "store_true",
                               "help": "back up the database, then write; without this flag nothing is written"})],
     "fn": cmd_relire_classe_source},
]
