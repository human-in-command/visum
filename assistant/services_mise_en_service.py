"""The onboarding state (visum#342) read from the database: `welcome`, `brief --today` and `to-handle`
show it at the top while a freshly commissioned source still has commissioning work — and never after.

Strictly read-only and derived, no migration: the commissioning date of a source is the earliest
measured existence of it — its first real collection pass (`passe`, mode other than `a_sec`; the
`:teams` labels fold back to their system), its account creation (`compte.cree_le`, written by
`synchroniser_base` at first sync), or its first channel (`canal.cree_le`), whichever is oldest.
Messages and discovered contacts attach to a source through their channel
(`canal.compte_id`/`canal.systeme`; legacy channels carry no account). The initial-history count reads
the seeding closure recorded in `message_statut.raison` — a stored localized string, so both shipped
locales are matched. Qualification mirrors `noyau/qualification.est_personne_qualifiee` (as
`services_qualification._qualifiee` applies it), counted in SQL, never per person. The pure verdict
lives in `noyau/mise_en_service.py`; this module only measures.
"""
from .noyau import depot, mise_en_service as pur, qualification as qualif_pur
from .services_memoire import p

# Stored closure reasons for seeding, in both shipped locales (en/fr): a reason is written at collection
# time in the active language, so a database keeps whichever language collected it.
RAISONS_AMORCAGE = ("seeding", "amorçage")  # fr-data


def _cle_source(compte_id, etiquette):
    """Source key `(compte_id ou 0, systeme)` for a connector/provider/channel label, folded to its base
    system like `passe.connecteur` (`m365:teams` -> `m365`): a suffixed `compte.provider` or
    `canal.systeme` must match the account's own passes, never spawn a phantom 0-pass source. None
    when the label is empty."""
    systeme = pur.systeme_depuis_etiquette(etiquette)
    return (compte_id or 0, systeme) if systeme is not None else None


def _cles_sources(con):
    """Measured per-source keys `(compte_id ou 0, systeme)` from passes and channels, and the grouped
    first-pass / first-channel dates (UTC ISO) behind them."""
    passes = {}
    for r in depot.tous(con, "SELECT connecteur, compte_id, MIN(debut) AS debut, COUNT(*) AS n FROM passe "
                             "WHERE mode<>'a_sec' GROUP BY connecteur, compte_id"):
        cle = _cle_source(r["compte_id"], r["connecteur"])
        if cle is None:
            continue
        courant = passes.get(cle)
        if courant is None:
            passes[cle] = {"debut": r["debut"], "n": r["n"]}
        else:
            courant["debut"] = min(x for x in (courant["debut"], r["debut"]) if x)
            courant["n"] += r["n"]
    canaux = {}
    for r in depot.tous(con, "SELECT compte_id, systeme, MIN(cree_le) AS cree FROM canal "
                             "GROUP BY compte_id, systeme"):
        cle = _cle_source(r["compte_id"], r["systeme"])
        if cle is None:
            continue
        if cle in canaux:
            dates = [d for d in (canaux[cle], r["cree"]) if d]
            canaux[cle] = min(dates) if dates else None
        else:
            canaux[cle] = r["cree"]
    return passes, canaux


def _comptes(con):
    """{compte_id: row} for every account row the database knows, active or not (an inactive account is a
    disconnected source: it never prompts)."""
    return {r["id"]: r for r in depot.tous(con, "SELECT id, slug, provider, cree_le, actif FROM compte")}


def _comptages(con):
    """Measured counts per source key: messages, discovered contacts, initial-history messages, contacts
    still to qualify, undecided groups."""
    sortie = {}

    def ajouter(cle, champ, valeur):
        if cle is None:
            return
        entree = sortie.setdefault(cle, {})
        entree[champ] = entree.get(champ, 0) + valeur

    for r in depot.tous(con, "SELECT c.compte_id, c.systeme, COUNT(*) AS n FROM message m "
                             "JOIN canal c ON c.id=m.canal_id GROUP BY c.compte_id, c.systeme"):
        ajouter(_cle_source(r["compte_id"], r["systeme"]), "messages", r["n"])
    for r in depot.tous(con, "SELECT c.compte_id, c.systeme, COUNT(DISTINCT m.auteur_personne_id) AS n "
                             "FROM message m JOIN canal c ON c.id=m.canal_id "
                             "JOIN personne pe ON pe.id=m.auteur_personne_id "
                             "WHERE pe.est_titulaire=0 GROUP BY c.compte_id, c.systeme"):
        ajouter(_cle_source(r["compte_id"], r["systeme"]), "personnes", r["n"])
    marques = ",".join("?" * len(RAISONS_AMORCAGE))
    for r in depot.tous(con, "SELECT c.compte_id, c.systeme, COUNT(DISTINCT m.id) AS n FROM message m "
                             "JOIN canal c ON c.id=m.canal_id "
                             "JOIN message_statut ms ON ms.message_id=m.id "
                             "WHERE m.statut='clos' AND ms.raison IN (%s) "
                             "GROUP BY c.compte_id, c.systeme" % marques, RAISONS_AMORCAGE):
        ajouter(_cle_source(r["compte_id"], r["systeme"]), "historique_initial", r["n"])
    attributs = sorted(qualif_pur.ATTRIBUTS_LIEN_ROLE)
    for r in depot.tous(con, """SELECT c.compte_id, c.systeme, COUNT(DISTINCT m.auteur_personne_id) AS n
        FROM message m JOIN canal c ON c.id=m.canal_id
        JOIN personne pe ON pe.id=m.auteur_personne_id
        WHERE pe.est_titulaire=0 AND pe.archive_le IS NULL AND pe.nature NOT IN ('machine','liste')
          AND NOT (
            (SELECT niveau FROM confiance cf WHERE cf.personne_id=pe.id AND cf.valide_au IS NULL
               ORDER BY cf.id DESC LIMIT 1) IS NOT NULL
            AND (SELECT niveau FROM confiance cf WHERE cf.personne_id=pe.id AND cf.valide_au IS NULL
               ORDER BY cf.id DESC LIMIT 1) <> 'a_qualifier'
            AND EXISTS (SELECT 1 FROM fait_personne f WHERE f.personne_id=pe.id
                          AND f.valide_au IS NULL AND f.attribut IN (%s)))
        GROUP BY c.compte_id, c.systeme""" % ",".join("?" * len(attributs)), attributs):
        ajouter(_cle_source(r["compte_id"], r["systeme"]), "personnes_a_qualifier", r["n"])
    return sortie


