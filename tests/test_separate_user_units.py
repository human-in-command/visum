"""The separate-user systemd units (deploy/linux-systemd-separate-user/) keep their hardening.

Pure: reads the unit files, parses them as INI with list-valued repeated keys,
asserts the required directives; no subprocess, no systemd, no network.
"""
import unittest
from pathlib import Path

RACINE = Path(__file__).resolve().parent.parent
DOSSIER = RACINE / "deploy" / "linux-systemd-separate-user"
DOSSIER_DEFAUT = RACINE / "deploy" / "linux-systemd"


def lire_unite(chemin):
    """Parse a unit file: {section: {key: [values]}}; repeated keys are kept."""
    sections = {}
    section = None
    for ligne in chemin.read_text(encoding="utf-8").splitlines():
        ligne = ligne.strip()
        if not ligne or ligne.startswith(("#", ";")):
            continue
        if ligne.startswith("[") and ligne.endswith("]"):
            section = ligne[1:-1]
            sections.setdefault(section, {})
            continue
        if section is None or "=" not in ligne:
            raise ValueError(f"{chemin.name}: ligne inattendue: {ligne!r}")
        cle, _, valeur = ligne.partition("=")
        sections[section].setdefault(cle.strip(), []).append(valeur.strip())
    return sections


class TestSocket(unittest.TestCase):
    def setUp(self):
        self.unite = lire_unite(DOSSIER / "visum.socket")

    def test_section_socket(self):
        self.assertIn("Socket", self.unite)
        self.assertIn("Unit", self.unite)

    def test_directives(self):
        s = self.unite["Socket"]
        self.assertEqual(s["ListenStream"], ["/run/visum/visum.sock"])
        self.assertEqual(s["SocketUser"], ["visum"])
        self.assertEqual(s["SocketGroup"], ["visum-clients"])
        self.assertEqual(s["SocketMode"], ["0660"])
        self.assertEqual(s["DirectoryMode"], ["0750"])
        self.assertEqual(s["Accept"], ["no"])


class TestService(unittest.TestCase):
    def setUp(self):
        self.unite = lire_unite(DOSSIER / "visum.service")

    def test_exec_start(self):
        self.assertEqual(
            self.unite["Service"]["ExecStart"],
            ["/usr/local/bin/visum serve --socket /run/visum/visum.sock"],
        )

    def test_identite(self):
        s = self.unite["Service"]
        self.assertEqual(s["User"], ["visum"])
        self.assertEqual(s["Group"], ["visum"])
        self.assertEqual(s["UMask"], ["0077"])

    def test_requiert_le_socket(self):
        u = self.unite["Unit"]
        self.assertIn("visum.socket", u["Requires"])
        self.assertIn("visum.socket", u["After"])

    def test_durees_seules(self):
        s = self.unite["Service"]
        self.assertEqual(s["StateDirectory"], ["visum"])
        self.assertEqual(s["StateDirectoryMode"], ["0700"])
        self.assertEqual(s["ConfigurationDirectory"], ["visum"])
        self.assertEqual(s["ConfigurationDirectoryMode"], ["0700"])
        self.assertEqual(s["ReadWritePaths"], [])

    def test_durcissement(self):
        s = self.unite["Service"]
        for cle in ("NoNewPrivileges", "ProtectSystem", "ProtectHome", "PrivateTmp",
                    "PrivateDevices", "ProtectKernelTunables", "ProtectKernelModules",
                    "ProtectControlGroups", "LockPersonality", "RestrictSUIDSGID",
                    "SystemCallArchitectures"):
            self.assertIn(cle, s, cle)
        self.assertEqual(s["NoNewPrivileges"], ["true"])
        self.assertEqual(s["ProtectSystem"], ["strict"])
        self.assertEqual(s["ProtectHome"], ["true"])
        self.assertEqual(s["PrivateTmp"], ["true"])
        self.assertEqual(s["PrivateDevices"], ["true"])
        self.assertEqual(s["SystemCallArchitectures"], ["native"])

    def test_chemins_visum(self):
        """Visum reads no /etc or /var/lib path by itself: the unit must point
        ASSISTANT_CONF, ASSISTANT_DB and ASSISTANT_PIECES at its directories."""
        env = self.unite["Service"]["Environment"]
        self.assertEqual(env, [
            "ASSISTANT_CONF=/etc/visum/assistant.ini",
            "ASSISTANT_DB=/var/lib/visum/assistant.db",
            "ASSISTANT_PIECES=/var/lib/visum/pieces",
        ])

    def test_familles_d_adresses(self):
        familles = self.unite["Service"]["RestrictAddressFamilies"]
        self.assertEqual(len(familles), 1)
        self.assertEqual(sorted(familles[0].split()),
                         ["AF_INET", "AF_INET6", "AF_UNIX"])


class TestModeParDefautIntact(unittest.TestCase):
    def test_aucun_user_dans_les_unites_par_defaut(self):
        unites = sorted(DOSSIER_DEFAUT.glob("*.service")) + sorted(DOSSIER_DEFAUT.glob("*.timer"))
        self.assertTrue(unites)
        for chemin in unites:
            self.assertNotIn("User=", chemin.read_text(encoding="utf-8"), chemin.name)


if __name__ == "__main__":
    unittest.main()
