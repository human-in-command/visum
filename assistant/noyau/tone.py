"""Draft tone check (visum#20): pure standard-library scoring (no DB, no I/O, no word list).

Scores how much a draft's structural and typographic form departs from the owner's usual messages in the
same channel type, with a Bayesian prior when history is thin, adjusted by validated `style_titulaire`
rules. Works in any language because it inspects form only (bullets, colon introducing a list, bold,
headings, semicolons, exclamation marks, emoji, and relative length) with no word list to maintain.

Never blocking: callers attach `tone_check` to `preflight confirm` and `propose`, emit a one-line
warning when `alert` is True, and persist the JSON object on `proposition.tone_check`.
"""
import re
import statistics

from .. import i18n

# Named, documented alert threshold (visum#20).
# Calibrated on real owner history (200 messages per channel type, leave-one-out): the 99th percentile
# of the owner's own messages is <= 0.22 (0.15 in one-to-one chat, 0.21 in group chat, 0.22 in mail),
# while a bullet list alone in a one-to-one chat scores ~0.40. Set at 0.30 so a bullet list alone
# alerts in casual chat while keeping false alerts near zero.
ALERT_THRESHOLD = 0.30

# Equivalent sample size (pseudocount) for Bayesian shrinkage toward the channel-type prior when the
# owner's message history in that channel type is thin or absent.
PRIOR_STRENGTH = 5.0

# Owner feature rate at or above which a structural/typographic feature is treated as habitual in that
# channel type (contributing zero departure penalty).
HABITUAL_RATE = 0.40

# Lower floor on the reference length (characters) so very short habitual chat replies ("ok") do not
# make an ordinary one-sentence draft look unusually long.
MIN_REF_LENGTH = 60.0

# Relative length (draft length / reference length) ramp: 0 at or below START, 1 at or above FULL.
LENGTH_RATIO_START = 2.0
LENGTH_RATIO_FULL = 5.0

# A reference message longer than this (characters) with no line break has unknown structure: the Microsoft 365
# connector stored bodies flattened to one line before visum#67, so its lists and headings cannot be seen. Such a
# message is left out of the STRUCTURAL_FEATURES rates (it still counts for length and the other features).
FLATTENED_MIN_LENGTH = 200

# Features that need line breaks to be detected.
STRUCTURAL_FEATURES = ("bullets", "colon_list", "headings")

BINARY_FEATURES = (
    "bullets",
    "colon_list",
    "bold",
    "headings",
    "semicolons",
    "exclamation",
    "emoji",
)

# Weights sum to 1.00 so the score lies naturally in [0.0, 1.0].
FEATURE_WEIGHTS = {
    "bullets": 0.22,
    "colon_list": 0.18,
    "bold": 0.15,
    "headings": 0.12,
    "relative_length": 0.15,
    "semicolons": 0.07,
    "exclamation": 0.05,
    "emoji": 0.06,
}

# Prior presence rates and typical character length by channel type.
CHANNEL_PRIORS = {
    "chat_1a1": {
        "bullets": 0.03,
        "colon_list": 0.02,
        "bold": 0.02,
        "headings": 0.01,
        "semicolons": 0.03,
        "exclamation": 0.15,
        "emoji": 0.15,
        "length": 80.0,
    },
    "chat_groupe": {
        "bullets": 0.05,
        "colon_list": 0.03,
        "bold": 0.03,
        "headings": 0.01,
        "semicolons": 0.03,
        "exclamation": 0.15,
        "emoji": 0.15,
        "length": 100.0,
    },
    "canal_equipe": {
        "bullets": 0.10,
        "colon_list": 0.08,
        "bold": 0.08,
        "headings": 0.04,
        "semicolons": 0.05,
        "exclamation": 0.15,
        "emoji": 0.15,
        "length": 150.0,
    },
    "conversation_mail": {
        "bullets": 0.20,
        "colon_list": 0.15,
        "bold": 0.10,
        "headings": 0.05,
        "semicolons": 0.10,
        "exclamation": 0.10,
        "emoji": 0.03,
        "length": 350.0,
    },
    "notes": {
        "bullets": 0.10,
        "colon_list": 0.08,
        "bold": 0.05,
        "headings": 0.03,
        "semicolons": 0.05,
        "exclamation": 0.10,
        "emoji": 0.10,
        "length": 100.0,
    },
}

