"""Tests purs du lot N12 (réveil `message_entrant` ; groupes où l'assistant a écrit) : périmètre, priorité, regroupement, hors-créneau, délai de re-signe."""
import unittest

from assistant import collecte
from assistant.connecteurs.m365 import analyse
from assistant.noyau import regles, suivi

def _en_francais(fn):
    """Ce test vérifie le texte français, mot pour mot (installation réglée en `fr`)."""
    return __import__("unittest.mock").mock.patch.dict(__import__("os").environ, {"VISUM_LANG": "fr"})(fn)


MOI = {"adresses": ["camille@x.fr"], "compte_id": "aad-titulaire", "mail": "camille@x.fr"}
CTX = {"adresses_titulaire": {"camille@x.fr"}, "titulaire_participe": False, "assistant_participe": False}


def m(**kw):
    base = {"emetteur": "autrui", "auteur_nom": "Yves Collin", "auteur_mail": None, "auteur_nature": "humain",
            "destinataires": [], "classification": None, "mentionne_titulaire": False}
    base.update(kw)
    return base


def mail(**kw):
    kw.setdefault("auteur_mail", "yves@x.fr")
    kw.setdefault("destinataires", [{"mail": "camille@x.fr", "role": "to"}])
    return m(**kw)


def concerne(msg, type_, **ctx):
    return regles.message_entrant_concerne(msg, {"type": type_}, dict(CTX, **ctx))


class TestPerimetre(unittest.TestCase):
    def test_1a1_autrui(self):
        self.assertTrue(concerne(m(), "chat_1a1"))

    def test_jamais_titulaire_ni_assistant(self):
        for e in ("titulaire", "assistant", "assistant_presume"):
            self.assertFalse(concerne(m(emetteur=e), "chat_1a1"), e)

    def test_1a1_automate_ou_machine(self):
        self.assertFalse(concerne(m(auteur_nature="machine"), "chat_1a1"))
        self.assertFalse(concerne(m(auteur_nom="Teams", auteur_mail="no-reply@x.fr"), "chat_1a1"))

    def test_mail_direct(self):
        self.assertTrue(concerne(mail(), "conversation_mail"))

    def test_mail_en_copie(self):
        self.assertFalse(concerne(mail(destinataires=[{"mail": "camille@x.fr", "role": "cc"}]), "conversation_mail"))

    def test_mail_liste_de_diffusion(self):
        self.assertFalse(concerne(mail(destinataires=[{"mail": "liste@x.fr", "role": "to"}]), "conversation_mail"))

    def test_mail_automate(self):
        for a in ("noreply@ticketcenter.fr", "no-reply@jeux-gratuits.example", "postmaster@x.fr",
                  "MAILER-DAEMON@x.fr"):
            self.assertFalse(concerne(mail(auteur_mail=a), "conversation_mail"), a)

    def test_un_mot_ne_fait_pas_un_automate(self):
        """visum#127: an ordinary word does not mute a correspondent the owner writes to."""
        for nom, a in (("Nadia Newsletter", "nadia@example.com"), ("Marc", "marc@mailing.example"),
                       ("Kofi", "kofi@notification.example")):
            self.assertFalse(regles.est_automate(nom, a), a)

    def test_un_automate_inconnu_ne_reveille_toujours_pas(self):
        """visum#127: a sender the owner never wrote to stays silent whatever its address."""
        for classe in ("other", "primary", None):
            niveau = suivi.niveau_defaut({"connu": False, "automate": False, "auteur_nature": "humain",
                                          "source_class": classe, "role_titulaire": "to",
                                          "canal_type": "conversation_mail"})
            self.assertNotIn(niveau, suivi.REVEILLENT, classe)

    def test_mail_nature_machine(self):
        self.assertFalse(concerne(mail(auteur_nature="machine"), "conversation_mail"))

    def test_mail_classification_other(self):
        self.assertFalse(concerne(mail(classification="other"), "conversation_mail"))
        self.assertTrue(concerne(mail(classification="focused"), "conversation_mail"))

    def test_groupe_muet(self):
        self.assertFalse(concerne(m(), "chat_groupe"))

    def test_groupe_ou_titulaire_participe(self):
        self.assertTrue(concerne(m(), "chat_groupe", titulaire_participe=True))

    def test_groupe_ou_assistant_participe(self):
        self.assertTrue(concerne(m(), "chat_groupe", assistant_participe=True))

    def test_groupe_assistant_participe_mais_automate_ou_machine(self):
        self.assertFalse(concerne(m(auteur_nom="Teams", auteur_mail="no-reply@x.fr"), "chat_groupe", assistant_participe=True))
        self.assertFalse(concerne(m(auteur_nature="machine"), "chat_groupe", assistant_participe=True))

    def test_groupe_mention(self):
        self.assertTrue(concerne(m(mentionne_titulaire=True), "chat_groupe"))

    def test_autres_types(self):
        for t in ("notes", "agenda", "canal_equipe"):
            self.assertFalse(concerne(m(), t), t)


