"""Connecteur IMAP / SMTP standard (`connecteurs/base.py`) — pure bibliothèque standard Python.

Lecture : collecte des mails via IMAP (`imaplib`), lecture d'un mail, recherche, pièces jointes.
Écriture : construction MIME, relecture et comparaison stricte (destinataires, pièces, sujet) AVANT
toute opération. Mode brouillon par défaut (`APPEND` dans le dossier Brouillons) ; l'envoi SMTP
(`smtplib`) n'a lieu que si les réglages en base disent `ENVOI=direct` et que le pre-flight est valide.
"""
import email
import email.policy
import html
import imaplib
import os
import smtplib
import ssl
import time

from . import analyse, auth
from .. import base
from ..base import ErreurConnecteur, ErreurEnvoiIncertain
from ... import coffre, i18n
from ... import plateforme as pf
from ...noyau import mail as mailpur
from .auth import droits  # noqa: F401  (contrat)

NOM = "imap"
LIBELLE = "IMAP/SMTP"
CHATS = False             # visum#136 : pas de passe de chats
BROUILLONS = True
COPIE_CACHEE = True        # copie cachée déclarée (`--bcc`) : enveloppe SMTP, jamais dans le message remis


def __getattr__(nom):
    """`MESSAGE_ID_PERIME` et `MODE_BROUILLON` : phrases traduites à la lecture (la langue est configurée après l'import)."""
    if nom == "MESSAGE_ID_PERIME":
        return i18n.t("msg.imap_connecteur.uid_stale")
    if nom == "MODE_BROUILLON":
        return i18n.m("msg.imap_connecteur.draft_mode")
    raise AttributeError(nom)


VUS_MAX = 500         # par dossier
MIME_MAX = 20 * 1024 * 1024
TIMEOUT_RESEAU = 30

_stats = {"imap": 0, "smtp": 0}
_fabriques = {"imap": None, "smtp": None}


def reinitialiser_statistiques():
    _stats["imap"] = 0
    _stats["smtp"] = 0


def statistiques():
    return dict(_stats)


def _ouvrir_imap(p):
    _stats["imap"] += 1
    if _fabriques["imap"] is not None:
        return _fabriques["imap"](p)
    try:
        ctx = ssl.create_default_context()
        if p["imap_ssl"] == "starttls":
            cli = imaplib.IMAP4(p["imap_host"], p["imap_port"], timeout=TIMEOUT_RESEAU)
            cli.starttls(ssl_context=ctx)
        elif p["imap_ssl"] in ("0", "false", "non", "off"):
            cli = imaplib.IMAP4(p["imap_host"], p["imap_port"], timeout=TIMEOUT_RESEAU)
        else:
            cli = imaplib.IMAP4_SSL(p["imap_host"], p["imap_port"], ssl_context=ctx, timeout=TIMEOUT_RESEAU)
        cli.login(p["imap_user"], p["imap_password"])
        return cli
    except Exception as e:
        raise ErreurConnecteur("connexion IMAP impossible (%s)" % type(e).__name__) from e


def _ouvrir_smtp(p):
    _stats["smtp"] += 1
    if _fabriques["smtp"] is not None:
        return _fabriques["smtp"](p)
    try:
        ctx = ssl.create_default_context()
        if p["smtp_ssl"] == "starttls":
            cli = smtplib.SMTP(p["smtp_host"], p["smtp_port"], timeout=TIMEOUT_RESEAU)
            cli.starttls(context=ctx)
        elif p["smtp_ssl"] in ("0", "false", "non", "off"):
            cli = smtplib.SMTP(p["smtp_host"], p["smtp_port"], timeout=TIMEOUT_RESEAU)
        else:
            cli = smtplib.SMTP_SSL(p["smtp_host"], p["smtp_port"], context=ctx, timeout=TIMEOUT_RESEAU)
        cli.login(p["smtp_user"], p["smtp_password"])
        return cli
    except Exception as e:
        raise ErreurConnecteur("connexion SMTP impossible (%s)" % type(e).__name__) from e


def _fermer(cli):
    if cli is None:
        return
    try:
        if hasattr(cli, "logout"):
            cli.logout()
        elif hasattr(cli, "quit"):
            cli.quit()
    except Exception:
        pass


def moi():
    p = auth.parametres()
    adr = p["adresse"]
    return {"mail": adr, "adresses": [adr], "compte_id": None, "nom": None}


