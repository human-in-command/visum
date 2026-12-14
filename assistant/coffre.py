"""Coffre des connecteurs : jetons et réglages secrets dans la base, plus aucun fichier à part.

Décision du titulaire : un seul endroit, la base (déjà en 0600, déjà porteuse de toutes les données personnelles).
Une ligne de la table `secret` = (provider, compte, nature) -> valeur JSON :
- provider : `m365`, `gmail`, `imap` ;
- compte : '' pour le compte par défaut du provider, sinon le slug d'un `[compte.<slug>]` qui avait un `dossier`
  d'identifiants à lui (deux comptes Gmail) ;
- nature : `jeton` (access_token, refresh_token, expires_at, scope) ou `app` (les clés de l'ancien `app.env` :
  TENANT_ID/CLIENT_ID, CLIENT_ID/CLIENT_SECRET/ENVOI, IMAP_HOST/IMAP_PASSWORD/…).

Seul chemin d'accès : `lire` / `ecrire` / `fusionner_app`. La source est liée par la CLI (`lier(con)`) le temps d'une
commande ; un dict la remplace dans les tests (aucune base). Une écriture faite pendant une transaction de la commande
s'y joint (même connexion) ; sinon elle est validée tout de suite.

Jamais de valeur rendue hors des modules d'authentification : `resume()` ne donne que des noms et des dates.

Reprise (`reprendre`) : à l'ouverture d'une base réelle, chaque ancien fichier encore présent (`token.json`, `app.env`)
est versé dans la base puis renommé `<nom>.migre` (retour arrière : le renommer à l'envers). Un fichier déposé plus tard
est repris de même : il remplace la valeur en base. La base d'essai (`visum demo`) n'est jamais liée : rien n'y est repris.
"""
import contextlib
import contextvars
import json
import os
import sqlite3
from datetime import datetime, timezone

from . import i18n, plateforme
from .noyau import temps

PROVIDERS = ("m365", "gmail", "imap", "sms_gateway", "whatsapp", "gmessages")
NATURES = ("jeton", "app")
# réglages `app` admis par `connection --settings` (les clés des anciens app.env, rien d'autre)
CLES_APP = {
    "m365": ("TENANT_ID", "CLIENT_ID"),
    "gmail": ("CLIENT_ID", "CLIENT_SECRET", "ENVOI"),
    "imap": ("IMAP_HOST", "IMAP_PORT", "IMAP_USER", "IMAP_PASSWORD", "IMAP_SSL", "IMAP_FOLDER", "IMAP_DRAFTS_FOLDER",
             "IMAP_SENT_FOLDER", "SMTP_HOST", "SMTP_PORT", "SMTP_USER", "SMTP_PASSWORD", "SMTP_SSL", "FROM_EMAIL",
             "ENVOI"),
    "sms_gateway": ("SMS_GATEWAY_URL", "SMS_GATEWAY_USER", "SMS_GATEWAY_PASSWORD", "SMS_GATEWAY_PHONE", "ENVOI"),
    "whatsapp": ("WHATSAPP_URL", "WHATSAPP_USER", "WHATSAPP_PASSWORD", "WHATSAPP_DEVICE", "WHATSAPP_PHONE", "ENVOI"),
    "gmessages": ("GMESSAGES_URL", "GMESSAGES_TOKEN", "GMESSAGES_PHONE", "ENVOI"),
}
SUFFIXE_MIGRE = ".migre"

_source = {"con": None}
_compte = contextvars.ContextVar("coffre_compte", default="")


class CoffreAbsent(RuntimeError):
    """Aucune base liée : écrire un secret n'a nulle part où aller (code appelé hors de la CLI)."""


def _maintenant():
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


