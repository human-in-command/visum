"""Compte et système d'où vient une ligne (visum#135, pur) : ce que `collecte comptes-reprendre` corrige.

Le canal fait foi : un message, un envoi ou un événement vient du système et du compte de son canal. Un compte déjà noté
n'est jamais remplacé ; un compte qui n'est pas certain reste vide."""

# les liens que la collecte et les envois posent eux-mêmes (les autres sont ajoutés à la main : jamais touchés)
LIENS = {("message", "message_id"), ("envoi", "message")}


def comptes_certains(comptes, canaux):
    """{id de canal: compte} des canaux sans compte dont le système n'a qu'un seul compte."""
    pris = {(c["systeme"], c["compte_id"], c["ref_externe"]) for c in canaux}
    trouves = {}
    for c in canaux:
        if c["compte_id"] is not None:
            continue
        candidats = [x for x in comptes if x["provider"] == c["systeme"]]
        if len(candidats) != 1:
            continue
        seul = candidats[0]
        autres = {s for s in pris if s[0] == c["systeme"] and s[1] not in (None, seul["id"])}
        if not autres and (c["systeme"], seul["id"], c["ref_externe"]) not in pris:
            trouves[c["id"]] = seul
    return trouves


def _complets(lignes, compte_de):
    """{id: {"compte_id", "espace_id"}} des lignes sans compte dont le canal en a un."""
    plan = {}
    for x in lignes:
        compte_id, espace_id = compte_de.get(x["canal_id"], (None, None))
        if x["compte_id"] is None and compte_id is not None:
            plan[x["id"]] = {"compte_id": compte_id,
                             "espace_id": espace_id if x["espace_id"] is None else x["espace_id"]}
    return plan


def plan_reprise(comptes, canaux, evenements, envois, liens):
    """Ce qu'il faut corriger. `canaux` : [{id, systeme, ref_externe, compte_id, espace_id}] ; `evenements`, `envois` :
    [{id, canal_id, compte_id, espace_id}] ; `liens` : [{id, objet_table, objet_id, type, valeur, systeme, canal_id}].
    Rend {"canaux", "evenements", "envois": {id: valeurs}, "liens": {id: bon système, ou None si le bon lien existe déjà},
    "sans_compte": {table: nombre de lignes qui restent sans compte}}."""
    certains = comptes_certains(comptes, canaux)
    plan_canaux = _complets([dict(c, canal_id=c["id"]) for c in canaux],
                            {i: (x["id"], x["espace_id"]) for i, x in certains.items()})
    compte_de = {c["id"]: (c["compte_id"], c["espace_id"]) for c in (dict(c, **plan_canaux.get(c["id"], {})) for c in canaux)}
    plan = {"canaux": plan_canaux, "evenements": _complets(evenements, compte_de), "envois": _complets(envois, compte_de)}
    plan["sans_compte"] = {nom: sum(1 for x in lignes if x["compte_id"] is None) - len(plan[nom])
                           for nom, lignes in (("canaux", canaux), ("evenements", evenements), ("envois", envois))}
    systeme_de = {c["id"]: c["systeme"] for c in canaux}
    systemes = set(systeme_de.values())
    connus = {(x["objet_table"], x["objet_id"], x["systeme"], x["type"], x["valeur"]) for x in liens}
    plan["liens"] = {}
    for x in liens:
        bon = systeme_de.get(x["canal_id"])
        if bon is None or x["systeme"] == bon or x["systeme"] not in systemes or (x["objet_table"], x["type"]) not in LIENS:
            continue
        cle = (x["objet_table"], x["objet_id"], bon, x["type"], x["valeur"])
        plan["liens"][x["id"]] = None if cle in connus else bon
        connus.add(cle)
    return plan
