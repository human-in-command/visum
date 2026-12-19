"""Repository root layout guard (issue #391): closed root allowlist and internal Markdown links.

Mirror of `TestRepositoryRootLayout` and `TestInternalMarkdownLinks` in
`internal/architecture_test.go` (run by Go CI), so Fast CI blocks a stray root entry or a dead
relative link immediately too. Pure: files only, no database, no network.
"""
import re
import unittest
from pathlib import Path
from urllib.parse import unquote

RACINE = Path(__file__).resolve().parent.parent

# Only what toolchains or GitHub discover automatically, plus the temporary Python-era entries kept
# until the migration ends. Anything else at the root must move under docs/guides/, docs/reference/,
# AGENT_GUIDES/, deploy/, tools/, tests/ or .github/.
ALLOWED_ROOT_FILES = {
    ".dockerignore", ".gitignore", ".golangci.yml",
    "AGENTS.md", "CHANGELOG.md", "CLAUDE.md", "Dockerfile",
    "LICENSE", "NOTICE", "README.md",
    "embed.go", "go.mod", "go.sum", "pyproject.toml",
}
ALLOWED_ROOT_DIRS = {
    ".githooks", ".github",
    "assistant", "bin", "bridges", "cmd", "deploy",
    "docs", "internal", "site", "skills", "tests",
    "tools", "visum",
    "AGENT_GUIDES",
}
# Local, gitignored artifacts that never get published (a worktree root holds .git as a file).
IGNORED_ROOT_ENTRIES = {
    ".git", ".worktrees", ".claude", ".playwright-mcp",
    ".venv", "venv", "__pycache__", ".mcp.json",
    "AGENT.local.md", "CLAUDE.local.md",
    "build", "dist", "pieces", "visum-demo", ".DS_Store",
}
# Pre-#391 root names, spelled out so a regression names the move that was undone.
LEGACY_ROOT_NAMES = {"guides", "plateforme", "recherche-requirements.txt", "systemd"}
REQUIRED_ROOT_FILES = ("AGENTS.md", "CLAUDE.md", "README.md")
ROOT_HINT = "move it under docs/guides/, docs/reference/, AGENT_GUIDES/, deploy/, tools/, tests/ or .github/"

LINK_RE = re.compile(r"\]\(([^)]+)\)")
EXTERNAL_PREFIXES = ("http://", "https://", "mailto:", "tel:", "data:", "//", "#")


def strip_inline_code(line):
    """Drop backtick-delimited spans: a bracketed target inside backticks is an example, not a link."""
    kept = []
    i = 0
    while i < len(line):
        if line[i] != "`":
            kept.append(line[i])
            i += 1
            continue
        run = 1
        while i + run < len(line) and line[i + run] == "`":
            run += 1
        end = -1
        j = i + run
        while j < len(line):
            if line[j] != "`":
                j += 1
                continue
            closing = 1
            while j + closing < len(line) and line[j + closing] == "`":
                closing += 1
            if closing == run:
                end = j + closing
                break
            j += closing
        if end < 0:
            break
        i = end
    return "".join(kept)


def link_path(raw):
    """File path of one raw link target, or None for external, anchor-only or empty targets."""
    target = raw.strip()
    if target.startswith("<") and ">" in target:
        target = target[1:target.index(">")]
    elif target.split():
        target = target.split()[0]
    if not target or target.lower().startswith(EXTERNAL_PREFIXES):
        return None
    target = re.split(r"[#?]", target, maxsplit=1)[0]
    return unquote(target) if target else None


def markdown_files():
    files = [RACINE / name for name in REQUIRED_ROOT_FILES]
    for directory in (".github", "docs"):
        files += sorted((RACINE / directory).rglob("*.md"))
    return files


def dead_links():
    """(checked count, dead links as 'path:line: target') over the guarded Markdown pages."""
    checked = 0
    dead = []
    for path in markdown_files():
        rel = path.relative_to(RACINE).as_posix()
        if not path.is_file():
            dead.append("%s: required Markdown page is missing" % rel)
            continue
        fence = ""
        for number, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            trimmed = line.strip()
            if fence:
                if trimmed.startswith(fence):
                    fence = ""
                continue
            if trimmed.startswith("```") or trimmed.startswith("~~~"):
                fence = trimmed[:3]
                continue
            for match in LINK_RE.finditer(strip_inline_code(line)):
                target = link_path(match.group(1))
                if target is None:
                    continue
                checked += 1
                if not (path.parent / target).exists():
                    dead.append("%s:%d: link %r does not resolve to an existing file" % (rel, number, match.group(1)))
    return checked, dead


class TestRepoLayout(unittest.TestCase):
    def test_root_allowlist(self):
        problems = []
        checked = 0
        for entry in sorted(RACINE.iterdir(), key=lambda p: p.name):
            if entry.name in IGNORED_ROOT_ENTRIES:
                continue
            checked += 1
            if entry.name in LEGACY_ROOT_NAMES:
                problems.append("root entry %r: legacy root name removed by the #391 cleanup: %s" % (entry.name, ROOT_HINT))
            elif entry.is_dir():
                if entry.name not in ALLOWED_ROOT_DIRS:
                    problems.append("root directory %r is not in the closed allowlist: %s" % (entry.name, ROOT_HINT))
            elif entry.name not in ALLOWED_ROOT_FILES:
                problems.append("root file %r is not in the closed allowlist: %s" % (entry.name, ROOT_HINT))
        self.assertGreater(checked, 0, "no root entry checked: the guard would pass blind")
        for name in REQUIRED_ROOT_FILES:
            if not (RACINE / name).is_file():
                problems.append("required root file %s is missing" % name)
        self.assertEqual(problems, [], "\n" + "\n".join(problems))

    def test_markdown_links_resolve(self):
        checked, dead = dead_links()
        self.assertGreater(checked, 0, "no internal Markdown link checked: the guard would pass blind")
        self.assertEqual(dead, [], "\n" + "\n".join(dead))

    def test_guard_is_not_blind(self):
        self.assertTrue(ALLOWED_ROOT_FILES and ALLOWED_ROOT_DIRS)
        self.assertGreater(len(markdown_files()), 10)
        checked, _ = dead_links()
        self.assertGreater(checked, 100)


if __name__ == "__main__":
    unittest.main()