def domaine_interne():
    return analyse.domaine_interne(moi()["mail"])


def voie_piece(canal_type):
    return "mail"


def id_perime(erreur):
    return getattr(erreur, "statut", None) == 404


def mail_retrouve(bruts):
    if len(bruts) != 1:
        raise ValueError(i18n.t("msg.imap_connecteur.several_mails", n=len(bruts)))
    return bruts[0]


def refus_envoi():
    return None if auth.envoi_direct() else i18n.m("msg.imap_connecteur.draft_mode")


def connexion(etat=False, **injections):
    """Vérifie la configuration IMAP/SMTP (et teste la connexion IMAP si `etat=False`)."""
    d = auth.droits()
    if etat or not d["valide"]:
        return {"connecte": d["valide"], "droits": d, "stockage": coffre.emplacement()}
    p = auth.parametres()
    cli = _ouvrir_imap(p)
    try:
        typ, _ = cli.select(p["imap_folder"], readonly=True)
        if typ != "OK":
            raise ErreurConnecteur(i18n.t("msg.imap_connecteur.folder_not_found", folder=p["imap_folder"]))
    finally:
        _fermer(cli)
    return {
        "connecte": True,
        "compte": p["adresse"],
        "serveur_imap": "%s:%d" % (p["imap_host"], p["imap_port"]),
        "serveur_smtp": "%s:%d" % (p["smtp_host"], p["smtp_port"]),
        "envoi": p["envoi"],
        "droits": d,
    }


def _split_ref(ref_message, dossier_defaut="INBOX"):
    s = str(ref_message or "").strip()
    if ":" in s:
        dossier, uid = s.rsplit(":", 1)
        return dossier or dossier_defaut, uid
    return dossier_defaut, s


def _version_dossier(cli):
    """UIDVALIDITY du dossier qui vient d'être ouvert, ou None si le serveur ne le dit pas."""
    lire = getattr(cli, "response", None)
    data = lire("UIDVALIDITY")[1] if lire else None
    v = data[-1] if data else None
    return v.decode("ascii", errors="ignore").strip() or None if v else None


def _uids(data):
    return [u for u in (data[0].decode("ascii", errors="ignore").split() if data and data[0] else []) if u.isdigit()]


def _fetch_brut(cli, dossier, uid):
    """Les octets d'un mail. `dossier` peut porter sa version : si le serveur a renuméroté depuis, cet UID désigne un
    autre mail, donc introuvable (404 : il est recherché par son internet message id)."""
    nom, version = analyse.decouper_dossier(dossier)
    typ, _ = cli.select(nom, readonly=True)
    if typ != "OK":
        raise ErreurConnecteur(i18n.t("msg.imap_connecteur.folder_inaccessible", folder=nom), statut=404)
    if version and _version_dossier(cli) not in (None, version):
        raise ErreurConnecteur(i18n.t("msg.imap_connecteur.uid_stale"), statut=404)
    typ, data = cli.uid("FETCH", str(uid), "(RFC822)")
    if typ != "OK" or not data:
        raise ErreurConnecteur(i18n.t("msg.imap_connecteur.uid_stale"), statut=404)
    for item in data:
        if isinstance(item, tuple) and len(item) >= 2 and isinstance(item[1], (bytes, bytearray)):
            return bytes(item[1])
    raise ErreurConnecteur(i18n.t("msg.imap_connecteur.uid_stale"), statut=404)


def lire_mail(ref_message):
    p = auth.parametres()
    dossier, uid = _split_ref(ref_message, p["imap_folder"])
    cli = _ouvrir_imap(p)
    try:
        octets = _fetch_brut(cli, dossier, uid)
    finally:
        _fermer(cli)
    return analyse.analyser_rfc822("%s:%s" % (dossier, uid), octets, [p["adresse"]])


def lire_conversation(ref_conversation, apres_iso=None, top=30):
    p = auth.parametres()
    cli = _ouvrir_imap(p)
    msgs = []
    try:
        typ, _ = cli.select(p["imap_folder"], readonly=True)
        if typ == "OK":
            dossier = analyse.dossier_versionne(p["imap_folder"], _version_dossier(cli))
            typ, data = cli.uid("SEARCH", None, "ALL")
            uids = _uids(data) if typ == "OK" else []
            for uid in uids[-max(int(top) * 3, 50):]:
                try:
                    m = analyse.analyser_rfc822("%s:%s" % (dossier, uid),
                                                _fetch_brut(cli, dossier, uid), [p["adresse"]])
                except ErreurConnecteur:
                    continue
                if m["ref_conversation"] == ref_conversation:
                    if not apres_iso or m["recu_le"] > apres_iso:
                        msgs.append(m)
    finally:
        _fermer(cli)
    return sorted(msgs, key=lambda m: m["recu_le"])[-top:]


