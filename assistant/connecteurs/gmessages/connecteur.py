"""Google Messages connector via the loopback REST bridge (`connecteurs/base.py` contract).

Reading:
- `GET /chats` (cursor-paginated, bounded), then per active chat `GET /chats/{id}/messages`
  (cursor-paginated, `since` incremental filter, bounded), with per-chat cursors
  (`{"v": 1, "chats": {"gm:<id>": {"ts", "vus", "non_lu", "dernier_id"}}}`).
- Never calls `POST /chats/{id}/read` automatically on reads: read/unread state from the
  phone (`chat.unread`, `msg.status`) and messages sent from the phone (`is_from_me`) are
  faithfully recorded without mutating remote state.
- Historical backfill: `lister_chats_historique`, `page_messages_chat`, `borne_collecte`
  plug directly into `visum collection history` (read-only, resumable, bounded, no wake-ups).

Writing:
- ONE `POST /send` per message (`ecriture=True` through `rest.py`, mandatory
  `Idempotency-Key` derived from the confirmed pre-flight), never replayed.
- Direct sending stays closed unless the owner sets `ENVOI=direct` in the vault.
- `200 OK` with a final `message_id` (and `pending` false) succeeds; `202 Accepted`
  (`pending: true`, `message_id: null`), `5xx`, timeout, or network cut raises
  `ErreurEnvoiIncertain` so Visum locks the send reservation and never double-sends.
- `4xx` responses are certain failures (`401` -> `auth_requise`, `429` -> `limite_debit`).
- Mail, reactions, inline images, and group creation are refused in a classed way.
"""
import hashlib
import re
import urllib.parse
from datetime import datetime, timedelta, timezone

from . import analyse, auth
from .. import base, rest
from ..base import ErreurConnecteur, ErreurEnvoiIncertain
from ... import i18n
from ...noyau import telephone as telephone_mod
from .auth import droits, refus_envoi  # noqa: F401  (contract)

NOM = "gmessages"
LIBELLE = "Google Messages"
PREFIXE = "gm"
CHATS = True
RESEAU_SOCIAL = False
SOCIAL_NETWORK = False
MENTIONS = False
ENVOI_PAR_CANAL = True
TEXTE_BRUT = True
TEXTE_MAX = 4096

connexion = auth.connexion

PAGES_CHATS_MAX = 5
PAGES_CHATS_HISTO = 20
PAGES_MESSAGES_MAX = 3
TAILLE_PAGE = 50
VUS_MAX_PAR_CHAT = 200
# Bridge `POST /send` budget: 30s RPC + 5s echo wait + 3s read-back = 38s; keep client above it.
DELAI_ENVOI = 45

# In-memory caches (never written to disk; cleared by `reinitialiser_cache()` in tests).
_cache_telephones = {}
_cache_chats_histo = {}


def reinitialiser_cache():
    """Clear the in-memory owner SIM phone and history chat metadata caches (tests)."""
    _cache_telephones.clear()
    _cache_chats_histo.clear()


def _enregistrer_telephones_titulaire(url_base, tels):
    if not url_base or not tels:
        return
    entree = _cache_telephones.setdefault(url_base, [])
    for tel in tels:
        if tel and tel not in entree:
            entree.append(tel)


# ------------------------------------------------------------------ owner identity

def moi():
    """Owner identity from settings (no network) + cached SIM numbers from `is_me` participants."""
    raw = auth.lire_env()
    tel_cfg = telephone_mod.essayer(raw.get("GMESSAGES_PHONE", ""))
    url_cle = raw.get("GMESSAGES_URL", "").strip().rstrip("/")
    telephones = []
    for tel in [tel_cfg] + list(_cache_telephones.get(url_cle, ())):
        if tel and tel not in telephones:
            telephones.append(tel)
    premier = telephones[0] if telephones else None
    mids = [analyse.messagerie_id_telephone(t) for t in telephones if analyse.messagerie_id_telephone(t)]
    return {
        "mail": None,
        "adresses": [],
        "compte_id": None,
        "nom": None,
        "telephone": premier,
        "telephones": telephones,
        "messagerie_id": mids[0] if mids else None,
        "messagerie_ids": mids,
    }


def voie_piece(canal_type):
    return "mail"


def id_perime(erreur):
    # A Google Messages ID never expires into another ID: 404 stays a plain connector error.
    return False


def _membre_titulaire():
    info = moi()
    if not info["telephone"] and not info["messagerie_id"]:
        return None
    return {
        "nom": info["nom"],
        "mail": None,
        "compte_id": None,
        "telephone": info["telephone"],
        "messagerie_id": info["messagerie_id"],
    }


