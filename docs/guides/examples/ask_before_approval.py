#!/usr/bin/env python3
"""Claude Code hook: before a Visum command records your approval, ask you, and show what you would approve.

It reads the call on stdin, then prints an "ask" decision, or nothing when the call records no approval.
It only reads from Visum. It stops a yes invented by mistake, not a hostile agent.
Installation and limits: docs/guides/APPROVAL_HOOK.md
"""
import json
import os
import re
import shlex
import subprocess
import sys
from datetime import datetime

MARKS = ";&|()\n"
BEFORE = re.compile(r"[A-Za-z_]\w*=.*|env|nice|time|timeout|command|exec|if|then|else|do|while|!|\{|-.*|\d+[smh]?", re.S)
GLOBALS = ("db", "socket", "client-key", "as")
SCOPE = ("person", "group", "channel", "channel-type", "topic", "expires-at")
ROWS, COLUMNS = 10, 100  # Claude Code shows ten rows of a question and cuts the rest
# `preflight show` gives a calendar write as it is stored, with French names. Shown in this order.
CALENDAR = {
    "operation": "operation", "reponse": "answer", "sujet": "subject", "debut": "start", "fin": "end",
    "invites": "invited", "lieu": "location", "journee": "all day", "prive": "private", "montre_comme": "shown as",
    "teams": "online meeting", "agenda": "calendar", "envoyer_reponse": "send the answer", "evenement": "event",
    "commentaire": "comment", "corps": "text",
    "creer": "create", "modifier": "modify", "supprimer": "delete", "reunion": "meeting", "repondre": "reply",
    "accepter": "accept", "decliner": "decline", "provisoire": "tentative",
}


def parse(args):
    """Words of a command -> (plain words, {option: [values]})."""
    plain, options = [], {}
    args = list(args)
    while args:
        word = args.pop(0)
        if not word.startswith("--"):
            plain.append(word)
            continue
        if word == "--json":  # the one option without a value that comes before the object
            continue
        name, equal, value = word[2:].partition("=")
        if not equal:
            value = args.pop(0) if args and not args[0].startswith("--") else "yes"
        options.setdefault(name, []).append(value)
    return plain, options


def visum_calls(command):
    """Every `visum` command of a shell line, also inside `sh -c "..."` and `$(...)`."""
    lexer = shlex.shlex(command.replace("\\\n", " "), posix=True, punctuation_chars=MARKS)
    lexer.whitespace, lexer.whitespace_split, lexer.commenters = " \t\r", True, ""
    calls, words = [], []
    for word in [*lexer, ";"]:
        if "$(" in word:
            calls += visum_calls(word.split("$(", 1)[1])
        if not set(word) <= set(MARKS):
            words.append(word)
            continue
        while words and BEFORE.fullmatch(words[0]):
            words.pop(0)
        program = os.path.basename(words[0]) if words else ""
        if program in ("sh", "bash") and len(words) > 2 and words[1].endswith("c"):
            calls += visum_calls(words[2])
        elif program in ("visum", "visum.exe") or program.startswith("$"):
            calls.append(parse(words[1:]))
        words = []
    return calls


def read(options, *args):
    """A Visum read, on the same database as the command."""
    where = [word for name in GLOBALS[:3] if name in options for word in ("--" + name, options[name][0])]
    done = subprocess.run(["visum", *where, "--json", *args], capture_output=True, text=True, timeout=10)
    return json.loads(done.stdout)["data"]


def compact(pairs):
    """Short values together on the first line, each long one on its own line below."""
    short = [pair for pair in pairs if len(pair[1]) <= 40 and "\n" not in pair[1]]
    lines = [", ".join("%s: %s" % pair for pair in short)] if short else []
    return lines + ["%s: %s" % pair for pair in pairs if pair not in short]


def name_of(options, kind, number):
    if kind == "person":
        return read(options, "person", "show", str(number))["name"]
    more = ["--limit", "1000"] if kind == "channel" else []
    for row in read(options, kind, "list", *more)[kind + "s"]:
        if row["id"] == number:
            return row.get("title") or row.get("caption") or row.get("name") or row.get("slug")
    return "%s %s" % (kind, number)


def mandate(options, number):
    found = [m for m in read(options, "mandate", "list", "--all")["mandates"] if str(m["id"]) == number][0]
    yield "Mandate %s: %s" % (number, found["title"])
    yield "Text: %s" % (found["text"] or "-")
    for line in found["lines"]:
        scope = [line["channel_type"] or "any channel type"]
        for kind in ("channel", "person", "group", "topic"):
            if line[kind + "_id"]:
                scope.append("%s: %s" % (kind, name_of(options, kind, line[kind + "_id"])))
        scope += ["no person named"] * (not line["person_id"] and not line["group_id"] and not line["channel_id"])
        scope += ["no topic named"] * (not line["topic_id"])
        yield "Send %s, %s: %s" % (line["send"], line["mark"], ", ".join(scope))
    yield "May commit you: %s" % ("YES" if found["commitment"] else "no")
    yield "Reports: %s. Ends: %s" % (found["supervision"], found["expires_local"] or "never")


