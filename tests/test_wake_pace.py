"""Wake-up pace (visum#174): the agent limits how often a group wakes it. Pure: no database, no network, no clock."""
import unittest

from assistant.noyau import regles, suivi, temps

NOW = "2026-12-10T12:00:00Z"
GROUP = 5


def at(minutes):
    return temps.vers_utc_iso(temps.analyser(NOW) + regles.timedelta(minutes=minutes))


def message(i, minutes=-10, **kw):
    return dict({"id": i, "canal_id": GROUP, "canal_type": "chat_groupe", "urgence": "aucune", "message_entrant": True,
                 "mentionne_titulaire": False, "recu_le": at(minutes)}, **kw)


def plan(nouveaux=(), reportes=(), dernier=-30, minutes=120, calme=2, **kw):
    rythmes = {GROUP: {"minutes": minutes, "dernier_reveil": None if dernier is None else at(dernier)}} if minutes else {}
    p = regles.planifier(dict({"maintenant": NOW, "messages_nouveaux": list(nouveaux), "messages_reportes": list(reportes),
                               "calme_min": calme, "rythmes": rythmes}, **kw))
    return [r["message_ids"] for r in p["reveils"]], [r["message_ids"] for r in p["reportes"]]


def held(i, minutes=-60, **kw):
    return message(i, minutes, reporte_le=at(minutes), **kw)


class TestPlan(unittest.TestCase):
    def test_holds_until_the_interval_is_over(self):
        self.assertEqual(plan([message(1)]), ([], [[1]]))
        self.assertEqual(plan([message(3)], [held(1), held(2)]), ([], [[3, 1, 2]]))       # past the quiet cap too
        self.assertEqual(plan([message(3)], [held(1), held(2)], dernier=-120), ([[3, 1, 2]], []))

    def test_no_recent_wake_up_wakes_at_once(self):
        self.assertEqual(plan([message(1)], dernier=None), ([[1]], []))

    def test_stopped_or_ended_releases_what_was_held(self):
        self.assertEqual(plan(reportes=[held(1), held(2)], minutes=None), ([[1, 2]], []))

    def test_some_messages_always_wake_with_what_was_held(self):
        for kw in ({"mentionne_titulaire": True}, {"mentionne_titulaire": None}, {"urgence": "immediate"}):
            self.assertEqual(plan([message(2, **kw)], [held(1)]), ([[2, 1]], []), kw)
        for canal_type in ("chat_1a1", "conversation_mail", "agenda"):
            self.assertEqual(plan([message(1, canal_type=canal_type)]), ([[1]], []), canal_type)

    def test_a_connector_that_says_nothing_wakes(self):
        m = message(1)
        del m["mentionne_titulaire"]
        self.assertEqual(plan([m]), ([[1]], []))

    def test_only_the_paced_conversation_is_held(self):
        self.assertEqual(plan([message(1), message(2, canal_id=6)]), ([[2]], [[1]]))

    def test_works_without_a_quiet_delay(self):
        self.assertEqual(plan([message(1, 0)], calme=0), ([], [[1]]))
        self.assertEqual(plan([message(1, 0)], calme=0, dernier=-121), ([[1]], []))

    def test_reactive_mode_wins(self):
        self.assertEqual(plan([message(1)], reactifs={GROUP: at(10)}), ([[1]], []))

    def test_outside_the_window_nothing_leaves(self):
        self.assertEqual(plan(reportes=[held(1)], dernier=-600, hors_creneau=True), ([], []))


class TestBounds(unittest.TestCase):
    def test_every(self):
        for texte, attendu in (("2h", 120), ("90m", 90), ("1h30", 90), ("45 min", 45), ("4h", 240), ("5m", 5)):
            self.assertEqual(regles.minutes_rythme(texte), attendu, texte)
        for texte in ("4h01", "5h", "4m", "0h", "2", "", None, "-2h", "two hours"):
            with self.assertRaises(ValueError, msg=texte):
                regles.minutes_rythme(texte)

    def test_until(self):
        fin = regles.fin_rythme(None, NOW)
        self.assertEqual(temps.vers_local(fin).strftime("%H:%M"), "00:00")
        self.assertTrue(0 < (temps.analyser(fin) - temps.analyser(NOW)).total_seconds() <= 86400)
        self.assertEqual(regles.fin_rythme("2026-12-10T15:00:00Z", NOW), "2026-12-10T15:00:00Z")
        self.assertEqual(regles.fin_rythme(temps.jour_local(at(7 * 1440)), NOW), at(7 * 1440))      # 7 days at most
        local = temps.vers_local(NOW)
        for decalage, texte in ((1, "%H:%M"), (1, "%Hh%M"), (-1, "%H:%M")):      # a time alone: the next one to come
            heure = local + regles.timedelta(hours=decalage)
            attendu = heure if decalage > 0 else heure + regles.timedelta(days=1)
            self.assertEqual(regles.fin_rythme(heure.strftime(texte), NOW), temps.vers_utc_iso(attendu))
        with self.assertRaises(ValueError):
            regles.fin_rythme("25:00", NOW)
        for texte in ("2026-12-09", "2026-12-10T11:00:00Z", "2026-12-19", "2026-12-17T12:00:01Z", "soon"):
            with self.assertRaises(ValueError, msg=texte):
                regles.fin_rythme(texte, NOW)


class TestTarget(unittest.TestCase):
    def test_the_most_specific_pace_wins(self):
        canal = {"canal_id": GROUP, "canal_type": "canal_equipe", "ref_externe": "team-1/x", "compte_id": 2, "sujet_id": 3}
        rythmes = [{"id": 1, "axe": "conversation", "canal_id": GROUP}, {"id": 2, "axe": "team", "cible": "team-1"},
                   {"id": 3, "axe": "topic", "sujet_id": 3}, {"id": 4, "axe": "account", "compte_id": 2}]
        for i in range(4):
            self.assertEqual(suivi.rythme_de(rythmes[i:], canal)["id"], i + 1)
        self.assertIsNone(suivi.rythme_de(rythmes, dict(canal, canal_id=9, ref_externe="t/x", compte_id=8, sujet_id=None)))


if __name__ == "__main__":
    unittest.main()
