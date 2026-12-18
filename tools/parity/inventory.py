"""Inventory of the Visum CLI commands.

Generated from the code: the Python CLI declarations (``assistant.cli``) and the Go router
(``cmd/visum/main.go``). For every command it states whether the Go binary serves it natively or
delegates it to the Python implementation, and whether a scenario of
``tools/parity/scenarios.py`` covers it (enabled or not).

Go nativity is reported at the object (first word) level, as decided by the ``runArgs`` pre-router
in ``cmd/visum/main.go``: objects listed in its command switch are served by a native Go handler,
every other command line is handed unchanged to the Python implementation (``delegateToPython``).
Sub-command refinements inside a native object are not split in this first report.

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
        c["go_native"] = c["objet"] in native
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
        "  (Go nativity is decided at the object / first-word level by the runArgs pre-router of "
        "cmd/visum/main.go.)",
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
