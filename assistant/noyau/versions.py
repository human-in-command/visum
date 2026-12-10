"""One-line version history marker (visum#19): pure functions only (no database, no I/O, no clock).

Builds an optional single-line marker (`v3 (n-1: ..., n-2: ...)`) once an entity reaches 3 or more
versions, walking either forward `remplace_id` links (`confiance`, `fait_personne`, `style_titulaire`)
or inverted rule replacement links (`rule.remplacee_par_id`, where merging several rules into one
counts as a single step).
"""
import re

from .. import i18n

SEUIL_VERSIONS = 3
MAX_VALEUR = 50


def _aplatir(valeur):
    if valeur is None:
        return ""
    return re.sub(r"\s+", " ", str(valeur)).strip()


def tronquer(valeur, limite=MAX_VALEUR):
    """Normalize a version value (or a merged step of several values) to one line, truncated to `limite` chars."""
    if isinstance(valeur, (list, tuple)):
        morceaux = [_aplatir(v) for v in valeur]
        texte = " + ".join(m for m in morceaux if m)
    else:
        texte = _aplatir(valeur)
    if not texte:
        return "-"
    if len(texte) <= limite:
        return texte
    return texte[: max(1, limite - 1)].rstrip() + "…"


def marqueur(chaine, max_valeur=MAX_VALEUR):
    """Build the one-line history marker from a newest-first version chain `[v_n, v_{n-1}, v_{n-2}, ...]`.

    Returns None when fewer than 3 versions exist; otherwise `vN (n-1: ..., n-2: ...)` with each
    previous value truncated to `max_valeur` characters.
    """
    if not chaine or len(chaine) < SEUIL_VERSIONS:
        return None
    return "v%d (n-1: %s, n-2: %s)" % (
        len(chaine),
        tronquer(chaine[1], max_valeur),
        tronquer(chaine[2], max_valeur),
    )


def chaine_remplace(id_courant, lignes_par_id, extraire, limite=100):
    """Walk `remplace_id` links from `id_courant` back to the oldest reachable row -> newest-first value list."""
    chaine, vus, cur_id = [], set(), id_courant
    while cur_id is not None and cur_id not in vus and len(chaine) < limite:
        ligne = lignes_par_id.get(cur_id)
        if ligne is None:
            break
        vus.add(cur_id)
        chaine.append(extraire(ligne))
        cur_id = ligne.get("remplace_id")
    return chaine


def lecons_remplacees(lignes_historique):
    """{retired lesson id: id of the lesson that replaced it}, from `historique` rows (`apres='lecon:<id>'`), as lessons
    recorded it before migration 37."""
    dernier = {}
    for r in lignes_historique or ():
        apres = r.get("apres") or ""
        if apres.startswith("lecon:") and apres[6:].isdigit():
            dernier[r["ligne_id"]] = int(apres[6:])
    return dernier


def predecesseurs(remplacees):
    """Map replacement id -> sorted ids of what it replaced, from `{replaced id: replacement id}`."""
    preds = {}
    for old_id, new_id in sorted(remplacees.items()):
        preds.setdefault(new_id, []).append(old_id)
    return preds


def chaine_regle(id_courant, textes_par_id, predecesseurs_par_id, limite=100):
    """Walk inverted replacement links level by level so merging several rules into one counts as a single step."""
    if id_courant not in textes_par_id:
        return []
    chaine = [textes_par_id[id_courant]]
    vus = {id_courant}
    front = [id_courant]
    while front and len(chaine) < limite:
        suivants = []
        for rid in front:
            for pred in predecesseurs_par_id.get(rid, ()):
                if pred not in vus and pred in textes_par_id:
                    vus.add(pred)
                    suivants.append(pred)
        if not suivants:
            break
        textes = [textes_par_id[i] for i in suivants]
        chaine.append(textes[0] if len(textes) == 1 else textes)
        front = suivants
    return chaine


def resume_style(ligne):
    """Compact one-line summary of a `style_titulaire` row with English enum values."""
    if not ligne:
        return "-"
    morceaux = []
    for champ in ("tutoiement", "registre", "longueur"):
        v = ligne.get(champ)
        if v and v != "inconnu":
            morceaux.append(i18n.nom_en("values", v))
    if ligne.get("emojis") and ligne["emojis"] != "inconnu":
        morceaux.append("emojis=%s" % i18n.nom_en("values", ligne["emojis"]))
    if ligne.get("langue") and str(ligne["langue"]).strip():
        morceaux.append(str(ligne["langue"]).strip())
    if ligne.get("ouverture") and str(ligne["ouverture"]).strip():
        morceaux.append("opening=%s" % str(ligne["ouverture"]).strip())
    if ligne.get("cloture") and str(ligne["cloture"]).strip():
        morceaux.append("closing=%s" % str(ligne["cloture"]).strip())
    if ligne.get("notes") and str(ligne["notes"]).strip():
        morceaux.append(str(ligne["notes"]).strip())
    if morceaux:
        return ", ".join(morceaux)
    return i18n.nom_en("values", ligne.get("statut") or "") or "-"


def marqueur_style(marqueurs_lignes):
    """Combine one-line markers of contributing `style_titulaire` rows (`[(id, marker), ...]`) into a single line."""
    if not marqueurs_lignes:
        return None
    if len(marqueurs_lignes) == 1:
        return marqueurs_lignes[0][1]
    return "; ".join("#%d: %s" % (lid, m) for lid, m in marqueurs_lignes)
