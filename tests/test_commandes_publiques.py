"""Every `visum …` command a stranger can copy from the public surface parses with the real CLI parser.

`test_commandes_citees` checks names against the command table; this guard goes further for the public files
(README, promoted guides, docs, skills, NOTICE, GitHub templates, the showcase site): each cited command is
handed to argparse itself, so a removed value (`--judgment non`, `phase set croisiere`), an unknown command
(`veiller`, `recherche`) or an unknown option fails here instead of in the reader's terminal. Placeholders
(`<id>`, `ID`, `…`) are tolerated, and so are missing required arguments: documentation shortens commands, it
must not name things that do not exist. Pure: files and the parser only.
"""
import contextlib
import html
import io
import itertools
import re
import shlex
import subprocess
import unittest
from pathlib import Path

from assistant import cli, erreurs

RACINE = Path(__file__).resolve().parent.parent

# The public surface: the whole repository is public; these are the files a stranger reads.
FICHIERS_PUBLICS = [
    "AGENTS.md", "AGENT_GUIDES/AGENT.local.example.md", "AGENT_GUIDES/*.md", "README.md", "NOTICE", "docs/guides/*",
    "docs/guides/GETTING_STARTED.md", "docs/guides/INSTALL.md", "docs/guides/TRIGGERS.md",
    "docs/reference/GRAPH_GOTCHAS.md", "docs/reference/*.md", "docs/fr/*.md", "skills/*/SKILL.md", "site/*.html", "site/*/*.html", ".github/**/*.yml",
    ".github/*.md",
]
EXCLUS = ()

# `visum …` (also the downloaded file names, `./visum`, `visum.exe`), inside backticks or at a line start in code.
LANCEUR = r"(?:\./)?visum(?:-(?:linux|macos|windows)-[a-z0-9_]+)?(?:\.exe|\.cmd)?"
CITATION = re.compile(r"`(" + LANCEUR + r" [^`]+)`|^\s*(?:\$\s+|>\s+|PS>\s+)?(" + LANCEUR + r" [^#\n]*)", re.M)
# Errors that mean "this does not exist": a value, a command, an option.
FAUTE = re.compile(r"invalid choice|invalid value|unrecognized arguments: .*--")
SUBSTITUTS = re.compile(r"^(?:ID|N|M|MESSAGE|PF-N|PF-\d+|X|REF|PERSON|TEXT|…|\.\.\.)$")


def _texte(f):
    texte = f.read_text(encoding="utf-8", errors="replace")
    if f.suffix == ".html":
        texte = re.sub(r"<br\s*/?>", "\n", texte)
        texte = html.unescape(re.sub(r"<[^>]+>", "", texte))
    return re.sub(r"\\\n\s*", " ", texte)              # shell continuations


def citations(texte):
    """(line, command without the launcher) for every command cited in a text."""
    for m in CITATION.finditer(texte):
        brut = (m.group(1) or m.group(2)).strip()
        yield texte.count("\n", 0, m.start()) + 1, re.sub(r"^" + LANCEUR + r"\s+", "", brut)


def variantes(commande):
    """argv lists for a cited command: placeholders filled, `a|b` alternatives expanded (capped)."""
    commande = commande.replace("\\|", "|").replace("…", " X ").replace("...", " X ")
    try:
        jetons = shlex.split(commande)
    except ValueError:
        jetons = commande.split()
    jetons = [re.sub(r"<[^>]*>", "1", j) for j in jetons]
    jetons = ["1" if SUBSTITUTS.match(j) else j for j in jetons]
    jetons = [j for j in jetons if j and not (j.startswith("[") or j.endswith("]") or j in {"|", "&&", ">"})]
    alts = [j.split("|") if "|" in j and not j.startswith(("'", '"')) else [j] for j in jetons]
    produit = list(itertools.islice(itertools.product(*alts), 50))
    return [list(p) for p in produit] or [jetons]


def faute(parseur, argv):
    err = io.StringIO()
    try:
        with contextlib.redirect_stderr(err), contextlib.redirect_stdout(io.StringIO()):
            parseur.parse_args(argv)
    except SystemExit as e:
        if e.code:
            dernier = (err.getvalue().strip().splitlines() or [""])[-1]
            if "invalid choice: '1'" in dernier:      # a placeholder where the object or verb goes
                return None
            return dernier if FAUTE.search(dernier) else None
    return None


def _fichiers():
    vus = set()
    for motif in FICHIERS_PUBLICS:
        for f in sorted(RACINE.glob(motif)):
            rel = f.relative_to(RACINE).as_posix()
            if f.is_file() and rel not in vus and not rel.startswith(EXCLUS):
                vus.add(rel)
                yield rel, f


