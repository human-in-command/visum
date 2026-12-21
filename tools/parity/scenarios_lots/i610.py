"""Parity scenarios of #610: `--file` of `propose` and `register note`, read natively under the attachment path rules.

Every command runs in a throwaway folder, so a readable file is the data file of this folder, given by its absolute
path, and the refused path is the run folder itself (`--file .`, a directory: never a file to read). A missing file
with `register note` is already covered in `scenarios.py`, as is `--text` with `--file`; here are the same two on
`propose`, to a message and to a person, and the order of the refusals.
"""
import os

from ..scenario_blocks import _PARITY_DIR, _write

_REPLY_FILE = os.path.join(_PARITY_DIR, "data", "i610_reply.txt")
_VOLATILE = ("$.data.proposal.created_at",)
_FRESH_SEED = ("UPDATE passe SET mode='a_sec'",)
_MESSAGE = ("propose", "1", "--judgment", "no", "--reason", "x")
_PERSON = ("propose", "--person", "camille-dupont", "--judgment", "no", "--reason", "x")
_NOTE = ("register", "note", "1", "--judgment", "no", "--reason", "x")

SCENARIOS = (
    _write("propose-file-v41_populated", _MESSAGE + ("--file", _REPLY_FILE), "v41_populated", 0,
           "#610: the reply is read from the file, CRLF folded and the text stripped", _VOLATILE, seed=_FRESH_SEED),
    _write("propose-file-missing-v41_populated", _MESSAGE + ("--file", "missing.txt"), "v41_populated", 2,
           "#610: a missing file is a usage error, nothing written", seed=_FRESH_SEED),
    _write("propose-text-and-file-v41_populated", _MESSAGE + ("--text", "a", "--file", "missing.txt"),
           "v41_populated", 2, "#610: text and file together are a usage error", seed=_FRESH_SEED),
    _write("propose-file-directory-v41_populated", _MESSAGE + ("--file", "."), "v41_populated", 3,
           "#610: a path that is not a regular file is refused by the attachment rules", seed=_FRESH_SEED),
    _write("propose-file-unknown-message-v41_populated",
           ("propose", "99", "--judgment", "no", "--reason", "x", "--file", "."), "v41_populated", 5,
           "#610: an unknown message is answered before the file is read"),
    _write("propose-person-file-missing-v41_populated", _PERSON + ("--file", "missing.txt"), "v41_populated", 2,
           "#610: to a person too, a missing file is a usage error", seed=_FRESH_SEED),
    _write("propose-person-text-and-file-v41_populated", _PERSON + ("--text", "a", "--file", "missing.txt"),
           "v41_populated", 2, "#610: to a person too, text and file together are a usage error", seed=_FRESH_SEED),
    _write("register-note-file-v41_populated", _NOTE + ("--file", _REPLY_FILE), "v41_populated", 0,
           "#610: the note holds the text of the file", _VOLATILE),
    _write("register-note-file-directory-v41_populated", _NOTE + ("--file", "."), "v41_populated", 3,
           "#610: a path that is not a regular file is refused by the attachment rules"),
    _write("register-note-file-unknown-message-v41_populated",
           ("register", "note", "99", "--judgment", "no", "--reason", "x", "--file", "."), "v41_populated", 5,
           "#610: an unknown message is answered before the file is read"),
)
