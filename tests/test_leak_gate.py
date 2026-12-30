"""The leak gate (tools/leak_gate.py) catches what must not be published, and only that.

Pure: in-memory blacklists of invented people, bytes built here; no database, no git, no file. Sensitive-looking
strings are assembled from pieces, so that this file itself passes the gate.
"""
import contextlib
import importlib.util
import io
import json
import os
import subprocess
import tempfile
import unittest
import zlib
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
CHEMIN = ROOT / "tools" / "leak_gate.py"
_spec = importlib.util.spec_from_file_location("leak_gate", CHEMIN)
lg = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(lg)


def liste(**kw):
    base = dict(addresses=["zq@vergetier-conseil.test", "ombeline@gmail.com"],
                titles=["Comité de pilotage des tuiles"], identifiers=["0f1e2d3c4b5a69788796"],
                words_=["brumaire"], substrings=["agent@brumaire"], ticket_keys={"TUILE", "UTF"})
    base.update(kw)
    return lg.Blacklist(**base)


def png(*chunks):
    def chunk(kind, data=b""):
        return len(data).to_bytes(4, "big") + kind + data + zlib.crc32(kind + data).to_bytes(4, "big")
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", bytes(13)) + b"".join(chunk(k, d) for k, d in chunks) + chunk(b"IEND")


class TestReglesGeneriques(unittest.TestCase):
    def test_secrets_et_adresses(self):
        for ligne, cat in (
                ("-----BEGIN " + "RSA PRIVATE KEY-----", "private key"),
                ("token = gh" + "p_" + "a" * 30, "github token"),
                ("AK" + "IA" + "ABCDEFGHIJKLMNOP", "aws key"),
                ("Authorization: Bea" + "rer " + "x" * 30, "bearer secret"),
                ("http://192" + ".168.1.20:8080/", "lan address"),
                ("-".join(("1b4e28ba", "2fa1", "11d2", "883f", "0016d3cca427")), "guid"),
                ("voir le fil " + "3583", "thread reference"),
                ("msg " + "142714", "message reference")):
            self.assertIn(cat, lg.check_line(ligne), ligne)

    def test_exemples_fictifs_et_texte_ordinaire(self):
        for ligne in ("fil 12 msg 3", "fils 15", "UTF-8 and ISO-8601", "file 1234", "a plain sentence"):
            self.assertEqual(lg.check_line(ligne), set(), ligne)

    def test_reseaux_prives(self):
        for reseau in ("10", "172"):
            for suite in ((".0.0.1", ".255.12.200") if reseau == "10" else (".16.0.1", ".20.4.5", ".31.255.254")):
                for forme in ("http://%s:8080/", "host=%s", "(%s/24)", "the server is %s.", "%s"):
                    self.assertEqual(lg.check_line(forme % (reseau + suite)), {"lan address"}, reseau + suite)
        for ligne in ("172." + "15.0.1", "172." + "32.0.1", "10." + "0.19041.1", "10." + "0.0.256", "version 10.2.3",
                      "1.10." + "2.3.4", "10." + "2.3.4.5", "110." + "2.3.4", "8.8.8.8", "127.0.0.1"):
            self.assertEqual(lg.check_line(ligne), set(), ligne)

    def test_fichiers(self):
        for chemin in ("data/x.db", "conf/.env.local", "a/app.env", "AGENT.local.md", "CLAUDE.local.md", "k.pem",
                       "logs/run.log", "token-gmail.json", ".mcp.json", "conf/Settings.INI", "Export.LOG"):
            self.assertEqual(lg.check_file_kind(chemin, b"x"), (["forbidden file"], False), chemin)
        self.assertEqual(lg.check_file_kind("img/x.png", png())[0], ["binary outside docs/assets/ and site/"])
        self.assertEqual(lg.check_file_kind("site/x.png", b"x" * (lg.ASSET_MAX_BYTES + 1))[0][0][:10], "asset over")
        self.assertEqual(lg.check_file_kind("a/b.bin", b"ab\x00cd"), (["binary file"], False))
        self.assertEqual(lg.check_file_kind("docs/assets/x.png", png()), ([], False))
        self.assertEqual(lg.check_file_kind("README.md", b"text"), ([], True))

    def test_metadonnees_d_images(self):
        self.assertEqual(lg.image_metadata(png((b"tEXt", b"Prompt\x00a portrait"), (b"eXIf", b"MM"))),
                         ["png tEXt", "png eXIf"])
        self.assertEqual(lg.image_metadata(png((b"IDAT", b"\x00" * 8))), [])
        exif = b"\xff\xd8" + b"\xff\xe1" + (8).to_bytes(2, "big") + b"Exif\x00\x00" + b"\xff\xda\x00\x02"
        self.assertEqual(lg.image_metadata(exif), ["jpeg Exif"])
        nu = b"\xff\xd8" + b"\xff\xe0" + (6).to_bytes(2, "big") + b"JFIF" + b"\xff\xda\x00\x02"
        self.assertEqual(lg.image_metadata(nu), [])
        fill = b"\xff\xd8" + b"\xff\xff\xe1" + (8).to_bytes(2, "big") + b"Exif\x00\x00" + b"\xff\xda\x00\x02"
        self.assertEqual(lg.image_metadata(fill), ["jpeg Exif"])
        alone = b"\xff\xd8" + b"\xff\xd0" + b"\xff\xfe" + (4).to_bytes(2, "big") + b"hi" + b"\xff\xda\x00\x02"
        self.assertEqual(lg.image_metadata(alone), ["jpeg comment"])
        for cut in (b"\xff\xff", b"\xff\xe1\x00", b"\xff\xe1\x00\x01"):
            self.assertEqual(lg.image_metadata(b"\xff\xd8" + cut), [], cut)
        webp = b"RIFF" + (20).to_bytes(4, "little") + b"WEBP" + b"EXIF" + (2).to_bytes(4, "little") + b"MM"
        self.assertEqual(lg.image_metadata(webp), ["webp EXIF"])


