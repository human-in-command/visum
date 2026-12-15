"""What is new since the last welcomed version (visum#57): pure functions only (no git, no database, no network).

Selects normalized pull request titles (`feat`, `fix`, `perf`, and any `!` breaking change, with `!` placed first,
capped at 15 lines) and formats the `new_since` section for `visum welcome` and `visum welcome --short`.
The git call (`git log vA..vB --format=%s`) stays outside this module, in `services_accueil.py`.
"""
import re

from .. import i18n

CLE_VERSION_VUE = "version_vue"
DEPOT_URL = "https://github.com/human-in-command/visum"
LIMITE_LIGNES = 15

TYPES_CONNUS = frozenset({"feat", "fix", "perf", "refactor", "docs", "ci", "chore", "test"})
TYPES_RETENUS = frozenset({"feat", "fix", "perf"})

_RC_RE = re.compile(r"^-?rc\.?(\d+)$", re.IGNORECASE)

_VERSION_RE = re.compile(r"^v?(\d+)\.(\d+)\.(\d+)(.*)$", re.IGNORECASE)
_TITRE_RE = re.compile(r"^(?P<type>[a-z]+)(?P<bang>!)?:\s+(?P<reste>.+)$")
_SUFFIXE_PR_RE = re.compile(r"\s+\(#\d+\)$")
_ISSUE_PAREN_RE = re.compile(r"\(#\d+[^)]*\)")


def normaliser_version(version):
    """Strip whitespace and a leading `v` before digits (`v0.4.1` -> `0.4.1`); None or blank -> None."""
    if not version:
        return None
    brut = str(version).strip()
    if not brut:
        return None
    if brut[0] in ("v", "V") and len(brut) > 1 and brut[1].isdigit():
        return brut[1:]
    return brut


def tag_version(version):
    """Git/GitHub version tag (`0.4.1` -> `v0.4.1`), or None when empty.

    Pre-release versions written PEP 440-style (`0.22.0rc1`) become Git SemVer
    tags (`v0.22.0-rc.1`); already-dotted forms (`0.22.0-rc.1`) and stable
    versions (`0.22.0`) keep the same result as before.
    """
    v = normaliser_version(version)
    if not v:
        return None
    m = _VERSION_RE.match(v)
    if m:
        suffixe = (m.group(4) or "").strip()
        rc = _RC_RE.match(suffixe)
        if rc:
            return "v%s.%s.%s-rc.%s" % (m.group(1), m.group(2), m.group(3), rc.group(1))
    return "v%s" % v


def cle_version(version):
    """Comparable semver key `(major, minor, patch, release_rank, suffix_sort_key)`, or None when unparseable.

    An RC suffix (`rc<N>` or `-rc.<N>`) sorts numerically (so `rc10 > rc2`), under
    the matching stable; an RC and its dotted form compare equal (`0.22.0rc1 == 0.22.0-rc.1`).
    """
    v = normaliser_version(version)
    if not v:
        return None
    m = _VERSION_RE.match(v)
    if not m:
        return None
    suffixe = (m.group(4) or "").strip()
    if suffixe:
        rc_match = _RC_RE.match(suffixe)
        if rc_match:
            return (int(m.group(1)), int(m.group(2)), int(m.group(3)), 0, (2, int(rc_match.group(1))))
        return (int(m.group(1)), int(m.group(2)), int(m.group(3)), 0, (1, suffixe.lower()))
    return (int(m.group(1)), int(m.group(2)), int(m.group(3)), 1, ())


def est_plus_recente(version_installee, version_vue):
    """True when both versions parse as semver and `version_installee` is strictly newer than `version_vue`."""
    k_inst = cle_version(version_installee)
    k_vue = cle_version(version_vue)
    return bool(k_inst is not None and k_vue is not None and k_inst > k_vue)


def liens(version_vue, version_installee, depot_url=DEPOT_URL):
    """GitHub compare URL (`vA...vB`) and release notes URL (`releases/tag/vB`)."""
    tag_a = tag_version(version_vue)
    tag_b = tag_version(version_installee)
    base = (depot_url or DEPOT_URL).rstrip("/")
    return {
        "comparaison": "%s/compare/%s...%s" % (base, tag_a, tag_b),
        "note_de_version": "%s/releases/tag/%s" % (base, tag_b),
    }


def nettoyer_titre(titre):
    """Drop the trailing ` (#PR)` GitHub appends on squash-merge when the title already carries an issue in parentheses."""
    brut = (titre or "").strip()
    m = _SUFFIXE_PR_RE.search(brut)
    if m and _ISSUE_PAREN_RE.search(brut[:m.start()]):
        return brut[:m.start()].rstrip()
    return brut


def analyser_titre(titre):
    """Keep a normalized PR title if it is breaking (`!`) or of type `feat`/`fix`/`perf`; None otherwise."""
    brut = nettoyer_titre(titre)
    if not brut:
        return None
    m = _TITRE_RE.match(brut)
    if not m:
        return None
    pr_type = m.group("type")
    if pr_type not in TYPES_CONNUS:
        return None
    cassant = bool(m.group("bang"))
    if not cassant and pr_type not in TYPES_RETENUS:
        return None
    return {"type": pr_type, "cassant": cassant, "ligne": brut}


def selectionner_titres(titres, limite=LIMITE_LIGNES):
    """Filter PR titles (`feat`, `fix`, `perf`, and any `!`), put `!` first, cap at `limite` lines.

    Returns `(selected_lines, total_matching_count)`.
    """
    cassants, autres = [], []
    for titre in titres or ():
        info = analyser_titre(titre)
        if info is None:
            continue
        if info["cassant"]:
            cassants.append(info["ligne"])
        else:
            autres.append(info["ligne"])
    tous = cassants + autres
    plafond = max(0, int(limite))
    return tous[:plafond], len(tous)


def section(version_vue, version_installee, titres=None, court=False, depot_url=DEPOT_URL, limite=LIMITE_LIGNES):
    """Build the `new_since` section for `welcome` (dict) or `welcome --short` (one-line string).

    Returns None when `version_installee` is not strictly newer than `version_vue` (including when
    `version_vue` is None). When `titres` is None (not a git clone), only the GitHub links are returned.
    """
    if not est_plus_recente(version_installee, version_vue):
        return None
    v_a = normaliser_version(version_vue)
    v_b = normaliser_version(version_installee)
    tag_a = tag_version(v_a)
    tag_b = tag_version(v_b)
    if titres is not None:
        selection, total = selectionner_titres(titres, limite=limite)
    else:
        selection, total = None, None
    if court:
        if total is not None and total > 0:
            cle = "accueil.nouveautes.court_un" if total == 1 else "accueil.nouveautes.court"
            return i18n.m(cle, courante=tag_b, precedente=tag_a, n=total)
        return i18n.m("accueil.nouveautes.court_sans_compte", courante=tag_b, precedente=tag_a)
    urls = liens(v_a, v_b, depot_url=depot_url)
    bloc = {
        "titre": i18n.t("accueil.nouveautes.titre", precedente=tag_a),
        "depuis": v_a,
        "version": v_b,
        "comparaison": urls["comparaison"],
        "note_de_version": urls["note_de_version"],
    }
    if selection:
        bloc["changements"] = selection
        bloc["total"] = total
        if total > len(selection):
            bloc["tronque"] = True
    return bloc
