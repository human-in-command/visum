"""Personal settings (visum#166): the list, the checks, and which value wins. Pure: no database, no network."""
import configparser
import types
import unittest

from assistant import config, services_reglages
from assistant.erreurs import ErreurUsage
from assistant.noyau import depot, espaces, points, reglages, suivi


def _conf(texte=""):
    c = configparser.ConfigParser()
    c.read_dict(config.DEFAUTS)
    c.read_string(texte)
    return c


def _ligne(conf, poses, nom, espace=None):
    return next(((v, o) for r, e, v, o in reglages.lignes(conf, poses) if (r.nom, e) == (nom, espace)), None)


class TestListe(unittest.TestCase):
    def test_built_in_values_are_the_defaults_shown(self):
        for r, espace, valeur, origine in reglages.lignes(_conf(), {}):
            self.assertIsNone(espace)
            self.assertEqual((valeur, origine), (r.defaut, "default"), r.nom)
            self.assertEqual(reglages.analyser(r, r.defaut), r.defaut)

    def test_nothing_that_widens_the_sends(self):
        for nom in ("phase", "auto_suspendu", "mode_collecte", "titulaire_nom", "adresses_titulaire", "envoi_mode"):
            self.assertNotIn(nom, reglages.PAR_NOM)
        for r in reglages.REGLAGES:
            if r.ini:
                self.assertIn(r.ini[0], ("collecte", "checkpoints", "case"), r.nom)
            for c in r.ini_espace or ():
                self.assertIn(c, ("heure_debut", "heure_fin", "jours_ouvres_seulement", "checkpoint_times"))

    def test_a_set_value_never_takes_the_key_of_a_guardrail(self):
        for cle in depot.REGLAGES_DEFAUT:
            self.assertFalse(cle.startswith(reglages.PREFIXE), cle)
        self.assertEqual(reglages.cle("wake_hours", "home"), "setting.wake_hours@home")


class TestValeurs(unittest.TestCase):
    def test_accepted(self):
        for nom, texte, valeur in (("wake_hours", "8h - 20h", "8-20"), ("wake_hours", "0-24", "0-24"),
                                   ("wake_days", "MON-SUN", "mon-sun"),
                                   ("checkpoint_times", "13h 8:30", "08:30, 13:00"),
                                   ("quiet_minutes", "0", "0"), ("reply_late_days", "03", "3")):
            self.assertEqual(reglages.analyser(reglages.PAR_NOM[nom], texte), valeur)

    def test_refused(self):
        for nom, texte in (("wake_hours", "20-8"), ("wake_hours", "8-25"), ("wake_hours", "8"), ("wake_days", "sat"),
                           ("checkpoint_times", ""), ("checkpoint_times", "noon"), ("quiet_minutes", "31"),
                           ("quiet_minutes", "-1"), ("group_active_days", "0"), ("reply_late_days", "2.5")):
            with self.assertRaises(ValueError, msg=(nom, texte)):
                reglages.analyser(reglages.PAR_NOM[nom], texte)

    def test_stored_values_that_mean_nothing_are_left_out(self):
        self.assertEqual(reglages.depuis_cles({
            "setting.quiet_minutes": "5", "setting.quiet_minutes@home": "5", "setting.unknown": "1",
            "setting.wake_hours": "x", "setting.wake_hours@home": "9-22", "phase": "adoption"}),
            {("quiet_minutes", None): "5", ("wake_hours", "home"): "9-22"})


