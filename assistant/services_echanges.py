"""`echanges --personne X` (lot N17) : fil chronologique des derniers échanges avec une personne, tous canaux
confondus, texte ENTIER (borne de sécurité 6 000 caractères), secrets masqués. LECTURE PURE. Règles : `noyau/echanges.py`.

Utilisé aussi par le pre-flight (bloc `echanges_personne`, en version courte). Le code ne qualifie jamais le ton : il rend les textes."""
from . import i18n, services_collecte, services_echos, services_memoire as mem
from .erreurs import ErreurUsage
from .noyau import depot, echanges as ech, temps

META = ("m.id, m.canal_id, c.type AS canal_type, m.recu_le, m.emetteur, m.de_titulaire, m.auteur_personne_id")
COTE_TITULAIRE = "(m.de_titulaire=1 OR m.emetteur IN ('titulaire','assistant','assistant_presume'))"


def resoudre_canal(con, ref):
    """(types|None, ids|None) : un type (`chat_1a1`…), un id ou un titre EXACT."""
    r = str(ref).strip()
    if r in ech.TYPES_CANAL:
        return {r}, None
    if r.isdigit():
        if depot.un(con, "SELECT id FROM canal WHERE id=?", (int(r),)):
            return None, {int(r)}
    ids = {x["id"] for x in depot.tous(con, "SELECT id FROM canal WHERE titre=? OR ref_externe=?", (r, r))}
    if not ids:
        raise ErreurUsage(i18n.t("msg.services_echanges.channel_unresolved", ref=r, types=", ".join(ech.TYPES_CANAL)),
                          code="canal_introuvable")
    return None, ids


def candidats(con, pe, espace_id=None):
    """(auteur, directs, groupes) : voir `noyau/echanges.combiner`. Métadonnées seules (le texte vient après la sélection)."""
    pid = pe["id"]
    base = "SELECT %s FROM message m JOIN canal c ON c.id=m.canal_id " % META
    filtre_esp = " AND c.espace_id=?" if espace_id is not None else ""
    arg_esp = (espace_id,) if espace_id is not None else ()
    auteur = depot.tous(con, base + "WHERE m.auteur_personne_id=?" + filtre_esp, (pid,) + arg_esp)
    directs = depot.tous(con, base + "WHERE %s AND c.type='chat_1a1' AND (m.canal_id IN (SELECT canal_id FROM canal_membre "
                         "WHERE personne_id=?) OR m.canal_id IN (SELECT canal_id FROM message WHERE auteur_personne_id=?))"
                         % COTE_TITULAIRE + filtre_esp, (pid, pid) + arg_esp)
    directs += depot.tous(con, base + "WHERE %s AND m.id IN (SELECT message_id FROM message_destinataire WHERE personne_id=?)"
                          % COTE_TITULAIRE + filtre_esp, (pid,) + arg_esp)
    groupes = depot.tous(con, base + "WHERE %s AND c.type NOT IN ('chat_1a1','conversation_mail','notes','agenda') AND "
                         "m.canal_id IN (SELECT canal_id FROM message WHERE auteur_personne_id=?)"
                         % COTE_TITULAIRE + filtre_esp, (pid,) + arg_esp)
    return auteur, directs, groupes


def selection(con, pe, depuis_utc=None, types=None, canal_ids=None, espace_id=None):
    """Tous les messages retenus pour la personne (chronologique, métadonnées)."""
    auteur, directs, groupes = candidats(con, pe, espace_id=espace_id)
    comb = ech.combiner(auteur, directs, groupes, pe["nature"] in ech.NATURES_AUTOMATE)
    return ech.filtrer(comb, depuis_utc, types, canal_ids)


def rendre(con, metas):
    """Métas retenues -> entrées complètes (texte entier borné et masqué), même ordre."""
    sortie = []
    echos_de = services_echos.originaux_par_ids(con, [mt["id"] for mt in metas if mt.get("canal_type") == "conversation_mail"])
    for mt in metas:
        m = depot.un(con, "SELECT m.*, c.type AS canal_type, c.titre AS canal_titre, c.ref_externe AS canal_ref FROM message m "
                          "JOIN canal c ON c.id=m.canal_id WHERE m.id=?", (mt["id"],))
        entree = ech.presenter(m, m["canal_titre"] or m["canal_ref"], mem.p(m["recu_le"]))
        if echos_de.get(m["id"]):       # visum#69 : un mail de notification qui reprend un message de chat collecté
            entree["echo_de"] = echos_de[m["id"]]
        sortie.append(entree)
    return sortie


