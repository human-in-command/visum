"""connecteur Gmail. Aucun réseau (l'API est un double en mémoire, `urlopen` est interdit) ; aucune base (le coffre
est épinglé en mémoire)."""
import base64
import email
import json
import os
import pathlib
import tempfile
import time
import unittest
import urllib.parse
from email import policy
from unittest import mock

from assistant import coffre, collecte
from assistant.connecteurs import base, registre
from assistant.connecteurs.gmail import analyse, api, auth, connecteur, connexion
from tests.coffre_essai import epingler


def _en_francais(fn):
    """Ce test vérifie le texte français, mot pour mot (installation réglée en `fr`)."""
    return __import__("unittest.mock").mock.patch.dict(__import__("os").environ, {"VISUM_LANG": "fr"})(fn)


MOI = "camille.essai@gmail.com"
PAUL = "paul@exemple.test"


def b64(octets):
    return base64.urlsafe_b64encode(octets).decode()


def partie(type_, texte=None, nom=None, piece_id="0", attachment=None, taille=None, **entetes):
    corps = {"size": taille if taille is not None else len(texte or b"")}
    if attachment:
        corps["attachmentId"] = attachment
    else:
        corps["data"] = b64(texte or b"")
    return {"partId": piece_id, "mimeType": type_, "filename": nom or "", "body": corps,
            "headers": [{"name": k.replace("_", "-"), "value": v} for k, v in entetes.items()]}


def message(mid, objet="Devis", de="Paul Essai <%s>" % PAUL, a=MOI, texte="Bonjour Camille", fil="t1",
            libelles=("INBOX",), quand=1_795_000_000_000, pieces=()):
    h = {"From": de, "To": a, "Subject": objet, "Message-ID": "<%s@exemple.test>" % mid}
    feuilles = [partie("text/plain", texte.encode(), piece_id="0", Content_Type='text/plain; charset="utf-8"')]
    feuilles += list(pieces)
    return {"id": mid, "threadId": fil, "labelIds": list(libelles), "internalDate": str(quand),
            "payload": {"mimeType": "multipart/mixed", "parts": feuilles,
                        "headers": [{"name": k, "value": v} for k, v in h.items()]}}


class FauxGmail:
    """Double de l'API REST : `api._ouvrir`. Garde la liste des appels et les brouillons."""

    def __init__(self):
        self.messages, self.pieces, self.brouillons, self.appels = {}, {}, {}, []
        self.envoyes, self.ajouter_bcc, self.statut_envoi = [], None, 200

    def ajouter(self, m):
        self.messages[m["id"]] = m

    def ecritures(self):
        return [(m, c) for m, c in self.appels if m != "GET"]

    def __call__(self, methode, url, entetes, corps):
        u = urllib.parse.urlsplit(url)
        chemin = u.path.split("/users/me", 1)[1]
        q = dict(urllib.parse.parse_qsl(u.query))
        self.appels.append((methode, chemin))
        statut, r = self._repondre(methode, chemin.strip("/").split("/"), q, json.loads(corps) if corps else None)
        return statut, {}, json.dumps(r).encode()

    def _repondre(self, methode, morceaux, q, corps):
        if morceaux == ["profile"]:
            return 200, {"emailAddress": MOI}
        if morceaux == ["messages"]:
            tous = sorted(self.messages.values(), key=lambda m: -int(m["internalDate"]))
            if q.get("q", "").startswith("rfc822msgid:"):
                tous = [m for m in tous if q["q"].split(":", 1)[1] == "%s@exemple.test" % m["id"]]
            debut, n = int(q.get("pageToken", 0)), int(q.get("maxResults", 100))
            r = {"messages": [{"id": m["id"]} for m in tous[debut:debut + n]]}
            if debut + n < len(tous):
                r["nextPageToken"] = str(debut + n)
            return 200, r
        if morceaux[0] == "messages" and len(morceaux) == 2:
            m = self.messages.get(morceaux[1])
            return (200, m) if m else (404, {"error": {"message": "Not Found"}})
        if morceaux[0] == "messages" and morceaux[2] == "attachments":
            return 200, {"data": b64(self.pieces[morceaux[3]])}
        if morceaux[0] == "threads":
            return 200, {"messages": [m for m in self.messages.values() if m["threadId"] == morceaux[1]]}
        if morceaux == ["drafts"] and methode == "POST":
            did = "d%d" % (len(self.brouillons) + 1)
            self.brouillons[did] = {"octets": analyse.b64_octets(corps["message"]["raw"]),
                                    "fil": corps["message"].get("threadId"), "supprime": False}
            return 200, {"id": did}
        if morceaux == ["drafts", "send"]:
            if self.statut_envoi != 200:
                return self.statut_envoi, {"error": {"message": "panne"}}
            self.envoyes.append(corps["id"])
            return 200, {"id": "envoye-%d" % len(self.envoyes), "threadId": "t1"}
        if morceaux[0] == "drafts" and methode == "DELETE":
            self.brouillons[morceaux[1]]["supprime"] = True
            return 204, {}
        if morceaux[0] == "drafts":
            octets = self.brouillons[morceaux[1]]["octets"]
            if self.ajouter_bcc:
                octets = b"Bcc: " + self.ajouter_bcc.encode() + b"\r\n" + octets
            return 200, {"id": morceaux[1], "message": {"raw": b64(octets)}}
        return 404, {"error": {"message": "inconnu"}}

    def brouillon(self, did):
        return email.message_from_bytes(self.brouillons[did]["octets"], policy=policy.default)


