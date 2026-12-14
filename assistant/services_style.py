"""Style du titulaire (lot N5) : import des propositions d'analyse, validation par le titulaire, résolution.

Toute écriture passe par `depot.*` dans `depot.transaction`. Une ligne validée (`statut=valide`) est toujours
`source=dit_titulaire` avec une parole vérifiée (`paroles.exiger`, appelée AVANT d'ouvrir la transaction) : la base le
refuse aussi (CHECK). Un style qui n'est pas validé n'est jamais présenté comme validé (`validation` de `style resoudre`).
Lecture pour le pre-flight d'envoi : `resoudre_pour(con, personne_id, canal_id=…, sujet_id=…)`.
"""
import json
import re

from . import coupure, i18n, paroles
from .erreurs import ErreurUsage, Refus
from .noyau import depot, preflight as pf, style, tone
from .services_memoire import apercu, resoudre_personne, trouver, trouver_sujet
from .services_regles import trouver_groupe

TOUS = ("*", "tous", "tout", "defaut", "défaut", "default")  # fr-data

CLE = ("personne_id", "groupe_id", "canal_type", "canal_id", "sujet_id")
VALEURS = style.CHAMPS_STYLE + ("confiance",)
_PAROLE = ("--parole", {"required": True,
                        "help": "the owner's approval: where and when they said yes"})


# ---------------------------------------------------------------- aides pures
def normaliser_valeurs(prop):
    """Valeurs de colonnes (comparables) d'un dict de proposition : défauts 'inconnu' / 'faible', exemples en JSON."""
    v = {}
    for c in style.CHAMPS_ENUM:
        v[c] = prop.get(c) or "inconnu"
    for c in style.CHAMPS_TEXTE:
        t = prop.get(c)
        v[c] = t.strip() if isinstance(t, str) and t.strip() else None
    ex = style.lire_exemples(prop.get("exemples"))
    v["exemples"] = json.dumps(ex, ensure_ascii=False) if ex else None
    v["confiance"] = prop.get("confiance") or "faible"
    return v


def memes_valeurs(ligne, valeurs):
    return all(_texte(ligne.get(c)) == _texte(valeurs.get(c)) for c in VALEURS)


def _texte(x):
    return None if x in (None, "") else str(x)


def tutoiement_depuis_fait(valeur):
    """« tutoiement » / « vouvoiement » (faits de l'ancien apprentissage) -> tu|vous|variable|inconnu."""
    v = (valeur or "").lower()
    tu = re.search(r"\btu(toi\w*)?\b", v)
    vous = re.search(r"\bvou(s|voi\w*)\b", v)
    return "variable" if tu and vous else "tu" if tu else "vous" if vous else "inconnu"


def parse_corrections(liste):
    """['champ=valeur', …] -> dict ; exemples : JSON (« [..] ») ou séparés par « | ». ErreurUsage si illisible."""
    out = {}
    for item in liste or []:
        if "=" not in item:
            raise ErreurUsage(i18n.t("msg.services_style.correct_format", valeur=item))
        champ, val = item.split("=", 1)
        champ = champ.strip()
        if champ not in VALEURS:
            raise ErreurUsage(i18n.t("msg.services_style.correct_unknown_field", champ=champ, attendus=", ".join(VALEURS)))
        if champ == "exemples":
            try:
                val = json.loads(val) if val.strip().startswith("[") else [x.strip() for x in val.split("|") if x.strip()]
            except ValueError:
                raise ErreurUsage(i18n.t("msg.services_style.correct_bad_json"))
        out[champ] = val
    return out


