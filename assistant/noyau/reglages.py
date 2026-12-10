"""Personal settings (visum#166), pure: the one list of what `visum setting` may read and change.

A value set with `setting set` wins over `assistant.ini`, which wins over the default. It is stored in the `reglage` table
(key `setting.<name>`, or `setting.<name>@<space>`), whose every change is kept in `historique`.

A setting with a place in `assistant.ini` (`ini`) is laid over the configuration when it loads (`appliquer`), so the rest
of the code keeps reading `ctx.conf`; the others are read with `entier`.

Nothing here may widen what can be sent (send modes, mandates, phase, suspended sending), nor hold an account or a secret:
those keep their own commands, and a name that is not in `REGLAGES` is refused.
"""
import copy
import re
from typing import NamedTuple

from . import dossiers, points, regles

PREFIXE = "setting."


class Reglage(NamedTuple):
    nom: str
    type: str                   # hours | days | times | int
    defaut: str
    phrase: str                 # key of the sentence shown (locales)
    bornes: tuple = None        # int: (min, max)
    ini: tuple = None           # place in assistant.ini: (section, keys); None: no place there
    ini_espace: tuple = None    # keys in [espace.<slug>]: the setting may be set for one space


REGLAGES = (
    Reglage("wake_hours", "hours", "8-20", "msg.reglages.wake_hours",
            ini=("collecte", ("heure_debut", "heure_fin")), ini_espace=("heure_debut", "heure_fin")),
    Reglage("wake_days", "days", "mon-fri", "msg.reglages.wake_days",
            ini=("collecte", ("jours_ouvres_seulement",)), ini_espace=("jours_ouvres_seulement",)),
    Reglage("checkpoint_times", "times", points.TEXTE_DEFAUT["times"], "msg.reglages.checkpoint_times",
            ini=(points.SECTION, ("times",)), ini_espace=(points.PREFIXE + "times",)),
    Reglage("quiet_minutes", "int", str(regles.CALME_MIN), "msg.reglages.quiet_minutes", (0, 30)),
    Reglage("group_active_days", "int", str(regles.JOURS_PARTICIPATION), "msg.reglages.group_active_days", (1, 3650)),
    Reglage("reply_late_days", "int", "2", "msg.reglages.reply_late_days", (1, 60)),
    Reglage("case_late_days", "int", str(dossiers.ATTENTE_TITULAIRE_JOURS), "msg.reglages.case_late_days", (1, 60),
            ini=("case", ("waiting_owner_days",))),
    Reglage("meeting_change_days", "int", "7", "msg.reglages.meeting_change_days", (1, 14)),
)
PAR_NOM = {r.nom: r for r in REGLAGES}
JOURS = {"mon-fri": "1", "mon-sun": "0"}        # wake_days -> jours_ouvres_seulement
_RE_HEURES = re.compile(r"^(\d{1,2})h?\s*-\s*(\d{1,2})h?$")
_FAUX = ("0", "false", "non", "no", "off")  # fr-data


# ---------------------------------------------------------------- values
def analyser(reglage, texte):
    """The value in its one written form; ValueError when it is not one (the message says what is accepted)."""
    texte = str(texte or "").strip().lower()
    if reglage.type == "hours":
        m = _RE_HEURES.match(texte)
        if not m or not 0 <= int(m.group(1)) < int(m.group(2)) <= 24:
            raise ValueError("8-20")
        return "%d-%d" % (int(m.group(1)), int(m.group(2)))
    if reglage.type == "days":
        if texte not in JOURS:
            raise ValueError(" | ".join(JOURS))
        return texte
    if reglage.type == "times":
        try:
            return ", ".join(points.texte_heure(hm) for hm in points.heures(texte))
        except ValueError:
            raise ValueError("08:00, 13:00") from None
    mini, maxi = reglage.bornes
    if not re.fullmatch(r"[0-9]{1,6}", texte) or not mini <= int(texte) <= maxi:
        raise ValueError("%d-%d" % (mini, maxi))
    return str(int(texte))


def cle(nom, espace=None):
    """Key of a set value in the `reglage` table."""
    return PREFIXE + nom + ("@" + espace if espace else "")


