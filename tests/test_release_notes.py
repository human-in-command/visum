"""Pure unit tests for tools/release_notes.py: PR title check, label sync plan, and changelog.json builder.

Pure: only the decision functions are called; no git, no network, no database, no file writes.
"""
import importlib.util
import unittest
from pathlib import Path

CHEMIN = Path(__file__).resolve().parent.parent / "tools" / "release_notes.py"
_spec = importlib.util.spec_from_file_location("release_notes", CHEMIN)
rn = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(rn)


class TestParseTitle(unittest.TestCase):
    def test_valid_feat_and_fix_with_issue(self):
        parsed, err = rn.parse_title("feat: add draft tone check (#20)")
        self.assertIsNone(err)
        self.assertEqual(parsed, {
            "type": "feat",
            "breaking": False,
            "summary": "add draft tone check",
            "issue": 20,
        })

        parsed, err = rn.parse_title("fix: read active account cursor row (#1)")
        self.assertIsNone(err)
        self.assertEqual(parsed, {
            "type": "fix",
            "breaking": False,
            "summary": "read active account cursor row",
            "issue": 1,
        })

        parsed, err = rn.parse_title("perf: index message lookup by channel (#24)")
        self.assertIsNone(err)
        self.assertEqual(parsed, {
            "type": "perf",
            "breaking": False,
            "summary": "index message lookup by channel",
            "issue": 24,
        })

    def test_valid_breaking_titles(self):
        parsed, err = rn.parse_title("feat!: drop legacy pull wake-up (#8)")
        self.assertIsNone(err)
        self.assertTrue(parsed["breaking"])
        self.assertEqual(parsed["type"], "feat")
        self.assertEqual(parsed["issue"], 8)

        parsed, err = rn.parse_title("fix!: return exit code 6 on moved chat (#12)")
        self.assertIsNone(err)
        self.assertTrue(parsed["breaking"])
        self.assertEqual(parsed["type"], "fix")
        self.assertEqual(parsed["issue"], 12)

        parsed, err = rn.parse_title("perf!: drop legacy unindexed scan (#25)")
        self.assertIsNone(err)
        self.assertTrue(parsed["breaking"])
        self.assertEqual(parsed["type"], "perf")
        self.assertEqual(parsed["issue"], 25)

        parsed, err = rn.parse_title("chore!: require Python 3.13")
        self.assertIsNone(err)
        self.assertTrue(parsed["breaking"])
        self.assertIsNone(parsed["issue"])

    def test_types_without_required_issue_number(self):
        for pr_type in ("docs", "chore", "ci", "refactor", "test"):
            parsed, err = rn.parse_title(f"{pr_type}: tidy up workflow")
            self.assertIsNone(err, pr_type)
            self.assertEqual(parsed["type"], pr_type)
            self.assertFalse(parsed["breaking"])
            self.assertIsNone(parsed["issue"])
            self.assertEqual(parsed["summary"], "tidy up workflow")

        parsed, err = rn.parse_title("ci: generate release notes from pull requests (#59)")
        self.assertIsNone(err)
        self.assertEqual(parsed["type"], "ci")
        self.assertEqual(parsed["issue"], 59)
        self.assertEqual(parsed["summary"], "generate release notes from pull requests")

    def test_feat_fix_and_perf_require_issue_number(self):
        for title in (
            "feat: add new command",
            "fix: avoid crash",
            "perf: speed up search",
            "feat!: remove option",
            "fix!: change exit code",
            "perf!: replace cache format",
        ):
            parsed, err = rn.parse_title(title)
            self.assertIsNone(parsed, title)
            self.assertIn("issue number", err)

    def test_invalid_titles_rejected(self):
        bad_titles = [
            "",
            "   ",
            "#59: old style prefix",
            "Add feature without prefix (#10)",
            "feature: wrong type name (#10)",
            "Feat: uppercase type (#10)",
            "feat(cli): scopes are not part of the grammar (#10)",
            "feat:missing space after colon (#10)",
            "feat:   ",
            "feat: (#10)",
            "feat: zero issue (#0)",
            "feat: missing parentheses #10",
            "docs:   ",
        ]
        for title in bad_titles:
            parsed, err = rn.parse_title(title)
            self.assertIsNone(parsed, title)
            self.assertTrue(err, title)