def texte_a_valider(nom, sujet_libelle, lignes):
    """Texte court d'une the owner control channel : un interlocuteur/sujet, ses lignes proposées et leurs exemples."""
    morceaux = []
    for l in lignes:
        etiquette = l["perimetre_canal"]
        v = i18n.valeur
        champs = [x for x in (None if l["tutoiement"] == "inconnu" else i18n.t("msg.services_style.address",
                                                                                 valeur=v(l["tutoiement"]).replace("_", " ")),
                              None if l["registre"] == "inconnu" else v(l["registre"]),
                              None if l["longueur"] == "inconnu" else i18n.t("msg.services_style.replies", longueur=v(l["longueur"])),
                              None if l["emojis"] == "inconnu" else i18n.t("msg.services_style.emojis", emojis=v(l["emojis"]))) if x]
        if l.get("ouverture"):
            champs.append(i18n.t("msg.services_style.opening", texte=l["ouverture"]))
        if l.get("cloture"):
            champs.append(i18n.t("msg.services_style.closing", texte=l["cloture"]))
        if l.get("notes"):
            champs.append(apercu(l["notes"], 120))
        ex = style.lire_exemples(l.get("exemples"))[:2]
        morceaux.append(i18n.t("msg.services_style.line", id=l["id"], etiquette=etiquette,
                               champs=", ".join(champs) or i18n.t("msg.services_style.nothing_specific"),
                               exemples=i18n.t("msg.services_style.examples", exemples=" / ".join(
                                   i18n.t("msg.services_style.quoted", texte=apercu(e, 80)) for e in ex)) if ex else "",
                               confiance=i18n.valeur(l["confiance"])))
    return i18n.t("msg.services_style.question", nom=nom, sujet=sujet_libelle, lignes=" | ".join(morceaux))


# ---------------------------------------------------------------- aides base
def _ou_cle(cle):
    return " AND ".join("%s IS ?" % c for c in CLE), [cle[c] for c in CLE]


def lignes_en_cours(con):
    return depot.tous(con, "SELECT * FROM style_titulaire WHERE valide_au IS NULL AND statut<>'refuse' ORDER BY id")


def contexte_depuis_base(con, personne_id, canal_id=None, canal_type=None, sujet_id=None):
    groupes = [r["groupe_id"] for r in depot.tous(
        con, "SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL", (personne_id,))]
    if canal_id is not None and not canal_type:
        c = depot.un(con, "SELECT type FROM canal WHERE id=?", (canal_id,))
        canal_type = c["type"] if c else None
    return {"personne_id": personne_id, "groupes": groupes, "canal_id": canal_id, "canal_type": canal_type,
            "sujet_id": sujet_id}


def resoudre_pour(con, personne_id, canal_id=None, canal_type=None, sujet_id=None):
    """Lecture pure pour le pre-flight : style applicable (module pur) à une personne / un canal / un sujet."""
    return style.resoudre_style(lignes_en_cours(con),
                                contexte_depuis_base(con, personne_id, canal_id, canal_type, sujet_id))


def textes_titulaire_canal_type(con, canal_type, espace_id=None, limite=200):
    """Recent message bodies written by the owner in channels of `canal_type` (read-only).

    Excludes `assistant` and `assistant_presume` messages so agent drafts never bias the owner's reference.
    Isolated by `espace_id` when set.
    """
    sql = (
        "SELECT m.corps_texte FROM message m JOIN canal c ON c.id=m.canal_id "
        "WHERE c.type=? AND (m.emetteur='titulaire' OR (m.emetteur IS NULL AND m.de_titulaire=1)) "
        "AND m.corps_texte IS NOT NULL AND TRIM(m.corps_texte)<>''"
    )
    params = [canal_type]
    if espace_id is not None:
        sql += " AND c.espace_id=?"
        params.append(espace_id)
    sql += " ORDER BY m.recu_le DESC LIMIT ?"
    params.append(limite)
    return [r["corps_texte"] for r in depot.tous(con, sql, tuple(params))]


def verifier_ton(con, texte, canal, styles=None, personne_ids=None, sujet_id=None):
    """Evaluate a draft's form against the owner's past messages in the same channel type (read-only, never blocks).

    Returns a `tone_check` dict or None for channels where drafting on the owner's behalf does not apply
    (`notes`, `agenda`).
    """
    if not canal or canal.get("type") in ("notes", "agenda"):
        return None
    historique = textes_titulaire_canal_type(con, canal["type"], espace_id=canal.get("espace_id"))
    if styles is None and personne_ids:
        styles = [
            resoudre_pour(con, pid, canal["id"], canal["type"], sujet_id)
            for pid in personne_ids
        ]
    return tone.evaluer_ton(texte, canal_type=canal["type"], historique=historique, styles=styles)


def _tone_cache_parse(valeur):
    """Parses a stored `tone_check` (JSON string or dict); None when unreadable. Never raises."""
    if isinstance(valeur, dict):
        return valeur
    if isinstance(valeur, str) and valeur.strip():
        try:
            parsed = json.loads(valeur)
        except ValueError:
            return None
        return parsed if isinstance(parsed, dict) else None
    return None


