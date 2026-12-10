"""Rules: `rule add`, `rule list`, `rule show`, `rule attach`, `rule confirm`, `rule remove`. The filter is pure, `noyau/rule.py`.

A rule is what the agent must remember; it is read, it never blocks. It took the place of decisions and lessons, which
stay in the database, read-only (migration 37).
"""
import json
import re
from datetime import datetime, timedelta

from . import i18n
from .erreurs import ErreurUsage
from .noyau import depot, regles as garde, rule, temps, versions

TYPES_DISCUSSION = ("conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", "agenda")
SIMILAIRES = 3
# option of a command -> axis of the rule ; what `--clear` empties -> axis (or the end date, the rank)
OPTIONS_AXE = {"personne": "personne", "groupe": "groupe", "sujet": "sujet", "discussion": "discussion",
               "type_discussion": "type_discussion", "compte": "compte", "espace": "espace"}
EFFACABLES = {"person": "personne", "group": "groupe", "topic": "sujet", "conversation": "discussion",
              "conversation-type": "type_discussion", "account": "compte", "space": "espace", "case": "dossier",
              "message": "message", "until": "fin_le", "rank": "rang"}

_COLONNES_PAROLE = ("pa.source AS parole_source, pa.canal_fil AS parole_fil, pa.canal_msg AS parole_msg, "
                    "pa.ref_externe AS parole_ref, pa.statut_verif AS parole_statut, pa.citation AS parole_citation")
SQL_CIBLES = """SELECT t.*, p.nom AS n_personne, g.nom AS n_groupe, s.libelle AS n_sujet, c.titre AS n_discussion,
    k.slug AS n_compte, e.nom AS n_espace, d.titre AS n_dossier FROM rule_target t
    LEFT JOIN personne p ON p.id=t.personne_id LEFT JOIN groupe g ON g.id=t.groupe_id
    LEFT JOIN sujet s ON s.id=t.sujet_id LEFT JOIN canal c ON c.id=t.canal_id LEFT JOIN compte k ON k.id=t.compte_id
    LEFT JOIN espace e ON e.id=t.espace_id LEFT JOIN dossier d ON d.id=t.dossier_id ORDER BY t.id"""


# ---------------------------------------------------------------- reading
def source_parole(ligne):
    """Référence de la parole du titulaire qui porte une règle (« fil 12 msg 34 », « notes 42 »,
    « déclarée : oral, 07/12 »), « (non vérifiée) » ajouté si elle ne l'est pas — un accord déclaré le dit déjà ;
    None sans parole (pur). `ligne` : colonnes `parole_*` jointes."""
    if not ligne.get("parole_id"):
        return None
    from . import paroles
    parole = {"source": ligne.get("parole_source"), "canal_fil": ligne.get("parole_fil"),
              "canal_msg": ligne.get("parole_msg"), "ref_externe": ligne.get("parole_ref"),
              "citation": ligne.get("parole_citation")}
    texte = paroles.libelle(parole)
    if ligne.get("parole_statut") != "verifiee" and not paroles.est_declaree(parole):
        texte += " (%s)" % i18n.t("accueil.parole_non_verifiee")
    return texte


def charger(con):
    """Every rule, removed ones included, oldest first, as `noyau/rule.py` reads them."""
    regles = depot.tous(con, "SELECT r.*, %s FROM rule r LEFT JOIN parole pa ON pa.id=r.parole_id ORDER BY r.id"
                        % _COLONNES_PAROLE)
    par_id = {}
    for r in regles:
        r.update(moments=json.loads(r["moments"]), a_trier=bool(r["a_trier"]), cibles={}, noms={})
        par_id[r["id"]] = r
    for t in depot.tous(con, SQL_CIBLES):
        r = par_id[t["rule_id"]]
        for axe, colonne in rule.TOUTES_COLONNES.items():
            if t[colonne] is not None:
                r["cibles"].setdefault(axe, []).append(t[colonne])
                r["noms"].setdefault(axe, []).append(_nom(axe, t[colonne], t.get("n_" + axe)))
    return regles


