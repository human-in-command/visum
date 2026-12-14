"""Connecteur SMS/MMS via la passerelle auto-hébergée `capcom6/android-sms-gateway` (`connecteurs/base.py`).

Lecture : `GET /inbox` (pagination `limit`/`offset`, `includeAttachments=true`, `from=<curseur>`).
Pièces MMS : `GET /inbox/{id}/attachments/{partId}` (binaire, ou JSON base64 selon le corps rendu).
Écriture : UN SEUL `POST /messages` (`ecriture=True`, jamais de rejeu) après `base.exiger_autorisation`,
puis relecture d'état `GET /messages/{id}`. L'envoi exige en plus `ENVOI=direct` dans le coffre.
HTTP uniquement via `assistant/connecteurs/rest.py` (Basic, sans redirection ni proxy).
"""
import base64
import hashlib
import json
import urllib.parse

from . import analyse, auth
from .. import base, rest
from ..base import ErreurConnecteur, ErreurEnvoiIncertain
from ... import i18n
from ...noyau import telephone
from .auth import droits  # noqa: F401  (contrat)

NOM = "sms_gateway"
LIBELLE = "SMS gateway"
PREFIXE = "sms"
CHATS = True
ENVOI_PAR_CANAL = True
TEXTE_BRUT = True
TEXTE_MAX = 1600

PAGE_TAILLE = 100
PAGES_MAX = 10
RECHERCHE_PAGES_MAX = 5

# Ouvrant HTTP injecté par les tests purs (None = ouvreur réel de `rest.py`).
_opener = None

_stats = {"requetes": 0, "envois": 0}


def reinitialiser_statistiques():
    _stats["requetes"] = 0
    _stats["envois"] = 0


def statistiques():
    return dict(_stats)


def _choisir_opener(opener=None):
    return opener if opener is not None else _opener


def _url(p, chemin):
    return p["url"].rstrip("/") + chemin


def _requete(methode, p, chemin, *, corps=None, ecriture=False, binaire=False, max_octets=None, opener=None):
    kwargs = {}
    if max_octets is not None:
        kwargs["max_octets"] = max_octets
    _stats["requetes"] += 1
    return rest.requete(methode, _url(p, chemin), auth=(p["user"], p["password"]),
                        corps=corps, ecriture=ecriture, binaire=binaire,
                        opener=_choisir_opener(opener), **kwargs)


def refus_envoi():
    """Pourquoi l'envoi est fermé (`ENVOI != direct`), ou None."""
    return auth.refus_envoi()


def connexion(etat=False, opener=None, **injections):
    """Contrôle `GET /health` en lecture seule (voir `auth.connexion` pour le détail)."""
    return auth.connexion(etat, opener=_choisir_opener(opener), **injections)


def moi():
    """Identité du titulaire : son numéro E.164 (`SMS_GATEWAY_PHONE`, filtré si présent/absent illisible)."""
    p = auth.parametres()
    tel = telephone.essayer(p["phone"]) if p["phone"] else None
    return {
        "mail": None,
        "adresses": [tel] if tel else [],
        "compte_id": None,
        "nom": None,
        "telephone": tel,
        "telephones": [tel] if tel else [],
    }


def voie_piece(canal_type=None):
    return "mail"


def id_perime(erreur):  # noqa: ARG001
    """Toujours faux : un MMS n'a pas d'`internet_message_id`, un 404 ne désigne pas un id périmé au sens mail."""
    return False


def _sans_prefixe(texte):
    s = str(texte or "").strip()
    return s[len(PREFIXE) + 1:] if s.lower().startswith(PREFIXE + ":") else s


def _telephone_cible(valeur):
    """Numéro E.164 d'une cible (référence `sms:+…`, numéro nu, ou dict de cible `chat`), ou None."""
    if isinstance(valeur, dict):
        for cle in ("telephone", "utilisateur", "ref_externe", "messagerie_id"):
            tel = _telephone_cible(valeur.get(cle))
            if tel:
                return tel
        return None
    if valeur is None:
        return None
    brut = _sans_prefixe(str(valeur).strip())
    return telephone.essayer(brut) or telephone.essayer(str(valeur).strip())


def _cible_invalide(cible):
    return ErreurConnecteur(i18n.t("msg.sms_gateway.invalid_target", cible=cible))