def _contexte_preflight(ligne):
    """The decoded `contexte` of a preflight row (stored JSON or already decoded), or None."""
    if not isinstance(ligne, dict):
        return None
    contexte = ligne.get("contexte")
    if isinstance(contexte, dict):
        return contexte
    if isinstance(contexte, str) and contexte.strip():
        try:
            parsed = json.loads(contexte)
        except ValueError:
            return None
        return parsed if isinstance(parsed, dict) else None
    return None


def _cached_at_preflight(ligne):
    return ligne.get("confirme_le") or ligne.get("consomme_le") or ligne.get("cree_le")


def verifier_ton_ou_reutiliser(con, texte, canal, styles=None, personne_ids=None, sujet_id=None,
                               message_id=None, preflight=None):
    """Reuse a recent `tone_check` for the same normalized text and channel, or compute it (visum#319).

    A cached result is reused only when it is complete and still fresh: no owner style rule changed
    (`style_titulaire`, its history included: validating a rule in place leaves neither `cree_le` nor
    `valide_au` changed) and no owner message was stored in the same channel type (and space) since it
    was computed. Any miss, staleness, or unreadable cache falls back to `verifier_ton`, so the cache is
    purely an optimization and never changes the result otherwise.
    """
    if not canal or canal.get("type") in ("notes", "agenda"):
        return None
    norm = pf.normaliser_texte(texte)
    sha = pf.hash_texte(norm)
    candidats = []
    if con is not None:
        try:
            if isinstance(preflight, dict) and preflight.get("texte_sha256") == sha:
                contexte_pf = _contexte_preflight(preflight)
                tc = _tone_cache_parse(contexte_pf.get("tone_check")) if contexte_pf else None
                if tc is not None:
                    candidats.append((tc, _cached_at_preflight(preflight)))
            # Shared pseudo-channel of new mails (`services_mail.CANAL_NOUVEAU_REF`): its recipients and
            # their validated styles differ per preflight, so only the cache carried by the preflight
            # provided above may be reused there — never another preflight's or a proposition's.
            if canal.get("ref_externe") != "mail-nouveau":
                sql_prop = "SELECT * FROM proposition WHERE canal_id=? AND tone_check IS NOT NULL"
                params_prop = [canal["id"]]
                if message_id is not None:
                    sql_prop += " AND message_id=?"
                    params_prop.append(message_id)
                sql_prop += " ORDER BY id DESC LIMIT 50"
                for p in depot.tous(con, sql_prop, tuple(params_prop)):
                    if pf.normaliser_texte(p.get("texte")) == norm:
                        tc = _tone_cache_parse(p.get("tone_check"))
                        if tc is not None:
                            candidats.append((tc, p.get("cree_le")))
                        break
                for ligne_pf in depot.tous(
                        con, "SELECT * FROM preflight WHERE canal_id=? AND texte_sha256=? "
                             "AND etat IN ('confirme','consomme') ORDER BY id DESC LIMIT 50",
                        (canal["id"], sha)):
                    contexte_pf = _contexte_preflight(ligne_pf)
                    tc = _tone_cache_parse(contexte_pf.get("tone_check")) if contexte_pf else None
                    if tc is not None:
                        candidats.append((tc, _cached_at_preflight(ligne_pf)))
                        break
        except Exception:  # noqa: BLE001 - a failed cache lookup must fall back to a full computation
            candidats = []
    gardes = None
    for cached_tc, cached_at in candidats:
        if not tone.peut_reutiliser_cache(cached_tc, cached_at):
            continue
        if gardes is None:
            try:
                # Validating a style row in place (`style_valider` without a correction) changes
                # neither `cree_le` nor `valide_au`, only its `historique` rows: the style bound is
                # the newest of the row dates and of `historique.le` for `style_titulaire`.
                ligne_style = depot.un(
                    con, "SELECT MAX(v) AS v FROM ("
                         "SELECT MAX(COALESCE(valide_au, cree_le)) AS v FROM style_titulaire "
                         "UNION ALL SELECT MAX(le) FROM historique WHERE table_nom='style_titulaire')")
                # Stored at collection (`cree_le`), not received: a message sent before the cached
                # computation but collected after it does enter the owner's reference.
                ligne_msg = depot.un(
                    con, "SELECT MAX(m.cree_le) AS v FROM message m JOIN canal c ON c.id=m.canal_id "
                         "WHERE m.de_titulaire=1 AND c.type=? AND c.espace_id IS ?",
                    (canal["type"], canal.get("espace_id")))
                gardes = ((ligne_style.get("v") if isinstance(ligne_style, dict) else None),
                          (ligne_msg.get("v") if isinstance(ligne_msg, dict) else None))
            except Exception:  # noqa: BLE001 - freshness unknown: recompute below
                gardes = False
        if gardes is False:
            break
        if tone.peut_reutiliser_cache(cached_tc, cached_at, gardes[0], gardes[1]):
            return cached_tc
    return verifier_ton(con, texte, canal, styles=styles, personne_ids=personne_ids, sujet_id=sujet_id)


