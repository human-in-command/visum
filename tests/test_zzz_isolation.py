"""Last module of `discover -s tests`: fails if any test opened a file or a database under the real home folder
(configuration, database, token, model…). The accesses are recorded by the audit hook of isolation.py."""
import os
import sys
import unittest

try:
    from tests import isolation
except ImportError:
    sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
    import isolation


class TestRienLuSousLeVraiDossierPersonnel(unittest.TestCase):
    def test_no_access_under_the_real_home_folder(self):
        self.assertEqual(sorted(set(isolation.ACCES)), [])

    def test_the_hook_does_record(self):
        """The guard is real: opening a path under the real home folder is recorded (then forgotten)."""
        avant = len(isolation.ACCES)
        temoin = os.path.join(isolation.VRAI_HOME, ".visum-isolation-probe-that-does-not-exist")
        try:
            open(temoin).close()
        except OSError:
            pass
        self.assertEqual(isolation.ACCES[avant:], [("open", os.path.realpath(temoin))])
        del isolation.ACCES[avant:]


if __name__ == "__main__":
    unittest.main()
