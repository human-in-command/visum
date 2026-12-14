"""Pure unit tests for the Google Messages connector (`gmessages`): fake opener only, zero network.

Fixtures are synthetic (`+3363998...` numbers, `example.test`, loopback URL, no UUIDs).
Covered:
- pure analysis (SMS/MMS/RCS, tombstones/deleted skipped, phone hygiene vs short codes/bots,
  messages sent from the phone, authoritative read/unread state & marked_unread_timestamp);
- vault settings, Bearer auth, secret redaction, read-only `GET /status` connection states;
- bounded cursor-paginated collection, read/unread transition tracking without closing messages,
  owner phone replies, partial failure isolation, and `visum collection history` backfill;
- attachments (`0600`, 25 MiB cap, forbidden extensions, path traversal rejection);
- guarded single-attempt `POST /send` (`Idempotency-Key`, `ENVOI=direct` opt-in, `200 OK`,
  `202 Accepted` / `5xx` / timeout -> `ErreurEnvoiIncertain` locking reservation, `4xx` certain).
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

from assistant import coffre, collecte, config, connecteurs, erreurs, historique, i18n, sortie
from assistant import (services_collecte, services_envoi as se, services_etat,
                       services_inventaire, services_memoire, services_preflight as sp)
from assistant.cli import Contexte
from assistant.connecteurs import base, registre
from assistant.connecteurs import gmessages as gm_pkg
from assistant.connecteurs.base import ErreurAutorisation, ErreurConnecteur, ErreurEnvoiIncertain
from assistant.connecteurs.gmessages import analyse, auth, connecteur
from assistant.erreurs import ErreurExterne, Refus
from assistant.noyau import depot, telephone
from tests.coffre_essai import epingler

OWNER_TEL = "+33639980101"
NADIA_TEL = "+33639980102"
CLAIRE_TEL = "+33639980103"
BRIDGE_TOKEN = "demo-gmessages-token-012345"
BRIDGE_URL = "http://127.0.0.1:8765"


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


def _json_reponse(obj, status=200, headers=None):
    return _FausseReponse(status, json.dumps(obj).encode("utf-8"), headers=headers)


def _erreur_http(url, code, payload=None, headers=None):
    body = json.dumps(payload or {"ok": False, "error": {"code": "err", "message": "err", "certain": code < 500}})
    return urllib.error.HTTPError(url, code, "err", headers or {}, io.BytesIO(body.encode("utf-8")))


class _FauxBridge:
    """Fake `visum-gmessages-bridge` behind `rest.py`'s opener seam. Records every call; never replays."""

    def __init__(self, chats=(), archive=(), messages=None, participants=None):
        self.chats = list(chats)
        self.archive = list(archive)
        self.messages = {k: list(v) for k, v in (messages or {}).items()}
        self.participants = {k: list(v) for k, v in (participants or {}).items()}
        self.attachments = {}  # (conv_id, msg_id, part_id) -> bytes, (bytes, headers), or ("http", code)
        self.appels = []
        self.status_payload = {
            "paired": True,
            "logged_in": True,
            "connected": True,
            "phone_responding": True,
            "state": "connected",
            "is_google_account": True,
            "session_revoked": False,
            "read_only_mode": False,
            "last_error_code": "",
            "sims": [{
                "participant_id": "1",
                "phone_number": OWNER_TEL,
                "formatted_number": "+33 6 39 98 01 01",
                "rcs_enabled": True,
                "is_default": True,
                "sim_number": 1,
            }],
            "is_default_sms_app": True,
        }
        self.send_mode = "ok"  # ok | pending | timeout | http502 | http504 | http422 | http401 | http429 | http409 | sans_id
        self.chats_en_echec = set()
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

        if req.get_header("Authorization") != "Bearer " + BRIDGE_TOKEN:
            raise _erreur_http(url, 401, {"ok": False, "error": {"code": "unauthorized", "certain": True}})

        if methode == "GET" and chemin == "/status":
            return _json_reponse({"ok": True, "results": self.status_payload})

        if methode == "GET" and chemin == "/chats":
            folder = q.get("folder", "inbox")
            source = self.archive if folder == "archive" else self.chats
            return self._page(source, q)

        if methode == "POST" and chemin == "/send":
            if self.send_mode == "timeout":
                raise TimeoutError("timed out")
            if self.send_mode == "http502":
                raise _erreur_http(url, 502, {"ok": False, "error": {"code": "send_uncertain", "certain": False}})
            if self.send_mode == "http504":
                raise _erreur_http(url, 504, {"ok": False, "error": {"code": "phone_timeout", "certain": False}})
            if self.send_mode == "http422":
                raise _erreur_http(url, 422, {"ok": False, "error": {"code": "conversation_read_only", "certain": True}})
            if self.send_mode == "http401":
                raise _erreur_http(url, 401, {"ok": False, "error": {"code": "session_revoked", "certain": True}})
            if self.send_mode == "http429":
                raise _erreur_http(url, 429, {"ok": False, "error": {"code": "rate_limited", "certain": True}},
                                   headers={"Retry-After": "12"})
            if self.send_mode == "http409":
                raise _erreur_http(url, 409, {"ok": False, "error": {"code": "idempotency_conflict", "certain": True}})
            body = json.loads((corps or b"{}").decode("utf-8"))
            conv_id = body.get("conversation_id") or "101"
            if self.send_mode == "pending":
                return _json_reponse({
                    "ok": True,
                    "results": {
                        "conversation_id": conv_id,
                        "message_id": None,
                        "tmp_id": "tmp-send-0001",
                        "status": "pending",
                        "message_status": "OUTGOING_SENDING",
                        "timestamp": "2026-12-14T21:12:00Z",
                        "pending": True,
                        "idempotent_replay": False,
                    },
                }, status=202)
            if self.send_mode == "sans_id":
                return _json_reponse({"ok": True, "results": {"conversation_id": conv_id, "status": "sent"}})
            return _json_reponse({
                "ok": True,
                "results": {
                    "conversation_id": conv_id,
                    "message_id": "5099",
                    "tmp_id": "tmp-send-0001",
                    "status": "sent",
                    "message_status": "OUTGOING_COMPLETE",
                    "timestamp": "2026-12-14T21:12:00Z",
                    "pending": False,
                    "idempotent_replay": False,
                },
            })

        if methode == "GET" and chemin.startswith("/chats/"):
            reste = chemin[len("/chats/"):]
            parts = reste.split("/")
            conv_id = parts[0]
            if len(parts) == 1:
                for c in self.chats + self.archive:
                    if str(c.get("id")) == conv_id:
                        return _json_reponse({"ok": True, "results": c})
                raise _erreur_http(url, 404)
            if len(parts) == 2 and parts[1] == "participants":
                roster = self.participants.get(conv_id)
                if roster is None:
                    for c in self.chats + self.archive:
                        if str(c.get("id")) == conv_id:
                            roster = c.get("participants") or []
                            break
                if roster is None:
                    raise _erreur_http(url, 404)
                return _json_reponse({"ok": True, "results": {"conversation_id": conv_id, "data": roster}})
            if len(parts) == 2 and parts[1] == "messages":
                if conv_id in self.chats_en_echec:
                    raise _erreur_http(url, 502)
                items = list(self.messages.get(conv_id, []))
                since = q.get("since")
                if since:
                    items = [m for m in items if str(m.get("timestamp", "")) >= since]
                return self._page(items, q, extra={"conversation_id": conv_id, "total": len(items)})
            if len(parts) == 5 and parts[1] == "messages" and parts[3] == "attachments":
                cle = (conv_id, parts[2], parts[4])
                val = self.attachments.get(cle)
                if val is None:
                    raise _erreur_http(url, 404)
                if isinstance(val, tuple) and val[0] == "http":
                    raise _erreur_http(url, val[1])
                if isinstance(val, tuple) and len(val) == 2 and isinstance(val[1], dict):
                    return _FausseReponse(200, val[0], headers=val[1])
                return _FausseReponse(200, val)

        raise _erreur_http(url, 404)

    def _page(self, items, q, extra=None):
        limite = int(q.get("limit") or 50)
        if self.page_size_override is not None:
            limite = min(limite, self.page_size_override)
        start = 0
        if q.get("cursor") and q["cursor"].startswith("cur-"):
            start = int(q["cursor"].split("-", 1)[1])
        tranche = items[start:start + limite]
        has_more = (start + len(tranche)) < len(items)
        next_cur = ("cur-%d" % (start + len(tranche))) if has_more else ""
        pag = {
            "limit": limite,
            "count": len(tranche),
            "has_more": has_more,
            "next_cursor": next_cur,
        }
        res = {"data": tranche, "pagination": pag}
        if extra:
            if "total" in extra:
                pag["total"] = extra["total"]
            if "conversation_id" in extra:
                res["conversation_id"] = extra["conversation_id"]
        return _json_reponse({"ok": True, "results": res})


