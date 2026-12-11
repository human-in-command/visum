"""Drafts the owner has not decided: which ones an answer has overtaken, and `proposal drop`, which puts one away.

Visum states a fact (someone answered in the conversation since) and never closes a draft: the agent does.
"""
from . import i18n
from .erreurs import ErreurUsage
from .noyau import depot, regles
from .services_memoire import p

CANAUX_GROUPE = ("chat_groupe", "canal_equipe")
RAISON = "proposal_dropped"


def depuis(reponses, cree_le):
    """The latest of `reponses` [{par, le}] after the draft was written, or None (pur)."""
    apres = [r for r in reponses if r["le"] > cree_le]
    return max(apres, key=lambda r: r["le"]) if apres else None


def reponse_depuis(con, prop):
    """What the owner, or the agent for them, sent in the conversation after this draft: {par, le}, or None. The sends
    count too: the collection may not have seen them yet."""
    if prop.get("canal_id") is None:
        return None
    lignes = depot.tous(con, "SELECT COALESCE(emetteur,'titulaire') AS par, MAX(recu_le) AS le FROM message WHERE "
                             "canal_id=? AND (emetteur IN ('titulaire','assistant','assistant_presume') OR (emetteur IS "
                             "NULL AND de_titulaire=1)) GROUP BY 1", (prop["canal_id"],))
    lignes += depot.tous(con, "SELECT 'assistant' AS par, le FROM envoi WHERE canal_id=? AND simule=0 AND type IN "
                              "('message','mail') AND proposition_id IS NOT ? AND ((http IS NULL AND ref_message IS NOT "
                              "NULL) OR http<300)", (prop["canal_id"], prop["id"]))
    return depuis(lignes, prop["cree_le"])


def etat(con, prop):
    """(is this draft overtaken?, the line that says so or None). In a group the fact is said without a conclusion."""
    r = reponse_depuis(con, prop)
    if r is None:
        return False, None
    canal = depot.un(con, "SELECT type FROM canal WHERE id=?", (prop["canal_id"],)) or {}
    groupe = canal.get("type") in CANAUX_GROUPE
    return not groupe, i18n.m("msg.services_brouillon." + ("group" if groupe else "outdated"),
                              par=i18n.valeur(r["par"]), le=p(r["le"]), id=prop["id"])


def notes_de(con, canal_id):
    """The lines about the open drafts of a conversation that an answer followed."""
    lignes = [etat(con, x)[1] for x in depot.tous(
        con, "SELECT id, canal_id, cree_le FROM proposition WHERE canal_id=? AND etat='ouverte' AND action='propose' "
             "ORDER BY id", (canal_id,))]
    return [x for x in lignes if x]


def cmd_ranger(con, args, ctx):
    """Puts away the drafts nobody needs any more. It sends nothing and says nothing in the owner's name: no approval, no
    answer of theirs recorded, so the statistics of their decisions do not move."""
    from . import services_envoi as se
    props = [se._proposition(con, i) for i in dict.fromkeys(args["id"])]
    for prop in props:              # all of them or none
        if prop["etat"] != "ouverte" or prop["action"] != "propose":
            raise ErreurUsage(i18n.t("msg.services_envoi.decide_bad_state", id=prop["id"], etat=i18n.valeur(prop["etat"]),
                                     action=i18n.valeur(prop["action"])), code="etat_conflit")
    statut, sortie = args.get("messages") or "a_repondre", []
    with depot.transaction(con):
        for prop in props:
            depot.modifier(con, "proposition", prop["id"], {"etat": "abandonnee"}, par=ctx.par)
            if args.get("raison"):
                depot.historiser(con, "proposition", prop["id"], "abandon", None, args["raison"], ctx.par)
            ids = se.regler_messages(con, ctx, prop, statut, RAISON)
            sortie.append({"id": prop["id"], "etat": "abandonnee", **({"message_statut": statut, "ids": ids} if ids else {})})
    return sortie[0] if len(sortie) == 1 else {"propositions": sortie}


COMMANDES = [
    {"nom": "proposition abandonner", "aide": "put away drafts that are no longer wanted (nothing is sent, no approval "
                                              "needed)",
     "args": [("id", {"type": int, "nargs": "+"}),
              ("--messages", {"choices": ("clos", "a_repondre"),
                              "help": "what its messages become (default: back to handle)"}),
              ("--raison", {"help": "why, kept in the history"})], "fn": cmd_ranger},
]
