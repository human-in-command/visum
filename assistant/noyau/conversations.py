"""`to-handle` by conversation (visum#25), pure.

The shared triage list (`services_triage.liste`, visum#24) gives one derived state per open message. Here those
messages are grouped by conversation (`canal_id`): one entry per conversation, in sections, so that one busy group
no longer floods the list.

- **State of a conversation**: the strongest state among its messages, in `RANG_ETAT` order (`to_handle` first).
- **Section**: `a_traiter` (to handle or to validate), `premiers_contacts` (to handle, and every message to handle in it
  is a first contact: a sender the owner never exchanged with), `a_confirmer`, `a_lire`; with `--all`, `informatifs`
  and `traites`.
- **Order within a section**: the most urgent message first, then the oldest waiting message, then the conversation id.
- **Cases** (`dossiers_en_attente`): the cases waiting for the owner (`attente_titulaire`), with their deadline in
  working days when they have one.
- **Awaiting a reply** (`attente_reponse`): the conversations whose last message is the owner's or the assistant's, and
  the cases waiting for a third party (`attente_tiers`).
"""
from datetime import timedelta

from . import temps, triage

RANG_URGENCE = {"immediate": 0, "point": 1, "aucune": 2}
RANG_ETAT = {e: i for i, e in enumerate((triage.A_TRAITER, triage.A_VALIDER, triage.A_CONFIRMER, triage.A_LIRE,
                                         triage.INFORMATIF, triage.TRAITE_TITULAIRE, triage.TRAITE_AUTO, triage.CLOS))}
A_TRAITER, PREMIERS_CONTACTS, A_CONFIRMER, A_LIRE = "a_traiter", "premiers_contacts", "a_confirmer", "a_lire"
INFORMATIFS, TRAITES = "informatifs", "traites"
SECTIONS = (A_TRAITER, PREMIERS_CONTACTS, A_CONFIRMER, A_LIRE)
SECTIONS_TOUS = SECTIONS + (INFORMATIFS, TRAITES)
CAUSE_PREMIER_CONTACT = "first_contact"
EMETTEURS_DERNIER_MOT = {"titulaire": "titulaire", "assistant": "assistant", "assistant_presume": "assistant"}
CANAUX_SANS_ATTENTE = ("notes", "agenda")


def section_de(etat, causes_a_traiter):
    """Section of a conversation from its state and the causes of its `to_handle` messages (pure)."""
    if etat == triage.A_TRAITER and causes_a_traiter and all(c == CAUSE_PREMIER_CONTACT for c in causes_a_traiter):
        return PREMIERS_CONTACTS
    return {triage.A_TRAITER: A_TRAITER, triage.A_VALIDER: A_TRAITER, triage.A_CONFIRMER: A_CONFIRMER,
            triage.A_LIRE: A_LIRE, triage.INFORMATIF: INFORMATIFS, triage.TRAITE_TITULAIRE: TRAITES,
            triage.TRAITE_AUTO: TRAITES}.get(etat)


def grouper(paires, canaux=None):
    """One entry per conversation from the shared list's `(message, state)` pairs (pure). `canaux`: {id: channel row}
    for the title and the type. Closed messages are left out. Each entry: `conversation`, `titre`, `canal_type`,
    `etat`, `section`, `cause` (of its leading message), `messages` (count), `ids`, `derniere_reception` (UTC),
    `plus_ancien` (UTC, the oldest message in the conversation's state), `urgence` (the strongest), `premier_contact`,
    `a_valider` (ids), `couvert_par` (the latest reply to read before settling the messages to confirm), `a_confirmer` (ids of messages to confirm in a
    conversation listed in a stronger section: the agent still decides them, they are not dropped)."""
    canaux = canaux or {}
    par_canal = {}
    for m, e in paires:
        if e["state"] not in RANG_ETAT or e["state"] == triage.CLOS:
            continue
        par_canal.setdefault(m.get("canal_id"), []).append((m, e))
    sortie = []
    for cid, membres in par_canal.items():
        rang = min(RANG_ETAT[e["state"]] for _, e in membres)
        etat = next(e["state"] for _, e in membres if RANG_ETAT[e["state"]] == rang)
        meneurs = [(m, e) for m, e in membres if section_de(e["state"], ()) == section_de(etat, ())]
        meneurs.sort(key=lambda me: (RANG_URGENCE.get(me[0].get("urgence"), 3), me[0].get("recu_le") or "",
                                     me[0].get("id") or 0))
        causes = [e["cause"] for _, e in membres if e["state"] == triage.A_TRAITER]
        canal = canaux.get(cid) or {}
        tete_m, tete_e = meneurs[0]
        sortie.append({
            "conversation": cid, "titre": canal.get("titre"), "canal_type": canal.get("type") or tete_m.get("canal_type"),
            "etat": etat, "section": section_de(etat, causes), "cause": tete_e["cause"],
            "messages": len(meneurs), "ids": sorted(m["id"] for m, _ in meneurs),
            "derniere_reception": max((m.get("recu_le") or "") for m, _ in membres) or None,
            "plus_ancien": min((m.get("recu_le") or "") for m, _ in meneurs) or None,
            "urgence": min((m.get("urgence") or "aucune" for m, _ in membres), key=lambda u: RANG_URGENCE.get(u, 3)),
            "premier_contact": bool(causes) and all(c == CAUSE_PREMIER_CONTACT for c in causes),
            "a_valider": sorted(m["id"] for m, e in membres if e["state"] == triage.A_VALIDER),
            "couvert_par": max((e["covered_by"] for _, e in membres if e["state"] == triage.A_CONFIRMER), default=None),
            "a_confirmer": sorted(m["id"] for m, e in membres
                                  if e["state"] == triage.A_CONFIRMER and etat != triage.A_CONFIRMER),
        })
    return sortie


