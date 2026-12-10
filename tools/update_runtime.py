#!/usr/bin/env python3
"""update_runtime.py: move a runtime checkout forward to a published, CI-green revision, and only then.

    python3 tools/update_runtime.py [--main] [--dry-run] [--json] [--checkout DIR] [--remote NAME] [--repo OWNER/NAME]
                                    [--visum CMD] [--ignore-check NAME] [--wait SECONDS]

A runtime checkout is the clone the `visum` launcher and the schedulers run from; nobody develops in it
(AGENT_GUIDES/deployment.md). This script pulls the update from the host, CI never pushes it:

1. refuse a checkout with local changes (modified, staged or untracked files);
2. `git fetch --tags` the remote;
3. pick the target: the highest `vX.Y.Z` tag, or `<remote>/main` with --main;
4. stop when the target is the current revision or behind it, refuse when it is not a fast-forward;
5. check through the GitHub API (`gh api`) that CI passed on that exact commit: every non-ignored check run completed
   with success, neutral or skipped, at least one success, and no failing or pending commit status (non-code checks
   such as `deploy` are ignored by default; override with `--ignore-check`);
6. `visum backup`, then keep collection passes out (new ones wait, running ones finish, `--wait` seconds at most), then
   `git merge --ff-only <target>`, then `visum state` (pending schema migrations apply);
7. report the old and the new revision.

--dry-run fetches and reads CI, then says what it would do: no backup, no move, no migration.
By default `visum` means this checkout's own code (`python -m visum` with the checkout on PYTHONPATH); --visum
replaces it with another command line (for example a launcher).

Requires git and an authenticated `gh` (read access is enough). Standard library only.
Exit status: 0 updated or nothing to do, 1 refused (local changes, no tag, not a fast-forward, CI not green),
2 a step failed (git, gh, `visum backup`, a pass that does not end, the move or `visum state`): the report says where it stopped.
"""
import argparse
import json
import os
import re
import shlex
import subprocess
import sys
import time
from contextlib import contextmanager
from pathlib import Path

try:
    import fcntl
except ImportError:         # Windows: no flock, passes are not kept out
    fcntl = None

OK_CONCLUSIONS = {"success", "neutral", "skipped"}
DEFAULT_IGNORED_CHECKS = ("deploy",)
TAG = re.compile(r"^v(\d+)\.(\d+)\.(\d+)$")


# ---------------------------------------------------------------------------------------------------------------
# Pure decision logic: no git, no network, no file (tested in tests/test_update_runtime.py).

def latest_version_tag(tags):
    """Highest `vX.Y.Z` tag, or None. Pre-releases and other names are ignored: a doubtful tag is never a target."""
    best = None
    for tag in tags:
        m = TAG.match(tag.strip())
        if m:
            key = tuple(int(g) for g in m.groups())
            if best is None or key > best[0]:
                best = (key, tag.strip())
    return best[1] if best else None


def target_ref(tags, use_main, remote="origin"):
    """(ref, None) for the revision to move to, or (None, reason) when there is none."""
    if use_main:
        return f"{remote}/main", None
    tag = latest_version_tag(tags)
    if tag is None:
        return None, "no vX.Y.Z tag found: pass --main to follow the main branch"
    return tag, None


def relation(head_is_ancestor_of_target, target_is_ancestor_of_head):
    """How the target stands against the current revision: same, behind (target older), forward, or diverged."""
    if head_is_ancestor_of_target and target_is_ancestor_of_head:
        return "same"
    if target_is_ancestor_of_head:
        return "behind"
    if head_is_ancestor_of_target:
        return "forward"
    return "diverged"


def precheck(dirty, rel):
    """('refuse' | 'nothing' | 'continue', reason) before asking CI anything."""
    if dirty:
        return "refuse", "the runtime checkout has local changes: it must stay clean (develop elsewhere)"
    if rel == "same":
        return "nothing", "already at the target revision"
    if rel == "behind":
        return "nothing", "the current revision is ahead of the target: nothing to do"
    if rel == "diverged":
        return "refuse", "the target is not a fast-forward of the current revision"
    return "continue", None


def parse_ignored_checks(values):
    """Resolve --ignore-check values (None -> default; empty -> ignore none; repeatable or comma-separated)."""
    if values is None:
        return DEFAULT_IGNORED_CHECKS
    names = []
    for raw in values:
        for part in raw.split(","):
            name = part.strip()
            if name:
                names.append(name)
    return tuple(names)


