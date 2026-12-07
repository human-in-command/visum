"""English messages: the whole catalogue is checked (present, non-empty, really English, same variables as French), every
message key the code uses exists, and the main refusals read in English end to end. Pure: no database, no network."""
import ast
import os
import re
import unittest
from pathlib import Path
from unittest.mock import patch

from assistant import cli, francais, i18n
from assistant.noyau import agenda, mail, preflight, regles

RACINE = Path(__file__).resolve().parent.parent
VARIABLES = re.compile(r"\{(\w*)")


class TestCatalogue(unittest.TestCase):
    def setUp(self):
        self.en = i18n.charger_catalogue("en")
        self.fr = i18n.charger_catalogue("fr")

    def test_every_key_exists_in_english(self):
        self.assertEqual(sorted(set(self.fr) - set(self.en)), [])
        self.assertEqual(sorted(set(self.en) - set(self.fr)), [])

    def test_english_never_empty(self):
        self.assertEqual([k for k, v in self.en.items() if not str(v).strip()], [])

    def test_english_differs_from_french_when_french_is_french(self):
        pareils = [k for k, v in self.fr.items() if self.en.get(k) == v and francais.est_francais(v)]
        self.assertEqual(pareils, [])

    def test_english_text_is_not_french(self):
        trouves = ["%s %s" % (k, francais.raisons(v)) for k, v in self.en.items() if francais.est_francais(v)]
        self.assertEqual(trouves, [])

    def test_same_variables_in_both_languages(self):
        ecarts = [k for k in self.en if sorted(VARIABLES.findall(self.en[k])) != sorted(VARIABLES.findall(self.fr[k]))]
        self.assertEqual(ecarts, [])

    def test_every_message_key_used_by_the_code_exists(self):
        """`i18n.t("x")` / `i18n.m("x")` with a literal key: the key is in the catalogue (else the user reads the key)."""
        manquantes = []
        for chemin in sorted((RACINE / "assistant").rglob("*.py")):
            arbre = ast.parse(chemin.read_text(encoding="utf-8"))
            for n in ast.walk(arbre):
                if (isinstance(n, ast.Call) and isinstance(n.func, ast.Attribute) and n.func.attr in ("t", "m", "t_ou")
                        and isinstance(n.func.value, ast.Name) and n.func.value.id == "i18n" and n.args
                        and isinstance(n.args[0], ast.Constant) and isinstance(n.args[0].value, str)):
                    cle = n.args[0].value
                    if n.func.attr != "t_ou" and cle not in self.en:
                        manquantes.append("%s:%d %s" % (chemin.name, n.lineno, cle))
        self.assertEqual(manquantes, [])

    def test_commands_cited_by_messages_exist(self):
        """`{prog} a b` in a message names a real (English) command."""
        chemins = set()
        for nom in cli.charger_commandes():
            mots = [i18n.nom_en("commands", m) for m in nom.split()]
            chemins.update(" ".join(mots[:i]) for i in range(1, len(mots) + 1))
        mauvais = []
        for code, cat in (("en", self.en), ("fr", self.fr)):
            for k, v in cat.items():
                for m in re.finditer(r"\{prog\} ([a-z][a-z-]*)(?: ([a-z][a-z-]*))?", v):
                    un, deux = m.group(1), m.group(2)
                    if un not in chemins:
                        mauvais.append((code, k, m.group(0)))
                    elif deux and (un + " " + deux) not in chemins and any(c.startswith(un + " ") for c in chemins):
                        mauvais.append((code, k, m.group(0)))
        self.assertEqual(mauvais, [])


class TestRefusEnAnglais(unittest.TestCase):
    """The main refusals, as the agent reads them, in English by default (exact catalogue text)."""

    def setUp(self):
        self._env = patch.dict(os.environ, {}, clear=False)
        self._env.start()
        os.environ.pop("VISUM_LANG", None)
        os.environ.pop("ASSISTANT_LANG", None)
        i18n.reinitialiser()

    def tearDown(self):
        i18n.reinitialiser()
        self._env.stop()

    def test_commitment_without_mandate(self):
        r = preflight.controler_engagement("oui", False)
        self.assertEqual(r[0]["code"], "engagement_sans_mandat")
        self.assertIn("mandate", r[0]["raison"])
        self.assertFalse(francais.est_francais(r[0]["raison"]))
        self.assertFalse(francais.est_francais(r[0]["regle"]))

    def test_missing_preflight(self):
        r = preflight.verifier_consommation(None, {}, "2026-12-01T12:00:00Z")
        self.assertIn("preflight open", r[0]["raison"])
        self.assertFalse(francais.est_francais(r[0]["raison"]))

    def test_send_refusals(self):
        refus = regles.controler_envoi({
            "mode": {"envoi": "proposition", "regle_mode_id": None}, "type_cible": "canal_groupe",
            "membres_pre_flight": True, "membres_attendus": None, "termes_interdits": ["secret"],
            "texte": "this is secret", "pieces_non_lues": 2})
        self.assertGreaterEqual(len(refus), 2)
        for r in refus:
            self.assertTrue(r["raison"].strip())
            self.assertFalse(francais.est_francais(r["raison"]), r)

    def test_mail_refusals(self):
        refus = mail.controler_mail({"operation": "transferer", "mode": {"envoi": "auto"}, "auto_suspendu": True,
                                     "destinataires": {"to": [], "bcc": ["x@example.com"]}, "pieces_non_lues": 1})
        self.assertTrue(refus)
        for r in refus:
            self.assertFalse(francais.est_francais(r["raison"]), r)

    def test_calendar_commitment(self):
        r = agenda.engagement_requis("repondre", reponse="accepter")
        self.assertFalse(francais.est_francais(r["raison"]))
        self.assertIn("commit", r["raison"])

    def test_same_refusal_in_french_when_configured(self):
        with patch.dict(os.environ, {"VISUM_LANG": "fr"}):
            r = preflight.verifier_consommation(None, {}, "2026-12-01T12:00:00Z")
            self.assertTrue(francais.est_francais(r[0]["raison"]))


class TestDetecteur(unittest.TestCase):
    def test_french_with_and_without_accents(self):
        for t in ("canal introuvable", "--texte ou --fichier, pas les deux", "aucun pre-flight pour ce message",
                  "message déjà envoyé", "le texte est vide"):
            self.assertTrue(francais.est_francais(t), t)

    def test_english_and_identifiers_pass(self):
        for t in ("channel not found", "--text or --file, not both", "no pre-flight for this message", "envoye",
                  "SELECT etat FROM envoi WHERE sans_action = 1", "`visum person fact` {slug}", "sent_total"):
            self.assertFalse(francais.est_francais(t), t)


if __name__ == "__main__":
    unittest.main()