def _chat_1a1(cid="101", unread=True, last_id="5002", last_ts="2026-12-14T21:10:00Z",
              marked_unread="", status="active", protocol="rcs"):
    return {
        "id": cid,
        "name": "Nadia Essai",
        "is_group": False,
        "protocol": protocol,
        "status": status,
        "read_only": False,
        "unread": unread,
        "pinned": False,
        "last_message_id": last_id,
        "last_message_timestamp": last_ts,
        "marked_unread_timestamp": marked_unread,
        "default_outgoing_id": "1",
        "participants": [
            {
                "id": "1", "number": OWNER_TEL, "formatted_number": "+33 6 39 98 01 01",
                "identifier_type": "phone", "name": "", "is_me": True, "is_visible": True,
            },
            {
                "id": "42", "number": NADIA_TEL, "formatted_number": "+33 6 39 98 01 02",
                "identifier_type": "phone", "name": "Nadia Essai", "first_name": "Nadia",
                "is_me": False, "is_visible": True,
            },
        ],
    }


def _msg_in(mid="5002", cid="101", ts="2026-12-14T21:10:00Z", text="Hello from RCS",
            status="INCOMING_COMPLETE", protocol="rcs", subject="", reply_to="", attachments=None,
            sender_num=NADIA_TEL, sender_type="phone", sender_name="Nadia Essai"):
    return {
        "id": mid,
        "conversation_id": cid,
        "tmp_id": "",
        "timestamp": ts,
        "protocol": protocol,
        "direction": "incoming",
        "is_from_me": False,
        "is_tombstone": False,
        "is_deleted": False,
        "status": status,
        "sender_participant_id": "42",
        "sender_number": sender_num,
        "sender_formatted_number": sender_num,
        "sender_identifier_type": sender_type,
        "sender_name": sender_name,
        "subject": subject,
        "text": text,
        "reply_to_id": reply_to,
        "attachments": list(attachments or ()),
    }


def _msg_out(mid="5003", cid="101", ts="2026-12-14T21:11:00Z", text="Sent from my phone",
             status="OUTGOING_DELIVERED", protocol="rcs"):
    return {
        "id": mid,
        "conversation_id": cid,
        "tmp_id": "",
        "timestamp": ts,
        "protocol": protocol,
        "direction": "outgoing",
        "is_from_me": True,
        "is_tombstone": False,
        "is_deleted": False,
        "status": status,
        "sender_participant_id": "1",
        "sender_number": OWNER_TEL,
        "sender_formatted_number": OWNER_TEL,
        "sender_identifier_type": "phone",
        "sender_name": "",
        "subject": "",
        "text": text,
        "reply_to_id": "",
        "attachments": [],
    }


def _configurer_coffre(envoi="brouillon", phone=OWNER_TEL, token=BRIDGE_TOKEN, url=BRIDGE_URL):
    vals = {}
    if url is not None:
        vals["GMESSAGES_URL"] = url
    if token is not None:
        vals["GMESSAGES_TOKEN"] = token
    if phone is not None:
        vals["GMESSAGES_PHONE"] = phone
    if envoi is not None:
        vals["ENVOI"] = envoi
    coffre.ecrire("gmessages", "app", vals)


