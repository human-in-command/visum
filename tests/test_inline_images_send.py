"""Images in the body of a sent mail (visum#77): placeholders, image checks, HTML body, the sealed content with each
image's hash, the Gmail `multipart/related` MIME and the Microsoft 365 inline attachment. Pure: no database, no server,
no network, no file read."""
import email
import hashlib
import unittest
from unittest import mock

from assistant import services_mail as sm
from assistant.connecteurs.gmail import analyse as gmail
from assistant.connecteurs.m365 import analyse as m365
from assistant.erreurs import ErreurUsage
from assistant.noyau import mail as mp, texte

PNG = b"\x89PNG\r\n\x1a\n" + b"p" * 40
JPEG = b"\xff\xd8\xff\xe0" + b"j" * 40
GIF = b"GIF89a" + b"g" * 40
NADIA = "nadia@example.test"


def _image(nom, octets, mime="image/png"):
    sha = mp.sha256_octets(octets)
    return {"chemin": "/tmp/" + nom, "nom": nom, "taille": len(octets), "sha256": sha, "mime": mime,
            "cid": mp.cid_image(nom, sha)}


class TestPlaceholders(unittest.TestCase):
    def test_placeholders_in_order_without_duplicates(self):
        t = "Hi Marc,\n[image: chart.png]\nand again [IMAGE:  chart.png ] then [image: kofi.gif]"
        self.assertEqual(mp.reperes(t), ["chart.png", "kofi.gif"])

    def test_inline_syntax(self):
        paires, refus = mp.lire_inline(["chart.png=/tmp/c.png", "nope", "chart.png=/tmp/d.png", "=x", "a]b=/tmp/x"])
        self.assertEqual(paires, [("chart.png", "/tmp/c.png")])
        self.assertEqual(len(refus), 4)
        self.assertTrue(all(r["code"] == "image_refusee" for r in refus))

    def test_placeholder_without_inline_and_inline_without_placeholder(self):
        refus = mp.controler_reperes("see [image: chart.png]", ["other.png"])
        self.assertEqual(len(refus), 2)
        self.assertIn("chart.png", refus[0]["raison"])
        self.assertIn("other.png", refus[1]["raison"])
        self.assertEqual(mp.controler_reperes("see [image: chart.png]", ["chart.png"]), [])
        self.assertEqual(mp.controler_reperes("no image", []), [])

    def test_refused_before_any_call(self):
        """`mail create` with a placeholder and no --inline stops before the connector, the database or a file."""
        ctx = mock.Mock()
        args = {"texte": "Nadia, the chart: [image: chart.png]", "objet": "Q3", "to": [NADIA]}
        with mock.patch.object(sm, "_connecteur_pour") as connecteur, mock.patch.object(sm, "inspecter_piece") as lire:
            with self.assertRaises(ErreurUsage) as e:
                sm.cmd_mail(None, args, ctx, "creer")
            connecteur.assert_not_called()
            lire.assert_not_called()
        self.assertEqual(e.exception.code_erreur, "image_refusee")
        with self.assertRaises(ErreurUsage):
            sm.exiger_reperes("no placeholder here", ["chart.png=/tmp/c.png"])


class TestImageChecks(unittest.TestCase):
    def test_png_jpeg_gif_only_by_their_first_bytes(self):
        self.assertEqual(mp.type_image(PNG), "image/png")
        self.assertEqual(mp.type_image(JPEG), "image/jpeg")
        self.assertEqual(mp.type_image(GIF), "image/gif")
        self.assertIsNone(mp.type_image(b"<svg xmlns='http://www.w3.org/2000/svg'/>"))
        self.assertIsNone(mp.type_image(b"%PDF-1.7"))
        self.assertEqual(mp.controler_image("chart.png", PNG), [])
        self.assertEqual(mp.controler_image("fake.png", b"%PDF-1.7")[0]["code"], "image_refusee")

    def test_size_cap(self):
        gros = b"\x89PNG\r\n\x1a\n" + b"0" * mp.IMAGE_MAX
        self.assertEqual(mp.controler_image("big.png", gros)[0]["code"], "image_refusee")

    def test_inspection_keeps_the_placeholder_name_and_the_real_type(self):
        def lire(chemin, extensions, home=None):
            octets = {"/tmp/a.bin": PNG, "/tmp/b.pdf": b"%PDF-1.7"}[chemin]
            return ({"chemin": chemin, "nom": chemin[5:], "taille": len(octets), "sha256": mp.sha256_octets(octets),
                     "mime": "application/octet-stream"}, octets, [])
        with mock.patch.object(sm, "inspecter_piece", side_effect=lire):
            infos, contenus, refus = sm.inspecter_images(["chart.png=/tmp/a.bin", "doc.png=/tmp/b.pdf"], [])
        self.assertEqual([i["nom"] for i in infos], ["chart.png"])
        self.assertEqual(infos[0]["mime"], "image/png")
        self.assertEqual(infos[0]["cid"], mp.cid_image("chart.png", mp.sha256_octets(PNG)))
        self.assertEqual(contenus, {"chart.png": PNG})
        self.assertEqual([r["code"] for r in refus], ["image_refusee"])
        self.assertEqual(sm.images_en_ligne(infos), [{k: infos[0][k] for k in ("nom", "taille", "sha256", "mime", "cid")}])
        self.assertEqual(sm.jointes(infos), [])


