"""Pure unit tests for lists cut without saying so (visum#172): no database, no network, no clock."""
import os
import unittest
from types import SimpleNamespace
from unittest import mock

from assistant import coupure, i18n


class TestLimiteSql(unittest.TestCase):
    def test_explicit_limit_wins(self):
        self.assertEqual(coupure.limite_sql({"limite": 7}, 50), 7)

    def test_default_when_absent(self):
        self.assertEqual(coupure.limite_sql({}, 50), 50)
        self.assertEqual(coupure.limite_sql({"limite": None}, 50), 50)

    def test_no_default_means_everything(self):
        self.assertEqual(coupure.limite_sql({}, None), -1)

    def test_zero_means_everything(self):
        self.assertEqual(coupure.limite_sql({"limite": 0}, 50), -1)


class TestSignaler(unittest.TestCase):
    def _signaler(self, affiches, total, lang="en"):
        ctx = SimpleNamespace(avertissements=[])
        ctx.avertir = ctx.avertissements.append
        with mock.patch.dict(os.environ, {"VISUM_LANG": lang}):
            i18n.reinitialiser()
            with mock.patch.object(coupure.depot, "un", return_value={"n": total}) as un:
                info = coupure.signaler(None, ctx, affiches, "lecon WHERE statut='active'", ["x"])
        self.assertEqual(un.call_args[0][1], "SELECT COUNT(*) AS n FROM lecon WHERE statut='active'")
        return info, ctx.avertissements

    def tearDown(self):
        i18n.reinitialiser()

    def test_complete_list_is_silent(self):
        info, warnings = self._signaler(12, 12)
        self.assertEqual(info, {"total": 12, "tronque": False})
        self.assertEqual(warnings, [])

    def test_cut_list_gives_total_and_the_option(self):
        info, warnings = self._signaler(50, 83)
        self.assertEqual(info, {"total": 83, "tronque": True})
        self.assertEqual(warnings, ["showing 50 of 83, use --limit N (--limit 0: all)"])

    def test_warning_in_french(self):
        _, warnings = self._signaler(50, 83, "fr")
        self.assertEqual(warnings, ["affichage de 50 sur 83, utilisez --limit N (--limit 0 : tout)"])


if __name__ == "__main__":
    unittest.main()
