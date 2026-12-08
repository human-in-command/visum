"""Reading summary of `to_read` (visum#29), pure: the code groups, caps, counts and dates; it never closes a `to_read`.

- **Groups** (`grouper`): the `to_read` messages of the shared list, one group per conversation, with its source (the
  team of a team channel, otherwise the senders). Order: a known sender first, then the most recent.
- **What a checkpoint showed**: at the emission of a checkpoint, collection writes one `historique` row
  (`table_nom='reveil'`, `champ='lecture'`, next to the existing `champ='point'` row) whose value is a JSON array of
  the ids of the `to_read` messages it showed. `fois_montres` is the one reader of those rows: "shown at N
  checkpoints" per group. With no checkpoint emitted, nothing is counted.
- **Aging** (`synthese`): a group shown at `MONTRES_ANCIEN` (2) checkpoints without a signal is `old_unread`: still
  open, only counted. A new message in the conversation makes the group fresh again (N is the least shown message).
- **Cap**: a checkpoint shows at most `GROUPES_MAX` (5) fresh groups; the rest is one line (groups, messages).
- **Weekly review** (`est_revue_hebdo`): the first checkpoint of Friday, until #30 makes it configurable. The agent
  asks the owner one grouped question; the owner's answer closes the `old_unread` messages in bulk, with reason
  `seen_per_owner` (`reading seen`). Acknowledging a checkpoint, or age, never closes anything.
- **Never read** (`suggerer_mute`): a conversation whose `to_read` were closed `seen_per_owner` at two earlier weekly
  reviews and is `old_unread` again: the agent suggests moving it from `watch` to `mute`.
"""
import json

from . import temps

GROUPES_MAX = 5
MONTRES_ANCIEN = 2
POINT_REVUE = "8h"                  # the first checkpoint of the day (temps.point_du_jour), on Friday
JOUR_REVUE = 4                      # Friday (Monday = 0)
RAISON_VU = "seen_per_owner"
CHAMP_LECTURE = "lecture"


def grouper(paires, canaux=None, connus=()):
    """The `to_read` groups (pure): one per conversation. `paires`: the shared list's (message, state). `canaux`:
    {id: channel row}. Each group: conversation, titre, canal_type, source ({team} or {senders}), ids, messages,
    connu (a sender the owner knows), derniere_reception."""
    canaux, connus = canaux or {}, set(connus or ())
    par_canal = {}
    for m, e in paires:
        if e.get("state") == "to_read":
            par_canal.setdefault(m.get("canal_id"), []).append(m)
    groupes = []
    for cid, ms in par_canal.items():
        canal = canaux.get(cid) or {}
        ctype = canal.get("type") or ms[0].get("canal_type")
        ref = canal.get("ref_externe") or ""
        if ctype == "canal_equipe" and "/" in ref:
            source = {"team": ref.split("/", 1)[0]}
        else:
            noms = []
            for m in sorted(ms, key=lambda x: (x.get("recu_le") or "", x["id"])):
                if m.get("auteur_nom") and m["auteur_nom"] not in noms:
                    noms.append(m["auteur_nom"])
            source = {"senders": noms[:3]}
        groupes.append({"conversation": cid, "titre": canal.get("titre"), "canal_type": ctype, "source": source,
                        "ids": sorted(m["id"] for m in ms), "messages": len(ms),
                        "connu": any(m.get("auteur_personne_id") in connus for m in ms),
                        "derniere_reception": max((m.get("recu_le") or "") for m in ms) or None})
    groupes.sort(key=lambda g: (g["derniere_reception"] or "", g["conversation"] or 0), reverse=True)
    groupes.sort(key=lambda g: not g["connu"])          # stable: known senders first, each part most recent first
    return groupes


def valeur_lecture(ids):
    """The value of a `champ='lecture'` row: a JSON array of message ids (pure)."""
    return json.dumps(sorted({int(i) for i in ids}))


def fois_montres(lignes, groupes):
    """"Shown at N checkpoints" per group (pure, the one reader of the `champ='lecture'` rows). `lignes`: rows with
    `id` (one row per checkpoint emitted) and `apres` (the JSON array). A message counts the distinct
    checkpoints that showed it; a group counts its least shown message, so a new message makes it fresh again.
    -> {conversation: N}"""
    par_message = {}
    for r in lignes or ():
        try:
            ids = json.loads(r.get("apres") or "[]")
        except (TypeError, ValueError):
            continue
        for i in ids if isinstance(ids, list) else ():
            par_message.setdefault(int(i), set()).add(r.get("id") or (r.get("ligne_id"), r.get("le")))
    return {g["conversation"]: min(len(par_message.get(i, ())) for i in g["ids"]) for g in groupes}


def synthese(groupes, montres, maximum=GROUPES_MAX):
    """The reading summary of a checkpoint (pure): `groupes` (from `grouper`), `montres` (from `fois_montres`).
    -> {groupes: the fresh groups shown (at most `maximum`), reste: {groupes, messages} not shown, anciens: the
    `old_unread` groups, ancien: {groupes, messages}}. Each group gains `montre` (N)."""
    frais, anciens = [], []
    for g in groupes:
        g = dict(g, montre=int(montres.get(g["conversation"], 0)))
        (anciens if g["montre"] >= MONTRES_ANCIEN else frais).append(g)
    montres_ici, reste = frais[:maximum], frais[maximum:]
    return {"groupes": montres_ici,
            "reste": {"groupes": len(reste), "messages": sum(g["messages"] for g in reste)},
            "anciens": anciens,
            "ancien": {"groupes": len(anciens), "messages": sum(g["messages"] for g in anciens)}}


def ids_montres(synth):
    """Ids of the `to_read` messages a checkpoint shows: those of its fresh groups (pure)."""
    return sorted(i for g in synth["groupes"] for i in g["ids"])


def est_revue_hebdo(point, maintenant):
    """Is this checkpoint the weekly review (pure)? The first checkpoint of Friday, local time, until #30."""
    return point == POINT_REVUE and temps.vers_local(maintenant).weekday() == JOUR_REVUE


def prochaine_revue(maintenant):
    """Local date (YYYY-MM-DD) of the next weekly review, today if it is Friday (pure)."""
    from datetime import timedelta
    d = temps.vers_local(maintenant).date()
    return (d + timedelta(days=(JOUR_REVUE - d.weekday()) % 7)).isoformat()


def suggerer_mute(anciens, revues_vues):
    """Conversations to suggest moving from `watch` to `mute` (pure): `old_unread` now, and closed `seen_per_owner` at
    two earlier weekly reviews (`revues_vues`: {conversation: number of distinct days with such closures})."""
    return [g["conversation"] for g in anciens if int((revues_vues or {}).get(g["conversation"], 0)) >= 2]
