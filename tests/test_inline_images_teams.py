"""Images in the body of a Teams chat message (visum#113): the same placeholder, `--inline` and seal as a mail (visum#77),
sent to Graph in `hostedContents` and called by `<img src="../hostedContents/N/$value">`, then the posted message re-read.
Pure: no database, no server, no network, no file read. Graph is simulated."""
import base64
import json
import types
import unittest
from unittest import mock

from assistant import services_chat, services_envoi as se, services_mail as sm
from assistant.connecteurs import base
from assistant.connecteurs.m365 import analyse as m365, connecteur as m365c, graph
from assistant.erreurs import ErreurUsage, Refus
from assistant.noyau import chat as chatpur, contenu, mail as mp

PNG = b"\x89PNG\r\n\x1a\n" + b"p" * 40
GIF = b"GIF89a" + b"g" * 40
CHAT = "19:chat-alpha@thread.v2"


def _image(nom, octets, mime="image/png", n=None):
    sha = mp.sha256_octets(octets)
    i = {"chemin": "/tmp/" + nom, "nom": nom, "taille": len(octets), "sha256": sha, "mime": mime,
         "cid": mp.cid_image(nom, sha)}
    if n is not None:
        i["id_temporaire"] = str(n)
    return i


def _lire(table):
    """A fake `inspecter_piece`: reads from `table` {path: bytes}, never from disk."""
    def lire(chemin, extensions, home=None):
        octets = table[chemin]
        return ({"chemin": chemin, "nom": chemin.rsplit("/", 1)[-1], "taille": len(octets),
                 "sha256": mp.sha256_octets(octets), "mime": "application/octet-stream"}, octets, [])
    return lire


def _ctx():
    ctx = mock.Mock()
    ctx.conf.get.return_value = ""
    return ctx


M365 = types.SimpleNamespace(IMAGES_CHAT=True, LIBELLE="Graph")
SANS_IMAGES = types.SimpleNamespace(LIBELLE="IMAP/SMTP")


class TestHostedContentMapping(unittest.TestCase):
    def test_images_are_numbered_in_inline_order(self):
        images = chatpur.images_hebergees([{"nom": "chart.png"}, {"nom": "logo.gif"}])
        self.assertEqual([(i["nom"], i["id_temporaire"]) for i in images], [("chart.png", "1"), ("logo.gif", "2")])
        self.assertEqual(chatpur.source_hebergee(images[1]), "../hostedContents/2/$value")

    def test_placeholder_becomes_a_hosted_image_in_the_escaped_html(self):
        html = se.html_message("Here is the chart:\n[image: chart.png]\nand <b>this</b>", "ninja")
        out = se.html_avec_images(html, chatpur.images_hebergees([_image("chart.png", PNG)]))
        self.assertIn('<img src="../hostedContents/1/$value" alt="chart.png">', out)
        self.assertNotIn("[image:", out)
        self.assertIn("&lt;b&gt;this&lt;/b&gt;", out)        # the text stays escaped

    def test_a_name_with_html_characters_is_matched_escaped(self):
        html = se.html_message("[image: a&b.png]", "ninja")
        out = se.html_avec_images(html, chatpur.images_hebergees([{"nom": "a&b.png"}]))
        self.assertIn('src="../hostedContents/1/$value" alt="a&amp;b.png"', out)

    def test_without_images_the_html_is_unchanged(self):
        html = se.html_message("no image here", "marquee")
        self.assertEqual(se.html_avec_images(html, []), html)

    def test_mail_images_still_use_cid(self):
        out = mp.html_avec_images("<p>[image: chart.png]</p>", [_image("chart.png", PNG)])
        self.assertIn('src="cid:img-', out)