def _groupes_a_decider(con, maintenant, comptages):
    """Undecided groups (`services_suivi`) counted onto the source key of their channel."""
    from . import services_suivi
    groupes = services_suivi.groupes_sans_decision(con, maintenant)
    if not groupes:
        return
    ids = [g["canal_id"] for g in groupes]
    canaux = {}
    for r in depot.tous(con, "SELECT id, compte_id, systeme FROM canal WHERE id IN (%s)"
                         % ",".join("?" * len(ids)), ids):
        cle = _cle_source(r["compte_id"], r["systeme"])
        if cle is not None:
            canaux[r["id"]] = cle
    for g in groupes:
        cle = canaux.get(g["canal_id"])
        if cle is not None:
            entree = comptages.setdefault(cle, {})
            entree["groupes_a_decider"] = entree.get("groupes_a_decider", 0) + 1


def _sources(con, maintenant):
    passes, canaux = _cles_sources(con)
    comptes = _comptes(con)
    comptages = _comptages(con)
    _groupes_a_decider(con, maintenant, comptages)
    cles = set(passes) | set(canaux) | set(comptages)
    for cid, r in comptes.items():
        if not r["actif"]:
            continue
        cle = _cle_source(cid, r["provider"])
        if cle is not None:
            cles.add(cle)
    sortie = []
    for cle in cles:
        compte_id, systeme = cle
        compte = comptes.get(compte_id) if compte_id else None
        if compte_id and (compte is None or not compte["actif"]):
            continue                       # unknown or disconnected account: never prompt for it
        passe = passes.get(cle) or {}
        # The earliest measured existence of the source commissions it: on a migrated base the channels
        # can long predate the passes typed by account, and an account row can predate its first pass —
        # taking any one alone would declare a long-known source freshly commissioned.
        dates = [d for d in (passe.get("debut"), (compte or {}).get("cree_le"), canaux.get(cle)) if d]
        commissionnement = min(dates) if dates else None
        mesure = comptages.get(cle) or {}
        sortie.append({
            "compte": (compte or {}).get("slug") or systeme,
            "connecteur": systeme,
            "mis_en_service_le": p(commissionnement),
            "passes": passe.get("n", 0),
            "messages": mesure.get("messages", 0),
            "historique_initial": mesure.get("historique_initial", 0),
            "personnes": mesure.get("personnes", 0),
            "personnes_a_qualifier": mesure.get("personnes_a_qualifier", 0),
            "groupes_a_decider": mesure.get("groupes_a_decider", 0),
            "_commissionnement": commissionnement or "",
        })
    sortie.sort(key=lambda s: (s["_commissionnement"], s["compte"]))
    for s in sortie:
        del s["_commissionnement"]
    return sortie


def _vierge_le(con):
    """Creation date (local ISO) of a database nothing was ever collected into, else None. The default
    settings rows are stamped at migration time, which is the database creation for a virgin base."""
    for table in ("compte", "passe", "canal", "message"):
        if depot.un(con, "SELECT COUNT(*) AS n FROM %s" % table)["n"]:
            return None
    ligne = depot.un(con, "SELECT MIN(cree_le) AS d FROM reglage")
    return p(ligne["d"]) if ligne and ligne["d"] else None


def bloc(con, maintenant):
    """The onboarding block for `welcome` / `brief --today` / `to-handle`, or None. Strictly read-only."""
    return pur.evaluer(_sources(con, maintenant), maintenant, _vierge_le(con))