class TestListeNoire(unittest.TestCase):
    def test_les_noms_ne_sont_pas_controles(self):
        # Names are not checked at all, whatever the form: only the other rules look at a line.
        bl = liste()
        for ligne in ("Zéphyrin Quillard a écrit", "Ombeline Blanc", "Quillard", "Zeph Q.", "Blanc"):
            self.assertEqual(lg.check_line(ligne, bl), set(), ligne)

    def test_adresse_d_un_contact_reste_controlee(self):
        bl = lg.Blacklist(addresses=["zq@vergetier-conseil.test"])
        self.assertIn("mail address", lg.check_line("écrire à zq@vergetier-conseil.test", bl))

    def test_a_public_google_domain_names_nobody(self):
        bl = lg.Blacklist(addresses=["example-sender@accounts.google.com"])
        self.assertEqual(lg.check_line("https://accounts.google.com/o/oauth2/v2/auth", bl), set())

    def test_telephones(self):
        bl = lg.Blacklist(phones=["+33 6 00 00 11 22"])            # fictif : numéro manifestement faux
        for ligne in ("joindre le +33 6 00 00 11 22 demain", "+33-6-00-00-11-22", "+33.6.00.00.11.22", "33600001122"):
            self.assertEqual(lg.check_line(ligne, bl), {"phone number"}, ligne)
        for ligne in ("0033 6 00 00 11 22", "9933600001122", "336000011225", "06 00 00 11 22", "un numéro court 12"):
            self.assertEqual(lg.check_line(ligne, bl), set(), ligne)
        self.assertEqual(lg.check_line("0600", lg.Blacklist(phones=["06 00"])), set())   # moins de 8 chiffres

    def test_adresses_domaines_titres_identifiants(self):
        bl = liste()
        self.assertIn("mail address", lg.check_line("écrire à ZQ@Vergetier-Conseil.test", bl))
        self.assertEqual(lg.check_line("https://www.vergetier-conseil.test/", bl), {"mail domain"})
        self.assertEqual(lg.check_line("souspref-vergetier-conseil.test", bl), set())    # un autre nom
        self.assertEqual(lg.check_line("gmail.com", bl), set())                        # domaine générique
        self.assertEqual(lg.check_line("Re: comité de pilotage des tuiles", bl), {"channel title"})
        self.assertEqual(lg.check_line("id 0f1e2d3c4b5a69788796", bl), {"identifier"})

    def test_rien_n_est_affiche(self):
        bl = liste()
        self.assertNotIn("quillard", repr(bl).lower())
        self.assertEqual(lg.check_commit("abc", [("author", "Zéphyrin Quillard <zq@vergetier-conseil.test>")], bl),
                         [("author", "mail address"), ("author", "mail domain")])
    def test_noms_locaux_et_tickets(self):
        bl = liste()
        self.assertEqual(lg.check_line("ssh brumaire", bl), {"local name"})
        self.assertEqual(lg.check_line("brumaires", bl), set())
        self.assertEqual(lg.check_line("agent@brumaire.lan", bl), {"local name"})
        self.assertEqual(lg.check_line("TUILE-12 : fait", bl), {"ticket reference"})
        self.assertEqual(lg.check_line("TUILE-12 : fait", bl, metadata=True), set())   # un commit nomme son ticket
        self.assertEqual(lg.check_line("UTF-8", bl), set())
        self.assertEqual(lg.check_path("tests/test_tuile_12.py", bl), {"ticket reference"})

    def test_termes_du_titulaire(self):
        termes = lg.read_terms("# commentaire\nemployeur\t(?i)\\bvermillon\\b\nclé\t\\bTUI-\\d+\tfiles\n")
        self.assertEqual([(t[0], t[2]) for t in termes], [("employeur", False), ("clé", True)])
        bl = lg.Blacklist(terms=termes)
        self.assertEqual(lg.check_line("chez Vermillon", bl), {"employeur"})
        self.assertEqual(lg.check_line("chez Vermillon", bl, metadata=True), {"employeur"})
        self.assertEqual(lg.check_line("TUI-4", bl, metadata=True), set())
        for mauvais in ("sans tabulation", "x\t(non fermée"):
            with self.assertRaises(ValueError):
                lg.read_terms(mauvais)