DEFAULT_PRIOR = {
    "bullets": 0.05,
    "colon_list": 0.04,
    "bold": 0.04,
    "headings": 0.02,
    "semicolons": 0.04,
    "exclamation": 0.15,
    "emoji": 0.12,
    "length": 120.0,
}

_RE_URL = re.compile(r"https?://\S+|mailto:\S+", re.IGNORECASE)
_RE_HTML_ENTITY = re.compile(r"&[A-Za-z0-9#]+;")
_RE_UNORDERED_BULLET = re.compile(r"^[ \t]*[-*•–—][ \t]+\S", re.MULTILINE)
_RE_NUMBERED_ITEM = re.compile(r"^[ \t]*\d+[.)][ \t]+\S", re.MULTILINE)
_RE_COLON_LIST = re.compile(r":[ \t]*\n(?:[ \t]*\n)?[ \t]*(?:[-*•–—]|\d+[.)])[ \t]+\S")
_RE_BOLD = re.compile(r"\*\*(?=\S).+?(?<=\S)\*\*|(?<!\w)__(?=\S).+?(?<=\S)__(?!\w)")
_RE_HEADING = re.compile(r"^[ \t]*#{1,6}[ \t]+\S", re.MULTILINE)
_RE_SEMICOLON = re.compile(r";(?![)D(/\\])")
_RE_EXCLAMATION = re.compile(r"!(?!=)")

_EXTRA_EMOJI_POINTS = frozenset((
    0x203C, 0x2049, 0x231A, 0x231B, 0x2328, 0x23CF,
    0x2B50, 0x2B55, 0x3030, 0x303D, 0x3297, 0x3299,
))


def _normaliser_fins_de_ligne(texte):
    return (texte or "").replace("\r\n", "\n").replace("\r", "\n").strip()


def _est_emoji(cp):
    """True if Unicode code point `cp` is an emoji symbol (excludes standard text/punctuation)."""
    return (
        0x1F300 <= cp <= 0x1FAFF
        or 0x2600 <= cp <= 0x27BF
        or 0x1F1E6 <= cp <= 0x1F1FF
        or 0x23E9 <= cp <= 0x23FA
        or cp in _EXTRA_EMOJI_POINTS
    )


def contient_emoji(texte):
    """True when `texte` contains at least one Unicode emoji character."""
    return any(_est_emoji(ord(ch)) for ch in (texte or ""))


def extraire_traits(texte):
    """Extract structural/typographic features and character length from `texte` (pure, language-agnostic)."""
    norm = _normaliser_fins_de_ligne(texte)
    if not norm:
        return {
            "bullets": False,
            "colon_list": False,
            "bold": False,
            "headings": False,
            "semicolons": False,
            "exclamation": False,
            "emoji": False,
            "length": 0,
        }
    sans_urls = _RE_URL.sub("URL", norm)
    sans_entites = _RE_HTML_ENTITY.sub("", sans_urls)
    colon_list = bool(_RE_COLON_LIST.search(sans_urls))
    n_puces = len(_RE_UNORDERED_BULLET.findall(sans_urls))
    n_num = len(_RE_NUMBERED_ITEM.findall(sans_urls))
    bullets = n_puces >= 1 or n_num >= 2 or (colon_list and n_num >= 1)
    return {
        "bullets": bullets,
        "colon_list": colon_list,
        "bold": bool(_RE_BOLD.search(sans_urls)),
        "headings": bool(_RE_HEADING.search(sans_urls)),
        "semicolons": bool(_RE_SEMICOLON.search(sans_entites)),
        "exclamation": bool(_RE_EXCLAMATION.search(sans_urls)),
        "emoji": contient_emoji(sans_urls),
        "length": len(norm),
    }


