"""Pure unit tests for the SMS Gateway connector (`assistant/connecteurs/sms_gateway/`).

Fake opener only, zero network, synthetic fixtures only. Covers pure `IncomingMessage` analysis,
`moi()` owner phone, collection cursors, guarded sending (one POST, no retry), and MMS downloads.
"""
import base64
import json
import os
import tempfile
import unittest
import urllib.parse

from assistant import coffre, i18n
from assistant.connecteurs import base, registre, rest
from assistant.connecteurs.sms_gateway import analyse, auth, connecteur
from assistant.noyau import telephone
from tests.coffre_essai import epingler

MOI_BRUT = "+33 6 39 98 01 02"
MOI = "+33639980102"
AUTRE = "+33639980203"
AUTRE2 = "+12025550103"
SECRET = "demo-secret-pass-value"


def _messages_bruts():
    return [
        {"id": "m1", "type": "SMS", "sender": AUTRE, "recipient": MOI,
         "contentPreview": "Hello, meeting tomorrow.", "createdAt": "2026-12-10T09:30:00+01:00",
         "isEncrypted": False, "simNumber": 1, "attachments": []},
        {"id": "m2", "type": "MMS", "sender": AUTRE2, "recipient": MOI,
         "contentPreview": "A picture", "createdAt": "2026-12-10T10:00:00+01:00",
         "isEncrypted": False, "simNumber": 1,
         "attachments": [{"partId": 7, "contentType": "image/jpeg", "name": "photo.jpg", "size": 4}]},
        {"id": "m3", "type": "SMS", "sender": "INFO-EXAMPLE", "recipient": MOI,
         "contentPreview": "Promo code inside.", "createdAt": "2026-12-10T11:00:00+01:00",
         "isEncrypted": False, "simNumber": 2, "attachments": []},
    ]


class _FausseReponse:
    def __init__(self, status=200, body=b"{}", headers=None):
        self.status = status
        self._body = body if isinstance(body, (bytes, bytearray)) else str(body).encode("utf-8")
        self.headers = dict(headers or {})

    def read(self, n=-1):
        return bytes(self._body) if n < 0 else bytes(self._body[:n])

    def __enter__(self):
        return self

    def __exit__(self, *a):
        return False


def _json_reponse(status, data, headers=None):
    return _FausseReponse(status, json.dumps(data).encode("utf-8"), headers)


