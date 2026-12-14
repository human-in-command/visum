"""The `to_know` block: what the agent should have in mind before acting. Pure: the choices, the order and the cuts; the
reading is done by `services_brief.py`.

Seven parts, in this order, an empty one left out: the people, the rules, the general rules already applied (one
compact line), the state, what may have been forgotten, the one rule to check, what may be useful. A cut part says so,
with the command that gives the rest.
"""
from .. import i18n

PARTIES = ("personnes", "regles", "general_rules_applied", "etat", "oublis", "a_verifier", "utile")
MAX_PERSONNES = 5
MAX_GENERALES = 7
MAX_RESULTATS = 3
MAX_SUJETS = 4
MAX_MESSAGES = 3
EXTRAIT = 160               # characters kept of a message, of a note
EXTRAIT_COURT = 80          # `brief`: of a search result
CLES_BREF = ("id", "nom", "fonction", "consignes")      # `brief`: what is said of the people after the first one
JOURS_RENDEZ_VOUS = 7
JOURS_A_DEUX = 10           # a meeting of two a message may change


def assembler(parties, coupes=()):
    """The block: the parts that hold something, in the order of `PARTIES`, then the lines saying what was cut."""
    bloc = {p: parties[p] for p in PARTIES if parties.get(p)}
    coupes = [c for c in coupes if c]
    if coupes:
        bloc["coupes"] = coupes
    return bloc


def ligne_regles_generales(ids):
    """The one compact line naming the general rules already applied (their ids), or None when there are none."""
    ids = list(ids or ())
    if not ids:
        return None
    return i18n.m("msg.a_savoir.general_rules_applied", ids=", ".join("#%d" % i for i in ids))


def personnes_en_bref(fiches):
    """`brief`: everything about the first person, and only who the others are, with what the owner asked about them."""
    return [f if n == 0 else {k: f[k] for k in CLES_BREF if k in f} for n, f in enumerate(fiches)]


def etat_sans_repeter(etat, ids):
    """`brief`: the state, without the words of a message shown elsewhere in the answer (`ids`), or twice in it."""
    vus, sortie = set(ids), {}
    for cle, v in etat.items():
        if isinstance(v, dict) and v.get("message_id") is not None and not cle.startswith("proposition_"):
            if v["message_id"] in vus:
                v = {k: x for k, x in v.items() if k not in ("extrait", "auteur")}
            vus.add(v["message_id"])
        sortie[cle] = v
    return sortie


def couper(elements, maximum):
    """(the first `maximum` elements, how many are left out)."""
    elements = list(elements)
    return elements[:maximum], max(0, len(elements) - maximum)


def ordre_personnes(auteur_id, ids):
    """The author of the message first, then the others, each once."""
    return list(dict.fromkeys(([auteur_id] if auteur_id in ids else []) + list(ids)))


def oublis(sujet_absent=False, sujets_connus=(), message_id=None, pieces=(), ticket_absent=False, a_lister=None):
    """What may have been forgotten, one line each with its command: the topic first (without it, the rules of a topic
    never show), then the unread files, then the missing ticket. `sujets_connus`: slugs of the person or conversation.
    `a_lister`: the sentence about attachments nobody listed yet."""
    lignes = []
    if sujet_absent:
        commande = i18n.m("msg.a_savoir.topic_of_message", id=message_id) if message_id is not None else "`--topic SLUG`"
        connus, reste = couper(sujets_connus, MAX_SUJETS)
        lignes.append(i18n.t("msg.a_savoir.no_topic_known", commande=commande,
                             sujets=", ".join(connus) + (", …" if reste else "")) if connus
                      else i18n.t("msg.a_savoir.no_topic", commande=commande))
    if pieces:
        lignes.append(i18n.m("msg.a_savoir.unread_files", n=len(pieces), ids=", ".join(str(i) for i in pieces)))
    if a_lister:
        lignes.append(a_lister)
    if ticket_absent:
        lignes.append(i18n.m("msg.a_savoir.no_ticket", id=message_id))
    return lignes


def ticket_absent(projet, tickets):
    """A topic followed in a tracker, and no ticket noted on the message or its case."""
    return bool(projet) and not any(tickets)


def carte(messages, reponse):
    """The card to show the owner: each message received, word for word, then the proposed reply.
    `messages`: [{auteur, quand, texte, pieces}], oldest first."""
    blocs = []
    for m in messages:
        lignes = [i18n.t("msg.a_savoir.card_received", auteur=m["auteur"], quand=m["quand"])]
        lignes += [("> " + l).rstrip() for l in (m["texte"] or "").splitlines()]
        if m.get("pieces"):
            lignes.append(i18n.t("msg.a_savoir.card_files", noms=", ".join(m["pieces"])))
        blocs.append("\n".join(lignes))
    blocs.append(i18n.t("msg.a_savoir.card_reply") + "\n" + reponse)
    return "\n\n".join(blocs)