def trouver_canal(con, ref):
    """Canal par id, sinon par titre EXACT ; un doute (plusieurs titres identiques) est une erreur."""
    ref = str(ref).strip()
    if ref.isdigit():
        r = depot.un(con, "SELECT * FROM canal WHERE id=?", (int(ref),))
        if r is None:
            raise ErreurUsage(i18n.t("msg.services_style.channel_not_found", id=ref), code="canal_introuvable")
        return r
    rs = depot.tous(con, "SELECT * FROM canal WHERE titre=?", (ref,))
    if not rs:
        raise ErreurUsage(i18n.t("msg.services_style.channel_no_exact_title", ref=ref), code="canal_introuvable")
    if len(rs) > 1:
        raise ErreurUsage(i18n.t("msg.services_style.channel_ambiguous_title", ref=ref, n=len(rs),
                                 ids=", ".join(str(x["id"]) for x in rs)), code="reference_ambigue")
    return rs[0]


def _noms(con, l):
    """Libellés lisibles d'une ligne (jamais d'UUID : des slugs et des titres)."""
    pe = depot.un(con, "SELECT slug, nom FROM personne WHERE id=?", (l["personne_id"],)) if l["personne_id"] else None
    gr = depot.un(con, "SELECT slug FROM groupe WHERE id=?", (l["groupe_id"],)) if l["groupe_id"] else None
    su = depot.un(con, "SELECT slug, libelle FROM sujet WHERE id=?", (l["sujet_id"],)) if l["sujet_id"] else None
    ca = depot.un(con, "SELECT titre, type FROM canal WHERE id=?", (l["canal_id"],)) if l["canal_id"] else None
    return {"personne": pe["slug"] if pe else None, "personne_nom": pe["nom"] if pe else None,
            "groupe": gr["slug"] if gr else None, "sujet": su["slug"] if su else None,
            "canal": (ca["titre"] or i18n.t("msg.services_style.channel_label", id=l["canal_id"])) if ca else None,
            "canal_type": l["canal_type"] or (ca["type"] if ca else None)}


def resume(con, l):
    n = _noms(con, l)
    return {"id": l["id"], "statut": l["statut"], "source": l["source"], "confiance": l["confiance"],
            "personne": n["personne"] or n["groupe"], "sujet": n["sujet"] or i18n.t("msg.services_style.all"),
            "canal": n["canal"] or n["canal_type"] or i18n.t("msg.services_style.all"), "tutoiement": l["tutoiement"],
            "registre": l["registre"], "longueur": l["longueur"], "emojis": l["emojis"],
            "ouverture": l["ouverture"], "cloture": l["cloture"], "langue": l["langue"], "notes": l["notes"],
            "exemples": style.lire_exemples(l["exemples"]), "en_cours": l["valide_au"] is None,
            "parole_id": l["parole_id"], "remplace_id": l["remplace_id"]}


