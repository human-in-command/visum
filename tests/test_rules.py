"""Rules: the filter, what each reader shows, what adding and removing require, and migration 37's planner. Pure: no
database, no network, no file."""
import contextlib
import unittest
from types import SimpleNamespace
from unittest import mock

from assistant import cli, erreurs, services_rule as sr
from assistant.noyau import rule

NOW = "2026-12-10T10:00:00Z"


def regle(rid, moments=("writing",), source="deduit", **kw):
    r = {"id": rid, "texte": "Rule %d" % rid, "moments": list(moments), "cibles": {}, "noms": {}, "source": source,
         "fin_le": None, "rang": None, "a_trier": False, "retiree_le": None, "remplacee_par_id": None,
         "origine_table": None, "categorie": None, "parole_id": None, "citation": None, "cree_le": NOW}
    return dict(r, **kw)


def ids(regles):
    return [r["id"] for r in regles]


class TestFilter(unittest.TestCase):
    def test_one_target_per_filled_axis(self):
        deux = regle(1, cibles={"personne": [5, 6]})
        croisee = regle(2, cibles={"personne": [5], "sujet": [9]})
        self.assertTrue(rule.concerne(deux, {"personne": [6]}))
        self.assertFalse(rule.concerne(deux, {"personne": [7]}))
        self.assertFalse(rule.concerne(croisee, {"personne": [5]}))
        self.assertTrue(rule.concerne(croisee, {"personne": [5, 8], "sujet": [9]}))
        self.assertTrue(rule.concerne(regle(3), {}))

    def test_moment_end_and_removal(self):
        regles = [regle(1), regle(2, moments=["meeting"]), regle(3, fin_le=NOW), regle(4, fin_le="2026-12-11T00:00:00Z"),
                  regle(5, retiree_le=NOW), regle(6, a_trier=True)]
        self.assertEqual(ids(rule.filtrer(regles, "writing", {}, NOW)), [4, 1])

    def test_most_precise_first(self):
        ctx = {"personne": [5], "espace": [1], "sujet": [9]}
        regles = [regle(1), regle(2, cibles={"espace": [1]}), regle(3, cibles={"personne": [5]}),
                  regle(4, cibles={"espace": [1], "sujet": [9]}), regle(5, rang=2), regle(6, rang=1)]
        self.assertEqual(ids(rule.filtrer(regles, "writing", ctx, NOW)), [4, 3, 2, 6, 5, 1])

    def test_rules_to_sort_come_out_where_they_did(self):
        regles = [regle(1, a_trier=True, moments=[], origine_table="decision", categorie="relation",
                        cibles={"personne": [5]}),
                  regle(2, a_trier=True, moments=[], origine_table="decision", categorie="conduite"),
                  regle(3, a_trier=True, moments=[], origine_table="lecon", categorie="ton"),
                  regle(4, a_trier=True, moments=[], origine_table="lecon", categorie="outil")]
        self.assertEqual(ids(rule.a_trier_pour_ecrire(regles, {"personne": [5]}, NOW)[0]), [1, 3])
        self.assertEqual(ids(rule.a_trier_pour_ecrire(regles, {"personne": [6]}, NOW)[0]), [3])
        self.assertEqual(ids(rule.pour_accueil(regles, NOW)), [2, 3, 4])
        self.assertEqual(ids(rule.du_contexte(regles, {"personne": [5]}, NOW)), [1, 2])

    def test_lessons_left_out_of_a_preflight_are_counted(self):
        regles = [regle(i, a_trier=True, origine_table="lecon", categorie="ton") for i in range(1, 14)]
        montrees, restantes = rule.a_trier_pour_ecrire(regles, {}, NOW)
        self.assertEqual((ids(montrees), restantes), (list(range(13, 3, -1)), 3))

    def test_same_targets(self):
        regles = [regle(1, cibles={"personne": [5]}), regle(2, cibles={"personne": [5, 6]}),
                  regle(3, moments=["meeting"], cibles={"personne": [5]}), regle(4, cibles={"personne": [5]}, fin_le=NOW)]
        self.assertEqual(ids(rule.memes_cibles(regles, {"personne": [5]}, ["writing"], NOW)), [1])

    def test_ancestry_reaches_the_first_words_and_stops_on_a_loop(self):
        a, b, c = regle(1, remplacee_par_id=2), regle(2, remplacee_par_id=3), regle(3)
        haut = rule.ascendance(3, [a, b, c])
        self.assertEqual((haut[0]["id"], haut[0]["remplacees"][0]["id"]), (2, 1))
        self.assertEqual(ids(rule.ascendance(1, [dict(a), dict(regle(2, remplacee_par_id=1))])), [2])


