"""Commandes de collecte et de sauvegarde : collecter, collecte etat, collecte amorcer, sauvegarder,
message couverture-reprendre."""
import importlib
import signal
import time
from datetime import datetime, timedelta, timezone

from . import collecte, historique, i18n, notification, plateforme, sauvegarde
from .connecteurs import registre
from .erreurs import ErreurExterne, ErreurUsage
from .noyau import depot, recherche as rch, regles, temps


def _chemin_base(con):
    for _, nom, fichier in con.execute("PRAGMA database_list"):
        if nom == "main" and fichier:
            return fichier
    return None


class _Verrou:
    """Une seule collecte à la fois (verrou non bloquant à côté de la base, `plateforme.Verrou`)."""

    def __init__(self, con, nom="collecte"):
        base = _chemin_base(con)
        self.chemin = (base + ".%s.lock" % nom) if base else None
        self.verrou = None

    def __enter__(self):
        self.verrou = plateforme.Verrou(self.chemin)        # non bloquant ; fcntl ou msvcrt selon le système
        return self.verrou.__enter__()

    def __exit__(self, *a):
        return self.verrou.__exit__(*a)


def _connecteur():
    return registre.actif()


def _connecteur_compte(cpt, filtres_explicites=False):
    """Retourne le connecteur correspondant à `cpt['provider']` (ne réutilise `_connecteur()` que s'il correspond
    au provider cible ou est un double de test sans filtre explicite)."""
    if not filtres_explicites:
        defaut = _connecteur()
        nom_defaut = getattr(defaut, "NOM", None)
        if nom_defaut == cpt.get("provider") or nom_defaut is None:
            return defaut
    return registre.charger(cpt["provider"])


def _pont(necessaire):
    if not necessaire:
        return None
    try:
        return importlib.import_module("assistant.pont")
    except ImportError as e:
        raise ErreurExterne(i18n.t("msg.services_collecte.bridge_missing", erreur=e))


def _notifieur(con, ctx, necessaire):
    """Ce qui signe les réveils : mode `bridge` = le module `bridge`, exactement comme avant ; sinon
    l'adaptateur de `notification` (chat de notes, ou commande)."""
    if not necessaire or notification.avec_pont(ctx.conf):
        return _pont(necessaire)
    return notification.notifieur(con, ctx)


def _mode(con, args):
    if args.get("ombre"):
        return "ombre"
    m = depot.reglage(con, "mode_collecte", "reel")
    return m if m in ("ombre", "reel") else "reel"


def _creneau(ctx, now, espace_cfg=None):
    debut = (espace_cfg or {}).get("heure_debut")
    if debut is None:
        debut = ctx.conf.getint("collecte", "heure_debut")
    fin = (espace_cfg or {}).get("heure_fin")
    if fin is None:
        fin = ctx.conf.getint("collecte", "heure_fin")
    jo = (espace_cfg or {}).get("jours_ouvres_seulement")
    if jo is None:
        jo = True
    return temps.en_creneau(temps.analyser(now), debut, fin, jours_ouvres_seulement=jo)


def mode_hors_creneau(conf, creneau, force):
    """Que fait la passe ? 'complete' (dans le créneau ou --force), 'notes' (hors créneau : le chat de notes du titulaire
    seulement, `collecte.notes_hors_creneau=1` et un chat de notes configuré), 'rien' (pur)."""
    if creneau or force:
        return "complete"
    if conf.getint("collecte", "notes_hors_creneau") and collecte.refs_notes_configurees(conf.get("collecte", "chats_notes")):
        return "notes"
    return "rien"


def voie_teams(conf, creneau, force, minute_paris):
    """Que fait la passe Teams (timer 1 min) ? 'teams' (créneau ou --force : chats + chat de notes + boucle), 'notes' (hors
    créneau : le chat de notes seulement, une minute sur cinq comme), 'rien' (pur)."""
    if creneau or force:
        return "teams"
    if conf.getint("collecte", "notes_hors_creneau") and collecte.refs_notes_configurees(conf.get("collecte", "chats_notes")):
        return "notes" if minute_paris % 5 == 0 else "rien"
    return "rien"


def _recul_restant(con, genre, maintenant):
    return collecte.pause_en_cours(depot.reglage(con, "recul_%s_jusqua" % genre), maintenant)


