"""A text cut into passages, one vector each: a vector of a whole text says nothing of what one of its lines says. Pure.

A cut falls on an empty line, a list item, the end of a sentence, and in the middle of a long sentence only when nothing
else will do. A short piece joins its neighbour. The title (the subject of a mail, the name of a note…) goes in front of
each passage, so that a line read alone still says what it is about.
"""
import re

VERSION = 1                 # raised when the cut changes: the passages are made again
TAILLE = 350                # a passage, title left out
COURT = 60                  # under this, a piece joins the one before it
_BLOC = re.compile(r"\n\s*\n|\n(?=[ \t]*(?:[-–•*·‣▪o]|\d{1,2}[.)])[ \t\xa0])")
_FIN = re.compile(r"(?<=[.!?…;])\s+|\n")


def _espaces(t):
    return re.sub(r"\s+", " ", t).strip()


def _couper(bloc):
    """A block cut at the ends of sentences, each piece as long as it can be under TAILLE."""
    sortie, courant = [], ""
    for phrase in _FIN.split(bloc):
        phrase = _espaces(phrase)
        while len(phrase) > TAILLE:             # one endless sentence: at a space
            if courant:
                sortie.append(courant)
                courant = ""
            k = phrase.rfind(" ", TAILLE // 2, TAILLE)
            k = k if k > 0 else TAILLE
            sortie.append(phrase[:k].strip())
            phrase = phrase[k:].strip()
        if courant and len(courant) + 1 + len(phrase) > TAILLE:
            sortie.append(courant)
            courant = phrase
        else:
            courant = (courant + " " + phrase).strip()
    return sortie + ([courant] if courant else [])


def decouper(texte):
    """The passages of a text, in order, without its title."""
    sortie = []
    for bloc in _BLOC.split(texte or ""):
        bloc = bloc.strip()
        if not bloc:
            continue
        for x in _couper(bloc) if len(bloc) > TAILLE else [_espaces(bloc)]:
            if sortie and (len(sortie[-1]) < COURT or len(x) < COURT) and len(sortie[-1]) + 1 + len(x) <= TAILLE:
                sortie[-1] += " " + x
            else:
                sortie.append(x)
    return sortie