class TestShown(unittest.TestCase):
    def test_every_attached_rule_then_seven_general_ones(self):
        regles = [regle(i) for i in range(1, 10)] + [regle(i, cibles={"personne": [5]}) for i in range(20, 30)]
        montrees, reste = rule.a_montrer(regles, ("writing",), {"personne": [5]}, NOW, 7)
        self.assertEqual([r["id"] for r, _ in montrees], list(range(29, 19, -1)) + list(range(9, 2, -1)))
        self.assertEqual(reste, {"writing": 2})

    def test_seven_general_rules_for_each_moment(self):
        regles = [regle(i) for i in range(1, 10)] + [regle(i, moments=["meeting"]) for i in range(11, 20)]
        montrees, reste = rule.a_montrer(regles, ("writing", "meeting"), {}, NOW, 7)
        self.assertEqual([r["id"] for r, _ in montrees], list(range(19, 12, -1)) + list(range(9, 2, -1)))
        self.assertEqual(reste, {"writing": 2, "meeting": 2})
        regles.append(regle(30, moments=["writing", "meeting"], rang=1))    # shown once, counted once
        montrees, reste = rule.a_montrer(regles, ("writing", "meeting"), {}, NOW, 7)
        self.assertEqual([r["id"] for r, _ in montrees].count(30), 1)
        self.assertEqual((len(montrees), reste), (13, {"writing": 3, "meeting": 3}))

    def test_a_rule_of_two_moments_shows_once(self):
        regles = [regle(1, moments=["writing", "owner_card"]), regle(2, moments=["owner_card"]),
                  regle(3, moments=["writing"], a_trier=True)]
        montrees, _ = rule.a_montrer(regles, ("writing", "owner_card"), {}, NOW, 7)
        self.assertEqual([(r["id"], m) for r, m in montrees], [(2, "owner_card"), (1, "writing")])


class TestMigrationPlan(unittest.TestCase):
    def decision(self, i, **kw):
        return dict({"id": i, "cree_le": "2026-01-0%d" % i, "texte": "D%d" % i, "categorie": "conduite",
                     "portee_table": None, "portee_id": None, "parole_id": 7, "ticket": "T", "dite_le": NOW,
                     "valide_au": None, "remplace_id": None}, **kw)

    def lecon(self, i, **kw):
        return dict({"id": i, "cree_le": "2026-02-0%d" % i, "texte": "L%d" % i, "categorie": "ton", "journal_id": None,
                     "parole_id": None, "statut": "active", "obsolete_le": None}, **kw)

    def test_every_entry_becomes_a_rule(self):
        regles = rule.reprendre(
            [self.decision(1, valide_au=NOW, portee_table="personne", portee_id=5),
             self.decision(2, remplace_id=1, portee_table="canal", portee_id=3)],
            [self.lecon(1, statut="obsolete", obsolete_le=NOW), self.lecon(2, journal_id=4, parole_id=8)],
            {1: 2}, {4: {"personne": [5, 5, 99], "sujet": [9]}},
            {"personne": {5}, "discussion": {3}, "sujet": {9}})
        self.assertEqual([r["texte"] for r in regles], ["D1", "D2", "L1", "L2"])
        self.assertEqual([r["source"] for r in regles], ["dit_titulaire", "dit_titulaire", "deduit", "dit_titulaire"])
        self.assertEqual([r["a_trier"] for r in regles], [0, 1, 0, 1])
        self.assertEqual([r["remplacee_par_id"] for r in regles], [2, None, 4, None])
        self.assertEqual([r["parole_id"] for r in regles], [7, 7, None, 8])
        self.assertEqual([r["cibles"] for r in regles],
                         [[("personne", 5)], [("discussion", 3)], [], [("personne", 5), ("sujet", 9)]])


class FakeDepot:
    """Records what the commands write."""

    def __init__(self):
        self.ecrits = []

    @contextlib.contextmanager
    def transaction(self, con):
        yield

    def inserer(self, con, table, valeurs, **kw):
        self.ecrits.append((table, valeurs))
        return 99

    def modifier(self, con, table, ident, valeurs, **kw):
        self.ecrits.append((table, ident, valeurs))

    def historiser(self, con, *a):
        self.ecrits.append(("historique",) + a)

    def un(self, con, sql, params=()):
        return {"id": params[0], "retiree_le": None, "dite_le": NOW}


