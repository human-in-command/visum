"""visum#432 : un message couvert par un mandat automatique ne lève le réveil `canal_auto` que si son niveau de suivi
réveille (`suivi.reveille`). Une règle `mute`, `watch` ou `checkpoint` ne l'arrête plus, sauf la mention du titulaire
dans un groupe. Pur : pas de base, pas de serveur."""
import unittest

from assistant.noyau import regles, suivi


def motif_apres_couverture(couvert, sujets, niveau, canal_type=None, mentionne=False):
    """Motif de réveil d'un message couvert, une fois la couverture retenue pour son niveau de suivi."""
    reveille = suivi.reveille({"niveau": niveau}, canal_type, mentionne)
    couvert, a_qualifier = regles.couverture_reveil(couvert, sujets, reveille)
    return regles.motif_message({"couvert_par_mandat_auto": couvert, "sujets_a_qualifier": a_qualifier})


class TestMandatAutoNiveauDeSuivi(unittest.TestCase):
    def test_niveau_qui_reveille_garde_la_couverture(self):
        self.assertEqual(regles.couverture_reveil(True, [23], True), (True, [23]))
        self.assertEqual(motif_apres_couverture(True, [], "follow"), "canal_auto")
        self.assertEqual(motif_apres_couverture(True, [], "urgent"), "canal_auto")

    def test_niveau_muet_ne_leve_pas_canal_auto(self):
        for niveau in ("mute", "watch", "checkpoint"):
            with self.subTest(niveau=niveau):
                self.assertIsNone(motif_apres_couverture(True, [], niveau, canal_type="chat_groupe"))

    def test_sujet_a_qualifier_ne_survit_pas_a_un_niveau_muet(self):
        self.assertEqual(regles.couverture_reveil(True, [23, 77], False), (False, []))

    def test_mention_du_titulaire_dans_un_groupe_reveille_encore(self):
        self.assertEqual(motif_apres_couverture(True, [], "checkpoint", canal_type="chat_groupe", mentionne=True),
                         "canal_auto")

    def test_mention_hors_groupe_ne_reveille_pas_un_niveau_muet(self):
        self.assertIsNone(motif_apres_couverture(True, [], "mute", canal_type="chat_1a1", mentionne=True))

    def test_sans_couverture_le_niveau_ne_change_rien(self):
        self.assertEqual(regles.couverture_reveil(False, [], False), (False, []))
        self.assertIsNone(motif_apres_couverture(False, [], "mute"))


if __name__ == "__main__":
    unittest.main()