def structure_inconnue(texte):
    """True when `texte` (already normalized) is long and has no line break: its structure was flattened away."""
    return len(texte) > FLATTENED_MIN_LENGTH and "\n" not in texte


def _styles_valides(styles):
    """Normalize `styles` (single dict or list of dicts) and keep only owner-validated rules."""
    if not styles:
        return []
    elements = [styles] if isinstance(styles, dict) else list(styles)
    valides = []
    for item in elements:
        if not isinstance(item, dict):
            continue
        if item.get("validation") != "valide":
            continue
        corps = item["style"] if isinstance(item.get("style"), dict) else item
        valides.append(corps)
    return valides


def construire_reference(historique=None, canal_type=None, styles=None):
    """Compute the owner's Bayesian reference profile for `canal_type` from past messages and validated style rules."""
    prior = CHANNEL_PRIORS.get(canal_type, DEFAULT_PRIOR)
    textes = [_normaliser_fins_de_ligne(t) for t in (historique or ()) if t and str(t).strip()]
    n = len(textes)
    traits = [extraire_traits(t) for t in textes]
    structures = [tr for t, tr in zip(textes, traits) if not structure_inconnue(t)]

    rates = {}
    for feat in BINARY_FEATURES:
        base = structures if feat in STRUCTURAL_FEATURES else traits
        count = sum(1 for tr in base if tr[feat])
        rates[feat] = (count + PRIOR_STRENGTH * prior[feat]) / (len(base) + PRIOR_STRENGTH)

    if n > 0:
        obs_len = float(statistics.median(tr["length"] for tr in traits))
        ref_len = (n * obs_len + PRIOR_STRENGTH * prior["length"]) / (n + PRIOR_STRENGTH)
    else:
        ref_len = float(prior["length"])

    valides = _styles_valides(styles)
    if valides:
        emoji_rules = {s.get("emojis") for s in valides if s.get("emojis") not in (None, "", "inconnu")}
        if "jamais" in emoji_rules:
            rates["emoji"] = 0.0
        elif "rare" in emoji_rules:
            rates["emoji"] = min(rates["emoji"], 0.05)
        elif "frequent" in emoji_rules:
            rates["emoji"] = max(rates["emoji"], HABITUAL_RATE)

        len_rules = {s.get("longueur") for s in valides if s.get("longueur") not in (None, "", "inconnu")}
        if "courte" in len_rules:
            ref_len = min(ref_len, 120.0)
        elif "detaillee" in len_rules:
            ref_len = max(ref_len, 450.0)

        reg_rules = {s.get("registre") for s in valides if s.get("registre") not in (None, "", "inconnu")}
        if "familier" in reg_rules:
            for feat in ("bullets", "colon_list", "bold", "headings", "semicolons"):
                rates[feat] = min(rates[feat], 0.05)
        if "formel" in reg_rules:
            rates["emoji"] = min(rates["emoji"], 0.02)
            rates["exclamation"] = min(rates["exclamation"], 0.05)

    ref_len = max(ref_len, MIN_REF_LENGTH)
    return {"rates": rates, "length": ref_len, "sample_size": n}


