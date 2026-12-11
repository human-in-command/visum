"""A follow-up declared on a settled message: a complete gesture, due from the morning of its day. Pure: no database."""
import unittest
from unittest import mock

from assistant import services_suite as su
from assistant.erreurs import ErreurUsage


class TestFollowUp(unittest.TestCase):
    def test_the_gesture_is_complete(self):
        su.controler("clos", "2026-12-14", "call back", None)
        su.controler("a_repondre", "2026-12-14", None, None)      # a message that waits: the retry that exists
        su.controler("clos", "2026-12-15", None, "8")             # only the date moves
        su.controler("clos", "aucune", None, "8")
        su.controler("clos", None, None, None)
        for args in (("clos", "aucune", "call back", None),
                     ("clos", "2026-12-14", None, None), ("envoye", "2026-12-14", None, None)):
            with self.assertRaises(ErreurUsage):
                su.controler(*args)

    def test_without_a_date_the_next_weekly_review(self):
        maintenant, revue = "2026-12-09T10:00:00Z", lambda le: "after " + le[:10]
        with mock.patch.object(su.lecture, "prochaine_revue", side_effect=revue):
            self.assertEqual(su.date_par_defaut(None, "call back", None, maintenant), "after 2026-12-10")     # never today
            self.assertIsNone(su.date_par_defaut(None, None, None, maintenant))
            self.assertIsNone(su.date_par_defaut("2026-12-14", "call back", None, maintenant))
            self.assertIsNone(su.date_par_defaut("aucune", "call back", None, maintenant))
            self.assertIsNone(su.date_par_defaut(None, "call back", "2026-12-14T08:00:00Z", maintenant))

    def test_due_from_the_morning_of_its_day(self):
        lignes = [{"id": 1, "echeance_relance": "2026-12-10T08:00:00Z"}, {"id": 2, "echeance_relance": "2026-12-11T11:00:00Z"},
                  {"id": 3, "echeance_relance": "2026-12-12T11:00:00Z"}]
        self.assertEqual([x["id"] for x in su.dues(lignes, "2026-12-11T10:00:00Z")], [1, 2])


if __name__ == "__main__":
    unittest.main()
