#!/usr/bin/env python3
"""form_check.py: the rules on form that CI would refuse, checked on a branch before it is pushed (git `pre-push`
hook, after the leak gate).

    python3 tools/form_check.py                      # the hook gives the pushed refs on stdin
    python3 tools/form_check.py --base origin/main   # by hand: what the branch changes since that ref,
                                                     # stdin is not read

Three rules, on what changed since the base (origin/main by default) only: the function limits of
.github/golangci-limits.yml (golangci-lint --new-from-rev, on the changed packages), the file length ceiling and
the ban on `os` in internal/core (both of internal/architecture_test.go). No build of the whole project, no test.
CI stays the reference: whatever this check cannot run, it says in one line and lets the push go.

Standard library only. Tested offline in tests/test_form_check.py.
"""
import argparse
import os
import re
import shutil
import subprocess
import sys

BASE_REF = "origin/main"
LIMITS_CONFIG = ".github/golangci-limits.yml"
MAX_FILE_LINES = 600  # maxFileLines of internal/architecture_test.go
CORE_DIR = "internal/core/"
LINT_TIMEOUT = 50  # seconds: the whole check stays under a minute
DEFAULT_GO_JOBS = 2

ADVICE = {
    "funlen": "split the function: move a step of it into a function of its own",
    "gocognit": "flatten the function: return early, or move a branch into a function of its own",
    "file-length": "split the file by responsibility",
    "core-imports-os": "keep internal/core pure: do the reading or writing in the caller and pass the value in",
}

TOKEN = re.compile(r'(?P<skip>\s+|//[^\n]*|/\*.*?\*/|;)|(?P<string>"(?:\\.|[^"\\\n])*"|`[^`]*`)'
                   r'|(?P<word>\w+)|(?P<other>.)', re.S)
FINDING = re.compile(r"^(?P<path>.+?\.go):(?P<line>\d+):(?:\d+:)? (?P<text>.*) \((?P<rule>funlen|gocognit)\)\s*$")


def go_imports(source):
    """[(import path, line)] of a Go file: the import declarations that follow the package clause. Pure."""
    tokens = [(m.lastgroup, m.group(), m.start()) for m in TOKEN.finditer(source.lstrip("\ufeff"))
              if m.lastgroup != "skip"]
    out, i = [], 2  # past `package name`
    while i < len(tokens) and tokens[i][1] == "import":
        i += 1
        grouped = i < len(tokens) and tokens[i][1] == "("
        i += grouped
        while i < len(tokens) and tokens[i][1] != ")":
            kind, value, start = tokens[i]
            i += 1
            if kind == "string":
                out.append((value[1:-1], source.count("\n", 0, start) + 1))
                if not grouped:
                    break
        i += grouped
    return out


def file_findings(path, source):
    """[(path, line, rule, text)] of the two architecture rules on one Go file. Pure."""
    out = []
    lines = source.count("\n") + (1 if source and not source.endswith("\n") else 0)
    if not path.endswith("_test.go") and lines > MAX_FILE_LINES:
        out.append((path, 1, "file-length", "%d lines, ceiling is %d" % (lines, MAX_FILE_LINES)))
    if path.startswith(CORE_DIR):
        for imported, line in go_imports(source):
            if imported == "os" or imported.startswith("os/"):
                out.append((path, line, "core-imports-os", "imports %s" % imported))
    return out


def lint_findings(output, changed):
    """[(path, line, rule, text)] of the function limits in golangci-lint's text output, changed files only.
    The paths it prints are relative to the root or to the folder of its configuration. Pure."""
    out = []
    for line in output.splitlines():
        m = FINDING.match(line)
        if not m:
            continue
        printed = m.group("path").replace("\\", "/")
        while printed.startswith("../"):
            printed = printed[3:]
        path = next((c for c in changed if printed == c or printed.endswith("/" + c)), None)
        if path:
            out.append((path, int(m.group("line")), m.group("rule"), m.group("text")))
    return out


def find_tool(name):
    """A program on the PATH, else where `go install` puts it, which many shells leave out of the PATH."""
    go_path = os.environ.get("GOPATH") or os.path.join(os.path.expanduser("~"), "go")
    return shutil.which(name) or shutil.which(name, path=os.environ.get("GOBIN") or os.path.join(go_path, "bin"))


def in_root_module(root, path):
    """Whether a changed file belongs to the root Go module, the only one CI checks the limits on: a folder with its
    own go.mod (a bridge) is another module, and golangci-lint refuses its packages from the root."""
    folder = os.path.dirname(path)
    while folder:
        if os.path.exists(os.path.join(root, folder, "go.mod")):
            return False
        folder = os.path.dirname(folder)
    return True


