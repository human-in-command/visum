#!/usr/bin/env python3
"""Generate the help text catalogue (cmd/visum/help_texts.json) from the argparse
parser of assistant/cli.py.

The catalogue is the single source of the help texts rendered natively by the Go
binary. It covers every public command, including verbs still delegated to Python,
so the group help of a native object lists one phrase per verb even for verbs not
ported yet. Only non-empty and true fields are written, to keep the file small.

Usage:
    python3 tools/help_catalogue.py [--out cmd/visum/help_texts.json]
    python3 tools/help_catalogue.py --check        # rebuild in memory and compare
"""

import argparse
import json
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
if str(REPO_ROOT) not in sys.path:
    sys.path.insert(0, str(REPO_ROOT))

from assistant import i18n, cli  # noqa: E402  (import after sys.path insert)

# Global options handled by the Go binary itself: they do not belong in a per-command catalogue.
GLOBALS = {"--help", "--json", "--db", "--as"}


def _is_global(action):
    return any(flag in GLOBALS for flag in (action.option_strings or []))


def _help_of(action):
    return action.help if action.help not in (None, argparse.SUPPRESS) else ""


def _metavar_of(action):
    return action.metavar if action.metavar not in (None, argparse.SUPPRESS) else ""


def _prune(entry):
    """Drop empty strings and false flags: the catalogue stays small."""
    return {key: value for key, value in entry.items() if value not in ("", False, None)}


def _option_entry(action):
    """Turn one argparse option into a catalogue entry (English text)."""
    return _prune({
        "flags": list(action.option_strings or []),
        "help": _help_of(action),
        "metavar": _metavar_of(action),
        "required": bool(action.required),
        "optionalValue": action.nargs == "?",
        "variadicValue": action.nargs in ("*", "+"),
    })


def _positional_entry(action):
    """Turn one argparse positional into a catalogue entry; its public name is the metavar,
    the internal dest when argparse has none."""
    metavar = _metavar_of(action)
    return _prune({
        "name": metavar if metavar else action.dest,
        "help": _help_of(action),
        "required": bool(action.required),
        "variadic": action.nargs in ("*", "+"),
    })


def walk(parser, path, commands):
    """Walk the argparse tree recursively and fill `commands`."""
    subparsers_action = None
    for action in parser._actions:
        if isinstance(action, argparse._SubParsersAction):
            subparsers_action = action
            break

    key = " ".join(path)
    description = parser.description if parser.description not in (None, argparse.SUPPRESS) else ""

    if subparsers_action is None:
        # Leaf: the options and positionals of the command itself.
        options = []
        positionals = []
        for action in parser._actions:
            if isinstance(action, argparse._SubParsersAction) or _is_global(action):
                continue
            if action.option_strings:
                options.append(_option_entry(action))
            else:
                positionals.append(_positional_entry(action))
        commands[key] = _prune({
            "kind": "leaf",
            "description": description,
            "positionals": positionals,
            "options": options,
        })
    else:
        # Group: one phrase per verb (the description of its subparser).
        verbs = {}
        for name, subparser in subparsers_action.choices.items():
            phrase = (subparser.description
                      if subparser.description not in (None, argparse.SUPPRESS) else "")
            verbs[name] = phrase
            walk(subparser, path + [name], commands)
        commands[key] = _prune({
            "kind": "group",
            "description": description,
            "verbs": verbs,
        })


def build():
    """Build the catalogue in memory, with the English public texts."""
    import os

    os.environ["VISUM_LANG"] = "en"
    i18n.charger_depuis_config_silencieux()
    commandes = cli.charger_commandes()
    parser = cli.construire_parseur(commandes)
    commands = {}
    # The subparsers of the root are the first-level objects.
    for action in parser._actions:
        if isinstance(action, argparse._SubParsersAction):
            for name, subparser in action.choices.items():
                walk(subparser, [name], commands)
    return {"version": 1, "commands": commands}


def main(argv=None):
    ap = argparse.ArgumentParser(description="Generate the help text catalogue.")
    ap.add_argument("--out", default="cmd/visum/help_texts.json",
                    help="path of the JSON file to write (relative to the repository root)")
    ap.add_argument("--check", action="store_true",
                    help="check that the file exists and is up to date (exit 1 otherwise)")
    args = ap.parse_args(argv)

    catalogue = build()
    out = Path(args.out)
    if not out.is_absolute():
        out = REPO_ROOT / out

    if args.check:
        try:
            existing = json.loads(out.read_text(encoding="utf-8"))
        except FileNotFoundError:
            print(f"missing catalogue: {out}", file=sys.stderr)
            return 1
        if existing != catalogue:
            print(f"stale catalogue: regenerate {out}", file=sys.stderr)
            return 1
        print(f"catalogue up to date: {out} ({len(catalogue['commands'])} commands)")
        return 0

    out.write_text(json.dumps(catalogue, ensure_ascii=False, indent=1, sort_keys=True) + "\n",
                   encoding="utf-8")
    print(f"catalogue written: {out} ({len(catalogue['commands'])} commands)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
