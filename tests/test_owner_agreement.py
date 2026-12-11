"""A text that commits the owner leaves only under a mandate, or with their agreement on this exact send. What must NOT
pass comes first. Pure: no database, no network."""
import unittest

from assistant import i18n
from assistant.noyau import preflight as pf

T0 = "2026-12-10T10:00:00Z"
PROP = {"etat": "decidee", "texte": "I will come on Tuesday", "destinataires": "Daniel, Nadia"}
REPONSE = {"reponse": "valide_tel_quel", "texte_final": "I will come on Tuesday"}
PAROLE = {"statut_verif": "verifiee", "source": "notes"}


def ecarts(prop=PROP, reponse=REPONSE, parole=PAROLE, verification="notes", texte="I will come on Tuesday", **kw):
    return pf.ecarts_accord(prop, reponse, parole, verification, texte, **kw)


def envoi(engagement="oui", **demande):
    ligne = {"id": 3, "action": "message", "canal_id": 7, "destinataires": [], "message_id": None, "engagement": engagement,
             "etat": "confirme", "expire_le": "2026-12-10T10:20:00Z", "texte_sha256": pf.hash_texte("x"), "envoi_id": None}
    return [r["code"] for r in pf.verifier_consommation(ligne, dict(
        {"action": "message", "canal_id": 7, "texte_sha256": pf.hash_texte("x"), "mandat_engagement": False}, **demande), T0)]


class TestAgreement(unittest.TestCase):
    def test_no_agreement(self):
        for kw in ({"prop": None, "reponse": None, "parole": None},
                   {"prop": dict(PROP, etat="ouverte"), "reponse": None, "parole": None},
                   {"prop": dict(PROP, etat="ouverte")},
                   {"prop": dict(PROP, etat="envoyee")},                              # it served once
                   {"reponse": dict(REPONSE, reponse="refuse")},
                   {"reponse": dict(REPONSE, reponse="sans_suite")},
                   {"reponse": dict(REPONSE, reponse="another_answer")},             # only the two that agree
                   {"parole": None},
                   {"parole": {"statut_verif": "non_verifiee", "source": "declaree"}}):   # declared, in a verified mode
            self.assertEqual(ecarts(**kw), ["accord"], kw)

    def test_another_text(self):
        self.assertEqual(ecarts(texte="I will come on Wednesday"), ["texte"])
        corrige = {"reponse": "corrige", "texte_final": "I will come on Friday"}
        self.assertEqual(ecarts(reponse=corrige), ["texte"])
        self.assertEqual(ecarts(reponse=corrige, texte="I will come on Friday"), [])

    def test_someone_else(self):
        self.assertEqual(ecarts(destinataires="Nadia, Daniel"), [])
        self.assertEqual(ecarts(destinataires="Nadia, Daniel, Anne"), ["destinataires"])
        self.assertEqual(ecarts(destinataires="Nadia"), ["destinataires"])

    def test_an_image_or_an_unknown_group(self):
        self.assertEqual(ecarts(ajouts=True, membres_lies=False), ["ajouts", "membres"])

    def test_declared_agreement_follows_the_setting(self):
        declaree = {"statut_verif": "non_verifiee", "source": "declaree"}
        self.assertEqual(ecarts(parole=declaree, verification="none"), [])
        self.assertEqual(ecarts(parole=declaree, verification="bridge"), ["accord"])


