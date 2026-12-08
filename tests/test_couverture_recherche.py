"""Local search coverage: pure decision, coverage block, and JSON/text output (#36). Pure, no database."""
import contextlib
import io
import json
import os
import unittest
from unittest import mock

from assistant import cli, i18n, services_collecte
from assistant.noyau import recherche as rch, temps

NOW = "2026-12-08T12:00:00Z"


class TestCouvertureRecherchePure(unittest.TestCase):
    def test_empty_accounts(self):
        self.assertEqual(rch.couverture_recherche([], depuis_utc="2026-01-01T00:00:00Z", maintenant_utc=NOW), [])
        self.assertEqual(rch.couverture_recherche([], maintenant_utc=NOW), [])

    def test_with_since_bound(self):
        comptes = [
            {"compte": "old", "provider": "m365", "couvert_depuis": "2026-01-10T00:00:00Z"},
            {"compte": "exact", "provider": "m365", "couvert_depuis": "2026-06-01T00:00:00Z"},
            {"compte": "newer", "provider": "gmail", "couvert_depuis": "2026-06-02T00:00:00Z"},
            {"compte": "empty", "provider": "imap", "couvert_depuis": None},
        ]
        flagged = rch.couverture_recherche(comptes, depuis_utc="2026-06-01T00:00:00Z", maintenant_utc=NOW)
        self.assertEqual([c["compte"] for c in flagged], ["newer", "empty"])

    def test_without_since_bound_recent_threshold(self):
        # NOW = 2026-12-08T12:00:00Z -> 90 days earlier = 2026-09-09T12:00:00Z
        comptes = [
            {"compte": "long_history", "provider": "m365", "couvert_depuis": "2025-12-01T00:00:00Z"},
            {"compte": "exact_boundary", "provider": "m365", "couvert_depuis": "2026-09-09T12:00:00Z"},
            {"compte": "recent", "provider": "gmail", "couvert_depuis": "2026-11-15T09:00:00Z"},
            {"compte": "empty", "provider": "imap", "couvert_depuis": None},
        ]
        flagged = rch.couverture_recherche(comptes, depuis_utc=None, maintenant_utc=NOW)
        self.assertEqual([c["compte"] for c in flagged], ["recent", "empty"])

    def test_custom_recent_window_and_missing_now(self):
        comptes = [
            {"compte": "a", "provider": "m365", "couvert_depuis": "2026-11-20T00:00:00Z"},
            {"compte": "b", "provider": "gmail", "couvert_depuis": None},
        ]
        self.assertEqual([c["compte"] for c in rch.couverture_recherche(comptes, maintenant_utc=NOW, recent_jours=10)], ["b"])
        self.assertEqual([c["compte"] for c in rch.couverture_recherche(comptes, maintenant_utc=NOW, recent_jours=30)], ["a", "b"])
        self.assertEqual([c["compte"] for c in rch.couverture_recherche(comptes, maintenant_utc=None)], ["b"])


class TestBlocCouvertureEtSortie(unittest.TestCase):
    def setUp(self):
        self._env = mock.patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"})
        self._env.start()
        i18n.reinitialiser()
        temps.configurer("UTC")

    def tearDown(self):
        temps.configurer(None)
        self._env.stop()
        i18n.reinitialiser()

    def test_bloc_couverture_warns_in_en_and_fr(self):
        comptes = [
            {"compte": "work", "provider": "m365", "couvert_depuis": "2026-01-15T08:00:00Z", "messages": 50},
            {"compte": "personal", "provider": "gmail", "couvert_depuis": "2026-11-15T09:00:00Z", "messages": 4},
        ]
        ctx = cli.Contexte(None, maintenant=lambda: NOW)
        with mock.patch("assistant.services_collecte.couverture_comptes", return_value=comptes):
            bloc = services_collecte.bloc_couverture(None, ctx, depuis_utc=None)
        self.assertEqual(bloc["comptes"], [
            {"compte": "personal", "provider": "gmail", "couvert_depuis": "2026-11-15T09:00+00:00"},
        ])
        self.assertIn("mail search", bloc["avertissement"])
        self.assertEqual(ctx.avertissements, [bloc["avertissement"]])

        with mock.patch.dict(os.environ, {"VISUM_LANG": "fr"}):
            i18n.reinitialiser()
            ctx_fr = cli.Contexte(None, maintenant=lambda: NOW)
            with mock.patch("assistant.services_collecte.couverture_comptes", return_value=comptes):
                bloc_fr = services_collecte.bloc_couverture(None, ctx_fr, depuis_utc="2025-12-01T00:00:00Z")
            self.assertEqual([c["compte"] for c in bloc_fr["comptes"]], ["work", "personal"])
            self.assertIn("avant cette date, interroger la source (`mail search`)", bloc_fr["avertissement"])
            self.assertEqual(ctx_fr.avertissements, [bloc_fr["avertissement"]])

    def test_bloc_couverture_returns_none_when_covered(self):
        comptes = [
            {"compte": "work", "provider": "m365", "couvert_depuis": "2026-01-15T08:00:00Z", "messages": 50},
        ]
        ctx = cli.Contexte(None, maintenant=lambda: NOW)
        with mock.patch("assistant.services_collecte.couverture_comptes", return_value=comptes):
            self.assertIsNone(services_collecte.bloc_couverture(None, ctx, depuis_utc="2026-06-01T00:00:00Z"))
        self.assertEqual(ctx.avertissements, [])

    def test_json_and_text_output_contract(self):
        avert = "local collection coverage is partial (work: 2026-11-15); before that date, query the source (`mail search`)"
        data = {
            "resultats": [],
            "couverture": {
                "comptes": [{"compte": "work", "provider": "m365", "couvert_depuis": "2026-11-15T09:00+00:00"}],
                "avertissement": avert,
            },
        }
        env = cli.enveloppe_ok("recherche", data, [avert], NOW)

        out_json, err_json = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out_json), contextlib.redirect_stderr(err_json):
            cli.ecrire_sortie(env, True)
        payload = json.loads(out_json.getvalue())
        self.assertEqual(payload["data"]["coverage"], {
            "accounts": [{"account": "work", "provider": "m365", "covered_since": "2026-11-15T09:00+00:00"}],
            "warning": avert,
        })
        self.assertEqual(payload["warnings"], [avert])
        self.assertEqual(err_json.getvalue(), "")

        out_txt, err_txt = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out_txt), contextlib.redirect_stderr(err_txt):
            cli.ecrire_sortie(env, False)
        self.assertIn("covered_since", out_txt.getvalue())
        self.assertEqual(err_txt.getvalue().strip(), "! " + avert)


if __name__ == "__main__":
    unittest.main()