def _nom(axe, valeur, nom):
    if axe == "type_discussion":
        return valeur
    return "%s (#%s)" % (" ".join(nom.split()), valeur) if nom else "#%s" % valeur


def contexte(con, personnes=(), canal=None, sujet_id=None, dossiers=(), message_id=None):
    """{axis: ids} of a situation: the people (and their groups), the conversation (its type, account and space), the
    topic, the cases, the message."""
    pids = list(personnes)
    groupes = [r["groupe_id"] for r in depot.tous(
        con, "SELECT DISTINCT groupe_id FROM groupe_membre WHERE valide_au IS NULL AND personne_id IN (%s)"
             % ",".join("?" * len(pids)), pids)] if pids else []
    canal = canal or {}
    brut = {"personne": pids, "groupe": groupes, "sujet": [sujet_id], "discussion": [canal.get("id")],
            "type_discussion": [canal.get("type")], "compte": [canal.get("compte_id")],
            "espace": [canal.get("espace_id")], "dossier": list(dossiers), "message": [message_id]}
    return {axe: [i for i in ids if i is not None] for axe, ids in brut.items()}


def affichage(r, historique=None):
    """A rule as shown; no target: it is general."""
    sortie = {"id": r["id"], "texte": r["texte"], "source": r["source"]}
    for cle, valeur in (("a_trier", r["a_trier"]), ("moments", r["moments"]), ("cibles", r["noms"]),
                        ("parole", source_parole(r))):
        if valeur:
            sortie[cle] = valeur
    for cle in ("citation", "rang", "ticket", "categorie", "remplacee_par_id"):
        if r.get(cle) is not None:
            sortie[cle] = r[cle]
    for cle in ("dite_le", "fin_le", "retiree_le"):
        if r.get(cle):
            sortie[cle] = temps.heure_locale(r[cle])
    if historique:
        sortie["historique"] = historique
    return sortie


def afficher(con, regles, toutes):
    """The rules shown, each with its one-line version history from the third version on. `toutes`: `charger`."""
    preds = versions.predecesseurs({r["id"]: r["remplacee_par_id"] for r in toutes if r["remplacee_par_id"]})
    textes = {r["id"]: r["texte"] for r in toutes}
    return [affichage(r, versions.marqueur(versions.chaine_regle(r["id"], textes, preds)) if r["id"] in preds
                      else None) for r in regles]


def pour_accueil(con, maintenant):
    toutes = charger(con)
    return afficher(con, rule.pour_accueil(toutes, maintenant), toutes)


def du_contexte(con, ctx, situation):
    toutes = charger(con)
    return afficher(con, rule.du_contexte(toutes, situation, ctx.maintenant()), toutes)


# ---------------------------------------------------------------- what the options say
def _fin(texte, maintenant):
    """End of the rule, UTC: a date runs to the end of that day, local time. ErreurUsage when past or unreadable."""
    from .services_memoire import parse_instant
    t = (texte or "").strip()
    fin = parse_instant(t)
    if re.fullmatch(r"\d{4}-\d{2}-\d{2}", t):
        fin = temps.vers_utc_iso(temps.localiser(datetime.strptime(t, "%Y-%m-%d") + timedelta(days=1)))
    if fin <= maintenant:
        raise ErreurUsage(i18n.t("msg.services_rule.end_past", texte=texte))
    return fin


