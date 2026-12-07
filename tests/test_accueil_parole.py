"""`welcome` names the owner's word behind each decision and lesson (`source_parole`): pure, no database."""
import unittest

from assistant import i18n, services_accueil as acc


class TestSourceParole(unittest.TestCase):
    def tearDown(self):
        i18n.reinitialiser()

    def ligne(self, **kw):
        base = {"parole_id": 7, "parole_source": "bridge", "parole_fil": 12, "parole_msg": 34, "parole_ref": None,
                "parole_statut": "verifiee"}
        base.update(kw)
        return base

    def test_no_word_no_source(self):
        self.assertIsNone(acc.source_parole({"parole_id": None}))

    def test_bridge_word(self):
        i18n.configurer("en")
        self.assertEqual(acc.source_parole(self.ligne()), "thread 12 msg 34")
        i18n.configurer("fr")
        self.assertEqual(acc.source_parole(self.ligne()), "fil 12 msg 34")

    def test_unverified_word_is_said(self):
        i18n.configurer("en")
        self.assertEqual(acc.source_parole(self.ligne(parole_statut="non_verifiee")), "thread 12 msg 34 (not verified)")
        i18n.configurer("fr")
        self.assertEqual(acc.source_parole(self.ligne(parole_statut="introuvable")), "fil 12 msg 34 (non vérifiée)")

    def test_notes_word(self):
        self.assertEqual(acc.source_parole(self.ligne(parole_source="notes", parole_fil=0, parole_ref="17")), "notes 17")


if __name__ == "__main__":
    unittest.main()
