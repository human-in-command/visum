"""Notification echoes (visum#69): read-only glue between the base and `noyau/echos.py`.

`originaux` links each notification mail to the collected chat message it repeats (one query per notification, over
its time window). Nothing is written: `to-handle` (through `services_triage`), `message show`, `search` and
`exchanges` derive the link at read time and mark the echo (`echo_of`). `indice` builds the partial-reading line."""
from . import i18n
from .noyau import depot, echos, temps

SQL_CANDIDATS = """SELECT m.id, m.corps_texte, m.recu_le, m.auteur_nom, c.type AS canal_type FROM message m
    JOIN canal c ON c.id=m.canal_id WHERE c.type IN (%s) AND m.recu_le BETWEEN ? AND ?"""
SQL_MAILS = """SELECT m.id, m.auteur_mail, m.objet, m.auteur_nom, m.corps_texte, m.recu_le FROM message m
    JOIN canal c ON c.id=m.canal_id WHERE c.type='conversation_mail' AND m.id IN (%s)"""


def originaux(con, messages):
    """{echo id: original id} for the notification mails among `messages` (rows with id, auteur_mail, objet,
    auteur_nom, corps_texte, recu_le). A notification with no collected original is left out."""
    sortie = {}
    for m in messages:
        info = echos.echo(m)
        if not info or not m.get("recu_le"):
            continue
        types = echos.CANAUX_PLATEFORME[info["plateforme"]]
        debut, fin = echos.fenetre(m["recu_le"])
        candidats = depot.tous(con, SQL_CANDIDATS % ",".join("?" * len(types)), tuple(types) + (debut, fin))
        original = echos.trouver_original(info, m["recu_le"], candidats)
        if original:
            sortie[m["id"]] = original
    return sortie


def originaux_par_ids(con, ids):
    """`originaux` for message ids (mails only are read)."""
    ids = sorted({int(i) for i in ids or ()})
    if not ids:
        return {}
    return originaux(con, depot.tous(con, SQL_MAILS % ",".join("?" * len(ids)), tuple(ids)))


def indice(con, tous, retenus, personne, prog=None):
    """The one partial-reading line, or None: a more recent exchange with `personne` outside the filtered reading.
    `tous` / `retenus`: metadata (id, recu_le, canal_type)."""
    plus_recent = echos.indice_lecture_partielle(tous, retenus)
    if not plus_recent:
        return None
    ref = personne.get("slug") or personne.get("id")
    return i18n.t("msg.services_echos.partial_reading", nom=personne.get("nom") or ref,
                  canal=i18n.noms("values").get(plus_recent.get("canal_type"), plus_recent.get("canal_type") or "-"), quand=temps.heure_locale(plus_recent["recu_le"]),
                  prog=prog or i18n.prog(), ref=ref)