def calendar(stored):
    write = json.loads(stored)
    write.update(write.pop("champs", None) or {})
    pairs = []
    for key in sorted(write, key=lambda key: list(CALENDAR).index(key) if key in CALENDAR else -1):
        value = write[key]
        if key in ("debut", "fin") and value:
            value = datetime.fromisoformat(value.replace("Z", "+00:00")).astimezone().strftime("%Y-%m-%d %H:%M")
        elif key == "invites":
            value = ", ".join(guest["adresse"] for guest in value)
        elif isinstance(value, bool):
            value = "yes" if value else "no"
        if value:
            pairs.append((CALENDAR.get(key, key), CALENDAR.get(value, str(value))))
    return compact(pairs)


def covered(plain, options):
    """What the approval covers, read again from Visum."""
    number = next((word for word in plain[1:] if word.isdigit()), None)
    preflight = next((word for word in plain + options.get("preflight", []) if re.fullmatch(r"PF-\d+", word)), None)
    proposal = number if plain[0] == "proposal" else options.get("proposal", [None])[0]
    if preflight:
        found = read(options, "preflight", "show", preflight)
        yield "To: %s" % ", ".join(found["recipients"] or ["-"])
        text = found["confirmed_text"] or "(not confirmed yet)"
        if text.startswith("agenda:"):
            if found["event"]:
                days = read(options, "agenda", "list", "--days", "365")["events"]
                yield "Meeting: " + next(("%s, %s" % (day["topic"], day["start_local"][:16].replace("T", " "))
                                          for day in days if day["id"] == found["event"]), "not found")
            yield from calendar(text[len("agenda:"):])
        else:
            yield "Text: " + text
    elif proposal:
        found = read(options, "proposal", "show", proposal)["proposal"]
        yield "To: %s" % found["recipients"]
        yield "Proposed text: " + found["text"]
    elif plain[0] == "mandate" and number:
        yield from mandate(options, number)


def question(plain, options):
    lines = ['The agent says you agreed: "%s"' % options["approval"][0], "visum " + " ".join(plain)]
    lines += compact([(name, value) for name, values in options.items() for value in values
                      if name not in ("approval", *GLOBALS)])
    if plain[:2] == ["mandate", "set"]:
        missing = [name for name in SCOPE if name not in options]
        lines += ["Not set: " + ", ".join(missing)] if missing else []
    try:
        lines += covered(plain, options)
    except Exception as error:  # the question is asked anyway
        lines.insert(0, "WHAT THIS COVERS COULD NOT BE READ (%s)" % type(error).__name__)
    return lines


def main():
    call = json.load(sys.stdin)
    given = call["tool_input"]
    try:
        if call["tool_name"].startswith("mcp__"):
            plain = call["tool_name"].split("__")[-1].split("_")
            options = {name: value if isinstance(value, list) else [value] for name, value in given.items()}
            for name in ("id", "reference", "ref"):
                plain += map(str, options.pop(name, []))
            calls = [(plain, {name: [str(value) for value in values] for name, values in options.items()})]
        else:
            calls = visum_calls(given.get("command", ""))
    except ValueError:  # quotes this parser cannot follow, such as an apostrophe in a heredoc
        raw = given["command"]
        calls = []
        if re.search(r"\bvisum\b.*--approval", raw, re.S) and not re.search(r"\bauto\s+suspend\b", raw):
            calls = [(["(command not understood, read it above)"], {"approval": ["?"]})]
    if any(plain[:2] == ["auto", "suspend"] for plain, _ in calls):
        return  # the emergency stop is never held back
    lines = [line for plain, options in calls if plain and options.get("approval", [""])[0]
             for line in question(plain, options)]
    if lines:
        if 1 + sum(len(row) // COLUMNS + 1 for line in lines for row in line.split("\n")) > ROWS:
            lines.insert(0, "LONG, THIS SCREEN MAY CUT IT: read it all elsewhere before you say yes")
        text = "\n".join(["Did you say yes to this?", *(line.replace("\n", "\n  ") for line in lines)])
        print(json.dumps({"hookSpecificOutput": {
            "hookEventName": "PreToolUse", "permissionDecision": "ask",
            "permissionDecisionReason": "".join(c if c.isprintable() or c == "\n" else " " for c in text)}}))


if __name__ == "__main__":
    main()