def cible(con, axe, ref):
    """The id a target option names (ErreurUsage when it names nothing, or several things)."""
    from . import services_memoire as mem, services_regles as sr
    from .services_suivi import _trouver_compte
    ref = str(ref).strip()
    if axe == "type_discussion":
        return ref
    if axe == "personne":
        pe = mem.resoudre_personne(con, ref, exact=True)
        if pe["archive_le"]:
            raise ErreurUsage(i18n.m("msg.services_memoire.person_not_found", ref=ref), code="personne_introuvable")
        return pe["id"]
    if axe == "espace":
        colonne = "id" if ref.isdigit() else "slug"
        return sr._unique(depot.tous(con, "SELECT * FROM espace WHERE %s=?" % colonne, (ref,)),
                          i18n.t("label.table.espace"), ref)["id"]
    trouver = {"groupe": sr.trouver_groupe, "sujet": sr.trouver_sujet, "discussion": sr.trouver_canal,
               "compte": _trouver_compte}[axe]
    return trouver(con, ref)["id"]


def _cibles(con, args):
    """{axis: ids} of the target options given."""
    return {axe: list(dict.fromkeys(cible(con, axe, ref) for ref in args[option]))
            for option, axe in OPTIONS_AXE.items() if args.get(option)}


def _trouver(regles, rid):
    r = next((r for r in regles if r["id"] == int(rid)), None)
    if r is None:
        raise ErreurUsage(i18n.t("msg.services_rule.not_found", id=rid), code="introuvable")
    return r


def _exiger_en_place(r):
    if r["retiree_le"]:
        raise ErreurUsage(i18n.t("msg.services_rule.already_removed", id=r["id"]), code="etat_conflit")


def _poser_cibles(con, rid, cibles):
    for axe, ids in cibles.items():
        for i in ids:
            depot.inserer(con, "rule_target", {"rule_id": rid, rule.TOUTES_COLONNES[axe]: i})


def _rattachement(r):
    """Where a rule is attached, in one readable line: what the trace of `rule attach` keeps."""
    morceaux = ["moments: %s" % (", ".join(r["moments"]) or "-")]
    morceaux += ["%s: %s" % (i18n.nom_en("keys", axe), ", ".join(noms)) for axe, noms in r["noms"].items()]
    if r["fin_le"]:
        morceaux.append("until: %s" % temps.heure_locale(r["fin_le"]))
    if r["rang"] is not None:
        morceaux.append("rank: %d" % r["rang"])
    if r["a_trier"]:
        morceaux.append("to sort")
    return "; ".join(morceaux)


# ---------------------------------------------------------------- commands
def _ressemblantes(con, ctx, texte, exclues):
    """The rules that look most like `texte`, by the local search (its exact-word ranking when the model is not
    available). Uncertain by nature: shown, never acted upon."""
    from . import embeddings, services_recherche
    trouvees = services_recherche.chercher(con, embeddings.Reglages(ctx.conf), texte, types=["rule"],
                                           limite=SIMILAIRES, exclure={("rule", i) for i in exclues},
                                           repli_lexical=True)
    return [x["id"] for x in trouvees["resultats"]]


def _court(r):
    return {"id": r["id"], "texte": r["texte"], "source": r["source"]}


