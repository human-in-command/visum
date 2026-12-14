"""WhatsApp connector via a self-hosted GOWA REST bridge (`connecteurs/base.py` contract).

Reading: chats list (`GET /chats`) then, per chat, its messages (`GET /chat/{jid}/messages`),
bounded pagination, per-chat cursors (`{"v": 1, "chats": {<jid>: {"ts", "vus"}}}`).
Historical backfill: `lister_chats_historique`, `page_messages_chat`, `borne_collecte` plug
directly into `visum collection history` (read-only, resumable, bounded, zero wake-ups).
Writing: ONE `POST /send/message` per send (`ecriture=True` through `rest.py`, optional
`Idempotency-Key` derived from the pre-flight), never replayed; a 2xx reply without a
`message_id` is `ErreurEnvoiIncertain`. Direct sending stays closed unless the owner set
`ENVOI=direct` in the vault. Mail, reactions and group creation are refused, classed.

HTTP only through `auth.requete` -> `connecteurs/rest.py` (Basic Auth + `X-Device-Id`
when configured). GOWA runs BESIDE Visum; it is never embedded in Visum.
"""
import hashlib
import json
import os
import re
import urllib.parse
from datetime import datetime, timedelta, timezone

from . import analyse, auth
from .. import base, rest
from ..base import ErreurConnecteur, ErreurEnvoiIncertain
from ... import i18n
from ...noyau import telephone as telephone_mod
from .auth import droits, refus_envoi  # noqa: F401  (contract)

NOM = "whatsapp"
LIBELLE = "WhatsApp (GOWA)"
PREFIXE = "wa"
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
PAGES_PARTICIPANTS_MAX = 5
TAILLE_PAGE = 100
VUS_MAX_PAR_CHAT = 200


# ------------------------------------------------------------------ identité du titulaire

def moi():
    """Owner identity from settings alone (no network): E.164 phone + `wa:<jid>` messaging id.

    `collecte.telephones_titulaire` reads `telephone`/`telephones`; a member carrying the
    owner's `wa:` id or phone is then attached to the owner person, never by name.
    """
    raw = auth.lire_env()
    tel = telephone_mod.essayer(raw.get("WHATSAPP_PHONE", ""))
    jid_nu = "%s@s.whatsapp.net" % tel.lstrip("+") if tel else None
    mid = analyse.messagerie_id(jid_nu) if jid_nu else None
    telephones = [tel] if tel else []
    return {
        "mail": None,
        "adresses": [],
        "compte_id": None,
        "nom": None,
        "telephone": tel,
        "telephones": telephones,
        "messagerie_id": mid,
        "messagerie_ids": [mid] if mid else [],
    }


def voie_piece(canal_type):
    return "mail"


def id_perime(erreur):
    # a WhatsApp message id never "expires" into another one: a 404 stays a plain
    # connector error, never a refresh-and-retry signal.
    return False


def _membre_titulaire():
    info = moi()
    if not info["telephone"] and not info["messagerie_id"]:
        return None
    return {"nom": info["nom"], "mail": None, "compte_id": None,
            "telephone": info["telephone"], "messagerie_id": info["messagerie_id"]}


def _fusion_membres(*groupes):
    vus, out = set(), []
    for groupe in groupes:
        for m in groupe or ():
            cle = m.get("messagerie_id") or m.get("telephone") or m.get("compte_id") or m.get("mail")
            if cle and cle in vus:
                continue
            if cle:
                vus.add(cle)
            out.append(m)
    return out


# ------------------------------------------------------------------ lectures paginées

def _pages(p, chemin, params_base, pages_max, opener=None):
    """Yield `(data, pagination)` pages of a GOWA list, bounded; stops at the announced total."""
    offset = 0
    for _ in range(pages_max):
        params = dict(params_base)
        params.update({"limit": TAILLE_PAGE, "offset": offset})
        _statut, rep = auth.requete("GET", chemin, p=p, params=params, opener=opener)
        data, pag = analyse.extraire_resultats(rep)
        yield data, pag
        if not data:
            return
        total = pag.get("total") if isinstance(pag, dict) else None
        offset += len(data)
        if isinstance(total, int) and total >= 0 and offset >= total:
            return
        if len(data) < TAILLE_PAGE:
            return


