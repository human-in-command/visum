"""Checkpoint schedules (visum#30), pure: when the checkpoints ring, on which days, and the two weekly moments.

Configuration, in `assistant.ini`. The most specific scope wins: account > space > defaults (no channel scope: a
channel follows its account).

    [checkpoints]                        ; defaults (the values below are the built-in ones)
    times = 08:00, 13:00, 17:00
    days = mon-fri
    weekly_report = fri 17:00            ; weekly report of automatic sends
    weekly_review = fri 08:00            ; weekly review of old unread messages (#29)

    [espace.<slug>]  /  [compte.<slug>]  ; overrides, each key optional
    checkpoint_times = 19:00
    checkpoint_days = mon-sun
    checkpoint_weekly_report = sun 19:00
    checkpoint_weekly_review = sun 19:00

The collection window is not set here: it stays `[collecte] heure_debut/heure_fin` and, per space, `heure_debut`,
`heure_fin`, `jours_ouvres_seulement`. A checkpoint is emitted only by a pass inside that window.

A checkpoint is named by its local time: `8h`, `13h`, `12h30`. `configurer` (called when the configuration loads)
sets the schedules the functions use when none is given; with no configuration they are the built-in ones.
"""
import re
from datetime import timedelta

from .. import i18n
from . import temps

JOURS = ("mon", "tue", "wed", "thu", "fri", "sat", "sun")
TEXTE_DEFAUT = {"times": "08:00, 13:00, 17:00", "days": "mon-fri",
                "weekly_report": "fri 17:00", "weekly_review": "fri 08:00"}
CLES = ("times", "days", "weekly_report", "weekly_review")
PREFIXE = "checkpoint_"
SECTION = "checkpoints"
TOLERANCE_MIN = 12
_RE_HEURE = re.compile(r"^\s*(\d{1,2})\s*(?::|h)\s*(\d{2})?\s*$", re.I)


def _erreur(cle, valeur):
    return ValueError(i18n.t("msg.points.invalid", cle=cle, valeur=valeur))


def heure(texte, cle="times"):
    """'08:00' | '8:00' | '8h' | '12h30' -> (h, m)."""
    m = _RE_HEURE.match(str(texte or ""))
    if not m:
        raise _erreur(cle, texte)
    h, mn = int(m.group(1)), int(m.group(2) or 0)
    if h > 23 or mn > 59:
        raise _erreur(cle, texte)
    return (h, mn)


def heures(texte, cle="times"):
    """'08:00, 13:00, 17:00' -> ((8, 0), (13, 0), (17, 0)), sorted, without duplicates."""
    morceaux = [t for t in re.split(r"[,\s]+", str(texte or "").strip()) if t]
    if not morceaux:
        raise _erreur(cle, texte)
    return tuple(sorted({heure(t, cle) for t in morceaux}))


def _jour(texte, cle):
    t = texte.strip().lower()[:3]
    if t not in JOURS:
        raise _erreur(cle, texte)
    return JOURS.index(t)


def jours(texte, cle="days"):
    """'mon-fri' | 'mon-sun' | 'sat,sun' | 'fri-mon' -> sorted weekday numbers (Monday = 0)."""
    sortie = set()
    morceaux = [t for t in re.split(r"[,\s]+", str(texte or "").strip()) if t]
    if not morceaux:
        raise _erreur(cle, texte)
    for t in morceaux:
        if "-" in t:
            a, b = (_jour(x, cle) for x in t.split("-", 1))
            sortie.update((a + i) % 7 for i in range((b - a) % 7 + 1))
        else:
            sortie.add(_jour(t, cle))
    return tuple(sorted(sortie))


def hebdo(texte, cle="weekly_report"):
    """'fri 17:00' -> (4, (17, 0))."""
    morceaux = str(texte or "").split()
    if len(morceaux) != 2:
        raise _erreur(cle, texte)
    return (_jour(morceaux[0], cle), heure(morceaux[1], cle))


_LECTEURS = {"times": heures, "days": jours, "weekly_report": hebdo, "weekly_review": hebdo}


def analyser_horaire(valeurs):
    """{key: text} -> {key: parsed} for the keys given (a partial schedule)."""
    return {k: _LECTEURS[k](v, k) for k, v in valeurs.items() if k in _LECTEURS and str(v or "").strip()}


