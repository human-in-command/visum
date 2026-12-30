#!/usr/bin/env python3
"""release_notes.py: pull request title checks, type labels, and machine-readable changelog.json.

    python3 tools/release_notes.py check-pr [--event-path PATH | --title TITLE [--body TEXT | --body-file PATH]] [--json]
    python3 tools/release_notes.py sync-label --event-path PATH [--repo OWNER/NAME]
    python3 tools/release_notes.py build --version TAG [--previous TAG] [--date YYYY-MM-DD] [--repo OWNER/NAME]
                                         [--ref REF] [--prs-json PATH] [--output PATH]

Normalized pull request titles:
    feat: <summary> (#N)            -> label `feature`
    fix: <summary> (#N)             -> label `fix`
    perf: <summary> (#N)            -> label `perf`
    feat!|fix!|perf!: <...> (#N)    -> label `breaking` (requires `## Breaking` section in PR description)
    docs: <summary> [(#N)]          -> label `docs`
    refactor|ci|chore|test: <...>   -> label `internal` (any `!` also sets `breaking` and requires `## Breaking`)

Standard library only. Pure logic is tested offline in tests/test_release_notes.py.
"""
import argparse
import datetime
import json
import os
import re
import subprocess
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

TYPES = ("feat", "fix", "perf", "refactor", "docs", "ci", "chore", "test")
ISSUE_REQUIRED_TYPES = frozenset({"feat", "fix", "perf"})
TYPE_TO_LABEL = {
    "feat": "feature",
    "fix": "fix",
    "perf": "perf",
    "refactor": "internal",
    "docs": "docs",
    "ci": "internal",
    "chore": "internal",
    "test": "internal",
}
BREAKING_LABEL = "breaking"
MANAGED_LABELS = ("feature", "fix", "perf", "breaking", "docs", "internal")
LABEL_META = {
    "feature": ("0e8a16", "New feature or capability"),
    "fix": ("d73a4a", "Bug fix"),
    "perf": ("1d76db", "Performance improvement"),
    "breaking": ("e11d21", "Breaking change: needs a changelog migration note"),
    "docs": ("0075ca", "Documentation"),
    "internal": ("cfd3d7", "Internal tooling, CI, refactoring, or tests"),
}

_PREFIX_RE = re.compile(r"^(?P<type>[A-Za-z]+)(?P<bang>!)?(?P<colon>:)(?P<after>.*)$")
_TRAILING_ISSUE_RE = re.compile(r"^(?P<summary>.+?)\s+\(#(?P<issue>[1-9]\d*)\)$")
_ZERO_ISSUE_RE = re.compile(r"\(#0+\)$")
_ONLY_ISSUE_RE = re.compile(r"^\(#\d+\)$")
_LEGACY_LEAD_ISSUE_RE = re.compile(r"^#([1-9]\d*):\s*(.+)$")
_TAG_RE = re.compile(r"^v(\d+)\.(\d+)\.(\d+)$")
_CURRENT_TAG_RE = re.compile(r"^v(\d+)\.(\d+)\.(\d+)(?:-.+)?$")
_BREAKING_HEADING_RE = re.compile(r"^##\s+breaking(?:\s+changes?)?\s*$", re.IGNORECASE)
_SECTION_HEADING_RE = re.compile(r"^#{1,2}\s+\S")
_FENCE_RE = re.compile(r"^\s*(?:```|~~~)")
_HTML_COMMENT_RE = re.compile(r"<!--.*?-->", re.DOTALL)
_PLACEHOLDER_RE = re.compile(r"^(?:[-_.*]+|n/?a|none|tbd|todo)\.?$", re.IGNORECASE)


# ---------------------------------------------------------------------------------------------------------------
# Pure decision logic: no git, no network, no file (tested in tests/test_release_notes.py).

