"""Pure analysis of GOWA (go-whatsapp-web-multidevice) payloads: zero network, zero database.

Schemas follow the upstream OpenAPI (`Chat`, `ChatMessage`, `ChatMessagesResponse`,
`GroupParticipantItem`, `DeviceStatusResponse`, `SendResponse`):
- a message id becomes `ref_message = "wa:<id>"`;
- a chat JID becomes `ref_externe` / `canal_ref = "wa:<jid>"`, type `chat_groupe` for
  `@g.us`, otherwise `chat_1a1`; `status@broadcast` and `@newsletter` chats are ignored;
- device suffixes (`336…:4@s.whatsapp.net`) are stripped before any attribution;
- a phone number is derived ONLY from an `@s.whatsapp.net` JID or from a phone field the
  API explicitly provides. An `@lid` JID without such a field stays an opaque
  `wa:<id>@lid` identity: the display name (`sender_display_name` / push name) is a label,
  never an identity link.
"""
import json
import mimetypes
import os
import re
import posixpath
from datetime import datetime, timezone

from ..base import CORPS_MAX
from ...noyau import telephone as telephone_mod

PREFIXE = "wa"
_RE_CONTROLE = re.compile(r"[\x00-\x1f\x7f]+")
_TYPES_MEDIA = {
    "image": "image/jpeg",
    "video": "video/mp4",
    "audio": "audio/ogg",
    "document": "application/octet-stream",
    "sticker": "image/webp",
}


# ------------------------------------------------------------------ JIDs

def normaliser_jid(brut):
    """Bare JID without device suffix: `336…:4@s.whatsapp.net` -> `336…@s.whatsapp.net` (pure).

    Accepts a raw JID, a `wa:<jid>` messaging id, or None. Returns "" when empty.
    """
    s = str(brut or "").strip()
    if s.startswith(PREFIXE + ":"):
        s = s[len(PREFIXE) + 1:]
    s = s.strip()
    if "@" not in s:
        return s.split(":", 1)[0].strip()
    local, _, domaine = s.partition("@")
    local = local.split(":", 1)[0].strip()
    domaine = domaine.strip().lower()
    if not local or not domaine:
        return ""
    return "%s@%s" % (local, domaine)


def domaine_jid(jid_nu):
    return jid_nu.rsplit("@", 1)[1] if "@" in jid_nu else ""


def est_ignore(jid_nu):
    """True for chats that are never collected: status broadcast and newsletters (pure)."""
    return jid_nu == "status@broadcast" or domaine_jid(jid_nu) == "newsletter"


def type_chat(jid_nu):
    return "chat_groupe" if domaine_jid(jid_nu) == "g.us" else "chat_1a1"


def telephone_depuis_jid(jid_nu):
    """E.164 number ONLY from an `@s.whatsapp.net` JID; None otherwise (pure)."""
    if domaine_jid(jid_nu) != "s.whatsapp.net":
        return None
    local = jid_nu.split("@", 1)[0]
    if not local.isdigit():
        return None
    return telephone_mod.essayer("+" + local)


def telephone_explicite(valeur):
    """E.164 number from a phone field the API explicitly provides; None otherwise (pure)."""
    if valeur is None:
        return None
    s = str(valeur).strip()
    if not s:
        return None
    if s.startswith("+") or s.startswith("00"):
        return telephone_mod.essayer(s)
    chiffres = re.sub(r"\D", "", s)
    if not (8 <= len(chiffres) <= 15):
        return None
    return telephone_mod.essayer("+" + chiffres)


def messagerie_id(jid_nu):
    return (PREFIXE + ":" + jid_nu) if jid_nu else None


def membre_depuis_jid(brut, nom=None, telephone_explicite_val=None):
    """Neutral member from a JID (plus an explicitly provided phone field); pure."""
    jid_nu = normaliser_jid(brut)
    tel = telephone_explicite(telephone_explicite_val) or telephone_depuis_jid(jid_nu)
    local = jid_nu.split("@", 1)[0] if jid_nu else ""
    return {
        "nom": (str(nom).strip() if nom and str(nom).strip() else local or jid_nu or None),
        "mail": None,
        "compte_id": None,
        "telephone": tel,
        "messagerie_id": messagerie_id(jid_nu),
    }


def membre_depuis_participant(item):
    """`GroupParticipantItem` -> neutral member (pure). `phone_number` is explicit phone
    digits (empty when only `@lid` is known): it is the only phone source besides the JID."""
    item = item or {}
    jid_nu = normaliser_jid(item.get("jid") or item.get("lid"))
    tel = telephone_explicite(item.get("phone_number")) or telephone_depuis_jid(jid_nu)
    local = jid_nu.split("@", 1)[0] if jid_nu else ""
    return {
        "nom": (str(item.get("display_name") or "").strip() or local or None),
        "mail": None,
        "compte_id": None,
        "telephone": tel,
        "messagerie_id": messagerie_id(jid_nu),
    }


# ------------------------------------------------------------------ instants

