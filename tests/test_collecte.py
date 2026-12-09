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
        self.assertEqual(collecte.nature_auteur("Forge", "no-reply@forge.example"), "machine")
        self.assertEqual(collecte.nature_auteur("Mail system", "MAILER-DAEMON@forge.example"), "machine")
        self.assertEqual(collecte.nature_auteur("Mail system", "postmaster@forge.example"), "machine")
        self.assertEqual(collecte.nature_auteur("Outlook", "MicrosoftExchange%s@forge.example" % ("0a" * 16)), "machine")

    def test_un_mot_ne_fait_pas_une_machine(self):
        """visum#127: an ordinary word in a name or an address never mutes a person."""
        for nom, mail in (("Nadia (Microsoft)", "nadia@microsoft.example"), ("Marc", "marc@notification.example"),
                          ("Kofi Bounce", "kofi@example.com")):
            self.assertEqual(collecte.nature_auteur(nom, mail), "humain", nom)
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

    def test_les_echecs_espacent_sans_jamais_arreter(self):
        for echecs, minutes in ((1, 10), (2, 20), (3, 40), (4, 60), (50, 60)):
            avant = "2026-10-16T%02d:%02d:01Z" % ((9, 60 - minutes) if minutes < 60 else (9, 0))
            juste = avant.replace(":01Z", ":00Z")
            self.assertFalse(collecte.doit_signer(avant, "2026-10-16T10:00:00Z", echecs), echecs)
            self.assertTrue(collecte.doit_signer(juste, "2026-10-16T10:00:00Z", echecs), echecs)

    def test_echecs_en_tete(self):
        self.assertEqual(collecte.echecs_en_tete(["ECHEC : x", "ECHEC : y", None, "ECHEC : z"]), 2)
        self.assertEqual(collecte.echecs_en_tete([None, "ECHEC : x"]), 0)
        self.assertEqual(collecte.echecs_en_tete(["avertissements : a"]), 0)

    def test_motif_principal(self):
        self.assertEqual(collecte.motif_principal(["point", "urgent", "sante"]), "urgent")
        self.assertEqual(collecte.motif_principal(["sante", "sujet_a_cadrer"]), "sujet_a_cadrer")


class TestReveilsAResigner(unittest.TestCase):
    """visum#127: a wake-up is signalled until acknowledged, spaced."""
    NOW = "2026-12-08T10:00:00Z"

    def r(self, **kw):
        return dict({"id": 1, "motif": "urgent", "le": "2026-12-07T10:00:00Z", "notify_ok": 0, "nouveaux": 1,
                     "actuel": False, "dernier_signe": "2026-12-08T08:00:00Z", "echecs": 8, "reussites": 0}, **kw)

    def ids(self, *reveils, **kw):
        return [r["id"] for r in collecte.reveils_a_resigner(reveils, self.NOW, **kw)]

    def test_un_reveil_rate_est_retente_sans_rien_de_neuf(self):
        self.assertEqual(self.ids(self.r()), [1])
        self.assertEqual(self.ids(self.r(dernier_signe="2026-12-08T09:30:00Z")), [])

    def test_un_reveil_remis_est_rappele_de_moins_en_moins_souvent(self):
        remis = dict(notify_ok=1, echecs=0, reussites=1)
        self.assertEqual(self.ids(self.r(dernier_signe="2026-12-08T09:01:00Z", **remis)), [])
        self.assertEqual(self.ids(self.r(dernier_signe="2026-12-08T09:00:00Z", **remis)), [1])
        remis["reussites"] = 3
        self.assertEqual(self.ids(self.r(dernier_signe="2026-12-08T07:00:00Z", **remis)), [])
        self.assertEqual(self.ids(self.r(dernier_signe="2026-12-08T06:00:00Z", **remis)), [1])

    def test_rien_a_dire_rien_a_signer(self):
        self.assertEqual(self.ids(self.r(nouveaux=0)), [])
        self.assertEqual(self.ids(self.r(nouveaux=0, motif="point")), [])                  # an older checkpoint
        self.assertEqual(self.ids(self.r(nouveaux=0, motif="point", actuel=True)), [1])

    def test_hors_creneau(self):
        self.assertEqual(self.ids(self.r(), en_creneau=False), [])
        self.assertEqual(self.ids(self.r(motif="titulaire"), en_creneau=False), [1])
        self.assertEqual(self.ids(self.r(le="2026-12-08T09:10:00Z", dernier_signe="2026-12-08T09:15:00Z", echecs=1),
                                  en_creneau=False), [1])

    def test_jamais_signe_compte_depuis_sa_creation(self):
        jamais = dict(notify_ok=None, dernier_signe=None, echecs=0)
        self.assertEqual(self.ids(self.r(le="2026-12-08T09:59:00Z", **jamais)), [])
        self.assertEqual(self.ids(self.r(le="2026-12-08T09:50:00Z", **jamais)), [1])

    def test_priorite_et_plafond(self):
        reveils = [self.r(id=1), self.r(id=2), self.r(id=3, motif="titulaire"), self.r(id=4, motif="message_entrant")]
        self.assertEqual(self.ids(*reveils), [3, 2, 1])

    def test_un_reveil_rate_n_exclut_pas_du_point(self):
        self.assertEqual(collecte._reveil_abouti("reel"), "(r.notify_ok=1 OR r.pris_en_compte_le IS NOT NULL)")
        self.assertIn("ombre", collecte._reveil_abouti("ombre"))


class TestAvertissementsRepetes(unittest.TestCase):
    """visum#127: the same warning several passes in a row."""

    def test_meme_avertissement_aux_chiffres_pres(self):
        statuts = [collecte.texte_avertissements(["reactions skipped (code %d)" % i, "other %s" % "abcdef"[i]])
                   for i in range(5)]
        self.assertEqual(collecte.avertissements_repetes(statuts),
                         {"reactions skipped (code #)": "reactions skipped (code 0)"})

    def test_serie_trop_courte_ou_interrompue(self):
        a = collecte.texte_avertissements(["w"])
        self.assertEqual(collecte.avertissements_repetes([a] * 4), {})
        self.assertEqual(collecte.avertissements_repetes([a, a, None, a, a, a]), {})
        self.assertEqual(collecte.avertissements_repetes([a, a, "ECHEC : w", a, a]), {})  # fr-data

    def test_chat_illisible_a_deja_son_alerte(self):
        a = collecte.texte_avertissements(["chat illisible 19:abc : x"])  # fr-data
        self.assertEqual(collecte.avertissements_repetes([a] * 5), {})

    def test_une_alerte_par_serie(self):
        a = collecte.texte_avertissements(["w"])
        self.assertFalse(collecte.serie_interrompue("w", [a]))
        self.assertFalse(collecte.serie_interrompue("w", []))
        self.assertTrue(collecte.serie_interrompue("w", [a, None]))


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