def _items(data):
    if isinstance(data, list):
        return data
    if isinstance(data, dict):
        for cle in ("messages", "items", "results"):
            if isinstance(data.get(cle), list):
                return data[cle]
    return None


def _lire_inbox(p, depuis=None, *, borne=None, opener=None):
    """Pages `GET /inbox` bornées -> messages normalisés. `borne` : total maximal (None = toutes les pages bornées)."""
    messages, offset, pages = [], 0, 0
    while pages < PAGES_MAX:
        reste = PAGE_TAILLE if borne is None else min(PAGE_TAILLE, max(int(borne) - len(messages), 0))
        if borne is not None and reste <= 0:
            break
        params = {"limit": reste, "offset": offset, "includeAttachments": "true"}
        if depuis:
            params["from"] = depuis
        requete_qs = urllib.parse.urlencode(params)
        _statut, data = _requete("GET", p, "/inbox?" + requete_qs, opener=opener)
        items = _items(data)
        if items is None:
            raise ErreurConnecteur(i18n.t("msg.rest.reply_unreadable", statut=_statut, cible="/inbox"))
        for brut in items:
            if isinstance(brut, dict):
                messages.append(analyse.analyser_message(brut))
        pages += 1
        if len(items) < reste:
            break
        offset += len(items)
    return messages


def _curseur_depuis(curseurs):
    """Curseur global `depuis` : clé directe, sinon maximum des curseurs par canal (`chats`), sinon None."""
    curseurs = curseurs or {}
    direct = str(curseurs.get("depuis") or curseurs.get("sms_depuis") or "").strip()
    if direct:
        return direct
    chats = curseurs.get("chats")
    if isinstance(chats, dict):
        valeurs = [str(v).strip() for v in chats.values() if str(v or "").strip()]
        if valeurs:
            return max(valeurs)
    return None


def collecter(curseurs=None, options=None, opener=None):
    """Collecte des messages reçus (`GET /inbox`) : passe normale ou `seulement_teams` uniquement.

    Sans curseur : première passe bornée, `sections_initiales=["chats"]` (historique clos sans réveil).
    Lecture en échec : curseurs rendus inchangés, section `chats` en échec, aucun message.
    """
    curseurs_entree = dict(curseurs or {})
    options = options or {}
    sortie = {
        "canaux": [], "messages": [], "evenements": [], "reactions": [],
        "avertissements": [], "curseurs": dict(curseurs_entree, v=1),
        "sections_initiales": [], "sections_en_echec": [], "premiere_passe": False,
    }
    if options.get("sans_teams") or options.get("seulement_notes"):
        return sortie
    p = auth.parametres()
    depuis = _curseur_depuis(curseurs_entree)
    initiale = ("chats" not in curseurs_entree) and (depuis is None)
    borne = None
    if initiale:
        try:
            borne = min(max(int(options.get("top_mails") or 50), 1), 500)
        except (TypeError, ValueError):
            borne = 50
    try:
        lus = _lire_inbox(p, depuis, borne=borne, opener=opener)
    except ErreurConnecteur as e:
        sortie["curseurs"] = dict(curseurs_entree, v=1)
        sortie["avertissements"].append(str(e))
        sortie["sections_en_echec"] = ["chats"]
        return sortie
    lus.sort(key=lambda m: m["recu_le"])
    canaux = {}
    for msg in lus:
        if msg["canal_ref"] not in canaux:
            canaux[msg["canal_ref"]] = analyse.canal_de(msg)
    sortie["canaux"] = list(canaux.values())
    sortie["messages"] = lus
    anciens_chats = curseurs_entree.get("chats") if isinstance(curseurs_entree.get("chats"), dict) else {}
    chats = dict(anciens_chats)
    for msg in lus:
        if msg["recu_le"]:
            ancien = str(chats.get(msg["canal_ref"]) or "")
            if not ancien or msg["recu_le"] > ancien:
                chats[msg["canal_ref"]] = msg["recu_le"]
    nouveau_depuis = _curseur_depuis({"chats": chats}) or depuis
    if nouveau_depuis:
        sortie["curseurs"]["depuis"] = nouveau_depuis
    sortie["curseurs"]["chats"] = chats
    if initiale:
        sortie["premiere_passe"] = True
        sortie["sections_initiales"] = ["chats"]
    return sortie


