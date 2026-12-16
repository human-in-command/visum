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
    Scenario("json-no-command", 0, True, ("--json",), expect_exit=2,
             note="usage envelope handed to Python by the Go pre-router (epic 1)"),
    Scenario("json-unknown-command", 0, True, ("--json", "unknown-cmd"), expect_exit=2,
             note="usage envelope handed to Python by the Go pre-router (epic 1)"),
)

# Epic 1 (#312): native setting and demo in Go, state handed to Python by the pre-router.
_EPIC_1 = (
    Scenario("setting-list-fresh", 1, True, ("--json", "setting", "list"), fixture="fresh",
             check_db_schema=True, expect_exit=0,
             note="native Go: opening the fresh copy migrates it to the latest version, schema compared"),
    Scenario("setting-list-v0_3_2", 1, True, ("--json", "setting", "list"), fixture="v0_3_2",
             check_db_schema=True, expect_exit=0,
             note="native Go: the 0.3.2 copy migrates to the latest version, schema compared"),
    Scenario("setting-list-demo", 1, True, ("--json", "setting", "list"), fixture="demo",
             check_db_schema=True, expect_exit=0,
             note="native Go on a trial database: the isolated demo configuration answers"),
    Scenario("setting-list-json-after", 1, True, ("setting", "list", "--json"), fixture="fresh",
             check_db_schema=True, expect_exit=0,
             note="the global --json is also accepted after the command"),
    Scenario("setting-set-fresh", 1, True, ("--json", "setting", "set", "quiet_minutes", "5"),
             fixture="fresh", check_db_schema=True, expect_exit=0,
             note="native Go: the value is normalized, written, and shown back"),
    Scenario("setting-set-as-owner", 1, True,
             ("--json", "setting", "set", "quiet_minutes", "5", "--as", "owner"),
             fixture="fresh", check_db_schema=True, expect_exit=0,
             note="the global --as is also accepted after the command"),
    Scenario("setting-set-invalid", 1, True, ("--json", "setting", "set", "quiet_minutes", "99"),
             fixture="fresh", check_db_schema=True, expect_exit=2,
             note="native Go refuses an out-of-range value before any write; the copy still migrated"),
    Scenario("setting-set-space-refused", 1, True,
             ("--json", "setting", "set", "wake_hours", "9-18", "--space", "home"),
             fixture="fresh", expect_exit=2,
             note="no space is declared by the absent configuration, so the space is refused"),
    Scenario("setting-reset-fresh", 1, True, ("--json", "setting", "reset", "quiet_minutes"),
             fixture="fresh", check_db_schema=True, expect_exit=0,
             note="native Go: dropping an unset value answers the default line"),
    Scenario("demo", 1, True, ("--json", "demo"), expect_exit=0,
             note="native Go creates ./visum-demo/demo.db in the run folder and opens no database"),
    Scenario("demo-dir-force", 1, True, ("--json", "demo", "--dir", "trial", "--force"), expect_exit=0,
             note="native Go creates trial/demo.db; --force accepts a folder without a trial database yet"),
)

# State was delegated to Python in epic 1; native in Go since epic 2 (#382).
_STATE = tuple(
    Scenario("state-%s" % fixture, 2, True, ("--json", "state"), fixture=fixture, check_db_schema=True,
             volatile_paths=("$.data.write_audit.since",), expect_exit=0,
             note="native Go (#382); opening the database migrates it to the latest version first; "
                  "the write audit starts 24 h before the wall clock")
    for fixture in ("fresh", "v0_3_2", "v41_populated", "demo")
)

