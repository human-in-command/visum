"""Draft content check (visum#110): pure standard-library defect detection (no DB, no I/O, no clock).

Catches defects no human would write before a draft leaves through Visum:
- Blocking findings (`blocking=True`):
  - `literal_escape`: literal escape sequences (`\\n`, `\\r`, `\\t`, `\\"`, `\\'`, `\\uXXXX`) outside code/paths;
  - `unfilled_placeholder`: unfilled template variables (`{name}`, `{{var}}`, `<NAME>`, `[TO COMPLETE]`,
    `[À COMPLÉTER]`, standalone `TODO`/`TBD`/`FIXME`).
- Non-blocking warnings (`blocking=False`):
  - `unrendered_markup`: markup the target channel does not render (table driven by `assistant/noyau/texte.py`);
  - `truncated_text`: text that looks cut short (ends mid-sentence or has unbalanced quotes/brackets).

Visum's own markers (`[image: NAME]`, `[Bloc assistant]`, signature marks) are never flagged.
"""
import re

from .. import i18n
from . import mail as mailpur, recherche as rch, regles, texte as txtpur

CODE_ECHAPPEMENT = "literal_escape"
CODE_VARIABLE = "unfilled_placeholder"
CODE_BALISAGE = "unrendered_markup"
CODE_TRONQUE = "truncated_text"

CODES_BLOQUANTS = (CODE_ECHAPPEMENT, CODE_VARIABLE)
CODES_ALERTES = (CODE_BALISAGE, CODE_TRONQUE)
CODES = CODES_BLOQUANTS + CODES_ALERTES

CIBLE_TEAMS = "teams"
CIBLE_MAIL_HTML = "mail_html"
CIBLE_TEXTE_BRUT = "plain_text"
CIBLES = (CIBLE_TEAMS, CIBLE_MAIL_HTML, CIBLE_TEXTE_BRUT)

# Pure table of markup kinds NOT rendered by each Visum target (matches `assistant/noyau/texte.py` and connectors):
# - `teams` (`texte_vers_html`): renders **bold**, *italic*, [links](http/mailto), `- ` lists, `#` headings,
#   `| a | b |` tables, `> ` blockquotes, `---` rules; escapes raw HTML and leaves code, __bold__, ~~strike~~ literal.
# - `mail_html` (`markdown_vers_html`, used by `mail reply|forward|create`): renders paragraphs, `- ` lists,
#   **bold**, *italic*, [links](http/mailto); escapes raw HTML and leaves headings, tables, blockquotes, code,
#   __bold__, ~~strike~~ literal.
# - `plain_text` (`envoyer_mail_titulaire`, plain text `contentType: Text`): renders neither HTML nor Markdown.
BALISAGE_NON_RENDU = {
    CIBLE_TEAMS: (
        "html_tag",
        "code_fence",
        "inline_code",
        "underscore_bold",
        "strikethrough",
    ),
    CIBLE_MAIL_HTML: (
        "html_tag",
        "heading",
        "table",
        "blockquote",
        "code_fence",
        "inline_code",
        "underscore_bold",
        "strikethrough",
    ),
    CIBLE_TEXTE_BRUT: (
        "html_tag",
        "bold",
        "italic",
        "link",
        "heading",
        "table",
        "blockquote",
        "code_fence",
        "inline_code",
        "underscore_bold",
        "strikethrough",
    ),
}

_EXTRAIT_RAYON = 22
_EXTRAIT_MAX = 60

# ---- Ignored spans (masked with equal-length whitespace to preserve exact character offsets) ----

_RE_CODE_FENCE = re.compile(r"(?m)^[ \t]*```[^\n]*\n.*?^[ \t]*```[ \t]*$", re.DOTALL)
_RE_INLINE_CODE = re.compile(r"`[^`\n]+`")
_RE_URL = re.compile(r"https?://[^\s<>)\]]+|mailto:[^\s<>)\]]+", re.IGNORECASE)
_RE_ANGLE_ADDR = re.compile(
    r"<(?:https?://[^>\s]+|mailto:[^>\s]+|[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,})>",
    re.IGNORECASE,
)
_RE_WIN_PATH = re.compile(
    r"(?:[A-Za-z]:\\|\\\\[A-Za-z0-9_.-]+\\|%[A-Za-z0-9_]+%\\)[^\s\"'<>|]+"
)
_RE_VISUM_BLOC = re.compile(re.escape(txtpur.MARQUE_BLOC))
_RE_EMOTICONE = re.compile(r"(?<!\w)(?:[:;=]-?[)D(Pp/|\\]|<3)(?!\w)")
_RE_LISTE_PAREN = re.compile(r"(?m)^[ \t]*(?:\d+|[a-zA-Z])\)")
_RE_POUCES = re.compile(r"(?<=\d)\"(?!\w)")