def ci_verdict(check_runs, status_state=None, status_count=0, ignore_checks=DEFAULT_IGNORED_CHECKS):
    """(green, reason) for one commit.

    check_runs: [(name, status, conclusion)] from the check-runs API; status_state and status_count: the combined
    commit status (`state`, `total_count`); ignore_checks: check-run names excluded from the verdict (by default
    non-code checks such as GitHub Pages `deploy`). Green means at least one successful non-ignored check run, every
    non-ignored check run completed with an acceptable conclusion, and no commit status other than success. Anything
    else is a doubt.
    """
    ignored = {name for name in (ignore_checks or ()) if name}
    relevant = [run for run in check_runs if run[0] not in ignored]
    if not relevant and not status_count:
        return False, "no CI result for this commit"
    pending = sorted(n for n, s, _ in relevant if s != "completed")
    if pending:
        return False, "CI still running: " + ", ".join(pending)
    failed = sorted(f"{n} ({c})" for n, _, c in relevant if c not in OK_CONCLUSIONS)
    if failed:
        return False, "CI not green: " + ", ".join(failed)
    if status_count and status_state != "success":
        return False, f"commit status is {status_state}"
    if relevant and not any(c == "success" for _, _, c in relevant):
        return False, "no successful check run on this commit"
    return True, None


def github_repo(url):
    """`owner/name` from a remote URL (https, ssh or scp-like), or None."""
    m = re.match(r"^(?:[a-z+]+://)?(?:[^@/]+@)?[^:/]+[:/](?:\d+/)?([^/]+)/([^/]+?)(?:\.git)?/?$", url.strip())
    return f"{m.group(1)}/{m.group(2)}" if m else None


def report_text(report):
    """Human-readable report, one line per fact."""
    lines = [f"{'dry run: ' if report.get('dry_run') else ''}{report['outcome']}"
             + (f": {report['reason']}" if report.get("reason") else "")]
    for key in ("target", "old", "new"):
        if report.get(key):
            lines.append(f"  {key}: {report[key]}")
    for step in report.get("steps", []):
        lines.append(f"  - {step}")
    return "\n".join(lines)


# ---------------------------------------------------------------------------------------------------------------
# Side effects.

class StepFailed(Exception):
    pass


def run(cmd, cwd, env=None):
    try:
        r = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True)
    except FileNotFoundError:
        raise StepFailed(f"command not found: {cmd[0]}")
    return r.returncode, r.stdout, r.stderr


def must(cmd, cwd, env=None):
    code, out, err = run(cmd, cwd, env)
    if code != 0:
        raise StepFailed(f"`{' '.join(cmd)}` failed ({code}): {(err or out).strip()[:500]}")
    return out


def git(root, *args):
    return must(["git", *args], root).strip()


def is_ancestor(root, a, b):
    code, _, err = run(["git", "merge-base", "--is-ancestor", a, b], root)
    if code not in (0, 1):
        raise StepFailed(f"git merge-base failed: {err.strip()}")
    return code == 0


def describe(root, sha):
    code, out, _ = run(["git", "describe", "--tags", "--always", sha], root)
    return f"{sha[:12]} ({out.strip()})" if code == 0 and out.strip() else sha[:12]


def read_ci(root, repo, sha, ignore_checks=DEFAULT_IGNORED_CHECKS):
    lines = must(["gh", "api", "--paginate", f"repos/{repo}/commits/{sha}/check-runs?per_page=100",
                  "--jq", ".check_runs[] | [.name, .status, .conclusion] | @json"], root)
    runs = [tuple(json.loads(line)) for line in lines.splitlines() if line.strip()]
    status = json.loads(must(["gh", "api", f"repos/{repo}/commits/{sha}/status",
                              "--jq", "{state, total_count} | @json"], root).strip())
    return ci_verdict(runs, status.get("state"), status.get("total_count") or 0, ignore_checks=ignore_checks)


@contextmanager
def passes_kept_out(root, wait):
    """No collection pass runs in this block: see `visum/update_lock.py` for the two locks. Waits `wait` seconds at most
    for the passes already running, and raises StepFailed when one does not end."""
    held, limit = [], time.monotonic() + wait
    try:
        for path in (os.path.join(root, "visum"), root) if fcntl else ():       # the gate first: new passes wait there
            fd = os.open(path, os.O_RDONLY)
            held.append(fd)
            while True:
                try:
                    fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    break
                except BlockingIOError:
                    if time.monotonic() >= limit:
                        raise StepFailed(f"a collection pass is still running after {wait} s: the code did not move, "
                                         "run the update again") from None
                    time.sleep(0.2)
        yield
    except OSError as e:
        raise StepFailed(f"cannot keep collection passes out: {e}") from e
    finally:
        for fd in held:
            os.close(fd)


