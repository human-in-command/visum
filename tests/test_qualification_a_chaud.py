"""Tests purs de la qualification à chaud dans `preflight ouvrir` (Just-in-Time Onboarding).

Couvre les déductions pures (`noyau/qualification.py`) : domaine interne, domaine externe, même nom de famille,
observation `tu`/`vous` dans les échanges existants, espace perso, sujet nouveau, zéro friction si déjà qualifié.
"""
import functools
import os
import unittest
from unittest import mock

from assistant import i18n
from assistant.noyau import qualification as qual


def _en_francais(fn):
    """Ce test vérifie le texte français, mot pour mot (installation réglée en `fr`). La CLI retient la langue dans
    `i18n` : on la remet au défaut ensuite, sinon les tests suivants parlent français (selon l'ordre de passage)."""
    patche = mock.patch.dict(os.environ, {"VISUM_LANG": "fr"})(fn)

    @functools.wraps(fn)
    def enveloppe(*a, **k):
        try:
            return patche(*a, **k)
        finally:
            i18n.reinitialiser()
    return enveloppe


class TestQualificationPure(unittest.TestCase):
    @_en_francais
    def test_deduction_domaine_externe_et_observation_tutoiement(self):
        fiche = {
            "id": 10, "slug": "nadia-externe", "nom": "Nadia Essai",
            "adresses": ["nadia@partenaire-ext.test"], "est_titulaire": False,
            "nature": "humain", "confiance": None, "faits": [], "style_validation": None,
        }
        # Sans échanges : domaine externe -> vouvoiement + prudence
        r1 = qual.deduire_personne(fiche, domaine_interne="entreprise-a.test")
        self.assertIsNotNone(r1)
        self.assertEqual(r1["propositions_pre_remplies"]["ton"], "vouvoiement")
        self.assertEqual(r1["propositions_pre_remplies"]["confiance"], "moyenne")
        self.assertIn("domaine externe", r1["propositions_pre_remplies"]["indice"])
        self.assertEqual(r1["champs_manquants"], ["lien_role", "confiance", "ton"])

        # Avec échanges en tutoiement : l'observation des échanges prime sur le domaine externe
        r2 = qual.deduire_personne(
            fiche,
            domaine_interne="entreprise-a.test",
            echanges=[{"sens": "de_la_personne", "texte": "Salut, tu peux m'envoyer ton retour demain ?"}],
        )
        self.assertEqual(r2["propositions_pre_remplies"]["ton"], "tutoiement")
        self.assertIn("tutoiement observé", r2["propositions_pre_remplies"]["indice"])

    @_en_francais
    def test_deduction_domaine_interne_et_famille(self):
        collegue = {
            "id": 11, "slug": "paul-collegue", "nom": "Paul Essai",
            "adresses": ["paul@entreprise-a.test"], "est_titulaire": False,
            "nature": "humain", "confiance": "a_qualifier", "faits": [], "style_validation": None,
        }
        rc = qual.deduire_personne(collegue, domaine_interne="entreprise-a.test", nom_titulaire="Camille Dupont")
        self.assertIn("collègue", rc["propositions_pre_remplies"]["lien_role"])
        self.assertEqual(rc["propositions_pre_remplies"]["confiance"], "moyenne")

        famille = {
            "id": 12, "slug": "leo-dupont", "nom": "Léo Dupont",
            "adresses": ["leo@gmail.com"], "est_titulaire": False,
            "nature": "humain", "confiance": None, "faits": [], "style_validation": None,
        }
        rf = qual.deduire_personne(famille, domaine_interne="entreprise-a.test", nom_titulaire="Camille Dupont")
        self.assertEqual(rf["propositions_pre_remplies"]["lien_role"], "famille")
        self.assertEqual(rf["propositions_pre_remplies"]["confiance"], "haute")
        self.assertEqual(rf["propositions_pre_remplies"]["ton"], "tutoiement")

    def test_zero_friction_si_deja_qualifie_et_sujet_connu(self):
        qualifie = {
            "id": 13, "slug": "sam-ok", "nom": "Sam Essai",
            "adresses": ["sam@entreprise-a.test"], "est_titulaire": False,
            "nature": "humain", "confiance": "moyenne",
            "faits": [{"attribut": "lien_titulaire", "valeur": "collègue"}],
            "style_validation": "valide",
        }
        res = qual.evaluer_qualification(
            [qualifie],
            {"slug": "budget", "libelle": "Budget", "perimetre": "pro"},
            domaine_interne="entreprise-a.test",
        )
        self.assertIsNone(res)


if __name__ == "__main__":
    unittest.main()