class Banc(unittest.TestCase):
    """Dossier temporaire (configuration, jeton factice), double de l'API, aucun réseau."""

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = pathlib.Path(tmp.name)
        self.gmail = FauxGmail()
        interdit = mock.Mock(side_effect=AssertionError("aucun réseau dans les tests"))
        epingler(self)
        for correctif in (mock.patch.object(api, "_ouvrir", self.gmail),
                          mock.patch("urllib.request.urlopen", interdit),
                          mock.patch.dict(connecteur._cache, {"moi": None}),
                          mock.patch.dict(os.environ, {"ASSISTANT_ECRITURES_LOG": str(self.tmp / "ecritures.log")})):
            correctif.start()
            self.addCleanup(correctif.stop)
        os.environ.pop("ASSISTANT_DB", None)
        auth.ecrire_jeton({"access_token": "jeton-factice", "refresh_token": "r", "expires_at": time.time() + 3600,
                           "scope": " ".join(auth.SCOPES)})

    def env(self, **valeurs):
        coffre.ecrire("gmail", "app", dict({"CLIENT_ID": "id-factice", "CLIENT_SECRET": "secret-factice"}, **valeurs))


class Contrat(Banc):
    def test_enregistre_et_conforme(self):
        self.assertIn("gmail", registre.noms())
        module = registre.charger("gmail")
        self.assertEqual((module, module.NOM, base.manque_au_contrat(module)), (connecteur, "gmail", []))

    def test_ecritures_exigent_un_preflight(self):
        self.env(ENVOI="direct")
        for appel in (lambda: connecteur.creer_mail([PAUL], [], "s", "<p>x</p>"),
                      lambda: connecteur.repondre_mail("m1", [PAUL], [], "<p>x</p>"),
                      lambda: connecteur.transferer_mail("m1", [PAUL], [], "<p>x</p>"),
                      lambda: connecteur.envoyer_mail_titulaire("s", "x")):
            with self.assertRaises(base.ErreurAutorisation):
                appel()
        self.assertEqual(self.gmail.appels, [])

    @_en_francais
    def test_connecteur_ferme_l_envoi_meme_autorise(self):
        autorisation = base.creer_autorisation(1, "mail", "mail:creer")
        for valeurs in ({}, {"ENVOI": "oui"}, {"ENVOI": "brouillon"}):
            self.env(**valeurs)
            with self.assertRaisesRegex(base.ErreurConnecteur, "mode brouillon"):
                connecteur.creer_mail([PAUL], [], "s", "<p>x</p>", autorisation=autorisation)
        self.assertEqual(self.gmail.appels, [])

    def test_saut_de_ligne_dans_un_en_tete(self):
        with self.assertRaises(ValueError):
            analyse.construire_mime([PAUL], [], "s\r\nBcc: intrus@exemple.test", "<p>x</p>")

    def test_boite_grand_public_sans_domaine_interne(self):
        self.assertIsNone(connecteur.domaine_interne())
        self.assertIsNone(collecte._domaine_interne(connecteur))
        self.assertEqual(analyse.domaine_interne("camille@exemple.test"), "exemple.test")

    def test_html_et_image_du_corps(self):
        charge = {"parts": [partie("text/html", b'<style>a{}</style><p>Voici <img src="cid:i1"></p>'),
                            partie("image/png", b"png", nom="photo.png", piece_id="1", Content_ID="<i1>")]}
        texte, pieces, images = analyse.corps_et_pieces(charge)
        self.assertEqual((texte, pieces, [i["nom"] for i in images]), ("Voici [image 1]", [], ["photo.png"]))

    def test_onglet_promotions_sans_reveil(self):
        m = analyse.analyser_message(message("p", libelles=("INBOX", "CATEGORY_PROMOTIONS")), [MOI])
        self.assertEqual(m["classification"], "other")
        self.assertTrue(analyse.analyser_message(message("s", libelles=("SENT",)), [MOI])["de_titulaire"])

    def test_ecriture_coupee_incertaine_et_non_rejouee(self):
        appels = []

        def coupe(*a):
            appels.append(a)
            raise api.ErreurGmail("réseau : délai dépassé")
        with mock.patch.object(api, "_ouvrir", coupe), self.assertRaises(base.ErreurEnvoiIncertain):
            api.appeler("POST", "/drafts/send", corps={"id": "d"})
        self.assertEqual(len(appels), 1)

    def test_collecte_remonte_les_pages_jusqu_au_connu(self):
        for n in range(5):
            self.gmail.ajouter(message("n%d" % n, quand=1_795_000_000_000 + 1000 * n))
        r = connecteur.collecter({"mails_vus": ["n0"]}, {"top_mails": 2})
        self.assertEqual([m["ref_message"] for m in r["messages"]], ["n1", "n2", "n3", "n4"])
        self.assertFalse(r["premiere_passe"])


