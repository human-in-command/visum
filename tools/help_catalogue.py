#!/usr/bin/env python3
"""Generate the help catalogue (cmd/visum/help_texts.json) from the argparse parser
of assistant/cli.py.

The catalogue is the single source of the native Go help. It carries i18n KEYS, not
texts: descriptions resolve through `cmd.<name>` / `grp.<path>`, option and positional
help through `arg.<command>.<name>` then `arg.<name>`, and the Go binary translates
them with its embedded locales (en and fr alike). Only a text without a key keeps its
literal, as the Python fallback does. Flags, metavars and public names come from the
parser walk: the catalogue stays parsing- and language-independent.

Usage:
    python3 tools/help_catalogue.py [--out cmd/visum/help_texts.json]
    python3 tools/help_catalogue.py --check        # rebuild in memory and compare
"""

import argparse
import json
import os
import sys
from pathlib import Path
from unittest import mock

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


class Catalogue:
    """Builds the catalogue: keys resolved against the English locale, public names against
    the parser itself."""

    def __init__(self):
        self.english = i18n.catalogue("en")
        # Reverse name tables: public word -> internal word, public flag -> internal flag.
        self.word_en_fr = {en: fr for fr, en in i18n.noms("commands").items()}
        self.flag_en_fr = {en: fr for fr, en in i18n.noms("options").items()}
        self.commands = {}
        self.missing_keys = []

    def has(self, key):
        return key in self.english

    def text_entry(self, key, literal):
        """One help text: its locale key when it exists, the literal fallback otherwise."""
        if key and key in self.english:
            return {"key": key}
        if literal:
            self.missing_keys.append(literal)
        return {"text": literal} if literal else {}

    def internal_word(self, public):
        return self.word_en_fr.get(public, public)

    def internal_flag(self, public):
        return self.flag_en_fr.get(public, public)

    def arg_key(self, internal_command, action):
        """The first `arg.*` key of one argument that the locale carries, command-scoped first,
        as `i18n.t_arg` tries them; None when none does (the literal fallback applies)."""
        names = ([self.internal_flag(flag).lstrip("-") for flag in action.option_strings]
                 if action.option_strings else [action.dest])
        for name in names:
            if internal_command and f"arg.{internal_command}.{name}" in self.english:
                return f"arg.{internal_command}.{name}"
            if f"arg.{name}" in self.english:
                return f"arg.{name}"
        return None

    def walk(self, parser, public_path, internal_path):
        """Walk the argparse tree recursively and fill `commands`."""
        subparsers_action = None
        for action in parser._actions:
            if isinstance(action, argparse._SubParsersAction):
                subparsers_action = action
                break

        key = " ".join(public_path)
        if subparsers_action is None:
            # Leaf: the internal name sits in the parser defaults; args carry `arg.*` keys.
            internal = parser.get_default("_nom") or " ".join(internal_path)
            entry = {
                "kind": "leaf",
                "description": self.text_entry(f"cmd.{internal}", parser.description or ""),
                "positionals": [],
                "options": [],
            }
            for action in parser._actions:
                if isinstance(action, argparse._SubParsersAction) or _is_global(action):
                    continue
                text = self.text_entry(self.arg_key(internal, action), _help_of(action))
                if action.option_strings:
                    item = {"flags": list(action.option_strings), "help": text}
                    item["metavar"] = _metavar_of(action)
                    item["required"] = bool(action.required)
                    item["optionalValue"] = action.nargs == "?"
                    item["variadicValue"] = action.nargs in ("*", "+")
                    entry["options"].append(_prune(item))
                else:
                    metavar = _metavar_of(action)
                    item = {"name": metavar if metavar else action.dest, "help": text}
                    # Not `action.required`: its value for `*` changed between two 3.12 releases.
                    item["required"] = action.nargs not in ("?", "*")
                    item["variadic"] = action.nargs in ("*", "+")
                    entry["positionals"].append(_prune(item))
            self.commands[key] = _prune(entry)
        else:
            # Group: one key per verb, the description of its subparser.
            group_key = "grp." + " ".join(internal_path)
            verbs = {}
            for name, subparser in subparsers_action.choices.items():
                sub_internal = internal_path + [self.internal_word(name)]
                leaf_name = subparser.get_default("_nom")
                if leaf_name or not any(isinstance(a, argparse._SubParsersAction)
                                        for a in subparser._actions):
                    verbs[name] = self.text_entry(f"cmd.{leaf_name}", subparser.description or "")
                else:
                    verbs[name] = self.text_entry("grp." + " ".join(sub_internal),
                                                  subparser.description or "")
                self.walk(subparser, public_path + [name], sub_internal)
            self.commands[key] = _prune({
                "kind": "group",
                "description": self.text_entry(group_key, parser.description or ""),
                "verbs": verbs,
            })


def build():
    """Build the catalogue in memory, with the English public names."""
    walker = Catalogue()
    with mock.patch.dict(os.environ, {"VISUM_LANG": "en"}):
        parser = cli.construire_parseur(cli.charger_commandes())
    # The subparsers of the root are the first-level objects.
    for action in parser._actions:
        if isinstance(action, argparse._SubParsersAction):
            for name, subparser in action.choices.items():
                walker.walk(subparser, [name], [walker.internal_word(name)])
    return {"version": 2, "commands": walker.commands}, walker


def main(argv=None):
    ap = argparse.ArgumentParser(description="Generate the help catalogue.")
    ap.add_argument("--out", default="cmd/visum/help_texts.json",
                    help="path of the JSON file to write (relative to the repository root)")
    ap.add_argument("--check", action="store_true",
                    help="check that the file exists and is up to date (exit 1 otherwise)")
    ap.add_argument("--report-missing", action="store_true",
                    help="list the locale keys the parser texts do not carry")
    args = ap.parse_args(argv)

    catalogue, walker = build()
    out = Path(args.out)
    if not out.is_absolute():
        out = REPO_ROOT / out

    if args.report_missing:
        for literal in sorted(set(walker.missing_keys)):
            print(f"no locale key for: {literal!r}")
        return 0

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
