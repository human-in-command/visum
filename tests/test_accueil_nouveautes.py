"""Pure unit tests for `welcome` what's-new selection and formatting (visum#57): no database, no network, no real git."""
import subprocess
import unittest
from unittest import mock

from assistant import i18n, services_accueil as acc, sortie
from assistant.noyau import nouveautes as nv


class TestVersionsNouveautes(unittest.TestCase):
    def test_normalisation_et_tag(self):
        self.assertEqual(nv.normaliser_version("0.4.1"), "0.4.1")
        self.assertEqual(nv.normaliser_version("v0.4.1"), "0.4.1")
        self.assertEqual(nv.normaliser_version(" V1.2.3 "), "1.2.3")
        self.assertIsNone(nv.normaliser_version(None))
        self.assertIsNone(nv.normaliser_version("   "))
        self.assertEqual(nv.tag_version("0.4.1"), "v0.4.1")
        self.assertEqual(nv.tag_version("v0.4.1"), "v0.4.1")
        self.assertIsNone(nv.tag_version(""))

    def test_comparaison_semver(self):
        self.assertTrue(nv.est_plus_recente("0.5.0", "0.4.1"))
        self.assertTrue(nv.est_plus_recente("v0.5.0", "v0.4.1"))
        self.assertTrue(nv.est_plus_recente("0.10.0", "0.9.9"))
        self.assertTrue(nv.est_plus_recente("1.0.0", "0.99.99"))
        self.assertTrue(nv.est_plus_recente("0.5.0", "0.5.0-rc1"))
        self.assertTrue(nv.est_plus_recente("0.5.0-rc1", "0.4.1"))
        self.assertFalse(nv.est_plus_recente("0.4.1", "0.4.1"))
        self.assertFalse(nv.est_plus_recente("0.4.0", "0.4.1"))
        self.assertFalse(nv.est_plus_recente("0.4.1", None))
        self.assertFalse(nv.est_plus_recente("0.4.1", ""))
        self.assertFalse(nv.est_plus_recente("dev", "0.4.1"))


class TestSelectionTitres(unittest.TestCase):
    def test_filtre_types_et_cassants_en_tete(self):
        titres = [
            "docs: refresh install guide (#61)",
            "feat: add hybrid search coverage (#47) (#48)",
            "chore: release 0.5.0 (#70)",
            "fix: prevent duplicate send reservation (#50)",
            "refactor!: drop legacy config section (#52)",
            "ci: tighten workflow permissions (#53)",
            "perf: speed up mailbox cursor lookup (#54)",
            "feat!: require explicit recipients on mail forward (#55)",
            "test: add offline regression fixtures",
            "#42: legacy commit subject before convention",
            "Release 0.4.0 (#55)",
            "FEAT: uppercase prefix is ignored (#56)",
            "alert!: unknown type is ignored (#57)",
            "",
            "   ",
        ]
        selection, total = nv.selectionner_titres(titres)
        self.assertEqual(total, 5)
        self.assertEqual(selection, [
            "refactor!: drop legacy config section (#52)",
            "feat!: require explicit recipients on mail forward (#55)",
            "feat: add hybrid search coverage (#47)",
            "fix: prevent duplicate send reservation (#50)",
            "perf: speed up mailbox cursor lookup (#54)",
        ])

    def test_retire_numero_pr_ajoute_au_squash(self):
        self.assertEqual(
            nv.nettoyer_titre("feat: show what is new since the version last welcomed (#57) (#63)"),
            "feat: show what is new since the version last welcomed (#57)",
        )
        self.assertEqual(
            nv.nettoyer_titre("refactor!: drop legacy config (#52) (#64)"),
            "refactor!: drop legacy config (#52)",
        )
        self.assertEqual(
            nv.nettoyer_titre("feat: combine rules (#12, #13) (#65)"),
            "feat: combine rules (#12, #13)",
        )
        # Single `(#N)` (no prior issue in parentheses) stays untouched.
        self.assertEqual(
            nv.nettoyer_titre("fix: prevent duplicate send reservation (#50)"),
            "fix: prevent duplicate send reservation (#50)",
        )
        self.assertEqual(
            nv.nettoyer_titre("refactor!: drop legacy format (#64)"),
            "refactor!: drop legacy format (#64)",
        )
        self.assertEqual(
            nv.nettoyer_titre("feat: handle (optional) flag (#65)"),
            "feat: handle (optional) flag (#65)",
        )
        self.assertEqual(
            nv.nettoyer_titre("feat: no issue number"),
            "feat: no issue number",
        )
        # Applied through selectionner_titres as well.
        selection, total = nv.selectionner_titres([
            "feat: show what is new (#57) (#63)",
            "fix!: strict check (#58) (#64)",
            "refactor!: drop old helper (#65)",
        ])
        self.assertEqual(total, 3)
        self.assertEqual(selection, [
            "fix!: strict check (#58)",
            "refactor!: drop old helper (#65)",
            "feat: show what is new (#57)",
        ])

    def test_plafond_15_lignes_cassants_conserves_en_tete(self):
        titres = ["feat: feature %d (#%d)" % (i, i) for i in range(1, 18)]
        titres.insert(10, "fix!: breaking fix one (#100)")
        titres.append("docs!: breaking doc migration (#101)")
        selection, total = nv.selectionner_titres(titres)
        self.assertEqual(total, 19)
        self.assertEqual(len(selection), 15)
        self.assertEqual(selection[0], "fix!: breaking fix one (#100)")
        self.assertEqual(selection[1], "docs!: breaking doc migration (#101)")
        self.assertEqual(selection[2], "feat: feature 1 (#1)")
        self.assertEqual(selection[-1], "feat: feature 13 (#13)")


