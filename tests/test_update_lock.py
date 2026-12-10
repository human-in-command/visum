"""A pass and an update never overlap (visum#177): which command lines take the lock. Pure: no lock, no file."""
import unittest

from visum import update_lock


class TestPass(unittest.TestCase):
    def test_only_a_collection_pass(self):
        for argv in (["collect"], ["collect", "--teams"], ["--json", "collect"]):
            self.assertTrue(update_lock.is_pass(argv), argv)
        for argv in ([], ["state"], ["backup"], ["collection", "state"]):
            self.assertFalse(update_lock.is_pass(argv), argv)

    def test_another_command_takes_nothing(self):
        self.assertIsNone(update_lock.hold(["state"]))


if __name__ == "__main__":
    unittest.main()
