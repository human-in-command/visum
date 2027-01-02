#!/usr/bin/env python3
"""Static generator of the Visum page: one template, one text file per language.

  python3 tools/site/build.py               # every language; stops on a missing text
  python3 tools/site/build.py --available   # only the languages whose text file exists
  python3 tools/site/build.py --check       # write nothing; fail when site/ is out of date
"""
from __future__ import annotations

import argparse
import html
import json
import pathlib
import re
import sys
from dataclasses import dataclass

ORIGIN = "https://human-in-command.github.io/"
PAGE = f"{ORIGIN}visum/"
DOCS = "https://github.com/human-in-command/visum/blob/main/docs/"


@dataclass(frozen=True)
class Language:
    code: str
    native: str
    short: str
    fonts: str = ""

    @property
    def folder(self) -> str:
        return "" if self.code == "en" else f"{self.code}/"


LANGUAGES = (
    Language("en", "English", "EN"),
    Language("fr", "Français", "FR"),
    Language("zh-Hans", "简体中文", "简中", "cjk"),
    Language("zh-Hant", "繁體中文", "繁中", "cjk"),
    Language("es", "Español", "ES"),
    Language("pt-BR", "Português (Brasil)", "PT"),
    Language("de", "Deutsch", "DE"),
    Language("ja", "日本語", "JA", "cjk"),
    Language("ko", "한국어", "KO", "cjk"),
    Language("ru", "Русский", "RU", "latcyr"),
    Language("uk", "Українська", "UK", "latcyr"),
    Language("tr", "Türkçe", "TR", "latcyr"),
)

# The guides exist in English and in French: the other languages link to the English ones.
GUIDES = {
    "en": {
        "INSTALL": "guides/INSTALL.md", "GMAIL": "guides/GMAIL_CONNECTOR.md", "IMAP": "guides/IMAP_CONNECTOR.md",
        "JMAP": "guides/JMAP_CONNECTOR.md", "CALDAV": "guides/CALDAV_CONNECTOR.md",
        "SLACK": "guides/SLACK_CONNECTOR.md", "MATTERMOST": "guides/MATTERMOST_CONNECTOR.md",
        "BLUESKY": "guides/BLUESKY_CONNECTOR.md", "LARK": "guides/LARK_CONNECTOR.md",
        "SMS": "guides/SMS_CONNECTOR.md", "WHATSAPP": "guides/WHATSAPP_CONNECTOR.md", "GMESSAGES": "guides/GMESSAGES_CONNECTOR.md",
        "MCP": "guides/INSTALL.md#connect-an-mcp-client-optional",
        "CONNECTOR": "guides/WRITE_A_CONNECTOR.md", "REFERENCE": "reference/REFERENCE.md", "LIMITS": "reference/LIMITATIONS.md",
    },
    "fr": {
        "INSTALL": "fr/INSTALLER.md", "GMAIL": "fr/CONNECTEUR_GMAIL.md", "IMAP": "fr/CONNECTEUR_IMAP.md",
        "JMAP": "fr/CONNECTEUR_JMAP.md", "CALDAV": "fr/CONNECTEUR_CALDAV.md",
        "SLACK": "fr/CONNECTEUR_SLACK.md", "MATTERMOST": "fr/CONNECTEUR_MATTERMOST.md",
        "BLUESKY": "fr/CONNECTEUR_BLUESKY.md", "LARK": "fr/CONNECTEUR_LARK.md",
        "SMS": "fr/CONNECTEUR_SMS.md", "WHATSAPP": "fr/CONNECTEUR_WHATSAPP.md", "GMESSAGES": "fr/CONNECTEUR_GMESSAGES.md",
        "MCP": "fr/INSTALLER.md#brancher-un-client-mcp-facultatif",
        "CONNECTOR": "fr/ECRIRE_UN_CONNECTEUR.md", "REFERENCE": "fr/REFERENCE.fr.md", "LIMITS": "fr/LIMITES.md",
    },
}