def chercher_mails(requete, top=20):
    p = auth.parametres()
    terme = (requete or "").replace('"', " ").strip()
    cli = _ouvrir_imap(p)
    out = []
    try:
        typ, _ = cli.select(p["imap_folder"], readonly=True)
        if typ != "OK":
            raise ErreurConnecteur(i18n.t("msg.imap_connecteur.folder_inaccessible", folder=p["imap_folder"]))
        dossier = analyse.dossier_versionne(p["imap_folder"], _version_dossier(cli))
        crit = ('TEXT "%s"' % terme) if terme else "ALL"
        typ, data = cli.uid("SEARCH", None, crit)
        uids = _uids(data) if typ == "OK" else []
        for uid in reversed(uids[-min(max(int(top), 1), 100):]):
            try:
                out.append(analyse.analyser_rfc822(
                    "%s:%s" % (dossier, uid),
                    _fetch_brut(cli, dossier, uid),
                    [p["adresse"]],
                ))
            except ErreurConnecteur:
                continue
    finally:
        _fermer(cli)
    return out


def retrouver_mail(internet_message_id):
    valeur = str(internet_message_id or "").strip().strip("<>")
    if not valeur or any(c.isspace() for c in valeur):
        raise ErreurConnecteur(i18n.t("msg.imap_connecteur.unusable_internet_message_id"))
    p = auth.parametres()
    cli = _ouvrir_imap(p)
    try:
        typ, _ = cli.select(p["imap_folder"], readonly=True)
        if typ != "OK":
            return []
        dossier = analyse.dossier_versionne(p["imap_folder"], _version_dossier(cli))
        typ, data = cli.uid("SEARCH", None, 'HEADER Message-ID "%s"' % valeur)
        uids = _uids(data) if typ == "OK" else []
        return [{"id": "%s:%s" % (dossier, u)} for u in uids[:5]]
    finally:
        _fermer(cli)


def collecter(curseurs, options=None):
    """Collecte les nouveaux UID IMAP (INBOX + Sent optionnel) sans jamais marquer lu. `mails_vus` garde par dossier les UID
    vus ; le plus petit est le plancher sous lequel un mail est ancien (visum#140, `analyse.uids_a_lire`)."""
    curseurs = dict(curseurs or {})
    options = options or {}
    sortie = {
        "canaux": [], "messages": [], "evenements": [], "reactions": [],
        "avertissements": [], "curseurs": dict(curseurs, v=1),
        "sections_initiales": [], "sections_en_echec": [], "premiere_passe": False,
    }
    if options.get("seulement_teams") or options.get("seulement_notes"):
        return sortie
    p = auth.parametres()
    top = min(max(int(options.get("top_mails", 25)), 1), 100)
    initiale = "mails_vus" not in curseurs
    vus = list(curseurs.get("mails_vus") or [])
    nouveaux_vus = []
    dossiers = [p["imap_folder"]]
    if p["imap_sent"] and p["imap_sent"] not in dossiers:
        dossiers.append(p["imap_sent"])

    cli = _ouvrir_imap(p)
    canaux = {}
    lus = []
    try:
        for dossier in dossiers:
            typ, data = cli.select(dossier, readonly=True)
            version = _version_dossier(cli) if typ == "OK" else None
            if typ == "OK":
                typ, data = cli.uid("SEARCH", None, "ALL")
            if typ != "OK":
                sortie["avertissements"].append(i18n.t("msg.imap_connecteur.collect_folder_inaccessible", folder=dossier))
                nouveaux_vus += [x for x in vus if analyse.decouper_dossier(str(x).rpartition(":")[0])[0] == dossier]
                continue
            uids = [int(u) for u in _uids(data)]
            connus, renumerote = analyse.uids_connus(vus, dossier, version)
            if renumerote:
                sortie["avertissements"].append(i18n.t("msg.imap_connecteur.folder_renumbered", folder=dossier))
            a_lire, plancher = analyse.uids_a_lire(uids, connus, initiale, top)
            lus_dossier, prefixe = [], analyse.dossier_versionne(dossier, version)
            for uid in a_lire:
                ref = "%s:%s" % (prefixe, uid)
                try:
                    msg = analyse.analyser_rfc822(ref, _fetch_brut(cli, prefixe, uid), [p["adresse"]])
                except ErreurConnecteur as e:
                    sortie["avertissements"].append("imap %s : %s" % (ref, e))
                    continue
                lus_dossier.append(uid)
                lus.append(msg)
                cref = msg["canal_ref"]
                if cref not in canaux:
                    membres = []
                    if msg["auteur_mail"]:
                        membres.append({"nom": msg["auteur_nom"], "mail": msg["auteur_mail"], "compte_id": None})
                    for d in msg["destinataires"]:
                        membres.append({"nom": d["nom"], "mail": d["mail"], "compte_id": None})
                    canaux[cref] = {
                        "ref": cref, "type": "conversation_mail",
                        "titre": msg["objet"] or "(sans objet)", "membres": membres,  # fr-data
                    }
            nouveaux_vus += ["%s:%s" % (prefixe, u) for u in analyse.uids_vus(connus, lus_dossier, plancher, VUS_MAX)]
    finally:
        _fermer(cli)

    sortie["canaux"] = list(canaux.values())
    sortie["messages"] = sorted(lus, key=lambda m: m["recu_le"])
    sortie["curseurs"]["mails_vus"] = nouveaux_vus
    if initiale:
        sortie["premiere_passe"] = True
        sortie["sections_initiales"].append("mails")
    return sortie