class TestBreakingSection(unittest.TestCase):
    def test_extracts_breaking_section_and_stops_at_next_heading(self):
        body = (
            "## Summary\n\n"
            "Drop the old option.\n\n"
            "## Breaking\n\n"
            "Callers using `--old` must switch to `--new`.\n\n"
            "### Migration example\n\n"
            "```bash\n"
            "visum state\n"
            "```\n\n"
            "## Verification\n\n"
            "- [x] CI is green\n"
        )
        note = rn.extract_breaking_section(body)
        self.assertIn("Callers using `--old` must switch to `--new`.", note)
        self.assertIn("### Migration example", note)
        self.assertNotIn("CI is green", note)

    def test_ignores_empty_placeholder_and_code_fences(self):
        self.assertIsNone(rn.extract_breaking_section(""))
        self.assertIsNone(rn.extract_breaking_section(None))
        self.assertIsNone(rn.extract_breaking_section("## Summary\nNothing breaking.\n"))
        self.assertIsNone(rn.extract_breaking_section("## Breaking\n<!-- explain migration -->\n"))
        self.assertIsNone(rn.extract_breaking_section("## Breaking\n___\n"))
        self.assertIsNone(rn.extract_breaking_section("## Breaking\nN/A\n"))
        self.assertIsNone(rn.extract_breaking_section("## Summary\n```md\n## Breaking\ninside code block\n```\n"))


class TestCheckPrAndLabels(unittest.TestCase):
    def test_breaking_pr_requires_breaking_section(self):
        bad = rn.check_pr("feat!: remove legacy command (#8)", "## Summary\nCloses #8\n")
        self.assertFalse(bad["ok"])
        self.assertIn("## Breaking", bad["errors"][0])

        good = rn.check_pr(
            "feat!: remove legacy command (#8)",
            "## Summary\nCloses #8\n\n## Breaking\nStop calling the removed subcommand.\n",
        )
        self.assertTrue(good["ok"])
        self.assertEqual(good["label"], "breaking")
        self.assertEqual(good["breaking_note"], "Stop calling the removed subcommand.")

    def test_label_mapping(self):
        cases = [
            ("feat: add X (#1)", "", "feature"),
            ("fix: repair Y (#2)", "", "fix"),
            ("perf: speed up Z (#5)", "", "perf"),
            ("docs: update guide", "", "docs"),
            ("chore: bump version", "", "internal"),
            ("ci: tighten check", "", "internal"),
            ("refactor: extract helper", "", "internal"),
            ("test: add pure test", "", "internal"),
            ("feat!: change CLI (#3)", "## Breaking\nUpdate callers.", "breaking"),
            ("fix!: change default (#4)", "## Breaking\nSet explicit option.", "breaking"),
            ("perf!: replace cache (#6)", "## Breaking\nRebuild the cache.", "breaking"),
        ]
        for title, body, expected_label in cases:
            res = rn.check_pr(title, body)
            self.assertTrue(res["ok"], (title, res["errors"]))
            self.assertEqual(res["label"], expected_label, title)

    def test_label_plan_only_touches_managed_labels(self):
        current = [{"name": "security"}, {"name": "feature"}, {"name": "ux"}]
        to_add, to_remove = rn.label_plan(current, "breaking")
        self.assertEqual(to_add, ["breaking"])
        self.assertEqual(to_remove, ["feature"])

        to_add, to_remove = rn.label_plan(["security", "fix"], "fix")
        self.assertEqual(to_add, [])
        self.assertEqual(to_remove, [])


class TestPreviousVersionTag(unittest.TestCase):
    def test_picks_highest_semver_strictly_below_current(self):
        tags = ["v0.1.0", "v0.2.0", "v0.3.2", "v0.4.0", "v0.10.0", "v0.9.0", "v0.10.0-rc1", "nightly"]
        self.assertEqual(rn.previous_version_tag(tags, "v0.10.0"), "v0.9.0")
        self.assertEqual(rn.previous_version_tag(tags, "v0.4.0"), "v0.3.2")
        self.assertIsNone(rn.previous_version_tag(tags, "v0.1.0"))
        self.assertEqual(rn.previous_version_tag(tags, "main"), "v0.10.0")
        self.assertIsNone(rn.previous_version_tag([], "v0.1.0"))


    def test_prerelease_current_tag_compares_as_its_version(self):
        tags = ["v1.5.0", "v1.6.0"]
        self.assertEqual(rn.previous_version_tag(tags, "v1.5.1-rc.1"), "v1.5.0")
        self.assertEqual(rn.previous_version_tag(tags, "v1.6.0-rc.6"), "v1.5.0")
        self.assertEqual(rn.previous_version_tag(tags, "v1.6.0"), "v1.5.0")
        self.assertEqual(rn.previous_version_tag(tags + ["v1.5.1-rc.1"], "v1.5.1-rc.2"), "v1.5.0")


