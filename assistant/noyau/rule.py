"""Rules: the one kind of thing the agent must remember (`rule add|list|show|attach|remove`). Pure.

A rule is a sentence, one or several **moments** when it matters, and **targets** on zero or more axes. The agent says
where a rule belongs; Visum keeps it and filters on these certain facts, never on the words of the rule.

Not to be confused with `regles.py` (the guardrails and the mode matrix) nor with `suivi.py` (the follow-up rules): a
rule here is read by the agent, it never allows nor blocks anything.

Here a rule is a dict: `id`, `texte`, `moments` (list), `cibles` ({axis: [ids]}), `source`, `fin_le`, `rang`,
`a_trier`, `retiree_le`, `remplacee_par_id`, `origine_table`, `categorie`. Lists are given oldest first.
"""

MOMENTS = ("message_received", "writing", "owner_card", "closing", "meeting", "resuming", "delegating", "owner_word")

# axis -> column of `rule_target`, the most precise first (that order settles ties)
COLONNES = {"discussion": "canal_id", "personne": "personne_id", "groupe": "groupe_id", "sujet": "sujet_id",
            "type_discussion": "canal_type", "compte": "compte_id", "espace": "espace_id"}
# scopes of the decisions of before: kept on the rules that came with them, never offered for a new one
COLONNES_HERITEES = {"dossier": "dossier_id", "message": "message_id"}
TOUTES_COLONNES = {**COLONNES, **COLONNES_HERITEES}
TABLES = {"discussion": "canal", "personne": "personne", "groupe": "groupe", "sujet": "sujet", "compte": "compte",
          "espace": "espace", "dossier": "dossier", "message": "message"}

MOTS_CONSEILLES = 25
MAX_LECONS = 10          # former lessons still to sort, in one pre-flight
DITE, DEDUITE = "dit_titulaire", "deduit"


# ---------------------------------------------------------------- the filter
def active(regle, maintenant):
    """Neither removed, nor replaced, nor past its end date."""
    return not regle.get("retiree_le") and not (regle.get("fin_le") and regle["fin_le"] <= maintenant)


def concerne(regle, contexte):
    """Every axis the rule fills holds at least one target of `contexte` ({axis: ids}). No target: always."""
    return all(set(ids) & set(contexte.get(axe) or ()) for axe, ids in regle["cibles"].items() if ids)


def touche(regle, contexte):
    """At least one target of the rule, on any axis, is in `contexte`."""
    return any(set(ids) & set(contexte.get(axe) or ()) for axe, ids in regle["cibles"].items())


def _ordre(regle):
    axes = [a for a, ids in regle["cibles"].items() if ids]
    noms = list(TOUTES_COLONNES)
    rang = regle.get("rang")
    return (-len(axes), min((noms.index(a) for a in axes), default=len(noms)),
            rang is None, rang or 0, -regle["id"])


def ranger(regles):
    """The most precise first: number of axes, then the most precise axis, then `rang`, then the newest."""
    return sorted(regles, key=_ordre)


def filtrer(regles, moment, contexte, maintenant):
    """The sorted rules to show at `moment` in `contexte`, the most precise first."""
    return ranger(r for r in regles if active(r, maintenant) and not r["a_trier"] and moment in r["moments"]
                  and concerne(r, contexte))


def est_generale(regle):
    """A general rule: no target on any axis, so it applies wherever its moment does."""
    return not any((regle.get("cibles") or {}).values())


def separer_generales(regles_avec_moment):
    """([(rule, moment)] contextual, [ids of the general ones]): the split behind the compact rendering, the order
    of each side kept."""
    contextuelles, generales = [], []
    for r, m in regles_avec_moment:
        if est_generale(r):
            generales.append(r["id"])
        else:
            contextuelles.append((r, m))
    return contextuelles, generales


# ---------------------------------------------------------------- the readers
# A rule to sort (carried over by migration 37) has no moment yet: until the agent attaches it, it comes out exactly
# where the decision or the lesson it was came out.
def a_montrer(regles, moments, contexte, maintenant, generales):
    """([(rule, the moment it is shown for)], {moment: number of its general rules left out}): every rule attached to
    `contexte`, then the general ones, `generales` at most for each moment; a rule of several moments shows once."""
    moment_de, de_moment = {}, {}
    for moment in moments:
        trouvees = filtrer(regles, moment, contexte, maintenant)
        rattachees = [r for r in trouvees if any(r["cibles"].values())]
        de_moment[moment] = [r for r in trouvees if not any(r["cibles"].values())]
        for r in rattachees + de_moment[moment][:generales]:
            moment_de.setdefault(r["id"], moment)
    choisies = ranger(r for r in regles if r["id"] in moment_de)
    restes = {m: sum(r["id"] not in moment_de for r in libres) for m, libres in de_moment.items()}
    return [(r, moment_de[r["id"]]) for r in choisies], {m: n for m, n in restes.items() if n}


