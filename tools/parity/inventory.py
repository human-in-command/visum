"""Inventory of the Visum CLI commands.

Generated from the code: the Python CLI declarations (``assistant.cli``) and the Go router
(``cmd/visum/main.go``). For every command it states whether the Go binary serves it natively or
delegates it to the Python implementation, and whether a scenario of
``tools/parity/scenarios.py`` covers it (enabled or not).

Go nativity is reported at the command level: an object listed in the ``runArgs`` pre-router of
``cmd/visum/main.go`` is served by a native Go handler, but individual verbs within that object
may still be handed to Python (``decl.native == nil`` in ``runGroup``, or explicit
``pythonDelegate`` calls in custom runners such as ``wakeup`` or ``checkpoint``). Commands whose
object is not in the pre-router are always delegated.

Report only: printing the inventory never fails on missing coverage. Standard library only.
"""
import os
import re
import sys

_TOOLS = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
_REPO_ROOT = os.path.dirname(_TOOLS)
for _path in (_TOOLS, _REPO_ROOT):
    if _path not in sys.path:
        sys.path.insert(0, _path)

from assistant import cli, i18n  # noqa: E402
from parity import scenarios  # noqa: E402

_MAIN_GO = os.path.join(_REPO_ROOT, "cmd", "visum", "main.go")


def go_native_objects(path=_MAIN_GO):
    """The objects the Go binary serves natively: the cases of the command switch in ``runArgs``.

    Every other command line is handed unchanged to the Python implementation
    (``delegateToPython``). Pure: it reads the source, it never executes it.
    """
    with open(path, encoding="utf-8") as f:
        src = f.read()
    objects = set(re.findall(r'case "([a-z][a-z0-9-]*)":', src))
    objects.discard("version")
    objects.discard("help")
    return objects


# Commands (English word tuples) that are delegated to Python even though their object is served
# natively by Go. A tuple matches a command when it is a prefix of the command's mots:
# ``("agenda", "block", "remove")`` covers only ``agenda block remove`` (link and propose-removal are native Go, #476);
# ``("agenda", "blocks")`` stays native. Entries of length 2 match two-word commands and any
# longer command starting with those two words; entries of length 3 match three-word commands
# (sub-groups such as ``wakeup pace set``); an entry of length 1 is a one-word command (``send``).
DELEGATED_COMMANDS = {
    # agenda: the writes are native on Microsoft 365 and Google Calendar (#475); Python's: any other connector, an
    # event read again at a connector that is not Go's, a non-ASCII pre-flight reference
    ("agenda", "block", "remove"),
    ("agenda", "create"),
    ("agenda", "delete"),
    ("agenda", "meeting"),
    ("agenda", "modify"),
    ("agenda", "reply"),
    # message: all verbs are native Go — confirm and sender (#453), sender-backfill (#479),
    # refetch-source-class (#478), qualify, backfill-bursts (#606)
    # collection: every verb is native Go — state and backfill-accounts (#456), seed (#468 PR 1) and
    # history (#468 PR 2)
    # channel: set and make-reactive are native Go (#452), attach-members too (#479)
    # mail: the source reads and backfills are native Go (#478), dedupe is native Go (#457); the writes are native too
    # (#477) on IMAP, Gmail, Microsoft 365 and the trial database, Python keeps any other connector
    ("mail", "create"),
    ("mail", "reply"),
    ("mail", "forward"),
    # proposal: all verbs are native Go (#401, #455, #605)
    # react: native Go (#474) — guards, --dry-run and the real write (reservation, connector, journal, closure) on
    # the trial database and the connectors that can react; a source Go cannot answer for, a member guard written by
    # name, a bridge approval and an unclassifiable member reread stay with Python
    ("react",),
    # send: in part, see PARTLY_NATIVE_COMMANDS
    ("send",),
    # style: all verbs are native Go (#401, #445, #446)
    # repo: complete and qualify are native Go (#451)
}

