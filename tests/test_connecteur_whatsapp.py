"""Pure unit tests for the WhatsApp (GOWA) connector: fake opener only, zero network.

Fixtures are synthetic (`+3363998…` numbers, `example.test`, loopback URL). Covered:
JID analysis (device suffix, opaque `@lid`, groups, ignored chats), owner identity,
QR-free pairing (code never stored), collection (bootstrap, incremental, partial
failure), guarded sending (authorization, draft mode, uncertain classification with
exactly one POST), pieces/voice notes (size and safe path), and secret redaction.
"""
import configparser
import io
import json
import os
import sqlite3
import tempfile
import unittest
import urllib.error
import urllib.parse
from unittest.mock import patch

from assistant import coffre, collecte, config, connecteurs, historique, i18n, services_collecte
from assistant.cli import Contexte
from assistant.connecteurs import base, registre
from assistant.connecteurs import whatsapp as wa_pkg
from assistant.connecteurs.base import ErreurAutorisation, ErreurConnecteur, ErreurEnvoiIncertain
from assistant.connecteurs.whatsapp import analyse, auth, connecteur
from assistant.noyau import depot, telephone
from tests.coffre_essai import epingler

OWNER_TEL = "+33639980001"
OWNER_JID = "33639980001@s.whatsapp.net"
NADIA_JID = "33639980002@s.whatsapp.net"
CLAIRE_JID = "33639980003@s.whatsapp.net"
GROUPE_JID = "12036300123@g.us"
MOT_DE_PASSE = "demo-secret-password"


class _FausseReponse:
    def __init__(self, status=200, body=b"{}"):
        self.status = status
        self._body = body
        self.headers = {}

    def read(self, n=-1):
        return self._body if n < 0 else self._body[:n]

    def __enter__(self):
        return self

    def __exit__(self, *a):
        return False


def _json_reponse(obj, status=200):
    return _FausseReponse(status, json.dumps(obj).encode("utf-8"))


def _erreur_http(url, code):
    return urllib.error.HTTPError(url, code, "err", {}, io.BytesIO(b"{}"))


class _FauxGOWA:
    """Fake GOWA server behind the `rest.py` opener seam. Records every call; no replay."""

    def __init__(self, chats=(), messages=None, participants=None):
        self.chats = list(chats)
        self.messages = {k: list(v) for k, v in (messages or {}).items()}
        self.participants = participants or {}
        self.appels = []
        self.envoi = "ok"  # ok | timeout | http500 | http400 | http401 | sans_id
        self.chats_en_echec = set()
        self.pair_code = "1234-5678"
        self.login_code_statut = 200
        self.etat_appareil = {"is_connected": True, "is_logged_in": True, "jid": OWNER_JID}
        self.appareils = []
        self.download_mode = "json"  # json | binaire
        self.dl_octets = b"fake-voice-bytes"
        self.dl_nom = "note.ogg"
        self.dl_chemin = "statics/media/33639980002/note.ogg"
        self.dl_url = "http://127.0.0.1:3000/statics/media/33639980002/note.ogg"
        self.dl_taille = None  # None -> len(dl_octets)
        self.page_size_override = None

    def open(self, req, timeout=None):
        url = req.full_url
        corps = req.data
        self.appels.append({
            "methode": req.get_method(),
            "url": url,
            "entetes": {k.lower(): v for k, v in req.header_items()},
            "corps": corps,
            "timeout": timeout,
        })
        dec = urllib.parse.urlsplit(url)
        chemin = urllib.parse.unquote(dec.path)
        q = {k: v[0] for k, v in urllib.parse.parse_qs(dec.query).items()}
        methode = req.get_method()

        if methode == "POST" and chemin == "/send/message":
            if self.envoi == "timeout":
                raise TimeoutError("timed out")
            if self.envoi == "http500":
                raise _erreur_http(url, 500)
            if self.envoi == "http400":
                raise _erreur_http(url, 400)
            if self.envoi == "http401":
                raise _erreur_http(url, 401)
            if self.envoi == "sans_id":
                return _json_reponse({"code": "SUCCESS", "results": {"status": "ok"}})
            return _json_reponse({"code": "SUCCESS", "message": "Success",
                                   "results": {"message_id": "WAMSG-OK-1", "status": "ok"}})
        if methode == "GET" and chemin == "/chats":
            return self._page(self.chats, q)
        if methode == "GET" and chemin == "/group/participants":
            return self._page(self.participants.get(q.get("group_id", ""), []), q)
        if methode == "GET" and chemin.startswith("/chat/") and chemin.endswith("/messages"):
            jid = chemin[len("/chat/"):-len("/messages")]
            if jid in self.chats_en_echec:
                raise _erreur_http(url, 500)
            items = list(self.messages.get(jid, []))
            if q.get("start_time"):
                items = [m for m in items if str(m.get("timestamp", "")) >= q["start_time"]]
            return self._page(items, q, chat_info={"jid": jid})
        if methode == "POST" and chemin.startswith("/devices/") and chemin.endswith("/login/code"):
            if self.login_code_statut != 200:
                raise _erreur_http(url, self.login_code_statut)
            device_id = chemin.split("/")[2]
            return _json_reponse({"code": "SUCCESS", "results": {"device_id": device_id,
                                                                  "pair_code": self.pair_code}})
        if methode == "GET" and chemin.startswith("/devices/") and chemin.endswith("/status"):
            res = dict(self.etat_appareil)
            res.setdefault("device_id", chemin.split("/")[2])
            return _json_reponse({"code": "SUCCESS", "results": res})
        if methode == "GET" and chemin == "/devices":
            return self._page(self.appareils, q)
        if methode == "POST" and chemin == "/devices":
            return _json_reponse({"code": "SUCCESS", "results": {"device_id": "slot-cree"}})
        if methode == "GET" and chemin.startswith("/message/") and chemin.endswith("/download"):
            if self.download_mode == "binaire":
                return _FausseReponse(200, self.dl_octets)
            return _json_reponse({"code": "SUCCESS", "results": {
                "status": "Media downloaded successfully",
                "filename": self.dl_nom,
                "file_path": self.dl_chemin,
                "file_url": self.dl_url,
                "file_size": len(self.dl_octets) if self.dl_taille is None else self.dl_taille,
                "media_type": "audio",
            }})
        if methode == "GET" and chemin.startswith("/statics/"):
            return _FausseReponse(200, self.dl_octets)
        raise _erreur_http(url, 404)

    def _page(self, items, q, chat_info=None):
        try:
            limite = int(q.get("limit") or 100)
            offset = int(q.get("offset") or 0)
        except ValueError:
            limite, offset = 100, 0
        if self.page_size_override is not None:
            limite = min(limite, self.page_size_override)
        tranche = items[offset:offset + limite]
        res = {"data": tranche,
               "pagination": {"limit": limite, "offset": offset, "total": len(items)}}
        if chat_info is not None:
            res["chat_info"] = chat_info
        return _json_reponse({"code": "SUCCESS", "results": res})

    # -- helpers d'assertions
    def appels_sur(self, fragment, methode=None):
        return [a for a in self.appels
                if fragment in a["url"] and (methode is None or a["methode"] == methode)]

    def corps_json(self, appel):
        return json.loads(appel["corps"].decode("utf-8")) if appel["corps"] else {}