def update(args, report):
    root = git(args.checkout, "rev-parse", "--show-toplevel")
    if git(root, "status", "--porcelain", "--untracked-files=normal"):
        report.update(outcome="refused", reason=precheck(True, None)[1])
        return 1
    git(root, "fetch", "--tags", "--quiet", args.remote)
    report["steps"].append(f"fetched {args.remote}")
    tags = git(root, "tag", "--list", "v*").splitlines()
    ref, reason = target_ref(tags, args.main, args.remote)
    if ref is None:
        report.update(outcome="refused", reason=reason)
        return 1
    head = git(root, "rev-parse", "HEAD^{commit}")
    target = git(root, "rev-parse", f"{ref}^{{commit}}")
    report.update(old=describe(root, head), target=f"{ref} = {describe(root, target)}")
    rel = relation(is_ancestor(root, head, target), is_ancestor(root, target, head))
    decision, reason = precheck(False, rel)
    if decision != "continue":
        report.update(outcome="refused" if decision == "refuse" else "nothing to do", reason=reason)
        return 1 if decision == "refuse" else 0
    repo = args.repo or github_repo(git(root, "remote", "get-url", args.remote))
    if not repo:
        report.update(outcome="refused", reason="cannot tell the GitHub repository from the remote URL: pass --repo")
        return 1
    green, reason = read_ci(root, repo, target, ignore_checks=parse_ignored_checks(args.ignore_check))
    if not green:
        report.update(outcome="refused", reason=reason)
        return 1
    report["steps"].append(f"CI green on {target[:12]} ({repo})")
    visum = shlex.split(args.visum) if args.visum else [sys.executable, "-m", "visum"]
    env = dict(os.environ)
    if not args.visum:
        env["PYTHONPATH"] = root + (os.pathsep + env["PYTHONPATH"] if env.get("PYTHONPATH") else "")
    if args.dry_run:
        report["steps"] += ["would run: visum backup", f"would run: git merge --ff-only {target[:12]}",
                            "would run: visum state"]
        report.update(outcome="would update")
        return 0
    must(visum + ["backup"], root, env)
    report["steps"].append("visum backup done")
    with passes_kept_out(root, args.wait):
        git(root, "merge", "--ff-only", "--quiet", target)
        report.update(new=describe(root, git(root, "rev-parse", "HEAD")))
        report["steps"].append("fast-forwarded")
        try:
            must(visum + ["state"], root, env)
        except StepFailed as e:
            raise StepFailed(f"{e} (the code moved; to go back, restore the backup taken above together with "
                             f"`git checkout {head[:12]}`, never delete the database)")
    report["steps"].append("visum state done (migrations applied)")
    report.update(outcome="updated")
    return 0


def main(argv=None):
    p = argparse.ArgumentParser(description="Move a runtime checkout to a published, CI-green revision.")
    p.add_argument("--main", action="store_true", help="follow <remote>/main instead of the latest vX.Y.Z tag")
    p.add_argument("--dry-run", action="store_true", help="fetch and check CI, then only say what would be done")
    p.add_argument("--json", action="store_true", help="print the report as JSON")
    p.add_argument("--checkout", default=str(Path(__file__).resolve().parent.parent),
                   help="the runtime checkout (default: the clone holding this script)")
    p.add_argument("--remote", default="origin", help="remote to fetch (default: origin)")
    p.add_argument("--repo", help="GitHub OWNER/NAME (default: read from the remote URL)")
    p.add_argument("--visum", help="command line that runs visum (default: this checkout's code)")
    p.add_argument("--ignore-check", action="append", metavar="NAME",
                   help="check-run name to ignore (repeatable or comma-separated; default: deploy; pass '' to check all)")
    p.add_argument("--wait", type=int, default=90, metavar="SECONDS",
                   help="how long to wait for a running collection pass (default: 90; a Teams pass lasts 50 s at most)")
    args = p.parse_args(argv)
    report = {"dry_run": args.dry_run, "steps": []}
    try:
        code = update(args, report)
    except StepFailed as e:
        report.update(outcome="failed", reason=str(e))
        code = 2
    print(json.dumps(report, indent=2) if args.json else report_text(report))
    return code


if __name__ == "__main__":
    sys.exit(main())
