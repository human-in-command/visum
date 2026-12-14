"""Pure analysis of `visum-gmessages-bridge` REST payloads: zero network, zero database.

Schemas follow the bridge REST contract (`GET /status`, `GET /chats`,
`GET /chats/{id}/participants`, `GET /chats/{id}/messages`, `POST /send`):
- conversation IDs become `ref_externe` / `canal_ref = "gm:<id>"`;
- message IDs become `ref_message = "gm:<id>"`;
- phone identities are derived ONLY from phone-like numbers (never from `name` or
  `sender_name`, and never from short codes, alphanumeric senders, bots, or emails);
- tombstones (`is_tombstone` / `direction == "system"`) and deleted messages
  (`is_deleted` / `direction == "deleted"`) are skipped;
- read/unread state (`lu` on messages, `non_lu` on channels) and messages sent from
  the phone (`is_from_me` / `direction == "outgoing"` -> `de_titulaire = True`) are
  preserved faithfully without ever mutating remote state.
"""
import mimetypes
import os
import re
from datetime import datetime, timezone

from ..base import CORPS_MAX
from ...noyau import telephone as telephone_mod

PREFIXE = "gm"
_RE_CONTROLE = re.compile(r"[\x00-\x1f\x7f]+")
_STATUTS_CHAT_IGNORES = frozenset({"deleted", "spam", "blocked", "trash"})
_TYPES_NON_TELEPHONE = frozenset({
    "email",
    "bot",
    "alpha_short_no_country",
    "alpha_short_with_country",
    "phone_short_no_country",
    "phone_short_with_country",
})
_STATUTS_MESSAGE_LUS = frozenset({"INCOMING_DISPLAYED"})


# ------------------------------------------------------------------ identifiers & phones

def sans_prefixe(ref):
    """Strip the `gm:` prefix when present (pure)."""
    s = str(ref or "").strip()
    if s.lower().startswith(PREFIXE + ":"):
        return s[len(PREFIXE) + 1:].strip()
    return s


def canal_ref(conversation_id):
    """Channel ref `gm:<conversation_id>`, or "" when empty (pure)."""
    cid = sans_prefixe(conversation_id)
    return (PREFIXE + ":" + cid) if cid else ""


def ref_message(message_id):
    """Message ref `gm:<message_id>`, or "" when empty (pure)."""
    mid = sans_prefixe(message_id)
    return (PREFIXE + ":" + mid) if mid else ""


def messagerie_id_telephone(tel_e164):
    """Messaging identity `gm:<E.164>` from an already-normalized E.164 phone, else None (pure)."""
    tel = telephone_mod.essayer(tel_e164) if tel_e164 else None
    return (PREFIXE + ":" + tel) if tel else None


def est_chat_ignore(brut):
    """True for deleted, spam, blocked or trash conversations (pure)."""
    statut = str((brut or {}).get("status") or "").strip().lower()
    return statut in _STATUTS_CHAT_IGNORES


def est_type_telephone(identifier_type):
    """True when `identifier_type` can hold a normalizable E.164 phone number (pure)."""
    t = str(identifier_type or "").strip().lower()
    if not t:
        return True
    if t in _TYPES_NON_TELEPHONE:
        return False
    if t.startswith("alpha_") or t.startswith("phone_short"):
        return False
    return True


def telephone_participant(number, formatted_number=None, identifier_type=None):
    """E.164 phone derived ONLY from phone-like number fields (never from display names); pure."""
    if not est_type_telephone(identifier_type):
        return None
    for candidat in (number, formatted_number):
        if candidat is None:
            continue
        s = str(candidat).strip()
        if not s:
            continue
        tel = telephone_mod.essayer(s)
        if tel:
            return tel
    return None


# ------------------------------------------------------------------ timestamps

