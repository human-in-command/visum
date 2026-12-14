"""Pure unit tests for the shared REST HTTP client (`assistant/connecteurs/rest.py`): URL policy, no redirects/proxy,
strict write error classification, secret redaction, and safe attachment writing. Fake opener only, zero network."""
import http.client
import io
import os
import socket
import ssl
import tempfile
import unittest
import urllib.error
import urllib.request

from assistant import i18n
from assistant.connecteurs import rest
from assistant.connecteurs.base import ErreurConnecteur, ErreurEnvoiIncertain


class _FausseReponse:
    def __init__(self, status=200, body=b"{}", headers=None):
        self.status = status
        self._body = body
        self.headers = dict(headers or {})

    def read(self, n=-1):
        return self._body if n < 0 else self._body[:n]

    def __enter__(self):
        return self

    def __exit__(self, *a):
        return False


class _FauxOpener:
    def __init__(self, action):
        self.action = action
        self.appels = []

    def open(self, req, timeout=None):
        self.appels.append({
            "methode": req.get_method(),
            "url": req.full_url,
            "entetes": {k.lower(): v for k, v in req.header_items()},
            "corps": req.data,
            "timeout": timeout,
        })
        return self.action(req, timeout)


class TestVerifierUrl(unittest.TestCase):
    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)

    def test_urls_autorisees(self):
        # Private RFC1918 addresses assembled dynamically (no literal LAN IPs in repo text)
        rfc1918 = (
            ".".join(("10", "0", "0", "5")),
            ".".join(("172", "16", "0", "5")),
            ".".join(("192", "168", "1", "5")),
        )
        valides = [
            "https://api.example.test/v1/messages",
            "http://127.0.0.1:8080/api",
            "http://localhost:3000/send",
            "http://[::1]:3000/send",
            "http://100.64.0.5:8080/api",
            "http://100.127.255.1:8080/api",
            "http://phone.tailnet.ts.net:8080/api",
            *("http://%s:8080/api" % ip for ip in rfc1918),
        ]
        for url in valides:
            with self.subTest(url=url):
                self.assertEqual(rest.verifier_url(url), url)

    def test_urls_refusees(self):
        invalides = [
            "",
            "   ",
            "ftp://127.0.0.1/file",
            "http://api.example.test/v1",
            "http://203.0.113.10:8080/api",
            "http://100.128.0.1:8080/api",
            "http://evil-ts.net/api",
            "http://.ts.net/api",
            "https://user1:supersecretpass@api.example.test/v1",
        ]
        for url in invalides:
            with self.subTest(url=url):
                with self.assertRaises(ErreurConnecteur) as e:
                    rest.verifier_url(url)
                self.assertEqual(e.exception.code_erreur, "config_invalide")
                self.assertNotIn("supersecretpass", str(e.exception))