def _fusion_membres(*groupes):
    vus, out = {}, []
    for groupe in groupes:
        for m in groupe or ():
            if not isinstance(m, dict):
                continue
            cle = m.get("messagerie_id") or m.get("telephone") or m.get("compte_id") or m.get("mail")
            if cle and cle in vus:
                existant = vus[cle]
                if (analyse.est_nom_numero(existant.get("nom"), tel=existant.get("telephone"))
                        and not analyse.est_nom_numero(m.get("nom"), tel=m.get("telephone"))):
                    existant["nom"] = m["nom"]
                continue
            copie = dict(m)
            if cle:
                vus[cle] = copie
            out.append(copie)
    return out


# ------------------------------------------------------------------ cursor pagination

def _lister_chats_bruts(p, folder="inbox", pages_max=PAGES_CHATS_MAX, opener=None):
    """Fetch bounded cursor-paginated `GET /chats` -> `(chats, tronque)`."""
    bruts = []
    cursor = ""
    curseurs_vus = set()
    tronque = False
    for page in range(pages_max):
        params = {"folder": folder, "limit": TAILLE_PAGE}
        if cursor:
            params["cursor"] = cursor
        _statut, rep = auth.requete("GET", "/chats", p=p, params=params, opener=opener)
        data, pag = analyse.extraire_resultats(rep)
        bruts.extend(x for x in data if isinstance(x, dict))
        if not data:
            break
        has_more = bool(pag.get("has_more")) if isinstance(pag, dict) else False
        suivant = str(pag.get("next_cursor") or "").strip() if isinstance(pag, dict) else ""
        if not has_more or not suivant or suivant in curseurs_vus:
            break
        if page + 1 >= pages_max:
            tronque = True
            break
        curseurs_vus.add(suivant)
        cursor = suivant
    return bruts, tronque


def _messages_bruts(p, conv_id, *, opener=None, pages_max=PAGES_MESSAGES_MAX,
                    taille=TAILLE_PAGE, since=None, arret_avant=None):
    """Fetch bounded cursor-paginated `GET /chats/{id}/messages` (newest first)."""
    bruts = []
    cursor = ""
    curseurs_vus = set()
    limite = min(max(int(taille), 1), 200)
    chemin = "/chats/%s/messages" % urllib.parse.quote(conv_id, safe="")
    for _ in range(pages_max):
        params = {"limit": limite}
        if since:
            params["since"] = since
        if cursor:
            params["cursor"] = cursor
        _statut, rep = auth.requete("GET", chemin, p=p, params=params, opener=opener)
        data, pag = analyse.extraire_resultats(rep)
        page_items = [x for x in data if isinstance(x, dict)]
        bruts.extend(page_items)
        if not page_items:
            break
        if arret_avant:
            dates = [d for d in (analyse.instant_iso(x.get("timestamp"), fallback_us=x.get("timestamp_us"))
                                 for x in page_items) if d]
            if dates and min(dates) < arret_avant:
                break
        has_more = bool(pag.get("has_more")) if isinstance(pag, dict) else False
        suivant = str(pag.get("next_cursor") or "").strip() if isinstance(pag, dict) else ""
        if not has_more or not suivant or suivant in curseurs_vus:
            break
        curseurs_vus.add(suivant)
        cursor = suivant
    return bruts


def _normaliser_messages(bruts, chat=None, conv_id=None):
    out = []
    for b in bruts:
        m = analyse.analyser_message(b, chat=chat, conversation_id=conv_id)
        if m is not None:
            out.append(m)
    out.sort(key=lambda m: (m["recu_le"], m["ref_message"]))
    return out


def _cible_invalide(cible):
    return ErreurConnecteur(i18n.t("msg.gmessages.invalid_target", cible=str(cible)[:80]))


def _conv_id_depuis_ref(ref):
    """Bare conversation ID from `gm:<id>` or `<id>`; rejects E.164 phone pseudo-refs."""
    if isinstance(ref, dict):
        return _conv_id_depuis_ref(ref.get("ref_externe") or ref.get("id"))
    s = analyse.sans_prefixe(ref)
    if not s or s.startswith("+") or "/" in s or "\\" in s or ".." in s:
        return None
    return s


