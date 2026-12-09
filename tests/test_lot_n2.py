"""Tests purs du lot N2 : résolution floue d'une personne, bornes du point."""
import unittest

from assistant import services_memoire as mem
from assistant.noyau import temps


def setUpModule():      # ces cas sont écrits pour Paris, quel que soit le fuseau du poste
    temps.configurer("Europe/Paris")


def tearDownModule():
    temps.configurer(None)


class TestResolutionPersonne(unittest.TestCase):
    d = staticmethod(mem.decider_resolution)

    def test_unique(self):
        self.assertEqual(self.d([(1, 0.85), (2, 0.5)]), ("unique", 1))

    def test_ambigu_trie_par_score(self):
        self.assertEqual(self.d([(1, 0.8), (2, 1.0), (3, 0.3)]), ("ambigu", [2, 1]))

    def test_aucun(self):
        self.assertEqual(self.d([(1, 0.79), (2, 0.1)]), ("aucun", []))
        self.assertEqual(self.d([]), ("aucun", []))

    def test_seuil_inclus(self):
        self.assertEqual(self.d([(4, 0.8)]), ("unique", 4))


class TestProximiteCleCourte(unittest.TestCase):
    def test_une_lettre_phonetique_ne_colle_pas(self):
        from assistant.noyau import noms
        self.assertLess(noms.proximite("zzzz", "DEL MONTE Rosa"), 0.8)
        self.assertGreaterEqual(noms.proximite("Ferrere", "Ferrère"), 0.8)


class TestBornePoint(unittest.TestCase):
    def test_curseur_prime(self):
        self.assertEqual(temps.borne_depuis_point("2026-10-16T06:00:00Z", "2026-10-16T11:30:00Z"), "2026-10-16T06:00:00Z")

    def test_premier_point_veille_minuit_paris(self):
        # 16/10 13h30 Paris (UTC+2) -> veille 15/10 00:00 Paris = 14/10 22:00 UTC
        self.assertEqual(temps.borne_depuis_point(None, "2026-10-16T11:30:00Z"), "2026-10-14T22:00:00Z")

    def test_premier_point_base_recente(self):
        self.assertEqual(temps.borne_depuis_point(None, "2026-10-16T11:30:00Z", "2026-10-15T12:00:00Z"),
                         "2026-10-15T12:00:00Z")
        self.assertEqual(temps.borne_depuis_point(None, "2026-10-16T11:30:00Z", "2025-01-01T00:00:00Z"),
                         "2026-10-14T22:00:00Z")

    def test_point_courant(self):
        self.assertEqual(temps.point_courant("2026-10-16T05:00:00Z"), "8h")    # 7h Paris : rien de sonné -> 8h
        self.assertEqual(temps.point_courant("2026-10-16T06:10:00Z"), "8h")
        self.assertEqual(temps.point_courant("2026-10-16T11:30:00Z"), "13h")
        self.assertEqual(temps.point_courant("2026-10-16T18:00:00Z"), "17h")   # 20h Paris


if __name__ == "__main__":
    unittest.main()