class TestOutils(unittest.TestCase):
    def test_automate(self):
        s = lg.Strings([("he", 1), ("she", 2), ("hers", 3), ("his", 4)])
        self.assertEqual(sorted(s.find("ushers")), [(1, 4, 2), (2, 4, 1), (2, 6, 3)])
        self.assertEqual(lg.Strings([]).find("abc"), [])

    def test_exceptions_publiques(self):
        exc = lg.read_allowances("# x\nsite/*.html\t<a>Brumaire</a>\nsans_tab\n")
        self.assertEqual(exc, [("site/*.html", "<a>Brumaire</a>")])
        bl = liste()
        self.assertEqual(lg.check_blob("site/index.html", b"<p><a>Brumaire</a></p>", bl, exc), [])
        self.assertEqual(lg.check_blob("docs/x.md", b"ok\n<a>Brumaire</a>", bl, exc), [(2, "local name")])
        propre = b"# why\nsite/*.html\t<a>Brumaire</a>\n"
        self.assertEqual(lg.check_blob(lg.ALLOW_PATH, propre, bl, []), [])          # it quotes what it allows
        self.assertEqual(lg.check_blob(lg.ALLOW_PATH, propre + b"# brumaire\n", bl, []), [(3, "local name")])

    def test_go_sum(self):
        """Une ligne de go.sum n'est lue que sur son module et sa version : le hash `h1:` est une donnée publique
        calculée, et 44 caractères aléatoires finissent par ressembler à une clé ou à un nom."""
        bl = liste()

        def h1(milieu=""):
            return "h1:+" + milieu + "+" + "x" * (41 - len(milieu)) + "="    # 43 caractères de base 64, puis le bourrage

        cle = "AK" + "IA" + "ABCDEFGHIJKLMNOP"                             # la forme d'une clé aws
        nom, fausse_cle = "example.com/mymod v1.2.3 " + h1("Brumaire"), "example.com/mymod v1.2.4 " + h1(cle)
        for chemin in ("go.sum", "vendor/go.sum"):
            for ligne, attendu in ((nom, "local name"), (fausse_cle, "aws key")):
                self.assertIn(attendu, lg.check_line(ligne, bl), ligne)     # lue entière, la ligne déclencherait
                self.assertEqual(lg.check_blob(chemin, ligne.encode(), bl), [], chemin)
        self.assertEqual(lg.check_blob("go.mod", nom.encode(), bl), [(1, "local name")])      # ailleurs, tout se lit
        self.assertEqual(lg.check_blob("go.mod", fausse_cle.encode(), None), [(1, "aws key")])
        fichier = "example.com/mymod v1.2.3 %s\nexample.com/mymod v1.2.3/go.mod %s\n" % (h1(), h1())
        self.assertEqual(lg.check_blob("go.sum", fichier.encode(), bl), [])
        # Le reste se lit toujours : le chemin du module, une ligne mal formée, un secret collé.
        prive = "git.vergetier-conseil.test/outil v1.0.0 " + h1()
        self.assertEqual(lg.check_blob("go.sum", prive.encode(), bl), [(1, "mail domain")])
        self.assertEqual(lg.check_blob("go.sum", ("example.com/" + cle + "/x v1.0.0 " + h1()).encode(), None),
                         [(1, "aws key")])
        pas_un_hash = "example.com/m v1.0.0 h1:" + "192" + ".168.1.20"
        self.assertEqual(lg.check_blob("go.sum", pas_un_hash.encode(), None), [(1, "lan address")])
        jeton = "gh" + "p_" + "z" * 30
        self.assertEqual(lg.check_blob("go.sum", (jeton + "\n").encode(), None), [(1, "github token")])
        self.assertEqual(lg.check_blob("go.sum", b"\x00\x01", bl), [(0, "binary file")])           # ni le genre,
        self.assertEqual(lg.check_blob("tuile_12/go.sum", b"\n", bl), [(0, "ticket reference")])  # ni le chemin

    def test_pre_push(self):
        z = "0" * 40
        texte = "refs/heads/main %s refs/heads/main %s\n(delete) %s refs/heads/old %s\n" % ("a" * 40, z, z, "b" * 40)
        self.assertEqual(lg.parse_pre_push(texte), [("a" * 40, z)])
        self.assertIn("leak_gate.py\" pre-push", lg.HOOK)

    def test_cles_de_tickets(self):
        self.assertEqual(lg.ticket_keys(["TUILE-3 et BRU-12", "UTF-8", None, "pas de clé"]), {"TUILE", "BRU", "UTF"})
        self.assertIsNone(lg.Blacklist(ticket_keys={"UTF", "ISO"}).ticket)


