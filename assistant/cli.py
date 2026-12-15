"""CLI : assistant <objet> <verbe> [options] [--json]

Les commandes viennent des modules `services_*.py` du paquet : chacun expose
COMMANDES = [{"nom": "personne chercher", "aide": str, "args": [(drapeaux, options argparse)],
              "fn": callable(con, args: dict, ctx: Contexte) -> dict}]
Sortie --json : une enveloppe unique ; un échec porte `error` (code, exit, message, fix… : voir `erreurs.CATALOGUE`).
Codes de sortie : 0 succès, 2 usage, 3 refus d'un garde-fou, 4 externe, 5 introuvable, 6 conflit ou état périmé,
7 authentification, 8 limite de débit (le code de sortie vient du catalogue).
"""
import argparse
import importlib
import json
import os
import pkgutil
import sys
from datetime import datetime, timezone

from . import coffre
from . import i18n
from . import demo
from . import sortie as sortie_mod
from . import config as cfg
from . import erreurs
from . import services_reglages
from .erreurs import CODE_USAGE, ErreurExterne, ErreurUsage, Refus
from .noyau import depot, temps


class Contexte:
    """Ce que reçoit une commande en plus de la connexion."""

    def __init__(self, conf, par="assistant", maintenant=None):
        self.conf = conf
        self.conf_fichier = conf        # without the personal settings (visum#166), which `self.conf` carries
        self.par = par
        self._maintenant = maintenant
        self.avertissements = []

    def maintenant(self):
        """Heure courante, UTC ISO."""
        return self._maintenant() if self._maintenant else depot.maintenant()

    def avertir(self, texte):
        self.avertissements.append(texte)


_MODULES_SERVICES_SECOURS = (
    "services_accueil", "services_agenda", "services_apprentissage", "services_brief", "services_brouillon",
    "services_canal", "services_canal_membres", "services_chat",
    "services_collecte", "services_comptes", "services_connexion", "services_echanges",
    "services_emetteur", "services_envoi", "services_envoi_reprise",
    "services_etat", "services_fusion", "services_groupe", "services_identites",
    "services_inventaire", "services_mail", "services_memoire", "services_mise_en_service",
    "services_preflight", "services_reaction", "services_recherche", "services_reglages",
    "services_lecture", "services_regles", "services_routage", "services_rule", "services_rythme", "services_style", "services_suivi",
)


def _noms_modules_services(paquet):
    noms = [m.name for m in pkgutil.iter_modules(paquet.__path__) if m.name.startswith("services_")]
    if noms:
        return noms
    trouves = set()
    for finder in sys.meta_path:
        toc = getattr(finder, "toc", None)
        if toc:
            for item in toc:
                if isinstance(item, str) and item.startswith("assistant.services_") and item.count(".") == 1:
                    trouves.add(item.split(".", 1)[1])
    if trouves:
        return sorted(trouves)
    return list(_MODULES_SERVICES_SECOURS)


def charger_commandes():
    import assistant
    commandes = {}
    for nom in _noms_modules_services(assistant):
        mod = importlib.import_module("assistant." + nom)
        for c in getattr(mod, "COMMANDES", []):
            commandes[c["nom"]] = c
    return commandes


def _version_visum():
    try:
        from visum import __version__
        return __version__
    except ImportError:
        return "0.3.2"


_JSON_DEMANDE = False      # `--json` dans la ligne de commande : les erreurs de syntaxe sortent en enveloppe JSON


def json_demande(argv):
    """`--json` présent avant un éventuel `--` (pur)."""
    for a in argv or ():
        if a == "--":
            return False
        if a == "--json":
            return True
    return False


class _Parseur(argparse.ArgumentParser):
    """Un seul vocabulaire, anglais : les noms internes (français) ne sont jamais acceptés en entrée, ni en abrégé."""

    def __init__(self, *a, **kw):
        kw.setdefault("allow_abbrev", False)
        super().__init__(*a, **kw)

    def error(self, message):
        """Erreur de syntaxe : avec `--json`, l'enveloppe `{"ok": false, "error": {"code": "usage", …}}` sur stdout (code 2),
        comme les autres erreurs ; sans `--json`, le texte habituel d'argparse sur stderr."""
        if _JSON_DEMANDE:
            commande = self.prog.split(" ", 1)[1] if " " in self.prog else None
            print(json.dumps({"ok": False, "command": commande, "error": erreurs.bloc_erreur("usage", message)},
                             ensure_ascii=False, indent=1))
            sys.exit(CODE_USAGE)
        super().error(message)

    def _check_value(self, action, value):
        """Commande inconnue : l'erreur liste les commandes possibles, dans la langue des messages."""
        if isinstance(action, argparse._SubParsersAction) and value not in action.choices:
            noms = [ca.dest for ca in action._choices_actions]
            raise argparse.ArgumentError(action, i18n.t("cli.commande_inconnue", valeur=value,
                                                         choix=", ".join(noms)))
        return super()._check_value(action, value)


