"""The manifest of the parity harness: which command lines the two implementations must answer identically.

Declarative only: a scenario names its fixture, its argv (without the program name) and what may differ. Nothing is
loosened by default: the whole JSON envelope is compared (exit code, `ok`, `command`, `error.*`, `refusal.*`, ids,
counts, states, hashes), and only `$.local_time`, the temporary paths and the `volatile_paths` a scenario declares are
normalized. A volatile path can never name a protected key (see `compare.validate_volatile_path`).

A scenario is `enabled` once its epic ports the command: `run.py --go-bin` compares the enabled ones. The others are
declared ahead, for the epic that will port them; `run.py --self-check` already runs every scenario against the Python
implementation twice, so a scenario is proven deterministic before Go has to match it.

Fields:
- `id`: unique, stable name (`--scenario ID`);
- `epic`: the epic of ADR 0002 that enables it (`--epic N`);
- `enabled`: compared against Go by default;
- `fixture`: one of `fixtures.NAMES`, or None (the command opens no database);
- `argv`: the command line, English names only;
- `stdout`: `json` (the envelope, parsed and compared), `text` (byte for byte after normalization) or `nonempty`
  (both print something: a text whose wording is not part of the contract yet);
- `volatile_paths`: JSON paths replaced on both sides before the comparison (`$.data.items[*].age`);
- `check_reason`: compare `error.reason` (and the refusals' `reason`); False only where the wording differs by design;
- `check_stderr`: compare stderr after normalization;
- `check_db_schema`: compare the SQLite schema of the database copy after the run (`user_version`,
  `foreign_key_check`, the objects of `sqlite_master`);
- `expect_exit`: the exit code the reference must give (checked by `--self-check`);
- `note`: why the scenario is shaped the way it is.
"""
from dataclasses import dataclass

STDOUT_MODES = ("json", "text", "nonempty")


@dataclass(frozen=True)
class Scenario:
    id: str
    epic: int
    enabled: bool
    argv: tuple
    fixture: str | None = None
    stdout: str = "json"
    volatile_paths: tuple = ()
    check_reason: bool = True
    check_stderr: bool = True
    check_db_schema: bool = False
    expect_exit: int | None = None
    note: str = ""


# Epic 0 (#294): the global options the Go skeleton answers (cmd/visum).
_EPIC_0 = (
    Scenario("version", 0, True, ("--version",), stdout="text", expect_exit=0),
    Scenario("help", 0, True, ("--help",), stdout="nonempty", expect_exit=0,
             note="the Go skeleton prints its own help: the full help text is ported with the entry point (epic 1)"),
    Scenario("json-no-command", 0, True, ("--json",), check_reason=False, expect_exit=2,
             note="usage envelope; the Python reason names `visum --help`, the Go skeleton says `missing command` "
                  "(aligned with the entry point, epic 1)"),
    Scenario("json-unknown-command", 0, True, ("--json", "unknown-cmd"), check_reason=False, expect_exit=2,
             note="usage envelope; the Python reason lists every command, the Go skeleton does not"),
)

# Declared ahead (#295 store, #296 read-only commands): run by --self-check against Python only for now.
_STATE = tuple(
    Scenario("state-%s" % fixture, 2, False, ("--json", "state"), fixture=fixture, check_db_schema=True,
             volatile_paths=("$.data.write_audit.since",), expect_exit=0,
             note="opening the database migrates it to the latest version first; the write audit starts 24 h before "
                  "the wall clock")
    for fixture in ("fresh", "v0_3_2", "v41_populated", "demo")
)

_READS = tuple(
    Scenario("%s-%s" % ("-".join(argv), fixture), 2, False, ("--json",) + argv, fixture=fixture, expect_exit=0)
    for argv, fixture in (
        (("to-handle",), "v41_populated"),
        (("to-handle",), "demo"),
        (("person", "inventory"), "v41_populated"),
        (("topic", "list"), "v41_populated"),
        (("preflight", "list"), "v41_populated"),
        (("mandate", "list"), "v41_populated"),
        (("wakeup", "list"), "v41_populated"),
        (("proposal", "list"), "v41_populated"),
    )
)

SCENARIOS = _EPIC_0 + _STATE + _READS


def by_id():
    return {s.id: s for s in SCENARIOS}


def select(scenarios=SCENARIOS, epics=(), ids=(), only_enabled=True):
    """The scenarios asked for: those of the given epics and those named (union); with neither filter, every enabled
    scenario (every scenario when `only_enabled` is False). A scenario named explicitly runs even if disabled. Pure."""
    epics, ids = set(epics or ()), set(ids or ())
    if not epics and not ids:
        return [s for s in scenarios if s.enabled or not only_enabled]
    return [s for s in scenarios
            if s.id in ids or (s.epic in epics and (s.enabled or not only_enabled))]


def validate(scenarios=SCENARIOS, fixture_names=()):
    """Errors of the manifest (a list of strings, empty when it is sound). Pure."""
    from .compare import validate_volatile_path
    errors, seen = [], set()
    for s in scenarios:
        if s.id in seen:
            errors.append("%s: duplicate id" % s.id)
        seen.add(s.id)
        if s.stdout not in STDOUT_MODES:
            errors.append("%s: unknown stdout mode %r" % (s.id, s.stdout))
        if not isinstance(s.argv, tuple) or not all(isinstance(a, str) for a in s.argv):
            errors.append("%s: argv must be a tuple of strings" % s.id)
        if fixture_names and s.fixture is not None and s.fixture not in fixture_names:
            errors.append("%s: unknown fixture %r" % (s.id, s.fixture))
        if s.check_db_schema and s.fixture is None:
            errors.append("%s: check_db_schema needs a fixture" % s.id)
        if s.volatile_paths and s.stdout != "json":
            errors.append("%s: volatile_paths apply to JSON only" % s.id)
        for path in s.volatile_paths:
            problem = validate_volatile_path(path)
            if problem:
                errors.append("%s: %s" % (s.id, problem))
    return errors
