#!/usr/bin/env python3
"""Parity harness of the Visum CLI: the Python implementation is the reference, the Go one must answer the same.

    python3 tools/parity/run.py --self-check                 # the harness checks itself (Python against Python)
    python3 tools/parity/run.py --go-bin PATH                # Python against the Go binary, enabled scenarios
    python3 tools/parity/run.py --go-bin PATH --epic 0       # only the scenarios of one epic (repeatable)
    python3 tools/parity/run.py --go-bin PATH --scenario ID  # one scenario, even a disabled one (repeatable)

Every command line runs in a hermetic environment of its own: a temporary home folder (HOME, XDG_*), no inherited
ASSISTANT_* / VISUM_* variable, a configuration file that does not exist, `ASSISTANT_DB` on a fresh copy of the
scenario's fixture, `VISUM_LANG=en`, `TZ=UTC`. Nothing reads the owner's configuration, database or accounts.

`--self-check` builds the four fixtures and verifies them (mode 0600, schema version, foreign keys), validates the
manifest, runs every selected scenario twice against Python and requires identical answers (the harness is
deterministic) with the expected exit code, checks the databases a scenario migrates against a reference migrated in
process, and injects a divergence to prove the comparator sees it.

Exit status: 0 parity, 1 divergence, 2 usage.
"""
import argparse
import contextlib
import json
import os
import shutil
import stat
import subprocess
import sys
import tempfile

_TOOLS = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
if _TOOLS not in sys.path:
    sys.path.insert(0, _TOOLS)

from parity import REPO_ROOT, compare, fixtures, scenarios  # noqa: E402

if REPO_ROOT not in sys.path:
    sys.path.insert(0, REPO_ROOT)

EXIT_PARITY, EXIT_DIVERGENCE, EXIT_USAGE = 0, 1, 2
TIMEOUT_SECONDS = 180
HOME_VARS = (("HOME", ""), ("USERPROFILE", ""), ("XDG_CONFIG_HOME", ".config"), ("XDG_DATA_HOME", ".local/share"),
             ("XDG_STATE_HOME", ".local/state"), ("XDG_CACHE_HOME", ".cache"), ("APPDATA", "AppData/Roaming"),
             ("LOCALAPPDATA", "AppData/Local"))