def instant_iso(valeur, fallback_us=None):
    """Bridge RFC3339 string or microsecond epoch -> UTC `...Z`; None if unreadable (pure)."""
    if valeur is not None and valeur != "" and not isinstance(valeur, bool):
        if isinstance(valeur, (int, float)):
            v = float(valeur)
            if abs(v) >= 1e14:
                secondes = v / 1_000_000.0
            elif abs(v) >= 1e11:
                secondes = v / 1_000.0
            else:
                secondes = v
            try:
                return datetime.fromtimestamp(secondes, tz=timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
            except (OverflowError, OSError, ValueError):
                pass
        else:
            s = str(valeur).strip()
            if s:
                if re.fullmatch(r"-?\d+", s):
                    return instant_iso(int(s))
                propre = s[:-1] + "+00:00" if s.endswith(("Z", "z")) else s
                try:
                    dt = datetime.fromisoformat(propre)
                    if dt.tzinfo is None:
                        dt = dt.replace(tzinfo=timezone.utc)
                    return dt.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
                except ValueError:
                    pass
    if fallback_us is not None and not isinstance(fallback_us, bool):
        try:
            us = int(fallback_us)
        except (TypeError, ValueError):
            return None
        if us > 0:
            try:
                return datetime.fromtimestamp(us / 1_000_000.0, tz=timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
            except (OverflowError, OSError, ValueError):
                return None
    return None


# ------------------------------------------------------------------ bridge envelopes

def extraire_resultats(reponse):
    """`(data, pagination)` from a bridge list response (pure). `pagination` is None when absent."""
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
        return [], res.get("pagination") if isinstance(res.get("pagination"), dict) else None
    if isinstance(res, list):
        return list(res), None
    data = reponse.get("data")
    if isinstance(data, list):
        pag = reponse.get("pagination")
        return list(data), pag if isinstance(pag, dict) else None
    return [], None


def resultats_objet(reponse):
    """The `results` object of a bridge reply as a dict ({} when absent); pure."""
    if isinstance(reponse, dict):
        res = reponse.get("results")
        if isinstance(res, dict):
            return res
    return {}


# ------------------------------------------------------------------ participants & members

def analyser_participant(item):
    """Bridge `Participant` dict -> neutral member dict (pure; display name is only a label)."""
    item = item if isinstance(item, dict) else {}
    tel = telephone_participant(
        item.get("number"), item.get("formatted_number"), item.get("identifier_type"))
    nom = (str(item.get("name") or "").strip()
           or str(item.get("first_name") or "").strip()
           or tel
           or str(item.get("formatted_number") or item.get("number") or "").strip()
           or None)
    return {
        "nom": nom,
        "mail": None,
        "compte_id": None,
        "telephone": tel,
        "messagerie_id": messagerie_id_telephone(tel),
    }


def telephones_titulaire_chat(brut):
    """E.164 phone numbers of `is_me: true` participants of a chat payload (pure)."""
    out = []
    for p in (brut or {}).get("participants") or ():
        if not isinstance(p, dict) or not p.get("is_me"):
            continue
        tel = telephone_participant(p.get("number"), p.get("formatted_number"), p.get("identifier_type"))
        if tel and tel not in out:
            out.append(tel)
    return out


def _ids_titulaire_chat(chat):
    """Participant IDs marked `is_me: true` on a chat payload (pure)."""
    ids = set()
    for p in (chat or {}).get("participants") or ():
        if isinstance(p, dict) and p.get("is_me") and str(p.get("id") or "").strip():
            ids.add(str(p["id"]).strip())
    return ids


# ------------------------------------------------------------------ attachments

def _nom_sur(nom, fallback="attachment"):
    propre = str(nom or "").replace("\x00", "").replace("\\", "/")
    propre = os.path.basename(propre)
    propre = _RE_CONTROLE.sub("_", propre).strip().lstrip(".")
    if propre in ("", ".", ".."):
        return fallback
    return propre


_RE_CONTENT_DISPOSITION = re.compile(r'filename\s*=\s*(?:"([^"\\]*(?:\\.[^"\\]*)*)"|([^;\s]+))', re.I)


def nom_depuis_entetes(entetes):
    """Extract sanitized filename from `X-Attachment-Filename` or `Content-Disposition` (pure).

    Returns "" when neither header carries a usable filename.
    """
    if not isinstance(entetes, dict):
        return ""
    bas = {str(k).lower(): str(v) for k, v in entetes.items() if v is not None}
    brut = (bas.get("x-attachment-filename") or "").strip()
    if not brut:
        disp = bas.get("content-disposition") or ""
        m = _RE_CONTENT_DISPOSITION.search(disp)
        if m:
            brut = (m.group(1) if m.group(1) is not None else m.group(2) or "").replace('\\"', '"').strip()
    if not brut:
        return ""
    nom = _nom_sur(brut, fallback="")
    return nom


def extension_depuis_entetes(entetes):
    """Best-effort `.ext` from `Content-Type` header when no filename was provided (pure)."""
    if not isinstance(entetes, dict):
        return ""
    bas = {str(k).lower(): str(v) for k, v in entetes.items() if v is not None}
    ct = (bas.get("content-type") or "").split(";", 1)[0].strip().lower()
    if not ct or ct == "application/octet-stream":
        return ""
    return mimetypes.guess_extension(ct) or ""


def pieces_depuis_message(brut, conv_id, msg_id):
    """Normalize `attachments[]` -> neutral piece dicts with `id = "<conv>::<msg>::<part>"` (pure)."""
    pieces = []
    for att in (brut or {}).get("attachments") or ():
        if not isinstance(att, dict):
            continue
        part_id = str(att.get("id") or "").strip()
        if not part_id:
            continue
        try:
            taille = max(0, int(att.get("size") or 0))
        except (TypeError, ValueError):
            taille = 0
        nom = _nom_sur(att.get("filename"), fallback="attachment-%s" % _nom_sur(part_id, "part"))
        mime = str(att.get("mime_type") or "").strip()
        if not mime:
            mime = mimetypes.guess_type(nom)[0] or "application/octet-stream"
        pieces.append({
            "id": "%s::%s::%s" % (conv_id, msg_id, part_id),
            "nom": nom,
            "type": mime,
            "taille": taille,
        })
    return pieces


# ------------------------------------------------------------------ read/unread & messages

def est_message_lu(brut, recu_le, de_titulaire, chat=None):
    """Read state (`True` | `False` | `None`) reported by Google Messages without mutating source (pure).

    - Outgoing messages (`de_titulaire`) are always read (`True`).
    - When parent `chat` carries `unread == False`, the phone authoritatively reports the
      conversation as read (`True`).
    - When `chat.unread == True`, `marked_unread_timestamp` marks the latest / post-mark
      messages unread (`False`); otherwise `INCOMING_DISPLAYED` means read (`True`) and
      other `INCOMING_*` statuses mean unread (`False`).
    - Without `chat` context, falls back to `status` (`INCOMING_DISPLAYED` -> `True`,
      other `INCOMING_*` -> `False`, unknown -> `None`).
    """
    if de_titulaire:
        return True
    statut = str((brut or {}).get("status") or "").strip().upper()
    if isinstance(chat, dict) and "unread" in chat:
        if not bool(chat.get("unread")):
            return True
        marque = instant_iso(chat.get("marked_unread_timestamp"))
        msg_id = str((brut or {}).get("id") or "").strip()
        dernier_id = str(chat.get("last_message_id") or "").strip()
        if marque and ((dernier_id and msg_id == dernier_id) or (recu_le and recu_le >= marque)):
            return False
        return statut in _STATUTS_MESSAGE_LUS
    if statut in _STATUTS_MESSAGE_LUS:
        return True
    if statut.startswith("INCOMING_"):
        return False
    return None


def analyser_message(brut, chat=None, conversation_id=None):
    """One bridge `Message` -> neutral `Message` dict (`base.py`), or None when skipped/unusable (pure)."""
    if not isinstance(brut, dict):
        return None
    if brut.get("is_tombstone") or brut.get("is_deleted"):
        return None
    direction = str(brut.get("direction") or "unknown").strip().lower()
    if direction in ("system", "deleted"):
        return None
    msg_id = sans_prefixe(brut.get("id"))
    if not msg_id:
        return None
    conv_id = sans_prefixe(
        conversation_id
        or brut.get("conversation_id")
        or (chat.get("id") if isinstance(chat, dict) else None))
    if not conv_id:
        return None
    if isinstance(chat, dict) and est_chat_ignore(chat):
        return None
    recu = instant_iso(brut.get("timestamp"), fallback_us=brut.get("timestamp_us"))
    if recu is None:
        return None
    sender_pid = str(brut.get("sender_participant_id") or "").strip()
    de_titulaire = (
        bool(brut.get("is_from_me"))
        or direction == "outgoing"
        or (bool(sender_pid) and sender_pid in _ids_titulaire_chat(chat))
    )
    tel = telephone_participant(
        brut.get("sender_number"),
        brut.get("sender_formatted_number"),
        brut.get("sender_identifier_type"),
    )
    nom = (str(brut.get("sender_name") or "").strip()
           or tel
           or str(brut.get("sender_formatted_number") or brut.get("sender_number") or "").strip())
    objet = str(brut.get("subject") or "").strip() or None
    corps = str(brut.get("text") or "")[:CORPS_MAX]
    pieces = pieces_depuis_message(brut, conv_id, msg_id)
    repond_id = sans_prefixe(brut.get("reply_to_id"))
    cref = canal_ref(conv_id)
    return {
        "canal_ref": cref,
        "ref_message": ref_message(msg_id),
        "ref_conversation": cref,
        "internet_message_id": None,
        "auteur_nom": nom,
        "auteur_mail": None,
        "auteur_compte_id": None,
        "auteur_telephone": tel,
        "auteur_messagerie_id": messagerie_id_telephone(tel),
        "de_titulaire": de_titulaire,
        "recu_le": recu,
        "objet": objet,
        "corps_texte": corps,
        "a_pieces": bool(pieces),
        "pieces": pieces,
        "images": [],
        "repond_a_ref": ref_message(repond_id) if repond_id else None,
        "mentionne_titulaire": None,
        "lu": est_message_lu(brut, recu, de_titulaire, chat=chat),
        "protocole": str(brut.get("protocol") or "unknown").strip().lower() or "unknown",
        "statut_source": str(brut.get("status") or "").strip() or None,
        "tmp_id": str(brut.get("tmp_id") or "").strip() or None,
    }


def _dedup_membres(*groupes):
    vus, out = set(), []
    for groupe in groupes:
        for m in groupe or ():
            if not isinstance(m, dict):
                continue
            cle = m.get("messagerie_id") or m.get("telephone") or m.get("compte_id") or m.get("mail")
            if cle and cle in vus:
                continue
            if not cle and not (m.get("nom") or "").strip():
                continue
            if cle:
                vus.add(cle)
            out.append(m)
    return out


def membres_depuis_messages(messages):
    """Unique normalized authors from collected messages (pure; display names only as labels)."""
    out = []
    for m in messages or ():
        if not m.get("auteur_telephone") and not m.get("auteur_messagerie_id"):
            continue
        out.append({
            "nom": m.get("auteur_nom") or None,
            "mail": None,
            "compte_id": None,
            "telephone": m.get("auteur_telephone"),
            "messagerie_id": m.get("auteur_messagerie_id"),
        })
    return _dedup_membres(out)


def analyser_chat(brut, messages=()):
    """One bridge `Chat` -> neutral `Canal` dict, or None when ignored/unusable (pure)."""
    if not isinstance(brut, dict) or est_chat_ignore(brut):
        return None
    conv_id = sans_prefixe(brut.get("id"))
    if not conv_id:
        return None
    ctype = "chat_groupe" if bool(brut.get("is_group")) else "chat_1a1"
    participants = []
    for item in brut.get("participants") or ():
        if not isinstance(item, dict):
            continue
        if item.get("is_visible") is False and not item.get("is_me"):
            continue
        m = analyser_participant(item)
        if m.get("telephone") or m.get("messagerie_id"):
            participants.append(m)
    membres = _dedup_membres(participants, membres_depuis_messages(messages))
    titre = str(brut.get("name") or "").strip()
    if not titre:
        autres = [analyser_participant(p)["nom"] for p in (brut.get("participants") or ())
                  if isinstance(p, dict) and not p.get("is_me") and analyser_participant(p).get("nom")]
        titre = ", ".join(autres[:3]) or conv_id
    return {
        "ref": canal_ref(conv_id),
        "type": ctype,
        "titre": titre,
        "membres": membres,
        "non_lu": bool(brut.get("unread")),
        "marque_non_lu_le": instant_iso(brut.get("marked_unread_timestamp")),
        "protocole": str(brut.get("protocol") or "unknown").strip().lower() or "unknown",
        "lecture_seule": bool(brut.get("read_only")),
    }
