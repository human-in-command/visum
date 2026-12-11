"""A text cut into passages, each with its vector, and the best one speaking for its object. Pure: no database, no model."""
import unittest

from assistant import services_recherche as sr
from assistant.noyau import passages, recherche as rch


class TestCut(unittest.TestCase):
    def test_paragraphs_lists_and_sentences(self):
        a, b = "The first paragraph says one thing, at a fair length for a paragraph.", "The second one says another thing, also at a fair length for a paragraph."
        self.assertEqual(passages.decouper(a + "\n\n" + b), [a, b])
        self.assertEqual(passages.decouper(a + "\n- " + b + " Twice.\n2. " + b), [a, "- " + b + " Twice.", "2. " + b])
        phrase = "A sentence of some length that goes on and on until its end. "
        xs = passages.decouper(phrase * 20)
        self.assertGreater(len(xs), 2)
        self.assertTrue(all(x.endswith(".") and len(x) <= passages.TAILLE for x in xs))

    def test_nothing_is_lost_and_nothing_is_too_long(self):
        for texte in ("word " * 5000, "x" * 2000, "One.\n\nTwo.\n\nThree.", "Hello,\n\n" + "y z " * 300):
            xs = passages.decouper(texte)
            self.assertEqual("".join("".join(xs).split()), "".join(texte.split()))
            self.assertTrue(all(len(x) <= passages.TAILLE for x in xs))

    def test_short_pieces_join_their_neighbour(self):
        self.assertEqual(passages.decouper("Hello,\n\nThanks.\n\nBye"), ["Hello, Thanks. Bye"])
        self.assertEqual(passages.decouper(None), [])


class TestDocument(unittest.TestCase):
    LONG = "First paragraph, long enough to stand alone when it is read.\n\nSecond paragraph, long enough to stand alone as well, surely."

    def test_a_short_text_has_no_passage(self):
        self.assertEqual(rch.passages_de(rch.doc_message({"id": 1, "objet": None, "corps_texte": "See you tomorrow."})), [])
        self.assertEqual(rch.passages_de(rch.doc_evenement({"id": 1, "sujet": "Steering committee"})), [])

    def test_the_whole_text_and_its_title(self):
        d = rch.doc_message({"id": 1, "objet": "Budget", "corps_texte": self.LONG + "\n\n" + "filler words " * 400 + "\n\nThe very end of the mail, which counts too."})
        ps = rch.passages_de(d)
        self.assertIn("The very end of the mail, which counts too.", ps[-1])
        self.assertEqual(rch.texte_passage(d, ps[0])[:8], "Budget. ")
        self.assertLessEqual(len(d["texte"]), rch.MAX_CHARS)

    def test_the_source_changes_with_the_text_beyond_the_head(self):
        fiche = lambda fin: rch.doc_note({"id": 1, "texte": "filler " * 400 + fin})
        self.assertEqual(fiche("a")["hash"], fiche("b")["hash"])
        self.assertNotEqual(fiche("a")["source"], fiche("b")["source"])


class TestBest(unittest.TestCase):
    def test_the_best_passage_speaks_for_its_object(self):
        v = lambda *x: rch.vers_octets(rch.normaliser(x))
        q = rch.normaliser([1.0, 0.0])
        scores, rangs = rch.meilleurs(q, [("a", None, v(0, 1)), ("a", 0, v(1, 1)), ("a", 1, v(1, 0)), ("b", None, v(1, 0.1))])
        self.assertAlmostEqual(scores["a"], 1.0, places=5)
        self.assertEqual(rangs, {"a": 1})
        self.assertEqual([c for _, c in rch.ordonner(scores, 2)], ["a", "b"])
        self.assertEqual([c for _, c in rch.ordonner(scores, 1, lambda c: 0.5 if c == "a" else 1.0)], ["b"])


class TestSecrets(unittest.TestCase):
    def test_a_label_ending_the_passage_before_still_hides_the_value(self):
        texte = ("Here is what you need to sign in to the tool, as agreed this morning, password:\n\n"
                 "Tr0ub4dor then open the page and choose the second entry of the menu, please.")
        doc = rch.doc_note({"id": 1, "texte": texte})
        self.assertEqual(len(rch.passages_de(doc)), 2)
        vu = sr._extrait_passage(None, ("note", 1), 1, {("note", 1): doc})
        self.assertNotIn("Tr0ub4dor", vu)
        self.assertIn("open the page", vu)
        self.assertNotIn("sign in", vu)


if __name__ == "__main__":
    unittest.main()
