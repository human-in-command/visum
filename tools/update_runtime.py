#!/usr/bin/env python3
"""update_runtime.py: move a runtime checkout forward to a published, CI-green revision, and only then.

    python3 tools/update_runtime.py [--main] [--dry-run] [--json] [--checkout DIR] [--remote NAME] [--repo OWNER/NAME]
                                    [--visum CMD] [--ignore-check NAME] [--wait SECONDS]
    python3 tools/update_runtime.py --binary [--tag vX.Y.Z | --main] [--install-path PATH] [--dry-run] [--json] ...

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
   `git merge --ff-only <target>`, then `visum config migrate` as a dry run (a file with former names stops here, the
   owner converts it), then `visum state` (pending schema migrations apply);
7. report the old and the new revision.

--dry-run fetches and reads CI, then says what it would do: no backup, no move, no migration.
By default `visum` means the installed Go binary (`visum` on PATH, else the default install path below); --visum
replaces it with another command line (for example a launcher).

Binary mode (--binary) swaps a standalone Go `visum` executable instead of moving a checkout (the checkout mode above is
unchanged). It keeps the same discipline: nothing is replaced unless every check passed.

1. pick the target: --tag, else the latest published release (`vX.Y.Z`); with --main, the clean checkout at `<remote>/main`;
2. check through `gh api` that CI passed on that exact commit (same verdict as above);
3. pick this platform's artifact (`visum-linux-x86_64`, `visum-linux-arm64`, `visum-macos-arm64`, `visum-macos-x86_64`,
   `visum-windows-x86_64.exe`), download it with `SHA256SUMS.txt` and verify its SHA-256 strictly (a missing entry, a
   malformed line or a mismatch refuses the update); with --main, build it instead (`go build -trimpath ./cmd/visum`);
4. `visum backup` with the installed binary, keep collection passes out when a runtime checkout holds the lock files
   (`--wait`), stage the new binary (mode 0755) next to the installed one, keep the old one as `<name>.previous`,
   swap with one atomic `os.replace`, then the same `visum config migrate` dry run and `visum state`.
   A target without `config migrate` (1.x) is refused before anything is replaced while the configuration file holds no
   former name: 1.x would ignore its safeguards (--dry-run downloads nothing, so it does not tell).

--dry-run in binary mode reads CI and describes every step; it downloads, builds and writes nothing.
The default install path is `~/.local/bin/visum` (Linux, macOS) or `%LOCALAPPDATA%\\visum\\visum.exe` (Windows).

Requires git and an authenticated `gh` (read access is enough). Standard library only.
Exit status: 0 updated or nothing to do, 1 refused (local changes, no tag, not a fast-forward, CI not green),
2 a step failed (git, gh, `visum backup`, a pass that does not end, the move or `visum state`): the report says where it stopped.
"""
import argparse
import json
import hashlib
import os
import platform
import posixpath
import re
import shlex
import shutil
import subprocess
import sys
import tempfile
import time
import ntpath
from contextlib import contextmanager, nullcontext
from pathlib import Path

try:
    import fcntl
except ImportError:         # Windows: no flock, passes are not kept out
    fcntl = None

OK_CONCLUSIONS = {"success", "neutral", "skipped"}
DEFAULT_IGNORED_CHECKS = ("deploy",)
TAG = re.compile(r"^v(\d+)\.(\d+)\.(\d+)$")
EXPLICIT_TAG = re.compile(r"^v\d+\.\d+\.\d+(-rc\.\d+)?$")        # --tag also accepts a test version
DEFAULT_REPO = "human-in-command/visum"
SUMS_NAME = "SHA256SUMS.txt"
BINARY_ARTIFACTS = {
    ("linux", "x86_64"): "visum-linux-x86_64",
    ("linux", "arm64"): "visum-linux-arm64",
    ("macos", "arm64"): "visum-macos-arm64",
    ("macos", "x86_64"): "visum-macos-x86_64",
    ("windows", "x86_64"): "visum-windows-x86_64.exe",
}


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


# --- Binary mode: pure helpers ---------------------------------------------------------------------------------

def select_artifact(system, machine):
    """(artifact name, None) for `platform.system()` / `platform.machine()` values, or (None, reason) when no
    published binary exists for this platform."""
    os_name = {"linux": "linux", "darwin": "macos", "windows": "windows"}.get(str(system).strip().lower())
    arch = {"x86_64": "x86_64", "amd64": "x86_64", "x64": "x86_64",
            "aarch64": "arm64", "arm64": "arm64"}.get(str(machine).strip().lower())
    name = BINARY_ARTIFACTS.get((os_name, arch))
    if name is None:
        return None, f"no published binary for {system}/{machine}"
    return name, None


