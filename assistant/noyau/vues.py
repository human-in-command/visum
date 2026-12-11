"""What the two views of `brief` (`--today`, `--meeting`) keep of what they read. Pure: Visum gathers, the agent sorts."""
import difflib
import re

from . import recherche

RESSEMBLANCE = 0.75         # of two spellings, from 0 to 1
POINTS = 8                  # open points of the day
LISTE = 3                   # of each shorter list
ATTENTE = 5                 # conversations where the owner waits for the others, the latest
REUNIONS = 12               # meetings of the day
REGLES = 5
DOSSIERS = 5
URGENCES = 8
PASSES_EN_PANNE = 3         # passes of a source failed in a row
RAISONS_DOSSIER = ("late", "today", "waiting")
PERSONNES = 6               # people whose exchanges a meeting shows
PRESENTS = 12               # names
MOTS = 40                   # of a message of someone else
MOTS_TITULAIRE = 25         # of the owner's own
MESSAGES_PROCHES = 5        # of the organiser, or of the other person of a meeting of two, and as many of the owner's
JOURS_PROCHES = 7
JOURS_AUTRES = 30           # of the others: the last message, when it is not older


SEUIL_MOTS = 0.6            # of the weight of the words of X: a text that says as much is about X
DISCUSSIONS = 5             # of a topic
MEILLEURES = 2              # of them, those that say it best; the others, those that said it last
FILS_SENS_UNIQUE = 3        # mails nobody ever answered, in as many conversations: an automated sender
PEU = 2                     # so few conversations: more of each
MESSAGES_PEU = 5
MESSAGES_BEAUCOUP = 2
MOTS_BEAUCOUP = 30
TRACES = 4                  # cases, notes, log entries


def premiers_mots(texte, n=MOTS):
    """The first `n` words of a text, on one line, `…` when there are more."""
    mots = (texte or "").split()
    if len(mots) == n + 1 and mots[-1] == "…":          # cut already
        return " ".join(mots)
    return " ".join(mots[:n]) + (" …" if len(mots) > n else "")


def couper(elements, maximum):
    """(the first `maximum`, how many are left out)."""
    elements = list(elements)
    return elements[:maximum], max(0, len(elements) - maximum)


def en_panne(erreurs, avertissement):
    """Whether a source is failing: its last passes (`erreurs`, the latest first) all ended in an error, which is not a
    mere warning (`avertissement`: how those begin)."""
    return len(erreurs) >= PASSES_EN_PANNE and all(e and not e.startswith(avertissement) for e in erreurs)


def raison_dossier(etat, echeance, maintenant):
    """Why an open case is to be seen today: `late`, `today` or `waiting` (for the owner); None when it is not. Local
    times."""
    if echeance and echeance[:10] <= maintenant[:10]:
        return "today" if echeance[:10] == maintenant[:10] else "late"
    return "waiting" if etat == "attente_titulaire" else None


def autour(texte, dit, n):
    """`n` words of a text, around the first place where `dit(words)` holds; its beginning when it holds nowhere."""
    mots = (texte or "").split()
    for i in range(0, max(1, len(mots) - n + 1)):
        if dit(" ".join(mots[i:i + n])):
            debut = min(i + n // 3, max(0, len(mots) - n)) if i else 0
            return ("… " if debut else "") + premiers_mots(" ".join(mots[debut:]), n)
    return premiers_mots(texte, n)


def noms_proches(texte, noms):
    """The names that look like `texte`, three at most, the closest first: a name misheard or misspelt."""
    voulu, notes = recherche.sans_accent(texte), {}
    for nom in noms:
        n = recherche.sans_accent(nom)
        for essai in (n, *(m for m in re.findall(r"\w+", n) if len(m) >= 4)):
            m = difflib.SequenceMatcher(None, voulu, essai)
            if m.real_quick_ratio() >= RESSEMBLANCE and m.ratio() >= RESSEMBLANCE:
                notes[essai] = max(notes.get(essai, 0), m.ratio())
    return sorted(notes, key=lambda n: (-notes[n], n))[:LISTE]


def choisir(surs, trouves, recentes=()):
    """(the conversations to show, how many are left out): those known to be about it, then of those the search found, the
    best and the ones that said it last. Ids; `trouves`: the best first; `recentes`: the same, the latest first."""
    surs, trouves = list(dict.fromkeys(surs)), [i for i in dict.fromkeys(trouves) if i not in surs]
    ordre = trouves[:MEILLEURES] + [i for i in recentes if i in trouves] + trouves
    return couper(dict.fromkeys(surs + ordre), DISCUSSIONS)


def au_coeur(choix, trouves, directes=()):
    """The conversations shown at more length: all of them when they are few; else the ones that hold half of the messages
    found, and the direct ones with the person asked about. `trouves`: the conversation of each message found."""
    if len(choix) <= PEU:
        return set(choix)
    return {i for i in choix if i in directes or (trouves and trouves.count(i) * 2 >= len(trouves))}


def ordre_presents(presents, organisateur, ouverts):
    """The people of a meeting, in the order their exchanges are shown: the organiser, then those something is open
    with, then the others as they come. `presents`: ids; `ouverts`: ids."""
    return sorted(dict.fromkeys(presents), key=lambda i: (i != organisateur, i not in ouverts))


def derniers_echanges(messages, proche, depuis, vus=()):
    """The messages to show of someone, oldest first. `messages`: theirs and the owner's to them, oldest first [{id,
    recu_le, du_titulaire, direct}], since `depuis` at most. `proche` (the organiser, or a meeting of two): the last five of each
    side, those of their own chat first: that is where a meeting is put off. Else the last one, whoever wrote it."""
    messages = [m for m in messages if m["id"] not in vus and m["recu_le"] >= depuis]
    if not proche:
        return messages[-1:]
    gardes = set()
    for cote in (False, True):
        siens = [m for m in messages if m["du_titulaire"] is cote]
        gardes.update(m["id"] for m in sorted(siens, key=lambda m: m["direct"])[-MESSAGES_PROCHES:])
    return [m for m in messages if m["id"] in gardes]
