"""Pure unit tests for the one-line version history marker (`assistant/noyau/versions.py`).

No database, no network, no files: tests chain -> marker formatting, truncation,
`remplace_id` walking, inverted lesson links (with merges counting as one step),
style summaries, and JSON key translation (`historique` -> `history`).
"""
import unittest

from assistant import sortie
from assistant.noyau import versions


class TestMarqueur(unittest.TestCase):
    def test_absent_below_three_versions(self):
        self.assertIsNone(versions.marqueur([]))
        self.assertIsNone(versions.marqueur(["high"]))
        self.assertIsNone(versions.marqueur(["high", "medium"]))

    def test_three_versions_builds_one_line_marker(self):
        self.assertEqual(
            versions.marqueur(["high", "medium", "to_qualify"]),
            "v3 (n-1: medium, n-2: to_qualify)",
        )

    def test_more_than_three_versions_shows_total_and_last_two(self):
        self.assertEqual(
            versions.marqueur(["v5", "v4", "v3", "v2", "v1"]),
            "v5 (n-1: v4, n-2: v3)",
        )

    def test_truncates_previous_values_around_50_chars(self):
        exact = "a" * 50
        too_long = "b" * 80
        res = versions.marqueur(["current", exact, too_long])
        self.assertEqual(res, "v3 (n-1: %s, n-2: %s…)" % (exact, "b" * 49))
        self.assertEqual(len(versions.tronquer(too_long)), 50)

    def test_collapses_newlines_and_whitespace_to_single_line(self):
        res = versions.marqueur(["current", "line one\n\tline   two", "first\r\nsecond"])
        self.assertNotIn("\n", res)
        self.assertNotIn("\r", res)
        self.assertEqual(res, "v3 (n-1: line one line two, n-2: first second)")

    def test_empty_or_none_previous_values(self):
        self.assertEqual(versions.marqueur(["current", "", None]), "v3 (n-1: -, n-2: -)")

    def test_merged_step_counts_as_one_step(self):
        self.assertIsNone(versions.marqueur(["merged", ["old A", "old B"]]))
        self.assertEqual(
            versions.marqueur(["merged", ["old A", "old B"], "oldest"]),
            "v3 (n-1: old A + old B, n-2: oldest)",
        )


class TestChaineRemplace(unittest.TestCase):
    def test_walks_remplace_id_from_current_to_oldest(self):
        rows = {
            1: {"id": 1, "valeur": "Analyst", "remplace_id": None},
            2: {"id": 2, "valeur": "Lead", "remplace_id": 1},
            3: {"id": 3, "valeur": "Director", "remplace_id": 2},
        }
        chaine = versions.chaine_remplace(3, rows, lambda r: r["valeur"])
        self.assertEqual(chaine, ["Director", "Lead", "Analyst"])
        self.assertEqual(versions.marqueur(chaine), "v3 (n-1: Lead, n-2: Analyst)")

    def test_two_versions_yield_no_marker(self):
        rows = {
            1: {"id": 1, "valeur": "Analyst", "remplace_id": None},
            2: {"id": 2, "valeur": "Lead", "remplace_id": 1},
        }
        self.assertIsNone(versions.marqueur(versions.chaine_remplace(2, rows, lambda r: r["valeur"])))

    def test_guards_against_cycle_and_missing_target(self):
        cycle = {
            1: {"id": 1, "valeur": "A", "remplace_id": 2},
            2: {"id": 2, "valeur": "B", "remplace_id": 1},
        }
        self.assertEqual(versions.chaine_remplace(1, cycle, lambda r: r["valeur"]), ["A", "B"])

        broken = {3: {"id": 3, "valeur": "C", "remplace_id": 99}}
        self.assertEqual(versions.chaine_remplace(3, broken, lambda r: r["valeur"]), ["C"])


