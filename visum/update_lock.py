"""A collection pass and an update of the code never overlap (visum#177).

Read before anything of `assistant` is imported, so that a pass never loads a mix of old and new files; it therefore
imports the standard library only. Two shared locks (`flock`) on directories of the installation, so no file is written:
the package directory is the gate, taken just long enough to enter; the installation root is held until the process ends.
`tools/update_runtime.py` takes both exclusively: the gate stops new passes, which wait there, then the root waits for
those already running. The system frees them when a process dies. Windows has no `flock`: no protection there.
"""
import os

try:
    import fcntl
except ImportError:         # Windows
    fcntl = None

PACKAGE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(PACKAGE)


def is_pass(argv):
    """Is this command line a collection pass (pure)? Another command that merely contains the word only waits too."""
    return "collect" in argv


def hold(argv):
    """Waits for a running update, then holds the installation until the process ends -> the descriptor, or None.
    A lock that cannot be taken never prevents a pass."""
    if fcntl is None or not is_pass(argv):
        return None
    gate = None
    try:
        gate = os.open(PACKAGE, os.O_RDONLY)
        fcntl.flock(gate, fcntl.LOCK_SH)
        root = os.open(ROOT, os.O_RDONLY)
        fcntl.flock(root, fcntl.LOCK_SH)
        return root
    except OSError:
        return None
    finally:
        if gate is not None:
            os.close(gate)
