"""What the views of the day and of a meeting keep, and their screens. Pure."""
import os
import unittest
from unittest import mock

from assistant import i18n, services_vues
from assistant.noyau import agenda, conversations, vues


class TestCut(unittest.TestCase):
    def test_the_first_words(self):
        self.assertEqual(vues.premiers_mots("one  two\nthree", 3), "one two three")
        self.assertEqual(vues.premiers_mots("one two three four", 3), "one two three …")
        self.assertEqual(vues.premiers_mots(None), "")

    def test_what_is_left_out_is_counted(self):
        self.assertEqual(vues.couper(range(5), 3), ([0, 1, 2], 2))
        self.assertEqual(vues.couper([], 3), ([], 0))


class TestToday(unittest.TestCase):
    def test_a_case_shows_only_when_it_asks_for_something(self):
        for etat, echeance, attendu in (("ouvert", "2026-12-11T18:00+01:00", "today"), ("ouvert", "2026-12-10T18:00+01:00", "late"),
                                        ("ouvert", "2026-12-12T08:00+01:00", None), ("ouvert", None, None),
                                        ("attente_titulaire", None, "waiting")):
            self.assertEqual(vues.raison_dossier(etat, echeance, "2026-12-11T09:05+01:00"), attendu)

    def test_the_day_of_the_week_is_the_local_one(self):
        with mock.patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"}):
            i18n.reinitialiser()
            self.assertEqual(services_vues._date("2026-12-12T00:30+01:00"), "Saturday 12/12 00:30")
        i18n.reinitialiser()

    def test_a_source_that_fails(self):
        self.assertTrue(vues.en_panne(["x"] * 3, "warning"))
        self.assertFalse(vues.en_panne(["x", None, "x"], "warning"))
        self.assertFalse(vues.en_panne(["warning: slow"] * 3, "warning"))
        self.assertFalse(vues.en_panne(["x"], "warning"))


class TestMeeting(unittest.TestCase):
    @staticmethod
    def m(i, jour, titulaire=False, direct=True):
        return {"id": i, "recu_le": "2026-12-%02dT09:00:00Z" % jour, "du_titulaire": titulaire, "direct": direct}

    def ids(self, messages, proche=True, **kw):
        return [x["id"] for x in vues.derniers_echanges(messages, proche, "2026-12-04T09:00:00Z", **kw)]

    def test_a_meeting_put_off_three_days_ago_is_still_there(self):
        chat = [self.m(1, 8)]
        mails = [self.m(i, 9, direct=False) for i in range(2, 12)]
        siens = [self.m(i, 10, titulaire=True) for i in range(20, 30)]
        vus = self.ids(chat + mails + siens)
        self.assertEqual(vus, [1, 8, 9, 10, 11, 25, 26, 27, 28, 29])

    def test_the_last_one_of_the_others(self):
        self.assertEqual(self.ids([self.m(1, 8), self.m(2, 9, titulaire=True)], proche=False), [2])
        self.assertEqual(self.ids([self.m(1, 3)], proche=False), [])
        self.assertEqual(self.ids([self.m(1, 8), self.m(2, 9)], proche=False, vus={2}), [1])

    def test_the_organiser_first_then_what_is_open(self):
        self.assertEqual(vues.ordre_presents([4, 7, 5, 4, 9], 9, {5: [1]}), [9, 5, 4, 7])
        self.assertEqual(vues.ordre_presents([4, 7], None, {}), [4, 7])


class TestAwaiting(unittest.TestCase):
    def test_the_answer_to_an_invitation_awaits_nothing(self):
        def mot(canal, **kw):
            return dict({"canal_id": canal, "titre": "t", "canal_type": "conversation_mail", "emetteur": "titulaire",
                         "recu_le": "2026-12-10T09:00:00Z"}, **kw)
        vus = conversations.attente_reponse([mot(1), mot(2, meeting_response="accepted")], "2026-12-01T00:00:00Z",
                                            "2026-12-11T09:00:00Z")
        self.assertEqual([x["conversation"] for x in vus], [1])


class TestScreen(unittest.TestCase):
    def setUp(self):
        self._env = mock.patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"})
        self._env.start()
        i18n.reinitialiser()

    def tearDown(self):
        self._env.stop()
        i18n.reinitialiser()

    def test_the_day(self):
        lignes = services_vues.texte({
            "vue": "today", "maintenant": "2026-12-11T09:05+01:00", "consigne": "Read", "en_entier": "full",
            "derniere_collecte": [{"connecteur": "demo", "le": "2026-12-11T09:00+01:00"}],
            "agenda": [{"id": 5, "debut_paris": "2026-12-11T10:00+01:00", "fin_paris": "2026-12-11T11:00+01:00", "sujet": "Budget",
                        "organisateur": "Nadia", "toute_journee": False, "annule": True}],
            "points": [], "dossiers": [], "regles": []}, None)
        self.assertEqual(lignes, ["Friday 11/12 09:05", "Read", "Collected: demo 11/12 09:00", "── Meetings today",
                                  "   10:00-11:00 Budget · Nadia · CANCELLED", "full"])

    def test_a_meeting_the_owner_will_not_attend(self):
        e = {"id": 5, "debut_paris": "2026-12-11T10:00+01:00", "fin_paris": "2026-12-11T11:00+01:00", "sujet": "Budget",
             "organisateur": "Nadia", "toute_journee": False, "annule": False,
             "decision": {"decision": "je_decline", "libelle": "declined", "source": "assistant", "raison": "put off"}}
        lignes = services_vues.texte({"vue": "today", "maintenant": "2026-12-11T09:05+01:00", "consigne": "Read", "en_entier": "full",
                                      "derniere_collecte": [], "agenda": [e], "points": [],
                                      "attente": [{"conversation": 7, "titre": "Order", "le": "2026-12-10T10:00+01:00"}],
                                      "regles": []}, None)
        self.assertIn("declined — put off (noted by the agent)", lignes[4])
        self.assertIn("   Order · 10/12 10:00 · conversation 7", lignes)

    def test_who_will_not_be_there(self):
        for decision, attendu in (("je_decline", True), ("je_n_y_vais_pas_sans_repondre", True), ("j_y_vais", False),
                                  ("a_decider", False)):
            self.assertIs(agenda.sans_le_titulaire({"decision": decision}), attendu)
        self.assertFalse(agenda.sans_le_titulaire(None))

    def test_a_meeting(self):
        lignes = services_vues.texte({
            "vue": "meeting",
            "evenement": {"sujet": "Budget", "debut_paris": "2026-12-11T10:00+01:00", "annule": False,
                          "fin_paris": "2026-12-11T11:00+01:00", "organisateur": "Nadia",
                          "reponse_titulaire": None, "decision": None},
            "presents": [{"nom": "Nadia"}], "regles": [{"id": 3, "texte": "Be on time"}],
            "personnes": [{"nom": "Nadia", "echanges": [{"id": 12, "auteur": "Nadia", "le": "2026-12-08T10:00+01:00",
                                                         "extrait": "not this week"}]}]}, None)
        self.assertIn("     #12 Nadia, 08/12 10:00 : not this week", lignes)
        self.assertIn("   #3 Be on time", lignes)

    def test_the_other_forms_keep_their_screen(self):
        self.assertIsNone(services_vues.texte({"a_savoir": {}}, None))


if __name__ == "__main__":
    unittest.main()