class TestChaineLecon(unittest.TestCase):
    def test_linear_inverted_chain_from_historique(self):
        hist = [
            {"ligne_id": 1, "apres": "lecon:2"},
            {"ligne_id": 2, "apres": "lecon:3"},
            {"ligne_id": 9, "apres": "obsolete"},
        ]
        textes = {1: "First rule", 2: "Second rule", 3: "Third rule", 9: "Retired alone"}
        preds = versions.predecesseurs_lecons(hist)
        chaine = versions.chaine_lecon(3, textes, preds)
        self.assertEqual(chaine, ["Third rule", "Second rule", "First rule"])
        self.assertEqual(versions.marqueur(chaine), "v3 (n-1: Second rule, n-2: First rule)")

    def test_merge_of_two_lessons_counts_as_one_step(self):
        hist = [
            {"ligne_id": 1, "apres": "lecon:3"},
            {"ligne_id": 2, "apres": "lecon:3"},
        ]
        textes = {1: "Rule A", 2: "Rule B", 3: "Combined rule"}
        preds = versions.predecesseurs_lecons(hist)
        chaine = versions.chaine_lecon(3, textes, preds)
        self.assertEqual(chaine, ["Combined rule", ["Rule A", "Rule B"]])
        self.assertIsNone(versions.marqueur(chaine))

    def test_chain_with_merge_reaches_v3(self):
        hist = [
            {"ligne_id": 1, "apres": "lecon:2"},
            {"ligne_id": 2, "apres": "lecon:4"},
            {"ligne_id": 3, "apres": "lecon:4"},
        ]
        textes = {1: "Initial rule", 2: "Refined rule", 3: "Sibling rule", 4: "Merged rule"}
        preds = versions.predecesseurs_lecons(hist)
        chaine = versions.chaine_lecon(4, textes, preds)
        self.assertEqual(chaine, ["Merged rule", ["Refined rule", "Sibling rule"], "Initial rule"])
        self.assertEqual(
            versions.marqueur(chaine),
            "v3 (n-1: Refined rule + Sibling rule, n-2: Initial rule)",
        )

    def test_lesson_cycle_terminates(self):
        hist = [
            {"ligne_id": 1, "apres": "lecon:2"},
            {"ligne_id": 2, "apres": "lecon:1"},
        ]
        textes = {1: "A", 2: "B"}
        preds = versions.predecesseurs_lecons(hist)
        self.assertEqual(versions.chaine_lecon(1, textes, preds), ["A", "B"])


class TestStyleEtTraduction(unittest.TestCase):
    def test_resume_style_uses_english_enum_values(self):
        ligne = {
            "tutoiement": "vous",
            "registre": "formel",
            "longueur": "courte",
            "emojis": "jamais",
            "langue": "en",
            "ouverture": "Hello",
            "cloture": None,
            "notes": None,
            "statut": "valide",
        }
        self.assertEqual(
            versions.resume_style(ligne),
            "formal_address, formal, short, emojis=never, en, opening=Hello",
        )

    def test_resume_style_falls_back_to_notes_or_status(self):
        vide = {"tutoiement": "inconnu", "registre": "inconnu", "longueur": "inconnu", "emojis": "inconnu"}
        self.assertEqual(versions.resume_style(dict(vide, notes="Direct and concise")), "Direct and concise")
        self.assertEqual(versions.resume_style(dict(vide, statut="propose")), "proposed")

    def test_marqueur_style_single_and_multiple_lines(self):
        self.assertIsNone(versions.marqueur_style([]))
        self.assertEqual(
            versions.marqueur_style([(12, "v3 (n-1: a, n-2: b)")]),
            "v3 (n-1: a, n-2: b)",
        )
        self.assertEqual(
            versions.marqueur_style([(12, "v3 (n-1: a, n-2: b)"), (3, "v4 (n-1: c, n-2: d)")]),
            "#12: v3 (n-1: a, n-2: b); #3: v4 (n-1: c, n-2: d)",
        )

    def test_sortie_translates_historique_key_and_preserves_enum(self):
        personne = {
            "nom": "Alex Example",
            "confiance": "haute",
            "historique": {"trust": "v3 (n-1: medium, n-2: to_qualify)"},
        }
        rendu = sortie.traduire(personne)
        self.assertEqual(rendu["trust"], "high")
        self.assertEqual(rendu["history"], {"trust": "v3 (n-1: medium, n-2: to_qualify)"})

        decision = {
            "id": 7,
            "texte": "Current rule",
            "historique": "v3 (n-1: Previous rule, n-2: Initial rule)",
        }
        self.assertEqual(sortie.traduire(decision)["history"], "v3 (n-1: Previous rule, n-2: Initial rule)")


if __name__ == "__main__":
    unittest.main()
