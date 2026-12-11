"""The quoted end of a mail is left out only when it is certain. What must stay whole comes first. Pure."""
import unittest

from assistant.noyau import citation

ANCIEN = {"id": 41, "objet": "RE: Budget", "corps_texte": "Hello,\nCan we meet on Tuesday, at 10?\n\nDaniel"}
ENTETE = ("From: Daniel <daniel@example.org>\nSent: Monday, December 7, 2026 10:00\nTo: Nadia <nadia@example.org>\n"
          "Subject: RE: Budget\n\n")
MAIL = "Yes, with pleasure.\n\n________________________________\n" + ENTETE + ANCIEN["corps_texte"]


def trouver(texte, objet="RE: Budget", precedents=(ANCIEN,)):
    return citation.trouver(texte, objet, list(precedents))


class TestWhole(unittest.TestCase):
    def test_an_answer_inside_or_after_the_quote(self):
        for avant, apres in (("at 10?", "at 10?\nYes!"), ("Daniel", "Daniel\nOK for me"), ("Hello,", "Hello, (see in red)"),
                             ("at 10?", "at 10? 👍"), ("at 10?", "at 10??"), ("at 10?", "at 10? https://example.org/room"),
                             ("at 10?", "at 10? [image 1]"), ("Tuesday", "Wednesday"), ("at 10?", "")):
            debut = MAIL.index("Hello")
            texte = MAIL[:debut] + MAIL[debut:].replace(avant, apres)
            self.assertNotEqual(texte, MAIL)
            self.assertIsNone(trouver(texte), apres)

    def test_a_forward(self):
        for objet in ("TR: Budget", "FW: Budget", "Fwd: Budget", "RE: TR: Budget", "tr : Budget"):
            self.assertIsNone(trouver(MAIL, objet), objet)

    def test_the_earlier_mail_is_not_there(self):
        self.assertIsNone(trouver(MAIL, precedents=()))
        self.assertIsNone(trouver(MAIL, precedents=[dict(ANCIEN, corps_texte="Something else")]))
        self.assertIsNone(trouver(MAIL, precedents=[dict(ANCIEN, corps_texte=None)]))

    def test_no_sure_mark(self):
        sans_objet = MAIL.replace("Subject: RE: Budget\n", "")
        desordre = MAIL.replace("From: Daniel <daniel@example.org>\n", "").replace("\n\nHello", "\nFrom: Daniel\n\nHello")
        for texte in (sans_objet, desordre, "Yes.\n\n" + ANCIEN["corps_texte"], "Yes.\n> " + ANCIEN["corps_texte"], "", None):
            self.assertIsNone(trouver(texte))

    def test_nothing_new(self):
        self.assertIsNone(trouver(ENTETE + ANCIEN["corps_texte"]))
        self.assertIsNone(trouver("________\n" + ENTETE + ANCIEN["corps_texte"]))


class TestCut(unittest.TestCase):
    def test_the_new_part_only(self):
        debut, source = trouver(MAIL)
        self.assertEqual(MAIL[:debut].split(), ["Yes,", "with", "pleasure.", "_" * 32])
        self.assertEqual(source, 41)

    def test_in_french(self):
        texte = "Oui.\nDe : Daniel\nEnvoyé : lundi 7 décembre 2026\nÀ : Nadia\nCc : Anne\nObjet : RE: Budget\n\n" + \
            ANCIEN["corps_texte"]
        self.assertEqual(trouver(texte), (texte.index("De :"), 41))

    def test_a_mail_stored_without_lines(self):
        texte = " ".join(MAIL.split())
        self.assertEqual(trouver(texte), (texte.index("From:"), 41))

    def test_the_layout_and_the_punctuation_do_not_count(self):
        texte = MAIL.replace("Hello,\nCan we", "Hello : can  we").replace("Tuesday, at", "Tuesday at")
        self.assertIsNotNone(trouver(texte))

    def test_the_whole_quote_is_one_earlier_mail_with_its_own_quote(self):
        chaine = dict(ANCIEN, id=44, corps_texte=MAIL)
        texte = "Thanks.\n" + ENTETE + MAIL
        self.assertEqual(trouver(texte, precedents=[chaine, ANCIEN]), (8, 44))

    def test_a_text_cut_short_at_collection(self):
        long = dict(ANCIEN, corps_texte=" ".join("word%d" % i for i in range(60)))
        entier = "Yes.\n" + ENTETE + long["corps_texte"]
        for n, trouve in ((len(entier) - 100, True), (len(entier) - 102, True), (len(entier) - 350, False)):
            vu = citation.trouver(entier[:n] + "…", "RE: Budget", [long], coupe=True)
            self.assertEqual(vu, (entier.index("From:"), 41) if trouve else None)
            self.assertIsNone(citation.trouver(entier[:n], "RE: Budget", [long]))
        self.assertIsNone(citation.trouver(entier[:300] + " an answer " + entier[300:400], "RE: Budget", [long], coupe=True))

    def test_a_hostile_mail_stays_quick(self):
        self.assertIsNone(trouver("From: " * 5000 + "Sent: " * 5000 + "To: " * 5000))


if __name__ == "__main__":
    unittest.main()
