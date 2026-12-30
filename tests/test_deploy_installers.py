"""Guardrails of the installers and timers in deploy/ (hardened in #1258).

Offline: reads the deploy files, and runs the shell installers in a throwaway HOME
where systemctl, loginctl and launchctl are fakes that only record their calls.
The PowerShell installer is checked as text, on every OS.
"""
import os
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DEPLOY = ROOT / "deploy"
LINUX = DEPLOY / "linux-systemd"
MACOS = DEPLOY / "macos"
WINDOWS = DEPLOY / "windows"
SEPARATE_USER = DEPLOY / "linux-systemd-separate-user"

JOBS = ("collecte", "teams", "sauvegarde", "sante")
NEEDS_SH = unittest.skipUnless(os.name == "posix" and shutil.which("sh"), "needs a POSIX sh")


def read(path):
    return path.read_text(encoding="utf-8")


class TestBackupTimer(unittest.TestCase):
    def test_missed_backup_is_caught_up(self):
        lines = [line.strip() for line in read(LINUX / "assistant-sauvegarde.timer").splitlines()]
        self.assertIn("Persistent=true", lines)
        self.assertNotIn("Persistent=false", lines)


@NEEDS_SH
class TestShellSyntax(unittest.TestCase):
    def test_sh_n(self):
        for script in (LINUX / "installer.sh", MACOS / "installer.sh"):
            with self.subTest(script=script.relative_to(ROOT).as_posix()):
                result = subprocess.run(["sh", "-n", str(script)], capture_output=True, text=True, timeout=30)
                self.assertEqual(result.returncode, 0, result.stderr)


class InstallerCase(unittest.TestCase):
    """A throwaway HOME and a PATH whose service managers are recording fakes."""

    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.tmp = Path(temp.name).resolve()
        self.home = self.tmp / "home"
        self.bin = self.tmp / "bin"
        self.calls = self.tmp / "calls.log"
        self.home.mkdir()
        self.bin.mkdir()
        for name in ("systemctl", "loginctl", "launchctl"):
            self.fake(self.bin / name, f'echo "{name} $*" >> "$CALLS"\n')

    def fake(self, path, body=""):
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("#!/bin/sh\n" + body, encoding="utf-8")
        path.chmod(0o755)
        return path

    def install(self, script, **extra):
        # A fresh environment: nothing from the caller (XDG_*, VISUM_BIN) reaches the script.
        env = {
            "HOME": str(self.home),
            "PATH": str(self.bin) + os.pathsep + os.environ.get("PATH", os.defpath),
            "CALLS": str(self.calls),
            **extra,
        }
        return subprocess.run(["sh", str(script)], cwd=self.tmp, env=env,
                              capture_output=True, text=True, timeout=30)

    def recorded_calls(self):
        return read(self.calls).splitlines() if self.calls.exists() else []


@NEEDS_SH
class TestLinuxInstaller(InstallerCase):
    def test_copies_units_prints_linger_note_and_enables_nothing(self):
        result = self.install(LINUX / "installer.sh")
        self.assertEqual(result.returncode, 0, result.stderr)

        expected = sorted(f"assistant-{job}.{kind}" for job in JOBS for kind in ("service", "timer"))
        target = self.home / ".config" / "systemd" / "user"
        self.assertEqual(sorted(p.name for p in target.iterdir()), expected)
        for name in expected:
            self.assertEqual((target / name).read_bytes(), (LINUX / name).read_bytes(), name)

        self.assertIn('loginctl enable-linger "$USER"', result.stdout)
        # Only a reload: no enable, no start, and lingering is left to the owner.
        self.assertEqual(self.recorded_calls(), ["systemctl --user daemon-reload"])