class TestCommands(unittest.TestCase):
    def setUp(self):
        self.depot = FakeDepot()
        self.con = mock.Mock()
        self.regles = [regle(1, source="dit_titulaire"), regle(2), regle(3, retiree_le=NOW), regle(99)]

        def parole(con, ctx, ref, requise=False):
            if ref:
                return 1
            if requise:
                raise erreurs.Refus("parole_absente", "approval required")
            return None
        for p in (mock.patch.object(sr, "depot", self.depot), mock.patch.object(sr, "charger", lambda con: self.regles),
                  mock.patch.object(sr, "_ressemblantes", lambda *a: []),
                  mock.patch.object(sr, "afficher", lambda con, r, t: r),
                  mock.patch("assistant.services_memoire._parole", parole)):
            p.start()
            self.addCleanup(p.stop)
        self.ctx = SimpleNamespace(maintenant=lambda: NOW, par="assistant", conf=None, avertir=lambda m: None)

    def ajouter(self, **kw):
        return sr.cmd_ajouter(self.con, dict({"texte": "One rule", "moment": ["writing"]}, **kw), self.ctx)

    def refuse(self, code, fn, *a, **kw):
        with self.assertRaises((erreurs.Refus, erreurs.ErreurUsage)) as cm:
            fn(*a, **kw)
        e = cm.exception
        self.assertEqual(getattr(e, "code_erreur", None) or e.code, code)
        self.assertEqual(self.depot.ecrits, [])
        self.assertFalse(self.con.execute.called)

    def test_source_follows_the_approval(self):
        self.ajouter()
        self.assertEqual(self.depot.ecrits[0][1]["source"], "deduit")
        self.ajouter(parole="notes 12")
        self.assertEqual(self.depot.ecrits[1][1]["source"], "dit_titulaire")

    def test_quoting_or_replacing_the_owner_takes_approval(self):
        self.refuse("parole_absente", self.ajouter, citation="Their words")
        self.refuse("parole_absente", self.ajouter, remplace=[2, 1])

    def test_replacement_is_all_or_nothing(self):
        self.refuse("etat_conflit", self.ajouter, remplace=[2, 3], parole="notes 12")
        self.refuse("introuvable", self.ajouter, remplace=[2, 50], parole="notes 12")
        self.ajouter(remplace=[1, 2], parole="notes 12")
        self.assertEqual([(e[1], e[2]["remplacee_par_id"]) for e in self.depot.ecrits[1:]], [(1, 99), (2, 99)])

    def test_past_end_is_refused(self):
        self.refuse("usage", self.ajouter, jusqu_a="2020-01-01")

    def test_long_text_is_kept_with_an_advice(self):
        texte = " ".join(["word"] * 26)
        self.assertIn("conseil", self.ajouter(texte=texte))
        self.assertEqual(self.depot.ecrits[0][1]["texte"], texte)

    def test_removing_what_the_owner_stated_takes_approval(self):
        self.refuse("parole_absente", sr.cmd_retirer, self.con, {"id": 1}, self.ctx)
        self.assertTrue(sr.cmd_retirer(self.con, {"id": 2}, self.ctx)["retiree"])

    def test_attaching_is_free_but_not_the_end_of_an_owner_rule(self):
        sr.cmd_rattacher(self.con, {"id": 1, "moment": ["meeting"]}, self.ctx)
        self.con.reset_mock()
        self.refuse("parole_absente", sr.cmd_rattacher, self.con, {"id": 1, "jusqu_a": "2099-01-01"}, self.ctx)

    def test_a_rule_never_ends_up_without_a_moment(self):
        self.regles.append(regle(4, moments=[], a_trier=True))
        self.refuse("usage", sr.cmd_rattacher, self.con, {"id": 4}, self.ctx)


class TestSurface(unittest.TestCase):
    def test_public_commands_parse(self):
        p = cli.construire_parseur(cli.charger_commandes())
        ns = p.parse_args(["rule", "add", "One rule", "--moment", "writing", "--conversation-type", "group_chat",
                           "--replaces", "3", "--replaces", "4", "--approval", "notes 12"])
        self.assertEqual((ns.moment, ns.type_discussion, ns.remplace), (["writing"], ["chat_groupe"], [3, 4]))
        ns = p.parse_args(["rule", "attach", "3", "--clear", "conversation-type"])
        self.assertEqual(ns.vider, ["conversation-type"])
        for mots in (["lesson", "add", "x"], ["decision", "note", "x"], ["rule", "add", "x"]):
            with self.assertRaises((SystemExit, erreurs.ErreurUsage)):
                p.parse_args(mots)


if __name__ == "__main__":
    unittest.main()
