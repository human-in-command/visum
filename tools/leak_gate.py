#!/usr/bin/env python3
"""leak_gate.py: nothing personal or private leaves this machine (git `pre-push` hook, and a CI step).

    python3 tools/leak_gate.py check [--rev REV | --range A..B] [--ci] [--db PATH] [--terms FILE]
    python3 tools/leak_gate.py text [FILE] [--ci] [--db PATH] [--terms FILE]
    python3 tools/leak_gate.py pre-push REMOTE [URL]       # run by git, which gives the pushed refs on stdin
    python3 tools/leak_gate.py install-hook [--force]      # installs that hook (then tools/form_check.py) in this clone

What a push would publish is checked: every blob that a new commit adds or changes, with its path, and the author,
committer and message of every new commit. `check --rev` checks a whole tree, `check --range` a series of commits.

The cache of clean files: each (blob, path) pair found clean is remembered with the generation at which it was checked, in
a file outside the repository (default in the Visum state folder, or --cache, or $LEAK_GATE_CACHE). Each value of the
blacklist (addresses, domains, titles, identifiers, words, local names, phone numbers) has the generation at which it
appeared: a remembered pair is checked again only against the values added since its generation; a value removed and
then back is new. The rules not followed value by value (ticket patterns, owner terms), the allowances and the gate
itself are digested as a whole: any change of one empties the cache, and so does any doubt (missing, damaged, partial,
other version). The file holds salted digests only, never a path, a value or a term; it is private, like the database,
and not to be shared. Only clean results are kept, never a finding. `--no-cache` checks everything; CI never uses the
cache. Commit metadata is always checked.

1. Generic rules, always (CI included): forbidden files (databases, env files, keys, logs, tokens, local agent
   notes), binaries outside docs/assets/ and site/, assets over 1 MiB, text metadata inside images (PNG text and
   eXIf chunks, JPEG Exif and XMP, WebP EXIF and XMP), private keys, access tokens, bearer secrets, private
   network addresses, GUIDs, references to numbered discussion threads, and Co-Authored-By trailers in commit metadata.
2. This machine's identity, outside CI: user name, home folder, host name (read at run time, never stored).
3. The blacklist built from the local Visum database when there is one (read-only, in memory, never printed):
   phone numbers of the identity records (8 digits or more, whatever the separators), mail addresses of the identity
   records and of channel members, and their non-generic domains, channel titles, connector application identifiers,
   agent addresses of the routing map, project keys of tracker tickets (`KEY-12` in a text, `key_12` in a path).
   Names are not checked at all: no rule looks for a person's name.
4. The owner's own terms: one regular expression per line in a local file that is never versioned (default
   `~/.config/assistant/leak-gate.txt`, or --terms, or $LEAK_GATE_TERMS), for what the database does not hold.
   Line format: `label<TAB>regex[<TAB>files]`; `files` limits the rule to paths and file contents.

Commit metadata goes through every rule except ticket references (a commit message names its ticket).
Public mentions that a rule would catch are allowed one by one in tools/leak-gate-allow.txt (`glob<TAB>exact text`).

A finding prints `path:line [category]`, `commit <sha> <field> [category]`, or `line N [category]`, never the value found.
Exit status: 0 clean, 1 findings, 2 error (a database that exists but cannot be read is an error, not a pass).
"""
import argparse
import collections
import fnmatch
import hashlib
import hmac
import json
import os
import re
import socket
import sqlite3
import subprocess
import sys
import unicodedata

HERE = os.path.dirname(os.path.abspath(__file__))
ALLOW_PATH = "tools/leak-gate-allow.txt"
ALLOW_FILE = os.path.join(HERE, "leak-gate-allow.txt")
CACHE_VERSION = 2
CACHE_MAX_ENTRIES = 100_000

# ---------------------------------------------------------------- rule 1: generic, no personal data
SECRET_PATTERNS = (
    ("private key", re.compile(r"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----")),
    ("github token", re.compile(r"\b(?:ghp|gho|ghs|ghu|github_pat)_[A-Za-z0-9_]{20,}\b")),
    ("aws key", re.compile(r"\bAKIA[0-9A-Z]{16}\b")),
    ("bearer secret", re.compile(r"\bBearer\s+[A-Za-z0-9._-]{24,}\b")),
    ("lan address", re.compile(r"\b192\.168\.\d{1,3}\.\d{1,3}\b")),
    ("lan address", re.compile(r"(?<!\d\.)\b(?:10\.%(byte)s|172\.(?:1[6-9]|2\d|3[01]))\.%(byte)s\.%(byte)s\b(?!\.\d)"
                               % {"byte": r"(?:25[0-5]|2[0-4]\d|1?\d?\d)"})),
    ("guid", re.compile(r"\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b", re.IGNORECASE)),
)
# Numbered discussion threads and messages ("fil" or "msg" and a number). The examples of the docs and tests use threads
# 10 to 19 and messages of one or two digits: erased first, for this rule only.
FICTIONAL_REFS = re.compile(r"\bfils? 1\d\b|\bmsgs? \d{1,2}\b", re.IGNORECASE)
THREAD_REFS = (
    ("thread reference", re.compile(r"\bfils? (?:n° ?)?\d+", re.IGNORECASE)),
    ("message reference", re.compile(r"\bmsgs? ?(?:n° ?)?\d+", re.IGNORECASE)),
)
_CO_AUTHORED_BY = re.compile(r"^\s*co-authored-by\s*:", re.IGNORECASE)
# A line of a go.sum file: the module and its version, then the H1 hash the Go tooling derives from that module (43
# characters in base 64). The hash is computed public data: left to the rules, 44 random characters would sooner or
# later look like a key or a name. So a well-formed line is read up to its hash; any other line is read whole.
_GO_SUM_LINE = re.compile(r"^([A-Za-z0-9._~/-]+ v[0-9]+\.[0-9]+\.[0-9]+[^\s]*)\s+h1:[A-Za-z0-9+/]{43}=$")
FORBIDDEN_FILES = (
    "*.db", "*.db-wal", "*.db-shm", "*.sqlite", "*.sqlite3", "*.ini", "*.env", ".env*", "app.env", "*.pem", "*.key",
    "token*.json", "*.migre", "*.migre.*", "*.lock", "*.log", "*.jsonl", "*.mp4", "*.pdf", "canal-auto.json",
    "etat.json", "AGENT.local.md", "CLAUDE.local.md", ".mcp.json",
)
ASSET_EXTENSIONS = {".png", ".jpg", ".jpeg", ".webp", ".gif", ".ico", ".woff2", ".ttf"}
ASSET_PREFIXES = ("docs/assets/", "site/")
ASSET_MAX_BYTES = 1_048_576