def a_trier_pour_ecrire(regles, contexte, maintenant):
    """Pre-flight -> (rules still to sort, number left out), the newest first: the former decisions touching the context,
    and `MAX_LECONS` former lessons, touching it or on tone."""
    a_trier = [r for r in reversed(regles) if r["a_trier"] and active(r, maintenant)]
    decisions = [r for r in a_trier if r["origine_table"] != "lecon" and touche(r, contexte)]
    lecons = [r for r in a_trier if r["origine_table"] == "lecon" and (touche(r, contexte) or r["categorie"] == "ton")]
    return decisions + lecons[:MAX_LECONS], len(lecons[MAX_LECONS:])


def pour_accueil(regles, maintenant):
    """`welcome`: the rules of the moment `resuming`, whatever their targets, then the ones to sort (but the former
    decisions about one relationship, which `welcome` never listed)."""
    actives = [r for r in regles if active(r, maintenant)]
    return ranger(r for r in actives if not r["a_trier"] and "resuming" in r["moments"]) + [
        r for r in actives if r["a_trier"] and not (r["origine_table"] == "decision" and r["categorie"] == "relation")]


def du_contexte(regles, contexte, maintenant):
    """`context …`: the rules, whatever their moment, general or touching the context (lessons to sort left out, as
    before)."""
    return ranger(r for r in regles if active(r, maintenant) and not (r["a_trier"] and r["origine_table"] == "lecon")
                  and (not any(r["cibles"].values()) or touche(r, contexte)))


# ---------------------------------------------------------------- adding, attaching, replacing
def exige_parole(regle):
    """Rewording, ending or removing a rule the owner stated takes the owner's approval; attaching it does not."""
    return regle["source"] == DITE


def _cles_cibles(regle):
    return {(axe, i) for axe, ids in regle["cibles"].items() for i in ids}


def memes_cibles(regles, cibles, moments, maintenant):
    """The active rules with exactly the same targets and at least one common moment."""
    voulu = _cles_cibles({"cibles": cibles})
    return ranger(r for r in regles if active(r, maintenant) and _cles_cibles(r) == voulu
                  and set(r["moments"]) & set(moments))


def nombre_mots(texte):
    return len((texte or "").split())


def ascendance(rid, regles, vus=None):
    """The rules `rid` replaced, each with the ones it replaced in turn (`remplacees`), back to the original words.
    A loop in the links, which no command can create, stops the walk."""
    vus = (vus or frozenset()) | {rid}
    return [dict(r, remplacees=ascendance(r["id"], regles, vus)) for r in sorted(regles, key=lambda r: r["id"])
            if r.get("remplacee_par_id") == rid and r["id"] not in vus]


# ---------------------------------------------------------------- migration 37
def reprendre(decisions, lecons, remplacements, journaux, existants):
    """The rules the `decision` and `lecon` rows become, oldest first, numbered from 1.

    `remplacements`: {lesson id: id of the lesson replacing it}; `journaux`: {log entry id: {axis: ids}}, whose people
    and topic become the targets of a lesson; `existants`: {axis: ids in the database}, a target no longer there being
    left out. Texts are kept to the letter. A current row arrives to sort; a closed one arrives removed."""
    brutes = []
    for d in decisions:
        axe = {"canal": "discussion"}.get(d["portee_table"], d["portee_table"])
        brutes.append((d["cree_le"], "decision", d["id"], d, {axe: [d["portee_id"]]} if axe else {},
                       DITE, d["valide_au"]))
    for l in lecons:
        retiree = None if l["statut"] == "active" else l["obsolete_le"] or l["cree_le"]
        brutes.append((l["cree_le"], "lecon", l["id"], l, journaux.get(l["journal_id"]) or {},
                       DITE if l["parole_id"] else DEDUITE, retiree))
    brutes.sort(key=lambda b: b[:3])
    numeros = {(table, ident): n for n, (_, table, ident, *_) in enumerate(brutes, 1)}
    liens = {("decision", d["remplace_id"]): ("decision", d["id"])
             for d in sorted(decisions, key=lambda x: x["id"]) if d["remplace_id"] is not None}
    liens.update({("lecon", a): ("lecon", b) for a, b in remplacements.items()})
    sortie = []
    for cree_le, table, ident, ligne, cibles, source, retiree in brutes:
        sortie.append({
            "id": numeros[(table, ident)], "cree_le": cree_le, "texte": ligne["texte"], "source": source,
            "parole_id": ligne["parole_id"], "dite_le": ligne.get("dite_le"), "ticket": ligne.get("ticket"),
            "a_trier": 0 if retiree else 1, "retiree_le": retiree,
            "remplacee_par_id": numeros.get(liens.get((table, ident))) if retiree else None,
            "origine_table": table, "origine_id": ident, "categorie": ligne["categorie"],
            "cibles": [(axe, i) for axe, ids in cibles.items() if axe in TOUTES_COLONNES
                       for i in dict.fromkeys(ids) if i in existants.get(axe, ())]})
    return sortie