def go_jobs(env=None):
    """Positive GOMAXPROCS from the environment, or DEFAULT_GO_JOBS (2). Pure."""
    raw = (os.environ if env is None else env).get("GOMAXPROCS", "").strip()
    try:
        value = int(raw)
    except ValueError:
        return DEFAULT_GO_JOBS
    return value if value > 0 else DEFAULT_GO_JOBS


def lint(root, base, changed, say, which=find_tool, run=subprocess.run):
    """The function limits on the changed packages; [] with one line said when golangci-lint cannot tell."""
    changed = [p for p in changed if in_root_module(root, p)]
    if not changed:
        return []
    binary = which("golangci-lint")
    if not binary:
        say("form check: golangci-lint is not installed, function limits not checked (CI checks them)")
        return []
    jobs = go_jobs()
    packages = sorted({"./" + os.path.dirname(p) for p in changed})
    command = [binary, "run", "--color=never", "--allow-parallel-runners",
               "--concurrency=" + str(jobs), "-c", LIMITS_CONFIG,
               "--new-from-rev=" + base] + packages
    try:
        # As CI builds: what compiles only elsewhere is not checked there either.
        done = run(command, cwd=root,
                   env=dict(os.environ, GOOS="linux", CGO_ENABLED="0", GOMAXPROCS=str(jobs)),
                   capture_output=True, encoding="utf-8", errors="replace", timeout=LINT_TIMEOUT)
    except subprocess.TimeoutExpired:
        say("form check: golangci-lint passed %d s, function limits not checked (CI checks them)" % LINT_TIMEOUT)
        return []
    found = lint_findings(done.stdout, changed)
    if done.returncode != 0 and not found:
        reason = (done.stderr or done.stdout).strip().splitlines()
        say("form check: golangci-lint failed, function limits not checked: %s"
            % (reason[-1] if reason else "exit %d" % done.returncode))
    return found


def git(root, *args):
    return subprocess.run(["git", "-C", root] + list(args), capture_output=True, check=True,
                          encoding="utf-8", errors="replace").stdout


def pushes_head(root, refs_text):
    """Whether the checked-out commit is among what is pushed: the check reads the work tree, so it says nothing of
    another branch or of a deletion. No ref at all (run by hand) checks the work tree."""
    refs = [parts for parts in (line.split() for line in refs_text.splitlines()) if len(parts) == 4]
    if not refs:
        return True
    head = git(root, "rev-parse", "HEAD").strip()
    for _, local, _, _ in refs:
        if set(local) != {"0"} and git(root, "rev-parse", local + "^{commit}").strip() == head:
            return True
    return False


def check(root, refs_text, say, which=find_tool, run=subprocess.run, base_ref=BASE_REF):
    """0 when nothing is refused, 1 with each finding said."""
    if not pushes_head(root, refs_text):
        say("form check: the pushed ref is not the checked-out commit, not checked (CI checks it)")
        return 0
    try:
        base = git(root, "merge-base", base_ref, "HEAD").strip()
    except subprocess.CalledProcessError:
        say("form check: no common commit with %s, not checked (git fetch origin)" % base_ref)
        return 0
    names = git(root, "diff", "--name-only", "--no-renames", "--diff-filter=d", "-z", base, "--", "*.go")
    changed = [p for p in names.split("\0") if p and not p.startswith("vendor/")]
    if not changed:
        return 0
    found = []
    for path in changed:
        with open(os.path.join(root, path), encoding="utf-8", errors="replace") as f:
            found += file_findings(path, f.read())
    found += lint(root, base, changed, say, which=which, run=run)
    for path, line, rule, text in found:
        say("%s:%d: [%s] %s\n    fix: %s" % (path, line, rule, text, ADVICE[rule]))
    if not found:
        return 0
    say("form check: push refused, %d finding(s) that CI would refuse too" % len(found))
    return 1


def main(argv=None):
    parser = argparse.ArgumentParser(description="Check the form of what the branch changes.", allow_abbrev=False)
    parser.add_argument("--base", metavar="REF",
                        help="compare with REF instead of %s, without reading stdin" % BASE_REF)
    args = parser.parse_args(argv)  # outside the try: a wrong option exits 2

    def say(text):
        print(text, file=sys.stderr)

    try:
        by_hand = args.base is not None
        refs_text = "" if by_hand or sys.stdin.isatty() else sys.stdin.read()
        root = git(".", "rev-parse", "--show-toplevel").strip()
        return check(root, refs_text, say, base_ref=args.base if by_hand else BASE_REF)
    except Exception as e:  # a check that breaks never holds a push: CI stays the reference
        say("form check: could not run, not checked (%s: %s)" % (type(e).__name__, e))
        return 0


if __name__ == "__main__":
    sys.exit(main())