def image_metadata(data):
    """Kinds of text metadata held by an image (PNG, JPEG, WebP), [] for anything else. Pure."""
    found = []
    if data.startswith(b"\x89PNG\r\n\x1a\n"):
        i = 8
        while i + 8 <= len(data):
            length = int.from_bytes(data[i:i + 4], "big")
            kind = data[i + 4:i + 8]
            if kind in (b"tEXt", b"zTXt", b"iTXt", b"eXIf"):
                found.append("png " + kind.decode("ascii"))
            if kind == b"IEND":
                break
            i += 12 + length
    elif data.startswith(b"\xff\xd8"):
        i = 2
        while i < len(data) and data[i] == 0xFF:
            while i < len(data) and data[i] == 0xFF:          # the marker prefix, plus any fill bytes
                i += 1
            if i >= len(data):
                break
            marker = data[i]
            i += 1
            if marker == 0x01 or 0xD0 <= marker <= 0xD7:      # standalone markers carry no length
                continue
            if marker in (0xD9, 0xDA):            # end of image, start of scan: no more metadata segments
                break
            if i + 2 > len(data):
                break
            length = int.from_bytes(data[i:i + 2], "big")
            if length < 2:
                break
            segment = data[i + 2:i + length]
            if marker == 0xE1 and segment.startswith(b"Exif"):
                found.append("jpeg Exif")
            elif marker == 0xE1 and segment.startswith(b"http://ns.adobe.com/xap"):
                found.append("jpeg XMP")
            elif marker == 0xFE:
                found.append("jpeg comment")
            i += length
    elif data[:4] == b"RIFF" and data[8:12] == b"WEBP":
        i = 12
        while i + 8 <= len(data):
            kind = data[i:i + 4]
            length = int.from_bytes(data[i + 4:i + 8], "little")
            if kind in (b"EXIF", b"XMP "):
                found.append("webp " + kind.decode("ascii").strip())
            i += 8 + length + (length & 1)
    return found


def check_file_kind(path, data):
    """Findings on what a file is (name, binary, size, image metadata), before its text. Pure."""
    name = path.rsplit("/", 1)[-1]
    ext = os.path.splitext(name)[1].lower()
    if any(fnmatch.fnmatch(name.lower(), p.lower()) for p in FORBIDDEN_FILES):
        return ["forbidden file"], False
    if ext in ASSET_EXTENSIONS:
        if not path.startswith(ASSET_PREFIXES):
            return ["binary outside docs/assets/ and site/"], False
        if len(data) > ASSET_MAX_BYTES:
            return ["asset over %d bytes" % ASSET_MAX_BYTES], False
        return ["image metadata: " + k for k in image_metadata(data)], False
    if b"\x00" in data[:8192]:
        return ["binary file"], False
    return [], True


# ---------------------------------------------------------------- rules 2-4: the blacklist (never printed)
def normalize(text):
    """Lower case, no accents (é -> e, ß -> ss): the form every comparison uses."""
    if text.isascii():
        return text.casefold()
    t = unicodedata.normalize("NFKD", text)
    return "".join(c for c in t if not unicodedata.combining(c)).casefold()


class Strings:
    """Every occurrence of many fixed strings in one pass over a text (Aho-Corasick). Pure."""

    def __init__(self, tagged):
        self.goto, self.fail, self.out = [{}], [0], [[]]
        for text, tag in tagged:
            node = 0
            for c in text:
                if c not in self.goto[node]:
                    self.goto.append({})
                    self.fail.append(0)
                    self.out.append([])
                    self.goto[node][c] = len(self.goto) - 1
                node = self.goto[node][c]
            self.out[node].append((len(text), tag))
        queue = collections.deque(self.goto[0].values())
        while queue:
            node = queue.popleft()
            for c, nxt in self.goto[node].items():
                queue.append(nxt)
                f = self.fail[node]
                while f and c not in self.goto[f]:
                    f = self.fail[f]
                self.fail[nxt] = self.goto[f].get(c, 0) if self.goto[f].get(c, 0) != nxt else 0
                self.out[nxt] = self.out[nxt] + self.out[self.fail[nxt]]

    def find(self, text):
        """[(start, end, tag)] of every occurrence."""
        node, found = 0, []
        for i, c in enumerate(text):
            while node and c not in self.goto[node]:
                node = self.fail[node]
            node = self.goto[node].get(c, 0)
            for length, tag in self.out[node]:
                found.append((i + 1 - length, i + 1, tag))
        return found


def words(normalized):
    return re.findall(r"[a-z0-9]+", normalized)