def lire_chat(ref=None, depuis=None, limite=20, *, apres_iso=None, top=None, opener=None):
    """Messages d'un canal (`sms:+…`), après `depuis`/`apres_iso`, les plus récents bornés à `limite`/`top`."""
    tel = _telephone_cible(ref)
    canal_ref = (PREFIXE + ":" + tel) if tel else None
    if ref is None or str(ref).strip() == "":
        raise _cible_invalide(ref)
    if canal_ref is None:
        canal_ref = PREFIXE + ":" + _sans_prefixe(str(ref).strip())
    if apres_iso:
        depuis = apres_iso
    if top is not None:
        limite = top
    try:
        limite_n = int(limite) if limite is not None else 20
    except (TypeError, ValueError):
        limite_n = 20
    limite_n = min(max(limite_n, 1), 500)
    p = auth.parametres()
    lus = _lire_inbox(p, depuis, borne=None, opener=opener)
    lus = [m for m in lus if m["canal_ref"] == canal_ref]
    if depuis:
        lus = [m for m in lus if m["recu_le"] > str(depuis)]
    lus.sort(key=lambda m: m["recu_le"])
    return lus[-limite_n:]


def membres_chat(ref=None, **_kw):
    """L'autre personne seule d'un canal 1-à-1, par numéro E.164 (sans réseau)."""
    if ref is None or str(ref).strip() == "":
        raise _cible_invalide(ref)
    tel = _telephone_cible(ref)
    if not tel:
        return []
    membre = analyse.membre_depuis_telephone(tel)
    return [membre] if membre else []


def _id_amont(ref_message):
    return _sans_prefixe(str(ref_message or "").strip())


def _messages_bruts(p, *, opener=None):
    """Messages bruts récents (recherche bornée par id, pour les pièces)."""
    offset = 0
    for _page in range(RECHERCHE_PAGES_MAX):
        params = {"limit": PAGE_TAILLE, "offset": offset, "includeAttachments": "true"}
        _statut, data = _requete("GET", p, "/inbox?" + urllib.parse.urlencode(params), opener=opener)
        items = _items(data)
        if items is None:
            raise ErreurConnecteur(i18n.t("msg.rest.reply_unreadable", statut=_statut, cible="/inbox"))
        yield from [b for b in items if isinstance(b, dict)]
        if len(items) < PAGE_TAILLE:
            break
        offset += len(items)


def lister_pieces(ref_message=None, opener=None):
    """Pièces MMS d'un message reçu (`sms:<id>`), retrouvées dans `/inbox` borné."""
    mid = _id_amont(ref_message)
    if not mid:
        raise _cible_invalide(ref_message)
    p = auth.parametres()
    for brut in _messages_bruts(p, opener=opener):
        if str(brut.get("id") or "") == mid:
            return analyse.pieces_depuis_message(brut)
    raise ErreurConnecteur(i18n.t("msg.sms_gateway.unsupported"), statut=404)


def telecharger_piece(ref_message=None, piece_id=None, dossier=None, opener=None):
    chemin, _detail = telecharger_piece_detail(ref_message, piece_id, dossier, opener=opener)
    return chemin


