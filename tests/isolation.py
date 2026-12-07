"""Isolation of the test suite from the machine it runs on (imported before anything from `assistant`).

Pure tests read nothing from the real home folder: no configuration (`~/.config/assistant/assistant.ini`), no database
(`~/.local/state/assistant/assistant.db`), no model, no token. At import time this module:
- points HOME and the XDG / Windows profile folders to a fresh temporary folder (removed at exit);
- removes the ASSISTANT_* / VISUM_* variables of the calling shell (a test that needs one sets it itself);
- records every file or database opened under the real home folder (outside this repository and the Python install),
  through an audit hook. `tests/test_zzz_isolation.py`, run last, fails if anything was recorded.

Imported by `tests/__init__.py` (runs as `python3 -m unittest tests.test_x`) and by `tests/test_000_isolation.py`
(first module of `python3 -m unittest discover -s tests`). Idempotent."""
import atexit
import os
try:
    import pwd
except ImportError:
    pwd = None
import shutil
import sys
import tempfile

_DRAPEAU = "_VISUM_TESTS_ISOLES"
RACINE = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
VRAI_HOME = os.path.realpath(pwd.getpwuid(os.getuid()).pw_dir if pwd is not None else os.path.expanduser("~"))
ACCES = []          # (événement, chemin) ouverts sous le vrai dossier personnel

if os.environ.get(_DRAPEAU) and sys.modules.get("_visum_isolation_etat"):
    _etat = sys.modules["_visum_isolation_etat"]
    TEMP, ACCES = _etat.TEMP, _etat.ACCES
else:
    if "assistant" in sys.modules:
        raise RuntimeError("tests/isolation.py must be imported before `assistant` (module-level paths would leak)")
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
    os.environ[_DRAPEAU] = "1"

    # Python code itself (repo, user site-packages, virtualenvs) and the OS temp dir
    # (which lives under USERPROFILE on Windows) are not user data.
    _PERMIS = tuple(os.path.normcase(os.path.realpath(p)) + os.sep for p in
                    [RACINE, os.path.join(VRAI_HOME, ".local", "lib"), sys.prefix, sys.base_prefix, TEMP, tempfile.gettempdir()]
                    + [p for p in sys.path if p and os.path.isdir(p) and os.path.realpath(p) != VRAI_HOME])
    _VRAI_HOME_NORM = os.path.normcase(VRAI_HOME)

    def _crochet(evenement, args):
        if evenement not in ("open", "sqlite3.connect", "os.listdir", "os.scandir") or not args:
            return
        chemin = args[0]
        if isinstance(chemin, bytes):
            chemin = chemin.decode(errors="replace")
        if not isinstance(chemin, str) or not chemin:
            return
        if chemin.startswith("file:"):
            chemin = chemin[5:].split("?", 1)[0]
        try:
            absolu = os.path.realpath(chemin)
        except (OSError, ValueError):
            return
        absolu_norm = os.path.normcase(absolu)
        if (absolu_norm == _VRAI_HOME_NORM or absolu_norm.startswith(_VRAI_HOME_NORM + os.sep)) and not (absolu_norm + os.sep).startswith(_PERMIS):
            ACCES.append((evenement, absolu))

    sys.addaudithook(_crochet)

    class _Etat:
        pass
    _etat = _Etat()
    _etat.TEMP, _etat.ACCES = TEMP, ACCES
    sys.modules["_visum_isolation_etat"] = _etat
