"""`assistant connexion` (device code) avec un faux client HTTP. Aucun appel réel, ni base (coffre en mémoire), ni processus."""
import json
import os
import tempfile
import unittest
from unittest import mock

from assistant import coffre, services_connexion as sc
from assistant.connecteurs.m365 import connexion as flux
from assistant.connecteurs.m365 import auth
from assistant.connecteurs.m365.auth import ErreurAuth
from tests.coffre_essai import epingler

def _en_francais(fn):
    """Ce test vérifie le texte français, mot pour mot (installation réglée en `fr`)."""
    return __import__("unittest.mock").mock.patch.dict(__import__("os").environ, {"VISUM_LANG": "fr"})(fn)


ENV = {"TENANT_ID": "tenant-t", "CLIENT_ID": "client-c"}
JETON_SECRET = "eyJ-ACCES-SECRET"
REFRESH_SECRET = "0.REFRESH-SECRET"
DC = {"device_code": "DEVICE-SECRET", "user_code": "ABCD-1234", "verification_uri": "https://microsoft.com/devicelogin",
      "expires_in": 900, "interval": 5, "message": "To sign in, use a web browser…"}
OK = {"access_token": JETON_SECRET, "refresh_token": REFRESH_SECRET, "expires_in": 3600,
      "scope": "https://graph.microsoft.com/Mail.Read https://graph.microsoft.com/Calendars.ReadWrite"}


class FauxHttp:
    """Réponses rejouées dans l'ordre ; garde les appels (url, données)."""

    def __init__(self, *reponses):
        self.reponses = list(reponses)
        self.appels = []

    def __call__(self, url, donnees):
        self.appels.append((url, dict(donnees)))
        return self.reponses.pop(0)


class Horloge:
    def __init__(self):
        self.t = 1000.0
        self.pauses = []

    def __call__(self):
        return self.t

    def dormir(self, s):
        self.pauses.append(s)
        self.t += s


def lancer(http, ecrit=None):
    h, lignes = Horloge(), []
    ecrit = [] if ecrit is None else ecrit
    jeton = flux.connecter(ENV, poster=http, afficher=lignes.append, dormir=h.dormir, horloge=h,
                         ecrire=ecrit.append)
    return jeton, lignes, h, ecrit


class TestScopes(unittest.TestCase):
    def test_liste_demandee_fixe(self):
        attendus = set(auth.SCOPES_DEFAUT.split()) | {"Calendars.ReadWrite", "Mail.ReadWrite"}
        self.assertEqual(set(auth.SCOPES_CONNEXION.split()), attendus)
        self.assertEqual(len(auth.SCOPES_CONNEXION.split()), len(attendus))       # sans doublon
        self.assertEqual(len(attendus), len(auth.SCOPES_DEFAUT.split()) + 2)       # rien de plus
        self.assertIn("offline_access", attendus)                                 # sans lui : pas de refresh token

    def test_scopes_envoyes_a_microsoft(self):
        http = FauxHttp((200, DC), (200, OK))
        lancer(http)
        self.assertEqual(http.appels[0][0], "https://login.microsoftonline.com/tenant-t/oauth2/v2.0/devicecode")
        self.assertEqual(http.appels[0][1], {"client_id": "client-c", "scope": auth.SCOPES_CONNEXION})