def proposer(con, ctx, cle, valeurs, source="observe"):
    """Pose une ligne `propose` pour un périmètre, sans jamais toucher une ligne validée. Rejouable.
    -> (action, id) avec action dans cree | nouvelle_version | inchange | inchange_valide | inchange_refuse."""
    ou, params = _ou_cle(cle)
    lignes = depot.tous(con, "SELECT * FROM style_titulaire WHERE %s ORDER BY id DESC" % ou, params)
    en_cours_p = next((l for l in lignes if l["valide_au"] is None and l["statut"] == "propose"), None)
    en_cours_v = next((l for l in lignes if l["valide_au"] is None and l["statut"] == "valide"), None)
    refusee = next((l for l in lignes if l["statut"] == "refuse"), None)
    if en_cours_p and memes_valeurs(en_cours_p, valeurs):
        return "inchange", en_cours_p["id"]
    if en_cours_v and memes_valeurs(en_cours_v, valeurs):
        return "inchange_valide", en_cours_v["id"]
    if refusee and memes_valeurs(refusee, valeurs):
        return "inchange_refuse", refusee["id"]
    remplace = None
    if en_cours_p:
        depot.modifier(con, "style_titulaire", en_cours_p["id"], {"valide_au": ctx.maintenant()}, par=ctx.par)
        remplace = en_cours_p["id"]
    elif en_cours_v:
        remplace = en_cours_v["id"]          # la ligne validée reste en vigueur jusqu'à la décision du titulaire
    ligne = dict(cle)
    ligne.update(valeurs)
    ligne.update({"source": source, "statut": "propose", "valide_du": ctx.maintenant(), "remplace_id": remplace})
    nid = depot.inserer(con, "style_titulaire", ligne, par=ctx.par, tracer=True)
    return ("nouvelle_version" if remplace else "cree"), nid


class _ASec(Exception):
    pass


# ---------------------------------------------------------------- commandes
def style_importer(con, args, ctx):
    try:
        with open(args["fichier"], encoding="utf-8") as f:
            props = json.load(f)
    except (OSError, ValueError) as e:
        raise ErreurUsage(i18n.t("msg.services_style.file_unreadable", fichier=args["fichier"], erreur=e))
    if not isinstance(props, list):
        raise ErreurUsage(i18n.t("msg.services_style.not_a_list"))
    rapport = {"a_sec": bool(args.get("a_sec")), "total": len(props), "crees": [], "nouvelles_versions": [],
               "inchanges": [], "rejetes": []}
    vues = set()
    try:
        with depot.transaction(con):
            for i, prop in enumerate(props):
                ok, erreurs = style.valider_proposition(prop)
                if not ok:
                    rapport["rejetes"].append({"index": i, "personne": prop.get("personne") if isinstance(prop, dict)
                                               else None, "raisons": erreurs})
                    continue
                cle, raisons = {}, []
                cle["groupe_id"] = None
                if str(prop["personne"]).strip().lower() in TOUS:
                    # style par défaut du titulaire : « tout interlocuteur » (personne NULL), éventuellement un groupe
                    pe = {"slug": "*", "est_titulaire": 0}
                    cle["personne_id"] = None
                    if prop.get("groupe"):
                        try:
                            cle["groupe_id"] = trouver_groupe(con, prop["groupe"])["id"]
                            pe["slug"] = "groupe:%s" % prop["groupe"]
                        except ErreurUsage as e:
                            raisons.append(str(e))
                else:
                    try:
                        pe = resoudre_personne(con, prop["personne"], None, exact=True)
                        cle["personne_id"] = pe["id"]
                        if pe["est_titulaire"]:
                            raisons.append(i18n.t("msg.services_style.person_is_owner"))
                    except ErreurUsage as e:
                        raisons.append(i18n.t("msg.services_style.person_error", erreur=e))
                        pe = {"slug": None}
                cle.setdefault("personne_id", None)
                cle["canal_type"], cle["canal_id"], cle["sujet_id"] = prop.get("canal_type"), None, None
                if prop.get("canal") is not None:
                    try:
                        ca = trouver_canal(con, prop["canal"])
                        cle["canal_id"] = ca["id"]
                    except ErreurUsage as e:
                        raisons.append(str(e))
                if prop.get("sujet") is not None:
                    try:
                        if not isinstance(prop["sujet"], str):
                            raise ErreurUsage(i18n.t("msg.services_style.topic_slug_expected"))
                        cle["sujet_id"] = trouver_sujet(con, prop["sujet"])["id"]
                    except ErreurUsage as e:
                        raisons.append(str(e))
                if not raisons:
                    empreinte = tuple(cle[c] for c in CLE)
                    if empreinte in vues:
                        raisons.append(i18n.t("msg.services_style.duplicate_scope"))
                    vues.add(empreinte)
                if raisons:
                    rapport["rejetes"].append({"index": i, "personne": prop["personne"], "raisons": raisons})
                    continue
                action, lid = proposer(con, ctx, cle, normaliser_valeurs(prop), "observe")
                entree = {"index": i, "id": lid, "personne": pe["slug"]}
                if action == "cree":
                    rapport["crees"].append(entree)
                elif action == "nouvelle_version":
                    rapport["nouvelles_versions"].append(entree)
                else:
                    entree["etat"] = action
                    rapport["inchanges"].append(entree)
            if args.get("a_sec"):
                raise _ASec()
    except _ASec:
        pass
    rapport["resume"] = i18n.t("msg.services_style.import_summary", crees=len(rapport["crees"]),
                               versions=len(rapport["nouvelles_versions"]), inchanges=len(rapport["inchanges"]),
                               rejetes=len(rapport["rejetes"]),
                               a_sec=i18n.t("msg.services_style.dry_run_suffix") if rapport["a_sec"] else "")
    return rapport