def _lister_chats_bruts(p, opener=None, pages_max=PAGES_CHATS_MAX):
    bruts = []
    for data, _pag in _pages(p, "/chats", {}, pages_max, opener=opener):
        bruts.extend(x for x in data if isinstance(x, dict))
    return bruts


def _messages_bruts(p, chat_jid_nu, opener=None, pages_max=PAGES_MESSAGES_MAX,
                    taille=TAILLE_PAGE, start_time=None):
    params = {}
    if start_time:
        params["start_time"] = start_time
    bruts = []
    offset = 0
    for _ in range(pages_max):
        q = dict(params)
        q.update({"limit": min(max(int(taille), 1), 100), "offset": offset})
        _s, rep = auth.requete(
            "GET", "/chat/%s/messages" % urllib.parse.quote(chat_jid_nu, safe=""),
            p=p, params=q, opener=opener)
        data, pag = analyse.extraire_resultats(rep)
        bruts.extend(x for x in data if isinstance(x, dict))
        if not data:
            break
        total = pag.get("total") if isinstance(pag, dict) else None
        offset += len(data)
        if isinstance(total, int) and total >= 0 and offset >= total:
            break
        if len(data) < q["limit"]:
            break
    return bruts


def _normaliser_messages(bruts, chat_jid_nu):
    out = []
    for b in bruts:
        m = analyse.analyser_message(b, chat_jid=chat_jid_nu)
        if m is not None:
            out.append(m)
    out.sort(key=lambda m: m["recu_le"])
    return out


def _jid_depuis_ref(ref):
    """Bare normalized JID from a `wa:<jid>` ref, a bare JID, or a target dict; None when unusable."""
    if isinstance(ref, dict):
        brut = ref.get("ref_externe") or ref.get("utilisateur") or ref.get("telephone")
        if ref.get("par") == "telephone" and not (isinstance(brut, str) and "@" in brut):
            tel = telephone_mod.essayer(brut) if brut else None
            return ("%s@s.whatsapp.net" % tel.lstrip("+")) if tel else None
        return _jid_depuis_ref(brut)
    s = str(ref or "").strip()
    if not s:
        return None
    if "@" not in s:
        tel = telephone_mod.essayer(s)
        return ("%s@s.whatsapp.net" % tel.lstrip("+")) if tel else None
    jid_nu = analyse.normaliser_jid(s)
    return jid_nu or None


def _cible_invalide(cible):
    # the locale already formats `{cible!r}`: pass the plain text, truncated (no double repr).
    return ErreurConnecteur(i18n.t("msg.whatsapp.invalid_target", cible=str(cible)[:80]))


# ------------------------------------------------------------------ collecte

def _seuil_chat_inconnu(anciens, lus=()):
    """Since when to read a never-seen chat (pure): one hour before the latest cursor date
    across all chats (older is history already present at the previous pass); with no dated
    cursor at all, one day before this chat's latest fetched message, so its first recent
    messages are kept without replaying old history."""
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