class TestConnexion(unittest.TestCase):
    def test_succes_apres_attente(self):
        http = FauxHttp((200, DC), (400, {"error": "authorization_pending"}), (200, OK))
        jeton, lignes, h, ecrit = lancer(http)
        self.assertEqual(http.appels[1][0], "https://login.microsoftonline.com/tenant-t/oauth2/v2.0/token")
        self.assertEqual(http.appels[1][1], {"grant_type": "urn:ietf:params:oauth:grant-type:device_code",
                                             "client_id": "client-c", "device_code": "DEVICE-SECRET"})
        self.assertEqual(h.pauses, [5, 5])
        self.assertEqual(len(ecrit), 1)
        self.assertEqual(ecrit[0]["access_token"], JETON_SECRET)                  # format d'auth.py
        self.assertEqual(ecrit[0]["refresh_token"], REFRESH_SECRET)
        self.assertEqual(set(ecrit[0]), {"access_token", "refresh_token", "expires_at", "scope"})
        texte = "\n".join(lignes)
        self.assertIn("https://microsoft.com/devicelogin", texte)
        self.assertIn("ABCD-1234", texte)
        for secret in (JETON_SECRET, REFRESH_SECRET, "DEVICE-SECRET"):
            self.assertNotIn(secret, texte)

    def test_slow_down_allonge_l_intervalle(self):
        http = FauxHttp((200, DC), (400, {"error": "slow_down"}), (200, OK))
        _, _, h, _ = lancer(http)
        self.assertEqual(h.pauses, [5, 10])

    def test_refus_au_devicecode_rend_le_code_aadsts(self):
        refus = {"error": "invalid_client", "error_codes": [7000218],
                 "error_description": "AADSTS7000218: The request body must contain the following parameter: "
                                      "'client_assertion' or 'client_secret'.\r\nTrace ID: x\r\nCorrelation ID: y"}
        with self.assertRaises(ErreurAuth) as e:
            lancer(FauxHttp((400, refus)))
        m = str(e.exception)
        self.assertIn("AADSTS7000218", m)
        self.assertIn("client_assertion", m)
        self.assertNotIn("Trace ID", m)

    def test_refus_pendant_l_attente(self):
        refus = {"error": "authorization_declined", "error_codes": [70000],
                 "error_description": "AADSTS70000: The user denied the authorization request."}
        ecrit = []
        with self.assertRaises(ErreurAuth) as e:
            lancer(FauxHttp((200, DC), (400, {"error": "authorization_pending"}), (400, refus)), ecrit)
        self.assertIn("AADSTS70000", str(e.exception))
        self.assertIn("denied", str(e.exception))
        self.assertEqual(ecrit, [])                                              # rien d'écrit

    def test_code_aadsts_lu_dans_error_codes(self):
        self.assertEqual(flux.erreur_microsoft({"error": "invalid_grant", "error_codes": [50126]}),
                         "AADSTS50126 (invalid_grant)")
        self.assertEqual(flux.erreur_microsoft({"error": "expired_token", "error_description": "AADSTS70020: expired."}),
                         "AADSTS70020 (expired_token) : expired.")

    @_en_francais
    def test_delai_depasse(self):
        dc = dict(DC, expires_in=12)
        reponses = [(200, dc)] + [(400, {"error": "authorization_pending"})] * 10
        with self.assertRaises(ErreurAuth) as e:
            lancer(FauxHttp(*reponses))
        self.assertIn("délai", str(e.exception))

    def test_reponse_sans_jeton(self):
        with self.assertRaises(ErreurAuth):
            lancer(FauxHttp((200, DC), (200, {"token_type": "Bearer"})))


