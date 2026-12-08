"""visum#105: strict link systems, migration 31 (legacy rename + duplicate drop), and `case unlink`.

Pure: no SQLite database, no network. Migration 31 and `dossier_delier` run against small fake connections.
"""
import configparser
import contextlib
import io
import unittest
from types import SimpleNamespace
from unittest import mock

from assistant import cli, paroles, services_memoire as sm
from assistant.erreurs import ErreurUsage, Refus
from assistant.noyau import liens, schema

CONNUS = set(liens.SYSTEMES_FIXES) | {"m365", "gmail", "imap", "demo"}


def _ligne(lid, objet_table="dossier", objet_id=1, systeme="tracker", type_="ticket", valeur="PROJ-1", libelle=None):
    return (lid, objet_table, objet_id, systeme, type_, valeur, libelle)


class TestRenommagesEtDoublons(unittest.TestCase):
    def test_deduction_bridge_et_tracker(self):
        lignes = [
            _ligne(1, "envoi", 10, "old-bus", "compte_rendu", "1/2"),
            _ligne(2, "dossier", 3, "old-bus", "fil", "42"),
            _ligne(3, "dossier", 3, "old-bus", "msg", "99"),
            _ligne(4, "dossier", 4, "old-bus", "question", "7"),
            _ligne(5, "dossier", 9, "old-issues", "ticket", "PROJ-1"),
            _ligne(6, "dossier", 9, "old-issues", "document", "DOC-1"),
        ]
        self.assertEqual(liens.renommages(lignes, CONNUS), {"old-bus": "bridge", "old-issues": "tracker"})

    def test_systemes_connus_et_types_inconnus_intacts(self):
        lignes = [
            _ligne(1, "dossier", 1, "bridge", "fil", "12"),
            _ligne(2, "dossier", 1, "tracker", "ticket", "PROJ-1"),
            _ligne(3, "message", 2, "m365", "message_id", "abc"),
            _ligne(4, "message", 3, "custom-conn", "message_id", "xyz"),
            _ligne(5, "dossier", 4, "ambiguous", "fil", "1"),
            _ligne(6, "dossier", 4, "ambiguous", "ticket", "T-1"),
        ]
        self.assertEqual(liens.renommages(lignes, CONNUS), {})
        self.assertEqual(liens.plan_migration(lignes, CONNUS), ({}, []))

    def test_doublon_garde_le_nom_actuel_puis_libelle_puis_plus_ancien(self):
        lignes = [
            # legacy row + current row -> keep current (id 20), drop legacy (id 10)
            _ligne(10, "dossier", 9, "old-issues", "ticket", "PROJ-1", "old"),
            _ligne(20, "dossier", 9, "tracker", "ticket", "PROJ-1", "new"),
            # two legacy rows, one with label -> keep labeled (id 31), drop unlabeled (id 30)
            _ligne(30, "dossier", 5, "old-issues", "ticket", "PROJ-2", None),
            _ligne(31, "dossier", 5, "old-issues", "ticket", "PROJ-2", "title"),
            # two legacy rows, both unlabeled -> keep earliest (id 40), drop id 41
            _ligne(40, "dossier", 6, "old-bus", "fil", "100", None),
            _ligne(41, "dossier", 6, "old-bus", "fil", "100", None),
            # distinct value -> untouched
            _ligne(50, "dossier", 6, "old-bus", "fil", "101", None),
        ]
        ren, doublons = liens.plan_migration(lignes, CONNUS)
        self.assertEqual(ren, {"old-issues": "tracker", "old-bus": "bridge"})
        self.assertEqual(doublons, [10, 30, 41])

    def test_idempotence(self):
        lignes = [
            _ligne(1, "dossier", 9, "old-issues", "ticket", "PROJ-1", "a"),
            _ligne(2, "dossier", 9, "tracker", "ticket", "PROJ-1", "b"),
            _ligne(3, "dossier", 9, "old-issues", "document", "DOC-1", None),
        ]
        ren, doublons = liens.plan_migration(lignes, CONNUS)
        apres = [
            (r[0], r[1], r[2], ren.get(r[3], r[3]), r[4], r[5], r[6])
            for r in lignes if r[0] not in doublons
        ]
        self.assertEqual(liens.plan_migration(apres, CONNUS), ({}, []))


class _Resultat:
    def __init__(self, lignes=()):
        self.lignes = list(lignes)

    def fetchall(self):
        return list(self.lignes)

    def fetchone(self):
        return self.lignes[0] if self.lignes else None


class _ConnexionMigration:
    def __init__(self, lignes):
        self.lignes = list(lignes)
        self.journal = []

    def execute(self, sql, params=()):
        self.journal.append((sql, tuple(params)))
        if sql.startswith("SELECT id, objet_table, objet_id, systeme, type, valeur, libelle FROM lien"):
            return _Resultat(self.lignes)
        if sql.startswith("DELETE FROM lien WHERE id = ?"):
            self.lignes = [r for r in self.lignes if r[0] != params[0]]
            return _Resultat()
        if sql.startswith("UPDATE lien SET systeme = ? WHERE systeme = ?"):
            nouveau, ancien = params
            self.lignes = [
                (r[0], r[1], r[2], nouveau if r[3] == ancien else r[3], r[4], r[5], r[6])
                for r in self.lignes
            ]
            return _Resultat()
        raise AssertionError("unexpected statement: %s" % sql)