def _noter_limitation(con, ctx, genre, stats, maintenant):
    """Bilan de limitation de la passe : un 429 vu => recul (double de 120 s à 15 min, jamais sous le
    Retry-After), une ligne au journal ; sinon le recul retombe à zéro. Rend la ligne de recul ou None."""
    cle_s, cle_j = "recul_%s_s" % genre, "recul_%s_jusqua" % genre
    actuel = int(depot.reglage(con, cle_s, "0") or 0)
    if stats and stats.get("http_429"):
        recul, pause = collecte.recul_apres_429(actuel, stats.get("retry_after_max_s"))
        jusqua = temps.vers_utc_iso(temps.analyser(maintenant) + timedelta(seconds=pause))
        depot.poser_reglage(con, cle_s, str(recul), par="code")
        depot.poser_reglage(con, cle_j, jusqua, par="code")
        ligne = i18n.t("msg.services_collecte.provider_throttled", n=stats["http_429"],
                       retry_after=stats.get("retry_after_max_s") or "?", genre=genre, pause=pause, recul=recul)
        ctx.avertir(ligne)
        return ligne
    if actuel:
        depot.poser_reglage(con, cle_s, "0", par="code")
        depot.poser_reglage(con, cle_j, "", par="code")
    return None


def _comptes_collecte(con, ctx, args):
    """Liste les comptes actifs à collecter selon `ctx.conf` et les filtres CLI (`--espace`, `--categorie`, `--compte`,
    `--outil`, `--connecteur`). Synchronise `espace` / `compte` en base (idempotent)."""
    from . import connecteurs
    from .noyau import espaces as esp_pur
    sync = connecteurs.synchroniser_base(con, ctx.conf)
    esps, cpts = esp_pur.lire_config(ctx.conf)
    esp_map = {e["slug"]: e for e in esps}
    filt = esp_pur.filtrer_comptes(
        cpts, esp_map,
        espace=args.get("espace"), categorie=args.get("categorie"),
        compte=args.get("compte"), outil=args.get("outil"), connecteur=args.get("connecteur"),
        seulement_actifs=True,
    )
    out = []
    for c in filt:
        row = sync["comptes"].get(c["slug"])
        out.append(dict(c, id=row["id"] if row else None, espace_id=row["espace_id"] if row else None,
                        _espace_cfg=esp_map.get(c["espace"])))
    return out


def _options_compte(base_opts, cpt):
    opts = dict(base_opts)
    if cpt.get("agendas"):
        opts["agendas_gmail"] = cpt["agendas"]
    if cpt.get("chats_notes"):
        opts["chats_notes"] = collecte.refs_notes_configurees(cpt["chats_notes"])
    return opts


