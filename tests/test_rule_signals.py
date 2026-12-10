"""The signals that keep the rules in order: when each one speaks, and above all when it stays silent. Pure: no database,
no network."""
import unittest
from types import SimpleNamespace
from unittest import mock

from assistant import services_brief as sb, services_rule
from assistant.erreurs import ErreurUsage
from assistant.noyau import apprentissage as appr, rule_signals as rs

NOW = "2026-12-10T10:00:00Z"
VIEUX = "2026-10-01T10:00:00Z"


def regle(rid, moments=("writing",), source="dit_titulaire", **kw):
    r = {"id": rid, "texte": "Rule %d" % rid, "moments": list(moments), "cibles": {}, "source": source, "fin_le": None,
         "rang": None, "a_trier": False, "retiree_le": None, "remplacee_par_id": None, "cree_le": NOW}
    return dict(r, **kw)


def cles(regles, **kw):
    return [s["cle"] for s in rs.detecter(regles, NOW, **kw)]


class TestSignals(unittest.TestCase):
    def test_a_rule_in_order_says_nothing(self):
        self.assertEqual(cles([regle(1), regle(2, retiree_le=NOW, source="deduit")]), [])

    def test_rules_to_sort_give_their_number_only(self):
        regles = [regle(i, source="deduit", a_trier=True, moments=[], cree_le=VIEUX, cibles={"personne": [5]})
                  for i in range(1, 4)]
        self.assertEqual(cles(regles, archivees={5}, mal_suivies={1: 9}, paires=[(1, 2, 1.0)]), ["rule:to_sort:all"])

    def test_never_shown_needs_an_old_trace_and_its_moment(self):
        r = [regle(1, cree_le=VIEUX)]
        vieille = {"rule_id": 2, "moment": "writing", "debut": VIEUX, "fin": NOW}
        self.assertEqual(cles(r, trace=[vieille]), ["rule:unused:1"])
        self.assertEqual(cles(r), [])                                                        # no trace yet
        self.assertEqual(cles(r, trace=[dict(vieille, debut=NOW)]), [])                      # the trace is too recent
        self.assertEqual(cles(r, trace=[dict(vieille, moment="closing")]), [])               # its moment never came
        self.assertEqual(cles(r, trace=[vieille, dict(vieille, rule_id=1)]), [])             # it was shown
        self.assertEqual(cles(r, trace=[vieille], rattachees_le={1: NOW}), [])               # just attached

    def test_poorly_followed_leaves_general_rules_alone(self):
        rattachee = regle(1, cibles={"personne": [5]})
        self.assertEqual(cles([rattachee, regle(2)], mal_suivies={1: 2, 2: 9}), ["rule:misfollowed:1"])
        self.assertEqual(cles([rattachee], mal_suivies={1: 1}), [])

    def test_pointless_when_every_target_is_gone(self):
        r = [regle(1, cibles={"personne": [5, 6]}), regle(2, cibles={"sujet": [3]})]
        self.assertEqual(cles(r, archivees={5}), [])
        self.assertEqual(cles(r, archivees={5, 6}, sujets_dormants={3}), ["rule:pointless:1", "rule:pointless:2"])

    def test_ended_unconfirmed_too_many(self):
        self.assertEqual(cles([regle(1, fin_le=VIEUX)]), ["rule:ended:1"])
        self.assertEqual(cles([regle(1, source="deduit")]), ["rule:unconfirmed:1"])
        self.assertEqual(cles([regle(i) for i in range(7)]), [])
        self.assertEqual(cles([regle(i) for i in range(8)]), ["rule:too_many:writing"])

    def test_duplicate_needs_a_common_moment(self):
        r = [regle(1), regle(2), regle(3, moments=["closing"])]
        self.assertEqual(cles(r, paires=[(2, 1, 0.95), (1, 3, 0.99), (2, 3, 0.5)]), ["rule:duplicate:1-2"])

    def test_a_correction_followed_by_a_note_about_the_same_people_is_fine(self):
        c = [{"id": 9, "le": "2026-12-08T10:00:00Z", "contexte": {"personne": [5]}}]
        def suite(**e):
            return cles([], corrections=c, ecrits=[dict({"le": "2026-12-08T20:00:00Z", "cibles": {}}, **e)])
        self.assertEqual(suite(), [])
        self.assertEqual(suite(cibles={"personne": [5]}), [])
        self.assertEqual(suite(cibles={"personne": [6]}), ["rule:correction:9"])
        self.assertEqual(suite(le="2026-12-09T20:00:00Z"), ["rule:correction:9"])
        self.assertEqual(cles([], corrections=[dict(c[0], le="2026-12-10T09:00:00Z")]), [])   # less than a day ago