def _chat(jid, nom):
    return {"jid": jid, "name": nom, "last_message_time": "2026-12-10T09:00:00Z"}


def _msg(mid, chat_jid, sender_jid, nom, texte, ts, de_moi=False, **kw):
    m = {"id": mid, "chat_jid": chat_jid, "sender_jid": sender_jid,
         "sender_display_name": nom, "content": texte, "timestamp": ts,
         "is_from_me": de_moi}
    m.update(kw)
    return m


def _jeu_collecte():
    chats = [
        _chat(NADIA_JID, "Nadia Essai"),
        _chat(GROUPE_JID, "Family"),
        _chat("status@broadcast", "Status"),
        _chat("12036300999@newsletter", "Newsletter"),
    ]
    messages = {
        NADIA_JID: [
            _msg("WAMSG001", NADIA_JID, NADIA_JID, "Nadia Essai", "Hello", "2026-12-10T09:00:00Z"),
            _msg("WAMSG002", NADIA_JID, "33639980001:4@s.whatsapp.net", "Owner", "See you at five",
                 "2026-12-10T09:05:00Z", de_moi=True),
        ],
        GROUPE_JID: [
            _msg("WAMSG101", GROUPE_JID, "9988776655@lid", "Same Name", "Hi all",
                 "2026-12-10T08:00:00Z"),
            _msg("WAMSG102", GROUPE_JID, "1122334455@lid", "Same Name", "Morning",
                 "2026-12-10T08:05:00Z"),
            _msg("WAMSG103", GROUPE_JID, "33639980003:2@s.whatsapp.net", "Claire Essai", "Coffee?",
                 "2026-12-10T08:10:00Z"),
        ],
    }
    return chats, messages


class _BaseWa(unittest.TestCase):
    def setUp(self):
        self.store = epingler(self)
        registre.verrouiller(None)
        i18n.configurer("en")
        telephone.configurer("")
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(telephone.configurer, "")
        self._ecrire_reglages(envoi="brouillon")

    def _ecrire_reglages(self, envoi="brouillon", url="http://127.0.0.1:3000",
                         device="main-device", phone=OWNER_TEL):
        coffre.ecrire("whatsapp", "app", {
            "WHATSAPP_URL": url,
            "WHATSAPP_USER": "demo_user",
            "WHATSAPP_PASSWORD": MOT_DE_PASSE,
            "WHATSAPP_DEVICE": device,
            "WHATSAPP_PHONE": phone,
            "ENVOI": envoi,
        })

    def _autorisation(self, action, ref, pf="PF-TEST"):
        return base.creer_autorisation(pf, action, ref)


class TestAnalyseJid(_BaseWa):
    def test_normalisation_suffixe_appareil_et_prefixe(self):
        self.assertEqual(analyse.normaliser_jid("33639980001:4@s.whatsapp.net"),
                         "33639980001@s.whatsapp.net")
        self.assertEqual(analyse.normaliser_jid("wa:33639980001:12@s.whatsapp.net"),
                         "33639980001@s.whatsapp.net")
        self.assertEqual(analyse.normaliser_jid("9988776655@lid"), "9988776655@lid")
        self.assertEqual(analyse.normaliser_jid(""), "")

    def test_message_normal_telephone_depuis_jid_uniquement(self):
        m = analyse.analyser_message(_msg("WAMSG001", NADIA_JID, "33639980002:7@s.whatsapp.net",
                                          "Nadia Essai", "Hello", "2026-12-10T09:00:00Z"))
        self.assertEqual(m["ref_message"], "wa:WAMSG001")
        self.assertEqual(m["canal_ref"], "wa:" + NADIA_JID)
        self.assertEqual(m["auteur_messagerie_id"], "wa:" + NADIA_JID)
        self.assertEqual(m["auteur_telephone"], "+33639980002")
        self.assertFalse(m["de_titulaire"])
        self.assertIsNone(m["mentionne_titulaire"])
        self.assertIsNone(m["auteur_mail"])

    def test_message_du_titulaire_from_me(self):
        m = analyse.analyser_message(_msg("WAMSG002", NADIA_JID, "33639980001:4@s.whatsapp.net", "Owner",
                                          "Mine", "2026-12-10T09:05:00Z", de_moi=True))
        self.assertTrue(m["de_titulaire"])
        self.assertEqual(m["auteur_messagerie_id"], "wa:" + OWNER_JID)
        self.assertEqual(m["auteur_telephone"], OWNER_TEL)

    def test_lid_opaque_jamais_fusionne_par_le_nom(self):
        a = analyse.analyser_message(_msg("A1", GROUPE_JID, "9988776655@lid", "Same Name",
                                          "one", "2026-12-10T08:00:00Z"))
        b = analyse.analyser_message(_msg("A2", GROUPE_JID, "1122334455@lid", "Same Name",
                                          "two", "2026-12-10T08:01:00Z"))
        self.assertEqual(a["auteur_messagerie_id"], "wa:9988776655@lid")
        self.assertEqual(b["auteur_messagerie_id"], "wa:1122334455@lid")
        self.assertNotEqual(a["auteur_messagerie_id"], b["auteur_messagerie_id"])
        self.assertIsNone(a["auteur_telephone"])
        self.assertIsNone(b["auteur_telephone"])
        # an explicit phone field from the API is the only other phone source
        c = analyse.analyser_message(_msg("A3", GROUPE_JID, "9988776655@lid", "Same Name",
                                          "three", "2026-12-10T08:02:00Z",
                                          sender_phone="33639980077"))
        self.assertEqual(c["auteur_telephone"], "+33639980077")
        self.assertEqual(c["auteur_messagerie_id"], "wa:9988776655@lid")

    def test_groupe_status_newsletter_et_horodatage(self):
        m = analyse.analyser_message(_msg("G1", GROUPE_JID, CLAIRE_JID, "Claire Essai",
                                          "hi", "2026-12-10T11:00:00+02:00"))
        self.assertEqual(m["canal_ref"], "wa:" + GROUPE_JID)
        self.assertEqual(m["recu_le"], "2026-12-10T09:00:00Z")
        canal = analyse.analyser_chat(_chat(GROUPE_JID, "Family"))
        self.assertEqual((canal["ref"], canal["type"]), ("wa:" + GROUPE_JID, "chat_groupe"))
        canal1 = analyse.analyser_chat(_chat(NADIA_JID, "Nadia Essai"))
        self.assertEqual(canal1["type"], "chat_1a1")
        self.assertIsNone(analyse.analyser_message(
            _msg("S1", "status@broadcast", NADIA_JID, "N", "x", "2026-12-10T09:00:00Z")))
        self.assertIsNone(analyse.analyser_message(
            _msg("N1", "12036300999@newsletter", NADIA_JID, "N", "x", "2026-12-10T09:00:00Z")))
        self.assertIsNone(analyse.analyser_chat(_chat("status@broadcast", "Status")))
        self.assertIsNone(analyse.analyser_chat(_chat("12036300999@newsletter", "N")))
        self.assertTrue(analyse.est_ignore("status@broadcast"))
        self.assertTrue(analyse.est_ignore("1203@newsletter"))
        self.assertFalse(analyse.est_ignore(NADIA_JID))

    def test_note_vocale_piece_encodee(self):
        m = analyse.analyser_message(_msg(
            "WAMSGV1", NADIA_JID, NADIA_JID, "Nadia Essai", "", "2026-12-10T09:10:00Z",
            media_type="audio", filename="voice-note.ogg", file_length=4321))
        self.assertTrue(m["a_pieces"])
        self.assertEqual(m["pieces"], [{"id": NADIA_JID + "::WAMSGV1", "nom": "voice-note.ogg",
                                        "type": "audio/ogg", "taille": 4321}])

    def test_repond_a_prefixe_wa_exact_pas_lstrip(self):
        # an id starting with w/a letters must survive intact (no `.lstrip("wa:")` eating)
        m = analyse.analyser_message(_msg(
            "R1", NADIA_JID, NADIA_JID, "Nadia Essai", "reply", "2026-12-10T09:00:00Z",
            context_metadata='{"replied_to_id": "abcXYZ123"}'))
        self.assertEqual(m["repond_a_ref"], "wa:abcXYZ123")
        m2 = analyse.analyser_message(_msg(
            "R2", NADIA_JID, NADIA_JID, "Nadia Essai", "reply", "2026-12-10T09:01:00Z",
            replied_to_id="waXYZ999"))
        self.assertEqual(m2["repond_a_ref"], "wa:waXYZ999")
        m3 = analyse.analyser_message(_msg(
            "R3", NADIA_JID, NADIA_JID, "Nadia Essai", "reply", "2026-12-10T09:02:00Z",
            replied_to_id="wa:abcXYZ123"))
        self.assertEqual(m3["repond_a_ref"], "wa:abcXYZ123")

    def test_chemin_sur_refuse_les_echappements(self):
        self.assertEqual(analyse.chemin_sur("statics/media/x/note.ogg"),
                         "statics/media/x/note.ogg")
        for mauvais in ("../secret.ogg", "a/../../secret.ogg", "/etc/passwd", "", "C:\\x.ogg"):
            with self.subTest(chemin=mauvais):
                with self.assertRaises(ValueError):
                    analyse.chemin_sur(mauvais)


