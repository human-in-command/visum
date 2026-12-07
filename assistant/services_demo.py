"""`visum demo` : crée la base d'essai (données fictives, connecteur `demo`) dans un dossier à part.

La commande n'ouvre jamais la base par défaut (`sans_base`) : elle crée `<dossier>/demo.db` et dit comment s'en servir
(`visum --db <chemin> …`). Voir `assistant/demo.py`.
"""
import os

from . import demo, i18n


def cmd_demo(con, args, ctx):
    base_reelle = os.path.expanduser(ctx.conf.get("base", "chemin", fallback="") or "") or None
    r = demo.creer(args.get("dossier"), force=bool(args.get("force")), base_reelle=base_reelle)
    db = r["base"]
    prog = i18n.prog()
    r["usage"] = i18n.t("msg.demo.usage", prog=prog, db=db)
    r["try"] = ["%s --db %s %s" % (prog, db, c) for c in (
        "to-handle",
        "context message %d" % demo.MESSAGE_DEMANDE,
        "proposal show %d" % r["proposition"],
    )]
    return r


COMMANDES = [
    {"nom": "demo", "sans_base": True,
     "aide": "create a fictional trial database in a separate folder (no account needed, nothing can be sent)",
     "args": [("--dossier", {"help": "folder for demo.db (default: ./visum-demo)"}),
              ("--force", {"action": "store_true", "help": "recreate an existing trial database"})],
     "fn": cmd_demo},
]