DEFAUT = analyser_horaire(TEXTE_DEFAUT)


def lire(conf):
    """The schedules of a ConfigParser -> {"defaut": schedule, "espaces": {slug: partial}, "comptes": {slug:
    (space slug, partial)}}. ValueError on an unreadable value."""
    base = dict(DEFAUT)
    if conf.has_section(SECTION):
        base.update(analyser_horaire({k: conf.get(SECTION, k, fallback="") for k in CLES}))
    table = {"defaut": base, "espaces": {}, "comptes": {}}
    for section in conf.sections():
        nature, _, slug = section.partition(".")
        if nature not in ("espace", "compte") or not slug.strip():
            continue
        partiel = analyser_horaire({k: conf.get(section, PREFIXE + k, fallback="") for k in CLES})
        if nature == "espace":
            table["espaces"][slug.strip()] = partiel
        else:
            espace = (conf.get(section, "espace", fallback="") or "defaut").strip()
            table["comptes"][slug.strip()] = (espace, partiel)
    return table


_TABLE = {"defaut": dict(DEFAUT), "espaces": {}, "comptes": {}}


def configurer(table=None):
    """Sets the schedules in use (from `lire`); None = the built-in ones."""
    global _TABLE
    _TABLE = table or {"defaut": dict(DEFAUT), "espaces": {}, "comptes": {}}


def table():
    return _TABLE


def resoudre(compte=None, espace=None, tab=None):
    """The effective schedule of an account (slug) or a space (slug): account > space > defaults."""
    tab = tab or _TABLE
    horaire = dict(tab["defaut"])
    if compte and compte in tab["comptes"]:
        espace = espace or tab["comptes"][compte][0]
    if espace:
        horaire.update(tab["espaces"].get(espace) or {})
    if compte and compte in tab["comptes"]:
        horaire.update(tab["comptes"][compte][1])
    return horaire


def portees(tab=None):
    """[(scope, schedule)]: `default`, then each space and account that overrides something."""
    tab = tab or _TABLE
    sortie = [(("default", None), resoudre(tab=tab))]
    for slug, partiel in sorted(tab["espaces"].items()):
        if partiel:
            sortie.append((("space", slug), resoudre(espace=slug, tab=tab)))
    for slug, (_, partiel) in sorted(tab["comptes"].items()):
        if partiel:
            sortie.append((("account", slug), resoudre(compte=slug, tab=tab)))
    return sortie


def horaires(tab=None):
    """Every distinct effective schedule (the default first)."""
    sortie = []
    for _, h in portees(tab):
        if h not in sortie:
            sortie.append(h)
    return sortie


def etiquette(hm):
    """(8, 0) -> '8h' ; (12, 30) -> '12h30'."""
    h, m = hm
    return "%dh" % h if not m else "%dh%02d" % (h, m)


def depuis_etiquette(texte):
    """'8h' | '12h30' | '08:00' -> (h, m), or None."""
    try:
        return heure(texte)
    except ValueError:
        return None


def texte_heure(hm):
    return "%02d:%02d" % hm


def texte_jours(js):
    """(0, 1, 2, 3, 4) -> 'mon-fri' ; (5, 6) -> 'sat-sun' ; otherwise a list."""
    js = sorted(js)
    if len(js) > 2 and js == list(range(js[0], js[-1] + 1)):
        return "%s-%s" % (JOURS[js[0]], JOURS[js[-1]])
    return ",".join(JOURS[j] for j in js)


def texte_hebdo(v):
    return "%s %s" % (JOURS[v[0]], texte_heure(v[1]))


def point_du_jour(dt_utc, horaire=None, tolerance_min=TOLERANCE_MIN):
    """The checkpoint that has just rung (less than `tolerance_min` minutes ago, local time, on a day of the
    schedule), else None. The pass at :05 or :10 must still emit it; `points_emis` avoids duplicates."""
    horaire = horaire or resoudre()
    p = temps.vers_local(dt_utc)
    if p.weekday() not in horaire["days"]:
        return None
    for hm in horaire["times"]:
        ecart = (p.hour - hm[0]) * 60 + (p.minute - hm[1]) + p.second / 60
        if 0 <= ecart < tolerance_min:
            return etiquette(hm)
    return None