class TestAuthEtMoi(_BaseWa):
    def test_parametres_et_droits_sans_secret(self):
        p = auth.parametres()
        self.assertEqual(p["url"], "http://127.0.0.1:3000")
        self.assertEqual(p["auth"], ("demo_user", MOT_DE_PASSE))
        self.assertEqual(p["device_id"], "main-device")
        self.assertEqual(p["telephone"], OWNER_TEL)
        d = auth.droits()
        self.assertTrue(d["valide"])
        self.assertEqual(d["scopes"], ["whatsapp:read"])
        self.assertEqual(d["compte"], OWNER_TEL)
        self.assertNotIn(MOT_DE_PASSE, str(d))
        self.assertNotIn("main-device", str(d))
        self.assertFalse(auth.envoi_direct())
        self.assertIn("ENVOI=direct", connecteur.refus_envoi() or "")

    def test_parametres_sans_url_refuse_sans_secret(self):
        coffre.fusionner_app("whatsapp", {"WHATSAPP_URL": ""})
        with self.assertRaises(ErreurConnecteur) as e:
            auth.parametres()
        self.assertNotIn(MOT_DE_PASSE, str(e.exception))
        d = auth.droits()
        self.assertFalse(d["valide"])
        self.assertNotIn(MOT_DE_PASSE, str(d))

    def test_moi_retourne_le_telephone_du_titulaire(self):
        info = connecteur.moi()
        self.assertEqual(info["telephone"], OWNER_TEL)
        self.assertEqual(info["telephones"], [OWNER_TEL])
        self.assertEqual(info["messagerie_id"], "wa:" + OWNER_JID)
        self.assertEqual(info["messagerie_ids"], ["wa:" + OWNER_JID])
        self._ecrire_reglages(phone="")
        info2 = connecteur.moi()
        self.assertIsNone(info2["telephone"])
        self.assertEqual(info2["messagerie_ids"], [])

    def test_connexion_etat_session_appareillee(self):
        faux = _FauxGOWA()
        faux.etat_appareil = {"is_connected": True, "is_logged_in": True, "jid": "33639980001:3@s.whatsapp.net"}
        r = connecteur.connexion(True, opener=faux)
        self.assertTrue(r["connecte"])
        self.assertEqual(r["jid"], OWNER_JID)
        self.assertEqual(r["appareil"], "main-device")
        self.assertEqual(len(faux.appels_sur("/status", "GET")), 1)
        self.assertEqual(faux.appels[0]["entetes"].get("x-device-id"), "main-device")
        self.assertTrue(faux.appels[0]["entetes"].get("authorization", "").startswith("Basic "))

    def test_appairage_code_jamais_stocke(self):
        faux = _FauxGOWA()
        faux.etat_appareil = {"is_connected": False, "is_logged_in": False, "jid": ""}
        avant = dict(self.store)
        r = connecteur.connexion(False, opener=faux)
        self.assertEqual(r["code_appairage"], "1234-5678")
        self.assertIn("Linked devices", r["consigne"])
        self.assertEqual(dict(self.store), avant)  # vault untouched: the code is never stored
        self.assertNotIn("1234-5678", str(auth.droits()))
        appels = faux.appels_sur("/login/code", "POST")
        self.assertEqual(len(appels), 1)
        self.assertEqual(faux.corps_json(appels[0]), {"phone": "33639980001"})
        self.assertIn("/devices/main-device/login/code", appels[0]["url"])

    def test_appairage_deja_connecte_sans_code(self):
        faux = _FauxGOWA()  # connected by default
        r = connecteur.connexion(False, opener=faux)
        self.assertTrue(r["connecte"])
        self.assertFalse(r["appairage"])
        self.assertNotIn("code_appairage", r)
        self.assertEqual(faux.appels_sur("/login/code"), [])

    def test_appairage_sans_appareil_configure_uses_first_slot(self):
        self._ecrire_reglages(device="")
        faux = _FauxGOWA()
        faux.appareils = [{"id": "slot-1", "state": "disconnected", "jid": ""}]
        r = connecteur.connexion(False, opener=faux)
        self.assertEqual(r["appareil"], "slot-1")
        self.assertEqual(r["code_appairage"], "1234-5678")
        self.assertEqual(len(faux.appels_sur("/login/code", "POST")), 1)

    def test_connecte_sans_logged_in_redemande_appairage(self):
        # whatsmeow `is_connected` alone (socket up, not paired) must not count as paired
        faux = _FauxGOWA()
        faux.etat_appareil = {"is_connected": True, "is_logged_in": False, "jid": ""}
        etat = connecteur.connexion(True, opener=faux)
        self.assertFalse(etat["connecte"])
        r = connecteur.connexion(False, opener=faux)
        self.assertEqual(r["code_appairage"], "1234-5678")
        self.assertEqual(len(faux.appels_sur("/login/code", "POST")), 1)

    def test_appairage_refuse_classe_sans_secret(self):
        faux = _FauxGOWA()
        faux.etat_appareil = {"is_connected": False, "is_logged_in": False, "jid": ""}
        faux.login_code_statut = 400
        with self.assertRaises(auth.ErreurAuth) as e:
            connecteur.connexion(False, opener=faux)
        self.assertIn("HTTP 400", str(e.exception))
        self.assertNotIn(MOT_DE_PASSE, str(e.exception))


