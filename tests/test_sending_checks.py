"""Mandate lines and proposal decisions: incomplete or contradictory input is refused (visum#128). Pure."""
import unittest

from assistant import services_envoi as se, services_regles as sr
from assistant.erreurs import ErreurUsage


class TestMandateLineScope(unittest.TestCase):
    def test_empty_scope_is_refused(self):
        for k in sr.PORTEES_LIGNE:
            for empty in ("", "  "):
                for mode in sr.ENVOIS:
                    with self.assertRaises(ErreurUsage, msg=(k, mode)):
                        sr.controler_portee({k: empty, "sujet": empty if k == "sujet" else "1", "envoi": mode})

    def test_unknown_channel_type_is_refused(self):
        with self.assertRaises(ErreurUsage):
            sr.controler_portee({"canal_type": "chat", "envoi": "proposition"})

    def test_automatic_without_scope_is_refused(self):
        with self.assertRaises(ErreurUsage):
            sr.controler_portee({"envoi": "auto", "marque": "ninja"})
        with self.assertRaises(ErreurUsage):
            sr._ligne_depuis_texte(None, "personne=;envoi=auto")

    def test_complete_line_passes(self):
        sr.controler_portee({"canal_type": "chat_1a1", "envoi": "auto"})
        sr.controler_portee({"personne": "1", "canal": None, "envoi": "auto"})
        sr.controler_portee({"envoi": "jamais"})


class TestDecisionText(unittest.TestCase):
    def test_as_is_keeps_the_proposed_text(self):
        self.assertEqual(se.texte_de_la_decision("valide_tel_quel", "Hello", None), "Hello")
        self.assertEqual(se.texte_de_la_decision("valide_tel_quel", "Hello", "Hello\r\n"), "Hello")

    def test_as_is_with_another_text_is_refused(self):
        with self.assertRaises(ErreurUsage):
            se.texte_de_la_decision("valide_tel_quel", "Hello", "Goodbye")

    def test_corrected(self):
        self.assertEqual(se.texte_de_la_decision("corrige", "Hello", "Goodbye"), "Goodbye")
        with self.assertRaises(ErreurUsage):
            se.texte_de_la_decision("corrige", "Hello", " ")


if __name__ == "__main__":
    unittest.main()