def parse_title(title):
    """Parse a normalized pull request title into (dict, None) or (None, error)."""
    raw = (title or "").strip()
    if not raw:
        return None, "pull request title is empty"
    m = _PREFIX_RE.match(raw)
    if not m:
        return None, (
            "pull request title must start with a normalized type prefix "
            f"({', '.join(f'{t}:' for t in TYPES)})"
        )
    pr_type = m.group("type")
    if pr_type != pr_type.lower():
        return None, f"type prefix {pr_type!r} must be lowercase"
    if pr_type not in TYPES:
        return None, f"unknown type {pr_type!r}; expected one of: {', '.join(TYPES)}"
    bang = bool(m.group("bang"))
    after = m.group("after")
    if not after.startswith(" "):
        marker = f"{pr_type}!:" if bang else f"{pr_type}:"
        return None, f"expected a space after {marker!r}"
    rest = after.strip()
    if not rest:
        return None, "summary after ':' must not be empty"
    if _ZERO_ISSUE_RE.search(rest):
        return None, "issue number in '(#N)' must be a positive integer"
    if _ONLY_ISSUE_RE.match(rest):
        return None, "summary before '(#N)' must not be empty"
    m_issue = _TRAILING_ISSUE_RE.match(rest)
    if m_issue:
        summary = m_issue.group("summary").strip()
        issue = int(m_issue.group("issue"))
    else:
        summary = rest
        issue = None
    if not summary:
        return None, "summary before '(#N)' must not be empty"
    if pr_type in ISSUE_REQUIRED_TYPES and issue is None:
        return None, (
            f"{pr_type} pull request title must end with an issue number, "
            f"for example '{pr_type}{'!' if bang else ''}: <summary> (#42)'"
        )
    return {"type": pr_type, "breaking": bang, "summary": summary, "issue": issue}, None


def extract_breaking_section(body):
    """Return the cleaned text under `## Breaking`, or None when absent or empty."""
    if not body:
        return None
    in_fence = False
    collecting = False
    lines = []
    for line in body.splitlines():
        if _FENCE_RE.match(line):
            in_fence = not in_fence
            if collecting:
                lines.append(line)
            continue
        if not in_fence:
            if not collecting:
                if _BREAKING_HEADING_RE.match(line.strip()):
                    collecting = True
                continue
            if _SECTION_HEADING_RE.match(line):
                break
        if collecting:
            lines.append(line)
    if not collecting:
        return None
    text = _HTML_COMMENT_RE.sub("", "\n".join(lines)).strip()
    if not text or _PLACEHOLDER_RE.match(text):
        return None
    return text


def label_for_parsed(parsed):
    """Return the single managed release-notes label for a parsed title."""
    if parsed["breaking"]:
        return BREAKING_LABEL
    return TYPE_TO_LABEL[parsed["type"]]


def check_pr(title, body=""):
    """Validate a pull request title and (when breaking) its `## Breaking` section."""
    parsed, error = parse_title(title)
    if error:
        return {
            "ok": False,
            "errors": [error],
            "parsed": None,
            "label": None,
            "breaking_note": None,
        }
    breaking_note = extract_breaking_section(body)
    errors = []
    if parsed["breaking"] and not breaking_note:
        errors.append(
            "breaking pull request ('!' in title) must include a non-empty '## Breaking' "
            "section in its description explaining what callers must do"
        )
    return {
        "ok": not errors,
        "errors": errors,
        "parsed": parsed,
        "label": label_for_parsed(parsed),
        "breaking_note": breaking_note,
    }


def label_names(raw_labels):
    """Extract label names from strings or GitHub API label dicts."""
    names = []
    for item in raw_labels or ():
        if isinstance(item, str):
            names.append(item)
        elif isinstance(item, dict) and item.get("name"):
            names.append(str(item["name"]))
    return names


def label_plan(current_labels, target_label):
    """Return (to_add, to_remove) to align managed labels without touching other labels."""
    current = set(label_names(current_labels))
    to_remove = sorted(lbl for lbl in current if lbl in MANAGED_LABELS and lbl != target_label)
    to_add = [target_label] if target_label and target_label not in current else []
    return to_add, to_remove


