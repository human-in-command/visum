"""First module of `discover -s tests`: isolates the suite from the real home folder before any test module imports
`assistant` (see isolation.py). Its test checks the isolation is in place."""
import os
import sys

try:
    from tests import isolation          # python3 -m unittest tests.test_000_isolation
except ImportError:                      # discover -s tests (tests/ is the top-level directory)
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    import isolation

import unittest  # noqa: E402


class TestIsolation(unittest.TestCase):
    def test_home_and_xdg_point_to_a_temporary_folder(self):
        for nom in ("HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME"):
            self.assertTrue(os.path.realpath(os.environ[nom]).startswith(os.path.realpath(isolation.TEMP)), nom)
        self.assertNotEqual(os.path.realpath(os.path.expanduser("~")), isolation.VRAI_HOME)

    def test_no_assistant_variable_inherited(self):
        self.assertEqual([n for n in os.environ if n.startswith(("ASSISTANT_", "VISUM_"))
                          and n not in ("VISUM_LANG",)], [])

    def test_default_paths_are_temporary(self):
        from assistant import config, plateforme
        tmp = os.path.realpath(isolation.TEMP)
        self.assertTrue(os.path.realpath(config.CHEMIN).startswith(tmp), config.CHEMIN)
        self.assertTrue(os.path.realpath(plateforme.chemin_base()).startswith(tmp), plateforme.chemin_base())


if __name__ == "__main__":
    unittest.main()