class TestCollecte(_BaseWa):
    def test_amorcage_initial_ferme(self):
        chats, messages = _jeu_collecte()
        faux = _FauxGOWA(chats, messages)
        r = connecteur.collecter({}, {}, opener=faux)
        self.assertEqual(r["sections_initiales"], ["chats"])
        self.assertTrue(r["premiere_passe"])
        refs = [m["ref_message"] for m in r["messages"]]
        self.assertEqual(refs, ["wa:WAMSG101", "wa:WAMSG102", "wa:WAMSG103",
                                "wa:WAMSG001", "wa:WAMSG002"])
        self.assertEqual({c["ref"] for c in r["canaux"]},
                         {"wa:" + NADIA_JID, "wa:" + GROUPE_JID})
        self.assertEqual(r["curseurs"]["chats"]["wa:" + NADIA_JID]["ts"], "2026-12-10T09:05:00Z")
        self.assertIn("wa:WAMSG001", r["curseurs"]["chats"]["wa:" + NADIA_JID]["vus"])
        urls = [a["url"] for a in faux.appels]
        self.assertFalse(any("broadcast" in u or "newsletter" in u for u in urls))
        self.assertTrue(all(a["entetes"].get("x-device-id") == "main-device" for a in faux.appels))
        self.assertTrue(all(MOT_DE_PASSE not in a["url"] for a in faux.appels))

    def test_incremental_puis_aucun_nouveau(self):
        chats, messages = _jeu_collecte()
        faux = _FauxGOWA(chats, messages)
        r1 = connecteur.collecter({}, {}, opener=faux)
        faux.messages[NADIA_JID].append(_msg(
            "WAMSG003", NADIA_JID, NADIA_JID, "Nadia Essai", "New one", "2026-12-10T09:20:00Z"))
        r2 = connecteur.collecter(r1["curseurs"], {}, opener=faux)
        self.assertEqual([m["ref_message"] for m in r2["messages"]], ["wa:WAMSG003"])
        self.assertEqual(r2["sections_initiales"], [])
        self.assertEqual(r2["curseurs"]["chats"]["wa:" + NADIA_JID]["ts"], "2026-12-10T09:20:00Z")
        r3 = connecteur.collecter(r2["curseurs"], {}, opener=faux)
        self.assertEqual(r3["messages"], [])

    def test_erreur_partielle_d_un_chat_curseur_gele(self):
        chats, messages = _jeu_collecte()
        faux = _FauxGOWA(chats, messages)
        r1 = connecteur.collecter({}, {}, opener=faux)
        faux.messages[NADIA_JID].append(_msg(
            "WAMSG003", NADIA_JID, NADIA_JID, "Nadia Essai", "New one", "2026-12-10T09:20:00Z"))
        faux.chats_en_echec = {GROUPE_JID}
        r2 = connecteur.collecter(r1["curseurs"], {}, opener=faux)
        self.assertEqual([m["ref_message"] for m in r2["messages"]], ["wa:WAMSG003"])
        self.assertTrue(any(GROUPE_JID in a for a in r2["avertissements"]))
        self.assertEqual(r2["curseurs"]["chats"]["wa:" + GROUPE_JID],
                         r1["curseurs"]["chats"]["wa:" + GROUPE_JID])
        self.assertEqual(r2["curseurs"]["chats"]["wa:" + NADIA_JID]["ts"], "2026-12-10T09:20:00Z")

    def test_options_sans_teams_et_notes_rien(self):
        chats, messages = _jeu_collecte()
        faux = _FauxGOWA(chats, messages)
        for options in ({"sans_teams": True}, {"seulement_notes": True}):
            with self.subTest(options=options):
                r = connecteur.collecter({"chats": {}}, options, opener=faux)
                self.assertEqual(r["messages"], [])
                self.assertEqual(r["canaux"], [])
        self.assertEqual(faux.appels, [])
        r = connecteur.collecter({}, {"seulement_teams": True}, opener=faux)
        self.assertEqual(len(r["messages"]), 5)
        self.assertEqual(r["sections_initiales"], ["chats"])

    def test_amorcage_vide_puis_premier_message_conserve(self):
        faux = _FauxGOWA()  # empty box on the first pass: chats cursor is {}
        r1 = connecteur.collecter({}, {}, opener=faux)
        self.assertEqual(r1["curseurs"]["chats"], {})
        faux.chats = [_chat(NADIA_JID, "Nadia Essai")]
        faux.messages = {NADIA_JID: [
            _msg("WAMSG000", NADIA_JID, NADIA_JID, "Nadia Essai", "Very old",
                 "2026-12-07T09:00:00Z"),
            _msg("WAMSG001", NADIA_JID, NADIA_JID, "Nadia Essai", "First real one",
                 "2026-12-10T09:00:00Z"),
        ]}
        r2 = connecteur.collecter(r1["curseurs"], {}, opener=faux)
        self.assertEqual(r2["sections_initiales"], [])
        self.assertEqual([m["ref_message"] for m in r2["messages"]], ["wa:WAMSG001"])
        self.assertIn("wa:" + NADIA_JID, r2["curseurs"]["chats"])

    def test_nouveau_contact_apres_amorcage_messages_recents_seuls(self):
        chats, messages = _jeu_collecte()
        faux = _FauxGOWA(chats[:1], {NADIA_JID: messages[NADIA_JID]})
        r1 = connecteur.collecter({}, {}, opener=faux)
        faux.chats = list(faux.chats) + [_chat(CLAIRE_JID, "Claire Essai")]
        faux.messages[CLAIRE_JID] = [
            _msg("WAMSG201", CLAIRE_JID, CLAIRE_JID, "Claire Essai", "Old history",
                 "2026-12-10T07:00:00Z"),
            _msg("WAMSG202", CLAIRE_JID, CLAIRE_JID, "Claire Essai", "Recent enough",
                 "2026-12-10T08:30:00Z"),
            _msg("WAMSG203", CLAIRE_JID, CLAIRE_JID, "Claire Essai", "Brand new",
                 "2026-12-10T09:30:00Z"),
        ]
        r2 = connecteur.collecter(r1["curseurs"], {}, opener=faux)
        # threshold = latest cursor (09:05) - 1h = 08:05: 07:00 dropped, 08:30+ kept
        self.assertEqual([m["ref_message"] for m in r2["messages"]],
                         ["wa:WAMSG202", "wa:WAMSG203"])
        self.assertIn("wa:" + CLAIRE_JID, r2["curseurs"]["chats"])

    def test_lire_chat_filtre_apres(self):
        chats, messages = _jeu_collecte()
        faux = _FauxGOWA(chats, messages)
        lus = connecteur.lire_chat("wa:" + NADIA_JID, apres_iso="2026-12-10T09:00:00Z",
                                   opener=faux)
        self.assertEqual([m["ref_message"] for m in lus], ["wa:WAMSG002"])
        lus2 = connecteur.lire_chat(NADIA_JID, opener=faux)
        self.assertEqual(len(lus2), 2)


