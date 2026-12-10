"""The signals that keep the rules in good order (family `rule` of `learning signals`). Pure.

Everything is counted on certain facts (dates, links, the trace `rule_shown`), never guessed from the words; the one
exception, `duplicate`, says it is uncertain. A signal changes nothing: it gives the command. A rule still to sort gives
none of its own: only their number is said.
"""
from datetime import timedelta

from .. import i18n
from . import a_savoir, rule, temps

FAMILLE = "rule"
# the kinds, the most useful first ; the score keeps that order among the other families
SCORES = {"misfollowed": 80, "correction": 70, "ended": 60, "too_many": 55, "pointless": 50, "unconfirmed": 35,
          "duplicate": 30, "unused": 25, "to_sort": 20}
SUR_UNE_REGLE_MONTREE = ("misfollowed", "pointless", "unconfirmed", "duplicate")      # the ones `to_know` may show
JOURS_JAMAIS = 30
JOURS_MAL_SUIVIE = 30
MIN_MAL_SUIVIE = 2
JOURS_DORMANT = 60
HEURES_SUITE = 24
JOURS_CORRECTION = 30
JOURS_ENTRE_DEUX = 7         # `to_know` does not show the same one twice within that time
JOURS_GARDER = 90
SEUIL_DOUBLE = 0.92


def sorte(cle):
    """The kind of signal a key belongs to: `rule:unused:12` -> `rule:unused`, `trust:person:4` -> `trust`."""
    morceaux = str(cle).split(":")
    return ":".join(morceaux[:2]) if morceaux[0] == FAMILLE else morceaux[0]


def _signal(genre, suffixe, regle_id=None, plus=0, **params):
    return {"cle": ":".join(str(x) for x in (FAMILLE, genre, suffixe)), "famille": FAMILLE,
            "score": SCORES[genre] + plus, "titre": i18n.t("msg.rule_signals.%s_title" % genre, **params),
            "raison": i18n.t("msg.rule_signals.%s_reason" % genre, **params),
            "action": i18n.m("msg.rule_signals.%s_action" % genre, **params),
            "cible": {"rule_id": regle_id} if regle_id is not None else {}, "metriques": {}}


def _avant(maintenant, **duree):
    return temps.vers_utc_iso(temps.analyser(maintenant) - timedelta(**duree))


def detecter(regles, maintenant, trace=(), rattachees_le=None, archivees=(), sujets_dormants=(), mal_suivies=None,
             corrections=(), ecrits=(), paires=()):
    """Every signal about the rules.

    `trace`: [{rule_id, moment, debut, fin}], first and last time each rule was shown; `rattachees_le`: {rule id: last
    time it was attached}; `archivees`, `sujets_dormants`: ids; `mal_suivies`: {rule id: number of proposals it was shown
    for that the owner corrected or refused}; `corrections`: [{id, le, contexte}], `ecrits`: [{le, cibles}], what was
    written down ({} targets: general); `paires`: [(rule id, rule id, likeness)]."""
    triees = [r for r in regles if not r["a_trier"]]
    actives = [r for r in triees if rule.active(r, maintenant)]
    sortie = []
    for r in actives:
        sortie += _d_une_regle(r, regles, maintenant, trace, rattachees_le or {}, archivees, sujets_dormants, mal_suivies or {})
    for r in triees:
        if not r["retiree_le"] and not rule.active(r, maintenant):
            sortie.append(_signal("ended", r["id"], r["id"], id=r["id"], fin=temps.heure_locale(r["fin_le"])))
    for moment in rule.MOMENTS:
        n = sum(1 for r in actives if moment in r["moments"] and not any(r["cibles"].values()))
        if n > a_savoir.MAX_GENERALES:
            sortie.append(_signal("too_many", moment, n=n, moment=moment, maximum=a_savoir.MAX_GENERALES))
    for c in sans_suite(corrections, ecrits, maintenant):
        sortie.append(_signal("correction", c["id"], id=c["id"], jour=temps.jour_local(c["le"])))
    par_id = {r["id"]: r for r in actives}
    for a, b, proche in paires:
        if a in par_id and b in par_id and proche >= SEUIL_DOUBLE and set(par_id[a]["moments"]) & set(par_id[b]["moments"]):
            a, b = sorted((a, b))
            sortie.append(dict(_signal("duplicate", "%d-%d" % (a, b), b, id=a, autre=b), cible={"rule_id": b, "autre_rule_id": a}))
    n = sum(1 for r in regles if r["a_trier"] and rule.active(r, maintenant))
    if n:
        sortie.append(_signal("to_sort", "all", n=n))
    return sortie