class TestBuildChangelog(unittest.TestCase):
    def test_builds_structured_changelog_json(self):
        prs = [
            {
                "number": 62,
                "title": "fix: repair cursor lookup (#12)",
                "html_url": "https://github.com/example-org/example-repo/pull/62",
                "body": "Closes #12",
            },
            {
                "number": 60,
                "title": "feat!: remove old wake-up mode (#8)",
                "url": "https://github.com/example-org/example-repo/pull/60",
                "body": "## Summary\nCloses #8\n\n## Breaking\nSwitch to push wake-up.\n",
            },
            {
                "number": 62,
                "title": "fix: duplicate should be ignored (#12)",
                "html_url": "https://github.com/example-org/example-repo/pull/62",
            },
            {
                "number": 61,
                "title": "docs: clarify upgrade steps",
                "html_url": "https://github.com/example-org/example-repo/pull/61",
            },
        ]
        data = rn.build_changelog(
            version="v0.5.0",
            previous="v0.4.0",
            date="2026-12-09",
            repo="example-org/example-repo",
            pull_requests=prs,
        )
        self.assertEqual(data["version"], "0.5.0")
        self.assertEqual(data["previous"], "0.4.0")
        self.assertEqual(data["date"], "2026-12-09")
        self.assertEqual(data["compare_url"], "https://github.com/example-org/example-repo/compare/v0.4.0...v0.5.0")
        self.assertEqual([p["number"] for p in data["pull_requests"]], [60, 61, 62])

        p60, p61, p62 = data["pull_requests"]
        self.assertEqual(p60, {
            "number": 60,
            "type": "feat",
            "breaking": True,
            "issue": 8,
            "title": "remove old wake-up mode",
            "url": "https://github.com/example-org/example-repo/pull/60",
            "breaking_note": "Switch to push wake-up.",
        })
        self.assertEqual(p61, {
            "number": 61,
            "type": "docs",
            "breaking": False,
            "issue": None,
            "title": "clarify upgrade steps",
            "url": "https://github.com/example-org/example-repo/pull/61",
        })
        self.assertEqual(p62, {
            "number": 62,
            "type": "fix",
            "breaking": False,
            "issue": 12,
            "title": "repair cursor lookup",
            "url": "https://github.com/example-org/example-repo/pull/62",
        })

    def test_handles_legacy_pr_title_and_no_previous_tag(self):
        prs = [
            {
                "number": 58,
                "title": "#56: build legacy test fixtures from platform paths",
                "html_url": "https://github.com/example-org/example-repo/pull/58",
                "labels": [{"name": "internal"}],
            },
        ]
        data = rn.build_changelog(
            version="0.1.0",
            previous=None,
            date="2026-12-09",
            repo="example-org/example-repo",
            pull_requests=prs,
        )
        self.assertEqual(data["version"], "0.1.0")
        self.assertIsNone(data["previous"])
        self.assertIsNone(data["compare_url"])
        self.assertEqual(data["pull_requests"], [{
            "number": 58,
            "type": "chore",
            "breaking": False,
            "issue": 56,
            "title": "build legacy test fixtures from platform paths",
            "url": "https://github.com/example-org/example-repo/pull/58",
        }])

    def test_perf_entry_in_changelog(self):
        prs = [
            {
                "number": 63,
                "title": "perf: cache compiled regexes (#24)",
                "html_url": "https://github.com/example-org/example-repo/pull/63",
            },
        ]
        data = rn.build_changelog("v0.5.0", "v0.4.0", "2026-12-09", "example-org/example-repo", prs)
        self.assertEqual(data["pull_requests"], [{
            "number": 63,
            "type": "perf",
            "breaking": False,
            "issue": 24,
            "title": "cache compiled regexes",
            "url": "https://github.com/example-org/example-repo/pull/63",
        }])


if __name__ == "__main__":
    unittest.main()
