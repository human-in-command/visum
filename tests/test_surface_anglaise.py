"""English-facing surface of the CLI (audit of v0.3.1): ordering, help, crashes, JSON usage errors, leaked French
names in outputs and in the English catalogue. Pure: no database, no server, no network."""
import contextlib
import io
import json
import re
import unittest
from pathlib import Path
from unittest.mock import patch

from assistant import cli, i18n, paroles, sauvegarde, services_memoire, services_recherche, sortie
from assistant.connecteurs import registre
from assistant.connecteurs.demo import connecteur as demo_connecteur
from assistant.erreurs import ErreurExterne, ErreurUsage
from assistant.noyau import depot, recherche as rch, regles

RACINE = Path(__file__).resolve().parent.parent
_COMMANDES = None


def commandes():
    global _COMMANDES
    if _COMMANDES is None:
        _COMMANDES = cli.charger_commandes()
    return _COMMANDES


class _Langue(unittest.TestCase):
    """Each test starts in English and leaves the language as it found it (the suite shares one i18n state)."""

    def setUp(self):
        i18n.configurer("en")
        self.addCleanup(i18n.reinitialiser)


class TestAide(_Langue):
    def _choix(self, parseur):
        sub = next(a for a in parseur._actions if a.__class__.__name__ == "_SubParsersAction")
        return sub, [a.dest for a in sub._choices_actions]

    def test_objects_and_verbs_sorted_by_english_name(self):
        p = cli.construire_parseur(commandes())
        sub, noms = self._choix(p)
        self.assertEqual(noms, sorted(noms))
        _, verbes = self._choix(sub.choices["case"])
        self.assertEqual(verbes, sorted(verbes))
        self.assertEqual(cli.ordre_affichage(["registre", "agenda", "dossier", "parole"]),
                         ["agenda", "parole", "dossier", "registre"])        # agenda, approval, case, register

    def test_every_object_group_has_help_in_both_languages(self):
        p = cli.construire_parseur(commandes())
        sub, _ = self._choix(p)
        sans_aide = [a.dest for a in sub._choices_actions if not a.help]
        self.assertEqual(sans_aide, [])
        _, _ = self._choix(sub.choices["agenda"])
        bloc = next(a for a in self._choix(sub.choices["agenda"])[0]._choices_actions if a.dest == "block")
        self.assertTrue(bloc.help)
        groupes = {" ".join(n.split()[:i]) for n in commandes() for i in range(1, len(n.split()))}
        for g in groupes:
            for langue in ("en", "fr"):
                self.assertIn("grp." + g, i18n.catalogue(langue), (g, langue))


class TestErreursDeSyntaxe(_Langue):
    def _main(self, argv):
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = cli.main(argv, commandes=commandes())
        return code, out.getvalue(), err.getvalue()

    def test_checkpoint_without_value_uses_current(self):
        """`to-handle --checkpoint` alone: `const` goes through the English converter too (was: invalid value 'courant')."""
        p = cli.construire_parseur(commandes())
        ns = p.parse_args(["to-handle", "--checkpoint"])
        self.assertEqual(ns.point, "courant")
        self.assertEqual(p.parse_args(["to-handle", "--checkpoint", "13h"]).point, "13h")

    def test_json_usage_errors_are_an_envelope(self):
        for argv in (["--json", "case", "shw"], ["case", "show", "--json", "--bogus"], ["--json", "to-handle",
                                                                                        "--checkpoint", "9h"]):
            code, out, err = self._main(argv)
            self.assertEqual(code, 2, argv)
            env = json.loads(out)
            self.assertEqual((env["ok"], env["error"]["code"]), (False, "usage"), argv)
            self.assertTrue(env["error"]["reason"])
            self.assertEqual(err, "", argv)

    def test_json_without_command(self):
        code, out, _ = self._main(["--json"])
        self.assertEqual(code, 2)
        self.assertEqual(json.loads(out)["error"]["code"], "usage")

    def test_plain_usage_errors_unchanged(self):
        code, out, err = self._main(["case", "shw"])
        self.assertEqual(code, 2)
        self.assertEqual(out, "")
        self.assertIn("invalid choice", err)

    def test_json_flag_detection(self):
        self.assertTrue(cli.json_demande(["case", "--json"]))
        self.assertFalse(cli.json_demande(["log", "add", "--", "--json"]))
        self.assertFalse(cli.json_demande(None))