# ---- Blocking patterns ----

# Literal escape sequences written out as two characters (`\n`, `\r`, `\t`, `\"`, `\'`) or `\uXXXX`
_RE_LITERAL_ESCAPE = re.compile(r'\\(?:[nrt"\']|u[0-9a-fA-F]{4})')

# HTML tag names excluded from uppercase `<TAG>` placeholder detection (caught as `unrendered_markup` instead)
_HTML_TAG_NAMES = frozenset((
    "A", "B", "I", "P", "S", "U",
    "BR", "HR", "EM", "LI", "OL", "UL", "TD", "TH", "TR",
    "DIV", "IMG", "PRE", "CODE", "FONT", "HEAD", "HTML", "BODY",
    "SPAN", "STYLE", "TABLE", "TBODY", "THEAD", "TFOOT", "STRONG",
    "SCRIPT", "BLOCKQUOTE", "H1", "H2", "H3", "H4", "H5", "H6",
))

_RE_DOUBLE_BRACE = re.compile(r"\{\{[ \t]*[A-Za-zÀ-ÿ_][\wÀ-ÿ .'-]{0,40}[ \t]*\}\}")  # fr-data
_RE_SINGLE_BRACE = re.compile(r"(?<!\{)\{[A-Za-zÀ-ÿ_][A-Za-zÀ-ÿ0-9_-]{0,30}\}(?!\})")  # fr-data
_RE_BRACE_PHRASE = re.compile(
    # fr-data
    r"(?<!\{)\{(?:"
    r"to[ \t]+(?:complete|be[ \t]+completed|fill|confirm|define)|tbd|tba|todo|fixme|"
    r"insert[ \t]+[^}\n]{1,40}|your[ \t]+[^}\n]{1,40}|"
    r"[àa][ \t]+(?:compl[ée]ter|remplir|d[ée]finir|confirmer|pr[ée]ciser|v[ée]rifier|ajouter)|"
    r"ins[ée]rer[ \t]+[^}\n]{1,40}|votre[ \t]+[^}\n]{1,40}"
    r")\}(?!\})",
    re.IGNORECASE,
)
_RE_ANGLE_UPPER = re.compile(r"<([A-ZÀ-Ý][A-ZÀ-Ý0-9_ -]{1,35})>")  # fr-data
_RE_ANGLE_PHRASE = re.compile(
    # fr-data
    r"<(?:"
    r"to[ \t]+(?:complete|be[ \t]+completed|fill|confirm|define)|tbd|tba|todo|fixme|placeholder|"
    r"insert[ \t]+[^>\n]{1,40}|your[ \t]+[^>\n]{1,40}|"
    r"[àa][ \t]+(?:compl[ée]ter|remplir|d[ée]finir|confirmer|pr[ée]ciser|v[ée]rifier|ajouter)|"
    r"ins[ée]rer[ \t]+[^>\n]{1,40}|votre[ \t]+[^>\n]{1,40}"
    r")>",
    re.IGNORECASE,
)
_RE_BRACKET_PLACEHOLDER = re.compile(
    # fr-data
    r"\[(?:"
    r"to[ \t]+(?:complete|be[ \t]+completed|fill|be[ \t]+defined|define|confirm)|"
    r"tbd|tba|todo|fixme|xxx|placeholder|"
    r"insert(?:[ \t]+[^\]\n]{1,40})?|your[ \t]+[^\]\n]{1,40}|enter[ \t]+[^\]\n]{1,40}|"
    r"name|first[ _]name|last[ _]name|company|link|url|email|date|time|amount|"
    r"[àa][ \t]+(?:compl[ée]ter|remplir|d[ée]finir|confirmer|pr[ée]ciser|v[ée]rifier|ajouter)|"
    r"ins[ée]rer(?:[ \t]+[^\]\n]{1,40})?|votre[ \t]+[^\]\n]{1,40}|"
    r"nom(?:[ \t]+de[ \t]+[^\]\n]{1,30})?|pr[ée]nom|heure|lien|montant|entreprise|soci[ée]t[ée]"
    r")\](?!\()",
    re.IGNORECASE,
)
_RE_STANDALONE_TODO = re.compile(r"\b(?:TODO|TBD|FIXME|XXX)\b")

