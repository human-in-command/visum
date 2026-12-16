"""The CLI/JSON parity harness (tools/parity/) builds sound fixtures, compares strictly and sees a divergence.

Pure and isolated: fixtures are built in temporary folders (tests/isolation.py keeps the real home folder out of
reach), every CLI run gets a hermetic environment of its own, no account and no network are involved. The comparator
is tested on invented envelopes, each negative test proving that one kind of divergence fails the comparison.
"""
import contextlib
import importlib.util
import io
import json
import os
import sys
import tempfile
import unittest
from pathlib import Path

RACINE = Path(__file__).resolve().parent.parent
if str(RACINE / "tools") not in sys.path:
    sys.path.insert(0, str(RACINE / "tools"))

from assistant import cli, i18n  # noqa: E402
from assistant.noyau import depot  # noqa: E402
from parity import compare, fixtures, run, scenarios  # noqa: E402

_spec = importlib.util.spec_from_file_location("leak_gate_for_parity", RACINE / "tools" / "leak_gate.py")
lg = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(lg)

LOCAL_TIME = "2026-10-20T10:00+00:00"


def _ok_doc(**data):
    items = [{"id": 1, "status": "open", "count": 2, "sha256": "ab" * 32}]
    return {"ok": True, "command": "state", "local_time": LOCAL_TIME, "data": dict({"items": items}, **data),
            "warnings": []}


def _usage_doc(**error):
    block = {"code": "usage", "exit": 2, "family": "usage", "message": "Invalid arguments or command.",
             "reason": "missing command", "fix": "`visum --help`"}
    block.update(error)
    return {"ok": False, "command": None, "error": block}


def _run(doc, exit_code=0, impl="python", stderr="", roots=(), raw=None):
    stdout = raw if raw is not None else json.dumps(doc, ensure_ascii=False, indent=1) + "\n"
    return compare.Run(impl, exit_code, stdout, stderr, tuple(roots))


def _scenario(**kw):
    base = dict(id="sample", epic=0, enabled=True, argv=("--json", "state"))
    base.update(kw)
    return scenarios.Scenario(**base)


def _paths(report):
    return [f.path for f in report.findings]