def collecter(curseurs, options=None, opener=None):
    """One chats pass: `GET /chats`, then per non-ignored chat its messages since its cursor.

    Chats only: nothing under `sans_teams` or `seulement_notes`. No initial cursor ->
    `sections_initiales = ["chats"]` (closed history, no wake-up) and the fetched,
    bounded page per chat becomes that chat's mark. A chat discovered later (no cursor
    entry) yields only its recent messages since `_seuil_chat_inconnu` — its first real
    messages are never dropped, its old history is never replayed. One chat failing
    warns and keeps ITS cursor frozen; the other chats still collect.
    """
    curseurs = dict(curseurs or {})
    options = options or {}
    sortie = {
        "canaux": [], "messages": [], "evenements": [], "reactions": [],
        "avertissements": [], "curseurs": dict(curseurs, v=1),
        "sections_initiales": [], "sections_en_echec": [], "premiere_passe": False,
    }
    if options.get("sans_teams") or options.get("seulement_notes"):
        return sortie
    p = auth.parametres()
    initiale = not isinstance(curseurs.get("chats"), dict)
    anciens = {}
    if isinstance(curseurs.get("chats"), dict):
        for cle, val in curseurs["chats"].items():
            jid_ancien = analyse.normaliser_jid(str(cle))
            if isinstance(val, dict) and jid_ancien:
                anciens[jid_ancien] = {"ts": val.get("ts"), "vus": list(val.get("vus") or [])}
    # cursor keys are the channel refs (`wa:<jid>`): `collecte.curseurs_apres_erreurs`
    # looks them up by `canal_ref` when rolling a failed chat back.
    nouveaux = {"wa:" + k: {"ts": v["ts"], "vus": list(v["vus"])} for k, v in anciens.items()}
    seuil_inconnu = _seuil_chat_inconnu(anciens)
    chats_bruts = _lister_chats_bruts(p, opener=opener)
    canaux, messages = [], []
    titulaire = _membre_titulaire()
    for brut in chats_bruts:
        jid_nu = analyse.normaliser_jid(brut.get("jid") or brut.get("chat_jid") or brut.get("id"))
        if not jid_nu or analyse.est_ignore(jid_nu):
            continue
        ancien = anciens.get(jid_nu)
        try:
            bruts = _messages_bruts(p, jid_nu, opener=opener,
                                    start_time=(ancien.get("ts") if ancien else None))
        except ErreurConnecteur as e:
            sortie["avertissements"].append("whatsapp %s : %s" % (jid_nu, e))
            continue  # this chat's cursor stays frozen; others collect
        lus = _normaliser_messages(bruts, jid_nu)
        if ancien:
            vus_ancien = set(ancien.get("vus") or [])
            ts_ancien = ancien.get("ts") or ""
            retenus = [m for m in lus
                       if m["ref_message"] not in vus_ancien
                       and (not ts_ancien or m["recu_le"] >= ts_ancien)]
        elif initiale:
            retenus = list(lus)
        else:
            # unknown chat (new contact, or first message after an empty bootstrap):
            # keep its recent messages since the threshold, drop its old history.
            seuil = seuil_inconnu or _seuil_chat_inconnu({}, lus)
            retenus = [m for m in lus if seuil is None or m["recu_le"] >= seuil]
        cle_curseur = "wa:" + jid_nu
        if lus:
            candidats_ts = [m["recu_le"] for m in lus]
            if ancien and ancien.get("ts"):
                candidats_ts.append(ancien["ts"])
            dernier_ts = max(candidats_ts)
            vus = list(anciens.get(jid_nu, {}).get("vus") or [])
            for m in lus:
                if m["ref_message"] not in vus:
                    vus.append(m["ref_message"])
            nouveaux[cle_curseur] = {"ts": dernier_ts, "vus": vus[-VUS_MAX_PAR_CHAT:]}
        elif cle_curseur not in nouveaux:
            nouveaux[cle_curseur] = {"ts": (ancien.get("ts") if ancien else None),
                                     "vus": list(ancien.get("vus") or []) if ancien else []}
        if not retenus:
            continue
        messages.extend(retenus)
        canal = analyse.analyser_chat(brut)
        if canal is None:
            continue
        membres = analyse.membres_depuis_messages(retenus, jid_nu)
        if canal["type"] == "chat_1a1" and not any(
                m.get("messagerie_id") == analyse.messagerie_id(jid_nu) for m in membres):
            membres.append(analyse.membre_depuis_jid(jid_nu, nom=brut.get("name")))
        canal["membres"] = _fusion_membres([titulaire] if titulaire else [], membres)
        canaux.append(canal)
    messages.sort(key=lambda m: m["recu_le"])
    sortie["messages"] = messages
    uniques = {}
    for c in canaux:
        uniques.setdefault(c["ref"], c)
    sortie["canaux"] = list(uniques.values())
    sortie["curseurs"] = dict(curseurs, v=1, chats=nouveaux)
    if initiale:
        sortie["sections_initiales"] = ["chats"]
        sortie["premiere_passe"] = True
    return sortie


# ------------------------------------------------------------------ historical backfill

def _offset_depuis_suite(suite):
    """Decode opaque `"off:<N>"` pagination cursor -> non-negative integer offset (pure)."""
    s = str(suite or "").strip()
    if not s:
        return 0
    if s.startswith("off:"):
        s = s[4:]
    try:
        return max(0, int(s))
    except ValueError:
        return 0