def cmd_collecter(con, args, ctx):
    """Collecte multi-espaces / multi-comptes : `collecter` = mails + agendas + indexation (timer 5 min) ;
    `collecter --teams` = chats Teams + chat de notes + boucle des chats chauds (timer 1 min). Isolation d'erreur par compte."""
    from . import connecteurs
    now = ctx.maintenant()
    teams = bool(args.get("teams"))
    creneau = _creneau(ctx, now)
    force = args.get("force")
    cibles = _comptes_collecte(con, ctx, args)
    if not cibles:
        return {"fait": False, "raison": i18n.t("msg.services_collecte.no_account_paused")}
    if teams:
        minute = temps.analyser(temps.heure_locale(now)).minute
        voie = voie_teams(ctx.conf, creneau, force, minute)
        if voie == "rien":
            return {"fait": False, "raison": i18n.t("msg.services_collecte.outside_hours", debut=ctx.conf.get(
                "collecte", "heure_debut"), fin=ctx.conf.get("collecte", "heure_fin"))}
    else:
        if not force:
            cibles = [c for c in cibles if _creneau(ctx, now, c.get("_espace_cfg"))]
        if not cibles:
            return {"fait": False, "raison": i18n.t("msg.services_collecte.outside_hours_space", debut=ctx.conf.get(
                "collecte", "heure_debut"), fin=ctx.conf.get("collecte", "heure_fin"))}
        voie = "complete"
    genre = "teams" if teams else "mails"
    reste = _recul_restant(con, genre, now)
    if reste and not force:
        return {"fait": False, "raison": i18n.t("msg.services_collecte.backoff", reste=reste)}
    mode, a_sec = _mode(con, args), bool(args.get("a_sec"))
    notifieur = _notifieur(con, ctx, mode == "reel" and not a_sec)
    if teams:
        base_options = ({"seulement_teams": True, "forcer_canaux_equipe": bool(force)}
                        if voie == "teams" else {"seulement_notes": True})
        limite = collecte.DUREE_BOUCLE_TEAMS_S
    else:
        base_options, limite = {"sans_teams": True}, collecte.DUREE_BOUCLE_MAX_S
    filtres_explicites = any(args.get(k) for k in ("espace", "categorie", "compte", "outil", "connecteur"))
    with _Verrou(con, "teams" if teams else "collecte") as libre:
        if not libre:
            return {"fait": False, "raison": i18n.t("msg.services_collecte.already_running_kind",
                                                     genre="Teams" if teams else "mails")}
        if len(cibles) == 1:
            cpt = cibles[0]
            conn = _connecteur_compte(cpt, filtres_explicites)
            with connecteurs.avec_compte(cpt):
                if hasattr(conn, "reinitialiser_statistiques"):
                    conn.reinitialiser_statistiques()
                rapport = collecte.executer(
                    con, ctx, conn, notifieur, mode, a_sec,
                    conversation=teams and not args.get("sans_conversation"),
                    options=_options_compte(base_options, cpt), limite_s=limite,
                    compte_id=cpt.get("id"), espace_id=cpt.get("espace_id"),
                )
                stats = conn.statistiques() if hasattr(conn, "statistiques") else None
            rapport["stats_connecteur"] = stats
            rapport["limitation"] = None if a_sec else _noter_limitation(con, ctx, genre, stats, ctx.maintenant())
            rapport["fait"] = True
            rapport["voie"] = voie
            rapport["compte"] = cpt["slug"]
            rapport["espace"] = cpt["espace"]
            return rapport

        # Multi-comptes : isolation d'erreur par compte
        par_compte, erreurs = {}, []
        for idx, cpt in enumerate(cibles):
            est_dernier = (idx == len(cibles) - 1)
            try:
                conn = registre.charger(cpt["provider"])
                with connecteurs.avec_compte(cpt):
                    if hasattr(conn, "reinitialiser_statistiques"):
                        conn.reinitialiser_statistiques()
                    r = collecte.executer(
                        con, ctx, conn, notifieur, mode, a_sec,
                        conversation=teams and not args.get("sans_conversation"),
                        options=_options_compte(base_options, cpt), limite_s=limite,
                        compte_id=cpt.get("id"), espace_id=cpt.get("espace_id"),
                        indexer=est_dernier,
                    )
                    r["stats_connecteur"] = conn.statistiques() if hasattr(conn, "statistiques") else None
                    r["espace"] = cpt["espace"]
                    r["provider"] = cpt["provider"]
                    par_compte[cpt["slug"]] = r
                    if r.get("erreur"):
                        erreurs.append("%s : %s" % (cpt["slug"], r["erreur"]))
            except Exception as e:      # noqa: BLE001 : isolation d'erreur entre comptes
                msg = "%s: %s" % (type(e).__name__, str(e)[:250])
                par_compte[cpt["slug"]] = {"espace": cpt["espace"], "provider": cpt["provider"], "erreur": msg}
                erreurs.append("%s : %s" % (cpt["slug"], msg))
                ctx.avertir(i18n.t("msg.services_collecte.account_failed", compte=cpt["slug"], erreur=msg))
        return {"fait": True, "voie": voie, "multi_comptes": True, "comptes": list(par_compte),
                "par_compte": par_compte, "erreurs": erreurs}


def cmd_amorcer(con, args, ctx):
    from . import connecteurs
    a_sec = bool(args.get("a_sec"))
    cibles = _comptes_collecte(con, ctx, args)
    if not cibles:
        return {"fait": False, "raison": i18n.t("msg.services_collecte.no_account")}
    filtres_explicites = any(args.get(k) for k in ("espace", "categorie", "compte", "outil", "connecteur"))
    with _Verrou(con) as libre:
        if not libre:
            return {"fait": False, "raison": i18n.t("msg.services_collecte.already_running")}
        if len(cibles) == 1:
            cpt = cibles[0]
            conn = _connecteur_compte(cpt, filtres_explicites)
            with connecteurs.avec_compte(cpt):
                rapport = collecte.executer(
                    con, ctx, conn, None, "reel", a_sec, conversation=False, amorcage=True,
                    options=_options_compte({}, cpt), compte_id=cpt.get("id"), espace_id=cpt.get("espace_id"),
                )
            rapport["fait"] = True
            rapport["compte"] = cpt["slug"]
            return rapport
        par_compte = {}
        for cpt in cibles:
            try:
                conn = registre.charger(cpt["provider"])
                with connecteurs.avec_compte(cpt):
                    par_compte[cpt["slug"]] = collecte.executer(
                        con, ctx, conn, None, "reel", a_sec, conversation=False, amorcage=True,
                        options=_options_compte({}, cpt), compte_id=cpt.get("id"), espace_id=cpt.get("espace_id"),
                    )
            except Exception as e:      # noqa: BLE001
                par_compte[cpt["slug"]] = {"erreur": "%s: %s" % (type(e).__name__, str(e)[:250])}
        return {"fait": True, "multi_comptes": True, "par_compte": par_compte}