def _d_une_regle(r, regles, maintenant, trace, rattachees_le, archivees, sujets_dormants, mal_suivies):
    rid, sortie = r["id"], []
    cibles = {axe: ids for axe, ids in r["cibles"].items() if ids}
    # the general rules come with nearly every proposal: a correction says nothing about them
    if cibles and mal_suivies.get(rid, 0) >= MIN_MAL_SUIVIE:
        sortie.append(_signal("misfollowed", rid, rid, plus=mal_suivies[rid], id=rid, n=mal_suivies[rid],
                              jours=JOURS_MAL_SUIVIE))
    if any(cibles.get(axe) and set(cibles[axe]) <= set(partis)
           for axe, partis in (("personne", archivees), ("sujet", sujets_dormants))):
        sortie.append(_signal("pointless", rid, rid, id=rid, jours=JOURS_DORMANT))
    if not rule.exige_parole(r):
        sortie.append(_signal("unconfirmed", rid, rid, id=rid))
    depuis = max(r["cree_le"], rattachees_le.get(rid) or "")
    limite = _avant(maintenant, days=JOURS_JAMAIS)
    if depuis <= limite and any(t["debut"] <= limite for t in trace) \
            and not any(t["rule_id"] == rid for t in trace) \
            and any(t["moment"] in r["moments"] and t["fin"] >= depuis for t in trace):
        sortie.append(_signal("unused", rid, rid, id=rid, jours=JOURS_JAMAIS))
    return sortie


def sans_suite(corrections, ecrits, maintenant):
    """The corrections nothing was written down after, within `HEURES_SUITE`: no rule, no fact, no style about the same
    people or conversation, nor a general one."""
    debut, fin = _avant(maintenant, days=JOURS_CORRECTION), _avant(maintenant, hours=HEURES_SUITE)
    sortie = []
    for c in corrections:
        if not debut <= c["le"] <= fin:
            continue
        limite = temps.vers_utc_iso(temps.analyser(c["le"]) + timedelta(hours=HEURES_SUITE))
        if not any(c["le"] <= e["le"] <= limite and rule.concerne(e, c["contexte"]) for e in ecrits):
            sortie.append(c)
    return sortie


def a_montrer(signaux, montrees, suivis, maintenant):
    """The one signal `to_know` shows, or None: about a rule of `montrees` (ids), not put aside, nor already shown
    within `JOURS_ENTRE_DEUX`."""
    recent = _avant(maintenant, days=JOURS_ENTRE_DEUX)
    for s in sorted(signaux, key=lambda s: (-s["score"], s["cle"])):
        if sorte(s["cle"]).split(":")[-1] not in SUR_UNE_REGLE_MONTREE or s["cible"].get("rule_id") not in montrees:
            continue
        suivi = (suivis or {}).get(s["cle"]) or {}
        if suivi.get("etat") != "ignore" and not (suivi.get("jusqu_a") or "") > maintenant \
                and not (suivi.get("emis_le") or "") > recent:
            return s
    return None


def varier(signaux):
    """The best of each kind first, then the second best of each, and so on: scores do not compare across families, and
    the liveliest people would take every place. `signaux`: the best first. Pure."""
    rangs, vus = [], {}
    for s in signaux:
        k = sorte(s["cle"])
        rangs.append((vus.get(k, 0), s))
        vus[k] = vus.get(k, 0) + 1
    ordre = {k: i for i, k in enumerate(ORDRE)}
    return [s for _, s in sorted(rangs, key=lambda x: (x[0], ordre.get(sorte(x[1]["cle"]), len(ORDRE))))]


# what a short list shows first, all families together
ORDRE = ("rule:misfollowed", "rule:correction", "confiance", "rule:ended", "rule:too_many", "fiche", "sujet", "mandat",
         "rule:pointless", "style", "rule:unconfirmed", "dossier", "rule:duplicate", "rule:unused", "rule:to_sort")
