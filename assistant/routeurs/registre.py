"""Registre des routeurs : le cœur demande ici le routeur actif, sans connaître d'outil externe.

Contrat d'un routeur (module ou objet) :
    NOM                               nom du routeur, rendu dans les sorties (`router`)
    qui_gere(demande, env) -> dict    {candidats: [...], non_qualifie: [...], hors_perimetre: [...] (facultatif)}
                                      demande et candidats : formats de `noyau/routage.py` ;
                                      ErreurExterne si l'outil ne répond pas (le registre passe alors au repli)
    inventaire(env) -> list           facultatif : vue par poste de l'annuaire (`routage.postes_depuis_projets`),
                                      lue par `repo complete`
`env` : {con, conf, avertir(texte), lanceur (injectable, tests)}.

Configuration (`[routage]`) :
    routeur = base                    base (défaut) | commande | chemin d'un module (avec un point) | autre nom : un
                                      routeur `commande` de ce nom
    repli = base                      routeur de repli quand le routeur actif échoue ; vide : aucun repli
Les réglages du routeur `commande` sont décrits dans `commande.py`.
"""
import importlib

from .. import i18n
from ..erreurs import ErreurUsage
from . import base, commande

DEFAUT = "base"
SECTION = "routage"
FONCTIONS_CONTRAT = ("qui_gere",)


def reglage(conf, cle, defaut=""):
    if conf is None or not conf.has_section(SECTION):
        return defaut
    valeur = conf.get(SECTION, cle, fallback=None)
    return defaut if valeur is None else valeur.strip()


def manque_au_contrat(routeur):
    return [f for f in FONCTIONS_CONTRAT if not callable(getattr(routeur, f, None))]


def _verifier(routeur, nom):
    manque = manque_au_contrat(routeur)
    if manque:
        raise ErreurUsage(i18n.t("msg.routage.incomplete_router", routeur=nom, missing=", ".join(manque)),
                          code="config_invalide")
    return routeur


def construire(nom, conf):
    """Le routeur `nom` (pur hors import d'un module nommé par la configuration)."""
    nom = (nom or "").strip() or DEFAUT
    if nom == DEFAUT:
        return base
    if "." in nom:
        try:
            module = importlib.import_module(nom)
        except ImportError as e:
            raise ErreurUsage(i18n.t("msg.routage.import_failed", routeur=nom, detail=e), code="config_invalide")
        return _verifier(module, nom)
    if nom == commande.NOM or reglage(conf, "commande"):
        return commande.Routeur(nom, conf)
    raise ErreurUsage(i18n.t("msg.routage.unknown_router", routeur=nom, section=SECTION), code="config_invalide")


def actif(conf):
    """Le routeur choisi par `[routage] routeur` (défaut : `base`)."""
    return construire(reglage(conf, "routeur", DEFAUT), conf)


def repli(conf, routeur):
    """Le routeur de repli de `routeur` (`[routage] repli`, défaut `base`), ou None (aucun, ou c'est le même)."""
    nom = reglage(conf, "repli", DEFAUT)
    if not nom or nom == getattr(routeur, "NOM", None):
        return None
    return construire(nom, conf)
