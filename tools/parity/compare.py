"""Strict comparison of two runs of the same command line, and its readable report. Pure: no process, no clock.

Everything is compared; only an allowlist is normalized, on both sides alike:
- `$.local_time` (the top-level clock of the envelope), validated against its format before it becomes `<LOCAL_TIME>`:
  a malformed one is a divergence, never hidden;
- the run's temporary folders, anywhere in a string, become `<TMP>`;
- the `volatile_paths` a scenario declares become `<VOLATILE>`; they can never name a protected key.

JSON values are compared with their types (`true` is not `1`, `1` is not `1.0`) and objects with their key order (the
bytes the caller reads). Each difference is reported with its JSON path and both values.
"""
import json
import re
import sqlite3
from dataclasses import dataclass, field

LOCAL_TIME_RE = re.compile(r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}[+-]\d{2}:\d{2}$")
TMP = "<TMP>"
LOCAL_TIME = "<LOCAL_TIME>"
VOLATILE = "<VOLATILE>"
UNCHECKED = "<UNCHECKED>"

# Keys a declared volatile path can never reach: the contract of the envelope and the facts a command reports.
PROTECTED_KEYS = frozenset((
    "ok", "command", "error", "refusal", "refusals", "code", "subcode", "exit", "family", "message", "reason", "fix",
    "retry_after", "id", "data", "warnings", "local_time",
))
PROTECTED_PARTS = ("id", "hash", "sha256", "status", "state", "count", "total")

_SEGMENT = re.compile(r"\.([A-Za-z0-9_-]+)|\[(\d+|\*)\]")


@dataclass
class Run:
    """What one implementation answered: exit code, both streams, the temporary folders of the run, and the SQLite
    schema of its database copy afterwards (None when not taken)."""
    impl: str
    exit_code: int
    stdout: str
    stderr: str
    tmp_roots: tuple = ()
    schema: dict | None = None


@dataclass
class Finding:
    path: str
    reference: object = None
    candidate: object = None
    detail: str = ""

    def line(self, ref_name="reference", cand_name="candidate"):
        if self.detail:
            return "%s: %s" % (self.path, self.detail)
        if isinstance(self.reference, str) and isinstance(self.candidate, str) and self.reference != self.candidate:
            ref_text, cand_text = _around_difference(self.reference, self.candidate)
            return "%s: %s=%s %s=%s" % (self.path, ref_name, ref_text, cand_name, cand_text)
        return "%s: %s=%s %s=%s" % (self.path, ref_name, _short(self.reference), cand_name, _short(self.candidate))


@dataclass
class Report:
    scenario: str
    reference: str
    candidate: str
    findings: list = field(default_factory=list)

    @property
    def ok(self):
        return not self.findings

    def text(self):
        if self.ok:
            return "PASS %s (%s = %s)" % (self.scenario, self.reference, self.candidate)
        lines = ["FAIL %s (%s vs %s): %d difference(s)" % (self.scenario, self.reference, self.candidate,
                                                             len(self.findings))]
        lines += ["  - " + f.line(self.reference, self.candidate) for f in self.findings]
        return "\n".join(lines)


def _around_difference(ref, cand, context=80):
    """Both texts as an excerpt around the first character that differs (`context` characters either side), so a
    long text that differs late shows where, not only its identical beginning. Pure."""
    at = next((i for i, (a, b) in enumerate(zip(ref, cand)) if a != b), min(len(ref), len(cand)))
    start = max(0, at - context)

    def cut(text):
        part = text[start:at + context]
        return "%s%r%s (from character %d)" % ("..." if start else "", part, "..." if at + context < len(text) else "", start)
    return cut(ref), cut(cand)


def _short(value, limit=160):
    text = json.dumps(value, ensure_ascii=False) if not isinstance(value, str) else repr(value)
    return text if len(text) <= limit else text[:limit - 3] + "..."


# ---------------------------------------------------------------- paths
def parse_path(path):
    """`$.a.b[0][*]` -> ["a", "b", 0, "*"]; ValueError when malformed. Pure."""
    if not isinstance(path, str) or not path.startswith("$"):
        raise ValueError("a JSON path starts with `$`: %r" % (path,))
    rest, out, pos = path[1:], [], 0
    while pos < len(rest):
        m = _SEGMENT.match(rest, pos)
        if not m:
            raise ValueError("malformed JSON path: %r" % path)
        name, index = m.groups()
        out.append(name if name is not None else ("*" if index == "*" else int(index)))
        pos = m.end()
    return out


