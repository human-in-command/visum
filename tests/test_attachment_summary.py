"""When the agent is invited to say what an attachment holds. Pure."""
import unittest

from assistant import cli, services_etat, services_memoire
from assistant.noyau import recherche as rch


class TestInvitation(unittest.TestCase):
    FICHIER = {"id": 12, "genre": "fichier", "lue_paris": None}
    IMAGE = {"id": 13, "genre": "image", "lue_paris": None}

    def invite(self, *pieces, mail=True, **kw):
        return services_etat.a_resumer(list(pieces), mail, **kw).get("a_resumer")

    def test_a_file_without_a_summary(self):
        self.assertIn("note add attachment:12", self.invite(self.FICHIER))
        self.assertIsNone(self.invite(dict(self.FICHIER, resume_agent="The contract")))
        self.assertIsNone(self.invite())

    def test_an_image_of_a_mail_counts_once_read(self):
        self.assertIsNone(self.invite(self.IMAGE))
        self.assertIn("attachment:13", self.invite(dict(self.IMAGE, lue_paris="07/12 10:00")))
        self.assertIn("attachment:13", self.invite(self.IMAGE, lue=True))
        self.assertIn("attachment:13", self.invite(self.IMAGE, mail=False))

    def test_one_sentence_for_several(self):
        self.assertIn("12, 14", self.invite(self.FICHIER, self.IMAGE, dict(self.FICHIER, id=14)))


class TestNote(unittest.TestCase):
    def test_the_english_name_of_what_it_is_on(self):
        for public, table in (("attachment", "piece"), ("person", "personne"), ("message", "message")):
            interne = cli.convertir_libre(cli.FORMES_LIBRES["sur"], public + ":12")
            self.assertEqual(services_memoire.parse_portee(interne), (table, 12))
            self.assertEqual(services_memoire.nom_portee(table, 12), public + ":12")

    def test_the_name_of_the_attachment_is_searched_too(self):
        doc = rch.doc_note({"id": 1, "texte": "The contract for the new office", "piece": "contract.pdf"})
        self.assertIn("contract.pdf", doc["texte"])
        self.assertEqual(doc["titre"], "contract.pdf")


if __name__ == "__main__":
    unittest.main()
