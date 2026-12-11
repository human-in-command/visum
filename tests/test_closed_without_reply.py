"""Messages closed while nobody answered: one line per conversation, and the coded reason that puts it out of sight.
Pure: no database."""
import unittest

from assistant import services_etat as se, services_sans_reponse as sr
from assistant.erreurs import ErreurUsage
from unittest import mock


def ligne(i, canal, jour):
    return {"id": i, "canal_id": canal, "recu_le": "2026-12-%02dT10:00:00Z" % jour}


class TestClosedWithoutReply(unittest.TestCase):
    def test_one_line_per_conversation_the_latest(self):
        lignes = [ligne(1, 5, 1), ligne(2, 6, 2), ligne(3, 5, 3)]
        self.assertEqual([x["id"] for x in sr.un_par_discussion(lignes)], [2, 3])
        self.assertEqual(sr.un_par_discussion([]), [])

    def test_the_reason_stays_recognisable(self):
        self.assertEqual(sr.raison(), sr.RAISON)
        self.assertEqual(sr.raison("  "), sr.RAISON)
        self.assertEqual(sr.raison("seen on the phone"), sr.RAISON + ": seen on the phone")

    def test_no_reply_never_goes_with_another_status(self):
        with mock.patch.object(se, "_message", return_value={"id": 1}):
            with self.assertRaises(ErreurUsage):
                se.message_qualifier(None, {"id": 1, "sans_reponse": True, "statut": "a_repondre"}, None)


if __name__ == "__main__":
    unittest.main()