def cle_tri(c):
    """Most urgent first, then the oldest waiting message, then the conversation id (pure)."""
    return (RANG_URGENCE.get(c.get("urgence"), 3), c.get("plus_ancien") or "", c.get("conversation") or 0)


def par_section(conversations, tous=False):
    """{section: [conversations sorted by `cle_tri`]} for every section shown (pure). Without `tous`, the hidden
    sections (`informatifs`, `traites`) are left out."""
    noms = SECTIONS_TOUS if tous else SECTIONS
    sortie = {s: [] for s in noms}
    for c in conversations:
        if c["section"] in sortie:
            sortie[c["section"]].append(c)
    for s in sortie:
        sortie[s].sort(key=cle_tri)
    return sortie


def comptes_sections(conversations):
    """Number of conversations per section, every section present (pure)."""
    sortie = {s: 0 for s in SECTIONS_TOUS}
    for c in conversations:
        if c["section"] in sortie:
            sortie[c["section"]] += 1
    return sortie


def jours_ouvres_entre(debut_iso, fin_iso):
    """Working days (Mon-Fri, local dates) from `debut` to `fin`: 0 the same day, negative when `fin` is before
    (pure)."""
    a, b = temps.vers_local(debut_iso).date(), temps.vers_local(fin_iso).date()
    signe = 1
    if b < a:
        a, b, signe = b, a, -1
    n, d = 0, a
    while d < b:
        d += timedelta(days=1)
        if d.weekday() < 5:
            n += 1
    return signe * n


def dossiers_en_attente(dossiers, etat, maintenant):
    """Cases in state `etat` (`attente_titulaire` or `attente_tiers`), the nearest deadline first, then by id (pure).
    `dossiers`: rows with `id`, `titre`, `etat`, `echeance`. Each entry: `dossier`, `titre`, `dossier_etat`,
    `echeance` (UTC or None), `jours_ouvres` (working days left, negative when overdue, None without a deadline)."""
    choisis = [d for d in dossiers if d.get("etat") == etat]
    choisis.sort(key=lambda d: (d.get("echeance") is None, d.get("echeance") or "", d.get("id") or 0))
    return [{"dossier": d["id"], "titre": d.get("titre"), "dossier_etat": d["etat"], "echeance": d.get("echeance"),
             "jours_ouvres": jours_ouvres_entre(maintenant, d["echeance"]) if d.get("echeance") else None}
            for d in choisis]


def attente_reponse(derniers, depuis, maintenant, echeances=None):
    """Conversations where the last word is the owner's or the assistant's, received at `depuis` (UTC ISO) or after
    (pure). `derniers`: the last message of each conversation (`canal_id`, `titre`, `canal_type`, `emetteur`, `recu_le`,
    `mode`: the send mode when the assistant's message was a traced send). `echeances`: {canal_id: (case id, deadline)}
    for conversations attached to a case (the only reminder that exists today). Oldest last word first."""
    echeances = echeances or {}
    sortie = []
    for d in derniers:
        qui = EMETTEURS_DERNIER_MOT.get(d.get("emetteur"))
        if d.get("meeting_response"):                   # the answer to an invitation awaits nothing
            continue
        if not qui or d.get("canal_type") in CANAUX_SANS_ATTENTE or (d.get("recu_le") or "") < (depuis or ""):
            continue
        dossier, echeance = echeances.get(d["canal_id"], (None, None))
        sortie.append({"conversation": d["canal_id"], "titre": d.get("titre"), "canal_type": d.get("canal_type"),
                       "dernier_mot": qui, "mode": d.get("mode") if qui == "assistant" else None,
                       "dernier_le": d.get("recu_le"),
                       "depuis_jours": jours_ouvres_entre(d["recu_le"], maintenant) if d.get("recu_le") else None,
                       "dossier": dossier, "echeance": echeance,
                       "jours_ouvres": jours_ouvres_entre(maintenant, echeance) if echeance else None})
    sortie.sort(key=lambda x: (x["dernier_le"] or "", x["conversation"] or 0))
    return sortie


def il_y_a(iso, maintenant):
    """(unit, n) of how long ago `iso` was: ('min', n) under an hour, ('h', n) under a day, else ('d', n) (pure)."""
    secondes = max(0, (temps.analyser(maintenant) - temps.analyser(iso)).total_seconds())
    if secondes < 3600:
        return "min", int(secondes // 60)
    if secondes < 86400:
        return "h", int(secondes // 3600)
    return "d", int(secondes // 86400)