def _nom_option_en(drapeau, commande=None):
    return i18n.nom_option_en(drapeau, commande)


def _convertisseur_valeurs(choix, avant=None):
    """Convertisseur argparse : la valeur anglaise devient la valeur interne ; le nom interne n'est pas accepté."""
    table = i18n.noms("values")
    vers_interne = {table.get(v, v): v for v in choix}

    def convertir(valeur):
        if avant is not None:
            valeur = avant(valeur)
        if valeur in vers_interne:
            return vers_interne[valeur]
        raise argparse.ArgumentTypeError(i18n.t("cli.choix_invalide", valeur=valeur, choix=", ".join(
            table.get(v, v) for v in choix)))
    convertir.__name__ = "value"
    return convertir


CHOIX_PAR = ("assistant", "titulaire", "code")


def _ajouter_par(parseur, defaut, aide):
    """`--as` : qui agit (valeur anglaise, valeur interne française)."""
    parseur.add_argument("--as", dest="par", default=defaut, choices=CHOIX_PAR,
                         type=_convertisseur_valeurs(CHOIX_PAR),
                         metavar="{%s}" % ",".join(i18n.nom_en("values", v) for v in CHOIX_PAR), help=aide)


# Options dont la valeur libre porte des noms : liste « a,b », cible « table:id », paires « k=v;k=v ».
FORMES_LIBRES = {"--types": "liste", "--champs": "liste", "--sur": "cible", "sur": "cible",
                 "--ligne": "paires", "--corrige": "paires"}
_INVERSES = {}


def _inverse(*categories):
    """{nom anglais: nom français} sur plusieurs catégories ; un nom anglais ambigu n'est pas traduit."""
    cle = categories
    if cle not in _INVERSES:
        inv, ambigus = {}, set()
        for c in categories:
            for fr, en in i18n.noms(c).items():
                en = en.lstrip("-")
                fr = fr.lstrip("-")
                if inv.get(en, fr) != fr:
                    ambigus.add(en)
                inv[en] = fr
        _INVERSES[cle] = {en: fr for en, fr in inv.items() if en not in ambigus}
    return _INVERSES[cle]


def _interne(jeton, *categories):
    """Nom interne d'un nom anglais ; un nom interne (français) qui a un autre nom anglais est refusé ; le reste (texte,
    identifiant) passe tel quel."""
    inv = _inverse(*categories)
    if jeton in inv:
        return inv[jeton]
    for c in categories:
        en = i18n.noms(c).get(jeton)
        if en is not None and en.lstrip("-") != jeton.lstrip("-"):
            raise argparse.ArgumentTypeError(i18n.t("cli.choix_invalide", valeur=jeton, choix=en.lstrip("-")))
    return jeton


def _valeur_de_champ(cle, valeur, inv_val):
    """Valeur anglaise d'un champ à liste fermée (style : `address=formal` -> `vous`, `register=formal` -> `formel`) ;
    un nom anglais partagé par deux énumérations se tranche par le champ."""
    from .noyau import style as style_mod
    if cle in style_mod.ENUMS:
        par_champ = {i18n.nom_en("values", v): v for v in style_mod.ENUMS[cle]}
        if valeur in par_champ:
            return par_champ[valeur]
    return inv_val.get(valeur, valeur)


