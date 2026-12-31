"""The runtime update (tools/update_runtime.py) moves only to a published, CI-green fast-forward.

Pure: only the decision functions are called; no git, no network, no file, no subprocess.
"""
import importlib.util
import os
import unittest
from pathlib import Path
from unittest import mock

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


HEX_A = "a" * 64
HEX_B = "b" * 64


class TestDefaultVisumCommand(unittest.TestCase):
    def commands(self, which, visum=None):
        args = ur.argparse.Namespace(main=True, checkout=".", remote="origin", repo="o/r", visum=visum,
                                     dry_run=False, wait=0, ignore_check=[])
        seen = []

        def fake_git(root, *argv):
            return {"rev-parse": "/repo" if "--show-toplevel" in argv else "abc123456789"}.get(argv[0], "")

        with mock.patch.object(ur, "git", side_effect=fake_git), \
             mock.patch.object(ur, "describe", return_value="abc"), \
             mock.patch.object(ur, "is_ancestor", side_effect=[True, False]), \
             mock.patch.object(ur, "read_ci", return_value=(True, None)), \
             mock.patch.object(ur, "passes_kept_out", return_value=ur.nullcontext()), \
             mock.patch.object(ur, "must", side_effect=lambda cmd, cwd, env=None: seen.append((cmd, env))), \
             mock.patch.object(ur.shutil, "which", return_value=which), \
             mock.patch.object(ur, "default_install_path", return_value="/home/u/.local/bin/visum"):
            self.assertEqual(ur.update(args, {"steps": []}), 0)
        return seen

    def test_binary_on_path_without_pythonpath(self):
        self.assertEqual(self.commands("/opt/bin/visum"),
                         [(["/opt/bin/visum", "backup"], None), (["/opt/bin/visum", "config", "--help"], None),
                          (["/opt/bin/visum", "config", "migrate"], None),
                          (["/opt/bin/visum", "state"], None)])

    def test_config_calls_alone_run_without_the_client_key_and_the_socket(self):
        with mock.patch.dict(os.environ, {"VISUM_CLIENT_KEY": "vk_fake", "VISUM_SOCKET": "/absent.sock"}):
            envs = {tuple(cmd[1:]): env for cmd, env in self.commands("/opt/bin/visum")}
        for call in (("config", "--help"), ("config", "migrate")):
            self.assertNotIn("VISUM_CLIENT_KEY", envs[call])
            self.assertNotIn("VISUM_SOCKET", envs[call])
        self.assertIsNone(envs[("backup",)])
        self.assertIsNone(envs[("state",)])

    def test_default_install_path_when_not_on_path(self):
        self.assertEqual([cmd for cmd, _ in self.commands(None)],
                         [["/home/u/.local/bin/visum", "backup"], ["/home/u/.local/bin/visum", "config", "--help"],
                          ["/home/u/.local/bin/visum", "config", "migrate"],
                          ["/home/u/.local/bin/visum", "state"]])

    def test_visum_option_wins(self):
        self.assertEqual([cmd for cmd, _ in self.commands("/opt/bin/visum", visum="launch --x")],
                         [["launch", "--x", "backup"], ["launch", "--x", "config", "--help"], ["launch", "--x", "config", "migrate"], ["launch", "--x", "state"]])


class TestArtifact(unittest.TestCase):
    def test_supported_platforms(self):
        for system, machine, name in [
            ("Linux", "x86_64", "visum-linux-x86_64"),
            ("Linux", "aarch64", "visum-linux-arm64"),
            ("Darwin", "arm64", "visum-macos-arm64"),
            ("Darwin", "x86_64", "visum-macos-x86_64"),
            ("Windows", "AMD64", "visum-windows-x86_64.exe"),
        ]:
            self.assertEqual(ur.select_artifact(system, machine), (name, None))

    def test_unsupported_platforms(self):
        for system, machine in [("Windows", "ARM64"), ("Linux", "riscv64"), ("FreeBSD", "x86_64"), ("", "")]:
            name, reason = ur.select_artifact(system, machine)
            self.assertIsNone(name)
            self.assertIn("no published binary", reason)

    def test_default_install_path(self):
        self.assertEqual(ur.default_install_path("Linux", "/home/u"), "/home/u/.local/bin/visum")
        self.assertEqual(ur.default_install_path("Darwin", "/Users/u"), "/Users/u/.local/bin/visum")
        self.assertEqual(ur.default_install_path("Windows", "C:\\Users\\u", "C:\\Users\\u\\AppData\\Local"),
                         "C:\\Users\\u\\AppData\\Local\\visum\\visum.exe")
        self.assertEqual(ur.default_install_path("Windows", "C:\\Users\\u"),
                         "C:\\Users\\u\\AppData\\Local\\visum\\visum.exe")