# ------------------------------------------------------------------ pur : sérialisation et lecture des anciens fichiers
def serialiser(valeur):
    """dict -> texte JSON stable (clés triées). Refuse tout ce qui n'est pas un dict de valeurs simples."""
    if not isinstance(valeur, dict):
        raise TypeError("secret: dict expected")
    for k, v in valeur.items():
        if not isinstance(k, str) or not (v is None or isinstance(v, (str, int, float, bool))):
            raise TypeError("secret: flat dict of simple values expected")
    return json.dumps(valeur, sort_keys=True, ensure_ascii=False)


def deserialiser(texte):
    """Texte JSON -> dict ; None si illisible (une ligne abîmée vaut « non connecté », jamais une trace)."""
    try:
        v = json.loads(texte)
    except (TypeError, ValueError):
        return None
    return v if isinstance(v, dict) else None


def lire_env_texte(texte, majuscules=False):
    """Contenu d'un `app.env` (CLE=VALEUR, `#` commentaires, guillemets ôtés) -> dict. Pur."""
    env = {}
    for ligne in (texte or "").splitlines():
        s = ligne.strip()
        if not s or s.startswith("#") or "=" not in s:
            continue
        k, v = s.split("=", 1)
        k = k.strip().upper() if majuscules else k.strip()
        if k:
            env[k] = v.strip().strip('"').strip("'")
    return env


def lire_fichier_ancien(chemin, nature, majuscules=False):
    """Valeur portée par un ancien fichier (`jeton` : JSON ; `app` : CLE=VALEUR), None s'il est absent ou illisible."""
    try:
        with open(chemin, encoding="utf-8") as f:
            texte = f.read()
    except (OSError, UnicodeError):
        return None
    if nature == "jeton":
        return deserialiser(texte)
    return lire_env_texte(texte, majuscules=majuscules)


def chemin_migre(chemin, existe=os.path.exists):
    """`token.json` -> `token.json.migre` ; s'il existe déjà, `token.json.migre.2`, `.3`… (jamais d'écrasement)."""
    cible = chemin + SUFFIXE_MIGRE
    n = 2
    while existe(cible):
        cible = "%s%s.%d" % (chemin, SUFFIXE_MIGRE, n)
        n += 1
    return cible


def masquer(valeur):
    """Ce qu'on peut montrer d'un secret : les noms de ses clés, jamais une valeur."""
    return sorted(valeur) if isinstance(valeur, dict) else []


# ------------------------------------------------------------------ source liée (base de la commande, ou dict en test)
def lier(source):
    """Lie le coffre à une connexion SQLite (CLI) ou à un dict (tests). `None` délie. La table `secret` vient de la
    chaîne de migrations (schema.MIGRATIONS[24]), une base 0.3.2 comprise."""
    _source["con"] = source


def delier():
    _source["con"] = None


def lie():
    return _source["con"] is not None


def compte_courant():
    return _compte.get()


@contextlib.contextmanager
def pour_compte(slug):
    """Le temps du bloc, les secrets lus et écrits sont ceux du compte `slug` ('' : compte par défaut)."""
    jeton = _compte.set(slug or "")
    try:
        yield
    finally:
        _compte.reset(jeton)


def _cle(provider, nature, compte):
    if provider not in PROVIDERS or nature not in NATURES:
        raise ValueError("secret: unknown %s/%s" % (provider, nature))
    return provider, compte_courant() if compte is None else (compte or ""), nature


def lire(provider, nature, compte=None):
    """La valeur (dict) ou None (absente, illisible, aucune base liée)."""
    p, c, n = _cle(provider, nature, compte)
    src = _source["con"]
    if src is None:
        return None
    if isinstance(src, dict):
        texte = src.get((p, c, n))
    else:
        try:
            ligne = src.execute("SELECT valeur FROM secret WHERE provider=? AND compte=? AND nature=?",
                                (p, c, n)).fetchone()
        except sqlite3.OperationalError:
            return None
        texte = ligne[0] if ligne else None
    return deserialiser(texte) if texte is not None else None