# ---- Non-blocking markup patterns ----

_MARKUP_REGEXES = {
    "html_tag": re.compile(
        r"</?(?:p|br|b|i|u|s|em|strong|a|div|span|ul|ol|li|h[1-6]|table|tr|td|th|"
        r"thead|tbody|tfoot|blockquote|pre|code|hr|img|font|style|script)\b[^>]*>",
        re.IGNORECASE,
    ),
    "code_fence": re.compile(r"(?m)^[ \t]*```"),
    "inline_code": re.compile(r"`[^`\n]+`"),
    "underscore_bold": re.compile(r"(?<!\w)__(?=\S)[^\n_]+?(?<=\S)__(?!\w)"),
    "strikethrough": re.compile(r"~~(?=\S)[^\n~]+?(?<=\S)~~"),
    "bold": re.compile(r"\*\*(?=\S)[^\n*]+?(?<=\S)\*\*"),
    "italic": re.compile(r"(?<![*\w])\*(?=[^\s*])[^\n*]+?(?<=[^\s*])\*(?![*\w])"),
    "link": re.compile(r"\[([^\]\n]+)\]\((?:https?://|mailto:)[^)\s]+\)", re.IGNORECASE),
    "heading": re.compile(r"(?m)^[ \t]*#{1,6}[ \t]+\S"),
    "table": re.compile(
        r"(?m)^[ \t]*\|.+\|[ \t]*\n[ \t]*\|?[ \t]*:?-{3,}:?[ \t]*(?:\|[ \t]*:?-{3,}:?[ \t]*)+\|?[ \t]*$"
    ),
    "blockquote": re.compile(r"(?m)^[ \t]*>[ \t]+\S"),
}

# ---- Non-blocking truncation patterns ----

_DANGLING_WORDS_EN = frozenset((
    "and", "or", "but", "because", "that", "which", "the", "a", "an",
    "to", "of", "with", "for", "from", "into", "if", "when", "while",
    "whether", "until", "unless",
))
# fr-data
_DANGLING_WORDS_FR = frozenset("""
et ou mais car donc que qui dont
le la les un une des du au aux
de à avec dans sur par chez entre
vers sous sans si quand lorsque puisque parce
""".split())
_DANGLING_WORDS = _DANGLING_WORDS_EN | _DANGLING_WORDS_FR
_RE_TRAILING_ELISION = re.compile(r"(?:^|\s)([A-Za-zÀ-ÿ]{1,4}['’])$")  # fr-data
_RE_TRAILING_WORD = re.compile(r"(?:^|\s)([A-Za-zÀ-ÿ]+)$")  # fr-data
_RE_WORD = re.compile(r"[A-Za-zÀ-ÿ0-9]+")  # fr-data


def cible_de(canal_type, mail_operation=None):
    """Map Visum channel type + mail_operation to a rendering target (`teams`, `mail_html`, `plain_text`). Pure."""
    if canal_type == "conversation_mail":
        return CIBLE_TEXTE_BRUT if mail_operation is False else CIBLE_MAIL_HTML
    return CIBLE_TEAMS


def _masquer_match(match):
    s = match.group(0)
    return "".join("\n" if ch == "\n" else " " for ch in s)


def _masquer(texte, motifs):
    out = texte
    for rx in motifs:
        out = rx.sub(_masquer_match, out)
    return out


def _masquer_marques_visum(texte, marque=None):
    """Mask Visum's own markers (`[image: NAME]`, `[Bloc assistant]`, signature mark) keeping exact offsets."""
    motifs = [mailpur._RE_REPERE, _RE_VISUM_BLOC]
    for m in (regles.MARQUE_PAR_DEFAUT, marque):
        if m and str(m).strip():
            motifs.append(re.compile(re.escape(str(m).strip())))
    return _masquer(texte, motifs)


