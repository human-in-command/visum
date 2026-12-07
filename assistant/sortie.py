"""Noms de la sortie (pur) : clés et valeurs d'énumération toujours en anglais.

Le code et la base gardent leurs noms internes (français) ; la traduction se fait ici, au moment d'écrire la réponse
(`--json` comme texte). Il n'y a pas de secours vers les noms internes.

- Clés : table `keys` de `locales/names.json`. Une clé sans traduction reste telle quelle. Si deux clés d'un même objet
  donnent le même nom anglais, la seconde garde son nom interne (aucune donnée n'est écrasée).
- Valeurs : seulement sous une clé d'énumération connue (`enum_keys` : états, statuts, codes de refus, modes…) et
  seulement si la valeur est un nom connu (`values`) ; jamais un texte libre.
"""
from . import i18n


def _valeur(v):
    if isinstance(v, str):
        return i18n.noms("values").get(v, v)
    if isinstance(v, list):
        return [_valeur(x) for x in v]
    return v


def traduire(objet):
    """Copie de `objet` avec les clés (et les valeurs d'énumération) en anglais."""
    if isinstance(objet, dict):
        cles = i18n.noms("keys")
        enums = i18n.noms("enum_keys")
        rendu = {}
        for k, v in objet.items():
            v_en = traduire(v)
            if isinstance(k, str) and k in enums:
                v_en = _valeur(v_en)
            k_en = cles.get(k, k) if isinstance(k, str) else k
            if k_en in rendu:          # collision : on garde le nom interne plutôt que d'écraser
                k_en = k
            rendu[k_en] = v_en
        return rendu
    if isinstance(objet, (list, tuple)):
        return [traduire(v) for v in objet]
    return objet


def nom_commande(nom):
    """« preflight ouvrir » -> « preflight open »."""
    return " ".join(i18n.nom_en("commands", m) for m in (nom or "").split())


def enveloppe(sortie):
    """L'enveloppe d'une réponse en anglais : `command`, `data`, `warnings`, `refusal(s)`, `error`."""
    rendu = traduire(sortie)
    for cle in ("command", "commande"):
        if isinstance(rendu.get(cle), str):
            rendu[cle] = nom_commande(rendu[cle])
    return rendu
