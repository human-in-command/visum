"""A meeting that someone else moves or cancels (visum#167). Pure: no database, no network, no account."""
import types
import unittest
from unittest.mock import patch

from assistant import collecte
from assistant.connecteurs.gmail import agenda as gagenda
from assistant.connecteurs.m365 import analyse
from assistant.noyau import agenda as ag, regles, temps, triage

NOW = "2026-12-10T09:00:00Z"
FENETRE = ("2026-12-10T00:00:00Z", "2026-12-24T00:00:00Z")


def _ev(jour=11, h=14, duree=1, **kw):
    return dict({"id": jour, "ref_evenement": "e%d" % jour, "ical_uid": "u%d" % jour, "sujet": "Review",
                 "debut": "2026-12-%02dT%02d:00:00Z" % (jour, h), "fin": "2026-12-%02dT%02d:00:00Z" % (jour, h + duree),
                 "annule": 0, "reponse_titulaire": "accepted", "est_organisateur": 0, "bloc": 0, "signature": "s",
                 "organisateur_nom": "Nadia", "agenda_id": None, "agenda_nom": None,
                 "vu_le": "2026-12-10T08:55:00Z"}, **kw)


class TestChangement(unittest.TestCase):
    def test_moved_or_cancelled(self):
        self.assertEqual(ag.changement_reunion(_ev(), _ev(h=16)), "moved")
        self.assertEqual(ag.changement_reunion(_ev(), _ev(duree=2)), "moved")
        self.assertEqual(ag.changement_reunion(_ev(), _ev(annule=1)), "cancelled")

    def test_nothing(self):
        self.assertIsNone(ag.changement_reunion(None, _ev()))                              # a new meeting
        self.assertIsNone(ag.changement_reunion(_ev(), _ev(sujet="Other title")))          # no time moved
        self.assertIsNone(ag.changement_reunion(_ev(annule=1), _ev(annule=1, h=16)))       # already cancelled
        self.assertIsNone(ag.changement_reunion(_ev(reponse_titulaire="declined"), _ev(h=16)))
        self.assertIsNone(ag.changement_reunion(_ev(), _ev(h=16, reponse_titulaire="declined")))

    def test_near(self):
        loin, proche = _ev(22), _ev(16)
        self.assertTrue(ag.changement_proche(loin, proche, NOW, 7))
        self.assertTrue(ag.changement_proche(proche, loin, NOW, 7))
        self.assertFalse(ag.changement_proche(loin, _ev(23), NOW, 7))
        self.assertFalse(ag.changement_proche(_ev(9), loin, NOW, 7))        # the old time is past
        self.assertTrue(ag.changement_proche(loin, _ev(23), NOW, 14))

    def test_what_follows(self):
        s = ag.suite_changement
        self.assertEqual(s("moved", True, None, False), "wake")
        self.assertEqual(s("moved", False, None, False), "checkpoint")
        self.assertIsNone(s(None, True, None, False))
        # a rule wins
        self.assertEqual(s("moved", True, "checkpoint", True), "rule")
        self.assertEqual(s(None, False, "urgent", True), "rule")
        self.assertEqual(s("cancelled", True, "follow", True), "wake")
        for niveau in ("watch", "mute"):
            self.assertIsNone(s("cancelled", True, niveau, True))
        self.assertIsNone(s(None, True, "follow", True))

    def test_the_message_wakes_like_an_incoming_one(self):
        m = {"id": 1, "canal_id": 2, "recu_le": NOW, "urgence": "aucune", "couvert_par_mandat_auto": False,
             "sujet_a_cadrer": False, "nature": "agenda"}
        self.assertEqual(regles.motif_message(dict(m, message_entrant=True)), "message_entrant")
        self.assertIsNone(regles.motif_message(dict(m, message_entrant=False)))

    def test_clear_times(self):
        self.addCleanup(temps.configurer)
        temps.configurer("UTC")
        self.assertEqual(ag.plage_claire("2026-12-11T14:00:00Z", "2026-12-11T15:30:00Z"), "2026-12-11 14:00-15:30")
        self.assertEqual(ag.plage_claire("2026-12-11T23:00:00Z", "2026-12-12T01:00:00Z"),
                         "2026-12-11 23:00-2026-12-12 01:00")

    def test_triage(self):
        for auteur in (None, 3):
            e = triage.processing_state({"id": 1, "statut": "nouveau", "urgence": "aucune", "recu_le": NOW,
                                         "auteur_personne_id": auteur, "emetteur": None, "de_titulaire": 0},
                                        (), {"canal_type": "agenda", "connus": {3}})
            self.assertEqual((e["state"], e["cause"]), ("to_handle", "meeting_change"))