class TestRequeteEtClassement(unittest.TestCase):
    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)

    def test_json_basic_auth_et_opener_sans_proxy_ni_redirection(self):
        op = _FauxOpener(lambda req, t: _FausseReponse(201, b'{"id":"m1"}'))
        statut, data = rest.requete(
            "POST", "https://api.example.test/v1/send",
            auth=("demo_user", "demo_pass_secret"), corps={"text": "hi"},
            ecriture=True, delai=15, opener=op,
        )
        self.assertEqual((statut, data), (201, {"id": "m1"}))
        self.assertEqual(len(op.appels), 1)
        self.assertTrue(op.appels[0]["entetes"]["authorization"].startswith("Basic "))
        self.assertEqual(op.appels[0]["entetes"]["content-type"], "application/json")
        self.assertEqual(op.appels[0]["timeout"], 15)
        # Default opener has no active proxy (an empty ProxyHandler may not be registered) and no redirection
        defaut = rest._opener_defaut()
        self.assertTrue(all(not isinstance(h, urllib.request.ProxyHandler) or h.proxies == {} for h in defaut.handlers))
        redir_h = next(h for h in defaut.handlers if isinstance(h, rest._SansRedirection))
        self.assertIsNone(redir_h.redirect_request(None, None, 302, "Found", {}, "https://other.example.test"))

    def test_classement_ecriture_certaine_vs_incertaine_sans_rejeu(self):
        def http_err(code, hdrs=None):
            def _act(req, _t):
                raise urllib.error.HTTPError(req.full_url, code, "err", hdrs or {}, io.BytesIO(b""))
            return _act

        # Certain failures on write=True -> ErreurConnecteur (NOT ErreurEnvoiIncertain)
        certains = [
            ("http_302", http_err(302)),
            ("http_400", http_err(400)),
            ("http_401", http_err(401)),
            ("http_403", http_err(403)),
            ("http_429", http_err(429, {"Retry-After": "12"})),
            ("conn_refused", lambda req, _t: (_ for _ in ()).throw(urllib.error.URLError(ConnectionRefusedError("refused")))),
            ("dns", lambda req, _t: (_ for _ in ()).throw(urllib.error.URLError(socket.gaierror("nxdomain")))),
            ("cert", lambda req, _t: (_ for _ in ()).throw(urllib.error.URLError(ssl.SSLCertVerificationError("bad cert")))),
        ]
        for nom, act in certains:
            with self.subTest(cas=nom):
                op = _FauxOpener(act)
                with self.assertRaises(ErreurConnecteur) as e:
                    rest.requete("POST", "https://api.example.test/send?key=TOPSECRET",
                                 auth=("u", "MY_SECRET_PW"), corps={"a": 1}, ecriture=True, opener=op)
                self.assertNotIsInstance(e.exception, ErreurEnvoiIncertain)
                self.assertEqual(len(op.appels), 1)
                self.assertNotIn("MY_SECRET_PW", str(e.exception))
                self.assertNotIn("TOPSECRET", str(e.exception))
                if nom == "http_401":
                    self.assertEqual(e.exception.code_erreur, "auth_requise")
                if nom == "http_429":
                    self.assertEqual((e.exception.code_erreur, e.exception.retry_after), ("limite_debit", 12.0))

        # Uncertain failures on write=True -> ErreurEnvoiIncertain, zero retries
        incertains = [
            ("timeout", lambda req, _t: (_ for _ in ()).throw(TimeoutError("timed out"))),
            ("url_timeout", lambda req, _t: (_ for _ in ()).throw(urllib.error.URLError(TimeoutError("timed out")))),
            ("reset", lambda req, _t: (_ for _ in ()).throw(ConnectionResetError("reset"))),
            ("remote_disc", lambda req, _t: (_ for _ in ()).throw(http.client.RemoteDisconnected("closed"))),
            ("http_500", http_err(500)),
            ("http_503", http_err(503)),
            ("tls_eof", lambda req, _t: (_ for _ in ()).throw(ssl.SSLEOFError("eof"))),
            ("url_tls_eof", lambda req, _t: (_ for _ in ()).throw(urllib.error.URLError(ssl.SSLEOFError("eof")))),
            ("bad_json_200", lambda req, _t: _FausseReponse(200, b"not-json")),
            ("oversized_200", lambda req, _t: _FausseReponse(200, b"x" * 100)),
        ]
        for nom, act in incertains:
            with self.subTest(cas=nom):
                op = _FauxOpener(act)
                with self.assertRaises(ErreurEnvoiIncertain) as e:
                    rest.requete("POST", "https://api.example.test/send?key=TOPSECRET",
                                 auth=("u", "MY_SECRET_PW"), corps={"a": 1}, ecriture=True,
                                 max_octets=32, opener=op)
                self.assertEqual(len(op.appels), 1)
                self.assertNotIn("MY_SECRET_PW", str(e.exception))
                self.assertNotIn("TOPSECRET", str(e.exception))

    def test_lecture_erreur_reste_erreur_connecteur(self):
        op = _FauxOpener(lambda req, _t: _FausseReponse(200, b"not-json"))
        with self.assertRaises(ErreurConnecteur) as e:
            rest.requete("GET", "https://api.example.test/items", auth=None, ecriture=False, opener=op)
        self.assertNotIsInstance(e.exception, ErreurEnvoiIncertain)

    def test_binaire_et_corps_vide(self):
        op_bin = _FauxOpener(lambda req, _t: _FausseReponse(200, b"\x89PNGdata"))
        self.assertEqual(rest.requete("GET", "https://api.example.test/file", auth=None, binaire=True, opener=op_bin),
                         (200, b"\x89PNGdata"))
        op_vide = _FauxOpener(lambda req, _t: _FausseReponse(204, b""))
        self.assertEqual(rest.requete("DELETE", "https://api.example.test/x", auth=None, opener=op_vide), (204, {}))


class TestEcrirePiece(unittest.TestCase):
    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)

    def test_ecriture_securisee_assainie_sans_ecrasement(self):
        with tempfile.TemporaryDirectory() as d:
            c1 = rest.ecrire_piece(d, "../../secret/note.txt", b"hello")
            c2 = rest.ecrire_piece(d, "note.txt", b"world")
            self.assertEqual(os.path.dirname(c1), d)
            self.assertEqual(os.path.basename(c1), "note.txt")
            self.assertEqual(os.path.basename(c2), "note (2).txt")
            with open(c1, "rb") as f:
                self.assertEqual(f.read(), b"hello")
            with open(c2, "rb") as f:
                self.assertEqual(f.read(), b"world")
            if os.name != "nt":
                self.assertEqual(os.stat(c1).st_mode & 0o777, 0o600)
                self.assertEqual(os.stat(c2).st_mode & 0o777, 0o600)

    def test_taille_et_extensions_interdites_refusees(self):
        with tempfile.TemporaryDirectory() as d:
            for mauvais in ("payload.exe", "installer.APK", "script.ps1", "bad.bat"):
                with self.subTest(nom=mauvais):
                    with self.assertRaises(ErreurConnecteur):
                        rest.ecrire_piece(d, mauvais, b"data")
            with self.assertRaises(ErreurConnecteur):
                rest.ecrire_piece(d, "big.bin", b"a" * (rest.PIECE_MAX + 1))


if __name__ == "__main__":
    unittest.main()