class Connexion(Banc):
    def test_pkce_et_jeton_jamais_rendu(self):
        self.env()
        coffre._source["con"].pop(("gmail", "", "jeton"))
        vu = {}

        def attendre(etat, afficher, preparer_url):
            vu["url"] = preparer_url("http://127.0.0.1:9/")
            return "http://127.0.0.1:9/?state=%s&code=c" % etat, "http://127.0.0.1:9/"

        def poster(url, donnees):
            vu["echange"] = donnees
            return 200, {"access_token": "SECRET-A", "refresh_token": "SECRET-R", "scope": " ".join(auth.SCOPES)}
        rendu = connexion.cmd_connexion(attendre=attendre, poster=poster)
        self.assertNotIn("SECRET", json.dumps(rendu))
        self.assertIn("code_challenge_method=S256", vu["url"])
        self.assertTrue(vu["echange"]["code_verifier"])
        self.assertEqual((rendu["connecte"], rendu["envoi"]), (True, "brouillon"))
        self.assertEqual(auth.lire_jeton()["refresh_token"], "SECRET-R")      # rangé dans le coffre, pas sur disque
        self.assertEqual(list(self.tmp.iterdir()), [])

    def test_state_et_droits_manquants_refuses(self):
        with self.assertRaisesRegex(auth.ErreurAuth, "state"):
            connexion.code_de_retour("http://127.0.0.1/?state=autre&code=c", "attendu")
        with self.assertRaisesRegex(auth.ErreurAuth, "compose"):
            connexion.connecter({"CLIENT_ID": "i", "CLIENT_SECRET": "s"},
                                attendre=lambda e, a, p: ("http://x/?state=%s&code=c" % e, "http://x/"),
                                poster=lambda u, d: (200, {"access_token": "a", "scope": auth.SCOPES[0]}),
                                ecrire=self.fail)


if __name__ == "__main__":
    unittest.main()
