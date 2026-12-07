"""Pure unit tests for `assistant/pont.py` (ChannelBridge JSON stdin/stdout contract)."""
import configparser
import json
import unittest

from assistant import i18n, paroles, pont
from assistant.erreurs import ErreurExterne, ErreurUsage


def _conf(cmd="/usr/local/bin/my-bridge", owner_channel="10", owner_author="owner@control"):
    c = configparser.ConfigParser()
    c.read_dict({
        "bridge": {
            "cmd": cmd,
            "channel": "11",
            "owner_channel": owner_channel,
            "owner_author": owner_author,
            "timeout_s": "30",
        },
        "notification": {"mode": "bridge"},
    })
    return c


class TestChannelBridge(unittest.TestCase):
    def test_wake_ok_et_erreur(self):
        recu = {}

        def faux(argv, entree, timeout):
            recu["argv"] = argv
            recu["payload"] = json.loads(entree)
            recu["timeout"] = timeout
            return 0, json.dumps({"ok": True, "detail": "sent"}), ""

        ok, detail = pont.wake(_conf(), "reveil #42 : urgent", lanceur=faux)
        self.assertTrue(ok)
        self.assertEqual(detail, "sent")
        self.assertEqual(recu["argv"], ["/usr/local/bin/my-bridge"])
        self.assertEqual(recu["payload"], {"action": "wake", "text": "reveil #42 : urgent"})
        self.assertEqual(recu["timeout"], 30)

        ok2, err2 = pont.wake(_conf(), "", lanceur=faux)
        self.assertFalse(ok2)
        self.assertIn("empty", err2)

    def test_post_et_ask(self):
        appels = []

        def faux(argv, entree, timeout):
            appels.append(json.loads(entree))
            return 0, json.dumps({"ok": True, "message_id": 901}), ""

        r1 = pont.post(_conf(), "10", "Hello", summary="Short", reply_to=42, lanceur=faux)
        self.assertEqual(r1["message_id"], 901)
        self.assertEqual(appels[0], {
            "action": "post", "channel": "10", "text": "Hello", "summary": "Short", "reply_to": 42,
        })

        r2 = pont.ask(_conf(), "10", "Approve?", options=["Yes", "No"], recommended=1, summary="Vote", to="owner", lanceur=faux)
        self.assertEqual(r2["message_id"], 901)
        self.assertEqual(appels[1], {
            "action": "ask", "channel": "10", "text": "Approve?",
            "options": ["Yes", "No"], "recommended": 1, "summary": "Vote", "to": "owner",
        })

    def test_read_message_et_null(self):
        def faux_ok(argv, entree, timeout):
            self.assertEqual(json.loads(entree), {"action": "read", "channel": "10", "message_id": 55})
            return 0, json.dumps({"ok": True, "message": {
                "id": 55, "channel": "10", "author": "owner@control", "text": "go", "created_at": "2026-12-01T10:00:00Z",
            }}), ""

        msg = pont.read(_conf(), "10", 55, lanceur=faux_ok)
        self.assertEqual(msg["author"], "owner@control")
        self.assertEqual(msg["text"], "go")

        def faux_null(argv, entree, timeout):
            return 0, json.dumps({"ok": True, "message": None}), ""

        self.assertIsNone(pont.read(_conf(), "10", 99, lanceur=faux_null))

    def test_erreurs_protocole_et_config(self):
        with self.assertRaises(ErreurUsage):
            pont.commande_pont(_conf(cmd=""))
        with self.assertRaises(ErreurExterne):
            pont.post(_conf(), "10", "x", lanceur=lambda a, e, t: (1, "", "boom"))
        with self.assertRaises(ErreurExterne):
            pont.post(_conf(), "10", "x", lanceur=lambda a, e, t: (0, "not-json", ""))
        with self.assertRaises(ErreurExterne):
            pont.post(_conf(), "10", "x", lanceur=lambda a, e, t: (0, json.dumps({"ok": False, "error": "denied"}), ""))


class TestParoleLibelleEtRefus(unittest.TestCase):
    def test_libelle_bridge_et_notes(self):
        try:
            i18n.configurer("fr")
            self.assertEqual(paroles.libelle({"canal_fil": 12, "canal_msg": 45, "source": "bridge"}), "fil 12 msg 45")
            i18n.configurer("en")
            self.assertEqual(paroles.libelle({"canal_fil": 12, "canal_msg": 45, "source": "bridge"}), "thread 12 msg 45")
        finally:
            i18n.reinitialiser()
        self.assertEqual(paroles.libelle({"canal_fil": 0, "canal_msg": 7, "source": "notes", "ref_externe": "R9"}), "notes R9")


if __name__ == "__main__":
    unittest.main()