def _extrait(texte, debut, fin):
    """Compact redacted excerpt around `[debut:fin]` in `texte`."""
    lo = max(0, debut - _EXTRAIT_RAYON)
    hi = min(len(texte), fin + _EXTRAIT_RAYON)
    morceau = re.sub(r"[\r\n\t]+", " ", texte[lo:hi]).strip()
    morceau = rch.masquer_secrets(morceau)
    if lo > 0:
        morceau = "…" + morceau
    if hi < len(texte):
        morceau = morceau + "…"
    if len(morceau) > _EXTRAIT_MAX:
        morceau = morceau[:_EXTRAIT_MAX - 1] + "…"
    return morceau


def _constat(code, texte, debut, fin):
    return {
        "code": code,
        "excerpt": _extrait(texte, debut, fin),
        "position": debut,
        "blocking": code in CODES_BLOQUANTS,
    }


def _detecter_echappements(original, sans_marques):
    surface = _masquer(sans_marques, (_RE_CODE_FENCE, _RE_INLINE_CODE, _RE_URL, _RE_WIN_PATH))
    return [_constat(CODE_ECHAPPEMENT, original, m.start(), m.end()) for m in _RE_LITERAL_ESCAPE.finditer(surface)]


def _detecter_variables(original, sans_marques):
    surface = _masquer(sans_marques, (_RE_CODE_FENCE, _RE_INLINE_CODE, _RE_URL, _RE_ANGLE_ADDR))
    spans = []

    def ajouter(debut, fin):
        for s, e in spans:
            if not (fin <= s or debut >= e):
                return
        spans.append((debut, fin))

    for rx in (_RE_DOUBLE_BRACE, _RE_BRACE_PHRASE, _RE_ANGLE_PHRASE, _RE_BRACKET_PLACEHOLDER):
        for m in rx.finditer(surface):
            ajouter(m.start(), m.end())
    for m in _RE_SINGLE_BRACE.finditer(surface):
        # Relative API/path templates (`users/{id}/items`) are not unfilled prose placeholders
        if m.start() > 0 and surface[m.start() - 1] == "/" and m.end() < len(surface) and surface[m.end()] == "/":
            continue
        ajouter(m.start(), m.end())
    for m in _RE_ANGLE_UPPER.finditer(surface):
        inner = m.group(1).strip()
        if inner in _HTML_TAG_NAMES:
            continue
        ajouter(m.start(), m.end())
    for m in _RE_STANDALONE_TODO.finditer(surface):
        ajouter(m.start(), m.end())

    spans.sort()
    return [_constat(CODE_VARIABLE, original, s, e) for s, e in spans]


def _detecter_balisage(original, sans_marques, cible):
    non_rendus = BALISAGE_NON_RENDU.get(cible, BALISAGE_NON_RENDU[CIBLE_TEAMS])
    surface_base = _masquer(sans_marques, (_RE_URL, _RE_ANGLE_ADDR))
    sans_fences = _masquer(surface_base, (_RE_CODE_FENCE,))
    sans_code = _masquer(sans_fences, (_RE_INLINE_CODE,))
    sans_code_avec_urls = _masquer(sans_marques, (_RE_CODE_FENCE, _RE_INLINE_CODE))
    sans_gras = _masquer(sans_code, (_MARKUP_REGEXES["bold"],))

    trouves = []
    for genre in non_rendus:
        rx = _MARKUP_REGEXES[genre]
        if genre in ("html_tag", "code_fence"):
            src = surface_base
        elif genre == "inline_code":
            src = sans_fences
        elif genre == "link":
            src = sans_code_avec_urls
        elif genre == "italic":
            src = sans_gras
        else:
            src = sans_code
        m = rx.search(src)
        if m:
            trouves.append((m.start(), m.end()))
    trouves.sort()
    return [_constat(CODE_BALISAGE, original, s, e) for s, e in trouves]