def cmd_ajouter(con, args, ctx):
    from .services_memoire import _parole
    maintenant = ctx.maintenant()
    texte = (args["texte"] or "").strip()
    if not texte:
        raise ErreurUsage(i18n.t("msg.services_memoire.empty_text"))
    moments = list(dict.fromkeys(args["moment"]))
    cibles = _cibles(con, args)
    fin = _fin(args["jusqu_a"], maintenant) if args.get("jusqu_a") is not None else None
    citation = (args.get("citation") or "").strip() or None
    remplacees = list(dict.fromkeys(args.get("remplace") or []))
    regles = charger(con)
    for rid in remplacees:          # all of them or none: checked before anything is written
        _exiger_en_place(_trouver(regles, rid))
    parole_id = _parole(con, ctx, args.get("parole"), requise=bool(citation) or any(
        rule.exige_parole(_trouver(regles, rid)) for rid in remplacees))
    dite_le = None
    if parole_id is not None:
        dite_le = _dite_le(con, parole_id, maintenant)
    autres = [r for r in regles if r["id"] not in remplacees]
    memes = rule.memes_cibles(autres, cibles, moments, maintenant)
    proches = _ressemblantes(con, ctx, texte, {r["id"] for r in memes} | set(remplacees)
                             | {r["id"] for r in regles if not rule.active(r, maintenant)})
    with depot.transaction(con):
        rid = depot.inserer(con, "rule", {
            "texte": texte, "citation": citation, "moments": json.dumps(moments),
            "source": rule.DITE if parole_id is not None else rule.DEDUITE, "parole_id": parole_id,
            "dite_le": dite_le, "fin_le": fin, "rang": args.get("rang"), "ticket": args.get("ticket")},
            par=ctx.par, parole_id=parole_id, tracer=True)
        _poser_cibles(con, rid, cibles)
        for ancienne in remplacees:
            actuelle = depot.un(con, "SELECT id, retiree_le FROM rule WHERE id=?", (ancienne,))
            _exiger_en_place(actuelle)          # removed meanwhile: the whole transaction is undone
            depot.modifier(con, "rule", ancienne, {"retiree_le": maintenant, "remplacee_par_id": rid}, par=ctx.par,
                           parole_id=parole_id)
    sortie = {"regle": affichage(_trouver(charger(con), rid))}
    if remplacees:
        sortie["remplace"] = remplacees
    sortie["memes_cibles"] = [_court(r) for r in memes]
    sortie["ressemblantes"] = {"incertain": True, "regles": [_court(_trouver(regles, i)) for i in proches]}
    if memes or proches:
        sortie["etape_suivante"] = i18n.m("msg.services_rule.replace_hint", id=rid)
    mots = rule.nombre_mots(texte)
    if mots > rule.MOTS_CONSEILLES:
        sortie["conseil"] = i18n.t("msg.services_rule.long_text", mots=mots, conseilles=rule.MOTS_CONSEILLES)
    return sortie


def cmd_lister(con, args, ctx):
    maintenant = ctx.maintenant()
    toutes = charger(con)
    cibles = _cibles(con, args)
    regles = [r for r in toutes if (args.get("toutes") or rule.active(r, maintenant))
              and (not args.get("a_trier") or r["a_trier"])
              and (not args.get("moment") or set(args["moment"]) & set(r["moments"]))
              and all(set(ids) & set(r["cibles"].get(axe) or ()) for axe, ids in cibles.items())]
    regles.reverse()
    limite = args.get("limite") or 0
    montrees = regles[:limite] if limite > 0 else regles
    info = garde.info_troncature(len(montrees), len(regles))
    if info["tronque"]:
        ctx.avertir(i18n.t("msg.coupure.list_truncated", shown=len(montrees), total=info["total"]))
    return {"regles": afficher(con, montrees, toutes), **info}


def _origine(con, r):
    """The entry a rule of migration 37 came from, as it still is in the database."""
    if not r["origine_table"]:
        return None
    o = depot.un(con, "SELECT * FROM %s WHERE id=?" % r["origine_table"], (r["origine_id"],))
    return {"table": r["origine_table"], "id": r["origine_id"], "texte": o["texte"] if o else None}


def _ascendance(con, branches):
    sortie = []
    for r in branches:
        item = dict(_court(r), retiree_le=temps.heure_locale(r["retiree_le"]), parole=source_parole(r))
        if r["citation"]:
            item["citation"] = r["citation"]
        origine = _origine(con, r)
        if origine:
            item["origine"] = origine
        if r["remplacees"]:
            item["remplacees"] = _ascendance(con, r["remplacees"])
        sortie.append(item)
    return sortie


