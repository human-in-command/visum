"""Output names: English keys and enumeration values, always; no fallback to the internal French names. Pure."""
import ast
import configparser
import contextlib
import io
import json
import os
import unittest
from pathlib import Path
from unittest.mock import patch

from assistant import cli, i18n, sortie

RACINE = Path(__file__).resolve().parent.parent


class TestSortieAnglais(unittest.TestCase):
    def test_no_fallback_to_internal_names(self):
        """`json_keys = fr` and `VISUM_JSON_KEYS` are gone: neither changes the output any more."""
        self.assertFalse(hasattr(sortie, "mode"))
        self.assertFalse(hasattr(sortie, "VAR_ENV"))
        s = {"ok": True, "commande": "etat", "heure_paris": "h", "donnees": {"etat": "envoye"}, "avertissements": []}
        conf = configparser.ConfigParser()
        conf.read_dict({"general": {"json_keys": "fr"}})
        with patch.dict(os.environ, {"VISUM_JSON_KEYS": "fr"}):
            buf = io.StringIO()
            with contextlib.redirect_stdout(buf):
                cli.ecrire_sortie(s, True)
        self.assertEqual(json.loads(buf.getvalue())["data"], {"state": "sent"})

    def test_envelope_ok(self):
        s = {"ok": True, "commande": "preflight ouvrir", "heure_paris": "2026-12-06 10:00",
             "donnees": {"etat": "envoye", "texte": "oui", "personne_id": 3}, "avertissements": ["x"]}
        r = sortie.enveloppe(s)
        self.assertEqual(r["command"], "preflight open")
        self.assertEqual(r["local_time"], "2026-12-06 10:00")
        self.assertEqual(r["data"], {"state": "sent", "text": "oui", "person_id": 3})
        self.assertEqual(r["warnings"], ["x"])

    def test_envelope_refusal_and_error(self):
        r = sortie.enveloppe({"ok": False, "commande": "envoyer", "refus": {"code": "sans_mandat", "raison": "r"},
                              "refus_tous": [{"code": "sans_mandat", "raison": "r"}]})
        self.assertEqual(r["command"], "send")
        self.assertEqual(r["refusals"], [{"code": "no_mandate", "reason": "r"}])
        self.assertEqual(r["refusal"]["code"], "no_mandate")
        e = sortie.enveloppe({"ok": False, "commande": "etat", "erreur": {"code": "externe", "raison": "down"}})
        self.assertEqual(e["error"], {"code": "external", "reason": "down"})

    def test_free_text_never_translated(self):
        for cle in ("texte", "nom", "titre", "slug", "sujet", "raison", "extrait"):
            self.assertNotIn(cle, i18n.noms("enum_keys"), cle)
        r = sortie.traduire({"sujet": "reunion", "texte": "envoye", "nom": "non"})
        self.assertEqual(sorted(r.values()), ["envoye", "non", "reunion"])

    def test_unknown_key_and_value_pass_through(self):
        self.assertEqual(sortie.traduire({"zzz_inconnu": "etat_bizarre"}), {"zzz_inconnu": "etat_bizarre"})
        self.assertEqual(sortie.traduire({"etat": "pas_une_valeur"}), {"state": "pas_une_valeur"})

    def test_collision_keeps_internal_name(self):
        cles = i18n.noms("keys")
        self.assertEqual(cles["validees_telles_quelles"] != cles["valide_tel_quel"], True)
        fausse = {"keys": dict(cles, aaa="same", bbb="same")}
        with patch.object(i18n, "noms", lambda c: fausse.get(c) or {}):
            self.assertEqual(sortie.traduire({"aaa": 1, "bbb": 2}), {"same": 1, "bbb": 2})

    def test_lists_and_nesting(self):
        r = sortie.traduire({"propositions": [{"etat": "propose", "verdict": "a_constater"}]})
        self.assertEqual(r, {"proposals": [{"state": "proposed", "verdict": "to_observe"}]})

    def test_written_output_uses_english_names(self):
        s = {"ok": True, "commande": "etat", "heure_paris": "h", "donnees": {"etat": "envoye"},
             "avertissements": []}
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            cli.ecrire_sortie(s, True)
        sortie_json = json.loads(buf.getvalue())
        self.assertEqual((sortie_json["data"], sortie_json["command"]), ({"state": "sent"}, "state"))
        self.assertNotIn("donnees", sortie_json)
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            cli.ecrire_sortie(s, False)
        self.assertEqual(buf.getvalue().strip(), "state: sent")      # « clé : valeur » en français seulement

    def test_enumeration_values_distinct_in_english(self):
        """Two internal values never print the same English name (the distinction would be lost)."""
        valeurs = i18n.noms("values")
        vus = {}
        for fr, en in valeurs.items():
            if en in vus and fr in valeurs and vus[en] != fr:
                # allowed only for gender/number variants of the same word (`envoye`/`envoyee`)
                self.assertTrue(fr.rstrip("es") == vus[en].rstrip("es"), (en, fr, vus[en]))
            vus.setdefault(en, fr)

    def test_no_two_keys_of_one_literal_dict_collide_in_english(self):
        """In every dict literal of the code, two French keys never give the same English key."""
        cles = i18n.noms("keys")
        trouves = []
        for chemin in sorted((RACINE / "assistant").rglob("*.py")):
            arbre = ast.parse(chemin.read_text(encoding="utf-8"))
            for n in ast.walk(arbre):
                if not isinstance(n, ast.Dict):
                    continue
                noms = [k.value for k in n.keys if isinstance(k, ast.Constant) and isinstance(k.value, str)]
                en = [cles.get(k, k) for k in noms]
                if any(e != k and e in noms for k, e in zip(noms, en)):
                    continue   # table d'alias (français et anglais côte à côte), pas une sortie
                if len(set(en)) != len(set(noms)):
                    trouves.append("%s:%d %s" % (chemin.name, n.lineno, sorted(noms)))
        self.assertEqual(trouves, [])


if __name__ == "__main__":
    unittest.main()