def parse_version_tag(tag):
    """Return (major, minor, patch) for a `vX.Y.Z` tag, or None."""
    m = _TAG_RE.match((tag or "").strip())
    return tuple(int(g) for g in m.groups()) if m else None


def previous_version_tag(tags, current_tag=None):
    """Highest `vX.Y.Z` tag strictly below `current_tag` (or highest `vX.Y.Z` tag when not semver).

    A pre-release `current_tag` (`vX.Y.Z-rc.N`) compares as its `X.Y.Z`; candidates are stable tags only."""
    m = _CURRENT_TAG_RE.match((current_tag or "").strip())
    current_key = tuple(int(g) for g in m.groups()) if m else None
    best = None
    for raw in tags or ():
        tag = raw.strip()
        key = parse_version_tag(tag)
        if key is None:
            continue
        if current_key is not None and key >= current_key:
            continue
        if best is None or key > best[0]:
            best = (key, tag)
    return best[1] if best else None


def normalize_version(tag):
    """Strip a leading `v` from a version tag (`v0.5.0` -> `0.5.0`), preserving None."""
    if not tag:
        return None
    cleaned = tag.strip()
    if not cleaned:
        return None
    return cleaned[1:] if cleaned.startswith("v") and len(cleaned) > 1 and cleaned[1].isdigit() else cleaned


def compare_url(repo, previous, version):
    """GitHub compare URL between `previous` and `version`, or None when incomplete."""
    if not repo or not previous or not version:
        return None
    prev_clean = previous.strip()
    curr_clean = version.strip()
    if not prev_clean or not curr_clean:
        return None
    prev_tag = prev_clean if prev_clean.startswith("v") else f"v{prev_clean}"
    curr_tag = curr_clean if curr_clean.startswith("v") else f"v{curr_clean}"
    return f"https://github.com/{repo}/compare/{prev_tag}...{curr_tag}"


def pr_entry(pr):
    """Build one machine-readable pull request entry for changelog.json."""
    raw_title = (pr.get("title") or "").strip()
    parsed, _ = parse_title(raw_title)
    if parsed is not None:
        pr_type = parsed["type"]
        breaking = parsed["breaking"]
        issue = parsed["issue"]
        summary = parsed["summary"]
    else:
        labels = set(label_names(pr.get("labels")))
        breaking = BREAKING_LABEL in labels
        if "feature" in labels:
            pr_type = "feat"
        elif "fix" in labels:
            pr_type = "fix"
        elif "perf" in labels:
            pr_type = "perf"
        elif "docs" in labels:
            pr_type = "docs"
        elif "internal" in labels:
            pr_type = "chore"
        else:
            pr_type = "other"
        m_lead = _LEGACY_LEAD_ISSUE_RE.match(raw_title)
        m_trail = _TRAILING_ISSUE_RE.match(raw_title)
        if m_lead:
            issue = int(m_lead.group(1))
            summary = m_lead.group(2).strip()
        elif m_trail:
            issue = int(m_trail.group("issue"))
            summary = m_trail.group("summary").strip()
        else:
            issue = None
            summary = raw_title

    entry = {
        "number": int(pr["number"]),
        "type": pr_type,
        "breaking": breaking,
        "issue": issue,
        "title": summary,
        "url": pr.get("url") or pr.get("html_url") or "",
    }
    if breaking:
        note = extract_breaking_section(pr.get("body") or "")
        if note:
            entry["breaking_note"] = note
    return entry


def build_changelog(version, previous, date, repo, pull_requests):
    """Assemble the machine-readable changelog.json object from a list of pull requests."""
    by_number = {}
    for pr in pull_requests or ():
        num = int(pr["number"])
        if num not in by_number:
            by_number[num] = pr_entry(pr)
    return {
        "version": normalize_version(version),
        "previous": normalize_version(previous),
        "date": date,
        "compare_url": compare_url(repo, previous, version),
        "pull_requests": [by_number[n] for n in sorted(by_number)],
    }