# Epic 2 (#382): the first native read-only wake-up and checkpoint listings.
_EPIC_2 = (
    Scenario("wakeup-list-v41_populated", 2, True, ("--json", "wakeup", "list"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#382): open wake-ups newest first, with message counts and the true total"),
    Scenario("checkpoint-list-v41_populated", 2, True, ("--json", "checkpoint", "list"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#382): the effective schedule per scope of the absent configuration"),
    # Native Go (#396): the grouped to-handle view and the short welcome. The working-days
    # counts, the onboarding stamps and the learning relative days depend on the wall clock
    # of the run, so they are declared volatile; everything else is compared exactly.
    Scenario("to-handle-v41_populated", 2, True, ("--json", "to-handle"),
             fixture="v41_populated", expect_exit=0,
             volatile_paths=("$.data.cases[*].working_days_left",),
             note="native Go (#396): conversations by section, case reasons and message states from the "
                  "shared triage list; strictly read-only"),
    Scenario("to-handle-demo", 2, True, ("--json", "to-handle"),
             fixture="demo", expect_exit=0,
             volatile_paths=("$.data.cases[*].working_days_left",
                             "$.data.onboarding.sources[*].commissioned_at",
                             "$.data.onboarding.sources[*].age_days",
                             "$.data.onboarding.lines[*]"),
             note="native Go (#396) on a trial database: first contacts and the onboarding block; "
                  "the commissioning stamps derive from the fixture creation, hence volatile"),
    Scenario("welcome-short-v41_populated", 2, True, ("--json", "welcome", "--short"),
             fixture="v41_populated", expect_exit=0,
             volatile_paths=("$.data.learning.signals[*].metrics.delay_days",
                             "$.data.learning.signals[*].metrics.inactive_days"),
             note="native Go (#396): the short welcome is a pure read in both implementations "
                  "(no welcomed-version recording), so it is the read-only parity coverage"),
    Scenario("welcome-short-demo", 2, True, ("--json", "welcome", "--short"),
             fixture="demo", expect_exit=0,
             volatile_paths=("$.data.onboarding.sources[*].commissioned_at",
                             "$.data.onboarding.sources[*].age_days",
                             "$.data.onboarding.lines[*]",
                             "$.data.learning.signals[*].metrics.delay_days",
                             "$.data.learning.signals[*].metrics.inactive_days"),
             note="native Go (#396) on a trial database: short welcome with the onboarding block; "
                  "see to-handle-demo for the volatile stamps"),
)

# Epic 2 (#401): the native Go read-only memory, governance, rule and style commands. The five
# scenarios declared ahead are enabled, with representative bare forms of every wired family on the
# populated fixture; option and positional variants are covered by the manual smoke parity runs.
_READS = tuple(
    Scenario("%s-%s" % ("-".join(argv), fixture), 2, True, ("--json",) + argv, fixture=fixture, expect_exit=0)
    for argv, fixture in (
        (("person", "inventory"), "v41_populated"),
        (("topic", "list"), "v41_populated"),
        (("case", "list"), "v41_populated"),
        (("group", "list"), "v41_populated"),
        (("preflight", "list"), "v41_populated"),
        (("mandate", "list"), "v41_populated"),
        (("mandate", "suggestions"), "v41_populated"),
        (("proposal", "list"), "v41_populated"),
        (("approval", "list"), "v41_populated"),
        (("mode", "show"), "v41_populated"),
        (("mode", "matrix"), "v41_populated"),
        (("auto", "state"), "v41_populated"),
        (("phase", "show"), "v41_populated"),
        (("register", "show"), "v41_populated"),
        (("register", "summary"), "v41_populated"),
        (("candidates",), "v41_populated"),
        (("delivery", "uncertain"), "v41_populated"),
        (("report", "deliveries", "--reading"), "v41_populated"),
        (("rule", "list"), "v41_populated"),
        (("follow", "list"), "v41_populated"),
        (("style", "list"), "v41_populated"),
        (("person", "inventory"), "demo"),
        (("topic", "list"), "demo"),
        (("mandate", "list"), "demo"),
        (("mode", "matrix"), "demo"),
        (("candidates",), "demo"),
    )
) + (
    Scenario("candidates-bogus-option-v41_populated", 2, True,
             ("--json", "candidates", "--bogus"), fixture="v41_populated", expect_exit=2,
             note="native Go refuses an unknown option as a usage error, before any read"),
)

SCENARIOS = _EPIC_0 + _EPIC_1 + _STATE + _EPIC_2 + _READS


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