class TestSend(unittest.TestCase):
    def test_refused_by_default(self):
        self.assertEqual(envoi(), ["engagement_sans_mandat"])                # reaction, calendar: no agreement is passed
        self.assertEqual(envoi(accord=None), ["engagement_sans_mandat"])
        for e in ("accord", "texte", "destinataires", "ajouts", "membres"):
            self.assertEqual(envoi(accord=[e]), ["engagement_sans_mandat"], e)

    def test_allowed_with_the_agreement_or_the_mandate(self):
        self.assertEqual(envoi(accord=[]), [])
        self.assertEqual(envoi(accord=["accord"], mandat_engagement=True), [])
        self.assertEqual(envoi(engagement="non"), [])

    def test_the_agreement_excuses_nothing_else(self):
        self.assertEqual(envoi(accord=[], texte_sha256="other"), ["preflight_texte_different"])

    def test_the_refusal_says_what_is_missing(self):
        raison = pf.controler_engagement("oui", False, ["destinataires"])[0]["raison"]
        self.assertIn(i18n.t("preflight.engagement_ecart_destinataires"), raison)


class TestOpening(unittest.TestCase):
    def test_what_can_be_prepared(self):
        self.assertTrue(pf.engagement_sur_accord("message", "proposition"))
        self.assertTrue(pf.engagement_sur_accord("message", "auto"))
        for operation in ("repondre", "creer", "transferer"):
            self.assertTrue(pf.engagement_sur_accord("mail", "proposition", operation), operation)
            self.assertTrue(pf.engagement_sur_accord("mail", "auto", operation), operation)

    def test_what_cannot(self):
        for cas in (("message", "jamais"), ("mail", "jamais", "repondre"), ("mail", "jamais", "creer"),
                    ("mail", "jamais", "transferer"), ("reaction", "proposition"), ("agenda", "proposition"),
                    ("mail", "proposition", None), ("mail", "proposition", "supprimer")):
            self.assertFalse(pf.engagement_sur_accord(*cas), cas)

    def test_an_approval_alone_agrees_to_a_new_mail_or_a_forward(self):
        verifiee = {"statut_verif": "verifiee", "source": "notes"}
        declaree = {"statut_verif": "declaree", "source": "declaree"}
        self.assertEqual(pf.ecarts_accord_parole(verifiee, "notes"), [])
        self.assertEqual(pf.ecarts_accord_parole(None, "notes"), ["accord"])
        self.assertEqual(pf.ecarts_accord_parole(declaree, "notes"), ["accord"])

class TestWording(unittest.TestCase):
    def raison(self, **kw):
        return pf.controler_engagement("oui", False, **kw)[0]["raison"]

    def test_the_mode_never_promises_no_way_out(self):
        for operation in (None, "creer", "transferer", "repondre"):
            raison = self.raison(accord=["accord"], envoi="jamais", operation_mail=operation)
            self.assertNotIn("--approval", raison, operation)
            self.assertNotIn("--preflight", raison, operation)
            self.assertNotIn("proposal", raison, operation)

    def test_a_new_mail_or_a_forward_misses_the_approval_not_a_proposal(self):
        for operation in ("creer", "transferer"):
            raison = self.raison(accord=["accord"], operation_mail=operation)
            self.assertTrue(raison.endswith("the owner's approval is missing (`--approval`, accepted)."), raison)
            self.assertNotIn("no proposal they agreed to", raison)

    def test_a_reply_or_a_message_still_misses_a_proposal(self):
        for operation in (None, "repondre"):
            self.assertIn("no proposal they agreed to", self.raison(accord=["accord"], operation_mail=operation))

    def test_the_alert_of_a_new_mail_or_a_forward_names_no_proposal_command(self):
        for operation in ("creer", "transferer"):
            texte = pf.texte_alerte_accord(operation)
            self.assertNotIn("propose", texte.replace("proposal answers", ""))
            self.assertNotIn("proposal decide", texte)
            self.assertIn("--approval", texte)
            self.assertIn("mail " + {"creer": "create", "transferer": "forward"}[operation], texte)

    def test_the_alert_of_a_reply_keeps_the_proposal_path(self):
        self.assertIn("proposal decide", pf.texte_alerte_accord("repondre"))
        self.assertIn("--proposal ID --approval", pf.texte_alerte_accord("repondre", True, 12))


if __name__ == "__main__":
    unittest.main()
