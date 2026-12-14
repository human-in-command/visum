"""Settings, rights and pairing for the WhatsApp (GOWA) connector, in the SQLite vault (`coffre.py`).

App settings (`coffre.lire("whatsapp", "app")`): `WHATSAPP_URL`, `WHATSAPP_USER`,
`WHATSAPP_PASSWORD`, `WHATSAPP_DEVICE`, `WHATSAPP_PHONE`, `ENVOI`. HTTP goes ONLY through
the shared stdlib client (`connecteurs/rest.py`): optional Basic Auth and, when a device
slot is configured, the `X-Device-Id: <WHATSAPP_DEVICE>` header.

Absolute rule: the password, the pairing code and the auth/device headers are never
returned by `droits()`, never logged, and never included in an error message. The pairing
code itself is returned ONCE to the owner by `connexion()` so they can type it on their
phone; it is never stored in the vault or the database.
"""
import urllib.parse

from . import analyse
from ... import coffre, i18n
from ...noyau import telephone as telephone_mod
from .. import rest
from ..base import ErreurConnecteur

PROVIDER = "whatsapp"

# English instruction shown with the pairing code (the owner types it on the phone).
INSTRUCTION_APPARIAGE = (
    "On the phone: WhatsApp > Linked devices > Link a device > "
    "Link with phone number instead, then enter the pairing code."
)


class ErreurAuth(ErreurConnecteur):
    """WhatsApp (GOWA) settings missing/invalid, or pairing refused: the owner must act."""
    code_defaut = "auth_requise"


def lire_env():
    """Raw app settings from the vault (upper-case keys, "" when absent); {} when none. Never raises."""
    vals = coffre.lire(PROVIDER, "app") or {}
    return {str(k).strip().upper(): ("" if v is None else str(v)) for k, v in vals.items()}


def parametres():
    """Normalized settings incl. in-memory secrets (NEVER display). Raises `ErreurAuth`/`ErreurConnecteur`."""
    raw = lire_env()
    url = raw.get("WHATSAPP_URL", "").strip()
    if not url:
        raise ErreurAuth(i18n.m("msg.whatsapp.settings_missing", cles="WHATSAPP_URL"))
    url = rest.verifier_url(url).rstrip("/")
    user = raw.get("WHATSAPP_USER", "").strip()
    mot_de_passe = raw.get("WHATSAPP_PASSWORD", "")
    auth = (user, mot_de_passe) if (user or mot_de_passe) else None
    return {
        "url": url,
        "auth": auth,
        "device_id": raw.get("WHATSAPP_DEVICE", "").strip(),
        "telephone": telephone_mod.essayer(raw.get("WHATSAPP_PHONE", "")),
        "envoi": (raw.get("ENVOI") or "brouillon").strip().lower(),
    }


def envoi_direct():
    """True only when settings say `ENVOI=direct` (safe default: draft/closed)."""
    try:
        return parametres()["envoi"] == "direct"
    except ErreurConnecteur:
        return False


def refus_envoi():
    """Why sending is closed (draft mode), or None. Contract helper (`base.py`)."""
    return None if envoi_direct() else i18n.m("msg.whatsapp.send_disabled")


def droits():
    """Contract `base.py`: configuration state without ever exposing a secret."""
    try:
        p = parametres()
    except ErreurConnecteur as e:
        return {"valide": False, "expire_le": None, "scopes": [], "erreur": str(e)}
    scopes = ["whatsapp:read"]
    if p["envoi"] == "direct":
        scopes.append("whatsapp:send")
    return {
        "valide": True,
        "expire_le": None,
        "scopes": scopes,
        "erreur": None,
        "compte": p["telephone"],
        "envoi": p["envoi"],
    }


def entetes_appareil(p, extra=None):
    """Headers for one request: `X-Device-Id` only when a device slot is configured (pure)."""
    hdrs = {}
    if p and p.get("device_id"):
        hdrs["X-Device-Id"] = p["device_id"]
    hdrs.update({str(k): str(v) for k, v in (extra or {}).items()})
    return hdrs


def requete(methode, chemin, corps=None, *, p=None, ecriture=False, binaire=False,
            max_octets=None, entetes=None, params=None, opener=None, delai=rest.DELAI_DEFAUT):
    """ONE HTTP request through `rest.py` (no redirect, no proxy, no replay).

    `chemin` is a GOWA path (`/chats`, …) joined to `WHATSAPP_URL`, or an absolute
    http(s) URL (same-host file downloads). Returns `rest.requete`'s `(statut, donnees)`.
    """
    p = p or parametres()
    if str(chemin).startswith(("http://", "https://")):
        url = str(chemin)
    else:
        url = p["url"].rstrip("/") + "/" + str(chemin).lstrip("/")
    if params:
        requete_q = urllib.parse.urlencode(
            {k: v for k, v in params.items() if v is not None}, doseq=True)
        if requete_q:
            url += ("&" if "?" in url else "?") + requete_q
    kw = {}
    if max_octets is not None:
        kw["max_octets"] = max_octets
    return rest.requete(methode, url, auth=p["auth"], entetes=entetes_appareil(p, entetes),
                        corps=corps, ecriture=ecriture, binaire=binaire, opener=opener,
                        delai=delai, **kw)