class TestEnvoi(_BaseWa):
    REF = "wa:" + NADIA_JID

    def setUp(self):
        super().setUp()
        self.faux = _FauxGOWA()

    def _posts(self):
        return self.faux.appels_sur("/send/message", "POST")

    def test_sans_autorisation_refuse_avant_tout_appel(self):
        with self.assertRaises(ErreurAutorisation):
            connecteur.envoyer_chat(self.REF, "Hello", autorisation=None, opener=self.faux)
        mauvaise = self._autorisation("message", "wa:autre@example.test")
        with self.assertRaises(ErreurAutorisation):
            connecteur.envoyer_chat(self.REF, "Hello", autorisation=mauvaise, opener=self.faux)
        self.assertEqual(self.faux.appels, [])

    def test_envoi_ferme_brouillon_zero_post(self):
        aut = self._autorisation("message", self.REF)
        with self.assertRaises(ErreurConnecteur) as e:
            connecteur.envoyer_chat(self.REF, "Hello", autorisation=aut, opener=self.faux)
        self.assertNotIsInstance(e.exception, ErreurEnvoiIncertain)
        self.assertEqual(self._posts(), [])

    def test_succes_un_seul_post_avec_cle_idempotence(self):
        self._ecrire_reglages(envoi="direct")
        aut = self._autorisation("message", self.REF)
        r = connecteur.envoyer_chat(self.REF, "Hello there", autorisation=aut, opener=self.faux)
        self.assertEqual((r["ref_message"], r["http"]), ("wa:WAMSG-OK-1", 200))
        posts = self._posts()
        self.assertEqual(len(posts), 1)
        self.assertEqual(self.faux.corps_json(posts[0]),
                         {"phone": NADIA_JID, "message": "Hello there"})
        cle = posts[0]["entetes"].get("idempotency-key", "")
        self.assertTrue(cle.startswith("visum-PF-TEST-"))
        self.assertEqual(posts[0]["entetes"].get("x-device-id"), "main-device")
        self.assertTrue(posts[0]["entetes"].get("authorization", "").startswith("Basic "))

    def test_incertains_un_seul_post(self):
        self._ecrire_reglages(envoi="direct")
        for mode in ("timeout", "http500", "sans_id"):
            with self.subTest(mode=mode):
                self.faux.envoi = mode
                self.faux.appels = []
                aut = self._autorisation("message", self.REF)
                with self.assertRaises(ErreurEnvoiIncertain):
                    connecteur.envoyer_chat(self.REF, "Ping", autorisation=aut,
                                            opener=self.faux)
                self.assertEqual(len(self._posts()), 1)

    def test_4xx_certain_un_seul_post_sans_secret(self):
        self._ecrire_reglages(envoi="direct")
        self.faux.envoi = "http401"
        aut = self._autorisation("message", self.REF)
        with self.assertRaises(ErreurConnecteur) as e:
            connecteur.envoyer_chat(self.REF, "Ping", autorisation=aut, opener=self.faux)
        self.assertNotIsInstance(e.exception, ErreurEnvoiIncertain)
        self.assertEqual(len(self._posts()), 1)
        self.assertNotIn(MOT_DE_PASSE, str(e.exception))
        self.assertNotIn("demo_user", str(e.exception))

    def test_http400_certain(self):
        self._ecrire_reglages(envoi="direct")
        self.faux.envoi = "http400"
        aut = self._autorisation("message", self.REF)
        with self.assertRaises(ErreurConnecteur) as e:
            connecteur.envoyer_chat(self.REF, "Ping", autorisation=aut, opener=self.faux)
        self.assertNotIsInstance(e.exception, ErreurEnvoiIncertain)
        self.assertEqual(len(self._posts()), 1)

    def test_nouveau_chat_cible_jid_et_telephone(self):
        self._ecrire_reglages(envoi="direct")
        pseudo = "chat-nouveau:7"
        aut = self._autorisation("message", pseudo)
        cible = {"utilisateur": NADIA_JID, "par": "messagerie_id",
                 "ref_externe": "wa:" + NADIA_JID, "nom": "Nadia Essai"}
        r = connecteur.envoyer_nouveau_chat(pseudo, cible, "First hello",
                                            autorisation=aut, opener=self.faux)
        self.assertEqual(r["chat_id"], "wa:" + NADIA_JID)
        self.assertEqual(r["ref_message"], "wa:WAMSG-OK-1")
        self.assertEqual(len(self._posts()), 1)
        self.assertEqual(self.faux.corps_json(self._posts()[0])["phone"], NADIA_JID)
        mids = {m.get("messagerie_id") for m in r["membres"]}
        self.assertIn("wa:" + NADIA_JID, mids)
        self.assertIn("wa:" + OWNER_JID, mids)

        self.faux.appels = []
        cible_tel = {"utilisateur": "+33639980002", "par": "telephone"}
        r2 = connecteur.envoyer_nouveau_chat(pseudo, cible_tel, "By phone",
                                             autorisation=aut, opener=self.faux)
        self.assertEqual(r2["chat_id"], "wa:" + NADIA_JID)
        self.assertEqual(self.faux.corps_json(self._posts()[0])["phone"], NADIA_JID)

    def test_capacites_absentes_refus_classe(self):
        with self.assertRaises(ErreurAutorisation):
            connecteur.reagir(self.REF, "wa:WAMSG001", "like", autorisation=None, opener=self.faux)
        aut_r = self._autorisation("reaction", self.REF)
        with self.assertRaises(ErreurConnecteur) as e:
            connecteur.reagir(self.REF, "wa:WAMSG001", "like", autorisation=aut_r, opener=self.faux)
        self.assertNotIsInstance(e.exception, ErreurEnvoiIncertain)
        aut_m = self._autorisation("mail", None)
        with self.assertRaises(ErreurConnecteur):
            connecteur.envoyer_mail_titulaire("Subject", "Body", autorisation=aut_m,
                                              opener=self.faux)
        pseudo_g = "chat-groupe-nouveau:7,8"
        aut_g = self._autorisation("message", pseudo_g)
        with self.assertRaises(ErreurConnecteur):
            connecteur.envoyer_nouveau_groupe(pseudo_g, [], "Hello",
                                              autorisation=aut_g, opener=self.faux)
        self.assertEqual(self.faux.appels, [])
        prevus = connecteur.appels_prevus({"utilisateur": NADIA_JID})
        self.assertEqual(prevus[0]["chemin"], "/send/message")