class TestGraphBody(unittest.TestCase):
    def test_hosted_contents_in_the_same_post(self):
        corps = m365.corps_message_chat('<img src="../hostedContents/1/$value">', True,
                                        [{"id_temporaire": "1", "mime": "image/png", "contenu": PNG}])
        self.assertEqual(corps["body"]["contentType"], "html")
        self.assertEqual(corps["hostedContents"], [{"@microsoft.graph.temporaryId": "1",
                                                    "contentBytes": base64.b64encode(PNG).decode("ascii"),
                                                    "contentType": "image/png"}])

    def test_without_images_the_body_is_unchanged(self):
        self.assertEqual(m365.corps_message_chat("<p>hi</p>"), {"body": {"contentType": "html", "content": "<p>hi</p>"}})


class TestConnectorSend(unittest.TestCase):
    def _autorisation(self, chat=CHAT):
        return base.creer_autorisation(7, "message", chat)

    def test_post_with_hosted_contents_then_re_read(self):
        images = [{"id_temporaire": "1", "mime": "image/png", "contenu": PNG}]
        with mock.patch.object(graph, "poster", return_value=(201, {"id": "1700000000001"})) as poster, \
                mock.patch.object(graph, "pages", return_value=([{"id": "aWQ9", "contentBytes": None}], False)) as pages:
            r = m365c.envoyer_chat(CHAT, "<p>x</p>", html=True, autorisation=self._autorisation(), images=images)
        self.assertEqual(poster.call_count, 1)
        self.assertEqual(poster.call_args[0][1]["hostedContents"][0]["@microsoft.graph.temporaryId"], "1")
        self.assertIn("/messages/1700000000001/hostedContents", pages.call_args[0][0])
        self.assertEqual(r, {"ref_message": "1700000000001", "http": 201, "images_hebergees": 1})

    def test_a_failed_re_read_is_reported_never_resent(self):
        images = [{"id_temporaire": "1", "mime": "image/png", "contenu": PNG}]
        with mock.patch.object(graph, "poster", return_value=(201, {"id": "m1"})) as poster, \
                mock.patch.object(graph, "pages", side_effect=RuntimeError("timeout")):
            r = m365c.envoyer_chat(CHAT, "<p>x</p>", autorisation=self._autorisation(), images=images)
        self.assertEqual(poster.call_count, 1)
        self.assertIsNone(r["images_hebergees"])

    def test_without_images_no_re_read(self):
        with mock.patch.object(graph, "poster", return_value=(201, {"id": "m1"})) as poster, \
                mock.patch.object(graph, "pages") as pages:
            r = m365c.envoyer_chat(CHAT, "<p>x</p>", autorisation=self._autorisation())
        pages.assert_not_called()
        self.assertNotIn("hostedContents", poster.call_args[0][1])
        self.assertEqual(r, {"ref_message": "m1", "http": 201})

    def test_new_group_chat_carries_the_images(self):
        images = [{"id_temporaire": "1", "mime": "image/gif", "contenu": GIF}]
        appels = []

        def poster(chemin, corps):
            appels.append((chemin, corps))
            return (201, {"id": CHAT, "chatType": "group"}) if chemin == "/chats" else (201, {"id": "m9"})
        cibles = [{"utilisateur": "aad-1"}, {"utilisateur": "aad-2"}]
        with mock.patch.object(m365c, "moi", return_value={"compte_id": "aad-0", "mail": "owner@example.test"}), \
                mock.patch.object(m365c, "membres_chat", return_value=[]), \
                mock.patch.object(chatpur, "ecart_membres_groupe", return_value=[]), \
                mock.patch.object(graph, "poster", side_effect=poster), \
                mock.patch.object(graph, "pages", return_value=([{"id": "a"}], False)):
            r = m365c.envoyer_nouveau_groupe("chat-groupe-nouveau:1,2", cibles, "<p>x</p>",
                                             autorisation=self._autorisation("chat-groupe-nouveau:1,2"), images=images)
        self.assertEqual(appels[-1][1]["hostedContents"][0]["contentType"], "image/gif")
        self.assertEqual((r["chat_id"], r["ref_message"], r["images_hebergees"], r["cree"]), (CHAT, "m9", 1, True))


