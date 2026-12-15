"""Pure offline unit tests for cross-channel & same-topic freshness check (visum#333).

Covers:
1. Pure core (`assistant/noyau/activite.py`): strict `person_id` across other channels (authored by,
   addressed via `message_destinataire`, 1-to-1 chat membership), strict `sujet_id` across all channels
   (including other participants), exclusion of unrelated channels/topics and notes/agenda, zero fuzzy
   matching (same display name, similar subject, raw email without `person_id`), post-preflight arrival
   detection (timestamp and snapshot id), secret redaction, and non-blocking collection freshness warnings.
2. End-to-end SQLite-backed flows (in-memory migrated DB, fake connector, zero network, zero `$HOME`):
   - `preflight open` and `propose` (reply and `--person`) surfacing recent cross-channel & same-topic
     exchanges with English JSON keys (`cross_channel_activity`, `visum message show ID`).
   - `send` (reply & new chat), `mail create` (`mail-nouveau`), and `mail reply` refusing stale sends
     (exit 6 / `discussion_a_bouge`) when new cross-channel or same-topic messages arrive after
     `preflight open`, persisting `a_reconfirmer=1` until reconfirmed, then allowing send after
     `preflight confirm`.
   - Collection freshness warning (`collection_freshness`) emitted visibly when `passe` is stale and
     never blocking `preflight open`, `propose`, `send`, or `mail create`.
"""
import configparser
import os
import sqlite3
import tempfile
import unittest
from contextlib import ExitStack
from unittest.mock import patch

from assistant import (
    config,
    connecteurs,
    erreurs,
    i18n,
    services_chat as sch,
    services_envoi as se,
    services_mail as sm,
    services_preflight as sp,
    sortie,
)
from assistant.cli import Contexte
from assistant.connecteurs import registre
from assistant.erreurs import Refus
from assistant.noyau import activite, depot, preflight as pf, temps

T0 = "2026-12-10T10:00:00Z"
T_BEFORE = "2026-12-10T09:00:00Z"
T_MID = "2026-12-10T09:30:00Z"
T_OPEN = "2026-12-10T10:00:00Z"
T_AFTER = "2026-12-10T10:05:00Z"
T_STALE_PASS = "2026-12-10T08:00:00Z"
T_FRESH_PASS = "2026-12-10T09:50:00Z"


def _msg(mid, canal_id, canal_type, recu_le, **kw):
    row = {
        "id": mid,
        "canal_id": canal_id,
        "canal_type": canal_type,
        "canal_titre": kw.pop("canal_titre", "Channel %d" % canal_id),
        "canal_ref": "ref-%d" % canal_id,
        "ref_message": kw.pop("ref_message", "remote-%d" % mid),
        "recu_le": recu_le,
        "cree_le": kw.pop("cree_le", recu_le),
        "auteur_personne_id": None,
        "auteur_nom": "Other Contact",
        "auteur_mail": None,
        "de_titulaire": 0,
        "emetteur": "autrui",
        "sujet_id": None,
        "objet": None,
        "corps_texte": "Sample message body.",
        "destinataire_personne_ids": [],
        "chat_1a1_membre_ids": [],
    }
    row.update(kw)
    return row


class _LangueEN(unittest.TestCase):
    def setUp(self):
        self._env = patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"})
        self._env.start()
        i18n.reinitialiser()
        temps.configurer("Europe/Paris")
        self.addCleanup(temps.configurer, None)
        self.addCleanup(i18n.reinitialiser)
        self.addCleanup(self._env.stop)


