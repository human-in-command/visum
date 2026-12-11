"""Authentification Google (OAuth 2.0, application « de bureau ») : réglages, jeton, renouvellement.

Tout vit dans la base (`assistant/coffre.py`), plus aucun fichier à part :
- réglages `app` : CLIENT_ID et CLIENT_SECRET du client OAuth du titulaire ; `ENVOI=brouillon` (défaut) ou `direct` ;
  posés par `connection --settings` ou repris de l'ancien `~/.config/assistant/gmail/app.env` ;
- jeton `jeton` : access_token, refresh_token, expires_at, scope (repris de l'ancien `token.json`, renommé `.migre`) ;
- verrou `jeton-gmail[-<compte>].lock` à côté de la base : un seul renouvellement à la fois.

Deux comptes Gmail : chacun a ses lignes en base, sous le slug de son `[compte.<slug>]` (`coffre.pour_compte`).
Jamais de jeton ni de secret client dans un message d'erreur, un log ou une valeur rendue.
"""
import json
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone

from ... import coffre, i18n, plateforme
from ..base import ErreurConnecteur

PROVIDER = "gmail"
URL_JETON = "https://oauth2.googleapis.com/token"
# lecture + brouillons/envoi (`gmail.compose`) + agendas Google (`calendar`)
SCOPE_CALENDAR = "https://www.googleapis.com/auth/calendar"
SCOPES = (
    "https://www.googleapis.com/auth/gmail.readonly",
    "https://www.googleapis.com/auth/gmail.compose",
    SCOPE_CALENDAR,
)
MARGE_EXPIRATION = 120


class ErreurAuth(ErreurConnecteur):
    """Configuration absente, jeton absent ou mort, renouvellement refusé : une connexion du titulaire est nécessaire."""
    code_defaut = "auth_requise"


def lire_env():
    """Réglages de l'application (dict, vide s'il n'y en a pas)."""
    return dict(coffre.lire(PROVIDER, "app") or {})


def charger_env():
    env = lire_env()
    for k in ("CLIENT_ID", "CLIENT_SECRET"):
        if not env.get(k):
            raise ErreurAuth(i18n.m("msg.gmail_auth.env_missing", key=k))
    return env


def envoi_direct():
    """Vrai SEULEMENT si les réglages disent `ENVOI=direct`. Tout le reste (absent, faute de frappe) : mode brouillon."""
    return str(lire_env().get("ENVOI", "")).strip().lower() == "direct"


def jeton_expire(jeton, maintenant=None):
    maintenant = time.time() if maintenant is None else maintenant
    return maintenant >= jeton.get("expires_at", 0) - MARGE_EXPIRATION


def lire_jeton():
    jeton = coffre.lire(PROVIDER, "jeton")
    if jeton is None:
        raise ErreurAuth(i18n.m("msg.gmail_auth.not_connected"))
    return jeton


def ecrire_jeton(jeton):
    coffre.ecrire(PROVIDER, "jeton", jeton)


def jeton_depuis_reponse(r, ancien=None):
    ancien = ancien or {}
    return {"access_token": r["access_token"], "refresh_token": r.get("refresh_token") or ancien.get("refresh_token"),
            "expires_at": time.time() + int(r.get("expires_in", 3600)), "scope": r.get("scope") or ancien.get("scope", "")}


def poster_oauth(url, donnees):
    """(statut, json). N'écrit jamais les données (elles portent le secret et le refresh token)."""
    req = urllib.request.Request(url, data=urllib.parse.urlencode(donnees).encode(), method="POST")
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            brut, statut = r.read(), r.status
    except urllib.error.HTTPError as e:
        brut, statut = e.read(), e.code
    except urllib.error.URLError as e:
        raise ErreurAuth(i18n.t("msg.gmail_auth.network", detail=e.reason), code_erreur="externe")
    except TimeoutError:
        raise ErreurAuth(i18n.t("msg.gmail_auth.network_timeout"), code_erreur="externe")
    try:
        return statut, json.loads(brut.decode() or "{}")
    except ValueError:
        return statut, {"error": i18n.t("msg.gmail_auth.not_json_http", status=statut)}


def message_erreur_oauth(payload):
    desc = (payload.get("error_description") or "").split("\n")[0].strip()
    return "%s (%s)" % (payload.get("error"), desc) if desc else str(payload.get("error"))


def renouveler(jeton, poster=None):
    env = charger_env()
    if not jeton.get("refresh_token"):
        raise ErreurAuth(i18n.m("msg.gmail_auth.expired_no_refresh_relaunch"))
    statut, r = (poster or poster_oauth)(URL_JETON, {
        "grant_type": "refresh_token", "client_id": env["CLIENT_ID"], "client_secret": env["CLIENT_SECRET"],
        "refresh_token": jeton["refresh_token"]})
    if statut != 200 or not r.get("access_token"):
        coffre.noter_refus(PROVIDER, jeton, r.get("error"))
        raise ErreurAuth(i18n.m("msg.gmail_auth.renewal_refused", detail=message_erreur_oauth(r)), statut=statut)
    return jeton_depuis_reponse(r, jeton)


def jeton_acces(forcer=False):
    jeton = lire_jeton()
    if not forcer and not jeton_expire(jeton):
        return jeton["access_token"]
    with plateforme.Verrou(coffre.chemin_verrou(PROVIDER), bloquant=True):
        actuel = lire_jeton()
        if actuel.get("access_token") != jeton.get("access_token") and not jeton_expire(actuel):
            return actuel["access_token"]       # un autre processus l'a renouvelé pendant l'attente
        nouveau = renouveler(actuel)
        ecrire_jeton(nouveau)
        return nouveau["access_token"]


def a_scope_agenda(jeton=None):
    """Vrai si le jeton porte le droit Google Calendar (`calendar` ou `calendar.events`)."""
    if jeton is None:
        try:
            jeton = lire_jeton()
        except ErreurAuth:
            return False
    bruts = (jeton.get("scope") or "").split()
    courts = {s.rsplit("/", 1)[-1] for s in bruts}
    return SCOPE_CALENDAR in bruts or bool({"calendar", "calendar.events"} & courts)


def droits(maintenant=None):
    """{"valide","expire_le","scopes","erreur","agenda_actif",...} d'après le jeton en base, sans jamais le rendre."""
    try:
        jeton = lire_jeton()
    except ErreurAuth as e:
        return {"valide": False, "expire_le": None, "scopes": [], "agenda_actif": False, "erreur": str(e)}
    scopes = sorted({s.rsplit("/", 1)[-1] for s in (jeton.get("scope") or "").split()})
    exp = jeton.get("expires_at")
    expire_le = datetime.fromtimestamp(exp, timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ") \
        if isinstance(exp, (int, float)) else None
    valide = bool(jeton.get("access_token")) and (not jeton_expire(jeton, maintenant) or bool(jeton.get("refresh_token")))
    refus = coffre.texte_refus(PROVIDER, jeton)
    valide = valide and not refus
    agenda_ok = a_scope_agenda(jeton)
    res = {"valide": valide, "expire_le": expire_le, "scopes": scopes, "agenda_actif": agenda_ok,
           "erreur": None if valide else refus or i18n.t("msg.gmail_auth.expired_no_refresh")}
    if valide and not agenda_ok:
        res["avertissement"] = i18n.m("msg.gmail_auth.calendar_scope_missing")
    return res
