"""Analyse pure des messages de la passerelle SMS (`smsgateway.IncomingMessage`, zéro réseau, zéro base).

Formes amont (OpenAPI `capcom6/android-sms-gateway`) :
- `IncomingMessage` : `id`, `type` (SMS | DATA_SMS | MMS | MMS_DOWNLOADED), `sender`, `recipient`,
  `contentPreview`, `createdAt`, `isEncrypted`, `simNumber`, `attachments` (`InboxAttachment` :
  `partId`, `contentType`, `name`, `size`) ;
- `MmsDownloadedAttachment` : `partId`, `contentType`, `name`, `data` (base64), `size`.
"""
import re
from datetime import datetime, timezone

from ..base import CORPS_MAX
from ...noyau import telephone

PREFIXE = "sms"


def normaliser_date(valeur):
    """Date amont (ISO, avec décalage, ou époque en secondes/millisecondes) -> UTC ISO `...Z` ; "" si illisible."""
    if valeur is None or valeur == "":
        return ""
    if isinstance(valeur, (int, float)) and not isinstance(valeur, bool):
        secondes = float(valeur) / 1000.0 if abs(float(valeur)) >= 1e12 else float(valeur)
        try:
            return datetime.fromtimestamp(secondes, tz=timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
        except (OverflowError, OSError, ValueError):
            return ""
    texte = str(valeur).strip()
    if not texte:
        return ""
    if re.fullmatch(r"-?\d+(\.\d+)?", texte):
        return normaliser_date(float(texte))
    propre = texte[:-1] + "+00:00" if texte.endswith(("Z", "z")) else texte
    try:
        dt = datetime.fromisoformat(propre)
    except ValueError:
        return ""
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def telephone_emetteur(brut):
    """Numéro E.164 de l'expéditeur, ou None si non normalisable (numéro court, alphanumérique…). Pur."""
    return telephone.essayer(brut) if brut else None


def _sans_prefixe(ref):
    s = str(ref or "").strip()
    return s[len(PREFIXE) + 1:] if s.lower().startswith(PREFIXE + ":") else s


def canal_ref_pour(brut_ou_telephone):
    """Référence de canal `sms:<E.164>` ; pour un expéditeur non normalisable, `sms:<expéditeur brut>`."""
    tel = telephone_emetteur(brut_ou_telephone)
    if tel:
        return PREFIXE + ":" + tel
    brut = str(brut_ou_telephone or "").strip()
    return PREFIXE + ":" + _sans_prefixe(brut) if brut else PREFIXE + ":"


def ref_message_pour(message_id):
    """Référence de message `sms:<id amont>`."""
    mid = _sans_prefixe(str(message_id or "").strip())
    return PREFIXE + ":" + mid if mid else PREFIXE + ":"


def membre_depuis_telephone(tel):
    """Membre d'un canal 1-à-1 : l'autre personne seule, par numéro E.164 (jamais par le nom)."""
    numero = telephone_emetteur(tel)
    if not numero:
        return None
    return {"nom": numero, "mail": None, "compte_id": None,
            "telephone": numero, "messagerie_id": PREFIXE + ":" + numero}


def pieces_depuis_message(brut):
    """Pièces MMS : `id` portant `<id amont>::<partId>` (pour `telecharger_piece`), `nom`, `type`, `taille`."""
    msg_id = _sans_prefixe(str((brut or {}).get("id") or "").strip())
    pieces = []
    for att in (brut or {}).get("attachments") or []:
        if not isinstance(att, dict):
            continue
        part_id = att.get("partId")
        if part_id is None or str(part_id).strip() == "":
            continue
        try:
            taille = int(att.get("size") or 0)
        except (TypeError, ValueError):
            taille = 0
        nom = str(att.get("name") or "").strip() or "piece-%s" % part_id
        pieces.append({
            "id": "%s::%s" % (msg_id, part_id),
            "nom": nom,
            "type": str(att.get("contentType") or "application/octet-stream").strip() or "application/octet-stream",
            "taille": taille,
        })
    return pieces


def analyser_message(brut):
    """Normalise un `IncomingMessage` amont au format `Message` de `connecteurs/base.py` (pur).

    `de_titulaire` est toujours faux : `/inbox` ne rend que des messages reçus. Un expéditeur non
    normalisable garde son message, sans téléphone ni messagerie_id (aucune personne par le nom).
    """
    brut = brut if isinstance(brut, dict) else {}
    msg_id = _sans_prefixe(str(brut.get("id") or "").strip())
    sender = str(brut.get("sender") or "").strip()
    tel = telephone_emetteur(sender)
    canal_ref = canal_ref_pour(sender) if sender else (PREFIXE + ":" + msg_id)
    corps = str(brut.get("contentPreview") or "")[:CORPS_MAX]
    pieces = pieces_depuis_message(brut)
    return {
        "canal_ref": canal_ref,
        "ref_message": ref_message_pour(msg_id),
        "ref_conversation": canal_ref,
        "internet_message_id": None,
        "auteur_nom": sender,
        "auteur_mail": None,
        "auteur_compte_id": None,
        "auteur_telephone": tel,
        "auteur_messagerie_id": (PREFIXE + ":" + tel) if tel else None,
        "de_titulaire": False,
        "recu_le": normaliser_date(brut.get("createdAt")),
        "objet": "",
        "corps_texte": corps,
        "a_pieces": bool(pieces),
        "pieces": pieces,
        "repond_a_ref": None,
    }


# Alias lisibles aux points d'appel.
analyser_incoming = analyser_message
message_normalise = analyser_message
normaliser_message = analyser_message


def canal_depuis_message(brut):
    """Canal `chat_1a1` d'un message amont brut (pur) : référence `sms:<E.164>`, membre = l'autre seul."""
    msg = analyser_message(brut)
    return canal_de(msg)


def canal_de(message):
    """Canal `chat_1a1` d'un message normalisé (pur) : aucun membre si l'expéditeur n'est pas normalisable."""
    tel = message.get("auteur_telephone")
    membre = membre_depuis_telephone(tel) if tel else None
    titre = tel or str(message.get("auteur_nom") or "").strip() or message.get("canal_ref") or ""
    return {
        "ref": message["canal_ref"],
        "ref_externe": message["canal_ref"],
        "type": "chat_1a1",
        "titre": titre,
        "membres": [membre] if membre else [],
    }