def _filtre_lister(con, args):
    cond, params = [], []
    if not args.get("toutes"):
        cond.append("valide_au IS NULL")
    if args.get("personne"):
        cond.append("personne_id=?")
        params.append(resoudre_personne(con, args["personne"], None)["id"])
    if args.get("statut"):
        cond.append("statut=?")
        params.append(args["statut"])
    if args.get("sujet"):
        cond.append("sujet_id=?")
        params.append(trouver_sujet(con, args["sujet"])["id"])
    return (" WHERE " + " AND ".join(cond)) if cond else "", params


def style_lister(con, args, ctx):
    ou, params = _filtre_lister(con, args)
    lignes = depot.tous(con, "SELECT * FROM style_titulaire%s ORDER BY id DESC LIMIT ?" % ou, params + [coupure.limite_sql(args, 50)])
    info = coupure.signaler(con, ctx, len(lignes), "style_titulaire" + ou, params)
    return {"nombre": len(lignes), **info, "lignes": [resume(con, l) for l in lignes]}


def style_voir(con, args, ctx):
    l = trouver(con, "style_titulaire", args["id"], "style")
    chaine, cur = [], l
    while cur and cur["remplace_id"] and len(chaine) < 20:
        cur = depot.un(con, "SELECT * FROM style_titulaire WHERE id=?", (cur["remplace_id"],))
        if cur:
            chaine.append({"id": cur["id"], "statut": cur["statut"], "en_cours": cur["valide_au"] is None})
    out = resume(con, l)
    out["valide_du"], out["valide_au"] = l["valide_du"], l["valide_au"]
    out["remplace_chaine"] = chaine
    if l["parole_id"]:
        out["parole"] = depot.un(con, "SELECT id, canal_fil, canal_msg, auteur, dite_le, statut_verif, source, citation "
                                      "FROM parole WHERE id=?", (l["parole_id"],))
    out["historique"] = depot.tous(con, "SELECT champ, avant, apres, par, le FROM historique WHERE table_nom="
                                        "'style_titulaire' AND ligne_id=? ORDER BY id", (l["id"],))
    return out


def style_resoudre(con, args, ctx):
    pe = resoudre_personne(con, args["personne"], ctx)
    canal = trouver_canal(con, args["canal"]) if args.get("canal") else None
    if args.get("canal_type") and canal and canal["type"] != args["canal_type"]:
        raise ErreurUsage(i18n.t("msg.services_style.channel_type_mismatch", canal_type=args["canal_type"], id=canal["id"],
                                 type=canal["type"]))
    sujet = trouver_sujet(con, args["sujet"]) if args.get("sujet") else None
    r = resoudre_pour(con, pe["id"], canal["id"] if canal else None, args.get("canal_type"),
                      sujet["id"] if sujet else None)
    r["contexte"] = {"personne": pe["slug"], "canal": canal["titre"] if canal else None,
                     "canal_type": args.get("canal_type") or (canal["type"] if canal else None),
                     "sujet": sujet["slug"] if sujet else None}
    if r["validation"] != "valide":
        r["avertissement"] = (i18n.t("msg.services_style.not_validated") if r["validation"] == "non_validee"
                              else i18n.t("msg.services_style.no_style"))
    return r