class TestFormatageSection(unittest.TestCase):
    def tearDown(self):
        i18n.reinitialiser()

    def test_aucune_section_si_meme_version_ou_absente(self):
        self.assertIsNone(nv.section(None, "0.4.1", titres=["feat: x (#1)"]))
        self.assertIsNone(nv.section("0.4.1", "0.4.1", titres=["feat: x (#1)"]))
        self.assertIsNone(nv.section("0.5.0", "0.4.1", titres=["feat: x (#1)"]))
        self.assertIsNone(nv.section("0.4.1", "0.4.1", titres=["feat: x (#1)"], court=True))

    def test_section_complete_avec_titres_en_et_fr(self):
        titres = [
            "docs: tweak readme",
            "feat: show what is new (#57)",
            "fix!: rename flag (#58)",
        ]
        i18n.configurer("en")
        bloc_en = nv.section("0.4.0", "0.5.0", titres=titres, court=False)
        self.assertEqual(bloc_en["titre"], "New since v0.4.0")
        self.assertEqual(bloc_en["depuis"], "0.4.0")
        self.assertEqual(bloc_en["version"], "0.5.0")
        self.assertEqual(bloc_en["comparaison"], "https://github.com/human-in-command/visum/compare/v0.4.0...v0.5.0")
        self.assertEqual(bloc_en["note_de_version"], "https://github.com/human-in-command/visum/releases/tag/v0.5.0")
        self.assertEqual(bloc_en["changements"], ["fix!: rename flag (#58)", "feat: show what is new (#57)"])
        self.assertEqual(bloc_en["total"], 2)
        self.assertNotIn("tronque", bloc_en)

        traduit = sortie.traduire({"nouveautes": bloc_en, "version_installee": "0.5.0", "version_vue": "0.4.0"})
        self.assertIn("new_since", traduit)
        self.assertEqual(traduit["installed_version"], "0.5.0")
        self.assertEqual(traduit["last_welcomed_version"], "0.4.0")
        self.assertEqual(set(traduit["new_since"]),
                         {"title", "since", "version", "compare_url", "release_url", "changes", "total"})

        i18n.configurer("fr")
        bloc_fr = nv.section("0.4.0", "0.5.0", titres=titres, court=False)
        self.assertEqual(bloc_fr["titre"], "Nouveautés depuis v0.4.0")

    def test_section_complete_tronquee_au_dela_de_15(self):
        titres = ["feat: item %d (#%d)" % (i, i) for i in range(1, 20)]
        bloc = nv.section("0.4.0", "0.5.0", titres=titres, court=False)
        self.assertEqual(len(bloc["changements"]), 15)
        self.assertEqual(bloc["total"], 19)
        self.assertTrue(bloc["tronque"])

    def test_sans_clone_git_liens_seulement(self):
        i18n.configurer("en")
        bloc = nv.section("0.4.0", "0.5.0", titres=None, court=False)
        self.assertEqual(bloc["comparaison"], "https://github.com/human-in-command/visum/compare/v0.4.0...v0.5.0")
        self.assertEqual(bloc["note_de_version"], "https://github.com/human-in-command/visum/releases/tag/v0.5.0")
        self.assertNotIn("changements", bloc)
        self.assertNotIn("total", bloc)

    def test_clone_git_sans_titre_retenu_liens_seulement(self):
        bloc = nv.section("0.4.0", "0.5.0", titres=["docs: fix typo", "chore: release 0.5.0"], court=False)
        self.assertEqual(bloc["comparaison"], "https://github.com/human-in-command/visum/compare/v0.4.0...v0.5.0")
        self.assertNotIn("changements", bloc)

    def test_welcome_short_en_et_fr(self):
        titres_18 = ["feat: change %d (#%d)" % (i, i) for i in range(1, 19)]
        i18n.configurer("en")
        self.assertEqual(
            nv.section("0.4.0", "0.5.0", titres=titres_18, court=True),
            "Visum v0.5.0: 18 changes since your last welcome (v0.4.0), run `visum welcome`",
        )
        self.assertEqual(
            nv.section("0.4.0", "0.5.0", titres=["fix: one bug (#12)"], court=True),
            "Visum v0.5.0: 1 change since your last welcome (v0.4.0), run `visum welcome`",
        )
        self.assertEqual(
            nv.section("0.4.0", "0.5.0", titres=None, court=True),
            "Visum v0.5.0: updated since your last welcome (v0.4.0), run `visum welcome`",
        )

        i18n.configurer("fr")
        self.assertEqual(
            nv.section("0.4.0", "0.5.0", titres=titres_18, court=True),
            "Visum v0.5.0 : 18 changements depuis ton dernier accueil (v0.4.0), lance `visum welcome`",
        )
        self.assertEqual(
            nv.section("0.4.0", "0.5.0", titres=["fix: one bug (#12)"], court=True),
            "Visum v0.5.0 : 1 changement depuis ton dernier accueil (v0.4.0), lance `visum welcome`",
        )
        self.assertEqual(
            nv.section("0.4.0", "0.5.0", titres=None, court=True),
            "Visum v0.5.0 : mis à jour depuis ton dernier accueil (v0.4.0), lance `visum welcome`",
        )