class TestPiecesEtMembres(_BaseWa):
    def _jeu_pieces(self):
        chats = [_chat(NADIA_JID, "Nadia Essai")]
        messages = {NADIA_JID: [_msg(
            "WAMSGV1", NADIA_JID, NADIA_JID, "Nadia Essai", "", "2026-12-10T09:10:00Z",
            media_type="audio", filename="voice-note.ogg", file_length=15)]}
        return chats, messages

    def test_lister_pieces_note_vocale(self):
        chats, messages = self._jeu_pieces()
        faux = _FauxGOWA(chats, messages)
        pieces = connecteur.lister_pieces("wa:WAMSGV1", opener=faux)
        self.assertEqual(pieces[0]["id"], NADIA_JID + "::WAMSGV1")
        self.assertEqual(pieces[0]["nom"], "voice-note.ogg")
        self.assertEqual(pieces[0]["taille"], 15)

    def test_telecharger_json_gowa(self):
        chats, messages = self._jeu_pieces()
        faux = _FauxGOWA(chats, messages)
        faux.dl_octets = b"fake-voice-bytes"  # 16 octets
        messages[NADIA_JID][0]["file_length"] = len(faux.dl_octets)
        faux.dl_nom = "voice-note.ogg"
        faux.dl_taille = None
        with tempfile.TemporaryDirectory() as dossier:
            chemin = connecteur.telecharger_piece(
                "wa:WAMSGV1", NADIA_JID + "::WAMSGV1", dossier, opener=faux)
            self.assertEqual(os.path.basename(chemin), "voice-note.ogg")
            with open(chemin, "rb") as f:
                self.assertEqual(f.read(), faux.dl_octets)
            if os.name != "nt":
                self.assertEqual(os.stat(chemin).st_mode & 0o777, 0o600)
        dl = faux.appels_sur("/download", "GET")
        self.assertEqual(len(dl), 1)
        self.assertIn("phone=" + urllib.parse.quote(NADIA_JID), dl[0]["url"])
        self.assertEqual(len(faux.appels_sur("/statics/", "GET")), 1)

    def test_telecharger_binaire_direct(self):
        chats, messages = self._jeu_pieces()
        faux = _FauxGOWA(chats, messages)
        faux.download_mode = "binaire"
        faux.dl_octets = b"0123456789abcde"  # 15 octets = file_length
        with tempfile.TemporaryDirectory() as dossier:
            chemin, joint = connecteur.telecharger_piece_detail(
                "wa:WAMSGV1", NADIA_JID + "::WAMSGV1", dossier, opener=faux)
            self.assertIsNone(joint)
            self.assertEqual(os.path.basename(chemin), "voice-note.ogg")
            with open(chemin, "rb") as f:
                self.assertEqual(f.read(), faux.dl_octets)

    def test_telecharger_taille_annoncee_fausse_refusee(self):
        chats, messages = self._jeu_pieces()
        faux = _FauxGOWA(chats, messages)
        faux.dl_taille = 9999
        with tempfile.TemporaryDirectory() as dossier:
            with self.assertRaises(ErreurConnecteur):
                connecteur.telecharger_piece("wa:WAMSGV1", NADIA_JID + "::WAMSGV1",
                                             dossier, opener=faux)
            self.assertEqual(os.listdir(dossier), [])

    def test_telecharger_chemin_dangereux_refuse_avant_telechargement(self):
        chats, messages = self._jeu_pieces()
        faux = _FauxGOWA(chats, messages)
        faux.dl_chemin = "../../secret.ogg"
        faux.dl_url = "http://127.0.0.1:3000/statics/secret.ogg"
        with tempfile.TemporaryDirectory() as dossier:
            with self.assertRaises(ErreurConnecteur):
                connecteur.telecharger_piece("wa:WAMSGV1", NADIA_JID + "::WAMSGV1",
                                             dossier, opener=faux)
            self.assertEqual(os.listdir(dossier), [])
        self.assertEqual(faux.appels_sur("/statics/", "GET"), [])

    def _telecharger_url_refusee(self, faux):
        with tempfile.TemporaryDirectory() as dossier:
            with self.assertRaises(ErreurConnecteur):
                connecteur.telecharger_piece("wa:WAMSGV1", NADIA_JID + "::WAMSGV1",
                                             dossier, opener=faux)
            self.assertEqual(os.listdir(dossier), [])
        self.assertEqual(faux.appels_sur("/statics/", "GET"), [])

    def test_telecharger_file_url_hote_externe_refusee(self):
        chats, messages = self._jeu_pieces()
        faux = _FauxGOWA(chats, messages)
        faux.dl_url = "https://gowa.example.test/statics/media/33639980002/note.ogg"
        self._telecharger_url_refusee(faux)

    def test_telecharger_file_url_autre_port_loopback_refusee(self):
        chats, messages = self._jeu_pieces()
        faux = _FauxGOWA(chats, messages)
        faux.dl_url = "http://127.0.0.1:3001/statics/media/33639980002/note.ogg"
        self._telecharger_url_refusee(faux)

    def test_telecharger_file_url_downgrade_https_http_refusee(self):
        self._ecrire_reglages(url="https://gowa.example.test")
        chats, messages = self._jeu_pieces()
        faux = _FauxGOWA(chats, messages)
        faux.dl_url = "http://gowa.example.test/statics/media/33639980002/note.ogg"
        self._telecharger_url_refusee(faux)

    def test_telecharger_extension_interdite_refusee(self):
        chats, messages = self._jeu_pieces()
        faux = _FauxGOWA(chats, messages)
        faux.dl_nom = "charge.exe"
        faux.dl_octets = b"fake-voice-bytes"
        with tempfile.TemporaryDirectory() as dossier:
            with self.assertRaises(ErreurConnecteur):
                connecteur.telecharger_piece("wa:WAMSGV1", NADIA_JID + "::WAMSGV1",
                                             dossier, opener=faux)
            self.assertEqual(os.listdir(dossier), [])

    def test_piece_id_sans_chat_refuse(self):
        faux = _FauxGOWA()
        with tempfile.TemporaryDirectory() as dossier:
            with self.assertRaises(ErreurConnecteur):
                connecteur.telecharger_piece("wa:WAMSGV1", "WAMSGV1", dossier, opener=faux)
        self.assertEqual(faux.appels, [])

    def test_membres_groupe_lid_et_telephone_explicite(self):
        participants = {GROUPE_JID: [
            {"jid": "9988776655@lid", "phone_number": "", "display_name": "Anon One"},
            {"jid": CLAIRE_JID, "phone_number": "33639980003", "display_name": "Claire Essai"},
        ]}
        faux = _FauxGOWA(participants=participants)
        membres = connecteur.membres_chat("wa:" + GROUPE_JID, opener=faux)
        par_mid = {m["messagerie_id"]: m for m in membres}
        self.assertIsNone(par_mid["wa:9988776655@lid"]["telephone"])
        self.assertEqual(par_mid["wa:" + CLAIRE_JID]["telephone"], "+33639980003")
        self.assertEqual(membres[0]["telephone"], OWNER_TEL)

    def test_membres_1a1_titulaire_et_contrepartie(self):
        faux = _FauxGOWA()
        membres = connecteur.membres_chat("wa:" + NADIA_JID, opener=faux)
        mids = {m["messagerie_id"] for m in membres}
        self.assertEqual(mids, {"wa:" + OWNER_JID, "wa:" + NADIA_JID})
        self.assertEqual(faux.appels, [])