class TestActivitePure(_LangueEN):
    """Pure rules in `assistant/noyau/activite.py` (no SQLite, no clock, no I/O)."""

    def test_same_person_other_channel_authored_addressed_and_1to1(self):
        candidats = [
            # Authored by Nadia (pid=2) on another channel (WhatsApp / chat_1a1)
            _msg(10, canal_id=20, canal_type="chat_1a1", recu_le=T_MID,
                 auteur_personne_id=2, auteur_nom="Nadia Test", corps_texte="Already handled on chat."),
            # Email sent by Owner to Nadia (via message_destinataire) on another channel
            _msg(11, canal_id=21, canal_type="conversation_mail", recu_le="2026-12-10T09:40:00Z",
                 auteur_personne_id=1, de_titulaire=1, emetteur="titulaire",
                 destinataire_personne_ids=[2], objet="Sync", corps_texte="Sent details by email."),
            # Owner message in a 1-to-1 chat with Nadia (no message_destinataire row)
            _msg(12, canal_id=22, canal_type="chat_1a1", recu_le="2026-12-10T09:45:00Z",
                 auteur_personne_id=1, de_titulaire=1, emetteur="titulaire",
                 chat_1a1_membre_ids=[1, 2], corps_texte="Spoke just now."),
            # Same channel as current thread -> excluded from person axis
            _msg(13, canal_id=10, canal_type="conversation_mail", recu_le="2026-12-10T09:50:00Z",
                 auteur_personne_id=2, auteur_nom="Nadia Test"),
            # Older than reference timestamp -> excluded
            _msg(14, canal_id=20, canal_type="chat_1a1", recu_le="2026-12-10T08:30:00Z",
                 auteur_personne_id=2, auteur_nom="Nadia Test"),
            # Notes and agenda -> always excluded
            _msg(15, canal_id=23, canal_type="notes", recu_le="2026-12-10T09:55:00Z",
                 auteur_personne_id=2, destinataire_personne_ids=[2]),
            _msg(16, canal_id=24, canal_type="agenda", recu_le="2026-12-10T09:55:00Z",
                 auteur_personne_id=2),
        ]
        res = activite.selectionner_activite(
            candidats, personne_ids=[2], sujet_ids=[], canal_id=10,
            depuis_iso=T_BEFORE, titulaire_ids=[1], mode="apercu",
        )
        self.assertEqual([m["id"] for m in res], [12, 11, 10])
        for m in res:
            self.assertEqual(m["raisons"], ["same_person"])

    def test_same_topic_other_participant_and_unrelated_excluded(self):
        candidats = [
            # Kofi (pid=3, not target recipient pid=2) writing on same topic (sujet_id=7) on another channel
            _msg(20, canal_id=30, canal_type="conversation_mail", recu_le=T_MID,
                 auteur_personne_id=3, auteur_nom="Kofi Test", sujet_id=7,
                 objet="Budget decision", corps_texte="We approved option B."),
            # Nadia (pid=2) on same topic (sujet_id=7) on another channel -> matches BOTH reasons
            _msg(21, canal_id=31, canal_type="chat_groupe", recu_le="2026-12-10T09:40:00Z",
                 auteur_personne_id=2, auteur_nom="Nadia Test", sujet_id=7,
                 corps_texte="Confirmed with Kofi."),
            # Unrelated person and unrelated topic -> excluded
            _msg(22, canal_id=32, canal_type="chat_1a1", recu_le="2026-12-10T09:45:00Z",
                 auteur_personne_id=4, auteur_nom="Soren Test", sujet_id=8,
                 corps_texte="Different project."),
            # Unrelated person in a group chat where Nadia is NOT the author and no topic match -> excluded
            _msg(23, canal_id=33, canal_type="chat_groupe", recu_le="2026-12-10T09:50:00Z",
                 auteur_personne_id=3, auteur_nom="Kofi Test", sujet_id=None,
                 chat_1a1_membre_ids=[2, 3], corps_texte="Random group chatter."),
        ]
        res = activite.selectionner_activite(
            candidats, personne_ids=[2], sujet_ids=[7], canal_id=10,
            depuis_iso=T_BEFORE, titulaire_ids=[1], mode="apercu",
        )
        self.assertEqual([(m["id"], m["raisons"]) for m in res], [
            (21, ["same_person", "same_topic"]),
            (20, ["same_topic"]),
        ])

    def test_zero_fuzzy_matching_on_display_name_email_or_subject(self):
        candidats = [
            # Exact same display name & email string as Nadia, but author_person_id is None -> MUST NOT MATCH
            _msg(30, canal_id=40, canal_type="conversation_mail", recu_le=T_MID,
                 auteur_personne_id=None, auteur_nom="Nadia Test", auteur_mail="nadia@example.com",
                 sujet_id=None, objet="Budget Q4 follow-up", corps_texte="Looks similar by name and subject."),
            # Exact same display name with DIFFERENT person_id (pid=99) -> MUST NOT MATCH
            _msg(31, canal_id=41, canal_type="chat_1a1", recu_le="2026-12-10T09:45:00Z",
                 auteur_personne_id=99, auteur_nom="Nadia Test",
                 sujet_id=None, objet="Budget Q4", corps_texte="Homonym person."),
            # Exact same subject string as topic label, but different sujet_id (99) -> MUST NOT MATCH
            _msg(32, canal_id=42, canal_type="conversation_mail", recu_le="2026-12-10T09:50:00Z",
                 auteur_personne_id=4, auteur_nom="Soren Test",
                 sujet_id=99, objet="Budget Q4", corps_texte="Unrelated topic id."),
        ]
        res = activite.selectionner_activite(
            candidats, personne_ids=[2], sujet_ids=[7], canal_id=10,
            depuis_iso=T_BEFORE, titulaire_ids=[1], mode="apercu",
        )
        self.assertEqual(res, [])

    def test_post_preflight_detects_new_recu_and_collected_after_snapshot_and_respects_vus(self):
        candidats = [
            # Already in DB before preflight open (id <= 50, recu_le <= T_OPEN) -> ignored
            _msg(48, canal_id=20, canal_type="chat_1a1", recu_le=T_MID,
                 cree_le="2026-12-15T12:00:00Z", auteur_personne_id=2),
            # Received before open, but inserted in DB AFTER preflight open (id=51 > 50) -> DETECTED
            _msg(51, canal_id=20, canal_type="chat_1a1", recu_le="2026-12-10T09:58:00Z",
                 ref_message=None, auteur_personne_id=2, corps_texte="Collected late."),
            # Received after open (recu_le > T_OPEN) -> DETECTED
            _msg(52, canal_id=21, canal_type="conversation_mail", recu_le=T_AFTER,
                 ref_message="mail-52", auteur_personne_id=2, corps_texte="Just emailed."),
            # Already shown in messages_vus -> excluded
            _msg(53, canal_id=21, canal_type="conversation_mail", recu_le="2026-12-10T10:06:00Z",
                 ref_message="mail-53", auteur_personne_id=2),
        ]
        res = activite.selectionner_activite(
            candidats, personne_ids=[2], sujet_ids=[], canal_id=10,
            depuis_iso=T_OPEN, mode="post_preflight", max_id_ouverture=50, vus=["mail-53"],
        )
        self.assertEqual([m["id"] for m in res], [51, 52])
        self.assertEqual([m["ref_message"] for m in res], ["msg:51", "mail-52"])

    def test_presenter_apercu_concise_and_redacts_secrets_and_english_keys(self):
        m = _msg(77, canal_id=20, canal_type="chat_1a1", recu_le=T_MID,
                 canal_titre="Nadia SMS", auteur_personne_id=2, auteur_nom="Nadia Test",
                 corps_texte="Token: bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.abcdef1234567890 ok",
                 raisons=["same_person"])
        bloc = activite.presenter_apercu([m], temps.paris_iso)
        self.assertEqual(bloc["total"], 1)
        item = bloc["messages"][0]
        self.assertEqual(item["commande"], "visum message show 77")
        self.assertNotIn("eyJhbGci", item["extrait"])
        en = sortie.traduire({"activite_externe": bloc})
        self.assertIn("cross_channel_activity", en)
        en_item = en["cross_channel_activity"]["messages"][0]
        self.assertEqual(en_item["channel_type"], "one_on_one_chat")
        self.assertEqual(en_item["command"], "visum message show 77")
        self.assertEqual(en_item["reasons"], ["same_person"])
        self.assertIn("when_local", en_item)
        with patch.object(i18n, "prog", return_value="assistant"):
            bloc_alt = activite.presenter_apercu([m], temps.paris_iso)
        self.assertEqual(bloc_alt["messages"][0]["commande"], "assistant message show 77")

    def test_collection_freshness_warns_when_stale_and_silent_when_fresh_or_empty(self):
        self.assertIsNone(activite.evaluer_fraicheur_collecte([], T_OPEN, temps.paris_iso))
        fresh = [{"connecteur": "m365", "fin": T_FRESH_PASS}]
        self.assertIsNone(activite.evaluer_fraicheur_collecte(fresh, T_OPEN, temps.paris_iso, seuil_min=60))
        mixed = [{"connecteur": "m365", "fin": T_FRESH_PASS}, {"connecteur": "gmail", "fin": T_STALE_PASS}]
        res = activite.evaluer_fraicheur_collecte(mixed, T_OPEN, temps.paris_iso, seuil_min=60)
        self.assertIsNotNone(res)
        self.assertEqual(res["seuil_minutes"], 60)
        self.assertEqual([s["connecteur"] for s in res["sources"]], ["gmail"])
        self.assertEqual(res["sources"][0]["age_minutes"], 120)
        self.assertIn("visum collect", res["avertissement"])
        en = sortie.traduire({"fraicheur_collecte": res})
        self.assertIn("collection_freshness", en)
        self.assertEqual(en["collection_freshness"]["threshold_minutes"], 60)
        self.assertIn("last_collected_local", en["collection_freshness"]["sources"][0])


