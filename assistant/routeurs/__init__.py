"""Routeurs : « qui gère ce sujet ? », sur le modèle des connecteurs (`assistant/connecteurs/`).

Un routeur répond, pour un sujet, une personne, un message ou un texte libre, par les dépôts qui le gèrent, avec leurs
postes, chemins et agents. Des DONNÉES seulement, jamais une commande de lancement.

- `base` (défaut) : les tables de la base (`depot`, `depot_poste`, `depot_agent`, `sujet_depot`), aucun service externe ;
- `commande` : un outil externe (annuaire de projets) appelé en ligne de commande, réponse JSON (contrat dans
  `commande.py`) ; un nom de routeur autre que les noms livrés désigne un routeur `commande` de ce nom ;
- un autre : le chemin d'un module qui tient le contrat (`registre.py`).

Le choix se fait dans `[routage]` de la configuration ; aucun outil externe n'est nommé dans le code.
"""