class TestAnalysePure(unittest.TestCase):
    def setUp(self):
        telephone.configurer("33")
        self.addCleanup(telephone.configurer, "")

    def test_sms_mms_rcs_et_tombstones(self):
        chat = _chat_1a1(unread=True)
        mms = _msg_in(
            mid="5010", protocol="mms", subject="Receipt", text="See photo",
            reply_to="5001",
            attachments=[{
                "id": "part-5010-0", "filename": "../../secret/photo.jpg",
                "mime_type": "image/jpeg", "size": 4096, "available": True,
            }],
        )
        norm = analyse.analyser_message(mms, chat=chat)
        self.assertEqual(norm["canal_ref"], "gm:101")
        self.assertEqual(norm["ref_message"], "gm:5010")
        self.assertEqual(norm["objet"], "Receipt")
        self.assertEqual(norm["repond_a_ref"], "gm:5001")
        self.assertEqual(norm["auteur_telephone"], NADIA_TEL)
        self.assertEqual(norm["auteur_messagerie_id"], "gm:" + NADIA_TEL)
        self.assertIs(norm["de_titulaire"], False)
        self.assertIs(norm["lu"], False)
        self.assertEqual(norm["protocole"], "mms")
        self.assertEqual(len(norm["pieces"]), 1)
        self.assertEqual(norm["pieces"][0]["id"], "101::5010::part-5010-0")
        self.assertEqual(norm["pieces"][0]["nom"], "photo.jpg")

        # Tombstones and deleted messages are skipped
        tombstone = dict(_msg_in(mid="5011"), is_tombstone=True, direction="system")
        deleted = dict(_msg_in(mid="5012"), is_deleted=True, direction="deleted")
        self.assertIsNone(analyse.analyser_message(tombstone, chat=chat))
        self.assertIsNone(analyse.analyser_message(deleted, chat=chat))

    def test_messages_envoyes_depuis_le_telephone_et_etat_lu_non_lu(self):
        chat_non_lu = _chat_1a1(unread=True, last_id="5002")
        chat_lu = _chat_1a1(unread=False, last_id="5002")
        chat_marque = _chat_1a1(unread=True, last_id="5002", marked_unread="2026-12-14T21:10:00Z")

        # Outgoing message typed on phone
        out = analyse.analyser_message(_msg_out(), chat=chat_non_lu)
        self.assertIs(out["de_titulaire"], True)
        self.assertIs(out["lu"], True)

        # Read conversation -> incoming is read even with INCOMING_COMPLETE
        m_lu = analyse.analyser_message(_msg_in(status="INCOMING_COMPLETE"), chat=chat_lu)
        self.assertIs(m_lu["lu"], True)

        # Unread conversation: displayed older message is read, new complete message is unread
        m_ancien = analyse.analyser_message(_msg_in(mid="5001", status="INCOMING_DISPLAYED"), chat=chat_non_lu)
        m_neuf = analyse.analyser_message(_msg_in(mid="5002", status="INCOMING_COMPLETE"), chat=chat_non_lu)
        self.assertIs(m_ancien["lu"], True)
        self.assertIs(m_neuf["lu"], False)

        # Explicitly marked unread on phone overrides INCOMING_DISPLAYED on latest message
        m_marque = analyse.analyser_message(_msg_in(mid="5002", status="INCOMING_DISPLAYED"), chat=chat_marque)
        self.assertIs(m_marque["lu"], False)

        # Standalone without chat falls back to message status
        self.assertIs(analyse.analyser_message(_msg_in(status="INCOMING_DISPLAYED"))["lu"], True)
        self.assertIs(analyse.analyser_message(_msg_in(status="INCOMING_COMPLETE"))["lu"], False)

    def test_hygiene_identites_numeros_courts_et_noms(self):
        # Short code / alphanumeric / bot / email NEVER yield phone or messagerie_id
        for stype, num, nom in (
            ("phone_short_no_country", "38000", "+33639980199"),
            ("alpha_short_no_country", "MyBank", "Nadia +33639980199"),
            ("bot", "rcs-bot", "+33639980199"),
            ("email", "alerts@example.test", "+33639980199"),
        ):
            m = analyse.analyser_message(_msg_in(sender_num=num, sender_type=stype, sender_name=nom))
            self.assertIsNone(m["auteur_telephone"], stype)
            self.assertIsNone(m["auteur_messagerie_id"], stype)

        # Ignored chat statuses
        for st in ("deleted", "spam", "blocked", "trash"):
            self.assertIsNone(analyse.analyser_chat(_chat_1a1(status=st)))

        # Group chat
        grp = dict(_chat_1a1(cid="200"), is_group=True, name="Family")
        c = analyse.analyser_chat(grp)
        self.assertEqual((c["ref"], c["type"], c["titre"], c["non_lu"]), ("gm:200", "chat_groupe", "Family", True))

    def test_expediteurs_automates_tous_genres(self):
        # Every non-human IdentifierType, short code, bot, toll-free, RBM `.goog`, marker,
        # and alphanumeric sender never gets a phone identity (even with identifier_type="phone").
        cas = (
            ("phone_short_no_country", "38000", "38000", ""),
            ("phone_short_with_country", "+33380001", "+33 380001", ""),
            ("phone", "+33380001", "+33 380001", ""),
            ("unknown", "38656", "38656", ""),
            ("unknown", "38000", "+33639980199", ""),
            ("alpha_short_no_country", "MyBank", "MyBank", "MyBank"),
            ("alpha_short_with_country", "ParcelSvc", "ParcelSvc", ""),
            ("phone", "MyBank", "+33639980199", "MyBank"),
            ("bot", "rcs-bot", "", "Delivery Bot"),
            ("penpal_bot", "+18339913448", "+1 833-991-3448", "Penpal Bot"),
            ("phone", "+18339913448", "", "Penpal Bot"),
            ("phone", "shop@rbm.goog", "+33639980199", "Shop RCS"),
            ("phone_toll_free", "+33800123456", "0800 12 34 56", "Support"),
            ("phone", "+33800123456", "", "Support"),
            ("phone", "0800 12 34 56", "", "Support"),
            ("phone", "+18005550199", "", "TollFree"),
            ("phone_emergency", "112", "112", ""),
            ("satellite_esp", "+12025550199", "", "Satellite"),
            ("unknown_sender", "UNKNOWN_SENDER!", "", ""),
            ("phone", "UNKNOWN_SENDER!", "+33639980199", ""),
            ("unknown_dialable", "+33639980199", "", "Carrier"),
            ("phone_invalid_too_short", "+33639980199", "", ""),
            ("phone_invalid_length", "+33639980199", "", ""),
            ("email", "alerts@example.test", "", "Alerts"),
        )
        for stype, num, fmt, nom in cas:
            with self.subTest(stype=stype, num=num):
                self.assertIsNone(analyse.telephone_participant(num, fmt, stype))
                brut = _msg_in(sender_num=num, sender_type=stype, sender_name=nom)
                brut["sender_formatted_number"] = fmt
                m = analyse.analyser_message(brut)
                self.assertIsNone(m["auteur_telephone"])
                self.assertIsNone(m["auteur_messagerie_id"])

        # 1-on-1 read-only service conversation carrying a 10-digit E.164 number is automated
        svc_tel = "+33639980155"
        chat_ro = {
            "id": "310", "name": "Bank Alerts", "is_group": False, "protocol": "sms",
            "status": "active", "read_only": True, "unread": True, "pinned": False,
            "last_message_id": "9001", "last_message_timestamp": "2026-12-14T21:10:00Z",
            "participants": [
                {"id": "1", "number": OWNER_TEL, "formatted_number": "+33 6 39 98 01 01",
                 "identifier_type": "phone", "name": "", "is_me": True, "is_visible": True},
                {"id": "77", "number": svc_tel, "formatted_number": "+33 6 39 98 01 55",
                 "identifier_type": "phone", "name": "", "is_me": False, "is_visible": True},
            ],
        }
        canal_ro = analyse.analyser_chat(chat_ro)
        self.assertEqual([m["telephone"] for m in canal_ro["membres"]], [OWNER_TEL])
        msg_ro = _msg_in(mid="9001", cid="310", sender_num=svc_tel, sender_type="phone", sender_name="")
        msg_ro["sender_participant_id"] = "77"
        norm_ro = analyse.analyser_message(msg_ro, chat=chat_ro)
        self.assertIsNone(norm_ro["auteur_telephone"])
        self.assertIsNone(norm_ro["auteur_messagerie_id"])
        self.assertEqual(norm_ro["auteur_nom"], "Bank Alerts")

        # Group chat marked read_only still preserves human participants
        grp_ro = {
            "id": "311", "name": "Old Group", "is_group": True, "protocol": "rcs",
            "status": "active", "read_only": True, "unread": False, "pinned": False,
            "participants": [
                {"id": "1", "number": OWNER_TEL, "identifier_type": "phone", "is_me": True, "is_visible": True},
                {"id": "43", "number": CLAIRE_TEL, "identifier_type": "phone", "name": "Claire Essai",
                 "is_me": False, "is_visible": True},
            ],
        }
        canal_grp_ro = analyse.analyser_chat(grp_ro)
        self.assertEqual({m["telephone"] for m in canal_grp_ro["membres"]}, {OWNER_TEL, CLAIRE_TEL})

    def test_noms_contacts_depuis_chat_et_participants(self):
        # 1-on-1 chat where participant.name is empty and sender_name is empty -> inherits chat.name
        chat_vide = _chat_1a1(cid="320")
        chat_vide["participants"][1]["name"] = ""
        chat_vide["participants"][1]["first_name"] = ""
        c_vide = analyse.analyser_chat(chat_vide)
        par_tel = {m["telephone"]: m["nom"] for m in c_vide["membres"]}
        self.assertEqual(par_tel[NADIA_TEL], "Nadia Essai")
        m_vide = analyse.analyser_message(_msg_in(cid="320", sender_name=""), chat=chat_vide)
        self.assertEqual(m_vide["auteur_nom"], "Nadia Essai")

        # BiDi-wrapped formatted phone number in participant.name & national number in sender_name -> still uses chat.name
        chat_num = _chat_1a1(cid="321")
        chat_num["participants"][1]["name"] = "\u202a+33 6 39 98 01 02\u202c"
        chat_num["participants"][1]["first_name"] = ""
        c_num = analyse.analyser_chat(chat_num)
        self.assertEqual({m["telephone"]: m["nom"] for m in c_num["membres"]}[NADIA_TEL], "Nadia Essai")
        m_num = analyse.analyser_message(_msg_in(cid="321", sender_name="06 39 98 01 02"), chat=chat_num)
        self.assertEqual(m_num["auteur_nom"], "Nadia Essai")

        # Numeric participant.name with real first_name and numeric chat.name -> uses first_name
        chat_prenom = _chat_1a1(cid="322")
        chat_prenom["name"] = "+33 6 39 98 01 02"
        chat_prenom["participants"][1]["name"] = "+33 6 39 98 01 02"
        chat_prenom["participants"][1]["first_name"] = "Nadia"
        self.assertEqual(
            analyse.analyser_participant(chat_prenom["participants"][1], chat=chat_prenom)["nom"],
            "Nadia",
        )

        # Split visible/invisible participant entries (e.g. SMS + RCS in a group): invisible carries the name
        grp_split = {
            "id": "323", "name": "Family", "is_group": True, "protocol": "rcs",
            "status": "active", "read_only": False, "unread": False, "pinned": False,
            "participants": [
                {"id": "1", "number": OWNER_TEL, "identifier_type": "phone", "is_me": True, "is_visible": True},
                {"id": "41", "number": NADIA_TEL, "identifier_type": "phone", "name": "Nadia Essai",
                 "is_me": False, "is_visible": False},
                {"id": "42", "number": NADIA_TEL, "identifier_type": "phone", "name": "",
                 "is_me": False, "is_visible": True},
                {"id": "43", "number": CLAIRE_TEL, "identifier_type": "phone", "name": "",
                 "is_me": False, "is_visible": True},
            ],
        }
        c_split = analyse.analyser_chat(grp_split)
        noms_grp = {m["telephone"]: m["nom"] for m in c_split["membres"]}
        self.assertEqual(noms_grp[NADIA_TEL], "Nadia Essai")
        # Nameless member in a group NEVER inherits the group title "Family"
        self.assertEqual(noms_grp[CLAIRE_TEL], CLAIRE_TEL)

        # Owner outgoing message without sender_name NEVER inherits the counterpart's 1-on-1 chat.name
        m_out = analyse.analyser_message(_msg_out(cid="320"), chat=chat_vide)
        self.assertEqual(m_out["auteur_nom"], OWNER_TEL)

        # Genuinely unsaved 1-on-1 contact (chat.name is also the formatted number) falls back to E.164
        chat_inconnu = _chat_1a1(cid="324")
        chat_inconnu["name"] = "+33 6 39 98 01 03"
        chat_inconnu["participants"][1].update(number=CLAIRE_TEL, formatted_number="+33 6 39 98 01 03", name="", first_name="")
        c_inc = analyse.analyser_chat(chat_inconnu)
        self.assertEqual({m["telephone"]: m["nom"] for m in c_inc["membres"]}[CLAIRE_TEL], CLAIRE_TEL)

        # Bridge conversation cache miss (empty sender_number/sender_name) recovers via sender_participant_id
        brut_sans_num = _msg_in(cid="320", sender_num="", sender_type="", sender_name="")
        brut_sans_num["sender_formatted_number"] = ""
        m_rec = analyse.analyser_message(brut_sans_num, chat=chat_vide)
        self.assertEqual(m_rec["auteur_telephone"], NADIA_TEL)
        self.assertEqual(m_rec["auteur_messagerie_id"], "gm:" + NADIA_TEL)
        self.assertEqual(m_rec["auteur_nom"], "Nadia Essai")