class _FauxConnecteur:
    NOM = "m365"
    LIBELLE = "Fake M365"
    CHATS = True
    BROUILLONS = False
    COPIE_CACHEE = False
    IMAGES_EN_LIGNE = False
    IMAGES_CHAT = False

    def __init__(self):
        self.envois = []

    def moi(self):
        return {"mail": "owner@example.com", "adresses": ["owner@example.com"]}

    def domaine_interne(self):
        return "example.com"

    def membres_chat(self, _ref):
        return [{"mail": "owner@example.com"}, {"mail": "nadia@example.com"}]

    def lire_chat(self, _ref, _apres, _top):
        return []

    def lire_conversation(self, _ref, _apres):
        return []

    def requetes_mail(self, _op, _calc, _objet, _html, _pieces):
        return []

    def envoyer_chat(self, ref, texte, html=True, autorisation=None, **_kw):
        self.envois.append(("chat", ref, texte))
        return {"ref_message": "sent-chat-%d" % len(self.envois), "http": 201}

    def envoyer_nouveau_chat(self, ref, cible, texte, autorisation=None, **_kw):
        self.envois.append(("new_chat", ref, texte))
        return {
            "ref_message": "sent-new-chat-%d" % len(self.envois),
            "chat_id": "19:created-chat-1",
            "http": 201,
            "membres": [{"mail": "owner@example.com"}, {"mail": "nadia@example.com"}],
        }

    def creer_mail(self, to, cc, objet, html, autorisation=None, pieces=(), interdits=(), **_kw):
        self.envois.append(("mail_create", list(to), objet))
        return {"ref_message": "sent-mail-create-%d" % len(self.envois), "http": 202, "verification": None}

    def repondre_mail(self, ref_msg, to, cc, html, objet, autorisation=None, pieces=(), interdits=(), **_kw):
        self.envois.append(("mail_reply", ref_msg, list(to), objet))
        return {"ref_message": "sent-mail-reply-%d" % len(self.envois), "http": 202, "verification": None}