GENERIC_DOMAINS = frozenset((
    "microsoft.com", "outlook.com", "outlook.fr", "hotmail.com", "hotmail.fr", "live.com", "live.fr", "msn.com",
    "gmail.com", "googlemail.com", "yahoo.com", "yahoo.fr", "icloud.com", "me.com", "orange.fr", "wanadoo.fr",
    "free.fr", "sfr.fr", "laposte.net", "proton.me", "protonmail.com", "example.com", "exemple.fr", "teams.ms",
    "microsoftonline.com", "office.com", "office365.com", "sharepoint.com", "github.com", "google.com",
    "accounts.google.com",
))
# Titles the application gives its own channels: in every database, not personal.
GENERIC_TITLES = frozenset(("nouveaux mails (assistant)",))
# Standards written like a ticket key (`UTF-8`, `ISO-8601`): never a project key.
NOT_TICKET_KEYS = frozenset(("UTF", "ISO", "SHA", "RFC", "PEP", "CVE", "TLS", "SSL", "HTTP", "MD", "IPV", "WCAG"))
MIN_WORD, MIN_TITLE, MIN_SUBSTRING, MIN_PHONE_DIGITS = 4, 12, 6, 8
# Keys of the connector secrets whose values are identifiers or secrets (tenant and client ids, passwords, tokens).
SECRET_KEY = re.compile(r"(?:_ID|SECRET|PASSWORD|TOKEN)$", re.IGNORECASE)
SUBJECT_PREFIXES = re.compile(r"^(?:(?:re|tr|fw|fwd|rep|aw|wg)\s*:\s*)+")


class Blacklist:
    """What must not be published. Built in memory, never written, never printed (its repr gives counts only)."""

    def __init__(self, addresses=(), titles=(), identifiers=(), words_=(), substrings=(),
                 ticket_keys=(), terms=(), phones=()):
        addr, domains = set(), set()
        for a in addresses:
            a = normalize((a or "").strip())
            if "@" in a:
                addr.add(a)
                domain = a.rsplit("@", 1)[1]
                if "." in domain and domain not in GENERIC_DOMAINS:
                    domains.add(domain)
        titles_n = set()
        for t in titles:
            t = SUBJECT_PREFIXES.sub("", normalize(t or "").strip()).strip()
            if len(t) >= MIN_TITLE and t not in GENERIC_TITLES:
                titles_n.add(t)
        identifiers_n = {normalize(x.strip()) for x in identifiers if x and len(x.strip()) >= 8}
        words_n = {w for w in (normalize(x or "").strip() for x in words_)
                   if len(w) >= MIN_WORD and re.fullmatch(r"[a-z0-9]+", w)}
        substrings_n = {s for s in (normalize(x or "").strip() for x in substrings) if len(s) >= MIN_SUBSTRING}
        keys = sorted({k for k in ticket_keys if k and k.upper() not in NOT_TICKET_KEYS})
        self.ticket = re.compile(r"\b(?:" + "|".join(map(re.escape, keys)) + r")-[0-9]+\b") if keys else None
        self.ticket_path = re.compile(r"(?<![a-z0-9])(?:" + "|".join(re.escape(k.lower()) for k in keys) +
                                      r")[-_][0-9]+(?![0-9])", re.IGNORECASE) if keys else None
        self.terms = list(terms)
        # A phone number: its digits, whatever the spaces, dots, dashes or "+" between them; never inside a longer run.
        phone_digits = set()
        for number in phones:
            digits = re.sub(r"\D", "", number or "")
            if len(digits) >= MIN_PHONE_DIGITS:
                phone_digits.add(digits)
        self._set(addr, domains, titles_n, identifiers_n, words_n, substrings_n, phone_digits)

    def _set(self, addresses, domains, titles, identifiers, words, substrings, phone_digits):
        """The matching sets, already normalized, and the automaton and the phone patterns built from them. Pure."""
        self.addresses, self.domains, self.titles = set(addresses), set(domains), set(titles)
        self.identifiers, self.words, self.substrings = set(identifiers), set(words), set(substrings)
        self.phone_digits = set(phone_digits)
        self.strings = Strings([(a, "mail address") for a in self.addresses] +
                               [(d, "mail domain") for d in self.domains] +
                               [(t, "channel title") for t in self.titles] +
                               [(x, "identifier") for x in self.identifiers] +
                               [(s, "local name") for s in self.substrings])
        self.phones = [re.compile(r"(?<![0-9])" + r"[ .+\-]*".join(digits) + r"(?![0-9])")
                       for digits in sorted(self.phone_digits)]

    @classmethod
    def of_values(cls, items):
        """A blacklist of values already normalized, given as (category, value) pairs. Nothing is derived from them: a
        domain stays a domain whatever the addresses are. Used for the values added since a clean result. Pure."""
        by = collections.defaultdict(set)
        for category, value in items:
            by[category].add(value)
        bl = cls()
        bl._set(by["address"], by["domain"], by["title"], by["identifier"], by["word"], by["substring"], by["phone"])
        return bl

    def rules_fingerprint(self):
        """Canonical text of the rules that are not followed value by value: the ticket patterns and the owner's terms.
        Never printed; its digest goes in the cache, and a change of any of them empties the cache. Pure."""
        return json.dumps({
            "ticket": self.ticket.pattern if self.ticket else None,
            "ticket_path": self.ticket_path.pattern if self.ticket_path else None,
            "terms": sorted(repr((label, rx.pattern, files)) for label, rx, files in self.terms),
        }, sort_keys=True, ensure_ascii=True)

    def __repr__(self):
        return "<Blacklist %d addresses, %d titles, %d words, %d terms, %d phones>" % (
            len(self.addresses), len(self.titles), len(self.words), len(self.terms), len(self.phones))