def couverture_comptes(con, filtres=None):
    """Date du plus ancien message stocké par compte actif (lecture pure).

    `filtres` : dict optionnel (`espace`, `categorie`, `compte`, `outil`).
    Rend `[{"compte": slug, "provider": provider, "couvert_depuis": utc_iso | None, "messages": int}, ...]`.
    """
    f = filtres or {}
    joint_outil = ""
    params = []
    if f.get("outil"):
        joint_outil = " AND lower(c.outil)=?"
        params.append(f["outil"].strip().casefold())
    where = ["cp.actif=1"]
    if f.get("espace"):
        val = f["espace"].strip().casefold()
        where.append("(lower(e.slug)=? OR lower(e.nom)=?)")
        params.extend([val, val])
    if f.get("categorie"):
        where.append("lower(e.categorie)=?")
        params.append(f["categorie"].strip().casefold())
    if f.get("compte"):
        val = f["compte"].strip().casefold()
        where.append("(lower(cp.slug)=? OR lower(cp.identifiant)=?)")
        params.extend([val, val])
    lignes = depot.tous(
        con,
        "SELECT cp.slug AS compte, cp.provider, MIN(m.recu_le) AS couvert_depuis, COUNT(m.id) AS messages "
        "FROM compte cp "
        "LEFT JOIN espace e ON e.id=cp.espace_id "
        "LEFT JOIN canal c ON c.compte_id=cp.id" + joint_outil + " "
        "LEFT JOIN message m ON m.canal_id=c.id "
        "WHERE " + " AND ".join(where) + " "
        "GROUP BY cp.id ORDER BY cp.id",
        tuple(params),
    )
    if lignes or any(f.get(k) for k in ("espace", "categorie", "compte")):
        return [{"compte": r["compte"], "provider": r["provider"],
                 "couvert_depuis": r["couvert_depuis"], "messages": r["messages"]} for r in lignes]
    where_c, params_c = ["c.compte_id IS NULL"], []
    if f.get("outil"):
        where_c.append("lower(c.outil)=?")
        params_c.append(f["outil"].strip().casefold())
    herites = depot.tous(
        con,
        "SELECT c.systeme AS compte, c.systeme AS provider, MIN(m.recu_le) AS couvert_depuis, COUNT(m.id) AS messages "
        "FROM canal c LEFT JOIN message m ON m.canal_id=c.id "
        "WHERE " + " AND ".join(where_c) + " "
        "GROUP BY c.systeme ORDER BY c.systeme",
        tuple(params_c),
    )
    return [{"compte": r["compte"], "provider": r["provider"],
             "couvert_depuis": r["couvert_depuis"], "messages": r["messages"]} for r in herites]


def bloc_couverture(con, ctx, depuis_utc=None, filtres=None):
    """Bloc `couverture` + avertissement d'une ligne si au moins un compte n'a pas une couverture complète (lecture pure)."""
    comptes = couverture_comptes(con, filtres)
    signales = rch.couverture_recherche(comptes, depuis_utc=depuis_utc, maintenant_utc=ctx.maintenant())
    if not signales:
        return None
    entrees, morceaux = [], []
    for c in signales:
        local = temps.heure_locale(c["couvert_depuis"])
        entrees.append({"compte": c["compte"], "provider": c["provider"], "couvert_depuis": local})
        morceaux.append("%s: %s" % (c["compte"], local[:10]))
    avert = i18n.t("msg.services_recherche.coverage_partial", details=", ".join(morceaux))
    ctx.avertir(avert)
    return {"comptes": entrees, "avertissement": avert}


