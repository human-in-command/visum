"""Commande `connexion` : connecter l'application au compte du titulaire. Le parcours appartient au connecteur
actif : pour Microsoft 365, `connecteurs/m365/connexion.py` (device code).
"""
from . import connecteurs
from .connecteurs import registre


def cmd_connexion(con, args, ctx, **injections):
    conf = ctx.conf if ctx is not None else None
    prov, cpt_cfg = connecteurs.compte_de_objet(con, conf, args=args)
    conn = registre.charger(prov) if any(args.get(k) for k in ("compte", "connecteur", "espace", "categorie", "outil")) else None
    with connecteurs.avec_compte(cpt_cfg):
        return registre.capacite("connexion", conn)(bool(args.get("etat")), **injections)


COMMANDES = [
    {"nom": "connexion",
     "aide": "connect the app to the owner's account on the active connector provider (e.g. device code flow); "
             "token never displayed; --etat shows token scopes",
     "args": [("--etat", {"action": "store_true", "help": "read-only: validity, expiry and scopes of the token on disk"}),
              ("--espace", {"help": "target or filter space (slug or name)"}),
              ("--categorie", {"choices": ("perso", "pro", "autre"), "help": "space category (personal|work|other)"}),
              ("--compte", {"help": "target or filter account (slug or identifier)"}),
              ("--outil", {"help": "target or filter tool (e.g. outlook, teams, gmail, gcal)"}),
              ("--connecteur", {"help": "target or filter connector (e.g. m365, gmail)"})],
     "fn": cmd_connexion},
]