def point_echu(dt_utc, horaire=None):
    """The latest checkpoint of the schedule already due today (local time, on a day of the schedule), however long
    ago, else None."""
    horaire = horaire or resoudre()
    p = temps.vers_local(dt_utc)
    if p.weekday() not in horaire["days"]:
        return None
    sonnes = [hm for hm in horaire["times"] if hm <= (p.hour, p.minute)]
    return etiquette(sonnes[-1]) if sonnes else None


def point_a_emettre(dt_utc, horaire=None, faits=()):
    """The checkpoint this pass must consider, else None (visum#127). The one that has just rung (`point_du_jour`), as
    before; otherwise the latest one due today when no pass has considered it yet (machine asleep, outage, pause):
    it is caught up at the first pass that follows, once. `faits`: the checkpoints of today already emitted, or already
    considered with nothing pending; what arrives after those waits for the next one. An older missed checkpoint is
    covered by the latest."""
    point = point_du_jour(dt_utc, horaire)
    if point:
        return point
    point = point_echu(dt_utc, horaire)
    return None if point in (faits or ()) else point


def toutes_heures(tab=None):
    """Every configured checkpoint time, all scopes."""
    return tuple(sorted({hm for h in horaires(tab) for hm in h["times"]}))


def point_courant(maintenant_iso, tab=None):
    """The latest checkpoint already rung today (local time, any scope), else the first of the day."""
    p = temps.vers_local(maintenant_iso)
    toutes = toutes_heures(tab)
    sonnes = [hm for hm in toutes if hm <= (p.hour, p.minute)]
    return etiquette(sonnes[-1] if sonnes else toutes[0])


def premier_point(tab=None):
    """The first checkpoint of the default schedule (the morning one: agenda conflicts)."""
    return etiquette(resoudre(tab=tab)["times"][0])


def accepte(texte, tab=None):
    """A `--checkpoint` value -> its label: `current`, a configured time, or one of the historical 8h|13h|17h.
    None if refused."""
    if texte in (None, "", "courant", "current"):
        return "courant"
    hm = depuis_etiquette(texte)
    if hm is None:
        return None
    if hm in toutes_heures(tab) or hm in DEFAUT["times"]:
        return etiquette(hm)
    return None


def est_hebdo(cle, point, maintenant, horaire=None):
    """Is this checkpoint the weekly one (`weekly_report` | `weekly_review`) of the schedule?"""
    horaire = horaire or resoudre()
    jour, hm = horaire[cle]
    return point == etiquette(hm) and temps.vers_local(maintenant).weekday() == jour


def est_hebdo_une_portee(cle, point, maintenant, tab=None):
    """Is it the weekly one in at least one scope?"""
    return any(est_hebdo(cle, point, maintenant, h) for h in horaires(tab))


def prochaine_hebdo(cle, maintenant, tab=None):
    """Local date (YYYY-MM-DD) of the next weekly moment of any scope, today included."""
    d = temps.vers_local(maintenant).date()
    return min((d + timedelta(days=(h[cle][0] - d.weekday()) % 7)) for h in horaires(tab)).isoformat()


def prochains(maintenant_iso, horaire=None, n=5):
    """The next `n` checkpoints of a schedule, strictly after now -> [local ISO time]."""
    horaire = horaire or resoudre()
    p = temps.vers_local(maintenant_iso).replace(tzinfo=None, second=0, microsecond=0)
    sortie, jour = [], p.replace(hour=0, minute=0)
    while len(sortie) < n and jour <= p + timedelta(days=14):
        if jour.weekday() in horaire["days"]:
            for hm in horaire["times"]:
                t = jour.replace(hour=hm[0], minute=hm[1])
                if t > p and len(sortie) < n:
                    sortie.append(temps.heure_locale(temps.vers_utc_iso(temps.localiser(t))))
        jour += timedelta(days=1)
    return sortie


def hebdo_hors_horaire(horaire):
    """The weekly keys whose moment is not a checkpoint of the schedule: they never fire in that scope."""
    return [k for k in ("weekly_report", "weekly_review")
            if horaire[k][0] not in horaire["days"] or horaire[k][1] not in horaire["times"]]


def jours_ouvres(tab=None):
    """The working days of the default schedule (deadlines counted in working days)."""
    return resoudre(tab=tab)["days"]