def ecrire(provider, nature, valeur, source="connexion", compte=None):
    """Remplace la valeur (dict). Lève CoffreAbsent si aucune base n'est liée."""
    p, c, n = _cle(provider, nature, compte)
    texte = serialiser(valeur)
    src = _source["con"]
    if src is None:
        raise CoffreAbsent("no database bound for connector secrets")
    if isinstance(src, dict):
        src[(p, c, n)] = texte
        return
    maintenant = _maintenant()
    src.execute("""INSERT INTO secret (provider, compte, nature, valeur, source, cree_le, maj_le)
                   VALUES (?,?,?,?,?,?,?)
                   ON CONFLICT(provider, compte, nature)
                   DO UPDATE SET valeur=excluded.valeur, source=excluded.source, maj_le=excluded.maj_le""",
                (p, c, n, texte, source, maintenant, maintenant))


REFUS_DEFINITIFS = ("invalid_grant", "interaction_required")    # OAuth: only the owner's login gets out of these


def noter_refus(provider, jeton, erreur):
    """The provider refused for good to renew `jeton`: keep the date with it (`refuse_le`), so that the state of the
    connection tells it without a call. A new token does not carry it. Never hides the failure that brings here."""
    if erreur not in REFUS_DEFINITIFS:
        return
    try:
        en_base = lire(provider, "jeton")
        if en_base and not en_base.get("refuse_le") and en_base.get("refresh_token") == jeton.get("refresh_token"):
            ecrire(provider, "jeton", dict(en_base, refuse_le=_maintenant()), source="refus")
    except (sqlite3.Error, CoffreAbsent):
        pass


def texte_refus(provider, jeton):
    """What to say of a refused connection, with the command that renews it; None when it is not refused."""
    if not jeton.get("refuse_le"):
        return None
    cible = "--account %s" % compte_courant() if compte_courant() else "--connector %s" % provider
    return i18n.m("msg.coffre.connection_refused", le=temps.heure_locale(jeton["refuse_le"]), cible=cible)


def fusionner_app(provider, valeurs, compte=None):
    """Fusionne des réglages dans `app` : une clé à valeur vide est retirée. Rend la liste triée des clés gardées."""
    actuel = dict(lire(provider, "app", compte) or {})
    for k, v in valeurs.items():
        if v == "" or v is None:
            actuel.pop(k, None)
        else:
            actuel[k] = v
    ecrire(provider, "app", actuel, source="reglages", compte=compte)
    return masquer(actuel)


def emplacement():
    """Fichier de la base liée (ce que `connection` montre à la place de l'ancien chemin du jeton), None sinon."""
    src = _source["con"]
    if src is None or isinstance(src, dict):
        return None
    for _, nom, fichier in src.execute("PRAGMA database_list"):
        if nom == "main":
            return fichier or None
    return None


def chemin_verrou(provider):
    """Verrou de renouvellement d'un jeton, à côté de la base ; '' (aucun verrou) pour une base en mémoire."""
    base = emplacement()
    if not base:
        return ""
    c = compte_courant()
    return os.path.join(os.path.dirname(base), "jeton-%s%s.lock" % (provider, ("-" + c) if c else ""))


def resume():
    """[{provider, compte, nature, cles, maj_le, source}] : ce qui est en base, sans aucune valeur."""
    src = _source["con"]
    if src is None:
        return []
    if isinstance(src, dict):
        lignes = [(p, c, n, t, None, None) for (p, c, n), t in sorted(src.items())]
    else:
        lignes = src.execute("SELECT provider, compte, nature, valeur, maj_le, source FROM secret "
                             "ORDER BY provider, compte, nature").fetchall()
    return [{"provider": p, "compte": c, "nature": n, "cles": masquer(deserialiser(t)), "maj_le": m, "source": s}
            for p, c, n, t, m, s in lignes]


# ------------------------------------------------------------------ reprise des anciens fichiers
def _meme_chemin(a, b):
    try:
        return os.path.normcase(os.path.realpath(a)) == os.path.normcase(os.path.realpath(b))
    except (OSError, ValueError):
        return False