def depuis_cles(lignes):
    """{key: value} of the `reglage` table -> {(name, space or None): value}, without the unknown names and the values
    this version does not accept."""
    sortie = {}
    for k, valeur in lignes.items():
        nom, _, espace = k[len(PREFIXE):].partition("@")
        reglage = PAR_NOM.get(nom) if k.startswith(PREFIXE) else None
        if reglage is None or (espace and not reglage.ini_espace):
            continue
        try:
            sortie[(nom, espace or None)] = analyser(reglage, valeur)
        except ValueError:
            continue
    return sortie


# ---------------------------------------------------------------- assistant.ini
def vers_ini(reglage, valeur):
    if reglage.type == "hours":
        return tuple(valeur.split("-"))
    return (JOURS[valeur],) if reglage.type == "days" else (valeur,)


def _section_espace(espace):
    return "espace." + espace


def espaces_declares(conf):
    return [s.partition(".")[2] for s in conf.sections() if s.startswith("espace.")]


def lire_ini(conf, reglage, espace=None):
    """What `assistant.ini` (built-in values included) says of a setting, as it is shown; None when it says nothing."""
    if reglage.ini is None:
        return None
    section, cles = reglage.ini
    valeurs = [conf.get(section, c, fallback="") for c in cles]
    if espace:
        propres = [conf.get(_section_espace(espace), c, fallback="").strip() for c in reglage.ini_espace]
        if not any(propres):
            return None
        valeurs = [p or v for p, v in zip(propres, valeurs)]
    if not all(v.strip() for v in valeurs):
        return None
    if reglage.type == "days":
        return "mon-sun" if valeurs[0].strip().lower() in _FAUX else "mon-fri"
    texte = "-".join(v.strip() for v in valeurs)
    try:
        return analyser(reglage, texte)
    except ValueError:
        return texte


def appliquer(conf, poses):
    """A copy of the configuration with the set values laid over it. A value set without a space holds for every space
    but those with their own set value: what the file says of the other spaces, and of the accounts of a space whose value
    is set, gives way. A space that is no longer declared is left out."""
    conf = copy.deepcopy(conf)
    for reglage in REGLAGES:
        for section in conf.sections() if reglage.ini_espace else ():
            nature, _, slug = section.partition(".")
            if nature not in ("espace", "compte"):
                continue
            espace = slug if nature == "espace" else (conf.get(section, "espace", fallback="") or "defaut").strip()
            if (reglage.nom, None) in poses or (reglage.nom, espace) in poses:
                for c in reglage.ini_espace:
                    conf.remove_option(section, c)
    for (nom, espace), valeur in poses.items():
        reglage = PAR_NOM[nom]
        if reglage.ini is None:
            continue
        section, cles = (_section_espace(espace), reglage.ini_espace) if espace else reglage.ini
        if not conf.has_section(section):
            if espace:
                continue
            conf.add_section(section)
        for c, v in zip(cles, vers_ini(reglage, valeur)):
            conf.set(section, c, v)
    return conf


def lignes(conf, poses):
    """The settings as `setting list` shows them: (setting, space or None, value, origin), one line per setting, plus one
    per space that has its own value. `conf`: the configuration as the file gives it. Origin: `set`, `assistant.ini`,
    `default`."""
    sortie, en_service = [], appliquer(conf, poses)
    for r in REGLAGES:
        general = lire_ini(conf, r) or r.defaut
        if (r.nom, None) in poses:
            sortie.append((r, None, poses[(r.nom, None)], "set"))
        else:
            sortie.append((r, None, general, "default" if general == r.defaut else "assistant.ini"))
        for espace in espaces_declares(conf) if r.ini_espace else ():
            if (r.nom, espace) in poses:
                sortie.append((r, espace, poses[(r.nom, espace)], "set"))
            else:
                propre = lire_ini(en_service, r, espace)
                if propre is not None:
                    sortie.append((r, espace, propre, "assistant.ini"))
    return sortie


# ---------------------------------------------------------------- values in use
_POSES = {}


def configurer(poses=None):
    """The set values in use; None = none."""
    global _POSES
    _POSES = dict(poses or {})


def entier(nom):
    """The value in use of a whole-number setting that has no place in `assistant.ini`."""
    return int(_POSES.get((nom, None), PAR_NOM[nom].defaut))
