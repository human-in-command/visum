"""Messages put away while nobody answered: closed lately, with a ticket noted, and nothing from the owner since in the
conversation; not when a follow-up is declared, the agent has it in hand. Dates, states and what the agent declared; no word is read. Reading only.

Shown once a day, at the first checkpoint, one line per conversation, until someone answers, the week is over, or the
agent says that no answer is needed (`message qualify ID --no-reply`).
"""
from datetime import timedelta

from . import i18n
from .noyau import depot, lecture, temps
from .services_memoire import p
from .services_triage import REPONSE_SQL

JOURS = 7
RAISON = "no_reply_needed"
CANAUX = ("chat_1a1", "conversation_mail")      # a group: what is said there rarely waits for the owner alone

_TICKET = """COALESCE(
    (SELECT j.ticket FROM journal j WHERE j.ticket IS NOT NULL AND (j.message_id=m.id OR j.dossier_id=m.dossier_id)
     ORDER BY j.id DESC LIMIT 1),
    (SELECT l.valeur FROM lien l WHERE l.systeme IN ('tracker','forge') AND ((l.objet_table='message' AND l.objet_id=m.id)
     OR (l.objet_table='dossier' AND l.objet_id=m.dossier_id)) ORDER BY l.id DESC LIMIT 1))"""

SQL = """SELECT m.id, m.canal_id, m.recu_le, m.auteur_nom, c.titre, """ + _TICKET + """ AS ticket
    FROM message m JOIN canal c ON c.id=m.canal_id JOIN personne pe ON pe.id=m.auteur_personne_id
    JOIN message_statut s ON s.id=(SELECT s2.id FROM message_statut s2 WHERE s2.message_id=m.id
                                   ORDER BY s2.le DESC, s2.id DESC LIMIT 1)
    WHERE m.statut='clos' AND s.le>=? AND c.type IN ('%s') AND pe.nature='humain' AND pe.est_titulaire=0
      AND NOT """ % "','".join(CANAUX) + REPONSE_SQL % ("m", "m", "m") + """
      AND COALESCE(s.raison,'')<>? AND ticket IS NOT NULL
      AND NOT EXISTS (SELECT 1 FROM message r WHERE r.canal_id=m.canal_id AND r.recu_le>=m.recu_le AND """ \
    + REPONSE_SQL % ("r", "r", "r") + """)
      AND NOT EXISTS (SELECT 1 FROM envoi e WHERE e.canal_id=m.canal_id AND e.simule=0 AND e.le>=m.recu_le AND (e.http
                      IS NULL OR e.http<300))
      AND NOT EXISTS (SELECT 1 FROM message_reaction x WHERE x.message_id=m.id AND x.emetteur='titulaire' AND
                      x.retiree_le IS NULL)
      AND NOT EXISTS (SELECT 1 FROM message d JOIN message_statut n ON n.message_id=d.id WHERE d.canal_id=m.canal_id AND
                      d.recu_le>=m.recu_le AND n.raison LIKE '""" + RAISON + """%')
      AND NOT EXISTS (SELECT 1 FROM message d WHERE d.canal_id=m.canal_id AND d.recu_le>=m.recu_le AND d.echeance_relance
                      IS NOT NULL AND (SELECT h.apres FROM historique h WHERE h.table_nom='message' AND h.ligne_id=d.id
                      AND h.champ='suite' ORDER BY h.id DESC LIMIT 1) IS NOT NULL)
    ORDER BY m.recu_le, m.id"""


def un_par_discussion(lignes):
    """The latest message of each conversation, oldest first (pur). `lignes`: oldest first."""
    return sorted({l["canal_id"]: l for l in lignes}.values(), key=lambda l: (l["recu_le"], l["id"]))


def raison(precision=None):
    """The coded reason of "no answer is needed", with the agent's own words after it (pur)."""
    return RAISON + (": " + precision.strip() if (precision or "").strip() else "")


def vue(con, maintenant):
    depuis = temps.vers_utc_iso(temps.analyser(maintenant) - timedelta(days=JOURS))
    return [{"message_id": l["id"], "conversation": l["canal_id"], "titre": l["titre"], "auteur": l["auteur_nom"],
             "recu_paris": p(l["recu_le"]), "ticket": l["ticket"],
             "suite": i18n.m("msg.services_sans_reponse.next", id=l["id"])}
            for l in un_par_discussion(depot.tous(con, SQL, (depuis, lecture.RAISON_VU)))]