def _telephone_cible(cible):
    """Normalized E.164 phone from a target dict or string (`+33...` / `gm:+33...`); None if invalid."""
    if isinstance(cible, dict):
        for cle in ("telephone", "utilisateur", "ref_externe", "messagerie_id"):
            tel = _telephone_cible(cible.get(cle))
            if tel:
                return tel
        return None
    if cible is None:
        return None
    brut = analyse.sans_prefixe(cible)
    return telephone_mod.essayer(brut) or telephone_mod.essayer(str(cible).strip())


# ------------------------------------------------------------------ collection

def _seuil_chat_inconnu(anciens, lus=()):
    """Since when to keep messages of a newly discovered chat after bootstrap (pure).

    One hour before the latest known cursor timestamp across all chats; if no dated
    cursor exists yet (empty bootstrap), one day before this chat's latest fetched
    message so first recent messages are kept without replaying old history.
    """
    dates = [v.get("ts") for v in (anciens or {}).values() if isinstance(v, dict) and v.get("ts")]
    if dates:
        pivot, decalage = max(dates), timedelta(hours=1)
    elif lus:
        pivot, decalage = max(m["recu_le"] for m in lus), timedelta(days=1)
    else:
        return None
    try:
        dt = datetime.strptime(pivot, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)
    except (TypeError, ValueError):
        return None
    return (dt - decalage).strftime("%Y-%m-%dT%H:%M:%SZ")


def _chat_inchange(brut, ancien, cle_curseur, chats_chauds):
    """True when `GET /chats` proves no new message arrived since the saved cursor (pure)."""
    if not isinstance(ancien, dict) or cle_curseur in chats_chauds:
        return False
    ancien_id = str(ancien.get("dernier_id") or "").strip()
    ancien_ts = str(ancien.get("ts") or "").strip()
    dernier_id = str((brut or {}).get("last_message_id") or "").strip()
    dernier_ts = analyse.instant_iso(
        (brut or {}).get("last_message_timestamp"),
        fallback_us=(brut or {}).get("last_message_timestamp_us"),
    )
    return bool(ancien_id and ancien_ts and dernier_id and dernier_ts
                and dernier_id == ancien_id and dernier_ts == ancien_ts)