def convertir_libre(forme, valeur):
    """Les noms anglais d'une valeur libre structurée deviennent les noms internes ; un ancien nom français est refusé."""
    if not isinstance(valeur, str):
        return valeur
    if forme == "liste":
        return ",".join(_interne(m.strip(), "values", "keys") for m in valeur.split(","))
    if forme == "cible":
        table, sep, reste = valeur.partition(":")
        return _interne(table, "values", "keys") + sep + reste if sep else valeur
    if forme == "paires":
        inv_val = _inverse("values")
        morceaux = []
        for part in valeur.split(";"):
            k, sep, v = part.partition("=")
            if not sep:
                morceaux.append(part)
                continue
            k_int = _interne(k.strip(), "options", "keys")
            morceaux.append(k_int + sep + _valeur_de_champ(k_int, v.strip(), inv_val))
        return ";".join(morceaux)
    return valeur


def construire_parseur(commandes):
    p = _Parseur(prog="visum", description=i18n.t("cli.description"))
    p.add_argument("--version", action="version", version=f"%(prog)s {_version_visum()}")
    p.add_argument("--json", action="store_true", help=i18n.t("cli.arg_json"))
    p.add_argument("--db", dest="base", metavar="PATH", help=i18n.t("cli.arg_base"))
    _ajouter_par(p, "assistant", i18n.t("cli.arg_par"))
    sub = p.add_subparsers(dest="_commande", metavar=i18n.t("cli.metavar_commande"))
    _arbre(sub, [(nom.split(), c) for nom, c in commandes.items()], 0)
    return p


def ordre_affichage(mots):
    """Mots d'un niveau de l'arbre dans l'ordre alphabétique de leur nom affiché (anglais), pas du nom interne."""
    return sorted(mots, key=lambda m: (i18n.nom_en("commands", m), m))


def _arbre(sub, entrees, profondeur, prefixe=()):
    """Sous-parseurs imbriqués : « agenda bloc lier » = agenda -> bloc -> lier. Un mot est une feuille s'il termine une
    seule commande ; sinon il ouvre un niveau de plus (verbe obligatoire). Un groupe a son aide (`grp.<chemin interne>`)."""
    groupes = {}
    for mots, c in entrees:
        groupes.setdefault(mots[0], []).append((mots[1:], c))
    for mot in ordre_affichage(groupes):
        liste = groupes[mot]
        feuille = next((c for reste, c in liste if not reste), None)
        mot_en = i18n.nom_en("commands", mot)
        chemin = prefixe + (mot,)
        if feuille and len(liste) == 1:
            aide = i18n.t_cmd(feuille["nom"], feuille["aide"])
        else:
            aide = i18n.t_ou("grp." + " ".join(chemin), None)
        sp = sub.add_parser(mot_en, help=aide, description=aide)
        if feuille is not None and len(liste) == 1:
            _ajouter_args(sp, feuille)
            sp.set_defaults(_nom=feuille["nom"])
            continue
        sv = sp.add_subparsers(dest="_verbe%d" % profondeur, metavar=i18n.t("cli.metavar_verbe"), required=True)
        _arbre(sv, [(reste, c) for reste, c in liste if reste], profondeur + 1, chemin)


def _ajouter_args(parseur, commande):
    # options globales acceptées aussi après la commande (« assistant etat --json »)
    parseur.add_argument("--json", action="store_true", default=argparse.SUPPRESS, help=argparse.SUPPRESS)
    parseur.add_argument("--db", dest="base", default=argparse.SUPPRESS, help=argparse.SUPPRESS)
    _ajouter_par(parseur, argparse.SUPPRESS, argparse.SUPPRESS)
    for drapeaux, opts in commande.get("args", []):
        if isinstance(drapeaux, str):
            drapeaux = (drapeaux,)
        opts_arg = opts
        if "help" in opts_arg and opts_arg["help"] is not argparse.SUPPRESS:
            opts_arg = dict(opts_arg, help=i18n.t_arg(drapeaux, opts_arg["help"], commande=commande["nom"]))
        choix = opts_arg.get("choices")
        forme = FORMES_LIBRES.get(drapeaux[0])
        if forme and "type" not in opts_arg and not choix:
            opts_arg = dict(opts_arg, type=lambda v, _f=forme: convertir_libre(_f, v))
        if choix and all(isinstance(v, str) for v in choix):
            avant = opts_arg.get("type")
            opts_arg = dict(opts_arg, type=_convertisseur_valeurs(tuple(choix), avant))
            for cle_texte in ("default", "const"):
                if isinstance(opts_arg.get(cle_texte), str) and opts_arg[cle_texte] in choix:
                    # argparse passe un défaut (et la valeur d'une option sans valeur, `const`) par `type` : il doit
                    # donc porter le nom anglais
                    opts_arg[cle_texte] = i18n.nom_en("values", opts_arg[cle_texte])
            opts_arg.setdefault("metavar", "{%s}" % ",".join(i18n.nom_en("values", v) for v in choix))
        if drapeaux[0].startswith("-"):
            # seul le nom anglais est accepté ; `dest` reste le nom interne
            opts_arg.setdefault("dest", drapeaux[0].lstrip("-").replace("-", "_"))
            if opts_arg.get("action") in (None, "append", "store", "extend"):
                opts_arg.setdefault("metavar", _nom_option_en(drapeaux[0], commande["nom"]).lstrip("-")
                                    .replace("-", "_").upper())
            noms = []
            for d in drapeaux:
                n = _nom_option_en(d, commande["nom"])
                if n not in noms:
                    noms.append(n)
            parseur.add_argument(*noms, **opts_arg)
        else:
            if "metavar" not in opts_arg and "choices" not in opts_arg:
                opts_arg = dict(opts_arg, metavar=_nom_option_en(drapeaux[0], commande["nom"]))
            parseur.add_argument(*drapeaux, **opts_arg)


