"""The public catalogue of error codes (`assistant/erreurs.py`) against the source code, and the code -> exit mapping.

The source is read, never run: every place that emits an error code (a refusal, a usage or external error, a refusal
dict, a class default) is found in the syntax tree. No code is emitted outside the catalogue; every code of the
catalogue is emitted somewhere; a code is never built by concatenation (only the `code:subcode` form). Pure: files,
the catalogue and a few exception objects; no database, no network.
"""
import ast
import json
import re
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from assistant import cli, erreurs
from assistant.connecteurs import base
from assistant.connecteurs.gmail import api as gmail_api, auth as gmail_auth
from assistant.connecteurs.imap import auth as imap_auth
from assistant.connecteurs.m365 import auth as m365_auth, graph
from assistant.noyau import agenda

RACINE = Path(__file__).resolve().parent.parent
SOURCES = sorted(list((RACINE / "assistant").rglob("*.py")) + list((RACINE / "visum").rglob("*.py")))

# Calls whose first positional argument is a code.
APPELS_CODE = {"Refus", "_refus", "refus", "bloc_erreur"}
# Calls whose `code=` keyword is a catalogue code (for the connector errors, `code=` is the vendor's code).
APPELS_CODE_KW = {"ErreurUsage", "ErreurExterne"}
# Module tables of codes (values, or the first item of a tuple value).
TABLES = re.compile(r"REFUS|INTROUVABLE")
# Exit code of each family, as decided: 0, 2, 3, 4 keep their meaning; 5 to 8 are new.
SORTIES = {"usage": 2, "refus": 3, "externe": 4, "introuvable": 5, "conflit": 6, "auth": 7, "limite": 8}


class _Lecteur:
    """Codes emitted by the source: {code: [file:line]}, and the codes built dynamically (forbidden)."""

    def __init__(self, fichiers):
        self.emis, self.dynamiques = {}, []
        self.constantes = {}
        arbres = [(f, ast.parse(f.read_text(encoding="utf-8"))) for f in fichiers]
        for _, arbre in arbres:
            for n in arbre.body:
                if isinstance(n, ast.Assign) and len(n.targets) == 1 and isinstance(n.targets[0], ast.Name) \
                        and n.targets[0].id.isupper() and isinstance(n.value, ast.Constant) \
                        and isinstance(n.value.value, str):
                    self.constantes[n.targets[0].id] = n.value.value
        for f, arbre in arbres:
            self._lire(f.relative_to(RACINE).as_posix(), arbre)

    def _noter(self, code, ou):
        self.emis.setdefault(code, []).append(ou)

    def _valeur(self, n, ou):
        """Codes carried by an expression: constants, both branches of `a if c else b`, a literal table `.get()`,
        a module constant; `"x:" + sub` is the code `x` with a subcode. Other concatenations are reported."""
        if isinstance(n, ast.Constant) and isinstance(n.value, str):
            self._noter(n.value, ou)
        elif isinstance(n, ast.IfExp):
            self._valeur(n.body, ou)
            self._valeur(n.orelse, ou)
        elif isinstance(n, (ast.Name, ast.Attribute)):
            nom = n.id if isinstance(n, ast.Name) else n.attr
            if nom in self.constantes:
                self._noter(self.constantes[nom], ou)
        elif isinstance(n, ast.Call) and isinstance(n.func, ast.Attribute) and n.func.attr == "get" \
                and isinstance(n.func.value, ast.Dict):
            for v in n.func.value.values:
                self._valeur(v, ou)
            for a in n.args[1:]:
                self._valeur(a, ou)
        elif isinstance(n, ast.BinOp) and isinstance(n.op, ast.Add):
            gauche = n.left
            if isinstance(gauche, ast.Constant) and isinstance(gauche.value, str) \
                    and gauche.value.endswith(erreurs.SEPARATEUR_SOUS_CODE):
                self._noter(gauche.value[:-1], ou)
            else:
                self.dynamiques.append("%s %s" % (ou, ast.unparse(n)[:80]))
        elif isinstance(n, ast.JoinedStr):
            self.dynamiques.append("%s %s" % (ou, ast.unparse(n)[:80]))

    def _lire(self, rel, arbre):
        for n in ast.walk(arbre):
            ou = "%s:%d" % (rel, getattr(n, "lineno", 0))
            if isinstance(n, ast.Call):
                f = n.func
                nom = f.id if isinstance(f, ast.Name) else (f.attr if isinstance(f, ast.Attribute) else None)
                if nom in APPELS_CODE and n.args:
                    self._valeur(n.args[0], ou)
                for k in n.keywords:
                    if k.arg == "code_erreur" or (k.arg == "code" and nom in APPELS_CODE_KW):
                        self._valeur(k.value, ou)
            elif isinstance(n, ast.Dict):
                cles = {k.value: v for k, v in zip(n.keys, n.values) if isinstance(k, ast.Constant)}
                if "code" in cles and ({"raison", "regle"} & set(cles)):
                    self._valeur(cles["code"], ou)
            elif isinstance(n, ast.ClassDef):
                for s in n.body:
                    if isinstance(s, ast.Assign) and any(isinstance(t, ast.Name) and t.id == "code_defaut"
                                                         for t in s.targets):
                        self._valeur(s.value, ou)
                    if isinstance(s, ast.FunctionDef) and s.name == "code_erreur":
                        for r in ast.walk(s):
                            if isinstance(r, ast.Return) and r.value is not None:
                                self._valeur(r.value, ou)
            elif isinstance(n, ast.Assign) and len(n.targets) == 1 and isinstance(n.targets[0], ast.Name):
                cible = n.targets[0].id
                if TABLES.search(cible) and isinstance(n.value, ast.Dict):
                    for v in n.value.values:
                        self._valeur(v.elts[0] if isinstance(v, ast.Tuple) else v, ou)


