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
    setup: tuple = ()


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

# Epic 2 (#402): the native Go read-only message, context, channel, exchanges, search, agenda,
# brief and routing commands, plus the first checkpoint with its morning agenda point. The
# search measures are timings, the brief day stamps the wall clock (and, on a trial database,
# the onboarding commissioning), and the checkpoint case deadlines count working days from the
# wall clock: those paths are declared volatile; everything else is compared exactly.
_EPIC_2_READS_2 = (
    Scenario("message-show-1-v41_populated", 2, True, ("--json", "message", "show", "1"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): the full stored body with its send mode and follow rule"),
    Scenario("message-search-dashboard-v41_populated", 2, True,
             ("--json", "message", "search", "dashboard"), fixture="v41_populated", expect_exit=0,
             note="native Go (#402): full-text hits newest first, with excerpts"),
    Scenario("context-message-1-v41_populated", 2, True, ("--json", "context", "message", "1"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): the message with its person, topic, mandates and reply history"),
    Scenario("context-person-camille-dupont-v41_populated", 2, True,
             ("--json", "context", "person", "camille-dupont"), fixture="v41_populated", expect_exit=0,
             note="native Go (#402): the person card with recent messages, cases and rules"),
    Scenario("context-case-1-v41_populated", 2, True, ("--json", "context", "case", "1"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): the case card with its people and recent messages"),
    Scenario("channel-list-v41_populated", 2, True, ("--json", "channel", "list"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): known conversations, most recent first"),
    Scenario("channel-reactive-v41_populated", 2, True, ("--json", "channel", "reactive"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): the read form of the reactive mode (none open on the fixture)"),
    Scenario("exchanges-camille-dupont-v41_populated", 2, True,
             ("--json", "exchanges", "--person", "camille-dupont"), fixture="v41_populated", expect_exit=0,
             note="native Go (#402): last exchanges in full text, with the collection coverage block"),
    Scenario("search-dashboard-v41_populated", 2, True, ("--json", "search", "dashboard"),
             fixture="v41_populated", expect_exit=0,
             volatile_paths=("$.data.measures.startup_and_query_embedding_s",
                             "$.data.measures.ranking_s"),
             note="native Go (#402): lexical-only search (empty index), records apart, coverage block"),
    Scenario("search-scoped-space-v41_populated", 2, True,
             ("--json", "search", "dashboard", "--space", "fx-pro"),
             fixture="v41_populated", expect_exit=0,
             volatile_paths=("$.data.measures.startup_and_query_embedding_s",
                             "$.data.measures.ranking_s"),
             note="native Go (#486): space-scoped search with channel exclusion and coverage block"),
    Scenario("search-index-dry-run-v41_populated", 2, True,
             ("--json", "search", "index", "--dry-run"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#486): search index --dry-run document census and plan"),
    Scenario("agenda-list-v41_populated", 2, True, ("--json", "agenda", "list"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): the local week ahead (empty on the fixture) with the anchor warning"),
    Scenario("agenda-conflicts-v41_populated", 2, True, ("--json", "agenda", "conflicts"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): overlaps of the coming fortnight (none on the fixture)"),
    Scenario("agenda-pending-v41_populated", 2, True, ("--json", "agenda", "pending"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): invitations without an answer (none left on the fixture)"),
    Scenario("agenda-decisions-v41_populated", 2, True, ("--json", "agenda", "decisions"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): the standing meeting decisions, newest first"),
    Scenario("agenda-blocks-v41_populated", 2, True, ("--json", "agenda", "blocks"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): the owner's blocks and their links (none on the fixture)"),
    Scenario("brief-today-v41_populated", 2, True, ("--json", "brief", "--today"),
             fixture="v41_populated", expect_exit=0, volatile_paths=("$.data.now",),
             note="native Go (#402): the day view with its triage-backed open points, cases and drafts"),
    Scenario("brief-meeting-1-v41_populated", 2, True, ("--json", "brief", "--meeting", "1"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): the meeting view with what is open with each attendee"),
    Scenario("route-person-v41_populated", 2, True,
             ("--json", "route", "--person", "camille-dupont"), fixture="v41_populated", expect_exit=0,
             note="native Go (#402): the base router answer for a person (no candidate on the fixture)"),
    Scenario("routing-coverage-v41_populated", 2, True, ("--json", "routing", "coverage"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): topics and repositories coverage counts"),
    Scenario("repo-list-v41_populated", 2, True, ("--json", "repo", "list"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): repositories, the fixture one (#419 added it)"),
    Scenario("to-handle-checkpoint-8h-v41_populated", 2, True,
             ("--json", "to-handle", "--checkpoint", "8h"), fixture="v41_populated", expect_exit=0,
             volatile_paths=("$.data.cases[*].working_days_left",),
             note="native Go (#402): every checkpoint runs natively, the first with its agenda_8h block"),
    Scenario("message-show-46-demo", 2, True, ("--json", "message", "show", "46"),
             fixture="demo", expect_exit=0,
             note="native Go (#402) on a trial database: a mail with its recipients note"),
    Scenario("channel-list-demo", 2, True, ("--json", "channel", "list"),
             fixture="demo", expect_exit=0,
             note="native Go (#402) on a trial database: the demo conversations"),
    Scenario("brief-today-demo", 2, True, ("--json", "brief", "--today"),
             fixture="demo", expect_exit=0,
             volatile_paths=("$.data.now",
                             "$.data.onboarding.sources[*].commissioned_at",
                             "$.data.onboarding.sources[*].age_days",
                             "$.data.onboarding.lines[*]"),
             note="native Go (#402) on a trial database: the day view with its onboarding block; "
                  "see to-handle-demo for the volatile stamps"),
    Scenario("brief-meeting-1-demo", 2, True, ("--json", "brief", "--meeting", "1"),
             fixture="demo", expect_exit=0,
             note="native Go (#402) on a trial database: open messages with each attendee"),
    Scenario("agenda-pending-demo", 2, True, ("--json", "agenda", "pending"),
             fixture="demo", expect_exit=0,
             note="native Go (#402) on a trial database: the unanswered invitation window"),
)

# Native read-only commands that had no scenario: the learning signals (the delay and inactivity
# metrics depend on the wall clock, declared volatile as in `welcome-short`), the style validation queue,
# and the full mandate list.
_READS_WITHOUT_SCENARIO = (
    Scenario("learning-signals-v41_populated", 2, True, ("--json", "learning", "signals"),
             fixture="v41_populated", expect_exit=0,
             volatile_paths=("$.data.signals[*].metrics.delay_days",
                             "$.data.signals[*].metrics.inactive_days"),
             note="native Go: the learning signals of the fixture, the day metrics depend on the wall clock"),
    Scenario("style-to-validate-v41_populated", 2, True, ("--json", "style", "to-validate"),
             fixture="v41_populated", expect_exit=0,
             note="native Go: the style proposals waiting for the owner, read only"),
    Scenario("mandate-list-all-v41_populated", 2, True, ("--json", "mandate", "list", "--all"),
             fixture="v41_populated", expect_exit=0,
             note="native Go: every mandate, closed ones included, read only (no `mandate show` verb exists)")
)

# Issue #458: the remaining 11 native Go read-only commands without a parity scenario.
_EPIC_2_READS_3 = (
    Scenario("repo-show-v41_populated", 2, True, ("--json", "repo", "show", "Fixture/Repo-Example"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#402): repository card with its topics and routing status"),
    Scenario("case-show-1-v41_populated", 2, True, ("--json", "case", "show", "1"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#401): case card with its topic, states, people, links and messages"),
    Scenario("group-show-fx-delivery-v41_populated", 2, True, ("--json", "group", "show", "fx-delivery"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#401): group card with its members, mandates, rules and trace"),
    Scenario("person-search-camille-v41_populated", 2, True, ("--json", "person", "search", "camille"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#401): person search hits with score and trust"),
    Scenario("person-identities-v41_populated", 2, True, ("--json", "person", "identities"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#401): all stored person identities and by-name count"),
    Scenario("person-show-camille-dupont-v41_populated", 2, True, ("--json", "person", "show", "camille-dupont"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#401): full person card with aliases, identities, facts and trust history"),
    Scenario("preflight-show-pf-2-v41_populated", 2, True, ("--json", "preflight", "show", "PF-2"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#401): confirmed pre-flight card with its hashes and rendered context"),
    Scenario("proposal-show-1-v41_populated", 2, True, ("--json", "proposal", "show", "1"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#401): proposal card with its answers, sends and source message"),
    Scenario("wakeup-pace-list-v41_populated", 2, True, ("--json", "wakeup", "pace", "list"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#401): active wake-up paces"),
    Scenario("rule-show-1-v41_populated", 2, True, ("--json", "rule", "show", "1"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#401): rule card with its origin, ancestry and trace"),
    Scenario("style-show-1-v41_populated", 2, True, ("--json", "style", "show", "1"),
             fixture="v41_populated", expect_exit=0,
             note="native Go (#401): style card with its approval, replacement chain and history"),
)

SCENARIOS = _EPIC_0 + _EPIC_1 + _STATE + _EPIC_2 + _READS + _EPIC_2_READS_2 + _READS_WITHOUT_SCENARIO + _EPIC_2_READS_3


# Epic 3 (#408): the native Go approval gate, the rule-service writes and the backup. The configuration is absent,
# so `[approval] verify = none`: an approval is declared and recorded as given. The instants a write stamps with
# the wall clock are declared volatile; ids, states, counts, codes and reasons are always compared.
_MANDATE_STAMPS = ("$.data.mandate.created_at", "$.data.mandate.active_from", "$.data.mandate.states[*].at",
                   "$.data.mandate.lines[*].created_at")


def _write(sid, argv, fixture, exit_code, note, volatile=(), schema=True):
    # `schema=False` for a command the parser refuses before it opens the database: neither implementation
    # migrates the copy, so there is no schema to compare (as `setting-set-space-refused` and `demo` above).
    return Scenario(sid, 3, True, ("--json",) + argv, fixture=fixture, check_db_schema=schema,
                    volatile_paths=volatile, expect_exit=exit_code, note=note)


def _write_with_inferred_rule(sid, argv, exit_code, note, volatile=()):
    # `rule add` without approval leaves an inferred rule (id 3 on `v41_populated`): the setup is Python for both sides.
    return Scenario(sid, 3, True, ("--json",) + argv, fixture="v41_populated", check_db_schema=True,
                    volatile_paths=volatile, expect_exit=exit_code, note=note,
                    setup=(("--json", "rule", "add", "Fixture rule to confirm.", "--moment", "writing"),))


_EPIC_3 = (
    # Issue #440: `rule attach` native Go write.
    _write("rule-attach-moment-v41_populated", ("rule", "attach", "1", "--moment", "writing", "--rank", "4"),
           "v41_populated", 0, "native Go (#440): a moment and a rank on a rule the owner stated, no approval needed"),
    _write("rule-attach-clear-target-v41_populated", ("rule", "attach", "1", "--moment", "writing", "--clear", "person"),
           "v41_populated", 0, "native Go (#440): --clear empties an axis, the rule becomes general"),
    _write("rule-attach-replace-target-v41_populated",
           ("rule", "attach", "1", "--moment", "writing", "--conversation-type", "chat_1a1"),
           "v41_populated", 0, "native Go (#440): a target given replaces that axis, the others stay"),
    _write("rule-attach-end-stated-no-approval-v41_populated",
           ("rule", "attach", "1", "--moment", "writing", "--until", "2099-01-01"), "v41_populated", 3,
           "native Go (#440): moving the end of a rule the owner stated needs their approval, nothing written"),
    _write("rule-attach-end-stated-blank-approval-v41_populated",
           ("rule", "attach", "1", "--moment", "writing", "--until", "2099-01-01", "--approval", " "),
           "v41_populated", 3, "native Go (#440): a blank approval is refused (approval_missing)"),
    _write("rule-attach-end-stated-v41_populated",
           ("rule", "attach", "1", "--moment", "writing", "--until", "2099-01-01", "--approval", "oral, fixture"),
           "v41_populated", 0, "native Go (#440): the owner agrees to a new end date on a rule they stated"),
    _write_with_inferred_rule("rule-attach-end-inferred-v41_populated",
                              ("rule", "attach", "3", "--until", "2099-01-01"), 0,
                              "native Go (#440): the end of an inferred rule moves without approval"),
    _write_with_inferred_rule("rule-attach-end-past-v41_populated",
                              ("rule", "attach", "3", "--until", "2000-01-01"), 2,
                              "native Go (#440): an end date in the past is a usage error, nothing written"),
    _write("rule-attach-no-moment-v41_populated", ("rule", "attach", "1", "--rank", "2"), "v41_populated", 2,
           "native Go (#440): a rule left without a moment is refused (usage)"),
    _write("rule-attach-unknown-v41_populated", ("rule", "attach", "99", "--moment", "writing"), "v41_populated", 5,
           "native Go (#440): an unknown rule is refused (not_found)"),
    _write("rule-attach-removed-v41_populated", ("rule", "attach", "2", "--moment", "writing"), "v41_populated", 6,
           "native Go (#440): a removed rule is refused (state_conflict)"),
    _write("rule-attach-unknown-person-v41_populated",
           ("rule", "attach", "1", "--moment", "writing", "--person", "99"), "v41_populated", 5,
           "native Go (#440): an unknown person target is refused before any write"),
    _write("rule-attach-unknown-account-v41_populated",
           ("rule", "attach", "1", "--moment", "writing", "--account", "no-such-account"), "v41_populated", 5,
           "native Go (#440): an unknown account target is refused before any write"),
    _write("rule-attach-unknown-space-v41_populated",
           ("rule", "attach", "1", "--moment", "writing", "--space", "no-such-space"), "v41_populated", 5,
           "native Go (#440): an unknown space target is refused before any write"),
    # Issue #439: `rule remove` and `rule confirm` native Go writes.
    _write("rule-remove-stated-v41_populated", ("rule", "remove", "1", "--approval", "oral, fixture", "--reason", "obsolete"),
           "v41_populated", 0, "native Go (#439): removing a rule the owner stated, on their approval, journaled"),
    _write("rule-remove-stated-no-approval-v41_populated", ("rule", "remove", "1"), "v41_populated", 3,
           "native Go (#439): a rule the owner stated is not removed without their approval, nothing written"),
    _write("rule-remove-stated-blank-approval-v41_populated", ("rule", "remove", "1", "--approval", " "),
           "v41_populated", 3, "native Go (#439): a blank approval is refused (approval_missing)"),
    _write("rule-remove-unknown-v41_populated", ("rule", "remove", "99", "--approval", "oral, fixture"),
           "v41_populated", 5, "native Go (#439): an unknown rule is refused (not_found)"),
    _write("rule-remove-already-removed-v41_populated", ("rule", "remove", "2"), "v41_populated", 6,
           "native Go (#439): a rule already removed is refused (state_conflict)"),
    _write_with_inferred_rule("rule-remove-inferred-no-approval-v41_populated", ("rule", "remove", "3"), 0,
                              "native Go (#439): an inferred rule goes without approval, the reason defaults to a dash"),
    _write_with_inferred_rule("rule-remove-inferred-blank-approval-v41_populated",
                              ("rule", "remove", "3", "--approval", " "), 3,
                              "native Go (#439): a blank approval is refused even when none was required"),
    _write_with_inferred_rule("rule-confirm-v41_populated", ("rule", "confirm", "3", "--approval", "oral, fixture"), 0,
                              "native Go (#439): the owner confirms an inferred rule, which becomes one they stated",
                              ("$.data.rule.stated_at",)),
    _write_with_inferred_rule("rule-confirm-blank-approval-v41_populated",
                              ("rule", "confirm", "3", "--approval", " "), 3,
                              "native Go (#439): a blank approval is refused (approval_missing), nothing written"),
    _write("rule-confirm-no-approval-v41_populated", ("rule", "confirm", "3"), "v41_populated", 2,
           "native Go (#439): the approval is required by the parser", schema=False),
    _write("rule-confirm-already-stated-v41_populated", ("rule", "confirm", "1", "--approval", "oral, fixture"),
           "v41_populated", 6, "native Go (#439): a rule the owner already stated is refused (state_conflict)"),
    _write("rule-confirm-removed-v41_populated", ("rule", "confirm", "2", "--approval", "oral, fixture"),
           "v41_populated", 6, "native Go (#439): a removed rule is refused (state_conflict)"),
    _write("rule-confirm-unknown-v41_populated", ("rule", "confirm", "99", "--approval", "oral, fixture"),
           "v41_populated", 5, "native Go (#439): an unknown rule is refused (not_found)"),
    _write("approval-verify-no-bridge-fresh", ("approval", "verify", "3", "4"), "fresh", 3,
           "native Go (#408): without a control bridge a thread reference is refused (approval_outside_mode)"),
    _write("mandate-set-declared-fresh",
           ("mandate", "set", "--title", "Fixture replies", "--send", "auto", "--channel-type", "notes",
            "--approval", "oral, fixture", "--commitment"), "fresh", 0,
           "native Go (#408): a declared approval activates the mandate at once, lines and states journaled",
           _MANDATE_STAMPS),
    _write("mandate-set-proposed-warnings-fresh",
           ("mandate", "set", "--title", "Fixture proposal", "--send", "auto", "--channel-type", "one_on_one_chat",
            "--commitment"), "fresh", 0,
           "native Go (#408): without approval the mandate stays proposed, with both warnings", _MANDATE_STAMPS),
    _write("mandate-set-no-line-fresh", ("mandate", "set", "--title", "Fixture"), "fresh", 2,
           "native Go (#408): a mandate without any matrix line is a usage error, nothing written"),
    _write("mandate-set-scope-without-send-fresh", ("mandate", "set", "--title", "Fixture", "--mark", "ninja"),
           "fresh", 2, "native Go (#408): a mark without --send describes no line"),
    _write("mandate-set-line-send-fresh", ("mandate", "set", "--title", "Fixture", "--line", "send=auto"),
           "fresh", 2, "native Go (#408): `send` is ambiguous in the English name tables, so a --line never "
                       "carries it (Python behavior, reproduced; follow-up ticket)"),
    _write("mandate-set-empty-approval-fresh",
           ("mandate", "set", "--title", "Fixture", "--send", "never", "--approval", " "), "fresh", 3,
           "native Go (#408): a blank --approval is refused (approval_missing), never ignored"),
    _write("mandate-set-unknown-person-fresh",
           ("mandate", "set", "--title", "Fixture", "--send", "auto", "--person", "nobody-fixture"), "fresh", 5,
           "native Go (#408): an unknown reference of a line is refused before any write"),
    _write("mandate-confirm-unknown-fresh", ("mandate", "confirm", "9", "--approval", "yes"), "fresh", 5,
           "native Go (#408): an unknown mandate is refused (mandate_not_found) before the approval is recorded"),
    _write("mandate-confirm-active-v41_populated", ("mandate", "confirm", "1", "--approval", "yes"),
           "v41_populated", 6, "native Go (#408): confirming an active mandate is a state conflict"),
    _write("mandate-refuse-revoked-v41_populated", ("mandate", "refuse", "2", "--approval", "no"),
           "v41_populated", 6, "native Go (#408): refusing a revoked mandate is a state conflict"),
    _write("mandate-review-v41_populated", ("mandate", "review", "1", "--approval", "kept", "--remark", "fine"),
           "v41_populated", 0, "native Go (#408): the monthly review keeps the active mandate", _MANDATE_STAMPS),
    _write("mandate-topics-v41_populated",
           ("mandate", "topics", "1", "--topic", "fx-budget", "--topic", "fx-dashboard", "--approval", "yes"),
           "v41_populated", 0, "native Go (#408): the automatic line is copied for the new topic only",
           _MANDATE_STAMPS),
    _write("mandate-revoke-v41_populated", ("mandate", "revoke", "1", "--approval", "stop", "--reason", "fixture"),
           "v41_populated", 0, "native Go (#408): revoking keeps the lines, the journal says why",
           _MANDATE_STAMPS),
    _write("auto-suspend-fresh", ("auto", "suspend"), "fresh", 0,
           "native Go (#408): the kill switch needs no approval"),
    _write("auto-suspend-blank-approval-fresh", ("auto", "suspend", "--approval", " "), "fresh", 0,
           "native Go (#408): the kill switch never fails on a blank approval: ignored with a warning"),
    _write("auto-resume-empty-approval-v41_populated", ("auto", "resume", "--approval", ""), "v41_populated", 3,
           "native Go (#408): resuming automatic sends needs the owner's approval (approval_missing)"),
    _write("auto-resume-declared-v41_populated", ("auto", "resume", "--approval", "oral, fixture"),
           "v41_populated", 0, "native Go (#408): a declared approval resumes automatic sends"),
    _write("phase-set-cruise-fresh", ("phase", "set", "cruise", "--approval", "oral, fixture"), "fresh", 0,
           "native Go (#408): the cruise phase with its note"),
    _write("phase-set-missing-approval-fresh", ("phase", "set", "cruise"), "fresh", 2,
           "native Go (#408): --approval is required by the parser, before any database is opened", schema=False),
    _write("wakeup-incoming-state-fresh", ("wakeup", "incoming", "state"), "fresh", 0,
           "native Go (#408): reading the incoming wake-up needs no approval (was a usage error in Go before)"),
    _write("wakeup-incoming-state-v41_populated", ("wakeup", "incoming", "state"), "v41_populated", 0,
           "native Go (#408): the incoming wake-up state on the populated fixture"),
    _write("wakeup-incoming-enable-refused-fresh", ("wakeup", "incoming", "enable"), "fresh", 3,
           "native Go (#408): enabling without the owner's approval is refused"),
    _write("wakeup-incoming-disable-fresh", ("wakeup", "incoming", "disable", "--approval", "oral, fixture"),
           "fresh", 0, "native Go (#408): disabling on a declared approval"),
    _write("backup-fresh", ("backup",), "fresh", 0,
           "native Go (#408): online backup next to the database; the copy name carries the minute of the run",
           ("$.data.path", "$.data.kept[*]")),
     _write("backup-keep-invalid-fresh", ("backup", "--keep", "many"), "fresh", 2,
           "native Go (#408): --keep takes an integer, refused by the parser before any database is opened",
           schema=False),
    # Issue #419 (Epic 3, unit E3-3): the memory writes, native in Go. The fixtures carry what the
    # scenarios need: two records of one person (`person duplicates`, `person distinct`), one
    # identifier attached by name alone (`person identity-confirm|unlink`), one merge already done
    # (`person merge-preview`), one repository whose name carries punctuation (`topic repo`) and one
    # case with a conversation (`case open --from-message`, `case state`).
    _write("person-add-fresh", ("person", "add", "Jean Test"), "fresh", 0,
           "native Go (#419): a person with its signature alias and its first trust level"),
    _write("person-add-categorized-fresh",
           ("person", "add", "Ada List", "--nature", "machine", "--category", "client"), "fresh", 0,
           "native Go (#419): the nature and the category are stored as given"),
    _write("person-add-empty-fresh", ("person", "add", ""), "fresh", 2,
           "native Go (#419): an empty name is refused before any write"),
    _write("person-alias-v41_populated", ("person", "alias", "3", "Cammy D."), "v41_populated", 0,
           "native Go (#419): a new alias of a known person, traced"),
    _write("person-alias-unknown-fresh", ("person", "alias", "99", "X Y"), "fresh", 5,
           "native Go (#419): an unknown reference is refused before any write"),
    _write("person-nature-v41_populated", ("person", "nature", "3", "--nature", "machine"), "v41_populated", 0,
           "native Go (#419): the nature changes, the history says so"),
    _write("person-nature-invalid-choice-v41_populated", ("person", "nature", "3", "--nature", "robot"),
           "v41_populated", 2,
           "native Go (#419): an unknown nature is refused by the parser, before any database is opened",
           schema=False),
    _write("person-trust-v41_populated", ("person", "trust", "4", "--level", "high", "--reason", "fixture"),
           "v41_populated", 0,
           "native Go (#419): a new trust version, the previous one closed"),
    _write("person-trust-missing-reason-v41_populated", ("person", "trust", "4", "--level", "high"),
           "v41_populated", 2,
           "native Go (#419): the reason is required by the parser, before any database is opened",
           schema=False),
    _write("person-fact-v41_populated",
           ("person", "fact", "4", "--attribute", "fonction", "--value", "Director", "--source", "observed"),
           "v41_populated", 0,
           "native Go (#419): a new fact version of the person"),
    _write("person-topic-v41_populated", ("person", "topic", "3", "fx-budget"), "v41_populated", 0,
           "native Go (#419): the person follows a topic, as assumed"),
    _write("person-topic-remove-v41_populated", ("person", "topic", "3", "fx-dashboard", "--remove"),
           "v41_populated", 0,
           "native Go (#419): the topic link closes and its history says it was retired"),
    _write("person-identity-add-v41_populated",
           ("person", "identity-add", "3", "--phone", "+33123456789"), "v41_populated", 0,
           "native Go (#419): a phone number attached to a known person, normalized E.164"),
    _write("person-identity-add-bad-phone-v41_populated",
           ("person", "identity-add", "3", "--phone", "abc"), "v41_populated", 2,
           "native Go (#419): a phone number with letters is refused, nothing written"),
    _write("person-identity-confirm-v41_populated", ("person", "identity-confirm", "6"), "v41_populated", 0,
           "native Go (#419): the owner confirms the identifier collection attached by name alone"),
    _write("person-identity-unlink-v41_populated", ("person", "identity-unlink", "6"), "v41_populated", 0,
           "native Go (#419): the identifier attached to the wrong person is unlinked, the journal says so"),
    _write("person-identity-confirm-unknown-v41_populated", ("person", "identity-confirm", "99"),
           "v41_populated", 5,
           "native Go (#419): an identifier that is not linked by name alone is refused"),
    _write("person-duplicates-v41_populated", ("person", "duplicates"), "v41_populated", 0,
           "native Go (#419): the duplicate candidates, the suggestions first, each with its two gestures"),
    _write("person-duplicates-limit-invalid-fresh", ("person", "duplicates", "--limit", "many"), "fresh", 2,
           "native Go (#419): --limit takes an integer, refused by the parser before any database is opened",
           schema=False),
    _write("person-distinct-v41_populated", ("person", "distinct", "6", "7"), "v41_populated", 0,
           "native Go (#419): the pair is dismissed, stored in id order"),
    _write("person-distinct-same-v41_populated", ("person", "distinct", "6", "6"), "v41_populated", 2,
           "native Go (#419): one person given twice is a usage error"),
    _write("person-distinct-unknown-v41_populated", ("person", "distinct", "6", "99"), "v41_populated", 5,
           "native Go (#419): an unknown reference is refused before any write"),
    _write("person-merge-dry-run-v41_populated", ("person", "merge", "4", "3", "--dry-run"), "v41_populated", 0,
           "native Go (#419): the plan of the merge, the counts before and after, nothing written"),
    _write("person-merge-v41_populated", ("person", "merge", "4", "3"), "v41_populated", 0,
           "native Go (#419): the merge moves the rows, closes the duplicates, archives the absorbed"),
    _write("person-merge-owner-v41_populated", ("person", "merge", "1", "4"), "v41_populated", 3,
           "native Go (#419): the owner can be neither merged nor absorbed (owner)"),
    _write("person-merge-same-v41_populated", ("person", "merge", "6", "6"), "v41_populated", 3,
           "native Go (#419): a person cannot be merged into itself (same_person)"),
    _write("person-merge-unknown-v41_populated", ("person", "merge", "6", "99"), "v41_populated", 5,
           "native Go (#419): an unknown reference is refused before any write"),
    _write("person-merge-preview-v41_populated", ("person", "merge-preview", "1"), "v41_populated", 0,
           "native Go (#419): the stored merge rendered as it was written, the postponed counted"),
    _write("person-merge-preview-ids-v41_populated", ("person", "merge-preview", "1", "--ids"), "v41_populated", 0,
           "native Go (#419): with --ids, the postponed rows are listed whole"),
    _write("person-merge-preview-missing-v41_populated", ("person", "merge-preview", "99"), "v41_populated", 5,
           "native Go (#419): a merge record that is not there is refused (not_found)"),
    _write("person-merge-preview-nonnumeric-v41_populated", ("person", "merge-preview", "abc"), "v41_populated", 2,
           "native Go (#419): a merge reference that is not a number is a usage error"),
    # The topic writes: `topic set` creates or updates, `topic repo` links a topic to the fixture
    # repository (its name carries punctuation, so the comparison key differs from the stored name).
    _write("topic-set-create-fresh",
           ("topic", "set", "fx-new-topic", "--caption", "Fixture new topic", "--scope", "owner_only",
            "--keywords", "fixture, new"), "fresh", 0,
           "native Go (#419): a new topic with its caption, scope and keywords, no modification list"),
    _write("topic-set-update-v41_populated",
           ("topic", "set", "fx-budget", "--caption", "Fixture budget v2", "--keywords", "budget, spend"),
           "v41_populated", 0,
           "native Go (#419): the update changes only what differs, the history says so"),
    _write("topic-set-noop-v41_populated", ("topic", "set", "fx-budget"), "v41_populated", 0,
           "native Go (#419): a bare update of a known topic changes nothing"),
    _write("topic-set-empty-slug-fresh", ("topic", "set", ""), "fresh", 2,
           "native Go (#419): an empty slug is refused before any write"),
    _write("topic-set-missing-caption-v41_populated", ("topic", "set", "fx-brand-new"), "v41_populated", 2,
           "native Go (#419): a new topic without a caption is refused"),
    _write("topic-set-unknown-repo-v41_populated", ("topic", "set", "fx-budget", "--repo", "nope"),
           "v41_populated", 5,
           "native Go (#419): a repository that is not there is refused (not_found)"),
    _write("topic-set-with-repo-v41_populated",
           ("topic", "set", "fx-linked", "--caption", "Fixture linked", "--repo", "Fixture/Repo-Example"),
           "v41_populated", 0,
           "native Go (#419): a new topic linked to the fixture repository at birth"),
    _write("topic-set-invalid-scope-fresh", ("topic", "set", "fx-x", "--caption", "X", "--scope", "ninja"),
           "fresh", 2,
           "native Go (#419): an unknown scope is refused by the parser, before any database is opened",
           schema=False),
    _write("topic-repo-write-v41_populated", ("topic", "repo", "fx-budget", "Fixture/Repo-Example"),
           "v41_populated", 0,
           "native Go (#419): a new link at rank 1, the topic points at its primary repository"),
    _write("topic-repo-rank-v41_populated",
           ("topic", "repo", "fx-dashboard", "Fixture/Repo-Example", "--rank", "3", "--reason", "tertiary source"),
           "v41_populated", 0,
           "native Go (#419): a link at rank 3 with its reason, the primary repository untouched"),
    _write("topic-repo-zero-rank-v41_populated",
           ("topic", "repo", "fx-budget", "Fixture/Repo-Example", "--rank", "0"), "v41_populated", 0,
           "native Go (#419): rank 0 reads as rank 1, the reference behaviour"),
    _write("topic-repo-negative-rank-v41_populated",
           ("topic", "repo", "fx-budget", "Fixture/Repo-Example", "--rank", "-1"), "v41_populated", 2,
           "native Go (#419): a rank below 1 is a usage error"),
    _write("topic-repo-comparison-key-v41_populated",
           ("topic", "repo", "fx-budget", "fixture/repo-example"), "v41_populated", 0,
           "native Go (#419): the repository found by its comparison key, the stored name answered"),
    _write("topic-repo-unknown-topic-v41_populated", ("topic", "repo", "nope", "Fixture/Repo-Example"),
           "v41_populated", 5,
           "native Go (#419): a topic that is not there is refused (topic_not_found)"),
    _write("topic-repo-unknown-repo-v41_populated", ("topic", "repo", "fx-budget", "nope"), "v41_populated", 5,
           "native Go (#419): a repository that resolves to nobody is refused (not_found)"),
    _write("topic-repo-stated-no-approval-v41_populated",
           ("topic", "repo", "fx-budget", "Fixture/Repo-Example", "--source", "stated_by_owner"),
           "v41_populated", 3,
           "native Go (#419): a stated source needs the owner's approval (approval_missing)"),
    _write("topic-repo-stated-v41_populated",
           ("topic", "repo", "fx-budget", "Fixture/Repo-Example", "--source", "stated_by_owner",
            "--approval", "oral, fixture"), "v41_populated", 0,
           "native Go (#419): a stated link on the owner's approval"),
    _write("topic-repo-invalid-source-fresh",
           ("topic", "repo", "fx-budget", "Fixture/Repo-Example", "--source", "observed"), "fresh", 2,
           "native Go (#419): a source outside the routing list is refused by the parser, before any database "
           "is opened", schema=False),
    # The case writes: `case open` with its burst, `case state` with its closure cascade, `case
    # link` and `case unlink`. The fixture carries no link, so `case unlink` answers its refusal;
    # the success path is covered by the store unit tests.
    _write("case-open-fresh", ("case", "open", "Fixture new"), "fresh", 0,
           "native Go (#419): a new case, open by default, its journal and opening state line"),
    _write("case-open-full-v41_populated",
           ("case", "open", "Fixture smoke", "--topic", "fx-budget", "--person", "3", "--deadline", "2026-12-31"),
           "v41_populated", 0,
           "native Go (#419): the case with its topic, its person and its deadline at 9h local"),
    _write("case-open-empty-fresh", ("case", "open", ""), "fresh", 2,
           "native Go (#419): an empty title is refused before any write"),
    _write("case-open-bad-deadline-fresh", ("case", "open", "T", "--deadline", "bad"), "fresh", 2,
           "native Go (#419): an unreadable deadline is refused before any write"),
    _write("case-open-unknown-topic-v41_populated", ("case", "open", "T", "--topic", "nope"), "v41_populated", 5,
           "native Go (#419): a topic that is not there is refused (topic_not_found)"),
    _write("case-open-unknown-person-v41_populated", ("case", "open", "T", "--person", "99"), "v41_populated", 5,
           "native Go (#419): a person that is not there is refused (person_not_found)"),
    _write("case-open-from-message-v41_populated", ("case", "open", "From message", "--from-message", "1"),
           "v41_populated", 0,
           "native Go (#419): the case opens from the message and attaches the open burst of its conversation"),
    _write("case-open-from-message-nonnumeric-v41_populated", ("case", "open", "T", "--from-message", "abc"),
           "v41_populated", 2,
           "native Go (#419): a message reference that is not a number is a usage error"),
    _write("case-open-from-message-missing-v41_populated", ("case", "open", "T", "--from-message", "99"),
           "v41_populated", 5,
           "native Go (#419): a message that is not there is refused (message_not_found)"),
    _write("case-open-state-invalid-fresh", ("case", "open", "T", "--state", "ninja"), "fresh", 2,
           "native Go (#419): an unknown state is refused by the parser, before any database is opened",
           schema=False),
    _write("case-state-v41_populated",
           ("case", "state", "1", "--state", "closed", "--reason", "fixture"), "v41_populated", 0,
           "native Go (#419): the case closes, its open messages with it, the journal says why"),
    _write("case-state-dry-run-v41_populated",
           ("case", "state", "1", "--state", "closed", "--deadline", "2026-12-31", "--dry-run"),
           "v41_populated", 0,
           "native Go (#419): the same plan, nothing written"),
    _write("case-state-unknown-v41_populated", ("case", "state", "99", "--state", "closed"), "v41_populated", 5,
           "native Go (#419): a case that is not there is refused (not_found)"),
    _write("case-state-nonnumeric-v41_populated", ("case", "state", "abc", "--state", "closed"), "v41_populated", 2,
           "native Go (#419): a case reference that is not a number is a usage error"),
    _write("case-state-missing-v41_populated", ("case", "state", "1"), "v41_populated", 2,
           "native Go (#419): the new state is required by the parser, before any database is opened",
           schema=False),
    _write("case-link-v41_populated", ("case", "link", "1", "tracker", "fx-issue-1"), "v41_populated", 0,
           "native Go (#419): a link to the issue tracker, its type the system default"),
    _write("case-link-caption-v41_populated",
           ("case", "link", "1", "tracker", "fx-issue-1", "--caption", "Issue one"), "v41_populated", 0,
           "native Go (#419): the link with its label"),
    _write("case-link-missing-fresh", ("case", "link"), "fresh", 2,
           "native Go (#419): the three references are required by the parser, before any database is opened",
           schema=False),
    _write("case-link-unknown-system-v41_populated", ("case", "link", "1", "bogus", "x"), "v41_populated", 2,
           "native Go (#419): an undocumented link system is refused, the documented ones cited"),
    _write("case-link-unknown-case-v41_populated", ("case", "link", "99", "tracker", "x"), "v41_populated", 5,
           "native Go (#419): a case that is not there is refused (not_found)"),
    _write("case-unlink-missing-v41_populated",
           ("case", "unlink", "99", "--approval", "oral, fixture"), "v41_populated", 5,
           "native Go (#419): a link that is not there is refused (not_found)"),
    _write("case-unlink-order-v41_populated", ("case", "unlink", "99", "--approval", " "), "v41_populated", 5,
           "native Go (#419): the link is read before the approval gate: a missing link is refused even on a "
           "blank approval"),
    _write("case-unlink-nonnumeric-fresh", ("case", "unlink", "abc"), "fresh", 2,
           "native Go (#419): a link reference that is not a number is refused by the parser",
           schema=False),
    _write("case-unlink-no-approval-fresh", ("case", "unlink", "1"), "fresh", 2,
           "native Go (#419): the owner's approval is required by the parser, before any database is opened",
           schema=False),
    # The group writes: `group add` and `group member` on the fixture group (its slug is
    # `fx-delivery`, its members Claire and Daniel; its archived neighbour is the absorbed person
    # of the merge fixtures). The approval path needs a group a mode or a mandate uses; the
    # fixture has none, so it is covered by the store unit tests.
    _write("group-add-fresh", ("group", "add", "Fixture team"), "fresh", 0,
           "native Go (#419): a new group, its slug from its name, the card answered"),
    _write("group-add-members-v41_populated",
           ("group", "add", "Fixture  team", "--person", "3"), "v41_populated", 0,
           "native Go (#419): the name compressed, the person joined at birth",
           ("$.data.members[*].since",)),
    _write("group-add-empty-fresh", ("group", "add", ""), "fresh", 2,
           "native Go (#419): an empty name is refused before any write"),
    _write("group-add-taken-v41_populated", ("group", "add", "Fx delivery"), "v41_populated", 6,
           "native Go (#419): a group whose slug is there is refused (state_conflict)"),
    _write("group-add-unknown-person-v41_populated",
           ("group", "add", "Fixture team", "--person", "99"), "v41_populated", 5,
           "native Go (#419): a person that is not there is refused (person_not_found)"),
    _write("group-add-archived-person-v41_populated",
           ("group", "add", "Fixture team", "--person", "9"), "v41_populated", 5,
           "native Go (#419): an archived person is not there for a group"),
    _write("group-member-add-v41_populated", ("group", "member", "fx-delivery", "--person", "3"),
           "v41_populated", 0,
           "native Go (#419): a person joins the fixture group, the card answers",
           ("$.data.members[*].since",)),
    _write("group-member-remove-v41_populated",
           ("group", "member", "fx-delivery", "--person", "2", "--remove"), "v41_populated", 0,
           "native Go (#419): a member is taken out, the membership line closed"),
    _write("group-member-noop-v41_populated", ("group", "member", "fx-delivery", "--person", "2"),
           "v41_populated", 0,
           "native Go (#419): a member asked again changes nothing"),
    _write("group-member-unknown-group-v41_populated", ("group", "member", "nope", "--person", "3"),
           "v41_populated", 5,
           "native Go (#419): a group that is not there is refused (not_found)"),
    _write("group-member-missing-person-v41_populated", ("group", "member", "fx-delivery"), "v41_populated", 2,
           "native Go (#419): the person is required by the parser, before any database is opened",
           schema=False),
    _write("group-member-unknown-person-v41_populated",
           ("group", "member", "fx-delivery", "--person", "99"), "v41_populated", 5,
           "native Go (#419): a person that is not there is refused (person_not_found)"),
    # Issue #423 (Epic 3): the missing parity scenarios. A link stated by the owner is conserved
    # against a weaker source (`topic repo`), an existing case link is removed on approval
    # (`case unlink` success), a real change in a group a mode uses is refused without approval
    # (`group member`), and the alias table lines of an absorbed person move to the kept person
    # (`person merge`).
    _write("topic-repo-protected-v41_populated",
           ("topic", "repo", "fx-recruiting", "Fixture/Repo-Example"), "v41_populated", 0,
           "native Go (#419): a link stated by the owner is conserved against a weaker source; "
           "no approval is needed for a non-stated source"),
    _write("case-unlink-success-v41_populated",
           ("case", "unlink", "1", "--approval", "oral, fixture"), "v41_populated", 0,
           "native Go (#419): an existing case link is removed on the owner's approval"),
    _write("group-member-refused-no-approval-v41_populated",
           ("group", "member", "fx-guard", "--person", "3"), "v41_populated", 3,
           "native Go (#419): a real change in a group a mode uses needs the owner's approval "
           "(parole_absente)"),
    _write("person-merge-alias-v41_populated",
           ("person", "merge", "4", "2"), "v41_populated", 0,
           "native Go (#419): the alias table lines of the absorbed person move to the kept person"),
    # Issue #460: native `connection` command (--state, --settings, --import-files) and vault.
    _write("connection-state-fresh", ("connection", "--state"), "fresh", 0,
           "native Go (#460): default m365 connection state when disconnected, schema migrated"),
    _write("connection-state-v41_populated", ("connection", "--state"), "v41_populated", 0,
           "native Go (#460): m365 connection state on the populated fixture"),
    _write("connection-state-demo", ("connection", "--state"), "demo", 0,
           "native Go (#460): trial database connection state"),
    _write("connection-demo", ("connection",), "demo", 0,
           "native Go (#460): bare connection on a trial database"),
    _write("connection-state-gmail-fresh", ("connection", "--state", "--connector", "gmail"), "fresh", 0,
           "native Go (#460): offline gmail token and send-mode state"),
    _write("connection-state-imap-fresh", ("connection", "--state", "--connector", "imap"), "fresh", 0,
           "native Go (#460): offline imap settings state"),
    _write("connection-state-sms-fresh", ("connection", "--state", "--connector", "sms_gateway"), "fresh", 0,
           "native Go (#460): offline sms_gateway settings state"),
    _write("connection-state-whatsapp-fresh", ("connection", "--state", "--connector", "whatsapp"), "fresh", 0,
           "native Go (#460): offline whatsapp missing-settings state"),
    _write("connection-state-gmessages-fresh", ("connection", "--state", "--connector", "gmessages"), "fresh", 0,
           "native Go (#460): offline gmessages missing-settings state"),
    _write("connection-import-files-fresh", ("connection", "--import-files"), "fresh", 0,
           "native Go (#460): importing legacy files when none exist returns an empty list"),
    _write("connection-import-files-demo", ("connection", "--import-files"), "demo", 2,
           "native Go (#460): importing legacy files is refused on a trial database"),
    _write("connection-settings-demo", ("connection", "--settings"), "demo", 2,
           "native Go (#460): storing settings is refused on a trial database"),
    _write("connection-settings-empty-fresh", ("connection", "--settings"), "fresh", 2,
           "native Go (#460): empty stdin is refused without storing anything"),
    _write("connection-settings-no-settings-fresh", ("connection", "--settings", "--connector", "demo"), "fresh", 2,
           "native Go (#460): a connector without app settings is refused"),
    _write("connection-state-unknown-connector-fresh", ("connection", "--state", "--connector", "bogus"), "fresh", 2,
           "native Go (#460): an unknown connector is refused (config_invalid)"),
    _write("connection-state-locked-demo", ("connection", "--state", "--connector", "m365"), "demo", 2,
           "native Go (#460): a non-demo connector is refused on a trial database (config_invalid)"),
    _write("connection-state-unknown-space-fresh", ("connection", "--state", "--space", "nonexistent"), "fresh", 5,
           "native Go (#460): an unmatched space filter is refused (not_found)"),
    _write("connection-invalid-category-fresh", ("connection", "--category", "ninja"), "fresh", 2,
           "native Go (#460): an invalid category choice is refused by the parser", schema=False),
    _write("connection-bogus-option-fresh", ("connection", "--bogus"), "fresh", 2,
           "native Go (#460): an unknown option is refused by the parser", schema=False),
    # Issue #438: `follow set` and `follow remove` native Go writes.
    _write("follow-set-fresh",
           ("follow", "set", "--domain", "@Example.ORG", "--level", "watch", "--approval", "oral, fixture"),
           "fresh", 0,
           "native Go (#438): a new follow rule on a normalized domain with owner approval",
           volatile=("$.data.rule.valid_from",)),
    _write("follow-set-replace-v41_populated",
           ("follow", "set", "--domain", "larkspur.example", "--level", "urgent", "--approval", "oral, fixture"),
           "v41_populated", 0,
           "native Go (#438): replaces the active rule on the same target and closes the old one",
           volatile=("$.data.rule.valid_from",)),
    _write("follow-set-no-approval-fresh",
           ("follow", "set", "--domain", "example.com", "--level", "watch"),
           "fresh", 2,
           "native Go (#438): the owner's approval is required by the parser, before any database is opened",
           schema=False),
    _write("follow-set-blank-approval-fresh",
           ("follow", "set", "--domain", "example.com", "--level", "watch", "--approval", " "),
           "fresh", 3,
           "native Go (#438): a blank approval is refused by the approval gate (approval_missing)"),
    _write("follow-set-multi-axis-fresh",
           ("follow", "set", "--domain", "example.com", "--team", "ops", "--level", "watch",
            "--approval", "oral, fixture"),
           "fresh", 2,
           "native Go (#438): giving more than one axis is refused as a usage error"),
    _write("follow-set-unknown-person-v41_populated",
           ("follow", "set", "--person", "99", "--level", "follow", "--approval", "oral, fixture"),
           "v41_populated", 5,
           "native Go (#438): an unknown person target is refused before any write (not_found)"),
    _write("follow-remove-v41_populated",
           ("follow", "remove", "1", "--approval", "oral, fixture"),
           "v41_populated", 0,
           "native Go (#438): closes an active follow rule on owner approval",
           volatile=("$.data.removed.valid_to",)),
    _write("follow-remove-unknown-v41_populated",
           ("follow", "remove", "99", "--approval", "oral, fixture"),
           "v41_populated", 5,
           "native Go (#438): an unknown follow rule id is refused (not_found)"),
    _write("follow-remove-already-removed-v41_populated",
           ("follow", "remove", "5", "--approval", "oral, fixture"),
           "v41_populated", 6,
           "native Go (#438): an already removed follow rule is refused (state_conflict)"),
    _write("follow-remove-no-approval-fresh",
           ("follow", "remove", "1"),
           "fresh", 2,
           "native Go (#438): the owner's approval is required by the parser, before any database is opened",
           schema=False),
    _write("follow-remove-blank-approval-v41_populated",
           ("follow", "remove", "1", "--approval", " "),
           "v41_populated", 3,
           "native Go (#438): a blank approval on an active rule is refused (approval_missing)"),
    # Issue #448 (Epic 3): native Go `checkpoint close`.
    _write("checkpoint-close-v41_populated",
           ("checkpoint", "close", "--checkpoint", "08:00"), "v41_populated", 0,
           "native Go (#448): closes the checkpoint, advances point_precedent and marks automatic sends reported",
           ("$.data.key", "$.data.cursor_after_local")),
    Scenario("checkpoint-close-already-closed-v41_populated", 3, True,
             ("--json", "checkpoint", "close", "--checkpoint", "08:00"),
             fixture="v41_populated",
             volatile_paths=("$.data.key",),
             check_db_schema=True,
             expect_exit=0,
             setup=(("--json", "checkpoint", "close", "--checkpoint", "08:00"),),
             note="native Go (#448): closing the same checkpoint a second time on the same day is a no-op"),
    _write("checkpoint-close-invalid-fresh",
           ("checkpoint", "close", "--checkpoint", "3h"), "fresh", 2,
           "native Go (#448): an unknown checkpoint value is refused with usage exit 2"),
    # Issue #443 (Epic 3): native Go learning writes (`ignore`, `postpone`, `reset`).
    _write("learning-ignore-success-v41_populated",
           ("learning", "ignore", "confiance:personne:2", "--reason", "not needed"), "v41_populated", 0,
           "native Go (#443): ignore a valid learning signal key and record the reason"),
    _write("learning-ignore-invalid-key-v41_populated",
           ("learning", "ignore", "badkey"), "v41_populated", 2,
           "native Go (#443): refuse a signal key without a known family prefix"),
    _write("learning-postpone-success-v41_populated",
           ("learning", "postpone", "sujet:acme", "--days", "7", "--reason", "later"), "v41_populated", 0,
           "native Go (#443): snooze a learning signal for N days",
           volatile=("$.data.until_local",)),
    _write("learning-postpone-non-positive-days-v41_populated",
           ("learning", "postpone", "sujet:acme", "--days", "0"), "v41_populated", 2,
           "native Go (#443): refuse a non-positive --days option"),
    _write("learning-postpone-invalid-key-v41_populated",
           ("learning", "postpone", "unknown:1"), "v41_populated", 2,
           "native Go (#443): refuse a signal key with an unknown family prefix"),
    _write("learning-reset-success-v41_populated",
           ("learning", "reset", "fx-signal-001"), "v41_populated", 0,
           "native Go (#443): delete an existing tracking row and journal its previous state"),
    _write("learning-reset-unknown-key-v41_populated",
           ("learning", "reset", "confiance:personne:999"), "v41_populated", 2,
           "native Go (#443): refuse resetting a key that has no tracking row"),
    # Issue #444 (Epic 3): native Go learning write (`mark-done`).
    _write("learning-mark-done-success-v41_populated",
           ("learning", "mark-done"), "v41_populated", 0,
           "native Go (#444): close a learning pass and put remaining batch signals in cooldown",
           volatile=("$.data.last_maintenance_local", "$.data.cooldown_until_local")),
    _write("learning-mark-done-no-cooldown-v41_populated",
           ("learning", "mark-done", "--no-cooldown"), "v41_populated", 0,
           "native Go (#444): close a learning pass without setting a cooldown on remaining signals",
           volatile=("$.data.last_maintenance_local",)),
    _write("learning-mark-done-custom-cooldown-v41_populated",
           ("learning", "mark-done", "--cooldown-days", "7"), "v41_populated", 0,
           "native Go (#444): close a learning pass with a custom cooldown duration",
           volatile=("$.data.last_maintenance_local", "$.data.cooldown_until_local")),
    _write("learning-mark-done-negative-cooldown-v41_populated",
           ("learning", "mark-done", "--cooldown-days", "-1"), "v41_populated", 2,
           "native Go (#444): refuse a negative --cooldown-days option"),
)

SCENARIOS = SCENARIOS + _EPIC_3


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
