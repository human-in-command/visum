#!/usr/bin/env python3
"""leak_gate.py: nothing personal or private leaves this machine (git `pre-push` hook, and a CI step).

    python3 tools/leak_gate.py check [--rev REV | --range A..B] [--ci] [--db PATH] [--terms FILE]
    python3 tools/leak_gate.py text [FILE] [--ci] [--db PATH] [--terms FILE]
    python3 tools/leak_gate.py pre-push REMOTE [URL]       # run by git, which gives the pushed refs on stdin
    python3 tools/leak_gate.py install-hook [--force]      # installs that hook in this clone

What a push would publish is checked: every blob that a new commit adds or changes, with its path, and the author,
committer and message of every new commit. `check --rev` checks a whole tree, `check --range` a series of commits.

1. Generic rules, always (CI included): forbidden files (databases, env files, keys, logs, tokens, local agent
   notes), binaries outside docs/assets/ and site/, assets over 1 MiB, text metadata inside images (PNG text and
   eXIf chunks, JPEG Exif and XMP, WebP EXIF and XMP), private keys, access tokens, bearer secrets, private
   network addresses, GUIDs, references to numbered discussion threads, and Co-Authored-By trailers in commit metadata.
2. This machine's identity, outside CI: user name, home folder, host name (read at run time, never stored).
3. The blacklist built from the local Visum database when there is one (read-only, in memory, never printed):
   people (names, aliases, channel members), mail addresses and their non-generic domains, channel titles,
   connector application identifiers, machine names and agent addresses of the routing map, link systems other
   than the generic ones, project keys of tracker tickets (`KEY-12` in a text, `key_12` in a path).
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
        while i + 4 <= len(data) and data[i] == 0xFF:
            marker = data[i + 1]
            if marker in (0xD9, 0xDA):            # end of image, start of scan: no more metadata segments
                break
            length = int.from_bytes(data[i + 2:i + 4], "big")
            segment = data[i + 4:i + 2 + length]
            if marker == 0xE1 and segment.startswith(b"Exif"):
                found.append("jpeg Exif")
            elif marker == 0xE1 and segment.startswith(b"http://ns.adobe.com/xap"):
                found.append("jpeg XMP")
            elif marker == 0xFE:
                found.append("jpeg comment")
            i += 2 + length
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
    if any(fnmatch.fnmatch(name, p) for p in FORBIDDEN_FILES):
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


# Ordinary words that are also a word of some name in a database: alone they name nobody. Next to another word of
# the same person's name they are caught (see `check_line`). Never a real surname here: this file is public.
COMMON_WORDS = frozenset((
    "vision",
    "dans", "pour", "notes", "compte", "source", "groupe", "group", "services", "service", "resume", "sante", "copie",
    "ticket", "pages", "notifications", "confirmation", "celle", "frais", "reply", "noreply", "delegue", "structure",
    "salle", "site", "security", "grave", "team", "teams", "center", "admin", "deplacement", "vieille", "papa", "blanc",
    "paris", "orange", "noel", "microsoft", "outlook", "sharepoint", "azure", "claude", "cursor", "matrix",
    "scaleway", "gmail", "google", "spam", "marques", "petit", "support", "parent", "frere", "recouvrement", "barre",
    "github", "barrier", "meet", "messaging", "online", "party", "visum", "human", "command", "code", "copilot",
    "client", "welcome", "product", "activity", "daily", "place", "record", "said", "domaine", "espace", "messager",
    "resultats", "ferme", "officer", "centre", "quarantine", "store", "search", "live", "console",
    "global", "digital", "pulse", "poste", "request", "instant", "joker", "digest", "link", "officielle", "boutique",
    "anthropic", "author", "alert",
    # Function words: a sender display name such as "Updates with ..." must not turn them into a name.
    "with", "from", "your", "this", "that", "have", "will", "about", "into", "avec", "sans", "chez", "vous", "votre",
    # Department words in the display name of a shared mailbox ("Service sécurité", "Équipe informatique").
    "securite", "informatique", "direction", "equipe", "contact", "assistance", "comptabilite", "facturation",
    "commercial", "communication", "newsletter", "accueil", "helpdesk", "technique",
))
# Common first names (those of the invented people of `visum demo` and of the tests included): caught only next to
# another word of the same person's name.
FIRST_NAMES = frozenset((
    "daniel", "nadia", "sofia", "marc", "marcus", "priya", "hannah", "elena", "leila", "kofi", "tomas",
    "alex", "anne", "aziz", "benoit", "bruno", "camille", "claire", "gaspard", "helene", "henri", "hugo", "jean", "jerome",
    "lise", "marie", "mathieu", "olivier", "paul", "philippe", "sacha", "stephane", "victor", "yves",
))
def _demo_names():
    """The invented people of `visum demo` (assistant/demo.py, PERSONNES): quoted all over the docs."""
    import ast
    try:
        with open(os.path.join(os.path.dirname(HERE), "assistant", "demo.py"), encoding="utf-8") as f:
            tree = ast.parse(f.read())
        for node in tree.body:
            if isinstance(node, ast.Assign) and any(getattr(t, "id", None) == "PERSONNES" for t in node.targets):
                return tuple(e.elts[1].value for e in node.value.elts)
    except (OSError, SyntaxError, AttributeError, IndexError):
        pass
    return ()


# Invented full names of the docs and tests, erased before people are looked for (a real surname alone still counts).
FICTIONAL_NAMES = _demo_names() + ("Nadia Essai", "Claire Essai", "Camille Dupont", "Léo Dupont")
GENERIC_DOMAINS = frozenset((
    "microsoft.com", "outlook.com", "outlook.fr", "hotmail.com", "hotmail.fr", "live.com", "live.fr", "msn.com",
    "gmail.com", "googlemail.com", "yahoo.com", "yahoo.fr", "icloud.com", "me.com", "orange.fr", "wanadoo.fr",
    "free.fr", "sfr.fr", "laposte.net", "proton.me", "protonmail.com", "example.com", "exemple.fr", "teams.ms",
    "microsoftonline.com", "office.com", "office365.com", "sharepoint.com", "github.com", "google.com",
    "accounts.google.com",
))
# Link and identity systems that the code itself names: not personal.
GENERIC_SYSTEMS = frozenset((
    "m365", "gmail", "imap", "graph", "teams", "bridge", "tracker", "forge", "web", "fichier", "notes", "mail",
    "aad_id", "teams_id", "google", "outlook", "calendar", "whatsapp", "gmessages", "sms_gateway", "sms",
))
# Titles the application gives its own channels: in every database, not personal.
GENERIC_TITLES = frozenset(("nouveaux mails (assistant)",))
# Standards written like a ticket key (`UTF-8`, `ISO-8601`): never a project key.
NOT_TICKET_KEYS = frozenset(("UTF", "ISO", "SHA", "RFC", "PEP", "CVE", "TLS", "SSL", "HTTP", "MD", "IPV", "WCAG"))
MIN_WORD, MIN_TITLE, MIN_SUBSTRING = 4, 12, 6
# Keys of the connector secrets whose values are identifiers or secrets (tenant and client ids, passwords, tokens).
SECRET_KEY = re.compile(r"(?:_ID|SECRET|PASSWORD|TOKEN)$", re.IGNORECASE)
SUBJECT_PREFIXES = re.compile(r"^(?:(?:re|tr|fw|fwd|rep|aw|wg)\s*:\s*)+")


class Blacklist:
    """What must not be published. Built in memory, never written, never printed (its repr gives counts only)."""

    def __init__(self, people=(), addresses=(), titles=(), identifiers=(), words_=(), substrings=(),
                 ticket_keys=(), terms=(), services=()):
        self.by_word, self.person_words = {}, []
        # Words of a service's name ("Orchard Ledger"), caught only next to another word of the same name. A service
        # named by one word, or a word that a person's name also holds, stays caught alone.
        own_words, service_words = set(), set()
        for is_service, names in [(False, n) for n in people] + [(True, n) for n in services]:
            ws = set()
            for name in names:
                # A contact named by a mail address: the words before the "@" only; the domain's words are not part of
                # a name (the whole address is watched as an address).
                name = (name or "").split("@", 1)[0] if "@" in (name or "") else name
                ws.update(w for w in words(normalize(name or "")) if len(w) >= MIN_WORD and not w.isdigit())
            if ws:
                for w in ws:
                    self.by_word.setdefault(w, set()).add(len(self.person_words))
                self.person_words.append(ws)
                (service_words if is_service and len(ws) > 1 else own_words).update(ws)
        self.service_words = service_words - own_words
        self.addresses, self.domains = set(), set()
        for a in addresses:
            a = normalize((a or "").strip())
            if "@" in a:
                self.addresses.add(a)
                domain = a.rsplit("@", 1)[1]
                if "." in domain and domain not in GENERIC_DOMAINS:
                    self.domains.add(domain)
        self.titles = set()
        for t in titles:
            t = SUBJECT_PREFIXES.sub("", normalize(t or "").strip()).strip()
            if len(t) >= MIN_TITLE and t not in GENERIC_TITLES:
                self.titles.add(t)
        self.identifiers = {normalize(x.strip()) for x in identifiers if x and len(x.strip()) >= 8}
        self.words = {w for w in (normalize(x or "").strip() for x in words_)
                      if len(w) >= MIN_WORD and re.fullmatch(r"[a-z0-9]+", w) and w not in COMMON_WORDS}
        self.substrings = {s for s in (normalize(x or "").strip() for x in substrings) if len(s) >= MIN_SUBSTRING}
        self.strings = Strings([(a, "mail address") for a in self.addresses] +
                               [(d, "mail domain") for d in self.domains] +
                               [(t, "channel title") for t in self.titles] +
                               [(x, "identifier") for x in self.identifiers] +
                               [(s, "local name") for s in self.substrings])
        keys = sorted({k for k in ticket_keys if k and k.upper() not in NOT_TICKET_KEYS})
        self.ticket = re.compile(r"\b(?:" + "|".join(map(re.escape, keys)) + r")-[0-9]+\b") if keys else None
        self.ticket_path = re.compile(r"(?<![a-z0-9])(?:" + "|".join(re.escape(k.lower()) for k in keys) +
                                      r")[-_][0-9]+(?![0-9])", re.IGNORECASE) if keys else None
        self.terms = list(terms)

    def __repr__(self):
        return "<Blacklist %d people, %d addresses, %d titles, %d words, %d terms>" % (
            len(self.person_words), len(self.addresses), len(self.titles), len(self.words), len(self.terms))


_WORDISH = re.compile(r"[a-z0-9_-]")
# The invented names as they are written: "daniel okafor", "daniel-okafor", "daniel_okafor", "daniel.okafor".
_FICTIONAL_FORMS = tuple(sep.join(normalize(name).split()) for name in FICTIONAL_NAMES for sep in (" ", "-", "_", "."))


def _erase_fictional(n):
    for form in _FICTIONAL_FORMS:
        if form in n:
            n = n.replace(form, " ")
    return n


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
    ws = words(_erase_fictional(n))
    for i, w in enumerate(ws):
        people = bl.by_word.get(w)
        if not people:
            continue
        if w not in COMMON_WORDS and w not in FIRST_NAMES and w not in bl.service_words:
            found.add("person")
            break
        near = set(ws[max(0, i - 2):i]) | set(ws[i + 1:i + 3])
        near.discard(w)
        if w in COMMON_WORDS:
            near -= COMMON_WORDS
        if any(near & bl.person_words[p] for p in people):
            found.add("person")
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


def default_paths(env=None):
    env = os.environ if env is None else env
    home = os.path.expanduser("~")
    if os.name == "nt":
        state = os.path.join(env.get("LOCALAPPDATA") or os.path.join(home, "AppData", "Local"), "assistant")
        conf = os.path.join(env.get("APPDATA") or os.path.join(home, "AppData", "Roaming"), "assistant")
    else:
        state = os.path.join(home, ".local", "state", "assistant")
        conf = os.path.join(home, ".config", "assistant")
    return (env.get("ASSISTANT_DB") or os.path.join(state, "assistant.db"),
            env.get("LEAK_GATE_TERMS") or os.path.join(conf, "leak-gate.txt"))


def ticket_keys(values):
    """Project keys of the ticket references found in some texts (`ABC-12` -> `ABC`). Pure."""
    return {m.group(1) for v in values if v for m in re.finditer(r"\b([A-Z][A-Z0-9]{1,15})-[0-9]+\b", v)}


def split_members(members, machines):
    """(people, services) among channel members that no person is linked to. Pure.

    `members`, `machines`: [(name, mail)], the latter from the senders recorded as machines. A member is a service only
    on certain facts: a recorded machine has the same name and address, and that address's domain spells the whole
    name. A person whose name comes through an automated address (a notification) stays a person."""
    def key(name, mail):
        return normalize(name or "").strip(), normalize(mail or "").strip()

    known = {key(n, m) for n, m in machines}
    people, services = [], []
    for name, mail in members:
        n, m = key(name, mail)
        domain = re.sub(r"[^a-z0-9.]", "", m.rpartition("@")[2])
        spelled = "".join(words(n))
        is_service = (n, m) in known and spelled and spelled in domain.split(".")
        (services if is_service else people).append([name])
    return people, services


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
        people = {}
        for pid, name in rows("SELECT id, nom FROM personne WHERE nature IN ('humain','liste')"):
            people.setdefault(pid, []).append(name)
        for pid, alias in rows("SELECT a.personne_id, a.alias FROM personne_alias a JOIN personne p "
                               "ON p.id=a.personne_id WHERE p.nature IN ('humain','liste')"):
            people.setdefault(pid, []).append(alias)
        members, services = split_members(
            rows("SELECT DISTINCT nom, mail FROM canal_membre WHERE nom IS NOT NULL AND personne_id IS NULL"),
            rows("SELECT p.nom, i.valeur FROM personne p JOIN identite i ON i.personne_id=p.id "
                 "WHERE p.nature='machine' AND i.type='mail'"))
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
        machines = [p for p, in rows("SELECT DISTINCT poste FROM depot_poste")]
        agents = [a for a, in rows("SELECT DISTINCT adresse FROM depot_agent")]
        systems = set()
        for table in ("lien", "identite", "canal"):
            systems.update(s for s, in rows("SELECT DISTINCT systeme FROM %s" % table) if s)
        tickets = []
        for table in ("journal", "decision", "rule", "mandat"):
            tickets += [t for t, in rows("SELECT ticket FROM %s WHERE ticket IS NOT NULL" % table)]
        tickets += [v for v, in rows("SELECT valeur FROM lien WHERE systeme NOT IN ('m365','gmail','imap','fichier',"
                                     "'web')")]
    finally:
        con.close()
    return {"people": list(people.values()) + members, "services": services, "addresses": addresses,
            "titles": titles, "identifiers": identifiers,
            "words": machines + sorted(systems - GENERIC_SYSTEMS), "substrings": agents,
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
    parts = {"people": [], "addresses": [], "titles": [], "identifiers": [], "words": [], "substrings": [],
             "ticket_keys": set(), "services": []}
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
    return Blacklist(parts["people"], parts["addresses"], parts["titles"], parts["identifiers"], parts["words"],
                     parts["substrings"], parts["ticket_keys"], terms, parts["services"])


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


def run_checks(root, blobs, commits, bl, say):
    allowances = []
    if os.path.exists(ALLOW_FILE):
        with open(ALLOW_FILE, encoding="utf-8") as f:
            allowances = read_allowances(f.read())
    findings = []
    contents = read_blobs(root, blobs) if blobs else {}
    for sha, paths in blobs.items():
        for path in sorted(set(paths)):
            findings += ["%s:%d [%s]" % (path, no, c) for no, c in check_blob(path, contents[sha], bl, allowances)]
    for sha in commits:
        findings += ["commit %s %s [%s]" % (sha[:12], f, c) for f, c in check_commit(sha, commit_fields(root, sha), bl)]
    findings = sorted(set(findings))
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


HOOK = """#!/bin/sh
# Installed by tools/leak_gate.py install-hook: nothing leaves this clone without the leak gate.
root=$(git rev-parse --show-toplevel) || exit 2
if command -v python3 >/dev/null 2>&1; then py=python3; else py=python; fi
exec "$py" "$root/tools/leak_gate.py" pre-push "$@"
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
        if not force:
            say("leak gate: %s exists and is not this hook; --force to replace it" % path)
            return 2
    os.makedirs(hooks, exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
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
        return run_checks(root, commit_blobs(root, commits), commits, bl, say)
    if a.range:
        commits = git(root, "rev-list", a.range).decode().split()
        return run_checks(root, commit_blobs(root, commits), commits, bl, say)
    return run_checks(root, tree_blobs(root, a.rev or "HEAD"), [], bl, say)


if __name__ == "__main__":
    sys.exit(main())