def instant_iso(valeur):
    """Any GOWA timestamp (ISO string, epoch seconds/ms, numeric string) -> UTC `…Z`; None if unreadable (pure)."""
    if valeur is None or valeur == "":
        return None
    if isinstance(valeur, bool):
        return None
    if isinstance(valeur, (int, float)):
        secondes = float(valeur) / 1000.0 if float(valeur) > 1e11 else float(valeur)
        try:
            return datetime.fromtimestamp(secondes, tz=timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
        except (OverflowError, OSError, ValueError):
            return None
    s = str(valeur).strip()
    if not s:
        return None
    if s.isdigit():
        return instant_iso(int(s))
    try:
        dt = datetime.fromisoformat(s.replace("Z", "+00:00") if s.endswith("Z") else s)
    except ValueError:
        return None
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


# ------------------------------------------------------------------ réponses GOWA

def extraire_resultats(reponse):
    """`(data, pagination)` from a GOWA list response (pure).

    Tolerates the v10 `{results: {data, pagination}}` shape, a bare `results` list,
    and a top-level `data` list (older shapes). `pagination` is None when absent.
    """
    if isinstance(reponse, list):
        return list(reponse), None
    if not isinstance(reponse, dict):
        return [], None
    res = reponse.get("results")
    if isinstance(res, dict):
        data = res.get("data")
        if isinstance(data, list):
            pag = res.get("pagination")
            return list(data), pag if isinstance(pag, dict) else None
        return [], res if isinstance(res.get("pagination"), dict) else None
    if isinstance(res, list):
        return list(res), None
    data = reponse.get("data")
    if isinstance(data, list):
        pag = reponse.get("pagination")
        return list(data), pag if isinstance(pag, dict) else None
    return [], None


def resultats_objet(reponse):
    """The `results` object of a GOWA reply as a dict ({} when absent); pure."""
    if isinstance(reponse, dict):
        res = reponse.get("results")
        if isinstance(res, dict):
            return res
        if isinstance(reponse.get("message_id"), str) or isinstance(reponse.get("pair_code"), str):
            return reponse
    return {}


# ------------------------------------------------------------------ pièces

def _nom_sur(nom):
    propre = str(nom or "").replace("\x00", "").replace("\\", "/")
    propre = os.path.basename(propre)
    propre = _RE_CONTROLE.sub("_", propre).strip().lstrip(".")
    return propre or "attachment"


def type_mime(media_type, nom):
    deviné = mimetypes.guess_type(nom or "")[0] if nom else None
    if deviné:
        return deviné
    return _TYPES_MEDIA.get(str(media_type or "").strip().lower(), "application/octet-stream")


def _piece_depuis(brut, chat_jid_nu, ref_id):
    media_type = str(brut.get("media_type") or "").strip().lower() or None
    media = brut.get("media") if isinstance(brut.get("media"), dict) else {}
    fichier = brut.get("filename") or media.get("filename")
    taille_b = brut.get("file_length", media.get("file_length", media.get("size")))
    if not media_type and not fichier and taille_b in (None, "", 0):
        return None
    try:
        taille = int(taille_b)
    except (TypeError, ValueError):
        taille = 0
    if taille < 0:
        taille = 0
    nom = _nom_sur(fichier) if fichier else _nom_sur("%s-%s" % (media_type or "media", ref_id))
    return {
        # the download endpoint needs BOTH the chat JID and the message id
        "id": "%s::%s" % (chat_jid_nu, ref_id),
        "nom": nom,
        "type": type_mime(media_type, nom if fichier else None),
        "taille": taille,
    }


def chemin_sur(chemin):
    """Safe relative server file path from a download reply, or ValueError (pure).

    Rejects absolute paths, drive paths, NUL/control characters and any `..` escape:
    a `file_path` is only ever used to derive a same-host file URL, never read locally.
    """
    s = str(chemin or "")
    if not s or "\x00" in s or _RE_CONTROLE.search(s):
        raise ValueError("unsafe file path")
    s = s.replace("\\", "/")
    if s.startswith("/") or re.match(r"^[A-Za-z]:", s):
        raise ValueError("unsafe file path")
    normalise = posixpath.normpath(s)
    if normalise in (".", "..") or normalise.startswith("../") or "/../" in ("/" + normalise + "/"):
        raise ValueError("unsafe file path")
    return normalise


# ------------------------------------------------------------------ messages et canaux

def _champ(brut, *noms):
    for n in noms:
        v = brut.get(n)
        if v is not None and v != "":
            return v
    return None


def _repond_a(brut):
    direct = _champ(brut, "replied_to_id", "reply_to_id", "quoted_message_id")
    if direct:
        return PREFIXE + ":" + str(direct).strip().removeprefix("wa:")
    meta = brut.get("context_metadata")
    if isinstance(meta, str) and meta.strip():
        try:
            obj = json.loads(meta)
        except ValueError:
            obj = None
        if isinstance(obj, dict):
            rid = obj.get("replied_to_id") or obj.get("reply_to_id")
            if rid:
                return PREFIXE + ":" + str(rid).strip().removeprefix("wa:")
    elif isinstance(meta, dict):
        rid = meta.get("replied_to_id") or meta.get("reply_to_id")
        if rid:
            return PREFIXE + ":" + str(rid).strip().removeprefix("wa:")
    return None


def apercu_chat(brut):
    """Latest message timestamp of a GOWA `Chat` dict as UTC `…Z`, or None when absent/unreadable (pure)."""
    if not isinstance(brut, dict):
        return None
    return instant_iso(_champ(brut, "last_message_time", "last_message_timestamp", "updated_at", "timestamp"))


def horodatage_message(brut):
    """Timestamp of a GOWA `ChatMessage` dict as UTC `…Z`, or None when absent/unreadable (pure)."""
    if not isinstance(brut, dict):
        return None
    return instant_iso(_champ(brut, "timestamp", "created_at", "time", "date"))


def analyser_message(brut, chat_jid=None):
    """One `ChatMessage` -> neutral `Message` dict (`base.py`), or None when ignored/unusable (pure)."""
    if not isinstance(brut, dict):
        return None
    id_brut = _champ(brut, "id", "message_id")
    if id_brut is None or not str(id_brut).strip():
        return None
    id_brut = str(id_brut).strip()
    chat_nu = normaliser_jid(chat_jid or _champ(brut, "chat_jid", "chatJid", "jid"))
    if not chat_nu or est_ignore(chat_nu):
        return None
    if str(brut.get("media_type") or "").strip().lower() == "call":
        return None  # a stored call log is not a collected message
    exp_nu = normaliser_jid(_champ(brut, "sender_jid", "senderJid", "sender", "from_jid", "auteur_jid"))
    if exp_nu == "status@broadcast":
        return None
    recu = horodatage_message(brut)
    if recu is None:
        return None
    de_titulaire = bool(_champ(brut, "is_from_me", "from_me", "isFromMe"))
    tel = telephone_explicite(_champ(brut, "sender_phone", "phone_number", "sender_phone_number")) \
        or telephone_depuis_jid(exp_nu)
    nom = str(_champ(brut, "sender_display_name", "senderDisplayName", "pushname", "sender_name") or "").strip()
    if not nom:
        nom = exp_nu.split("@", 1)[0] if exp_nu else ""
    corps = str(_champ(brut, "content", "message", "text", "body") or "")
    piece = _piece_depuis(brut, chat_nu, id_brut)
    pieces = [piece] if piece else []
    ref = PREFIXE + ":" + id_brut
    return {
        "canal_ref": PREFIXE + ":" + chat_nu,
        "ref_message": ref,
        "ref_conversation": PREFIXE + ":" + chat_nu,
        "internet_message_id": None,
        "auteur_nom": nom,
        "auteur_mail": None,
        "auteur_compte_id": None,
        "auteur_telephone": tel,
        "auteur_messagerie_id": messagerie_id(exp_nu),
        "de_titulaire": de_titulaire,
        "recu_le": recu,
        "objet": None,
        "corps_texte": corps[:CORPS_MAX],
        "a_pieces": bool(pieces),
        "pieces": pieces,
        "images": [],
        "repond_a_ref": _repond_a(brut),
        "mentionne_titulaire": None,
    }


def membres_depuis_messages(messages, chat_jid_nu):
    """Unique authors of normalized messages as members (pure, display names only as labels)."""
    vus, out = set(), []
    for m in messages or ():
        mid = m.get("auteur_messagerie_id")
        cle = mid or m.get("auteur_telephone")
        if cle and cle in vus:
            continue
        if cle:
            vus.add(cle)
        out.append({
            "nom": m.get("auteur_nom") or None,
            "mail": None,
            "compte_id": None,
            "telephone": m.get("auteur_telephone"),
            "messagerie_id": mid,
        })
    return out


def analyser_chat(brut, messages=()):
    """One `Chat` -> neutral `Canal` dict, or None when ignored/unusable (pure)."""
    if not isinstance(brut, dict):
        return None
    jid_nu = normaliser_jid(_champ(brut, "jid", "chat_jid", "id"))
    if not jid_nu or est_ignore(jid_nu):
        return None
    titre = str(_champ(brut, "name", "display_name", "title") or "").strip()
    membres = membres_depuis_messages(messages, jid_nu)
    if type_chat(jid_nu) == "chat_1a1":
        # the counterpart is the chat itself; the owner (when it is the owner) is already an author
        contrepartie = membre_depuis_jid(jid_nu, nom=titre or None)
        if contrepartie["messagerie_id"] not in {m.get("messagerie_id") for m in membres}:
            membres.append(contrepartie)
    if not titre:
        for m in membres:
            if m.get("messagerie_id") == PREFIXE + ":" + jid_nu and m.get("nom"):
                titre = m["nom"]
                break
    return {
        "ref": PREFIXE + ":" + jid_nu,
        "type": type_chat(jid_nu),
        "titre": titre or jid_nu.split("@", 1)[0],
        "membres": membres,
    }