@NEEDS_SH
class TestMacosInstaller(InstallerCase):
    SCRIPT = MACOS / "installer.sh"

    def plists(self):
        return self.home / "Library" / "LaunchAgents"

    def test_relative_visum_bin_is_refused(self):
        # Executable, so that the refusal can only come from the path being relative.
        self.fake(self.tmp / "relative" / "visum")
        result = self.install(self.SCRIPT, VISUM_BIN="relative/visum")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("visum path must be absolute", result.stderr)
        self.assertIn("relative/visum", result.stderr)
        self.assertEqual(list(self.home.iterdir()), [], "a refused run writes nothing")
        self.assertEqual(self.recorded_calls(), [])

    def test_rerun_warns_about_rewritten_plists(self):
        visum = self.fake(self.tmp / "app" / "visum")
        names = sorted(f"local.assistant.{job}.plist" for job in JOBS)

        first = self.install(self.SCRIPT, VISUM_BIN=str(visum))
        self.assertEqual(first.returncode, 0, first.stderr)
        self.assertNotIn("warning:", first.stderr)
        self.assertEqual(sorted(p.name for p in self.plists().iterdir()), names)
        for name in names:
            text = read(self.plists() / name)
            self.assertIn(f"<string>{visum}</string>", text, name)
            self.assertNotIn("@VISUM@", text, name)
            self.assertNotIn("@LOGS@", text, name)

        second = self.install(self.SCRIPT, VISUM_BIN=str(visum))
        self.assertEqual(second.returncode, 0, second.stderr)
        for word in ("warning:", "EnvironmentVariables", "bootout", "bootstrap"):
            self.assertIn(word, second.stderr)
        # The advice is printed, never run.
        self.assertEqual(self.recorded_calls(), [])


class TestWindowsInstaller(unittest.TestCase):
    """Textual checks: no PowerShell needed."""

    def setUp(self):
        text = read(WINDOWS / "installer.ps1")
        # Code only: a guardrail described in the help or a comment does not count.
        text = re.sub(r"<#.*?#>", "", text, flags=re.DOTALL)
        self.code = "\n".join(line for line in text.splitlines() if not line.lstrip().startswith("#"))

    def test_rerun_keeps_the_enabled_state(self):
        query = re.search(r"\$existante\s*=\s*Get-ScheduledTask\b", self.code)
        state = re.search(
            r"\$desactiver\s*=\s*-not\s*\(\s*\$existante\s+-and\s+\$existante\.Settings\.Enabled\s*\)", self.code)
        register = re.search(r"\bRegister-ScheduledTask\b", self.code)
        self.assertIsNotNone(query)
        self.assertIsNotNone(state)
        self.assertIsNotNone(register)
        # The existing task is read before -Force replaces it.
        self.assertLess(query.start(), state.start())
        self.assertLess(state.start(), register.start())
        self.assertRegex(self.code, r"New-ScheduledTaskSettingsSet\s+-Disable:\$desactiver\b")
        self.assertNotRegex(self.code, r"-Disable(?![\w:])")
        # The only Enable-ScheduledTask is the advice in the final message.
        self.assertNotRegex(self.code, r"(?m)^\s*Enable-ScheduledTask\b")
        self.assertNotRegex(self.code, r"\|\s*Enable-ScheduledTask\b")

    def test_replaced_custom_action_is_warned(self):
        for pattern in (r"\$ancienne\.Count\s+-ne\s+1", r"\.Execute\s+-ne\s+\$Visum",
                        r"\.Arguments\s+-ne\s+\$t\.Args"):
            self.assertRegex(self.code, pattern)
        warning = re.search(r"\bWrite-Warning\b.*action is replaced", self.code)
        self.assertIsNotNone(warning)
        self.assertLess(warning.start(), self.code.index("Register-ScheduledTask"))


class TestSeparateUserReadme(unittest.TestCase):
    def setUp(self):
        self.text = read(SEPARATE_USER / "README.md")

    def test_setup_commands_carry_the_service_environment(self):
        prefix = ("sudo -u visum env HOME=/var/lib/visum ASSISTANT_CONF=/etc/visum/assistant.ini "
                  "ASSISTANT_DB=/var/lib/visum/assistant.db ASSISTANT_PIECES=/var/lib/visum/pieces visum ")
        lines = self.text.splitlines()
        self.assertIn(prefix + "connection --settings", lines)
        self.assertIn(prefix + "connection", lines)

    def test_no_obsolete_serve_warning(self):
        flat = " ".join(self.text.split()).lower()
        for stale in ("ships with the follow-up", "until that cli wiring lands", "unknown command"):
            self.assertNotIn(stale, flat)


if __name__ == "__main__":
    unittest.main()
