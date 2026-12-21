"""Isolation of the test suite from the machine it runs on (imported before any test by `tests/__init__.py`).

The tool tests read nothing from the real home folder: no configuration, no database, no token. At import time this module:
- points HOME and the XDG / Windows profile folders to a fresh temporary folder (removed at exit);
- removes the ASSISTANT_* / VISUM_* variables of the calling shell (a test that needs one sets it itself)."""
import atexit
import os
import shutil
import tempfile

TEMP = tempfile.mkdtemp(prefix="visum-tests-home-")
atexit.register(shutil.rmtree, TEMP, True)
for nom in list(os.environ):
    if nom.startswith(("ASSISTANT_", "VISUM_")):
        del os.environ[nom]
for nom, sous in (("HOME", ""), ("XDG_CONFIG_HOME", ".config"), ("XDG_DATA_HOME", ".local/share"),
                  ("XDG_STATE_HOME", ".local/state"), ("XDG_CACHE_HOME", ".cache"), ("USERPROFILE", ""),
                  ("APPDATA", "AppData/Roaming"), ("LOCALAPPDATA", "AppData/Local")):
    chemin = os.path.join(TEMP, sous) if sous else TEMP
    os.makedirs(chemin, exist_ok=True)
    os.environ[nom] = chemin