_WORDISH = re.compile(r"[a-z0-9_-]")
def check_line(line, bl=None, metadata=False):
    """Categories found in one line of text (a set, never the value). Pure.

    `metadata`: a commit author, committer or message; ticket references are allowed there."""
    found = set()
    for label, rx in SECRET_PATTERNS:
        if rx.search(line):
            found.add(label)
    without_examples = FICTIONAL_REFS.sub(" ", line)
    for label, rx in THREAD_REFS:
        if rx.search(without_examples):
            found.add(label)
    if metadata and _CO_AUTHORED_BY.search(line):
        found.add("co-authored-by trailer")
    if bl is None:
        return found
    n = normalize(line)
    for rx in bl.phones:
        if rx.search(n):
            found.add("phone number")
            break
    for start, end, tag in bl.strings.find(n):
        if tag == "mail domain" and (_WORDISH.match(n[start - 1:start] or " ") or _WORDISH.match(n[end:end + 1] or " ")):
            continue                                            # part of a longer name: not this domain
        found.add(tag)
    if bl.words & set(words(n)):
        found.add("local name")
    if not metadata and bl.ticket is not None and bl.ticket.search(line):
        found.add("ticket reference")
    for label, rx, files_only in bl.terms:
        if not (metadata and files_only) and rx.search(line):
            found.add(label)
    return found


def check_path(path, bl=None):
    """Categories found in a path (a file name can carry a ticket or a name). Pure."""
    found = check_line(path, bl)
    if bl is not None and bl.ticket_path is not None and bl.ticket_path.search(path):
        found.add("ticket reference")
    return found


def read_allowances(text):
    """[(path glob, exact text)] from tools/leak-gate-allow.txt. Pure."""
    out = []
    for line in text.splitlines():
        if line.strip() and not line.lstrip().startswith("#"):
            glob, _, exact = line.partition("\t")
            if exact:
                out.append((glob.strip(), exact.split("\t")[0]))
    return out


def checked_text(path, line):
    """The part of a line the rules read: the module and its version for a well-formed line of a go.sum file, the whole
    line otherwise (a pasted secret, an address: nothing that is not a hash escapes). Pure."""
    if path == "go.sum" or path.endswith("/go.sum"):
        m = _GO_SUM_LINE.match(line)
        if m:
            return m.group(1)
    return line


def check_blob(path, data, bl=None, allowances=()):
    """Findings for one file: [(line number, category)] (0 = the path or the file itself). Pure."""
    out = [(0, c) for c in sorted(check_path(path, bl))]
    kind, is_text = check_file_kind(path, data)
    out += [(0, c) for c in kind]
    if not is_text:
        return out
    text = data.decode("utf-8", errors="replace")
    erase = [exact for glob, exact in allowances if fnmatch.fnmatch(path, glob)]
    if path == ALLOW_PATH:                          # the allow file quotes every text it allows
        erase = [exact for _, exact in read_allowances(text)]
    for no, line in enumerate(text.splitlines(), 1):
        for exact in erase:
            line = line.replace(exact, " ")
        out += [(no, c) for c in sorted(check_line(checked_text(path, line), bl))]
    return out


def check_commit(sha, fields, bl=None):
    """Findings for a commit's metadata: [(field, category)]. Pure."""
    out = []
    for field, value in fields:
        for line in (value or "").splitlines() or [""]:
            out += [(field, c) for c in sorted(check_line(line, bl, metadata=True))]
    return sorted(set(out))


def check_text(text, bl=None):
    """Findings for free text (issue or pull request title/body): [(line number, category)]. Pure."""
    out = []
    for no, line in enumerate(text.splitlines(), 1):
        out += [(no, c) for c in sorted(check_line(line, bl))]
    return out


# ---------------------------------------------------------------- sources of the blacklist
def read_terms(text):
    """[(label, regex, files only)] from the owner's terms file. Pure; a bad regex is an error."""
    terms = []
    for no, line in enumerate(text.splitlines(), 1):
        if not line.strip() or line.lstrip().startswith("#"):
            continue
        parts = line.split("\t")
        if len(parts) < 2:
            raise ValueError("terms file, line %d: `label<TAB>regex[<TAB>files]` expected" % no)
        try:
            rx = re.compile(parts[1])
        except re.error as e:
            raise ValueError("terms file, line %d: bad regex (%s)" % (no, e))
        terms.append((parts[0].strip() or "owner term", rx, len(parts) > 2 and parts[2].strip() == "files"))
    return terms


def state_and_conf(env):
    """The state folder and the configuration folder of the application, per platform."""
    home = os.path.expanduser("~")
    if os.name == "nt":
        state = os.path.join(env.get("LOCALAPPDATA") or os.path.join(home, "AppData", "Local"), "assistant")
        conf = os.path.join(env.get("APPDATA") or os.path.join(home, "AppData", "Roaming"), "assistant")
    else:
        state = os.path.join(home, ".local", "state", "assistant")
        conf = os.path.join(home, ".config", "assistant")
    return state, conf


def default_paths(env=None):
    env = os.environ if env is None else env
    state, conf = state_and_conf(env)
    return (env.get("ASSISTANT_DB") or os.path.join(state, "assistant.db"),
            env.get("LEAK_GATE_TERMS") or os.path.join(conf, "leak-gate.txt"))


def default_cache_path(env=None):
    """Where the cache of clean files lives by default: in the state folder, never in the repository."""
    env = os.environ if env is None else env
    return env.get("LEAK_GATE_CACHE") or os.path.join(state_and_conf(env)[0], "leak-gate-cache.json")


def ticket_keys(values):
    """Project keys of the ticket references found in some texts (`ABC-12` -> `ABC`). Pure."""
    return {m.group(1) for v in values if v for m in re.finditer(r"\b([A-Z][A-Z0-9]{1,15})-[0-9]+\b", v)}


