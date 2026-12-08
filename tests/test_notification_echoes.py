"""Pure unit tests for notification echoes (visum#69): recognition on sample notification subjects and bodies (English
and French), matching to an original chat message, the state of an echo, and the partial-reading hint decision. No
database, no server, no network."""
import unittest

from assistant.noyau import echos, triage

TEAMS = echos.EXPEDITEURS_NOTIFICATION["teams"][0]


def _mail(objet, corps, auteur_nom="Microsoft Teams", auteur_mail=TEAMS, recu_le="2026-12-08T10:30:00Z", mid=100):
    return {"id": mid, "objet": objet, "corps_texte": corps, "auteur_nom": auteur_nom, "auteur_mail": auteur_mail,
            "recu_le": recu_le}


def _chat(mid, texte, auteur="Nadia Kofi", recu_le="2026-12-08T10:00:00Z", canal_type="chat_1a1"):
    return {"id": mid, "corps_texte": texte, "auteur_nom": auteur, "recu_le": recu_le, "canal_type": canal_type}


class TestRecognition(unittest.TestCase):
    def test_subjects_english_and_french(self):
        cas = {"Nadia Kofi sent you a message": "Nadia Kofi", "Nadia Kofi sent a message": "Nadia Kofi",
               "Nadia Kofi mentioned you in a chat": "Nadia Kofi", "Nadia Kofi a envoyé un message": "Nadia Kofi",
               "Nadia Kofi a envoyé 2 messages dans votre conversation": "Nadia Kofi",
               "Nadia Kofi vous a mentionné dans votre conversation instantanée": "Nadia Kofi",
               "Nadia Kofi mentionné tout le monde dans une conversation": "Nadia Kofi"}
        for objet, nom in cas.items():
            self.assertEqual(echos.nom_notifie(objet, "Microsoft Teams"), nom, objet)

    def test_sender_name_and_summaries(self):
        self.assertEqual(echos.nom_notifie("Vous avez 3 messages non lus", "Marc Daniel dans Teams"), "Marc Daniel")
        self.assertEqual(echos.nom_notifie("You have 2 messages", "Marc Daniel in Teams"), "Marc Daniel")
        self.assertIsNone(echos.nom_notifie("Vous avez 1 message", "Vous avez une nouvelle activité dans Teams"))
        self.assertIsNone(echos.nom_notifie("You have 1 message", "You have new activity in Teams"))

    def test_excerpt_skips_invisible_characters_and_stops_at_a_banner(self):
        self.assertEqual(echos.extrait("Ça marche ‌ ‌\nSuite"), "camarche")
        self.assertIsNone(echos.extrait("ZjQcmQRYFpfptBannerStart\nThis Message Is From an External Sender"))
        self.assertIsNone(echos.extrait(" \n "))

    def test_only_known_notification_senders(self):
        self.assertEqual(echos.echo(_mail("Nadia Kofi sent a message", "See you at 10"))["plateforme"], "teams")
        self.assertIsNone(echos.echo(_mail("Nadia Kofi sent a message", "See you at 10",
                                           auteur_mail="nadia@example.com")))


