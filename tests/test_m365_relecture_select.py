"""Regression: the Microsoft 365 draft re-read must not ask `contentId` in a `$select` on `attachment`.

Graph refuses it (HTTP 400, `contentId` only exists on `fileAttachment`), which failed every send with an attachment.
The cid of an inline image is read attachment by attachment, and only when the send declares inline images.
"""
import unittest
from unittest import mock

from assistant.connecteurs.m365 import connecteur


class RelectureSelect(unittest.TestCase):
    def _envoyer(self, pieces, elements):
        appels = {"pages": [], "obtenir": []}

        def pages(chemin, max_pages=None):
            appels["pages"].append(chemin)
            return [dict(e) for e in elements], None

        def obtenir(chemin):
            appels["obtenir"].append(chemin)
            if "/attachments/" in chemin:
                return {"contentId": "img-1@inline"}
            return {"toRecipients": [{"emailAddress": {"address": "a@example.org"}}]}

        with mock.patch.object(connecteur.graph, "pages", side_effect=pages), \
                mock.patch.object(connecteur.graph, "obtenir", side_effect=obtenir), \
                mock.patch.object(connecteur.graph, "poster", return_value=(202, {})), \
                mock.patch.object(connecteur, "_joindre"), \
                mock.patch.object(connecteur, "_supprimer_brouillon", return_value=True):
            try:
                connecteur._verifier_et_envoyer("B1", {"to": ["a@example.org"], "cc": [], "bcc": []}, pieces, [])
            except Exception:       # noqa: BLE001 : only the Graph calls matter here
                pass
        return appels

    def test_no_contentid_in_attachment_select(self):
        appels = self._envoyer([{"nom": "a.pdf", "contenu": b"x" * 10}],
                               [{"id": "A1", "name": "a.pdf", "size": 10, "isInline": False}])
        self.assertTrue(appels["pages"])
        self.assertTrue(all("contentId" not in c for c in appels["pages"]))
        self.assertFalse([c for c in appels["obtenir"] if "/attachments/" in c])

    def test_inline_image_cid_read_one_by_one(self):
        appels = self._envoyer([{"nom": "chart.png", "contenu": b"x" * 10, "cid": "img-1@inline"}],
                               [{"id": "A1", "name": "chart.png", "size": 10, "isInline": True}])
        self.assertTrue(all("contentId" not in c for c in appels["pages"]))
        self.assertEqual([c for c in appels["obtenir"] if "/attachments/" in c], ["/me/messages/B1/attachments/A1"])


if __name__ == "__main__":
    unittest.main()
