"""Blind copy (`--bcc`) on outgoing mail: declared only, never inherited, sealed by the pre-flight, read back in the draft,
refused by a connector that cannot send it, and kept out of the message an SMTP server delivers. Pure: no database, no
server, no network, no file read."""
import hashlib
import types
import unittest

from assistant import services_mail as sm
from assistant.connecteurs.gmail import analyse as gmail
from assistant.connecteurs.imap import analyse as imap
from assistant.connecteurs.m365 import analyse as m365
from assistant.noyau import mail as mp

MOI = ["owner@example.test"]
PAUL = "paul@example.test"
NADIA = "nadia@example.test"
ARCHIVE = "archive@example.org"
SANS = {"to": [PAUL], "cc": [], "bcc": []}
AVEC = {"to": [PAUL], "cc": [], "bcc": [ARCHIVE]}


class TestRecipients(unittest.TestCase):
    def calc(self, op="creer", to=(PAUL,), cc=(), bcc=(), original=None):
        return mp.calculer_destinataires(op, original, list(to), list(cc), MOI, list(bcc))

    def test_declared_bcc_is_kept_normalised(self):
        c = self.calc(bcc=["Archive@Example.org", "archive@example.org"])
        self.assertEqual((c["to"], c["cc"], c["bcc"], c["erreurs"]), ([PAUL], [], [ARCHIVE], []))

    def test_no_bcc_by_default_even_on_a_reply(self):
        c = mp.calculer_destinataires("repondre", {"auteur_mail": NADIA, "de_titulaire": False}, [], [], MOI)
        self.assertEqual((c["to"], c["bcc"]), ([NADIA], []))

    def test_owner_and_visible_addresses_leave_bcc(self):
        c = self.calc(cc=[NADIA], bcc=["owner@example.test", PAUL, NADIA, ARCHIVE])
        self.assertEqual(c["bcc"], [ARCHIVE])
        self.assertEqual(len(c["retires"]), 3)

    def test_unreadable_bcc_is_an_error(self):
        c = self.calc(bcc=["not an address"])
        self.assertTrue(c["erreurs"])
        self.assertEqual(c["bcc"], [])

    def test_blocklist_and_domain_alerts_cover_bcc(self):
        self.assertEqual(mp.liste_noire(AVEC, ["example.org"]), [{"adresse": ARCHIVE, "motif": "example.org"}])
        self.assertIn({"adresse": ARCHIVE, "role": "bcc"}, mp.alertes_domaine(AVEC, "example.test"))


class TestSeal(unittest.TestCase):
    def test_fingerprint_without_bcc_is_unchanged(self):
        ancien = hashlib.sha256("\n".join(["objet=S", "to=" + PAUL, "cc=", "bcc="]).encode("utf-8")).hexdigest()
        self.assertEqual(mp.hash_mail("S", SANS, []), ancien)
        self.assertEqual(mp.hash_mail("S", {"to": [PAUL], "cc": []}, []), ancien)

    def test_fingerprint_binds_bcc(self):
        self.assertNotEqual(mp.hash_mail("S", AVEC, []), mp.hash_mail("S", SANS, []))
        self.assertNotEqual(mp.hash_mail("S", AVEC, []), mp.hash_mail("S", dict(AVEC, bcc=[NADIA]), []))

    def ligne(self, decl):
        return {"mail_operation": "creer", "destinataires_mail": decl, "objet_confirme": "S", "pieces_jointes": [],
                "mail_sha256": mp.hash_mail("S", decl, [])}

    def codes(self, decl, envoi):
        return [r["code"] for r in mp.verifier_liaison(self.ligne(decl), "creer", "S", envoi, [])]

    def test_bcc_added_removed_or_changed_after_confirmation_is_refused(self):
        self.assertEqual(self.codes(SANS, AVEC), ["preflight_destinataires_differents"])
        self.assertEqual(self.codes(AVEC, SANS), ["preflight_destinataires_differents"])
        self.assertEqual(self.codes(AVEC, dict(AVEC, bcc=[NADIA])), ["preflight_destinataires_differents"])

    def test_same_bcc_passes(self):
        self.assertEqual(self.codes(AVEC, {"to": [PAUL], "cc": [], "bcc": [ARCHIVE]}), [])
        self.assertEqual(self.codes(SANS, SANS), [])

    def test_reservation_key_ignores_bcc(self):
        self.assertEqual(mp.cle_reservation("repondre", 7, AVEC), mp.cle_reservation("repondre", 7, SANS))


