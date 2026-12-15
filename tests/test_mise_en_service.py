"""Onboarding prompt (visum#342): the pure verdict over measured sources, the SQLite read service, and the
`welcome` / `brief --today` / `to-handle` wiring (JSON keys and text screens). Offline, synthetic fixtures only:
invented names, `@example.com` addresses, in-memory migrated databases, no network, no real account."""
import configparser
import sqlite3
import unittest
from unittest import mock

from assistant import cli, i18n, services_accueil as acc, services_etat as se, services_mise_en_service as smes, \
    services_vues as sv, sortie
from assistant.cli import Contexte
from assistant.noyau import depot, mise_en_service as pur, temps

NOW = "2026-12-10T10:00:00Z"


def setUpModule():
    temps.configurer("Europe/Paris")


def tearDownModule():
    temps.configurer(None)


def _source(**surcharge):
    source = {"compte": "boite-1", "connecteur": "demo", "mis_en_service_le": "2026-12-08T10:05+01:00",
              "passes": 3, "messages": 12, "historique_initial": 9, "personnes": 4,
              "personnes_a_qualifier": 2, "groupes_a_decider": 0}
    source.update(surcharge)
    return source


class TestVerdict(unittest.TestCase):
    def tearDown(self):
        i18n.reinitialiser()

    def test_etiquette_passe_se_replie_sur_le_systeme(self):
        self.assertEqual(pur.systeme_depuis_etiquette("m365:teams"), "m365")
        self.assertEqual(pur.systeme_depuis_etiquette("gmail"), "gmail")
        self.assertIsNone(pur.systeme_depuis_etiquette(""))

    def test_source_fraiche_avec_travail_restant_est_en_attente(self):
        bloc = pur.evaluer([_source()], NOW)
        self.assertIsNotNone(bloc)
        self.assertEqual(bloc["etat"], "en_mise_en_service")
        self.assertEqual([s["compte"] for s in bloc["sources"]], ["boite-1"])
        entete = bloc["lignes"][0]
        self.assertIn("boite-1", entete)
        self.assertIn("12", entete)
        joined = "\n".join(bloc["lignes"])
        self.assertIn("person trust SLUG --level medium --reason", joined)
        self.assertIn("person fact SLUG --attribute owner_link --value", joined)
        self.assertIn("--source stated_by_owner --approval", joined)
        self.assertIn("person identity-add SLUG --phone", joined)
        self.assertIn("message show ID", joined)
        self.assertIn("message qualify ID --topic SLUG", joined)

    def test_groupes_a_decider_ajoutent_le_pas_suivi(self):
        joined = "\n".join(pur.evaluer([_source(groupes_a_decider=1)], NOW)["lignes"])
        self.assertIn("follow set --conversation ID --level LEVEL --approval", joined)

    def test_travail_fait_la_notification_disparait(self):
        self.assertIsNone(pur.evaluer([_source(personnes_a_qualifier=0)], NOW))

    def test_source_ancienne_ne_genere_jamais_de_faux_positif(self):
        vieille = _source(mis_en_service_le="2025-12-10T10:00+01:00")
        self.assertIsNone(pur.evaluer([vieille], NOW))

    def test_fenetre_exacte_puis_expiration(self):
        borne = _source(mis_en_service_le="2026-11-10T11:00+01:00")      # exactly FENETRE_JOURS before NOW
        self.assertIsNotNone(pur.evaluer([borne], NOW))
        apres = _source(mis_en_service_le="2026-11-09T11:00+01:00")
        self.assertIsNone(pur.evaluer([apres], NOW))

    def test_nouveau_connecteur_sur_base_qualifiee_ne_signale_que_lui(self):
        ancienne = _source(compte="boite-ancienne", mis_en_service_le="2025-01-05T10:00+01:00",
                           personnes_a_qualifier=0)
        bloc = pur.evaluer([ancienne, _source()], NOW)
        self.assertEqual([s["compte"] for s in bloc["sources"]], ["boite-1"])

    def test_compte_jamais_collecte_est_en_attente(self):
        bloc = pur.evaluer([_source(passes=0, messages=0, historique_initial=0, personnes=0,
                                    personnes_a_qualifier=0)], NOW)
        self.assertIsNotNone(bloc)
        self.assertIn("no collection pass", bloc["lignes"][0])

    def test_horloge_en_avance_reste_frais(self):
        future = _source(mis_en_service_le="2026-12-12T10:00+01:00")
        self.assertIsNotNone(pur.evaluer([future], NOW))

    def test_base_vierge_recente_puis_expiree(self):
        bloc = pur.evaluer([], NOW, vierge_le="2026-12-09T10:00+01:00")
        self.assertIsNotNone(bloc)
        self.assertEqual(bloc["sources"], [])
        self.assertIn("has not started", bloc["lignes"][0])
        self.assertIsNone(pur.evaluer([], NOW, vierge_le="2026-09-01T10:00+02:00"))
        self.assertIsNone(pur.evaluer([], NOW))