def evaluer_ton(texte, canal_type=None, historique=None, styles=None, seuil=ALERT_THRESHOLD):
    """Score how much `texte`'s form departs from the owner's reference in `canal_type` (pure).

    Returns `{score, threshold, alert, features, contributions, sample_size}`:
    - `score`: float in [0.0, 1.0] (0 = matches owner's usual form);
    - `threshold`: active alert threshold (`ALERT_THRESHOLD` by default);
    - `alert`: True when `score >= threshold` (informational, never blocking);
    - `features`: main contributing feature names sorted by contribution descending;
    - `contributions`: per-feature positive contributions rounded to 3 decimals;
    - `sample_size`: number of owner messages used in the reference (0 = Bayesian prior only).
    """
    ref = construire_reference(historique=historique, canal_type=canal_type, styles=styles)
    traits = extraire_traits(texte)
    threshold = round(float(seuil), 3)
    if traits["length"] == 0:
        return {
            "score": 0.0,
            "threshold": threshold,
            "alert": False,
            "features": [],
            "contributions": {},
            "sample_size": ref["sample_size"],
        }

    brut = {}
    for feat in BINARY_FEATURES:
        if traits[feat]:
            surprise = max(0.0, 1.0 - ref["rates"][feat] / HABITUAL_RATE)
            contrib = FEATURE_WEIGHTS[feat] * surprise
            if contrib > 0.0:
                brut[feat] = contrib

    ratio = traits["length"] / ref["length"]
    if ratio > LENGTH_RATIO_START:
        signal = min(1.0, (ratio - LENGTH_RATIO_START) / (LENGTH_RATIO_FULL - LENGTH_RATIO_START))
        contrib = FEATURE_WEIGHTS["relative_length"] * signal
        if contrib > 0.0:
            brut["relative_length"] = contrib

    score = round(min(1.0, sum(brut.values())), 3)
    ordered = sorted(brut.items(), key=lambda kv: (-kv[1], kv[0]))
    contributions = {k: round(v, 3) for k, v in ordered if round(v, 3) > 0.0}
    features = list(contributions.keys())
    return {
        "score": score,
        "threshold": threshold,
        "alert": score >= seuil,
        "features": features,
        "contributions": contributions,
        "sample_size": ref["sample_size"],
    }


CLEFS_TONE_CHECK = ("score", "threshold", "alert", "features", "contributions", "sample_size")


def _est_nombre(valeur):
    return isinstance(valeur, (int, float)) and not isinstance(valeur, bool)


def peut_reutiliser_cache(cached, cached_at, derniere_modif_style=None, dernier_msg_titulaire=None):
    """True when a cached `tone_check` may be reused instead of recomputing (pure, visum#319).

    `cached` must be a complete, well-typed `evaluer_ton` result, `cached_at` a non-empty timestamp,
    and neither freshness bound (`derniere_modif_style`, `dernier_msg_titulaire`) may be strictly after
    `cached_at`. A missing or corrupt cache entry always recomputes.
    """
    if not isinstance(cached, dict) or any(k not in cached for k in CLEFS_TONE_CHECK):
        return False
    if not _est_nombre(cached["score"]) or not 0.0 <= float(cached["score"]) <= 1.0:
        return False
    if not _est_nombre(cached["threshold"]) or float(cached["threshold"]) <= 0.0:
        return False
    if not isinstance(cached["alert"], bool):
        return False
    if not isinstance(cached["features"], (list, tuple)) or not all(isinstance(f, str) for f in cached["features"]):
        return False
    if not isinstance(cached["contributions"], dict) or not all(
            isinstance(k, str) and _est_nombre(v) for k, v in cached["contributions"].items()):
        return False
    if not isinstance(cached["sample_size"], int) or isinstance(cached["sample_size"], bool) \
            or cached["sample_size"] < 0:
        return False
    if cached_at is None:
        return False
    marque = cached_at.strip() if isinstance(cached_at, str) else str(cached_at).strip()
    if not marque:
        return False
    for borne in (derniere_modif_style, dernier_msg_titulaire):
        if borne is None:
            continue
        b = borne.strip() if isinstance(borne, str) else str(borne).strip()
        if b and b > marque:
            return False
    return True


def avertissement(resultat):
    """One-line localized warning for an alerted `tone_check`, or None when `alert` is False."""
    if not resultat or not resultat.get("alert"):
        return None
    feats = ", ".join(resultat.get("features") or ()) or "-"
    return i18n.t(
        "msg.tone.alert_warning",
        score="%.2f" % float(resultat.get("score") or 0.0),
        threshold="%.2f" % float(resultat.get("threshold", ALERT_THRESHOLD)),
        features=feats,
    )
