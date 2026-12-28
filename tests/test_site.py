"""The site (site/) is generated from tools/site: complete in every language, and up to date.

Pure: standard library only, no network, no browser.
"""
import html
import importlib.util
import json
import re
import shutil
import struct
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SOURCE = ROOT / "tools" / "site"
SITE = ROOT / "site"
FONT_MAX_BYTES = 1024 * 1024
_spec = importlib.util.spec_from_file_location("site_build", SOURCE / "build.py")
build = importlib.util.module_from_spec(_spec)
sys.modules["site_build"] = build
_spec.loader.exec_module(build)


class TestSources(unittest.TestCase):
    def setUp(self):
        self.source = Path(tempfile.mkdtemp(prefix="visum-site-"))
        self.addCleanup(shutil.rmtree, self.source)
        shutil.copy(SOURCE / "template.html", self.source)
        shutil.copytree(SOURCE / "texts", self.source / "texts")

    def change(self, code, section, key, value):
        path = self.source / "texts" / f"{code}.json"
        texts = json.loads(path.read_text(encoding="utf-8"))
        if value is None:
            del texts[section][key]
        else:
            texts[section][key] = value
        path.write_text(json.dumps(texts), encoding="utf-8")

    def assert_refused(self, message):
        with self.assertRaisesRegex(build.BuildError, message):
            build.generate(self.source)

    def test_missing_language_is_refused(self):
        (self.source / "texts" / "tr.json").unlink()
        self.assert_refused("tr.json")

    def test_incomplete_texts_are_refused(self):
        for key, value, message in (("h1", None, "missing"), ("extra", "x", "unknown"), ("h1", "  ", "empty"), ("h1", "x！", "exclamation")):
            with self.subTest(message):
                self.change("fr", "hero", key, value)
                self.assert_refused(message)
                shutil.copy(SOURCE / "texts" / "fr.json", self.source / "texts")

    def test_lost_token_is_refused(self):
        self.change("de", "architecture", "lead", "visum --json")
        self.assert_refused("tokens")

    def test_text_is_escaped_in_html_and_in_json(self):
        self.change("fr", "meta", "description", 'a "b" <i> & </script>')
        page = build.generate(self.source)["fr/index.html"]
        self.assertIn('content="a &quot;b&quot; &lt;i&gt; &amp; &lt;/script&gt;"', page)
        data = re.search(r'ld\+json">(.*?)</script>', page, re.S)
        self.assertEqual(json.loads(data[1])["description"], 'a "b" <i> & </script>')


class TestPages(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.files = build.generate(SOURCE)

    def test_site_matches_the_sources(self):
        for name, text in self.files.items():
            with self.subTest(name):
                self.assertTrue((SITE / name).read_text(encoding="utf-8") == text, f"{name} is out of date: run tools/site/build.py")

    def test_every_page_points_to_its_language_and_to_the_others(self):
        for language in build.LANGUAGES:
            page = self.files[f"{language.folder}index.html"]
            with self.subTest(language.code):
                self.assertIn(f'<html lang="{language.code}">', page)
                self.assertIn(f'<link rel="canonical" href="{build.page_url(language)}">', page)
                self.assertEqual(page.count('rel="alternate"'), len(build.LANGUAGES) + 1)
                self.assertEqual(re.findall(r'hreflang="([\w-]+)" lang="[\w-]+" aria-current="page"', page), [language.code])
                self.assertEqual(set(re.findall(rf'href="{build.ORIGIN}odea/([^"]*)"', page)), {language.folder})
                self.assertEqual("/docs/fr/" in page, language.code == "fr")
                self.assertNotIn("{", re.sub(r"<(script|style)\b.*?</\1>", "", page, flags=re.S))

    def test_french_punctuation_never_starts_a_line(self):
        page = self.files["fr/index.html"]
        text = html.unescape(re.sub(r"<[^>]+>", "\n", re.sub(r"<(script|style)\b.*?</\1>", "", page, flags=re.S)))
        self.assertEqual(re.findall(r".{0,20}(?:« | [?;:!»%]).{0,10}", text), [])

    def test_chinese_titles_only_break_between_words(self):
        page = self.files["zh-Hans/index.html"]
        self.assertIn("一个联系人<wbr>一个联系人<wbr>地放开", page)
        self.assertNotIn("<wbr>", re.sub(r"<(h[1-3])\b.*?</\1>", "", page, flags=re.S))
        self.assertNotIn("<wbr>", self.files["index.html"])

    def test_linked_files_and_guides_exist(self):
        for name, page in self.files.items():
            for link in re.findall(r'(?:src|href|data-ring)="((?:\.\./)?(?:assets/|[\w-]+\.(?:css|js))[^"]*)"', page):
                self.assertTrue((SITE / link.removeprefix("../")).is_file(), f"{name}: {link}")
            for guide in re.findall(r'href="https://github\.com/human-in-command/visum/blob/main/([^"#]+)"', page):
                self.assertTrue((ROOT / guide).is_file(), f"{name}: {guide}")

    def test_every_language_has_its_pictures(self):
        for language in build.LANGUAGES:
            share = SITE / "assets" / build.share_file(language)
            page = self.files[f"{language.folder}index.html"]
            with self.subTest(language.code):
                self.assertEqual(page.count(f'"{build.PAGE}assets/{share.name}"'), 3)
                self.assertEqual(struct.unpack(">II", share.read_bytes()[16:24]), (1200, 630))
                self.assertTrue((SITE / "assets" / f"diagram-{language.code}.webp").is_file())

    def test_fonts_stay_under_the_asset_limit(self):
        for font in SITE.glob("assets/fonts/*.woff2"):
            self.assertLess(font.stat().st_size, FONT_MAX_BYTES, font.name)


if __name__ == "__main__":
    unittest.main()