def default_install_path(system, home, local_app_data=None):
    """Where the standalone binary lives by default: `~/.local/bin/visum`, or `%LOCALAPPDATA%\\visum\\visum.exe`."""
    if str(system).strip().lower() == "windows":
        base = local_app_data or ntpath.join(home, "AppData", "Local")
        return ntpath.join(base, "visum", "visum.exe")
    return posixpath.join(home, ".local", "bin", "visum")


def parse_sha256sums(text):
    """{file name: lowercase hex digest} from a `sha256sum` file (`<hex>  name`, `<hex> *name`, `./name` accepted).

    Raises ValueError on any malformed line or on one name listed with two different digests: a doubtful list is
    never trusted."""
    sums = {}
    for number, line in enumerate(text.splitlines(), 1):
        if not line.strip():
            continue
        m = re.match(r"^([0-9a-fA-F]{64})[ \t]+\*?(.+?)\s*$", line)
        if not m:
            raise ValueError(f"malformed line {number}")
        name = m.group(2)
        while name.startswith("./"):
            name = name[2:]
        digest = m.group(1).lower()
        if sums.setdefault(name, digest) != digest:
            raise ValueError(f"conflicting entries for {name}")
    return sums


def verify_sha256(sums_text, name, actual):
    """(ok, reason): `actual` (hex digest of the downloaded file) must equal the listed digest of `name`."""
    try:
        sums = parse_sha256sums(sums_text)
    except ValueError as e:
        return False, f"{SUMS_NAME} is unusable: {e}"
    expected = sums.get(name)
    if expected is None:
        return False, f"no SHA-256 entry for {name} in {SUMS_NAME}"
    actual = str(actual).strip().lower()
    if expected != actual:
        return False, f"SHA-256 mismatch for {name}: expected {expected}, got {actual}"
    return True, None


def main_build_precheck(dirty, head, target):
    """(ok, reason) for `--binary --main`: the binary is built from the checkout, which must be clean and already at
    the CI-checked target commit (move it first with the checkout mode)."""
    if dirty:
        return False, "the checkout has local changes: a binary is built only from a clean checkout"
    if head != target:
        return False, ("the checkout is not at the target commit: update it first "
                       "(`python3 tools/update_runtime.py --main`), then build")
    return True, None


DEFAULT_GO_JOBS = 2


def go_jobs(env=None):
    """Positive GOMAXPROCS from the environment, or DEFAULT_GO_JOBS (2). Pure."""
    raw = (os.environ if env is None else env).get("GOMAXPROCS", "").strip()
    try:
        value = int(raw)
    except ValueError:
        return DEFAULT_GO_JOBS
    return value if value > 0 else DEFAULT_GO_JOBS


def binary_plan(source, target, artifact, install_path, installed, wait, locked=True):
    """The ordered steps of a binary update, as sentences ("would ..."), for --dry-run.

    source: "release" (download and verify) or "main" (build from the checkout); installed: whether a binary is
    already at install_path (nothing to back up on a first install)."""
    steps = [f"would check that CI is green on {target}"]
    if source == "release":
        steps += [f"would download {artifact} and {SUMS_NAME} from release {target}",
                  f"would verify the SHA-256 of {artifact} against {SUMS_NAME} "
                  "(refused on a missing entry, a malformed line or a mismatch)"]
    else:
        steps.append(f"would build the binary with `go build -trimpath -p {go_jobs()} ./cmd/visum` into a temporary file")
    steps.append("would run: visum backup" if installed else "would skip the backup (no installed binary yet)")
    steps.append(f"would keep collection passes out (waits {wait} s at most)" if locked
                 else "would not keep collection passes out (no runtime checkout holds the lock files)")
    steps.append(f"would stage the new binary (mode 0755) next to {install_path}")
    if installed:
        steps.append(f"would keep the installed binary as {install_path}.previous")
    steps += [f"would swap it in atomically (os.replace) at {install_path}",
              "would run: visum config migrate (dry run)", "would run: visum state"]
    return steps


