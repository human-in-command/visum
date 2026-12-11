"""Groups: who really changes, and when the owner's approval is needed. Pure: no database, no network."""
import unittest

from assistant import services_groupe as sg

MANDATE = {"mandat_id": 3, "titre": "Budget", "etat": "actif", "envoi": "auto"}


class TestGroup(unittest.TestCase):
    def test_only_real_changes(self):
        self.assertEqual(sg.a_changer([1, 2], [2, 3, 3]), [3])
        self.assertEqual(sg.a_changer([1, 2], [2, 3, 2], retirer=True), [2])
        self.assertEqual(sg.a_changer([], [1, 1]), [1])

    def test_a_group_in_use_needs_the_owner(self):
        self.assertTrue(sg.exige_parole([5], [MANDATE]))
        self.assertTrue(sg.exige_parole([5], [dict(MANDATE, etat="propose")]))
        self.assertTrue(sg.exige_parole([5], [{"mandat_id": None, "envoi": "jamais"}]))    # leaving it opens what it closed
        self.assertFalse(sg.exige_parole([5], []))
        self.assertFalse(sg.exige_parole([], [MANDATE]))                                   # nothing changes


if __name__ == "__main__":
    unittest.main()
