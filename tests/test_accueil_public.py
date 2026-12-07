"""`welcome`: the published text cites only published commands under their English names, never the `assistant`
launcher, a private guide or a specific bridge tool; an installation adds its own instructions through
`[welcome] extra_file` (the origin installation's: guides/ACCUEIL_LOCAL.txt, not exported). Pure: temporary database and config."""
import contextlib
import io
import json
import os
import re
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from assistant import cli, i18n

RACINE = Path(__file__).resolve().parent.parent
COMPLEMENT = RACINE / "guides" / "ACCUEIL_LOCAL.txt"
INTERDITS = ("`assistant", "ASSISTANT_PERSONNEL", "bridge question", "`a-traiter", "`contexte", "`journal", "`lecon",
             "reveil N")


class TestAccueilPublic(unittest.TestCase):
    def setUp(self):
        self.d = tempfile.TemporaryDirectory()
        self.base = os.path.join(self.d.name, "visum.db")
        self.ini = os.path.join(self.d.name, "visum.ini")

    def tearDown(self):
        self.d.cleanup()
        i18n.reinitialiser()

    def welcome(self, langue, extra=None, court=False):
        with open(self.ini, "w", encoding="utf-8") as f:
            f.write("[general]\nlangue = %s\n" % langue)
            if extra:
                f.write("[welcome]\nextra_file = %s\n" % extra)
        sortie = io.StringIO()
        env = {"ASSISTANT_CONF": self.ini, "VISUM_LANG": langue}
        with mock.patch.dict(os.environ, env), contextlib.redirect_stdout(sortie), \
                contextlib.redirect_stderr(io.StringIO()):
            i18n.reinitialiser()
            code = cli.main(["--json", "--db", self.base, "welcome"] + (["--short"] if court else []))
        self.assertEqual(code, 0, sortie.getvalue())
        return json.loads(sortie.getvalue())["data"]

    def _commandes_citees(self, texte, prog):
        return re.findall(r"`%s ([a-z][a-z-]*)(?: ([a-z][a-z-]*))?" % prog, texte)

    def test_published_text_has_no_private_mention(self):
        for langue in ("en", "fr"):
            d = self.welcome(langue)
            texte = "\n".join(d["role"] + d.get("preflight", []))
            for interdit in INTERDITS:
                self.assertNotIn(interdit, texte, (langue, interdit))

    def test_cited_commands_exist_under_their_english_name(self):
        d = self.welcome("en")
        texte = "\n".join(d["role"] + d.get("preflight", []))
        chemins = set()
        for nom in cli.charger_commandes():
            mots = [i18n.nom_en("commands", m) for m in nom.split()]
            chemins.update(" ".join(mots[:i]) for i in range(1, len(mots) + 1))
        prog = i18n.prog()
        cites = self._commandes_citees(texte, prog)
        self.assertTrue(cites)
        for un, deux in cites:
            self.assertIn(un, chemins, texte)
            if deux and any(c.startswith(un + " ") for c in chemins):
                self.assertIn(un + " " + deux, chemins, (un, deux))

    @unittest.skipUnless(COMPLEMENT.exists(), "private complement not in this tree (public export)")
    def test_local_complement_restores_the_owner_rules(self):
        for court in (False, True):
            role = "\n".join(self.welcome("fr", extra=str(COMPLEMENT), court=court)["role"])
            self.assertIn("guides/ASSISTANT_PERSONNEL.md", role)
            self.assertIn("`bridge question`", role)
            self.assertIn("Consignes locales de cette installation :", role)

    def test_unreadable_complement_warns_and_continues(self):
        with open(self.ini, "w", encoding="utf-8") as f:
            f.write("[general]\nlangue = en\n[welcome]\nextra_file = /nonexistent/extra.txt\n")
        sortie = io.StringIO()
        with mock.patch.dict(os.environ, {"ASSISTANT_CONF": self.ini, "VISUM_LANG": "en"}), \
                contextlib.redirect_stdout(sortie), contextlib.redirect_stderr(io.StringIO()):
            i18n.reinitialiser()
            self.assertEqual(cli.main(["--json", "--db", self.base, "welcome"]), 0)
        r = json.loads(sortie.getvalue())
        self.assertTrue(any("extra_file" in a for a in r["warnings"]))


if __name__ == "__main__":
    unittest.main()