class _FauxOpener:
    """Routes the upstream gateway endpoints over an in-memory inbox. No network."""

    def __init__(self, messages=(), pieces=None):
        self.messages = [dict(m) for m in messages]
        self.pieces = dict(pieces or {})
        self.appels = []
        self.envoyes = []
        self.fail_inbox = False
        self.health_status = "pass"
        self.post_mode = None          # None | "timeout" | "http500" | "http400"
        self.post_state = "Pending"
        self.verify_state = None
        self.verify_mode = None        # None | "timeout"
        self.verify_recipients_mode = None   # None | "absent" | "empty" | "mixed"
        self.verify_states = None            # dict remplaceant le champ `states` de la relecture

    def posts(self):
        return [a for a in self.appels if a["methode"] == "POST"]

    def open(self, req, timeout=None):
        parsed = urllib.parse.urlsplit(req.full_url)
        path = parsed.path
        query = urllib.parse.parse_qs(parsed.query)
        self.appels.append({
            "methode": req.get_method(),
            "url": req.full_url,
            "path": path,
            "query": query,
            "entetes": {k.lower(): v for k, v in req.header_items()},
            "corps": req.data,
        })
        methode = req.get_method()
        if methode == "GET" and path == "/health":
            return _json_reponse(200, {"status": self.health_status, "version": "test"})
        if methode == "GET" and path == "/inbox":
            if self.fail_inbox:
                return _json_reponse(503, {"message": "down"})
            limit = int((query.get("limit") or ["50"])[0])
            offset = int((query.get("offset") or ["0"])[0])
            depuis = (query.get("from") or [None])[0]
            items = []
            for m in self.messages:
                if depuis and analyse.normaliser_date(m.get("createdAt")) < str(depuis):
                    continue
                copie = dict(m)
                if (query.get("includeAttachments") or ["false"])[0] != "true":
                    copie["attachments"] = []
                items.append(copie)
            return _json_reponse(200, items[offset:offset + limit])
        if methode == "POST" and path == "/messages":
            if self.post_mode == "timeout":
                raise TimeoutError("timed out")
            if self.post_mode == "http500":
                return _json_reponse(500, {"message": "boom"})
            if self.post_mode == "http400":
                return _json_reponse(400, {"message": "bad request"})
            corps = json.loads(req.data.decode("utf-8")) if req.data else {}
            self.envoyes.append(corps)
            numeros = corps.get("phoneNumbers") or [""]
            return _json_reponse(202, {"id": corps.get("id"), "state": self.post_state,
                                        "recipients": [{"phoneNumber": numeros[0], "state": self.post_state}]})
        if methode == "GET" and path.startswith("/messages/"):
            if self.verify_mode == "timeout":
                raise TimeoutError("timed out")
            mid = urllib.parse.unquote(path.rsplit("/", 1)[1])
            etat = self.verify_state or self.post_state
            payload = {"id": mid, "state": etat}
            if self.verify_recipients_mode == "absent":
                pass
            elif self.verify_recipients_mode == "empty":
                payload["recipients"] = []
            elif self.verify_recipients_mode == "mixed":
                payload["recipients"] = [{"phoneNumber": AUTRE, "state": "Failed"},
                                          {"phoneNumber": AUTRE2, "state": "Sent"}]
            else:
                payload["recipients"] = [{"phoneNumber": AUTRE, "state": etat}]
            if self.verify_states is not None:
                payload["states"] = self.verify_states
            return _json_reponse(200, payload)
        if methode == "GET" and path.startswith("/inbox/") and "/attachments/" in path:
            morceaux = path.strip("/").split("/")
            mid, pid = urllib.parse.unquote(morceaux[1]), urllib.parse.unquote(morceaux[3])
            valeur = self.pieces.get((mid, pid))
            if valeur is None:
                return _json_reponse(404, {"message": "missing"})
            kind, payload = valeur
            if kind == "bin":
                return _FausseReponse(200, payload, {"Content-Type": "image/jpeg"})
            return _json_reponse(200, payload)
        return _json_reponse(404, {"message": "unknown route"})


class _BaseSms(unittest.TestCase):
    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)
        telephone.configurer("")
        self.addCleanup(telephone.configurer, "")
        epingler(self)
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self._ecrire()
        self.fake = _FauxOpener(_messages_bruts(), pieces={("m2", "7"): ("bin", b"\xff\xd8photo-bytes")})
        self._anciens = (connecteur._opener, auth._opener)
        connecteur._opener = self.fake
        auth._opener = self.fake
        self.addCleanup(self._restaurer)

    def _restaurer(self):
        connecteur._opener, auth._opener = self._anciens

    def _ecrire(self, **surcharge):
        reglages = {
            "SMS_GATEWAY_URL": "https://sms-gateway.example.test",
            "SMS_GATEWAY_USER": "demo_user",
            "SMS_GATEWAY_PASSWORD": SECRET,
            "SMS_GATEWAY_PHONE": MOI_BRUT,
            "ENVOI": "direct",
        }
        reglages.update(surcharge)
        coffre.ecrire("sms_gateway", "app", reglages)

    def _auto(self, ref, pf="PF-77"):
        return base.creer_autorisation(pf, "message", ref)