def style_valider(con, args, ctx):
    l = trouver(con, "style_titulaire", args["id"], "style")
    if l["valide_au"] is not None or l["statut"] != "propose":
        raise ErreurUsage(i18n.t("msg.services_style.only_proposal_validatable", id=l["id"], statut=l["statut"],
                                 close=i18n.t("msg.services_style.closed_suffix") if l["valide_au"] else ""),
                          code="etat_conflit")
    corr = parse_corrections(args.get("corrige"))
    if corr:
        fusion = {c: l[c] for c in VALEURS}
        if "exemples" not in corr:
            fusion["exemples"] = None       # les exemples de la proposition contredisent la règle corrigée (lot N9)
        fusion.update(corr)
        fusion["exemples"] = style.lire_exemples(fusion["exemples"])
        ok, erreurs = style.valider_proposition(dict(fusion, personne="x"))
        if not ok:
            raise ErreurUsage(i18n.t("msg.services_style.invalid_corrections", erreurs=i18n.sep_liste().join(erreurs)))
    parole_id = paroles.exiger(con, ctx, args.get("parole"))       # avant toute écriture
    if not parole_id:
        raise Refus("parole_absente", i18n.t("refus.style.parole_absente"), i18n.t("regle.style_valide"))
    now = ctx.maintenant()
    ou, params = _ou_cle({c: l[c] for c in CLE})
    with depot.transaction(con):
        ancienne = depot.un(con, "SELECT * FROM style_titulaire WHERE %s AND statut='valide' AND valide_au IS NULL AND id<>?"
                            % ou, params + [l["id"]])
        if ancienne:
            depot.modifier(con, "style_titulaire", ancienne["id"], {"valide_au": now}, par=ctx.par, parole_id=parole_id)
        confiance = corr.get("confiance", "haute")
        if not corr:
            depot.modifier(con, "style_titulaire", l["id"], {
                "statut": "valide", "source": "dit_titulaire", "parole_id": parole_id, "confiance": confiance,
                "remplace_id": ancienne["id"] if ancienne else l["remplace_id"]},
                par=ctx.par, parole_id=parole_id)
            nid = l["id"]
        else:
            depot.modifier(con, "style_titulaire", l["id"], {"valide_au": now}, par=ctx.par, parole_id=parole_id)
            vals = normaliser_valeurs(dict(fusion, confiance=confiance))
            ligne = {c: l[c] for c in CLE}
            ligne.update(vals)
            ligne.update({"source": "dit_titulaire", "statut": "valide", "parole_id": parole_id, "valide_du": now,
                          "remplace_id": l["id"]})
            nid = depot.inserer(con, "style_titulaire", ligne, par=ctx.par, parole_id=parole_id, tracer=True)
    out = resume(con, depot.un(con, "SELECT * FROM style_titulaire WHERE id=?", (nid,)))
    out["version"] = (i18n.t("msg.services_style.corrected_version", id=l["id"]) if corr
                      else i18n.t("msg.services_style.validated_as_is"))
    return out


def style_refuser(con, args, ctx):
    l = trouver(con, "style_titulaire", args["id"], "style")
    if l["valide_au"] is not None or l["statut"] == "refuse":
        raise ErreurUsage(i18n.t("msg.services_style.already_closed", id=l["id"]), code="etat_conflit")
    parole_id = paroles.exiger(con, ctx, args.get("parole"))
    with depot.transaction(con):
        depot.modifier(con, "style_titulaire", l["id"], {"statut": "refuse", "parole_id": parole_id,
                                                      "valide_au": ctx.maintenant()}, par=ctx.par, parole_id=parole_id)
    return {"id": l["id"], "statut": "refuse", "note": i18n.t("msg.services_style.refused_note")}


def style_a_valider(con, args, ctx):
    lignes = depot.tous(con, "SELECT * FROM style_titulaire WHERE statut='propose' AND valide_au IS NULL ORDER BY id")
    groupes = {}
    for l in lignes:
        n = _noms(con, l)
        l = dict(l, perimetre_canal=n["canal"] or n["canal_type"] or i18n.t("msg.style.scope_all_channels"))
        groupes.setdefault((l["personne_id"], l["groupe_id"], l["sujet_id"]), []).append((l, n))
    sortie = []
    for (_, _, _), items in groupes.items():
        n = items[0][1]
        nom = n["personne_nom"] or n["groupe"] or i18n.t("msg.services_style.everyone")
        sujet = n["sujet"] or i18n.t("msg.style.scope_all_topics")
        sortie.append({"personne": n["personne"] or n["groupe"], "sujet": n["sujet"] or i18n.t("msg.services_style.all"),
                       "ids": [l["id"] for l, _ in items],
                       "texte": texte_a_valider(nom, sujet, [l for l, _ in items])})
    sortie = sortie[: args["limite"]] if args.get("limite") else sortie
    return {"nombre": len(sortie), "a_valider": sortie}