def _etat_appareil(p, opener=None):
    """Session state of the configured device (or of every slot when none is configured).

    Returns `(connecte, device_id, jid_nu_ou_None, appareils)`; `appareils` is filled only
    in the list fallback. Pure read (ecriture=False).
    """
    if p.get("device_id"):
        _, rep = requete("GET", "/devices/%s/status" % urllib.parse.quote(p["device_id"], safe=""),
                         p=p, opener=opener)
        res = analyse.resultats_objet(rep)
        # whatsmeow `is_connected` only means the socket is up: pairing is done only when logged in.
        connecte = bool(res.get("is_logged_in"))
        return connecte, str(res.get("device_id") or p["device_id"]), analyse.normaliser_jid(res.get("jid")) or None, []
    _, rep = requete("GET", "/devices", p=p, params={"limit": 100, "offset": 0}, opener=opener)
    data, _pag = analyse.extraire_resultats(rep)
    appareils = []
    for item in data:
        if not isinstance(item, dict):
            continue
        etat = str(item.get("state") or "")
        appareils.append({
            "id": str(item.get("id") or item.get("device_id") or ""),
            "connecte": etat == "logged_in",
            "etat": etat or None,
            "jid": analyse.normaliser_jid(item.get("jid")) or None,
        })
    connecte = any(a["connecte"] for a in appareils)
    premier = next((a for a in appareils if a["id"]), None)
    return connecte, (premier["id"] if premier else ""), (premier["jid"] if premier else None), appareils


def connexion(etat=False, opener=None, **_injections):
    """`visum connection` flow for WhatsApp (GOWA).

    - `etat=True`: read-only session check (`GET /devices/{id}/status`, or `GET /devices`
      when no slot is configured).
    - `etat=False`: QR-free pairing. An already paired/connected device returns at once;
      otherwise `POST /devices/{device_id}/login/code` with `{"phone": …}` yields a pairing
      code returned ONCE with `consigne` — never stored, never logged. With no configured
      slot, the first known slot is used (a new slot is created only when none exists).
    """
    d = droits()
    if not d["valide"]:
        return {"connecte": False, "droits": d, "erreur": d["erreur"]}
    p = parametres()
    if etat:
        connecte, device_id, jid_nu, appareils = _etat_appareil(p, opener=opener)
        retour = {"connecte": connecte, "appareil": device_id or None, "jid": jid_nu, "droits": d}
        if appareils:
            retour["appareils"] = appareils
        return retour

    connecte, device_id, _jid, _appareils = _etat_appareil(p, opener=opener)
    if connecte:
        return {"connecte": True, "appairage": False, "appareil": device_id or None, "droits": d}
    telephone = p["telephone"]
    if not telephone:
        raise ErreurAuth(i18n.m("msg.whatsapp.pairing_needed"))
    if not device_id:
        try:
            _, rep = requete("POST", "/devices", {}, p=p, opener=opener)
        except ErreurConnecteur as e:
            detail = ("HTTP %s" % e.statut) if getattr(e, "statut", None) else (e.code_erreur or type(e).__name__)
            raise ErreurAuth(i18n.m("msg.whatsapp.pairing_failed", detail=detail)) from e
        res = analyse.resultats_objet(rep)
        device_id = str(res.get("device_id") or res.get("id") or "")
        if not device_id:
            raise ErreurAuth(i18n.m("msg.whatsapp.pairing_failed", detail="no_device"))
    chiffres = telephone.lstrip("+")
    try:
        _, rep = requete("POST", "/devices/%s/login/code" % urllib.parse.quote(device_id, safe=""),
                         {"phone": chiffres}, p=p, opener=opener)
    except ErreurConnecteur as e:
        detail = ("HTTP %s" % e.statut) if getattr(e, "statut", None) else (e.code_erreur or type(e).__name__)
        raise ErreurAuth(i18n.m("msg.whatsapp.pairing_failed", detail=detail)) from e
    res = analyse.resultats_objet(rep)
    code = res.get("pair_code") or res.get("pairing_code") or res.get("code_appairage")
    code = str(code).strip() if code else ""
    if not code:
        raise ErreurAuth(i18n.m("msg.whatsapp.pairing_failed", detail="no_code"))
    return {
        "connecte": False,
        "appairage": True,
        "code_appairage": code,
        "consigne": INSTRUCTION_APPARIAGE,
        "appareil": device_id,
        "droits": d,
    }