def enveloppe_ok(nom, donnees, avertissements, maintenant_iso):
    return {"ok": True, "commande": nom, "heure_paris": temps.heure_locale(maintenant_iso),
            "donnees": donnees, "avertissements": avertissements}


def enveloppe_refus(nom, refus, maintenant_iso):
    return {"ok": False, "commande": nom, "heure_paris": temps.heure_locale(maintenant_iso),
            "refus": refus[0], "refus_tous": refus}


def echec(nom, exc, maintenant_iso):
    """(sortie, bloc `error`, code de sortie) d'une erreur de l'application (pur). Le code de sortie vient du catalogue :
    pour des refus, du premier."""
    code = erreurs.code_de(exc)
    remede = None
    if isinstance(exc, Refus):
        remede = exc.refus[0].get("fix") if exc.refus else None
        refus = [{k: v for k, v in r.items() if k != "fix"} for r in exc.refus]
        sortie = enveloppe_refus(nom, refus, maintenant_iso)
        raison = refus[0].get("raison") if refus else str(exc)
    else:
        sortie, raison = {"ok": False, "commande": nom}, str(exc)
    return sortie, erreurs.bloc_erreur(code, raison, getattr(exc, "retry_after", None), fix=remede), erreurs.sortie(code)


def rendre_texte(obj, indent=0):
    """Rendu lisible (hors --json) : clés et listes, sans fioriture (« clé : valeur » en français, « key: value » en
    anglais)."""
    pad = "  " * indent
    sep = " :" if i18n.langue() == "fr" else ":"
    lignes = []
    if isinstance(obj, dict):
        for k, v in obj.items():
            if isinstance(v, (dict, list)) and v:
                lignes.append("%s%s%s" % (pad, k, sep))
                lignes.extend(rendre_texte(v, indent + 1))
            else:
                lignes.append("%s%s%s %s" % (pad, k, sep, v if v not in (None, "") else "-"))
    elif isinstance(obj, list):
        for v in obj:
            if isinstance(v, (dict, list)):
                lignes.append("%s-" % pad)
                lignes.extend(rendre_texte(v, indent + 1))
            else:
                lignes.append("%s- %s" % (pad, v))
    else:
        lignes.append("%s%s" % (pad, obj))
    return lignes


