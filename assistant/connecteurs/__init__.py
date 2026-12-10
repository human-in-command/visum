"""Fabrique & synchronisation multi-espaces / multi-comptes / multi-connecteurs.

Point d'entrée unifié :
- `espaces(conf)` / `comptes(conf)` : lit `[espace.*]` + `[compte.*]` (ou repli rétrocompatible `[connecteurs]` / `[connecteur]`) ;
- `actifs(conf)` : liste ordonnée des noms de providers actifs ;
- `charger(conf, nom=None)` : charge le connecteur demandé (ou celui d'un compte/provider, défaut = 1er actif) ;
- `synchroniser_base(con, conf)` : upsert idempotent des `espace` et `compte` en SQLite ;
- `source(con, conf, systeme, compte_id)` : par quel connecteur et quel compte relire un élément à la source ;
- `avec_compte(compte_cfg)` : contexte qui bascule les secrets (coffre) d'un compte multi-instance sans fuite.
"""
import contextlib

from . import registre
from .. import i18n
from ..erreurs import ErreurExterne, ErreurUsage
from ..noyau import depot, espaces as esp_pur


def espaces(conf):
    return esp_pur.lire_config(conf)[0]


def comptes(conf):
    return esp_pur.lire_config(conf)[1]


def actifs(conf):
    """Liste ordonnée sans doublon des providers actifs selon `conf`."""
    esps, cpts = esp_pur.lire_config(conf)
    esp_map = {e["slug"]: e for e in esps}
    act = esp_pur.filtrer_comptes(cpts, esp_map, seulement_actifs=True)
    vus, out = set(), []
    for c in act:
        if c["provider"] not in vus:
            vus.add(c["provider"])
            out.append(c["provider"])
    return out or [registre.systeme()]


def charger(conf, nom=None):
    """Charge le module connecteur pour `nom` (slug de compte, nom de provider, ou 1er actif si None)."""
    if nom is None:
        if conf is None:
            return registre.actif()
        return registre.charger(actifs(conf)[0])
    cible = str(nom).strip()
    if conf is not None:
        for c in comptes(conf):
            if c["slug"] == cible:
                return registre.charger(c["provider"])
    return registre.charger(cible)


def synchroniser_base(con, conf):
    """Upsert idempotent des espaces et comptes de `conf` en base. Rend `{"espaces": {slug: row}, "comptes": {slug: row}}`."""
    esps, cpts = esp_pur.lire_config(conf)
    esp_rows, cpt_rows = {}, {}
    for e in esps:
        existant = depot.un(con, "SELECT * FROM espace WHERE slug=?", (e["slug"],))
        if existant is None:
            eid = depot.inserer(con, "espace", {
                "slug": e["slug"], "nom": e["nom"], "categorie": e["categorie"], "actif": int(bool(e["actif"])),
            }, tracer=False)
            existant = depot.un(con, "SELECT * FROM espace WHERE id=?", (eid,))
        else:
            con.execute("UPDATE espace SET nom=?, categorie=?, actif=? WHERE id=?",
                        (e["nom"], e["categorie"], int(bool(e["actif"])), existant["id"]))
            existant = depot.un(con, "SELECT * FROM espace WHERE id=?", (existant["id"],))
        esp_rows[e["slug"]] = existant
    for c in cpts:
        esp_id = esp_rows[c["espace"]]["id"]
        existant = depot.un(con, "SELECT * FROM compte WHERE slug=?", (c["slug"],))
        if existant is None:
            cid = depot.inserer(con, "compte", {
                "slug": c["slug"], "espace_id": esp_id, "provider": c["provider"],
                "identifiant": c.get("identifiant"), "envoi_mode": c["envoi_mode"],
                "actif": int(bool(c["actif"])),
            }, tracer=False)
            existant = depot.un(con, "SELECT * FROM compte WHERE id=?", (cid,))
        else:
            con.execute("UPDATE compte SET espace_id=?, provider=?, identifiant=COALESCE(?, identifiant), "
                        "envoi_mode=?, actif=? WHERE id=?",
                        (esp_id, c["provider"], c.get("identifiant"), c["envoi_mode"],
                         int(bool(c["actif"])), existant["id"]))
            existant = depot.un(con, "SELECT * FROM compte WHERE id=?", (existant["id"],))
        cpt_rows[c["slug"]] = dict(existant, dossier_identifiants=c.get("dossier_identifiants"), agendas=c.get("agendas"),
                                   chats_notes=c.get("chats_notes"), espace_slug=c["espace"],
                                   espace_categorie=esp_rows[c["espace"]]["categorie"],
                                   espace_actif=bool(esp_rows[c["espace"]]["actif"]))
    return {"espaces": esp_rows, "comptes": cpt_rows}