class TestAnalysePure(_BaseSms):
    def test_sms_normalisable(self):
        msg = analyse.analyser_message(_messages_bruts()[0])
        self.assertEqual(msg["ref_message"], "sms:m1")
        self.assertEqual(msg["canal_ref"], "sms:" + AUTRE)
        self.assertEqual(msg["auteur_telephone"], AUTRE)
        self.assertEqual(msg["auteur_messagerie_id"], "sms:" + AUTRE)
        self.assertEqual(msg["recu_le"], "2026-12-10T08:30:00Z")
        self.assertFalse(msg["de_titulaire"])
        canal = analyse.canal_de(msg)
        self.assertEqual(canal["type"], "chat_1a1")
        self.assertEqual(canal["ref_externe"], "sms:" + AUTRE)
        self.assertEqual(len(canal["membres"]), 1)
        self.assertEqual(canal["membres"][0]["telephone"], AUTRE)
        self.assertEqual(canal["membres"][0]["messagerie_id"], "sms:" + AUTRE)
        self.assertIsNone(canal["membres"][0]["compte_id"])

    def test_mms_pieces(self):
        msg = analyse.analyser_message(_messages_bruts()[1])
        self.assertTrue(msg["a_pieces"])
        self.assertEqual(msg["pieces"], [{"id": "m2::7", "nom": "photo.jpg",
                                           "type": "image/jpeg", "taille": 4}])

    def test_emetteur_non_normalisable_garde_le_message(self):
        msg = analyse.analyser_message(_messages_bruts()[2])
        self.assertEqual(msg["ref_message"], "sms:m3")
        self.assertIsNone(msg["auteur_telephone"])
        self.assertIsNone(msg["auteur_messagerie_id"])
        canal = analyse.canal_de(msg)
        self.assertEqual(canal["membres"], [])


class TestAuthEtMoi(_BaseSms):
    def test_contrat_registre(self):
        mod = registre.charger("sms_gateway")
        self.assertEqual((mod.NOM, mod.LIBELLE, mod.PREFIXE, mod.CHATS,
                          mod.ENVOI_PAR_CANAL, mod.TEXTE_BRUT, mod.TEXTE_MAX),
                         ("sms_gateway", "SMS gateway", "sms", True, True, True, 1600))
        self.assertEqual(base.manque_au_contrat(mod), [])

    def test_moi_retourne_le_telephone_du_coffre(self):
        moi = connecteur.moi()
        self.assertEqual(moi["adresses"], [MOI])
        self.assertEqual(moi["telephone"], MOI)
        self.assertEqual(moi["telephones"], [MOI])

    def test_droits_et_connexion_sans_secret(self):
        d = connecteur.droits()
        self.assertTrue(d["valide"])
        self.assertNotIn(SECRET, json.dumps(d) + str(d))
        cx = connecteur.connexion()
        self.assertTrue(cx["connecte"])
        self.assertNotIn(SECRET, json.dumps(cx))
        self.assertNotIn("Authorization", json.dumps(cx))

    def test_sante_en_echec(self):
        self.fake.health_status = "fail"
        with self.assertRaises(base.ErreurConnecteur) as e:
            connecteur.connexion()
        self.assertIn("health check failed", str(e.exception))
        self.assertNotIn(SECRET, str(e.exception))

    def test_url_publique_en_http_refusee(self):
        self._ecrire(SMS_GATEWAY_URL="http://phone.example.test:8080")
        with self.assertRaises(base.ErreurConnecteur) as e:
            auth.parametres()
        self.assertEqual(e.exception.code_erreur, "config_invalide")
        self.assertNotIn(SECRET, str(e.exception))

    def test_refus_envoi_hors_mode_direct(self):
        self._ecrire(ENVOI="brouillon")
        self.assertIn("ENVOI=direct", connecteur.refus_envoi())