def lister_chats_historique(opener=None):
    """List all GOWA chats (active and archived) for `visum collection history` (read-only, bounded)."""
    p = auth.parametres()
    vus = set()
    sortie = []
    tronque = False
    titulaire = _membre_titulaire()
    offset = 0
    for page in range(PAGES_CHATS_HISTO):
        params = {"limit": TAILLE_PAGE, "offset": offset}
        _statut, rep = auth.requete("GET", "/chats", p=p, params=params, opener=opener)
        data, pag = analyse.extraire_resultats(rep)
        if not data:
            break
        for brut in data:
            if not isinstance(brut, dict):
                continue
            jid_nu = analyse.normaliser_jid(brut.get("jid") or brut.get("chat_jid") or brut.get("id"))
            if not jid_nu or jid_nu in vus or analyse.est_ignore(jid_nu):
                continue
            vus.add(jid_nu)
            canal = analyse.analyser_chat(brut)
            if canal is None:
                continue
            canal["membres"] = _fusion_membres([titulaire] if titulaire else [], canal["membres"])
            sortie.append({"canal": canal, "apercu": analyse.apercu_chat(brut)})
        offset += len(data)
        total = pag.get("total") if isinstance(pag, dict) else None
        if isinstance(total, int) and not isinstance(total, bool) and total >= 0:
            if offset >= total:
                break
        else:
            lim_eff = pag.get("limit") if isinstance(pag, dict) else None
            seuil = (lim_eff if isinstance(lim_eff, int) and not isinstance(lim_eff, bool) and lim_eff > 0
                     else TAILLE_PAGE)
            if len(data) < seuil:
                break
        if page + 1 >= PAGES_CHATS_HISTO:
            tronque = True
            break
    return sortie, tronque


def page_messages_chat(chat_ref, suite=None, avant_raw=None, top=TAILLE_PAGE, opener=None):
    """One bounded history page of a WhatsApp chat (`visum collection history`), newest first.

    Returns `{"messages": [Message], "suite": "off:<N>"|None, "plus_ancien": oldest_iso|None}`.
    Performs ONE `GET /chat/{jid}/messages` call per invocation so `historique.py` controls
    pauses, `--budget-seconds`, `429` handling, and cursor persistence. Paginates strictly by
    `limit` + `offset` (no `end_time` query filter) so history-sync rows with mixed timezone
    offsets in GOWA's local SQLite store are never skipped and live arrivals only overlap
    idempotently.
    """
    jid_nu = _jid_depuis_ref(chat_ref)
    if not jid_nu:
        raise _cible_invalide(chat_ref)
    if analyse.est_ignore(jid_nu):
        return {"messages": [], "suite": None, "plus_ancien": None}
    p = auth.parametres()
    limite = min(max(int(top), 1), TAILLE_PAGE)
    offset = _offset_depuis_suite(suite)
    chemin = "/chat/%s/messages" % urllib.parse.quote(jid_nu, safe="")
    _s, rep = auth.requete("GET", chemin, p=p, params={"limit": limite, "offset": offset}, opener=opener)
    data, pag = analyse.extraire_resultats(rep)
    items = [x for x in data if isinstance(x, dict)]

    suivant = None
    if data:
        prochain = offset + len(data)
        total = pag.get("total") if isinstance(pag, dict) else None
        if isinstance(total, int) and not isinstance(total, bool) and total >= 0:
            if prochain < total:
                suivant = "off:%d" % prochain
        else:
            lim_eff = pag.get("limit") if isinstance(pag, dict) else None
            seuil = (lim_eff if isinstance(lim_eff, int) and not isinstance(lim_eff, bool) and lim_eff > 0
                     else limite)
            if len(data) >= seuil:
                suivant = "off:%d" % prochain

    dates = [d for d in (analyse.horodatage_message(x) for x in items) if d]
    plus_ancien = min(dates) if dates else None
    msgs = [m for m in (analyse.analyser_message(x, chat_jid=jid_nu) for x in items) if m]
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
    jid_nu = analyse.normaliser_jid(ref) if ref else ""
    cle = (PREFIXE + ":" + jid_nu) if jid_nu else ""
    cur = chats.get(cle) or chats.get(jid_nu) or chats.get(ref)
    if isinstance(cur, dict) and cur.get("ts"):
        return True, cur["ts"]
    return True, _seuil_chat_inconnu(chats)


# ------------------------------------------------------------------ lecture unitaire