def collecter(curseurs, options=None, opener=None):
    """One chats pass: `GET /chats?folder=inbox`, then messages per active/changed chat.

    Chats only: returns empty under `sans_teams` or `seulement_notes`.
    - First pass (no `chats` cursor): bounded read, `sections_initiales = ["chats"]`
      (closed bootstrap, no wake-up).
    - Subsequent passes: fetches new/changed chats since their cursor, skips unchanged
      chats without extra message RPCs, and still reports read/unread transitions via
      `etats_lecture` so Visum knows when the owner read or marked unread on the phone.
    - Partial failure on one chat warns and keeps only that chat's cursor frozen.
    - Never calls `POST /chats/{id}/read`.
    """
    curseurs = dict(curseurs or {})
    options = options or {}
    sortie = {
        "canaux": [], "messages": [], "evenements": [], "reactions": [],
        "etats_lecture": [], "avertissements": [], "curseurs": dict(curseurs, v=1),
        "sections_initiales": [], "sections_en_echec": [], "premiere_passe": False,
    }
    if options.get("sans_teams") or options.get("seulement_notes"):
        return sortie
    p = auth.parametres()
    initiale = not isinstance(curseurs.get("chats"), dict)
    anciens = {}
    if isinstance(curseurs.get("chats"), dict):
        for cle, val in curseurs["chats"].items():
            cid = analyse.sans_prefixe(cle)
            if isinstance(val, dict) and cid:
                anciens[cid] = {
                    "ts": val.get("ts"),
                    "vus": list(val.get("vus") or []),
                    "non_lu": val.get("non_lu") if isinstance(val.get("non_lu"), bool) else None,
                    "dernier_id": str(val.get("dernier_id") or "").strip(),
                }
    nouveaux = {
        analyse.canal_ref(k): {
            "ts": v["ts"],
            "vus": list(v["vus"]),
            "non_lu": v["non_lu"],
            "dernier_id": v["dernier_id"],
        }
        for k, v in anciens.items()
    }
    seuil_inconnu = _seuil_chat_inconnu(anciens)
    chats_chauds = set(options.get("chats_chauds") or ())
    chats_bruts, _tronque = _lister_chats_bruts(p, folder="inbox", pages_max=PAGES_CHATS_MAX, opener=opener)
    canaux, messages, etats_lecture = [], [], []

    for brut in chats_bruts:
        if analyse.est_chat_ignore(brut):
            continue
        conv_id = analyse.sans_prefixe(brut.get("id"))
        if not conv_id:
            continue
        _enregistrer_telephones_titulaire(p["url"], analyse.telephones_titulaire_chat(brut))
        cle_curseur = analyse.canal_ref(conv_id)
        ancien = anciens.get(conv_id)
        non_lu_actuel = bool(brut.get("unread"))
        dernier_id = str(brut.get("last_message_id") or "").strip()
        dernier_ts = analyse.instant_iso(
            brut.get("last_message_timestamp"),
            fallback_us=brut.get("last_message_timestamp_us"),
        )

        etat_lu_change = (
            ancien is not None
            and ancien.get("non_lu") is not None
            and non_lu_actuel != ancien["non_lu"]
        )

        if _chat_inchange(brut, ancien, cle_curseur, chats_chauds):
            if etat_lu_change:
                etats_lecture.append({
                    "canal_ref": cle_curseur,
                    "non_lu": non_lu_actuel,
                    "dernier_message_ref": analyse.ref_message(dernier_id) or None,
                })
            nouveaux[cle_curseur]["non_lu"] = non_lu_actuel
            continue

        revoir_lus = bool(ancien and ancien.get("non_lu") and non_lu_actuel)
        try:
            bruts = _messages_bruts(
                p, conv_id, opener=opener,
                since=(None if revoir_lus else (ancien.get("ts") if ancien and ancien.get("ts") else None)),
                arret_avant=(ancien.get("ts") if revoir_lus and ancien.get("ts") else None),
            )
        except ErreurConnecteur as e:
            sortie["avertissements"].append("gmessages %s : %s" % (conv_id, e))
            continue  # this chat's cursor stays frozen; other chats still collect

        if etat_lu_change:
            etats_lecture.append({
                "canal_ref": cle_curseur,
                "non_lu": non_lu_actuel,
                "dernier_message_ref": analyse.ref_message(dernier_id) or None,
            })

        lus = _normaliser_messages(bruts, chat=brut, conv_id=conv_id)
        if ancien:
            vus_ancien = set(ancien.get("vus") or [])
            ts_ancien = ancien.get("ts") or ""
            retenus = [m for m in lus
                       if m["ref_message"] not in vus_ancien
                       and (not ts_ancien or m["recu_le"] >= ts_ancien)]
            retenus_refs = {m["ref_message"] for m in retenus}
            # Re-sync read state of already-known incoming messages (e.g. owner read msg A
            # then msg B arrived before the next pass, keeping chat.unread == True).
            lus_connus = [m for m in lus
                          if m["ref_message"] not in retenus_refs
                          and not m.get("de_titulaire") and m.get("lu") is True]
            if lus_connus:
                etats_lecture.append({
                    "canal_ref": cle_curseur,
                    "ref_message": lus_connus[-1]["ref_message"],
                    "lu": True,
                })
        elif initiale:
            retenus = list(lus)
        else:
            seuil = seuil_inconnu or _seuil_chat_inconnu({}, lus)
            retenus = [m for m in lus if seuil is None or m["recu_le"] >= seuil]

        candidats_ts = [m["recu_le"] for m in lus if m.get("recu_le")]
        if ancien and ancien.get("ts"):
            candidats_ts.append(ancien["ts"])
        if dernier_ts:
            candidats_ts.append(dernier_ts)
        ts_final = max(candidats_ts) if candidats_ts else (ancien.get("ts") if ancien else None)
        vus = list(ancien.get("vus") or []) if ancien else []
        for m in lus:
            if m["ref_message"] not in vus:
                vus.append(m["ref_message"])
        nouveaux[cle_curseur] = {
            "ts": ts_final,
            "vus": vus[-VUS_MAX_PAR_CHAT:],
            "non_lu": non_lu_actuel,
            "dernier_id": dernier_id or (ancien.get("dernier_id") if ancien else ""),
        }

        if not retenus:
            continue
        messages.extend(retenus)
        canal = analyse.analyser_chat(brut, messages=retenus)
        if canal is None:
            continue
        titulaire = _membre_titulaire()
        canal["membres"] = _fusion_membres([titulaire] if titulaire else [], canal["membres"])
        canaux.append(canal)

    messages.sort(key=lambda m: (m["recu_le"], m["ref_message"]))
    sortie["messages"] = messages
    uniques = {}
    for c in canaux:
        uniques.setdefault(c["ref"], c)
    sortie["canaux"] = list(uniques.values())
    sortie["etats_lecture"] = etats_lecture
    sortie["curseurs"] = dict(curseurs, v=1, chats=nouveaux)
    if initiale:
        sortie["sections_initiales"] = ["chats"]
        sortie["premiere_passe"] = True
    return sortie