class TestIntegrationPureAccueil(unittest.TestCase):
    def tearDown(self):
        i18n.reinitialiser()

    def test_titres_git_hors_clone_ne_lance_pas_git(self):
        with mock.patch("assistant.services_accueil.os.path.exists", return_value=False), \
                mock.patch("assistant.services_accueil.subprocess.run") as run_mock:
            self.assertIsNone(acc.titres_git("0.4.0", "0.5.0", racine="/opt/visum"))
            run_mock.assert_not_called()

    def test_titres_git_clone_succes_et_echec(self):
        ok = subprocess.CompletedProcess(["git"], 0, stdout="feat: a (#1)\nfix: b (#2)\n", stderr="")
        with mock.patch("assistant.services_accueil.os.path.exists", return_value=True), \
                mock.patch("assistant.services_accueil.subprocess.run", return_value=ok) as run_mock:
            self.assertEqual(acc.titres_git("0.4.0", "0.5.0", racine="/opt/visum"), ["feat: a (#1)", "fix: b (#2)"])
            self.assertEqual(run_mock.call_args.args[0], ["git", "log", "v0.4.0..v0.5.0", "--format=%s"])

        ko = subprocess.CompletedProcess(["git"], 128, stdout="", stderr="unknown revision")
        with mock.patch("assistant.services_accueil.os.path.exists", return_value=True), \
                mock.patch("assistant.services_accueil.subprocess.run", return_value=ko):
            self.assertIsNone(acc.titres_git("0.4.0", "0.5.0", racine="/opt/visum"))

        with mock.patch("assistant.services_accueil.os.path.exists", return_value=True), \
                mock.patch("assistant.services_accueil.subprocess.run", side_effect=OSError("no git")):
            self.assertIsNone(acc.titres_git("0.4.0", "0.5.0", racine="/opt/visum"))

    def test_gerer_version_vue_cycle_complet_sans_base(self):
        etat = {}
        ecritures = []
        appels_git = []

        def lire(_con, cle):
            return etat.get(cle)

        def ecrire(_con, cle, valeur, par):
            etat[cle] = valeur
            ecritures.append((cle, valeur, par))

        def lire_git(va, vb):
            appels_git.append((va, vb))
            return ["feat: show what is new (#57)", "perf: faster index (#58)"]

        # 1. First welcome on a fresh database: no "new since" section, records installed version.
        self.assertIsNone(acc.gerer_version_vue(None, court=False, par="assistant",
                                                lire=lire, ecrire=ecrire, lire_git=lire_git, version="0.4.0"))
        self.assertEqual(etat[nv.CLE_VERSION_VUE], "0.4.0")
        self.assertEqual(len(ecritures), 1)
        self.assertEqual(appels_git, [])

        # 2. After upgrade, `welcome --short` shows one-line notice and does NOT update stored version.
        i18n.configurer("en")
        court_txt = acc.gerer_version_vue(None, court=True, par="assistant",
                                          lire=lire, ecrire=ecrire, lire_git=lire_git, version="0.5.0")
        self.assertIn("Visum v0.5.0: 2 changes since your last welcome (v0.4.0)", court_txt)
        self.assertEqual(etat[nv.CLE_VERSION_VUE], "0.4.0")
        self.assertEqual(len(ecritures), 1)

        # 3. Full `welcome` shows the full section and updates stored version to 0.5.0.
        bloc = acc.gerer_version_vue(None, court=False, par="assistant",
                                     lire=lire, ecrire=ecrire, lire_git=lire_git, version="0.5.0")
        self.assertEqual(bloc["titre"], "New since v0.4.0")
        self.assertEqual(bloc["total"], 2)
        self.assertEqual(etat[nv.CLE_VERSION_VUE], "0.5.0")
        self.assertEqual(len(ecritures), 2)

        # 4. Subsequent `welcome` on the same version: no section, no write, no git call.
        appels_git.clear()
        self.assertIsNone(acc.gerer_version_vue(None, court=False, par="assistant",
                                                lire=lire, ecrire=ecrire, lire_git=lire_git, version="0.5.0"))
        self.assertEqual(len(ecritures), 2)
        self.assertEqual(appels_git, [])


