"""Services sur les discussions (canaux) : lister, poser une discussion connue (ex. le chat de notes du titulaire), mode
réactif temporaire."""
from .connecteurs import registre
from . import collecte, erreurs, i18n
from .noyau import depot, regles, temps
from .services_preflight import trouver_canal

TYPES = ("conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", "agenda")
# le mode réactif avance un réveil que le calme retient ; le chat de notes réveille déjà tout de suite, un agenda
# n'a pas de message
TYPES_REACTIFS = ("conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe")


def canal_lister(con, args, ctx):
    ou, p = ["1=1"], []
    if args.get("type"):
        ou.append("c.type=?")
        p.append(args["type"])
    if args.get("cherche"):
        ou.append("(c.titre LIKE ? OR c.ref_externe LIKE ?)")
        p += ["%" + args["cherche"] + "%"] * 2
    where = " AND ".join(ou)
    total = depot.un(con, "SELECT COUNT(*) AS n FROM canal c WHERE %s" % where, p)["n"]
    lignes = depot.tous(con, """SELECT c.id, c.systeme, c.type, c.titre, c.ref_externe, c.chaud_jusqu_a, c.reactif_jusqu_a,
        (SELECT COUNT(*) FROM message m WHERE m.canal_id=c.id) AS messages,
        (SELECT MAX(recu_le) FROM message m WHERE m.canal_id=c.id) AS dernier
        FROM canal c WHERE %s ORDER BY dernier DESC LIMIT ?""" % where, p + [args.get("limite", 30)])
    for x in lignes:
        x["dernier_paris"] = temps.heure_locale(x.pop("dernier")) if x["dernier"] else None
        x["chaud"] = bool(x.pop("chaud_jusqu_a"))
        x["reactif"] = regles.est_reactif(x.pop("reactif_jusqu_a"), ctx.maintenant())
        x["ref_externe"] = x["ref_externe"][:40]
    info = regles.info_troncature(len(lignes), total)
    if info["tronque"]:
        ctx.avertir(i18n.t("msg.services_canal.list_truncated", shown=len(lignes), total=info["total"]))
    return {"canaux": lignes, "total": info["total"], "tronque": info["tronque"]}


def canal_poser(con, args, ctx):
    """Crée (ou retrouve) une discussion connue. L'identifiant externe est celui de Graph (ex. « 48:notes »)."""
    if args["type"] not in TYPES:
        raise erreurs.ErreurUsage(i18n.t("msg.services_canal.unknown_type", type=args["type"]))
    systeme = args.get("systeme") or registre.systeme()
    with depot.transaction(con):
        ex = depot.un(con, "SELECT * FROM canal WHERE systeme=? AND ref_externe=?", (systeme, args["ref"]))
        if ex:
            return {"canal": ex["id"], "cree": False}
        cid = depot.inserer(con, "canal", {"systeme": systeme, "type": args["type"], "ref_externe": args["ref"],
                                           "titre": args.get("titre")}, par=ctx.par, tracer=True)
    return {"canal": cid, "cree": True}


def _reportes_en_attente(con, canal_id):
    """Messages de la discussion dont le réveil attend encore le calme (lot N18) : ce qu'un mode réactif va libérer."""
    return depot.un(con, """SELECT COUNT(*) AS n FROM message WHERE canal_id=? AND reveil_reporte_info IS NOT NULL
                            AND statut IN ('nouveau','a_lire','a_repondre')""", (canal_id,))["n"]