class TestCollecte(_BaseSms):
    def test_premiere_passe_initiale(self):
        r = connecteur.collecter({}, {})
        self.assertTrue(r["premiere_passe"])
        self.assertEqual(r["sections_initiales"], ["chats"])
        self.assertEqual([m["ref_message"] for m in r["messages"]],
                         ["sms:m1", "sms:m2", "sms:m3"])
        canaux = {c["ref"]: c for c in r["canaux"]}
        self.assertEqual(canaux["sms:" + AUTRE]["type"], "chat_1a1")
        self.assertEqual(len(canaux["sms:" + AUTRE]["membres"]), 1)
        self.assertEqual(canaux["sms:" + AUTRE2]["membres"][0]["telephone"], AUTRE2)
        self.assertEqual(r["curseurs"]["depuis"], "2026-12-10T10:00:00Z")
        self.assertEqual(r["curseurs"]["chats"]["sms:" + AUTRE], "2026-12-10T08:30:00Z")
        appel = self.fake.appels[0]
        self.assertEqual(appel["path"], "/inbox")
        self.assertEqual(appel["query"].get("includeAttachments"), ["true"])
        self.assertTrue(appel["entetes"]["authorization"].startswith("Basic "))

    def test_premiere_passe_boite_vide_puis_premier_sms(self):
        self.fake.messages = []
        r1 = connecteur.collecter({}, {})
        self.assertTrue(r1["premiere_passe"])
        self.assertEqual(r1["sections_initiales"], ["chats"])
        self.assertEqual(r1["curseurs"]["chats"], {})
        self.fake.messages = _messages_bruts()[:1]
        r2 = connecteur.collecter(r1["curseurs"], {})
        self.assertFalse(r2["premiere_passe"])
        self.assertEqual(r2["sections_initiales"], [])
        self.assertEqual([m["ref_message"] for m in r2["messages"]], ["sms:m1"])

    def test_collecte_incrementale_avec_curseur(self):
        r1 = connecteur.collecter({}, {})
        self.fake.messages.append(
            {"id": "m4", "type": "SMS", "sender": AUTRE, "recipient": MOI,
             "contentPreview": "evening update.", "createdAt": "2026-12-10T12:00:00+01:00",
             "isEncrypted": False, "attachments": []})
        self.fake.appels.clear()
        r2 = connecteur.collecter(r1["curseurs"], {})
        self.assertFalse(r2["premiere_passe"])
        self.assertEqual(r2["sections_initiales"], [])
        self.assertIn("sms:m4", [m["ref_message"] for m in r2["messages"]])
        self.assertEqual(r2["curseurs"]["depuis"], "2026-12-10T11:00:00Z")
        self.assertEqual(self.fake.appels[0]["query"].get("from"), ["2026-12-10T10:00:00Z"])

    def test_erreur_de_lecture_curseur_fige(self):
        curseurs = {"v": 1, "depuis": "2026-12-10T08:30:00Z",
                    "chats": {"sms:" + AUTRE: "2026-12-10T08:30:00Z"}}
        self.fake.fail_inbox = True
        r = connecteur.collecter(curseurs, {})
        self.assertEqual(r["messages"], [])
        self.assertEqual(r["curseurs"]["depuis"], "2026-12-10T08:30:00Z")
        self.assertEqual(r["curseurs"]["chats"], curseurs["chats"])
        self.assertEqual(r["sections_en_echec"], ["chats"])
        self.assertTrue(r["avertissements"])
        self.assertNotIn(SECRET, " ".join(r["avertissements"]))

    def test_options_de_passe(self):
        for options in ({"sans_teams": True}, {"seulement_notes": True}):
            with self.subTest(options=options):
                self.fake.appels.clear()
                r = connecteur.collecter({}, options)
                self.assertEqual(r["messages"], [])
                self.assertEqual(self.fake.appels, [])
        r = connecteur.collecter({}, {"seulement_teams": True})
        self.assertEqual(len(r["messages"]), 3)

    def test_lire_chat_et_membres(self):
        lus = connecteur.lire_chat("sms:" + AUTRE)
        self.assertEqual([m["ref_message"] for m in lus], ["sms:m1"])
        self.assertEqual(connecteur.lire_chat(AUTRE, top=1), lus)
        self.assertEqual(connecteur.membres_chat("sms:" + AUTRE)[0]["telephone"], AUTRE)
        self.assertEqual(connecteur.membres_chat("sms:INFO-EXAMPLE"), [])


