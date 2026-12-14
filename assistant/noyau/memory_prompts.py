"""Memory prompts: the trailing block of `wakeup close` and of a send. Pure: the order, the omission, the line shapes.

Four keys, in this order: people still to qualify, durable facts or notes still missing since the start of the
exchange, messages still without a topic, waiting messages still without a dated follow-up. An empty key is left out;
when everything is empty the block itself is left out. Every line is built only from measured state (who is in the
exchange, what is already recorded, what date is already set): no text is read, nothing is guessed.
"""

from .. import i18n

CLES = ("unqualified_people", "durable_facts", "unlinked_topic", "dated_follow_up")


def assembler(unqualified_people=(), durable_facts=(), unlinked_topic=(), dated_follow_up=()):
    """The block: the non-empty keys, in the order of `CLES`, or None when there is nothing to prompt."""
    valeurs = {"unqualified_people": unqualified_people, "durable_facts": durable_facts,
               "unlinked_topic": unlinked_topic, "dated_follow_up": dated_follow_up}
    bloc = {}
    for cle in CLES:
        if valeurs[cle]:
            bloc[cle] = list(valeurs[cle])
    return bloc or None


def ligne_non_qualifiee(personne_id, nom, slug):
    """One person still to qualify, with the exact commands (`person:<id>`)."""
    return i18n.m("msg.memory_prompts.unqualified_person", id=personne_id, nom=nom, slug=slug)


def ligne_non_qualifiee_brute(adresse):
    """One raw address with no person record yet, with the commands to qualify it."""
    return i18n.m("msg.memory_prompts.unqualified_raw", adresse=adresse)


def ligne_fait_durable(personne_id, nom, slug):
    """One person with no durable fact or note since the start of the exchange (`person:<id>`)."""
    return i18n.m("msg.memory_prompts.durable_fact", id=personne_id, nom=nom, slug=slug)


def ligne_sujet_manquant(message_id, sujets_connus=()):
    """One message without a topic, naming the topics already seen here when there are any."""
    if sujets_connus:
        return i18n.m("msg.memory_prompts.unlinked_topic_known", id=message_id,
                      sujets=", ".join(sujets_connus))
    return i18n.m("msg.memory_prompts.unlinked_topic", id=message_id)


def ligne_sujet_preflight():
    """A send whose pre-flight declared no topic (`sujet_id` free): frame the topic first."""
    return i18n.m("msg.memory_prompts.unlinked_topic_preflight")


def ligne_relance(message_id, statut_en):
    """One waiting message with no dated follow-up yet, with the exact qualifying command."""
    return i18n.m("msg.memory_prompts.dated_follow_up", id=message_id, statut=statut_en)