def lire_chat(chat_ref, apres_iso=None, top=20, opener=None):
    """Messages of one chat, oldest first, strictly after `apres_iso` when given (bounded)."""
    jid_nu = _jid_depuis_ref(chat_ref)
    if not jid_nu:
        raise _cible_invalide(chat_ref)
    if analyse.est_ignore(jid_nu):
        return []
    p = auth.parametres()
    top = min(max(int(top), 1), 100)
    apres = analyse.instant_iso(apres_iso) if apres_iso else None
    bruts = _messages_bruts(p, jid_nu, opener=opener, taille=top,
                            start_time=apres_iso if apres_iso else None)
    lus = _normaliser_messages(bruts, jid_nu)
    if apres:
        lus = [m for m in lus if m["recu_le"] > apres]
    return lus[-top:]


def lire_mail(ref_message):
    raise ErreurConnecteur(i18n.t("msg.whatsapp.unsupported"))


def membres_chat(chat_ref, opener=None):
    """Group roster (`GET /group/participants`) or 1-to-1 pair (owner + counterpart)."""
    jid_nu = _jid_depuis_ref(chat_ref)
    if not jid_nu:
        raise _cible_invalide(chat_ref)
    if analyse.est_ignore(jid_nu):
        return []
    p = auth.parametres()
    titulaire = _membre_titulaire()
    if analyse.type_chat(jid_nu) == "chat_1a1":
        return _fusion_membres([titulaire] if titulaire else [],
                               [analyse.membre_depuis_jid(jid_nu)])
    membres = []
    for data, _pag in _pages(p, "/group/participants", {"group_id": jid_nu},
                             PAGES_PARTICIPANTS_MAX, opener=opener):
        for item in data:
            if isinstance(item, dict):
                membres.append(analyse.membre_depuis_participant(item))
    return _fusion_membres([titulaire] if titulaire else [], membres)


# ------------------------------------------------------------------ pièces

def _piece_trouvee(p, chat_jid_nu, ref_message, piece_id, opener=None):
    try:
        bruts = _messages_bruts(p, chat_jid_nu, opener=opener, pages_max=1)
    except ErreurConnecteur:
        return None
    for m in _normaliser_messages(bruts, chat_jid_nu):
        if m["ref_message"] == ref_message:
            for piece in m["pieces"]:
                if piece["id"] == piece_id:
                    return piece
    return None


def lister_pieces(ref_message, opener=None):
    """Pieces of one message (bounded search over the chats list); 404 when not found at source."""
    p = auth.parametres()
    cible = str(ref_message or "")
    if not cible.startswith("wa:"):
        cible = "wa:" + cible
    for brut in _lister_chats_bruts(p, opener=opener, pages_max=2):
        jid_nu = analyse.normaliser_jid(brut.get("jid") or brut.get("chat_jid") or brut.get("id"))
        if not jid_nu or analyse.est_ignore(jid_nu):
            continue
        try:
            bruts = _messages_bruts(p, jid_nu, opener=opener, pages_max=1)
        except ErreurConnecteur:
            continue
        for m in _normaliser_messages(bruts, jid_nu):
            if m["ref_message"] == cible:
                return list(m["pieces"])
    raise ErreurConnecteur(i18n.t("msg.whatsapp.attachment_not_found", id=cible), statut=404)


def telecharger_piece(ref_message, piece_id, dossier, opener=None):
    chemin, _joint = telecharger_piece_detail(ref_message, piece_id, dossier, opener=opener)
    return chemin