# ------------------------------------------------------------------ historical backfill

def lister_chats_historique(opener=None):
    """List inbox + archived conversations for `visum collection history` (read-only, bounded)."""
    p = auth.parametres()
    vus = set()
    sortie = []
    tronque = False
    for folder in ("inbox", "archive"):
        bruts, t = _lister_chats_bruts(p, folder=folder, pages_max=PAGES_CHATS_HISTO, opener=opener)
        tronque = tronque or t
        for brut in bruts:
            if analyse.est_chat_ignore(brut):
                continue
            conv_id = analyse.sans_prefixe(brut.get("id"))
            if not conv_id or conv_id in vus:
                continue
            vus.add(conv_id)
            _cache_chats_histo[(p["url"], conv_id)] = brut
            _enregistrer_telephones_titulaire(p["url"], analyse.telephones_titulaire_chat(brut))
            canal = analyse.analyser_chat(brut)
            if canal is None:
                continue
            titulaire = _membre_titulaire()
            canal["membres"] = _fusion_membres([titulaire] if titulaire else [], canal["membres"])
            apercu = analyse.instant_iso(
                brut.get("last_message_timestamp"),
                fallback_us=brut.get("last_message_timestamp_us"),
            )
            sortie.append({"canal": canal, "apercu": apercu})
    return sortie, tronque


def page_messages_chat(chat_ref, suite=None, avant_raw=None, top=50, opener=None):
    """One bounded history page of a chat (`visum collection history`), newest first.

    Returns `{"messages": [Message], "suite": next_cursor|None, "plus_ancien": oldest_iso|None}`.
    Performs ONE `GET /chats/{id}/messages` page per call so `historique.py` controls
    pauses, `--budget-seconds`, `429` handling, and cursor persistence. Uses cached chat
    metadata (from `lister_chats_historique`, or one best-effort `GET /chats/{id}` when
    called standalone) so read SMS/MMS in read conversations keep `lu = True`. Never marks
    messages read.
    """
    conv_id = _conv_id_depuis_ref(chat_ref)
    if not conv_id:
        raise _cible_invalide(chat_ref)
    p = auth.parametres()
    limite = min(max(int(top), 1), 200)
    chemin = "/chats/%s/messages" % urllib.parse.quote(conv_id, safe="")

    chat_meta = _cache_chats_histo.get((p["url"], conv_id))
    if chat_meta is None and suite is None:
        try:
            _sc, rep_chat = auth.requete(
                "GET", "/chats/%s" % urllib.parse.quote(conv_id, safe=""), p=p, opener=opener)
            chat_meta = analyse.resultats_objet(rep_chat) or None
            if chat_meta:
                _cache_chats_histo[(p["url"], conv_id)] = chat_meta
        except ErreurConnecteur as e:
            if getattr(e, "statut", None) == 401:
                raise
            chat_meta = None

    params = {"limit": limite}
    if suite:
        params["cursor"] = suite
    _s, rep = auth.requete("GET", chemin, p=p, params=params, opener=opener)
    data, pag = analyse.extraire_resultats(rep)
    items = [x for x in data if isinstance(x, dict)]
    has_more = bool(pag.get("has_more")) if isinstance(pag, dict) else False
    suivant = str(pag.get("next_cursor") or "").strip() if isinstance(pag, dict) else ""
    suivant = suivant if (has_more and suivant) else None

    dates = [d for d in (analyse.instant_iso(x.get("timestamp"), fallback_us=x.get("timestamp_us"))
                         for x in items) if d]
    plus_ancien = min(dates) if dates else None

    msgs = [m for m in (analyse.analyser_message(x, chat=chat_meta, conversation_id=conv_id) for x in items) if m]
    return {
        "messages": msgs,
        "suite": suivant,
        "plus_ancien": plus_ancien,
    }


def borne_collecte(curseurs, genre, ref=None):
    """Collection watermark for `visum collection history` (pure): `(seeded, utc_iso_or_None)`.

    Messages newer than or equal to this watermark belong to live collection and are
    left untouched by historical backfill so they can still wake the agent.
    """
    curseurs = curseurs or {}
    if genre != "chat" or not isinstance(curseurs.get("chats"), dict):
        return False, None
    chats = curseurs["chats"]
    cle = analyse.canal_ref(ref) if ref else ""
    cur = chats.get(cle) or chats.get(ref)
    if isinstance(cur, dict) and cur.get("ts"):
        return True, cur["ts"]
    return True, _seuil_chat_inconnu(chats)