def cmd_voir(con, args, ctx):
    toutes = charger(con)
    r = _trouver(toutes, args["id"])
    sortie = affichage(r)
    sortie["le"] = temps.heure_locale(r["cree_le"])
    origine = _origine(con, r)
    if origine:
        sortie["origine"] = origine
    remplacees = rule.ascendance(r["id"], toutes)
    if remplacees:
        sortie["remplacees"] = _ascendance(con, remplacees)
    trace = depot.tous(con, "SELECT le, champ, avant, apres, par FROM historique WHERE table_nom='rule' AND ligne_id=? "
                            "AND (champ IN ('rattachement','retiree') OR (champ='source' AND avant IS NOT NULL)) ORDER BY id", (r["id"],))
    if trace:
        sortie["trace"] = [dict(t, le=temps.heure_locale(t["le"]), **(
            {k: i18n.valeur(t[k]) for k in ("avant", "apres")} if t["champ"] == "source" else {})) for t in trace]
    return sortie


def cmd_rattacher(con, args, ctx):
    """Where a rule belongs: the agent's own choice, traced. Each axis given replaces that axis; the rest stays. The end
    of a rule the owner stated is theirs: changing it takes their approval."""
    from .services_memoire import _parole
    maintenant = ctx.maintenant()
    r = _trouver(charger(con), args["id"])
    _exiger_en_place(r)
    vides = {EFFACABLES[x] for x in args.get("vider") or ()}
    donnees = _cibles(con, args)
    cibles = {axe: ids for axe, ids in r["cibles"].items() if axe not in vides}
    cibles.update(donnees)
    moments = list(dict.fromkeys(args.get("moment") or r["moments"]))
    if not moments:
        raise ErreurUsage(i18n.t("msg.services_rule.moment_required", id=r["id"], moments=", ".join(rule.MOMENTS)))
    fin = None if "fin_le" in vides else r["fin_le"]
    if args.get("jusqu_a") is not None:
        fin = _fin(args["jusqu_a"], maintenant)
    rang = None if "rang" in vides else r["rang"]
    if args.get("rang") is not None:
        rang = args["rang"]
    parole_id = _parole(con, ctx, args.get("parole"), requise=rule.exige_parole(r) and fin != r["fin_le"])
    avant = _rattachement(r)
    with depot.transaction(con):
        con.execute("UPDATE rule SET moments=?, fin_le=?, rang=?, a_trier=0 WHERE id=?",
                    (json.dumps(moments), fin, rang, r["id"]))
        con.execute("DELETE FROM rule_target WHERE rule_id=?", (r["id"],))
        _poser_cibles(con, r["id"], cibles)
        nouvelle = _trouver(charger(con), r["id"])
        apres = _rattachement(nouvelle)
        if avant != apres:
            depot.historiser(con, "rule", r["id"], "rattachement", avant, apres, ctx.par, parole_id)
    return {"regle": affichage(nouvelle), "avant": avant, "apres": apres}


def _dite_le(con, parole_id, maintenant):
    return (depot.un(con, "SELECT dite_le FROM parole WHERE id=?", (parole_id,)) or {}).get("dite_le") or maintenant


def cmd_confirmer(con, args, ctx):
    """The owner agrees with a rule the agent inferred: it becomes one they stated, its words and targets unchanged."""
    from .services_memoire import _parole
    r = _trouver(charger(con), args["id"])
    _exiger_en_place(r)
    if rule.exige_parole(r):
        raise ErreurUsage(i18n.t("msg.services_rule.already_confirmed", id=r["id"]), code="etat_conflit")
    parole_id = _parole(con, ctx, args["parole"], requise=True)
    with depot.transaction(con):
        depot.modifier(con, "rule", r["id"], {"source": rule.DITE, "parole_id": parole_id,
                                              "dite_le": _dite_le(con, parole_id, ctx.maintenant())},
                       par=ctx.par, parole_id=parole_id)
    return {"regle": affichage(_trouver(charger(con), r["id"]))}