class TestEnvoi(_BaseSms):
    def test_sans_autorisation_refuse(self):
        with self.assertRaises(base.ErreurAutorisation):
            connecteur.envoyer_chat("sms:" + AUTRE, "Hello")
        self.assertEqual(self.fake.posts(), [])

    def test_autorisation_autre_canal_refusee(self):
        with self.assertRaises(base.ErreurAutorisation):
            connecteur.envoyer_chat("sms:" + AUTRE, "Hello",
                                    autorisation=self._auto("sms:+12025550199"))
        self.assertEqual(self.fake.posts(), [])

    def test_envoi_ferme_sans_direct(self):
        self._ecrire(ENVOI="brouillon")
        with self.assertRaises(base.ErreurConnecteur) as e:
            connecteur.envoyer_chat("sms:" + AUTRE, "Hello", autorisation=self._auto("sms:" + AUTRE))
        self.assertNotIsInstance(e.exception, base.ErreurEnvoiIncertain)
        self.assertEqual(self.fake.posts(), [])

    def test_envoyer_chat_un_seul_post(self):
        res = connecteur.envoyer_chat("sms:" + AUTRE, "Hello there",
                                      autorisation=self._auto("sms:" + AUTRE))
        self.assertEqual(len(self.fake.posts()), 1)
        corps = self.fake.envoyes[0]
        self.assertEqual(corps["textMessage"], {"text": "Hello there"})
        self.assertEqual(corps["phoneNumbers"], [AUTRE])
        self.assertTrue(corps["withDeliveryReport"])
        self.assertTrue(corps["id"].startswith("visum-"))
        self.assertLessEqual(len(corps["id"]), 36)
        self.assertEqual(res["ref_message"], "sms:" + corps["id"])
        self.assertEqual(res["http"], 202)

    def test_envoyer_nouveau_chat(self):
        cible = {"utilisateur": AUTRE, "par": "telephone", "telephone": AUTRE,
                 "ref_externe": "sms:" + AUTRE}
        res = connecteur.envoyer_nouveau_chat("pseudo-test", cible, "First hello",
                                              autorisation=self._auto("pseudo-test"))
        self.assertEqual(res["chat_id"], "sms:" + AUTRE)
        self.assertEqual(res["membres"][0]["telephone"], AUTRE)
        self.assertEqual(len(self.fake.posts()), 1)

    def test_timeout_post_incertain_un_seul_post(self):
        self.fake.post_mode = "timeout"
        with self.assertRaises(base.ErreurEnvoiIncertain):
            connecteur.envoyer_chat("sms:" + AUTRE, "Hello", autorisation=self._auto("sms:" + AUTRE))
        self.assertEqual(len(self.fake.posts()), 1)

    def test_http500_post_incertain_un_seul_post(self):
        self.fake.post_mode = "http500"
        with self.assertRaises(base.ErreurEnvoiIncertain):
            connecteur.envoyer_chat("sms:" + AUTRE, "Hello", autorisation=self._auto("sms:" + AUTRE))
        self.assertEqual(len(self.fake.posts()), 1)

    def test_http400_post_certain_sans_secret(self):
        self.fake.post_mode = "http400"
        with self.assertRaises(base.ErreurConnecteur) as e:
            connecteur.envoyer_chat("sms:" + AUTRE, "Hello", autorisation=self._auto("sms:" + AUTRE))
        self.assertNotIsInstance(e.exception, base.ErreurEnvoiIncertain)
        self.assertEqual(len(self.fake.posts()), 1)
        self.assertNotIn(SECRET, str(e.exception))

    def test_etat_failed_a_la_relecture(self):
        self.fake.verify_state = "Failed"
        with self.assertRaises(base.ErreurConnecteur) as e:
            connecteur.envoyer_chat("sms:" + AUTRE, "Hello", autorisation=self._auto("sms:" + AUTRE))
        self.assertNotIsInstance(e.exception, base.ErreurEnvoiIncertain)
        self.assertIn("Failed", str(e.exception))
        self.assertEqual(len(self.fake.posts()), 1)

    def test_failed_sans_recipients_incertain(self):
        self.fake.verify_state = "Failed"
        self.fake.verify_recipients_mode = "absent"
        with self.assertRaises(base.ErreurEnvoiIncertain):
            connecteur.envoyer_chat("sms:" + AUTRE, "Hello", autorisation=self._auto("sms:" + AUTRE))
        self.assertEqual(len(self.fake.posts()), 1)

    def test_failed_recipients_mixtes_incertain(self):
        self.fake.verify_state = "Failed"
        self.fake.verify_recipients_mode = "mixed"
        with self.assertRaises(base.ErreurEnvoiIncertain):
            connecteur.envoyer_chat("sms:" + AUTRE, "Hello", autorisation=self._auto("sms:" + AUTRE))
        self.assertEqual(len(self.fake.posts()), 1)

    def test_failed_avec_sent_dans_states_incertain(self):
        self.fake.verify_state = "Failed"
        self.fake.verify_states = {"Sent": "2026-12-10T10:00:00Z"}
        with self.assertRaises(base.ErreurEnvoiIncertain):
            connecteur.envoyer_chat("sms:" + AUTRE, "Hello", autorisation=self._auto("sms:" + AUTRE))
        self.assertEqual(len(self.fake.posts()), 1)

    def test_relecture_en_timeout_incertaine(self):
        self.fake.verify_mode = "timeout"
        with self.assertRaises(base.ErreurEnvoiIncertain):
            connecteur.envoyer_chat("sms:" + AUTRE, "Hello", autorisation=self._auto("sms:" + AUTRE))
        self.assertEqual(len(self.fake.posts()), 1)

    def test_appels_prevus(self):
        appels = connecteur.appels_prevus({"utilisateur": AUTRE, "telephone": AUTRE})
        self.assertEqual(appels[0]["methode"], "POST")
        self.assertEqual(appels[0]["chemin"], "/messages")
        self.assertEqual(appels[0]["cible"], AUTRE)


