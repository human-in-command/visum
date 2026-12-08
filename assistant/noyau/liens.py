"""Link systems: documented names, legacy rename deduction, and exact duplicate detection.

Pure: no database, no I/O. Used by migration 31 (`schema.py`) and memory services (`services_memoire.py`).
"""

SYSTEMES_FIXES = ("bridge", "tracker", "forge", "web", "fichier")
TYPE_DEFAUT = {
    "bridge": "fil",
    "tracker": "ticket",
    "forge": "depot",
    "web": "url",
    "fichier": "chemin",
}
# Link types that belong unambiguously to the control bridge or the issue tracker.
TYPES_SYSTEME = {
    "fil": "bridge",
    "msg": "bridge",
    "question": "bridge",
    "compte_rendu": "bridge",
    "ticket": "tracker",
}


def renommages(lignes, connus):
    """Map `{legacy_system: target_system}` deduced from the link types of unknown systems.

    `lignes`: iterable of `(id, objet_table, objet_id, systeme, type, valeur, libelle)` (or at least
    `(..., systeme, type, ...)` at indexes 3 and 4). `connus`: documented system names (never renamed).
    An unknown system is mapped only when its rows vote unambiguously for one target (`bridge` or `tracker`);
    zero votes or a tie leaves it untouched. Pure.
    """
    connus = set(connus)
    votes = {}
    for ligne in lignes:
        systeme, type_ = ligne[3], ligne[4]
        if systeme in connus:
            continue
        cible = TYPES_SYSTEME.get(type_)
        if cible:
            comptes = votes.setdefault(systeme, {})
            comptes[cible] = comptes.get(cible, 0) + 1
    out = {}
    for systeme, comptes in votes.items():
        meilleur = max(comptes.values())
        gagnants = [c for c, n in comptes.items() if n == meilleur]
        if len(gagnants) == 1:
            out[systeme] = gagnants[0]
    return out


def plan_migration(lignes, connus):
    """Migration plan for `lien`: `(renommages_dict, doublon_ids_a_supprimer)`.

    `lignes`: iterable of `(id, objet_table, objet_id, systeme, type, valeur, libelle)`.
    Computes the legacy-to-current rename map via `renommages`, then groups rows by
    `(objet_table, objet_id, target_system, type, valeur)`. In every group touched by a rename that has
    more than one row, keeps the row that already carries the target system (else one with a non-empty
    label, else the lowest id) and returns the remaining ids sorted. Pure and idempotent.
    """
    lignes = list(lignes)
    ren = renommages(lignes, connus)
    if not ren:
        return {}, []
    groupes = {}
    for ligne in lignes:
        lid, objet_table, objet_id, systeme, type_, valeur, libelle = ligne
        cible = ren.get(systeme, systeme)
        cle = (objet_table, objet_id, cible, type_, valeur)
        groupes.setdefault(cle, []).append(ligne)
    doublons = []
    for (_, _, cible, _, _), groupe in groupes.items():
        if len(groupe) <= 1 or not any(r[3] in ren for r in groupe):
            continue
        triees = sorted(groupe, key=lambda r: (r[3] != cible, not (r[6] or "").strip(), r[0]))
        doublons.extend(r[0] for r in triees[1:])
    return ren, sorted(doublons)