def _premier_desequilibre(surface):
    """Return `(start, end)` of the first unbalanced bracket/quote in `surface`, or None. Pure."""
    paires = {"(": ")", "[": "]", "{": "}", "«": "»"}  # fr-data
    fermants = {v: k for k, v in paires.items()}
    piles = {k: [] for k in paires}
    guillemets = []

    for i, ch in enumerate(surface):
        if ch in paires:
            piles[ch].append(i)
        elif ch in fermants:
            ouvrant = fermants[ch]
            if piles[ouvrant]:
                piles[ouvrant].pop()
            else:
                return (i, i + 1)
        elif ch == '"':
            guillemets.append(i)

    restants = [pos for pile in piles.values() for pos in pile]
    if len(guillemets) % 2 == 1:
        restants.append(guillemets[-1])
    if restants:
        pos = min(restants)
        return (pos, pos + 1)
    return None


def _detecter_troncature(original, sans_marques):
    surface = _masquer(
        sans_marques,
        (_RE_CODE_FENCE, _RE_INLINE_CODE, _RE_URL, _RE_ANGLE_ADDR, _RE_EMOTICONE, _RE_LISTE_PAREN, _RE_POUCES),
    )
    deseq = _premier_desequilibre(surface)
    if deseq is not None:
        return [_constat(CODE_TRONQUE, original, deseq[0], deseq[1])]

    fin_propre = surface.rstrip()
    if not fin_propre:
        return []
    pos_fin = len(fin_propre) - 1
    if fin_propre[-1] in (",", ";"):
        return [_constat(CODE_TRONQUE, original, pos_fin, len(fin_propre))]

    mots = _RE_WORD.findall(fin_propre)
    if len(mots) >= 2:
        m_el = _RE_TRAILING_ELISION.search(fin_propre)
        if m_el:
            return [_constat(CODE_TRONQUE, original, m_el.start(1), m_el.end(1))]
        m_w = _RE_TRAILING_WORD.search(fin_propre)
        if m_w and m_w.group(1).casefold() in _DANGLING_WORDS:
            return [_constat(CODE_TRONQUE, original, m_w.start(1), m_w.end(1))]
    return []


def controler_contenu(texte, cible=CIBLE_TEAMS, marque=None):
    """Run all content checks on `texte` for `cible` (`teams`, `mail_html`, `plain_text`). Pure.

    Returns a list of findings `[{code, excerpt, position, blocking}]`, ordered by blocking first then position.
    """
    if not texte or not str(texte).strip():
        return []
    original = str(texte)
    sans_marques = _masquer_marques_visum(original, marque=marque)
    constats = (
        _detecter_echappements(original, sans_marques)
        + _detecter_variables(original, sans_marques)
        + _detecter_balisage(original, sans_marques, cible)
        + _detecter_troncature(original, sans_marques)
    )
    constats.sort(key=lambda c: (0 if c["blocking"] else 1, c["position"], c["code"]))
    return constats


def normaliser_contournements(codes):
    """Validate and deduplicate `--despite-content` codes -> `(sorted_codes, unknown_codes)`. Pure."""
    valides, inconnus = set(), []
    for brut in codes or ():
        for morceau in str(brut).split(","):
            c = morceau.strip()
            if not c:
                continue
            if c in CODES_BLOQUANTS:
                valides.add(c)
            elif c not in inconnus:
                inconnus.append(c)
    return sorted(valides), inconnus


def partitionner_blocages(constats, contournes=()):
    """Split blocking findings into `(remaining_blocking, overridden_codes)`. Pure."""
    autorises = set(contournes or ())
    restants, utilises = [], set()
    for c in constats or ():
        if not c.get("blocking"):
            continue
        if c["code"] in autorises:
            utilises.add(c["code"])
        else:
            restants.append(c)
    return restants, sorted(utilises)


def avertissements(constats, inclure_bloquants=False):
    """Localized one-line warnings for findings (non-blocking by default, or all in `propose`). Pure."""
    lignes = []
    for c in constats or ():
        if c.get("blocking") and not inclure_bloquants:
            continue
        cle = "msg.content.blocking_warning" if c.get("blocking") else "msg.content.advisory_warning"
        lignes.append(i18n.t(cle, code=c["code"], position=c["position"], excerpt=c["excerpt"]))
    return lignes


def raison_blocage(restants):
    """Localized refusal reason summarizing unoverridden blocking findings. Pure."""
    codes = sorted({c["code"] for c in restants})
    details = ", ".join("%s @%d (%s)" % (c["code"], c["position"], c["excerpt"]) for c in restants[:5])
    return i18n.t("msg.content.blocked_reason", details=details, codes=", ".join(codes))
