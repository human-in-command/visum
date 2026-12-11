"""`brief --about X`: what counts as saying X, what is shown of it, and the screen. Pure."""
import os
import unittest
from unittest import mock

from assistant import i18n, services_vues
from assistant.noyau import recherche as rch, vues


def parle(**nombres):
    mots = rch.Mots(rch.poids_des_mots(nombres, 7000), entiers=True)
    return lambda texte: mots.part(texte) >= vues.SEUIL_MOTS


class TestSaysIt(unittest.TestCase):
    def test_a_common_word_is_not_enough(self):
        dit = parle(migration=67, zorglub=0)
        self.assertFalse(dit("the migration of the servers"))
        self.assertTrue(dit("the Zorglub migration"))

    def test_the_rare_word_is_enough(self):
        self.assertTrue(parle(acme=54, group=578)("an offer for Acme"))

    def test_whole_words(self):
        dit = parle(serve=292)
        self.assertFalse(dit("the server is down"))
        self.assertTrue(dit("the Servex case"))


class TestHyphen(unittest.TestCase):
    def test_a_name_with_a_hyphen_is_whole(self):
        nom, = rch.noms_composes("the FAR-IT project")
        for texte in ("far-it", "a far it", "farit"):
            self.assertTrue(nom.search(texte))
        for texte in ("it is far", "far italy", "far from it"):
            self.assertIsNone(nom.search(texte))
        self.assertEqual(rch.noms_composes("Acme"), [])


class TestReadable(unittest.TestCase):
    def test_padding_and_entities(self):
        self.assertEqual(rch.nettoyer(rch.lisible("&#8199; &#847; &#8199;Tom &amp; Jerry\u200b")), "Tom & Jerry")
        self.assertEqual(rch.lisible("a & b"), "a & b")
        self.assertIsNone(rch.lisible(None))


class TestKept(unittest.TestCase):
    def test_around_the_word(self):
        dit = lambda t: "Acme" in t
        texte = " ".join(["word"] * 50 + ["Acme"] + ["end"] * 50)
        vu = vues.autour(texte, dit, 20)
        self.assertIn("Acme", vu)
        self.assertTrue(vu.startswith("… ") and vu.endswith(" …"))
        self.assertEqual(vues.autour("Acme is here", dit, 20), "Acme is here")
        self.assertEqual(vues.autour("not here", dit, 20), "not here")

    def test_cut_once(self):
        self.assertEqual(vues.premiers_mots("one two …", 2), "one two …")

    def test_a_name_misspelt(self):
        self.assertEqual(vues.noms_proches("Nadja", ["Nadia", "nadia", "Paul"]), ["nadia"])
        self.assertEqual(vues.noms_proches("Zorglub", ["Nadia", "Paul"]), [])

    def test_the_known_then_the_best_then_the_latest(self):
        self.assertEqual(vues.choisir([9], [1, 2, 3, 4, 5, 6], [6, 5, 1]), ([9, 1, 2, 6, 5], 2))
        self.assertEqual(vues.choisir([], [1, 2]), ([1, 2], 0))

    def test_the_main_conversation(self):
        self.assertEqual(vues.au_coeur([1, 2], [1]), {1, 2})
        self.assertEqual(vues.au_coeur([1, 2, 3], [1, 1, 1, 2, 3]), {1})
        self.assertEqual(vues.au_coeur([1, 2, 3], [], {2}), {2})


class TestScreen(unittest.TestCase):
    def setUp(self):
        self._env = mock.patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"})
        self._env.start()
        i18n.reinitialiser()

    def tearDown(self):
        self._env.stop()
        i18n.reinitialiser()

    def test_a_conversation_to_check(self):
        m = {"id": 12, "auteur": "Nadia", "le": "2026-12-08T10:00+01:00", "extrait": "not this week"}
        lignes = services_vues.texte({"vue": "about", "sujet": "Acme", "consigne": "Found", "discussions": [
            {"conversation": 7, "titre": "Order", "incertain": True, "passage": dict(m, id=3, extrait="Acme"),
             "messages": [m]}]}, None)
        self.assertEqual(lignes, ["Found", "── Conversations", "   Order · says it, to check · conversation 7",
                                  "     says it: #3 Nadia, 08/12 10:00 : Acme", "     #12 Nadia, 08/12 10:00 : not this week"])


if __name__ == "__main__":
    unittest.main()
