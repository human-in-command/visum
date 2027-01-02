#!/usr/bin/env python3
"""Draw the pictures made from the generated pages, one of each per language. Run it after build.py.

  python3 tools/site/pictures.py             # every language
  python3 tools/site/pictures.py fr ja       # only these ones

assets/share*.png is what a link to the page shows; assets/diagram-*.webp is the architecture, for the
Human in Command home page; docs/assets/visum-architecture*.png is the same one, for the two README files. Needs Chromium (CHROMIUM=/path/to/chrome if it is not found) and ImageMagick.
The pictures are committed: neither the build nor the tests draw them.
"""
from __future__ import annotations

import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass

from build import GUIDES, LANGUAGES, Language, share_file

WORKERS = 3
# Chromium waits for an image to load before the shot, but not for its decode().
WAIT = ("image.decode()", "new Promise(done => { image.onload = done; if (image.complete) done(); })")


@dataclass(frozen=True)
class Picture:
    name: str
    subject: str
    width: int
    height: int
    scale: int
    style: str
    encoding: tuple[str, ...]
    file: Callable[[Language], str]
    languages: tuple[Language, ...] = LANGUAGES


ARCHITECTURE = """
.arch{position:fixed;inset:0;max-width:none;margin:0;border:0;border-radius:0;display:grid;align-items:center}
"""
# The home page gives its picture a fixed shape: less air keeps every line inside, in every language.
TIGHT = ".map{align-self:start;padding-bottom:0}.m-agent{padding-bottom:36px}.m-run{margin-top:20px}.m-box{padding:28px 30px 44px calc(var(--x) - 5cqw - var(--n)/2)}.m-send{padding-top:24px}"


def readme_file(language: Language) -> str:
    return f"../../docs/assets/visum-architecture{'' if language.code == 'en' else '-' + language.code}.png"


PICTURES = (
    Picture("share", ".hero", 1200, 630, 1, """
.say,.bar{display:none}
.hero{height:630px}.hero h1{padding:50px 0 0;font-size:min(47px,calc(1080px/var(--hh,24)))}
.scene{height:520px;padding:0}.rings{--r:250px;padding-top:42px}
.rings li{grid-template:"ring" auto "cap" auto/1fr}.rings h2{padding:56px 0 0;font-size:22px;white-space:nowrap}.rings h2 b{font-size:40px}
:root:is(:lang(zh),:lang(ja),:lang(ko),:lang(uk),:lang(tr)) .rings h2 b{font-size:36px}:root:lang(ru) .rings h2 b{font-size:33px}
""", ("-colors", "256", "-define", "png:format=png8"), share_file),
    Picture("diagram", ".arch", 960, 620, 2, ARCHITECTURE + TIGHT, ("-quality", "86"), lambda language: f"diagram-{language.code}.webp"),
    Picture("readme", ".arch", 1120, 720, 2, ARCHITECTURE, ("-colors", "256", "-define", "png:format=png8"), readme_file,
            tuple(language for language in LANGUAGES if language.code in GUIDES)),
)


def browser() -> str:
    names = (os.environ.get("CHROMIUM"), "chromium", "chromium-browser", "google-chrome")
    found = next((path for name in names if name and (path := shutil.which(name))), None)
    if not found:
        raise SystemExit("Chromium not found: set CHROMIUM to its path")
    return found


def only(picture: Picture) -> str:
    kept = picture.subject
    return f"<style>html{{overflow:hidden}}body :not(:has({kept}),{kept},{kept} *,svg,svg *){{display:none}}{picture.style}</style>"


def draw(chromium: str, site: pathlib.Path, work: pathlib.Path, language: Language, picture: Picture) -> str:
    page = work / "site" / language.folder / f"{picture.name}.html"
    source = (site / language.folder / "index.html").read_text(encoding="utf-8")
    page.write_text(source.replace("location.replace(", "void (").replace("</head>", f"{only(picture)}</head>"), encoding="utf-8")
    shot, target = work / f"{picture.name}-{language.code}.png", site / "assets" / picture.file(language)
    subprocess.run([
        chromium, "--headless", "--no-sandbox", "--disable-gpu", "--hide-scrollbars", "--force-prefers-reduced-motion", "--lang=en",
        f"--user-data-dir={work / picture.name}-{language.code}", f"--window-size={picture.width},{picture.height}",
        f"--force-device-scale-factor={picture.scale}", "--virtual-time-budget=5000", f"--screenshot={shot}", page.as_uri(),
    ], check=True, capture_output=True, timeout=60)
    subprocess.run(["convert", str(shot), "-strip", *picture.encoding, str(target)], check=True)
    return target.name


def main(codes: list[str]) -> int:
    site = pathlib.Path(__file__).resolve().parents[2] / "site"
    chosen = [(language, picture) for language in LANGUAGES if not codes or language.code in codes for picture in PICTURES if language in picture.languages]
    chromium = browser()
    with tempfile.TemporaryDirectory(prefix="visum-pictures-") as folder:
        work = pathlib.Path(folder)
        shutil.copytree(site, work / "site")
        script = work / "site" / "site.js"
        code = script.read_text(encoding="utf-8")
        if WAIT[0] not in code:
            raise SystemExit("site.js no longer waits for image.decode(): update WAIT")
        script.write_text(code.replace(*WAIT), encoding="utf-8")
        with ThreadPoolExecutor(WORKERS) as pool:
            for name in pool.map(lambda item: draw(chromium, site, work, *item), chosen):
                print(name)
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