def telecharger_piece_detail(ref_message=None, piece_id=None, dossier=None, opener=None):
    """Télécharge une pièce MMS (`GET /inbox/{id}/attachments/{partId}`), binaire ou JSON base64.

    Écrit via `rest.ecrire_piece` (taille et extensions interdites contrôlées là, plus taille déclarée ici).
    """
    mid = _id_amont(ref_message)
    pid = str(piece_id or "").strip()
    if "::" in pid:
        gauche, droite = pid.rsplit("::", 1)
        if not mid:
            mid = _sans_prefixe(gauche)
        pid = droite.strip()
    if not mid or not pid:
        raise _cible_invalide(piece_id if piece_id else ref_message)
    p = auth.parametres()
    meta = None
    try:
        for piece in lister_pieces(PREFIXE + ":" + mid, opener=opener):
            if str(piece.get("id") or "").endswith("::" + pid):
                meta = piece
                break
    except ErreurConnecteur:
        meta = None                      # repli : le téléchargement direct décide
    if meta and int(meta.get("taille") or 0) > rest.PIECE_MAX:
        raise ErreurConnecteur(i18n.t("msg.rest.attachment_too_large", max=rest.PIECE_MAX // (1024 * 1024)))
    chemin = "/inbox/%s/attachments/%s" % (urllib.parse.quote(mid, safe=""),
                                           urllib.parse.quote(pid, safe=""))
    _statut, data = _requete("GET", p, chemin, binaire=True, max_octets=rest.PIECE_MAX, opener=opener)
    nom = (meta or {}).get("nom") or ""
    octets = data
    if isinstance(data, dict):                       # JSON déjà décodé par un ouvreur factice
        octets, nom = _octets_depuis_json(data, nom)
    elif isinstance(data, (bytes, bytearray)):
        brut = bytes(data).lstrip()
        if brut.startswith(b"{"):
            try:
                parsed = json.loads(brut.decode("utf-8"))
            except (UnicodeDecodeError, ValueError):
                parsed = None
            if isinstance(parsed, dict) and "data" in parsed:
                octets, nom = _octets_depuis_json(parsed, nom)
    if not isinstance(octets, (bytes, bytearray)):
        raise ErreurConnecteur(i18n.t("msg.rest.reply_unreadable", statut=_statut, cible="/inbox"))
    if not nom:
        nom = "piece-%s" % pid
    chemin_ecrit = rest.ecrire_piece(dossier, nom, bytes(octets))
    return chemin_ecrit, None


def _octets_depuis_json(data, nom_defaut):
    """`MmsDownloadedAttachment.data` (base64) -> octets ; nom du JSON prioritaire sur celui des métadonnées."""
    brut = data.get("data")
    if brut is None:
        raise ErreurConnecteur(i18n.t("msg.rest.reply_unreadable", statut=200, cible="/inbox"))
    if isinstance(brut, (bytes, bytearray)):
        octets = bytes(brut)
    else:
        try:
            octets = base64.b64decode(str(brut), validate=True)
        except ValueError as e:
            raise ErreurConnecteur(i18n.t("msg.rest.reply_unreadable", statut=200, cible="/inbox")) from e
    nom = str(data.get("name") or "").strip() or nom_defaut
    return octets, nom


def _refus_non_pris_en_charge():
    return ErreurConnecteur(i18n.t("msg.sms_gateway.unsupported"))


def lire_mail(ref_message=None, opener=None):  # noqa: ARG001
    raise _refus_non_pris_en_charge()


def envoyer_mail_titulaire(sujet=None, texte=None, *, autorisation=None, opener=None):  # noqa: ARG001
    raise _refus_non_pris_en_charge()


def reagir(chat_ref=None, ref_message=None, reaction=None, retirer=False, *, autorisation=None, **_kw):  # noqa: ARG001
    raise _refus_non_pris_en_charge()


def envoyer_nouveau_groupe(ref_pseudo=None, cibles=None, contenu_html=None, *, sujet=None,
                           chat_id=None, autorisation=None, **_kw):  # noqa: ARG001
    raise _refus_non_pris_en_charge()


def _id_deterministe(autorisation, tel, texte):
    """Id amont déterministe (<= 36 car.) dérivé de l'autorisation de pre-flight : rejeu = même id, jamais un doublon silencieux."""
    graine = "%s|%s|%s" % (getattr(autorisation, "preflight_id", "") or "", tel, texte or "")
    return "visum-" + hashlib.sha256(graine.encode("utf-8")).hexdigest()[:24]


def _historique_envoye(data):
    """Vrai si l'état global ou l'historique `states` (clés = états amont) contient Sent/Delivered."""
    if str(data.get("state") or "") in ("Sent", "Delivered"):
        return True
    etats = data.get("states")
    if isinstance(etats, dict):
        valeurs = list(etats.keys()) + list(etats.values())
    elif isinstance(etats, (list, tuple, set)):
        valeurs = list(etats)
    elif isinstance(etats, str):
        valeurs = [etats]
    else:
        return False
    for valeur in valeurs:
        if isinstance(valeur, dict):
            if str(valeur.get("state") or "") in ("Sent", "Delivered"):
                return True
        elif str(valeur) in ("Sent", "Delivered"):
            return True
    return False


def _echec_certain(data):
    """Échec certain seulement si `recipients` est une liste non vide de dicts tous `Failed`,
    sans Sent/Delivered ni dans l'historique `states` ni dans l'état global."""
    if not isinstance(data, dict):
        return False
    destinataires = data.get("recipients")
    if not isinstance(destinataires, list) or not destinataires:
        return False
    if not all(isinstance(r, dict) for r in destinataires):
        return False
    if not all(str(r.get("state") or "") == "Failed" for r in destinataires):
        return False
    return not _historique_envoye(data)


def _etat_echec(data):
    """Alias historique : échec certain au sens strict (`_echec_certain`)."""
    return _echec_certain(data)


def _lever_si_echec(data):
    """Classe un état rendu après POST : certain au sens strict seulement, sinon incertain dès que l'état global dit Failed."""
    if _echec_certain(data):
        raise ErreurConnecteur("SMS Gateway message failed (state Failed): not retried")
    if isinstance(data, dict) and str(data.get("state") or "") == "Failed":
        raise ErreurEnvoiIncertain("SMS Gateway message state unreadable (state Failed): not retried")


def _envoyer_vers(tel, texte, autorisation, opener=None):
    """UN SEUL `POST /messages` gardé, puis relecture d'état si un id est renvoyé. Ne rejoue jamais."""
    if texte is None or str(texte).strip() == "":
        raise ErreurConnecteur("empty SMS text")
    p = auth.parametres()
    refus = refus_envoi()
    if refus:
        raise ErreurConnecteur(refus)
    det_id = _id_deterministe(autorisation, tel, str(texte))
    corps = {
        "id": det_id,
        "textMessage": {"text": str(texte)},
        "phoneNumbers": [tel],
        "withDeliveryReport": True,
    }
    http, data = _requete("POST", p, "/messages", corps=corps, ecriture=True, opener=opener)
    _lever_si_echec(data)
    msg_id = str((data or {}).get("id") or "").strip() if isinstance(data, dict) else ""
    verifie = False
    if msg_id:
        try:
            _http2, data2 = _requete("GET", p, "/messages/" + urllib.parse.quote(msg_id, safe=""),
                                     opener=opener)
        except ErreurEnvoiIncertain:
            raise
        except ErreurConnecteur as e:
            raise ErreurEnvoiIncertain(
                "SMS Gateway send verification unreadable (%s)" % type(e).__name__) from e
        if not isinstance(data2, dict):
            raise ErreurEnvoiIncertain("SMS Gateway send verification unreadable (reply)")
        verifie = True
        _lever_si_echec(data2)
    _stats["envois"] += 1
    membre = analyse.membre_depuis_telephone(tel)
    return {
        "chat_id": PREFIXE + ":" + tel,
        "ref_message": PREFIXE + ":" + (msg_id or det_id),
        "http": http,
        "membres": [membre] if membre else [],
        "verifie": verifie,
    }


def envoyer_chat(ref=None, texte=None, html=False, *, autorisation=None, images=None, opener=None):  # noqa: ARG002
    """Envoie un SMS sur un canal existant (`sms:+…`) : autorisation scellée exigée, un seul POST."""
    base.exiger_autorisation(autorisation, "message", ref)
    if images:
        raise _refus_non_pris_en_charge()
    tel = _telephone_cible(ref)
    if not tel:
        raise _cible_invalide(ref)
    res = _envoyer_vers(tel, texte, autorisation, opener=opener)
    return {"ref_message": res["ref_message"], "http": res["http"],
            "chat_id": res["chat_id"], "membres": res["membres"]}


def envoyer_nouveau_chat(ref_pseudo=None, cible=None, texte=None, html=False, *, autorisation=None,
                         images=None, opener=None):  # noqa: ARG002
    """Premier SMS vers une cible (`chat.cible_messagerie`) : autorisation sur le canal pseudo exigée."""
    base.exiger_autorisation(autorisation, "message", ref_pseudo)
    if images:
        raise _refus_non_pris_en_charge()
    tel = _telephone_cible(cible)
    if not tel:
        raise _cible_invalide(cible)
    return _envoyer_vers(tel, texte, autorisation, opener=opener)


def appels_prevus(cible=None):
    """Appels que `--dry-run` montre sans les faire : un seul `POST /messages`."""
    tel = _telephone_cible(cible)
    libelle = i18n.t("msg.sms_gateway.call_send", cible=tel or repr(cible))
    appel = {"methode": "POST", "chemin": "/messages", "role": libelle}
    if tel:
        appel["cible"] = tel
        appel["corps"] = {"textMessage": {"text": "..."}, "phoneNumbers": [tel],
                          "withDeliveryReport": True}
    return [appel]
