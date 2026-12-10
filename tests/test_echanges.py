"""Lot N17 : échanges récents avec une personne. Tests PURS : ni base (même en mémoire), ni réseau."""
import unittest

from assistant.noyau import echanges as ech
from assistant.noyau import temps

def _en_francais(fn):
    """Ce test vérifie le texte français, mot pour mot (installation réglée en `fr`)."""
    return __import__("unittest.mock").mock.patch.dict(__import__("os").environ, {"VISUM_LANG": "fr"})(fn)



def setUpModule():      # ces cas sont écrits pour Paris, quel que soit le fuseau du poste
    temps.configurer("Europe/Paris")


def tearDownModule():
    temps.configurer(None)


def msg(i, t, canal=1, ctype="chat_groupe", em="autrui", titulaire=0, auteur=None):
    return {"id": i, "canal_id": canal, "canal_type": ctype, "recu_le": t, "emetteur": em, "de_titulaire": titulaire,
            "auteur_personne_id": auteur}


class TestSens(unittest.TestCase):
    def test_regles(self):
        self.assertEqual(ech.sens(msg(1, "2026-10-01T10:00:00Z", em="titulaire", titulaire=1)), "de_titulaire")
        self.assertEqual(ech.sens(msg(1, "2026-10-01T10:00:00Z", em="autrui")), "de_la_personne")
        self.assertEqual(ech.sens(msg(1, "2026-10-01T10:00:00Z", em="assistant", titulaire=1)), "de_agent")
        self.assertEqual(ech.sens(msg(1, "2026-10-01T10:00:00Z", em="assistant_presume", titulaire=1)), "de_agent")

    def test_repli_de_titulaire_sans_emetteur(self):
        self.assertEqual(ech.sens({"emetteur": None, "de_titulaire": 1}), "de_titulaire")


class TestGroupe(unittest.TestCase):
    P = [msg(1, "2026-10-01T10:00:00Z", auteur=7), msg(2, "2026-10-03T10:00:00Z", auteur=7)]

    def ids(self, titulaire):
        return [m["id"] for m in ech.reponses_de_groupe(titulaire, self.P)]

    def test_avant_tout_message_de_la_personne_exclu(self):
        self.assertEqual(self.ids([msg(10, "2026-10-01T09:00:00Z", em="titulaire", titulaire=1)]), [])

    def test_dans_les_24h_garde(self):
        self.assertEqual(self.ids([msg(10, "2026-10-01T10:00:00Z", em="titulaire", titulaire=1),
                                   msg(11, "2026-10-02T09:59:00Z", em="titulaire", titulaire=1)]), [10, 11])

    def test_entre_deux_messages_garde_meme_apres_24h(self):
        self.assertEqual(self.ids([msg(12, "2026-10-02T20:00:00Z", em="titulaire", titulaire=1)]), [12])

    def test_apres_le_dernier_hors_24h_exclu(self):
        self.assertEqual(self.ids([msg(13, "2026-10-04T10:01:00Z", em="titulaire", titulaire=1)]), [])
        self.assertEqual(self.ids([msg(14, "2026-10-04T09:59:00Z", em="titulaire", titulaire=1)]), [14])


class TestCombiner(unittest.TestCase):
    def test_tri_chronologique_dedoublonnage_et_groupe(self):
        a = [msg(3, "2026-10-03T10:00:00Z", auteur=7)]
        directs = [msg(2, "2026-10-02T10:00:00Z", canal=2, ctype="chat_1a1", em="titulaire", titulaire=1),
                   msg(3, "2026-10-03T10:00:00Z", auteur=7)]
        groupes = [msg(5, "2026-10-03T11:00:00Z", em="titulaire", titulaire=1), msg(1, "2026-10-01T10:00:00Z", em="titulaire", titulaire=1)]
        r = ech.combiner(a, directs, groupes)
        self.assertEqual([m["id"] for m in r], [2, 3, 5])

    def test_groupe_sans_message_de_la_personne_rien(self):
        self.assertEqual(ech.combiner([], [], [msg(5, "2026-10-03T11:00:00Z", em="titulaire", titulaire=1)]), [])

    def test_automate_exclut_ses_messages_seulement(self):
        a = [msg(1, "2026-10-03T10:00:00Z", auteur=7)]
        d = [msg(2, "2026-10-04T10:00:00Z", canal=2, ctype="chat_1a1", em="titulaire", titulaire=1)]
        self.assertEqual([m["id"] for m in ech.combiner(a, d, [], True)], [2])
        self.assertEqual([m["id"] for m in ech.combiner(a, d, [], False)], [1, 2])

    def test_agent_dans_un_1a1_reste_etiquete_agent(self):
        d = [msg(2, "2026-10-04T10:00:00Z", canal=2, ctype="chat_1a1", em="assistant", titulaire=1)]
        self.assertEqual(ech.sens(ech.combiner([], d, [])[0]), "de_agent")


