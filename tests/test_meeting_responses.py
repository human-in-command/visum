"""Pure unit tests for meeting answers (visum#88): the Microsoft 365 parser, the recognition of an answer collected
before the column, and the state precedence with an urgency rule matching a bare answer. No database, no server, no
network."""
import unittest

from assistant.connecteurs.m365 import analyse
from assistant.noyau import regles, triage

MOI = {"adresses": ["daniel@x.fr"], "compte_id": None, "mail": "daniel@x.fr"}
NADIA = 11


def _raw(**kw):
    return dict({"id": "1", "receivedDateTime": "2026-12-08T10:00:00Z", "subject": "Accepted: Weekly review",
                 "from": {"emailAddress": {"address": "nadia@example.com", "name": "Nadia"}},
                 "@odata.type": "#microsoft.graph.eventMessageResponse"}, **kw)


class TestParser(unittest.TestCase):
    def test_response_type_from_graph(self):
        self.assertEqual(analyse.reponse_reunion(_raw(responseType="accepted")), "accepted")
        self.assertEqual(analyse.reponse_reunion(_raw(responseType="tentativelyAccepted")), "tentative")
        self.assertEqual(analyse.reponse_reunion(_raw(meetingMessageType="meetingDeclined")), "declined")

    def test_kind_from_the_subject_when_graph_gives_none(self):
        self.assertEqual(analyse.reponse_reunion(_raw(subject="Refusé : Point hebdo")), "declined")
        self.assertEqual(analyse.reponse_reunion(_raw(subject="Weekly review")), "unknown")

    def test_other_mails_are_not_answers(self):
        self.assertIsNone(analyse.reponse_reunion(_raw(**{"@odata.type": "#microsoft.graph.eventMessageRequest"})))
        self.assertIsNone(analyse.reponse_reunion({"subject": "Accepted: Weekly review"}))

    def test_parsed_mail_carries_it(self):
        self.assertEqual(analyse.analyser_mail(_raw(responseType="declined"), MOI)["reponse_reunion"], "declined")
        self.assertIsNone(analyse.analyser_mail(_raw(**{"@odata.type": None}), MOI)["reponse_reunion"])


class TestSubjectPrefix(unittest.TestCase):
    def test_outlook_prefixes_english_and_french(self):
        cas = {"Accepted: Budget": "accepted", "Accepté : Budget": "accepted", "Accepté : Budget": "accepted",
               "Declined: Budget": "declined", "Refusé : Budget": "declined", "Tentative: Budget": "tentative",
               "Provisoire : Budget": "tentative"}
        for objet, attendu in cas.items():
            self.assertEqual(regles.reponse_reunion_objet(objet), attendu, objet)

    def test_other_subjects(self):
        for objet in ("RE: Accepted: Budget", "Budget accepted", "Canceled: Budget", "Annulé : Budget", "", None):
            self.assertIsNone(regles.reponse_reunion_objet(objet), objet)


class TestBare(unittest.TestCase):
    def test_marked_or_recognised_with_an_empty_body(self):
        self.assertTrue(regles.reponse_reunion_nue({"meeting_response": "accepted", "corps_texte": " "}))
        self.assertTrue(regles.reponse_reunion_nue({"objet": "Accepté : Budget", "corps_texte": "",
                                                    "canal_type": "conversation_mail"}))

    def test_a_comment_makes_it_an_ordinary_message(self):
        self.assertFalse(regles.reponse_reunion_nue({"meeting_response": "declined", "corps_texte": "Away that week."}))

    def test_prefix_only_counts_on_mail(self):
        self.assertFalse(regles.reponse_reunion_nue({"objet": "Accepted: Budget", "corps_texte": "",
                                                     "canal_type": "chat_1a1"}))


def _m(**kw):
    return dict({"id": 1, "recu_le": "2026-12-08T10:00:00Z", "cree_le": "2026-12-08T10:00:00Z", "statut": "nouveau",
                 "statut_par": "code", "statut_raison": "collecte", "statut_le": "2026-12-08T10:00:00Z",
                 "emetteur": "autrui", "de_titulaire": 0, "auteur_personne_id": NADIA, "auteur_nom": "Nadia",
                 "auteur_mail": "nadia@example.com", "auteur_nature": "humain", "urgence": "immediate",
                 "dossier_id": None, "dossier_etat": None, "role_titulaire": "to", "canal_id": 10,
                 "objet": "Accepted: Budget", "corps_texte": "", "meeting_response": "accepted"}, **kw)


def _etat(m):
    return triage.processing_state(m, (), {"canal_type": "conversation_mail", "connus": {NADIA},
                                           "titulaire_participe": True, "phrases": (), "niveau": None,
                                           "classe_source": None})


class TestPrecedence(unittest.TestCase):
    def test_bare_answer_is_informational_even_when_urgent(self):
        self.assertEqual((_etat(_m())["state"], _etat(_m())["cause"]), ("informational", "meeting_response"))

    def test_collected_before_the_column(self):
        e = _etat(_m(meeting_response=None, objet="Accepté : Budget"))
        self.assertEqual((e["state"], e["cause"]), ("informational", "meeting_response"))

    def test_answer_with_a_comment_keeps_its_urgency(self):
        self.assertEqual(_etat(_m(corps_texte="Will be 10 min late."))["cause"], "urgent")

    def test_explicit_status_and_case_still_win(self):
        self.assertEqual(_etat(_m(statut="a_repondre", statut_par="titulaire"))["cause"], "explicit_to_reply")
        self.assertEqual(_etat(_m(dossier_id=3, dossier_etat="ouvert"))["cause"], "case")


if __name__ == "__main__":
    unittest.main()