def compte_de_objet(con, conf, *, canal=None, evenement=None, args=None):
    """Routage automatique : déduit `(provider, compte_cfg|None)` depuis un canal, un événement ou les options CLI."""
    args = args or {}
    # 1. Option CLI explicite (--compte ou --connecteur)
    demande = (args.get("compte") or args.get("connecteur") or "").strip()
    if demande:
        if conf is not None:
            esps, cpts = esp_pur.lire_config(conf)
            esp_map = {e["slug"]: e for e in esps}
            filt = esp_pur.filtrer_comptes(
                cpts, esp_map, espace=args.get("espace"), categorie=args.get("categorie"),
                compte=args.get("compte"), outil=args.get("outil"), connecteur=args.get("connecteur"),
                seulement_actifs=False,
            )
            if len(filt) == 1:
                return filt[0]["provider"], filt[0]
            if len(filt) > 1:
                raise ErreurUsage(i18n.t("msg.connecteurs.several_accounts_match", accounts=", ".join(c["slug"] for c in filt)),
                                  code="reference_ambigue")
        return demande, None

    # 2. Depuis un événement existant en base (priorité : compte_id -> canal_id -> systeme)
    if evenement is not None and con is not None:
        if evenement.get("compte_id"):
            cpt = depot.un(con, "SELECT * FROM compte WHERE id=?", (evenement["compte_id"],))
            if cpt:
                return cpt["provider"], _enrichir_cfg(cpt, conf)
        if evenement.get("canal_id"):
            c = depot.un(con, "SELECT * FROM canal WHERE id=?", (evenement["canal_id"],))
            if c and c.get("systeme"):
                return c["systeme"], _cfg_par_id(con, c.get("compte_id"), conf)

    # 3. Depuis un canal existant en base
    if canal is not None and con is not None:
        if canal.get("compte_id"):
            cpt = depot.un(con, "SELECT * FROM compte WHERE id=?", (canal["compte_id"],))
            if cpt:
                return cpt["provider"], _enrichir_cfg(cpt, conf)
        if canal.get("systeme"):
            return canal["systeme"], None

    # 4. Filtres CLI (--espace / --categorie / --outil)
    if conf is not None and any(args.get(k) for k in ("espace", "categorie", "outil")):
        esps, cpts = esp_pur.lire_config(conf)
        esp_map = {e["slug"]: e for e in esps}
        filt = esp_pur.filtrer_comptes(
            cpts, esp_map, espace=args.get("espace"), categorie=args.get("categorie"),
            outil=args.get("outil"), seulement_actifs=True,
        )
        if not filt:
            raise ErreurUsage(i18n.t("msg.connecteurs.no_active_account_matches"), code="introuvable")
        return filt[0]["provider"], filt[0]

    # 5. Défaut : 1er connecteur actif
    if conf is not None:
        esps, cpts = esp_pur.lire_config(conf)
        esp_map = {e["slug"]: e for e in esps}
        act = esp_pur.filtrer_comptes(cpts, esp_map, seulement_actifs=True)
        if act:
            return act[0]["provider"], act[0]
    return registre.systeme(), None


def source(con, conf, systeme=None, compte_id=None):
    """(connecteur, compte) par où relire à la source un élément de ce système et de ce compte, ceux de son canal
    (visum#159) ; sans eux, le compte par défaut. `compte` : sa configuration, plus `id` et `espace_id` (None s'il n'est pas en
    base) ; None pour le connecteur par défaut sans compte. Compte inconnu : ErreurExterne, plutôt que de lire chez un autre."""
    configures = comptes(conf) if conf is not None else []
    ligne = depot.un(con, "SELECT slug, provider FROM compte WHERE id=?", (compte_id,)) if compte_id else None
    systeme = systeme or (ligne and ligne["provider"])
    if systeme is None:
        systeme = registre.systeme()
        choix = next((c for c in configures if c["actif"] and c["provider"] == systeme), None)
    else:
        choix = esp_pur.compte_vise(configures, systeme, ligne and ligne["slug"])
        ambigu = any(c["provider"] == systeme for c in configures)
        if choix is None and (ambigu or systeme != registre.systeme()):
            raise ErreurExterne(i18n.t("msg.connecteurs.account_unknown", systeme=systeme,
                                       comptes=", ".join(c["slug"] for c in configures) or "-"), code="compte_inconnu")
    if choix is not None:
        en_base = depot.un(con, "SELECT id, espace_id FROM compte WHERE slug=?", (choix["slug"],))
        choix = dict(choix, **(en_base or {"id": None, "espace_id": None}))
    return registre.charger(systeme), choix


def source_du_canal(con, conf, canal):
    """`source` pour un élément de ce canal (ligne de base)."""
    return source(con, conf, canal["systeme"], canal.get("compte_id"))


def _cfg_par_id(con, compte_id, conf):
    if not compte_id:
        return None
    cpt = depot.un(con, "SELECT * FROM compte WHERE id=?", (compte_id,))
    return _enrichir_cfg(cpt, conf) if cpt else None


def _enrichir_cfg(cpt_row, conf):
    d = dict(cpt_row)
    if conf is not None:
        for c in comptes(conf):
            if c["slug"] == cpt_row["slug"]:
                d["dossier_identifiants"] = c.get("dossier_identifiants")
                d["agendas"] = c.get("agendas")
                d["chats_notes"] = c.get("chats_notes")
                break
    return d


def slug_coffre(compte_cfg):
    """Sous quel compte le coffre range les secrets de `compte_cfg` : son slug s'il a un `dossier` d'identifiants à lui
    (Gmail seulement, comme quand les jetons étaient des fichiers : ce dossier n'est plus que l'emplacement des anciens fichiers à reprendre),
    sinon '' (compte par défaut du provider)."""
    c = compte_cfg or {}
    if c.get("dossier_identifiants") and (c.get("provider") or "") == "gmail":
        return c.get("slug") or ""
    return ""


@contextlib.contextmanager
def avec_compte(compte_cfg):
    """Isole les secrets d'un compte qui a les siens (ex. 2 comptes Gmail) : coffre.pour_compte(slug)."""
    slug = slug_coffre(compte_cfg)
    if not slug:
        yield
        return
    from .. import coffre
    from .gmail import connecteur as gconn
    ancien_moi = gconn._cache.get("moi")
    gconn._cache["moi"] = None
    try:
        with coffre.pour_compte(slug):
            yield
    finally:
        gconn._cache["moi"] = ancien_moi
