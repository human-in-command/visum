"""Follow-ups: a message is settled, and something is left to do at a date. The agent declares it in one gesture
(`message qualify ID --status closed --retry DATE --todo "…" --ticket T`); the checkpoint brings it back from that day
until `--retry none`. Only a declared follow-up comes back: an old retry date left on a closed message does not.

Kept without a column of its own: the date in `message.echeance_relance`, what is to be done in `journal`, and the link
between the two in `historique` (message, `suite`).
"""
from datetime import timedelta

from . import i18n
from .erreurs import ErreurUsage
from .noyau import depot, lecture, temps
from .services_memoire import TYPE_LIEN_DEFAUT, p

REGLES = ("clos", "ignore", "envoye")       # the statuses `due_retries` leaves out
CHAMP = "suite"

SQL = """SELECT m.id, m.canal_id, m.auteur_nom, m.echeance_relance, c.titre, j.titre AS a_faire, j.ticket
    FROM message m JOIN canal c ON c.id=m.canal_id
    JOIN historique h ON h.id=(SELECT MAX(id) FROM historique WHERE table_nom='message' AND ligne_id=m.id AND champ=?)
    JOIN journal j ON j.id=CAST(h.apres AS INTEGER)
    WHERE m.echeance_relance IS NOT NULL AND m.statut IN ('%s') ORDER BY m.echeance_relance, m.id""" % "','".join(REGLES)


def controler(statut, relance, a_faire, deja):
    """The gesture must be coherent (pur): what to do does not go with `none`, and a date on a settled message needs what
    to do, unless a follow-up is already there (`deja`) and only its date moves."""
    pose = relance is not None and relance != "aucune"
    if a_faire and relance == "aucune":
        raise ErreurUsage(i18n.t("msg.services_suite.needs_date"))
    if pose and statut in REGLES and not a_faire and not deja:
        raise ErreurUsage(i18n.t("msg.services_suite.needs_todo"))


def date_par_defaut(relance, a_faire, deja_le, maintenant):
    """The day Visum gives to what is to be done when the agent names none (pur): that of the next weekly review, after
    today. None when there is a date, the one given or the one the declared follow-up already has (`deja_le`)."""
    if not a_faire or relance is not None or deja_le:
        return None
    return lecture.prochaine_revue(temps.vers_utc_iso(temps.analyser(maintenant) + timedelta(days=1)))


def courante(con, message_id):
    """The history value of the follow-up declared on this message: a journal id, or None."""
    r = depot.un(con, "SELECT apres FROM historique WHERE table_nom='message' AND ligne_id=? AND champ=? "
                      "ORDER BY id DESC LIMIT 1", (message_id, CHAMP))
    return r["apres"] if r else None


def noter(con, ctx, m, relance, a_faire, ticket, parole_id=None):
    """Writes what `message qualify` declares. Caller must hold the transaction."""
    if ticket:
        depot.lier(con, "message", m["id"], "tracker", TYPE_LIEN_DEFAUT["tracker"], ticket)
    avant = courante(con, m["id"])
    if a_faire:
        jid = depot.inserer(con, "journal", {
            "le": ctx.maintenant(), "type": "operation", "titre": a_faire, "message_id": m["id"],
            "dossier_id": m.get("dossier_id"), "sujet_id": m.get("sujet_id"), "parole_id": parole_id, "ticket": ticket},
            par=ctx.par)
        depot.historiser(con, "message", m["id"], CHAMP, avant, jid, ctx.par, parole_id)
    elif relance == "aucune" and avant:
        depot.historiser(con, "message", m["id"], CHAMP, avant, None, ctx.par, parole_id)


def dues(lignes, maintenant):
    """The follow-ups whose local day has come (pur): the first checkpoint of that day shows them, whatever the hour."""
    jour = temps.jour_local(maintenant)
    return [l for l in lignes if temps.jour_local(l["echeance_relance"]) <= jour]


def a_faire(con, maintenant):
    return dues(depot.tous(con, SQL, (CHAMP,)), maintenant)


def vue(con, maintenant):
    return [{"message_id": l["id"], "titre": l["titre"], "auteur": l["auteur_nom"], "a_faire": l["a_faire"],
             **({"ticket": l["ticket"]} if l["ticket"] else {}), "relance_paris": p(l["echeance_relance"]),
             "suite": i18n.m("msg.services_suite.next", id=l["id"])} for l in a_faire(con, maintenant)]


def apres_envoi(con, envoi_id, message_id=None):
    """After a send the agent declared as a commitment: the line asking whether a follow-up is to be noted."""
    r = depot.un(con, "SELECT engagement FROM preflight WHERE envoi_id=? ORDER BY id DESC LIMIT 1", (envoi_id,))
    if not r or r["engagement"] != "oui":
        return {}
    return {"a_noter": i18n.m("msg.services_suite.after_commitment", id=message_id or "ID")}
