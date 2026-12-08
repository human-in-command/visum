"""The runtime update (tools/update_runtime.py) moves only to a published, CI-green fast-forward.

Pure: only the decision functions are called; no git, no network, no file, no subprocess.
"""
import importlib.util
import unittest
from pathlib import Path

CHEMIN = Path(__file__).resolve().parent.parent / "tools" / "update_runtime.py"
_spec = importlib.util.spec_from_file_location("update_runtime", CHEMIN)
ur = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(ur)


class TestTarget(unittest.TestCase):
    def test_highest_version_not_lexical(self):
        self.assertEqual(ur.latest_version_tag(["v0.2.0", "v0.10.0", "v0.9.3"]), "v0.10.0")

    def test_prereleases_and_other_names_ignored(self):
        self.assertEqual(ur.latest_version_tag(["v1.0.0-rc1", "v0.3.2", "vnext", "release-2", "v2"]), "v0.3.2")

    def test_no_tag(self):
        self.assertIsNone(ur.latest_version_tag([]))
        ref, reason = ur.target_ref(["nightly"], use_main=False)
        self.assertIsNone(ref)
        self.assertIn("--main", reason)

    def test_main_ignores_tags(self):
        self.assertEqual(ur.target_ref(["v0.3.2"], use_main=True, remote="upstream"), ("upstream/main", None))

    def test_tag_by_default(self):
        self.assertEqual(ur.target_ref(["v0.1.0", "v0.3.2"], use_main=False), ("v0.3.2", None))


class TestPrecheck(unittest.TestCase):
    def test_relation(self):
        self.assertEqual(ur.relation(True, True), "same")
        self.assertEqual(ur.relation(True, False), "forward")
        self.assertEqual(ur.relation(False, True), "behind")
        self.assertEqual(ur.relation(False, False), "diverged")

    def test_local_changes_refused_first(self):
        for rel in ("same", "forward", "behind", "diverged", None):
            self.assertEqual(ur.precheck(True, rel)[0], "refuse")

    def test_not_fast_forward_refused(self):
        self.assertEqual(ur.precheck(False, "diverged")[0], "refuse")

    def test_nothing_to_do(self):
        self.assertEqual(ur.precheck(False, "same")[0], "nothing")
        self.assertEqual(ur.precheck(False, "behind")[0], "nothing")

    def test_forward_continues(self):
        self.assertEqual(ur.precheck(False, "forward"), ("continue", None))


class TestCiVerdict(unittest.TestCase):
    def test_green(self):
        runs = [("test", "completed", "success"), ("windows", "completed", "success"), ("docs", "completed", "skipped")]
        self.assertEqual(ur.ci_verdict(runs), (True, None))

    def test_green_with_success_status(self):
        self.assertTrue(ur.ci_verdict([("test", "completed", "success")], "success", 1)[0])

    def test_no_result_refused(self):
        green, reason = ur.ci_verdict([], "pending", 0)
        self.assertFalse(green)
        self.assertIn("no CI result", reason)

    def test_pending_refused(self):
        green, reason = ur.ci_verdict([("test", "completed", "success"), ("windows", "in_progress", None)])
        self.assertFalse(green)
        self.assertIn("windows", reason)

    def test_failure_refused(self):
        for conclusion in ("failure", "cancelled", "timed_out", "action_required", "startup_failure", None):
            green, reason = ur.ci_verdict([("test", "completed", "success"), ("windows", "completed", conclusion)])
            self.assertFalse(green, conclusion)
            self.assertIn("windows", reason)

    def test_failing_or_pending_status_refused(self):
        for state in ("failure", "error", "pending"):
            self.assertFalse(ur.ci_verdict([("test", "completed", "success")], state, 2)[0], state)

    def test_only_skipped_refused(self):
        self.assertFalse(ur.ci_verdict([("test", "completed", "skipped"), ("x", "completed", "neutral")])[0])

    def test_deploy_ignored_by_default(self):
        for status, conclusion in (("completed", "failure"), ("in_progress", None)):
            runs = [("test", "completed", "success"), ("deploy", status, conclusion)]
            self.assertEqual(ur.ci_verdict(runs), (True, None), (status, conclusion))

    def test_ignored_check_alone_refused(self):
        green, reason = ur.ci_verdict([("deploy", "completed", "success")])
        self.assertFalse(green)
        self.assertIn("no CI result", reason)

    def test_ignored_check_does_not_mask_code_failure(self):
        green, reason = ur.ci_verdict([("test", "completed", "failure"), ("deploy", "completed", "success")])
        self.assertFalse(green)
        self.assertIn("test", reason)

    def test_empty_ignore_list_requires_deploy(self):
        green, reason = ur.ci_verdict([("test", "completed", "success"), ("deploy", "completed", "failure")],
                                      ignore_checks=())
        self.assertFalse(green)
        self.assertIn("deploy", reason)

    def test_custom_ignored_checks(self):
        runs = [("test", "completed", "success"), ("pages", "completed", "failure"), ("docs", "queued", None)]
        self.assertEqual(ur.ci_verdict(runs, ignore_checks=("pages", "docs")), (True, None))

    def test_parse_ignored_checks(self):
        self.assertEqual(ur.parse_ignored_checks(None), ur.DEFAULT_IGNORED_CHECKS)
        self.assertEqual(ur.parse_ignored_checks([""]), ())
        self.assertEqual(ur.parse_ignored_checks(["deploy, pages", " docs "]), ("deploy", "pages", "docs"))


class TestRepo(unittest.TestCase):
    def test_urls(self):
        for url in ("git@github.com:example-org/example-repo.git", "https://github.com/example-org/example-repo",
                    "https://github.com/example-org/example-repo.git", "ssh://git@github.com/example-org/example-repo.git",
                    "ssh://git@github.com:22/example-org/example-repo.git", "git@alias-host:example-org/example-repo.git"):
            self.assertEqual(ur.github_repo(url), "example-org/example-repo", url)

    def test_unreadable(self):
        self.assertIsNone(ur.github_repo("/srv/git/example-repo.git"))
        self.assertIsNone(ur.github_repo("https://example.test/a/b/c"))


class TestReport(unittest.TestCase):
    def test_text(self):
        texte = ur.report_text({"dry_run": True, "outcome": "would update", "target": "v0.3.2 = abc",
                                "old": "def", "steps": ["would run: visum backup"]})
        self.assertTrue(texte.startswith("dry run: would update"))
        self.assertIn("old: def", texte)
        self.assertIn("would run: visum backup", texte)


if __name__ == "__main__":
    unittest.main()