class TestHistorique(_BaseWa):
    def test_lister_chats_historique_pagination_et_troncature(self):
        chats = [
            _chat(NADIA_JID, "Nadia Essai"),
            {"jid": GROUPE_JID, "name": "Family", "last_message_time": "2026-12-05T10:00:00Z", "archived": True},
            {"jid": "33639980002:4@s.whatsapp.net", "name": "Nadia Dup", "last_message_time": "2026-12-09T09:00:00Z"},
            _chat("status@broadcast", "Status"),
            _chat("12036300999@newsletter", "Newsletter"),
            {"jid": CLAIRE_JID, "name": "Claire Essai", "last_message_time": "2026-11-20T08:00:00Z"},
        ]
        faux = _FauxGOWA(chats)
        faux.page_size_override = 2

        sortie, tronque = connecteur.lister_chats_historique(opener=faux)
        self.assertFalse(tronque)
        self.assertEqual(
            [c["canal"]["ref"] for c in sortie],
            ["wa:" + NADIA_JID, "wa:" + GROUPE_JID, "wa:" + CLAIRE_JID],
        )
        self.assertEqual(sortie[0]["apercu"], "2026-12-10T09:00:00Z")
        self.assertEqual(sortie[1]["apercu"], "2026-12-05T10:00:00Z")
        self.assertEqual(
            {m["telephone"] for m in sortie[0]["canal"]["membres"]},
            {OWNER_TEL, "+33639980002"},
        )
        # Active and archived chats are returned in one listing without filtering `archived=`
        appels = faux.appels_sur("/chats", "GET")
        self.assertEqual(len(appels), 3)
        self.assertTrue(all("archived=" not in a["url"] for a in appels))

        # Bounded page cap flags truncation cleanly
        faux2 = _FauxGOWA(chats)
        faux2.page_size_override = 2
        with patch.object(connecteur, "PAGES_CHATS_HISTO", 1):
            sortie2, tronque2 = connecteur.lister_chats_historique(opener=faux2)
        self.assertTrue(tronque2)
        self.assertEqual(len(faux2.appels_sur("/chats", "GET")), 1)
        self.assertEqual(len(sortie2), 2)

    def test_page_messages_chat_et_borne_collecte(self):
        msgs = [
            _msg("WAMSG-H3", NADIA_JID, NADIA_JID, "Nadia Essai", "Recent", "2026-12-10T10:00:00Z"),
            _msg("WAMSG-CALL", NADIA_JID, NADIA_JID, "Nadia Essai", "", "2026-11-25T10:00:00Z", media_type="call"),
            _msg("WAMSG-H1", NADIA_JID, NADIA_JID, "Nadia Essai", "Older", "2026-10-20T10:00:00Z"),
        ]
        faux = _FauxGOWA([_chat(NADIA_JID, "Nadia Essai")], {NADIA_JID: msgs})
        faux.page_size_override = 2

        p1 = connecteur.page_messages_chat("wa:" + NADIA_JID, opener=faux)
        self.assertEqual(len(faux.appels), 1)
        self.assertEqual([m["ref_message"] for m in p1["messages"]], ["wa:WAMSG-H3"])
        self.assertEqual(p1["plus_ancien"], "2026-11-25T10:00:00Z")
        self.assertEqual(p1["suite"], "off:2")
        self.assertNotIn("end_time=", faux.appels[0]["url"])

        p2 = connecteur.page_messages_chat("wa:" + NADIA_JID, suite=p1["suite"], opener=faux)
        self.assertEqual(len(faux.appels), 2)
        self.assertIn("offset=2", faux.appels[1]["url"])
        self.assertEqual([m["ref_message"] for m in p2["messages"]], ["wa:WAMSG-H1"])
        self.assertEqual(p2["plus_ancien"], "2026-10-20T10:00:00Z")
        self.assertIsNone(p2["suite"])

        # Ignored chats make zero HTTP calls; invalid refs raise ErreurConnecteur
        faux.appels.clear()
        self.assertEqual(
            connecteur.page_messages_chat("wa:status@broadcast", opener=faux),
            {"messages": [], "suite": None, "plus_ancien": None},
        )
        self.assertEqual(
            connecteur.page_messages_chat("wa:12036300999@newsletter", opener=faux),
            {"messages": [], "suite": None, "plus_ancien": None},
        )
        self.assertEqual(faux.appels, [])
        with self.assertRaises(ErreurConnecteur):
            connecteur.page_messages_chat("", opener=faux)

        # Watermark `borne_collecte`
        self.assertEqual(connecteur.borne_collecte({}, "chat", "wa:" + NADIA_JID), (False, None))
        cur = {"v": 1, "chats": {"wa:" + NADIA_JID: {"ts": "2026-12-10T09:05:00Z", "vus": []}}}
        self.assertEqual(connecteur.borne_collecte(cur, "chat", "wa:" + NADIA_JID), (True, "2026-12-10T09:05:00Z"))
        self.assertEqual(connecteur.borne_collecte(cur, "chat", "wa:" + CLAIRE_JID), (True, "2026-12-10T08:05:00Z"))
        self.assertEqual(connecteur.borne_collecte({"v": 1, "chats": {}}, "chat", "wa:" + NADIA_JID), (True, None))
        self.assertEqual(connecteur.borne_collecte(cur, "mails"), (False, None))

    def test_historique_integration_reprise_dry_run_et_borne_collecte(self):
        con = sqlite3.connect(":memory:", isolation_level=None)
        con.row_factory = sqlite3.Row
        con.execute("PRAGMA foreign_keys=ON")
        depot.migrer(con)
        self.addCleanup(con.close)

        conf = configparser.ConfigParser()
        conf.read_dict(config.DEFAUTS)
        conf.read_string("""
[espace.perso]
nom = Personal
categorie = perso
actif = 1

[compte.wa-perso]
espace = perso
provider = whatsapp
envoi_mode = brouillon
""")
        now = "2026-12-14T21:15:00Z"
        with depot.transaction(con):
            sync = connecteurs.synchroniser_base(con, conf)
            depot.inserer(con, "personne", {"slug": "owner", "nom": "Alex Morgan", "nature": "humain", "est_titulaire": 1})
        cpt = sync["comptes"]["wa-perso"]
        ctx = Contexte(conf, par="assistant", maintenant=lambda: now)

        # Seed live collection cursor on Nadia's chat at 20:00Z so newer messages stay with live collection
        with depot.transaction(con):
            collecte.ecrire_curseurs(con, "whatsapp", {
                "v": 1,
                "chats": {"wa:" + NADIA_JID: {"ts": "2026-12-14T20:00:00Z", "vus": []}},
            }, now, compte_id=cpt["id"])

        chats = [
            {"jid": NADIA_JID, "name": "Nadia Essai", "last_message_time": "2026-12-14T21:00:00Z"},
            {"jid": GROUPE_JID, "name": "Family", "last_message_time": "2026-12-05T10:00:00Z", "archived": True},
        ]
        messages = {
            NADIA_JID: [
                _msg("H-LIVE", NADIA_JID, NADIA_JID, "Nadia Essai", "Live msg", "2026-12-14T21:00:00Z"),
                _msg("H-DEC10", NADIA_JID, NADIA_JID, "Nadia Essai", "Dec 10", "2026-12-10T10:00:00Z"),
                _msg("H-NOV25", NADIA_JID, "33639980001:4@s.whatsapp.net", "Owner", "Nov 25 reply",
                     "2026-11-25T10:00:00Z", de_moi=True),
                _msg("H-OCT20", NADIA_JID, NADIA_JID, "Nadia Essai", "Oct 20", "2026-10-20T10:00:00Z"),
            ],
            GROUPE_JID: [
                _msg("H-GRP1", GROUPE_JID, "9988776655@lid", "Opaque Sender", "Group hi", "2026-12-05T10:00:00Z"),
            ],
        }
        faux = _FauxGOWA(chats, messages)
        faux.page_size_override = 1

        orig_requete = auth.requete

        def _req(*a, **k):
            k["opener"] = faux
            return orig_requete(*a, **k)

        with patch.object(auth, "requete", side_effect=_req):
            # 1. Dry run counts 3 messages to insert, leaves H-LIVE to live collection, writes nothing to DB
            rap_dry = services_collecte.cmd_historique(
                con, {"connecteur": "whatsapp", "jours": 30, "a_sec": True, "pause": 0.0}, ctx)
            self.assertEqual(rap_dry["mode"], "a_sec")
            self.assertEqual(rap_dry["messages"].get("a_inserer", rap_dry["messages"].get("inseres")), 3)
            self.assertEqual(rap_dry["messages"]["laisses_a_la_collecte"], 1)
            self.assertEqual(depot.tous(con, "SELECT id FROM message"), [])
            self.assertEqual(depot.tous(con, "SELECT id FROM curseur WHERE systeme='historique'"), [])

            # 2. Real 30-day run: inserts 3 closed historical messages, leaves H-LIVE untouched, zero wake-ups
            rap1 = services_collecte.cmd_historique(
                con, {"connecteur": "whatsapp", "jours": 30, "pause": 0.0}, ctx)
            self.assertTrue(rap1["fait"])
            self.assertEqual(rap1["messages"]["inseres"], 3)
            self.assertEqual(rap1["messages"]["laisses_a_la_collecte"], 1)
            self.assertIsNone(depot.un(con, "SELECT id FROM message WHERE ref_message='wa:H-LIVE'"))
            self.assertIsNone(depot.un(con, "SELECT id FROM message WHERE ref_message='wa:H-OCT20'"))
            self.assertEqual(depot.tous(con, "SELECT id FROM reveil"), [])
            self.assertEqual(faux.appels_sur("/send", "POST"), [])
            for ref in ("wa:H-DEC10", "wa:H-NOV25", "wa:H-GRP1"):
                row = depot.un(con, "SELECT statut, de_titulaire FROM message WHERE ref_message=?", (ref,))
                self.assertEqual(row["statut"], "clos", ref)
            self.assertEqual(
                depot.un(con, "SELECT de_titulaire FROM message WHERE ref_message='wa:H-NOV25'")["de_titulaire"], 1)
            canal = depot.un(con, "SELECT compte_id, espace_id FROM canal WHERE ref_externe=?", ("wa:" + NADIA_JID,))
            self.assertEqual((canal["compte_id"], canal["espace_id"]), (cpt["id"], cpt["espace_id"]))

            # 3. Replay without --resume is idempotent (zero duplicates)
            rap_idem = services_collecte.cmd_historique(
                con, {"connecteur": "whatsapp", "jours": 30, "pause": 0.0}, ctx)
            self.assertEqual(rap_idem["messages"]["inseres"], 0)
            self.assertEqual(rap_idem["messages"]["deja_connus"], 3)

            # 4. Widen to 90 days with --resume: resumes Nadia at offset=3 with zero gap and inserts H-OCT20
            faux.appels.clear()
            rap2 = services_collecte.cmd_historique(
                con, {"connecteur": "whatsapp", "jours": 90, "reprendre": True, "pause": 0.0}, ctx)
            self.assertEqual(rap2["messages"]["inseres"], 1)
            self.assertEqual(
                depot.un(con, "SELECT statut FROM message WHERE ref_message='wa:H-OCT20'")["statut"], "clos")
            nadia_calls = faux.appels_sur(urllib.parse.quote(NADIA_JID, safe=""), "GET")
            self.assertEqual(len(nadia_calls), 1)
            self.assertIn("offset=3", nadia_calls[0]["url"])

        # Empty bootstrap with `whatsapp:teams` pass protects post-bootstrap messages via `_derniere_passe`
        with depot.transaction(con):
            depot.inserer(con, "passe", {
                "debut": "2026-12-14T21:00:00Z", "fin": "2026-12-14T21:00:05Z",
                "connecteur": "whatsapp:teams", "mode": "reel", "nouveaux": 0,
            })
        self.assertEqual(historique._derniere_passe(con, "whatsapp"), "2026-12-14T21:00:00Z")