def from_database(path):
    """The database's part of the blacklist (read-only). None when there is no database; SystemExit(2) when it exists
    but cannot be read."""
    if not os.path.exists(path):
        return None
    try:
        con = sqlite3.connect("file:%s?mode=ro" % path, uri=True)
        con.execute("SELECT 1 FROM sqlite_master LIMIT 1").fetchall()
    except sqlite3.Error as e:
        raise SystemExit("leak gate: database %s unreadable (%s): nothing checked, push refused" % (path, e))

    def rows(sql):
        try:
            return con.execute(sql).fetchall()
        except sqlite3.OperationalError:            # an older or partial schema: that source is missing
            return []

    try:
        addresses = [v for v, in rows("SELECT valeur FROM identite WHERE type='mail'")]
        addresses += [v for v, in rows("SELECT DISTINCT mail FROM canal_membre WHERE mail IS NOT NULL")]
        titles = [t for t, in rows("SELECT titre FROM canal WHERE titre IS NOT NULL AND type <> 'notes'")]
        identifiers = []
        for text, in rows("SELECT valeur FROM secret"):
            try:
                d = json.loads(text)
            except ValueError:
                continue
            if isinstance(d, dict):
                identifiers += [str(v) for k, v in d.items() if isinstance(v, (str, int)) and SECRET_KEY.search(k)]
        agents = [a for a, in rows("SELECT DISTINCT adresse FROM depot_agent")]
        phones = [v for v, in rows("SELECT valeur FROM identite WHERE type='telephone'")]
        tickets = []
        for table in ("journal", "decision", "rule", "mandat"):
            tickets += [t for t, in rows("SELECT ticket FROM %s WHERE ticket IS NOT NULL" % table)]
        tickets += [v for v, in rows("SELECT valeur FROM lien WHERE systeme NOT IN ('m365','gmail','imap','fichier',"
                                     "'web')")]
    finally:
        con.close()
    return {"addresses": addresses, "phones": phones,
            "titles": titles, "identifiers": identifiers, "words": [], "substrings": agents,
            "ticket_keys": ticket_keys(tickets)}


def machine_identity():
    """This machine's user name, home folder and host name (outside CI only)."""
    import getpass
    try:
        user = getpass.getuser()
    except Exception:            # no user name in this environment: nothing to add
        user = ""
    host = socket.gethostname().split(".")[0]
    return {"words": [user, host], "substrings": [os.path.expanduser("~")]}


def build_blacklist(ci, db_path, terms_path, say):
    """The blacklist of rules 2 to 4, or None in CI (rule 1 only)."""
    if ci:
        say("leak gate: CI mode, generic rules only (no database, no machine identity, no owner terms)")
        return None
    parts = {"addresses": [], "titles": [], "identifiers": [], "words": [], "substrings": [],
             "ticket_keys": set(), "phones": []}
    ident = machine_identity()
    parts["words"] += ident["words"]
    parts["substrings"] += ident["substrings"]
    db = from_database(db_path)
    if db is None:
        say("leak gate: no local database (%s): its blacklist is not checked" % db_path)
    else:
        for k, v in db.items():
            parts[k] = parts[k] | v if k == "ticket_keys" else parts[k] + v
    terms = []
    if os.path.exists(terms_path):
        try:
            with open(terms_path, encoding="utf-8") as f:
                terms = read_terms(f.read())
        except (OSError, ValueError) as e:
            raise SystemExit("leak gate: %s (%s)" % (e, terms_path))
    else:
        say("leak gate: no owner terms file (%s)" % terms_path)
    return Blacklist(addresses=parts["addresses"], titles=parts["titles"], identifiers=parts["identifiers"],
                     words_=parts["words"], substrings=parts["substrings"], ticket_keys=parts["ticket_keys"],
                     terms=terms, phones=parts["phones"])


# ---------------------------------------------------------------- the cache of clean files
# A (blob, path) pair found clean is remembered with the generation at which it was checked. Each value of the blacklist
# (address, domain, title, identifier, word, local name, phone number) has the generation at which it appeared. A value
# that leaves the blacklist leaves the table; if it comes back, it gets a new generation. A pair checked at generation g
# is clean for every value of generation <= g: when it is used again, only the values of generation > g are checked
# against it. The rules that are not followed value by value (ticket patterns, owner terms), the allowances and the gate
# itself are digested as a whole: a change of any of them empties the cache. Only digests are written, under a random
# salt kept in the same file. The file is private, as the database is: it is not to be shared.
_HEX32 = re.compile(r"[0-9a-f]{32}")
_HEX64 = re.compile(r"[0-9a-f]{64}")


def _mac(salt, label, data):
    """HMAC-SHA256 under the cache's salt. Pure."""
    return hmac.new(salt.encode("ascii"), label.encode("ascii") + b"\0" + data, hashlib.sha256).hexdigest()


def cache_macs(salt, gate, rules, allow):
    """Digests of what a result depends on as a whole: the gate source (bytes), the rules (text), the allowances (bytes,
    None when there is no allow file). Pure."""
    return {"gate": _mac(salt, "gate", gate),
            "rules": _mac(salt, "rules", rules.encode("utf-8")),
            "allow": _mac(salt, "allow", b"\0" if allow is None else b"\1" + allow)}


def cache_key(salt, sha, path):
    """The key of a (blob, path) pair: a digest, so the file holds no path. Pure."""
    return _mac(salt, "entry", sha.encode("ascii") + b"\0" + path.encode("utf-8", "surrogatepass"))


def value_key(salt, category, value):
    """The key of one value of the blacklist: a salted digest of its category and its text, never the text. Pure."""
    return _mac(salt, "value", category.encode("ascii") + b"\0" + value.encode("utf-8", "surrogatepass"))


def blacklist_values(bl):
    """(category, value) of every value the blacklist matches. Pure."""
    return ([("address", v) for v in bl.addresses] + [("domain", v) for v in bl.domains] +
            [("title", v) for v in bl.titles] + [("identifier", v) for v in bl.identifiers] +
            [("word", v) for v in bl.words] + [("substring", v) for v in bl.substrings] +
            [("phone", v) for v in bl.phone_digits])