# ---------------------------------------------------------------------------------------------------------------
# Side effects (git, files, GitHub REST API).

class ToolError(Exception):
    pass


def _run_git(*args):
    try:
        res = subprocess.run(["git", *args], capture_output=True, text=True)
    except FileNotFoundError as exc:
        raise ToolError("git command not found") from exc
    if res.returncode != 0:
        raise ToolError(f"`git {' '.join(args)}` failed ({res.returncode}): {(res.stderr or res.stdout).strip()}")
    return res.stdout


def _github_request(method, path, token=None, payload=None):
    url = f"https://api.github.com{path}"
    headers = {
        "Accept": "application/vnd.github+json",
        "X-GitHub-Api-Version": "2022-11-28",
        "User-Agent": "visum-release-notes",
    }
    if token:
        headers["Authorization"] = f"Bearer {token}"
    data = None
    if payload is not None:
        data = json.dumps(payload).encode("utf-8")
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    with urllib.request.urlopen(req, timeout=30) as resp:
        raw = resp.read()
    return json.loads(raw.decode("utf-8")) if raw else None


def _ensure_label_exists(repo, name, token):
    color, description = LABEL_META.get(name, ("ededed", ""))
    try:
        _github_request("POST", f"/repos/{repo}/labels", token=token,
                        payload={"name": name, "color": color, "description": description})
    except urllib.error.HTTPError as exc:
        if exc.code != 422:
            raise


def _sync_labels(repo, pr_number, current_labels, target_label, token):
    to_add, to_remove = label_plan(current_labels, target_label)
    for name in to_add:
        _ensure_label_exists(repo, name, token)
        _github_request("POST", f"/repos/{repo}/issues/{pr_number}/labels",
                        token=token, payload={"labels": [name]})
    for name in to_remove:
        encoded = urllib.parse.quote(name, safe="")
        try:
            _github_request("DELETE", f"/repos/{repo}/issues/{pr_number}/labels/{encoded}", token=token)
        except urllib.error.HTTPError as exc:
            if exc.code != 404:
                raise
    return to_add, to_remove


def _fetch_merged_prs_for_commits(repo, commits, token=None):
    seen = {}
    for sha in commits:
        prs = _github_request("GET", f"/repos/{repo}/commits/{sha}/pulls?per_page=100", token=token)
        for pr in prs or ():
            if not pr.get("merged_at"):
                continue
            num = int(pr["number"])
            if num not in seen:
                seen[num] = pr
    return [seen[n] for n in sorted(seen)]


def _read_event(path):
    return json.loads(Path(path).read_text(encoding="utf-8"))


def _cmd_check_pr(args):
    if args.event_path:
        event = _read_event(args.event_path)
        pr = event.get("pull_request") or {}
        title = pr.get("title") or ""
        body = pr.get("body") or ""
    else:
        title = args.title or ""
        if args.body_file:
            body = Path(args.body_file).read_text(encoding="utf-8")
        else:
            body = args.body or ""
    result = check_pr(title, body)
    if args.json:
        print(json.dumps(result, indent=2))
    elif result["ok"]:
        parsed = result["parsed"]
        issue = f" (#{parsed['issue']})" if parsed["issue"] else ""
        print(f"ok: {parsed['type']}{'!' if parsed['breaking'] else ''} -> label '{result['label']}'{issue}")
    else:
        for err in result["errors"]:
            print(f"error: {err}", file=sys.stderr)
    return 0 if result["ok"] else 1


