"""The help catalogue (cmd/visum/help_texts.json) stays in step with the argparse parser.

Pure: the catalogue is rebuilt in memory from assistant/cli.py (no database, no server, no file
written) and compared to the committed JSON, which is what the Go binary embeds. A parser change
without regenerating the catalogue fails here: run ``python3 tools/help_catalogue.py``.
"""
import importlib.util
import json
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CHEMIN = ROOT / "tools" / "help_catalogue.py"
_spec = importlib.util.spec_from_file_location("help_catalogue", CHEMIN)
hc = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(hc)
from assistant import i18n  # noqa: E402  (after the sys.path setup above)


class TestCatalogueDAide(unittest.TestCase):
    def test_le_catalogue_est_a_jour(self):
        attendu = hc.build()[0]
        ecrit = json.loads((ROOT / "cmd" / "visum" / "help_texts.json").read_text(encoding="utf-8"))
        self.assertEqual(ecrit, attendu,
                         "cmd/visum/help_texts.json is stale: run python3 tools/help_catalogue.py")

    def test_chaque_cle_existe_dans_les_deux_langues(self):
        catalogue = hc.build()[0]
        en = i18n.catalogue("en")
        fr = i18n.catalogue("fr")

        def cles(noeud):
            if isinstance(noeud, dict):
                if "key" in noeud:
                    yield noeud["key"]
                for valeur in noeud.values():
                    yield from cles(valeur)
            elif isinstance(noeud, list):
                for valeur in noeud:
                    yield from cles(valeur)

        manquantes = {c for c in cles(catalogue) if c not in en or c not in fr}
        self.assertEqual(manquantes, set(),
                         "keys absent from a locale (en or fr): %s" % sorted(manquantes)[:5])

    def test_chaque_commande_possede_une_entree(self):
        catalogue = hc.build()[0]
        self.assertGreater(len(catalogue["commands"]), 0)
        for cle, entree in catalogue["commands"].items():
            self.assertIn("kind", entree, cle)
            self.assertIn(entree["kind"], ("leaf", "group"), cle)
            if entree["kind"] == "group":
                self.assertTrue(entree["verbs"], f"group without verbs: {cle}")


if __name__ == "__main__":
    unittest.main()