def telecharger_piece_detail(ref_message, piece_id, dossier, opener=None):
    """Download one attachment (`GET /message/{id}/download?phone=<chat_jid>`).

    Handles BOTH a direct binary reply and the GOWA JSON reply
    (`results: {filename, file_path, media_type, file_size, file_url}`): in the JSON case
    the bytes are fetched from the same-host `file_url` (Basic Auth + device header sent),
    `file_path` is validated but never read from the local filesystem, and the size is
    checked before (announced) and after (received) the transfer. The write itself goes
    through `rest.ecrire_piece` (0600, no overwrite, forbidden extensions refused).
    """
    pid = str(piece_id or "")
    if "::" not in pid:
        raise ErreurConnecteur(i18n.t("msg.whatsapp.attachment_not_found", id=pid), statut=404)
    chat_partie, _sep, id_partie = pid.partition("::")
    chat_jid_nu = analyse.normaliser_jid(chat_partie)
    message_id = id_partie.strip()
    if not chat_jid_nu or not message_id or analyse.est_ignore(chat_jid_nu):
        raise ErreurConnecteur(i18n.t("msg.whatsapp.attachment_not_found", id=pid), statut=404)
    p = auth.parametres()
    statut, brut = auth.requete(
        "GET", "/message/%s/download" % urllib.parse.quote(message_id, safe=""),
        p=p, params={"phone": chat_jid_nu}, binaire=True,
        max_octets=rest.PIECE_MAX, opener=opener)
    texte = brut.strip()
    if texte[:1] == b"{":
        try:
            rep = json.loads(brut.decode("utf-8"))
        except (UnicodeDecodeError, ValueError) as e:
            raise ErreurConnecteur(
                i18n.t("msg.rest.reply_unreadable", statut=statut, cible="/message/download")) from e
        res = analyse.resultats_objet(rep)
        nom_fichier = str(res.get("filename") or "").strip()
        chemin_serveur = ""
        if res.get("file_path"):
            try:
                chemin_serveur = analyse.chemin_sur(res.get("file_path"))
            except ValueError as e:
                raise ErreurConnecteur(
                    i18n.t("msg.whatsapp.attachment_not_found", id=pid), statut=404) from e
        try:
            taille_attendue = int(res.get("file_size") or 0)
        except (TypeError, ValueError):
            taille_attendue = 0
        if taille_attendue > rest.PIECE_MAX:
            raise ErreurConnecteur(
                i18n.t("msg.rest.attachment_too_large", max=rest.PIECE_MAX // (1024 * 1024)))
        if not nom_fichier and chemin_serveur:
            nom_fichier = os.path.basename(chemin_serveur)
        if not nom_fichier:
            meta = _piece_trouvee(p, chat_jid_nu, str(ref_message), pid, opener=opener)
            nom_fichier = meta["nom"] if meta else "attachment"
        url_fichier = str(res.get("file_url") or "").strip()
        if not url_fichier and chemin_serveur:
            url_fichier = "/" + chemin_serveur
        if not url_fichier:
            raise ErreurConnecteur(i18n.t("msg.whatsapp.attachment_not_found", id=pid), statut=404)
        if not url_fichier.startswith(("http://", "https://")):
            url_fichier = urllib.parse.urljoin(p["url"].rstrip("/") + "/", url_fichier.lstrip("/"))
        # SSRF guard: same scheme, same effective port, same host (loopback spellings are
        # equivalent only at equal scheme/port), and a path without any `..` segment.
        try:
            rest.verifier_url(url_fichier)
        except ErreurConnecteur as e:
            raise ErreurConnecteur(i18n.t("msg.whatsapp.attachment_not_found", id=pid), statut=404) from e
        parties_base = urllib.parse.urlsplit(p["url"])
        parties_fichier = urllib.parse.urlsplit(url_fichier)

        def _port_effectif(parties):
            return parties.port or (443 if parties.scheme == "https" else 80)

        hote_base = (parties_base.hostname or "").lower()
        hote_fichier = (parties_fichier.hostname or "").lower()
        boucle = {"127.0.0.1", "localhost", "::1"}
        meme_hote = hote_fichier == hote_base or (hote_base in boucle and hote_fichier in boucle)
        segments = urllib.parse.unquote(parties_fichier.path or "").split("/")
        if (not hote_base or not meme_hote
                or parties_fichier.scheme != parties_base.scheme
                or _port_effectif(parties_fichier) != _port_effectif(parties_base)
                or ".." in segments):
            raise ErreurConnecteur(i18n.t("msg.whatsapp.attachment_not_found", id=pid), statut=404)
        _s2, octets = auth.requete("GET", url_fichier, p=p, binaire=True,
                                    max_octets=rest.PIECE_MAX, opener=opener)
        if taille_attendue and len(octets) != taille_attendue:
            raise ErreurConnecteur(i18n.t("msg.whatsapp.attachment_not_found", id=pid), statut=404)
        return rest.ecrire_piece(dossier, nom_fichier, octets), None
    # direct binary reply
    meta = _piece_trouvee(p, chat_jid_nu, str(ref_message), pid, opener=opener)
    if meta and meta.get("taille") and len(brut) != meta["taille"]:
        raise ErreurConnecteur(i18n.t("msg.whatsapp.attachment_not_found", id=pid), statut=404)
    nom_fichier = meta["nom"] if meta else "attachment"
    return rest.ecrire_piece(dossier, nom_fichier, brut), None


# ------------------------------------------------------------------ écritures

def _cle_idempotence(autorisation, ref):
    """Stable `Idempotency-Key` from the confirmed pre-flight (printable ASCII, <= 255)."""
    pf = str(getattr(autorisation, "preflight_id", "") or "")
    empreinte = hashlib.sha256(("%s|%s" % (pf, ref)).encode("utf-8")).hexdigest()[:20]
    cle = re.sub(r"[^A-Za-z0-9._-]", "-", "visum-%s-%s" % (pf, empreinte))
    return cle[:255]


def _poster_message(jid_nu, texte, autorisation, ref_auth, opener=None):
    """ONE `POST /send/message`; no replay. 2xx without `message_id` -> uncertain."""
    if refus_envoi():
        raise ErreurConnecteur(refus_envoi())
    corps_texte = str(texte or "")
    if not corps_texte.strip() or len(corps_texte) > TEXTE_MAX:
        raise _cible_invalide(ref_auth)
    statut, rep = auth.requete(
        "POST", "/send/message", {"phone": jid_nu, "message": corps_texte},
        ecriture=True, entetes={"Idempotency-Key": _cle_idempotence(autorisation, ref_auth)},
        opener=opener)
    res = analyse.resultats_objet(rep)
    mid = res.get("message_id") or (rep.get("message_id") if isinstance(rep, dict) else None) \
        or res.get("id")
    if not mid or not str(mid).strip():
        raise ErreurEnvoiIncertain(
            i18n.t("msg.rest.write_reply_unreadable", statut=statut, cible="/send/message"),
            statut=statut)
    return {"ref_message": PREFIXE + ":" + str(mid).strip(), "http": statut}


def envoyer_chat(chat_ref, contenu, html=False, *, autorisation=None, opener=None, images=()):
    """WRITE: one plain-text WhatsApp message in an existing chat. Pre-flight required."""
    base.exiger_autorisation(autorisation, "message", chat_ref)
    if images:
        raise ErreurConnecteur(i18n.t("msg.whatsapp.unsupported"))
    jid_nu = _jid_depuis_ref(chat_ref)
    if not jid_nu or analyse.est_ignore(jid_nu):
        raise _cible_invalide(chat_ref)
    return _poster_message(jid_nu, contenu, autorisation, chat_ref, opener=opener)


def envoyer_nouveau_chat(ref_pseudo, cible, contenu, *, autorisation=None, opener=None, images=()):
    """WRITE: first message to a person (no prior chat needed: GOWA routes by JID).

    One single `POST /send/message` (no separate creation call), so there is no
    half-created chat. Returns `{"chat_id", "ref_message", "http", "membres"}`.
    """
    base.exiger_autorisation(autorisation, "message", ref_pseudo)
    if images:
        raise ErreurConnecteur(i18n.t("msg.whatsapp.unsupported"))
    jid_nu = _jid_depuis_ref(cible)
    if not jid_nu or analyse.est_ignore(jid_nu):
        raise _cible_invalide(cible)
    res = _poster_message(jid_nu, contenu, autorisation, ref_pseudo, opener=opener)
    nom_cible = cible.get("nom") if isinstance(cible, dict) else None
    membres = _fusion_membres(
        [_membre_titulaire()] if _membre_titulaire() else [],
        [analyse.membre_depuis_jid(jid_nu, nom=nom_cible)])
    return {"chat_id": PREFIXE + ":" + jid_nu, "ref_message": res["ref_message"],
            "http": res["http"], "membres": membres}


def appels_prevus(cible):
    """What `--dry-run` shows without sending (one POST, no creation call)."""
    jid_nu = _jid_depuis_ref(cible) if cible else None
    return [{"methode": "POST", "chemin": "/send/message",
             "role": i18n.t("msg.whatsapp.call_send", cible=jid_nu or repr(cible)[:60]),
             "phone": jid_nu}]


# ------------------------------------------------------------------ capacités absentes

def _absent_ecriture(action, canal_ref, autorisation):
    base.exiger_autorisation(autorisation, action, canal_ref)
    raise ErreurConnecteur(i18n.t("msg.whatsapp.unsupported"))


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
    raise ErreurConnecteur(i18n.t("msg.whatsapp.unsupported"))