class TestAuthEtConnexion(unittest.TestCase):
    def setUp(self):
        epingler(self)
        connecteur.reinitialiser_cache()
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(connecteur.reinitialiser_cache)

    def test_reglages_manquants_et_redaction_du_jeton(self):
        d = auth.droits()
        self.assertIs(d["valide"], False)
        self.assertEqual(auth.connexion(etat=True)["connecte"], False)

        _configurer_coffre(envoi="brouillon")
        d_ok = auth.droits()
        self.assertIs(d_ok["valide"], True)
        self.assertEqual(d_ok["scopes"], ["gmessages:read"])
        self.assertNotIn(BRIDGE_TOKEN, json.dumps(d_ok))
        self.assertIsNotNone(auth.refus_envoi())

        _configurer_coffre(envoi="direct")
        self.assertEqual(auth.droits()["scopes"], ["gmessages:read", "gmessages:send"])
        self.assertIsNone(auth.refus_envoi())

        # Credentials in URL or public plain HTTP refused
        _configurer_coffre(url="http://user:pass@127.0.0.1:8765")
        self.assertIs(auth.droits()["valide"], False)
        _configurer_coffre(url="http://messages.example.test:8765")
        self.assertIs(auth.droits()["valide"], False)

    def test_connexion_etats_pont(self):
        _configurer_coffre()
        pont = _FauxBridge()

        # Connected
        r = auth.connexion(etat=True, opener=pont)
        self.assertIs(r["connecte"], True)
        self.assertEqual(r["bridge_state"], "connected")
        self.assertEqual(r["sims"], [OWNER_TEL])
        self.assertNotIn(BRIDGE_TOKEN, json.dumps(r))
        self.assertEqual(pont.appels[-1]["entetes"]["authorization"], "Bearer " + BRIDGE_TOKEN)

        # Unpaired: --state returns cleanly, connection raises ErreurAuth (exit 7)
        pont.status_payload = dict(pont.status_payload, paired=False, logged_in=False, connected=False, state="unpaired")
        r_unp = auth.connexion(etat=True, opener=pont)
        self.assertIs(r_unp["connecte"], False)
        self.assertEqual(r_unp["bridge_state"], "unpaired")
        with self.assertRaises(auth.ErreurAuth) as e_unp:
            auth.connexion(etat=False, opener=pont)
        self.assertEqual(erreurs.sortie(e_unp.exception.code_erreur), 7)

        # Phone unreachable: --state returns cleanly, connection raises ErreurConnecteur (exit 4)
        pont.status_payload = dict(pont.status_payload, paired=True, logged_in=True, connected=True,
                                   phone_responding=False, state="phone_unreachable")
        self.assertEqual(auth.connexion(etat=True, opener=pont)["bridge_state"], "phone_unreachable")
        with self.assertRaises(ErreurConnecteur) as e_unr:
            auth.connexion(etat=False, opener=pont)
        self.assertEqual(erreurs.sortie(e_unr.exception.code_erreur), 4)


class TestCollecteEtHistorique(unittest.TestCase):
    def setUp(self):
        epingler(self)
        connecteur.reinitialiser_cache()
        i18n.configurer("en")
        telephone.configurer("33")
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(telephone.configurer, "")
        self.addCleanup(connecteur.reinitialiser_cache)
        _configurer_coffre()

    def test_amorcage_incremental_transitions_lu_et_panne_partielle(self):
        c1 = _chat_1a1(cid="101", unread=True, last_id="5002", last_ts="2026-12-14T21:10:00Z")
        c2 = _chat_1a1(cid="102", unread=False, last_id="6001", last_ts="2026-12-14T20:00:00Z")
        pont = _FauxBridge(
            chats=[c1, c2],
            messages={
                "101": [_msg_in(mid="5002", cid="101", ts="2026-12-14T21:10:00Z")],
                "102": [_msg_in(mid="6001", cid="102", ts="2026-12-14T20:00:00Z", status="INCOMING_DISPLAYED")],
            },
        )
        # Skip when sans_teams or seulement_notes
        self.assertEqual(connecteur.collecter({}, {"sans_teams": True}, opener=pont)["messages"], [])
        self.assertEqual(pont.appels, [])

        # Pass 1: bootstrap
        p1 = connecteur.collecter({}, {}, opener=pont)
        self.assertTrue(p1["premiere_passe"])
        self.assertEqual(p1["sections_initiales"], ["chats"])
        self.assertEqual(len(p1["messages"]), 2)
        self.assertFalse(any(a["methode"] == "POST" for a in pont.appels))

        # Pass 2: owner reads chat 101 on phone (no new messages!), chat 102 fails -> cursor stays frozen
        c1["unread"] = False
        c2["last_message_id"] = "6002"
        c2["last_message_timestamp"] = "2026-12-14T21:15:00Z"
        pont.chats_en_echec.add("102")
        pont.appels.clear()

        p2 = connecteur.collecter(p1["curseurs"], {}, opener=pont)
        self.assertFalse(p2["premiere_passe"])
        self.assertEqual(p2["messages"], [])
        self.assertEqual(len(p2["etats_lecture"]), 1)
        self.assertEqual(p2["etats_lecture"][0], {"canal_ref": "gm:101", "non_lu": False, "dernier_message_ref": "gm:5002"})
        self.assertEqual(len(p2["avertissements"]), 1)
        # Chat 101 was unchanged so its messages endpoint was NOT called!
        self.assertFalse(any("/chats/101/messages" in a["url"] for a in pont.appels))
        # Chat 102 cursor remained frozen at 6001
        self.assertEqual(p2["curseurs"]["chats"]["gm:102"]["dernier_id"], "6001")

        # Pass 3: owner replies from phone in chat 101
        c1["last_message_id"] = "5003"
        c1["last_message_timestamp"] = "2026-12-14T21:20:00Z"
        pont.messages["101"].insert(0, _msg_out(mid="5003", cid="101", ts="2026-12-14T21:20:00Z"))
        pont.chats_en_echec.clear()
        pont.messages["102"].insert(0, _msg_in(mid="6002", cid="102", ts="2026-12-14T21:15:00Z"))

        p3 = connecteur.collecter(p2["curseurs"], {}, opener=pont)
        par_ref = {m["ref_message"]: m for m in p3["messages"]}
        self.assertIn("gm:5003", par_ref)
        self.assertIs(par_ref["gm:5003"]["de_titulaire"], True)
        self.assertIn("gm:6002", par_ref)

    def test_integration_base_lu_non_lu_et_historique_sans_migration(self):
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

