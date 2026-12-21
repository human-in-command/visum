"""The separate-user systemd units (deploy/linux-systemd-separate-user/) keep their hardening.

Pure: reads the unit files, parses them as INI with list-valued repeated keys,
asserts the required directives; no subprocess, no systemd, no network.
"""
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
UNIT_DIR = ROOT / "deploy" / "linux-systemd-separate-user"
DEFAULT_UNIT_DIR = ROOT / "deploy" / "linux-systemd"


def read_unit(path):
    """Parse a unit file: {section: {key: [values]}}; repeated keys are kept."""
    sections = {}
    section = None
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line or line.startswith(("#", ";")):
            continue
        if line.startswith("[") and line.endswith("]"):
            section = line[1:-1]
            sections.setdefault(section, {})
            continue
        if section is None or "=" not in line:
            raise ValueError(f"{path.name}: unexpected line: {line!r}")
        key, _, value = line.partition("=")
        sections[section].setdefault(key.strip(), []).append(value.strip())
    return sections


class TestSocket(unittest.TestCase):
    def setUp(self):
        self.unit = read_unit(UNIT_DIR / "visum.socket")

    def test_socket_section(self):
        self.assertIn("Socket", self.unit)
        self.assertIn("Unit", self.unit)

    def test_directives(self):
        s = self.unit["Socket"]
        self.assertEqual(s["ListenStream"], ["/run/visum/visum.sock"])
        self.assertEqual(s["SocketUser"], ["visum"])
        self.assertEqual(s["SocketGroup"], ["visum-clients"])
        self.assertEqual(s["SocketMode"], ["0660"])
        self.assertEqual(s["DirectoryMode"], ["0750"])
        self.assertEqual(s["Accept"], ["no"])


class TestService(unittest.TestCase):
    def setUp(self):
        self.unit = read_unit(UNIT_DIR / "visum.service")

    def test_exec_start(self):
        self.assertEqual(
            self.unit["Service"]["ExecStart"],
            ["/usr/local/bin/visum serve --socket /run/visum/visum.sock"],
        )

    def test_identity(self):
        s = self.unit["Service"]
        self.assertEqual(s["User"], ["visum"])
        self.assertEqual(s["Group"], ["visum"])
        self.assertEqual(s["UMask"], ["0077"])

    def test_requires_socket(self):
        u = self.unit["Unit"]
        self.assertIn("visum.socket", u["Requires"])
        self.assertIn("visum.socket", u["After"])

    def test_directories_only(self):
        s = self.unit["Service"]
        self.assertEqual(s["StateDirectory"], ["visum"])
        self.assertEqual(s["StateDirectoryMode"], ["0700"])
        self.assertEqual(s["ConfigurationDirectory"], ["visum"])
        self.assertEqual(s["ConfigurationDirectoryMode"], ["0700"])
        # No literal ReadWritePaths: the directories above are the only
        # writable paths under ProtectSystem=strict.
        self.assertNotIn("ReadWritePaths", s)

    def test_hardening(self):
        s = self.unit["Service"]
        for key in ("NoNewPrivileges", "ProtectSystem", "ProtectHome", "PrivateTmp",
                    "PrivateDevices", "ProtectKernelTunables", "ProtectKernelModules",
                    "ProtectControlGroups", "LockPersonality", "RestrictSUIDSGID",
                    "SystemCallArchitectures"):
            self.assertIn(key, s, key)
        self.assertEqual(s["NoNewPrivileges"], ["true"])
        self.assertEqual(s["ProtectSystem"], ["strict"])
        self.assertEqual(s["ProtectHome"], ["true"])
        self.assertEqual(s["PrivateTmp"], ["true"])
        self.assertEqual(s["PrivateDevices"], ["true"])
        self.assertEqual(s["SystemCallArchitectures"], ["native"])

    def test_visum_paths(self):
        """Visum reads no /etc or /var/lib path by itself: the unit must point
        ASSISTANT_CONF, ASSISTANT_DB and ASSISTANT_PIECES at its directories."""
        env = self.unit["Service"]["Environment"]
        self.assertEqual(env, [
            "ASSISTANT_CONF=/etc/visum/assistant.ini",
            "ASSISTANT_DB=/var/lib/visum/assistant.db",
            "ASSISTANT_PIECES=/var/lib/visum/pieces",
        ])

    def test_address_families(self):
        families = self.unit["Service"]["RestrictAddressFamilies"]
        self.assertEqual(len(families), 1)
        self.assertEqual(sorted(families[0].split()),
                         ["AF_INET", "AF_INET6", "AF_UNIX"])


class TestDefaultModeUntouched(unittest.TestCase):
    def test_no_user_in_default_units(self):
        units = sorted(DEFAULT_UNIT_DIR.glob("*.service")) + sorted(DEFAULT_UNIT_DIR.glob("*.timer"))
        self.assertTrue(units)
        for path in units:
            self.assertNotIn("User=", path.read_text(encoding="utf-8"), path.name)


if __name__ == "__main__":
    unittest.main()
