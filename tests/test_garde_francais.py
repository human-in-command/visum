"""Guard: no French reappears on the exported English surface, with or without accents.

Covered: string literals of the exported code (docstrings, `# fr-data` lines and SQL excepted), the help of every
command, and the English documentation. Not covered on purpose: `assistant/locales/fr.json`, `docs/fr/`, and the files
listed in `.public-exclude` (not exported). Pure: no database, no network."""
import ast
import contextlib
import io
import os
import re
import unittest
from pathlib import Path
from unittest import mock

from assistant import cli, francais, i18n

RACINE = Path(__file__).resolve().parent.parent
DOCS_ANGLAISES = ["README.md", "SECURITY.md", "CONTRIBUTING.md", "ACCESSIBILITY.md", "CODE_OF_CONDUCT.md",
                  "docs/GMAIL_CONNECTOR.md", "docs/IMAP_CONNECTOR.md", "docs/PLATFORMS.md", "docs/REFERENCE.md",
                  "paquet/AGENTS.md", "paquet/GETTING_STARTED.md", "paquet/GRAPH_GOTCHAS.md", "paquet/INSTALL.md",
                  "paquet/TRIGGERS.md", "paquet/guides/ASSISTANT.md", "skills/visum/SKILL.md"]


def exclus():
    """Chemins de `.public-exclude` (préfixes de dossiers compris)."""
    chemin = RACINE / ".public-exclude"
    if not chemin.exists():
        return []
    return [l.strip() for l in chemin.read_text(encoding="utf-8").splitlines() if l.strip() and not l.startswith("#")]


def exporte(rel):
    return not any(rel == e or (e.endswith("/") and rel.startswith(e)) for e in exclus())


def docstrings(arbre):
    ids = set()
    for n in ast.walk(arbre):
        if isinstance(n, (ast.Module, ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef)) and n.body:
            e = n.body[0]
            if isinstance(e, ast.Expr) and isinstance(e.value, ast.Constant):
                ids.add(id(e.value))
    return ids


class TestGardeFrancais(unittest.TestCase):
    def setUp(self):
        self._env = mock.patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"})
        self._env.start()
        i18n.reinitialiser()

    def tearDown(self):
        self._env.stop()
        i18n.reinitialiser()

    def test_code_string_literals_are_not_french(self):
        trouves = []
        for chemin in sorted((RACINE / "assistant").rglob("*.py")):
            rel = chemin.relative_to(RACINE).as_posix()
            if not exporte(rel):
                continue
            source = chemin.read_text(encoding="utf-8")
            lignes = source.splitlines()
            arbre = ast.parse(source)
            docs = docstrings(arbre)
            for n in ast.walk(arbre):
                if not (isinstance(n, ast.Constant) and isinstance(n.value, str)) or id(n) in docs:
                    continue
                avant = lignes[n.lineno - 2].strip() if n.lineno >= 2 else ""
                if lignes[n.lineno - 1].rstrip().endswith("# fr-data") or avant.startswith("# fr-data"):
                    continue
                if n.value.lstrip().startswith("--") and "\n" in n.value:      # SQL commenté d'une migration
                    continue
                if francais.est_francais(n.value):
                    trouves.append("%s:%d %r" % (rel, n.lineno, n.value[:80]))
        self.assertEqual(trouves, [])

    def test_every_command_help_is_english(self):
        parseur = cli.construire_parseur(cli.charger_commandes())
        trouves = []

        def parcourir(p, chemin):
            buf = io.StringIO()
            with contextlib.redirect_stdout(buf):
                p.print_help()
            for ligne in buf.getvalue().splitlines():
                if francais.est_francais(ligne):
                    trouves.append("%s: %s" % (" ".join(chemin) or "visum", ligne.strip()[:100]))
            for a in p._actions:
                if a.__class__.__name__ == "_SubParsersAction":
                    vus = set()
                    for nom, sp in a.choices.items():
                        if id(sp) not in vus:
                            vus.add(id(sp))
                            parcourir(sp, chemin + [nom])
        parcourir(parseur, [])
        self.assertEqual(trouves, [])

    def test_english_docs_are_not_french(self):
        trouves = []
        for rel in DOCS_ANGLAISES:
            chemin = RACINE / rel
            if not chemin.exists():
                continue
            dans_code = False
            for i, ligne in enumerate(chemin.read_text(encoding="utf-8").splitlines(), 1):
                if ligne.strip().startswith("```"):
                    dans_code = not dans_code
                    continue
                if dans_code or "fr-data" in ligne or "[Version française]" in ligne:   # lien vers la traduction
                    continue
                ligne = re.sub(r"\bclichés?\b", "cliche", ligne)                       # emprunt anglais accentué
                if francais.est_francais(ligne):
                    trouves.append("%s:%d %s" % (rel, i, ligne.strip()[:100]))
        self.assertEqual(trouves, [])


if __name__ == "__main__":
    unittest.main()