def lister_pieces(ref_message):
    return lire_mail(ref_message)["pieces"]


def telecharger_piece(ref_message, piece_id, dossier):
    chemin, _ = telecharger_piece_detail(ref_message, piece_id, dossier)
    return chemin


def telecharger_piece_detail(ref_message, piece_id, dossier):
    p = auth.parametres()
    dossier_imap, uid = _split_ref(ref_message, p["imap_folder"])
    cli = _ouvrir_imap(p)
    try:
        octets = _fetch_brut(cli, dossier_imap, uid)
    finally:
        _fermer(cli)
    msg = email.message_from_bytes(octets, policy=email.policy.default)
    _, metas, datas = analyse.extraire_corps_et_pieces(msg)
    if piece_id not in datas:
        raise ErreurConnecteur(i18n.t("msg.imap_connecteur.attachment_not_found", id=piece_id), statut=404)
    meta = next(m for m in metas if m["id"] == piece_id)
    os.makedirs(dossier, exist_ok=True)
    pf.proteger(dossier)
    nom_sur = os.path.basename(meta["nom"]).replace("/", "_").replace("\\", "_") or piece_id
    cible = os.path.join(dossier, nom_sur)
    with open(cible, "wb") as f:
        f.write(datas[piece_id])
    pf.proteger(cible)
    return cible, None


# ---------------------------------------------------------------- capacités absentes (chat / réactions / agenda)

def _absent(quoi):
    raise ErreurConnecteur(i18n.t("msg.imap_connecteur.no_" + quoi))


def lire_chat(chat_ref, apres_iso=None, top=20):
    _absent("chat")


def membres_chat(chat_ref):
    _absent("chat")


def envoyer_chat(chat_ref, contenu, html=True, *, autorisation=None):
    _absent("chat")


def envoyer_nouveau_chat(ref_pseudo, cible, contenu_html, *, autorisation=None):
    _absent("chat")


def envoyer_nouveau_groupe(ref_pseudo, cibles, contenu_html, *, sujet=None, chat_id=None, autorisation=None):
    _absent("chat")


def reagir(chat_ref, ref_message, reaction, retirer=False, *, autorisation=None):
    _absent("reaction")


# ---------------------------------------------------------------- écritures (gardées par pre-flight)

def _controle_entrees(to, cc, pieces, interdits, bcc=()):
    attendus = {"to": [], "cc": [], "bcc": []}
    for role, liste in (("to", to), ("cc", cc), ("bcc", bcc)):
        for a in liste or []:
            n = mailpur.normaliser_adresse(a)
            if n is None:
                raise ErreurConnecteur(i18n.t("msg.connecteurs.unreadable_address", address=repr(a)))
            if n not in attendus[role]:
                attendus[role].append(n)
    if not attendus["to"]:
        raise ErreurConnecteur(i18n.t("msg.connecteurs.no_primary_recipient"))
    noirs = mailpur.liste_noire(attendus, interdits or ())
    if noirs:
        raise ErreurConnecteur(i18n.t("msg.connecteurs.blacklisted_recipient", addresses=", ".join(t["adresse"] for t in noirs)))
    return attendus


