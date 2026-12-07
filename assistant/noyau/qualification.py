"""Qualification à chaud dans `preflight ouvrir` (Just-in-Time Onboarding) — module pur.

Déduit et pré-remplit, depuis le contexte déjà présent en base (domaine mail, nom de famille, échanges existants,
espace `pro`/`perso`, faits déjà saisis), les informations manquantes sur un interlocuteur inconnu/non qualifié
ou un sujet nouveau, et construit le bloc structuré `qualification_requise` (propositions pré-remplies + indices
factuels + questions concises + commandes prêtes à exécuter).

Zéro I/O, zéro appel réseau : testable de façon 100 % déterministe.
"""
import re

from .. import i18n

DOMAINES_GRAND_PUBLIC = frozenset({
    "gmail.com", "googlemail.com", "outlook.com", "outlook.fr", "hotmail.com", "hotmail.fr",
    "live.com", "live.fr", "yahoo.com", "yahoo.fr", "icloud.com", "me.com", "proton.me",
    "protonmail.com", "orange.fr", "wanadoo.fr", "free.fr", "sfr.fr", "laposte.net", "gmx.com",
})
ATTRIBUTS_LIEN_ROLE = frozenset({"lien_titulaire", "role", "fonction", "relation", "organisation"})
NATURES_IGNOREES = frozenset({"machine", "liste"})

_RE_TUTOIEMENT = re.compile(r"\b(?:tu|toi|ton|ta|tes|t'|peux-tu|as-tu|es-tu|vas-tu|dis-moi)\b", re.IGNORECASE)  # fr-data
_RE_VOUVOIEMENT = re.compile(r"\b(?:vous|votre|vos|pouvez-vous|avez-vous|êtes-vous|veuillez|cordialement)\b", re.IGNORECASE)  # fr-data


def _nom_famille(nom):
    """Dernier mot significatif (≥ 3 lettres) d'un nom complet, normalisé en minuscules."""
    mots = [m for m in re.findall(r"[A-Za-zÀ-ÖØ-öø-ÿ]{3,}", str(nom or ""))]  # fr-data
    return mots[-1].casefold() if len(mots) >= 2 else None


def _domaine(adresse):
    s = str(adresse or "").strip().lower()
    if "@" in s:
        return s.rsplit("@", 1)[1]
    return None


def observer_ton(echanges):
    """Inspecte les échanges existants (hors messages de l'agent) pour observer tutoiement vs vouvoiement.
    Rend `(ton|None, indice|None)`."""
    tu = vous = 0
    for e in echanges or ():
        if e.get("agent") or e.get("sens") == "de_agent":
            continue
        texte = str(e.get("texte") or e.get("extrait") or "")
        if not texte:
            continue
        tu += len(_RE_TUTOIEMENT.findall(texte))
        vous += len(_RE_VOUVOIEMENT.findall(texte))
    if tu == 0 and vous == 0:
        return None, None
    if tu >= vous and tu >= 1:
        return "tutoiement", i18n.t("msg.qualification.tu_observed", n=tu)
    return "vouvoiement", i18n.t("msg.qualification.vous_observed", n=vous)


def est_personne_qualifiee(fiche):
    """Vrai si la personne a déjà une confiance qualifiée (≠ None / a_qualifier) ET au moins un fait de lien/rôle."""
    if fiche.get("est_titulaire") or fiche.get("nature") in NATURES_IGNOREES:
        return True
    conf = (fiche.get("confiance") or "").strip().lower()
    a_conf = bool(conf) and conf != "a_qualifier"
    faits = fiche.get("faits") or {}
    if isinstance(faits, list):
        cles = {f.get("attribut") for f in faits if isinstance(f, dict)}
    elif isinstance(faits, dict):
        cles = {k for k, v in faits.items() if v}
    else:
        cles = set()
    a_role = bool(cles & ATTRIBUTS_LIEN_ROLE) or bool(fiche.get("fonction") or fiche.get("organisation"))
    return a_conf and a_role