class TestAnalyse(unittest.TestCase):
    def test_mentions(self):
        raw = {"id": "1", "messageType": "message", "createdDateTime": "2026-10-16T10:00:00Z",
               "from": {"user": {"id": "u1", "displayName": "Y"}}, "body": {"content": "a", "contentType": "text"},
               "mentions": [{"id": 0, "mentioned": {"user": {"id": "aad-titulaire"}}}]}
        self.assertTrue(analyse.analyser_message_chat(raw, "c", MOI)["mentionne_titulaire"])
        raw["mentions"] = [{"id": 0, "mentioned": {"user": {"id": "autre"}}}]
        self.assertFalse(analyse.analyser_message_chat(raw, "c", MOI)["mentionne_titulaire"])
        raw.pop("mentions")
        self.assertFalse(analyse.analyser_message_chat(raw, "c", MOI)["mentionne_titulaire"])

    def test_classification(self):
        raw = {"id": "1", "receivedDateTime": "2026-10-16T10:00:00Z", "from": {"emailAddress": {"address": "a@b.fr"}},
               "inferenceClassification": "other"}
        self.assertEqual(analyse.analyser_mail(raw, MOI)["classification"], "other")


def etat(**kw):
    e = {"maintenant": "2026-10-16T12:00:00Z", "messages_nouveaux": []}
    e.update(kw)
    return e


def mn(i, **kw):
    d = {"id": i, "canal_id": 1, "message_entrant": True}
    d.update(kw)
    return d


class TestPlanification(unittest.TestCase):
    def test_un_seul_reveil_pour_trois_messages(self):
        r = regles.planifier_reveils(etat(messages_nouveaux=[mn(1), mn(2, canal_id=2), mn(3)]))
        self.assertEqual([(x["motif"], x["message_ids"]) for x in r], [("message_entrant", [1, 2, 3])])

    def test_priorite(self):
        e = etat(messages_nouveaux=[mn(1, notes_titulaire=True), mn(2, couvert_par_mandat_auto=True), mn(3, urgence="immediate"),
                                    mn(4), mn(5, message_entrant=False, sujet_a_cadrer=True)])
        r = regles.planifier_reveils(e)
        self.assertEqual([(x["motif"], x["message_ids"]) for x in r],
                         [("titulaire", [1]), ("canal_auto", [2]), ("urgent", [3]), ("message_entrant", [4]),
                          ("sujet_a_cadrer", [5])])

    def test_message_entrant_avant_sujet_a_cadrer(self):
        r = regles.planifier_reveils(etat(messages_nouveaux=[mn(1, sujet_a_cadrer=True)]))
        self.assertEqual([x["motif"] for x in r], ["message_entrant"])

    def test_fusion_dans_reveil_ouvert(self):
        r = regles.planifier_reveils(etat(messages_nouveaux=[mn(1)], reveil_ouvert={"id": 9, "motifs": ["point"]}))
        self.assertEqual([(x["motif"], x["fusionner_dans"]) for x in r], [("message_entrant", 9)])

    def test_hors_creneau_n_emet_rien(self):
        self.assertEqual(regles.planifier_reveils(etat(hors_creneau=True, messages_nouveaux=[mn(1)])), [])

    def test_hors_creneau_titulaire_seul(self):
        r = regles.planifier_reveils(etat(hors_creneau=True, messages_nouveaux=[mn(1), mn(2, notes_titulaire=True)]))
        self.assertEqual([x["motif"] for x in r], ["titulaire"])

    def test_sans_drapeau_rien(self):   # réglage off / croisière : la collecte ne pose pas le drapeau
        self.assertEqual(regles.planifier_reveils(etat(messages_nouveaux=[mn(1, message_entrant=False)])), [])

    @_en_francais
    def test_signe_sans_contenu_et_delai_dix_minutes(self):
        self.assertEqual(regles.ligne_signe(12, "message_entrant"), "réveil 12 : message_entrant")
        self.assertEqual(collecte.delai_resigne_min("message_entrant"), 10)
        self.assertEqual(collecte.motif_principal(["sujet_a_cadrer", "message_entrant", "point"]), "message_entrant")


if __name__ == "__main__":
    unittest.main()