class TestPreReleaseVersions(unittest.TestCase):
    def test_tag_version_pre_release_pep440_et_semver(self):
        self.assertEqual(nv.tag_version("0.22.0rc1"), "v0.22.0-rc.1")
        self.assertEqual(nv.tag_version("v0.22.0rc1"), "v0.22.0-rc.1")
        self.assertEqual(nv.tag_version("0.22.0rc2"), "v0.22.0-rc.2")
        self.assertEqual(nv.tag_version("0.22.0rc10"), "v0.22.0-rc.10")
        self.assertEqual(nv.tag_version("0.22.0-rc.1"), "v0.22.0-rc.1")
        self.assertEqual(nv.tag_version("0.22.0"), "v0.22.0")
        self.assertEqual(nv.tag_version("v0.22.0"), "v0.22.0")
        self.assertIsNone(nv.tag_version(""))

    def test_cle_version_ordre_rc_et_stable(self):
        self.assertLess(nv.cle_version("0.21.0"), nv.cle_version("0.22.0rc1"))
        self.assertEqual(nv.cle_version("0.22.0rc1"), nv.cle_version("0.22.0-rc.1"))
        self.assertLess(nv.cle_version("0.22.0rc1"), nv.cle_version("0.22.0rc2"))
        self.assertLess(nv.cle_version("0.22.0-rc.1"), nv.cle_version("0.22.0rc2"))
        self.assertLess(nv.cle_version("0.22.0rc2"), nv.cle_version("0.22.0"))
        self.assertGreater(nv.cle_version("0.22.0rc10"), nv.cle_version("0.22.0rc2"))
        self.assertEqual(nv.cle_version("0.22.0rc1"), (0, 22, 0, 0, (2, 1)))
        self.assertEqual(nv.cle_version("0.22.0"), (0, 22, 0, 1, ()))

    def test_est_plus_recente_rc_et_passage_stable(self):
        self.assertTrue(nv.est_plus_recente("0.22.0rc1", "0.21.0"))
        self.assertTrue(nv.est_plus_recente("0.22.0", "0.22.0rc2"))
        self.assertTrue(nv.est_plus_recente("0.22.0-rc.2", "0.22.0rc1"))
        self.assertFalse(nv.est_plus_recente("0.22.0rc1", "0.22.0-rc.1"))
        self.assertFalse(nv.est_plus_recente("0.22.0rc1", "0.22.0"))

    def test_liens_rc_vers_stable(self):
        urls = nv.liens("0.21.0", "0.22.0rc1")
        self.assertEqual(
            urls["comparaison"],
            "https://github.com/human-in-command/visum/compare/v0.21.0...v0.22.0-rc.1",
        )
        self.assertEqual(
            urls["note_de_version"],
            "https://github.com/human-in-command/visum/releases/tag/v0.22.0-rc.1",
        )
        urls_stable = nv.liens("0.22.0rc2", "0.22.0")
        self.assertEqual(
            urls_stable["comparaison"],
            "https://github.com/human-in-command/visum/compare/v0.22.0-rc.2...v0.22.0",
        )
        self.assertEqual(
            urls_stable["note_de_version"],
            "https://github.com/human-in-command/visum/releases/tag/v0.22.0",
        )
        section = nv.section("0.22.0rc2", "0.22.0", titres=None, court=False)
        self.assertEqual(section["note_de_version"],
                         "https://github.com/human-in-command/visum/releases/tag/v0.22.0")
        self.assertEqual(section["comparaison"],
                         "https://github.com/human-in-command/visum/compare/v0.22.0-rc.2...v0.22.0")


if __name__ == "__main__":
    unittest.main()