# ------------------------------------------------------------------ unit reads

def lire_chat(chat_ref, apres_iso=None, top=20, opener=None):
    """Messages of one conversation, oldest first, strictly after `apres_iso` when given (read-only)."""
    conv_id = _conv_id_depuis_ref(chat_ref)
    if not conv_id:
        raise _cible_invalide(chat_ref)
    p = auth.parametres()
    top = min(max(int(top), 1), 200)
    apres = analyse.instant_iso(apres_iso) if apres_iso else None
    chat_meta = None
    try:
        _s, rep_chat = auth.requete(
            "GET", "/chats/%s" % urllib.parse.quote(conv_id, safe=""), p=p, opener=opener)
        chat_meta = analyse.resultats_objet(rep_chat) or None
    except ErreurConnecteur as e:
        if getattr(e, "statut", None) == 401:
            raise
        chat_meta = None
    bruts = _messages_bruts(p, conv_id, opener=opener, pages_max=PAGES_MESSAGES_MAX,
                            taille=top, since=apres)
    lus = _normaliser_messages(bruts, chat=chat_meta, conv_id=conv_id)
    if apres:
        lus = [m for m in lus if m["recu_le"] > apres]
    return lus[-top:]


def lire_mail(ref_message):
    raise ErreurConnecteur(i18n.t("msg.gmessages.unsupported"))


def membres_chat(chat_ref, opener=None):
    """Participant roster of one conversation (`GET /chats/{id}/participants`), read-only."""
    conv_id = _conv_id_depuis_ref(chat_ref)
    if not conv_id:
        raise _cible_invalide(chat_ref)
    p = auth.parametres()
    _statut, rep = auth.requete(
        "GET", "/chats/%s/participants" % urllib.parse.quote(conv_id, safe=""),
        p=p, opener=opener)
    data, _pag = analyse.extraire_resultats(rep)
    chat_meta = _cache_chats_histo.get((p["url"], conv_id))
    membres = []
    for item in data:
        if not isinstance(item, dict):
            continue
        if item.get("is_visible") is False and not item.get("is_me"):
            continue
        if item.get("is_me"):
            _enregistrer_telephones_titulaire(p["url"], [
                analyse.telephone_participant(item.get("number"), item.get("formatted_number"),
                                              item.get("identifier_type"))
            ])
        m = analyse.analyser_participant(item, chat=chat_meta, participants=data)
        if m.get("telephone") or m.get("messagerie_id"):
            membres.append(m)
    titulaire = _membre_titulaire()
    return _fusion_membres([titulaire] if titulaire else [], membres)


# ------------------------------------------------------------------ attachments

def _piece_trouvee(p, conv_id, ref_message_cible, piece_id, opener=None):
    try:
        bruts = _messages_bruts(p, conv_id, opener=opener, pages_max=1, taille=TAILLE_PAGE)
    except ErreurConnecteur:
        return None
    for m in _normaliser_messages(bruts, conv_id=conv_id):
        if m["ref_message"] == ref_message_cible:
            for piece in m["pieces"]:
                if piece["id"] == piece_id:
                    return piece
    return None


def lister_pieces(ref_message, opener=None):
    """Pieces of one message (bounded search across recent inbox chats); 404 when not found."""
    p = auth.parametres()
    cible = analyse.ref_message(ref_message)
    if not cible:
        raise _cible_invalide(ref_message)
    chats_bruts, _t = _lister_chats_bruts(p, folder="inbox", pages_max=2, opener=opener)
    for brut in chats_bruts:
        if analyse.est_chat_ignore(brut):
            continue
        conv_id = analyse.sans_prefixe(brut.get("id"))
        if not conv_id:
            continue
        try:
            bruts = _messages_bruts(p, conv_id, opener=opener, pages_max=1, taille=TAILLE_PAGE)
        except ErreurConnecteur:
            continue
        for m in _normaliser_messages(bruts, chat=brut, conv_id=conv_id):
            if m["ref_message"] == cible:
                return list(m["pieces"])
    raise ErreurConnecteur(i18n.t("msg.gmessages.attachment_not_found", id=cible), statut=404)


def telecharger_piece(ref_message, piece_id, dossier, opener=None):
    chemin, _joint = telecharger_piece_detail(ref_message, piece_id, dossier, opener=opener)
    return chemin