def cache_check(salt, body):
    """Digest of the whole cache body, to tell a damaged or partial file from a sound one. Pure."""
    return _mac(salt, "check", json.dumps(body, sort_keys=True).encode("utf-8"))


def serialize_cache(salt, macs, gen, values, entries):
    body = {"macs": macs, "gen": gen, "values": values, "entries": entries}
    return json.dumps(dict(body, version=CACHE_VERSION, salt=salt, check=cache_check(salt, body)),
                      sort_keys=True, indent=1) + "\n"


def parse_cache(text, gate, rules, allow):
    """(salt, gen, values, entries) of a sound cache for this gate, these rules and these allowances. None for anything
    else (damaged, partial, other version, stale): then every file is checked. Pure."""
    try:
        d = json.loads(text)
    except ValueError:
        return None
    if not isinstance(d, dict) or d.get("version") != CACHE_VERSION:
        return None
    salt, gen, values, entries = d.get("salt"), d.get("gen"), d.get("values"), d.get("entries")
    if not (isinstance(salt, str) and _HEX32.fullmatch(salt)) or type(gen) is not int or gen < 0:
        return None
    if not (isinstance(values, dict) and all(
            _HEX64.fullmatch(k) and type(v) is int and 1 <= v <= gen for k, v in values.items())):
        return None
    if not (isinstance(entries, dict) and all(
            _HEX64.fullmatch(k) and type(v) is int and 0 <= v <= gen for k, v in entries.items())):
        return None
    macs = cache_macs(salt, gate, rules, allow)
    body = {"macs": macs, "gen": gen, "values": values, "entries": entries}
    if d.get("macs") != macs or not isinstance(d.get("check"), str) or d["check"] != cache_check(salt, body):
        return None
    return salt, gen, values, entries


def write_atomic(path, text):
    """Writes a file in one piece: a temporary file beside it, then a rename: no reader sees half of it. Owner only."""
    os.makedirs(os.path.dirname(os.path.abspath(path)), exist_ok=True)
    tmp = "%s.%d.tmp" % (path, os.getpid())
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8", newline="\n") as f:
        f.write(text)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, path)


class CleanCache:
    """The pairs found clean, each with the generation it was checked at, and the table of the values of the blacklist,
    each with the generation it appeared at. Kept outside the repository, as digests only. Any doubt leaves it empty, so
    every file is read again. Only clean pairs are recorded: a finding never is."""

    def __init__(self, path, salt, gen, values, entries, gate, rules, allow, dirty=False):
        self.path, self.salt, self.gen = path, salt, gen
        self.values, self.entries = dict(values), dict(entries)
        self.macs = cache_macs(salt, gate, rules, allow)
        self.dirty = dirty            # the table or the file changed: the next write saves it
        self.present, self._added_since = {}, {}

    @classmethod
    def load(cls, path, gate, rules, allow, say):
        """The cache at `path` when it is sound for these inputs; else an empty one (said why)."""
        if not os.path.exists(path):
            say("leak gate: no cache of clean files yet: every file is checked")
            parsed = None
        else:
            try:
                with open(path, encoding="utf-8") as f:
                    parsed = parse_cache(f.read(), gate, rules, allow)
            except (OSError, UnicodeDecodeError):
                parsed = None
            if parsed is None:
                say("leak gate: the cache of clean files is unusable or stale: every file is checked")
        if parsed is None:
            return cls(path, os.urandom(16).hex(), 0, {}, {}, gate, rules, allow, dirty=os.path.exists(path))
        return cls(path, *parsed, gate, rules, allow)

    def sync(self, bl):
        """Follows the values of the blacklist: a new one takes the next generation, a removed one leaves the table."""
        self.present = {value_key(self.salt, category, value): (category, value)
                        for category, value in blacklist_values(bl)}
        gone = [key for key in self.values if key not in self.present]
        for key in gone:
            del self.values[key]
        added = [key for key in self.present if key not in self.values]
        if added:
            self.gen += 1
            for key in added:
                self.values[key] = self.gen
        if gone or added:
            self.dirty = True
        self._added_since = {}

    def checked_at(self, sha, path):
        """The generation at which the pair was found clean, None when it is not known."""
        return self.entries.get(cache_key(self.salt, sha, path))

    def added_since(self, gen):
        """The values that appeared after generation `gen`, as a blacklist of their own; None when there are none."""
        if gen not in self._added_since:
            items = [pair for key, pair in self.present.items() if self.values[key] > gen]
            self._added_since[gen] = Blacklist.of_values(items) if items else None
        return self._added_since[gen]

    def settle(self, clean, flagged, say):
        """Records this run: each clean pair at the current generation, each flagged pair not at all; then writes the
        file atomically. A failed write is said; the check still reports its own result."""
        for sha, path in clean:
            self.entries[cache_key(self.salt, sha, path)] = self.gen
        for sha, path in flagged:
            self.entries.pop(cache_key(self.salt, sha, path), None)
        if len(self.entries) > CACHE_MAX_ENTRIES:            # bounded: keep the pairs of this run only
            self.entries = {cache_key(self.salt, sha, path): self.gen for sha, path in clean}
        if not (self.dirty or clean or flagged):
            return
        try:
            write_atomic(self.path, serialize_cache(self.salt, self.macs, self.gen, self.values, self.entries))
        except OSError as e:
            say("leak gate: the cache of clean files was not written (%s)" % (e.strerror or type(e).__name__))
            return
        self.dirty = False


