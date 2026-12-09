"""Configurable checkpoints (visum#30): parsing, scope resolution (account > space > defaults), next checkpoints,
and the guarantee that with no configuration everything is identical to the hard-coded schedule it replaces.
Pure: no database, no server, no network."""
import configparser
import unittest
from datetime import datetime, timedelta, timezone

from assistant import collecte
from assistant.noyau import lecture, points, regles, temps


def _ancien_point_du_jour(dt_utc, tolerance_min=12):
    """The hard-coded version before visum#30, kept here as the reference."""
    p = temps.vers_local(dt_utc)
    if p.weekday() >= 5:
        return None
    for h in (8, 13, 17):
        ecart = (p.hour - h) * 60 + p.minute + p.second / 60
        if 0 <= ecart < tolerance_min:
            return f"{h}h"
    return None


def _ancien_point_courant(maintenant_iso):
    h = temps.vers_local(maintenant_iso).hour
    sonnes = [p for p in (8, 13, 17) if p <= h]
    return f"{sonnes[-1] if sonnes else 8}h"


def _ancien_jours_ouvres(iso, jours):
    d = temps.vers_local(iso).replace(tzinfo=None)
    while jours > 0:
        d += timedelta(days=1)
        if d.weekday() < 5:
            jours -= 1
    return temps.vers_utc_iso(temps.localiser(d))


def _conf(texte=""):
    c = configparser.ConfigParser()
    c.read_dict({"checkpoints": dict(points.TEXTE_DEFAUT)})
    c.read_string(texte)
    return c


PERSO = """
[espace.personal]
checkpoint_times = 19:00
checkpoint_days = mon-sun
checkpoint_weekly_review = sun 19:00
[compte.nadia-gmail]
espace = personal
[compte.marc-pro]
checkpoint_times = 12:30
"""


class TestNoConfigurationIsIdentical(unittest.TestCase):
    def setUp(self):
        points.configurer(points.lire(_conf()))

    def tearDown(self):
        points.configurer()

    def test_defaults(self):
        h = points.resoudre()
        self.assertEqual(h["times"], ((8, 0), (13, 0), (17, 0)))
        self.assertEqual(h["days"], (0, 1, 2, 3, 4))
        self.assertEqual(h["weekly_report"], (4, (17, 0)))
        self.assertEqual(h["weekly_review"], (4, (8, 0)))
        self.assertEqual(points.portees(), [(("default", None), h)])

    def test_every_minute_of_a_week_matches_the_old_schedule(self):
        debut = datetime(2026, 12, 7, tzinfo=timezone.utc)          # a Monday, then 8 days, minute by minute
        for i in range(0, 8 * 24 * 60, 1):
            t = temps.vers_utc_iso(debut + timedelta(minutes=i))
            self.assertEqual(temps.point_du_jour(t), _ancien_point_du_jour(t), t)
            self.assertEqual(temps.point_courant(t), _ancien_point_courant(t), t)

    def test_working_days_match(self):
        for jour in range(7, 15):
            t = "2026-12-%02dT10:00:00Z" % jour
            for n in (1, 3, 5):
                self.assertEqual(temps.ajouter_jours_ouvres(t, n), _ancien_jours_ouvres(t, n))

    def test_weekly_moments_match(self):
        self.assertTrue(lecture.est_revue_hebdo("8h", "2026-12-11T07:00:00Z"))           # #29: Friday 08:00
        self.assertFalse(lecture.est_revue_hebdo("17h", "2026-12-11T16:00:00Z"))
        self.assertTrue(points.est_hebdo("weekly_report", "17h", "2026-12-11T16:00:00Z"))  # Friday 17:00, as before
        self.assertFalse(points.est_hebdo("weekly_report", "17h", "2026-12-10T16:00:00Z"))
        self.assertEqual(points.premier_point(), "8h")

    def test_cli_values(self):
        for v in ("8h", "13h", "17h"):
            self.assertEqual(points.accepte(v), v)
        self.assertEqual(points.accepte("13:00"), "13h")
        self.assertEqual(points.accepte("current"), "courant")
        self.assertIsNone(points.accepte("19:00"))
        self.assertIsNone(points.accepte("noon"))

    def test_a_message_follows_the_default_schedule(self):
        paires = [({"id": 1, "compte_id": 4}, {}), ({"id": 2}, {})]
        self.assertEqual(collecte.du_point(paires, "13h", "2026-12-08T12:00:00Z", {4: points.resoudre()}), paires)


class TestParsing(unittest.TestCase):
    def test_values(self):
        self.assertEqual(points.heures("17:00, 08:00,13h"), ((8, 0), (13, 0), (17, 0)))
        self.assertEqual(points.jours("mon-fri"), (0, 1, 2, 3, 4))
        self.assertEqual(points.jours("fri-mon"), (0, 4, 5, 6))
        self.assertEqual(points.jours("sat, sun"), (5, 6))
        self.assertEqual(points.hebdo("sun 19:00"), (6, (19, 0)))
        self.assertEqual(points.etiquette((12, 30)), "12h30")
        self.assertEqual(points.texte_jours((0, 1, 2, 3, 4)), "mon-fri")

    def test_unreadable_values_are_refused(self):
        for cle, valeur in (("times", "25:00"), ("days", "monday-xyz"), ("weekly_report", "friday"), ("times", "")):
            with self.assertRaises(ValueError):
                points.analyser_horaire({cle: valeur}) if valeur else points.heures(valeur)


