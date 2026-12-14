"""Settings, rights and read-only bridge status for the Google Messages connector (`coffre.py`).

App settings (`coffre.lire("gmessages", "app")`): `GMESSAGES_URL`, `GMESSAGES_TOKEN`,
`GMESSAGES_PHONE`, `ENVOI`. HTTP goes ONLY through the shared stdlib client
(`connecteurs/rest.py`) with mandatory `Authorization: Bearer <GMESSAGES_TOKEN>`.

Absolute rules:
- `GMESSAGES_TOKEN` and the `Authorization` header are never returned by `droits()`,
  never returned by `connexion()`, never logged, and never included in an error message.
- Pairing is CLI-only on the bridge host (`visum-gmessages-bridge pair`), never over HTTP.
"""
import urllib.parse

from . import analyse
from ... import coffre, i18n
from ...noyau import telephone as telephone_mod
from .. import rest
from ..base import ErreurConnecteur

PROVIDER = "gmessages"
_CLES_REQUISES = ("GMESSAGES_URL", "GMESSAGES_TOKEN")


class ErreurAuth(ErreurConnecteur):
    """Google Messages settings missing/invalid, or bridge session unpaired/revoked."""
    code_defaut = "auth_requise"


def lire_env():
    """Raw app settings from the vault (upper-case keys, "" when absent); {} when none. Never raises."""
    vals = coffre.lire(PROVIDER, "app") or {}
    return {str(k).strip().upper(): ("" if v is None else str(v)) for k, v in vals.items()}


def parametres():
    """Normalized settings incl. in-memory Bearer token (NEVER display). Raises `ErreurAuth`/`ErreurConnecteur`."""
    raw = lire_env()
    manquantes = [c for c in _CLES_REQUISES if not raw.get(c, "").strip()]
    if manquantes:
        raise ErreurAuth(i18n.m("msg.gmessages.settings_missing", cles=", ".join(manquantes)))
    url = rest.verifier_url(raw.get("GMESSAGES_URL", "")).rstrip("/")
    token = raw.get("GMESSAGES_TOKEN", "").strip()
    return {
        "url": url,
        "token": token,
        "telephone": telephone_mod.essayer(raw.get("GMESSAGES_PHONE", "")),
        "envoi": (raw.get("ENVOI") or "brouillon").strip().lower(),
    }


def envoi_direct():
    """True only when settings say `ENVOI=direct` (safe default: closed)."""
    try:
        return parametres()["envoi"] == "direct"
    except ErreurConnecteur:
        return False


def refus_envoi():
    """Why sending is closed, or None when `ENVOI=direct`. Contract helper (`base.py`)."""
    return None if envoi_direct() else i18n.m("msg.gmessages.send_disabled")


def droits():
    """Contract `base.py`: configuration state without ever exposing the Bearer token."""
    try:
        p = parametres()
    except ErreurConnecteur as e:
        return {"valide": False, "expire_le": None, "scopes": [], "erreur": str(e)}
    scopes = ["gmessages:read"]
    if p["envoi"] == "direct":
        scopes.append("gmessages:send")
    return {
        "valide": True,
        "expire_le": None,
        "scopes": scopes,
        "erreur": None,
        "compte": p["telephone"],
        "envoi": p["envoi"],
    }


def requete(methode, chemin, corps=None, *, p=None, ecriture=False, binaire=False,
            max_octets=None, entetes=None, params=None, opener=None, delai=rest.DELAI_DEFAUT,
            avec_entetes=False):
    """ONE HTTP request to the configured bridge through `rest.py` (no redirect, no proxy, no replay).

    `chemin` is always a relative bridge route (`/status`, `/chats`, ...) joined to
    `GMESSAGES_URL`, so credentials can never be sent to another host.
    """
    p = p or parametres()
    url = p["url"].rstrip("/") + "/" + str(chemin).lstrip("/")
    if params:
        requete_q = urllib.parse.urlencode(
            {k: v for k, v in params.items() if v is not None}, doseq=True)
        if requete_q:
            url += ("&" if "?" in url else "?") + requete_q
    kw = {}
    if max_octets is not None:
        kw["max_octets"] = max_octets
    return rest.requete(methode, url, auth="Bearer " + p["token"], entetes=entetes,
                        corps=corps, ecriture=ecriture, binaire=binaire, opener=opener,
                        delai=delai, avec_entetes=avec_entetes, **kw)


def _telephones_sims(res):
    """Normalized E.164 numbers advertised in `GET /status` `results.sims` (pure)."""
    tels = []
    for sim in (res or {}).get("sims") or ():
        if not isinstance(sim, dict):
            continue
        tel = analyse.telephone_participant(sim.get("phone_number"), sim.get("formatted_number"), "phone")
        if tel and tel not in tels:
            tels.append(tel)
    return tels


def connexion(etat=False, opener=None, **_injections):
    """`visum connection` flow for Google Messages (read-only `GET /status`; pairing is bridge-CLI only).

    - `etat=True`: returns bridge/session state cleanly even when unpaired, disconnected or revoked.
    - `etat=False`: returns connected status when ready; raises `ErreurAuth` (exit 7) when unpaired
      or revoked, or `ErreurConnecteur` (exit 4) when disconnected or phone is unreachable.
    """
    d = droits()
    if not d["valide"]:
        return {"connecte": False, "droits": d, "erreur": d["erreur"]}
    p = parametres()
    _statut, rep = requete("GET", "/status", p=p, opener=opener)
    res = analyse.resultats_objet(rep)
    bridge_state = str(res.get("state") or "unknown").strip().lower()
    paired = bool(res.get("paired"))
    logged_in = bool(res.get("logged_in"))
    connected = bool(res.get("connected"))
    phone_responding = bool(res.get("phone_responding"))
    revoked = bool(res.get("session_revoked")) or bridge_state == "revoked"
    connecte = paired and logged_in and connected and phone_responding and bridge_state == "connected" and not revoked
    retour = {
        "connecte": connecte,
        "bridge_state": bridge_state,
        "paired": paired,
        "phone_responding": phone_responding,
        "bridge_read_only": bool(res.get("read_only_mode")),
        "sims": _telephones_sims(res),
        "droits": d,
    }
    if res.get("is_default_sms_app") is not None:
        retour["default_sms_app"] = bool(res.get("is_default_sms_app"))
    if etat or connecte:
        return retour
    if revoked or not paired or bridge_state == "unpaired":
        raise ErreurAuth(i18n.m("msg.gmessages.pairing_needed"))
    raise ErreurConnecteur(i18n.t("msg.gmessages.bridge_unavailable", state=bridge_state))
