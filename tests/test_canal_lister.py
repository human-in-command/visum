"""Pure unit tests for channel list truncation (visum#10): no database, no network, no clock."""
import contextlib
import io
import json
import os
import unittest
from unittest import mock

from assistant import cli, i18n, services_canal
from assistant.noyau import regles

NOW = "2026-12-08T12:00:00Z"


def _row(cid, title="Team channel", ctype="canal_equipe"):
    return {
        "id": cid,
        "systeme": "m365",
        "type": ctype,
        "titre": title,
        "ref_externe": "19:channel-%d@thread.tacv2" % cid,
        "chaud_jusqu_a": None,
        "reactif_jusqu_a": None,
        "messages": 3,
        "dernier": "2026-12-08T11:00:00Z",
    }


class TestInfoTroncature(unittest.TestCase):
    def test_empty_list_is_not_truncated(self):
        self.assertEqual(regles.info_troncature(0, 0), {"total": 0, "tronque": False})

    def test_under_limit_is_not_truncated(self):
        self.assertEqual(regles.info_troncature(12, 12), {"total": 12, "tronque": False})

    def test_exact_boundary_is_not_truncated(self):
        self.assertEqual(regles.info_troncature(30, 30), {"total": 30, "tronque": False})

    def test_more_matching_rows_than_shown_is_truncated(self):
        self.assertEqual(regles.info_troncature(30, 31), {"total": 31, "tronque": True})
        self.assertEqual(regles.info_troncature(30, 120), {"total": 120, "tronque": True})

    def test_zero_shown_with_matching_rows_is_truncated(self):
        self.assertEqual(regles.info_troncature(0, 5), {"total": 5, "tronque": True})

    def test_defensive_bounds(self):
        self.assertEqual(regles.info_troncature(10, 5), {"total": 5, "tronque": False})
        self.assertEqual(regles.info_troncature(-1, -3), {"total": 0, "tronque": False})


class TestCanalLister(unittest.TestCase):
    def setUp(self):
        self._env = mock.patch.dict(os.environ, {"VISUM_LANG": "en", "ASSISTANT_CONF": "/nonexistent/visum.ini"})
        self._env.start()
        i18n.reinitialiser()

    def tearDown(self):
        self._env.stop()
        i18n.reinitialiser()

    def test_truncated_listing_sets_fields_and_warning_en_and_fr(self):
        rows = [_row(i) for i in range(1, 31)]
        ctx = cli.Contexte(None, maintenant=lambda: NOW)
        with mock.patch("assistant.services_canal.depot.un", return_value={"n": 42}), \
             mock.patch("assistant.services_canal.depot.tous", return_value=[dict(r) for r in rows]):
            res = services_canal.canal_lister(None, {"limite": 30}, ctx)
        self.assertEqual(len(res["canaux"]), 30)
        self.assertEqual(res["total"], 42)
        self.assertTrue(res["tronque"])
        self.assertEqual(ctx.avertissements, ["showing 30 of 42, use --limit"])

        with mock.patch.dict(os.environ, {"VISUM_LANG": "fr"}):
            i18n.reinitialiser()
            ctx_fr = cli.Contexte(None, maintenant=lambda: NOW)
            with mock.patch("assistant.services_canal.depot.un", return_value={"n": 42}), \
                 mock.patch("assistant.services_canal.depot.tous", return_value=[dict(r) for r in rows]):
                services_canal.canal_lister(None, {"limite": 30}, ctx_fr)
            self.assertEqual(ctx_fr.avertissements, ["affichage de 30 sur 42, utilisez --limit"])

    def test_complete_listing_has_no_warning(self):
        rows = [_row(i) for i in range(1, 31)]
        ctx = cli.Contexte(None, maintenant=lambda: NOW)
        with mock.patch("assistant.services_canal.depot.un", return_value={"n": 30}), \
             mock.patch("assistant.services_canal.depot.tous", return_value=rows):
            res = services_canal.canal_lister(None, {"limite": 30}, ctx)
        self.assertEqual(res["total"], 30)
        self.assertFalse(res["tronque"])
        self.assertEqual(ctx.avertissements, [])

    def test_filters_apply_to_both_count_and_select(self):
        ctx = cli.Contexte(None, maintenant=lambda: NOW)
        with mock.patch("assistant.services_canal.depot.un", return_value={"n": 4}) as m_un, \
             mock.patch("assistant.services_canal.depot.tous", return_value=[_row(1), _row(2)]) as m_tous:
            res = services_canal.canal_lister(None, {"type": "canal_equipe", "cherche": "ops", "limite": 2}, ctx)
        self.assertEqual(res["total"], 4)
        self.assertTrue(res["tronque"])
        self.assertEqual(ctx.avertissements, ["showing 2 of 4, use --limit"])
        sql_count, params_count = m_un.call_args[0][1], m_un.call_args[0][2]
        sql_select, params_select = m_tous.call_args[0][1], m_tous.call_args[0][2]
        self.assertIn("c.type=?", sql_count)
        self.assertIn("c.titre LIKE ?", sql_count)
        self.assertEqual(params_count, ["canal_equipe", "%ops%", "%ops%"])
        self.assertEqual(params_select, ["canal_equipe", "%ops%", "%ops%", 2])
        self.assertIn("LIMIT ?", sql_select)

    def test_json_and_text_output_contract(self):
        data_trunc = {"canaux": [_row(1)], "total": 42, "tronque": True}
        env_trunc = cli.enveloppe_ok("canal lister", data_trunc, ["showing 1 of 42, use --limit"], NOW)

        out_json, err_json = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out_json), contextlib.redirect_stderr(err_json):
            cli.ecrire_sortie(env_trunc, True)
        payload = json.loads(out_json.getvalue())
        self.assertEqual(payload["data"]["total"], 42)
        self.assertTrue(payload["data"]["truncated"])
        self.assertEqual(payload["warnings"], ["showing 1 of 42, use --limit"])
        self.assertEqual(err_json.getvalue(), "")

        out_txt, err_txt = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out_txt), contextlib.redirect_stderr(err_txt):
            cli.ecrire_sortie(env_trunc, False)
        self.assertIn("total: 42", out_txt.getvalue())
        self.assertIn("truncated: True", out_txt.getvalue())
        self.assertEqual(err_txt.getvalue().strip(), "! showing 1 of 42, use --limit")

        env_full = cli.enveloppe_ok("canal lister", {"canaux": [_row(1)], "total": 1, "tronque": False}, [], NOW)
        out_full, err_full = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(out_full), contextlib.redirect_stderr(err_full):
            cli.ecrire_sortie(env_full, False)
        self.assertIn("total: 1", out_full.getvalue())
        self.assertIn("truncated: False", out_full.getvalue())
        self.assertEqual(err_full.getvalue(), "")


if __name__ == "__main__":
    unittest.main()