class TestFixtures(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls._tmp = tempfile.TemporaryDirectory(prefix="visum-parity-test-")
        cls.work = cls._tmp.name
        with run.isolated_process_env(cls.work):
            cls.paths = fixtures.build_all(os.path.join(cls.work, "fixtures"))
            cls.latest = fixtures.latest_version()

    @classmethod
    def tearDownClass(cls):
        cls._tmp.cleanup()

    def _migrated(self, name):
        copy = fixtures.fresh_copy(self.paths[name], os.path.join(self.work, "migrated", name))
        with run.isolated_process_env(self.work):
            depot.ouvrir(copy).close()
        return copy

    def test_the_four_fixtures_are_built(self):
        self.assertEqual(sorted(self.paths), sorted(fixtures.NAMES))

    def test_every_fixture_passes_its_own_check(self):
        for name, path in self.paths.items():
            self.assertEqual(run.verify_fixture(name, path, self.latest), [], name)

    def test_fresh_is_an_empty_database_at_version_zero(self):
        info = fixtures.inspect(self.paths["fresh"])
        self.assertEqual((info["user_version"], info["tables"]), (0, []))

    def test_populated_and_demo_are_at_the_latest_version_without_foreign_key_violation(self):
        for name in ("v41_populated", "demo"):
            info = fixtures.inspect(self.paths[name])
            self.assertEqual(info["user_version"], self.latest, name)
            self.assertEqual(info["foreign_key_check"], [], name)

    def test_every_fixture_migrates_to_the_latest_version_without_foreign_key_violation(self):
        for name in fixtures.NAMES:
            info = fixtures.inspect(self._migrated(name))
            self.assertEqual(info["user_version"], self.latest, name)
            self.assertEqual(info["foreign_key_check"], [], name)

    def test_the_legacy_rows_exercise_the_migrations(self):
        import sqlite3
        con = sqlite3.connect(self._migrated("v0_3_2"))
        try:
            one = lambda sql: con.execute(sql).fetchone()[0]      # noqa: E731
            self.assertEqual(one("SELECT COUNT(*) FROM curseur WHERE systeme='m365' AND compte_id=0"), 0)   # 26
            self.assertEqual(one("SELECT COUNT(*) FROM curseur WHERE systeme='imap' AND compte_id=0"), 1)
            self.assertEqual(one("SELECT COUNT(*) FROM follow_rule"), 3)                                     # 30
            self.assertEqual(one("SELECT COUNT(*) FROM follow_rule WHERE axe='keyword' AND valide_au IS NULL"), 0)
            self.assertEqual(one("SELECT COUNT(*) FROM lien WHERE systeme LIKE 'legacy-%'"), 0)              # 31
            self.assertEqual(one("SELECT COUNT(*) FROM lien WHERE valeur='fx-ticket-001'"), 1)
            self.assertEqual(one("SELECT COUNT(*) FROM identite WHERE compte_id IS NULL"), 0)               # 34
            self.assertEqual(one("SELECT COUNT(*) FROM rule"), 4)                                            # 37
            self.assertEqual(one("SELECT COUNT(*) FROM reunion_decision"), 2)                                # 41
            self.assertEqual(one("SELECT COUNT(*) FROM signal_apprentissage"), 1)                            # 39
        finally:
            con.close()

    def test_the_populated_fixture_covers_every_family(self):
        import sqlite3
        con = fixtures.open_read_only(self.paths["v41_populated"])
        try:
            for table in ("espace", "compte", "personne", "fait_personne", "personne_alias", "sujet", "dossier",
                          "canal", "canal_garde", "message", "piece", "message_reaction", "preflight", "proposition",
                          "parole", "mandat", "regle_mode", "envoi", "reveil", "evenement", "follow_rule", "rule",
                          "wake_pace", "passe"):
                self.assertGreater(con.execute('SELECT COUNT(*) FROM "%s"' % table).fetchone()[0], 0, table)
            self.assertEqual(con.execute("SELECT COUNT(*) FROM espace").fetchone()[0], 2)
            self.assertEqual(con.execute("SELECT COUNT(*) FROM compte").fetchone()[0], 2)
            states = {r[0] for r in con.execute("SELECT etat FROM preflight")}
            self.assertEqual(states, {"ouvert", "confirme", "consomme", "expire", "annule"})
        finally:
            con.close()

    def test_the_confirmed_pre_flights_carry_the_real_hashes(self):
        import sqlite3
        from assistant.noyau import mail, preflight
        con = fixtures.open_read_only(self.paths["v41_populated"])
        try:
            rows = con.execute("SELECT texte_confirme, texte_sha256, objet_confirme, destinataires_mail, mail_sha256 "
                               "FROM preflight WHERE etat IN ('confirme','consomme')").fetchall()
        finally:
            con.close()
        self.assertGreaterEqual(len(rows), 3)
        for text, sha, subject, recipients, mail_sha in rows:
            self.assertEqual(sha, preflight.hash_texte(text))
            if mail_sha is not None:
                self.assertEqual(mail_sha, mail.hash_mail(subject, json.loads(recipients), []))

    def test_the_fixtures_are_private_files(self):
        if os.name != "posix":
            self.skipTest("file modes are POSIX")
        for name, path in self.paths.items():
            self.assertEqual(os.stat(path).st_mode & 0o777, 0o600, name)

    def test_the_built_fixtures_are_deterministic(self):
        import sqlite3
        other = tempfile.mkdtemp(prefix="visum-parity-again-", dir=self.work)
        with run.isolated_process_env(self.work):
            for name in ("fresh", "v0_3_2", "v41_populated"):
                again = fixtures.build(name, other)
                dumps = []
                for path in (self.paths[name], again):
                    con = fixtures.open_read_only(path)
                    try:
                        dumps.append(list(con.iterdump()))
                    finally:
                        con.close()
                self.assertEqual(dumps[0], dumps[1], name)

    def test_a_fresh_copy_never_touches_the_template(self):
        copy = fixtures.fresh_copy(self.paths["fresh"], os.path.join(self.work, "copy"))
        self.assertNotEqual(copy, self.paths["fresh"])
        with open(copy, "ab") as f:
            f.write(b"\0")
        self.assertEqual(os.path.getsize(self.paths["fresh"]), 0)

    def test_the_fixture_data_passes_the_leak_gate(self):
        for name, path in self.paths.items():
            findings = sorted({(table, column, category) for table, column, value in fixtures.text_values(path)
                               for line in value.splitlines() for category in lg.check_line(line)})
            self.assertEqual(findings, [], name)

    def test_an_unknown_fixture_is_refused(self):
        with self.assertRaises(ValueError):
            fixtures.build("nope", self.work)


class TestComparator(unittest.TestCase):
    def test_identical_runs_pass(self):
        report = compare.compare_runs(_scenario(), _run(_ok_doc()), _run(_ok_doc(), impl="go"))
        self.assertTrue(report.ok, report.text())
        self.assertIn("PASS", report.text())

    def test_a_different_exit_code_fails(self):
        report = compare.compare_runs(_scenario(), _run(_usage_doc(), 2), _run(_usage_doc(), 1, "go"))
        self.assertEqual(_paths(report), ["exit_code"])
        self.assertIn("FAIL", report.text())

    def test_a_different_error_code_fails(self):
        report = compare.compare_runs(_scenario(), _run(_usage_doc(), 2), _run(_usage_doc(code="not_found"), 2))
        self.assertEqual(_paths(report), ["$.error.code"])

    def test_a_different_fix_fails(self):
        report = compare.compare_runs(_scenario(), _run(_usage_doc(), 2), _run(_usage_doc(fix="`visum help`"), 2))
        self.assertEqual(_paths(report), ["$.error.fix"])

    def test_a_missing_fix_fails(self):
        doc = _usage_doc()
        del doc["error"]["fix"]
        report = compare.compare_runs(_scenario(), _run(_usage_doc(), 2), _run(doc, 2))
        self.assertEqual(_paths(report), ["$.error.fix"])

    def test_different_data_fails(self):
        cand = _ok_doc()
        cand["data"]["items"][0]["status"] = "closed"
        report = compare.compare_runs(_scenario(), _run(_ok_doc()), _run(cand))
        self.assertEqual(_paths(report), ["$.data.items[0].status"])

    def test_a_different_hash_or_count_fails(self):
        for key, value in (("sha256", "cd" * 32), ("count", 3), ("id", 2)):
            cand = _ok_doc()
            cand["data"]["items"][0][key] = value
            report = compare.compare_runs(_scenario(), _run(_ok_doc()), _run(cand))
            self.assertEqual(_paths(report), ["$.data.items[0].%s" % key], key)

    def test_an_extra_item_fails(self):
        cand = _ok_doc()
        cand["data"]["items"].append({"id": 2})
        self.assertFalse(compare.compare_runs(_scenario(), _run(_ok_doc()), _run(cand)).ok)

    def test_a_boolean_is_not_a_number(self):
        report = compare.compare_runs(_scenario(), _run(_ok_doc(flag=True)), _run(_ok_doc(flag=1)))
        self.assertEqual(_paths(report), ["$.data.flag"])
        report = compare.compare_runs(_scenario(), _run(_ok_doc(size=1)), _run(_ok_doc(size=1.0)))
        self.assertEqual(_paths(report), ["$.data.size"])

    def test_the_key_order_is_compared(self):
        ref = _usage_doc()
        cand = {"command": None, "ok": False, "error": ref["error"]}
        report = compare.compare_runs(_scenario(), _run(ref, 2), _run(cand, 2))
        self.assertEqual(_paths(report), ["$"])

    def test_a_malformed_local_time_fails(self):
        for bad in ("2026-10-20 10:00", "2026-10-20T10:00:00Z", "", None, 12):
            cand = _ok_doc()
            cand["local_time"] = bad
            report = compare.compare_runs(_scenario(), _run(_ok_doc()), _run(cand))
            self.assertIn("$.local_time", _paths(report), bad)
            self.assertFalse(report.ok, bad)

    def test_a_missing_local_time_fails(self):
        cand = _ok_doc()
        del cand["local_time"]
        self.assertFalse(compare.compare_runs(_scenario(), _run(_ok_doc()), _run(cand)).ok)

    def test_two_well_formed_local_times_are_equal(self):
        cand = _ok_doc()
        cand["local_time"] = "2026-12-12T17:30+01:00"
        self.assertTrue(compare.compare_runs(_scenario(), _run(_ok_doc()), _run(cand)).ok)

    def test_only_the_top_level_local_time_is_normalized(self):
        cand = _ok_doc(local_time="2026-12-12T17:30+01:00")
        report = compare.compare_runs(_scenario(), _run(_ok_doc(local_time=LOCAL_TIME)), _run(cand))
        self.assertEqual(_paths(report), ["$.data.local_time"])

    def test_unchecked_reason_hides_the_reason_only(self):
        quiet = _scenario(check_reason=False)
        report = compare.compare_runs(quiet, _run(_usage_doc(), 2), _run(_usage_doc(reason="other words"), 2))
        self.assertTrue(report.ok, report.text())
        report = compare.compare_runs(quiet, _run(_usage_doc(), 2),
                                      _run(_usage_doc(reason="other words", code="conflict"), 2))
        self.assertEqual(_paths(report), ["$.error.code"])
        report = compare.compare_runs(_scenario(), _run(_usage_doc(), 2), _run(_usage_doc(reason="other words"), 2))
        self.assertEqual(_paths(report), ["$.error.reason"])

    def test_the_temporary_folders_are_normalized(self):
        ref = _run(_ok_doc(path="/tmp/run-a/db/visum.db"), roots=("/tmp/run-a",))
        cand = _run(_ok_doc(path="/tmp/run-b/db/visum.db"), roots=("/tmp/run-b",), impl="go")
        self.assertTrue(compare.compare_runs(_scenario(), ref, cand).ok)
        cand = _run(_ok_doc(path="/tmp/run-b/other.db"), roots=("/tmp/run-b",), impl="go")
        self.assertFalse(compare.compare_runs(_scenario(), ref, cand).ok)

    def test_declared_volatile_paths_are_normalized_and_nothing_else(self):
        volatile = _scenario(volatile_paths=("$.data.items[*].age",))
        ref, cand = _ok_doc(), _ok_doc()
        ref["data"]["items"][0]["age"], cand["data"]["items"][0]["age"] = "3 min", "4 min"
        self.assertTrue(compare.compare_runs(volatile, _run(ref), _run(cand)).ok)
        self.assertFalse(compare.compare_runs(_scenario(), _run(ref), _run(cand)).ok)

    def test_a_protected_key_can_never_be_volatile(self):
        for path in ("$.ok", "$.command", "$.error.reason", "$.error", "$.refusal.code", "$.data",
                     "$.data.items[*].id", "$.data.items[0].status", "$.data.message_id", "$.data.total",
                     "$.data.texte_sha256", "$.warnings", "$.local_time", "data.x", "$..x"):
            self.assertIsNotNone(compare.validate_volatile_path(path), path)
        self.assertIsNone(compare.validate_volatile_path("$.data.items[*].age"))
        with self.assertRaises(ValueError):
            compare.normalize_json(_ok_doc(), volatile_paths=("$.data.items[*].id",))

    def test_an_output_that_is_not_json_fails(self):
        report = compare.compare_runs(_scenario(), _run(_ok_doc()), _run(None, raw="panic: nil map\n"))
        self.assertEqual(_paths(report), ["stdout"])

    def test_text_mode_compares_byte_for_byte(self):
        text = _scenario(stdout="text")
        self.assertTrue(compare.compare_runs(text, _run(None, raw="visum 1.0\n"), _run(None, raw="visum 1.0\n")).ok)
        self.assertFalse(compare.compare_runs(text, _run(None, raw="visum 1.0\n"), _run(None, raw="visum 1.0")).ok)

    def test_nonempty_mode_requires_an_output_on_both_sides(self):
        nonempty = _scenario(stdout="nonempty")
        self.assertTrue(compare.compare_runs(nonempty, _run(None, raw="usage"), _run(None, raw="other usage")).ok)
        self.assertFalse(compare.compare_runs(nonempty, _run(None, raw="usage"), _run(None, raw=" \n")).ok)

    def test_stderr_is_compared(self):
        report = compare.compare_runs(_scenario(), _run(_ok_doc()), _run(_ok_doc(), stderr="warning\n"))
        self.assertEqual(_paths(report), ["stderr"])
        quiet = _scenario(check_stderr=False)
        self.assertTrue(compare.compare_runs(quiet, _run(_ok_doc()), _run(_ok_doc(), stderr="warning\n")).ok)

    def test_a_different_schema_fails(self):
        ref = {"user_version": 41, "foreign_key_check": [],
               "objects": [["table", "personne", "personne", "CREATE TABLE personne (id)"]]}
        same = json.loads(json.dumps(ref))
        self.assertEqual(compare.compare_schemas(ref, same), [])
        for change in (lambda s: s.update(user_version=40), lambda s: s["foreign_key_check"].append(["x", 1]),
                       lambda s: s["objects"].append(["index", "i", "personne", "CREATE INDEX i ON personne (id)"]),
                       lambda s: s["objects"][0].__setitem__(3, "CREATE TABLE personne (id, nom)")):
            other = json.loads(json.dumps(ref))
            change(other)
            self.assertNotEqual(compare.compare_schemas(ref, other), [])
        self.assertNotEqual(compare.compare_schemas(ref, None), [])
        self.assertNotEqual(compare.check_migrated(dict(ref, user_version=40), 41), [])
        self.assertNotEqual(compare.check_migrated(dict(ref, foreign_key_check=[["x", 1]]), 41), [])
        self.assertEqual(compare.check_migrated(ref, 41), [])

    def test_the_schema_is_compared_when_the_scenario_asks(self):
        schema_a = {"user_version": 41, "foreign_key_check": [], "objects": []}
        schema_b = {"user_version": 40, "foreign_key_check": [], "objects": []}
        ref, cand = _run(_ok_doc()), _run(_ok_doc())
        ref.schema, cand.schema = schema_a, schema_b
        self.assertTrue(compare.compare_runs(_scenario(), ref, cand).ok)
        self.assertFalse(compare.compare_runs(_scenario(check_db_schema=True, fixture="fresh"), ref, cand).ok)

    def test_the_report_names_the_difference_and_both_values(self):
        report = compare.compare_runs(_scenario(), _run(_usage_doc(), 2), _run(_usage_doc(code="conflict"), 2, "go"))
        text = report.text()
        self.assertIn("$.error.code", text)
        self.assertIn("python='usage'", text)
        self.assertIn("go='conflict'", text)


class TestManifest(unittest.TestCase):
    def test_the_manifest_is_sound(self):
        self.assertEqual(scenarios.validate(fixture_names=fixtures.NAMES), [])

    def test_epic_0_enables_the_global_options(self):
        enabled = {s.id: s for s in scenarios.select()}
        for name in ("help", "json-no-command", "json-unknown-command", "version"):
            self.assertIn(name, enabled)
            self.assertEqual(enabled[name].epic, 0, name)
        # Handed to Python by the pre-router since epic 1, the usage reasons are compared in full.
        self.assertTrue(enabled["json-unknown-command"].check_reason)
        self.assertTrue(enabled["json-no-command"].check_reason)

    def test_epic_1_enables_setting_and_demo(self):
        epic1 = [s for s in scenarios.SCENARIOS if s.epic == 1]
        self.assertTrue(epic1)
        self.assertTrue(all(s.enabled for s in epic1))
        by_id = scenarios.by_id()
        self.assertEqual({by_id["setting-list-%s" % name].fixture for name in ("fresh", "v0_3_2", "demo")},
                         {"fresh", "v0_3_2", "demo"})
        self.assertTrue(all(by_id["setting-list-%s" % name].check_db_schema
                            for name in ("fresh", "v0_3_2", "demo")))
        for name in ("setting-set-fresh", "setting-reset-fresh"):
            self.assertTrue(by_id[name].check_db_schema, name)
            self.assertEqual(by_id[name].expect_exit, 0, name)
        self.assertEqual(by_id["setting-set-invalid"].expect_exit, 2)
        self.assertIsNone(by_id["demo"].fixture)
        self.assertFalse(by_id["demo"].check_db_schema)

    def test_epic_2_enables_native_state_wakeup_and_checkpoint(self):
        by_id = scenarios.by_id()
        epic2_enabled = {s.id for s in scenarios.SCENARIOS if s.epic == 2 and s.enabled}
        self.assertEqual({by_id["state-%s" % name].fixture for name in fixtures.NAMES}, set(fixtures.NAMES))
        self.assertTrue(all(by_id["state-%s" % name].enabled and by_id["state-%s" % name].check_db_schema
                            for name in fixtures.NAMES))
        self.assertTrue(all(by_id["state-%s" % name].volatile_paths == ("$.data.write_audit.since",)
                            for name in fixtures.NAMES))
        for name in ("wakeup-list-v41_populated", "checkpoint-list-v41_populated"):
            self.assertIn(name, epic2_enabled, name)
            self.assertEqual(by_id[name].epic, 2, name)
            self.assertEqual(by_id[name].expect_exit, 0, name)

    def test_epic_2_reads_are_enabled(self):
        # Since #401 every declared scenario is enabled: the commands declared ahead
        # (memory, governance, rule and style reads) are now ported natively in Go.
        ahead = [s for s in scenarios.SCENARIOS if not s.enabled]
        self.assertEqual(ahead, [])
        self.assertTrue(all(s.expect_exit is not None for s in scenarios.SCENARIOS))

    def test_every_declared_command_exists_under_its_english_name(self):
        english = {tuple(i18n.nom_en("commands", m) for m in nom.split()) for nom in cli.charger_commandes()}
        for s in scenarios.SCENARIOS:
            words = tuple(a for a in s.argv if not a.startswith("-"))
            if s.id == "json-unknown-command" or not words:
                continue
            if words[:1] == ("setting",):            # a setting scenario also carries its value words
                self.assertIn(words[:2], english, s.id)
            elif words[:1] == ("demo",):             # demo is a single-word command with options
                self.assertIn(words[:1], english, s.id)
            else:                                    # positional arguments (ids, queries) may follow the command words
                self.assertTrue(any(words[:n] in english for n in range(len(words), 0, -1)), s.id)

    def test_selection(self):
        self.assertEqual([s.id for s in scenarios.select(ids=["state-demo"])], ["state-demo"])
        self.assertEqual([s.id for s in scenarios.select(epics=[2])],
                         [s.id for s in scenarios.SCENARIOS if s.epic == 2 and s.enabled])
        self.assertEqual(len(scenarios.select(epics=[2], only_enabled=False)),
                         len([s for s in scenarios.SCENARIOS if s.epic == 2]))
        self.assertEqual(len(scenarios.select(only_enabled=False)), len(scenarios.SCENARIOS))

    def test_a_broken_manifest_is_reported(self):
        broken = (_scenario(), _scenario(), _scenario(id="b", stdout="xml"), _scenario(id="c", fixture="nope"),
                  _scenario(id="d", check_db_schema=True), _scenario(id="e", volatile_paths=("$.ok",)))
        errors = scenarios.validate(broken, fixture_names=fixtures.NAMES)
        for fragment in ("duplicate", "stdout mode", "unknown fixture", "needs a fixture", "protected"):
            self.assertTrue(any(fragment in e for e in errors), fragment)

    def test_the_scenarios_pass_the_leak_gate(self):
        for s in scenarios.SCENARIOS:
            self.assertEqual(lg.check_line(" ".join(s.argv + (s.id, s.note))), set(), s.id)


class TestHarness(unittest.TestCase):
    def test_the_environment_of_a_run_is_hermetic(self):
        with tempfile.TemporaryDirectory(prefix="visum-parity-env-") as tmp:
            base = {"PATH": "/usr/bin", "HOME": "/elsewhere", "ASSISTANT_DB": "/elsewhere/a.db",
                    "ASSISTANT_CONF": "/elsewhere/a.ini", "VISUM_LANG": "fr", "VISUM_OTHER": "1",
                    "ASSISTANT_PIECES": "/elsewhere", "XDG_CONFIG_HOME": "/elsewhere/.config", "TZ": "Europe/Paris"}
            env = run.hermetic_env(tmp, os.path.join(tmp, "db", "visum.db"), base)
            self.assertEqual(env["PATH"], "/usr/bin")
            self.assertEqual(env["ASSISTANT_DB"], os.path.join(tmp, "db", "visum.db"))
            self.assertFalse(os.path.exists(env["ASSISTANT_CONF"]))
            self.assertTrue(env["ASSISTANT_CONF"].startswith(tmp))
            self.assertEqual((env["VISUM_LANG"], env["TZ"]), ("en", "UTC"))
            self.assertEqual(sorted(k for k in env if k.startswith(("ASSISTANT_", "VISUM_"))),
                             ["ASSISTANT_CONF", "ASSISTANT_DB", "VISUM_LANG"])
            for name, _ in run.HOME_VARS:
                self.assertTrue(env[name].startswith(tmp), name)
                self.assertTrue(os.path.isdir(env[name]), name)
            self.assertNotIn("/elsewhere", json.dumps(env))

    def test_the_process_environment_comes_back(self):
        before = dict(os.environ)
        with tempfile.TemporaryDirectory(prefix="visum-parity-env-") as tmp:
            with run.isolated_process_env(tmp):
                self.assertTrue(os.environ["HOME"].startswith(tmp))
                self.assertEqual(os.environ["VISUM_LANG"], "en")
        self.assertEqual(dict(os.environ), before)

    def _main(self, *argv):
        out, err = io.StringIO(), io.StringIO()
        with contextlib.redirect_stderr(err):
            code = run.main(list(argv), out=out)
        return code, out.getvalue() + err.getvalue()

    def test_usage_errors_exit_2(self):
        self.assertEqual(self._main()[0], run.EXIT_USAGE)
        self.assertEqual(self._main("--self-check", "--scenario", "nope")[0], run.EXIT_USAGE)
        self.assertEqual(self._main("--go-bin", os.path.join(tempfile.gettempdir(), "visum-no-such-bin"))[0],
                         run.EXIT_USAGE)
        self.assertEqual(self._main("--self-check", "--epic", "zero")[0], run.EXIT_USAGE)
        self.assertEqual(self._main("--go-bin", sys.executable, "--epic", "99")[0], run.EXIT_USAGE)

    def test_self_check_end_to_end(self):
        code, out = self._main("--self-check", "--epic", "0", "--scenario", "state-v0_3_2")
        self.assertEqual(code, run.EXIT_PARITY, out)
        for line in ("PASS fixture fresh", "PASS fixture v0_3_2", "PASS fixture v41_populated", "PASS fixture demo",
                     "PASS version", "PASS json-no-command", "PASS state-v0_3_2", "PASS canary"):
            self.assertIn(line, out)

    def _fake_binary(self, folder, body):
        path = os.path.join(folder, "visum-fake")
        with open(path, "w", encoding="utf-8") as f:
            f.write("#!/bin/sh\n" + body + "\n")
        os.chmod(path, 0o700)
        return path

    @unittest.skipUnless(os.name == "posix", "the stand-in binaries are shell scripts")
    def test_go_comparison_end_to_end(self):
        with tempfile.TemporaryDirectory(prefix="visum-parity-bin-") as tmp:
            same = self._fake_binary(tmp, 'exec "%s" -m visum "$@"' % sys.executable)
            code, out = self._main("--go-bin", same, "--scenario", "version", "--scenario", "json-no-command")
            self.assertEqual(code, run.EXIT_PARITY, out)
            self.assertIn("parity: 2 passed, 0 failed", out)
            other = os.path.join(tmp, "other")
            os.makedirs(other)
            wrong = self._fake_binary(other, "echo '{\"ok\": true}'\nexit 0")
            code, out = self._main("--go-bin", wrong, "--scenario", "json-no-command")
            self.assertEqual(code, run.EXIT_DIVERGENCE, out)
            self.assertIn("FAIL json-no-command", out)
            self.assertIn("exit_code", out)


if __name__ == "__main__":
    unittest.main()