class TestPriorite(unittest.TestCase):
    def test_set_then_ini_then_default(self):
        ini = _conf("[case]\nwaiting_owner_days = 8\n")
        self.assertEqual(_ligne(_conf(), {}, "case_late_days"), ("5", "default"))
        self.assertEqual(_ligne(ini, {}, "case_late_days"), ("8", "assistant.ini"))
        poses = {("case_late_days", None): "3"}
        self.assertEqual(_ligne(ini, poses, "case_late_days"), ("3", "set"))
        self.assertEqual(reglages.appliquer(ini, poses).get("case", "waiting_owner_days"), "3")
        self.assertEqual(ini.get("case", "waiting_owner_days"), "8")        # the file's own values are kept for `reset`

    def test_one_space(self):
        conf = _conf("[espace.home]\nheure_fin = 22\n[espace.work]\n[compte.a]\nespace = home\nprovider = gmail\n")
        self.assertEqual(_ligne(conf, {}, "wake_hours", "home"), ("8-22", "assistant.ini"))
        self.assertIsNone(_ligne(conf, {}, "wake_hours", "work"))
        poses = {("wake_hours", None): "9-18", ("wake_days", "home"): "mon-sun", ("checkpoint_times", "home"): "19:00",
                 ("wake_hours", "gone"): "1-2"}
        self.assertIsNone(_ligne(conf, poses, "wake_hours", "home"))       # the general set value wins over the file
        self.assertEqual(_ligne(conf, poses, "wake_days", "home"), ("mon-sun", "set"))
        applique = reglages.appliquer(conf, poses)
        self.assertEqual(espaces.fenetre(applique), (9, 18, True))
        home = {e["slug"]: e for e in espaces.lire_config(applique)[0]}["home"]
        self.assertEqual((home["heure_fin"], home["jours_ouvres_seulement"]), (None, False))
        self.assertEqual(points.resoudre("a", tab=points.lire(applique))["times"], ((19, 0),))
        self.assertFalse(applique.has_section("espace.gone"))

    def test_a_value_set_for_all_wins_over_the_file_of_each_space(self):
        conf = _conf("[espace.home]\nheure_debut = 7\nheure_fin = 23\njours_ouvres_seulement = 0\ncheckpoint_times = 19:00\n"
                     "[espace.work]\nheure_debut = 7\nheure_fin = 23\njours_ouvres_seulement = 0\n"
                     "checkpoint_times = 10:00\n[compte.a]\nespace = home\ncheckpoint_times = 21:00\n"
                     "[compte.b]\nespace = work\n")
        poses = {("wake_hours", None): "9-19", ("wake_days", None): "mon-fri", ("checkpoint_times", None): "08:00"}

        def lire(p):
            applique = reglages.appliquer(conf, p)
            general, horaires, sortie = espaces.fenetre(applique), points.lire(applique), {}
            for e in espaces.lire_config(applique)[0]:
                propre = (e["heure_debut"], e["heure_fin"], e["jours_ouvres_seulement"])
                sortie[e["slug"]] = tuple(g if v is None else v for v, g in zip(propre, general))
            return sortie, [points.resoudre(c, tab=horaires)["times"] for c in "ab"]

        self.assertEqual(lire(poses), ({"home": (9, 19, True), "work": (9, 19, True)}, [((8, 0),), ((8, 0),)]))
        # a space with its own set value keeps it
        poses.update({("wake_hours", "home"): "6-22", ("wake_days", "home"): "mon-sun", ("checkpoint_times", "home"): "20:00"})
        self.assertEqual(lire(poses), ({"home": (6, 22, False), "work": (9, 19, True)}, [((20, 0),), ((8, 0),)]))
        self.assertEqual(_ligne(conf, poses, "wake_hours", "home"), ("6-22", "set"))
        self.assertIsNone(_ligne(conf, poses, "wake_hours", "work"))
        # `reset`: back to the file
        self.assertEqual(lire({}), ({"home": (7, 23, False), "work": (7, 23, False)}, [((21, 0),), ((10, 0),)]))

    def test_general_days(self):
        applique = reglages.appliquer(_conf(), {("wake_days", None): "mon-sun"})
        self.assertEqual(espaces.fenetre(applique), (8, 20, False))
        self.assertEqual(_ligne(applique, {}, "wake_days"), ("mon-sun", "assistant.ini"))


class TestEnService(unittest.TestCase):
    def tearDown(self):
        reglages.configurer()

    def test_whole_numbers(self):
        self.assertEqual((reglages.entier("quiet_minutes"), reglages.entier("reply_late_days")), (2, 2))
        reglages.configurer({("quiet_minutes", None): "5"})
        self.assertEqual(reglages.entier("quiet_minutes"), 5)

    def test_active_group(self):
        ecrit, recu = "2026-11-01T08:00:00Z", "2026-12-01T08:00:00Z"
        self.assertTrue(suivi.participe(ecrit, recu))
        self.assertFalse(suivi.participe(ecrit, recu, 20))


class TestCommande(unittest.TestCase):
    def test_unknown_name_or_space_is_refused(self):
        ctx = types.SimpleNamespace(conf_fichier=_conf("[espace.home]\n"))
        for args in ({"nom": "phase"}, {"nom": "auto_suspendu"}, {"nom": "quiet_minutes", "espace": "home"},
                     {"nom": "wake_hours", "espace": "nowhere"}):
            with self.assertRaises(ErreurUsage, msg=args):
                services_reglages._visee(ctx, args)
        self.assertEqual(services_reglages._visee(ctx, {"nom": "wake_hours", "espace": "home"})[1], "home")

    def test_invalid_value_is_refused_before_any_write(self):
        ctx = types.SimpleNamespace(conf_fichier=_conf())
        with self.assertRaises(ErreurUsage):
            services_reglages.cmd_poser(None, {"nom": "quiet_minutes", "valeur": "200"}, ctx)


if __name__ == "__main__":
    unittest.main()
