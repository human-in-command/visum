"""Réglages et secret du connecteur SMS Gateway, dans la base (`assistant/coffre.py`).

Réglages `app` : `SMS_GATEWAY_URL`, `SMS_GATEWAY_USER`, `SMS_GATEWAY_PASSWORD`, `SMS_GATEWAY_PHONE`, `ENVOI`.
HTTP uniquement via `assistant/connecteurs/rest.py` (authentification Basic construite par `rest.requete`).

Règle absolue : le mot de passe et l'en-tête `Authorization` ne sont JAMAIS renvoyés par `droits()`,
jamais journalisés et jamais inclus dans un message d'erreur.
"""
from ... import coffre, i18n
from ...noyau import telephone
from .. import rest
from ..base import ErreurConnecteur

PROVIDER = "sms_gateway"

# Ouvrant HTTP injecté par les tests purs (même convention que `rest.requete(opener=...)`) ; None = ouvreur réel.
_opener = None

_CLES_REQUISES = ("SMS_GATEWAY_URL", "SMS_GATEWAY_USER", "SMS_GATEWAY_PASSWORD")


class ErreurAuth(ErreurConnecteur):
    """Configuration SMS Gateway absente ou invalide."""
    code_defaut = "auth_requise"


def lire_env():
    """Réglages en base (clés en majuscules). Lève `ErreurAuth` s'il n'y en a aucun."""
    vals = coffre.lire(PROVIDER, "app")
    if not vals:
        manquantes = ", ".join(_CLES_REQUISES)
        raise ErreurAuth(i18n.m("msg.sms_gateway.settings_missing", cles=manquantes), code_erreur="auth_requise")
    return {str(k).strip().upper(): ("" if v is None else str(v)) for k, v in vals.items()}


def parametres():
    """Paramètres normalisés (mot de passe en mémoire pour l'appel HTTP ; NE JAMAIS afficher)."""
    raw = lire_env()
    manquantes = [c for c in _CLES_REQUISES if not (raw.get(c) or "").strip()]
    if manquantes:
        raise ErreurAuth(i18n.m("msg.sms_gateway.settings_missing", cles=", ".join(manquantes)),
                         code_erreur="auth_requise")
    url = rest.verifier_url(raw.get("SMS_GATEWAY_URL", "")).rstrip("/")
    envoi = (raw.get("ENVOI") or "").strip().lower()
    user = raw.get("SMS_GATEWAY_USER", "").strip()
    mot_de_passe = raw.get("SMS_GATEWAY_PASSWORD", "")
    phone = (raw.get("SMS_GATEWAY_PHONE") or "").strip()
    return {
        "url": url,
        "SMS_GATEWAY_URL": url,
        "user": user,
        "SMS_GATEWAY_USER": user,
        "password": mot_de_passe,
        "SMS_GATEWAY_PASSWORD": mot_de_passe,
        "phone": phone,
        "SMS_GATEWAY_PHONE": phone,
        "envoi": envoi,
        "ENVOI": envoi,
    }


def envoi_direct():
    """Vrai uniquement si les réglages disent `ENVOI=direct` (défaut sûr : aucun envoi)."""
    try:
        return parametres()["envoi"] == "direct"
    except ErreurConnecteur:
        return False


def refus_envoi():
    """Pourquoi l'envoi est fermé, ou None si `ENVOI=direct` (titulaire seul ouvre l'envoi direct)."""
    return None if envoi_direct() else i18n.m("msg.sms_gateway.send_disabled")


def droits():
    """Contrat `connecteurs/base.py` : état de la configuration sans jamais exposer aucun secret."""
    try:
        p = parametres()
    except ErreurConnecteur as e:
        return {"valide": False, "expire_le": None, "scopes": [], "erreur": str(e)}
    scopes = ["sms:read"]
    if p["envoi"] == "direct":
        scopes.append("sms:send")
    tel = telephone.essayer(p["phone"]) if p["phone"] else None
    return {
        "valide": True,
        "expire_le": None,
        "scopes": scopes,
        "erreur": None,
        "envoi": p["envoi"],
        "telephone": tel,
    }


def connexion(etat=False, opener=None, **_injections):
    """Contrôle du connecteur : `etat=True` = état de configuration seul, sans réseau ;
    sinon lecture seule `GET /health` (repli `GET /inbox?limit=1` si la route de santé est absente)."""
    d = droits()
    if etat or not d["valide"]:
        return {"connecte": bool(d["valide"] and etat), "droits": d} if etat else {"connecte": False, "droits": d}
    p = parametres()
    op = opener if opener is not None else _opener
    auth = (p["user"], p["password"])
    try:
        _statut, data = rest.requete("GET", p["url"] + "/health", auth=auth, opener=op)
    except ErreurConnecteur as e:
        if getattr(e, "statut", None) == 404:
            try:
                _statut, data = rest.requete("GET", p["url"] + "/inbox?limit=1", auth=auth, opener=op)
            except ErreurConnecteur as e2:
                raise ErreurConnecteur(
                    i18n.t("msg.sms_gateway.health_failed", detail="HTTP %s" % e2.statut if e2.statut else type(e2).__name__),
                    statut=e2.statut, code_erreur=e2.code_erreur, retry_after=e2.retry_after) from e2
        else:
            raise ErreurConnecteur(
                i18n.t("msg.sms_gateway.health_failed", detail="HTTP %s" % e.statut if e.statut else type(e).__name__),
                statut=e.statut, code_erreur=e.code_erreur, retry_after=e.retry_after) from e
    if isinstance(data, dict) and str(data.get("status") or "").lower() == "fail":
        raise ErreurConnecteur(i18n.t("msg.sms_gateway.health_failed", detail="fail"))
    return {
        "connecte": True,
        "droits": d,
        "envoi": p["envoi"],
        "sante": data if isinstance(data, dict) else {},
    }
