"""`visum demo` : la base d'essai fictive, le parcours du README rejoué tel quel, le refus du README identique
à la sortie réelle, et le cas dangereux : une vraie configuration sur le poste + la base d'essai = aucun connecteur réel.
Tests purs : bases SQLite temporaires, aucun réseau (le connecteur d'essai n'en a pas)."""
import contextlib
import io
import json
import os
import re
import shlex
import subprocess
import sys
import tempfile
import unittest

from assistant import cli, demo
from assistant.connecteurs import registre
from assistant.connecteurs.base import ErreurConnecteur
from assistant.connecteurs.demo import connecteur as conn_demo
from assistant.erreurs import ErreurUsage
from assistant.noyau import depot

RACINE = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
README = os.path.join(RACINE, "README.md")
DB_README = "visum-demo/demo.db"
REELS = ("assistant.connecteurs.m365", "assistant.connecteurs.gmail", "assistant.connecteurs.imap")


def _lire(chemin):
    with open(chemin, encoding="utf-8") as f:
        return f.read()


def _lever_verrou():
    registre.verrouiller(None)
    registre.configurer(None)


def _commandes(section):
    """Les lignes `visum …` d'un bloc bash de `section` (suites `\\` jointes) : [(argv, code de sortie attendu)]."""
    lignes, en_cours = [], ""
    for brut in section.splitlines():
        ligne = brut.rstrip()
        if en_cours:
            en_cours += " " + ligne.strip()
        elif ligne.startswith("visum "):
            en_cours = ligne
        else:
            continue
        if en_cours.endswith("\\"):
            en_cours = en_cours[:-1].rstrip()
            continue
        code = 0
        m = re.search(r"\s+#\s*exit (\d+)\s*$", en_cours)
        if m:
            code, en_cours = int(m.group(1)), en_cours[:m.start()]
        lignes.append((shlex.split(en_cours)[1:], code))
        en_cours = ""
    return lignes


def _section(texte, titre, fin):
    i = texte.index(titre)
    return texte[i:texte.index(fin, i + len(titre))]


