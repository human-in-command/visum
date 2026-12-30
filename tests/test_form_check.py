"""Offline tests of tools/form_check.py: the two architecture rules, the reading of golangci-lint, and when the
check lets a push go. Git is real, in a temporary repository; golangci-lint is faked."""
import importlib.util
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parent.parent
spec = importlib.util.spec_from_file_location("form_check", ROOT / "tools" / "form_check.py")
fc = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fc)

LONG = "package core\n" + "// line\n" * fc.MAX_FILE_LINES


class TestRules(unittest.TestCase):
    def test_ceiling_is_the_one_of_the_architecture_test(self):
        source = (ROOT / "internal" / "architecture_test.go").read_text(encoding="utf-8")
        self.assertEqual(int(re.search(r"maxFileLines\s*=\s*(\d+)", source).group(1)), fc.MAX_FILE_LINES)

    def test_imports_are_the_declarations_only(self):
        source = ('// import "os"\npackage core\n\nimport "fmt"\n\nimport (\n\t// "os"\n\t"strings"\n\tx "os/exec"\n)\n\n'
                  'const s = `import "os"`\n')
        self.assertEqual(fc.go_imports(source), [("fmt", 4), ("strings", 8), ("os/exec", 9)])

    def test_os_is_refused_in_the_core_only(self):
        source = 'package x\n\nimport "os"\n'
        self.assertEqual(fc.file_findings("internal/core/a_test.go", source),
                         [("internal/core/a_test.go", 3, "core-imports-os", "imports os")])
        self.assertEqual(fc.file_findings("internal/store/a.go", source), [])

    def test_file_length(self):
        self.assertEqual([f[2] for f in fc.file_findings("internal/core/a.go", LONG)], ["file-length"])
        self.assertEqual(fc.file_findings("internal/core/a_test.go", LONG), [])
        self.assertEqual(fc.file_findings("internal/core/a.go", "x\n" * fc.MAX_FILE_LINES), [])

    def test_lint_findings_of_changed_files_only(self):
        output = ("../internal/core/a.go:12:1: Function 'f' is too long (130 > 120) (funlen)\n"
                  "func f() {\n"
                  "internal\\core\\a.go:40: cognitive complexity 30 of func `g` is high (> 25) (gocognit)\n"
                  "internal/core/other.go:1:1: Function 'h' is too long (130 > 120) (funlen)\n")
        self.assertEqual([(f[0], f[1], f[2]) for f in fc.lint_findings(output, ["internal/core/a.go"])],
                         [("internal/core/a.go", 12, "funlen"), ("internal/core/a.go", 40, "gocognit")])


