"""Tests purs de la collecte : décisions seulement (ni base, ni réseau, ni disque)."""
import unittest
from datetime import datetime, timezone

from assistant import collecte, sauvegarde


class TestLigneCurseurs(unittest.TestCase):
    """visum#1: the account's own cursor row wins over a legacy row (`compte_id` = 0), whatever their order."""
    ANCIENNE = {"compte_id": 0, "valeur": '{"mails_vus": ["m1"]}', "maj_le": "2026-01-05T08:00:00Z"}
    ACTIVE = {"compte_id": 7, "valeur": '{"mails_vus": ["m1", "m2"]}', "maj_le": "2026-12-08T11:58:00Z"}

    def test_ligne_du_compte_avant_la_ligne_heritee(self):
        for lignes in ([self.ANCIENNE, self.ACTIVE], [self.ACTIVE, self.ANCIENNE]):
            self.assertIs(collecte.choisir_ligne_curseurs(lignes, 7), self.ACTIVE)

    def test_repli_sur_la_ligne_heritee(self):
        self.assertIs(collecte.choisir_ligne_curseurs([self.ANCIENNE], 7), self.ANCIENNE)
        self.assertIs(collecte.choisir_ligne_curseurs([self.ANCIENNE, self.ACTIVE], 0), self.ANCIENNE)
        self.assertIs(collecte.choisir_ligne_curseurs([self.ANCIENNE, self.ACTIVE], None), self.ANCIENNE)

    def test_ligne_d_un_autre_compte_ignoree(self):
        self.assertIsNone(collecte.choisir_ligne_curseurs([self.ACTIVE], 8))
        self.assertIsNone(collecte.choisir_ligne_curseurs([], 7))

    def test_valeur(self):
        self.assertEqual(collecte.valeur_curseurs(self.ACTIVE), {"mails_vus": ["m1", "m2"]})
        self.assertEqual(collecte.valeur_curseurs(None), {})
        self.assertEqual(collecte.valeur_curseurs({"valeur": "not json"}), {})
        self.assertEqual(collecte.valeur_curseurs({"valeur": None}), {})


class TestNature(unittest.TestCase):
    def test_machines(self):
        self.assertEqual(collecte.nature_auteur("Microsoft Teams", "noreply@email.teams.microsoft.com"), "machine")
        self.assertEqual(collecte.nature_auteur("Jira", "jira@x.fr")[:1], "h")
        self.assertEqual(collecte.nature_auteur("Forge", "notifications@forge.example"), "machine")
        self.assertEqual(collecte.nature_auteur("Do Not Reply", "do-not-reply@sncf.fr"), "machine")

    def test_application_teams_sans_identifiant(self):
        self.assertEqual(collecte.nature_auteur("Bot interne", None, None), "machine")

    def test_humain(self):
        self.assertEqual(collecte.nature_auteur("Jean Kervadec", "jean.kervadec@exemple.fr"), "humain")
        self.assertEqual(collecte.nature_auteur("Jean Kervadec", None, "aad-1"), "humain")


class TestSujetACadrer(unittest.TestCase):
    def test_urgence_aucune_jamais(self):
        self.assertFalse(collecte.est_sujet_a_cadrer("aucune", "humain", True, True))

    def test_humain_inconnu(self):
        self.assertTrue(collecte.est_sujet_a_cadrer("point", "humain", True, False))

    def test_canal_sans_rattachement(self):
        self.assertTrue(collecte.est_sujet_a_cadrer("immediate", "humain", False, True))

    def test_connu_et_rattache(self):
        self.assertFalse(collecte.est_sujet_a_cadrer("immediate", "humain", False, False))

    def test_machine_jamais(self):
        self.assertFalse(collecte.est_sujet_a_cadrer("immediate", "machine", True, True))


class TestTypes(unittest.TestCase):
    def test_type_evenement(self):
        self.assertEqual(collecte.type_evenement(True, "modifie"), "agenda_annule")
        self.assertEqual(collecte.type_evenement(False, "nouveau"), "agenda_nouveau")
        self.assertEqual(collecte.type_evenement(False, "modifie"), "agenda_modifie")