class TestSha256(unittest.TestCase):
    def test_sha256sum_styles(self):
        text = f"{HEX_A}  visum-linux-x86_64\n{HEX_B.upper()} *visum-macos-arm64\n\n{HEX_A}  ./visum-windows-x86_64.exe\n"
        self.assertEqual(ur.parse_sha256sums(text), {
            "visum-linux-x86_64": HEX_A, "visum-macos-arm64": HEX_B, "visum-windows-x86_64.exe": HEX_A})

    def test_malformed_lines_refused(self):
        for text in ["nothex  visum", f"{HEX_A[:-1]}  visum", f"{HEX_A}", f"{HEX_A}  ok\ngarbage"]:
            with self.assertRaises(ValueError):
                ur.parse_sha256sums(text)

    def test_conflicting_entries_refused(self):
        with self.assertRaises(ValueError):
            ur.parse_sha256sums(f"{HEX_A}  visum\n{HEX_B}  visum\n")

    def test_exact_match(self):
        self.assertEqual(ur.verify_sha256(f"{HEX_A}  visum-linux-x86_64\n", "visum-linux-x86_64", HEX_A.upper()),
                         (True, None))
        self.assertEqual(ur.verify_sha256(f"{HEX_A} *./visum-linux-x86_64", "visum-linux-x86_64", HEX_A), (True, None))

    def test_mismatch(self):
        ok, reason = ur.verify_sha256(f"{HEX_A}  visum-linux-x86_64\n", "visum-linux-x86_64", HEX_B)
        self.assertFalse(ok)
        self.assertIn("mismatch", reason)

    def test_missing_entry(self):
        ok, reason = ur.verify_sha256(f"{HEX_A}  other\n", "visum-linux-x86_64", HEX_A)
        self.assertFalse(ok)
        self.assertIn("no SHA-256 entry", reason)
        self.assertFalse(ur.verify_sha256("", "visum-linux-x86_64", HEX_A)[0])

    def test_malformed_list_refuses_even_a_listed_file(self):
        ok, reason = ur.verify_sha256(f"{HEX_A}  visum-linux-x86_64\nbroken\n", "visum-linux-x86_64", HEX_A)
        self.assertFalse(ok)
        self.assertIn("unusable", reason)