class TestAfterSend(unittest.TestCase):
    def test_gap_rules(self):
        self.assertIsNone(chatpur.ecart_images_postees(0, None))
        self.assertIsNone(chatpur.ecart_images_postees(2, 2))
        self.assertIn("1", chatpur.ecart_images_postees(2, 1))
        self.assertIsNotNone(chatpur.ecart_images_postees(1, None))

    def test_a_gap_is_a_warning_in_the_result(self):
        ctx = _ctx()
        images = chatpur.images_hebergees([_image("a.png", PNG), _image("b.gif", GIF, "image/gif")])
        bloc = se.relecture_images(ctx, images, {"images_hebergees": 1})
        self.assertEqual((bloc["declarees"], bloc["hebergees"]), (2, 1))
        self.assertTrue(bloc["ecart"])
        ctx.avertir.assert_called_once()
        ctx = _ctx()
        self.assertIsNone(se.relecture_images(ctx, images, {"images_hebergees": 2})["ecart"])
        ctx.avertir.assert_not_called()
        self.assertIsNone(se.relecture_images(ctx, [], {}))


class TestSeal(unittest.TestCase):
    def test_same_images_pass(self):
        a = _image("chart.png", PNG)
        self.assertEqual(mp.verifier_images_scellees([a], [dict(a, id_temporaire="1")]), [])
        self.assertEqual(mp.verifier_images_scellees([], []), [])

    def test_a_changed_added_or_removed_image_is_refused(self):
        a, b = _image("chart.png", PNG), _image("chart.png", PNG[:-1] + b"q")
        for scellees, envoyees in (([a], [b]), ([], [a]), ([a], [])):
            refus = mp.verifier_images_scellees(scellees, envoyees)
            self.assertEqual([r["code"] for r in refus], ["preflight_pieces_differentes"])

    def test_sealed_images_are_read_from_the_preflight_column(self):
        a = _image("chart.png", PNG)
        piece = {"nom": "q3.pdf", "taille": 4, "sha256": "x", "mime": "application/pdf", "chemin": "/tmp/q3.pdf"}
        self.assertEqual(se.images_scellees({"pieces_jointes": json.dumps([a, piece])}), [a])
        self.assertEqual(se.images_scellees({"pieces_jointes": None}), [])
        self.assertEqual(se.images_scellees(None), [])


