"""One vocabulary, English: every command the repository cites must exist under its English name, with English options.

The CLI no longer accepts any French name, so a French command or option left in a unit, a launcher, a guide, a skill,
a doc, a message of the catalogue or a test would fail at run time. This guard reads them all. Pure: files only.
"""
import ast
import json
import re
import unittest
from pathlib import Path

from assistant import cli, i18n

RACINE = Path(__file__).resolve().parent.parent

# Where the launcher is written in full (`visum …`, `assistant …`, `{prog} …`, `python3 -m assistant …`).
FICHIERS_TEXTE = [
    "AGENTS.md", "AGENT_GUIDES/AGENT.local.example.md", "AGENT_GUIDES/*.md", "README.md", "docs/guides/*.md",
    "docs/guides/*.txt", "skills/*/SKILL.md", "docs/reference/*.md",
    "docs/fr/*.md", "docs/guides/GETTING_STARTED.md", "docs/guides/INSTALL.md", "docs/guides/TRIGGERS.md", "docs/reference/GRAPH_GOTCHAS.md", "deploy/linux-systemd/*", "bin/*",
    "deploy/**/*", "assistant/locales/en.json", "assistant/locales/fr.json",
]
# History (the study, its contracts) quotes the commands as they were when it was written.
EXCLUS = ("docs/conception/",)
GLOBALES = {"--json", "--db", "--as", "--help", "-h", "--version"}
LANCEUR = re.compile(r"(?:\{prog\}|\bvisum(?:\.cmd|\.exe)?|\bbin/assistant|\bpython3? -m assistant|"
                     r"(?<![\w/-])assistant(?:\.cmd)?(?=[ \t]+(?:[a-z-]+[ \t]+)*(?:--|[a-z])))[ \t\"']+([^\n`]*)")
MOT = re.compile(r"^[a-z][a-z0-9-]*(?:\|[a-z][a-z0-9-]*)*$")


class _Arbre:
    def __init__(self):
        commandes = cli.charger_commandes()
        self.en = {}          # chemin anglais (tuple) -> nom interne
        for nom in commandes:
            self.en[tuple(i18n.nom_en("commands", m) for m in nom.split())] = nom
        self.prefixes_en = {p[:i] for p in self.en for i in range(1, len(p) + 1)}
        self.mots_fr = {m for nom in commandes for m in nom.split() if i18n.nom_en("commands", m) != m}
        self.mots_en = {m for p in self.en for m in p}
        self.options = {}
        for chemin, nom in self.en.items():
            opts = set(GLOBALES)
            for drapeaux, _ in commandes[nom].get("args", []):
                for d in ((drapeaux,) if isinstance(drapeaux, str) else drapeaux):
                    if d.startswith("-"):
                        opts.add(i18n.nom_option_en(d, nom))
            self.options[chemin] = opts

    def verifier(self, texte):
        """Fautes d'une commande citée (texte après le lanceur) ; [] si elle est juste ou si ce n'est pas une commande."""
        jetons = texte.replace("[", " ").replace("]", " ").replace("(", " ").replace(")", " ").split()
        chemins, i = [()], 0
        while i < len(jetons) and MOT.match(jetons[i]):
            suivants = [c + (alt,) for c in chemins for alt in jetons[i].split("|") if c + (alt,) in self.prefixes_en]
            if not suivants:
                break
            chemins, i = suivants, i + 1
        if chemins == [()]:
            premier = jetons[0] if jetons else ""
            if premier.split("|")[0] in self.mots_fr and premier.split("|")[0] not in self.mots_en:
                return ["unknown command %r" % premier]
            return []
        fautes = []
        if i < len(jetons) and MOT.match(jetons[i]) and jetons[i] in self.mots_fr and jetons[i] not in self.mots_en:
            fautes.append("French word %r after %r" % (jetons[i], " ".join(chemins[0])))
        feuilles = [c for c in chemins if c in self.en]
        if not feuilles:
            return fautes                      # « agenda … » : un groupe cité seul
        permises = set().union(*(self.options[c] for c in feuilles))
        for j in jetons[i:]:
            m = re.match(r"^(--[a-z][a-z0-9-]*)", j.strip("\"'`,.;:"))
            if m and m.group(1) not in permises:
                fautes.append("option %s not in %s" % (m.group(1), " | ".join(" ".join(c) for c in feuilles)))
        return fautes


def _fichiers():
    vus = set()
    for motif in FICHIERS_TEXTE:
        for f in sorted(RACINE.glob(motif)):
            rel = f.relative_to(RACINE).as_posix()
            if f.is_file() and rel not in vus and not rel.startswith(EXCLUS):
                vus.add(rel)
                yield rel, f