# What a process needs to start at all; everything else is set here or left out.
INHERITED = ("PATH", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT")
PURGED_PREFIXES = ("ASSISTANT_", "VISUM_")


# ---------------------------------------------------------------- environments
def _home_vars(home):
    out = {}
    for name, sub in HOME_VARS:
        path = os.path.join(home, sub) if sub else home
        os.makedirs(path, mode=0o700, exist_ok=True)
        out[name] = path
    return out


def hermetic_env(run_dir, db_path, base_env=None):
    """The environment of one run, built from scratch: only `INHERITED` comes from `base_env`. Creates the folders."""
    base_env = os.environ if base_env is None else base_env
    env = {k: base_env[k] for k in INHERITED if k in base_env}
    env.update(_home_vars(os.path.join(run_dir, "home")))
    tmp = os.path.join(run_dir, "tmp")
    os.makedirs(tmp, mode=0o700, exist_ok=True)
    env.update(TMPDIR=tmp, TEMP=tmp, TMP=tmp,
               ASSISTANT_CONF=os.path.join(run_dir, "absent", "visum.ini"), ASSISTANT_DB=db_path,
               VISUM_LANG="en", TZ="UTC", LANG="C.UTF-8", LC_ALL="C.UTF-8", NO_COLOR="1",
               PYTHONPATH=REPO_ROOT, PYTHONUTF8="1", PYTHONDONTWRITEBYTECODE="1", PYTHONHASHSEED="0")
    return env


@contextlib.contextmanager
def isolated_process_env(work):
    """This process, while it builds the fixtures: home folders in `work`, no ASSISTANT_* / VISUM_* variable, English,
    UTC. The previous environment comes back afterwards."""
    saved = dict(os.environ)
    try:
        for name in list(os.environ):
            if name.startswith(PURGED_PREFIXES):
                del os.environ[name]
        os.environ.update(_home_vars(os.path.join(work, "builder-home")))
        os.environ.update(VISUM_LANG="en", TZ="UTC", ASSISTANT_CONF=os.path.join(work, "absent", "visum.ini"))
        yield
    finally:
        os.environ.clear()
        os.environ.update(saved)


# ---------------------------------------------------------------- running one command line
def python_command(argv):
    return [sys.executable, "-m", "visum", *argv]


def go_command(go_bin):
    return lambda argv: [go_bin, *argv]


def execute(impl, command, scenario, templates, work):
    """Runs `scenario` with `command(argv)` in a fresh run folder and returns its `compare.Run`."""
    run_dir = tempfile.mkdtemp(prefix="%s-%s-" % (scenario.id, impl), dir=work)
    db_dir = os.path.join(run_dir, "db")
    if scenario.fixture:
        db_path = fixtures.fresh_copy(templates[scenario.fixture], db_dir)
    else:
        os.makedirs(db_dir, mode=0o700, exist_ok=True)
        db_path = os.path.join(db_dir, fixtures.DB_FILE)        # absent: such a command opens no database
    if scenario.seed:
        fixtures.apply_seed(db_path, scenario.seed)
    env = hermetic_env(run_dir, db_path)
    roots = tuple(dict.fromkeys((run_dir, os.path.realpath(run_dir))))
    try:
        for pre_argv in scenario.setup:
            subprocess.run(command(list(pre_argv)), cwd=run_dir, env=env, stdin=subprocess.DEVNULL,
                           capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=TIMEOUT_SECONDS)
        p = subprocess.run(command(list(scenario.argv)), cwd=run_dir, env=env, stdin=subprocess.DEVNULL,
                           capture_output=True, text=True, encoding="utf-8", errors="replace", timeout=TIMEOUT_SECONDS)
        code, out, err = p.returncode, p.stdout, p.stderr
    except subprocess.TimeoutExpired:
        code, out, err = -1, "", "timeout after %d s" % TIMEOUT_SECONDS
    except OSError as e:
        code, out, err = -1, "", "cannot start: %s" % e
    schema = compare.schema_snapshot(db_path) if scenario.check_db_schema else None
    return compare.Run(impl, code, out, err, roots, schema)


# ---------------------------------------------------------------- self-check
def verify_fixture(name, path, latest):
    """Problems of a freshly built fixture (a list of strings, empty when sound)."""
    from assistant.noyau import schema
    problems = []
    if os.name == "posix" and stat.S_IMODE(os.stat(path).st_mode) != fixtures.FILE_MODE:
        problems.append("%s: mode %o, expected 600" % (name, stat.S_IMODE(os.stat(path).st_mode)))
    for suffix in ("-wal", "-shm", "-journal"):
        if os.path.exists(path + suffix):
            problems.append("%s: leftover %s file" % (name, suffix))
    info = fixtures.inspect(path)
    expected = {"fresh": 0, "v0_3_2": schema.VERSION_0_3_2}.get(name, latest)
    if info["user_version"] != expected:
        problems.append("%s: user_version %s, expected %s" % (name, info["user_version"], expected))
    if info["foreign_key_check"]:
        problems.append("%s: %d foreign key violations" % (name, len(info["foreign_key_check"])))
    if name == "fresh" and info["tables"]:
        problems.append("fresh: %d tables, expected none" % len(info["tables"]))
    if name == "v0_3_2" and not schema.TABLES_0_3_2 <= set(info["tables"]):
        problems.append("v0_3_2: tables of the 0.3.2 schema missing")
    return problems


def reference_schema(work):
    """Schema of a database migrated in process by `depot.ouvrir`: what every migrated fixture must end with."""
    from assistant.noyau import depot
    path = os.path.join(work, "reference", fixtures.DB_FILE)
    depot.ouvrir(path).close()
    return compare.schema_snapshot(path)


def _canary(scenario, run):
    """A copy of `run` with a divergence injected (exit code and, in JSON, `ok` / `error.code`): the comparator must
    report it, or it is blind."""
    stdout = run.stdout
    try:
        doc = json.loads(stdout)
        if isinstance(doc, dict):
            doc["ok"] = not doc.get("ok")
            if isinstance(doc.get("error"), dict):
                doc["error"]["code"] = "canary"
        stdout = json.dumps(doc, ensure_ascii=False, indent=1)
    except ValueError:
        stdout += "canary"
    mutated = compare.Run("canary", run.exit_code + 1, stdout, run.stderr, run.tmp_roots, run.schema)
    report = compare.compare_runs(scenario, run, mutated)
    paths = {f.path for f in report.findings}
    return "exit_code" in paths and (scenario.stdout != "json" or "$.ok" in paths)


def self_check(selected, templates, work, out):
    """0 when the harness is sound on `selected`, else 1. Prints one line per check."""
    failures = 0

    def fail(text):
        nonlocal failures
        failures += 1
        print("FAIL " + text, file=out)

    for problem in scenarios.validate(fixture_names=fixtures.NAMES):
        fail("manifest: " + problem)
    latest = fixtures.latest_version()
    for name, path in templates.items():
        problems = verify_fixture(name, path, latest)
        for problem in problems:
            fail("fixture " + problem)
        if not problems:
            print("PASS fixture %s" % name, file=out)
    reference = reference_schema(work) if any(s.check_db_schema for s in selected) else None
    canary_done = False
    for s in selected:
        first = execute("python", python_command, s, templates, work)
        second = execute("python-again", python_command, s, templates, work)
        report = compare.compare_runs(s, first, second)
        if s.expect_exit is not None and first.exit_code != s.expect_exit:
            report.findings.append(compare.Finding("exit_code", s.expect_exit, first.exit_code,
                                                   "expected exit %s, got %s; stderr: %s"
                                                   % (s.expect_exit, first.exit_code, first.stderr.strip()[-300:])))
        if s.check_db_schema:
            report.findings += compare.check_migrated(first.schema, latest)
            report.findings += [compare.Finding("reference " + f.path, f.reference, f.candidate, f.detail)
                                for f in compare.compare_schemas(reference, first.schema)]
        if report.ok:
            print(report.text(), file=out)
        else:
            fail(report.text()[5:])
        if not canary_done and s.stdout == "json" and first.stdout.strip():
            canary_done = True
            if _canary(s, first):
                print("PASS canary: an injected divergence on %s is reported" % s.id, file=out)
            else:
                fail("canary: the comparator missed a divergence injected on %s" % s.id)
    return 1 if failures else 0


# ---------------------------------------------------------------- Python against Go
def compare_go(selected, templates, work, go_bin, out):
    """0 when Go answers every selected scenario like Python, else 1."""
    failed = 0
    for s in selected:
        ref = execute("python", python_command, s, templates, work)
        cand = execute("go", go_command(go_bin), s, templates, work)
        report = compare.compare_runs(s, ref, cand)
        print(report.text(), file=out)
        failed += not report.ok
    print("parity: %d passed, %d failed" % (len(selected) - failed, failed), file=out)
    return 1 if failed else 0


# ---------------------------------------------------------------- command line
def parser():
    p = argparse.ArgumentParser(prog="run.py", description="CLI/JSON parity harness (Python reference vs Go).")
    p.add_argument("--go-bin", metavar="PATH", help="the Go binary to compare against the Python reference")
    p.add_argument("--self-check", action="store_true",
                   help="check the harness itself: fixtures, manifest, determinism, comparator (Python only)")
    p.add_argument("--epic", type=int, action="append", default=[], metavar="N",
                   help="only the scenarios of this epic (repeatable)")
    p.add_argument("--scenario", action="append", default=[], metavar="ID",
                   help="only this scenario, even if disabled (repeatable)")
    p.add_argument("--keep", action="store_true", help="keep the temporary folder, for a post-mortem")
    return p


def main(argv=None, out=None):
    out = out or sys.stdout
    p = parser()
    try:
        args = p.parse_args(argv)
    except SystemExit as e:
        return EXIT_USAGE if e.code else EXIT_PARITY
    if not args.go_bin and not args.self_check:
        print("run.py: error: give --go-bin PATH, --self-check, or both", file=sys.stderr)
        return EXIT_USAGE
    unknown = sorted(set(args.scenario) - set(scenarios.by_id()))
    if unknown:
        print("run.py: error: unknown scenario: %s" % ", ".join(unknown), file=sys.stderr)
        return EXIT_USAGE
    go_bin = None
    if args.go_bin:
        go_bin = os.path.abspath(args.go_bin)
        if not (os.path.isfile(go_bin) and os.access(go_bin, os.X_OK)):
            print("run.py: error: not an executable file: --go-bin %s" % args.go_bin, file=sys.stderr)
            return EXIT_USAGE
    to_check = scenarios.select(epics=args.epic, ids=args.scenario, only_enabled=False) if args.self_check else []
    to_compare = scenarios.select(epics=args.epic, ids=args.scenario, only_enabled=True) if go_bin else []
    if not to_check and not to_compare:
        print("run.py: error: no scenario selected", file=sys.stderr)
        return EXIT_USAGE

    work = tempfile.mkdtemp(prefix="visum-parity-")
    try:
        with isolated_process_env(work):
            names = fixtures.NAMES if args.self_check else \
                tuple(n for n in fixtures.NAMES if any(s.fixture == n for s in to_compare))
            templates = fixtures.build_all(os.path.join(work, "fixtures"), names)
            failed = 0
            if args.self_check:
                failed |= self_check(to_check, templates, work, out)
            if go_bin:
                failed |= compare_go(to_compare, templates, work, go_bin, out)
        return EXIT_DIVERGENCE if failed else EXIT_PARITY
    finally:
        if args.keep:
            print("kept: %s" % work, file=out)
        else:
            shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main())