def _ecriture(operation, autorisation, envoyer):
    base.exiger_autorisation(autorisation, "mail", None if operation is None else "mail:%s" % operation)
    if envoyer and refus_envoi():
        raise ErreurConnecteur(refus_envoi())


def _expedier_ou_brouillon(attendus, objet, corps_html, pieces, envoyer, en_tetes=None):
    p = auth.parametres()
    octets = analyse.construire_mime(p["adresse"], attendus["to"], attendus["cc"], objet, corps_html, pieces, en_tetes,
                                     attendus["bcc"])
    if len(octets) > MIME_MAX:
        raise ErreurConnecteur(i18n.t("msg.imap_connecteur.message_too_large", size=len(octets), limit=MIME_MAX))
    vu = analyse.lire_mime(octets)
    reels = {k: vu[k] for k in ("to", "cc", "bcc")}
    cmp_ = mailpur.comparer_destinataires(attendus, reels)
    if not cmp_["ok"]:
        raise base.ErreurDestinatairesEcart(
            i18n.t("msg.imap_connecteur.recipients_differ", gaps=mailpur.libelle_ecart(attendus, reels)),
            attendus, reels, cmp_["ecarts"],
        )
    cmp_p = mailpur.comparer_pieces([{"nom": x["nom"], "taille": len(x["contenu"])} for x in pieces], vu["pieces"])
    if not cmp_p["ok"]:
        raise base.ErreurPiecesEcart(
            i18n.t("msg.imap_connecteur.attachments_differ", gaps=i18n.sep_liste().join(cmp_p["ecarts"])), cmp_p["ecarts"],
        )
    if " ".join(vu["sujet"].split()) != " ".join((objet or "").split()):
        raise base.ErreurBrouillon(i18n.t("msg.imap_connecteur.subject_differs"))
    verification = {"destinataires": reels, "pieces": vu["pieces"], "sujet": vu["sujet"]}

    if not envoyer:
        cli = _ouvrir_imap(p)
        try:
            typ, _ = cli.append(p["imap_drafts"], "\\Draft", imaplib.Time2Internaldate(time.time()), octets)
            if typ != "OK":
                raise base.ErreurBrouillon(i18n.t("msg.imap_connecteur.append_refused", folder=p["imap_drafts"]))
        finally:
            _fermer(cli)
        return {
            "http": 200, "ref_message": None,
            "brouillon_id": "%s:%s" % (p["imap_drafts"], vu["message_id"] or "draft"),
            "verification": verification,
        }

    remis = analyse.sans_copie_cachee(octets)
    vu_remis = analyse.lire_mime(remis)
    attendus_remis = dict(attendus, bcc=[])
    reels_remis = {k: vu_remis[k] for k in ("to", "cc", "bcc")}
    if not mailpur.comparer_destinataires(attendus_remis, reels_remis)["ok"] or vu_remis["pieces"] != vu["pieces"]:
        raise base.ErreurDestinatairesEcart(       # fail closed : le message remis montrerait autre chose que la déclaration
            i18n.t("msg.imap_connecteur.recipients_differ", gaps=mailpur.libelle_ecart(attendus_remis, reels_remis)),
            attendus_remis, reels_remis, mailpur.comparer_destinataires(attendus_remis, reels_remis)["ecarts"],
        )
    smtp = _ouvrir_smtp(p)
    try:
        destinataires = attendus["to"] + attendus["cc"] + attendus["bcc"]      # la copie cachée : enveloppe seulement
        # le serveur a pris le mail : les adresses refusées (toutes les autres l'ont reçu) sont rendues, jamais un échec
        refuses = sorted(smtp.sendmail(p["adresse"], destinataires, remis) or ())
    except smtplib.SMTPRecipientsRefused as e:      # toutes refusées : rien n'est parti
        raise ErreurConnecteur(i18n.t("msg.imap_connecteur.smtp_recipients_refused",
                                      addresses=", ".join(sorted(e.recipients)))) from e
    except Exception as e:
        raise ErreurEnvoiIncertain(i18n.t("msg.imap_connecteur.smtp_uncertain", type=type(e).__name__)) from e
    finally:
        _fermer(smtp)

    if p["imap_sent"]:
        cli = None
        try:
            cli = _ouvrir_imap(p)
            cli.append(p["imap_sent"], "\\Seen", imaplib.Time2Internaldate(time.time()), octets)
        except Exception:
            pass
        finally:
            _fermer(cli)
    return {"http": 200, "ref_message": vu["message_id"], "brouillon_id": None, "verification": verification,
            "destinataires_refuses": refuses}


