"""Cases in triage (visum#28), pure: who handles a conversation, with no new column.

The states of a case keep their meaning: `ouvert` (the assistant handles it), `attente_titulaire` (the owner handles
it, or a decision of theirs is expected), `attente_tiers` (someone else must act), `clos` / `abandonne`.

- **Burst** (`rafale`): opening a case from a message attaches that message and every other open message of its
  conversation that is not someone's reply and not already in another active case.
- **Waiting for the owner** (`echeance_attente_titulaire`): due in `[case] waiting_owner_days` working days (5 by
  default) unless a deadline is given.
- **Closure cascade** (`a_clore`): closing or abandoning a case closes its messages that are still open, with the
  coded reason `case_closed #<case id>` (`raison_dossier_clos`), read back by `noyau/triage` as cause `case_closed`.
- **The cases section of `to-handle`** (`section`): one line per case waiting for the owner, per case whose deadline
  has passed, and per case with a new message in its conversation.
"""
import re

from . import temps

ACTIFS = ("ouvert", "attente_titulaire", "attente_tiers")
FERMES = ("clos", "abandonne")
STATUTS_OUVERTS = ("nouveau", "a_lire", "a_repondre", "propose")
EMETTEURS_REPONSE = ("titulaire", "assistant", "assistant_presume")
ATTENTE_TITULAIRE_JOURS = 5         # default of `[case] waiting_owner_days`
RAISON_DOSSIER_CLOS = "case_closed"
_RE_RAISON = re.compile(r"^%s\s+#(\d+)\b" % RAISON_DOSSIER_CLOS)


def est_reponse(m):
    """A message of the owner or the agent (pure)."""
    return m.get("emetteur") in EMETTEURS_REPONSE or (m.get("emetteur") is None and bool(m.get("de_titulaire")))


def rafale(messages, depuis_id, actifs=()):
    """Ids a case opened from message `depuis_id` attaches, oldest first (pure). `messages`: the messages of its
    conversation (id, recu_le, statut, emetteur, de_titulaire, dossier_id). `actifs`: ids of the active cases. The
    message itself always; every other open message not a reply and not already in an active case."""
    actifs = set(actifs)
    choisis = []
    for m in sorted(messages, key=lambda x: (x.get("recu_le") or "", x["id"])):
        if m["id"] == depuis_id:
            choisis.append(m["id"])
            continue
        if m.get("statut") not in STATUTS_OUVERTS or est_reponse(m):
            continue
        if m.get("dossier_id") is not None and m["dossier_id"] in actifs:
            continue
        choisis.append(m["id"])
    return choisis


def a_clore(messages):
    """Ids of the messages a closing case closes: those still open, oldest first (pure). `messages`: the messages
    attached to the case (id, recu_le, statut)."""
    return [m["id"] for m in sorted(messages, key=lambda x: (x.get("recu_le") or "", x["id"]))
            if m.get("statut") in STATUTS_OUVERTS]


def raison_dossier_clos(dossier_id):
    """Coded `message_statut.raison` of a message closed with its case: `case_closed #<id>` (pure)."""
    return "%s #%d" % (RAISON_DOSSIER_CLOS, int(dossier_id))


def dossier_de_raison(raison):
    """Case id named by a `case_closed #<id>` reason, or None (pure)."""
    m = _RE_RAISON.match((raison or "").strip())
    return int(m.group(1)) if m else None


def echeance_attente_titulaire(maintenant, jours=ATTENTE_TITULAIRE_JOURS):
    """Deadline of a case set to wait for the owner: `jours` working days from now (UTC ISO, pure)."""
    return temps.ajouter_jours_ouvres(maintenant, int(jours))


def echu(dossier, maintenant):
    """Is this active case past its deadline (pure)?"""
    e = dossier.get("echeance")
    return (dossier.get("etat") in ACTIFS and bool(e)
            and temps.analyser(e) <= temps.analyser(maintenant))


def dus(dossiers, maintenant):
    """Cases waiting for the owner whose deadline has passed: the checkpoint reminds them (pure)."""
    return [d for d in dossiers if d.get("etat") == "attente_titulaire" and echu(d, maintenant)]


def section(dossiers, nouveaux, maintenant):
    """The cases section of `to-handle` (pure): one entry per case waiting for the owner, past its deadline, or with
    a new message (`nouveaux`: {case id: open messages of the case still to handle}). The deadline first (overdue
    first), then by id. Each entry: dossier, titre, dossier_etat, echeance, jours_ouvres, raisons (`waiting_owner`,
    `due`, `new_messages`), nouveaux."""
    from .conversations import jours_ouvres_entre
    sortie = []
    for d in dossiers:
        if d.get("etat") not in ACTIFS:
            continue
        raisons = []
        if d["etat"] == "attente_titulaire":
            raisons.append("waiting_owner")
        if echu(d, maintenant):
            raisons.append("due")
        n = int((nouveaux or {}).get(d["id"]) or 0)
        if n:
            raisons.append("new_messages")
        if not raisons:
            continue
        sortie.append({"dossier": d["id"], "titre": d.get("titre"), "dossier_etat": d["etat"],
                       "echeance": d.get("echeance"),
                       "jours_ouvres": jours_ouvres_entre(maintenant, d["echeance"]) if d.get("echeance") else None,
                       "raisons": raisons, "nouveaux": n})
    sortie.sort(key=lambda x: (x["echeance"] is None, x["echeance"] or "", x["dossier"]))
    return sortie
