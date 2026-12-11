"""A draft that an answer has overtaken: a fact about dates, never a conclusion in a group. Pure: no database."""
import unittest
from unittest import mock

from assistant import services_brouillon as sb
from assistant.noyau import depot

DRAFT = {"id": 12, "canal_id": 3, "cree_le": "2026-12-10T10:00:00Z"}
APRES = {"par": "titulaire", "le": "2026-12-10T11:00:00Z"}


class TestOutdated(unittest.TestCase):
    def test_only_what_came_after_the_draft(self):
        avant = {"par": "titulaire", "le": "2026-12-10T09:00:00Z"}
        dernier = {"par": "assistant", "le": "2026-12-10T12:00:00Z"}
        self.assertIsNone(sb.depuis([], DRAFT["cree_le"]))
        self.assertIsNone(sb.depuis([avant, {"par": "titulaire", "le": DRAFT["cree_le"]}], DRAFT["cree_le"]))
        self.assertEqual(sb.depuis([avant, dernier, APRES], DRAFT["cree_le"]), dernier)

    def etat(self, type_, reponse=APRES):
        with mock.patch.object(sb, "reponse_depuis", return_value=reponse), \
                mock.patch.object(depot, "un", return_value={"type": type_}):
            return sb.etat(None, DRAFT)

    def test_a_conversation_concludes_a_group_does_not(self):
        depasse, note = self.etat("chat_1a1")
        self.assertTrue(depasse)
        self.assertIn("proposal drop 12", note)
        for groupe in ("chat_groupe", "canal_equipe"):
            depasse, note = self.etat(groupe)
            self.assertFalse(depasse)
            self.assertIn("proposal drop 12", note)
        self.assertEqual(self.etat("chat_1a1", None), (False, None))


if __name__ == "__main__":
    unittest.main()
