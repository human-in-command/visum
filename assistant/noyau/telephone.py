"""Normalisation téléphonique E.164 (pur, sans réseau ni base).

Configuré au chargement de `assistant.ini` via `[general] default_country_code` (vide par défaut : aucun indicatif
personnel n'est deviné). Toute ambiguïté, numéro court ou expéditeur alphanumérique est refusé (`NumeroInvalide`).
"""
import re

from .. import i18n

_INDICATIF = ""
_RE_INDICATIF = re.compile(r"^[1-9]\d{0,2}$")
_RE_CARACTERES = re.compile(r"^[\d+\s.\-()]+$")
_RE_ZERO_PARENTHESES = re.compile(r"^([\s.\-]*[1-9]\d{0,2}[\s.\-]*)\(\s*0\s*\)")
_RE_SEPARATEURS = re.compile(r"[\s.\-()]+")


class NumeroInvalide(ValueError):
    """Numéro de téléphone non normalisable en E.164 (format national sans indicatif, numéro court, alphanumérique…)."""


def _valider_indicatif(indicatif):
    brut = "" if indicatif is None else str(indicatif).strip()
    if not brut:
        return ""
    code = brut[1:] if brut.startswith("+") else brut
    if not _RE_INDICATIF.fullmatch(code):
        raise ValueError(i18n.t("msg.telephone.invalid_country_code", indicatif=indicatif))
    return code


def configurer(indicatif=""):
    """Pose l'indicatif pays par défaut (`"33"`, `"+33"`, `"1"`, `"39"`… ; vide = aucun). ValueError si invalide."""
    global _INDICATIF
    _INDICATIF = _valider_indicatif(indicatif)
    return _INDICATIF


def indicatif_defaut():
    """Indicatif pays par défaut en service (chiffres sans `+`, ou `""`)."""
    return _INDICATIF


def normaliser(texte, indicatif=None):
    """Normalise `texte` en E.164 (`"+<8..15 chiffres>"`), ou lève `NumeroInvalide` (pur).

    Règles :
    - ôte espaces, `.`, `-`, parenthèses (et `(0)` après un `+` ou `00`) ;
    - `00` en tête équivaut à `+` ;
    - toute lettre ou autre signe est refusé ;
    - après `+` : 8 à 15 chiffres, pas de `0` en tête ;
    - format national : indicatif obligatoire (`indicatif` ou `[general] default_country_code`) ;
      `0…` ôte un `0` (sauf l'indicatif `39` qui le garde) ; indicatif `1` : 10 chiffres ; sinon refus.
    """
    if not isinstance(texte, str):
        raise NumeroInvalide(i18n.t("msg.telephone.empty"))
    s = texte.strip()
    if not s:
        raise NumeroInvalide(i18n.t("msg.telephone.empty"))
    if not _RE_CARACTERES.fullmatch(s) or "+" in s[1:]:
        raise NumeroInvalide(i18n.t("msg.telephone.invalid_chars", texte=texte))

    if s.startswith("+"):
        reste = s[1:]
        international = True
    elif s.startswith("00"):
        reste = s[2:]
        international = True
    else:
        reste = s
        international = False

    if international:
        reste = _RE_ZERO_PARENTHESES.sub(r"\1", reste)
        chiffres = _RE_SEPARATEURS.sub("", reste)
        if not (8 <= len(chiffres) <= 15) or chiffres.startswith("0"):
            raise NumeroInvalide(i18n.t("msg.telephone.invalid_international", texte=texte))
        return "+" + chiffres

    try:
        code = _INDICATIF if indicatif is None else _valider_indicatif(indicatif)
    except ValueError as e:
        raise NumeroInvalide(str(e)) from e
    if not code:
        raise NumeroInvalide(i18n.t("msg.telephone.country_code_required", texte=texte))

    chiffres = _RE_SEPARATEURS.sub("", reste)
    if not chiffres:
        raise NumeroInvalide(i18n.t("msg.telephone.empty"))

    if code == "1":
        if len(chiffres) != 10 or chiffres.startswith("0"):
            raise NumeroInvalide(i18n.t("msg.telephone.invalid_national", texte=texte, indicatif=code))
        national = chiffres
    elif chiffres.startswith("0"):
        if code == "39":
            national = chiffres
        else:
            national = chiffres[1:]
            if not national or national.startswith("0"):
                raise NumeroInvalide(i18n.t("msg.telephone.invalid_national", texte=texte, indicatif=code))
    else:
        raise NumeroInvalide(i18n.t("msg.telephone.invalid_national", texte=texte, indicatif=code))

    complet = code + national
    if not (8 <= len(complet) <= 15):
        raise NumeroInvalide(i18n.t("msg.telephone.invalid_national", texte=texte, indicatif=code))
    return "+" + complet


def essayer(texte, indicatif=None):
    """Comme `normaliser`, mais rend `None` plutôt que de lever `NumeroInvalide`."""
    try:
        return normaliser(texte, indicatif=indicatif)
    except NumeroInvalide:
        return None