class TestMatching(unittest.TestCase):
    CHATS = [_chat(1, "See you at 10 , in room B 👍"), _chat(2, "See you at 10", auteur="Marc Daniel"),
             _chat(3, "Something else"), _chat(4, "See you at 10", recu_le="2026-12-06T10:00:00Z"),
             _chat(5, "See you at 10", canal_type="conversation_mail")]

    def test_same_person_close_time_same_text(self):
        info = echos.echo(_mail("Nadia Kofi sent a message", "See you at 10, in room B"))
        self.assertEqual(echos.trouver_original(info, "2026-12-08T10:30:00Z", self.CHATS), 1)

    def test_closest_in_time_wins(self):
        chats = [_chat(1, "ok merci", recu_le="2026-12-08T08:00:00Z"), _chat(2, "ok merci", recu_le="2026-12-08T10:20:00Z")]
        info = echos.echo(_mail("Nadia Kofi sent a message", "OK merci 🙂"))
        self.assertEqual(echos.trouver_original(info, "2026-12-08T10:30:00Z", chats), 2)

    def test_no_match_keeps_an_ordinary_message(self):
        info = echos.echo(_mail("Kofi Marc sent a message", "See you at 10"))
        self.assertIsNone(echos.trouver_original(info, "2026-12-08T10:30:00Z", self.CHATS))
        late = echos.echo(_mail("Nadia Kofi sent a message", "See you at 10"))
        self.assertIsNone(echos.trouver_original(late, "2026-12-10T10:30:00Z", self.CHATS))

    def test_a_summary_needs_a_longer_excerpt(self):
        court = echos.echo(_mail("You have 1 message", "ok", auteur_nom="You have new activity in Teams"))
        self.assertIsNone(echos.trouver_original(court, "2026-12-08T10:30:00Z", [_chat(1, "ok")]))
        long_ = echos.echo(_mail("You have 1 message", "See you at 10, in room B",
                                 auteur_nom="You have new activity in Teams"))
        self.assertEqual(echos.trouver_original(long_, "2026-12-08T10:30:00Z", self.CHATS), 1)


def _m(**kw):
    return dict({"id": 100, "recu_le": "2026-12-08T10:30:00Z", "cree_le": "2026-12-08T10:30:00Z", "statut": "nouveau",
                 "statut_par": "code", "statut_raison": "collecte", "statut_le": "2026-12-08T10:30:00Z",
                 "emetteur": "autrui", "de_titulaire": 0, "auteur_personne_id": 7, "auteur_nom": "Nadia Kofi in Teams",
                 "auteur_mail": TEAMS, "auteur_nature": "humain", "urgence": "immediate", "dossier_id": None,
                 "dossier_etat": None, "role_titulaire": "to", "canal_id": 10}, **kw)


def _etat(m, echo_de):
    return triage.processing_state(m, (), {"canal_type": "conversation_mail", "connus": {7},
                                           "titulaire_participe": True, "phrases": (), "niveau": None,
                                           "classe_source": None, "echo_de": echo_de})


class TestState(unittest.TestCase):
    def test_an_echo_is_informational_and_points_to_its_original(self):
        e = _etat(_m(), 1)
        self.assertEqual((e["state"], e["cause"], e["echo_of"]), ("informational", "notification_echo", 1))

    def test_without_an_original_it_stays_an_ordinary_message(self):
        self.assertEqual(_etat(_m(), None)["cause"], "urgent")

    def test_an_explicit_status_still_wins(self):
        self.assertEqual(_etat(_m(statut="a_repondre", statut_par="titulaire"), 1)["cause"], "explicit_to_reply")


def _meta(mid, recu_le, canal_type):
    return {"id": mid, "recu_le": recu_le, "canal_type": canal_type}


class TestPartialReading(unittest.TestCase):
    TOUS = [_meta(1, "2026-12-01T10:00:00Z", "conversation_mail"), _meta(2, "2026-12-07T10:00:00Z", "chat_1a1"),
            _meta(3, "2026-12-05T10:00:00Z", "conversation_mail")]

    def test_newer_exchange_elsewhere(self):
        retenus = [m for m in self.TOUS if m["canal_type"] == "conversation_mail"]
        self.assertEqual(echos.indice_lecture_partielle(self.TOUS, retenus)["id"], 2)

    def test_nothing_newer_elsewhere(self):
        retenus = [m for m in self.TOUS if m["canal_type"] == "chat_1a1"]
        self.assertIsNone(echos.indice_lecture_partielle(self.TOUS, retenus))
        self.assertIsNone(echos.indice_lecture_partielle(self.TOUS, self.TOUS))

    def test_empty_filtered_reading(self):
        self.assertEqual(echos.indice_lecture_partielle(self.TOUS, [])["id"], 2)


if __name__ == "__main__":
    unittest.main()