class TestCommandesCitees(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.arbre = _Arbre()

    def test_checker_catches_french_names(self):
        a = self.arbre
        self.assertEqual(a.verifier("collect --teams"), [])
        self.assertEqual(a.verifier("person trust x --level medium"), [])
        self.assertNotEqual(a.verifier("collecter --teams"), [])
        self.assertNotEqual(a.verifier("person trust x --niveau medium"), [])
        self.assertNotEqual(a.verifier("preflight ouvrir --canal 3"), [])
        self.assertEqual(a.verifier("is the tool"), [])          # prose after the word, not a command

    def test_cited_commands_are_english(self):
        fautes = []
        for rel, f in _fichiers():
            texte = f.read_text(encoding="utf-8", errors="replace")
            if rel.endswith(".json"):
                lignes = ["%s: %s" % (k, v) for k, v in json.loads(texte).items()]
            else:
                lignes = texte.splitlines()
            for n, ligne in enumerate(lignes, 1):
                citees = [m.group(1) for m in LANCEUR.finditer(ligne)]
                if rel.endswith(".json"):        # the catalogue also cites commands bare: `preflight open …`
                    citees += [m.group(1) for m in re.finditer(r"`([a-z][^`]*)`", ligne)]
                for citee in citees:
                    for faute in self.arbre.verifier(citee):
                        fautes.append("%s:%d: %s  <- %s" % (rel, n, faute, citee.strip()[:100]))
        self.maxDiff = None
        self.assertEqual(fautes, [])

    def test_scheduled_tasks_are_english(self):
        """macOS LaunchAgents (argv list after `@VISUM@`, or after `-m assistant`) and Windows tasks
        (`Args = "…"`): no launcher word in front of the command, so the pattern above does not see them."""
        vus, fautes = 0, []
        for f in sorted((RACINE / "deploy").glob("macos/*.plist")):
            chaines = re.findall(r"<string>([^<]*)</string>", f.read_text(encoding="utf-8"))
            if "@VISUM@" in chaines:                 # standalone binary: argv follows the @VISUM@ placeholder
                argv = chaines[chaines.index("@VISUM@") + 1:]
            elif "assistant" in chaines and "-m" in chaines:
                argv = chaines[chaines.index("assistant") + 1:]
            else:
                continue
            argv = argv[:next((i for i, a in enumerate(argv) if a.startswith("/") or "@" in a), len(argv))]
            vus += 1
            fautes += ["%s: %s" % (f.name, x) for x in self.arbre.verifier(" ".join(argv))]
            self.assertTrue(argv and argv[0] in self.arbre.mots_en, (f.name, argv))
        ps1 = RACINE / "deploy" / "windows" / "installer.ps1"
        if ps1.is_file():
            for args in re.findall(r'Args = "([^"]*)"', ps1.read_text(encoding="utf-8")):
                vus += 1
                fautes += ["installer.ps1: %s" % x for x in self.arbre.verifier(args)]
                self.assertIn(args.split()[0], self.arbre.mots_en, args)
        self.assertEqual(fautes, [])
        self.assertGreaterEqual(vus, 6)

    def test_tests_call_the_cli_in_english(self):
        """No test calls the CLI with a French command path. Internal names (`_nom`, `enveloppe_ok("etat")`) are not
        argv; a test that checks an old name is refused marks its line with `# old-name`."""
        fautes = []
        for f in sorted((RACINE / "tests").glob("*.py")):
            fautes += appels_francais(f.read_text(encoding="utf-8"), f.name)
        self.assertEqual(fautes, [])

    def test_tests_guard_is_not_blind(self):
        exemple = ('p.parse_args(["collecter", "--teams"])\n'
                   'self.cli("--json", "preflight", "ouvrir")\n'
                   'p.parse_args(["collect", "--teams"])\n'
                   'cli.enveloppe_ok("etat", {}, [], "x")\n'
                   'self._erreur(["sauvegarder"])  # old-name\n')
        self.assertEqual(appels_francais(exemple, "x.py"), ["x.py:1 collecter", "x.py:2 preflight ouvrir"])


APPELS_CLI = {"parse_args", "main", "cli", "_cli", "cli_en", "_parse", "_refuse", "_erreur", "run", "check_output"}


def appels_francais(source, nom):
    """CLI calls (`parse_args`, `cli.main`, `self.cli`…) whose argv starts with a French command path."""
    fr_chemins = {tuple(n.split()) for n in cli.charger_commandes()
                  if any(i18n.nom_en("commands", m) != m for m in n.split())}
    prefixes = {p[:i] for p in fr_chemins for i in range(1, len(p) + 1)}

    def argv_francais(seq):
        mots = []
        for e in seq:
            if not (isinstance(e, ast.Constant) and isinstance(e.value, str)):
                return None
            if not mots and e.value.startswith("-"):
                continue                     # --json, --db X… before the command
            if tuple(mots + [e.value]) not in prefixes:
                return None
            mots.append(e.value)
            if tuple(mots) in fr_chemins:
                return mots
        return None

    lignes = source.splitlines()
    fautes = []
    for n in ast.walk(ast.parse(source)):
        if not isinstance(n, ast.Call):
            continue
        fn = n.func.attr if isinstance(n.func, ast.Attribute) else getattr(n.func, "id", None)
        if fn not in APPELS_CLI:
            continue
        for seq in [n.args] + [a.elts for a in n.args if isinstance(a, (ast.List, ast.Tuple))]:
            mots = argv_francais(seq)
            if mots and not any("# old-name" in lignes[i - 1] for i in range(n.lineno, n.end_lineno + 1)):
                fautes.append("%s:%d %s" % (nom, n.lineno, " ".join(mots)))
                break
    return sorted(fautes, key=lambda x: int(x.split(":")[1].split()[0]))