def derniers_echanges(con, pe, n=ech.N_DEFAUT, espace_id=None):
    """Bloc du pre-flight pour une personne (pas de refus : informe seulement ; isolé par `espace_id` si fourni).

    Court : le nombre total, la date du dernier, les `n` derniers en bref ; une coupe est dite, avec la commande qui rend ces mêmes
    échanges en entier (même espace). La sélection et les comptes restent complets : seul l'affichage raccourcit."""
    trouves = selection(con, pe, espace_id=espace_id)
    items = rendre(con, ech.derniers(trouves, n))
    for i in items:
        i["message_id"] = i.pop("id")
    items, coupe = ech.abreger(items, len(trouves))
    bloc = {"personne": {"id": pe["id"], "slug": pe["slug"], "nom": pe["nom"]}, "total": len(trouves),
            "retourne": len(items), "dernier_quand_paris": items[-1]["quand_paris"] if items else None,
            "ordre": i18n.t("msg.services_echanges.order_chrono"), "echanges": items, "coupe": coupe}
    if coupe:
        esp = depot.un(con, "SELECT slug FROM espace WHERE id=?", (espace_id,)) if espace_id is not None else None
        bloc["pour_tout_lire"] = i18n.m("msg.services_echanges.read_all", slug=pe["slug"], n=max(len(items), 1),
                                        espace=" --space %s" % esp["slug"] if esp else "")
    note = ech.note_volume(len(items))
    if note:
        bloc["note"] = note
    return bloc


def _canaux_par_filtres(con, args):
    """Résout les IDs de canaux correspondant à `--espace`, `--categorie`, `--compte`, `--outil` (None si aucun filtre)."""
    if not any(args.get(k) for k in ("espace", "categorie", "compte", "outil")):
        return None
    sql = ("SELECT c.id FROM canal c LEFT JOIN espace e ON e.id=c.espace_id "
           "LEFT JOIN compte cp ON cp.id=c.compte_id WHERE 1=1")
    params = []
    if args.get("espace"):
        val = args["espace"].strip().casefold()
        sql += " AND (lower(e.slug)=? OR lower(e.nom)=?)"
        params.extend([val, val])
    if args.get("categorie"):
        sql += " AND lower(e.categorie)=?"
        params.append(args["categorie"].strip().casefold())
    if args.get("compte"):
        val = args["compte"].strip().casefold()
        sql += " AND (lower(cp.slug)=? OR lower(cp.identifiant)=?)"
        params.extend([val, val])
    if args.get("outil"):
        sql += " AND lower(c.outil)=?"
        params.append(args["outil"].strip().casefold())
    return {r["id"] for r in depot.tous(con, sql, tuple(params))}


def echanges(con, args, ctx):
    pe = mem.resoudre_personne(con, args["personne"], ctx)          # lecture : tolérante, avertit « résolu depuis… »
    depuis = None
    if args.get("depuis"):
        try:
            depuis = ech.borne_depuis(args["depuis"], ctx.maintenant())
        except ValueError as e:
            raise ErreurUsage(str(e))
    types = ids = None
    if args.get("canal"):
        types, ids = resoudre_canal(con, args["canal"])
    filt_canaux = _canaux_par_filtres(con, args)
    if filt_canaux is not None:
        ids = (set(ids) & filt_canaux) if ids is not None else filt_canaux
    n = args.get("n")
    if n is not None and n < 1:
        raise ErreurUsage(i18n.t("msg.services_echanges.n_min"))
    if n is None:
        n = ech.N_DEPUIS if depuis else ech.N_COMMANDE
    trouves = selection(con, pe, depuis, types, ids)
    items = rendre(con, ech.derniers(trouves, n))
    res = {"personne": {"id": pe["id"], "slug": pe["slug"], "nom": pe["nom"], "nature": pe["nature"]},
           "periode": {"depuis_paris": mem.p(depuis) if depuis else None, "n": n,
                       "canal": args.get("canal")},
           "total_trouve": len(trouves), "retourne": len(items), "ordre": i18n.t("msg.services_echanges.order_chrono"),
           "echanges": items}
    if types is not None or ids is not None:        # visum#69 : lecture filtrée, un échange plus récent ailleurs ?
        ligne = services_echos.indice(con, selection(con, pe, depuis), trouves, pe)
        if ligne:
            res["lecture_partielle"] = ligne
    couv = services_collecte.bloc_couverture(con, ctx, depuis_utc=depuis, filtres=args)
    if couv:
        res["couverture"] = couv
    return res


COMMANDES = [
    {"nom": "echanges", "aide": "recent exchanges with a person across all channels, full text (read-only)",
     "args": [("--personne", {"required": True, "help": "person (id, slug, name or email)"}),
              ("--n", {"type": int, "help": "number of exchanges (default 10; 50 with --since)"}),
              ("--depuis", {"help": "7d, 30d or YYYY-MM-DD"}),
              ("--canal", {"help": "id, exact title, or type (one_on_one_chat, group_chat, conversation_mail…)"}),
              ("--espace", {"help": "target or filter space (slug or name)"}),
              ("--categorie", {"choices": ("perso", "pro", "autre"), "help": "space category (personal|work|other)"}),
              ("--compte", {"help": "target or filter account (slug or identifier)"}),
              ("--outil", {"help": "target or filter tool (e.g. outlook, teams, gmail, gcal)"})],
     "fn": echanges},
]