class TestControls(unittest.TestCase):
    def codes(self, **kw):
        d = {"operation": "creer", "mode": {"envoi": "proposition"}, "auto_suspendu": False, "proposition": None,
             "parole": {"statut_verif": "verifiee"}, "destinataires": AVEC, "liste_noire": [], "pieces_non_lues": 0}
        d.update(kw)
        return [r["code"] for r in mp.controler_mail(d)]

    def test_bcc_refused_unless_the_connector_supports_it(self):
        self.assertEqual(self.codes(), ["copie_cachee"])
        self.assertEqual(self.codes(copie_cachee_possible=False), ["copie_cachee"])
        self.assertEqual(self.codes(copie_cachee_possible=True), [])

    def test_bcc_never_turns_a_proposal_into_a_sent_mail(self):
        message = {"id": 3, "auteur_mail": NADIA, "de_titulaire": False, "objet": "Q3"}
        avec = {"to": [NADIA], "cc": [], "bcc": [ARCHIVE]}
        self.assertFalse(mp.a_l_expediteur_seul(message, avec, MOI))
        self.assertTrue(mp.a_l_expediteur_seul(message, dict(avec, bcc=[]), MOI))
        refus = mp.verifier_proposition({"id": 9, "message_id": 3}, "conversation_mail", "repondre", message, "ok", "ok",
                                        "Re: Q3", avec, [], MOI)
        self.assertEqual([r["code"] for r in refus], ["proposition_mail_different"])

    def test_service_refusal_and_connector_argument(self):
        sans = types.SimpleNamespace()
        avec = types.SimpleNamespace(COPIE_CACHEE=True)
        self.assertEqual([r["code"] for r in sm.refus_copie_cachee(AVEC, sans, "demo")], ["copie_cachee"])
        self.assertEqual(sm.refus_copie_cachee(AVEC, avec, "m365"), [])
        self.assertEqual(sm.refus_copie_cachee(SANS, sans, "demo"), [])
        self.assertEqual(sm._avec_bcc(SANS), {})
        self.assertEqual(sm._avec_bcc(AVEC), {"bcc": [ARCHIVE]})
        self.assertEqual(sm.resoudre_bcc(None, None), ([], {}))


class TestConnectors(unittest.TestCase):
    def test_m365_bodies_set_bcc_explicitly(self):
        for corps in (m365.corps_reply([PAUL], [], "<p>x</p>", "S", [ARCHIVE]),
                      m365.corps_forward([PAUL], [], "<p>x</p>", "S", [ARCHIVE])):
            self.assertEqual(corps["message"]["bccRecipients"], [{"emailAddress": {"address": ARCHIVE}}])
        self.assertEqual(m365.corps_brouillon([PAUL], [], "S", "<p>x</p>", [ARCHIVE])["bccRecipients"],
                         [{"emailAddress": {"address": ARCHIVE}}])
        self.assertEqual(m365.corps_reply([PAUL], [], "<p>x</p>")["message"]["bccRecipients"], [])

    def test_gmail_draft_carries_bcc_only_when_declared(self):
        avec = gmail.lire_mime(gmail.construire_mime([PAUL], [], "S", "<p>x</p>", [], None, [ARCHIVE]))
        self.assertEqual((avec["to"], avec["bcc"]), ([PAUL], [ARCHIVE]))
        sans = gmail.construire_mime([PAUL], [], "S", "<p>x</p>")
        self.assertNotIn(b"Bcc:", sans)
        with self.assertRaises(ValueError):
            gmail.construire_mime([PAUL], [], "S", "<p>x</p>", [], None, ["a@example.org\r\nTo: x@example.org"])

    def test_imap_delivered_message_has_no_bcc(self):
        piece = [{"nom": "q3.pdf", "mime": "application/pdf", "contenu": b"%PDF-1"}]
        octets = imap.construire_mime(PAUL, [NADIA], [], "S", "<p>x</p>", piece, None,
                                      [ARCHIVE, "a-very-long-blind-copy-address-for-folding@example.org"] * 3)
        self.assertEqual(len(imap.lire_mime(octets)["bcc"]), 2)
        remis = imap.sans_copie_cachee(octets)
        vu = imap.lire_mime(remis)
        self.assertEqual((vu["to"], vu["cc"], vu["bcc"]), ([NADIA], [], []))
        self.assertNotIn(b"example.org", remis.split(b"\n\n", 1)[0])
        self.assertEqual(vu["pieces"], imap.lire_mime(octets)["pieces"])
        self.assertEqual(octets.split(b"\n\n", 1)[1], remis.split(b"\n\n", 1)[1])

    def test_imap_without_bcc_is_delivered_byte_for_byte(self):
        octets = imap.construire_mime(PAUL, [NADIA], [], "S", "<p>x</p>")
        self.assertEqual(imap.sans_copie_cachee(octets), octets)


if __name__ == "__main__":
    unittest.main()