class TestCatalogueSource(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.lecteur = _Lecteur(SOURCES)

    def test_reader_is_not_blind(self):
        e = self.lecteur.emis
        for code, ou in (("discussion_a_bouge", "services_preflight.py"),        # module constant, attribute
                         ("preflight_alerte_bloquante", "services_preflight.py"),  # `code:subcode`
                         ("agenda_decision_contraire", "noyau/agenda.py"),        # table of codes
                         ("preflight_expire", "services_preflight.py"),           # literal table `.get()`
                         ("auteur_faux", "paroles.py"),                           # tuple table
                         ("message_introuvable", "services_memoire.py"),          # code= keyword, table
                         ("auth_requise", "connecteurs/m365/auth.py"),            # class default
                         ("limite_debit", "erreurs.py"),                          # property return
                         ("membre_inattendu", "noyau/regles.py")):                # helper `_refus`
            self.assertTrue(any(ou in x for x in e.get(code, [])), (code, ou, e.get(code)))
        lecteur = _Lecteur.__new__(_Lecteur)
        lecteur.emis, lecteur.dynamiques, lecteur.constantes = {}, [], {}
        lecteur._lire("x.py", ast.parse('raise Refus("pre_" + etat, "r")\nraise Refus(f"a{b}", "r")\n'))
        self.assertEqual(len(lecteur.dynamiques), 2)

    def test_no_code_emitted_outside_the_catalogue(self):
        hors = {c: ou[:3] for c, ou in self.lecteur.emis.items() if c not in erreurs.PAR_INTERNE}
        self.assertEqual(hors, {}, "add these codes to erreurs.CATALOGUE (or emit a catalogued one)")

    def test_no_code_built_by_concatenation(self):
        self.assertEqual(self.lecteur.dynamiques, [], "write the code in full, or use the `code:subcode` form")

    def test_every_catalogued_code_is_emitted(self):
        jamais = sorted(c.interne for c in erreurs.CATALOGUE if c.interne not in self.lecteur.emis)
        self.assertEqual(jamais, [], "remove these codes from the catalogue, or emit them")

    def test_every_blocking_calendar_alert_has_its_refusal_code(self):
        arbre = ast.parse((RACINE / "assistant" / "noyau" / "agenda.py").read_text(encoding="utf-8"))
        bloquantes = {n.args[0].value for n in ast.walk(arbre)
                      if isinstance(n, ast.Call) and isinstance(n.func, ast.Name) and n.func.id == "a"
                      and len(n.args) >= 2 and isinstance(n.args[1], ast.Constant) and n.args[1].value == "bloquant"}
        self.assertTrue(bloquantes)
        self.assertEqual(bloquantes, set(agenda.REFUS_ALERTE))


class TestCatalogue(unittest.TestCase):
    def test_families_and_exit_codes(self):
        self.assertEqual({k: f.sortie for k, f in erreurs.FAMILLES.items()}, SORTIES)
        self.assertEqual(len({f.public for f in erreurs.FAMILLES.values()}), len(erreurs.FAMILLES))
        for c in erreurs.CATALOGUE:
            self.assertIn(c.famille, erreurs.FAMILLES, c)
            self.assertEqual(erreurs.sortie(c.interne), SORTIES[c.famille], c)
            self.assertTrue(c.message.strip(), c)

    def test_decided_exit_codes(self):
        attendus = {"usage": 2, "config_invalide": 2, "reference_ambigue": 2, "mode_jamais": 3,
                    "preflight_absent": 3, "parole_absente": 3, "preflight_deja_utilise": 3, "externe": 4,
                    "ecriture_incertaine": 4, "pont_echec": 4, "introuvable": 5, "message_introuvable": 5,
                    "personne_introuvable": 5, "preflight_introuvable": 5, "discussion_a_bouge": 6,
                    "preflight_expire": 6, "etat_conflit": 6, "auth_requise": 7, "limite_debit": 8}
        self.assertEqual({c: erreurs.sortie(c) for c in attendus}, attendus)
        self.assertEqual(erreurs.sortie("preflight_alerte_bloquante:mode_jamais"), 3)
        self.assertEqual(erreurs.sortie("not_in_catalogue"), 2)
        for c in erreurs.CATALOGUE:
            if c.interne.endswith("_introuvable"):
                self.assertEqual(c.famille, "introuvable", c)

    def test_codes_are_unique_and_match_the_names_table(self):
        internes = [c.interne for c in erreurs.CATALOGUE]
        publics = [c.public for c in erreurs.CATALOGUE]
        self.assertEqual(len(set(internes)), len(internes))
        self.assertEqual(len(set(publics)), len(publics))
        valeurs = json.loads((RACINE / "assistant" / "locales" / "names.json").read_text(encoding="utf-8"))["values"]
        for c in erreurs.CATALOGUE:
            # `refusal.code` is translated by the names table: it must give the catalogue's public code…
            self.assertEqual(valeurs.get(c.interne, c.interne), c.public, c)
            # …and the public code must come out of the translation unchanged.
            self.assertEqual(valeurs.get(c.public, c.public), c.public, c)
            self.assertRegex(c.public, r"^[a-z][a-z0-9_]*$")

    def test_published_codes_are_never_renamed(self):
        """Codes already emitted before the catalogue (0.3.2) keep their public name."""
        anciens = {"usage", "external", "proposal_missing", "preflight_missing", "approval_outside_thread",
                   "discussion_a_bouge", "qualification_required", "preflight_expired", "mode_never",
                   "preflight_blocking_alert", "unexpected_member", "send_uncertain", "nature_differente"}
        self.assertEqual(anciens - set(erreurs.PAR_PUBLIC), set())


class TestSharedCatalogueFile(unittest.TestCase):
    """`assistant/locales/errors.json`: the one source of the catalogue. The Python implementation reads it as data
    (`erreurs.charger_catalogue`) and the Go one embeds it (`embed.go`), so its schema is checked on the file itself."""

    PUBLIC_EXITS = {"usage": 2, "guardrail": 3, "external": 4, "not_found": 5, "conflict": 6, "auth": 7, "rate_limit": 8}
    FAMILY_FIELDS = {"name", "internal", "exit", "meaning"}
    CODE_FIELDS = {"internal", "code", "family", "message", "fix"}
    # Published before the catalogue, under the name that stayed their public one: a calling script relies on it.
    HISTORICAL = ("discussion_a_bouge", "message_sans_id_graph", "reaction_incertaine", "agenda_evenement_annule",
                  "agenda_titulaire_organisateur", "agenda_evenement_bloc", "agenda_pas_un_bloc",
                  "agenda_decision_contraire", "nature_differente", "sans_pont")
    # A remedy shared by several codes, written in full in each of them: the file holds text, never a reference.
    SHARED_FIXES = ("open a new pre-flight: `visum preflight open`, then `visum preflight confirm PF-N`",
                    "ask the owner for an approval, then pass `--approval \"notes <id>\"`",
                    "check at the source, then settle it: `visum delivery uncertain`, `visum delivery resolve`")

    @classmethod
    def setUpClass(cls):
        cls.path = RACINE / "assistant" / "locales" / "errors.json"
        cls.doc = json.loads(cls.path.read_text(encoding="utf-8"))

    def test_schema(self):
        self.assertEqual(set(self.doc), {"schema_version", "families", "codes"})
        self.assertIs(type(self.doc["schema_version"]), int)
        self.assertEqual(self.doc["schema_version"], erreurs.SCHEMA_CATALOGUE)
        families, codes = self.doc["families"], self.doc["codes"]
        self.assertIsInstance(families, list)
        self.assertIsInstance(codes, list)
        self.assertTrue(families and codes)
        for family in families:
            self.assertEqual(set(family), self.FAMILY_FIELDS, family)
            self.assertIs(type(family["exit"]), int, family)       # `2.0` or `true` would print the same
            for field in ("name", "internal", "meaning"):
                self.assertIs(type(family[field]), str, family)
            self.assertTrue(family["meaning"].strip(), family)
        for code in codes:
            self.assertEqual(set(code), self.CODE_FIELDS, code)
            self.assertEqual({type(value) for value in code.values()}, {str}, code)   # `fix`: "" when absent, never null
            self.assertTrue(code["message"].strip(), code)

    def test_families_are_the_decided_exits(self):
        families = self.doc["families"]
        self.assertEqual(len(families), len(SORTIES))
        self.assertEqual(len({f["name"] for f in families}), len(families))
        self.assertEqual(len({f["internal"] for f in families}), len(families))
        self.assertEqual({f["name"]: f["exit"] for f in families}, self.PUBLIC_EXITS)
        self.assertEqual({f["internal"]: f["exit"] for f in families}, SORTIES)

    def test_codes_are_well_formed_and_unique(self):
        codes = self.doc["codes"]
        internals = [c["internal"] for c in codes]
        publics = [c["code"] for c in codes]
        self.assertEqual(len(set(internals)), len(internals))
        self.assertEqual(len(set(publics)), len(publics))
        self.assertEqual({c["family"] for c in codes}, {f["name"] for f in self.doc["families"]})   # every family has codes
        for c in codes:                                   # lower-case words: no name can hold the `:` of a subcode
            self.assertRegex(c["internal"], r"^[a-z][a-z0-9_]*$", c)
            self.assertRegex(c["code"], r"^[a-z][a-z0-9_]*$", c)

    def test_the_module_reads_this_file(self):
        self.assertEqual(erreurs.CHEMIN_CATALOGUE, self.path)
        self.assertEqual(erreurs.charger_catalogue(), (erreurs.FAMILLES, erreurs.CATALOGUE))
        families, codes = self.doc["families"], self.doc["codes"]
        self.assertEqual({f["internal"]: (f["name"], f["exit"], f["meaning"]) for f in families},
                         {key: (f.public, f.sortie, f.sens) for key, f in erreurs.FAMILLES.items()})
        self.assertEqual([(c["internal"], c["code"], c["family"], c["message"], c["fix"]) for c in codes],
                         [(c.interne, c.public, erreurs.FAMILLES[c.famille].public, c.message, c.fix)
                          for c in erreurs.CATALOGUE])
        self.assertEqual(list(erreurs.PAR_INTERNE), [c["internal"] for c in codes])
        self.assertEqual(list(erreurs.PAR_PUBLIC), [c["code"] for c in codes])

    def test_historical_codes_keep_the_public_name(self):
        publics = {c["internal"]: c["code"] for c in self.doc["codes"]}
        self.assertEqual({name: publics[name] for name in self.HISTORICAL}, {name: name for name in self.HISTORICAL})

    def test_shared_fixes_are_written_in_full(self):
        fixes = [c["fix"] for c in self.doc["codes"]]
        for shared in self.SHARED_FIXES:
            self.assertGreaterEqual(sum(1 for fix in fixes if fix.endswith(shared)), 3, shared)
        self.assertIn("ask the owner, then pass `--approval \"<where and when they agreed>\"`; with `[approval] verify`, "
                      "a reference Visum can verify (`notes <id>`)", fixes)

    def test_the_file_is_refused_when_its_schema_changes(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "errors.json"
            for version in (2, None):
                path.write_text(json.dumps(dict(self.doc, schema_version=version)), encoding="utf-8")
                with self.assertRaises(ValueError):
                    erreurs.charger_catalogue(path)


class TestEnveloppe(unittest.TestCase):
    def test_error_block(self):
        b = erreurs.bloc_erreur("preflight_alerte_bloquante:mode_jamais", "blocking alert")
        self.assertEqual((b["code"], b["subcode"], b["exit"], b["family"], b["reason"]),
                         ("preflight_blocking_alert", "mode_jamais", 3, "guardrail", "blocking alert"))
        self.assertEqual(set(b), {"code", "subcode", "exit", "family", "message", "reason", "fix"})
        b = erreurs.bloc_erreur("limite_debit", "HTTP 429", retry_after=12.0)
        self.assertEqual((b["code"], b["exit"], b["retry_after"]), ("rate_limited", 8, 12.0))
        self.assertNotIn("retry_after", erreurs.bloc_erreur("externe", "x"))
        self.assertIsNone(erreurs.bloc_erreur("canal_non_gere", "x")["fix"])

    def test_refusal_exit_comes_from_the_first_refusal(self):
        r = erreurs.Refus("preflight_expire", "expired", "pre-flight", refus=[
            {"code": "preflight_expire", "raison": "expired", "regle": "pre-flight"},
            {"code": "mode_jamais", "raison": "never", "regle": "matrix"}])
        sortie, bloc, code = cli.echec("send", r, "2026-12-07T10:00:00+00:00")
        self.assertEqual((code, bloc["code"], bloc["exit"]), (6, "preflight_expired", 6))
        self.assertEqual(len(sortie["refus_tous"]), 2)           # the refusals are all kept

    def test_usage_and_external_exits(self):
        cas = [(erreurs.ErreurUsage("x"), "usage", 2),
               (erreurs.ErreurUsage("x", code="preflight_introuvable"), "preflight_not_found", 5),
               (erreurs.ErreurUsage("x", code="etat_conflit"), "state_conflict", 6),
               (erreurs.ErreurExterne("x"), "external", 4),
               (erreurs.ErreurExterne("x", code="pont_echec"), "bridge_failed", 4),
               (base.ErreurConnecteur("x", statut=500), "external", 4),
               (base.ErreurConnecteur("x", statut=401), "auth_required", 7),
               (base.ErreurConnecteur("x", statut=429, retry_after=3.0), "rate_limited", 8),
               (base.ErreurEnvoiIncertain("x", statut=503), "write_uncertain", 4),
               (m365_auth.ErreurAuth("x"), "auth_required", 7),
               (gmail_auth.ErreurAuth("x"), "auth_required", 7),
               (imap_auth.ErreurAuth("x"), "auth_required", 7),
               (m365_auth.ErreurAuth("network", code_erreur="externe"), "external", 4),
               (graph.ErreurGraph("x", statut=404, code="ErrorItemNotFound"), "external", 4)]
        for exc, public, sortie in cas:
            _, bloc, code = cli.echec("c", exc, None)
            self.assertEqual((bloc["code"], code, bloc["exit"]), (public, sortie, sortie), exc)
        self.assertEqual(cli.echec("c", base.ErreurConnecteur("x", statut=429, retry_after=3.0), None)[1]["retry_after"],
                         3.0)

    def test_json_envelope_carries_the_error_block(self):
        import contextlib
        import io
        sortie, bloc, _ = cli.echec("preflight voir", erreurs.ErreurUsage("pre-flight PF-9 not found",
                                                                         code="preflight_introuvable"), None)
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            cli.ecrire_sortie(sortie, True, bloc)
        rendu = json.loads(buf.getvalue())
        self.assertEqual(rendu["command"], "preflight show")
        self.assertEqual({k: rendu["error"][k] for k in ("code", "exit", "message", "fix", "reason")},
                         {"code": "preflight_not_found", "exit": 5, "message": "No such pre-flight.",
                          "fix": "`visum preflight list`", "reason": "pre-flight PF-9 not found"})


class TestLimiteDeDebit(unittest.TestCase):
    """A 429 the connector does not retry becomes `rate_limited` with the `Retry-After` the service gave."""

    def test_graph_read(self):
        def ouvrir(m, url, entetes, corps):
            return 429, {"Retry-After": "30"}, b'{"error": {"code": "TooManyRequests"}}'
        with mock.patch.object(graph.auth, "jeton_acces", return_value="j"):
            with self.assertRaises(graph.ErreurGraph) as ctx:
                graph.obtenir("/me/chats", ouvrir=ouvrir, dormir=lambda s: None)
        self.assertEqual((ctx.exception.code_erreur, ctx.exception.retry_after), ("limite_debit", 30.0))
        self.assertEqual(erreurs.sortie(ctx.exception.code_erreur), 8)

    def test_gmail_read(self):
        def ouvrir(m, url, entetes, corps):
            return 429, {"Retry-After": "40"}, b"{}"
        with mock.patch.object(gmail_api.auth, "jeton_acces", return_value="j"), \
                mock.patch.object(gmail_api, "_ouvrir", ouvrir):
            with self.assertRaises(gmail_api.ErreurGmail) as ctx:
                gmail_api.appeler("GET", "/x", dormir=lambda s: None)
        self.assertEqual((ctx.exception.code_erreur, ctx.exception.retry_after), ("limite_debit", 40.0))


class TestSansAlias(unittest.TestCase):
    """docs/adr/0001: one public code per meaning, no compatibility alias for an error code (pre-1.0 rule)."""

    @classmethod
    def setUpClass(cls):
        cls.valeurs = json.loads((RACINE / "assistant" / "locales" / "names.json").read_text(encoding="utf-8"))["values"]
        cls.internes = {c.interne for c in erreurs.CATALOGUE}
        cls.publics = {c.public for c in erreurs.CATALOGUE}

    def test_names_table_has_no_second_name_for_a_public_code(self):
        """A `values` entry that gives a public code from a name the catalogue does not know is an alias."""
        alias = sorted(k for k, v in self.valeurs.items() if v in self.publics and k not in self.internes)
        self.assertEqual(alias, [], "remove these entries: the old name must stop working")

    def test_a_public_code_is_not_the_internal_name_of_another(self):
        """`a` renamed to `b` while `b` is also the internal code of another entry would make two codes answer to one."""
        croises = sorted(c.public for c in erreurs.CATALOGUE
                         if c.public != c.interne and c.public in self.internes)
        self.assertEqual(croises, [])

    def test_catalogue_never_mentions_an_old_name(self):
        for c in erreurs.CATALOGUE:
            for champ in (c.message, c.fix):
                self.assertNotRegex(champ, r"(?i)\b(alias|deprecated|legacy|formerly|renamed)\b", c)

    def test_the_rule_is_written_down(self):
        adr = RACINE / "docs" / "adr" / "0001-pre-1-0-no-compat-aliases.md"
        self.assertTrue(adr.is_file())
        for guide in ("command-contract.md", "release.md"):
            self.assertIn("../docs/adr/0001-pre-1-0-no-compat-aliases.md",
                          (RACINE / "AGENT_GUIDES" / guide).read_text(encoding="utf-8"), guide)


if __name__ == "__main__":
    unittest.main()