class TestActionText(unittest.TestCase):
    def _run_main(self, argv, stdin_text=""):
        out, err = io.StringIO(), io.StringIO()
        with mock.patch("sys.stdin", io.StringIO(stdin_text)), \
                contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = lg.main(argv)
        return code, out.getvalue(), err.getvalue()

    def test_clean_text_stdin_and_file(self):
        code, out, err = self._run_main(["text", "--ci"], "Title: fix cursor read\n\nPlain public description.\n")
        self.assertEqual(code, 0)
        self.assertEqual(out, "")
        self.assertIn("clean", err)
        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp) / "issue.md"
            p.write_text("Clean issue body\nSecond line\n", encoding="utf-8")
            code, out, err = self._run_main(["text", "--ci", str(p)])
        self.assertEqual(code, 0)
        self.assertEqual(out, "")
        self.assertIn("clean", err)

    def test_generic_finding_never_echoed(self):
        secret_host = "192" + ".168.42.17"
        secret_tok = "gh" + "p_" + "z" * 30
        body = "Clean line\nHost http://" + secret_host + "/api\nToken " + secret_tok + "\n"
        code, out, err = self._run_main(["text", "--ci"], body)
        self.assertEqual(code, 1)
        self.assertEqual(out, "")
        self.assertIn("line 2 [lan address]", err)
        self.assertIn("line 3 [github token]", err)
        self.assertNotIn(secret_host, err)
        self.assertNotIn(secret_tok, err)

    def test_owner_term_from_temporary_terms_file(self):
        with tempfile.TemporaryDirectory() as tmp:
            terms = Path(tmp) / "terms.txt"
            terms.write_text("employer\t(?i)\\bvermillon\\b\n", encoding="utf-8")
            body_file = Path(tmp) / "pr.md"
            body_file.write_text("Line one\nMentions Vermillon internally\n", encoding="utf-8")
            missing_db = str(Path(tmp) / "absent.db")
            with mock.patch.object(lg, "machine_identity", return_value={"words": [], "substrings": []}):
                code, out, err = self._run_main(["text", "--db", missing_db, "--terms", str(terms), str(body_file)])
                self.assertEqual(code, 1)
                self.assertEqual(out, "")
                self.assertIn("line 2 [employer]", err)
                self.assertNotIn("vermillon", err.lower())
                clean_code, _, clean_err = self._run_main(
                    ["text", "--db", missing_db, "--terms", str(terms)], "Safe public summary\n"
                )
                self.assertEqual(clean_code, 0)
                self.assertIn("clean", clean_err)

    def test_missing_file_returns_usage_error(self):
        with tempfile.TemporaryDirectory() as tmp:
            missing = str(Path(tmp) / "does-not-exist.md")
            code, _, err = self._run_main(["text", "--ci", missing])
        self.assertEqual(code, 2)
        self.assertIn("cannot read", err)