class TestRefusals(unittest.TestCase):
    def test_placeholder_and_inline_must_match(self):
        with self.assertRaises(ErreurUsage) as e:
            se.exiger_reperes_message("see [image: chart.png]", None)
        self.assertEqual(e.exception.code_erreur, "image_refusee")
        with self.assertRaises(ErreurUsage):
            se.exiger_reperes_message("no placeholder", ["chart.png=/tmp/c.png"])
        se.exiger_reperes_message("see [image: chart.png]", ["chart.png=/tmp/c.png"])
        se.exiger_reperes_message("no image", None)

    def test_inspection_numbers_images_and_checks_type(self):
        with mock.patch.object(sm, "inspecter_piece", side_effect=_lire({"/tmp/c.png": PNG, "/tmp/d.pdf": b"%PDF-1.7"})):
            images, contenus, refus = se.inspecter_images_message(_ctx(), M365, ["chart.png=/tmp/c.png", "doc.png=/tmp/d.pdf"])
        self.assertEqual([(i["nom"], i["id_temporaire"], i["mime"]) for i in images], [("chart.png", "1", "image/png")])
        self.assertEqual(contenus, {"chart.png": PNG})
        self.assertEqual([r["code"] for r in refus], ["image_refusee"])
        self.assertEqual(se.public_images(images), [{"nom": "chart.png", "taille": len(PNG), "sha256": mp.sha256_octets(PNG),
                                                     "mime": "image/png", "id_temporaire": "1"}])

    def test_a_connector_without_chat_images_refuses(self):
        with mock.patch.object(sm, "inspecter_piece", side_effect=_lire({"/tmp/c.png": PNG})):
            _, _, refus = se.inspecter_images_message(_ctx(), SANS_IMAGES, ["chart.png=/tmp/c.png"])
        self.assertEqual([r["code"] for r in refus], ["image_refusee"])
        self.assertIn("IMAP/SMTP", refus[0]["raison"])

    def test_send_refuses_before_any_call(self):
        """`send --message` with a placeholder and no --inline stops before the connector, the matrix or a file."""
        conn = mock.Mock()
        message = {"id": 1, "canal_id": 2}
        with mock.patch.object(se, "_connecteur", return_value=conn), \
                mock.patch.object(se, "_message", return_value=(message, {"id": 2})), \
                mock.patch.object(se, "_mode") as mode, mock.patch.object(sm, "inspecter_piece") as lire:
            with self.assertRaises(ErreurUsage) as e:
                se.cmd_envoyer(None, {"message": 1, "texte": "the chart: [image: chart.png]"}, _ctx())
        self.assertEqual(e.exception.code_erreur, "image_refusee")
        mode.assert_not_called()
        lire.assert_not_called()
        self.assertEqual(conn.mock_calls, [])

    def test_new_chat_send_refuses_before_any_call(self):
        conn = mock.Mock()
        with mock.patch.object(se, "_connecteur", return_value=conn), \
                mock.patch.object(services_chat, "cible_proposer", return_value=([{"id": 3}], {"ref_externe": "x"}, None)), \
                mock.patch.object(services_chat, "mode_personnes") as mode, mock.patch.object(sm, "inspecter_piece") as lire:
            with self.assertRaises(ErreurUsage):
                services_chat.envoyer(None, {"personne": ["3"], "texte": "hi", "inline": ["chart.png=/tmp/c.png"]}, _ctx())
        mode.assert_not_called()
        lire.assert_not_called()
        self.assertEqual(conn.mock_calls, [])


class TestPreflight(unittest.TestCase):
    def test_confirmation_checks_placeholders_before_reading_files(self):
        with mock.patch.object(se, "_connecteur", return_value=M365), mock.patch.object(sm, "inspecter_piece") as lire:
            with self.assertRaises(ErreurUsage):
                se.images_pour_preflight(_ctx(), None, "the chart: [image: chart.png]")
        lire.assert_not_called()

    def test_confirmation_reads_again_the_images_declared_at_opening(self):
        declarees = [_image("chart.png", PNG)]
        with mock.patch.object(se, "_connecteur", return_value=M365), \
                mock.patch.object(sm, "inspecter_piece", side_effect=_lire({"/tmp/chart.png": PNG})) as lire:
            images, colonne = se.images_pour_preflight(_ctx(), None, "see [image: chart.png]", declarees)
        lire.assert_called_once()
        self.assertEqual(images[0]["sha256"], mp.sha256_octets(PNG))
        self.assertEqual(se.images_scellees({"pieces_jointes": colonne}), images)

    def test_without_images_nothing_is_sealed(self):
        with mock.patch.object(se, "_connecteur", return_value=M365):
            self.assertEqual(se.images_pour_preflight(_ctx(), None, "plain text"), ([], None))

    def test_a_refused_image_is_a_hard_refusal(self):
        with mock.patch.object(se, "_connecteur", return_value=M365), \
                mock.patch.object(sm, "inspecter_piece", side_effect=_lire({"/tmp/c.png": b"%PDF-1.7"})):
            with self.assertRaises(Refus):
                se.images_pour_preflight(_ctx(), ["chart.png=/tmp/c.png"])


class TestContentCheck(unittest.TestCase):
    def test_the_placeholder_is_not_flagged_on_teams(self):
        for texte in ("Here is the chart:\n[image: chart.png]\nThanks.", "Q3 chart [image: q3 chart.png] as discussed",
                      "[IMAGE:  kofi.gif ]"):
            self.assertEqual(contenu.controler_contenu(texte, cible=contenu.CIBLE_TEAMS), [], texte)


if __name__ == "__main__":
    unittest.main()
