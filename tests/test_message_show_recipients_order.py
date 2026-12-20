"""Issue #435: recipients must appear next to author fields, before body_text, in message show."""
import os
import tempfile
import unittest

from assistant import cli, services_etat, sortie as sortie_mod
from assistant.noyau import depot


class MessageShowRecipientsOrderTest(unittest.TestCase):
    def test_recipients_rendered_before_body_text(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        con = depot.ouvrir(os.path.join(tmp.name, "test.db"))
        self.addCleanup(con.close)
        con.execute("INSERT INTO canal (id, systeme, type, ref_externe, titre) VALUES (1, 'mail', 'conversation_mail', 'c1', 'Mail')")
        con.execute(
            "INSERT INTO message (id, canal_id, ref_message, recu_le, auteur_nom, auteur_mail, objet, corps_texte, statut) "
            "VALUES (10, 1, 'm10', '2026-12-01T10:00:00Z', 'Alice', 'alice@example.com', 'Hello', 'Long body text', 'nouveau')"
        )
        con.execute(
            "INSERT INTO message_destinataire (message_id, role, nom, mail) VALUES (10, 'to', 'Bob', 'bob@example.com')"
        )
        con.commit()

        data = services_etat.message_voir(con, {"id": 10}, None)
        translated = sortie_mod.traduire(data)
        keys = list(translated.keys())
        self.assertIn("recipients", keys)
        self.assertIn("body_text", keys)
        self.assertLess(keys.index("recipients"), keys.index("body_text"))

        rendered = "\n".join(cli.rendre_texte(translated))
        self.assertLess(rendered.index("recipients:"), rendered.index("body_text:"))


if __name__ == "__main__":
    unittest.main()