class TestPlantages(_Langue):
    def test_bare_db_file_name_creates_no_folder(self):
        appels = []
        depot.preparer_dossier("fresh.db", makedirs=lambda d, **k: appels.append(d))
        depot.preparer_dossier("x/fresh.db", makedirs=lambda d, **k: appels.append(d))
        self.assertEqual(appels, ["x"])

    def test_backup_folder_impossible_is_a_usage_error(self):
        def refuse(d, **k):
            raise PermissionError(13, "Permission denied")
        with self.assertRaises(ErreurUsage) as e:
            sauvegarde.preparer_dossier("/nonexistent/xx", makedirs=refuse)
        self.assertIn("/nonexistent/xx", str(e.exception))
        self.assertIn("Permission denied", str(e.exception))


class TestLibelles(_Langue):
    def test_not_found_uses_reader_label_not_table_name(self):
        with patch.object(depot, "un", lambda *a, **k: None):
            with self.assertRaises(ErreurUsage) as e:
                services_memoire.trouver(None, "dossier", "999")
            self.assertEqual(str(e.exception), "case #999 not found")
            with self.assertRaises(ErreurUsage) as e:
                services_memoire.trouver(None, "style_titulaire", "abc")
            self.assertTrue(str(e.exception).startswith("style: numeric identifier expected"))
            i18n.configurer("fr")
            with self.assertRaises(ErreurUsage) as e:
                services_memoire.trouver(None, "dossier", "999")
            self.assertEqual(str(e.exception), "dossier #999 introuvable")

    def test_rule_explanation_uses_english_mode_names(self):
        mode = regles.resoudre_mode([], {"canal_id": None, "canal_type": None, "sujet_id": None,
                                         "interlocuteurs": [{"personne_id": 2, "groupes": []}]})
        texte = " ".join(mode["explication"])
        self.assertIn("-> proposal/", texte)
        self.assertNotRegex(texte, r"\b(proposition|marquee)\b")
        self.assertNotRegex(i18n.t("regles.egalite_spec"), r"\b(jamais|proposition|marquee)\b")

    def test_capability_error_does_not_leak_function_names(self):
        class Factice:
            NOM = "factice"
        with self.assertRaises(ErreurExterne) as e:
            registre.capacite("valider_reaction", connecteur=Factice)
        self.assertNotIn("valider_reaction", str(e.exception))
        self.assertIn("reactions", str(e.exception))
        with self.assertRaises(ErreurExterne) as e:
            registre.capacite("une_capacite_inconnue", connecteur=Factice)
        self.assertNotIn("une_capacite_inconnue", str(e.exception))

    def test_demo_connector_validates_reactions_but_never_reacts(self):
        self.assertEqual(demo_connecteur.valider_reaction("like"), "\U0001F44D")
        self.assertEqual(demo_connecteur.valider_reaction("🎉"), "🎉")
        for mauvais in ("", "thumbs", "a🎉"):
            with self.assertRaises(ValueError):
                demo_connecteur.valider_reaction(mauvais)
        with self.assertRaises(Exception):
            demo_connecteur.reagir("chat", "msg", "👍")

    def test_approval_label_and_author_follow_the_reader(self):
        ligne = {"canal_fil": 12, "canal_msg": 45, "source": "bridge", "auteur": "titulaire (notes)"}
        self.assertEqual(paroles.libelle(ligne), "thread 12 msg 45")
        self.assertEqual(paroles.pour_affichage(ligne)["auteur"], "owner (notes chat)")
        i18n.configurer("fr")
        self.assertEqual(paroles.libelle(ligne), "fil 12 msg 45")
        self.assertEqual(paroles.pour_affichage(ligne)["auteur"], "titulaire (notes)")

    def test_text_output_colon(self):
        self.assertEqual(cli.rendre_texte({"etat": "x"}), ["etat: x"])
        i18n.configurer("fr")
        self.assertEqual(cli.rendre_texte({"etat": "x"}), ["etat : x"])


