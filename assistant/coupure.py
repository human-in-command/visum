"""Lists that cut themselves (visum#172): one place for the limit and the "cut" notice.

A list command with a limit returns the true `total` and `tronque` (truncated), and warns, naming the option to use, when
the reader gets only part of it. `--limit 0` lists everything.
"""
from . import i18n
from .noyau import depot, regles


def limite_sql(args, defaut):
    """Value for `LIMIT ?`: `--limit N`, else `defaut` (None: no limit), `--limit 0`: no limit (SQLite: -1). Pure."""
    v = args.get("limite")
    if v is None:
        v = defaut
    if v is None or int(v) <= 0:
        return -1
    return int(v)


def signaler(con, ctx, affiches, depuis, params=()):
    """`{"total", "tronque"}` for a list showing `affiches` rows out of `SELECT … FROM <depuis>` (the FROM and WHERE
    of the listing query, without ORDER or LIMIT); warns when it is cut."""
    total = depot.un(con, "SELECT COUNT(*) AS n FROM " + depuis, list(params))["n"]
    info = regles.info_troncature(affiches, total)
    if info["tronque"]:
        ctx.avertir(i18n.t("msg.coupure.list_truncated", shown=affiches, total=info["total"]))
    return info