class TestMigration31(unittest.TestCase):
    def test_renomme_et_dedoublonne_puis_idempotente(self):
        con = _ConnexionMigration([
            _ligne(1, "dossier", 9, "old-issues", "ticket", "PROJ-1", "x"),
            _ligne(2, "dossier", 9, "tracker", "ticket", "PROJ-1", "x"),
            _ligne(3, "dossier", 9, "old-issues", "document", "DOC-1", None),
            _ligne(4, "envoi", 7, "old-bus", "compte_rendu", "1/2", None),
        ])
        schema.MIGRATIONS[31](con)
        self.assertEqual([(r[0], r[3], r[4]) for r in con.lignes], [
            (2, "tracker", "ticket"),
            (3, "tracker", "document"),
            (4, "bridge", "compte_rendu"),
        ])
        avant = len(con.journal)
        schema.MIGRATIONS[31](con)
        self.assertEqual([s for s, _ in con.journal[avant:] if not s.startswith("SELECT")], [])


class _ConnexionDelier:
    def __init__(self, liens_dict):
        self.liens = dict(liens_dict)
        self.historique = []
        self.journal = []

    def execute(self, sql, params=()):
        self.journal.append((sql, tuple(params)))
        if sql in ("BEGIN IMMEDIATE", "COMMIT", "ROLLBACK"):
            return _Resultat()
        if sql == "SELECT * FROM lien WHERE id=?":
            row = self.liens.get(params[0])
            return _Resultat([row] if row is not None else [])
        if sql == "DELETE FROM lien WHERE id=?":
            self.liens.pop(params[0], None)
            return _Resultat()
        if sql.startswith("INSERT INTO historique "):
            self.historique.append(tuple(params))
            return _Resultat()
        raise AssertionError("unexpected statement: %s" % sql)


class TestCaseUnlink(unittest.TestCase):
    def _ctx(self):
        return SimpleNamespace(par="assistant", conf=configparser.ConfigParser(),
                               maintenant=lambda: "2026-12-08T10:00:00Z")

    def test_supprime_un_lien_de_dossier_avec_parole(self):
        con = _ConnexionDelier({
            42: {"id": 42, "objet_table": "dossier", "objet_id": 9,
                 "systeme": "tracker", "type": "ticket", "valeur": "PROJ-156", "libelle": "issue"},
        })
        with mock.patch.object(paroles, "exiger", return_value=77) as m_exiger:
            r = sm.dossier_delier(con, {"id": 42, "parole": "notes 10"}, self._ctx())
        m_exiger.assert_called_once()
        self.assertEqual(r, {
            "dossier": 9, "lien": 42, "systeme": "tracker",
            "type": "ticket", "valeur": "PROJ-156", "retire": True,
        })
        self.assertNotIn(42, con.liens)
        self.assertEqual(len(con.historique), 1)
        table_nom, ligne_id, champ, avant, apres, par, parole_id, _ = con.historique[0]
        self.assertEqual((table_nom, ligne_id, champ, avant, apres, par, parole_id),
                         ("lien", 42, "lien", "tracker:ticket:PROJ-156", None, "assistant", 77))

    def test_refuse_sans_parole(self):
        con = _ConnexionDelier({
            42: {"id": 42, "objet_table": "dossier", "objet_id": 9,
                 "systeme": "tracker", "type": "ticket", "valeur": "PROJ-156", "libelle": None},
        })
        with self.assertRaises(Refus):
            sm.dossier_delier(con, {"id": 42, "parole": ""}, self._ctx())
        with self.assertRaises(Refus):
            sm.dossier_delier(con, {"id": 42}, self._ctx())
        self.assertIn(42, con.liens)

    def test_refuse_lien_introuvable_ou_hors_dossier(self):
        con = _ConnexionDelier({
            50: {"id": 50, "objet_table": "message", "objet_id": 12,
                 "systeme": "m365", "type": "message_id", "valeur": "abc", "libelle": None},
        })
        with self.assertRaises(ErreurUsage) as cm:
            sm.dossier_delier(con, {"id": 999, "parole": "notes 10"}, self._ctx())
        self.assertEqual(cm.exception.code_erreur, "introuvable")
        with self.assertRaises(ErreurUsage):
            sm.dossier_delier(con, {"id": 50, "parole": "notes 10"}, self._ctx())
        self.assertIn(50, con.liens)

    def test_parseur_case_unlink(self):
        parseur = cli.construire_parseur(cli.charger_commandes())
        ns = vars(parseur.parse_args(["case", "unlink", "42", "--approval", "notes 10"]))
        self.assertEqual((ns["_nom"], ns["id"], ns["parole"]), ("dossier delier", 42, "notes 10"))
        with contextlib.redirect_stderr(io.StringIO()):
            with self.assertRaises(SystemExit) as cm:
                parseur.parse_args(["case", "unlink", "42"])
        self.assertEqual(cm.exception.code, 2)


if __name__ == "__main__":
    unittest.main()
