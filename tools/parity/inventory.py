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
# ``("agenda", "block")`` covers ``agenda bloc lier``; ``("agenda", "blocks")`` does not match
# (``blocks`` != ``block``) and stays native. Entries of length 2 match two-word commands and any
# longer command starting with those two words; entries of length 3 match three-word commands
# (sub-groups such as ``wakeup pace set``).
DELEGATED_COMMANDS = {
    # agenda: writes and sub-commands stay with Python
    ("agenda", "block"),
    ("agenda", "confirm"),
    ("agenda", "create"),
    ("agenda", "decision"),
    ("agenda", "delete"),
    ("agenda", "meeting"),
    ("agenda", "modify"),
    ("agenda", "reply"),
    # message: writes and sender backfills stay with Python
    ("message", "confirm"),
    ("message", "refetch-source-class"),
    ("message", "sender"),
    ("message", "sender-backfill"),
    ("message", "backfill-bursts"),
    ("message", "qualify"),
    # channel: writes stay with Python
    ("channel", "attach-members"),
    ("channel", "set"),
    ("channel", "make-reactive"),
    # mail: every verb reads at the source connector
    ("mail", "search"),
    ("mail", "create"),
    ("mail", "dedupe"),
    ("mail", "thread"),
    ("mail", "refetch-bodies"),
    ("mail", "reply"),
    ("mail", "forward"),
    # learning: writes stay with Python
    ("learning", "ignore"),
    ("learning", "mark-done"),
    ("learning", "postpone"),
    ("learning", "reset"),
    # checkpoint: close is a write
    ("checkpoint", "close"),
    # wakeup: show/close are writes; pace set/stop are writes
    ("wakeup", "show"),
    ("wakeup", "close"),
    ("wakeup", "pace", "set"),
    ("wakeup", "pace", "stop"),
    # preflight: cancel/confirm/open are writes
    ("preflight", "cancel"),
    ("preflight", "confirm"),
    ("preflight", "open"),
    # proposal: decide and drop are writes
    ("proposal", "decide"),
    ("proposal", "drop"),
    # rule: writes stay with Python
    ("rule", "add"),
    ("rule", "attach"),
    ("rule", "confirm"),
    ("rule", "remove"),
    # follow: writes stay with Python
    ("follow", "remove"),
    ("follow", "set"),
    # style: writes stay with Python
    ("style", "import"),
    ("style", "refuse"),
    ("style", "resolve"),
    ("style", "seed"),
    ("style", "validate"),
    # delivery: resolve is a write
    ("delivery", "resolve"),
    # register: note is a write
    ("register", "note"),
    # repo: complete/qualify are writes
    ("repo", "complete"),
    ("repo", "qualify"),
}


def is_command_delegated(mots, native_objects):
    """Whether one command (its English mots) is delegated to Python.

    A command is delegated when its object is not in the Go pre-router, or when one of its word
    prefixes is in ``DELEGATED_COMMANDS`` (verbs without a native Go handler inside a native
    object).
    """
    if mots[0] not in native_objects:
        return True
    for i in range(2, len(mots) + 1):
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