def cmd_etat(con, args, ctx):
    now = ctx.maintenant()
    passes = []
    for p in depot.tous(con, "SELECT * FROM passe ORDER BY id DESC LIMIT ?", (int(args.get("passes") or 10),)):
        duree = None
        if p["fin"]:
            duree = int((temps.analyser(p["fin"]) - temps.analyser(p["debut"])).total_seconds())
        passes.append({"id": p["id"], "debut": temps.heure_locale(p["debut"]), "duree_s": duree, "mode": p["mode"],
                       "genre": "teams" if p["connecteur"].endswith(":teams") else "mails",
                       "nouveaux": p["nouveaux"], "erreurs": (p["erreurs"] or "")[:200] or None})
    systeme = registre.systeme()
    ligne = collecte.ligne_curseurs(con, systeme, collecte.compte_actif(con, ctx.conf, systeme))
    curseurs = collecte.valeur_curseurs(ligne)
    resume = {"mails_vus": len(curseurs.get("mails_vus") or []), "chats": len(curseurs.get("chats") or {}),
              "canaux_equipe": len(curseurs.get("canaux_equipe") or {}),
              "evenements": len(curseurs.get("agenda") or {}),
              "notes": {ref: (v or [None])[0] for ref, v in (curseurs.get("notes") or {}).items()},
              "limites_signalees": curseurs.get("limites_signalees") or [],
              "maj": temps.heure_locale(ligne["maj_le"]) if ligne and ligne["maj_le"] else None}
    chauds = [{"canal_id": c["id"], "type": c["type"], "chaud_jusqu_a": temps.heure_locale(c["chaud_jusqu_a"])}
              for c in collecte.canaux_chauds(con, now)]
    reactifs = [{"canal_id": c["id"], "type": c["type"], "reactif_jusqu_a": temps.heure_locale(c["reactif_jusqu_a"])}
                for c in collecte.canaux_reactifs(con, now)]       # relus comme des chats chauds
    ouverts = depot.un(con, "SELECT COUNT(*) AS n FROM reveil WHERE pris_en_compte_le IS NULL")["n"]
    recents = [r["erreurs"] for r in depot.tous(con, "SELECT erreurs FROM passe ORDER BY id DESC LIMIT 10")]
    comptes = [
        {"compte": c["compte"], "provider": c["provider"],
         "couvert_depuis": temps.heure_locale(c["couvert_depuis"]) if c["couvert_depuis"] else None,
         "messages": c["messages"]}
        for c in couverture_comptes(con)
    ]
    return {"mode_collecte": depot.reglage(con, "mode_collecte", "reel"), "dans_le_creneau": _creneau(ctx, now),
            "passes": passes, "curseurs": resume, "comptes": comptes, "chats_chauds": chauds, "canaux_reactifs": reactifs,
            "reveils_ouverts": ouverts,
            "echecs_consecutifs": collecte.echecs_en_tete(recents)}


def cmd_historique(con, args, ctx):
    """Rattrapage historique (lot N9) : lecture seule de Microsoft 365, écriture en base (sauf --a-sec), aucun réveil."""
    if args.get("etat"):
        return historique.etat_curseurs(con)
    choix = [bool(args.get("chat")), bool(args.get("personne")), bool(args.get("tout"))]
    if sum(choix) > 1:
        raise ErreurUsage(i18n.t("msg.services_collecte.exclusive_filters"))
    jours = args.get("jours") if args.get("jours") is not None else historique.JOURS_DEFAUT
    if jours < 1 or jours > 800:
        raise ErreurUsage(i18n.t("msg.services_collecte.days_range"))
    jusqu_a = _date_lot(args.get("jusqu_a"), "--until")
    if jusqu_a and temps.analyser(jusqu_a) <= temps.analyser(historique.debut_fenetre(ctx.maintenant(), jours)):
        raise ErreurUsage(i18n.t("msg.services_collecte.history_empty_window"))
    o = {"jours": jours, "jusqu_a": jusqu_a, "chat": args.get("chat"), "budget_secondes": args.get("budget_secondes"),
         "a_sec": bool(args.get("a_sec")), "reprendre": bool(args.get("reprendre")), "pause_s": args.get("pause"),
         "chats": args.get("seulement") != "mails", "mails": args.get("seulement") != "chats"}
    if args.get("personne"):
        from .services_memoire import resoudre_personne
        o["personne_id"] = resoudre_personne(con, args["personne"], ctx)["id"]
    connecteur = _connecteur()
    if not hasattr(connecteur, "page_mails"):        # 
        raise ErreurExterne(i18n.t("msg.services_collecte.no_history_backfill", connecteur=registre.systeme()))
    return historique.executer(con, ctx, connecteur, o, progression=bool(args.get("progression")))


def cmd_sauvegarder(con, args, ctx):
    return sauvegarde.sauvegarder(con, args.get("dossier"), datetime.now(timezone.utc),
                                  int(args.get("garder") or sauvegarde.GARDER))


def plan_couverts(con, discussions=None):
    """Read-only backfill plan of `covered_by_reply` (`regles.plan_couverture`) over the conversations that still hold
    an open message of others (only `discussions` when given) -> (plan, {canal_id: {"titre", "type"}})."""
    types = regles.CANAUX_COUVERTURE_DIRECTE + regles.CANAUX_COUVERTURE_GROUPE
    sql = ("SELECT DISTINCT c.id, c.type, c.titre FROM canal c JOIN message m ON m.canal_id=c.id WHERE c.type IN (%s) "
           "AND m.statut IN (%s)" % (",".join("?" * len(types)), ",".join("?" * len(regles.STATUTS_ACTIFS))))
    params = list(types + regles.STATUTS_ACTIFS)
    if discussions is not None:
        sql += " AND c.id IN (%s)" % ",".join("?" * len(discussions))
        params += list(discussions)
    canaux = {r["id"]: {"titre": r["titre"], "type": r["type"]} for r in depot.tous(con, sql, params)}
    if not canaux:
        return [], {}
    messages_par_canal = {}
    for m in depot.tous(con, collecte.SQL_DISCUSSION_COUVERTURE + "WHERE m.canal_id IN (%s)"
                        % ",".join("?" * len(canaux)), list(canaux)):
        messages_par_canal.setdefault(m["canal_id"], []).append(m)
    plan = regles.plan_couverture(messages_par_canal, {k: v["type"] for k, v in canaux.items()},
                                  collecte.phrases_attente())
    return plan, canaux