class TestCoAuthoredByGuardrails(unittest.TestCase):
    def test_check_commit_blocks_co_authored_by_trailers(self):
        variants = (
            "feat: sample change\n\nCo-Authored-By: Example Author <author@example.test>\n",
            "fix: sample change\n\nco-authored-by: Example Author <author@example.test>\n",
            "chore: sample change\n\n  CO-AUTHORED-BY : Example Author <author@example.test>\n",
        )
        for msg in variants:
            self.assertEqual(
                lg.check_commit("abc1234", [("message", msg)], bl=None),
                [("message", "co-authored-by trailer")],
                msg,
            )

    def test_co_authored_by_ignored_outside_metadata_and_in_prose(self):
        trailer = "Co-Authored-By: Example Author <author@example.test>"
        self.assertEqual(lg.check_line(trailer, bl=None, metadata=False), set())
        prose = "chore: reject Co-Authored-By: trailers in commit messages\n"
        self.assertEqual(lg.check_commit("abc1234", [("message", prose)], bl=None), [])

    def test_versioned_githooks_exist_and_executable(self):
        commit_msg = ROOT / ".githooks" / "commit-msg"
        pre_push = ROOT / ".githooks" / "pre-push"
        for hook in (commit_msg, pre_push):
            self.assertTrue(hook.is_file(), str(hook))
            if os.name != "nt":
                self.assertTrue(os.access(hook, os.X_OK), str(hook))
        self.assertEqual(pre_push.read_text(encoding="utf-8"), lg.HOOK)

    @unittest.skipIf(os.name == "nt", "POSIX shell hook")
    def test_commit_msg_hook_execution(self):
        hook = ROOT / ".githooks" / "commit-msg"
        with tempfile.TemporaryDirectory() as tmp:
            bad = Path(tmp) / "COMMIT_EDITMSG_BAD"
            bad.write_text(
                "chore: test\n\nCo-Authored-By: Example Author <author@example.test>\n",
                encoding="utf-8",
            )
            res_bad = subprocess.run([str(hook), str(bad)], capture_output=True, text=True)
            self.assertNotEqual(res_bad.returncode, 0)
            self.assertIn("Co-Authored-By", res_bad.stderr)

            good = Path(tmp) / "COMMIT_EDITMSG_GOOD"
            good.write_text("chore: clean commit message\n", encoding="utf-8")
            res_good = subprocess.run([str(hook), str(good)], capture_output=True, text=True)
            self.assertEqual(res_good.returncode, 0)


