"""Pure unit tests for superseding decisions (`decision note --replaces`) and retiring lessons (`lesson retire`).

No database, no network, no files: an in-memory fake `depot` models `decision`, `lecon`, `parole`, and `historique`.
"""
import contextlib
import io
import json
import unittest
from types import SimpleNamespace
from unittest import mock

from assistant import cli, erreurs, services_memoire as mem

NOW = "2026-12-08T10:00:00Z"


class FakeDepot:
    """Minimal in-memory store for `decision`, `lecon`, `parole`, and `historique`."""

    def __init__(self):
        self.decisions = {}
        self.lecons = {}
        self.paroles = {}
        self.historique = []
        self._seq = {"decision": 0, "lecon": 0, "parole": 0, "historique": 0}

    def _next(self, table):
        self._seq[table] += 1
        return self._seq[table]

    @contextlib.contextmanager
    def transaction(self, con):
        yield

    def un(self, con, sql, params=()):
        if "FROM decision WHERE id=?" in sql:
            row = self.decisions.get(int(params[0]))
            return dict(row) if row else None
        if "FROM lecon WHERE id=?" in sql:
            row = self.lecons.get(int(params[0]))
            return dict(row) if row else None
        if "FROM parole WHERE id=?" in sql:
            row = self.paroles.get(int(params[0]))
            return dict(row) if row else None
        return None

    def tous(self, con, sql, params=()):
        if "FROM decision" in sql:
            rows = list(self.decisions.values())
            if "WHERE valide_au IS NULL" in sql:
                rows = [r for r in rows if r.get("valide_au") is None]
            rows.sort(key=lambda r: r["id"], reverse=True)
            return [dict(r) for r in rows]
        if "FROM lecon" in sql:
            rows = list(self.lecons.values())
            if "statut='active'" in sql:
                rows = [r for r in rows if r.get("statut") == "active"]
            rows.sort(key=lambda r: r["id"], reverse=True)
            limite = int(params[-1]) if params else 50
            return [dict(r) for r in (rows if limite < 0 else rows[:limite])]   # LIMIT -1: no limit
        if "FROM historique" in sql:
            ids = {int(x) for x in params}
            return [dict(h) for h in self.historique
                    if h["table_nom"] == "lecon" and h["champ"] == "obsolete" and h["ligne_id"] in ids]
        return []

    def inserer(self, con, table, valeurs, par="code", parole_id=None, tracer=False):
        nid = self._next(table)
        row = dict(valeurs, id=nid)
        if table == "decision":
            row.setdefault("valide_au", None)
            row.setdefault("remplace_id", None)
            self.decisions[nid] = row
        elif table == "lecon":
            row.setdefault("cree_le", NOW)
            row.setdefault("statut", "active")
            row.setdefault("obsolete_le", None)
            self.lecons[nid] = row
        return nid

    def clore(self, con, table, ident, valide_au):
        if table == "decision":
            self.decisions[int(ident)]["valide_au"] = valide_au

    def modifier(self, con, table, ident, valeurs):
        if table == "lecon":
            self.lecons[int(ident)].update(valeurs)

    def historiser(self, con, table, ligne_id, champ, avant, apres, par="code", parole_id=None):
        hid = self._next("historique")
        self.historique.append({
            "id": hid, "table_nom": table, "ligne_id": int(ligne_id),
            "champ": champ, "avant": avant, "apres": apres, "par": par, "parole_id": parole_id,
        })


def _ctx():
    return SimpleNamespace(maintenant=lambda: NOW, par="assistant", conf=None, avertissements=[])