# Delegated commands ported piece by piece: Go serves some of their cases and hands the others to
# Python. They stay in ``DELEGATED_COMMANDS`` until the last case is native, yet their native cases
# already have enabled scenarios. Both entries go together.
PARTLY_NATIVE_COMMANDS = {
    ("agenda", "block", "remove"),
    ("agenda", "create"),
    ("agenda", "delete"),
    ("agenda", "meeting"),
    ("agenda", "modify"),
    ("agenda", "reply"),
    ("react",),  # native Go guards, --dry-run and real write (#474 PR 2); the residual cases above stay Python's
    # a reply is native (#473): its checks, refusals and --dry-run, its reservation, its one write and its completion,
    # on the chat connectors routed by the channel, on Microsoft 365 or a mail connector when it is the active one, and
    # on the trial database (reserved, refused, released), with inline images and a switch of mark backed by an
    # approval, and the report of an automatic send over the bridge or to the notes chat. Python's: a first message
    # (--person, or a proposal without a message), any other connector, a dry run whose switch of mark needs a
    # verified approval, and a report for the notes chat of a connector Go does not write
    ("send",),
    ("mail", "create"),
    ("mail", "reply"),
    ("mail", "forward"),
}


def is_command_delegated(mots, native_objects):
    """Whether one command (its English mots) is delegated to Python.

    A command is delegated when its object is not in the Go pre-router, or when one of its word
    prefixes is in ``DELEGATED_COMMANDS`` (verbs without a native Go handler inside a native
    object).
    """
    if mots[0] not in native_objects:
        return True
    for i in range(1, len(mots) + 1):
        if tuple(mots[:i]) in DELEGATED_COMMANDS:
            return True
    return False


def python_commands():
    """Every CLI command declared in Python.

    Each entry: the French internal name, its English name (each word translated through the
    names table), its words, and its object (first word: the level at which the Go router decides
    native vs delegated).
    """
    out = []
    for nom_fr in sorted(cli.charger_commandes()):
        mots = tuple(i18n.nom_en("commands", m) for m in nom_fr.split())
        out.append({
            "nom_fr": nom_fr,
            "nom_en": " ".join(mots),
            "mots": mots,
            "objet": mots[0],
        })
    return out


def _scenario_words(scenario):
    """The command words of a scenario: its argv without the options (global or of the command)."""
    return tuple(a for a in scenario.argv if not a.startswith("-"))


def build_inventory():
    """Every Python command with its Go nativity and its scenario coverage (enabled or not)."""
    native = go_native_objects()
    scenario_words = [_scenario_words(s) for s in scenarios.SCENARIOS]
    enabled = {s.id for s in scenarios.SCENARIOS if s.enabled}
    inventory = []
    for c in python_commands():
        mots = c["mots"]
        covering = [s for s, words in zip(scenarios.SCENARIOS, scenario_words)
                    if len(words) >= len(mots) and words[:len(mots)] == mots]
        c["go_native"] = not is_command_delegated(mots, native)
        c["scenario_enabled"] = any(s.id in enabled for s in covering)
        c["scenario_disabled"] = any(s.id not in enabled for s in covering)
        c["covered"] = bool(covering)
        inventory.append(c)
    return inventory


def render_report(inventory):
    total = len(inventory)
    native = [c for c in inventory if c["go_native"]]
    delegated = [c for c in inventory if not c["go_native"]]
    covered = [c for c in inventory if c["covered"]]
    covered_enabled = [c for c in covered if c["scenario_enabled"]]
    covered_disabled = [c for c in covered if c["scenario_disabled"]]
    not_covered = [c for c in inventory if not c["covered"]]
    native_without = [c for c in native if not c["covered"]]
    lines = [
        "Visum CLI command inventory",
        "===========================",
        "",
        "Totals",
        "------",
        "  commands declared in Python: %d" % total,
        "  served natively by Go:       %d" % len(native),
        "  delegated to Python:         %d" % len(delegated),
        "",
        "  (Go nativity is decided per command: objects listed in the runArgs pre-router of "
        "cmd/visum/main.go are served by a native Go handler, but individual verbs within a "
        "native object may still be delegated to Python when they have no native handler.)",
        "",
        "Scenario coverage (tools/parity/scenarios.py)",
        "---------------------------------------------",
        "  covered by an enabled scenario:  %d" % len(covered_enabled),
        "  covered by a disabled scenario:  %d" % len(covered_disabled),
        "  not covered by any scenario:     %d" % len(not_covered),
        "",
        "Go native commands without a scenario",
        "-------------------------------------",
    ]
    if native_without:
        for c in native_without:
            lines.append("  - %s" % c["nom_en"])
    else:
        lines.append("  none: every command served natively by Go is covered by a scenario")
    lines.append("")
    return "\n".join(lines)


def main(argv=None, out=None):
    out = out or sys.stdout
    out.write(render_report(build_inventory()))
    out.write("\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
