"""The CLI command inventory (``tools/parity/inventory.py``): pure logic, no server, no database.

Verifies that every Python-declared command is classified (native to Go vs delegated to Python,
covered by a parity scenario or not) and that the readable report renders its totals and the list
of Go native commands without a scenario.
"""
import io
import sys
import unittest
from pathlib import Path

RACINE = Path(__file__).resolve().parent.parent
if str(RACINE / "tools") not in sys.path:
    sys.path.insert(0, str(RACINE / "tools"))

from assistant import cli  # noqa: E402
from parity import inventory  # noqa: E402


def _entry(inventory_, nom_fr):
    for c in inventory_:
        if c["nom_fr"] == nom_fr:
            return c
    return None


class TestInventory(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.data = inventory.build_inventory()

    def test_every_declared_command_is_classified(self):
        self.assertEqual(len(self.data), len(cli.charger_commandes()))
        for c in self.data:
            self.assertIn("nom_fr", c)
            self.assertIn("nom_en", c)
            self.assertIn("mots", c)
            self.assertIn("objet", c)
            self.assertIn("go_native", c)
            self.assertIn("covered", c)
            self.assertIn("scenario_enabled", c)
            self.assertIn("scenario_disabled", c)
            self.assertTrue(c["nom_en"])
            self.assertEqual(c["objet"], c["mots"][0])
            # nativity is a boolean: native or delegated, never both / never neither.
            self.assertIsInstance(c["go_native"], bool)

    def test_go_native_requires_a_native_object(self):
        native_objects = inventory.go_native_objects()
        for c in self.data:
            if c["go_native"]:
                self.assertIn(c["objet"], native_objects, c["nom_en"])

    def test_delegated_verbs_inside_native_objects(self):
        self.assertEqual(inventory.DELEGATED_COMMANDS, set())
        self.assertEqual(inventory.PARTLY_NATIVE_COMMANDS, set())

        c = _entry(self.data, "mail creer")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "mail create")
        self.assertTrue(c["objet"] in inventory.go_native_objects(), c["nom_en"])
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "agenda creer")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "agenda create")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "agenda lister")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "agenda list")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "reveil rythme lister")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "wakeup pace list")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "reveil rythme poser")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "wakeup pace set")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "note lister")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "note list")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "note ajouter")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "note add")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "note retirer")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "note remove")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "journal lister")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "log list")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "journal ajouter")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "log add")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "lien chercher")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "link search")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "message confirmer")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "message confirm")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "message emetteur")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "message sender")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "message emetteur-reprendre")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "message sender-backfill")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "message rafale-reprendre")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "message backfill-bursts")
        self.assertTrue(c["go_native"], c["nom_en"])

        c = _entry(self.data, "lecture vus")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "reading seen")
        self.assertTrue(c["go_native"], c["nom_en"])

    def test_known_native_objects_are_native(self):
        native_objects = inventory.go_native_objects()
        for objet in ("setting", "demo", "state", "wakeup", "welcome", "person", "backup",
                      "connection", "report", "routing", "repo", "collect", "watch", "attachment", "propose"):
            self.assertIn(objet, native_objects, objet)

    def test_known_delegated_objects_are_not_native(self):
        native_objects = inventory.go_native_objects()
        for objet in ("journal",):
            self.assertNotIn(objet, native_objects, objet)

    def test_react_is_native(self):
        self.assertIn("react", inventory.go_native_objects())
        c = _entry(self.data, "reagir")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "react")
        self.assertTrue(c["go_native"], c["nom_en"])
        self.assertNotIn(("react",), inventory.PARTLY_NATIVE_COMMANDS)
        self.assertNotIn(("react",), inventory.DELEGATED_COMMANDS)

    def test_send_is_native(self):
        self.assertIn("send", inventory.go_native_objects())
        c = _entry(self.data, "envoyer")
        self.assertIsNotNone(c)
        self.assertTrue(c["go_native"], c["nom_en"])
        self.assertNotIn(("send",), inventory.DELEGATED_COMMANDS)
        self.assertNotIn(("send",), inventory.PARTLY_NATIVE_COMMANDS)

    def test_person_inventory_is_native_and_covered(self):
        c = _entry(self.data, "personne inventaire")
        self.assertIsNotNone(c)
        self.assertTrue(c["go_native"])
        self.assertTrue(c["covered"])
        self.assertTrue(c["scenario_enabled"])

    def test_mail_writes_are_native_and_covered(self):
        for nom_fr in ("mail creer", "mail repondre", "mail transferer"):
            c = _entry(self.data, nom_fr)
            self.assertIsNotNone(c, nom_fr)
            self.assertTrue(c["go_native"], c["nom_en"])
            self.assertTrue(c["covered"], c["nom_en"])
            self.assertTrue(c["scenario_enabled"], c["nom_en"])

    def test_every_command_is_covered_by_an_enabled_scenario(self):
        c = _entry(self.data, "proposition abandonner")
        self.assertIsNotNone(c)
        self.assertEqual(c["nom_en"], "proposal drop")
        self.assertTrue(c["go_native"])
        self.assertTrue(c["covered"])
        self.assertTrue(c["scenario_enabled"])
        uncovered = [entry["nom_en"] for entry in self.data if not entry["scenario_enabled"]]
        self.assertEqual(uncovered, [], "CLI commands without an enabled parity scenario")

    def test_delegated_commands_have_no_enabled_scenario(self):
        for c in self.data:
            if not c["go_native"] and c["mots"] not in inventory.PARTLY_NATIVE_COMMANDS:
                self.assertFalse(c["scenario_enabled"], c["nom_en"])

    def test_partly_native_commands_are_delegated_with_an_enabled_scenario(self):
        for mots in inventory.PARTLY_NATIVE_COMMANDS:
            self.assertIn(mots, inventory.DELEGATED_COMMANDS)
            c = next(c for c in self.data if c["mots"] == mots)
            self.assertTrue(c["scenario_enabled"], c["nom_en"])

    def test_every_go_native_command_has_an_enabled_scenario(self):
        missing = [c["nom_en"] for c in self.data if c["go_native"] and not c["scenario_enabled"]]
        self.assertEqual(missing, [], "Go native commands without an enabled parity scenario")

    def test_report_renders_totals_and_native_without_section(self):
        out = io.StringIO()
        inventory.main(out=out)
        text = out.getvalue()
        self.assertIn("Totals", text)
        self.assertIn("commands declared in Python: %d" % len(self.data), text)
        self.assertIn("served natively by Go:", text)
        self.assertIn("delegated to Python:", text)
        self.assertIn("Go native commands without a scenario", text)

    def test_report_never_fails_on_missing_coverage(self):
        # Report only: the entry point returns 0 even when many commands lack a scenario.
        self.assertEqual(inventory.main(out=io.StringIO()), 0)


if __name__ == "__main__":
    unittest.main()