def deduire_personne(fiche, *, adresses_titulaire=(), domaine_interne=None, nom_titulaire=None,
                     echanges=(), categorie_espace=None):
    """Construit l'entrée `personnes_a_qualifier` pour une personne non encore qualifiée (ou None si déjà qualifiée)."""
    if est_personne_qualifiee(fiche):
        return None

    slug = fiche.get("slug") or str(fiche.get("id") or fiche.get("adresse") or "inconnu")
    nom = fiche.get("nom") or fiche.get("adresse") or slug
    identifiant = fiche.get("adresse") or next(iter(fiche.get("adresses") or ()), None) or slug

    faits = fiche.get("faits") or {}
    if isinstance(faits, list):
        cles_faits = {f.get("attribut") for f in faits if isinstance(f, dict)}
    elif isinstance(faits, dict):
        cles_faits = {k for k, v in faits.items() if v}
    else:
        cles_faits = set()

    champs_manquants = []
    if not (cles_faits & ATTRIBUTS_LIEN_ROLE) and not (fiche.get("fonction") or fiche.get("organisation")):
        champs_manquants.append("lien_role")
    conf = (fiche.get("confiance") or "").strip().lower()
    if not conf or conf == "a_qualifier":
        champs_manquants.append("confiance")
    if fiche.get("style_validation") != "valide":
        champs_manquants.append("ton")

    propositions = {}
    indices = []

    # 1. Indices de domaine & lien familial
    dom_interne = (domaine_interne or "").strip().lower() or None
    if not dom_interne:
        for a in adresses_titulaire or ():
            d = _domaine(a)
            if d and d not in DOMAINES_GRAND_PUBLIC:
                dom_interne = d
                break

    dom_contact = _domaine(identifiant)
    nom_fam_tit = _nom_famille(nom_titulaire)
    nom_fam_ct = _nom_famille(nom)

    lien_deduit = None
    conf_deduite = "moyenne"
    ton_deduit = None

    if nom_fam_tit and nom_fam_ct and nom_fam_tit == nom_fam_ct:
        lien_deduit = "famille"
        conf_deduite = "haute"
        ton_deduit = "tutoiement"
        indices.append(i18n.t("msg.qualification.same_last_name"))
    elif dom_contact and dom_interne and dom_contact == dom_interne:
        lien_deduit = i18n.t("msg.qualification.colleague", domaine=dom_contact)
        conf_deduite = "moyenne"
        indices.append(i18n.t("msg.qualification.internal_domain", domaine=dom_contact))
    elif dom_contact and dom_contact not in DOMAINES_GRAND_PUBLIC:
        lien_deduit = i18n.t("msg.qualification.external_contact", domaine=dom_contact)
        conf_deduite = "moyenne"
        ton_deduit = "vouvoiement"
        indices.append(i18n.t("msg.qualification.external_domain", domaine=dom_contact))
    elif categorie_espace == "perso":
        lien_deduit = i18n.t("msg.qualification.personal_contact")
        conf_deduite = "moyenne"
        ton_deduit = "tutoiement"
        indices.append(i18n.t("msg.qualification.personal_space"))

    # 2. Ton observé dans les échanges existants (prime sur le défaut de domaine)
    ton_obs, indice_ton = observer_ton(echanges)
    if ton_obs:
        ton_deduit = ton_obs
        indices.append(indice_ton)

    if "lien_role" in champs_manquants and lien_deduit:
        propositions["lien_role"] = lien_deduit
    if "confiance" in champs_manquants:
        propositions["confiance"] = conf_deduite
    if "ton" in champs_manquants and ton_deduit:
        propositions["ton"] = ton_deduit
    if indices:
        propositions["indice"] = " ; ".join(indices)

    resume_prop = ", ".join("%s=%s" % (k, propositions[k]) for k in ("lien_role", "confiance", "ton") if k in propositions)
    if resume_prop:
        question = i18n.t("msg.qualification.confirm_question", nom=nom, identifiant=identifiant, deduit=resume_prop)
    else:
        question = i18n.t("msg.qualification.who_question", nom=nom, identifiant=identifiant)

    commandes = []
    if "confiance" in champs_manquants:
        commandes.append(i18n.m("msg.qualification.cmd_trust", slug=slug, niveau=i18n.nom_en("values", propositions.get("confiance", "moyenne"))))
    if "lien_role" in champs_manquants:
        val_lien = propositions.get("lien_role") or i18n.t("msg.qualification.role_placeholder")
        commandes.append(i18n.m("msg.qualification.cmd_fact", slug=slug, valeur=val_lien))

    return {
        "slug": slug,
        "nom": nom,
        "identifiant": identifiant,
        "champs_manquants": champs_manquants,
        "propositions_pre_remplies": propositions,
        "questions": [question],
        "commandes_suivantes": commandes,
    }


def evaluer_qualification(fiches_destinataires, sujet_info, *, adresses_titulaire=(), domaine_interne=None,
                          nom_titulaire=None, echanges_par_personne=None, categorie_espace=None,
                          espace_slug=None, sujet_par_defaut=False):
    """Évalue si le Pre-Flight nécessite une qualification à chaud.

    Rend `None` si tous les destinataires sont déjà qualifiés ET le sujet est déjà cadré (zéro friction),
    sinon un dict `qualification_requise` complet (personnes_a_qualifier, sujet_a_cadrer, commandes_suivantes, soupape).
    """
    ech_map = echanges_par_personne or {}
    personnes_a_qualifier = []
    commandes = []

    for f in fiches_destinataires or ():
        echs = ech_map.get(f.get("id")) or ech_map.get(f.get("slug")) or ()
        entree = deduire_personne(
            f,
            adresses_titulaire=adresses_titulaire,
            domaine_interne=domaine_interne,
            nom_titulaire=nom_titulaire,
            echanges=echs,
            categorie_espace=categorie_espace,
        )
        if entree is not None:
            personnes_a_qualifier.append(entree)
            commandes.extend(entree["commandes_suivantes"])

    sujet_a_cadrer = None
    if not sujet_par_defaut and isinstance(sujet_info, dict) and sujet_info.get("a_cadrer"):
        libelle = (sujet_info.get("texte_libre") or "").strip()
        if libelle:
            slug_s = re.sub(r"[^a-z0-9]+", "-", libelle.casefold()).strip("-")[:40] or "sujet"
            sujet_a_cadrer = {
                "nom": libelle,
                "espace": espace_slug or "defaut",
                "proposition_pre_remplie": {
                    "slug": slug_s,
                    "libelle": libelle,
                    "perimetre": "assistant",
                },
                "question": i18n.t("msg.qualification.frame_topic_question", libelle=libelle, espace=espace_slug or "defaut"),
            }
            commandes.append(i18n.m("msg.qualification.cmd_topic_add", slug=slug_s, libelle=libelle))

    if not personnes_a_qualifier and sujet_a_cadrer is None:
        return None

    return {
        "personnes_a_qualifier": personnes_a_qualifier,
        "sujet_a_cadrer": sujet_a_cadrer,
        "commandes_suivantes": commandes,
        "soupape": "--qualify-later",
    }
