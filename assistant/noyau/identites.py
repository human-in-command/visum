"""Identifiants rattachés à une personne par son nom seul (visum#144, pur).

Avant visum#144, la collecte rattachait un compte ou une adresse inconnus à la personne de même nom, avec une ligne
d'`historique` (table `personne`, champ `identite_rattachee`, valeur `graph:<type>`). Ces rattachements restent en place :
l'agent les relit, les confirme ou les retire ; sa décision est une ligne d'`historique` sur l'identité."""
from . import temps
from .fusion import personne_finale

CHAMP = "identite_rattachee"
CHAMP_DECISION = "lien_par_le_nom"
CONFIRME, RETIRE = "confirme", "retire"
ANCIENS_TYPES = {"aad_id": "compte_id"}     # le type « compte_id » s'est appelé ainsi
TOLERANCE_S = 60                            # l'identité et sa ligne d'historique s'écrivent dans la même seconde


def rattachees_par_le_nom(journal, identites, fusions):
    """Ids des identités que la collecte a rattachées par le nom. `journal` : lignes d'`historique` du champ `CHAMP`
    ({ligne_id, apres, le}) ; `identites` : [{id, personne_id, type, cree_le}] ; `fusions` : {absorbée: gardée} (une
    identité suit la fiche gardée). Une ligne désigne l'identité de ce type, chez cette personne, née au même instant."""
    trouvees = set()
    for j in journal:
        type_ = str(j["apres"] or "").rpartition(":")[2]
        type_ = ANCIENS_TYPES.get(type_, type_)
        personne = personne_finale(j["ligne_id"], fusions)
        proches = []
        for i in identites:
            if i["type"] != type_ or personne_finale(i["personne_id"], fusions) != personne:
                continue
            ecart = abs((temps.analyser(i["cree_le"]) - temps.analyser(j["le"])).total_seconds())
            if ecart <= TOLERANCE_S:
                proches.append((ecart, i["id"]))
        if proches:
            trouvees.add(min(proches)[1])
    return trouvees
