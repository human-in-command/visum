"""Style du titulaire : résolution et validation, PUR (ni base, ni réseau).  / lot N5.

Une ligne `style_titulaire` décrit comment le titulaire écrit pour un périmètre (personne ou groupe, canal ou type de canal,
sujet ; NULL = tous). `resoudre_style` choisit les lignes qui s'appliquent à un contexte, les fusionne champ par champ
du plus spécifique au moins spécifique, et dit si le résultat est validé par le titulaire ou non. Le « pre-flight » d'envoi
 lit ce résultat : un style non validé n'est jamais rendu comme validé.
"""
import json

from .. import i18n

CANAL_TYPES = ("conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", "agenda")
ENUMS = {
    "tutoiement": ("tu", "vous", "variable", "inconnu"),
    "registre": ("familier", "cordial", "neutre", "formel", "technique", "inconnu"),
    "longueur": ("courte", "moyenne", "detaillee", "variable", "inconnu"),
    "emojis": ("jamais", "rare", "frequent", "inconnu"),
    "confiance": ("faible", "moyenne", "haute"),
}
CHAMPS_ENUM = ("tutoiement", "registre", "longueur", "emojis")
CHAMPS_TEXTE = ("ouverture", "cloture", "langue", "notes")
CHAMPS_STYLE = CHAMPS_ENUM + ("ouverture", "cloture", "langue", "notes", "exemples")
# champs d'un élément du JSON d'import
CHAMPS_IMPORT = ("personne", "groupe", "canal_type", "canal", "sujet", "confiance", "exemples") + \
    CHAMPS_ENUM[:] + ("ouverture", "cloture", "langue", "notes")
MAX_TEXTE = {"ouverture": 120, "cloture": 120, "langue": 20, "notes": 600}
MAX_EXEMPLES, MAX_EXEMPLE = 10, 240
RANG_CONFIANCE = {"faible": 0, "moyenne": 1, "haute": 2}


def lire_exemples(valeur):
    """Liste de chaînes depuis une liste, un JSON (texte) ou None."""
    if valeur is None or valeur == "":
        return []
    if isinstance(valeur, str):
        try:
            valeur = json.loads(valeur)
        except ValueError:
            return [valeur]
    return [str(x) for x in valeur] if isinstance(valeur, list) else []


def _informatif(champ, v):
    if champ == "exemples":
        return bool(lire_exemples(v))
    if champ in CHAMPS_ENUM:
        return v not in (None, "", "inconnu")
    return v is not None and str(v).strip() != ""


def specificite(ligne):
    """(niveau personne, sujet, canal) : personne 2 > groupe 1 > aucune 0 ; sujet précis 1 ; canal 2 > type 1 > tous 0."""
    pers = 2 if ligne.get("personne_id") is not None else (1 if ligne.get("groupe_id") is not None else 0)
    sujet = 1 if ligne.get("sujet_id") is not None else 0
    canal = 2 if ligne.get("canal_id") is not None else (1 if ligne.get("canal_type") else 0)
    return pers, sujet, canal


def correspond(ligne, contexte):
    """Toute contrainte non NULL de la ligne doit être satisfaite par le contexte."""
    if ligne.get("personne_id") is not None and ligne["personne_id"] != contexte.get("personne_id"):
        return False
    if ligne.get("groupe_id") is not None and ligne["groupe_id"] not in (contexte.get("groupes") or ()):
        return False
    if ligne.get("canal_id") is not None and ligne["canal_id"] != contexte.get("canal_id"):
        return False
    if ligne.get("canal_type") and ligne["canal_type"] != contexte.get("canal_type"):
        return False
    if ligne.get("sujet_id") is not None and ligne["sujet_id"] != contexte.get("sujet_id"):
        return False
    return True


def decrire_perimetre(ligne):
    morceaux = []
    if ligne.get("personne_id") is not None:
        morceaux.append(i18n.t("msg.style.scope_person", id=ligne["personne_id"]))
    elif ligne.get("groupe_id") is not None:
        morceaux.append(i18n.t("msg.style.scope_group", id=ligne["groupe_id"]))
    else:
        morceaux.append(i18n.t("msg.style.scope_anyone"))
    morceaux.append(i18n.t("msg.style.scope_topic", id=ligne["sujet_id"]) if ligne.get("sujet_id") is not None
                    else i18n.t("msg.style.scope_all_topics"))
    if ligne.get("canal_id") is not None:
        morceaux.append(i18n.t("msg.style.scope_channel", id=ligne["canal_id"]))
    elif ligne.get("canal_type"):
        morceaux.append(i18n.t("msg.style.scope_channel_type", type=ligne["canal_type"]))
    else:
        morceaux.append(i18n.t("msg.style.scope_all_channels"))
    return ", ".join(morceaux)


def style_vide():
    s = {c: "inconnu" for c in CHAMPS_ENUM}
    s.update({"ouverture": None, "cloture": None, "langue": None, "notes": None, "exemples": [], "confiance": "faible"})
    return s


