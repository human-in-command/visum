"""Authentification Microsoft 365 : réglages de l'application, jeton, renouvellement.

Tout vit dans la base (`assistant/coffre.py`), plus aucun fichier à part :
- réglages `app` : TENANT_ID, CLIENT_ID (aucun secret d'application), posés par `connection --settings` ou repris de
  l'ancien `~/.config/m365/app.env` (Windows : `%APPDATA%\\m365\\`) ;
- jeton `jeton` : `access_token`, `refresh_token`, `expires_at`, `scope` (mêmes champs que l'ancien `token.json`, repris
  de même puis renommé `.migre`) ;
- renouvellement par refresh token, sous verrou (`jeton-m365.lock` à côté de la base, `plateforme.Verrou`) pour que deux
  processus (collecte et commande de l'agent) ne renouvellent pas en même temps ; le jeton est relu après avoir pris le
  verrou.

Jamais de jeton dans un message d'erreur, un log ou une valeur rendue. `droits()` ne lit que `scope` et
`expires_at`.
"""
import json
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone

from ... import coffre, i18n, plateforme
from ..base import ErreurConnecteur

PROVIDER = "m365"
CLES_APP = ("TENANT_ID", "CLIENT_ID")
MARGE_EXPIRATION = 120  # secondes : on renouvelle un peu avant
SCOPES_DEFAUT = ("openid profile offline_access email User.Read Calendars.Read Mail.Read Chat.Read "
                 "ChannelMessage.Read.All Channel.ReadBasic.All Team.ReadBasic.All Files.Read.All Sites.Read.All "
                 "Contacts.Read People.Read Tasks.Read Presence.Read Notes.Read Mail.Send Chat.ReadWrite "
                 "User.ReadBasic.All")
# ce que demande une connexion neuve (`assistant connexion`) : la liste fixe ci-dessus et les deux droits
# d'écriture dont l'application se sert (agenda, brouillons et mails) ; RIEN de plus : le tenant interdit le consentement
# utilisateur, un scope hors du consentement de l'administrateur bloquerait la connexion
SCOPES_CONNEXION = SCOPES_DEFAUT + " Calendars.ReadWrite Mail.ReadWrite"


class ErreurAuth(ErreurConnecteur):
    """Configuration absente, jeton absent/mort, renouvellement refusé : un login du titulaire peut être nécessaire."""
    code_defaut = "auth_requise"


def charger_env():
    """Réglages de l'application (TENANT_ID, CLIENT_ID), lus dans la base."""
    env = coffre.lire(PROVIDER, "app")
    if not env:
        raise ErreurAuth(i18n.m("msg.m365_auth.config_missing"))
    for k in CLES_APP:
        if not env.get(k):
            raise ErreurAuth(i18n.m("msg.m365_auth.setting_missing", key=k))
    return env


def jeton_expire(jeton, maintenant=None):
    maintenant = time.time() if maintenant is None else maintenant
    return maintenant >= jeton.get("expires_at", 0) - MARGE_EXPIRATION


def lire_jeton():
    jeton = coffre.lire(PROVIDER, "jeton")
    if jeton is None:
        raise ErreurAuth(i18n.m("msg.m365_auth.not_connected"))
    return jeton


def ecrire_jeton(jeton):
    coffre.ecrire(PROVIDER, "jeton", jeton)


def jeton_depuis_reponse(r, ancien=None):
    """Jeton à garder à partir d'une réponse OAuth ; garde l'ancien refresh token / scope si absents."""
    ancien = ancien or {}
    return {
        "access_token": r["access_token"],
        "refresh_token": r.get("refresh_token") or ancien.get("refresh_token"),
        "expires_at": time.time() + int(r.get("expires_in", 3600)),
        "scope": r.get("scope") or ancien.get("scope", ""),
    }


