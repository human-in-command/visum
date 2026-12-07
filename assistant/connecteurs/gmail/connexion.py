"""Commande `connexion` pour Gmail : OAuth 2.0 « application de bureau » avec retour sur la boucle locale et PKCE.

Google n'autorise pas le device code pour les droits Gmail : le navigateur est renvoyé sur `http://127.0.0.1:<port>/`.
Si le navigateur n'est pas sur le poste de l'assistant, la page ne s'affiche pas : on colle alors dans le terminal
l'adresse complète de la barre du navigateur. N'affiche ni ne rend JAMAIS un jeton ni le secret client.
"""
import base64
import hashlib
import http.server
import queue
import secrets
import sys
import threading
import urllib.parse

from . import auth
from ... import coffre, i18n
from .auth import ErreurAuth

URL_AUTORISATION = "https://accounts.google.com/o/oauth2/v2/auth"
DELAI_S = 600


def url_autorisation(client_id, redirection, etat, verificateur):
    defi = base64.urlsafe_b64encode(hashlib.sha256(verificateur.encode()).digest()).decode().rstrip("=")
    return URL_AUTORISATION + "?" + urllib.parse.urlencode({
        "client_id": client_id, "redirect_uri": redirection, "response_type": "code", "scope": " ".join(auth.SCOPES),
        "access_type": "offline", "prompt": "consent", "state": etat, "code_challenge": defi,
        "code_challenge_method": "S256"})


def code_de_retour(adresse, etat):
    """Adresse de retour (complète ou son chemin) -> code. ErreurAuth : refus de Google, état différent, pas de code."""
    q = urllib.parse.parse_qs(urllib.parse.urlsplit((adresse or "").strip()).query)
    if q.get("error"):
        raise ErreurAuth(i18n.t("msg.gmail_connexion.google_refused", detail=q["error"][0]))
    if q.get("state", [""])[0] != etat:
        raise ErreurAuth(i18n.t("msg.gmail_connexion.state_mismatch"))
    if not q.get("code"):
        raise ErreurAuth(i18n.t("msg.gmail_connexion.no_code"))
    return q["code"][0]


def _attendre_retour(etat, afficher, preparer_url):
    """(adresse de retour, redirection) : le premier arrivé du serveur local ou d'une adresse collée au terminal."""
    recus = queue.Queue()

    class Retour(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            if "state=" not in self.path:
                self.send_error(404)
                return
            self.send_response(200)
            self.send_header("Content-Type", "text/plain; charset=utf-8")
            self.end_headers()
            self.wfile.write(i18n.t("msg.gmail_connexion.browser_done").encode())
            recus.put(self.path)

        def log_message(self, *a):      # l'adresse porte le code : jamais journalisée
            pass

    serveur = http.server.HTTPServer(("127.0.0.1", 0), Retour)
    redirection = "http://127.0.0.1:%d/" % serveur.server_port
    threading.Thread(target=serveur.serve_forever, daemon=True).start()

    def coller():
        for ligne in sys.stdin:
            if "code=" in ligne or "error=" in ligne:
                recus.put(ligne.strip())
                return

    try:
        afficher(i18n.t("msg.gmail_connexion.open_url"))
        afficher(preparer_url(redirection))
        afficher(i18n.t("msg.gmail_connexion.waiting", minutes=DELAI_S // 60))
        threading.Thread(target=coller, daemon=True).start()
        try:
            return recus.get(timeout=DELAI_S), redirection
        except queue.Empty:
            raise ErreurAuth(i18n.m("msg.gmail_connexion.timeout"))
    finally:
        serveur.shutdown()
        serveur.server_close()


def _afficher_stderr(ligne):
    print(ligne, file=sys.stderr, flush=True)


def connecter(env, poster=None, afficher=_afficher_stderr, attendre=_attendre_retour, ecrire=None):
    etat, verificateur = secrets.token_urlsafe(24), secrets.token_urlsafe(64)
    adresse, redirection = attendre(etat, afficher,
                                    lambda r: url_autorisation(env["CLIENT_ID"], r, etat, verificateur))
    statut, r = (poster or auth.poster_oauth)(auth.URL_JETON, {
        "grant_type": "authorization_code", "code": code_de_retour(adresse, etat), "client_id": env["CLIENT_ID"],
        "client_secret": env["CLIENT_SECRET"], "redirect_uri": redirection, "code_verifier": verificateur})
    if statut != 200 or not r.get("access_token"):
        raise ErreurAuth(i18n.t("msg.gmail_connexion.google_refused", detail=auth.message_erreur_oauth(r)), statut=statut)
    manquants = [s.rsplit("/", 1)[-1] for s in auth.SCOPES if s not in (r.get("scope") or "").split()]
    if manquants:
        raise ErreurAuth(i18n.t("msg.gmail_connexion.rights_missing", scopes=", ".join(manquants)))
    jeton = auth.jeton_depuis_reponse(r)
    (ecrire or auth.ecrire_jeton)(jeton)
    return jeton


def cmd_connexion(etat=False, **injections):
    if etat:
        return dict(auth.droits(), envoi="direct" if auth.envoi_direct() else "brouillon")
    connecter(auth.charger_env(), **injections)
    return {"connecte": True, "stockage": coffre.emplacement(), "droits": auth.droits(),
            "envoi": "direct" if auth.envoi_direct() else "brouillon"}