class TestDecisionReplaces(unittest.TestCase):
    def setUp(self):
        self.fake = FakeDepot()
        self.fake.paroles[1] = {"id": 1, "source": "declaree", "fil": 0, "msg_id": 0, "ref": None,
                                "citation": "notes 12", "statut_verif": "non_verifiee", "dite_le": NOW}
        self.fake.decisions[1] = {
            "id": 1, "texte": "Old policy", "categorie": "conduite", "portee_table": None, "portee_id": None,
            "parole_id": 1, "ticket": None, "dite_le": NOW, "valide_du": NOW, "valide_au": None, "remplace_id": None,
        }
        self.fake._seq["decision"] = 1

    def _patch(self):
        return mock.patch.multiple(
            mem,
            depot=self.fake,
            _parole=lambda con, ctx, ref, requise=False: self._fake_parole(ref, requise),
            _parole_ligne=lambda con, pid: "notes 12" if pid else None,
        )

    def _fake_parole(self, ref, requise=False):
        if not (ref or "").strip():
            if requise:
                raise erreurs.Refus("parole_absente", "approval required", "approval")
            return None
        return 1

    def test_replace_closes_old_and_links_new(self):
        with self._patch():
            res = mem.decision_noter(None, {"texte": "New policy", "remplace": 1, "parole": "notes 12"}, _ctx())
        self.assertEqual(res["id"], 2)
        self.assertEqual(res["remplace_id"], 1)
        self.assertEqual(self.fake.decisions[1]["valide_au"], NOW)
        self.assertEqual(self.fake.decisions[2]["remplace_id"], 1)
        self.assertIsNone(self.fake.decisions[2]["valide_au"])
        self.assertEqual(len(self.fake.historique), 1)
        self.assertEqual(self.fake.historique[0]["apres"], "remplacée par decision:2")

    def test_list_active_vs_all_with_replaces_link(self):
        with self._patch():
            mem.decision_noter(None, {"texte": "New policy", "remplace": 1, "parole": "notes 12"}, _ctx())
            active = mem.decision_lister(None, {"toutes": False}, _ctx())["decisions"]
            all_rows = mem.decision_lister(None, {"toutes": True}, _ctx())["decisions"]
        self.assertEqual([d["id"] for d in active], [2])
        self.assertEqual([d["id"] for d in all_rows], [2, 1])
        by_id = {d["id"]: d for d in all_rows}
        self.assertEqual(by_id[2]["remplace_id"], 1)
        self.assertIsNone(by_id[2]["valide_au"])
        self.assertIsNotNone(by_id[1]["valide_au"])

    def test_replace_refuses_missing_approval(self):
        with self._patch():
            with self.assertRaises(erreurs.Refus) as cm:
                mem.decision_noter(None, {"texte": "New policy", "remplace": 1, "parole": ""}, _ctx())
        self.assertEqual(cm.exception.code, "parole_absente")
        self.assertIsNone(self.fake.decisions[1]["valide_au"])

    def test_replace_refuses_unknown_or_already_closed(self):
        with self._patch():
            with self.assertRaises(erreurs.ErreurUsage) as cm_nf:
                mem.decision_noter(None, {"texte": "New", "remplace": 99, "parole": "notes 12"}, _ctx())
            self.assertEqual(cm_nf.exception.code_erreur, "introuvable")
            self.assertEqual(erreurs.sortie(cm_nf.exception.code_erreur), 5)

            mem.decision_noter(None, {"texte": "Second", "remplace": 1, "parole": "notes 12"}, _ctx())
            with self.assertRaises(erreurs.ErreurUsage) as cm_cl:
                mem.decision_noter(None, {"texte": "Third", "remplace": 1, "parole": "notes 12"}, _ctx())
            self.assertEqual(cm_cl.exception.code_erreur, "etat_conflit")
            self.assertEqual(erreurs.sortie(cm_cl.exception.code_erreur), 6)