class TestNomsDeSortie(_Langue):
    def test_due_is_not_from(self):
        """`du` (from a date) and `echu` (a review is due) are different words."""
        self.assertEqual(sortie.traduire({"echu": True, "du": "2026-01-01"}), {"due": True, "from": "2026-01-01"})

    def test_computed_and_dynamic_keys(self):
        r = sortie.traduire({"sans_action": 0, "proposees": 1, "envoyees": 0, "decidees": 0, "justes": 0,
                             "a_tort_prudent": 0, "a_tort_audacieux": 0, "a_constater": 0, "justesse": None,
                             "texte_propose": "x", "jamais_presente": 1, "sans_fiche": 0, "style_non_valide": 1,
                             "sans_mandat": 1, "le": "t", "voie": "valide"})
        self.assertEqual(sorted(r), sorted(["no_action", "proposed", "sent", "decided", "right", "wrong_too_cautious",
                                            "wrong_too_bold", "to_observe", "accuracy", "proposed_text",
                                            "never_presented", "no_card", "style_not_validated", "no_mandate", "at",
                                            "path"]))
        self.assertEqual(r["path"], "valid")

    def test_enumeration_values(self):
        r = sortie.traduire({"statuts": ["jamais_presente", "a_qualifier", "sans_mandat"], "style": "aucun",
                             "sens": "de_titulaire", "dernier_de": "titulaire", "tutoiement": "vous",
                             "registre": "formel", "portee": "propre", "attribut": "fonction",
                             "confiance": {"niveau": "moyenne"}, "regle": "parole",
                             "types": ["personne", "sujet", "evenement"]})
        self.assertEqual(r, {"statuses": ["never_presented", "to_qualify", "no_mandate"], "style": "none",
                             "direction": "from_owner", "last_from": "owner", "address_form": "formal_address",
                             "register": "formal", "reach": "own", "attribute": "function",
                             "trust": {"level": "medium"}, "rule": "approval",
                             "types": ["person", "topic", "event"]})
        self.assertEqual(sortie.traduire({"sens": "de_la_personne"}), {"direction": "from_contact"})

    def test_english_fact_attribute_is_accepted(self):
        self.assertEqual(services_memoire.attribut_interne("function"), "fonction")
        self.assertEqual(services_memoire.attribut_interne("hobby"), "hobby")

    def test_style_fields_in_correct_resolve_per_field(self):
        self.assertEqual(cli.convertir_libre("paires", "address_form=formal_address;register=formal"),
                         "tutoiement=vous;registre=formel")


class TestRechercheRepliLexical(unittest.TestCase):
    def test_empty_semantic_rankings_leave_lexical_order(self):
        lex, fiches = [("message", 42), ("message", 7)], [("sujet", 1)]
        fusion = services_recherche.fusion_classements([], [], lex, fiches)
        self.assertEqual([c for c, _ in fusion], [c for c, _ in rch.fusion_rrf([lex, fiches])])
        self.assertEqual({c for c, _ in fusion}, set(lex) | set(fiches))

    def test_semantic_flag(self):
        self.assertEqual(services_recherche.marquer_semantique({"resultats": [1]}, None),
                         {"resultats": [1], "semantique": "disponible"})
        r = services_recherche.marquer_semantique({"resultats": [1]}, "empty index")
        self.assertEqual((r["semantique"], r["raison_semantique"], r["resultats"]), ("indisponible", "empty index", [1]))
        self.assertEqual(sortie.traduire(r)["semantic"], "unavailable")


# French or internal tokens that must not appear in the English catalogue. Exceptions carry their reason.
_FUITES = re.compile(r"\b(jamais|proposition|marquee|reveil|ombre|plafond|chat_1a1|chat_groupe|titulaire_seul|"
                     r"agent_de_projet|ne_pas_traiter|dit_titulaire|fil N msg M|48:notes|Q3|exchanges_person)\b")
_EXCEPTIONS = {
    # config keys and sections keep their French names: the configuration file format is French ("config key" said)
    "arg.apprentissage signaux.limite": "plafond",
}


class TestCatalogueAnglais(unittest.TestCase):
    def test_no_leaked_french_names_in_english_catalogue(self):
        en = json.loads((RACINE / "assistant" / "locales" / "en.json").read_text(encoding="utf-8"))
        fautes = []
        for cle, texte in en.items():
            for m in _FUITES.finditer(re.sub(r"\{[^{}]*\}", "", texte)):     # placeholders are not text
                if _EXCEPTIONS.get(cle) != m.group(0):
                    fautes.append("%s: %s" % (cle, m.group(0)))
        self.assertEqual(fautes, [])

    def test_owner_consent_is_an_approval_not_a_word(self):
        en = json.loads((RACINE / "assistant" / "locales" / "en.json").read_text(encoding="utf-8"))
        self.assertEqual([k for k, v in en.items() if re.search(r"\b(owner'?s?|verified) words?\b", v)], [])

    def test_both_catalogues_have_the_same_keys(self):
        en = json.loads((RACINE / "assistant" / "locales" / "en.json").read_text(encoding="utf-8"))
        fr = json.loads((RACINE / "assistant" / "locales" / "fr.json").read_text(encoding="utf-8"))
        self.assertEqual(set(en) ^ set(fr), set())


if __name__ == "__main__":
    unittest.main()