def rollback_hint(swapped, backed_up, install_path, previous_kept):
    """What to tell the owner when a step failed after the backup or the swap."""
    if not swapped:
        return ("the installed binary was not replaced"
                + ("; the backup taken above is harmless" if backed_up else ""))
    parts = [f"the new binary is installed at {install_path}"]
    if previous_kept:
        parts.append(f"to go back, put {install_path}.previous back in place")
    if backed_up:
        parts.append("restore the backup taken above (never delete the database)")
    return "; ".join(parts)


def github_repo(url):
    """`owner/name` from a remote URL (https, ssh or scp-like), or None."""
    m = re.match(r"^(?:[a-z+]+://)?(?:[^@/]+@)?[^:/]+[:/](?:\d+/)?([^/]+)/([^/]+?)(?:\.git)?/?$", url.strip())
    return f"{m.group(1)}/{m.group(2)}" if m else None


def report_text(report):
    """Human-readable report, one line per fact."""
    lines = [f"{'dry run: ' if report.get('dry_run') else ''}{report['outcome']}"
             + (f": {report['reason']}" if report.get("reason") else "")]
    for key in ("target", "old", "new", "artifact", "install_path", "sha256"):
        if report.get(key):
            lines.append(f"  {key}: {report[key]}")
    for step in report.get("steps", []):
        lines.append(f"  - {step}")
    return "\n".join(lines)


# ---------------------------------------------------------------------------------------------------------------
# Side effects.

class StepFailed(Exception):
    pass


def local_env(env=None):
    """`env` for the `config` calls alone: the socket refuses `config`, and `config migrate` every client key."""
    base = os.environ if env is None else env
    dropped = ("VISUM_CLIENT_KEY", "VISUM_SOCKET")
    if not any(name in base for name in dropped):
        return env
    return {name: value for name, value in base.items() if name not in dropped}


def knows_config_migrate(visum, cwd):
    try:
        must(visum + ["config", "--help"], cwd, local_env())
    except StepFailed:
        return False                            # a 1.x binary has no such command
    return True


def downgrade_check(visum, candidate, cwd, work):
    """(refusal, environment for `visum backup`) when `candidate` may replace `visum`.

    A 1.x binary ignores the English configuration names, so safeguards such as never_write would stop applying, with no more
    than a warning: refused while the file holds no former name. With the former file put back, `visum` itself refuses it, so
    the backup reads a converted copy kept in `work`; the owner's file is not written."""
    if not knows_config_migrate(visum, cwd):
        return None, None
    os.chmod(candidate, 0o755)                  # a downloaded file is not executable yet
    if knows_config_migrate([candidate], cwd):
        return None, None
    data = json.loads(must(visum + ["--json", "config", "migrate"], cwd, local_env()))["data"]
    path = data["path"]
    if not os.path.isfile(path):
        return None, None
    if not data["changes"]:
        return (f"the target is a 1.x binary and {path} holds no former name: 1.x ignores the English names, so "
                "safeguards such as never_write would stop applying, with no more than a warning. Put back the copy that "
                f"`visum config migrate --write` kept ({path}.bak, or .bak.N for a later one), then run this again"), None
    converted = os.path.join(work, "assistant.ini")
    shutil.copyfile(path, converted)
    env = dict(os.environ, ASSISTANT_CONF=converted)
    must(visum + ["config", "migrate", "--write"], cwd, local_env(env))
    return None, env


def require_converted_config(visum, cwd):
    """Dry run only: `visum state` refuses a file with former names, and converting it is the owner's call."""
    if not knows_config_migrate(visum, cwd):
        return
    out = must(visum + ["config", "migrate"], cwd, local_env()) or ""
    if "config migrate --write" in out:
        raise StepFailed("the configuration file uses former names: run `visum config migrate --write`, "
                         f"then `visum state`\n{out.strip()}")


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
    """No collection pass runs in this block: see `cmd/visum/update_lock.go` for the two locks. Waits `wait` seconds at most
    for the passes already running, and raises StepFailed when one does not end."""
    held, limit = [], time.monotonic() + wait
    try:
        for path in (os.path.join(root, "tools"), root) if fcntl else ():       # the gate first: new passes wait there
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
    visum = shlex.split(args.visum) if args.visum else [
        shutil.which("visum")
        or default_install_path(platform.system(), str(Path.home()), os.environ.get("LOCALAPPDATA"))]
    if args.dry_run:
        report["steps"] += ["would run: visum backup", f"would run: git merge --ff-only {target[:12]}",
                            "would run: visum config migrate (dry run)", "would run: visum state"]
        report.update(outcome="would update")
        return 0
    must(visum + ["backup"], root)
    report["steps"].append("visum backup done")
    with passes_kept_out(root, args.wait):
        git(root, "merge", "--ff-only", "--quiet", target)
        report.update(new=describe(root, git(root, "rev-parse", "HEAD")))
        report["steps"].append("fast-forwarded")
        try:
            require_converted_config(visum, root)
            must(visum + ["state"], root)
        except StepFailed as e:
            raise StepFailed(f"{e} (the code moved; to go back, restore the backup taken above together with "
                             f"`git checkout {head[:12]}`, never delete the database)")
    report["steps"].append("visum state done (migrations applied)")
    report.update(outcome="updated")
    return 0


