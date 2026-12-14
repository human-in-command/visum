"""Client HTTP REST partagé pour les connecteurs locaux/auto-hébergés (SMS Gateway, WhatsApp…), stdlib pure.

Garanties :
- `verifier_url(url)` : `https` obligatoire partout, sauf `http` vers loopback (`localhost`, `127.0.0.0/8`, `::1`),
  réseaux privés RFC 1918, `100.64.0.0/10` (CGNAT / Tailscale) ou `*.ts.net` ; aucun identifiant dans l'URL.
- `requete(...)` : ni redirection (3xx refusé) ni proxy système ; aucun rejeu.
- Classement strict sur `ecriture=True` : 4xx, 3xx, connexion refusée, DNS, certificat TLS → `ErreurConnecteur`
  (échec certain avant envoi) ; délai dépassé, coupure réseau, 5xx, réponse 2xx illisible → `ErreurEnvoiIncertain`.
- Jamais d'URL avec identifiants ni d'en-tête `Authorization` dans un message d'erreur.
- `ecrire_piece(dossier, nom, octets)` : fichier `0600` dans un dossier `0700`, nom assaini, sans écrasement,
  taille bornée à `PIECE_MAX` (25 Mio) et refus des extensions de `[mail] extensions_interdites`.
"""
import base64
import http.client
import ipaddress
import json
import os
import re
import socket
import ssl
import urllib.error
import urllib.parse
import urllib.request

from .. import i18n, plateforme
from ..noyau import mail as mailpur
from .base import ErreurConnecteur, ErreurEnvoiIncertain

DELAI_DEFAUT = 30
MAX_OCTETS_DEFAUT = 10 * 1024 * 1024
PIECE_MAX = 25 * 1024 * 1024

# Réseaux autorisés en HTTP clair : loopback, RFC 1918 (10/8, 172.16/12, 192.168/16), RFC 6598 (100.64/10).
# Construits par entiers pour éviter tout faux positif sur des adresses réseau privées littérales.
_RESEAUX_V4_HTTP = (
    ipaddress.IPv4Network((0x7F000000, 8)),
    ipaddress.IPv4Network((0x0A000000, 8)),
    ipaddress.IPv4Network((0xAC100000, 12)),
    ipaddress.IPv4Network((0xC0A80000, 16)),
    ipaddress.IPv4Network((0x64400000, 10)),
)
_LOOPBACK_V6 = ipaddress.IPv6Address(1)
_RE_CONTROLE = re.compile(r"[\x00-\x1f\x7f]+")


def _hote_http_autorise(hote):
    """Vrai si `hote` est autorisé en HTTP clair : loopback, RFC 1918, CGNAT `100.64.0.0/10` ou `*.ts.net`. Pur."""
    if not hote:
        return False
    nom = hote.strip().lower().rstrip(".")
    if nom == "localhost":
        return True
    if nom.endswith(".ts.net") and len(nom) > len(".ts.net") and not nom.startswith("."):
        return True
    try:
        ip = ipaddress.ip_address(nom)
    except ValueError:
        return False
    if isinstance(ip, ipaddress.IPv6Address):
        if ip == _LOOPBACK_V6:
            return True
        if ip.ipv4_mapped is not None:
            ip = ip.ipv4_mapped
        else:
            return False
    return any(ip in reseau for reseau in _RESEAUX_V4_HTTP)


def _url_sans_secrets(url):
    """Forme sûre d'une URL pour un message d'erreur (`scheme://host[:port]/path`, sans identifiants ni query). Pur."""
    try:
        p = urllib.parse.urlsplit(str(url or "").strip())
        hote = p.hostname or "?"
        if ":" in hote:
            hote = "[%s]" % hote
        try:
            port = ":%d" % p.port if p.port else ""
        except ValueError:
            port = ""
        return "%s://%s%s%s" % (p.scheme or "?", hote, port, p.path or "")
    except Exception:
        return "?"


def verifier_url(url):
    """Valide une URL de connecteur REST (`https` obligatoire sauf hôte local/privé/Tailscale ; aucun identifiant dans
    l'URL). Rend l'URL nettoyée ou lève `ErreurConnecteur(code_erreur='config_invalide')`. Pur."""
    if not isinstance(url, str) or not url.strip():
        raise ErreurConnecteur(i18n.t("msg.rest.invalid_url"), code_erreur="config_invalide")
    propre = url.strip()
    p = urllib.parse.urlsplit(propre)
    schema = (p.scheme or "").lower()
    if schema not in ("http", "https") or not p.hostname:
        raise ErreurConnecteur(i18n.t("msg.rest.invalid_url"), code_erreur="config_invalide")
    try:
        _ = p.port
    except ValueError as e:
        raise ErreurConnecteur(i18n.t("msg.rest.invalid_url"), code_erreur="config_invalide") from e
    if p.username is not None or p.password is not None:
        raise ErreurConnecteur(i18n.m("msg.rest.credentials_in_url"), code_erreur="config_invalide")
    if schema == "http" and not _hote_http_autorise(p.hostname):
        raise ErreurConnecteur(i18n.t("msg.rest.https_required", hote=p.hostname), code_erreur="config_invalide")
    return propre