class TestCheck(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = self.tmp.name
        self.said = []
        self.git("init", "-q")
        self.write("internal/core/old.go", LONG)
        self.base = self.commit()
        self.git("update-ref", "refs/remotes/origin/main", self.base)

    def tearDown(self):
        self.tmp.cleanup()

    def git(self, *args):
        return subprocess.run(["git", "-C", self.root, "-c", "user.name=t", "-c", "user.email=t@example.test",
                               "-c", "core.hooksPath=" + os.devnull] + list(args),
                              capture_output=True, text=True, check=True).stdout.strip()

    def write(self, path, content):
        full = Path(self.root) / path
        full.parent.mkdir(parents=True, exist_ok=True)
        full.write_text(content, encoding="utf-8")

    def commit(self):
        self.git("add", "-A")
        self.git("commit", "-q", "-m", "c")
        return self.git("rev-parse", "HEAD")

    def check(self, refs="", which=lambda _: None, run=None):
        return fc.check(self.root, refs, self.said.append, which=which, run=run)

    def test_untouched_files_are_not_checked(self):
        self.write("internal/core/new.go", "package core\n")
        self.commit()
        self.assertEqual(self.check(), 0)
        self.assertEqual(len(self.said), 1)
        self.assertIn("not installed", self.said[0])

    def test_finding_names_file_rule_and_fix(self):
        self.write("internal/core/new.go", 'package core\n\nimport "os"\n')
        head = self.commit()
        self.assertEqual(self.check("refs/heads/x %s refs/heads/x %s\n" % (head, "0" * 40)), 1)
        self.assertIn("internal/core/new.go:3: [core-imports-os] imports os\n    fix: ", "\n".join(self.said))

    def test_other_branch_and_deletion_are_not_checked(self):
        self.write("internal/core/new.go", 'package core\n\nimport "os"\n')
        self.commit()
        for local in (self.base, "0" * 40):
            self.assertEqual(self.check("refs/heads/y %s refs/heads/y %s\n" % (local, "0" * 40)), 0)

    def test_lint_runs_on_changed_packages_from_the_base(self):
        self.write("internal/core/new.go", "package core\n")
        self.commit()
        calls = []

        def run(command, **kwargs):
            calls.append(command)
            out = "internal/core/new.go:1:1: Function 'f' is too long (130 > 120) (funlen)\n"
            return subprocess.CompletedProcess(command, 1, out, "")

        self.assertEqual(self.check(which=lambda _: "lint", run=run), 1)
        self.assertIn("--new-from-rev=" + self.base, calls[0])
        self.assertEqual(calls[0][-1], "./internal/core")

    def test_go_jobs_defaults_to_two_and_respects_positive_gomaxprocs(self):
        self.assertEqual(fc.go_jobs({}), 2)
        for bad in ("", "0", "-3", "abc"):
            self.assertEqual(fc.go_jobs({"GOMAXPROCS": bad}), 2)
        self.assertEqual(fc.go_jobs({"GOMAXPROCS": "4"}), 4)

    def test_lint_caps_concurrency_and_gomaxprocs(self):
        self.write("internal/core/new.go", "package core\n")
        self.commit()
        seen = []

        def run(command, **kwargs):
            seen.append((command, kwargs["env"]["GOMAXPROCS"]))
            return subprocess.CompletedProcess(command, 0, "", "")

        with mock.patch.dict(os.environ, {}, clear=False):
            os.environ.pop("GOMAXPROCS", None)
            self.assertEqual(self.check(which=lambda _: "lint", run=run), 0)
        self.assertIn("--concurrency=2", seen[-1][0])
        self.assertEqual(seen[-1][1], "2")

        with mock.patch.dict(os.environ, {"GOMAXPROCS": "4"}):
            self.assertEqual(self.check(which=lambda _: "lint", run=run), 0)
        self.assertIn("--concurrency=4", seen[-1][0])
        self.assertEqual(seen[-1][1], "4")

    def test_a_folder_with_its_own_go_module_is_left_out_of_the_limits(self):
        self.write("bridges/x/go.mod", "module x\n")
        self.write("bridges/x/internal/a.go", "package a\n")
        self.commit()
        self.assertEqual(self.check(which=lambda _: "lint", run=lambda *a, **k: self.fail("nothing to check")), 0)
        self.assertEqual(self.said, [])

    def test_lint_that_fails_or_drags_lets_the_push_go(self):
        self.write("internal/core/new.go", "package core\n")
        self.commit()

        def broken(command, **kwargs):
            return subprocess.CompletedProcess(command, 3, "", "unsupported version of the configuration\n")

        def slow(command, **kwargs):
            raise subprocess.TimeoutExpired(command, kwargs["timeout"])

        for run, told in ((broken, "unsupported version"), (slow, "function limits not checked")):
            self.said.clear()
            self.assertEqual(self.check(which=lambda _: "lint", run=run), 0)
            self.assertEqual(len(self.said), 1)
            self.assertIn(told, self.said[0])


class TestCommandLine(unittest.TestCase):
    """The script as a process. The long file sits in a module of its own, so golangci-lint never runs."""

    setUp = TestCheck.setUp
    tearDown = TestCheck.tearDown
    git = TestCheck.git
    write = TestCheck.write
    commit = TestCheck.commit

    def command(self, *args):
        return [sys.executable, str(ROOT / "tools" / "form_check.py")] + list(args)

    def add_long_file(self):
        self.write("bridges/x/go.mod", "module x\n")
        self.write("bridges/x/a.go", LONG)
        return self.commit()

    def run_script(self, *args, refs=""):
        return subprocess.run(self.command(*args), cwd=self.root, input=refs, capture_output=True, text=True,
                              timeout=30)

    def test_base_replaces_origin_main(self):
        head = self.add_long_file()
        self.assertEqual(self.run_script("--base", self.base).returncode, 1)
        done = self.run_script("--base", head)
        self.assertEqual((done.returncode, done.stderr), (0, ""))

    def test_base_that_does_not_exist_is_named(self):
        done = self.run_script("--base", "no-such-ref")
        self.assertEqual(done.returncode, 0)
        self.assertIn("no common commit with no-such-ref", done.stderr)

    def test_base_does_not_wait_for_stdin(self):
        self.add_long_file()
        with subprocess.Popen(self.command("--base", self.base), cwd=self.root, stdin=subprocess.PIPE,
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as process:
            try:
                self.assertEqual(process.wait(timeout=30), 1)  # stdin is still open: no end of file was sent
            finally:
                process.kill()

    def test_without_option_the_refs_of_stdin_are_read_against_origin_main(self):
        head = self.add_long_file()
        line = "refs/heads/x %s refs/heads/x %s\n"
        self.assertEqual(self.run_script(refs=line % (head, "0" * 40)).returncode, 1)
        done = self.run_script(refs=line % (self.base, "0" * 40))
        self.assertEqual(done.returncode, 0)
        self.assertIn("not the checked-out commit", done.stderr)

    def test_wrong_option_exits_2(self):
        for args in (("--nope",), ("--base",), ("--bas", "HEAD")):
            done = self.run_script(*args)
            self.assertEqual(done.returncode, 2, args)
            self.assertIn("usage:", done.stderr)


@unittest.skipUnless(shutil.which("sh"), "no POSIX shell")
class TestHook(unittest.TestCase):
    """The hook itself, with stand-ins for both checks: the leak gate goes first and its refusal is final."""

    def run_hook(self, gate_exit, form_exit, broken=()):
        with tempfile.TemporaryDirectory() as tmp:
            subprocess.run(["git", "init", "-q", tmp], check=True)
            tools = Path(tmp) / "tools"
            tools.mkdir()
            for name, code in (("leak_gate", gate_exit), ("form_check", form_exit)):
                (tools / (name + ".py")).write_text(
                    "import sys\nprint('%s', sys.stdin.read().strip())\nsys.exit(%d)\n" % (name, code),
                    encoding="utf-8")
            stubs = Path(tmp) / "stubs"  # interpreters that are found and run nothing, like the Store's
            stubs.mkdir()
            for name in broken:
                (stubs / name).write_text("#!/bin/sh\nexit 49\n", encoding="utf-8", newline="\n")
                (stubs / name).chmod(0o755)
            env = dict(os.environ, PATH=str(stubs) + os.pathsep + os.environ["PATH"])
            return subprocess.run(["sh", str(ROOT / ".githooks" / "pre-push"), "origin"], cwd=tmp, env=env,
                                  input="a b c d\n", capture_output=True, text=True)

    @unittest.skipUnless(shutil.which("python") or shutil.which("py"), "no other interpreter to pass on to")
    def test_an_interpreter_that_runs_nothing_is_passed_over(self):
        done = self.run_hook(0, 0, broken=("python3",))
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertEqual(done.stdout.split("\n")[:-1], ["leak_gate a b c d", "form_check a b c d"])

    def test_with_no_interpreter_the_push_is_refused(self):
        done = self.run_hook(0, 0, broken=("python3", "python", "py"))
        self.assertNotEqual(done.returncode, 0)
        self.assertEqual(done.stdout, "")

    def test_a_leak_gate_refusal_stays_and_nothing_else_runs(self):
        done = self.run_hook(1, 0)
        self.assertEqual((done.returncode, done.stdout.split("\n")[:-1]), (1, ["leak_gate a b c d"]))

    def test_the_form_check_runs_after_with_the_same_refs(self):
        for code in (0, 1):
            done = self.run_hook(0, code)
            self.assertEqual(done.returncode, code)
            self.assertEqual(done.stdout.split("\n")[:-1], ["leak_gate a b c d", "form_check a b c d"])


if __name__ == "__main__":
    unittest.main()