class TestShown(unittest.TestCase):
    def setUp(self):
        self.signaux = rs.detecter([regle(1, source="deduit"), regle(2, source="deduit", fin_le=VIEUX)], NOW)

    def voir(self, montrees, **suivi):
        s = rs.a_montrer(self.signaux, montrees, {"rule:unconfirmed:1": suivi} if suivi else {}, NOW)
        return s and s["cle"]

    def test_only_about_a_rule_shown(self):
        self.assertEqual(self.voir({1}), "rule:unconfirmed:1")
        self.assertIsNone(self.voir({2, 3}))

    def test_not_twice_within_seven_days_nor_when_put_aside(self):
        self.assertIsNone(self.voir({1}, etat="emis", emis_le="2026-12-04T10:00:00Z"))
        self.assertEqual(self.voir({1}, etat="emis", emis_le="2026-12-02T10:00:00Z"), "rule:unconfirmed:1")
        self.assertIsNone(self.voir({1}, etat="reporte", jusqu_a="2027-01-01T00:00:00Z"))
        self.assertIsNone(self.voir({1}, etat="ignore"))

    def test_shown_once_it_stays_in_the_weekly_list(self):
        suivis = {"rule:unconfirmed:1": {"etat": "emis", "jusqu_a": None, "emis_le": NOW}}
        self.assertEqual(len(appr.selectionner(self.signaux, suivis, NOW)["actifs"]), len(self.signaux))

    def test_the_line_names_the_command_and_joins_the_trace(self):
        ctx = SimpleNamespace(maintenant=lambda: NOW)
        trace = [(1, "writing")]
        with mock.patch("assistant.services_apprentissage.a_verifier", return_value=self.signaux[0]):
            ligne = sb._a_verifier(None, ctx, trace)
        self.assertIn("rule confirm 1", ligne)
        self.assertIn("learning postpone rule:unconfirmed:1 --days 90", ligne)
        self.assertEqual(trace[-1], ("rule:unconfirmed:1", sb.A_VERIFIER))
        self.assertIsNone(sb._a_verifier(None, ctx, []))


class TestVariety(unittest.TestCase):
    def test_the_best_of_each_kind_first(self):
        s = [{"cle": "confiance:personne:%d" % i} for i in range(3)] + [{"cle": "rule:unused:1"}, {"cle": "rule:ended:2"}]
        self.assertEqual([x["cle"] for x in rs.varier(s)], ["confiance:personne:0", "rule:ended:2", "rule:unused:1",
                                                            "confiance:personne:1", "confiance:personne:2"])


class TestClosing(unittest.TestCase):
    def test_what_is_left_only_for_someone_elses_message_without_ticket(self):
        situations = [{"message": {"id": 1, "emetteur": "titulaire"}}, {"message": {"id": 2, "emetteur": "autrui"}}]
        ctx = SimpleNamespace(avertir=self.fail)
        with mock.patch.object(sb, "_ticket_absent", return_value=True):
            self.assertIn("--message 2", sb.reste_a_faire(None, ctx, lambda: situations)["reste_a_faire"])
        with mock.patch.object(sb, "_ticket_absent", return_value=False):
            self.assertEqual(sb.reste_a_faire(None, ctx, lambda: situations), {})


class TestConfirm(unittest.TestCase):
    def test_a_rule_the_owner_stated_is_not_confirmed_again(self):
        with mock.patch.object(services_rule, "charger", return_value=[regle(1)]), self.assertRaises(ErreurUsage):
            services_rule.cmd_confirmer(None, {"id": 1, "parole": "x"}, None)


if __name__ == "__main__":
    unittest.main()