def creer_mail(to, cc, objet, corps_html, *, autorisation=None, pieces=(), interdits=(), envoyer=True, bcc=()):
    _ecriture("creer", autorisation, envoyer)
    return _expedier_ou_brouillon(_controle_entrees(to, cc, pieces, interdits, bcc), objet, corps_html, list(pieces), envoyer)


def repondre_mail(ref_message, to_supplementaires, cc, commentaire_html, objet=None, *, autorisation=None, pieces=(),
                  interdits=(), envoyer=True, bcc=()):
    _ecriture("repondre", autorisation, envoyer)
    attendus = _controle_entrees(to_supplementaires, cc, pieces, interdits, bcc)
    orig = lire_mail(ref_message)
    objet = objet or mailpur.objet_final("repondre", None, orig["objet"])
    suite = {}
    if orig.get("internet_message_id"):
        suite = {"In-Reply-To": orig["internet_message_id"], "References": orig["internet_message_id"]}
    return _expedier_ou_brouillon(attendus, objet, commentaire_html, list(pieces), envoyer, suite)


def transferer_mail(ref_message, to, cc, commentaire_html, objet=None, *, autorisation=None, pieces=(),
                    pieces_origine=(), interdits=(), envoyer=True, bcc=()):
    _ecriture("transferer", autorisation, envoyer)
    attendus = _controle_entrees(to, cc, pieces, interdits, bcc)
    p = auth.parametres()
    dossier_imap, uid = _split_ref(ref_message, p["imap_folder"])
    cli = _ouvrir_imap(p)
    try:
        octets_orig = _fetch_brut(cli, dossier_imap, uid)
    finally:
        _fermer(cli)
    orig = analyse.analyser_rfc822("%s:%s" % (dossier_imap, uid), octets_orig, [p["adresse"]])
    msg_orig = email.message_from_bytes(octets_orig, policy=email.policy.default)
    _, metas, datas = analyse.extraire_corps_et_pieces(msg_orig)
    reprises = [{"nom": m["nom"], "mime": m["type"], "contenu": datas[m["id"]]} for m in metas]
    ecarts = mailpur.comparer_pieces(list(pieces_origine), [{"nom": x["nom"], "taille": len(x["contenu"])} for x in reprises])
    if not ecarts["ok"]:
        raise base.ErreurPiecesEcart(i18n.t("msg.imap_connecteur.original_attachments_differ"), ecarts["ecarts"])
    objet = objet or mailpur.objet_final("transferer", None, orig["objet"])
    corps = (commentaire_html or "") + analyse.citation_transfert(orig)
    return _expedier_ou_brouillon(attendus, objet, corps, list(pieces) + reprises, envoyer)


def envoyer_mail_titulaire(sujet, texte, *, autorisation=None):
    _ecriture(None, autorisation, True)
    corps = html.escape(texte or "").replace("\n", "<br>")
    r = _expedier_ou_brouillon({"to": [moi()["mail"]], "cc": [], "bcc": []}, sujet, corps, [], True)
    return {"http": r["http"], "ref_message": r["ref_message"]}


def requetes_mail(operation, calc, objet, corps_html, pieces):
    appels = [] if operation == "creer" else [{"methode": "IMAP FETCH", "chemin": "{ref_message}", "role": i18n.t("msg.imap_connecteur.sim_original_mail")}]
    appels.append({
        "methode": "IMAP APPEND / SMTP SEND",
        "chemin": i18n.t("msg.imap_connecteur.sim_drafts_or_smtp"),
        "corps": {"to": calc["to"], "cc": calc["cc"], "bcc": list(calc.get("bcc") or []), "objet": objet,
                  "pieces": [i18n.t("msg.imap_connecteur.sim_attachment", name=x["nom"], size=x["taille"]) for x in pieces]},
    })
    return appels