# --- Binary mode: side effects ---------------------------------------------------------------------------------

def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def binary_version(path):
    """First line of `<binary> --version`, or None (best effort, only for the report)."""
    try:
        code, out, _ = run([path, "--version"], None)
    except (StepFailed, OSError):
        return None
    return out.strip().splitlines()[0] if code == 0 and out.strip() else None


def lock_root(checkout):
    """The checkout a collection pass locks (the one holding `tools/update_runtime.py`), or None."""
    root = os.path.abspath(checkout)
    return root if os.path.isfile(os.path.join(root, "tools", "update_runtime.py")) else None


def stage_and_swap(source, install_path):
    """Copy `source` next to `install_path` (mode 0755), keep the old binary as `.previous`, then one os.replace.
    Returns True when a previous binary was kept."""
    directory = os.path.dirname(os.path.abspath(install_path))
    os.makedirs(directory, exist_ok=True)
    fd, staged = tempfile.mkstemp(dir=directory, prefix=".visum-new-")
    kept = False
    try:
        with os.fdopen(fd, "wb") as out, open(source, "rb") as src:
            shutil.copyfileobj(src, out)
            out.flush()
            os.fsync(out.fileno())
        os.chmod(staged, 0o755)
        if os.path.exists(install_path):
            shutil.copy2(install_path, install_path + ".previous")
            kept = True
        os.replace(staged, install_path)
    except OSError as e:
        raise StepFailed(f"cannot swap the binary at {install_path}: {e} (on Windows, stop the scheduled tasks "
                         "and any running visum first)") from e
    finally:
        if os.path.exists(staged):
            os.unlink(staged)
    return kept


