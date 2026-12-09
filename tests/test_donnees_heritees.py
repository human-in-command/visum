"""Data written under an older name: the project column of `sujet` (renamed by migration 33) and the link systems.

Pure: no database.
"""
import unittest

from assistant import services_memoire as sm
from assistant.noyau import schema
from assistant.erreurs import ErreurUsage


class TestColonneProjet(unittest.TestCase):
    """Migration 33: the code reads `projet_tracker` only; an older `projet_*` name is renamed once."""

    def test_colonne_a_renommer(self):
        f = schema.colonne_projet_a_renommer
        self.assertIsNone(f(["id", "slug", "projet_tracker"]))
        self.assertIsNone(f(["id", "projet_ancien", "projet_tracker"]))
        self.assertIsNone(f(["id", "slug"]))
        self.assertEqual(f(["id", "slug", "projet_ancien", "mots_cles"]), "projet_ancien")

    def test_le_code_ne_lit_plus_que_projet_tracker(self):
        self.assertFalse(hasattr(sm, "_colonne_projet"))


class TestSystemesDeLien(unittest.TestCase):
    def test_systeme_connu_accepte(self):
        self.assertEqual(sm.exiger_systeme_lien("tracker"), "tracker")
        self.assertEqual(sm.exiger_systeme_lien("bridge"), "bridge")

    def test_systeme_ancien_ou_inconnu_refuse(self):
        for systeme in ("ancien-suivi", "jamais-vu", ""):
            with self.assertRaises(ErreurUsage):
                sm.exiger_systeme_lien(systeme)


if __name__ == "__main__":
    unittest.main()
