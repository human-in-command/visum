"""English CLI names only: one vocabulary. Every command, option and value has its English name; the French (internal)
names are refused like any unknown name; help shows English only, and no English name is ambiguous within its scope.
Pure: parser only, no database."""
import argparse
import contextlib
import io
import json
import os
import re
import unittest
import unittest.mock
from pathlib import Path

from assistant import cli, i18n

RACINE = Path(__file__).resolve().parent.parent


def _sous_parseurs(parseur):
    for a in parseur._actions:
        if isinstance(a, argparse._SubParsersAction):
            return a
    return None


def _feuilles(parseur, chemin_en=()):
    """(chemin anglais, nom interne, parseur) pour chaque commande."""
    sub = _sous_parseurs(parseur)
    if sub is None:
        yield chemin_en, parseur.get_default("_nom"), parseur
        return
    for nom, sp in sub.choices.items():
        yield from _feuilles(sp, chemin_en + (nom,))


def _refuse(parseur, argv):
    with contextlib.redirect_stderr(io.StringIO()) as err, contextlib.redirect_stdout(io.StringIO()):
        with unittest.TestCase().assertRaises(SystemExit) as cm:
            parseur.parse_args(argv)
    return cm.exception.code, err.getvalue()


class TestNomsAnglais(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls._env = unittest.mock.patch.dict(os.environ, {"VISUM_LANG": "en"})
        cls._env.start()
        i18n.reinitialiser()
        cls.commandes = cli.charger_commandes()
        cls.parseur = cli.construire_parseur(cls.commandes)
        cls.feuilles = list(_feuilles(cls.parseur))

    @classmethod
    def tearDownClass(cls):
        cls._env.stop()
        i18n.reinitialiser()

    def _parse(self, argv):
        with contextlib.redirect_stderr(io.StringIO()):
            ns = vars(self.parseur.parse_args(argv))
        return {k: v for k, v in ns.items() if not k.startswith("_") or k == "_nom"}

    def test_every_command_has_its_english_name_only(self):
        self.assertEqual(sorted(nom for _, nom, _ in self.feuilles), sorted(self.commandes))
        for en, nom, _ in self.feuilles:
            self.assertEqual(list(en), [i18n.nom_en("commands", m) for m in nom.split()])

    def test_french_command_names_are_refused(self):
        n = 0
        for en, nom, _ in self.feuilles:
            fr = nom.split()
            if list(en) == fr:
                continue
            code, err = _refuse(self.parseur, fr)
            self.assertEqual(code, 2, nom)
            self.assertIn("error:", err, nom)
            n += 1
        self.assertGreater(n, 50)

    def test_every_option_has_its_english_name_only(self):
        n = 0
        for en, nom, sp in self.feuilles:
            for spec in self.commandes[nom].get("args", []):
                drapeaux = (spec[0],) if isinstance(spec[0], str) else spec[0]
                if not drapeaux[0].startswith("-"):
                    continue
                noms_en = [i18n.nom_option_en(d, nom) for d in drapeaux]
                action = sp._option_string_actions[noms_en[0]]
                self.assertEqual(action.option_strings, list(dict.fromkeys(noms_en)), (nom, drapeaux))
                for d in drapeaux:
                    if d not in noms_en:
                        self.assertNotIn(d, sp._option_string_actions, (nom, d))
                        n += 1
        self.assertGreater(n, 100)

    def test_french_options_are_refused_even_as_prefixes(self):
        """No abbreviation either: an old name that happens to be the prefix of an English option is refused too."""
        self.assertEqual(_refuse(self.parseur, ["person", "search", "x", "--personne", "1"])[0], 2)
        self.assertEqual(_refuse(self.parseur, ["person", "search", "x", "--limi", "3"])[0], 2)
        self.assertEqual(_refuse(self.parseur, ["state", "--par", "owner"])[0], 2)
        self.assertEqual(_refuse(self.parseur, ["--base", "/tmp/x.db", "state"])[0], 2)
        self.assertEqual(self._parse(["person", "search", "x", "--limit", "3"])["limite"], 3)

    def test_every_value_has_its_english_name_only(self):
        n = 0
        for en, nom, sp in self.feuilles:
            for action in sp._actions:
                if not action.choices or not callable(action.type) or isinstance(action, argparse._SubParsersAction):
                    continue
                for v in action.choices:
                    v_en = i18n.nom_en("values", v)
                    self.assertEqual(action.type(v_en), v, (nom, action.dest, v))
                    if v_en != v:
                        with self.assertRaises(argparse.ArgumentTypeError, msg=(nom, action.dest, v)):
                            action.type(v)
                    n += 1
        self.assertGreater(n, 100)

    def test_text_defaults_of_closed_choices_are_english(self):
        """argparse runs a text default through `type`: it must be the English name (`mandate set` broke on
        `selon_phase` before this was enforced)."""
        n = 0
        for en, nom, sp in self.feuilles:
            for action in sp._actions:
                if action.choices and isinstance(action.default, str) and action.default != argparse.SUPPRESS \
                        and callable(action.type) \
                        and not isinstance(action, argparse._SubParsersAction):
                    self.assertIn(action.type(action.default), action.choices, (nom, action.dest, action.default))
                    n += 1
        self.assertGreater(n, 0)
        self.assertEqual(self._parse(["mandate", "set", "--title", "x"])["supervision"], "selon_phase")

    def test_concrete_english_commands(self):
        cas = [
            (["preflight", "open", "--channel", "3", "--commitment", "yes", "--qualify-later"],
             {"_nom": "preflight ouvrir", "canal": "3", "engagement": "oui", "qualifier_plus_tard": True}),
            (["person", "search", "okafor", "--json"], {"_nom": "personne chercher", "json": True}),
            (["wakeup", "show", "12", "--as", "owner"], {"_nom": "reveil voir", "par": "titulaire"}),
            (["search", "--types", "person,topic", "x"], {"_nom": "recherche", "types": "personne,sujet"}),
            (["note", "list", "--on", "person:27"], {"_nom": "note lister", "sur": "personne:27"}),
            (["collect", "--teams"], {"_nom": "collecter", "teams": True}),
            (["backup"], {"_nom": "sauvegarder"}),
        ]
        for argv, attendu in cas:
            with self.subTest(argv=argv):
                ns = self._parse(argv)
                self.assertEqual({k: ns.get(k) for k in attendu}, attendu)

    def test_concrete_french_commands_are_refused(self):
        for argv in (["preflight", "ouvrir", "--canal", "3"], ["personne", "chercher", "okafor"],
                     ["wakeup", "show", "12", "--as", "titulaire"], ["note", "lister"], ["collecter", "--teams"],
                     ["sauvegarder"], ["preflight", "open", "--channel", "3", "--commitment", "oui"],
                     ["search", "--types", "personne,sujet", "x"], ["note", "list", "--on", "personne:27"]):
            with self.subTest(argv=argv):
                self.assertEqual(_refuse(self.parseur, argv)[0], 2)

    def test_invalid_value_lists_english_choices(self):
        err = io.StringIO()
        with contextlib.redirect_stderr(err), self.assertRaises(SystemExit):
            self.parseur.parse_args(["preflight", "open", "--commitment", "maybe"])
        self.assertIn("yes, no", err.getvalue())

    def test_help_shows_english_names_only(self):
        for en, nom, sp in self.feuilles:
            buf = io.StringIO()
            with contextlib.redirect_stdout(buf):
                sp.print_help()
            aide = buf.getvalue()
            for spec in self.commandes[nom].get("args", []):
                drapeaux = (spec[0],) if isinstance(spec[0], str) else spec[0]
                for d in drapeaux:
                    if d.startswith("-") and i18n.nom_option_en(d, nom) != d:
                        self.assertNotRegex(aide, r"(?<![\w-])%s(?![\w-])" % d, (" ".join(en), d))
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            self.parseur.print_help()
        for en, nom, _ in self.feuilles:
            fr = nom.split()
            if fr[0] != en[0]:
                self.assertNotRegex(buf.getvalue(), r"(?m)^\s+%s\s" % fr[0])

    def test_no_ambiguous_english_name_in_a_scope(self):
        """Siblings of the command tree, options of a command, choices of an option: an English name is never shared,
        nor equal to the French name of another member of the same scope."""
        portees = []
        arbre = {}
        for nom in self.commandes:
            mots = nom.split()
            for i in range(len(mots)):
                arbre.setdefault(tuple(mots[:i]), set()).add(mots[i])
        portees += [("commands", v) for v in arbre.values()]
        for c in self.commandes.values():
            opts = set()
            for spec in c.get("args", []):
                drapeaux = (spec[0],) if isinstance(spec[0], str) else spec[0]
                opts.update(d for d in drapeaux if d.startswith("-"))
                if spec[1].get("choices"):
                    portees.append(("values", {str(v) for v in spec[1]["choices"]}))
            portees.append(("options", opts))
        for cat, noms in portees:
            en = [i18n.nom_en(cat, n) for n in noms]
            self.assertEqual(len(set(en)), len(en), (cat, sorted(noms)))
            for n in noms:
                e = i18n.nom_en(cat, n)
                self.assertFalse(e != n and e in noms, (cat, n, e))

    @unittest.skipUnless((RACINE / "outils" / "generer_noms_en.py").is_file(), "generator not shipped")
    def test_names_tables_are_up_to_date(self):
        import importlib.util
        spec = importlib.util.spec_from_file_location("_gen", RACINE / "outils" / "generer_noms_en.py")
        gen = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(gen)
        publiques, privees = gen.generer()
        dossier = RACINE / "assistant" / "locales"
        self.assertEqual(json.loads((dossier / "names.json").read_text(encoding="utf-8")), publiques)
        self.assertEqual(json.loads((dossier / "names.private.json").read_text(encoding="utf-8")), privees)


class TestOrdreDesMots(unittest.TestCase):
    """English word order: an adjective goes before its noun (`recent_failures`, not `failures_recent`)."""

    ADJECTIFS = ("recent", "active", "open", "consecutive", "local", "closed", "pending", "current", "new", "old",
                 "last", "first", "previous", "next", "valid", "invalid", "unknown", "missing", "uncertain",
                 "partial", "complete", "expired", "unread", "read", "sent", "received", "confirmed", "validated",
                 "manual", "automatic", "internal", "external")
    # Permis : prédicats (`token_is_valid`, `chats_are_complete`, `already_closed`, `to_read`) ; `_local`, le suffixe de
    # fuseau des anciennes clés `_paris` (comme `_utc` : `start_local` = le début, à l'heure locale), seulement là.
    PERMIS = re.compile(r"(?:_is_\w+|_are_\w+|^already_\w+|^merged_into_\w+|^to_\w+|^not_\w+|^agenda_new)$")

    def test_no_english_key_ends_with_a_trailing_adjective(self):
        fautes = []
        for nom in ("names.json", "names.private.json"):
            chemin = RACINE / "assistant" / "locales" / nom
            if not chemin.exists():
                continue
            tables = json.loads(chemin.read_text(encoding="utf-8"))
            for categorie in ("keys", "enum_keys"):
                for fr, en in tables.get(categorie, {}).items():
                    mots = en.split("_")
                    if fr.endswith("_paris") and mots[-1] == "local":
                        continue
                    if tables.get("values", {}).get(fr) == en:
                        continue          # une valeur d'énumération qui sert aussi de clé de table (`non_validee`)
                    if len(mots) >= 2 and mots[-1] in self.ADJECTIFS and not self.PERMIS.search(en):
                        fautes.append("%s %s -> %s" % (categorie, fr, en))
        self.maxDiff = None
        self.assertEqual(sorted(fautes), [])


class TestErreursAffichees(unittest.TestCase):
    def setUp(self):
        self._env = unittest.mock.patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"})
        self._env.start()
        i18n.reinitialiser()

    def tearDown(self):
        self._env.stop()
        i18n.reinitialiser()

    def _erreur(self, argv):
        err = io.StringIO()
        with contextlib.redirect_stderr(err), contextlib.redirect_stdout(io.StringIO()), self.assertRaises(SystemExit):
            cli.construire_parseur(cli.charger_commandes()).parse_args(argv)
        return err.getvalue()

    def test_unknown_command_lists_english_names(self):
        texte = self._erreur(["a-traite"])
        self.assertIn("to-handle", texte)
        for alias in ("'a-traiter'", " a-traiter,", "accueil", "personne", "envoyer"):
            self.assertNotIn(alias, texte)

    def test_unknown_verb_lists_english_names(self):
        texte = self._erreur(["person", "xx"])
        self.assertIn("search", texte)
        self.assertNotIn("chercher", texte)

    def test_old_french_name_gives_the_normal_unknown_command_error(self):
        texte = self._erreur(["personne", "chercher", "x"])  # old-name
        self.assertIn("error:", texte)
        self.assertIn("person", texte)
        self.assertNotIn("renamed", texte)

    def test_text_error_line_is_english(self):
        err = io.StringIO()
        with contextlib.redirect_stderr(err), contextlib.redirect_stdout(io.StringIO()):
            cli.ecrire_sortie({"ok": False, "commande": "message voir",
                               "erreur": {"code": "usage", "raison": "message #42 not found"}}, False)
        self.assertEqual(err.getvalue(), "error: message #42 not found\n")

    def test_text_refusal_line_has_no_space_before_colon(self):
        err = io.StringIO()
        with contextlib.redirect_stderr(err), contextlib.redirect_stdout(io.StringIO()):
            cli.ecrire_sortie({"ok": False, "commande": "envoyer",
                               "refus_tous": [{"code": "proposition_absente", "raison": "no proposal"}]}, False)
        self.assertEqual(err.getvalue(), "proposal_missing: no proposal\n")


class TestMotsADeuxSens(unittest.TestCase):
    """« dossier » : un répertoire du disque (`backup --dir`) n'est pas un dossier d'affaire (`--case`)."""

    def setUp(self):
        self.parseur = cli.construire_parseur(cli.charger_commandes())

    def test_backup_directory_is_dir(self):
        ns = self.parseur.parse_args(["backup", "--dir", "/tmp/x"])
        self.assertEqual(ns.dossier, "/tmp/x")
        for argv in (["backup", "--dossier", "/tmp/x"], ["sauvegarder", "--dir", "/tmp/x"]):
            with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                self.parseur.parse_args(argv)
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
            self.parseur.parse_args(["backup", "--case", "/tmp/x"])

    def test_business_case_stays_case(self):
        self.assertEqual(self.parseur.parse_args(["log", "add", "texte", "--case", "7"]).dossier, "7")

    def test_output_keys_keep_the_two_meanings_apart(self):
        cles = i18n.noms("keys")
        self.assertEqual(cles["dossier"], "case")
        self.assertEqual(cles["dossier_identifiants"], "credentials_dir")
        self.assertEqual(cles["dossier_modele"], "model_dir")


if __name__ == "__main__":
    unittest.main()