class TestConversation(unittest.TestCase):
    NOW = "2026-10-16T10:00:00Z"

    def test_chats_chauds(self):
        canaux = [
            {"ref_externe": "a", "type": "chat_1a1", "chaud_jusqu_a": "2026-10-16T10:05:00Z"},
            {"ref_externe": "b", "type": "chat_groupe", "chaud_jusqu_a": "2026-10-16T09:59:59Z"},
            {"ref_externe": "c", "type": "conversation_mail", "chaud_jusqu_a": "2026-10-16T10:30:00Z"},
            {"ref_externe": "d", "type": "chat_1a1", "chaud_jusqu_a": None},
        ]
        self.assertEqual(collecte.chats_chauds(canaux, self.NOW), ["a"])

    def test_continuer_boucle(self):
        self.assertTrue(collecte.continuer_boucle(0, ["a"], 15))
        self.assertFalse(collecte.continuer_boucle(0, [], 15))
        self.assertFalse(collecte.continuer_boucle(0, ["a"], 15, en_creneau=False))
        self.assertFalse(collecte.continuer_boucle(271, ["a"], 15))      # le tour suivant dépasserait 285 s
        self.assertTrue(collecte.continuer_boucle(269, ["a"], 15))
        self.assertEqual(collecte.DUREE_BOUCLE_MAX_S, 285)


class TestSigne(unittest.TestCase):
    def test_premier_signe(self):
        self.assertTrue(collecte.doit_signer(None, "2026-10-16T10:00:00Z", 0))

    def test_pas_avant_dix_minutes(self):
        self.assertFalse(collecte.doit_signer("2026-10-16T09:55:00Z", "2026-10-16T10:00:00Z", 0))
        self.assertTrue(collecte.doit_signer("2026-10-16T09:49:59Z", "2026-10-16T10:00:00Z", 0))

    def test_trois_echecs_arretent(self):
        self.assertFalse(collecte.doit_signer("2026-10-16T08:00:00Z", "2026-10-16T10:00:00Z", 3))
        self.assertTrue(collecte.doit_signer("2026-10-16T08:00:00Z", "2026-10-16T10:00:00Z", 2))

    def test_echecs_en_tete(self):
        self.assertEqual(collecte.echecs_en_tete(["ECHEC : x", "ECHEC : y", None, "ECHEC : z"]), 2)
        self.assertEqual(collecte.echecs_en_tete([None, "ECHEC : x"]), 0)
        self.assertEqual(collecte.echecs_en_tete(["avertissements : a"]), 0)

    def test_motif_principal(self):
        self.assertEqual(collecte.motif_principal(["point", "urgent", "sante"]), "urgent")
        self.assertEqual(collecte.motif_principal(["sante", "sujet_a_cadrer"]), "sujet_a_cadrer")


class TestSauvegarde(unittest.TestCase):
    def test_nom(self):
        self.assertEqual(sauvegarde.nom_sauvegarde(datetime(2026, 10, 17, 1, 30, tzinfo=timezone.utc)),
                         "assistant-20261017-0130.db")

    def test_rotation_keeps_one_copy_a_day_for_seven_days(self):
        noms = ["assistant-202610%02d-0130.db" % d for d in range(1, 10)] + ["autre.txt", "assistant-20261018-0130.db.tmp"]
        self.assertEqual(sauvegarde.a_supprimer(noms), ["assistant-20261001-0130.db", "assistant-20261002-0130.db"])
        self.assertEqual(sauvegarde.a_supprimer(noms[:3]), [])

    def test_manual_copies_do_not_evict_the_nightly_ones(self):
        nuits = ["assistant-202610%02d-0130.db" % d for d in range(10, 17)]
        manuelles = ["assistant-20261016-1%d00.db" % h for h in range(8)]
        self.assertEqual(sauvegarde.a_supprimer(nuits + manuelles), manuelles[:3])

    def test_rotation_without_any_kept(self):
        noms = ["assistant-20261016-0130.db"]
        self.assertEqual(sauvegarde.a_supprimer(noms, garder=0, jours=0), noms)


if __name__ == "__main__":
    unittest.main()