def _date_lot(valeur, option):
    """`--before` / `--since` value -> UTC ISO (a date without a time is local midnight), None when absent."""
    if not valeur:
        return None
    try:
        return temps.saisie_vers_utc_iso(valeur)
    except ValueError:
        raise ErreurUsage(i18n.t("msg.services_collecte.backfill_covered_bad_date", option=option,
                                 valeur=valeur)) from None


def ids_messages(valeurs):
    """`--messages 1043,1047` (repeatable) -> [1043, 1047] ; None when absent (pur). ErreurUsage on a non-integer."""
    if not valeurs:
        return None
    ids = []
    for v in valeurs if isinstance(valeurs, (list, tuple)) else [valeurs]:
        for morceau in str(v).replace(" ", ",").split(","):
            if not morceau:
                continue
            if not morceau.isdigit():
                raise ErreurUsage(i18n.t("msg.services_collecte.backfill_covered_bad_ids", valeur=morceau))
            ids.append(int(morceau))
    return ids


def cmd_couverture_reprendre(con, args, ctx):
    """`message backfill-covered` (visum#22, #79): close the open messages of others that a later owner reply covers
    with certainty, as the collection now does. Batch filters (AND): `--before`, `--since`, `--messages`,
    `--conversation`. Dry run by default, grouped by conversation; `--apply` backs up the database first, then closes
    exactly what the same filtered dry run lists (`clos` by `code`, reason `covered_by_reply #<reply id>`). Output:
    counts, dates and ids, never message text."""
    if args.get("a_sec") and args.get("appliquer"):
        raise ErreurUsage(i18n.t("msg.services_envoi.dry_run_or_apply"))
    avant, depuis = _date_lot(args.get("avant"), "--before"), _date_lot(args.get("depuis"), "--since")
    if avant and depuis and temps.analyser(depuis) >= temps.analyser(avant):
        raise ErreurUsage(i18n.t("msg.services_collecte.backfill_covered_empty_window"))
    ids = ids_messages(args.get("messages"))
    discussions = args.get("discussion") or None
    appliquer = bool(args.get("appliquer"))
    plan, canaux = plan_couverts(con, discussions)
    plan = regles.filtrer_plan_couverture(plan, avant=avant, depuis=depuis, messages=ids, discussions=discussions)
    groupes = regles.plan_par_discussion(plan, canaux)
    sortie = {"a_sec": not appliquer, "sauvegarde": None,
              "filtres": {"avant": avant, "depuis": depuis, "messages": ids, "discussions": discussions},
              "total": len(plan), "discussions": len(groupes), "ids": [p["message_id"] for p in plan],
              "par_discussion": groupes, "messages": plan, "messages_clos": []}
    if appliquer and plan:
        sortie["sauvegarde"] = sauvegarde.sauvegarder(con, None, datetime.now(timezone.utc))["chemin"]
        maintenant = ctx.maintenant()
        with depot.transaction(con):
            for p in plan:
                depot.ajouter_etat(con, "message_statut", "message_id", p["message_id"], "clos", par="code",
                                   raison=p["raison"], le=maintenant)
        sortie["messages_clos"] = sortie["ids"]
    sortie["message"] = (i18n.t("msg.services_collecte.backfill_covered_applied", n=len(plan), d=len(groupes))
                         if appliquer else
                         i18n.t("msg.services_collecte.backfill_covered_dry_run", n=len(plan), d=len(groupes)))
    return sortie


def _dormir_interruptible(secondes, arret_fn):
    """Dort par tranches courtes pour réagir vite à SIGINT/SIGTERM sans dépendre d'un OS."""
    if secondes <= 0:
        return
    fin = time.monotonic() + float(secondes)
    while not arret_fn():
        reste = fin - time.monotonic()
        if reste <= 0:
            return
        time.sleep(min(0.5, reste))