def validate_volatile_path(path):
    """None when `path` may be declared volatile, else why not. Pure."""
    try:
        segments = parse_path(path)
    except ValueError as e:
        return str(e)
    if not segments:
        return "the whole document cannot be volatile"
    last = len(segments) - 1
    for i, s in enumerate(segments):
        if isinstance(s, str) and s != "*":
            low = s.lower()
            if low in PROTECTED_KEYS and not (low == "data" and i < last):    # `$.data.x`: only below data
                return "%s names the protected key %r" % (path, s)
            if any(low == p or low.endswith("_" + p) or low.startswith(p + "_") for p in PROTECTED_PARTS):
                return "%s names a protected key %r (ids, hashes, states and counts are always compared)" % (path, s)
    return None


def _replace_at(doc, segments, value):
    """Replaces in place every node `segments` reaches (missing nodes are left alone)."""
    if not segments:
        return value
    head, rest = segments[0], segments[1:]
    if head == "*":
        if isinstance(doc, list):
            for i, item in enumerate(doc):
                doc[i] = _replace_at(item, rest, value)
        elif isinstance(doc, dict):
            for k in list(doc):
                doc[k] = _replace_at(doc[k], rest, value)
    elif isinstance(head, int):
        if isinstance(doc, list) and 0 <= head < len(doc):
            doc[head] = _replace_at(doc[head], rest, value)
    elif isinstance(doc, dict) and head in doc:
        doc[head] = _replace_at(doc[head], rest, value)
    return doc


# ---------------------------------------------------------------- normalization
def normalize_text(text, tmp_roots=()):
    """The text with every temporary folder of the run written `<TMP>` (longest first). Pure."""
    for root in sorted({r for r in tmp_roots if r}, key=len, reverse=True):
        text = text.replace(root, TMP)
    return text


def _strings(doc, fn):
    if isinstance(doc, str):
        return fn(doc)
    if isinstance(doc, list):
        return [_strings(v, fn) for v in doc]
    if isinstance(doc, dict):
        return {k: _strings(v, fn) for k, v in doc.items()}
    return doc


def normalize_json(doc, tmp_roots=(), volatile_paths=(), check_reason=True):
    """(normalized copy, findings of the normalization itself). A `$.local_time` that does not have its format is
    a finding: it is left as is, so the comparison shows it. Pure."""
    problems = []
    doc = _strings(doc, lambda s: normalize_text(s, tmp_roots))
    if isinstance(doc, dict) and "local_time" in doc:
        value = doc["local_time"]
        if isinstance(value, str) and LOCAL_TIME_RE.match(value):
            doc["local_time"] = LOCAL_TIME
        else:
            problems.append(Finding("$.local_time", detail="malformed local_time %s" % _short(value)))
    for path in volatile_paths:
        problem = validate_volatile_path(path)
        if problem:
            raise ValueError(problem)
        doc = _replace_at(doc, parse_path(path), VOLATILE)
    if not check_reason:
        for path in ("$.error.reason", "$.refusal.reason", "$.refusals[*].reason"):
            doc = _replace_at(doc, parse_path(path), UNCHECKED)
    return doc, problems


# ---------------------------------------------------------------- comparison
def diff_json(ref, cand, path="$"):
    """Every difference between two JSON documents, types and key order included. Pure."""
    if type(ref) is not type(cand):
        return [Finding(path, ref, cand, "type %s vs %s: %s vs %s" % (type(ref).__name__, type(cand).__name__,
                                                                      _short(ref), _short(cand)))]
    if isinstance(ref, dict):
        out = []
        for k in ref:
            if k not in cand:
                out.append(Finding("%s.%s" % (path, k), ref[k], None, "missing from the candidate"))
        for k in cand:
            if k not in ref:
                out.append(Finding("%s.%s" % (path, k), None, cand[k], "not in the reference"))
        for k in ref:
            if k in cand:
                out += diff_json(ref[k], cand[k], "%s.%s" % (path, k))
        common_ref = [k for k in ref if k in cand]
        common_cand = [k for k in cand if k in ref]
        if not out and common_ref != common_cand:
            out.append(Finding(path, common_ref, common_cand, "key order %s vs %s" % (common_ref, common_cand)))
        return out
    if isinstance(ref, list):
        out = []
        if len(ref) != len(cand):
            out.append(Finding(path, len(ref), len(cand), "length %d vs %d" % (len(ref), len(cand))))
        for i, (a, b) in enumerate(zip(ref, cand)):
            out += diff_json(a, b, "%s[%d]" % (path, i))
        return out
    if ref != cand:
        return [Finding(path, ref, cand)]
    return []