class TestPiecesEtRefus(_BaseSms):
    def test_lister_pieces(self):
        pieces = connecteur.lister_pieces("sms:m2")
        self.assertEqual(pieces[0]["id"], "m2::7")
        self.assertEqual(pieces[0]["nom"], "photo.jpg")

    def test_telecharger_binaire(self):
        dest = os.path.join(self.tmp.name, "pieces")
        chemin = connecteur.telecharger_piece("sms:m2", "m2::7", dest)
        with open(chemin, "rb") as f:
            self.assertEqual(f.read(), b"\xff\xd8photo-bytes")
        self.assertEqual(os.path.basename(chemin), "photo.jpg")

    def test_telecharger_json_base64(self):
        brut = b"\xff\xd8other-bytes"
        self.fake.pieces[("m2", "7")] = ("json", {
            "partId": 7, "contentType": "image/jpeg", "name": "photo2.jpg",
            "data": base64.b64encode(brut).decode("ascii"), "size": len(brut)})
        dest = os.path.join(self.tmp.name, "pieces-json")
        chemin, _ = connecteur.telecharger_piece_detail("sms:m2", "m2::7", dest)
        with open(chemin, "rb") as f:
            self.assertEqual(f.read(), brut)
        self.assertEqual(os.path.basename(chemin), "photo2.jpg")

    def test_taille_declaree_depassee_refusee(self):
        messages = _messages_bruts()
        messages[1] = dict(messages[1], attachments=[
            {"partId": 7, "contentType": "image/jpeg", "name": "photo.jpg",
             "size": rest.PIECE_MAX + 1}])
        self.fake.messages = messages
        dest = os.path.join(self.tmp.name, "pieces-big")
        with self.assertRaises(base.ErreurConnecteur):
            connecteur.telecharger_piece_detail("sms:m2", "m2::7", dest)
        self.assertFalse(os.path.exists(os.path.join(dest, "photo.jpg")))

    def test_extension_interdite_refusee(self):
        messages = _messages_bruts()
        messages[1] = dict(messages[1], attachments=[
            {"partId": 7, "contentType": "application/octet-stream", "name": "piece.exe", "size": 4}])
        self.fake.messages = messages
        dest = os.path.join(self.tmp.name, "pieces-exe")
        with self.assertRaises(base.ErreurConnecteur):
            connecteur.telecharger_piece_detail("sms:m2", "m2::7", dest)
        self.assertFalse(os.path.exists(os.path.join(dest, "piece.exe")))

    def test_operations_non_prises_en_charge(self):
        with self.assertRaises(base.ErreurConnecteur):
            connecteur.lire_mail("sms:m1")
        with self.assertRaises(base.ErreurConnecteur):
            connecteur.envoyer_mail_titulaire("Subject", "Text")
        with self.assertRaises(base.ErreurConnecteur):
            connecteur.reagir("sms:" + AUTRE, "sms:m1", "ok")
        with self.assertRaises(base.ErreurConnecteur):
            connecteur.envoyer_nouveau_groupe("pseudo-groupe", [{"telephone": AUTRE}], "Hello")

    def test_id_perime_et_voie_piece(self):
        self.assertFalse(connecteur.id_perime(base.ErreurConnecteur("x", statut=404)))
        self.assertFalse(connecteur.id_perime(base.ErreurConnecteur("x", statut=500)))
        self.assertEqual(connecteur.voie_piece("chat_1a1"), "mail")


if __name__ == "__main__":
    unittest.main()