[compte.gm-perso]
espace = perso
provider = gmessages
envoi_mode = brouillon
""")
        now = "2026-12-14T21:15:00Z"
        with depot.transaction(con):
            sync = connecteurs.synchroniser_base(con, conf)
            depot.inserer(con, "personne", {"slug": "owner", "nom": "Alex Morgan", "nature": "humain", "est_titulaire": 1})
        cpt = sync["comptes"]["gm-perso"]
        ctx = Contexte(conf, par="assistant", maintenant=lambda: now)

        c1 = _chat_1a1(cid="101", unread=True, last_id="5002", last_ts="2026-12-14T21:10:00Z")
        c_arch = _chat_1a1(cid="109", unread=False, last_id="4001", last_ts="2026-11-20T10:00:00Z", status="archived")
        pont = _FauxBridge(
            chats=[c1],
            archive=[c_arch],
            messages={
                "101": [
                    _msg_in(mid="5002", cid="101", ts="2026-12-14T21:10:00Z", text="New unread SMS"),
                    _msg_in(mid="5000", cid="101", ts="2026-12-01T10:00:00Z", text="Old history SMS", status="INCOMING_DISPLAYED"),
                ],
                "109": [
                    _msg_in(mid="4001", cid="109", ts="2026-11-20T10:00:00Z", text="Archived SMS", status="INCOMING_DISPLAYED"),
                ],
            },
        )
        pont.page_size_override = 1

        # Seed cursor first so next pass treats 5002 as incremental
        with depot.transaction(con):
            collecte.ecrire_curseurs(con, "gmessages", {
                "v": 1,
                "chats": {"gm:101": {"ts": "2026-12-14T20:00:00Z", "vus": [], "non_lu": False, "dernier_id": "4999"}},
            }, now, compte_id=cpt["id"])

        orig_requete = auth.requete

        def _req(*a, **k):
            k["opener"] = pont
            return orig_requete(*a, **k)

        with patch.object(auth, "requete", side_effect=_req):
            # Pass 1: collects 5002 as unread (source_read=False)
            rap1 = collecte.une_passe(con, ctx, connecteur, None, "ombre", False, compte_id=cpt["id"], espace_id=cpt["espace_id"])
            self.assertEqual(rap1["messages"]["inseres"], 1)
            row = depot.un(con, "SELECT * FROM message WHERE ref_message='gm:5002'")
            self.assertEqual(row["statut"], "nouveau")
            vue1 = services_etat.message_voir(con, {"id": row["id"]}, ctx)
            self.assertIs(vue1["source_read"], False)
            # Visible in to-handle (conversations & --messages), context message, and wakeup show
            th_conv = services_etat.a_traiter(con, {}, ctx)
            convs = th_conv.get("a_traiter", []) + th_conv.get("premiers_contacts", [])
            self.assertEqual(len(convs), 1)
            self.assertIs(convs[0]["source_unread"], True)
            self.assertIn("unread at source", "\n".join(services_etat.texte_a_traiter(th_conv, now)))
            th_msgs = services_etat.a_traiter(con, {"messages": True}, ctx)
            self.assertIs(th_msgs["messages"][0]["source_read"], False)
            ctx_msg = services_etat.contexte_message(con, {"id": row["id"]}, ctx)
            self.assertIs(ctx_msg["message"]["source_read"], False)
            with depot.transaction(con):
                rid = depot.inserer(con, "reveil", {"le": now, "agent": "assistant", "motif": "message_entrant", "detail": "test"})
                con.execute("INSERT INTO reveil_message (reveil_id, message_id) VALUES (?,?)", (rid, row["id"]))
            rv = services_etat.reveil_voir(con, {"numero": rid}, ctx)
            self.assertIs(rv["messages"][0]["source_read"], False)

            # Pass 2: owner reads on phone -> unread becomes False, message stays open, source_read becomes True
            c1["unread"] = False
            collecte.une_passe(con, ctx, connecteur, None, "ombre", False, compte_id=cpt["id"], espace_id=cpt["espace_id"])
            row2 = depot.un(con, "SELECT * FROM message WHERE ref_message='gm:5002'")
            self.assertEqual(row2["statut"], "nouveau")
            vue2 = services_etat.message_voir(con, {"id": row["id"]}, ctx)
            self.assertIs(vue2["source_read"], True)
            th_conv2 = services_etat.a_traiter(con, {}, ctx)
            convs2 = th_conv2.get("a_traiter", []) + th_conv2.get("premiers_contacts", [])
            self.assertIs(convs2[0]["source_unread"], False)
            self.assertIn("read at source", "\n".join(services_etat.texte_a_traiter(th_conv2, now)))

            # Pass 3: owner marks chat unread after sending an outgoing message -> marks last INCOMING, never owner's msg
            c1["unread"] = True
            c1["last_message_id"] = "5003"
            c1["last_message_timestamp"] = "2026-12-14T21:11:00Z"
            pont.messages["101"].insert(0, _msg_out(mid="5003", cid="101", ts="2026-12-14T21:11:00Z"))
            collecte.une_passe(con, ctx, connecteur, None, "ombre", False, compte_id=cpt["id"], espace_id=cpt["espace_id"])
            owner_msg = depot.un(con, "SELECT id FROM message WHERE ref_message='gm:5003'")
            self.assertIs(services_etat.message_voir(con, {"id": owner_msg["id"]}, ctx)["source_read"], True)
            self.assertIs(services_etat.message_voir(con, {"id": row["id"]}, ctx)["source_read"], False)

            # Pass 4: owner reads 5002 (INCOMING_DISPLAYED) AND new incoming 5004 arrives while chat stays unread=True
            c1["unread"] = True
            c1["last_message_id"] = "5004"
            c1["last_message_timestamp"] = "2026-12-14T21:12:00Z"
            for m_item in pont.messages["101"]:
                if m_item["id"] == "5002":
                    m_item["status"] = "INCOMING_DISPLAYED"
            pont.messages["101"].insert(0, _msg_in(mid="5004", cid="101", ts="2026-12-14T21:12:00Z", text="Follow up"))
            collecte.une_passe(con, ctx, connecteur, None, "ombre", False, compte_id=cpt["id"], espace_id=cpt["espace_id"])
            msg_5004 = depot.un(con, "SELECT id FROM message WHERE ref_message='gm:5004'")
            self.assertIs(services_etat.message_voir(con, {"id": row["id"]}, ctx)["source_read"], True)
            self.assertIs(services_etat.message_voir(con, {"id": msg_5004["id"]}, ctx)["source_read"], False)

            # History backfill: archived read SMS (INCOMING_COMPLETE in chat unread=False) is stored with source_read=True
            pont.messages["109"][0]["status"] = "INCOMING_COMPLETE"
            rap_h = historique.executer(
                con, ctx, connecteur,
                {"jours": 60, "mails": False, "chats": True, "pause_s": 0.0, "compte_slug": "gm-perso"},
                dormir=lambda _s: None,
            )
            self.assertTrue(rap_h["fait"])
            self.assertEqual(rap_h["messages"]["inseres"], 2)
            row_5000 = depot.un(con, "SELECT id, statut FROM message WHERE ref_message='gm:5000'")
            row_4001 = depot.un(con, "SELECT id, statut FROM message WHERE ref_message='gm:4001'")
            self.assertEqual(row_5000["statut"], "clos")
            self.assertEqual(row_4001["statut"], "clos")
            self.assertIs(services_etat.message_voir(con, {"id": row_4001["id"]}, ctx)["source_read"], True)

    def test_historique_reprise_base_fraiche_et_borne_vide(self):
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

[compte.gm-perso]
espace = perso
provider = gmessages
envoi_mode = brouillon
""")
        now = "2026-12-14T21:15:00Z"
        with depot.transaction(con):
            depot.inserer(con, "personne", {"slug": "owner", "nom": "Alex Morgan", "nature": "humain", "est_titulaire": 1})
        ctx = Contexte(conf, par="assistant", maintenant=lambda: now)

        # Fresh DB (no prior synchroniser_base): cmd_historique syncs compte/espace so canal.compte_id is not NULL
        c1 = _chat_1a1(cid="101", unread=False, last_id="7003", last_ts="2026-12-10T10:00:00Z")
        pont = _FauxBridge(
            chats=[c1],
            messages={"101": [
                _msg_in(mid="7003", cid="101", ts="2026-12-10T10:00:00Z", text="Dec 10"),
                _msg_in(mid="7002", cid="101", ts="2026-11-25T10:00:00Z", text="Nov 25"),
                _msg_in(mid="7001", cid="101", ts="2026-10-20T10:00:00Z", text="Oct 20"),
            ]},
        )
        pont.page_size_override = 1

        orig_requete = auth.requete

        def _req(*a, **k):
            k["opener"] = pont
            return orig_requete(*a, **k)

        with patch.object(auth, "requete", side_effect=_req):
            # First run: 30 days (keeps Dec 10 and Nov 25, stops at Oct 20 out of window)
            rap1 = services_collecte.cmd_historique(
                con, {"connecteur": "gmessages", "jours": 30, "pause": 0.0}, ctx)
            self.assertEqual(rap1["messages"]["inseres"], 2)
            canal = depot.un(con, "SELECT compte_id, espace_id FROM canal WHERE ref_externe='gm:101'")
            self.assertIsNotNone(canal["compte_id"])
            self.assertIsNotNone(canal["espace_id"])
            # Widen to 90 days with --resume: resumes from saved opaque cursor, inserts Oct 20 with zero gap
            rap2 = services_collecte.cmd_historique(
                con, {"connecteur": "gmessages", "jours": 90, "reprendre": True, "pause": 0.0}, ctx)
            self.assertEqual(rap2["messages"]["inseres"], 1)
            self.assertIsNotNone(depot.un(con, "SELECT id FROM message WHERE ref_message='gm:7001'"))

        # Empty bootstrap with `gmessages:teams` pass protects post-bootstrap messages via `_derniere_passe`
        with depot.transaction(con):
            depot.inserer(con, "passe", {
                "debut": "2026-12-14T21:00:00Z", "fin": "2026-12-14T21:00:05Z",
                "connecteur": "gmessages:teams", "mode": "reel", "nouveaux": 0,
            })
        self.assertEqual(historique._derniere_passe(con, "gmessages"), "2026-12-14T21:00:00Z")
        self.assertEqual(connecteur.borne_collecte({"v": 1, "chats": {}}, "chat", "gm:101"), (True, None))

    def test_collecte_automates_noms_contacts_reclassement_et_historique_a_sec(self):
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