class TestCommande(unittest.TestCase):
    def test_commande_enregistree(self):
        noms = [c["nom"] for c in sc.COMMANDES]
        self.assertEqual(noms, ["connexion"])
        self.assertIn("--etat", [a[0] for a in sc.COMMANDES[0]["args"]])

    def setUp(self):
        self.coffre = epingler(self)

    def test_etat_rend_droits_et_noms_des_reglages(self):
        coffre.ecrire("m365", "jeton", {"access_token": JETON_SECRET, "refresh_token": REFRESH_SECRET, "expires_at": 1,
                                        "scope": "Mail.Read offline_access"})
        coffre.ecrire("m365", "app", ENV)
        r = sc.cmd_connexion(None, {"etat": True}, None)
        self.assertEqual(r, dict(auth.droits(), reglages=["CLIENT_ID", "TENANT_ID"]))
        self.assertTrue(r["valide"])
        self.assertNotIn(JETON_SECRET, json.dumps(r))
        self.assertNotIn("tenant-t", json.dumps(r))

    def test_a_refused_renewal_shows_until_the_next_login(self):
        jeton = {"access_token": JETON_SECRET, "refresh_token": REFRESH_SECRET, "expires_at": 1}
        coffre.ecrire("m365", "app", ENV)
        coffre.ecrire("m365", "jeton", jeton)
        for erreur, valide in (("temporarily_unavailable", True), ("invalid_grant", False)):
            with self.assertRaises(ErreurAuth):
                auth.renouveler(jeton, poster=lambda *a: (400, {"error": erreur}))
            self.assertEqual(auth.droits()["valide"], valide)
        self.assertIn("connection --connector m365", auth.droits()["erreur"])
        auth.ecrire_jeton(auth.jeton_depuis_reponse(OK, coffre.lire("m365", "jeton")))
        self.assertTrue(auth.droits()["valide"])
        with self.assertRaises(ErreurAuth):            # an older token, replaced meanwhile, leaves the new one alone
            auth.renouveler(dict(jeton, refresh_token="OLD"), poster=lambda *a: (400, {"error": "invalid_grant"}))
        self.assertTrue(auth.droits()["valide"])

    def test_commande_complete_avec_faux_client(self):
        coffre.ecrire("m365", "app", ENV)
        http, h, lignes = FauxHttp((200, DC), (200, OK)), Horloge(), []
        r = sc.cmd_connexion(None, {}, None, poster=http, afficher=lignes.append, dormir=h.dormir, horloge=h)
        self.assertTrue(r["connecte"])
        self.assertIsNone(r["stockage"])                # coffre en mémoire : aucun fichier de base
        self.assertTrue(r["droits"]["valide"])
        self.assertEqual(coffre.lire("m365", "jeton")["access_token"], JETON_SECRET)
        self.assertNotIn(JETON_SECRET, json.dumps(r) + "\n".join(lignes))
        self.assertNotIn(REFRESH_SECRET, json.dumps(r) + "\n".join(lignes))

    def test_configuration_absente(self):
        with self.assertRaises(ErreurAuth) as e:
            sc.cmd_connexion(None, {}, None, poster=lambda *a: self.fail("aucun appel sans réglages"))
        self.assertIn("--settings", str(e.exception))

    def test_reglages_ranges_sans_valeur_rendue(self):
        r = sc.cmd_connexion(None, {"reglages": True}, None, entree="# app\nTENANT_ID=tenant-t\nCLIENT_ID='client-c'\n")
        self.assertEqual((r["provider"], r["reglages"]), ("m365", ["CLIENT_ID", "TENANT_ID"]))
        self.assertNotIn("tenant-t", json.dumps(r))
        self.assertEqual(coffre.lire("m365", "app"), ENV)
        sc.cmd_connexion(None, {"reglages": True}, None, entree="TENANT_ID=\n")          # valeur vide : clé retirée
        self.assertEqual(coffre.lire("m365", "app"), {"CLIENT_ID": "client-c"})

    def test_reglages_refuses(self):
        from assistant.erreurs import ErreurUsage
        with self.assertRaisesRegex(ErreurUsage, "CLIENT_SECRET"):
            sc.cmd_connexion(None, {"reglages": True}, None, entree="CLIENT_SECRET=x\n")    # pas une clé M365
        with self.assertRaises(ErreurUsage):
            sc.cmd_connexion(None, {"reglages": True}, None, entree="\n# rien\n")
        self.assertIsNone(coffre.lire("m365", "app"))

    def test_terminal_sans_echo(self):
        saisies, vu = iter(["TENANT_ID=t", "CLIENT_ID=c", ""]), []
        texte = sc.lire_entree(sur_terminal=True, saisir=lambda _: next(saisies), afficher=vu.append)
        self.assertEqual(texte, "TENANT_ID=t\nCLIENT_ID=c")
        self.assertEqual(len(vu), 1)                     # une invite, jamais les valeurs


if __name__ == "__main__":
    unittest.main()