class TestCrossChannelIntegration(_LangueEN):
    """End-to-end tests against a migrated in-memory SQLite DB with zero network and zero `$HOME` access."""

    def setUp(self):
        super().setUp()
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.con = sqlite3.connect(":memory:", isolation_level=None)
        self.con.row_factory = sqlite3.Row
        depot.migrer(self.con)
        self.addCleanup(self.con.close)

        self.conf = configparser.ConfigParser()
        self.conf.read_dict(config.DEFAUTS)
        self.now = T_OPEN
        self.ctx = Contexte(self.conf, par="assistant", maintenant=lambda: self.now)

        self.conn = _FauxConnecteur()
        self.addCleanup(registre.configurer, registre.systeme())
        registre.configurer("m365")

        self._stack = ExitStack()
        self.addCleanup(self._stack.close)
        self._stack.enter_context(patch.object(se, "CONNECTEUR", self.conn))
        self._stack.enter_context(patch.object(se, "JOURNAL_ECRITURES", os.path.join(self.tmp.name, "writes.log")))
        self._stack.enter_context(patch.object(connecteurs, "source_du_canal", return_value=(self.conn, None)))
        self._stack.enter_context(patch.object(sm, "_connecteur_pour", return_value=(self.conn, "m365", None)))

        with depot.transaction(self.con):
            self.owner_id = depot.inserer(self.con, "personne", {
                "slug": "owner-test", "nom": "Owner Test", "est_titulaire": 1,
            })
            self.nadia_id = depot.inserer(self.con, "personne", {
                "slug": "nadia-test", "nom": "Nadia Test", "est_titulaire": 0,
            })
            self.kofi_id = depot.inserer(self.con, "personne", {
                "slug": "kofi-test", "nom": "Kofi Test", "est_titulaire": 0,
            })
            self.soren_id = depot.inserer(self.con, "personne", {
                "slug": "soren-test", "nom": "Soren Test", "est_titulaire": 0,
            })
            for pid, mail in (
                (self.owner_id, "owner@example.com"),
                (self.nadia_id, "nadia@example.com"),
                (self.kofi_id, "kofi@example.com"),
                (self.soren_id, "soren@example.com"),
            ):
                depot.versionner(self.con, "identite", {
                    "personne_id": pid, "systeme": "m365", "type": "mail", "valeur": mail,
                }, {}, le=T_BEFORE, par="code")
            for pid in (self.nadia_id, self.kofi_id, self.soren_id):
                depot.versionner(self.con, "confiance", {"personne_id": pid}, {
                    "niveau": "moyenne", "raison": "known contact", "source": "dit_titulaire",
                }, le=T_BEFORE, par="code")
            self.sujet_budget_id = depot.inserer(self.con, "sujet", {
                "slug": "budget-q4", "libelle": "Budget Q4", "perimetre": "assistant",
            })
            self.sujet_other_id = depot.inserer(self.con, "sujet", {
                "slug": "office-move", "libelle": "Office Move", "perimetre": "assistant",
            })
            # Email thread with Nadia
            self.canal_mail_nadia = depot.inserer(self.con, "canal", {
                "systeme": "m365", "type": "conversation_mail", "ref_externe": "conv-mail-nadia",
                "titre": "Budget Q4 thread",
            })
            # Teams / SMS / WhatsApp other channel with Nadia (non-m365 so new m365 1:1 chat stays pseudo!)
            self.canal_wa_nadia = depot.inserer(self.con, "canal", {
                "systeme": "whatsapp", "type": "chat_1a1", "ref_externe": "wa:33600000001",
                "titre": "WhatsApp Nadia",
            })
            depot.inserer(self.con, "canal_membre", {
                "canal_id": self.canal_wa_nadia, "personne_id": self.nadia_id,
                "nom": "Nadia Test", "attendu": 0, "vu_le": T_BEFORE,
            })
            # Separate email thread with Kofi
            self.canal_mail_kofi = depot.inserer(self.con, "canal", {
                "systeme": "m365", "type": "conversation_mail", "ref_externe": "conv-mail-kofi",
                "titre": "Finance review",
            })
            # Unrelated chat with Soren
            self.canal_chat_soren = depot.inserer(self.con, "canal", {
                "systeme": "whatsapp", "type": "chat_1a1", "ref_externe": "wa:33600000003",
                "titre": "WhatsApp Soren",
            })
            # Original email from Nadia at T_BEFORE on budget-q4
            self.msg_mail_nadia = depot.inserer(self.con, "message", {
                "canal_id": self.canal_mail_nadia, "ref_message": "m-nadia-mail-1",
                "auteur_personne_id": self.nadia_id, "auteur_nom": "Nadia Test",
                "auteur_mail": "nadia@example.com", "de_titulaire": 0, "emetteur": "autrui",
                "recu_le": T_BEFORE, "cree_le": T_BEFORE, "objet": "Budget Q4",
                "corps_texte": "Any update on the Q4 budget?", "sujet_id": self.sujet_budget_id,
                "sujet_source": "explicite", "statut": "a_repondre",
            })

    def _insert_msg(self, canal_id, recu_le, *, ref=None, auteur_pid=None, auteur_nom="Someone",
                    auteur_mail=None, de_titulaire=0, emetteur="autrui", sujet_id=None,
                    objet=None, corps="Body", dest_pids=(), cree_le=None):
        with depot.transaction(self.con):
            mid = depot.inserer(self.con, "message", {
                "canal_id": canal_id, "ref_message": ref,
                "auteur_personne_id": auteur_pid, "auteur_nom": auteur_nom, "auteur_mail": auteur_mail,
                "de_titulaire": de_titulaire, "emetteur": emetteur, "recu_le": recu_le,
                "cree_le": cree_le or recu_le, "objet": objet, "corps_texte": corps,
                "sujet_id": sujet_id, "sujet_source": "explicite" if sujet_id else None,
                "statut": "nouveau",
            })
            for dpid in dest_pids:
                depot.inserer(self.con, "message_destinataire", {
                    "message_id": mid, "personne_id": dpid, "role": "to",
                })
        return mid

    def test_preflight_open_and_propose_surface_cross_channel_and_same_topic_only(self):
        # 1. Nadia messaged on WhatsApp after T_BEFORE
        wa_mid = self._insert_msg(
            self.canal_wa_nadia, T_MID, ref="wa-msg-1", auteur_pid=self.nadia_id,
            auteur_nom="Nadia Test", corps="All sorted on my side, thanks!",
        )
        # 2. Kofi emailed on the same topic (budget-q4) after T_BEFORE
        kofi_mid = self._insert_msg(
            self.canal_mail_kofi, "2026-12-10T09:40:00Z", ref="kofi-mail-1",
            auteur_pid=self.kofi_id, auteur_nom="Kofi Test", sujet_id=self.sujet_budget_id,
            objet="Budget Q4 signed off", corps="Finance approved the final budget.",
        )
        # 3. Unrelated Soren message on another topic -> MUST NOT appear
        self._insert_msg(
            self.canal_chat_soren, "2026-12-10T09:50:00Z", ref="soren-1",
            auteur_pid=self.soren_id, auteur_nom="Soren Test", sujet_id=self.sujet_other_id,
            corps="Moving desks next week.",
        )
        # 4. Fuzzy lookalike (same display name "Nadia Test", same subject "Budget Q4", NO person_id / sujet_id)
        self._insert_msg(
            self.canal_chat_soren, "2026-12-10T09:55:00Z", ref="fuzzy-1",
            auteur_pid=None, auteur_nom="Nadia Test", auteur_mail="nadia@example.com",
            sujet_id=None, objet="Budget Q4", corps="Unlinked lookalike message.",
        )

        # preflight open on mail reply to msg_mail_nadia
        pf_out = sp.cmd_ouvrir(self.con, {
            "action": "mail", "mail_operation": "repondre", "message": self.msg_mail_nadia,
            "to": ["nadia@example.com"], "sujet": "budget-q4", "engagement": "non",
        }, self.ctx)
        self.assertIn("activite_externe", pf_out)
        ids_pf = [m["id"] for m in pf_out["activite_externe"]["messages"]]
        self.assertEqual(ids_pf, [kofi_mid, wa_mid])
        self.assertTrue(any(a["code"] == "activite_externe" and a["gravite"] == "attention"
                            for a in pf_out["alertes"]))
        en_pf = sortie.traduire(pf_out)
        self.assertEqual(
            [m["command"] for m in en_pf["cross_channel_activity"]["messages"]],
            ["visum message show %d" % kofi_mid, "visum message show %d" % wa_mid],
        )

        # propose on msg_mail_nadia
        ctx_prop = Contexte(self.conf, par="assistant", maintenant=lambda: self.now)
        prop_out = se.cmd_proposer(self.con, {
            "message": self.msg_mail_nadia, "texte": "Following up on Q4 budget.",
            "jugement": "non", "raison": "needs review",
        }, ctx_prop)
        self.assertIn("activite_externe", prop_out)
        self.assertEqual([m["id"] for m in prop_out["activite_externe"]["messages"]], [kofi_mid, wa_mid])
        self.assertTrue(any("visum message show" in w for w in ctx_prop.avertissements))

    def test_mail_create_blocked_when_cross_channel_message_arrives_after_preflight_open(self):
        # Open & confirm a new mail (`mail-nouveau`) to Nadia on budget-q4
        pf_open = sp.cmd_ouvrir(self.con, {
            "action": "mail", "mail_operation": "creer", "to": ["nadia@example.com"],
            "sujet": "budget-q4", "engagement": "non",
        }, self.ctx)
        ref = pf_open["reference"]
        sp.cmd_confirmer(self.con, {
            "reference": ref, "texte": "Hi Nadia, checking in on Q4 budget.", "objet": "Budget Q4 follow-up",
        }, self.ctx)

        # A new message from Nadia arrives on WhatsApp AFTER preflight open
        wa_new = self._insert_msg(
            self.canal_wa_nadia, T_AFTER, ref="wa-after-open", auteur_pid=self.nadia_id,
            auteur_nom="Nadia Test", corps="Just sent the signed budget, no need to chase!",
        )

        # Negative test: mail create MUST refuse with exit 6 / discussion_a_bouge and send nothing
        mail_args = {
            "objet": "Budget Q4 follow-up", "to": ["nadia@example.com"],
            "texte": "Hi Nadia, checking in on Q4 budget.",
            "preflight": ref, "parole": "owner said ok on call",
        }
        with self.assertRaises(Refus) as cm:
            sm.cmd_mail(self.con, mail_args, self.ctx, "creer")
        self.assertEqual(cm.exception.code, pf.CODE_BOUGE)
        self.assertEqual(erreurs.sortie(cm.exception.code), 6)
        self.assertIn("WhatsApp Nadia", cm.exception.raison)
        self.assertIn("visum message show %d" % wa_new, cm.exception.raison)
        self.assertIn("no need to chase", cm.exception.raison)
        self.assertEqual(self.conn.envois, [])

        # Retrying without reconfirming MUST STILL refuse (a_reconfirmer=1 on mail-nouveau)
        with self.assertRaises(Refus) as cm2:
            sm.cmd_mail(self.con, mail_args, self.ctx, "creer")
        self.assertEqual(cm2.exception.code, pf.CODE_BOUGE)
        self.assertEqual(erreurs.sortie(cm2.exception.code), 6)
        self.assertEqual(self.conn.envois, [])

        # Reconfirming PF-N clears a_reconfirmer, then mail create succeeds
        sp.cmd_confirmer(self.con, {
            "reference": ref, "texte": "Hi Nadia, thanks for the WhatsApp update!", "objet": "Budget Q4 follow-up",
        }, self.ctx)
        res = sm.cmd_mail(self.con, dict(mail_args, texte="Hi Nadia, thanks for the WhatsApp update!"),
                          self.ctx, "creer")
        self.assertTrue(res["envoye"])
        self.assertEqual(len(self.conn.envois), 1)
        self.assertEqual(self.conn.envois[0][0], "mail_create")

    def test_mail_reply_blocked_when_same_topic_message_from_other_person_arrives_after_open(self):
        prop_id = se.cmd_proposer(self.con, {
            "message": self.msg_mail_nadia, "texte": "Following up on Q4 budget.",
            "jugement": "non", "raison": "ask owner",
        }, self.ctx)["proposition"]["id"]
        se.cmd_proposition_decider(self.con, {
            "id": prop_id, "reponse": "valide_tel_quel", "parole": "notes 1",
        }, self.ctx)
        pf_open = sp.cmd_ouvrir(self.con, {
            "action": "mail", "mail_operation": "repondre", "message": self.msg_mail_nadia,
            "to": ["nadia@example.com"], "sujet": "budget-q4", "engagement": "non",
        }, self.ctx)
        ref = pf_open["reference"]
        sp.cmd_confirmer(self.con, {
            "reference": ref, "texte": "Following up on Q4 budget.",
        }, self.ctx)

        # Kofi (another participant) sends an email on the SAME sujet_id AFTER preflight open
        kofi_new = self._insert_msg(
            self.canal_mail_kofi, T_AFTER, ref="kofi-after-open", auteur_pid=self.kofi_id,
            auteur_nom="Kofi Test", sujet_id=self.sujet_budget_id,
            objet="Budget Q4 cancelled", corps="Hold everything, Q4 budget was postponed.",
        )

        # Negative test: mail reply MUST refuse (exit 6) and send nothing
        with self.assertRaises(Refus) as cm:
            sm.cmd_mail(self.con, {
                "message": self.msg_mail_nadia, "proposition": prop_id,
                "to": ["nadia@example.com"], "preflight": ref,
            }, self.ctx, "repondre")
        self.assertEqual(cm.exception.code, pf.CODE_BOUGE)
        self.assertEqual(erreurs.sortie(cm.exception.code), 6)
        self.assertIn("same_topic", cm.exception.raison)
        self.assertIn("visum message show %d" % kofi_new, cm.exception.raison)
        self.assertEqual(self.conn.envois, [])

    def test_new_chat_send_blocked_when_cross_channel_message_arrives_after_preflight_open(self):
        # Open & confirm preflight for a NEW 1-to-1 m365 chat (pseudo channel chat-nouveau:<nadia>)
        pf_open = sp.cmd_ouvrir(self.con, {
            "action": "message", "destinataire": [str(self.nadia_id)],
            "sujet": "budget-q4", "engagement": "non",
        }, self.ctx)
        ref = pf_open["reference"]
        sp.cmd_confirmer(self.con, {"reference": ref, "texte": "Hi Nadia, quick ping on budget."}, self.ctx)

        prop_out = se.cmd_proposer(self.con, {
            "personne": [str(self.nadia_id)], "texte": "Hi Nadia, quick ping on budget.",
            "jugement": "non", "raison": "ask owner",
        }, self.ctx)
        # `propose --person` surfaces Nadia's recent email from the other channel
        self.assertIn("activite_externe", prop_out)
        self.assertEqual([m["id"] for m in prop_out["activite_externe"]["messages"]], [self.msg_mail_nadia])
        prop_id = prop_out["proposition"]["id"]
        se.cmd_proposition_decider(self.con, {
            "id": prop_id, "reponse": "valide_tel_quel", "parole": "notes 2",
        }, self.ctx)

        # Nadia replies on WhatsApp AFTER preflight open
        wa_new = self._insert_msg(
            self.canal_wa_nadia, T_AFTER, ref="wa-new-chat-block", auteur_pid=self.nadia_id,
            auteur_nom="Nadia Test", corps="Saw your note, all done.",
        )

        # Dry run reports discussion_a_bouge without raising or mutating preflight
        sim = se.cmd_envoyer(
            self.con, {"proposition": prop_id, "preflight": ref, "simuler": True, "sans_pont": True}, self.ctx,
        )
        self.assertTrue(sim["simule"])
        self.assertIn("discussion_a_bouge", sim)
        self.assertEqual([m["id"] for m in sim["discussion_a_bouge"]], [wa_new])

        # Negative test: send on new chat MUST refuse (exit 6) and create/send nothing
        with self.assertRaises(Refus) as cm:
            se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": ref, "sans_pont": True}, self.ctx)
        self.assertEqual(cm.exception.code, pf.CODE_BOUGE)
        self.assertEqual(erreurs.sortie(cm.exception.code), 6)
        self.assertIn("visum message show %d" % wa_new, cm.exception.raison)
        self.assertEqual(self.conn.envois, [])

        # Reconfirming unlocks the send
        sp.cmd_confirmer(self.con, {"reference": ref, "texte": "Hi Nadia, quick ping on budget."}, self.ctx)
        sent = se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": ref, "sans_pont": True}, self.ctx)
        self.assertTrue(sent["envoye"])
        self.assertEqual(len(self.conn.envois), 1)
        self.assertEqual(self.conn.envois[0][0], "new_chat")

    def test_reply_send_blocked_when_cross_channel_email_arrives_after_preflight_open(self):
        # Create an existing m365 1-to-1 chat with Nadia and an incoming message
        with depot.transaction(self.con):
            chat_id = depot.inserer(self.con, "canal", {
                "systeme": "m365", "type": "chat_1a1", "ref_externe": "19:chat-nadia-1",
                "titre": "Teams Nadia",
            })
            depot.inserer(self.con, "canal_membre", {
                "canal_id": chat_id, "personne_id": self.nadia_id, "mail": "nadia@example.com",
                "nom": "Nadia Test", "attendu": 1, "vu_le": T_BEFORE,
            })
        chat_msg = self._insert_msg(
            chat_id, T_BEFORE, ref="teams-nadia-1", auteur_pid=self.nadia_id,
            auteur_nom="Nadia Test", sujet_id=self.sujet_budget_id,
            corps="Can you confirm Q4 budget?",
        )
        prop_id = se.cmd_proposer(self.con, {
            "message": chat_msg, "texte": "Yes, confirmed.", "jugement": "non", "raison": "ask owner",
        }, self.ctx)["proposition"]["id"]
        se.cmd_proposition_decider(self.con, {
            "id": prop_id, "reponse": "valide_tel_quel", "parole": "notes 3",
        }, self.ctx)
        pf_open = sp.cmd_ouvrir(self.con, {
            "message": chat_msg, "destinataire": [str(self.nadia_id)],
            "sujet": "budget-q4", "engagement": "non", "action": "message",
        }, self.ctx)
        ref = pf_open["reference"]
        sp.cmd_confirmer(self.con, {"reference": ref, "texte": "Yes, confirmed."}, self.ctx)

        # An email addressed to Nadia arrives on another channel AFTER preflight open
        mail_new = self._insert_msg(
            self.canal_mail_nadia, T_AFTER, ref="mail-after-open-send",
            auteur_pid=self.owner_id, de_titulaire=1, emetteur="titulaire",
            dest_pids=[self.nadia_id], objet="Budget Q4", corps="Owner already emailed Nadia.",
        )

        # Negative test: reply send MUST refuse (exit 6) and send nothing
        with self.assertRaises(Refus) as cm:
            se.cmd_envoyer(self.con, {"proposition": prop_id, "preflight": ref, "sans_pont": True}, self.ctx)
        self.assertEqual(cm.exception.code, pf.CODE_BOUGE)
        self.assertEqual(erreurs.sortie(cm.exception.code), 6)
        self.assertIn("visum message show %d" % mail_new, cm.exception.raison)
        self.assertEqual(self.conn.envois, [])

    def test_stale_collection_warns_visibly_and_never_blocks_send(self):
        # Record a stale collection pass (2 hours old > 60 min default threshold)
        with depot.transaction(self.con):
            depot.inserer(self.con, "passe", {
                "debut": "2026-12-10T07:59:00Z", "fin": T_STALE_PASS,
                "connecteur": "whatsapp", "nouveaux": 0, "mode": "reel",
            })

        ctx_open = Contexte(self.conf, par="assistant", maintenant=lambda: self.now)
        pf_open = sp.cmd_ouvrir(self.con, {
            "action": "mail", "mail_operation": "creer", "to": ["nadia@example.com"],
            "sujet": "budget-q4", "engagement": "non",
        }, ctx_open)
        self.assertIn("fraicheur_collecte", pf_open)
        self.assertTrue(any("visum collect" in w for w in ctx_open.avertissements))
        self.assertTrue(any(a["code"] == "collecte_obsolete" and a["gravite"] == "attention"
                            for a in pf_open["alertes"]))

        ref = pf_open["reference"]
        ctx_conf = Contexte(self.conf, par="assistant", maintenant=lambda: self.now)
        sp.cmd_confirmer(self.con, {
            "reference": ref, "texte": "Hi Nadia.", "objet": "Quick check",
        }, ctx_conf)
        self.assertTrue(any("visum collect" in w for w in ctx_conf.avertissements))

        # Sending MUST succeed despite stale collection (warn only, never block!)
        ctx_send = Contexte(self.conf, par="assistant", maintenant=lambda: self.now)
        res = sm.cmd_mail(self.con, {
            "objet": "Quick check", "to": ["nadia@example.com"], "texte": "Hi Nadia.",
            "preflight": ref, "parole": "owner approved",
        }, ctx_send, "creer")
        self.assertTrue(res["envoye"])
        self.assertTrue(any("visum collect" in w for w in ctx_send.avertissements))
        self.assertEqual(len(self.conn.envois), 1)

    def test_inactive_account_stale_pass_ignored_and_config_threshold_respected(self):
        self.assertEqual(config.DEFAUTS["preflight"]["collection_freshness_min"], "60")
        with depot.transaction(self.con):
            esp_id = depot.inserer(self.con, "espace", {"slug": "work", "nom": "Work"})
            inactive_id = depot.inserer(self.con, "compte", {
                "slug": "old-wa", "espace_id": esp_id, "provider": "whatsapp", "actif": 0,
            })
            active_id = depot.inserer(self.con, "compte", {
                "slug": "active-m365", "espace_id": esp_id, "provider": "m365", "actif": 1,
            })
            depot.inserer(self.con, "passe", {
                "debut": "2026-12-10T07:59:00Z", "fin": T_STALE_PASS,
                "connecteur": "whatsapp", "nouveaux": 0, "mode": "reel", "compte_id": inactive_id,
            })
            depot.inserer(self.con, "passe", {
                "debut": "2026-12-10T09:49:00Z", "fin": T_FRESH_PASS,
                "connecteur": "m365", "nouveaux": 0, "mode": "reel", "compte_id": active_id,
            })

        self.assertEqual(sp.passes_fraicheur(self.con), [{"connecteur": "m365", "fin": T_FRESH_PASS}])

        ctx_open = Contexte(self.conf, par="assistant", maintenant=lambda: self.now)
        pf_open = sp.cmd_ouvrir(self.con, {
            "action": "mail", "mail_operation": "creer", "to": ["nadia@example.com"],
            "sujet": "budget-q4", "engagement": "non",
        }, ctx_open)
        self.assertNotIn("fraicheur_collecte", pf_open)
        self.assertFalse(any(a["code"] == "collecte_obsolete" for a in pf_open["alertes"]))
        self.assertFalse(any("visum collect" in w for w in ctx_open.avertissements))

        # Tightening `[preflight] collection_freshness_min` flags the active account only (still ignoring inactive)
        self.conf.set("preflight", "collection_freshness_min", "5")
        res = sp.verifier_fraicheur_collecte(self.con, self.ctx, self.now)
        self.assertIsNotNone(res)
        self.assertEqual(res["seuil_minutes"], 5)
        self.assertEqual([s["connecteur"] for s in res["sources"]], ["m365"])


if __name__ == "__main__":
    unittest.main()
