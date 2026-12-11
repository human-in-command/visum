"""The quoted end of a mail, left out of a reading when it is certain. Pure.

Two things are required, or the whole text is shown:
  1. a sure mark: the first complete Outlook header (From / Sent / To / Subject, or in French), with new words before it;
  2. a proof: all that follows, down to the last word, is word for word an earlier mail of the same conversation, which
     the database holds. An answer written inside the quote, an added word, sign, link or image, a cut quote: the texts
     differ, and nothing is left out. One exception: a text cut short at collection, whose quote is the beginning.
A forward is never cut: what it carries is the point.
"""
import re
import unicodedata

_ETIQUETTE = r"[ \t\xa0]*:"
_DE = re.compile(r"\b(?:De|From)" + _ETIQUETTE, re.I)
# what must follow, in that order, each within so many characters (recipients can be many)
_SUITE = [(re.compile(r"\b%s%s" % (mots, _ETIQUETTE), re.I), portee) for mots, portee in
          ((r"(?:Envoyé|Sent|Date)", 300), (r"(?:À|To)", 200), (r"(?:Objet|Subject|Sujet)", 4000))]  # fr-data
_TRANSFERT = re.compile(r"(?:^|:)\s*(?:tr|fw|fwd|wg|transf\w*)\s*:", re.I)
_PREFIXES = re.compile(r"^\s*(?:(?:re|ré|réf|aw)\s*:\s*)+", re.I)  # fr-data
_IMAGE = re.compile(r"\[image[^\]]*\]", re.I)
_LIEN = re.compile(r"<?(?:https?://|mailto:)\S+", re.I)
MAX_DE = 20                 # "From:" tried before giving up
MIN_DEBUT = 20              # words a quote cut short must hold to prove anything


def mots(texte):
    """What is compared: the words, and every sign that could be an answer ("?", "!", an emoji…); a link or an image
    counts as one, whatever its address."""
    t = _LIEN.sub("  ", _IMAGE.sub("  ", unicodedata.normalize("NFKC", texte or "")))
    courant, sortie = [], []
    for c in t.lower():
        if c.isalnum():
            courant.append(c)
            continue
        if courant:
            sortie.append("".join(courant))
            courant = []
        if c in "?!" or unicodedata.category(c) in ("So", "Sc"):
            sortie.append(c)
    if courant:
        sortie.append("".join(courant))
    return sortie


def est_transfert(objet):
    return bool(_TRANSFERT.search(objet or ""))


def entete(texte):
    """(start, end) of the first complete header, the end just after "Subject:", or None."""
    for n, de in enumerate(_DE.finditer(texte)):
        if n == MAX_DE:
            return None
        fin = de.end()
        for motif, portee in _SUITE:
            m = motif.search(texte, fin, fin + portee)
            if m is None:
                break
            fin = m.end()
        else:
            return de.start(), fin
    return None


def _apres_objet(texte, fin, objet_cite):
    """The words after the header: the subject line taken off, or the subject itself when the text has no lines."""
    ligne, _, reste = texte[fin:].partition("\n")
    sortie = [mots(reste)]
    tout = mots(texte[fin:])
    nu = mots(_PREFIXES.sub("", objet_cite or ""))
    for objet in (mots(objet_cite), nu, ["re"] + nu, ["ré"] + nu):  # fr-data
        if tout[:len(objet)] == objet:
            sortie.append(tout[len(objet):])
    return sortie


def _debut_de(court, entier):
    """Whether `court` is the beginning of `entier`, its last word perhaps cut."""
    n = len(court) - 1
    return MIN_DEBUT <= n < len(entier) and court[:n] == entier[:n] and entier[n].startswith(court[n])


def trouver(texte, objet, precedents, coupe=False):
    """(where the quote starts in `texte`, the id of the mail it repeats), or None: show everything.
    `precedents`: earlier mails of the same conversation [{id, objet, corps_texte}]. `coupe`: the text was cut short at
    collection, so its quote has no end: the beginning of the earlier mail is the proof."""
    if not texte or not precedents or est_transfert(objet):
        return None
    trouve = entete(texte)
    if trouve is None or not mots(texte[:trouve[0]]):
        return None
    debut, fin = trouve
    for p in precedents:
        attendu = mots(p["corps_texte"])
        cites = _apres_objet(texte, fin, p["objet"])
        if attendu and (attendu in cites or (coupe and any(_debut_de(x, attendu) for x in cites))):
            return debut, p["id"]
    return None