def style_amorcer(con, args, ctx):
    faits = depot.tous(con, """SELECT f.personne_id, f.attribut, f.valeur, f.source FROM fait_personne f
        JOIN personne p ON p.id=f.personne_id WHERE f.valide_au IS NULL AND p.est_titulaire=0 AND p.nature='humain' AND p.archive_le IS NULL
        AND f.attribut IN ('style_tutoiement','style_ton','style_moment') ORDER BY f.personne_id, f.id""")
    par_pers = {}
    for f in faits:
        par_pers.setdefault(f["personne_id"], {})[f["attribut"]] = f
    force = {"suppose": 0, "deduit": 1}          # la source la plus faible des faits ; sinon « observe »
    rapport = {"crees": [], "nouvelles_versions": [], "inchanges": [], "ignores": []}
    with depot.transaction(con):
        for pid, fs in par_pers.items():
            prop = {}
            if "style_tutoiement" in fs:
                prop["tutoiement"] = tutoiement_depuis_fait(fs["style_tutoiement"]["valeur"])
            notes = []
            if "style_ton" in fs:
                notes.append("ton : %s" % fs["style_ton"]["valeur"])  # fr-data
            if "style_moment" in fs:
                notes.append("moment : %s" % fs["style_moment"]["valeur"])  # fr-data
            if notes:
                prop["notes"] = apercu(" ; ".join(notes), style.MAX_TEXTE["notes"])
            prop["confiance"] = "faible"
            ok, _ = style.valider_proposition(dict(prop, personne="x"))
            slug = depot.un(con, "SELECT slug FROM personne WHERE id=?", (pid,))["slug"]
            if not ok:
                rapport["ignores"].append({"personne": slug, "raison": i18n.t("msg.services_style.nothing_usable")})
                continue
            plus_faible = min((x["source"] for x in fs.values()), key=lambda s: force.get(s, 2))
            source = plus_faible if plus_faible in force else "observe"
            cle = {"personne_id": pid, "groupe_id": None, "canal_type": None, "canal_id": None, "sujet_id": None}
            action, lid = proposer(con, ctx, cle, normaliser_valeurs(prop), source)
            rapport["crees" if action == "cree" else "nouvelles_versions" if action == "nouvelle_version"
                    else "inchanges"].append({"id": lid, "personne": slug})
    rapport["resume"] = i18n.t("msg.services_style.seed_summary", crees=len(rapport["crees"]), versions=len(rapport["nouvelles_versions"]),
                               inchanges=len(rapport["inchanges"]), ignores=len(rapport["ignores"]))
    return rapport


COMMANDES = [
    {"nom": "style importer", "aide": "import a JSON file of style proposals (proposed rows, source observed); idempotent",
     "args": [("--fichier", {"required": True}), ("--a-sec", {"action": "store_true", "help": "dry run: show the plan without writing"})],
     "fn": style_importer},
    {"nom": "style lister", "aide": "active style rows (--toutes: include closed ones)",
     "args": [("--personne", {}), ("--statut", {"choices": ("propose", "valide", "refuse")}), ("--sujet", {}),
              ("--toutes", {"action": "store_true"}), ("--limite", {"type": int, "default": 50})],
     "fn": style_lister},
    {"nom": "style voir", "aide": "inspect a style row, its word, versions, and history",
     "args": [("id", {})], "fn": style_voir},
    {"nom": "style resoudre", "aide": "resolve applicable style for a person / channel / topic (read-only, explained)",
     "args": [("--personne", {"required": True}), ("--canal", {"help": "id or exact title"}),
              ("--canal-type", {"choices": style.CANAL_TYPES}), ("--sujet", {"help": "slug"})],
     "fn": style_resoudre},
    {"nom": "style valider", "aide": "owner validates a style proposal (verified word required); --corrige field=value creates a new version",
     "args": [("id", {}), _PAROLE, ("--corrige", {"action": "append", "help": "field=value (repeatable)"})],
     "fn": style_valider},
    {"nom": "style refuser", "aide": "owner declines a style proposal (verified word required)",
     "args": [("id", {}), _PAROLE], "fn": style_refuser},
    {"nom": "style a-valider", "aide": "one line per contact/topic to validate, ready to put to the owner as a question",
     "args": [("--limite", {"type": int, "default": 0})], "fn": style_a_valider},
    {"nom": "style amorcer", "aide": "seed weak style proposals from profile facts (informal address/tone/moment); idempotent",
     "args": [], "fn": style_amorcer},
]