class TestServiceLecture(unittest.TestCase):
    def setUp(self):
        self.con = sqlite3.connect(":memory:", isolation_level=None)
        self.con.row_factory = sqlite3.Row
        depot.migrer(self.con)
        self.ctx = Contexte(configparser.ConfigParser(), maintenant=lambda: NOW)

    def tearDown(self):
        self.con.close()
        i18n.reinitialiser()

    def _inserer(self, sql, params=()):
        return self.con.execute(sql, params).lastrowid

    def _base_fraiche(self, avec_groupe=False):
        espace = self._inserer("INSERT INTO espace (slug, nom, cree_le) VALUES ('pro','Pro','2026-12-08T09:00:00Z')")
        compte = self._inserer("INSERT INTO compte (slug, espace_id, provider, cree_le) "
                               "VALUES ('boite-1', ?, 'demo', '2026-12-08T09:00:00Z')", (espace,))
        passe = self._inserer("INSERT INTO passe (debut, fin, connecteur, compte_id, mode, cree_le) VALUES "
                              "('2026-12-08T09:05:00Z','2026-12-08T09:06:00Z','demo',?, 'reel','2026-12-08T09:05:00Z')",
                              (compte,))
        titulaire = self._inserer("INSERT INTO personne (slug, nom, est_titulaire, cree_le) "
                                  "VALUES ('titulaire','Owner Example',1,'2026-12-08T09:00:00Z')")
        contact = self._inserer("INSERT INTO personne (slug, nom, cree_le) "
                                "VALUES ('contact-one','Nadia Essai','2026-12-08T09:05:00Z')")
        canal = self._inserer("INSERT INTO canal (systeme, type, ref_externe, titre, compte_id, cree_le) VALUES "
                              "('demo','chat_1a1','ref-1','Nadia Essai',?,'2026-12-08T09:05:00Z')", (compte,))
        message = self._inserer("INSERT INTO message (canal_id, ref_message, auteur_personne_id, auteur_nom, "
                                "recu_le, objet, corps_texte, statut, passe_id, emetteur, cree_le) VALUES "
                                "(?,'ref-msg-1',?,'Nadia Essai','2026-12-01T09:00:00Z','Hi','Bonjour','clos',?,'autrui',"
                                "'2026-12-08T09:05:00Z')", (canal, contact, passe))
        self._inserer("INSERT INTO message_statut (message_id, statut, le, par, raison) VALUES "
                      "(?,'nouveau','2026-12-08T09:05:00Z','code','collecte')", (message,))
        self._inserer("INSERT INTO message_statut (message_id, statut, le, par, raison) VALUES "
                      "(?,'clos','2026-12-08T09:05:00Z','code','seeding')", (message,))
        if avec_groupe:
            groupe = self._inserer("INSERT INTO canal (systeme, type, ref_externe, titre, compte_id, cree_le) "
                                   "VALUES ('demo','chat_groupe','ref-g','Team',?,'2026-12-08T09:05:00Z')", (compte,))
            self._inserer("INSERT INTO message (canal_id, ref_message, auteur_personne_id, auteur_nom, recu_le, "
                          "corps_texte, statut, passe_id, emetteur, cree_le) VALUES "
                          "(?,'ref-msg-2',?,'Nadia Essai','2026-12-09T09:00:00Z','Bonjour','a_lire',?,'autrui',"
                          "'2026-12-09T09:00:00Z')", (groupe, contact, passe))
        return {"compte": compte, "titulaire": titulaire, "contact": contact}

    def test_fraiche_installee_derive_depuis_les_tables(self):
        ids = self._base_fraiche()
        bloc = smes.bloc(self.con, NOW)
        self.assertIsNotNone(bloc)
        (source,) = bloc["sources"]
        self.assertEqual(source["compte"], "boite-1")
        self.assertEqual(source["connecteur"], "demo")
        self.assertEqual(source["passes"], 1)
        self.assertEqual(source["messages"], 1)
        self.assertEqual(source["historique_initial"], 1)
        self.assertEqual(source["personnes"], 1)
        self.assertEqual(source["personnes_a_qualifier"], 1)
        self.assertEqual(source["groupes_a_decider"], 0)
        self.assertEqual(source["age_jours"], 2)
        self.assertIn("2026-12-08", source["mis_en_service_le"])
        self.assertEqual(ids["contact"], 2)

    def test_groupe_sans_decision_compte_sur_la_source(self):
        self._base_fraiche(avec_groupe=True)
        (source,) = smes.bloc(self.con, NOW)["sources"]
        self.assertEqual(source["groupes_a_decider"], 1)

    def test_une_fois_qualifie_le_bloc_disparait(self):
        ids = self._base_fraiche()
        self._inserer("INSERT INTO confiance (personne_id, niveau, valide_du) VALUES (?, 'moyenne', "
                      "'2026-12-09T10:00:00Z')", (ids["contact"],))
        self._inserer("INSERT INTO fait_personne (personne_id, attribut, valeur, source, valide_du) VALUES "
                      "(?, 'lien_titulaire', 'colleague', 'dit_titulaire', '2026-12-09T10:00:00Z')",
                      (ids["contact"],))
        self.assertIsNone(smes.bloc(self.con, NOW))

    def test_base_vierge(self):
        self.con.execute("UPDATE reglage SET cree_le='2026-12-09T09:00:00Z'")
        bloc = smes.bloc(self.con, NOW)
        self.assertIsNotNone(bloc)
        self.assertEqual(bloc["sources"], [])
        self.assertTrue(bloc["vierge"])

    def test_canal_ancien_passe_recente_ne_signale_pas(self):
        # Migrated base: the channel (and its history) long predates the passes typed by account — the
        # commissioning is the earliest measured existence, so a recent typed pass must not re-declare
        # the source freshly commissioned (zero false positive, contact still unqualified).
        self._base_fraiche()
        self.con.execute("UPDATE canal SET cree_le='2025-01-05T09:00:00Z'")
        self.assertIsNone(smes.bloc(self.con, NOW))

    def test_compte_inactif_ne_signale_jamais(self):
        self._base_fraiche()
        self.con.execute("UPDATE compte SET actif=0")
        self.assertIsNone(smes.bloc(self.con, NOW))

    def test_provider_suffixe_ne_cree_pas_de_source_fantome(self):
        # visum#376: an active account whose provider carries a `:teams` suffix must match its own
        # real passes (connecteur `m365:teams`) instead of spawning a phantom 0-pass source.
        espace = self._inserer("INSERT INTO espace (slug, nom, cree_le) VALUES ('pro','Pro','2026-12-08T09:00:00Z')")
        compte = self._inserer("INSERT INTO compte (slug, espace_id, provider, cree_le) "
                               "VALUES ('boite-teams', ?, 'm365:teams', '2026-12-08T09:00:00Z')", (espace,))
        self._inserer("INSERT INTO passe (debut, fin, connecteur, compte_id, mode, cree_le) VALUES "
                      "('2026-12-08T09:05:00Z','2026-12-08T09:06:00Z','m365:teams',?, 'reel','2026-12-08T09:05:00Z')",
                      (compte,))
        sources = smes._sources(self.con, NOW)
        self.assertEqual(len(sources), 1)
        self.assertEqual(sources[0]["connecteur"], "m365")
        self.assertEqual(sources[0]["passes"], 1)
        self.assertEqual(sources[0]["personnes_a_qualifier"], 0)
        self.assertEqual(sources[0]["groupes_a_decider"], 0)
        self.assertIsNone(smes.bloc(self.con, NOW))

    def test_lecture_ne_modifie_rien(self):
        self._base_fraiche()
        avant = self.con.execute("SELECT COUNT(*) AS n FROM historique").fetchone()["n"]
        smes.bloc(self.con, NOW)
        accueil = self._accueil()
        self.assertIn("mise_en_service", accueil)
        apres = self.con.execute("SELECT COUNT(*) AS n FROM historique").fetchone()["n"]
        self.assertEqual(apres, avant)

    def _accueil(self):
        with mock.patch.object(acc, "titres_git", return_value=None):
            return acc.cmd_accueil(self.con, {"court": True}, self.ctx)

    def test_welcome_json_et_texte(self):
        self._base_fraiche()
        en = sortie.traduire(self._accueil())
        self.assertIn("onboarding", en)
        self.assertNotIn("mise_en_service", en)
        self.assertEqual(en["onboarding"]["state"], "onboarding_pending")
        (source,) = en["onboarding"]["sources"]
        self.assertEqual(source["account"], "boite-1")
        self.assertIn("commissioned_at", source)
        self.assertEqual(source["initial_history"], 1)
        self.assertEqual(source["people_to_qualify"], 1)
        texte = "\n".join(cli.rendre_texte(en))
        self.assertIn("Onboarding pending for boite-1", texte)

    def test_brief_today_json_et_texte(self):
        self._base_fraiche()
        donnees = sv.vue_jour(self.con, self.ctx)
        self.assertIn("mise_en_service", donnees)
        en = sortie.traduire(donnees)
        self.assertEqual(en["onboarding"]["state"], "onboarding_pending")
        lignes = sv.texte(donnees, NOW)
        joined = "\n".join(lignes)
        self.assertIn("Onboarding pending", joined)
        self.assertIn("boite-1", joined)

    def test_to_handle_json_et_texte(self):
        self._base_fraiche()
        donnees = se.a_traiter(self.con, {}, self.ctx)
        self.assertIn("mise_en_service", donnees)
        en = sortie.traduire(donnees)
        self.assertEqual(en["onboarding"]["state"], "onboarding_pending")
        lignes = se.texte_a_traiter(donnees, NOW)
        self.assertIn("Onboarding pending", lignes[0])
        self.assertIn("boite-1", "\n".join(lignes))

    def test_rien_a_signaler_sur_base_qualifiee(self):
        ids = self._base_fraiche()
        self._inserer("INSERT INTO confiance (personne_id, niveau, valide_du) VALUES (?, 'haute', "
                      "'2026-12-09T10:00:00Z')", (ids["contact"],))
        self._inserer("INSERT INTO fait_personne (personne_id, attribut, valeur, source, valide_du) VALUES "
                      "(?, 'fonction', 'PM', 'dit_titulaire', '2026-12-09T10:00:00Z')", (ids["contact"],))
        self.assertNotIn("mise_en_service", self._accueil())
        self.assertNotIn("mise_en_service", sv.vue_jour(self.con, self.ctx))
        self.assertNotIn("mise_en_service", se.a_traiter(self.con, {}, self.ctx))


if __name__ == "__main__":
    unittest.main()