class TestContrat(_BaseWa):
    def test_constantes_et_contrat(self):
        self.assertEqual((wa_pkg.NOM, wa_pkg.PREFIXE), ("whatsapp", "wa"))
        self.assertEqual(wa_pkg.LIBELLE, "WhatsApp (GOWA)")
        self.assertTrue(wa_pkg.CHATS)
        self.assertFalse(wa_pkg.RESEAU_SOCIAL)
        self.assertFalse(wa_pkg.MENTIONS)
        self.assertTrue(wa_pkg.ENVOI_PAR_CANAL)
        self.assertTrue(wa_pkg.TEXTE_BRUT)
        self.assertEqual(wa_pkg.TEXTE_MAX, 4096)
        self.assertEqual(base.manque_au_contrat(wa_pkg), [])
        self.assertEqual(base.manque_au_contrat(connecteur), [])
        self.assertIn("whatsapp", registre.INTEGRES)
        self.assertIs(registre.charger("whatsapp"), wa_pkg)
        self.assertEqual(connecteur.voie_piece("chat_1a1"), "mail")
        self.assertFalse(connecteur.id_perime(ErreurConnecteur("x", statut=404)))
        self.assertFalse(connecteur.id_perime(ErreurConnecteur("x", statut=500)))
        self.assertTrue(callable(wa_pkg.lister_chats_historique))
        self.assertTrue(callable(wa_pkg.page_messages_chat))
        self.assertTrue(callable(wa_pkg.borne_collecte))

    def test_aucun_secret_dans_les_sorties(self):
        d = auth.droits()
        self.assertNotIn(MOT_DE_PASSE, json.dumps(d))
        self.assertNotIn("demo_user", json.dumps(d))
        m = connecteur.moi()
        self.assertNotIn(MOT_DE_PASSE, json.dumps(m))


if __name__ == "__main__":
    unittest.main()
