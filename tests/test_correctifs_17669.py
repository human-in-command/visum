import unittest

from assistant.noyau import regles, suivi, temps


def setUpModule():      # ces cas sont écrits pour Paris, quel que soit le fuseau du poste
    temps.configurer("Europe/Paris")


def tearDownModule():
    temps.configurer(None)


class TestExpirationParis(unittest.TestCase):
    def test_sans_fuseau_est_paris_ete(self):
        self.assertEqual(temps.saisie_vers_utc_iso("2026-10-16T16:00"), "2026-10-16T14:00:00Z")

    def test_sans_fuseau_est_paris_hiver(self):
        self.assertEqual(temps.saisie_vers_utc_iso("2026-12-01T16:00"), "2026-12-01T15:00:00Z")

    def test_avec_fuseau_ou_z_inchange(self):
        self.assertEqual(temps.saisie_vers_utc_iso("2026-10-16T16:00:00Z"), "2026-10-16T16:00:00Z")
        self.assertEqual(temps.saisie_vers_utc_iso("2026-10-16T16:00:00+02:00"), "2026-10-16T14:00:00Z")

    def test_illisible(self):
        with self.assertRaises(ValueError):
            temps.saisie_vers_utc_iso("demain")


class TestRegleChangement(unittest.TestCase):
    """The calendar-change urgency rules, now follow-up rules on the axis `event_change` (visum#26)."""

    def regle(self, motif):
        return [dict(suivi.depuis_urgence({"id": 1, "type": "changement", "motif": motif, "effet": "reveil_immediat"}),
                     id=1)]

    def niveau(self, typ, r):
        return suivi.resoudre(r, {"type": typ, "texte": "Weekly", "auteur_personne_id": 3})["niveau"]

    def test_agenda_annule_ne_vise_que_les_annulations(self):
        r = self.regle("agenda annule")
        self.assertEqual(self.niveau("agenda_annule", r), "urgent")
        self.assertIsNone(self.niveau("agenda_modifie", r))

    def test_modifie_ne_vise_que_les_modifications(self):
        r = self.regle("agenda modifié")
        self.assertEqual(self.niveau("agenda_modifie", r), "urgent")
        self.assertIsNone(self.niveau("agenda_annule", r))

    def test_motif_general_vise_les_deux(self):
        r = self.regle("*")
        for t in ("agenda_annule", "agenda_modifie"):
            self.assertEqual(self.niveau(t, r), "urgent")


if __name__ == "__main__":
    unittest.main()