def cmd_veiller(con, args, ctx):
    """Démon de veille portable (Linux, macOS, Windows, Docker — zéro systemd/cron).

    Enchaîne `collecter` à cadence configurable (`--intervalle`, défaut 300 s) et, si `--avec-teams`,
    intercale les passes rapides `--teams` (`--intervalle-teams`, défaut 60 s). Respecte les créneaux
    horaires configurés par espace et isole toute erreur réseau transitoire entre passes.
    """
    intervalle = max(0.0, float(args.get("intervalle") if args.get("intervalle") is not None else 300))
    intervalle_teams = max(0.0, float(args.get("intervalle_teams") if args.get("intervalle_teams") is not None else 60))
    avec_teams = bool(args.get("avec_teams"))
    tours_max = int(args.get("tours") or 0)
    arret = {"stop": False, "signal": None}

    def _on_signal(signum, _frame):
        arret["stop"] = True
        arret["signal"] = signum

    anciens = {}
    for sig_nom in ("SIGINT", "SIGTERM"):
        sig = getattr(signal, sig_nom, None)
        if sig is not None:
            try:
                anciens[sig] = signal.getsignal(sig)
                signal.signal(sig, _on_signal)
            except (ValueError, OSError):
                pass

    tours, erreurs, dernier = 0, 0, None
    prochain_complet = 0.0
    prochain_teams = 0.0
    try:
        while not arret["stop"]:
            maintenant_m = time.monotonic()
            base_args = {k: args.get(k) for k in ("ombre", "a_sec", "force", "sans_conversation",
                                                  "espace", "categorie", "compte", "outil", "connecteur")}
            fait_un_tour = False
            if maintenant_m >= prochain_complet:
                tours += 1
                fait_un_tour = True
                try:
                    dernier = cmd_collecter(con, dict(base_args, teams=False), ctx)
                except Exception as e:      # noqa: BLE001 : résilience démon
                    erreurs += 1
                    dernier = {"fait": False, "erreur": "%s: %s" % (type(e).__name__, str(e)[:250])}
                    ctx.avertir(i18n.m("msg.services_collecte.watch_full_failed", erreur=dernier["erreur"]))
                prochain_complet = time.monotonic() + intervalle
            elif avec_teams and maintenant_m >= prochain_teams:
                tours += 1
                fait_un_tour = True
                try:
                    dernier = cmd_collecter(con, dict(base_args, teams=True), ctx)
                except Exception as e:      # noqa: BLE001
                    erreurs += 1
                    dernier = {"fait": False, "erreur": "%s: %s" % (type(e).__name__, str(e)[:250])}
                    ctx.avertir(i18n.m("msg.services_collecte.watch_teams_failed", erreur=dernier["erreur"]))
                prochain_teams = time.monotonic() + intervalle_teams

            if tours_max > 0 and tours >= tours_max:
                break
            if arret["stop"]:
                break
            prochaine_ech = min(prochain_complet, prochain_teams) if avec_teams else prochain_complet
            attente = max(0.0, prochaine_ech - time.monotonic())
            if not fait_un_tour and attente <= 0:
                attente = 0.05
            _dormir_interruptible(attente, lambda: arret["stop"])
    finally:
        for sig, handler in anciens.items():
            try:
                signal.signal(sig, handler)
            except (ValueError, OSError):
                pass

    return {
        "tours": tours,
        "erreurs": erreurs,
        "intervalle_s": intervalle,
        "avec_teams": avec_teams,
        "arret_signal": arret["signal"],
        "dernier": dernier,
    }


_FILTRES_COLLECTE = [
    ("--espace", {"help": "target or filter space (slug or name)"}),
    ("--categorie", {"choices": ("perso", "pro", "autre"), "help": "space category (personal|work|other)"}),
    ("--compte", {"help": "target or filter account (slug or identifier)"}),
    ("--outil", {"help": "target or filter tool (e.g. outlook, teams, gmail, gcal)"}),
    ("--connecteur", {"help": "target or filter connector (e.g. m365, gmail)"}),
]