# Texts hold no HTML: a token stands for the markup it becomes.
TOKENS = {
    "{b}": "<b>", "{/b}": "</b>",
    "{br}": "<br>",
    "{code}": "<code>visum --json</code>",
    "{em}": "<em>", "{/em}": "</em>",
    "{i}": '<i lang="la">', "{/i}": "</i>",
    "{link}": '<a href="https://github.com/human-in-command/visum/releases/latest">', "{/link}": "</a>",
    "{mcp}": "<code>visum mcp</code>",
    "{s}": '<s class="cut" data-at="10.7">', "{/s}": "</s>",
    "{skill}": '<a href="https://github.com/human-in-command/visum/blob/main/skills/visum/SKILL.md">', "{/skill}": "</a>",
    "{strong}": "<strong>", "{/strong}": "</strong>",
}
GUIDE_TOKENS = {
    "{imap}": ("IMAP", "IMAP"),
    "{jmap}": ("JMAP", "JMAP"),
    "{caldav}": ("CALDAV", "CalDAV"),
    "{slack}": ("SLACK", "Slack"),
    "{mattermost}": ("MATTERMOST", "Mattermost"),
    "{bluesky}": ("BLUESKY", "Bluesky"),
    "{lark}": ("LARK", "Lark"),
    "{sms}": ("SMS", "SMS"),
    "{whatsapp}": ("WHATSAPP", "WhatsApp"),
    "{gmessages}": ("GMESSAGES", "Google&nbsp;Messages"),
}
TOKEN = re.compile(r"\{/?\w+\}")
TITLE = re.compile(r"<(h[1-3])\b.*?</\1>", re.S)
# Chinese titles keep their words whole (fonts-cjk.css): besides the punctuation, this is where they may break.
TITLE_BREAK_BEFORE = {
    "zh-Hans": re.compile("(?<=.)(?=你的智能体|像你|一个联系人|地放开|留在|和语气)"),
    "zh-Hant": re.compile("(?<=.)(?=你的代理|像你|一位聯絡人|留在|和語氣)"),
}
SLOT = re.compile(r"\{\{(json:)?([\w.]+)\}\}")
# French puts a no-break space inside its quotes and before its double punctuation.
FRENCH_SPACE = re.compile(r"(?<=«) | (?=[?;:!»%])")

LANG_REDIRECT = """
try {
  const DIRS = %(dirs)s, codes = Object.keys(DIRS), store = localStorage;
  const known = (s) => codes.find((c) => c.toLowerCase() === (s || '').toLowerCase());
  const match = (raw) => {
    const t = (raw || '').toLowerCase().replace(/_/g, '-');
    if (/^zh\\b/.test(t)) return known(/-(hant|tw|hk|mo)\\b/.test(t) ? 'zh-Hant' : 'zh-Hans');
    if (/^pt\\b/.test(t)) return known('pt-BR');
    return known(t) || known(t.split('-')[0]);
  };
  const query = new URLSearchParams(location.search), asked = known(query.get('lang'));
  let code = asked || known(store.getItem('visum.site.lang'));
  if (asked) store.setItem('visum.site.lang', asked);
  else if (!code && !store.getItem('visum.site.lang.seen')) code = (navigator.languages || [navigator.language]).map(match).find(Boolean);
  store.setItem('visum.site.lang.seen', '1');
  if (code && code !== 'en') { query.delete('lang'); location.replace(DIRS[code] + (query.size ? '?' + query : '') + location.hash); }
} catch (e) { /* storage may be blocked */ }"""


class BuildError(Exception):
    pass


def flatten(node: dict[str, object], prefix: str = "") -> dict[str, str]:
    flat: dict[str, str] = {}
    for name, value in node.items():
        if isinstance(value, dict):
            flat.update(flatten(value, f"{prefix}{name}."))
        elif isinstance(value, str):
            flat[prefix + name] = value
        else:
            raise BuildError(f"'{prefix}{name}' must be a string")
    return flat


def with_french_spaces(code: str, texts: dict[str, str]) -> dict[str, str]:
    return {key: FRENCH_SPACE.sub("\u00a0", text) for key, text in texts.items()} if code == "fr" else texts


def load_texts(folder: pathlib.Path, code: str) -> dict[str, str]:
    path = folder / f"{code}.json"
    if not path.is_file():
        raise BuildError(f"missing translation file: {path.name}")
    try:
        return with_french_spaces(code, flatten(json.loads(path.read_text(encoding="utf-8"))))
    except json.JSONDecodeError as error:
        raise BuildError(f"{path.name}: invalid JSON: {error}") from error


def check_texts(code: str, texts: dict[str, str], reference: dict[str, str]) -> None:
    for label, keys in (("missing", reference.keys() - texts.keys()), ("unknown", texts.keys() - reference.keys())):
        if keys:
            raise BuildError(f"{code}.json: {label} key(s): {', '.join(sorted(keys))}")
    for key, value in texts.items():
        if not value.strip():
            raise BuildError(f"{code}.json: empty text for '{key}'")
        if "!" in value or "！" in value:
            raise BuildError(f"{code}.json: exclamation mark in '{key}'")
        if sorted(TOKEN.findall(value)) != sorted(TOKEN.findall(reference[key])):
            raise BuildError(f"{code}.json: tokens of '{key}' differ from en.json")


def guide(language: Language, name: str) -> str:
    return DOCS + GUIDES.get(language.code, GUIDES["en"])[name]


def markup(text: str, language: Language) -> str:
    def expand(token: re.Match[str]) -> str:
        if token[0] == "{installUrl}":
            return guide(language, "INSTALL")
        if token[0] in GUIDE_TOKENS:
            name, label = GUIDE_TOKENS[token[0]]
            return f'<a href="{guide(language, name)}">{label}</a>'
        return TOKENS[token[0]]

    return TOKEN.sub(expand, html.escape(text, quote=False).replace('"', "&quot;"))


def page_url(language: Language) -> str:
    return PAGE + language.folder


