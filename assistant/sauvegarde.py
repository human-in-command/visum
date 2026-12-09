"""Sauvegarde cohérente de la base (API de sauvegarde de sqlite3), copie en 0600 (Windows : ACL du dossier), rotation.

Heure choisie pour passer avant la sauvegarde générale du poste (restic vers 02:03 UTC sur le poste d'origine) : unité à 01:30 UTC.
La copie est écrite sous un nom `.tmp`, vérifiée (`PRAGMA integrity_check`), puis posée par `os.replace`.
"""
import os
import re
import sqlite3
from datetime import datetime, timezone

from . import i18n, plateforme
from .erreurs import ErreurExterne, ErreurUsage

GARDER = 5
GARDER_JOURS = 7     # en plus : la première copie de chacun des derniers jours (UTC), donc celle de la nuit
_RE_NOM = re.compile(r"^assistant-\d{8}-\d{4}\.db$")


def nom_sauvegarde(dt_utc):
    """assistant-AAAAMMJJ-HHMM.db (heure UTC : l'ordre des noms est l'ordre du temps)."""
    return dt_utc.astimezone(timezone.utc).strftime("assistant-%Y%m%d-%H%M.db")


def a_supprimer(noms, garder=GARDER, jours=GARDER_JOURS):
    """Noms de sauvegarde à supprimer : tous sauf les `garder` plus récents et la première copie de chacun des `jours`
    derniers jours sauvegardés (des copies manuelles ou de mise à jour ne chassent pas celles des nuits passées) ; les
    autres fichiers sont ignorés."""
    valides = sorted(n for n in noms if _RE_NOM.match(n))
    premieres = {}
    for n in valides:
        premieres.setdefault(n[:len("assistant-AAAAMMJJ")], n)
    gardes = set(valides[-garder:] if garder > 0 else [])
    gardes |= set(sorted(premieres.values())[-jours:] if jours > 0 else [])
    return [n for n in valides if n not in gardes]


def dossier_par_defaut(con):
    """`sauvegardes/` à côté du fichier de la base ouverte (= ~/.local/state/assistant/sauvegardes en production ;
    Windows : %LOCALAPPDATA%\\assistant\\sauvegardes)."""
    for _, nom, fichier in con.execute("PRAGMA database_list"):
        if nom == "main" and fichier:
            return os.path.join(os.path.dirname(fichier), "sauvegardes")
    raise ErreurExterne(i18n.t("msg.sauvegarde.no_file"))


def preparer_dossier(dossier, makedirs=os.makedirs):
    """Crée le dossier de sauvegarde ; un dossier impossible (parent absent, droits) est une erreur d'usage, pas une
    trace Python."""
    try:
        makedirs(dossier, mode=0o700, exist_ok=True)
    except OSError as e:
        raise ErreurUsage(i18n.t("msg.sauvegarde.dossier_impossible", dossier=dossier,
                                 detail=e.strerror or e.__class__.__name__)) from None


def sauvegarder(con, dossier=None, maintenant=None, garder=GARDER):
    dossier = dossier or dossier_par_defaut(con)
    preparer_dossier(dossier)
    nom = nom_sauvegarde(maintenant or datetime.now(timezone.utc))
    final, tmp = os.path.join(dossier, nom), os.path.join(dossier, nom + ".tmp")
    for f in (tmp, tmp + "-wal", tmp + "-shm", tmp + "-journal"):
        if os.path.exists(f):
            os.remove(f)
    ancien = os.umask(0o077)
    try:
        copie = sqlite3.connect(tmp)
        try:
            con.backup(copie)
            copie.execute("PRAGMA journal_mode=DELETE")
        finally:
            copie.close()
    finally:
        os.umask(ancien)
    plateforme.proteger(tmp)
    verif = sqlite3.connect(tmp)
    try:
        resultat = verif.execute("PRAGMA integrity_check").fetchone()[0]
    finally:
        verif.close()
    if resultat != "ok":
        os.remove(tmp)
        raise ErreurExterne(i18n.t("msg.sauvegarde.corrupt_copy", detail=str(resultat)[:100]))
    os.replace(tmp, final)
    supprimees = a_supprimer(os.listdir(dossier), garder)
    for n in supprimees:
        os.remove(os.path.join(dossier, n))
    return {"chemin": final, "taille": os.path.getsize(final), "integrite": "ok",
            "gardees": sorted(n for n in os.listdir(dossier) if _RE_NOM.match(n)), "supprimees": supprimees}
