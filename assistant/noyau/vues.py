"""What the two views of `brief` (`--today`, `--meeting`) keep of what they read. Pure: Visum gathers, the agent sorts."""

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


def premiers_mots(texte, n=MOTS):
    """The first `n` words of a text, on one line, `…` when there are more."""
    mots = (texte or "").split()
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