def main(argv=None, commandes=None):
    for flux in (sys.stdout, sys.stderr):
        if hasattr(flux, "reconfigure"):
            try:
                flux.reconfigure(encoding="utf-8", errors="replace")
            except Exception:
                pass
    i18n.charger_depuis_config_silencieux()
    global _JSON_DEMANDE
    _JSON_DEMANDE = json_demande(sys.argv[1:] if argv is None else argv)
    commandes = commandes or charger_commandes()
    p = construire_parseur(commandes)
    try:
        ns = p.parse_args(argv)
    except SystemExit as e:
        return CODE_USAGE if e.code else 0
    finally:
        _JSON_DEMANDE = False
    if not getattr(ns, "_nom", None):
        if args_json(ns):
            print(json.dumps({"ok": False, "command": None, "error": erreurs.bloc_erreur("usage", i18n.t(
                "cli.commande_manquante"))}, ensure_ascii=False, indent=1))
        else:
            p.print_help()
        return CODE_USAGE
    commande = commandes[ns._nom]
    try:
        conf = cfg.charger()
    except ErreurUsage as e:
        if args_json(ns):
            sortie, bloc, code = echec(ns._nom, e, None)
            ecrire_sortie(sortie, True, bloc)
            return code
        print(i18n.t("cli.erreur_prefixe", detail=e), file=sys.stderr)
        return erreurs.sortie(e.code_erreur)
    ctx = Contexte(conf, par=ns.par)
    maintenant = ctx.maintenant()
    args = {k: v for k, v in vars(ns).items() if not k.startswith("_")}
    sortie, code, bloc, lignes = None, 0, None, None
    con = None
    try:
        if not commande.get("sans_base"):
            con = depot.ouvrir(ns.base or os.environ.get("ASSISTANT_DB") or os.path.expanduser(conf.get("base", "chemin")))
            if demo.est_demo(con):
                # base d'essai : configuration d'essai et connecteur `demo`, quelle que soit celle du poste ; aucun
                # secret n'y est lu ni repris (coffre non lié)
                ctx.conf = ctx.conf_fichier = conf = cfg.charger_demo()
            else:
                coffre.lier(con)
                if coffre.base_par_defaut(con):
                    for r in coffre.reprendre(conf):
                        ctx.avertir(coffre.texte_reprise(r))
            services_reglages.appliquer(con, ctx)
        donnees = commande["fn"](con, args, ctx)
        sortie = enveloppe_ok(ns._nom, donnees, ctx.avertissements, maintenant)
        if not args.get("json") and commande.get("texte"):
            lignes = commande["texte"](donnees, maintenant)     # a command's own screen (None: the generic rendering)
    except (Refus, ErreurUsage, ErreurExterne) as e:
        sortie, bloc, code = echec(ns._nom, e, maintenant)
    finally:
        coffre.delier()
        if con is not None:
            con.close()
    ecrire_sortie(sortie, args.get("json"), bloc, lignes)
    return code


def args_json(ns):
    return bool(getattr(ns, "json", False))


def ecrire_sortie(sortie, en_json, erreur=None, lignes=None):
    """Écrit la réponse, toujours avec les noms anglais (clés et valeurs d'énumération). `erreur` : le bloc `error` d'un
    échec (déjà public, voir `erreurs.bloc_erreur`), placé après `command` et l'heure. `lignes` : l'écran propre à la
    commande (clé `texte` de sa déclaration), affiché hors `--json` à la place du rendu générique."""
    rendu = sortie_mod.enveloppe(sortie)
    if erreur is not None:
        rendu = _avec_erreur(rendu, erreur)
    cle_donnees, cle_avert, cle_refus, cle_erreur, cle_raison = "data", "warnings", "refusals", "error", "reason"
    if en_json:
        print(json.dumps(rendu, ensure_ascii=False, indent=1, default=str))
    elif rendu.get("ok"):
        print("\n".join(lignes if lignes is not None else rendre_texte(rendu[cle_donnees])))
        for a in rendu.get(cle_avert, []):
            print("! " + a, file=sys.stderr)
    else:
        refus = rendu.get(cle_refus) or [rendu.get(cle_erreur, {})]
        for r in refus:
            code = r.get("code") or i18n.t("cli.erreur_defaut")
            if code in ("usage", "externe", "external"):
                code = i18n.t("cli.erreur_defaut")      # `usage:` reste aux erreurs de syntaxe (argparse)
            print(i18n.t("cli.ligne_erreur", code=code, raison=r.get(cle_raison, "")), file=sys.stderr)
        remede = (rendu.get(cle_erreur) or {}).get("fix")
        if remede:
            print(i18n.t("cli.ligne_remede", fix=remede), file=sys.stderr)


def _avec_erreur(rendu, erreur):
    """L'enveloppe avec `error` juste après `command` / `local_time` (ordre de lecture), sans rien perdre (pur)."""
    sortie = {}
    for k, v in rendu.items():
        if k in ("refusal", "refusals", "error") and "error" not in sortie:
            sortie["error"] = erreur
        if k != "error":
            sortie[k] = v
    sortie.setdefault("error", erreur)
    return sortie