def inside(path, folder):
    """True when `path` is `folder` or lies under it, links resolved. Another drive is not inside."""
    folder = os.path.realpath(folder)
    try:
        return os.path.commonpath([os.path.realpath(path), folder]) == folder
    except ValueError:
        return False


def gate_source():
    """This gate's own source: a change of the gate empties the cache."""
    with open(os.path.abspath(__file__), "rb") as f:
        return f.read()


def read_allow_bytes():
    """The allow file as bytes, None when there is none."""
    if not os.path.exists(ALLOW_FILE):
        return None
    with open(ALLOW_FILE, "rb") as f:
        return f.read()


def open_cache(a, root, bl, allow_raw, say):
    """The cache for this run, or None. CI never uses it; --no-cache neither reads nor writes it; a cache inside the
    repository is refused (every file is checked)."""
    if a.ci or a.no_cache:
        return None
    path = a.cache or default_cache_path()
    if inside(path, root):
        say("leak gate: the cache is inside the repository, not used: every file is checked")
        return None
    return CleanCache.load(path, gate_source(), bl.rules_fingerprint(), allow_raw, say)


# ---------------------------------------------------------------- git
def git(root, *args, data=None):
    r = subprocess.run(["git", "-C", root] + list(args), input=data, capture_output=True)
    if r.returncode != 0:
        raise SystemExit("leak gate: git %s failed: %s" % (" ".join(args[:2]), r.stderr.decode(errors="replace")))
    return r.stdout


def tree_blobs(root, rev):
    """{blob sha: [paths]} of a whole tree."""
    out = {}
    for entry in git(root, "ls-tree", "-r", "-z", "--full-tree", rev).split(b"\0"):
        if entry:
            meta, path = entry.split(b"\t", 1)
            mode, kind, sha = meta.split()
            if kind == b"blob":
                out.setdefault(sha.decode(), []).append(path.decode("utf-8", errors="replace"))
    return out


def commit_blobs(root, commits):
    """{blob sha: [paths]} of what the commits add or change."""
    out = {}
    for sha in commits:
        raw = git(root, "diff-tree", "-r", "-z", "-m", "--root", "--no-commit-id", "--no-renames",
                  "--diff-filter=d", sha).split(b"\0")
        for meta, path in zip(raw[0::2], raw[1::2]):
            fields = meta.lstrip(b":").split()
            if len(fields) >= 4 and fields[1] != b"160000":
                out.setdefault(fields[3].decode(), []).append(path.decode("utf-8", errors="replace"))
    return out


def read_blobs(root, shas):
    """{sha: bytes} through one `git cat-file --batch`."""
    shas = list(shas)
    raw = git(root, "cat-file", "--batch", data=("\n".join(shas) + "\n").encode())
    out, i = {}, 0
    for sha in shas:
        end = raw.index(b"\n", i)
        size = int(raw[i:end].split()[2])
        out[sha] = raw[end + 1:end + 1 + size]
        i = end + 1 + size + 1
    return out


def commit_fields(root, sha):
    raw = git(root, "show", "-s", "--format=%an%x00%ae%x00%cn%x00%ce%x00%B", sha).decode("utf-8", errors="replace")
    an, ae, cn, ce, message = raw.split("\0", 4)
    return [("author", an + " <" + ae + ">"), ("committer", cn + " <" + ce + ">"), ("message", message)]


def run_checks(root, blobs, commits, bl, say, allow_raw=None, memory=None):
    allowances = read_allowances(allow_raw.decode("utf-8")) if allow_raw is not None else []
    pairs = sorted({(sha, path) for sha, paths in blobs.items() for path in paths})
    clean, flagged, todo = [], [], []          # todo: (sha, path, the blacklist the pair is checked against)
    if memory is None:
        todo = [(sha, path, bl) for sha, path in pairs]
    else:
        memory.sync(bl)
        for sha, path in pairs:
            since = memory.checked_at(sha, path)
            if since is None:
                todo.append((sha, path, bl))
                continue
            added = memory.added_since(since)
            if added is None:
                clean.append((sha, path))              # nothing was added since it was found clean
            else:
                todo.append((sha, path, added))
        if clean:
            say("leak gate: %d of %d file(s) already found clean, not checked again" % (len(clean), len(pairs)))
        rechecked = sum(1 for _, _, use in todo if use is not bl)
        if rechecked:
            say("leak gate: %d file(s) checked against the values added since they were found clean" % rechecked)
    contents = read_blobs(root, {sha for sha, _, _ in todo}) if todo else {}
    findings = []
    for sha, path, use in todo:
        found = check_blob(path, contents[sha], use, allowances)
        if found:
            findings += ["%s:%d [%s]" % (path, no, c) for no, c in found]
            flagged.append((sha, path))
        else:
            clean.append((sha, path))
    for sha in commits:
        findings += ["commit %s %s [%s]" % (sha[:12], f, c) for f, c in check_commit(sha, commit_fields(root, sha), bl)]
    findings = sorted(set(findings))
    if memory is not None:
        memory.settle(clean, flagged, say)
    if findings:
        say("leak gate: %d finding(s), nothing may leave:" % len(findings))
        for line in findings[:100]:
            say("  " + line)
        if len(findings) > 100:
            say("  ... and %d more" % (len(findings) - 100))
        return 1
    say("leak gate: clean (%d file(s), %d commit(s))" % (len(blobs), len(commits)))
    return 0


def run_text(text, bl, say):
    findings = ["line %d [%s]" % (no, c) for no, c in check_text(text, bl)]
    if findings:
        say("leak gate: %d finding(s), nothing may leave:" % len(findings))
        for line in findings[:100]:
            say("  " + line)
        if len(findings) > 100:
            say("  ... and %d more" % (len(findings) - 100))
        return 1
    say("leak gate: clean (%d line(s))" % len(text.splitlines()))
    return 0


