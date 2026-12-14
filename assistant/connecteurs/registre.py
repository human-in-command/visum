"""Registre des connecteurs : le cœur ne nomme aucun fournisseur, il demande ici le connecteur actif.

Un connecteur est un module (ou un objet) qui tient le contrat de `base.py` : collecte, lecture, aides du pre-flight et
envoi. Son nom (`NOM`) est aussi la valeur de `canal.systeme`, `identite.systeme`, `lien.systeme` et `curseur.systeme`.

- connecteurs livrés avec l'application : `INTEGRES` (nom -> module, importé à la demande seulement) ;
- un autre : `enregistrer(nom, module_ou_chemin)`, ou `[connecteur] module = mon.paquet.connecteur` dans assistant.ini ;
- le connecteur « actif » (`configurer`, `systeme`, `actif`) n'est que celui PAR DÉFAUT : le fournisseur du premier
  `[compte.*]` (sinon `[connecteur] module`), pour ce qui ne vise ni compte ni objet. Plusieurs comptes et connecteurs
  vivent dans la même instance (même configuration, même base) : `connecteurs/__init__.py` charge par `charger(nom)` le
  connecteur de chaque compte ou de l'objet visé.

Ce module est le seul, hors de `connecteurs/<nom>/`, qui connaisse un connecteur par son nom.
"""
import importlib

from .. import i18n
from ..erreurs import ErreurExterne, ErreurUsage
from .base import manque_au_contrat

DEFAUT = "m365"
INTEGRES = {"m365": "assistant.connecteurs.m365.connecteur",
            "gmail": "assistant.connecteurs.gmail.connecteur",
            "imap": "assistant.connecteurs.imap.connecteur",
            "sms_gateway": "assistant.connecteurs.sms_gateway",
            "whatsapp": "assistant.connecteurs.whatsapp",
            "gmessages": "assistant.connecteurs.gmessages",
            "demo": "assistant.connecteurs.demo.connecteur"}

_cibles = dict(INTEGRES)      # nom -> chemin de module (texte) ou module / objet déjà chargé
_actif = DEFAUT
_seul = None                  # verrou : seul ce connecteur peut se charger (base d'essai : "demo")


def enregistrer(nom, cible):
    """Ajoute (ou remplace) un connecteur : `cible` est un chemin de module ou un module / objet déjà chargé."""
    nom = (nom or "").strip()
    if not nom:
        raise ErreurUsage(i18n.t("msg.registre.connector_without_name"), code="config_invalide")
    _cibles[nom] = cible
    return nom


def retirer(nom):
    """Retire un connecteur ajouté (les connecteurs livrés reviennent à leur définition d'origine)."""
    global _actif
    if nom in INTEGRES:
        _cibles[nom] = INTEGRES[nom]
    else:
        _cibles.pop(nom, None)
        if _actif == nom:
            _actif = DEFAUT


def noms():
    return tuple(sorted(_cibles))


def _importer(chemin):
    try:
        return importlib.import_module(chemin)
    except ImportError as e:
        raise ErreurUsage(i18n.t("msg.registre.import_failed", connector=chemin, detail=e), code="config_invalide")


def charger(nom=None):
    """Le connecteur demandé (l'actif par défaut), importé et vérifié contre le contrat."""
    nom = nom or _actif
    if _seul and nom != _seul:
        raise ErreurUsage(i18n.t("msg.registre.locked", connector=nom, only=_seul), code="config_invalide")
    cible = _cibles.get(nom)
    if cible is None:
        raise ErreurUsage(i18n.t("msg.registre.unknown_connector", connector=nom, known=", ".join(noms())),
                          code="config_invalide")
    module = _importer(cible) if isinstance(cible, str) else cible
    manque = manque_au_contrat(module)
    if manque:
        raise ErreurUsage(i18n.t("msg.registre.incomplete_connector", connector=nom, missing=", ".join(manque)),
                          code="config_invalide")
    return module


def configurer(valeur=None):
    """Choisit le connecteur actif : un nom connu, ou le chemin d'un module qui porte son `NOM`. Vide = le défaut.
    Un connecteur connu n'est pas importé ici (seulement à son premier usage)."""
    global _actif
    valeur = (valeur or "").strip() or DEFAUT
    if _seul:
        return _seul        # verrouillé (base d'essai) : l'actif reste celui du verrou ; `charger` refuse tout autre
    if valeur not in _cibles:
        if "." not in valeur:
            raise ErreurUsage(i18n.t("msg.registre.unknown_connector", connector=valeur, known=", ".join(noms())),
                              code="config_invalide")
        module = _importer(valeur)
        valeur = enregistrer(getattr(module, "NOM", None), module)
    _actif = valeur
    return valeur


def verrouiller(nom):
    """Après cet appel, seul `nom` peut être actif ou chargé (base d'essai : aucun connecteur réel, même routé par un
    canal ou un compte). Sans retour arrière dans le processus ; `None` lève le verrou (tests seulement)."""
    global _seul, _actif
    _seul = nom
    if nom:
        _actif = nom


def systeme():
    """Nom du connecteur actif, tel qu'il est écrit en base (sans l'importer)."""
    return _actif


def actif():
    """Le module du connecteur actif."""
    return charger()


def libelle(nom=None):
    """Nom lisible du système distant, pour les messages (« Graph » pour M365)."""
    mod = charger(nom) if nom else actif()
    return getattr(mod, "LIBELLE", None) or (nom or systeme())


def libelle_capacite(nom):
    """Ce que sait faire une capacité, en mots du lecteur (jamais le nom interne de la fonction) (pur)."""
    return i18n.t_ou("label.capacite." + nom, None) or i18n.t("label.capacite.defaut")


def reseau_social(systeme):
    """Le connecteur de ce système se déclare-t-il réseau social (attribut de module `SOCIAL_NETWORK = True`,
    visum#165) ? Faux s'il ne se charge pas : le type du canal décide alors seul."""
    if not systeme:
        return False
    try:
        return bool(getattr(charger(systeme), "SOCIAL_NETWORK", False))
    except Exception:       # noqa: BLE001 : un connecteur absent ne change pas le niveau par défaut
        return False


def signale_mentions(systeme):
    """Le connecteur de ce système dit-il si un message nomme le titulaire (attribut de module `MENTIONS = True`,
    visum#174) ? Faux s'il ne se charge pas."""
    try:
        return bool(systeme) and bool(getattr(charger(systeme), "MENTIONS", False))
    except Exception:       # noqa: BLE001 : un connecteur absent ne dit rien
        return False


def capacite(nom, connecteur=None):
    """La fonction ou la valeur `nom` du connecteur demandé (actif par défaut) ; refus clair s'il ne sait pas le faire."""
    mod = charger(connecteur) if isinstance(connecteur, str) else (connecteur or actif())
    sys_nom = getattr(mod, "NOM", None) or (connecteur if isinstance(connecteur, str) else systeme())
    valeur = getattr(mod, nom, None)
    if valeur is None:
        raise ErreurExterne(i18n.t("msg.registre.capability_missing", connector=sys_nom,
                                   capability=libelle_capacite(nom)))
    return valeur