class TestFiltresEtN(unittest.TestCase):
    L = [msg(1, "2026-09-01T10:00:00Z"), msg(2, "2026-10-10T10:00:00Z", canal=2, ctype="chat_1a1"),
         msg(3, "2026-10-14T10:00:00Z", canal=3, ctype="conversation_mail")]

    def test_depuis(self):
        b = ech.borne_depuis("7j", "2026-10-16T10:00:00Z")
        self.assertEqual(b, "2026-10-09T10:00:00Z")
        self.assertEqual([m["id"] for m in ech.filtrer(self.L, b)], [2, 3])

    def test_depuis_date_minuit_paris(self):
        self.assertEqual(ech.borne_depuis("2026-10-01", "2026-10-16T10:00:00Z"), "2026-09-30T22:00:00Z")
        self.assertEqual(ech.borne_depuis("30j", "2026-10-16T10:00:00Z"), "2026-09-16T10:00:00Z")

    def test_depuis_illisible(self):
        with self.assertRaises(ValueError):
            ech.borne_depuis("hier", "2026-10-16T10:00:00Z")

    def test_canal_type_ou_id(self):
        self.assertEqual([m["id"] for m in ech.filtrer(self.L, types={"chat_1a1"})], [2])
        self.assertEqual([m["id"] for m in ech.filtrer(self.L, canal_ids={1, 3})], [1, 3])

    def test_derniers_n_garde_l_ordre(self):
        self.assertEqual([m["id"] for m in ech.derniers(self.L, 2)], [2, 3])
        self.assertEqual(len(ech.derniers(self.L, 10)), 3)


class TestTexte(unittest.TestCase):
    def test_texte_entier_au_dela_de_200(self):
        t = "a " * 500
        r, tr = ech.borner_texte(t)
        self.assertEqual(r, t)
        self.assertFalse(tr)

    def test_troncature_a_6000_avec_mention(self):
        r, tr = ech.borner_texte("x" * 7000)
        self.assertTrue(tr)
        self.assertTrue(r.endswith(ech.MENTION_TRONQUE))
        self.assertEqual(len(r), 6000 + 1 + len(ech.MENTION_TRONQUE))

    def test_secret_masque(self):
        r, _ = ech.borner_texte("le mot de passe : Zx9!qLm2 merci")
        self.assertNotIn("Zx9!qLm2", r)

    @_en_francais
    def test_presenter_mail_porte_l_objet_et_le_sens(self):
        m = dict(msg(4, "2026-10-01T10:00:00Z", canal=3, ctype="conversation_mail", em="titulaire", titulaire=1),
                 corps_texte="Bonjour", objet="Point")
        e = ech.presenter(m, "Point", "2026-10-01T12:00+02:00")
        self.assertEqual((e["sens"], e["texte"], e["tronque"]), ("de_titulaire", "Objet : Point\nBonjour", False))

    @_en_francais
    def test_note_volume(self):
        self.assertIn("aucun échange en base", ech.note_volume(0))
        self.assertEqual(ech.note_volume(2), "seulement 2 échanges connus")
        self.assertEqual(ech.note_volume(1), "seulement 1 échange connu")
        self.assertIsNone(ech.note_volume(3))


class TestAbreger(unittest.TestCase):
    """Pre-flight block (visum: shorter reads): excerpts only, a cut is always said."""

    def entree(self, i, texte, tronque=False):
        return {"message_id": i, "quand_paris": "2026-10-0%d 10:00" % i, "texte": texte, "tronque": tronque}

    def test_court_non_coupe(self):
        sortie, coupe = ech.abreger([self.entree(1, "bonjour  tout\nle monde")], 1)
        self.assertEqual(sortie[0]["texte"], "bonjour tout le monde")
        self.assertFalse(sortie[0]["tronque"])
        self.assertFalse(coupe)

    def test_long_coupe_a_une_fin_de_mot(self):
        sortie, coupe = ech.abreger([self.entree(1, "mot " * 200)], 1, borne=50)
        self.assertTrue(coupe)
        self.assertTrue(sortie[0]["tronque"])
        self.assertTrue(sortie[0]["texte"].endswith("mot…"))
        self.assertLessEqual(len(sortie[0]["texte"]), 51)

    def test_moins_rendus_que_le_total_est_une_coupe(self):
        sortie, coupe = ech.abreger([self.entree(1, "a"), self.entree(2, "b")], 7)
        self.assertTrue(coupe)
        self.assertFalse(any(x["tronque"] for x in sortie))

    def test_la_coupe_de_securite_amont_reste_dite(self):
        sortie, coupe = ech.abreger([self.entree(1, "court", tronque=True)], 1)
        self.assertTrue(sortie[0]["tronque"])
        self.assertTrue(coupe)

    def test_metadonnees_conservees_et_entree_inchangee(self):
        e = self.entree(3, "x" * 400)
        sortie, _ = ech.abreger([e], 1)
        self.assertEqual(sortie[0]["message_id"], 3)
        self.assertEqual(len(e["texte"]), 400)

    def test_extrait_sans_espace_coupe_net(self):
        t, c = ech.extrait("x" * 400, 100)
        self.assertTrue(c)
        self.assertEqual(t, "x" * 100 + "…")


if __name__ == "__main__":
    unittest.main()