def _poster_oauth(url, donnees):
    """(statut, json). N'écrit jamais les données (elles contiennent le refresh token)."""
    corps = urllib.parse.urlencode(donnees).encode()
    req = urllib.request.Request(url, data=corps, method="POST")
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            brut, statut = r.read(), r.status
    except urllib.error.HTTPError as e:
        brut, statut = e.read(), e.code
    except urllib.error.URLError as e:
        raise ErreurAuth(i18n.t("msg.m365_auth.network", reason=e.reason), code_erreur="externe")
    try:
        return statut, json.loads(brut.decode() or "{}")
    except ValueError:
        return statut, {"error": i18n.t("msg.m365_auth.non_json_response", status=statut)}


def message_erreur_oauth(payload):
    """Texte lisible d'une erreur OAuth, sans jamais citer de jeton."""
    err = payload.get("error")
    if isinstance(err, dict):
        return "%s : %s" % (err.get("code", i18n.t("cli.erreur_defaut")), err.get("message", ""))
    desc = (payload.get("error_description") or "").split("\r\n")[0].split("\n")[0]
    return "%s (%s)" % (err, desc) if desc else str(err)


def renouveler(jeton, poster=_poster_oauth):
    env = charger_env()
    if not jeton.get("refresh_token"):
        raise ErreurAuth(i18n.t("msg.m365_auth.token_expired_login"))
    url = "https://login.microsoftonline.com/%s/oauth2/v2.0/token" % env["TENANT_ID"]
    statut, r = poster(url, {
        "grant_type": "refresh_token", "client_id": env["CLIENT_ID"],
        "refresh_token": jeton["refresh_token"], "scope": jeton.get("scope") or SCOPES_DEFAUT})
    if statut != 200:
        coffre.noter_refus(PROVIDER, jeton, r.get("error"))
        raise ErreurAuth(i18n.t("msg.m365_auth.refresh_refused", detail=message_erreur_oauth(r)), statut=statut)
    return jeton_depuis_reponse(r, jeton)


def jeton_acces(forcer=False):
    """Le jeton d'accès valable (renouvelé si besoin). `forcer` : renouveler même s'il paraît valable (après un 401)."""
    jeton = lire_jeton()
    if not forcer and not jeton_expire(jeton):
        return jeton["access_token"]
    with plateforme.Verrou(coffre.chemin_verrou(PROVIDER), bloquant=True):
        actuel = lire_jeton()
        # un autre processus a peut-être renouvelé pendant l'attente du verrou
        if actuel.get("access_token") != jeton.get("access_token") and not jeton_expire(actuel):
            return actuel["access_token"]
        nouveau = renouveler(actuel)
        ecrire_jeton(nouveau)
        return nouveau["access_token"]


def _iso_utc(epoch):
    return datetime.fromtimestamp(epoch, timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def _scope_court(s):
    """'https://graph.microsoft.com/Mail.Read' -> 'Mail.Read'."""
    return s.rsplit("/", 1)[-1]


def droits(maintenant=None):
    """{"valide","expire_le","scopes","erreur"} d'après le jeton en base. Ne rend ni ne journalise le jeton.

    `valide` : le jeton se lit ET (l'accès n'est pas expiré OU un refresh token permet de le renouveler).
    `expire_le` : expiration du jeton d'ACCÈS (UTC ISO) ; il se renouvelle seul tant que `valide`.
    `scopes` : champ `scope` du jeton, noms courts, triés (c'est la vérité des droits, pas la constante du code).
    """
    try:
        jeton = lire_jeton()
    except ErreurAuth as e:
        return {"valide": False, "expire_le": None, "scopes": [], "erreur": str(e)}
    scopes = sorted({_scope_court(s) for s in (jeton.get("scope") or "").split()})
    exp = jeton.get("expires_at")
    expire_le = _iso_utc(exp) if isinstance(exp, (int, float)) else None
    renouvelable = bool(jeton.get("refresh_token"))
    valide = bool(jeton.get("access_token")) and (not jeton_expire(jeton, maintenant) or renouvelable)
    erreur = coffre.texte_refus(PROVIDER, jeton)
    if erreur:
        valide = False
    elif not valide:
        erreur = i18n.t("msg.m365_auth.token_expired") if jeton.get("access_token") else i18n.t("msg.m365_auth.token_empty")
    return {"valide": valide, "expire_le": expire_le, "scopes": scopes, "erreur": erreur}