def update_binary(args, report):
    artifact, reason = select_artifact(platform.system(), platform.machine())
    if artifact is None:
        report.update(outcome="refused", reason=reason)
        return 1
    install = args.install_path or default_install_path(platform.system(), str(Path.home()),
                                                         os.environ.get("LOCALAPPDATA"))
    installed = os.path.isfile(install)
    checkout = args.checkout if os.path.isdir(args.checkout) else None
    root, head = None, None
    if args.main:
        root = git(args.checkout, "rev-parse", "--show-toplevel")
        dirty = bool(git(root, "status", "--porcelain", "--untracked-files=normal"))
        git(root, "fetch", "--tags", "--quiet", args.remote)
        report["steps"].append(f"fetched {args.remote}")
        head = git(root, "rev-parse", "HEAD^{commit}")
        sha = git(root, "rev-parse", f"{args.remote}/main^{{commit}}")
        label = f"{args.remote}/main"
        ok, reason = main_build_precheck(dirty, head, sha)
        if not ok:
            report.update(outcome="refused", reason=reason)
            return 1
        repo = args.repo or github_repo(git(root, "remote", "get-url", args.remote)) or DEFAULT_REPO
        tag = None
    else:
        repo = args.repo or DEFAULT_REPO
        tag = args.tag or must(["gh", "api", f"repos/{repo}/releases/latest", "--jq", ".tag_name"], checkout).strip()
        if not EXPLICIT_TAG.match(tag):
            report.update(outcome="refused", reason=f"not a release tag (vX.Y.Z): {tag}")
            return 1
        sha = must(["gh", "api", f"repos/{repo}/commits/{tag}", "--jq", ".sha"], checkout).strip()
        label = tag
    report.update(target=f"{label} = {sha[:12]}", artifact=artifact, install_path=install,
                  old=binary_version(install) if installed else None)
    green, reason = read_ci(checkout, repo, sha, ignore_checks=parse_ignored_checks(args.ignore_check))
    if not green:
        report.update(outcome="refused", reason=reason)
        return 1
    report["steps"].append(f"CI green on {sha[:12]} ({repo})")
    lock = lock_root(args.checkout) if fcntl else None
    if args.dry_run:
        report["steps"] += binary_plan("main" if args.main else "release", label, artifact, install, installed,
                                       args.wait, locked=lock is not None)
        report.update(outcome="would update")
        return 0
    with tempfile.TemporaryDirectory(prefix="visum-update-") as work:
        if args.main:
            candidate = os.path.join(work, artifact)
            jobs = go_jobs()
            env = dict(os.environ, CGO_ENABLED="0", GOMAXPROCS=str(jobs))
            code, _, err = run(["go", "build", "-trimpath", "-p", str(jobs), "-ldflags",
                                f"-s -w -X main.version=main-{sha[:12]}", "-o", candidate, "./cmd/visum"],
                               root, env)
            if code != 0:
                raise StepFailed(f"go build failed ({code}): {err.strip()[:500]}")
            report["steps"].append("built from the checkout")
        else:
            must(["gh", "release", "download", tag, "--repo", repo, "--dir", work, "--clobber",
                  "--pattern", artifact, "--pattern", SUMS_NAME], checkout)
            candidate = os.path.join(work, artifact)
            try:
                digest, sums_text = sha256_file(candidate), Path(work, SUMS_NAME).read_text(encoding="utf-8")
            except (OSError, UnicodeDecodeError) as e:
                raise StepFailed(f"cannot read the downloaded files: {e}") from e
            ok, reason = verify_sha256(sums_text, artifact, digest)
            if not ok:
                report.update(outcome="refused", reason=reason)       # nothing was replaced
                return 1
            report["sha256"] = digest
            report["steps"].append(f"SHA-256 verified against {SUMS_NAME}")
        visum = shlex.split(args.visum) if args.visum else [install]
        backup_env = None
        if installed or args.visum:
            refusal, backup_env = downgrade_check(visum, candidate, checkout, work)
            if refusal:
                report.update(outcome="refused", reason=refusal)      # nothing was replaced
                return 1
        backed_up = swapped = kept = False
        try:
            if installed or args.visum:
                must(visum + ["backup"], checkout, backup_env)
                backed_up = True
                report["steps"].append("visum backup done")
            else:
                report["steps"].append("no installed binary: backup skipped")
            with passes_kept_out(lock, args.wait) if lock else nullcontext():
                kept = stage_and_swap(candidate, install)
                swapped = True
                report["steps"].append(f"swapped atomically at {install}")
                require_converted_config(visum, checkout)
                must(visum + ["state"], checkout)
        except StepFailed as e:
            raise StepFailed(f"{e} ({rollback_hint(swapped, backed_up, install, kept)})") from e
    report["steps"].append("visum state done (migrations applied)")
    report.update(outcome="updated", new=binary_version(install))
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
    p.add_argument("--visum", help="command line that runs visum (default: the installed binary)")
    p.add_argument("--ignore-check", action="append", metavar="NAME",
                   help="check-run name to ignore (repeatable or comma-separated; default: deploy; pass '' to check all)")
    p.add_argument("--wait", type=int, default=90, metavar="SECONDS",
                   help="how long to wait for a running collection pass (default: 90; a Teams pass lasts 50 s at most)")
    p.add_argument("--binary", action="store_true",
                   help="swap the standalone Go binary (SHA-256 verified) instead of moving a checkout")
    p.add_argument("--tag", metavar="vX.Y.Z", help="with --binary: the release to install (default: the latest release)")
    p.add_argument("--install-path", metavar="PATH",
                   help="with --binary: the binary to replace (default: ~/.local/bin/visum, "
                        "%%LOCALAPPDATA%%\\visum\\visum.exe on Windows)")
    args = p.parse_args(argv)
    if (args.tag or args.install_path) and not args.binary:
        p.error("--tag and --install-path need --binary")
    if args.tag and args.main:
        p.error("--tag and --main are exclusive")
    report = {"dry_run": args.dry_run, "steps": []}
    try:
        code = update_binary(args, report) if args.binary else update(args, report)
    except StepFailed as e:
        report.update(outcome="failed", reason=str(e))
        code = 2
    print(json.dumps(report, indent=2) if args.json else report_text(report))
    return code


if __name__ == "__main__":
    sys.exit(main())