def canal_reactif(con, args, ctx):
    """active, prolonge ou retire le mode réactif d'une discussion (décision pure : `regles.fin_mode_reactif`).
    Seul chemin d'écriture de `canal.reactif_jusqu_a`, tracé dans `historique` ; la collecte ne fait que le lire."""
    now = ctx.maintenant()
    c = trouver_canal(con, args["canal"])
    if c["type"] not in TYPES_REACTIFS:
        raison = (i18n.t("msg.services_canal.notes_already_immediate") if c["type"] == "notes"
                  else i18n.t("msg.services_canal.calendar_not_conversation"))
        raise erreurs.ErreurUsage(i18n.t("msg.services_canal.not_reactive", id=c["id"], type=c["type"], raison=raison))
    retirer = bool(args.get("retirer"))
    if retirer:
        minutes = None
    else:
        minutes = args.get("minutes")
        if minutes is None:                     # 0 reste 0 : il doit être refusé, pas remplacé par le défaut
            minutes = regles.REACTIF_MIN_DEFAUT
    try:
        nouvelle = regles.fin_mode_reactif(c["reactif_jusqu_a"], now, minutes)
    except ValueError as e:
        raise erreurs.ErreurUsage(str(e))
    actif_avant = regles.est_reactif(c["reactif_jusqu_a"], now)
    if retirer:
        action = "retire"
    elif not actif_avant:
        action = "active"
    elif nouvelle == c["reactif_jusqu_a"]:
        action = "inchange"
    else:
        action = "prolonge"
    with depot.transaction(con):
        depot.modifier(con, "canal", c["id"], {"reactif_jusqu_a": nouvelle}, par=ctx.par)
    actif = regles.est_reactif(nouvelle, now)
    reste_min = int((temps.analyser(nouvelle) - temps.analyser(now)).total_seconds() // 60) if actif else 0
    en_attente = _reportes_en_attente(con, c["id"])
    sortie = {"canal": c["id"], "titre": c["titre"], "type": c["type"], "ref_externe": c["ref_externe"][:40],
              "action": action, "actif_avant": actif_avant, "actif": actif,
              "reactif_jusqu_a": temps.heure_locale(nouvelle) if actif else None,
              "minutes": minutes, "reste_min": reste_min, "reportes_en_attente": en_attente}
    if not actif:
        return sortie
    if en_attente:
        sortie["note"] = i18n.t("msg.services_canal.released_next_pass", n=en_attente)
    if not temps.en_creneau(temps.analyser(now), ctx.conf.getint("collecte", "heure_debut"),
                            ctx.conf.getint("collecte", "heure_fin")):
        ctx.avertir(i18n.t("msg.services_canal.outside_window", debut=ctx.conf.get("collecte", "heure_debut"),
                           fin=ctx.conf.get("collecte", "heure_fin")))
    return sortie


def canal_reactifs(con, args, ctx):
    """discussions en mode réactif, fenêtre ouverte (lecture pure)."""
    now = temps.analyser(ctx.maintenant())
    lignes = []
    for c in collecte.canaux_reactifs(con, ctx.maintenant()):
        lignes.append({"canal": c["id"], "titre": c["titre"], "type": c["type"], "ref_externe": c["ref_externe"][:40],
                       "reactif_jusqu_a": temps.heure_locale(c["reactif_jusqu_a"]),
                       "reste_min": int((temps.analyser(c["reactif_jusqu_a"]) - now).total_seconds() // 60),
                       "reportes_en_attente": _reportes_en_attente(con, c["id"])})
    return {"canaux": lignes}


COMMANDES = [
    {"nom": "canal lister", "aide": "known conversations (chats, mail threads), most recent first",
     "args": [("--type", {"choices": TYPES}), ("--cherche", {"help": "part of the title or identifier"}),
              ("--limite", {"type": int, "default": 30})], "fn": canal_lister},
    {"nom": "canal poser", "aide": "register a known conversation (e.g. the owner's notes chat, by its external id)",
     "args": [("--ref", {"required": True}), ("--type", {"required": True, "choices": TYPES}),
              ("--titre", {}), ("--systeme", {"help": "default: the active connector"})], "fn": canal_poser},
    {"nom": "canal reactif", "aide": "temporary reactive mode for a conversation: wake-ups skip the 2-min quiet "
                                     "window, chat polled every 15s; enables or extends (never shortens), --retirer "
                                     "turns it off",
     "args": [("canal", {"help": "id, external reference or exact title of the conversation"}),
              ("--minutes", {"type": int, "default": regles.REACTIF_MIN_DEFAUT,
                             "help": "duration from now, 1 to %d (default %d)"
                                     % (regles.REACTIF_MIN_MAX, regles.REACTIF_MIN_DEFAUT)}),
              ("--retirer", {"action": "store_true", "help": "turn reactive mode off early"})],
     "fn": canal_reactif},
    {"nom": "canal reactifs", "aide": "conversations currently in reactive mode", "args": [], "fn": canal_reactifs},
]
