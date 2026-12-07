"""Détecteur de français (pur), avec ou sans accents : sert au garde-fou de l'export et aux tests.

Un texte est jugé français s'il porte un caractère accentué ou un guillemet français, ou au moins deux mots outils
français distincts (« le », « des », « sans »…), ou un mot français sans équivalent anglais courant (« introuvable »,
« attendu »…). Les noms entre accents graves (`x`) et les placeholders ({x}, %s) sont ignorés.
"""
import re

# fr-data
ACCENTS = re.compile(r"[éèêëàâäîïôöùûüçœÉÈÊËÀÂÄÎÏÔÖÙÛÜÇŒ«»]")
# fr-data : mots français reconnus par le détecteur
MOTS_OUTILS = frozenset("""
le la les un une des du au aux ce cet cette ces est sont sans avec pour dans sur pas ne ni ou et que qui quoi
dont leur leurs nous vous ils elles deja aucun aucune jamais rien seulement depuis selon
chaque puis donc mais encore toujours trop tres peut doit faut avoir etre fait faire tous toutes tout toute
""".split())
# fr-data
MOTS_FRANCAIS = frozenset("""
introuvable introuvables attendu attendue attendus illisible illisibles inconnu inconnue inconnus refusee
manquant manquante manquants requis requise interdit interdite interdits invalide invalides reessayer
utiliser verifier absente erreur lecture ecriture echec reussi envoye envoyee
""".split())
_IGNORE = re.compile(r"`[^`]*`|\{[^}]*\}|%[-#0 +]*\d*(?:\.\d+)?[sdifr]|--[a-z0-9-]+|https?://\S+")
_MOT = re.compile(r"\w+(?:'[a-zA-Z]+)?")
_SQL = re.compile(r"^\s*(?:SELECT|INSERT|UPDATE|DELETE|CREATE|WITH|ALTER|DROP|PRAGMA|REPLACE)\b", re.IGNORECASE)
_CHIFFRE = re.compile(r"\d")


def raisons(texte):
    """Ce qui fait juger `texte` français (liste vide : rien)."""
    if not texte or not texte.strip() or _SQL.match(texte):
        return []
    if not re.search(r"\s", texte.strip()) and not ACCENTS.search(texte):
        return []          # un seul jeton sans accent (`erreur.preflight.introuvable`) : un identifiant
    nu = _IGNORE.sub(" ", texte)
    trouve = []
    if ACCENTS.search(nu):
        trouve.append("accent")
    # identifiants (snake_case, chiffres) : des noms, pas du texte ; un mot seul n'est pas une phrase
    mots = [m.lower() for m in _MOT.findall(nu) if "_" not in m and not _CHIFFRE.search(m)]
    if len(mots) < 2 and not trouve:
        return []
    elisions = [m for m in mots if re.match(r"^(?:l|d|n|qu|j|s|c)'[a-z]", m)]
    outils = {m for m in mots if m in MOTS_OUTILS}
    # « a », « on », « pas », « ne »… ambigus seuls : il en faut deux distincts, sauf élision
    if len(outils) >= 2:
        trouve.append("function words: " + ", ".join(sorted(outils)))
    if elisions:
        trouve.append("elision: " + ", ".join(sorted(set(elisions))))
    propres = sorted({m for m in mots if m in MOTS_FRANCAIS})
    if propres:
        trouve.append("words: " + ", ".join(propres))
    return trouve


def est_francais(texte):
    return bool(raisons(texte))