def telecharger_piece_detail(ref_message, piece_id, dossier, opener=None):
    """Download one decrypted attachment from the bridge (`0600`, max 25 MiB, safe filename).

    `piece_id` carries `<conversation_id>::<message_id>::<part_id>` (split with maxsplit=2
    so `part_id` may contain `:`). Filename prefers `X-Attachment-Filename` /
    `Content-Disposition` from the bridge response (works even for messages older than 50
    messages so forbidden extensions are never bypassed) and message metadata when present.
    """
    pid = str(piece_id or "").strip()
    parties = pid.split("::", 2)
    if len(parties) != 3:
        raise ErreurConnecteur(i18n.t("msg.gmessages.attachment_not_found", id=pid), statut=404)
    conv_id, msg_id, part_id = (x.strip() for x in parties)
    for segment in (conv_id, msg_id, part_id):
        if not segment or "/" in segment or "\\" in segment or ".." in segment:
            raise ErreurConnecteur(i18n.t("msg.gmessages.attachment_not_found", id=pid), statut=404)
    p = auth.parametres()
    ref_norm = analyse.ref_message(ref_message or msg_id)
    meta = _piece_trouvee(p, conv_id, ref_norm, pid, opener=opener)
    if meta and int(meta.get("taille") or 0) > rest.PIECE_MAX:
        raise ErreurConnecteur(i18n.t("msg.rest.attachment_too_large", max=rest.PIECE_MAX // (1024 * 1024)))
    chemin = "/chats/%s/messages/%s/attachments/%s" % (
        urllib.parse.quote(conv_id, safe=""),
        urllib.parse.quote(msg_id, safe=""),
        urllib.parse.quote(part_id, safe=""),
    )
    _statut, octets, entetes = auth.requete("GET", chemin, p=p, binaire=True,
                                            max_octets=rest.PIECE_MAX, avec_entetes=True,
                                            opener=opener)
    nom_entete = analyse.nom_depuis_entetes(entetes)
    nom_meta = str((meta or {}).get("nom") or "").strip()
    # Keep UTF-8 metadata filename when it carries an extension (or when header has none);
    # otherwise trust the bridge header (crucial for messages beyond page 1 so extensions are enforced).
    if nom_meta and ("." in nom_meta or not nom_entete):
        nom_fichier = nom_meta
    elif nom_entete:
        nom_fichier = nom_entete
    else:
        ext = analyse.extension_depuis_entetes(entetes)
        nom_fichier = "attachment-%s%s" % (rest.nom_fichier_sur(part_id), ext)
    return rest.ecrire_piece(dossier, nom_fichier, octets), None


# ------------------------------------------------------------------ guarded writes

def _cle_idempotence(autorisation, ref):
    """Stable `Idempotency-Key` from the confirmed pre-flight (`[A-Za-z0-9._:-]+`, <= 255)."""
    pf = str(getattr(autorisation, "preflight_id", "") or "")
    empreinte = hashlib.sha256(("%s|%s" % (pf, ref)).encode("utf-8")).hexdigest()[:20]
    cle = re.sub(r"[^A-Za-z0-9._:-]", "-", "visum-%s-%s" % (pf, empreinte))
    return cle[:255]


def _poster_message(corps_requete, autorisation, ref_auth, opener=None):
    """ONE `POST /send` (`ecriture=True`, mandatory `Idempotency-Key`, zero replay).

    - `ENVOI != direct` -> certain refusal before any HTTP call.
    - `4xx` -> certain `ErreurConnecteur` (`401` -> `auth_requise`, `429` -> `limite_debit`).
    - `5xx`, timeout, network cut, `202 Accepted` (`pending: true` / `message_id: null`),
      or any `2xx` without a confirmed `message_id` -> `ErreurEnvoiIncertain` (locks
      reservation; attaches `chat_id` when the bridge returned `conversation_id`).
    """
    refus = refus_envoi()
    if refus:
        raise ErreurConnecteur(refus)
    texte = str(corps_requete.get("text") or "")
    if not texte.strip() or len(texte) > TEXTE_MAX:
        raise _cible_invalide(ref_auth)
    statut, rep = auth.requete(
        "POST", "/send", corps_requete,
        ecriture=True,
        delai=DELAI_ENVOI,
        entetes={"Idempotency-Key": _cle_idempotence(autorisation, ref_auth)},
        opener=opener,
    )
    res = analyse.resultats_objet(rep)
    conv_id = analyse.sans_prefixe(res.get("conversation_id"))
    chat_id = analyse.canal_ref(conv_id) if conv_id else None
    msg_id = analyse.sans_prefixe(res.get("message_id"))
    en_attente = (statut == 202) or bool(res.get("pending")) or str(res.get("status") or "").lower() == "pending"
    if en_attente or not msg_id:
        err = ErreurEnvoiIncertain(
            i18n.t("msg.gmessages.send_pending", statut=statut) if en_attente
            else i18n.t("msg.rest.write_reply_unreadable", statut=statut, cible="/send"),
            statut=statut,
        )
        if chat_id:
            err.chat_id = chat_id
        raise err
    return {
        "ref_message": analyse.ref_message(msg_id),
        "http": statut,
        "chat_id": chat_id,
    }


def envoyer_chat(chat_ref, contenu, html=False, *, autorisation=None, opener=None, images=()):
    """WRITE: one plain-text message in an existing conversation (1-on-1 or group). Pre-flight required."""
    base.exiger_autorisation(autorisation, "message", chat_ref)
    if images:
        raise ErreurConnecteur(i18n.t("msg.gmessages.unsupported"))
    conv_id = _conv_id_depuis_ref(chat_ref)
    if not conv_id:
        raise _cible_invalide(chat_ref)
    res = _poster_message({"conversation_id": conv_id, "text": str(contenu or "")},
                          autorisation, chat_ref, opener=opener)
    return {"ref_message": res["ref_message"], "http": res["http"]}


def envoyer_nouveau_chat(ref_pseudo, cible, contenu, html=False, *, autorisation=None, opener=None, images=()):
    """WRITE: first message to a person by E.164 phone number (`POST /send` with `phone`).

    One single `POST /send` (no separate creation call). Returns `chat_id` from the
    bridge's `conversation_id` so Visum binds the pseudo channel to the real conversation.
    """
    base.exiger_autorisation(autorisation, "message", ref_pseudo)
    if images:
        raise ErreurConnecteur(i18n.t("msg.gmessages.unsupported"))
    tel = _telephone_cible(cible)
    if not tel:
        raise _cible_invalide(cible)
    res = _poster_message({"phone": tel, "text": str(contenu or "")},
                          autorisation, ref_pseudo, opener=opener)
    nom_cible = cible.get("nom") if isinstance(cible, dict) else None
    membre_cible = {
        "nom": nom_cible or tel,
        "mail": None,
        "compte_id": None,
        "telephone": tel,
        "messagerie_id": analyse.messagerie_id_telephone(tel),
    }
    titulaire = _membre_titulaire()
    membres = _fusion_membres([titulaire] if titulaire else [], [membre_cible])
    return {
        "chat_id": res["chat_id"] or analyse.canal_ref(tel),
        "ref_message": res["ref_message"],
        "http": res["http"],
        "membres": membres,
    }


def appels_prevus(cible):
    """What `--dry-run` shows without sending (one `POST /send`, no creation call)."""
    tel = _telephone_cible(cible) if cible else None
    return [{
        "methode": "POST",
        "chemin": "/send",
        "role": i18n.t("msg.gmessages.call_send", cible=tel or repr(cible)[:60]),
        "phone": tel,
    }]


# ------------------------------------------------------------------ unsupported capabilities

def _absent_ecriture(action, canal_ref_cible, autorisation):
    base.exiger_autorisation(autorisation, action, canal_ref_cible)
    raise ErreurConnecteur(i18n.t("msg.gmessages.unsupported"))


def envoyer_mail_titulaire(sujet, texte, *, autorisation=None, opener=None):
    _absent_ecriture("mail", None, autorisation)


def creer_mail(*_a, autorisation=None, **_k):
    _absent_ecriture("mail", "mail:creer", autorisation)


def repondre_mail(*_a, autorisation=None, **_k):
    _absent_ecriture("mail", "mail:repondre", autorisation)


def transferer_mail(*_a, autorisation=None, **_k):
    _absent_ecriture("mail", "mail:transferer", autorisation)


def reagir(chat_ref, ref_message, reaction, retirer=False, *, autorisation=None, opener=None):
    _absent_ecriture("reaction", chat_ref, autorisation)


def envoyer_nouveau_groupe(ref_pseudo, cibles, contenu, *, sujet=None, chat_id=None,
                           autorisation=None, opener=None, images=()):
    _absent_ecriture("message", ref_pseudo, autorisation)


def retrouver_mail(internet_message_id):
    raise ErreurConnecteur(i18n.t("msg.gmessages.unsupported"))