[compte.gm-perso]
espace = perso
provider = gmessages
envoi_mode = brouillon
""")
        now = "2026-12-14T21:15:00Z"
        with depot.transaction(con):
            sync = connecteurs.synchroniser_base(con, conf)
            depot.inserer(con, "personne", {"slug": "owner", "nom": "Alex Morgan", "nature": "humain", "est_titulaire": 1})
        cpt = sync["comptes"]["gm-perso"]
        ctx = Contexte(conf, par="assistant", maintenant=lambda: now)

        # 1. Human 1-on-1 contact whose participant.name is empty and sender_name is raw formatted number
        c_human = _chat_1a1(cid="201", unread=True, last_id="8001", last_ts="2026-12-14T21:10:00Z")
        c_human["participants"][1]["name"] = ""
        c_human["participants"][1]["first_name"] = ""

        # 2. Automated senders: short code, alphanumeric, penpal_bot, 1-on-1 read-only service, toll-free
        def _chat_auto(cid, titre, num, stype, mid, read_only=False):
            return {
                "id": cid, "name": titre, "is_group": False, "protocol": "sms",
                "status": "active", "read_only": read_only, "unread": True, "pinned": False,
                "last_message_id": mid, "last_message_timestamp": "2026-12-14T21:10:00Z",
                "participants": [
                    {"id": "1", "number": OWNER_TEL, "identifier_type": "phone", "is_me": True, "is_visible": True},
                    {"id": "p-" + cid, "number": num, "formatted_number": num, "identifier_type": stype,
                     "name": "", "is_me": False, "is_visible": True},
                ],
            }

        c_short = _chat_auto("202", "38000", "38000", "phone_short_no_country", "8002")
        c_alpha = _chat_auto("203", "MyBank", "MyBank", "alpha_short_no_country", "8003", read_only=True)
        c_bot = _chat_auto("204", "Penpal Bot", "+18339913448", "penpal_bot", "8004")
        c_ro = _chat_auto("205", "Parcel Alert", "+33639980155", "phone", "8005", read_only=True)
        c_toll = _chat_auto("206", "Support Line", "+33800123456", "phone_toll_free", "8006")

        # 3. Archived human chat for history --dry-run check
        c_arch = _chat_1a1(cid="207", unread=False, last_id="8007", last_ts="2026-11-25T10:00:00Z", status="archived")
        c_arch["name"] = "Claire Essai"
        c_arch["participants"][1].update(
            id="43", number=CLAIRE_TEL, formatted_number="+33 6 39 98 01 03", name="", first_name="",
        )

        pont = _FauxBridge(
            chats=[c_human, c_short, c_alpha, c_bot, c_ro, c_toll],
            archive=[c_arch],
            messages={
                "201": [_msg_in(mid="8001", cid="201", ts="2026-12-14T21:10:00Z",
                                sender_num=NADIA_TEL, sender_type="phone", sender_name="+33 6 39 98 01 02")],
                "202": [_msg_in(mid="8002", cid="202", ts="2026-12-14T21:10:00Z",
                                sender_num="38000", sender_type="phone_short_no_country", sender_name="")],
                "203": [_msg_in(mid="8003", cid="203", ts="2026-12-14T21:10:00Z",
                                sender_num="MyBank", sender_type="alpha_short_no_country", sender_name="")],
                "204": [_msg_in(mid="8004", cid="204", ts="2026-12-14T21:10:00Z",
                                sender_num="+18339913448", sender_type="penpal_bot", sender_name="Penpal Bot")],
                "205": [_msg_in(mid="8005", cid="205", ts="2026-12-14T21:10:00Z",
                                sender_num="+33639980155", sender_type="phone", sender_name="")],
                "206": [_msg_in(mid="8006", cid="206", ts="2026-12-14T21:10:00Z",
                                sender_num="+33800123456", sender_type="phone_toll_free", sender_name="")],
                "207": [_msg_in(mid="8007", cid="207", ts="2026-11-25T10:00:00Z",
                                sender_num=CLAIRE_TEL, sender_type="phone", sender_name="",
                                status="INCOMING_DISPLAYED")],
            },
        )
        # Seed cursor on 201 so the pass runs as normal live collection (not bootstrap)
        with depot.transaction(con):
            collecte.ecrire_curseurs(con, "gmessages", {
                "v": 1,
                "chats": {"gm:201": {"ts": "2026-12-14T20:00:00Z", "vus": [], "non_lu": False, "dernier_id": "8000"}},
            }, now, compte_id=cpt["id"])

        orig_requete = auth.requete

        def _req(*a, **k):
            k["opener"] = pont
            return orig_requete(*a, **k)

        with patch.object(auth, "requete", side_effect=_req):
            rap = collecte.une_passe(con, ctx, connecteur, None, "ombre", False,
                                     compte_id=cpt["id"], espace_id=cpt["espace_id"])
            self.assertEqual(rap["messages"]["inseres"], 6)

            # ONLY the real human contact was created, named from the phone contact (not raw number)
            pers = depot.tous(con, "SELECT id, slug, nom, nature FROM personne WHERE est_titulaire=0 ORDER BY id")
            self.assertEqual(len(pers), 1)
            self.assertEqual((pers[0]["nom"], pers[0]["nature"]), ("Nadia Essai", "humain"))

            # All 5 automated messages are stored without creating human person records
            for ref, attendu_nom in (
                ("gm:8002", "38000"),
                ("gm:8003", "MyBank"),
                ("gm:8004", "Penpal Bot"),
                ("gm:8005", "Parcel Alert"),
                ("gm:8006", "Support Line"),
            ):
                row_m = depot.un(con, "SELECT auteur_personne_id, auteur_nom FROM message WHERE ref_message=?", (ref,))
                self.assertIsNotNone(row_m, ref)
                self.assertIsNone(row_m["auteur_personne_id"], ref)
                self.assertEqual(row_m["auteur_nom"], attendu_nom, ref)

            # History --dry-run clearly labels counts as what WOULD be inserted and writes nothing
            rap_sec = services_collecte.cmd_historique(
                con, {"connecteur": "gmessages", "jours": 30, "a_sec": True, "pause": 0.0}, ctx)
            self.assertEqual(rap_sec["mode"], "a_sec")
            self.assertIn("nothing was written", rap_sec["note"])
            self.assertEqual(rap_sec["messages"]["a_inserer"], 1)
            self.assertNotIn("inseres", rap_sec["messages"])
            self.assertEqual(rap_sec["personnes_a_creer"], 1)
            self.assertNotIn("personnes_creees", rap_sec)
            self.assertIn("destinataires_a_ajouter", rap_sec)
            self.assertNotIn("destinataires_ajoutes", rap_sec)
            tr = sortie.traduire(rap_sec)
            self.assertEqual(tr["mode"], "dry_run")
            self.assertEqual(tr["messages"]["would_insert"], 1)
            self.assertNotIn("inserted", tr["messages"])
            self.assertEqual(tr["would_create_people"], 1)
            self.assertEqual(tr["would_add_recipients"], 0)
            # Nothing written to DB by --dry-run
            self.assertIsNone(depot.un(con, "SELECT id FROM message WHERE ref_message='gm:8007'"))
            self.assertEqual(len(depot.tous(con, "SELECT id FROM personne WHERE est_titulaire=0")), 1)

            # French dry-run note also explicitly says nothing was written
            i18n.configurer("fr")
            rap_sec_fr = services_collecte.cmd_historique(
                con, {"connecteur": "gmessages", "jours": 30, "a_sec": True, "pause": 0.0}, ctx)
            self.assertIn("rien n'a été écrit", rap_sec_fr["note"])
            i18n.configurer("en")

        # Existing command `person nature --nature machine` reclassifies a wrongly-created record
        with depot.transaction(con):
            pid_wrong = depot.inserer(con, "personne", {
                "slug": "service-38000", "nom": "38000", "nature": "humain", "est_titulaire": 0,
            })
        self.assertIn(pid_wrong, {l["id"] for l in services_inventaire.lignes_inventaire(con)})
        res_nat = services_memoire.personne_nature(con, {"ref": str(pid_wrong), "nature": "machine"}, ctx)
        self.assertTrue(res_nat["change"])
        self.assertEqual(depot.un(con, "SELECT nature FROM personne WHERE id=?", (pid_wrong,))["nature"], "machine")
        self.assertNotIn(pid_wrong, {l["id"] for l in services_inventaire.lignes_inventaire(con)})


class TestLecturesEtPieces(unittest.TestCase):
    def setUp(self):
        epingler(self)
        connecteur.reinitialiser_cache()
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(connecteur.reinitialiser_cache)
        _configurer_coffre()

    def test_lire_chat_membres_et_telechargement_pieces(self):
        c1 = _chat_1a1(cid="101", unread=False)
        att = {"id": "part-5002-0", "filename": "photo.jpg", "mime_type": "image/jpeg", "size": 11, "available": True}
        att_exe = {"id": "part-5002-1", "filename": "virus.exe", "mime_type": "application/octet-stream", "size": 4, "available": True}
        pont = _FauxBridge(
            chats=[c1],
            messages={"101": [
                _msg_in(mid="5002", ts="2026-12-14T21:10:00Z", attachments=[att, att_exe]),
                _msg_in(mid="5001", ts="2026-12-14T21:00:00Z"),
            ]},
        )
        pont.attachments[("101", "5002", "part-5002-0")] = (
            b"hello-bytes", {"X-Attachment-Filename": "photo.jpg", "Content-Type": "image/jpeg"})
        pont.attachments[("101", "5002", "part-5002-1")] = (
            b"MZ00", {"X-Attachment-Filename": "virus.exe", "Content-Type": "application/octet-stream"})
        # Message beyond page 1 (not in recent 50 messages): header filename enforces extension & preserves name,
        # and part_id containing `::` is parsed via maxsplit=2.
        pont.attachments[("101", "4000", "act::9")] = (
            b"%PDF-1.4", {"X-Attachment-Filename": "invoice.pdf", "Content-Type": "application/pdf"})
        pont.attachments[("101", "4000", "act::10")] = (
            b"MZ99", {"X-Attachment-Filename": "payload.exe", "Content-Type": "application/octet-stream"})

        lus = connecteur.lire_chat("gm:101", apres_iso="2026-12-14T21:00:00Z", opener=pont)
        self.assertEqual([m["ref_message"] for m in lus], ["gm:5002"])
        self.assertIs(lus[0]["lu"], True)

        membres = connecteur.membres_chat("gm:101", opener=pont)
        self.assertEqual({m["telephone"] for m in membres}, {OWNER_TEL, NADIA_TEL})

        pieces = connecteur.lister_pieces("gm:5002", opener=pont)
        self.assertEqual(len(pieces), 2)

        with tempfile.TemporaryDirectory() as tmp:
            chemin = connecteur.telecharger_piece("gm:5002", "101::5002::part-5002-0", tmp, opener=pont)
            with open(chemin, "rb") as f:
                self.assertEqual(f.read(), b"hello-bytes")
            if os.name != "nt":
                self.assertEqual(os.stat(chemin).st_mode & 0o777, 0o600)

            # Old message (> 50 msgs, absent from page 1) with `::` in part_id keeps real filename from header
            chemin_pdf = connecteur.telecharger_piece("gm:4000", "101::4000::act::9", tmp, opener=pont)
            self.assertEqual(os.path.basename(chemin_pdf), "invoice.pdf")

            # Old message (> 50 msgs) carrying `.exe` in X-Attachment-Filename is STILL refused
            with self.assertRaises(ErreurConnecteur):
                connecteur.telecharger_piece("gm:4000", "101::4000::act::10", tmp, opener=pont)

            # Forbidden extension on recent message refused
            with self.assertRaises(ErreurConnecteur):
                connecteur.telecharger_piece("gm:5002", "101::5002::part-5002-1", tmp, opener=pont)

            # Malformed / traversal piece_id refused with 404
            for bad in ("bad-id", "101::../x::part", "101::5002::"):
                with self.assertRaises(ErreurConnecteur) as e_bad:
                    connecteur.telecharger_piece("gm:5002", bad, tmp, opener=pont)
                self.assertEqual(e_bad.exception.statut, 404)


class TestEnvoiEtGardeFous(unittest.TestCase):
    def setUp(self):
        epingler(self)
        connecteur.reinitialiser_cache()
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(connecteur.reinitialiser_cache)
        _configurer_coffre(envoi="direct")

    def test_autorisation_et_envoi_direct_opt_in(self):
        pont = _FauxBridge()
        # No authorization -> ErreurAutorisation, zero HTTP calls
        with self.assertRaises(ErreurAutorisation):
            connecteur.envoyer_chat("gm:101", "Hello", autorisation=None, opener=pont)
        self.assertEqual(pont.appels, [])

        # Wrong channel -> ErreurAutorisation
        aut_autre = base.creer_autorisation("PF-1", "message", "gm:999")
        with self.assertRaises(ErreurAutorisation):
            connecteur.envoyer_chat("gm:101", "Hello", autorisation=aut_autre, opener=pont)
        self.assertEqual(pont.appels, [])

        # ENVOI != direct -> refused with zero HTTP calls
        _configurer_coffre(envoi="brouillon")
        aut = base.creer_autorisation("PF-2", "message", "gm:101")
        with self.assertRaises(ErreurConnecteur):
            connecteur.envoyer_chat("gm:101", "Hello", autorisation=aut, opener=pont)
        self.assertEqual(pont.appels, [])

    def test_envoi_existant_nouveau_et_classification_incertitude(self):
        pont = _FauxBridge()
        aut = base.creer_autorisation("PF-10", "message", "gm:101")

        # Existing conversation: 200 OK (and timeout >= 45s to exceed bridge 38s send budget)
        r = connecteur.envoyer_chat("gm:101", "Hi Nadia", autorisation=aut, opener=pont)
        self.assertEqual(r, {"ref_message": "gm:5099", "http": 200})
        self.assertEqual(len(pont.appels), 1)
        self.assertGreaterEqual(pont.appels[0]["timeout"], 45)
        body = json.loads(pont.appels[0]["corps"].decode("utf-8"))
        self.assertEqual(body, {"conversation_id": "101", "text": "Hi Nadia"})
        self.assertTrue(pont.appels[0]["entetes"]["idempotency-key"].startswith("visum-PF-10-"))

        # New 1-on-1 conversation by E.164 phone
        pont.appels.clear()
        aut_new = base.creer_autorisation("PF-11", "message", "chat-nouveau:7")
        r_new = connecteur.envoyer_nouveau_chat(
            "chat-nouveau:7", {"utilisateur": NADIA_TEL, "telephone": NADIA_TEL, "nom": "Nadia Essai"},
            "First message", autorisation=aut_new, opener=pont,
        )
        self.assertEqual((r_new["chat_id"], r_new["ref_message"], r_new["http"]), ("gm:101", "gm:5099", 200))
        self.assertEqual(json.loads(pont.appels[0]["corps"].decode("utf-8")),
                         {"phone": NADIA_TEL, "text": "First message"})

        # 202 Accepted (pending, message_id=null) -> ErreurEnvoiIncertain, 1 POST, chat_id preserved
        for mode in ("pending", "timeout", "http502", "http504", "sans_id"):
            pont.appels.clear()
            pont.send_mode = mode
            with self.assertRaises(ErreurEnvoiIncertain) as e_inc:
                connecteur.envoyer_chat("gm:101", "Careful", autorisation=aut, opener=pont)
            self.assertEqual(len(pont.appels), 1, mode)
            if mode in ("pending", "sans_id"):
                self.assertEqual(getattr(e_inc.exception, "chat_id", None), "gm:101")

        # 4xx certain failures (NOT ErreurEnvoiIncertain)
        for mode, code_attendu in (("http422", None), ("http409", None), ("http401", "auth_requise"), ("http429", "limite_debit")):
            pont.appels.clear()
            pont.send_mode = mode
            with self.assertRaises(ErreurConnecteur) as e_cert:
                connecteur.envoyer_chat("gm:101", "Careful", autorisation=aut, opener=pont)
            self.assertNotIsInstance(e_cert.exception, ErreurEnvoiIncertain, mode)
            self.assertEqual(len(pont.appels), 1, mode)
            if code_attendu:
                self.assertEqual(e_cert.exception.code_erreur, code_attendu)

    def test_202_pending_verrouille_la_reservation_dans_services_envoi(self):
        con = sqlite3.connect(":memory:", isolation_level=None)
        con.row_factory = sqlite3.Row
        con.execute("PRAGMA foreign_keys=ON")
        depot.migrer(con)
        self.addCleanup(con.close)
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        now = "2026-12-14T21:15:00Z"
        conf = configparser.ConfigParser()
        conf.read_dict(config.DEFAUTS)
        conf.read_string("""
