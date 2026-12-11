"""The `to_know` block: its order, its cuts, the card, and that a part that fails never stops a command. Pure: no
database, no network."""
import unittest
from types import SimpleNamespace
from unittest import mock

from assistant import cli, erreurs, i18n, services_brief as sb
from assistant.noyau import a_savoir


class TestBlock(unittest.TestCase):
    def tearDown(self):
        i18n.reinitialiser()

    def test_order_and_empty_parts(self):
        bloc = a_savoir.assembler({"utile": {"incertain": True}, "regles": [], "etat": {}, "personnes": [1]}, ["", "cut"])
        self.assertEqual(list(bloc), ["personnes", "utile", "coupes"])
        self.assertEqual(bloc["coupes"], ["cut"])
        self.assertEqual(a_savoir.assembler({}), {})

    def test_cut_says_how_many(self):
        self.assertEqual(a_savoir.couper(range(7), 5), ([0, 1, 2, 3, 4], 2))
        self.assertEqual(a_savoir.couper([1], 5), ([1], 0))

    def test_brief_says_all_about_the_first_person_only(self):
        fiche = {"id": 1, "nom": "Daniel", "fonction": "PM", "consignes": ["ask me first"], "faits_dits": ["x"], "note": "y"}
        self.assertEqual(a_savoir.personnes_en_bref([fiche, fiche]),
                         [fiche, {"id": 1, "nom": "Daniel", "fonction": "PM", "consignes": ["ask me first"]}])

    def test_brief_never_gives_the_same_words_twice(self):
        echange = {"message_id": 4, "auteur": "Daniel", "le": "09:00", "extrait": "hello"}
        sans = {"message_id": 4, "le": "09:00"}
        etat = {"deja_repondu": dict(echange), "dernier_echange": dict(echange), "prochain_rendez_vous": {"id": 4},
                "proposition_ouverte": dict(echange)}
        self.assertEqual(a_savoir.etat_sans_repeter(etat, []), dict(etat, dernier_echange=sans))
        self.assertEqual(a_savoir.etat_sans_repeter(etat, [4])["deja_repondu"], sans)
        self.assertEqual(a_savoir.etat_sans_repeter(etat, [4])["proposition_ouverte"], echange)   # words not sent yet
        self.assertIn("extrait", etat["dernier_echange"])

    def test_a_rule_is_its_number_and_its_text(self):
        r = {"id": 3, "texte": "Ask first", "source": "dit_titulaire", "a_trier": False, "noms": {"personne": ["x"]},
             "fin_le": None}
        self.assertEqual(sb._regle(r), {"id": 3, "texte": "Ask first"})
        self.assertEqual(sb._regle(dict(r, a_trier=True)), {"id": 3, "texte": "Ask first", "a_trier": True})

    def test_author_first(self):
        self.assertEqual(a_savoir.ordre_personnes(3, [1, 3, 1, 2]), [3, 1, 2])
        self.assertEqual(a_savoir.ordre_personnes(9, [1, 2]), [1, 2])

    def test_missing_topic_comes_first_and_names_the_known_ones(self):
        lignes = a_savoir.oublis(True, ["budget", "hiring"], 42, [7], True)
        self.assertEqual(len(lignes), 3)
        self.assertIn("budget, hiring", lignes[0])
        self.assertIn("message qualify 42 --topic", lignes[0])
        self.assertIn("7", lignes[1])
        self.assertIn("--message 42", lignes[2])
        self.assertEqual(a_savoir.oublis(a_lister="not listed"), ["not listed"])
        self.assertEqual(a_savoir.oublis(), [])

    def test_ticket_only_when_the_topic_has_a_tracker(self):
        self.assertFalse(a_savoir.ticket_absent(None, []))
        self.assertTrue(a_savoir.ticket_absent("PROJ", [None, ""]))
        self.assertFalse(a_savoir.ticket_absent("PROJ", [None, "PROJ-1"]))

    def test_card_keeps_the_words(self):
        texte = a_savoir.carte([{"auteur": "Nadia", "quand": "10:00", "texte": "Hello  you,\n\nready?", "pieces": ["a.pdf"]}],
                               "Yes.\n\n- one")
        self.assertIn("> Hello  you,\n>\n> ready?", texte)
        self.assertIn("a.pdf", texte)
        self.assertTrue(texte.endswith("Yes.\n\n- one"))


class TestNeverBlocking(unittest.TestCase):
    def test_a_part_that_fails_is_left_out_with_a_warning(self):
        averti = []
        ctx = SimpleNamespace(avertir=averti.append, maintenant=lambda: "2026-12-10T10:00:00Z")
        casse = mock.Mock(side_effect=RuntimeError("broken"))
        with mock.patch.multiple(sb, _personnes=casse, _regles=casse, _etat=lambda *a: {"x": 1}, _oublis=casse, _utile=casse,
                                 espace_incertain=casse):
            bloc, trace = sb.a_savoir(None, ctx, ("writing",), sb.situation(None, [1]))
        self.assertEqual((bloc, trace), ({"etat": {"x": 1}}, []))
        self.assertEqual(len(averti), 5)
        self.assertIn("people", " ".join(averti))

    def test_the_trace_never_stops_the_command(self):
        averti = []
        ctx = SimpleNamespace(avertir=averti.append)
        with mock.patch.object(sb.depot, "transaction", side_effect=RuntimeError("broken")):
            sb.tracer(None, ctx, [(1, "writing")])
            sb.tracer(None, ctx, [])
        self.assertEqual(len(averti), 1)

    def test_only_a_correction_or_a_refusal_asks_about_the_rules(self):
        ctx = SimpleNamespace(avertir=lambda m: None, maintenant=lambda: "2026-12-10T10:00:00Z")
        self.assertEqual(sb.apres_decision(None, ctx, 1, "valide_tel_quel"), {})
        with mock.patch.object(sb.depot, "tous", return_value=[]), mock.patch.object(sb.services_rule, "charger", return_value=[]):
            sortie = sb.apres_decision(None, ctx, 1, "refuse")
        self.assertEqual(sortie["regles_montrees"], [])
        self.assertIn("rule add", sortie["question"])


class TestSurface(unittest.TestCase):
    def test_brief_parses_and_needs_a_subject(self):
        ns = cli.construire_parseur(cli.charger_commandes()).parse_args(
            ["brief", "--message", "42", "--person", "a", "--person", "b", "--moment", "closing"])
        self.assertEqual((ns.message, ns.personne, ns.moment), ("42", ["a", "b"], ["closing"]))
        with self.assertRaises(erreurs.ErreurUsage):
            sb.cmd_brief(None, {"espace": "x"}, None)


if __name__ == "__main__":
    unittest.main()