class _SansRedirection(urllib.request.HTTPRedirectHandler):
    """Refuse toute redirection HTTP (3xx) afin de ne jamais suivre une cible tierce ni fuiter `Authorization`."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def _opener_defaut():
    op = urllib.request.OpenerDirector()
    for handler in (
        urllib.request.ProxyHandler({}),
        urllib.request.UnknownHandler(),
        urllib.request.HTTPHandler(),
        urllib.request.HTTPSHandler(),
        urllib.request.HTTPDefaultErrorHandler(),
        _SansRedirection(),
        urllib.request.HTTPErrorProcessor(),
    ):
        op.add_handler(handler)
    return op


def _en_tete_auth(auth):
    if auth is None:
        return None
    if isinstance(auth, tuple) and len(auth) == 2:
        brut = ("%s:%s" % (auth[0] or "", auth[1] or "")).encode("utf-8")
        return "Basic " + base64.b64encode(brut).decode("ascii")
    if isinstance(auth, str):
        val = auth.strip()
        return val or None
    raise ValueError("unsupported auth format")


def _secondes_retry_after(entetes):
    if not entetes:
        return None
    try:
        return float(entetes.get("Retry-After") or entetes.get("retry-after"))
    except (TypeError, ValueError):
        return None


def _classer_statut(statut, cible, ecriture, entetes=None):
    if statut == 401:
        raise ErreurConnecteur(i18n.t("msg.rest.http_error", statut=401, cible=cible),
                               statut=401, code_erreur="auth_requise")
    if statut == 429:
        raise ErreurConnecteur(i18n.t("msg.rest.http_error", statut=429, cible=cible),
                               statut=429, code_erreur="limite_debit",
                               retry_after=_secondes_retry_after(entetes))
    if 300 <= statut < 400:
        raise ErreurConnecteur(i18n.t("msg.rest.redirect_refused", statut=statut, cible=cible), statut=statut)
    if 400 <= statut < 500:
        raise ErreurConnecteur(i18n.t("msg.rest.http_error", statut=statut, cible=cible), statut=statut)
    if statut >= 500:
        if ecriture:
            raise ErreurEnvoiIncertain(i18n.t("msg.rest.write_uncertain_http", statut=statut, cible=cible),
                                       statut=statut)
        raise ErreurConnecteur(i18n.t("msg.rest.http_error", statut=statut, cible=cible), statut=statut)


def requete(methode, url, *, auth, entetes=None, corps=None, ecriture=False,
            delai=DELAI_DEFAUT, max_octets=MAX_OCTETS_DEFAUT, binaire=False, opener=None,
            avec_entetes=False):
    """Exécute UNE requête HTTP (sans redirection, sans proxy, sans rejeu).

    Rend `(statut, donnees)` (JSON décodé, ou `bytes` si `binaire=True`), ou
    `(statut, donnees, entetes_bas)` si `avec_entetes=True`.
    Sur `ecriture=True` : 4xx, 3xx, connexion refusée, DNS, certificat TLS → `ErreurConnecteur` (certain) ;
    timeout, coupure réseau, 5xx, réponse 2xx illisible ou tronquée → `ErreurEnvoiIncertain`.
    """
    url_valide = verifier_url(url)
    cible = _url_sans_secrets(url_valide)
    hdrs = {str(k): str(v) for k, v in (entetes or {}).items()}
    cles_bas = {k.lower() for k in hdrs}
    if not binaire and "accept" not in cles_bas:
        hdrs["Accept"] = "application/json"
    if isinstance(corps, (dict, list)):
        donnees = json.dumps(corps, ensure_ascii=False).encode("utf-8")
        if "content-type" not in cles_bas:
            hdrs["Content-Type"] = "application/json"
    elif isinstance(corps, str):
        donnees = corps.encode("utf-8")
    elif isinstance(corps, (bytes, bytearray)):
        donnees = bytes(corps)
    else:
        donnees = None
    valeur_auth = _en_tete_auth(auth)
    if valeur_auth is not None:
        hdrs["Authorization"] = valeur_auth

    req = urllib.request.Request(url_valide, data=donnees, method=str(methode).upper(), headers=hdrs)
    op = opener if opener is not None else _opener_defaut()
    try:
        with op.open(req, timeout=delai) as resp:
            statut = getattr(resp, "status", None)
            if statut is None:
                statut = resp.getcode()
            rep_entetes = dict(getattr(resp, "headers", None) or {})
            if statut is not None and statut >= 300:
                _classer_statut(int(statut), cible, ecriture, rep_entetes)
            brut = resp.read(int(max_octets) + 1)
    except ErreurConnecteur:
        raise
    except urllib.error.HTTPError as e:
        statut = e.code
        rep_entetes = dict(e.headers or {})
        try:
            e.close()
        except Exception:
            pass
        _classer_statut(int(statut), cible, ecriture, rep_entetes)
    except urllib.error.URLError as e:
        raison = e.reason
        certain = isinstance(raison, (ConnectionRefusedError, socket.gaierror, ssl.SSLCertVerificationError))
        nom_err = type(raison).__name__ if isinstance(raison, BaseException) else "URLError"
        if ecriture and not certain:
            raise ErreurEnvoiIncertain(i18n.t("msg.rest.write_uncertain_network", cible=cible, erreur=nom_err)) from e
        raise ErreurConnecteur(i18n.t("msg.rest.network_error", cible=cible, erreur=nom_err)) from e
    except (ConnectionRefusedError, socket.gaierror, ssl.SSLCertVerificationError) as e:
        raise ErreurConnecteur(i18n.t("msg.rest.network_error", cible=cible, erreur=type(e).__name__)) from e
    except (TimeoutError, socket.timeout, ConnectionError, http.client.HTTPException, OSError) as e:
        if ecriture:
            raise ErreurEnvoiIncertain(
                i18n.t("msg.rest.write_uncertain_network", cible=cible, erreur=type(e).__name__)) from e
        raise ErreurConnecteur(i18n.t("msg.rest.network_error", cible=cible, erreur=type(e).__name__)) from e

    if len(brut) > int(max_octets):
        if ecriture:
            raise ErreurEnvoiIncertain(i18n.t("msg.rest.write_reply_unreadable", statut=statut, cible=cible),
                                       statut=statut)
        raise ErreurConnecteur(i18n.t("msg.rest.response_too_large", max=int(max_octets)), statut=statut)

    entetes_bas = {str(k).lower(): str(v) for k, v in (rep_entetes or {}).items()}
    if binaire:
        return (statut, brut, entetes_bas) if avec_entetes else (statut, brut)

    if not brut or not brut.strip():
        return (statut, {}, entetes_bas) if avec_entetes else (statut, {})
    try:
        decode = json.loads(brut.decode("utf-8"))
        return (statut, decode, entetes_bas) if avec_entetes else (statut, decode)
    except (UnicodeDecodeError, ValueError) as e:
        if ecriture:
            raise ErreurEnvoiIncertain(i18n.t("msg.rest.write_reply_unreadable", statut=statut, cible=cible),
                                       statut=statut) from e
        raise ErreurConnecteur(i18n.t("msg.rest.reply_unreadable", statut=statut, cible=cible), statut=statut) from e


def nom_fichier_sur(nom):
    """Assainit un nom de pièce jointe : aucun séparateur de chemin, aucun caractère de contrôle ni point en tête. Pur."""
    propre = str(nom or "").replace("\x00", "").replace("\\", "/")
    propre = os.path.basename(propre)
    propre = _RE_CONTROLE.sub("_", propre).strip().lstrip(".")
    if propre in ("", ".", ".."):
        return "attachment"
    return propre


def ecrire_piece(dossier, nom, octets, extensions_interdites=None):
    """Écrit `octets` dans `dossier` (`0700`) sous un nom assaini, en mode `0600` et sans jamais écraser.

    Refuse toute pièce > `PIECE_MAX` (25 Mio) et toute extension listée dans `[mail] extensions_interdites`
    (défaut : `mailpur.EXTENSIONS_INTERDITES_DEFAUT`). Rend le chemin écrit.
    """
    donnees = bytes(octets)
    if len(donnees) > PIECE_MAX:
        raise ErreurConnecteur(i18n.t("msg.rest.attachment_too_large", max=PIECE_MAX // (1024 * 1024)))
    nom_sur = nom_fichier_sur(nom)
    if extensions_interdites is None:
        interdites = set(mailpur.EXTENSIONS_INTERDITES_DEFAUT)
    elif isinstance(extensions_interdites, str):
        interdites = set(mailpur.lire_extensions(extensions_interdites))
    else:
        interdites = {str(e).strip().lower().lstrip(".") for e in extensions_interdites if str(e).strip()}
    ext_nom = mailpur.extension(nom_sur)
    if ext_nom and ext_nom in interdites:
        raise ErreurConnecteur(i18n.t("msg.rest.attachment_forbidden_extension", extension=ext_nom))

    os.makedirs(dossier, mode=0o700, exist_ok=True)
    plateforme.proteger(dossier)
    racine, ext = os.path.splitext(nom_sur)
    chemin, n = os.path.join(dossier, nom_sur), 1
    while True:
        try:
            fd = os.open(chemin, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            break
        except FileExistsError:
            n += 1
            chemin = os.path.join(dossier, "%s (%d)%s" % (racine, n, ext))
    with os.fdopen(fd, "wb") as f:
        f.write(donnees)
    if os.name != "nt":
        os.chmod(chemin, 0o600)
    plateforme.proteger(chemin)
    return chemin