def parse_pre_push(text):
    """[(local sha, remote sha)] from the lines git gives a pre-push hook; deleted refs left out. Pure."""
    out = []
    for line in text.splitlines():
        parts = line.split()
        if len(parts) == 4 and set(parts[1]) != {"0"}:
            out.append((parts[1], parts[3]))
    return out


def pushed_commits(root, remote, refs):
    commits = []
    for local, remote_sha in refs:
        args = ["rev-list", local, "--not", "--remotes=" + remote]
        if set(remote_sha) != {"0"} and subprocess.run(["git", "-C", root, "cat-file", "-e", remote_sha],
                                                      capture_output=True).returncode == 0:
            args.append(remote_sha)
        commits += [c for c in git(root, *args).decode().split() if c not in commits]
    return commits


_HOOK_HEAD = """#!/bin/sh
# Installed by tools/leak_gate.py install-hook: nothing leaves this clone without the leak gate.
root=$(git rev-parse --show-toplevel) || exit 2
"""
_FIND_PYTHON = r"""# The first interpreter that runs: on Windows `python3` may be a shortcut to the Store, which runs nothing. With
# none, `python` fails and the push is refused.
py=python
for c in python3 python py; do
    if "$c" -c "" >/dev/null 2>&1; then py=$c; break; fi
done
"""
# The hook installed before the form check joined it: replaced without --force.
PREVIOUS_HOOK = (_HOOK_HEAD + 'if command -v python3 >/dev/null 2>&1; then py=python3; else py=python; fi\n'
                 'exec "$py" "$root/tools/leak_gate.py" pre-push "$@"\n')
HOOK = _HOOK_HEAD + _FIND_PYTHON + r"""refs=$(cat)
printf '%s\n' "$refs" | "$py" "$root/tools/leak_gate.py" pre-push "$@" || exit $?
# The rules on form, only once the leak gate let the push through.
[ -f "$root/tools/form_check.py" ] || exit 0
printf '%s\n' "$refs" | "$py" "$root/tools/form_check.py"
"""


def install_hook(root, force, say):
    hooks = git(root, "rev-parse", "--git-path", "hooks").decode().strip()
    hooks = hooks if os.path.isabs(hooks) else os.path.join(root, hooks)
    path = os.path.join(hooks, "pre-push")
    if os.path.exists(path):
        with open(path, encoding="utf-8", errors="replace") as f:
            current = f.read()
        if current == HOOK:
            say("leak gate: hook already installed (%s)" % path)
            return 0
        if not force and current != PREVIOUS_HOOK:
            say("leak gate: %s exists and is not this hook; --force to replace it" % path)
            return 2
    os.makedirs(hooks, exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        f.write(HOOK)
    os.chmod(path, 0o755)
    say("leak gate: hook installed (%s)" % path)
    return 0


def main(argv=None):
    p = argparse.ArgumentParser(prog="leak_gate.py", description=__doc__.splitlines()[0])
    sub = p.add_subparsers(dest="action", required=True)
    for name in ("check", "pre-push", "text"):
        s = sub.add_parser(name)
        s.add_argument("--ci", action="store_true", help="generic rules only (no database, identity, owner terms)")
        s.add_argument("--db", help="Visum database (default: $ASSISTANT_DB or the platform default)")
        s.add_argument("--terms", help="owner terms file (default: $LEAK_GATE_TERMS or ~/.config/assistant/...)")
        if name != "text":
            s.add_argument("--cache", help="cache of clean files, outside the repository (default: $LEAK_GATE_CACHE "
                                           "or the state folder)")
            s.add_argument("--no-cache", action="store_true", help="check every file: the cache is neither read nor "
                                                                   "written (CI always does)")
        if name == "check":
            g = s.add_mutually_exclusive_group()
            g.add_argument("--rev", default=None, help="check the whole tree of this revision (default HEAD)")
            g.add_argument("--range", help="check what the commits A..B add, and their metadata")
        elif name == "pre-push":
            s.add_argument("remote")
            s.add_argument("url", nargs="?")
        else:
            s.add_argument("file", nargs="?", help="file to check (default: stdin)")
    s = sub.add_parser("install-hook")
    s.add_argument("--force", action="store_true")
    a = p.parse_args(argv)

    def say(text):
        print(text, file=sys.stderr)

    if a.action == "text":
        db_default, terms_default = default_paths()
        bl = build_blacklist(a.ci, a.db or db_default, a.terms or terms_default, say)
        if a.file and a.file != "-":
            try:
                with open(a.file, encoding="utf-8", errors="replace") as f:
                    content = f.read()
            except OSError as e:
                say("leak gate: cannot read %s (%s)" % (a.file, e))
                return 2
        else:
            content = sys.stdin.read()
        return run_text(content, bl, say)

    root = subprocess.run(["git", "rev-parse", "--show-toplevel"], capture_output=True, text=True).stdout.strip()
    if not root:
        say("leak gate: not inside a git work tree")
        return 2
    if a.action == "install-hook":
        return install_hook(root, a.force, say)
    db_default, terms_default = default_paths()
    bl = build_blacklist(a.ci, a.db or db_default, a.terms or terms_default, say)
    if a.action == "pre-push":
        commits = pushed_commits(root, a.remote, parse_pre_push(sys.stdin.read()))
        blobs = commit_blobs(root, commits)
    elif a.range:
        commits = git(root, "rev-list", a.range).decode().split()
        blobs = commit_blobs(root, commits)
    else:
        commits, blobs = [], tree_blobs(root, a.rev or "HEAD")
    allow_raw = read_allow_bytes()
    cache = open_cache(a, root, bl, allow_raw, say)
    return run_checks(root, blobs, commits, bl, say, allow_raw=allow_raw, memory=cache)


if __name__ == "__main__":
    sys.exit(main())
