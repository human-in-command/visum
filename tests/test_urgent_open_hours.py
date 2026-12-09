"""Pure unit tests: an urgent message wakes the agent while its space is open (visum#143). No database, no network."""
import configparser
import types
import unittest
from unittest.mock import patch

from assistant import collecte, services_collecte as sc
from assistant.noyau import regles

EVENING = "2026-12-12T19:30:00Z"       # a Saturday


def msg(mid, canal=1, urgence="immediate", **kw):
    return dict({"id": mid, "canal_id": canal, "urgence": urgence, "recu_le": "2026-12-12T19:00:00Z",
                 "message_entrant": True}, **kw)


def plan(nouveaux=(), ouverts=(), reportes=(), **kw):
    return regles.planifier(dict({"maintenant": EVENING, "hors_creneau": True, "calme_min": 2,
                                  "messages_nouveaux": list(nouveaux), "messages_reportes": list(reportes),
                                  "canaux_ouverts": set(ouverts)}, **kw))


class TestPlan(unittest.TestCase):
    def test_space_open_wakes_for_the_urgent_only(self):
        r = plan([msg(1), msg(2, canal=2, urgence="aucune")], ouverts=[1, 2])
        self.assertEqual([(x["motif"], x["message_ids"]) for x in r["reveils"]], [("urgent", [1])])
        self.assertEqual(r["reportes"], [])

    def test_the_burst_still_waits_for_calm(self):
        r = plan([msg(1, recu_le="2026-12-12T19:29:30Z")], ouverts=[1])
        self.assertEqual((r["reveils"], len(r["reportes"])), ([], 1))

    def test_space_closed_holds_the_urgent_until_it_opens(self):
        r = plan([msg(1), msg(2, canal=2, urgence="aucune")])
        self.assertEqual(r["reveils"], [])
        self.assertEqual([(x["canal_id"], x["message_ids"]) for x in r["reportes"]], [(1, [1])])
        held = msg(1, reporte_le=EVENING)
        self.assertEqual(plan(reportes=[held])["reveils"], [])
        r = plan(reportes=[held], ouverts=[1], maintenant="2026-12-13T06:00:30Z")
        self.assertEqual([x["message_ids"] for x in r["reveils"]], [[1]])

    def test_each_conversation_follows_its_own_space(self):
        r = plan([msg(1), msg(2, canal=2)], ouverts=[2])
        self.assertEqual([x["message_ids"] for x in r["reveils"]], [[2]])
        self.assertEqual([x["message_ids"] for x in r["reportes"]], [[1]])


class TestReminders(unittest.TestCase):
    def test_outside_the_window(self):
        base = {"le": "2026-12-12T15:00:00Z", "notify_ok": 1, "dernier_signe": "2026-12-12T15:00:00Z", "echecs": 0,
                "reussites": 1, "nouveaux": 1}
        rows = [dict(base, id=1, motif="urgent", urgent_ouvert=True), dict(base, id=2, motif="message_entrant"),
                dict(base, id=3, motif="point"), dict(base, id=4, motif="urgent", urgent_ouvert=False)]
        due = lambda **kw: [r["id"] for r in collecte.reveils_a_resigner(rows, EVENING, False, 9, **kw)]
        self.assertEqual(due(), [1])
        self.assertEqual(due(point_ouvert=True), [1, 3])


class TestOpenConversations(unittest.TestCase):
    def test_by_the_account_of_the_conversation(self):
        comptes = {1: 10, 2: 20, 3: None}
        fenetres = {10: (0, 24, False), 20: (0, 24, True)}
        with patch.object(collecte.depot, "un", side_effect=lambda _c, _s, p: {"compte_id": comptes[p[0]]}), \
             patch.object(collecte, "horaire_passe", side_effect=lambda _c, _x, cid: ({}, fenetres[cid])):
            self.assertEqual(collecte.canaux_ouverts(None, None, EVENING, {1, 2, 3}, 10), {1, 3})


class TestTeamsPass(unittest.TestCase):
    def _run(self, now, filtres=("open", "closed")):
        conf = configparser.ConfigParser()
        conf.read_string("[collecte]\nheure_debut=8\nheure_fin=20\nnotes_hors_creneau=0\nchats_notes=\n")
        always = {"heure_debut": 0, "heure_fin": 24, "jours_ouvres_seulement": False}
        comptes = [{"slug": "open", "espace": "a", "provider": "x", "_espace_cfg": always},
                   {"slug": "closed", "espace": "b", "provider": "x", "_espace_cfg": {}}]
        ctx = types.SimpleNamespace(conf=conf, maintenant=lambda: now, avertir=lambda t: None)
        vus = {}

        def executer(*a, **kw):
            vus[len(vus)] = kw["options"]
            return {}
        with patch.object(sc, "_comptes_collecte", return_value=[c for c in comptes if c["slug"] in filtres]), \
             patch.object(sc, "_recul_restant", return_value=0), patch.object(sc, "_mode", return_value="ombre"), \
             patch.object(sc, "_notifieur"), patch.object(sc, "_Verrou"), \
             patch.object(sc, "_connecteur_compte", return_value=object()), \
             patch.object(sc.registre, "charger", return_value=object()), \
             patch.object(sc, "_noter_limitation", return_value=None), \
             patch("assistant.connecteurs.avec_compte"), patch.object(sc.collecte, "executer", side_effect=executer):
            r = sc.cmd_collecter(None, {"teams": True}, ctx)
        return r, list(vus.values())

    def test_only_the_open_space_is_read_outside_the_window(self):
        r, options = self._run(EVENING)
        self.assertEqual((r["fait"], r["compte"], len(options)), (True, "open", 1))
        self.assertTrue(options[0]["seulement_teams"])

    def test_nothing_when_every_space_is_closed(self):
        r, options = self._run(EVENING, ("closed",))
        self.assertEqual((r["fait"], options), (False, []))

    def test_every_account_inside_the_window(self):
        self.assertEqual(len(self._run("2026-12-10T12:00:00Z")[1]), 2)


if __name__ == "__main__":
    unittest.main()