def base_par_defaut(con, defaut=None):
    """Vrai si `con` est la base par défaut du HOME courant (`plateforme.chemin_base()`). La reprise automatique ne vise
    qu'elle : une base ouverte par `--db`, `ASSISTANT_DB` ou un `[base] chemin` à part (copie de recette, base de test)
    ne prend jamais les fichiers du poste ; pour elle, `connection --import-files` le demande explicitement."""
    if con is None or isinstance(con, dict):
        return False
    fichier = None
    for _, nom, f in con.execute("PRAGMA database_list"):
        if nom == "main":
            fichier = f
    return bool(fichier) and _meme_chemin(fichier, defaut or plateforme.chemin_base())


def texte_reprise(r):
    """Avertissement rendu à la CLI pour un fichier repris (chemins seulement)."""
    from . import i18n
    if r.get("renomme_en"):
        return i18n.t("msg.coffre.file_imported", fichier=r["fichier"], cible=r["renomme_en"])
    return i18n.t("msg.coffre.file_imported_not_renamed", fichier=r["fichier"])


def fichiers_anciens(conf=None, env=None, home=None):
    """[(provider, compte, nature, chemin, majuscules)] des anciens emplacements, dans l'ordre de reprise. Pur (aucun
    accès disque) : les comptes Gmail à `dossier` dédié s'ajoutent d'après `conf`."""
    env = os.environ if env is None else env
    d = plateforme.dossiers(env=env, home=home)
    m365 = d["conf_m365"]
    gmail = env.get("ASSISTANT_GMAIL_DIR") or os.path.join(d["conf"], "gmail")
    imap = env.get("VISUM_IMAP_ENV") or env.get("IMAP_ENV") or os.path.join(os.path.dirname(m365), "imap", "app.env")
    sortie = [
        ("m365", "", "app", os.path.join(m365, "app.env"), False),
        ("m365", "", "jeton", os.path.join(m365, "token.json"), False),
        ("gmail", "", "app", os.path.join(gmail, "app.env"), False),
        ("gmail", "", "jeton", os.path.join(gmail, "token.json"), False),
        ("imap", "", "app", imap, True),
    ]
    if conf is not None:
        from .noyau import espaces as esp_pur
        try:
            comptes = esp_pur.lire_config(conf)[1]
        except ValueError:
            comptes = []
        for c in comptes:
            if c.get("provider") == "gmail" and c.get("dossier_identifiants"):
                dossier = os.path.expanduser(c["dossier_identifiants"])
                sortie.append(("gmail", c["slug"], "app", os.path.join(dossier, "app.env"), False))
                sortie.append(("gmail", c["slug"], "jeton", os.path.join(dossier, "token.json"), False))
    return sortie


def reprendre(conf=None, env=None, home=None, existe=os.path.isfile, renommer=os.replace):
    """Verse dans la base liée chaque ancien fichier présent, puis le renomme `.migre`. Rend
    [{provider, compte, nature, fichier, renomme_en}] (chemins seulement, jamais de valeur). Un fichier illisible
    reste en place et n'est pas compté. Rien sans base liée."""
    if not lie():
        return []
    faits = []
    for provider, compte, nature, chemin, majuscules in fichiers_anciens(conf, env, home):
        if not existe(chemin):
            continue
        valeur = lire_fichier_ancien(chemin, nature, majuscules)
        if not valeur:
            continue
        ecrire(provider, nature, valeur, source="fichier:" + os.path.basename(chemin), compte=compte)
        cible = chemin_migre(chemin)
        try:
            renommer(chemin, cible)
        except OSError:
            cible = None            # versé en base, mais resté en place : repris de nouveau à la prochaine ouverture
        faits.append({"provider": provider, "compte": compte, "nature": nature, "fichier": chemin, "renomme_en": cible})
    return faits