def _parse(run, findings, label):
    try:
        return json.loads(run.stdout), True
    except ValueError:
        findings.append(Finding("stdout", detail="the %s output is not JSON: %s" % (label, _short(run.stdout))))
        return None, False


def compare_runs(scenario, ref, cand):
    """The report of one scenario: `ref` is the reference run (Python), `cand` the candidate (Go, or Python again)."""
    report = Report(scenario.id, ref.impl, cand.impl)
    f = report.findings
    if ref.exit_code != cand.exit_code:
        f.append(Finding("exit_code", ref.exit_code, cand.exit_code))
    if scenario.stdout == "json":
        a, ok_a = _parse(ref, f, ref.impl)
        b, ok_b = _parse(cand, f, cand.impl)
        if ok_a and ok_b:
            a, pa = normalize_json(a, ref.tmp_roots, scenario.volatile_paths, scenario.check_reason)
            b, pb = normalize_json(b, cand.tmp_roots, scenario.volatile_paths, scenario.check_reason)
            f += [Finding(p.path, detail="%s: %s" % (ref.impl, p.detail)) for p in pa]
            f += [Finding(p.path, detail="%s: %s" % (cand.impl, p.detail)) for p in pb]
            f += diff_json(a, b)
    elif scenario.stdout == "text":
        a, b = normalize_text(ref.stdout, ref.tmp_roots), normalize_text(cand.stdout, cand.tmp_roots)
        if a != b:
            f.append(Finding("stdout", a, b))
    elif scenario.stdout == "nonempty":
        for run in (ref, cand):
            if not run.stdout.strip():
                f.append(Finding("stdout", detail="%s printed nothing" % run.impl))
    else:
        raise ValueError("unknown stdout mode: %r" % scenario.stdout)
    if scenario.check_stderr:
        a, b = normalize_text(ref.stderr, ref.tmp_roots), normalize_text(cand.stderr, cand.tmp_roots)
        if a != b:
            f.append(Finding("stderr", a, b))
    if scenario.check_db_schema:
        f += compare_schemas(ref.schema, cand.schema)
    return report


# ---------------------------------------------------------------- SQLite schema after a run
def schema_snapshot(db_path):
    """{user_version, foreign_key_check, objects} of a database after a run; objects: [type, name, tbl_name, sql] of
    `sqlite_master`, sorted. Never fails: an unreadable database is reported as such."""
    try:
        con = sqlite3.connect(db_path)
        try:
            return {"user_version": con.execute("PRAGMA user_version").fetchone()[0],
                    "foreign_key_check": [list(r) for r in con.execute("PRAGMA foreign_key_check")],
                    "objects": sorted([list(r) for r in con.execute(
                        "SELECT type, name, tbl_name, sql FROM sqlite_master")], key=lambda r: (r[0], r[1]))}
        finally:
            con.close()
    except sqlite3.Error as e:
        return {"error": "%s: %s" % (type(e).__name__, e)}


def compare_schemas(ref, cand):
    """Differences between two `schema_snapshot`s, object by object. Pure."""
    if ref is None or cand is None:
        return [Finding("schema", ref is not None, cand is not None, "schema snapshot missing")]
    out = []
    for key in ("error", "user_version", "foreign_key_check"):
        if ref.get(key) != cand.get(key):
            out.append(Finding("schema.%s" % key, ref.get(key), cand.get(key)))
    a = {(o[0], o[1]): o for o in ref.get("objects", [])}
    b = {(o[0], o[1]): o for o in cand.get("objects", [])}
    for k in sorted(set(a) | set(b), key=lambda k: (k[0], k[1])):
        if k not in b:
            out.append(Finding("schema.%s %s" % k, detail="missing from the candidate"))
        elif k not in a:
            out.append(Finding("schema.%s %s" % k, detail="not in the reference"))
        elif a[k] != b[k]:
            out.append(Finding("schema.%s %s" % k, a[k][2:], b[k][2:]))
    return out


def check_migrated(snapshot, latest):
    """Findings of a database that should be fully migrated: `user_version` = latest, no foreign key violation. Pure."""
    out = []
    if snapshot is None or "error" in snapshot:
        return [Finding("schema", detail="unreadable database: %s" % (snapshot or {}).get("error"))]
    if snapshot["user_version"] != latest:
        out.append(Finding("schema.user_version", latest, snapshot["user_version"]))
    if snapshot["foreign_key_check"]:
        out.append(Finding("schema.foreign_key_check", [], snapshot["foreign_key_check"]))
    return out