def share_file(language: Language) -> str:
    return "share.png" if language.code == "en" else f"share-{language.code}.png"


def render(template: str, language: Language, texts: dict[str, str], languages: list[Language]) -> str:
    base = "../" if language.folder else ""
    alternates = [(other.code, page_url(other)) for other in languages] + [("x-default", PAGE)]
    menu = [
        f'      <li><a href="{(base + other.folder) or "./"}" hreflang="{other.code}" lang="{other.code}"'
        f'{" aria-current=" + chr(34) + "page" + chr(34) if other is language else ""}>{other.native}</a></li>'
        for other in languages
    ]
    redirect = "" if language.folder else LANG_REDIRECT % {"dirs": json.dumps({x.code: x.folder for x in languages})}
    font = "assets/fonts/NotoSerif-LatCyr.woff2" if language.fonts == "latcyr" else "assets/fonts/Newsreader.woff2"
    slots = {
        "LANG": language.code,
        "LANG_SHORT": language.short,
        "GAP": "" if language.code in ("zh-Hans", "zh-Hant", "ja") else " ",
        "BASE": base,
        "PAGE_URL": page_url(language),
        "SHARE_URL": f"{PAGE}assets/{share_file(language)}",
        "HREFLANG_LINKS": "\n".join(f'<link rel="alternate" hreflang="{code}" href="{url}">' for code, url in alternates),
        "LANG_REDIRECT": redirect,
        "FONT_PRELOAD": f'<link rel="preload" href="{base}{font}" as="font" type="font/woff2" crossorigin>',
        "FONT_STYLES": f'\n<link rel="stylesheet" href="{base}assets/fonts/fonts-{language.fonts}.css">' if language.fonts else "",
        "LANG_MENU": "\n".join(menu),
        "ODEA_URL": f"{ORIGIN}odea/{language.folder}",
        **{f"DOC_{name}": guide(language, name) for name in GUIDES["en"]},
    }

    titles = {name for title in TITLE.finditer(template) for _, name in SLOT.findall(title[0])}
    title_break = TITLE_BREAK_BEFORE.get(language.code)

    def fill(slot: re.Match[str]) -> str:
        as_json, name = slot.groups()
        if name in slots:
            return slots[name]
        if name not in texts:
            raise BuildError(f"template.html: unknown slot '{name}'")
        if as_json:
            return json.dumps(texts[name], ensure_ascii=False)[1:-1].replace("</", "<\\/")
        text = markup(texts[name], language)
        return title_break.sub("<wbr>", text) if title_break and name in titles else text

    return SLOT.sub(fill, template)


def sitemap(languages: list[Language]) -> str:
    alternates = "".join(
        f'    <xhtml:link rel="alternate" hreflang="{code}" href="{url}"/>\n'
        for code, url in [(x.code, page_url(x)) for x in languages] + [("x-default", PAGE)]
    )
    urls = "".join(f"  <url>\n    <loc>{page_url(x)}</loc>\n{alternates}  </url>\n" for x in languages)
    return (
        '<?xml version="1.0" encoding="UTF-8"?>\n'
        '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">\n'
        f"{urls}</urlset>\n"
    )


def generate(source: pathlib.Path, available: bool = False) -> dict[str, str]:
    """Return every generated file, by its path inside site/. Nothing is written when a text is wrong."""
    folder = source / "texts"
    reference = load_texts(folder, "en")
    languages = [x for x in LANGUAGES if not available or (folder / f"{x.code}.json").is_file()]
    template = (source / "template.html").read_text(encoding="utf-8")
    files: dict[str, str] = {}
    used = {name for _, name in SLOT.findall(template)}
    if unused := reference.keys() - used:
        raise BuildError(f"en.json: text(s) absent from template.html: {', '.join(sorted(unused))}")
    for language in languages:
        texts = load_texts(folder, language.code)
        check_texts(language.code, texts, reference)
        files[f"{language.folder}index.html"] = render(template, language, texts, languages)
    files["sitemap.xml"] = sitemap(languages)
    return files


def main(argv: list[str] | None = None) -> int:
    source = pathlib.Path(__file__).resolve().parent
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--available", action="store_true", help="build only the languages whose text file exists")
    parser.add_argument("--check", action="store_true", help="fail when site/ differs from the sources")
    options = parser.parse_args(argv)
    site = source.parents[1] / "site"
    try:
        files = generate(source, options.available)
    except BuildError as error:
        print(f"build error: {error}", file=sys.stderr)
        return 1
    if options.check:
        stale = [name for name, text in files.items() if not (site / name).is_file() or (site / name).read_text(encoding="utf-8") != text]
        print(f"out of date: {', '.join(stale)}" if stale else "site/ is up to date")
        return 1 if stale else 0
    for name, text in files.items():
        (site / name).parent.mkdir(parents=True, exist_ok=True)
        (site / name).write_text(text, encoding="utf-8")
    print(f"{len(files)} files written")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
