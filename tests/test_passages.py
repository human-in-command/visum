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
        sens = rch.cosinus(q, [("a", None, v(0, 1)), ("a", 0, v(1, 1)), ("a", 1, v(1, 0)), ("b", None, v(1, 0.1))])
        self.assertEqual(list(sens["a"]), [None, 0, 1])
        self.assertAlmostEqual(sens["a"][1], 1.0, places=5)
        note, rang = rch.noter(sens["a"], {}, rch.Mots({}), (0.0, 1.0))
        self.assertAlmostEqual(note, 1.0, places=5)
        self.assertEqual(rang, 1)
        scores = {c: max(x.values()) for c, x in sens.items()}
        self.assertEqual([c for _, c in rch.ordonner(scores, 2)], ["a", "b"])
        self.assertEqual([c for _, c in rch.ordonner(scores, 1, lambda c: 0.5 if c == "a" else 1.0)], ["b"])


class TestOrder(unittest.TestCase):
    MOTS = rch.Mots(rch.poids_des_mots({"atelier": 400, "quebec": 3, "venir": 900}, 7000))

    def test_a_rare_word_weighs_more_than_an_ordinary_one(self):
        self.assertGreater(self.MOTS.part("the Quebec office"), self.MOTS.part("je vais venir aux ateliers"))
        self.assertEqual(self.MOTS.part("nothing here"), 0.0)
        self.assertAlmostEqual(self.MOTS.part("venir à Québec, des ateliers"), 1.0)
        self.assertEqual(rch.Mots({}).part("anything"), 0.0)

    def test_an_excellent_passage_without_a_common_word_comes_first(self):
        echelle = rch.echelle([0.80, 0.81, 0.815, 0.82, 0.825, 0.83, 0.88])       # the band a small model keeps to
        excellent, _ = rch.noter({0: 0.88}, {0: "no word of the question"}, self.MOTS, echelle)
        for cosinus, texte in ((0.82, "je vais venir aux ateliers"), (0.83, "venir"), (0.80, "Quebec")):
            self.assertGreater(excellent, rch.noter({0: cosinus}, {0: texte}, self.MOTS, echelle)[0])

    def test_words_of_one_passage_not_of_the_whole_text(self):
        textes = {None: "Québec venir atelier", 0: "venir", 1: "Québec"}
        note, rang = rch.noter({None: 0.8, 0: 0.8, 1: 0.8}, textes, self.MOTS, (0.8, 0.9))
        self.assertEqual(rang, 1)
        self.assertLess(note, rch.POIDS_MOTS)
        self.assertAlmostEqual(rch.noter({None: 0.8}, {None: textes[None]}, self.MOTS, (0.8, 0.9))[0], rch.POIDS_MOTS)

    def test_without_the_model_the_words_answer_alone(self):
        self.assertGreater(rch.noter({}, {None: "Québec"}, self.MOTS, rch.echelle([]))[0], 0)

    def test_useful_words(self):
        self.assertEqual(rch.mots_utiles("Venir à Québec faire des ateliers"), ["venir", "quebec", "atelier"])
        self.assertEqual(rch.mots_utiles("un RFI pour le CE, en 24 ou 2026, de ma tante"), ["rfi", "ce", "24", "2026", "tante"])
        self.assertEqual(rch.requete_lexicale(["quebec", "ce"]), '"quebec"* OR "ce"')
        self.assertEqual(rch.mots_utiles("le un de"), [])


class TestBanner(unittest.TestCase):
    def test_only_between_its_own_marks(self):
        m = {"id": 1, "objet": "Order", "corps_texte": "Hello\nAbcdefBannerStart\nBe careful\nAbcdefBannerEnd\nthe order is ready"}
        doc = rch.doc_message(m)
        self.assertNotIn("careful", doc["texte"] + doc["corps"])
        self.assertIn("the order is ready", doc["corps"])
        for t in ("Be careful with links", "AbcdefBannerStart be careful", "AbcdefBannerStart x GhijklBannerEnd", None, ""):
            self.assertEqual(rch.sans_bandeau(t), t)


class TestVersions(unittest.TestCase):
    @staticmethod
    def gardees(*xs):
        return [x["id"] for x in rch.dernieres_versions(
            [dict(id=i, canal_id=canal, message_id=message, texte=texte, envoyee=envoyee)
             for i, (canal, message, texte, envoyee) in enumerate(xs, 1)])]

    def test_the_last_answer_to_a_message(self):
        self.assertEqual(self.gardees((1, 7, "yes", 0), (1, 7, "no, another day", 0), (1, 8, "yes", 0)), [2, 3])

    def test_the_one_sent_then_a_new_text(self):
        self.assertEqual(self.gardees((1, 7, "a", 0), (1, 7, "b", 1), (1, 7, "c", 0), (1, 7, "d", 0)), [2, 4])

    def test_alike_texts_of_one_conversation(self):
        a, b = "the meeting is moved to Monday morning", "the meeting is moved to Tuesday morning"
        self.assertEqual(self.gardees((1, None, a, 0), (1, None, b, 0), (2, None, b, 0), (1, None, "thanks", 0)), [2, 3, 4])


class TestSecrets(unittest.TestCase):
    def test_a_label_ending_the_passage_before_still_hides_the_value(self):
        texte = ("Here is what you need to sign in to the tool, as agreed this morning, password:\n\n"
                 "Tr0ub4dor then open the page and choose the second entry of the menu, please.")
        doc = rch.doc_note({"id": 1, "texte": texte})
        self.assertEqual(len(rch.passages_de(doc)), 2)
        vu = sr._extrait_passage(doc, 1)
        self.assertNotIn("Tr0ub4dor", vu)
        self.assertIn("open the page", vu)
        self.assertNotIn("sign in", vu)


if __name__ == "__main__":
    unittest.main()
