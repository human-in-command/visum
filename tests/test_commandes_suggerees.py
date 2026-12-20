"""The commands Visum suggests parse as they are (#357, #358): the `next_commands` of a qualification and the
`action` of a learning signal cite commands the real CLI parser accepts, in English and in French. Pure: no database,
no network."""
import os
import re
import shlex
import unittest
from unittest import mock

from assistant import cli, i18n
from assistant.noyau import apprentissage as appr, qualification as qual

MAINTENANT = "2026-12-12T10:00:00Z"

PERSONNE = {"id": 5, "slug": "nadia-test", "nom": "Nadia Test", "adresse": "nadia@example.com",
            "nature": "humain", "est_titulaire": 0}

# Active (5 messages) and otherwise qualified except trust: the only signal is `confiance`.
PERSONNE_ACTIVE = {"id": 2, "slug": "zelie", "nom": "Zelie Test", "messages": 5, "preflights": 0, "jours": 3,
                   "confiance": "a_qualifier", "nb_faits": 3, "faits_supposes": [], "style_statut": "valide",
                   "style_ids": []}

DOSSIER = {"id": 3, "titre": "Overdue one", "etat": "ouvert",
           "echeance": "2026-12-05T10:00:00Z", "derniere_activite": "2026-12-01T10:00:00Z"}


def _commandes_citees(texte):
    """The commands an action text cites between backticks."""
    return re.findall(r"`([^`]+)`", texte)


def _remplie(commande):
    """A cited command with its placeholders filled in: `…` becomes one word, `a|b` keeps its first value."""
    return commande.replace("…", "placeholder").replace("medium|high", "medium")


class TestCommandesSuggerees(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.parser = cli.construire_parseur(cli.charger_commandes())

    def setUp(self):
        self.addCleanup(i18n.reinitialiser)

    def parse(self, commande):
        """Parse one suggested command with the real parser, placeholders filled in first."""
        jetons = shlex.split(_remplie(commande))
        self.assertEqual(jetons[0], i18n.prog(), commande)
        return self.parser.parse_args(jetons[1:])

    def test_qualification_deduction_commands_parse(self):
        for langue in ("en", "fr"):
            with self.subTest(langue=langue), mock.patch.dict(os.environ, {"VISUM_LANG": langue}):
                i18n.reinitialiser()
                entree = qual.deduire_personne(dict(PERSONNE))
                self.assertIsNotNone(entree)
                self.assertEqual(len(entree["commandes_suivantes"]), 2)
                confiance, fait = (self.parse(c) for c in entree["commandes_suivantes"])
                self.assertEqual(confiance._nom, "personne confiance")
                self.assertEqual(confiance.niveau, "moyenne")      # --level medium becomes the stored level
                self.assertEqual(confiance.raison, "placeholder")  # --reason "…"
                self.assertEqual(fait._nom, "personne fait")
                self.assertEqual(fait.attribut, "owner_link")      # the public attribute name, not `lien_titulaire`
                self.assertEqual(fait.source, "observe")           # --source observed

    def test_deferred_debt_commands_parse(self):
        for langue in ("en", "fr"):
            with self.subTest(langue=langue), mock.patch.dict(os.environ, {"VISUM_LANG": langue}):
                i18n.reinitialiser()
                personne = qual.commandes_dette({"type": "personne", "identifiant": "nadia@example.com"})
                sujet = qual.commandes_dette({"type": "sujet", "identifiant": "new-plan", "libelle": "New plan"})
                confiance, fait = (self.parse(c) for c in personne)
                self.assertEqual((confiance._nom, confiance.niveau), ("personne confiance", "moyenne"))
                self.assertEqual((fait._nom, fait.attribut, fait.source), ("personne fait", "owner_link", "observe"))
                sujet_cmd = self.parse(sujet[0])
                self.assertEqual(sujet_cmd._nom, "sujet poser")

    def test_trust_signal_action_parses(self):
        for langue in ("en", "fr"):
            with self.subTest(langue=langue), mock.patch.dict(os.environ, {"VISUM_LANG": langue}):
                i18n.reinitialiser()
                signaux = appr.detecter_personnes([dict(PERSONNE_ACTIVE)])
                actions = [s["action"] for s in signaux if s["famille"] == "confiance"]
                self.assertEqual(len(actions), 1)
                citees = _commandes_citees(actions[0])
                self.assertEqual(len(citees), 1)
                ns = self.parse(citees[0])
                self.assertEqual(ns._nom, "personne confiance")
                self.assertEqual(ns.niveau, "moyenne")             # the first value of `medium|high`
                self.assertEqual(ns.raison, "placeholder")         # --reason "…"
                self.assertEqual(ns.parole, "placeholder")         # --approval … (owner's words)

    def test_case_signal_action_parses(self):
        for langue in ("en", "fr"):
            with self.subTest(langue=langue), mock.patch.dict(os.environ, {"VISUM_LANG": langue}):
                i18n.reinitialiser()
                signaux = appr.detecter_dossiers([dict(DOSSIER)], MAINTENANT)
                self.assertEqual([s["cle"] for s in signaux], ["dossier:3"])
                citees = _commandes_citees(signaux[0]["action"])
                self.assertEqual(len(citees), 2)
                etat, voir = (self.parse(c) for c in citees)
                self.assertEqual(etat._nom, "dossier etat")
                self.assertEqual(etat.id, "3")
                self.assertEqual(etat.etat, "clos")                # --state closed becomes the stored state
                self.assertEqual(voir._nom, "dossier voir")


if __name__ == "__main__":
    unittest.main()