class TestAbsents(unittest.TestCase):
    def test_only_upcoming_meetings_seen_lately(self):
        def ids(*connus, lus=()):
            return [e["id"] for e in ag.absents(connus, set(lus), FENETRE, NOW)]
        self.assertEqual(ids(_ev(12), _ev(11)), [11, 12])
        self.assertEqual(ids(_ev(12), _ev(11), lus=["e11"]), [12])
        self.assertEqual(ids(_ev(9), _ev(25)), [])                              # past, or beyond what was read
        for kw in ({"annule": 1}, {"est_organisateur": 1}, {"bloc": 1}, {"reponse_titulaire": "declined"},
                   {"vu_le": "2026-12-01T08:00:00Z"}, {"vu_le": None}):
            self.assertEqual(ids(_ev(11, **kw)), [], kw)

    def test_a_whole_series_that_took_new_ids(self):
        anciens = [_ev(11, ical_uid="S"), _ev(18, ical_uid="S")]
        neufs = [_ev(12, ref_evenement="n12", ical_uid="S"), _ev(19, ref_evenement="n19", ical_uid="S")]
        r = ag.series_deplacees(anciens, anciens, neufs, NOW)
        self.assertEqual({k: (a["id"], n["ref_evenement"]) for k, (a, n) in r.items()}, {"S": (11, "n12")})
        # one date gone while another, already known, is still read: not a moved series
        self.assertEqual(ag.series_deplacees(anciens[:1], anciens, [anciens[1]] + neufs, NOW), {})


class TestRelecture(unittest.TestCase):
    def relire(self, lire, connus=None, resultat=None, curseur=None, **conn):
        resultat = resultat or {"evenements": [], "agenda_lu": FENETRE, "avertissements": []}
        with patch.object(collecte.depot, "tous", return_value=connus or [_ev(11)]), \
             patch.object(collecte.depot, "lire_curseur", return_value=curseur):
            collecte.relire_absents(None, types.SimpleNamespace(NOM="m365", lire_evenement=lire, **conn), resultat, NOW,
                                    {"agendas_gmail": "Team"}, 1)
        return resultat

    def test_moved_beyond_the_window(self):
        r = self.relire(lambda ref: [_ev(30, signature="t")])
        ev = r["evenements"][0]
        self.assertEqual((ev["ref_evenement"], ev["debut"][:10], ev["relu"]), ("e11", "2026-12-30", True))
        self.assertEqual(r["evenements_retires"], [])

    def test_cancelled_and_almost_empty(self):
        r = self.relire(lambda ref, filtre: [{"ref_evenement": ref, "annule": True, "signature": "t", "debut": None,
                                              "fin": None, "sujet": ""}], FILTRE_AGENDAS=True)
        ev = r["evenements"][0]
        self.assertEqual((ev["sujet"], ev["debut"], ev["fin"]), ("Review", _ev(11)["debut"], _ev(11)["fin"]))
        self.assertEqual(ag.changement_reunion(_ev(11), ev), "cancelled")

    def test_not_found_or_unchanged_says_nothing(self):
        r = self.relire(lambda ref: [])
        self.assertEqual((r["evenements"], r["evenements_retires"]), ([], [11]))
        r = self.relire(lambda ref: [_ev(11)])
        self.assertEqual((r["evenements"], r["evenements_retires"], r["evenements_relus"]), ([], [], ["e11"]))

    def test_a_failed_read_is_tried_again(self):
        def panne(ref):
            raise OSError("down")
        r = self.relire(panne)
        self.assertEqual((r["evenements_retires"], r["evenements_relus"], len(r["avertissements"])), ([], [], 1))

        def perdu(ref):
            e = RuntimeError("gone")
            e.statut = 404
            raise e
        self.assertEqual(self.relire(perdu)["evenements_retires"], [11])

    def test_an_unexpected_failure_is_a_warning_and_leaves_the_reading_as_it_was(self):
        conn = types.SimpleNamespace(NOM="m365", lire_evenement=lambda ref: [{"unexpected": True}])
        lu = _ev(12, ref_evenement="n12", ical_uid="u11")
        for panne in ({"side_effect": RuntimeError("database")}, {"return_value": [_ev(11), _ev(13)]}):
            resultat = {"evenements": [lu], "messages": ["mail"], "agenda_lu": FENETRE}
            with patch.object(collecte.depot, "tous", **panne), \
                 patch.object(collecte.depot, "lire_curseur", return_value=None):
                collecte.relire_absents_sans_risque(None, conn, resultat, NOW, {}, 1)
            self.assertEqual(len(resultat.pop("avertissements")), 1)
            self.assertEqual(resultat, {"evenements": [lu], "messages": ["mail"], "agenda_lu": FENETRE})
            self.assertNotIn("ancien", lu)

    def test_bounds(self):
        appels = []

        def lire(ref):
            appels.append(ref)
            return []
        self.relire(lire, connus=[_ev(11, id=i, ref_evenement="e%d" % i) for i in range(15)])
        self.assertEqual(len(appels), 10)
        appels.clear()
        self.relire(lire, curseur="2026-12-10T08:00:00Z")                        # read again an hour ago
        self.relire(lire, resultat={"evenements": []})                           # the calendar was not read in full
        self.assertEqual(appels, [])


class TestSerie(unittest.TestCase):
    def test_series_id(self):
        self.assertEqual(analyse.analyser_evenement({"id": "o", "seriesMasterId": "m",
                                                     "start": {"dateTime": "2026-12-11T14:00:00", "timeZone": "UTC"},
                                                     "end": {"dateTime": "2026-12-11T15:00:00", "timeZone": "UTC"}})["serie"],
                         "m")
        self.assertEqual(gagenda.analyser_evenement({"id": "o", "recurringEventId": "m"}, {"id": "primary"})["serie"], "m")


if __name__ == "__main__":
    unittest.main()