[espace.perso]
nom = Personal
categorie = perso
actif = 1

[compte.gm-perso]
espace = perso
provider = gmessages
envoi_mode = direct
""")
        with depot.transaction(con):
            sync = connecteurs.synchroniser_base(con, conf)
            depot.inserer(con, "personne", {"slug": "owner", "nom": "Alex Morgan", "nature": "humain", "est_titulaire": 1})
            nadia = depot.inserer(con, "personne", {"slug": "nadia", "nom": "Nadia Essai", "nature": "humain", "est_titulaire": 0})
            depot.versionner(con, "identite", {"personne_id": nadia, "systeme": "visum", "type": "telephone", "valeur": NADIA_TEL}, {}, le=now, par="code")
            depot.versionner(con, "confiance", {"personne_id": nadia}, {"niveau": "moyenne", "raison": "known", "source": "dit_titulaire"}, le=now, par="code")
            depot.inserer(con, "sujet", {"slug": "general", "libelle": "General", "perimetre": "assistant"})
            cpt = sync["comptes"]["gm-perso"]
            cid = depot.inserer(con, "canal", {
                "systeme": "gmessages", "type": "chat_1a1", "ref_externe": "gm:101",
                "titre": "Nadia Essai", "compte_id": cpt["id"], "espace_id": cpt["espace_id"], "outil": "gmessages",
            })
            depot.inserer(con, "canal_membre", {
                "canal_id": cid, "personne_id": nadia, "nom": "Nadia Essai",
                "attendu": 0, "vu_le": now, "ref_compte": "gm:" + NADIA_TEL,
            })
            mid = depot.inserer(con, "message", {
                "canal_id": cid, "ref_message": "gm:5002", "auteur_personne_id": nadia,
                "auteur_nom": "Nadia Essai", "de_titulaire": 0, "recu_le": "2026-12-14T21:10:00Z",
                "cree_le": "2026-12-14T21:10:30Z",
                "corps_texte": "Hello?", "a_pieces": 0, "urgence": "aucune", "statut": "nouveau",
            })
        ctx = Contexte(conf, par="assistant", maintenant=lambda: now)
        pont = _FauxBridge(chats=[_chat_1a1(cid="101")], messages={"101": [_msg_in(mid="5002")]})
        pont.send_mode = "pending"

        ancien_conn = se.CONNECTEUR
        self.addCleanup(setattr, se, "CONNECTEUR", ancien_conn)
        se.CONNECTEUR = None
        self.addCleanup(registre.configurer, registre.systeme())
        registre.configurer("m365")

        orig_requete = auth.requete

        def _req(*a, **k):
            k["opener"] = pont
            return orig_requete(*a, **k)

        with patch.object(se, "JOURNAL_ECRITURES", os.path.join(tmp.name, "ecritures.log")), \
                patch.object(auth, "requete", side_effect=_req):
            prop_id = se.cmd_proposer(con, {"message": mid, "texte": "On my way", "jugement": "non", "raison": "ask"}, ctx)["proposition"]["id"]
            with depot.transaction(con):
                con.execute("UPDATE proposition SET cree_le=? WHERE id=?", (now, prop_id))
            se.cmd_proposition_decider(con, {"id": prop_id, "reponse": "valide_tel_quel", "parole": "notes 1"}, ctx)
            pf1 = sp.cmd_ouvrir(con, {"message": mid, "destinataire": [str(nadia)], "sujet": "general", "engagement": "non", "action": "message"}, ctx)["reference"]
            sp.cmd_confirmer(con, {"reference": pf1, "texte": "On my way"}, ctx)

            with self.assertRaises(ErreurExterne) as e_inc:
                se.cmd_envoyer(con, {"proposition": prop_id, "preflight": pf1, "sans_pont": True}, ctx)
            self.assertEqual(e_inc.exception.code_erreur, "ecriture_incertaine")

            # Reservation locked; a second send attempt is refused (no replay!)
            pf2 = sp.cmd_ouvrir(con, {"message": mid, "destinataire": [str(nadia)], "sujet": "general", "engagement": "non", "action": "message"}, ctx)["reference"]
            sp.cmd_confirmer(con, {"reference": pf2, "texte": "On my way"}, ctx)
            with self.assertRaises(Refus) as e_lock:
                se.cmd_envoyer(con, {"proposition": prop_id, "preflight": pf2, "sans_pont": True}, ctx)
            self.assertEqual(e_lock.exception.code, "envoi_deja_reserve")
            self.assertEqual(erreurs.sortie(e_lock.exception.code), 3)
            self.assertEqual(sum(1 for a in pont.appels if a["methode"] == "POST" and a["url"].endswith("/send")), 1)

    def test_capacites_absentes_et_contrat(self):
        self.assertEqual(base.manque_au_contrat(gm_pkg), [])
        self.assertIn("gmessages", registre.INTEGRES)
        self.assertIn("gmessages", coffre.PROVIDERS)
        self.assertEqual(connecteur.appels_prevus({"telephone": NADIA_TEL})[0]["chemin"], "/send")
        with self.assertRaises(ErreurConnecteur):
            connecteur.lire_mail("gm:1")
        with self.assertRaises(ErreurConnecteur):
            connecteur.retrouver_mail("<x@example.test>")
        for fn, action, ref in (
            (connecteur.envoyer_mail_titulaire, "mail", None),
            (connecteur.creer_mail, "mail", "mail:creer"),
            (connecteur.repondre_mail, "mail", "mail:repondre"),
            (connecteur.transferer_mail, "mail", "mail:transferer"),
            (connecteur.reagir, "reaction", "gm:101"),
            (connecteur.envoyer_nouveau_groupe, "message", "chat-groupe-nouveau:1,2"),
        ):
            aut = base.creer_autorisation("PF-99", action, ref)
            with self.assertRaises(ErreurConnecteur):
                if fn is connecteur.envoyer_mail_titulaire:
                    fn("s", "t", autorisation=aut)
                elif fn is connecteur.reagir:
                    fn("gm:101", "gm:5002", "like", autorisation=aut)
                elif fn is connecteur.envoyer_nouveau_groupe:
                    fn("chat-groupe-nouveau:1,2", [], "hi", autorisation=aut)
                else:
                    fn(autorisation=aut)


if __name__ == "__main__":
    unittest.main()
