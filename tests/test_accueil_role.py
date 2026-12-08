"""Test pur du rôle de `visum welcome` : les documents cités le sont par chemin absolu et existent, identiques en fr et en."""
import os
import re
import unittest

from assistant import i18n, services_accueil

DOCS = ("README.md", "AGENTS.md", "ASSISTANT.md")


def chemins(langue):
    i18n.configurer(langue)
    try:
        texte = "\n".join(services_accueil.role("X"))
    finally:
        i18n.reinitialiser()
    return texte, {c for c in re.findall(r"`([^`]+\.md)`", texte)}


class RoleTest(unittest.TestCase):
    def test_chemins_absolus_et_existants(self):
        for langue in ("fr", "en"):
            _, cites = chemins(langue)
            self.assertEqual({os.path.basename(c) for c in cites}, set(DOCS))
            for c in cites:
                self.assertTrue(os.path.isabs(c), c)
                self.assertTrue(os.path.isfile(c), c)

    def test_memes_fichiers_dans_les_deux_langues(self):
        self.assertEqual(chemins("fr")[1], chemins("en")[1])

    def test_pas_de_ce_depot(self):
        self.assertNotIn("ce dépôt", chemins("fr")[0])
        self.assertNotIn("this repository", chemins("en")[0])


if __name__ == "__main__":
    unittest.main()