class _Base(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.dossier = os.path.join(self.tmp.name, "visum-demo")
        self.db = os.path.join(self.dossier, "demo.db")
        self.addCleanup(self.tmp.cleanup)
        self.addCleanup(_lever_verrou)

    def cli(self, argv, code=0):
        argv = [self.db if a == DB_README else a for a in argv]
        if argv[:1] == ["demo"]:
            argv = argv + ["--dir", self.dossier]
        sortie, erreurs = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(sortie), contextlib.redirect_stderr(erreurs):
            rendu = cli.main(argv)
        self.assertEqual(rendu, code, "%s\n%s\n%s" % (argv, sortie.getvalue(), erreurs.getvalue()))
        return sortie.getvalue() + erreurs.getvalue()


class TestParcoursReadme(_Base):
    def test_le_parcours_du_readme_marche_tel_quel(self):
        texte = _lire(README)
        essai = _commandes(_section(texte, "### 2. Try it without connecting an account", "### 3."))
        flux = _commandes(_section(texte, "### 4. Dry-Run & Safe Outbound Flow", "</details>"))
        self.assertEqual(essai[0], (["demo"], 0))
        self.assertGreaterEqual(len(essai), 5)
        self.assertGreaterEqual(len(flux), 5)
        for argv, code in essai + flux:
            self.cli(argv, code)
        sortie = self.cli(["--json", "--db", DB_README, "proposal", "show", "1"])
        self.assertEqual(json.loads(sortie)["data"]["proposal"]["state"], "decided")
        con = depot.ouvrir(self.db)
        try:
            self.assertIsNone(depot.un(con, "SELECT id FROM envoi"), "the demo connector sent nothing")
        finally:
            con.close()

    def test_le_refus_du_readme_est_la_sortie_reelle(self):
        texte = _lire(README)
        trace = _section(texte, "Technical trace: what happens when an agent tries", "</details>")
        commande = re.search(r"^\$ (visum .*)$", trace, re.M).group(1)
        attendu = re.search(r"```json\n(.*?)\n```", trace, re.S).group(1)
        self.cli(["demo"])
        argv, _ = _commandes(commande)[0]
        reel = self.cli(argv, 3).strip()
        heure = re.compile(r'"local_time": "[^"]*"')
        self.assertEqual(heure.sub('"local_time": "…"', reel), heure.sub('"local_time": "…"', attendu))


class TestBaseDEssai(_Base):
    def test_contenu_fictif_et_marque(self):
        r = demo.creer(self.dossier)
        self.assertEqual(r["base"], self.db)
        con = depot.ouvrir(self.db)
        try:
            self.assertTrue(demo.est_demo(con))
            self.assertEqual(con.execute("SELECT COUNT(*) FROM personne").fetchone()[0], 10)
            self.assertEqual(depot.un(con, "SELECT auteur_nom FROM message WHERE id=42")["auteur_nom"], "Daniel Okafor")
            notes = depot.un(con, "SELECT c.type, m.de_titulaire FROM message m JOIN canal c ON c.id=m.canal_id "
                                  "WHERE m.id=108")
            self.assertEqual((notes["type"], notes["de_titulaire"]), ("notes", 1))
            self.assertEqual(con.execute("SELECT COUNT(*) FROM evenement").fetchone()[0], 1)
            self.assertEqual(con.execute("SELECT COUNT(*) FROM mandat").fetchone()[0], 1)
            self.assertEqual(con.execute("SELECT COUNT(*) FROM sujet WHERE perimetre='ne_pas_traiter'").fetchone()[0], 1)
            mails = [r[0] for r in con.execute("SELECT valeur FROM identite")]
            self.assertTrue(mails and all(m.endswith(".example") for m in mails), mails)
        finally:
            con.close()

    def test_refuse_la_vraie_base_et_une_base_non_marquee(self):
        with self.assertRaises(ErreurUsage):
            demo.creer(self.dossier, base_reelle=self.db)
        os.makedirs(self.dossier)
        depot.ouvrir(self.db).close()            # une base ordinaire à cet endroit
        with self.assertRaises(ErreurUsage):
            demo.creer(self.dossier, force=True)
        con = depot.ouvrir(self.db)
        try:
            self.assertEqual(con.execute("SELECT COUNT(*) FROM personne").fetchone()[0], 0, "left untouched")
        finally:
            con.close()

    def test_une_base_d_essai_existante_exige_force(self):
        demo.creer(self.dossier)
        with self.assertRaises(ErreurUsage):
            demo.creer(self.dossier)
        demo.creer(self.dossier, force=True)

    def test_le_connecteur_d_essai_n_ecrit_rien_et_n_a_pas_de_reseau(self):
        for nom in ("envoyer_chat", "envoyer_mail_titulaire", "reagir", "creer_mail", "repondre_mail",
                    "transferer_mail", "repondre_evenement", "creer_evenement", "modifier_evenement",
                    "supprimer_evenement"):
            with self.assertRaises(ErreurConnecteur, msg=nom):
                getattr(conn_demo, nom)("x", "y")
        source = _lire(conn_demo.__file__)
        for interdit in ("urllib", "http", "socket", "requests", "smtplib", "imaplib", "subprocess"):
            self.assertNotIn(interdit, source)

    def test_le_verrou_refuse_tout_connecteur_reel(self):
        registre.verrouiller("demo")
        registre.configurer("m365")
        self.assertEqual(registre.systeme(), "demo")
        for nom in ("m365", "gmail", "imap"):
            with self.assertRaises(ErreurUsage):
                registre.charger(nom)


SONDE = r"""
import contextlib, io, json, sys
from assistant import cli
db = sys.argv[1]
codes = []
for argv in (["to-handle"], ["context", "message", "42"],
             ["preflight", "open", "--message", "42", "--recipient", "daniel-okafor", "--topic",
              "brightwater-dashboard", "--commitment", "no"],
             ["preflight", "confirm", "PF-1", "--text", "Thanks, I will review this tomorrow morning."],
             ["proposal", "decide", "1", "--answer", "validated_as_is", "--approval", "notes 108"],
             ["send", "--proposal", "1", "--preflight", "PF-1", "--dry-run"],
             ["send", "--proposal", "1", "--preflight", "PF-1"]):
    out = io.StringIO()
    with contextlib.redirect_stdout(out), contextlib.redirect_stderr(out):
        codes.append([cli.main(["--json", "--db", db] + argv), out.getvalue()[-300:]])
print(json.dumps({"codes": codes, "modules": sorted(m for m in sys.modules if m.startswith("assistant.connecteurs."))}))
"""


class TestVraieConfigurationEtBaseDEssai(_Base):
    """Le cas dangereux : le poste a une vraie configuration (M365 + Gmail) ; la base d'essai ne doit charger aucun
    connecteur réel, ni même importer son module. Un processus neuf, comme une vraie commande."""

    def test_aucun_connecteur_reel_n_est_charge(self):
        demo.creer(self.dossier)
        conf = os.path.join(self.tmp.name, "assistant.ini")
        with open(conf, "w", encoding="utf-8") as f:
            f.write("[connecteur]\nmodule = m365\n\n[espace.pro]\nnom = Pro\n\n"
                    "[compte.pro]\nprovider = m365\nespace = pro\n\n"
                    "[compte.perso]\nprovider = gmail\nespace = pro\n")
        env = dict(os.environ, ASSISTANT_CONF=conf, PYTHONPATH=RACINE)
        env.pop("ASSISTANT_DB", None)
        r = subprocess.run([sys.executable, "-c", SONDE, self.db], env=env, cwd=self.tmp.name,
                           capture_output=True, text=True, timeout=120)
        self.assertEqual(r.returncode, 0, r.stderr)
        rendu = json.loads(r.stdout.strip().splitlines()[-1])
        codes = [c for c, _ in rendu["codes"]]
        self.assertEqual(codes, [0, 0, 0, 0, 0, 0, 4], rendu["codes"])
        self.assertIn("nothing is ever sent", rendu["codes"][-1][1])
        for module in rendu["modules"]:
            self.assertFalse(module.startswith(REELS), module)
        self.assertIn("assistant.connecteurs.demo.connecteur", rendu["modules"])


if __name__ == "__main__":
    unittest.main()
