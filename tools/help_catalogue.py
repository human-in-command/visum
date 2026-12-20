#!/usr/bin/env python3
"""Génère le catalogue des textes d'aide (cmd/visum/help_texts.json) à partir du
parseur argparse de assistant/cli.py.

Le catalogue est la source unique des textes d'aide affichés par le rendu natif Go.
Il couvre toutes les commandes déclarées, y compris celles encore déléguées à Python,
afin que l'aide de groupe d'une commande native liste une phrase par verbe même pour
les verbes non encore portés.

Usage:
    python3 tools/help_catalogue.py [--out cmd/visum/help_texts.json]
    python3 tools/help_catalogue.py --check        # régénère en mémoire et compare
"""

import argparse
import json
import sys

REPO_ROOT = sys.path[0] + "/.." if sys.path[0] == "tools" else "."
if REPO_ROOT not in sys.path:
    sys.path.insert(0, REPO_ROOT)

from assistant import i18n, cli  # noqa: E402  (import after sys.path insert)

# Options globales gérées par le binaire Go lui-même : elles n'ont pas leur place
# dans le catalogue par commande.
GLOBALS = {"--help", "--json", "--db", "--as"}


def _is_global(action):
    return any(flag in GLOBALS for flag in (action.option_strings or []))


def _action_entry(action):
    """Convertit une action argparse en entrée de catalogue (texte déjà en anglais)."""
    flags = list(action.option_strings or [])
    help_text = action.help if action.help not in (None, argparse.SUPPRESS) else ""
    metavar = action.metavar if action.metavar not in (None, argparse.SUPPRESS) else ""
    nargs = action.nargs
    action_type = type(action).__name__
    is_flag = action_type in ("StoreTrueAction", "StoreFalseAction", "CountAction",
                              "HelpAction", "VersionAction", "_HelpAction")
    is_repeatable = action_type == "append"
    is_optional_value = nargs == "?"
    is_variadic_value = nargs in ("*", "+")
    choices = _choices_of(action)
    return {
        "flags": flags,
        "dest": action.dest,
        "help": help_text,
        "metavar": metavar,
        "required": bool(action.required),
        "flag": is_flag,
        "repeatable": is_repeatable,
        "optionalValue": is_optional_value,
        "variadicValue": is_variadic_value,
        "choices": choices,
    }


def _choices_of(action):
    if action.choices is None:
        return None
    # Certains choix sont des nombres (ids de règle) : le catalogue ne porte que des chaînes.
    valeurs = action.choices.keys() if isinstance(action.choices, dict) else action.choices
    return sorted(str(v) for v in valeurs)


def _positional_entry(action):
    help_text = action.help if action.help not in (None, argparse.SUPPRESS) else ""
    metavar = action.metavar if action.metavar not in (None, argparse.SUPPRESS) else ""
    nargs = action.nargs
    choices = _choices_of(action)
    return {
        # Le nom public anglais du positionnel : le metavar quand argparse en a un,
        # sinon le nom interne (dest) qui est déjà public.
        "name": metavar if metavar else action.dest,
        "dest": action.dest,
        "metavar": metavar,
        "help": help_text,
        "required": bool(action.required),
        "variadic": nargs in ("*", "+"),
        "choices": choices,
    }


def walk(parser, path, commands):
    """Parcourt récursivement l'arbre argparse et remplit `commands`."""
    subparsers_action = None
    for action in parser._actions:
        if isinstance(action, argparse._SubParsersAction):
            subparsers_action = action
            break

    key = " ".join(path)
    description = parser.description if parser.description not in (None, argparse.SUPPRESS) else ""

    if subparsers_action is None:
        # Feuille : options et positionnels propres à la commande.
        options = []
        positionals = []
        for action in parser._actions:
            if isinstance(action, argparse._SubParsersAction):
                continue
            if _is_global(action):
                continue
            if action.option_strings:
                options.append(_action_entry(action))
            else:
                positionals.append(_positional_entry(action))
        commands[key] = {
            "kind": "leaf",
            "description": description,
            "positionals": positionals,
            "options": options,
        }
    else:
        # Groupe : une phrase par verbe (la description du sous-parseur).
        verbs = {}
        for name, subparser in subparsers_action.choices.items():
            phrase = (
                subparser.description
                if subparser.description not in (None, argparse.SUPPRESS)
                else ""
            )
            verbs[name] = phrase
            walk(subparser, path + [name], commands)
        commands[key] = {
            "kind": "group",
            "description": description,
            "verbs": verbs,
        }


def build():
    # Texte d'aide en anglais (surface publique), quelle que soit la langue de l'environnement.
    import os as _os

    _os.environ["VISUM_LANG"] = "en"
    i18n.charger_depuis_config_silencieux()
    commandes = cli.charger_commandes()
    parser = cli.construire_parseur(commandes)
    commands = {}
    # Les sous-parseurs de la racine sont les objets de premier plan.
    for action in parser._actions:
        if isinstance(action, argparse._SubParsersAction):
            for name, subparser in action.choices.items():
                walk(subparser, [name], commands)
    return {"version": 1, "commands": commands}


def main(argv=None):
    import argparse as _argparse

    ap = _argparse.ArgumentParser(description="Génère le catalogue des textes d'aide.")
    ap.add_argument("--out", default="cmd/visum/help_texts.json",
                    help="chemin du fichier JSON à produire")
    ap.add_argument("--check", action="store_true",
                    help="vérifie que le fichier existe et est à jour (code 1 sinon)")
    args = ap.parse_args(argv)

    catalogue = build()

    if args.check:
        try:
            with open(args.out, "r", encoding="utf-8") as f:
                existing = json.load(f)
        except FileNotFoundError:
            print(f"catalogue manquant: {args.out}", file=sys.stderr)
            return 1
        if existing != catalogue:
            print(f"catalogue obsolète: régénérez {args.out}", file=sys.stderr)
            return 1
        print(f"catalogue à jour: {args.out} ({len(catalogue['commands'])} commandes)")
        return 0

    with open(args.out, "w", encoding="utf-8") as f:
        json.dump(catalogue, f, ensure_ascii=False, indent=1, sort_keys=True)
        f.write("\n")
    print(f"catalogue écrit: {args.out} ({len(catalogue['commands'])} commandes)")
    return 0


if __name__ == "__main__":
    sys.exit(main())