def cmd_retirer(con, args, ctx):
    from .services_memoire import _parole
    r = _trouver(charger(con), args["id"])
    _exiger_en_place(r)
    parole_id = _parole(con, ctx, args.get("parole"), requise=rule.exige_parole(r))
    with depot.transaction(con):
        con.execute("UPDATE rule SET retiree_le=? WHERE id=?", (ctx.maintenant(), r["id"]))
        depot.historiser(con, "rule", r["id"], "retiree", None, args.get("raison") or "-", ctx.par, parole_id)
    return {"id": r["id"], "retiree": True}


def _cibles_args():
    return [("--personne", {"action": "append", "help": "a person it concerns (id, slug or exact name), repeatable"}),
            ("--groupe", {"action": "append", "help": "a group of people (id or slug), repeatable"}),
            ("--sujet", {"action": "append", "help": "a topic (id, slug or label), repeatable"}),
            ("--discussion", {"action": "append", "help": "a conversation (id, title or external ref), repeatable"}),
            ("--type-discussion", {"action": "append", "choices": TYPES_DISCUSSION,
                                   "help": "a kind of conversation, repeatable"}),
            ("--compte", {"action": "append", "help": "an account (id, slug or identifier), repeatable"}),
            ("--espace", {"action": "append", "help": "a space (id or slug), repeatable"})]


def _moment_arg(**opts):
    return ("--moment", dict({"action": "append", "choices": rule.MOMENTS, "help": "when it matters, repeatable"}, **opts))


_JUSQU_A = ("--jusqu-a", {"help": "last day it applies, YYYY-MM-DD, or an ISO time (default: no end)"})
_RANG = ("--rang", {"type": int, "help": "display order among the general rules, the smallest first"})
_PAROLE = ("--parole", {"help": "the owner's approval: where and when they said it"})

COMMANDES = [
    {"nom": "rule ajouter", "aide": "add a rule: one sentence, when it matters, what it concerns",
     "args": [("texte", {"help": "the rule, one sentence (25 words advised)"}), _moment_arg(required=True),
              *_cibles_args(), _JUSQU_A, _RANG,
              ("--citation", {"help": "the owner's own sentence, kept to the letter (needs --approval)"}),
              ("--remplace", {"type": int, "action": "append", "help": "id of a rule this one replaces, repeatable"}),
              ("--ticket", {}),
              ("--parole", {"help": "the owner stated this rule: where and when (without it, the rule is inferred)"})],
     "fn": cmd_ajouter},
    {"nom": "rule lister", "aide": "rules in force (--all: removed and ended ones too)",
     "args": [_moment_arg(), *_cibles_args(),
              ("--a-trier", {"action": "store_true", "help": "only the ones still to sort"}),
              ("--toutes", {"action": "store_true", "help": "removed and ended ones too"}),
              ("--limite", {"type": int, "help": "at most N rules (default: all)"})], "fn": cmd_lister},
    {"nom": "rule voir", "aide": "a rule, the words it came from, the rules it replaced, its trace",
     "args": [("id", {"type": int})], "fn": cmd_voir},
    {"nom": "rule rattacher", "aide": "change when a rule matters and what it concerns (each axis given is replaced)",
     "args": [("id", {"type": int}), _moment_arg(), *_cibles_args(), _JUSQU_A, _RANG,
              ("--vider", {"action": "append", "choices": tuple(EFFACABLES), "help": "empty this, repeatable"}),
              ("--parole", {"help": "the owner's approval, to change the end of a rule they stated: where and when they said it"})],
     "fn": cmd_rattacher},
    {"nom": "rule confirmer", "aide": "the owner confirms a rule you inferred: it becomes one they stated",
     "args": [("id", {"type": int}), ("--parole", dict(_PAROLE[1], required=True))], "fn": cmd_confirmer},
    {"nom": "rule retirer", "aide": "remove a rule (owner's approval required when they stated it; nothing is deleted)",
     "args": [("id", {"type": int}), ("--raison", {}), _PAROLE], "fn": cmd_retirer},
]