class TestScopes(unittest.TestCase):
    def setUp(self):
        self.tab = points.lire(_conf(PERSO))

    def test_account_over_space_over_defaults(self):
        gmail = points.resoudre("nadia-gmail", tab=self.tab)
        self.assertEqual(gmail["times"], ((19, 0),))
        self.assertEqual(gmail["days"], tuple(range(7)))
        self.assertEqual(gmail["weekly_review"], (6, (19, 0)))
        self.assertEqual(gmail["weekly_report"], (4, (17, 0)))                 # inherited from the defaults
        self.assertEqual(points.hebdo_hors_horaire(gmail), ["weekly_report"])   # never fires there
        pro = points.resoudre("marc-pro", tab=self.tab)
        self.assertEqual(pro["times"], ((12, 30),))
        self.assertEqual(pro["days"], (0, 1, 2, 3, 4))
        self.assertEqual(points.resoudre("kofi-unknown", tab=self.tab), points.resoudre(tab=self.tab))
        self.assertEqual([p for p, _ in points.portees(self.tab)],
                         [("default", None), ("space", "personal"), ("account", "marc-pro")])

    def test_a_message_is_shown_at_its_own_scope(self):
        par_compte = {1: points.resoudre("nadia-gmail", tab=self.tab), 2: points.resoudre(tab=self.tab)}
        paires = [({"id": 10, "compte_id": 1}, {}), ({"id": 11, "compte_id": 2}, {}), ({"id": 12}, {})]
        defaut = points.resoudre(tab=self.tab)
        self.assertEqual([m["id"] for m, _ in collecte.du_point(paires, "19h", "2026-12-13T18:00:00Z", par_compte,
                                                                 defaut)], [10])
        self.assertEqual([m["id"] for m, _ in collecte.du_point(paires, "13h", "2026-12-08T12:00:00Z", par_compte,
                                                                 defaut)], [11, 12])

    def test_next_checkpoints_across_days_and_time_zones(self):
        gmail = points.resoudre("nadia-gmail", tab=self.tab)
        try:
            temps.configurer("Europe/Paris")
            self.assertEqual(points.prochains("2026-12-11T18:30:00Z", gmail, 2),
                             ["2026-12-12T19:00+01:00", "2026-12-13T19:00+01:00"])
            self.assertEqual(points.prochains("2026-12-11T16:30:00Z", points.resoudre(tab=self.tab), 2),
                             ["2026-12-14T08:00+01:00", "2026-12-14T13:00+01:00"])         # Friday 17:30 -> Monday
            self.assertEqual(points.point_du_jour("2026-12-13T18:05:00Z", gmail), "19h")   # a Sunday
            temps.configurer("America/New_York")
            self.assertEqual(points.point_du_jour("2026-12-14T00:05:00Z", gmail), "19h")   # Sunday 19:05 there
            self.assertIsNone(points.point_du_jour("2026-12-13T18:05:00Z", gmail))
        finally:
            temps.configurer(None)

    def test_a_missed_checkpoint_is_caught_up_once(self):
        """visum#127: no pass within 12 minutes of a checkpoint does not lose it."""
        h = points.resoudre(tab=self.tab)
        try:
            temps.configurer("Europe/Paris")
            e = points.point_a_emettre
            self.assertEqual(e("2026-12-08T07:05:00Z", h), "8h")
            self.assertEqual(e("2026-12-08T07:05:00Z", h, ["8h"]), "8h")        # it rings: the planner skips what is emitted
            self.assertEqual(e("2026-12-08T09:30:00Z", h), "8h")                # 10:30, never considered
            self.assertIsNone(e("2026-12-08T09:30:00Z", h, ["8h"]))             # considered: what came after waits
            self.assertEqual(e("2026-12-08T17:30:00Z", h, ["8h"]), "17h")       # 13h and 17h missed: the last one only
            self.assertIsNone(e("2026-12-08T17:30:00Z", h, ["17h"]))
            self.assertIsNone(e("2026-12-08T06:30:00Z", h))                     # 7:30, none due yet
            self.assertIsNone(e("2026-12-12T09:30:00Z", h))                     # Saturday
        finally:
            temps.configurer(None)

    def test_weekly_review_of_any_scope_and_the_next_date(self):
        self.assertTrue(lecture.est_revue_hebdo("19h", "2026-12-13T18:00:00Z", self.tab))   # Sunday, personal
        self.assertTrue(lecture.est_revue_hebdo("8h", "2026-12-11T07:00:00Z", self.tab))    # Friday, default
        self.assertEqual(lecture.prochaine_revue("2026-12-12T10:00:00Z", self.tab), "2026-12-13")

    def test_cli_accepts_configured_times(self):
        self.assertEqual(points.accepte("19:00", self.tab), "19h")
        self.assertEqual(points.accepte("12:30", self.tab), "12h30")
        self.assertEqual(points.accepte("8h", self.tab), "8h")
        self.assertIsNone(points.accepte("21:00", self.tab))


class TestPlannerOutsideTheGlobalWindow(unittest.TestCase):
    def _etat(self, **kw):
        e = {"maintenant": "2026-12-13T18:05:00Z", "messages_nouveaux": [], "messages_reportes": [],
             "reveil_ouvert": None, "reveil_titulaire_ouvert": None, "point_du_jour": "19h", "points_emis": [],
             "hors_creneau": True, "calme_min": regles.CALME_MIN, "report_max_min": regles.REPORT_MAX_MIN,
             "en_attente_pour_point": {"non_urgents": 4}, "sante": {}}
        e.update(kw)
        return e

    def test_no_checkpoint_out_of_window_unless_the_space_window_allows_it(self):
        self.assertEqual(regles.planifier(self._etat())["reveils"], [])
        r = regles.planifier(self._etat(point_hors_creneau=True))["reveils"]
        self.assertEqual([x["motif"] for x in r], ["point"])


if __name__ == "__main__":
    unittest.main()
