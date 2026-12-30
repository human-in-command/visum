"""Check the relative links of the repository's Markdown files (offline, no git)."""

import os
import re
import unittest
from pathlib import Path
from urllib.parse import unquote

ROOT = Path(__file__).resolve().parent.parent

# Directories that hold no repository documentation (dependencies, local state).
IGNORED_DIRS = {
    ".git", ".worktrees", "worktrees", "node_modules", "vendor",
    ".venv", "venv", "dist", "build", "__pycache__",
}

FENCE = re.compile(r"^[ \t>]*(`{3,}|~{3,})(.*)$")
# A backtick run closed by a run of the same length, within one paragraph.
CODE_SPAN = re.compile(r"(?<!`)(`+)(?!`)((?:(?!\n[ \t]*\n).)+?)(?<!`)\1(?!`)", re.DOTALL)
# Anchored on "](" so that both halves of [![image](src)](target) are found.
LINK = re.compile(
    r"\]\(\s*(<[^<>\n]*>|(?:[^()\s]|\([^()\s]*\))*)"
    r"(?:\s+(?:\"[^\"\n]*\"|'[^'\n]*'))?\s*\)"
)
SCHEME = re.compile(r"^(?:https?|mailto):", re.IGNORECASE)
BANNER = re.compile(
    r"^>.*\[(Version française|English version)\]\(([^)\s]+)\)", re.MULTILINE
)


def markdown_files(root=ROOT):
    found = []
    for directory, subdirs, names in os.walk(root):
        subdirs[:] = [name for name in subdirs if name not in IGNORED_DIRS]
        # *.local.md is ignored by Git: private notes of one machine.
        found += [
            Path(directory, name) for name in names
            if name.endswith(".md") and not name.endswith(".local.md")
        ]
    return sorted(found)


def strip_code(text):
    """Remove fenced blocks and inline code spans, keeping the line numbers."""
    lines = []
    fence = None
    for line in text.split("\n"):
        match = FENCE.match(line)
        if fence:
            if (match and match[1][0] == fence[0] and len(match[1]) >= len(fence)
                    and not match[2].strip()):
                fence = None
            lines.append("")
        elif match and not (match[1][0] == "`" and "`" in match[2]):
            fence = match[1]
            lines.append("")
        else:
            lines.append(line)
    return CODE_SPAN.sub(lambda m: "\n" * m[0].count("\n"), "\n".join(lines))


def relative_links(text):
    """Yield (line number, target) for every relative link or image."""
    text = strip_code(text)
    for match in LINK.finditer(text):
        target = match[1].strip("<>").strip()
        if not target or target.startswith("#") or SCHEME.match(target):
            continue
        yield text.count("\n", 0, match.start()) + 1, target


def resolve(source, target):
    return (source.parent / unquote(target.split("#", 1)[0])).resolve()


def banner(path):
    """Return (label, resolved target) of the language banner, or None."""
    head = "\n".join(path.read_text(encoding="utf-8-sig").split("\n")[:5])
    match = BANNER.search(head)
    return (match[1], resolve(path, match[2])) if match else None


class ExtractionTest(unittest.TestCase):
    def test_only_relative_links_outside_code_are_kept(self):
        text = "\n".join([
            "[a](a.md) ![b](img/b.png) [![c](c.png)](c.md#part)",
            "[web](https://example.org) [mail](mailto:a@example.org) [top](#top) [none]()",
            "`[span](no.md)` and ``a ` [span](no.md)``",
            "````text",
            "```",
            "[fenced](no.md)",
            "````",
            "  ~~~",
            "[fenced](no.md)",
            "  ~~~",
            '[d](<d e.md> "title")',
        ])
        self.assertEqual(
            list(relative_links(text)),
            [(1, "a.md"), (1, "img/b.png"), (1, "c.png"), (1, "c.md#part"), (11, "d e.md")],
        )


class DocsLinksTest(unittest.TestCase):
    def test_relative_links_resolve_inside_the_repository(self):
        files = markdown_files()
        self.assertIn(ROOT / "README.md", files)
        broken = []
        checked = 0
        for source in files:
            for line, target in relative_links(source.read_text(encoding="utf-8-sig")):
                checked += 1
                path = resolve(source, target)
                if not path.is_relative_to(ROOT):
                    reason = "leaves the repository"
                elif not path.exists():
                    reason = "does not exist"
                else:
                    continue
                name = source.relative_to(ROOT).as_posix()
                broken.append(f"{name}:{line}: {target} {reason}")
        self.assertGreater(checked, 0, "no relative link found")
        self.assertEqual(broken, [], "\n" + "\n".join(broken))

    def test_language_banners_point_back_to_each_other(self):
        docs = ROOT / "docs"
        french = sorted((docs / "fr").glob("*.md"))
        english = sorted((docs / "guides").glob("*.md")) + sorted((docs / "reference").glob("*.md"))
        self.assertTrue(french and english)
        errors = []
        for path in french + english:
            name = path.relative_to(ROOT).as_posix()
            is_french = path in french
            found = banner(path)
            if found is None:
                # An English page may have no translation; a French one needs its banner.
                if is_french and path.name != "README.fr.md":
                    errors.append(f"{name}: no language banner")
                continue
            label, other = found
            expected = "English version" if is_french else "Version française"
            back = banner(other) if other.is_file() else None
            if label != expected:
                errors.append(f"{name}: banner should read {expected!r}")
            elif back is None or back[0] == label or back[1] != path.resolve():
                errors.append(f"{name}: the other language does not link back")
        self.assertEqual(errors, [], "\n" + "\n".join(errors))


if __name__ == "__main__":
    unittest.main()