def _cmd_sync_label(args):
    token = os.environ.get("GITHUB_TOKEN") or os.environ.get("GH_TOKEN")
    if not token:
        raise ToolError("GITHUB_TOKEN or GH_TOKEN is required to sync pull request labels")
    event = _read_event(args.event_path)
    pr = event.get("pull_request") or {}
    pr_number = pr.get("number")
    if not pr_number:
        raise ToolError("pull_request.number not found in event payload")
    repo = args.repo or (event.get("repository") or {}).get("full_name") or os.environ.get("GITHUB_REPOSITORY")
    if not repo:
        raise ToolError("repository not found: pass --repo or set GITHUB_REPOSITORY")
    result = check_pr(pr.get("title") or "", pr.get("body") or "")
    if not result["ok"]:
        for err in result["errors"]:
            print(f"error: {err}", file=sys.stderr)
        return 1
    to_add, to_remove = _sync_labels(repo, int(pr_number), pr.get("labels") or (), result["label"], token)
    print(f"label: {result['label']} (added: {', '.join(to_add) or 'none'}; removed: {', '.join(to_remove) or 'none'})")
    return 0


def _cmd_build(args):
    date = args.date or datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%d")
    repo = args.repo or os.environ.get("GITHUB_REPOSITORY") or ""
    previous = args.previous
    if args.prs_json:
        prs = json.loads(Path(args.prs_json).read_text(encoding="utf-8"))
    else:
        if previous is None:
            tags = _run_git("tag", "--list", "v*").splitlines()
            previous = previous_version_tag(tags, args.version)
        rev_range = f"{previous}..{args.ref}" if previous else args.ref
        commits = [line.strip() for line in _run_git("rev-list", rev_range).splitlines() if line.strip()]
        if not repo:
            raise ToolError("repository not found: pass --repo or set GITHUB_REPOSITORY")
        token = os.environ.get("GITHUB_TOKEN") or os.environ.get("GH_TOKEN")
        prs = _fetch_merged_prs_for_commits(repo, commits, token=token) if commits else []
    changelog = build_changelog(args.version, previous, date, repo, prs)
    rendered = json.dumps(changelog, indent=2) + "\n"
    if args.output:
        out_path = Path(args.output)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(rendered, encoding="utf-8")
    else:
        sys.stdout.write(rendered)
    return 0


def main(argv=None):
    parser = argparse.ArgumentParser(description="Pull request title check, label sync, and changelog.json builder.")
    sub = parser.add_subparsers(dest="command", required=True)

    p_check = sub.add_parser("check-pr", help="validate a pull request title and breaking section")
    p_check.add_argument("--event-path", help="path to GitHub Actions pull_request event JSON")
    p_check.add_argument("--title", help="pull request title (when not using --event-path)")
    p_check.add_argument("--body", default="", help="pull request description text")
    p_check.add_argument("--body-file", help="file holding the pull request description")
    p_check.add_argument("--json", action="store_true", help="print result as JSON")

    p_sync = sub.add_parser("sync-label", help="set the matching type label on a pull request")
    p_sync.add_argument("--event-path", required=True, help="path to GitHub Actions pull_request event JSON")
    p_sync.add_argument("--repo", help="GitHub OWNER/NAME (default: from event or GITHUB_REPOSITORY)")

    p_build = sub.add_parser("build", help="build machine-readable changelog.json for a release")
    p_build.add_argument("--version", required=True, help="release version or tag (e.g. v0.5.0)")
    p_build.add_argument("--previous", help="previous release tag (default: discovered from git tags)")
    p_build.add_argument("--date", help="release date YYYY-MM-DD (default: UTC today)")
    p_build.add_argument("--repo", help="GitHub OWNER/NAME (default: GITHUB_REPOSITORY)")
    p_build.add_argument("--ref", default="HEAD", help="git revision to inspect (default: HEAD)")
    p_build.add_argument("--prs-json", help="offline JSON file holding a list of pull request objects")
    p_build.add_argument("--output", help="write changelog.json to this file instead of stdout")

    args = parser.parse_args(argv)
    try:
        if args.command == "check-pr":
            return _cmd_check_pr(args)
        if args.command == "sync-label":
            return _cmd_sync_label(args)
        if args.command == "build":
            return _cmd_build(args)
    except (ToolError, urllib.error.URLError, OSError, ValueError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
