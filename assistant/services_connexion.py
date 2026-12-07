"""Commande `connexion` : connecter l'application au compte du titulaire. Le parcours appartient au connecteur
actif : pour Microsoft 365, `connecteurs/m365/connexion.py` (device code).

Réglages et jetons vivent dans la base (`coffre.py`) :
- `--reglages` (`--settings`) : lit des lignes CLE=VALEUR sur l'entrée standard (sans écho sur un terminal) et les range
  en base pour le connecteur visé ; une clé vide est retirée ; seules les clés connues du connecteur sont admises ;
- `--importer-fichiers` (`--import-files`) : verse dans la base ouverte les anciens fichiers du poste (`token.json`, `app.env`)
  et les renomme `.migre` ; automatique sur la base par défaut, explicite pour toute autre ;
- `--etat` montre aussi les NOMS des réglages en base, jamais une valeur.
"""
import getpass
import sys

from . import coffre, connecteurs, i18n
from .connecteurs import registre
from .erreurs import ErreurUsage


def lire_entree(entree=None, sur_terminal=None, saisir=getpass.getpass, afficher=None):
    """Texte des lignes CLE=VALEUR. Terminal : une ligne à la fois sans écho, jusqu'à une ligne vide ; sinon tout
    le flux."""
    entree = entree or sys.stdin
    terminal = entree.isatty() if sur_terminal is None else sur_terminal
    if not terminal:
        return entree.read()
    (afficher or (lambda t: print(t, file=sys.stderr, flush=True)))(i18n.t("msg.coffre.settings_prompt"))
    lignes = []
    while True:
        ligne = saisir("")
        if not ligne.strip():
            return "\n".join(lignes)
        lignes.append(ligne)


def reglages_admis(provider, texte):
    """dict des réglages lus, ou ErreurUsage (connecteur sans réglages, clé inconnue, rien de lu). Pur."""
    admis = coffre.CLES_APP.get(provider)
    if not admis:
        raise ErreurUsage(i18n.t("msg.coffre.no_settings_for_connector", connecteur=provider))
    valeurs = coffre.lire_env_texte(texte, majuscules=True)
    if not valeurs:
        raise ErreurUsage(i18n.t("msg.coffre.settings_empty"))
    inconnues = sorted(set(valeurs) - set(admis))
    if inconnues:
        raise ErreurUsage(i18n.t("msg.coffre.settings_unknown", cles=", ".join(inconnues), admis=", ".join(admis)))
    return valeurs


def cmd_connexion(con, args, ctx, entree=None, **injections):
    conf = ctx.conf if ctx is not None else None
    prov, cpt_cfg = connecteurs.compte_de_objet(con, conf, args=args)
    if args.get("reglages") or args.get("importer_fichiers"):
        if not coffre.lie():
            raise ErreurUsage(i18n.t("msg.coffre.no_secrets_here"))
        if args.get("importer_fichiers"):
            faits = coffre.reprendre(conf)
            return {"repris": [{"provider": r["provider"], "compte": r["compte"], "nature": r["nature"],
                                "fichier": r["fichier"], "renomme_en": r["renomme_en"]} for r in faits],
                    "stockage": coffre.emplacement()}
        valeurs = reglages_admis(prov, entree if isinstance(entree, str) else lire_entree(entree))
        slug = connecteurs.slug_coffre(cpt_cfg)
        cles = coffre.fusionner_app(prov, valeurs, compte=slug)
        return {"provider": prov, "compte": slug or None, "reglages": cles, "stockage": coffre.emplacement()}
    conn = registre.charger(prov) if any(args.get(k) for k in ("compte", "connecteur", "espace", "categorie", "outil")) else None
    with connecteurs.avec_compte(cpt_cfg):
        rendu = registre.capacite("connexion", conn)(bool(args.get("etat")), **injections)
        if args.get("etat") and isinstance(rendu, dict) and prov in coffre.CLES_APP:
            rendu = dict(rendu, reglages=coffre.masquer(coffre.lire(prov, "app")))
    return rendu


COMMANDES = [
    {"nom": "connexion",
     "aide": "connect the app to the owner's account on the active connector provider (e.g. device code flow); "
             "tokens and settings are kept in the database, never displayed; --etat shows token scopes",
     "args": [("--etat", {"action": "store_true", "help": "read-only: validity, expiry and scopes of the stored token"}),
              ("--reglages", {"action": "store_true",
                              "help": "read KEY=VALUE lines on standard input (no echo on a terminal, empty line to "
                                      "finish) and store them in the database for the connector; an empty value "
                                      "removes a key"}),
              ("--importer-fichiers", {"action": "store_true",
                               "help": "move the old token.json / app.env files into the opened database and rename "
                                       "them .migre (automatic on the default database)"}),
              ("--espace", {"help": "target or filter space (slug or name)"}),
              ("--categorie", {"choices": ("perso", "pro", "autre"), "help": "space category (personal|work|other)"}),
              ("--compte", {"help": "target or filter account (slug or identifier)"}),
              ("--outil", {"help": "target or filter tool (e.g. outlook, teams, gmail, gcal)"}),
              ("--connecteur", {"help": "target or filter connector (e.g. m365, gmail)"})],
     "fn": cmd_connexion},
]
