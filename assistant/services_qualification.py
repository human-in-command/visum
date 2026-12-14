"""Qualifications put off with `--qualify-later`: kept at `preflight open`, tied to the send, shown until resolved.

Nothing is ever closed by a read: a view drops what has been qualified since, without writing. Pure rules:
`noyau/qualification.py`."""
from .noyau import depot, qualification as pur


def enregistrer_ouverture(con, preflight_id, qualif_bloc, espace_id, maintenant):
    """Keeps what this pre-flight puts off (no send yet). Inside the transaction of `preflight open`."""
    dettes = pur.extraire_dettes_bloc(qualif_bloc, espace_id)
    for d in dettes:
        depot.inserer(con, "qualification_differee",
                      dict(d, preflight_id=preflight_id, envoi_id=None, cree_le=maintenant))
    return dettes


def usages_precedents_contact(con, personne_id, identifiant):
    """How many sends already went out to this contact with its qualification put off."""
    r = depot.un(con, "SELECT COUNT(DISTINCT envoi_id) AS n FROM qualification_differee WHERE type='personne' "
                      "AND envoi_id IS NOT NULL AND (personne_id=? OR lower(identifiant)=lower(?))",
                 (personne_id, identifiant))
    return r["n"] if r else 0


def _personne_courante(con, personne_id, identifiant):
    """The person a row is about today: found by its address when it had no record, then followed through the merges."""
    pid = personne_id
    if pid is None:
        if "@" in identifiant:
            r = depot.un(con, "SELECT personne_id FROM identite WHERE type='mail' AND lower(valeur)=lower(?) "
                              "AND valide_au IS NULL ORDER BY id DESC LIMIT 1", (identifiant,))
            pid = r["personne_id"] if r else None
        else:
            r = depot.un(con, "SELECT id FROM personne WHERE slug=?", (identifiant,))
            pid = r["id"] if r else None
    vus, ligne = set(), None
    while pid is not None and pid not in vus:
        vus.add(pid)
        ligne = depot.un(con, "SELECT id, slug, nature, est_titulaire, archive_le, fusionnee_dans_id FROM personne "
                              "WHERE id=?", (pid,))
        pid = ligne["fusionnee_dans_id"] if ligne else None
    return ligne


def _qualifiee(con, personne):
    if personne["archive_le"]:
        return True
    pid = personne["id"]
    vue = depot.un(con, "SELECT fonction, organisation FROM v_index WHERE personne_id=?", (pid,)) or {}
    conf = depot.un(con, "SELECT niveau FROM confiance WHERE personne_id=? AND valide_au IS NULL "
                         "ORDER BY id DESC LIMIT 1", (pid,))
    faits = depot.tous(con, "SELECT attribut, valeur FROM fait_personne WHERE personne_id=? AND valide_au IS NULL", (pid,))
    return pur.est_personne_qualifiee({
        "nature": personne["nature"], "est_titulaire": personne["est_titulaire"],
        "confiance": conf["niveau"] if conf else None, "faits": faits,
        "fonction": vue.get("fonction"), "organisation": vue.get("organisation")})


def _restante(con, dette):
    """The row as still owed today (with the person's current id and slug), or None once resolved."""
    if dette["type"] == "sujet":
        noms = {str(x or "").casefold() for x in (dette["identifiant"], dette.get("libelle"))} - {""}
        for s in depot.tous(con, "SELECT slug, libelle FROM sujet"):
            if noms & {str(s["slug"] or "").casefold(), str(s["libelle"] or "").casefold()}:
                return None
        return dette
    personne = _personne_courante(con, dette.get("personne_id"), dette["identifiant"])
    if personne is None:
        return dette
    if _qualifiee(con, personne):
        return None
    return dict(dette, personne_id=personne["id"], slug=personne["slug"])


def attacher_envoi(con, ctx, preflight_id, envoi_id, maintenant):
    """Ties what this pre-flight put off to its send, inside the transaction that records the send. Returns the reminder
    (also given as a warning), or None when nothing is owed."""
    if depot.un(con, "SELECT id FROM qualification_differee WHERE preflight_id=? AND envoi_id IS NULL LIMIT 1",
                (preflight_id,)) is None:
        return None
    restantes = []
    for d in depot.tous(con, "SELECT * FROM qualification_differee WHERE preflight_id=? AND envoi_id IS NULL "
                             "ORDER BY id", (preflight_id,)):
        reste = _restante(con, d)
        con.execute("UPDATE qualification_differee SET envoi_id=?, levee_le=? WHERE id=?",
                    (envoi_id, maintenant if reste is None else None, d["id"]))
        if reste is not None:
            restantes.append(reste)
    comptages = {pur.cle_contact(d): usages_precedents_contact(con, d.get("personne_id"), d["identifiant"])
                 for d in restantes if d["type"] == "personne"}
    rappel = pur.construire_rappel_envoi(restantes, comptages)
    if rappel is not None:
        ctx.avertir(rappel["rappel"])
    return rappel


def dettes_actives(con):
    """What is still owed after a send, or None. Strictly read-only."""
    lignes = depot.tous(con, "SELECT * FROM qualification_differee WHERE envoi_id IS NOT NULL AND levee_le IS NULL "
                             "ORDER BY id")
    return pur.resumer_dettes_actives([r for r in (_restante(con, d) for d in lignes) if r is not None])
