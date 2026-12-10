"""Collection passes (visum#136): Teams passes only for accounts with chats, and a bounded history. Pure: no database."""
import configparser
import contextlib
import sqlite3
import types
import unittest
from unittest.mock import patch

from assistant import services_collecte as sc
from assistant.connecteurs.gmail import connecteur as gmail
from assistant.connecteurs.imap import connecteur as imap
from assistant.connecteurs.m365 import connecteur as m365

NOON = "2026-12-10T12:00:00Z"
MODULES = {"gmail": gmail, "imap": imap, "m365": m365}


class TestTeamsPass(unittest.TestCase):
    def _run(self, *providers):
        conf = configparser.ConfigParser()
        conf.read_string("[collecte]\nheure_debut=0\nheure_fin=24\njours_ouvres_seulement=0\nnotes_hors_creneau=0\n"
                         "chats_notes=\n")
        comptes = [{"slug": p, "espace": "a", "provider": p, "_espace_cfg": {}} for p in providers]
        ctx = types.SimpleNamespace(conf=conf, maintenant=lambda: NOON, avertir=lambda t: None)
        with patch.object(sc, "_comptes_collecte", return_value=comptes), \
             patch.object(sc, "_creneau", return_value=True), \
             patch.object(sc, "_recul_restant", return_value=0), patch.object(sc, "_mode", return_value="ombre"), \
             patch.object(sc, "_notifieur"), patch.object(sc, "_Verrou"), \
             patch.object(sc, "_connecteur_compte", return_value=object()), \
             patch.object(sc.registre, "charger", side_effect=MODULES.__getitem__), \
             patch.object(sc, "_noter_limitation", return_value=None), patch.object(sc, "purger_passes") as purge, \
             patch("assistant.connecteurs.avec_compte"), \
             patch.object(sc.collecte, "executer", side_effect=lambda *a, **kw: {}) as executer:
            r = sc.cmd_collecter(None, {"teams": True}, ctx)
        purge.assert_not_called()       # the minute pass stays short
        return r, executer.call_count

    def test_only_the_accounts_with_chats(self):
        r, n = self._run("m365", "gmail", "imap")
        self.assertEqual((r["fait"], r["compte"], n), (True, "m365", 1))

    def test_nothing_without_such_an_account(self):
        r, n = self._run("gmail", "imap")
        self.assertEqual((r["fait"], n), (False, 0))

    def test_a_connector_that_does_not_load_stays(self):
        with patch.object(sc.registre, "charger", side_effect=ImportError):
            self.assertTrue(sc._sait_lire_chats({"provider": "x"}))


class TestHistory(unittest.TestCase):
    def _purge(self, echec=None):
        appels, dits = [], []

        class Con:
            def execute(self, sql, params=()):
                appels.append((sql, params))
                if echec:
                    raise echec
        with patch.object(sc.depot, "transaction", side_effect=lambda con: contextlib.nullcontext()):
            sc.purger_passes(Con(), types.SimpleNamespace(avertir=dits.append), NOON)
        return appels, dits

    def test_older_than_a_week_and_in_batches(self):
        appels, dits = self._purge()
        self.assertEqual(appels, [(sc.SQL_PURGE_PASSES, ("2026-12-03T12:00:00Z", sc.PASSES_GARDEES, sc.LOT_PURGE))])
        self.assertEqual(dits, [])

    def test_a_failure_does_not_stop_the_collection(self):
        self.assertEqual(len(self._purge(sqlite3.OperationalError("locked"))[1]), 1)


if __name__ == "__main__":
    unittest.main()