class TestLessonRetire(unittest.TestCase):
    def setUp(self):
        self.fake = FakeDepot()
        self.fake.lecons[1] = {"id": 1, "cree_le": NOW, "texte": "Old rule", "categorie": "outil",
                               "journal_id": None, "parole_id": None, "statut": "active", "obsolete_le": None}
        self.fake.lecons[2] = {"id": 2, "cree_le": NOW, "texte": "New rule", "categorie": "outil",
                               "journal_id": None, "parole_id": None, "statut": "active", "obsolete_le": None}
        self.fake._seq["lecon"] = 2

    def test_retire_without_and_with_replacement(self):
        with mock.patch.object(mem, "depot", self.fake), \
                mock.patch.object(mem.coupure, "signaler", return_value={"total": 0, "tronque": False}):
            res = mem.lecon_ecarter(None, {"id": 1, "remplacee_par": 2}, _ctx())
            active = mem.lecon_lister(None, {"toutes": False}, _ctx())["lecons"]
            all_rows = mem.lecon_lister(None, {"toutes": True}, _ctx())["lecons"]
        self.assertEqual(res["id"], 1)
        self.assertEqual(res["statut"], "obsolete")
        self.assertEqual(res["remplacee_par_id"], 2)
        self.assertEqual(self.fake.lecons[1]["statut"], "obsolete")
        self.assertEqual(self.fake.lecons[1]["obsolete_le"], NOW)
        self.assertEqual([l["id"] for l in active], [2])
        by_id = {l["id"]: l for l in all_rows}
        self.assertEqual(by_id[1]["remplacee_par_id"], 2)
        self.assertIsNotNone(by_id[1]["obsolete_le"])
        self.assertIsNone(by_id[2]["remplacee_par_id"])

    def test_retire_refuses_unknown_already_obsolete_and_self(self):
        with mock.patch.object(mem, "depot", self.fake):
            with self.assertRaises(erreurs.ErreurUsage) as cm_nf:
                mem.lecon_ecarter(None, {"id": 99, "remplacee_par": None}, _ctx())
            self.assertEqual(cm_nf.exception.code_erreur, "introuvable")
            self.assertEqual(erreurs.sortie(cm_nf.exception.code_erreur), 5)

            with self.assertRaises(erreurs.ErreurUsage) as cm_self:
                mem.lecon_ecarter(None, {"id": 1, "remplacee_par": 1}, _ctx())
            self.assertEqual(cm_self.exception.code_erreur, "usage")

            with self.assertRaises(erreurs.ErreurUsage) as cm_rnf:
                mem.lecon_ecarter(None, {"id": 1, "remplacee_par": 88}, _ctx())
            self.assertEqual(cm_rnf.exception.code_erreur, "introuvable")

            mem.lecon_ecarter(None, {"id": 1, "remplacee_par": None}, _ctx())
            with self.assertRaises(erreurs.ErreurUsage) as cm_dup:
                mem.lecon_ecarter(None, {"id": 1, "remplacee_par": None}, _ctx())
            self.assertEqual(cm_dup.exception.code_erreur, "etat_conflit")
            self.assertEqual(erreurs.sortie(cm_dup.exception.code_erreur), 6)

            with self.assertRaises(erreurs.ErreurUsage) as cm_robs:
                mem.lecon_ecarter(None, {"id": 2, "remplacee_par": 1}, _ctx())
            self.assertEqual(cm_robs.exception.code_erreur, "etat_conflit")


class TestCliSurfaceAndJsonEnvelope(unittest.TestCase):
    def test_cli_parses_public_commands(self):
        p = cli.construire_parseur(cli.charger_commandes())
        ns1 = p.parse_args(["decision", "note", "Use GitHub Issues", "--replaces", "38", "--approval", "notes 12"])
        self.assertEqual(ns1.remplace, 38)
        ns2 = p.parse_args(["decision", "list", "--all"])
        self.assertTrue(ns2.toutes)
        ns3 = p.parse_args(["lesson", "retire", "16", "--replaced-by", "18"])
        self.assertEqual((ns3.id, ns3.remplacee_par), (16, 18))

    def test_json_envelope_translates_keys(self):
        sortie = {"ok": True, "commande": "lecon ecarter", "heure_locale": NOW,
                  "donnees": {"id": 16, "statut": "obsolete", "obsolete_le": NOW, "remplacee_par_id": 18},
                  "avertissements": []}
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            cli.ecrire_sortie(sortie, True)
        rendu = json.loads(buf.getvalue())
        self.assertEqual(rendu["command"], "lesson retire")
        self.assertEqual(rendu["data"]["replaced_by_id"], 18)
        self.assertEqual(rendu["data"]["obsolete_at"], NOW)


if __name__ == "__main__":
    unittest.main()
