"""Notification echoes (visum#69), pure.

A chat platform also mails a notification for a message Visum already collected from the chat itself ("X sent a
message", "X mentioned you", missed-activity summaries). Stored as an ordinary mail, it looks like an unanswered message
from X when one reads the mail channel alone.

- **Recognition** (`echo`): a mail from a known notification sender of a platform whose chats Visum collects (first
  Microsoft Teams). The person comes from the subject ("X sent a message", English or French) or from the sender name
  ("X in Teams"); the excerpt is the first line of the body.
- **Matching** (`trouver_original`): a collected chat message of that platform, received from `FENETRE_AVANT` before
  the mail to `FENETRE_APRES` after it, whose text starts with the excerpt, from the same person when the mail names
  one. The closest one in time wins. No match: the mail stays an ordinary message.
- **Partial reading** (`indice_lecture_partielle`): a reading filtered on some channels, while the same person has a
  more recent exchange elsewhere.

Nothing is written: the link is derived at read time, like the processing state (#24).
"""
import re
import unicodedata
from datetime import timedelta

from . import temps

EXPEDITEURS_NOTIFICATION = {"teams": ("no-reply@teams.mail.microsoft", "noreply@email.teams.microsoft.com")}
CANAUX_PLATEFORME = {"teams": ("chat_1a1", "chat_groupe", "canal_equipe")}
FENETRE_AVANT = timedelta(hours=24)        # a missed-activity mail can come hours after the chat message
FENETRE_APRES = timedelta(minutes=10)      # clocks of the two services may differ a little
EXTRAIT_MAX = 30                           # letters and digits of the excerpt compared to the chat text
EXTRAIT_MIN = 2
EXTRAIT_SANS_NOM = 8                       # a summary names nobody: a longer excerpt is required

# Subjects that name the person (English and French, as the platform writes them); a summary names nobody.
_SUJETS_PERSONNE = tuple(re.compile(p, re.I) for p in (
    r"^(?P<nom>.+?) sent (?:you )?(?:a message|\d+ messages)\b",
    r"^(?P<nom>.+?) (?:mentioned you|mentioned everyone|replied)\b",
    r"^(?P<nom>.+?) a envoyé (?:un message|\d+\s+messages)\b",  # fr-data
    r"^(?P<nom>.+?) (?:vous a mentionné|a mentionné|mentionné tout le monde|a répondu)\b",  # fr-data
))
_NOM_EXPEDITEUR = re.compile(r"^(?P<nom>.+?) (?:in|dans) (?:Microsoft )?Teams$", re.I)  # fr-data
# A summary's sender name ("You have new activity in Teams") names nobody.
_NOMS_RECAP = re.compile(r"^(?:you have|you've got|new activity|vous avez|nouvelle activit)", re.I)  # fr-data
# An email-security gateway may wrap the body in a banner (Proofpoint markers): the excerpt stops there.
_BANNIERE = re.compile(r"zjqcmqryfpfpt", re.I)


def normaliser(texte):
    """Lower case, no accents, single spaces (pure)."""
    t = unicodedata.normalize("NFKD", str(texte or ""))
    t = "".join(c for c in t if not unicodedata.combining(c)).lower()
    return re.sub(r"\s+", " ", t).strip()


def squelette(texte):
    """Letters and digits only, lower case, no accents (pure): the chat text and its notification differ in spaces,
    punctuation, emoji and invisible characters, never in words."""
    return "".join(c for c in normaliser(texte) if c.isalnum())


def plateforme_notification(adresse):
    """The platform whose notification sender this address is, or None (pure)."""
    a = (adresse or "").strip().lower()
    return next((p for p, adresses in EXPEDITEURS_NOTIFICATION.items() if a in adresses), None)


def nom_notifie(objet, auteur_nom):
    """The person a notification is about: from the subject, else from the sender name ("X in Teams"); None for a
    summary that names nobody (pure)."""
    for motif in _SUJETS_PERSONNE:
        m = motif.match((objet or "").strip())
        if m and m.group("nom").strip().lower() not in ("you", "vous"):  # fr-data
            return m.group("nom").strip()
    m = _NOM_EXPEDITEUR.match((auteur_nom or "").strip())
    if not m or _NOMS_RECAP.match(m.group("nom").strip()):
        return None
    return m.group("nom").strip()


def extrait(corps):
    """The first non-empty line of a notification body as a `squelette`, cut to `EXTRAIT_MAX`, or None (pure). A
    security banner ends the search: what follows is not the message."""
    for ligne in str(corps or "").splitlines():
        if _BANNIERE.search(ligne):
            return None
        n = squelette(ligne)
        if len(n) >= EXTRAIT_MIN:
            return n[:EXTRAIT_MAX]
    return None


def echo(message):
    """{plateforme, nom, extrait} when `message` (auteur_mail, objet, auteur_nom, corps_texte) is a notification mail
    of a platform whose chats are collected, else None (pure). A notification without an excerpt cannot be matched."""
    plateforme = plateforme_notification(message.get("auteur_mail"))
    if not plateforme:
        return None
    ex = extrait(message.get("corps_texte"))
    if not ex:
        return None
    return {"plateforme": plateforme, "nom": nom_notifie(message.get("objet"), message.get("auteur_nom")), "extrait": ex}


def fenetre(recu_le):
    """(from, to) UTC ISO of the chat messages an echo received at `recu_le` may repeat (pure)."""
    t = temps.analyser(recu_le)
    return temps.vers_utc_iso(t - FENETRE_AVANT), temps.vers_utc_iso(t + FENETRE_APRES)


def _meme_personne(nom, auteur_nom):
    if not nom:
        return True
    a, b = set(normaliser(nom).split()), set(normaliser(auteur_nom).split())
    return bool(a) and (a <= b or b <= a) and bool(b)


def trouver_original(info, recu_le, candidats):
    """Id of the collected chat message the echo `info` (from `echo`) repeats, or None (pure). `candidats`: chat
    messages (id, canal_type, recu_le, auteur_nom, corps_texte)."""
    if not info or (not info["nom"] and len(info["extrait"]) < EXTRAIT_SANS_NOM):
        return None
    debut, fin = fenetre(recu_le)
    t = temps.analyser(recu_le)
    types = CANAUX_PLATEFORME.get(info["plateforme"], ())
    choisis = []
    for c in candidats:
        if c.get("canal_type") not in types or not c.get("recu_le") or not (debut <= c["recu_le"] <= fin):
            continue
        if not squelette(c.get("corps_texte")).startswith(info["extrait"]):
            continue
        if not _meme_personne(info["nom"], c.get("auteur_nom")):
            continue
        choisis.append((abs((temps.analyser(c["recu_le"]) - t).total_seconds()), c["id"]))
    return min(choisis)[1] if choisis else None


def indice_lecture_partielle(tous, retenus):
    """A filtered reading (`retenus` ⊂ `tous`, metadata with id, recu_le, canal_type) misses a more recent exchange
    with the same person: the newest message outside the filter, when it is newer than every retained one, else None
    (pure). Informs only: the filtered reading is not refused."""
    ids = {m["id"] for m in retenus}
    dehors = [m for m in tous if m["id"] not in ids and m.get("recu_le")]
    if not dehors:
        return None
    plus_recent = max(dehors, key=lambda m: (m["recu_le"], m["id"]))
    dernier_retenu = max((m.get("recu_le") or "" for m in retenus), default="")
    if plus_recent["recu_le"] <= dernier_retenu:
        return None
    return {"id": plus_recent["id"], "canal_type": plus_recent.get("canal_type"), "recu_le": plus_recent["recu_le"]}
