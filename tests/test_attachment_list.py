"""Attachments of an old mail: noted without being listed, then listed on demand. Pure."""
import os
import unittest
import unittest.mock

from assistant import cli, collecte, i18n, services_envoi, services_etat
from assistant.connecteurs.m365 import analyse
from assistant.noyau import mail


class TestNotListed(unittest.TestCase):
    def test_a_mail_with_attachments_and_none_known(self):
        self.assertTrue(mail.pieces_a_lister(1, []))
        self.assertTrue(mail.pieces_a_lister(1, None))
        self.assertFalse(mail.pieces_a_lister(1, [{"id": 3}]))
        self.assertFalse(mail.pieces_a_lister(0, []))

    def test_the_history_backfill_notes_without_listing(self):
        m = analyse.analyser_mail({"id": "m1", "hasAttachments": True, "body": {"contentType": "text", "content": "x"}})
        self.assertTrue(mail.pieces_a_lister(m["a_pieces"], m["pieces"]))

    def test_not_listed_still_counts_as_unread_before_a_reply(self):
        self.assertEqual(services_envoi.nb_pieces_non_lues(1, []), 1)

    def test_the_sentence_gives_the_command(self):
        for lang in ("en", "fr"):
            with unittest.mock.patch.dict(os.environ, {"VISUM_LANG": lang}):
                i18n.reinitialiser()
                self.assertIn("visum attachment list 42",
                              i18n.m("msg.services_memoire.attachments_not_listed", id=42, prog="visum"))
        i18n.reinitialiser()


class TestRecorded(unittest.TestCase):
    A, B = {"id": "a", "nom": "plan.pdf"}, {"id": "b", "nom": "plan.pdf"}

    def ids(self, lignes, fraiches):
        return [pid for _, pid in collecte.apparier_pieces(lignes, fraiches)]

    def test_nothing_known_everything_is_new(self):
        self.assertEqual(self.ids([], [self.A, self.B]), [None, None])

    def test_the_same_listing_twice_adds_nothing(self):
        lignes = [{"id": 1, "ref_piece": "a", "nom": "plan.pdf"}, {"id": 2, "ref_piece": "b", "nom": "plan.pdf"}]
        self.assertEqual(self.ids(lignes, [self.A, self.B]), [1, 2])
        self.assertEqual(self.ids(lignes, [self.B, self.A]), [2, 1])

    def test_a_new_file_never_takes_the_row_of_a_known_one(self):
        self.assertEqual(self.ids([{"id": 1, "ref_piece": "a", "nom": "plan.pdf"}], [self.B, self.A]), [None, 1])

    def test_a_moved_mail_is_paired_by_name(self):
        lignes = [{"id": 1, "ref_piece": "old1", "nom": "plan.pdf"}, {"id": 2, "ref_piece": "old2", "nom": "plan.pdf"}]
        self.assertEqual(self.ids(lignes, [self.A, self.B]), [1, 2])


class TestCommand(unittest.TestCase):
    def test_the_command_is_there(self):
        ns = cli.construire_parseur(cli.charger_commandes()).parse_args(["attachment", "list", "42"])
        self.assertEqual((ns._nom, ns.id), ("piece lister", "42"))
        self.assertIs(cli.charger_commandes()["piece lister"]["fn"], services_etat.piece_lister)


if __name__ == "__main__":
    unittest.main()
