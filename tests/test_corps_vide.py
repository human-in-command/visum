"""visum#163 : une partie texte vide cède la place au HTML, le texte alternatif d'une image compte, et l'état
« pas de texte » se dit à l'affichage. Tests purs."""
import email.message
import email.policy
import unittest

from assistant import services_etat
from assistant.connecteurs.gmail import analyse as gmail
from assistant.connecteurs.imap import analyse as imap
from tests.test_connecteur_gmail import partie


def _mime(plain, html):
    em = email.message.EmailMessage()
    em.set_content(plain)
    em.add_alternative(html, subtype="html")
    return email.message_from_bytes(em.as_bytes(), policy=email.policy.default)


class GmailCorpsVide(unittest.TestCase):
    def test_texte_vide_cede_au_html(self):
        charge = {"parts": [partie("text/plain", b" \n "), partie("text/html", b"<p>Bonjour</p>", piece_id="1")]}
        self.assertEqual(gmail.corps_et_pieces(charge)[0], "Bonjour")

    def test_texte_present_reste_prioritaire(self):
        charge = {"parts": [partie("text/plain", b"Salut"), partie("text/html", b"<p>Autre</p>", piece_id="1")]}
        self.assertEqual(gmail.corps_et_pieces(charge)[0], "Salut")

    def test_alt_de_l_image(self):
        self.assertEqual(gmail.texte_de_html('<p><img src="https://x.test/a.png" alt="Facture 12"></p>'), "Facture 12")

    def test_alt_vide_ne_plante_pas(self):
        self.assertEqual(gmail.texte_de_html('<p>Salut <img src="a.png" alt=""><img src="b.png"></p>'), "Salut")

    def test_html_sans_texte_reste_vide(self):
        self.assertEqual(gmail.texte_de_html('<img src="https://x.test/a.png">'), "")


class ImapCorpsVide(unittest.TestCase):
    def test_texte_vide_cede_au_html(self):
        corps, _, _ = imap.extraire_corps_et_pieces(_mime(" ", "<p>Bonjour</p>"))
        self.assertEqual(corps, "Bonjour")

    def test_alt_vide_ne_plante_pas(self):
        self.assertEqual(imap._html_vers_texte('<p>Salut <img src="a.png" alt=""></p>'), "Salut")
        self.assertEqual(imap._html_vers_texte("<img alt='' src='a.png'>"), "")

    def test_texte_present_reste_prioritaire(self):
        corps, _, _ = imap.extraire_corps_et_pieces(_mime("Salut", "<p>Autre</p>"))
        self.assertEqual(corps, "Salut")

    def test_alt_de_l_image(self):
        self.assertEqual(imap._html_vers_texte('<img src="a.png" alt="Facture 12">'), "Facture 12")


class AffichageSansTexte(unittest.TestCase):
    def test_etat(self):
        for vide in (None, "", " \n"):
            self.assertTrue(services_etat.sans_texte(vide))
        self.assertFalse(services_etat.sans_texte("Bonjour"))

    def test_champ_en_anglais(self):
        from assistant import i18n
        self.assertEqual(i18n.nom_en("keys", "sans_texte"), "no_text")


if __name__ == "__main__":
    unittest.main()
