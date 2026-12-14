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

def _nom_famille(nom):
    """Dernier mot significatif (≥ 3 lettres) d'un nom complet, normalisé en minuscules."""
    mots = [m for m in re.findall(r"[A-Za-zÀ-ÖØ-öø-ÿ]{3,}", str(nom or ""))]  # fr-data
    return mots[-1].casefold() if len(mots) >= 2 else None


def _domaine(adresse):
    s = str(adresse or "").strip().lower()
    if "@" in s:
        return s.rsplit("@", 1)[1]
    return None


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
                     categorie_espace=None):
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
        "personne_id": fiche.get("id"),
        "nom": nom,
        "identifiant": identifiant,
        "champs_manquants": champs_manquants,
        "propositions_pre_remplies": propositions,
        "questions": [question],
        "commandes_suivantes": commandes,
    }


def evaluer_qualification(fiches_destinataires, sujet_info, *, adresses_titulaire=(), domaine_interne=None,
                          nom_titulaire=None, categorie_espace=None,
                          espace_slug=None, sujet_par_defaut=False):
    """Évalue si le Pre-Flight nécessite une qualification à chaud.

    Rend `None` si tous les destinataires sont déjà qualifiés ET le sujet est déjà cadré (zéro friction),
    sinon un dict `qualification_requise` complet (personnes_a_qualifier, sujet_a_cadrer, commandes_suivantes, soupape).
    """
    personnes_a_qualifier = []
    commandes = []

    for f in fiches_destinataires or ():
        entree = deduire_personne(
            f,
            adresses_titulaire=adresses_titulaire,
            domaine_interne=domaine_interne,
            nom_titulaire=nom_titulaire,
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


# ---------------------------------------------------------------- qualifications put off (`--qualify-later`)
def extraire_dettes_bloc(qualif_bloc, espace_id=None):
    """The rows to keep for a `qualification_requise` block: one per contact and one for the topic, without repeats."""
    bloc = qualif_bloc or {}
    dettes, vus = [], set()
    for e in bloc.get("personnes_a_qualifier") or ():
        d = {"type": "personne", "personne_id": e.get("personne_id"), "identifiant": str(e.get("identifiant") or ""),
             "libelle": e.get("nom"), "espace_id": espace_id}
        cle = (d["type"], cle_contact(d))
        if (d["personne_id"] is not None or d["identifiant"]) and cle not in vus:
            vus.add(cle)
            dettes.append(d)
    sujet = bloc.get("sujet_a_cadrer")
    if sujet:
        slug = (sujet.get("proposition_pre_remplie") or {}).get("slug") or sujet.get("nom")
        if slug:
            dettes.append({"type": "sujet", "personne_id": None, "identifiant": slug, "libelle": sujet.get("nom"),
                           "espace_id": espace_id})
    return dettes


def cle_contact(dette):
    """What makes two rows the same contact: the person, or else the address as typed, whatever its case."""
    pid = dette.get("personne_id")
    return pid if pid is not None else str(dette.get("identifiant") or "").casefold()


def commandes_dette(dette):
    """The commands that settle one row (`slug`: the person's, when the database knows it)."""
    if dette["type"] == "sujet":
        return [i18n.m("msg.qualification.cmd_topic_add", slug=dette["identifiant"],
                       libelle=dette.get("libelle") or dette["identifiant"])]
    slug = dette.get("slug") or dette["identifiant"]
    return [i18n.m("msg.qualification.cmd_trust", slug=slug, niveau=i18n.nom_en("values", "moyenne")),
            i18n.m("msg.qualification.cmd_fact", slug=slug, valeur=i18n.t("msg.qualification.role_placeholder"))]


def _resume(dettes, occurrences):
    """`contacts`, `sujets` and `commandes_suivantes` of rows still owed; None when nothing is."""
    contacts, sujets, commandes = {}, {}, []
    for d in dettes:
        cle = cle_contact(d)
        groupe = sujets if d["type"] == "sujet" else contacts
        if cle in groupe:
            continue
        nom = d.get("libelle") or d["identifiant"]
        entree = {"nom": nom, "identifiant": d["identifiant"]}
        if d["type"] != "sujet":
            if d.get("personne_id") is not None:
                entree["personne_id"] = d["personne_id"]
            n = occurrences.get(cle, 1)
            entree.update(occurrences=n, repeated=n >= 2)
        groupe[cle] = entree
        commandes += [c for c in commandes_dette(d) if c not in commandes]
    if not contacts and not sujets:
        return None
    return {**({"contacts": list(contacts.values())} if contacts else {}),
            **({"sujets": list(sujets.values())} if sujets else {}),
            "commandes_suivantes": commandes}


def construire_rappel_envoi(dettes_restantes, comptages_contact):
    """The reminder that ends the answer of a send (`rappel`: the sentence; stronger from the second send to the same
    contact), or None when everything was qualified in the meantime."""
    resume = _resume(dettes_restantes, comptages_contact)
    if resume is None:
        return None
    repetes = [c for c in resume.get("contacts", ()) if c["repeated"]]
    commandes = " ; ".join("`%s`" % c for c in resume["commandes_suivantes"])
    if repetes:
        phrase = i18n.m("msg.qualification.reminder_repeated", commandes=commandes,
                        noms=", ".join("%s (%d)" % (c["nom"], c["occurrences"]) for c in repetes))
    else:
        noms = [c["nom"] for c in resume.get("contacts", ())] + [s["nom"] for s in resume.get("sujets", ())]
        phrase = i18n.m("msg.qualification.reminder", noms=", ".join(noms), commandes=commandes)
    return {"rappel": phrase, **resume}


def resumer_dettes_actives(dettes_actives):
    """What the views show of the rows still owed after a send; the count of a contact is its number of sends."""
    envois = {}
    for d in dettes_actives:
        if d["type"] == "personne":
            envois.setdefault(cle_contact(d), set()).add(d.get("envoi_id"))
    return _resume(dettes_actives, {cle: len(v) for cle, v in envois.items()})