class TestHtmlBody(unittest.TestCase):
    def test_placeholder_becomes_a_cid_image_in_the_escaped_html(self):
        img = _image("marc's chart.png", PNG)
        html = mp.html_avec_images(texte.markdown_vers_html("Marc,\n\n[image: marc's chart.png]\n\n<b>[image: x]</b>"),
                                   [img])
        self.assertIn('<img src="cid:%s" alt="marc&#x27;s chart.png">' % img["cid"], html)
        self.assertIn("[image: x]", html)           # no image of that name: left as text
        self.assertIn("&lt;b&gt;", html)            # the text stays escaped

    def test_cid_is_stable_and_follows_the_content(self):
        self.assertEqual(mp.cid_image("a.png", "s1"), mp.cid_image("a.png", "s1"))
        self.assertNotEqual(mp.cid_image("a.png", "s1"), mp.cid_image("a.png", "s2"))


class TestSeal(unittest.TestCase):
    DEST = {"to": [NADIA], "cc": [], "bcc": []}
    PDF = {"nom": "q3.pdf", "taille": 4, "sha256": "aa"}

    def test_without_images_the_seal_is_unchanged(self):
        ancien = hashlib.sha256("\n".join(["objet=Q3", "to=" + NADIA, "cc=", "bcc=", "piece=q3.pdf|4|aa"])
                                .encode("utf-8")).hexdigest()
        self.assertEqual(mp.hash_mail("Q3", self.DEST, [self.PDF]), ancien)

    def test_the_seal_covers_each_image_hash(self):
        avec = mp.hash_mail("Q3", self.DEST, [self.PDF, _image("chart.png", PNG)])
        self.assertNotEqual(avec, mp.hash_mail("Q3", self.DEST, [self.PDF]))
        autre = mp.hash_mail("Q3", self.DEST, [self.PDF, _image("chart.png", PNG + b"x")])
        self.assertNotEqual(avec, autre)                 # the image changed after approval
        piece = dict(_image("chart.png", PNG))
        piece.pop("cid")
        self.assertNotEqual(avec, mp.hash_mail("Q3", self.DEST, [self.PDF, piece]))   # inline vs attached

    def test_binding_refuses_a_changed_image(self):
        avant = [_image("chart.png", PNG)]
        pf = {"mail_operation": "creer", "destinataires_mail": self.DEST, "objet_confirme": "Q3",
              "pieces_jointes": avant, "mail_sha256": mp.hash_mail("Q3", self.DEST, avant)}
        self.assertEqual(mp.verifier_liaison(pf, "creer", "Q3", self.DEST, avant), [])
        refus = mp.verifier_liaison(pf, "creer", "Q3", self.DEST, [_image("chart.png", PNG + b"x")])
        self.assertTrue(refus)


class TestGmailMime(unittest.TestCase):
    def test_multipart_related_with_content_id(self):
        img = _image("chart.png", PNG)
        html = mp.html_avec_images("<p>[image: chart.png]</p>", [img])
        pieces = [{"nom": "chart.png", "mime": "image/png", "contenu": PNG, "cid": img["cid"]},
                  {"nom": "q3.pdf", "mime": "application/pdf", "contenu": b"%PDF"}]
        octets = gmail.construire_mime([NADIA], [], "Q3", html, pieces)
        msg = email.message_from_bytes(octets)
        types = [p.get_content_type() for p in msg.walk()]
        self.assertEqual(types, ["multipart/mixed", "multipart/alternative", "text/plain", "multipart/related",
                                 "text/html", "image/png", "application/pdf"])
        image = [p for p in msg.walk() if p.get_content_type() == "image/png"][0]
        self.assertEqual(image["Content-ID"], "<%s>" % img["cid"])
        self.assertEqual(image.get_content_disposition(), "inline")
        self.assertEqual(image.get_payload(decode=True), PNG)
        relu = gmail.lire_mime(octets)
        self.assertEqual(relu["pieces"], [{"nom": "q3.pdf", "taille": 4}])
        self.assertEqual(relu["images"], [{"cid": img["cid"], "nom": "chart.png", "taille": len(PNG)}])
        self.assertTrue(mp.comparer_images([{"nom": "chart.png", "cid": img["cid"], "taille": len(PNG)}],
                                           relu["images"])["ok"])

    def test_without_images_the_mime_is_unchanged(self):
        octets = gmail.construire_mime([NADIA], [], "Q3", "<p>hi</p>", [])
        types = [p.get_content_type() for p in email.message_from_bytes(octets).walk()]
        self.assertEqual(types, ["multipart/alternative", "text/plain", "text/html"])
        self.assertEqual(gmail.lire_mime(octets)["images"], [])

    def test_a_missing_image_in_the_draft_is_a_gap(self):
        r = mp.comparer_images([{"nom": "chart.png", "cid": "img-1@inline", "taille": 10}],
                               [{"cid": "logo@signature", "taille": 3}])
        self.assertFalse(r["ok"])
        self.assertIn("chart.png", r["ecarts"][0])


class TestM365Inline(unittest.TestCase):
    def test_inline_file_attachment(self):
        corps = m365.corps_piece("chart.png", PNG, "image/png", "img-1@inline")
        self.assertTrue(corps["isInline"])
        self.assertEqual(corps["contentId"], "img-1@inline")
        self.assertNotIn("isInline", m365.corps_piece("q3.pdf", b"%PDF", "application/pdf"))

    def test_draft_read_back_separates_inline_images(self):
        elements = [{"name": "chart.png", "size": 52, "isInline": True, "contentId": "<img-1@inline>"},
                    {"name": "q3.pdf", "size": 4, "isInline": False}]
        self.assertEqual(m365.images_brouillon(elements), [{"cid": "img-1@inline", "taille": 52}])
        self.assertEqual(m365.pieces_brouillon(elements), [{"nom": "q3.pdf", "taille": 4}])
        self.assertTrue(mp.comparer_images([{"nom": "chart.png", "cid": "img-1@inline", "taille": 48}],
                                           m365.images_brouillon(elements))["ok"])


if __name__ == "__main__":
    unittest.main()