class TestBinaryPlan(unittest.TestCase):
    def test_explicit_tag_shape(self):
        for tag in ["v1.2.3", "v1.2.3-rc.4"]:
            self.assertTrue(ur.EXPLICIT_TAG.match(tag))
        for tag in ["1.2.3", "v1.2", "v1.2.3-beta", "v1.2.3; rm", "main"]:
            self.assertFalse(ur.EXPLICIT_TAG.match(tag))

    def test_main_build_needs_clean_checkout_at_target(self):
        self.assertEqual(ur.main_build_precheck(False, "abc", "abc"), (True, None))
        self.assertFalse(ur.main_build_precheck(True, "abc", "abc")[0])
        ok, reason = ur.main_build_precheck(False, "abc", "def")
        self.assertFalse(ok)
        self.assertIn("not at the target", reason)

    def test_release_plan_order(self):
        steps = ur.binary_plan("release", "v1.0.0", "visum-linux-x86_64", "/b/visum", True, 90)
        self.assertEqual(len(steps), 10)
        order = ["CI is green", "download visum-linux-x86_64", "verify the SHA-256", "visum backup",
                 "keep collection passes out", "stage", "keep the installed binary as /b/visum.previous",
                 "os.replace", "config migrate", "visum state"]
        for step, key in zip(steps, order):
            self.assertIn(key, step)
            self.assertTrue(step.startswith("would "))

    def test_main_plan_builds_instead_of_downloading(self):
        with mock.patch.dict(os.environ, {}, clear=False):
            os.environ.pop("GOMAXPROCS", None)
            text = "\n".join(ur.binary_plan("main", "origin/main", "visum-linux-x86_64", "/b/visum", True, 90))
        self.assertIn("go build -trimpath -p 2 ./cmd/visum", text)
        self.assertNotIn("download", text)
        self.assertNotIn("SHA-256", text)

        with mock.patch.dict(os.environ, {"GOMAXPROCS": "4"}):
            text = "\n".join(ur.binary_plan("main", "origin/main", "visum-linux-x86_64", "/b/visum", True, 90))
        self.assertIn("go build -trimpath -p 4 ./cmd/visum", text)

    def test_go_jobs_defaults_to_two_and_respects_positive_gomaxprocs(self):
        self.assertEqual(ur.go_jobs({}), 2)
        for bad in ("", "0", "-3", "abc"):
            self.assertEqual(ur.go_jobs({"GOMAXPROCS": bad}), 2)
        self.assertEqual(ur.go_jobs({"GOMAXPROCS": "4"}), 4)

    def test_update_binary_main_caps_p_and_gomaxprocs(self):
        args = ur.argparse.Namespace(
            main=True, binary=True, checkout=".", remote="origin", repo="o/r", tag=None,
            install_path="/b/visum", visum=None, dry_run=False, wait=0, ignore_check=[],
        )
        seen = []

        def fake_run(cmd, cwd, env=None):
            seen.append((cmd, env))
            return 0, "", ""

        with mock.patch.object(ur, "select_artifact", return_value=("visum-linux-x86_64", None)), \
             mock.patch.object(ur, "git", side_effect=["/repo", "", "", "abc123456789", "abc123456789"]), \
             mock.patch.object(ur, "read_ci", return_value=(True, None)), \
             mock.patch.object(ur, "lock_root", return_value=None), \
             mock.patch.object(ur, "run", side_effect=fake_run), \
             mock.patch.object(ur, "must", return_value=""), \
             mock.patch.object(ur, "stage_and_swap", return_value=False), \
             mock.patch.object(ur, "binary_version", return_value="1.0.0"), \
             mock.patch.object(ur.os.path, "isfile", return_value=False):
            with mock.patch.dict(os.environ, {}, clear=False):
                os.environ.pop("GOMAXPROCS", None)
                report = {"steps": []}
                self.assertEqual(ur.update_binary(args, report), 0)
            self.assertEqual(seen[-1][0][:5], ["go", "build", "-trimpath", "-p", "2"])
            self.assertEqual(seen[-1][1]["GOMAXPROCS"], "2")

            with mock.patch.object(ur, "git", side_effect=["/repo", "", "", "abc123456789", "abc123456789"]):
                with mock.patch.dict(os.environ, {"GOMAXPROCS": "4"}):
                    report = {"steps": []}
                    self.assertEqual(ur.update_binary(args, report), 0)
            self.assertEqual(seen[-1][0][:5], ["go", "build", "-trimpath", "-p", "4"])
            self.assertEqual(seen[-1][1]["GOMAXPROCS"], "4")

    def test_first_install_skips_backup_and_previous(self):
        text = "\n".join(ur.binary_plan("release", "v1.0.0", "visum-linux-x86_64", "/b/visum", False, 90, locked=False))
        self.assertIn("skip the backup", text)
        self.assertNotIn(".previous", text)
        self.assertIn("would not keep collection passes out", text)

    def test_rollback_hint(self):
        self.assertIn("not replaced", ur.rollback_hint(False, True, "/b/visum", False))
        both = ur.rollback_hint(True, True, "/b/visum", True)
        self.assertIn("/b/visum.previous", both)
        self.assertIn("restore the backup", both)
        self.assertNotIn(".previous", ur.rollback_hint(True, True, "/b/visum", False))


if __name__ == "__main__":
    unittest.main()