class TestCache(unittest.TestCase):
    """The cache of clean files: a check reads again only what changed since a file was found clean; any doubt is a
    full check."""
    GATE, ALLOW = b"gate source, version one", b"# allowances\n"
    # One value per category, and a clean text that contains it: once the value is listed, the file is refused.
    CASES = (
        ("address", "zq@vergetier-conseil.test", b"write to zq@vergetier-conseil.test\n"),
        ("domain", "vergetier-conseil.test", b"see https://www.vergetier-conseil.test/\n"),
        ("title", "comite de pilotage des tuiles", b"Re: Comite de pilotage des tuiles\n"),
        ("identifier", "0f1e2d3c4b5a69788796", b"id 0f1e2d3c4b5a69788796\n"),
        ("word", "brumaire", b"ssh brumaire\n"),
        ("substring", "agent@brumaire", b"agent@brumaire.lan\n"),
        ("phone", "33600001122", b"joindre le +33 6 00 00 11 22\n"),
    )

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.path = str(Path(self.tmp.name) / "state" / "leak-gate-cache.json")
        self.said = []

    def tearDown(self):
        self.tmp.cleanup()

    def say(self, text):
        self.said.append(text)

    def load(self, bl, gate=GATE, allow=ALLOW):
        return lg.CleanCache.load(self.path, gate, bl.rules_fingerprint(), allow, self.say)

    def run_with(self, bl, blobs, contents, memory, allow=ALLOW):
        def fake_read(root, shas):
            return {s: contents[s] for s in shas}
        with mock.patch.object(lg, "read_blobs", side_effect=fake_read) as reads:
            code = lg.run_checks("/repo", blobs, [], bl, self.say, allow_raw=allow, memory=memory)
        return code, reads

    def known(self, memory, sha="s1", path="docs/a.md"):
        return memory.checked_at(sha, path) is not None

    def test_a_second_check_reads_only_what_is_new(self):
        bl = lg.Blacklist(words_=["brumaire"])
        contents = {"s1": b"first clean text\n", "s2": b"second clean text\n", "s3": b"new clean text\n"}
        code, reads = self.run_with(bl, {"s1": ["docs/a.md"], "s2": ["docs/b.md"]}, contents, self.load(bl))
        self.assertEqual(code, 0)
        self.assertEqual(reads.call_args, mock.call("/repo", {"s1", "s2"}))
        code, reads = self.run_with(bl, {"s1": ["docs/a.md"], "s2": ["docs/b.md"], "s3": ["docs/c.md"]},
                                    contents, self.load(bl))
        self.assertEqual(code, 0)
        self.assertEqual(reads.call_args, mock.call("/repo", {"s3"}))
        self.assertIn("leak gate: 2 of 3 file(s) already found clean, not checked again", self.said)

    def test_a_file_found_clean_is_refused_once_a_value_is_added_in_any_category(self):
        for category, value, content in self.CASES:
            with self.subTest(category):
                if os.path.exists(self.path):
                    os.remove(self.path)
                code, _ = self.run_with(lg.Blacklist(), {"s1": ["docs/a.md"]}, {"s1": content},
                                        self.load(lg.Blacklist()))
                self.assertEqual(code, 0)
                bl = lg.Blacklist.of_values([(category, value)])
                code, reads = self.run_with(bl, {"s1": ["docs/a.md"]}, {"s1": content}, self.load(bl))
                self.assertEqual(code, 1)
                self.assertEqual(reads.call_args, mock.call("/repo", {"s1"}))

    def test_a_push_in_between_does_not_hide_the_addition(self):
        bl0 = lg.Blacklist()
        self.run_with(bl0, {"s1": ["docs/old.md"]}, {"s1": b"ssh brumaire\n"}, self.load(bl0))
        bl1 = lg.Blacklist.of_values([("word", "brumaire")])
        code, _ = self.run_with(bl1, {"s2": ["docs/new.md"]}, {"s2": b"clean text\n"}, self.load(bl1))
        self.assertEqual(code, 0)
        contents = {"s1": b"ssh brumaire\n", "s2": b"clean text\n"}
        code, reads = self.run_with(bl1, {"s1": ["docs/old.md"], "s2": ["docs/new.md"]}, contents, self.load(bl1))
        self.assertEqual(code, 1)
        self.assertEqual(reads.call_args, mock.call("/repo", {"s1"}))

    def test_a_removed_value_is_not_read_again_and_a_returned_one_is(self):
        with_value = lg.Blacklist.of_values([("word", "brumaire")])
        self.run_with(with_value, {"s1": ["docs/a.md"]}, {"s1": b"clean text\n"}, self.load(with_value))
        without = lg.Blacklist()
        code, reads = self.run_with(without, {"s1": ["docs/a.md"]}, {"s1": b"clean text\n"}, self.load(without))
        self.assertEqual(code, 0)
        reads.assert_not_called()
        code, reads = self.run_with(with_value, {"s1": ["docs/a.md"]}, {"s1": b"clean text\n"},
                                    self.load(with_value))
        self.assertEqual(code, 0)
        self.assertEqual(reads.call_args, mock.call("/repo", {"s1"}))

    def test_a_change_of_rules_allowances_or_gate_checks_everything(self):
        base = lg.Blacklist(words_=["brumaire"])
        self.run_with(base, {"s1": ["docs/a.md"]}, {"s1": b"clean text\n"}, self.load(base))
        self.assertTrue(self.known(self.load(base)))
        with_terms = lg.Blacklist(words_=["brumaire"], terms=lg.read_terms("x\t\\bautre\\b\n"))
        self.assertFalse(self.known(self.load(with_terms)))                                   # an owner term
        ticketed = lg.Blacklist(words_=["brumaire"], ticket_keys={"TUILE"})
        self.assertFalse(self.known(self.load(ticketed)))                                     # a ticket pattern
        self.assertFalse(self.known(self.load(base, allow=self.ALLOW + b"x")))                # an allowance
        self.assertFalse(self.known(self.load(base, allow=None)))                             # no allow file
        self.assertFalse(self.known(self.load(base, gate=self.GATE + b"!")))                  # the gate itself

    def test_a_missing_damaged_or_partial_cache_checks_everything(self):
        bl = lg.Blacklist(words_=["brumaire"])
        self.run_with(bl, {"s1": ["docs/a.md"]}, {"s1": b"clean text\n"}, self.load(bl))
        text = Path(self.path).read_text(encoding="utf-8")
        stored = json.loads(text)
        cases = {
            "empty": "",
            "partial": text[: len(text) // 2],
            "not json": "{",
            "not an object": "[]",
            "other version": text.replace('"version": 2', '"version": 3'),
            "values removed, check kept": json.dumps(dict(stored, values={})),
            "generation lowered, check kept": json.dumps(dict(stored, gen=0)),
            "entry added, check kept": json.dumps(dict(stored, entries={**stored["entries"], "0" * 64: 1})),
        }
        for name, body in cases.items():
            with self.subTest(name):
                Path(self.path).write_text(body, encoding="utf-8")
                self.assertFalse(self.known(self.load(bl)))
        os.remove(self.path)
        self.assertFalse(self.known(self.load(bl)))

    def test_a_finding_is_never_recorded_and_the_file_holds_no_path_or_value(self):
        bl = lg.Blacklist(words_=["brumaire"])
        contents = {"s1": b"sent to Brumaire\n", "s2": b"clean text\n"}
        code, _ = self.run_with(bl, {"s1": ["docs/brumaire.md"], "s2": ["docs/clean.md"]}, contents, self.load(bl))
        self.assertEqual(code, 1)
        memory = self.load(bl)
        self.assertFalse(self.known(memory, "s1", "docs/brumaire.md"))
        self.assertTrue(self.known(memory, "s2", "docs/clean.md"))
        text = Path(self.path).read_text(encoding="utf-8").lower()
        for leaked in ("brumaire", "docs", "clean.md", "sent to"):
            self.assertNotIn(leaked, text)

    def test_the_rules_are_digested_and_the_values_are_not(self):
        self.assertEqual(lg.Blacklist().rules_fingerprint(), lg.Blacklist(words_=["autre"]).rules_fingerprint())
        self.assertNotEqual(lg.Blacklist().rules_fingerprint(), lg.Blacklist(ticket_keys={"TUILE"}).rules_fingerprint())
        with_term = lg.Blacklist(terms=lg.read_terms("x\t\\bautre\\b\n"))
        self.assertNotEqual(lg.Blacklist().rules_fingerprint(), with_term.rules_fingerprint())

    def test_a_domain_added_alone_is_not_derived_from_an_address(self):
        bl = lg.Blacklist.of_values([("domain", "vergetier-conseil.test")])
        self.assertEqual(lg.check_line("https://www.vergetier-conseil.test/", bl), {"mail domain"})
        self.assertEqual(lg.check_line("souspref-vergetier-conseil.test", bl), set())

    def test_a_cache_inside_the_repository_is_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = os.path.join(tmp, "repo")
            self.assertTrue(lg.inside(os.path.join(repo, "cache.json"), repo))
            self.assertFalse(lg.inside(os.path.join(tmp, "cache.json"), repo))
            self.assertFalse(lg.inside(os.path.join(repo, "..", "cache.json"), repo))

    def test_ci_and_no_cache_never_use_the_cache(self):
        seen = []

        def fake_checks(*args, **kwargs):
            seen.append(kwargs.get("memory"))
            return 0

        with tempfile.TemporaryDirectory() as tmp:
            repo = os.path.join(tmp, "repo")
            os.makedirs(repo)
            cache = os.path.join(tmp, "state", "cache.json")
            fake_git = subprocess.CompletedProcess([], 0, stdout=repo + "\n", stderr="")
            with mock.patch.object(lg.subprocess, "run", return_value=fake_git), \
                    mock.patch.object(lg, "tree_blobs", return_value={}), \
                    mock.patch.object(lg, "build_blacklist", return_value=liste()), \
                    mock.patch.object(lg, "run_checks", side_effect=fake_checks), \
                    contextlib.redirect_stderr(io.StringIO()):
                self.assertEqual(lg.main(["check", "--ci"]), 0)
                self.assertEqual(lg.main(["check", "--cache", cache, "--no-cache"]), 0)
                self.assertEqual(lg.main(["check", "--cache", cache]), 0)
        self.assertEqual(seen[:2], [None, None])
        self.assertIsInstance(seen[2], lg.CleanCache)


if __name__ == "__main__":
    unittest.main()