COMMANDES = [
    {"nom": "collecter", "aide": "run one M365 collection pass: mails + calendar + indexing (5-min timer); with --teams, Teams chats + "
                                 "notes chat + hot chats (1-min timer); outside hours: notes chat only (--teams)",
     "args": [("--teams", {"action": "store_true", "help": "Teams pass (chats + notes chat + hot chats, 50 s at most) "
                                                          "instead of the mail + calendar pass"}),
              ("--ombre", {"action": "store_true", "help": "shadow mode: compute wake-ups without signalling them (they are recorded as shadow wake-ups)"}),
              ("--a-sec", {"action": "store_true", "help": "dry run: read and compute, write nothing to the database, no signal"}),
              ("--force", {"action": "store_true", "help": "run even outside active hours (working days 8am-8pm, local time)"}),
              ("--sans-conversation", {"action": "store_true", "help": "skip hot-chat polling loop"}),
              *_FILTRES_COLLECTE],
     "fn": cmd_collecter},
    {"nom": "veiller", "aide": "portable polling daemon (Linux, macOS, Windows, Docker — no systemd/cron): "
                               "runs `collect` at a configurable interval respecting per-space schedules",
     "args": [("--intervalle", {"type": float, "default": 300.0,
                                "help": "seconds between two full mail/calendar passes (default 300)"}),
              ("--avec-teams", {"action": "store_true",
                                "help": "also interleave the fast `--teams` passes"}),
              ("--intervalle-teams", {"type": float, "default": 60.0,
                                      "help": "seconds between two `--teams` passes (default 60)"}),
              ("--tours", {"type": int, "default": 0,
                           "help": "stop after N passes (0 = run until Ctrl+C / SIGTERM)"}),
              ("--ombre", {"action": "store_true", "help": "shadow mode: compute wake-ups without sending notifications"}),
              ("--a-sec", {"action": "store_true", "help": "dry run: read and compute, write nothing to the database"}),
              ("--force", {"action": "store_true", "help": "run even outside active hours"}),
              ("--sans-conversation", {"action": "store_true", "help": "skip hot-chat polling loop"}),
              *_FILTRES_COLLECTE],
     "fn": cmd_veiller},
    {"nom": "collecte etat", "aide": "latest passes, cursors, hot chats, reactive channels, open wake-ups",
     "args": [("--passes", {"type": int, "default": 10, "help": "number of recent collection passes to list"})], "fn": cmd_etat},
    {"nom": "collecte amorcer", "aide": "initial pass: store existing items as closed (bootstrap), no wake-ups",
     "args": [("--a-sec", {"action": "store_true", "help": "dry run: write nothing"}), *_FILTRES_COLLECTE], "fn": cmd_amorcer},
    {"nom": "collecte historique",
     "aide": "READ-ONLY M365 historical backfill: Teams chats + received/sent mails over N days, stored as closed "
             "(historical), never triggers wake-ups; resumable, idempotent, bounded",
     "args": [("--jours", {"type": int, "help": "window in days (default %d)" % historique.JOURS_DEFAUT}),
              ("--jusqu-a", {"help": "only messages received strictly before this date (e.g. 2026-11-01, local time)"}),
              ("--chat", {"action": "append", "help": "a chat (Graph id or exact title), repeatable"}),
              ("--personne", {"help": "the chats this person is a member of (by identity), without mails"}),
              ("--tout", {"action": "store_true", "help": "backfill all chats and emails (default)"}),
              ("--seulement", {"choices": ("mails", "chats"), "help": "restrict backfill to a single channel family"}),
              ("--budget-secondes", {"type": float, "help": "stop cleanly after this many seconds (resume with --resume)"}),
              ("--reprendre", {"action": "store_true", "help": "resume from saved cursors (without: start again from the top, idempotent replay)"}),
              ("--a-sec", {"action": "store_true", "help": "dry run: read and count, write nothing"}),
              ("--pause", {"type": float, "help": "seconds between two Graph calls (default %.2f)" % historique.PAUSE_DEFAUT_S}),
              ("--progression", {"action": "store_true", "help": "emit one JSON progress line on stderr every 30s"}),
              ("--etat", {"action": "store_true", "help": "read-only: sources by state, counts, last update"})],
     "fn": cmd_historique},
    {"nom": "sauvegarder", "aide": "consistent database backup (keeps the last 5 backups, and the first one of each of the last 7 days)",
     "args": [("--dossier", {"help": "default: sauvegardes/ next to the database"}),
              ("--garder", {"type": int, "default": sauvegarde.GARDER, "help": "number of most recent copies kept (the daily ones come on top)"})],
     "fn": cmd_sauvegarder},
    {"nom": "message couverture-reprendre",
     "aide": "close open messages covered with certainty by a later owner reply (reason: covered_by_reply #ID); dry run "
             "by default, --apply backs up the database first",
     "args": [("--a-sec", {"action": "store_true", "help": "dry run: list messages without writing (default)"}),
              ("--appliquer", {"action": "store_true",
                               "help": "back up the database, then close the listed messages (reason: covered_by_reply #ID)"}),
              ("--avant", {"help": "only messages received before this date (e.g. 2026-11-01, local time)"}),
              ("--depuis", {"help": "only messages received on or after this date (e.g. 2026-10-01, local time)"}),
              ("--messages", {"action": "append",
                              "help": "only these message ids, comma-separated (as listed by a dry run); repeatable"}),
              ("--discussion", {"type": int, "action": "append",
                                "help": "only this conversation (channel id, as listed by a dry run); repeatable"})],
     "fn": cmd_couverture_reprendre},
]
