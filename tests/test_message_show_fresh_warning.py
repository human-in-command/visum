"""Issue #422: message show --fresh flags a difference with the stored message at the top of text output."""
import io
import json
import unittest
from contextlib import redirect_stdout

from assistant import cli, services_etat


class MessageShowFreshWarningTest(unittest.TestCase):
    def _sample_data(self, identical):
        return {
            "id": 10,
            "corps_texte": "Stored body",
            "frais": {
                "objet": "Hello",
                "corps_texte": "Stored body" if identical else "Updated live body",
                "identique": identical,
            },
        }

    def test_diff_prints_warning_at_top_of_text_output(self):
        data = self._sample_data(identical=False)
        lines = services_etat.texte_message_voir(data)
        self.assertIsNotNone(lines)
        self.assertIn("fresh", lines[0].lower())
        self.assertIn("differs", lines[0].lower())
        self.assertTrue(any("body_text:" in line for line in lines[1:]))

    def test_identical_returns_none_for_default_rendering(self):
        self.assertIsNone(services_etat.texte_message_voir(self._sample_data(identical=True)))
        self.assertIsNone(services_etat.texte_message_voir({"id": 10, "corps_texte": "Stored body"}))

    def test_json_output_unchanged(self):
        data = self._sample_data(identical=False)
        env = cli.enveloppe_ok("message voir", data, [], "2026-12-20T12:00:00Z")
        buf = io.StringIO()
        with redirect_stdout(buf):
            cli.ecrire_sortie(env, True, None, services_etat.texte_message_voir(data))
        parsed = json.loads(buf.getvalue())
        self.assertFalse(parsed["data"]["fresh"]["identical"])
        self.assertEqual(parsed["data"]["body_text"], "Stored body")


if __name__ == "__main__":
    unittest.main()