def resoudre_style(lignes, contexte):
    """Style applicable à `contexte` {personne_id, groupes:[…], canal_id, canal_type, sujet_id}.

    -> {style, lignes_utilisees:[ids], explication:[…], validation: "valide"|"non_validee"|"aucun", champs_source}.
    Seules les lignes en cours (valide_au NULL) comptent ; `refuse` est ignorée ; une ligne `propose` n'est utilisée
    que si aucune ligne `valide` ne correspond (résultat alors marqué `non_validee`) ; jamais de mélange des deux."""
    explication = []
    candidates = [l for l in lignes if l.get("valide_au") is None and l.get("statut") != "refuse"
                  and correspond(l, contexte)]
    valides = [l for l in candidates if l.get("statut") == "valide"]
    proposees = [l for l in candidates if l.get("statut") == "propose"]
    if valides:
        retenues, validation = valides, "valide"
        for l in proposees:
            explication.append(i18n.t("msg.style.proposed_ignored", id=l["id"]))
    elif proposees:
        retenues, validation = proposees, "non_validee"
        explication.append(i18n.t("msg.style.only_proposed"))
    else:
        explication.append(i18n.t("msg.style.no_match"))
        return {"style": style_vide(), "lignes_utilisees": [], "explication": explication,
                "validation": "aucun", "champs_source": {}, "portee": "aucune"}
    # du plus spécifique au moins spécifique ; à égalité, la plus récente
    retenues = sorted(retenues, key=lambda l: (specificite(l), l["id"]), reverse=True)
    style, source, contribuent = style_vide(), {}, {}
    for l in retenues:
        pris = []
        for c in CHAMPS_STYLE:
            if c in source or not _informatif(c, l.get(c)):
                continue
            style[c] = lire_exemples(l.get(c)) if c == "exemples" else l[c]
            source[c] = l["id"]
            pris.append(c)
        if pris:
            contribuent[l["id"]] = l
        explication.append(i18n.t("msg.style.line_fields", id=l["id"], perimetre=decrire_perimetre(l), statut=l.get("statut"),
                                  champs=", ".join("%s=%s" % (c, style[c] if c != "exemples" else i18n.t(
                                      "msg.style.examples_count", n=len(style[c]))) for c in pris)
                                  if pris else i18n.t("msg.style.nothing_more")))
    for c in CHAMPS_STYLE:
        if c not in source:
            explication.append(i18n.t("msg.style.field_missing", champ=c))
    if contribuent:
        style["confiance"] = min((l.get("confiance") or "faible" for l in contribuent.values()),
                                 key=lambda x: RANG_CONFIANCE.get(x, 0))
    # portée : « propre » si une ligne qui contribue vise la personne, « groupe » si un groupe, sinon « defaut »
    # (la ligne « * » : le style général du titulaire, PAS son style avec cette personne)
    if any(l.get("personne_id") is not None for l in contribuent.values()):
        portee = "propre"
    elif any(l.get("groupe_id") is not None for l in contribuent.values()):
        portee = "groupe"
    else:
        portee = "defaut"
    return {"style": style, "lignes_utilisees": [l["id"] for l in retenues if l["id"] in contribuent],
            "explication": explication, "validation": validation, "champs_source": source, "portee": portee}


def valider_proposition(prop):
    """Contrôle un élément du JSON d'import (pur). -> (ok, [erreurs]). Ne résout rien (personne, canal, sujet : service)."""
    erreurs = []
    if not isinstance(prop, dict):
        return False, [i18n.t("msg.style.not_object")]
    for k in prop:
        if k not in CHAMPS_IMPORT:
            erreurs.append(i18n.t("msg.style.unknown_field", champ=k))
    pers = prop.get("personne")
    if isinstance(pers, bool) or not isinstance(pers, (str, int)) or str(pers).strip() == "":
        erreurs.append(i18n.t("msg.style.person_required"))
    for c in CHAMPS_ENUM + ("confiance",):
        v = prop.get(c)
        if v is not None and v not in ENUMS[c]:
            erreurs.append(i18n.t("msg.style.out_of_range", champ=c, valeur=v, attendus="|".join(ENUMS[c])))
    for c in ("canal_type", "canal", "sujet") + CHAMPS_TEXTE[:]:
        v = prop.get(c)
        if v is None:
            continue
        if isinstance(v, bool) or not isinstance(v, (str, int) if c in ("canal", "sujet") else str):
            erreurs.append(i18n.t("msg.style.text_expected", champ=c))
        elif c in MAX_TEXTE and len(v) > MAX_TEXTE[c]:
            erreurs.append(i18n.t("msg.style.too_long", champ=c, n=len(v), max=MAX_TEXTE[c]))
    if prop.get("canal_type") is not None and prop["canal_type"] not in CANAL_TYPES:
        erreurs.append(i18n.t("msg.style.out_of_range", champ="canal_type", valeur=prop["canal_type"], attendus="|".join(CANAL_TYPES)))
    if prop.get("canal_type") is not None and prop.get("canal") is not None:
        erreurs.append(i18n.t("msg.style.channel_and_type"))
    ex = prop.get("exemples")
    if ex is not None:
        if not isinstance(ex, list) or not all(isinstance(x, str) and x.strip() for x in ex):
            erreurs.append(i18n.t("msg.style.examples_list"))
        elif len(ex) > MAX_EXEMPLES or any(len(x) > MAX_EXEMPLE for x in ex):
            erreurs.append(i18n.t("msg.style.examples_limits", max=MAX_EXEMPLES, longueur=MAX_EXEMPLE))
    if not erreurs and not any(_informatif(c, prop.get(c)) for c in CHAMPS_STYLE):
        erreurs.append(i18n.t("msg.style.no_field"))
    return (not erreurs), erreurs