class TestCommandesPubliques(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.parseur = cli.construire_parseur(cli.charger_commandes())

    def _fautes(self, commande):
        return [x for v in variantes(commande) for x in [faute(self.parseur, v)] if x]

    def test_guard_is_not_blind(self):
        self.assertEqual(self._fautes("watch --interval 300"), [])
        self.assertEqual(self._fautes("propose <message-id> --text \"...\""), [])      # shortened: tolerated
        self.assertEqual(self._fautes("wakeup close N --follow-up acted|nothing"), [])
        self.assertNotEqual(self._fautes("veiller --interval 300"), [])
        self.assertNotEqual(self._fautes("phase set croisiere --approval \"notes 1\""), [])
        self.assertNotEqual(self._fautes("wakeup close N --follow-up acted|rien"), [])
        self.assertNotEqual(self._fautes("preflight ouvrir --message 42"), [])
        self.assertNotEqual(self._fautes("send --message 42 --parole \"notes 108\""), [])
        trouvees = list(citations("Run `./visum-linux-x86_64 veiller --interval 300`\n$ visum demo --dir x\n"))
        self.assertEqual(trouvees, [(1, "veiller --interval 300"), (2, "demo --dir x")])

    def test_public_commands_parse(self):
        fautes = []
        for rel, f in _fichiers():
            for ligne, commande in citations(_texte(f)):
                for x in sorted(set(self._fautes(commande))):
                    fautes.append("%s:%d: visum %s\n    -> %s" % (rel, ligne, commande[:100], x))
        self.maxDiff = None
        self.assertEqual(fautes, [], "\n" + "\n".join(fautes))


def suivis():
    """Paths of the files git publishes (`git ls-files`); a walk of the tree only when git is unavailable.

    An untracked file (a maintainer's ignored `*.local.md` notes) is not published and must not be checked."""
    try:
        sortie = subprocess.run(["git", "ls-files", "-z"], cwd=RACINE, capture_output=True, check=True).stdout
        fichiers = [f for f in sortie.decode("utf-8").split("\0") if f]
        if fichiers:
            return sorted(f for f in fichiers if (RACINE / f).is_file())
    except (OSError, subprocess.CalledProcessError):
        pass
    return sorted(p.relative_to(RACINE).as_posix() for p in RACINE.rglob("*") if p.is_file())


class TestCheminsCites(unittest.TestCase):
    """Every repository path a published file cites in backticks (`*.md`, `site/` `<code>`) exists.

    A path is either rooted at a top-level directory of the repository (`bin/visum`, `docs/fr/`), which must exist
    from the root, or a file name with an extension (`compat.py`, `routeurs/registre.py`), which must be the tail of
    some file of the repository. Home paths, placeholders and globs are not paths of the repository. Pure: files only.
    """

    CITE = re.compile(r"`([^`\n]+)`|<code>(.*?)</code>", re.S)
    EXTENSIONS = r"py|md|sh|toml|html|css|cmd|yml|plist|service|timer"

    @classmethod
    def setUpClass(cls):
        visibles = lambda p: not any(x.startswith(".") and x != ".github" for x in p.relative_to(RACINE).parts)
        cls.fichiers = [f for f in suivis() if visibles(RACINE / f)]
        hauts = sorted({f.split("/")[0] for f in cls.fichiers if "/" in f})
        mot = r"[\w.@+-]+"
        cls.enracine = re.compile(r"^(?:\./)?((?:%s)(?:/%s)*/?)(?::\d+)?$" % ("|".join(map(re.escape, hauts)), mot))
        cls.fichier = re.compile(r"^(?:\./)?((?:%s/)*[\w-]+\.(?:%s))(?::\d+)?$" % (mot, cls.EXTENSIONS))
        cls.publies = sorted({f for f in cls.fichiers if f.endswith(".md") or (f.startswith("site/")
                              and f.endswith(".html"))})

    def manquant(self, cite):
        """The cited text if it names a repository path that does not exist, else None."""
        m = self.enracine.match(cite)
        if m and "/" in m.group(1):
            chemin = m.group(1).rstrip("/")
            return None if any(f == chemin or f.startswith(chemin + "/") for f in self.fichiers) else cite
        m = self.fichier.match(cite)
        if m:
            chemin = m.group(1)
            return None if any(f == chemin or f.endswith("/" + chemin) for f in self.fichiers) else cite
        return None

    def casses(self, texte):
        for m in self.CITE.finditer(texte):
            cite = html.unescape(m.group(1) or m.group(2) or "").strip()
            if self.manquant(cite):
                yield texte.count("\n", 0, m.start()) + 1, cite

    def test_guard_is_not_blind(self):
        texte = ("`bin/assistant` `assistant/compat.py` `compat.py` `docs/conception/` <code>docs/PLATEFORMES.md</code>\n"
                 "`bin/visum` `docs/fr/` `routeurs/registre.py` `README.md:12` `~/.local/bin/visum` `docs/*.md` "
                 "`visum send --message 42` `assistant.ini` `<id>.md`")
        self.assertEqual([c for _, c in self.casses(texte)],
                         ["bin/assistant", "assistant/compat.py", "compat.py", "docs/conception/", "docs/PLATEFORMES.md"])
        self.assertIn("README.md", self.publies)
        self.assertIn("site/index.html", self.publies)

    def test_cited_paths_exist(self):
        fautes = ["%s:%d: %s" % (rel, ligne, cite) for rel in self.publies
                  for ligne, cite in self.casses((RACINE / rel).read_text(encoding="utf-8", errors="replace"))]
        self.assertEqual(fautes, [], "\n" + "\n".join(fautes))


class TestReferenceDesErreurs(unittest.TestCase):
    """The error reference (`docs/reference/ERRORS.md`) is generated from the catalogue, and the public pages point to it."""

    # README, site and the agents' guide (and their French versions) send the reader to the reference.
    RENVOIS = ("README.md", "AGENTS.md", "docs/reference/REFERENCE.md", "site/index.html", "skills/visum/SKILL.md",
               "docs/fr/README.fr.md", "docs/fr/REFERENCE.fr.md", "docs/fr/AGENTS.fr.md")

    @classmethod
    def setUpClass(cls):
        cls.parseur = cli.construire_parseur(cli.charger_commandes())
        cls.sorties = {0} | {f.sortie for f in erreurs.FAMILLES.values()}

    def test_reference_is_generated_from_the_catalogue(self):
        self.assertEqual((RACINE / "docs" / "reference" / "ERRORS.md").read_text(encoding="utf-8"), erreurs.reference_markdown(),
                         "regenerate it: python3 -m assistant.erreurs > docs/reference/ERRORS.md")

    def test_public_pages_point_to_the_reference(self):
        for rel in self.RENVOIS:
            self.assertIn("docs/reference/ERRORS.md", (RACINE / rel).read_text(encoding="utf-8"), rel)

    def test_exit_code_tables_list_every_exit_code(self):
        for rel in ("docs/reference/ERRORS.md", "docs/reference/HOW_IT_WORKS.md"):
            texte = (RACINE / rel).read_text(encoding="utf-8")
            self.assertLessEqual(self.sorties, {int(x) for x in re.findall(r"(?m)^\| `(\d)` \| ", texte)}, rel)
        for rel in ("README.md", "AGENTS.md", "docs/reference/REFERENCE.md"):
            texte = (RACINE / rel).read_text(encoding="utf-8")
            for s in self.sorties - {0}:
                self.assertIn("`%d`" % s, texte, (rel, s))

    def test_fixes_cite_commands_that_parse(self):
        fautes = []
        for c in erreurs.CATALOGUE:
            for _, commande in citations(c.fix):
                for v in variantes(commande):
                    x = faute(self.parseur, v)
                    if x:
                        fautes.append("%s: visum %s -> %s" % (c.public, commande, x))
        self.assertEqual(fautes, [])
        self.assertGreater(sum(1 for c in erreurs.CATALOGUE for _ in citations(c.fix)), 20)    # not blind


def plan(texte):
    """The outline of a Markdown page: the level of each heading, in order, and the number of fenced code blocks.
    Lines inside a fenced block are not headings (`# comment` in a shell example)."""
    niveaux, blocs, dans_bloc = [], 0, False
    for ligne in texte.splitlines():
        if ligne.lstrip().startswith("```"):
            dans_bloc = not dans_bloc
            blocs += not dans_bloc
            continue
        m = re.match(r"(#{1,6}) ", ligne)
        if m and not dans_bloc:
            niveaux.append(len(m.group(1)))
    return niveaux, blocs


class TestPariteFrancaise(unittest.TestCase):
    """The French README is a translation of the English one: same sections in the same order, same examples."""

    PAIRES = (("README.md", "docs/fr/README.fr.md"),)

    def test_same_outline(self):
        for en, fr in self.PAIRES:
            self.assertEqual(plan((RACINE / fr).read_text(encoding="utf-8")),
                             plan((RACINE / en).read_text(encoding="utf-8")), fr)

    def test_outline_is_not_blind(self):
        texte = "## A\n### B\n```bash\n# not a heading\n```\n#### C\n```\nx\n```\n#tag\n"
        self.assertEqual(plan(texte), ([2, 3, 4], 2))
        self.assertGreaterEqual(len(plan((RACINE / "README.md").read_text(encoding="utf-8"))[0]), 5)


if __name__ == "__main__":
    unittest.main()
