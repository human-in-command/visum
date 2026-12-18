"""Règles d'action (pur) : matrice des modes, contrôle d'envoi, parole, urgence, réveils, relances, registre.

Aucun accès disque, base, réseau ni horloge : tout arrive en argument (dict = lignes de table).
Écart au contrat : `phase_compte_rendu` rend un dict {"apres_chaque","quotidien","hebdo"} (booléens),
pas une chaîne « chaque|point|aucun » (voir sa docstring).
"""
import re
import unicodedata

from .. import i18n
from datetime import timedelta

from . import membres as membres_mod, temps

# --- prudence : plus le rang est bas, plus c'est prudent ---
_RANG_ENVOI = {"jamais": 0, "proposition": 1, "auto": 2}
_RANG_MARQUE = {"marquee": 0, "ninja": 1}
MARQUES_VALIDES = ("marquee", "ninja")
MARQUE_DEFAUT_INITIALE = "marquee"
_marque_defaut = MARQUE_DEFAUT_INITIALE
MARQUE_PAR_DEFAUT = "🤖 Assistant"


def marque_defaut():
    """Marque appliquée par défaut quand aucune règle ne correspond (`marquee` par défaut, configurable)."""
    return _marque_defaut


def configurer_marque_defaut(valeur):
    """Configure la marque par défaut (`marquee` ou `ninja` ; vide = `marquee`)."""
    global _marque_defaut
    v = (valeur or "").strip().lower()
    if not v:
        _marque_defaut = MARQUE_DEFAUT_INITIALE
        return _marque_defaut
    if v not in MARQUES_VALIDES:
        raise ValueError(i18n.t("msg.regles.default_mark_invalid", valides="|".join(MARQUES_VALIDES), recu=valeur))
    _marque_defaut = v
    return _marque_defaut
DELAI_COALESCENCE_MIN = 10
DELAI_COALESCENCE_TITULAIRE_MIN = 2     # réveil `titulaire` : une conversation, on re-signe vite
DUREE_CHAUD_MIN = 15


def normaliser(texte):
    """Minuscules, sans accents : pour comparer des termes."""
    s = unicodedata.normalize("NFKD", str(texte or ""))
    return "".join(c for c in s if not unicodedata.combining(c)).casefold()


def _contient_terme(texte_norm, terme):
    t = normaliser(terme).strip()
    if not t:
        return False
    if re.fullmatch(r"\w+", t):
        return re.search(r"(?<!\w)" + re.escape(t) + r"(?!\w)", texte_norm) is not None
    return t in texte_norm


# ======================================================================
# Matrice (ETUDE §5.1)
# ======================================================================

def _regle_active(r):
    if r.get("defaut_systeme") or r.get("mandat_id") is None:
        return True
    return r.get("mandat_etat") == "actif"


def _correspond(r, canal_id, canal_type, sujet_id, personne_id, groupes):
    if r.get("canal_id") is not None and r["canal_id"] != canal_id:
        return False
    if r.get("canal_type") is not None and r["canal_type"] != canal_type:
        return False
    if r.get("personne_id") is not None and r["personne_id"] != personne_id:
        return False
    if r.get("groupe_id") is not None and r["groupe_id"] not in (groupes or []):
        return False
    if r.get("sujet_id") is not None and r["sujet_id"] != sujet_id:
        return False
    return True


def _specificite(r):
    """(sujet, interlocuteur, discussion) : comparés dans cet ordre.

    Un `jamais` explicite passe avant tout cela (`_jamais_prioritaire`).
    Le sujet pèse le plus : une règle « jamais » sur un sujet (un client hors périmètre) ne doit pas être
    battue par une règle large sur une discussion. Puis personne > groupe, puis discussion précise > type.
    """
    sujet = 1 if r.get("sujet_id") is not None else 0
    inter = 2 if r.get("personne_id") is not None else (1 if r.get("groupe_id") is not None else 0)
    canal = 2 if r.get("canal_id") is not None else (1 if r.get("canal_type") is not None else 0)
    return (sujet, inter, canal)


def _cle_tri(r):
    # spécificité décroissante, puis prudence croissante, puis id (stabilité)
    s = _specificite(r)
    return (-s[0], -s[1], -s[2], _RANG_ENVOI.get(r.get("envoi"), 1),
            _RANG_MARQUE.get(r.get("marque"), 1), r.get("id") or 0)


def _etiquette_mandat(r):
    titre = r.get("mandat_titre")
    return i18n.t("regles.origine_mandat", mandat_id=r["mandat_id"]) + (f" ({titre})" if titre else "")


def _porte_engagement(r):
    """Vrai si la règle porte un mandat actif avec engagement et n'interdit pas l'envoi."""
    return (r.get("mandat_id") is not None
            and r.get("mandat_etat") == "actif"
            and bool(r.get("mandat_engagement"))
            and r.get("envoi") != "jamais")


def _decrire(r):
    morceaux = []
    if r.get("canal_id") is not None:
        morceaux.append(i18n.t("regles.scope_canal", id=r["canal_id"]))
    elif r.get("canal_type") is not None:
        morceaux.append(i18n.t("regles.scope_type", t=i18n.valeur(r["canal_type"])))
    else:
        morceaux.append(i18n.t("regles.scope_toute_discussion"))
    if r.get("personne_id") is not None:
        morceaux.append(i18n.t("regles.scope_personne", id=r["personne_id"]))
    elif r.get("groupe_id") is not None:
        morceaux.append(i18n.t("regles.scope_groupe", id=r["groupe_id"]))
    else:
        morceaux.append(i18n.t("regles.scope_tout_interlocuteur"))
    morceaux.append(i18n.t("regles.scope_sujet", id=r["sujet_id"]) if r.get("sujet_id") is not None else i18n.t("regles.scope_tout_sujet"))
    origine = i18n.t("regles.origine_defaut") if (r.get("defaut_systeme") or r.get("mandat_id") is None) \
        else _etiquette_mandat(r)
    return i18n.t("regles.regle_desc", id=r.get("id"), morceaux=", ".join(morceaux),
                  envoi=i18n.valeur(r.get("envoi")), marque=i18n.valeur(r.get("marque")), origine=origine)


_PORTEES = ("canal_id", "personne_id", "groupe_id", "sujet_id")


def _contenue_dans(precise, large):
    """Vrai si la règle `precise` reprend toute la portée de `large` et y ajoute au moins une condition (pur)."""
    champs = _PORTEES + ("canal_type",)
    portee = {c for c in champs if large.get(c) is not None}
    return all(precise.get(c) == large[c] for c in portee) and any(
        precise.get(c) is not None for c in champs if c not in portee)


def _jamais_prioritaire(cand):
    """Le premier `jamais` explicite (posé sur une discussion, une personne, un groupe ou un sujet) des candidates, ou
    None : il l'emporte quelle que soit la spécificité des autres. Seule exception : une règle du MÊME mandat,
    contenue dans sa portée et accordée avec lui (« jamais dans cette discussion, sauf ces sujets »). Un `jamais` sans
    portée ou posé sur un seul type de canal reste un défaut : la spécificité décide."""
    for r in cand:
        if r.get("envoi") != "jamais" or all(r.get(p) is None for p in _PORTEES):
            continue
        if not any(x.get("envoi") != "jamais" and x.get("mandat_id") is not None
                   and x["mandat_id"] == r.get("mandat_id") and _contenue_dans(x, r) for x in cand):
            return r
    return None


def _resoudre_un(regles, canal_id, canal_type, sujet_id, personne_id, groupes):
    cand = [r for r in regles if _regle_active(r)
            and _correspond(r, canal_id, canal_type, sujet_id, personne_id, groupes)]
    cand.sort(key=_cle_tri)
    if not cand:
        return None, [], []
    jamais = _jamais_prioritaire(cand)
    if jamais is not None:
        cand = [jamais] + [r for r in cand if r is not jamais]
    gagnante = cand[0]
    lignes = [f"{len(cand)} -> {_decrire(gagnante)}"]
    spec_g = _specificite(gagnante)
    for r in cand[1:]:
        if jamais is not None and _specificite(r) > spec_g:
            lignes.append(i18n.t("regles.ecartee_jamais", desc=_decrire(r)))
        elif _specificite(r) != spec_g:
            lignes.append(i18n.t("regles.ecartee_spec", desc=_decrire(r)))
        else:
            lignes.append(i18n.t("regles.ecartee_prud", desc=_decrire(r)))
    if len([r for r in cand if _specificite(r) == spec_g]) > 1:
        lignes.append(i18n.t("regles.egalite_spec"))
    return gagnante, cand, lignes


def sans_defaut_mail(regles):
    """Matrice privée du défaut système `conversation_mail -> jamais` (lot N19) : ce défaut codé gardait l'ancien
    « mail au titulaire seul » ; l'écriture d'un mail sur proposition validée ne le subit plus. Seule une règle PLUS SPÉCIFIQUE
    (une personne, un groupe, un sujet, une discussion précise, un mandat) peut encore dire `jamais` à un mail."""
    return [r for r in regles if not (
        r.get("defaut_systeme") and r.get("canal_type") == "conversation_mail" and r.get("envoi") == "jamais"
        and r.get("canal_id") is None and r.get("personne_id") is None and r.get("groupe_id") is None
        and r.get("sujet_id") is None and r.get("mandat_id") is None)]


def resoudre_mode(regles, contexte):
    """Mode d'envoi, calcul UNIQUE pour toute la base. Pour un mail (`canal_type == conversation_mail`) : le défaut
    système « mail -> jamais » est écarté (`sans_defaut_mail`) et la marque est toujours `ninja`
    (`sans_marque_mail`), que l'appelant soit `proposer`, `mode voir`, `a-traiter`, `accueil`, `mail …` ou la collecte."""
    if contexte.get("canal_type") == "conversation_mail":
        return sans_marque_mail(_resoudre_mode(sans_defaut_mail(regles), contexte))
    return _resoudre_mode(regles, contexte)


def _resoudre_engagement_pour_mode(regles, contexte, envoi):
    """Décision pure d'engagement pour un contexte et un mode d'envoi déjà résolu.

    L'engagement est permis si, pour chaque interlocuteur du contexte, au moins une règle active qui correspond
    porte un mandat avec engagement (hors règle `jamais`), sauf si la règle gagnante dit `jamais`.
    """
    vide = {"autorise": False, "regle_mode_id": None, "mandat_id": None,
            "mandat_titre": None, "explication": None}
    if envoi == "jamais":
        return vide
    canal_id = contexte.get("canal_id")
    canal_type = contexte.get("canal_type")
    sujet_id = contexte.get("sujet_id")
    inter = contexte.get("interlocuteurs") or [{"personne_id": None, "groupes": []}]
    porteuses = []
    for it in inter:
        pid = it.get("personne_id")
        groupes = it.get("groupes") or []
        cand = [r for r in regles if _porte_engagement(r)
                and _correspond(r, canal_id, canal_type, sujet_id, pid, groupes)]
        if not cand:
            return vide
        cand.sort(key=_cle_tri)
        porteuses.append(cand[0])
    defaut_m = marque_defaut()
    meilleur = min(range(len(porteuses)), key=lambda i: (
        _RANG_ENVOI.get(porteuses[i].get("envoi"), 1),
        _RANG_MARQUE.get(porteuses[i].get("marque"), _RANG_MARQUE[defaut_m]),
    ))
    g = porteuses[meilleur]
    explication = i18n.t("regles.engagement_accorde", id=g.get("id"), mandat=_etiquette_mandat(g))
    return {"autorise": True, "regle_mode_id": g.get("id"), "mandat_id": g.get("mandat_id"),
            "mandat_titre": g.get("mandat_titre"), "explication": explication}


def resoudre_engagement(regles, contexte, mode=None):
    """Décide si un engagement (`--commitment yes`) est permis dans `contexte` (pur).

    Le mode d'envoi vient toujours de la règle gagnante (`resoudre_mode`). L'engagement est permis dès qu'une
    règle active correspondant au contexte (pour chaque interlocuteur) porte un mandat avec engagement, sauf si
    la règle gagnante dit `jamais`. Rend {"autorise", "regle_mode_id", "mandat_id", "mandat_titre", "explication"}.
    """
    if mode is None:
        mode = resoudre_mode(regles, contexte)
    source = sans_defaut_mail(regles) if contexte.get("canal_type") == "conversation_mail" else regles
    return _resoudre_engagement_pour_mode(source, contexte, mode.get("envoi"))


def _resoudre_mode(regles, contexte):
    """Mode d'envoi pour une discussion × interlocuteur(s) × sujet (ETUDE §5.1).

    Une règle avec mandat_id non NULL ne compte que si mandat_etat == 'actif' ; défaut système et
    mandat_id NULL sont actifs d'office. Un `jamais` explicite l'emporte toujours ; sinon spécificité (sujet, puis personne > groupe, puis discussion
    précise > type), puis prudence à égalité. Plusieurs interlocuteurs : chacun résolu, le plus prudent gagne.
    Aucune règle : proposition/<marque_defaut> (`marquee` par défaut).
    """
    canal_id = contexte.get("canal_id")
    canal_type = contexte.get("canal_type")
    sujet_id = contexte.get("sujet_id")
    inter = contexte.get("interlocuteurs") or [{"personne_id": None, "groupes": []}]
    defaut_m = marque_defaut()
    resultats = []
    explication = []
    for it in inter:
        pid = it.get("personne_id")
        g, _, lignes = _resoudre_un(regles, canal_id, canal_type, sujet_id, pid, it.get("groupes") or [])
        etiquette = i18n.t("regles.interlocuteur", pid=pid) if pid is not None else i18n.t("regles.interlocuteur_inconnu")
        if g is None:
            explication.append(i18n.t("regles.aucune_regle", etiquette=etiquette,
                                          envoi=i18n.valeur("proposition"), defaut_m=i18n.valeur(defaut_m)))
            resultats.append(None)
        else:
            explication.append(f"{etiquette} : {lignes[0]}")
            explication.extend(lignes[1:])
            resultats.append(g)

    def prudence(r):
        if r is None:
            return (_RANG_ENVOI["proposition"], _RANG_MARQUE[defaut_m])
        return (_RANG_ENVOI.get(r["envoi"], 1), _RANG_MARQUE.get(r["marque"], 1))

    meilleur = min(range(len(resultats)), key=lambda i: prudence(resultats[i]))
    if len(resultats) > 1:
        explication.append(i18n.t("regles.plusieurs_interlocuteurs", idx=meilleur + 1))
    g = resultats[meilleur]
    if g is None:
        res = {"envoi": "proposition", "marque": defaut_m, "texte_marque": None,
               "regle_mode_id": None, "mandat_id": None, "sujet_id": None, "sans_sujet": False, "explication": explication}
    else:
        marque = g["marque"]
        res = {"envoi": g["envoi"], "marque": marque,
               "texte_marque": g.get("texte_marque") if marque == "marquee" else None,
               "regle_mode_id": g.get("id"), "mandat_id": g.get("mandat_id"), "sujet_id": g.get("sujet_id"),
               "sans_sujet": any(r is not None and r.get("sujet_id") is None for r in resultats), "explication": explication}
    eng = _resoudre_engagement_pour_mode(regles, contexte, res["envoi"])
    res["engagement_regle_mode_id"] = eng["regle_mode_id"]
    res["engagement_mandat_id"] = eng["mandat_id"]
    if eng["explication"]:
        res["explication"].append(eng["explication"])
    return res


STATUTS_FERMES = ("clos", "ignore")
SANS_CONDITION = ("notes", "agenda")      # the owner's own notes, and the calendar, which has its own rules


def obstacle_auto(mode, canal_type, message, nous_apres, *sujets):
    """Why a message whose mode is `auto` waits for the owner's agreement all the same, or None (pur). An automatic message
    answers somebody, on an allowed topic: `message` was received from someone else, is still open, nobody on our side
    wrote after it (`nous_apres`), the line names a topic, and it is the one declared (`sujets`)."""
    if mode.get("envoi") != "auto" or canal_type in SANS_CONDITION:
        return None
    if message is None or message.get("de_titulaire") or message.get("emetteur") in ("titulaire", "assistant", "assistant_presume"):
        return "personne_n_attend"
    if message.get("statut") in STATUTS_FERMES:
        return "message_clos"
    if nous_apres:
        return "deja_repondu"
    if mode.get("sans_sujet"):
        return "sans_sujet"
    if any(s != mode.get("sujet_id") for s in sujets):
        return "sujet_a_dire"
    return None


def sur_accord(mode, obstacle, message=None):
    """The mode once an obstacle is met: a proposal, with the sentence that says why (pur)."""
    if obstacle is None:
        return mode
    ident = (message or {}).get("id")
    raison = i18n.m("regles.accord_" + obstacle, id=ident or "ID", suite=i18n.m(
        "regles.accord_proposer" if ident else "regles.accord_proposer_personne", id=ident))
    return dict(mode, envoi="proposition", sur_accord=raison, explication=list(mode.get("explication") or []) + [raison])


def auto_si_qualifie(regles, contexte, sujet_pressenti=None):
    """Sujets qui, s'ils étaient qualifiés (`message qualifier --sujet`), rendraient le message automatique sous mandat
    (pur). Vide si le contexte porte déjà un sujet, et dans le chat de notes ou l'agenda.

    Ne change rien à « seul un sujet explicite engage la matrice » : sert à réveiller (`canal_auto`, sous réserve de
    qualifier) et à dire au lecteur ce que deviendrait le mode, jamais à envoyer. Candidats : les sujets des règles
    `auto` à mandat ; chacun est résolu en entier (plus spécifique, plus prudent des interlocuteurs). Le sujet pressenti
    (hérité de la discussion) vient en tête. Rend [{"sujet_id","envoi","marque","mandat_id","regle_mode_id"}]."""
    if contexte.get("sujet_id") is not None:
        return []
    if contexte.get("canal_type") in SANS_CONDITION:
        return []
    candidats = sorted({r["sujet_id"] for r in regles
                        if r.get("sujet_id") is not None and r.get("envoi") == "auto" and r.get("mandat_id") is not None},
                       key=lambda s: (s != sujet_pressenti, s))
    sortie = []
    for s in candidats:
        m = resoudre_mode(regles, dict(contexte, sujet_id=s))
        if m["envoi"] == "auto" and m["mandat_id"] is not None:
            sortie.append({"sujet_id": s, "envoi": m["envoi"], "marque": m["marque"], "mandat_id": m["mandat_id"],
                           "regle_mode_id": m["regle_mode_id"]})
    return sortie


# ======================================================================
# Contrôle d'envoi (ETUDE §6.2)
# ======================================================================

def _refus(code, raison, regle=None):
    return {"code": code, "raison": raison, "regle": regle}


SOURCE_DECLAREE = "declaree"    # `parole.source` d'un accord déclaré par l'agent (`[approval] verify = none`)


def parole_acceptee(parole, verification=None):
    """Vrai si la parole (ligne `parole`) autorise l'écriture (pur) : vérifiée ; ou déclarée (texte libre, non vérifié)
    quand `verification` vaut `none`, le défaut de `[approval] verify`. En mode vérifié (`notes`, `bridge`) ou
    sans mode donné, seule une parole vérifiée compte : un accord déclaré auparavant n'y vaut plus."""
    if not parole:
        return False
    if parole.get("statut_verif") == "verifiee":
        return True
    return verification == "none" and parole.get("source") == SOURCE_DECLAREE


def mandat_parole_acceptee(mandat, verification=None):
    """`parole_acceptee` pour la parole qui fonde un mandat (colonnes jointes `parole_statut`, `parole_source`)."""
    return parole_acceptee({"statut_verif": mandat.get("parole_statut"), "source": mandat.get("parole_source")},
                           verification)


def proposition_validee(prop, parole, verification=None):
    """Vrai si la proposition est décidée par le titulaire (pas refusée, pas déjà envoyée) sur une parole acceptée."""
    if not prop:
        return False
    if prop.get("etat") not in ("decidee", "validee"):
        return False
    if prop.get("reponse") in ("refuse", "sans_suite"):
        return False
    return parole_acceptee(parole, verification)


def _refus_membres(demande, type_cible):
    """Refus tenant aux membres du chat (pur) : canal à garde `membres_exacts`, chat individuel à 2 membres, et —
     — groupe SANS garde : les attendus sont les membres confirmés au pre-flight (`membres_pre_flight`,
    attendus = None sans empreinte confirmée)."""
    refus = []
    if type_cible == "canal_groupe":
        vus = demande.get("membres_vus")
        pre_flight = bool(demande.get("membres_pre_flight"))          # groupe sans garde
        regle = i18n.t("regles.regle_membres_preflight") if pre_flight else "canal_garde membres_exacts"
        attendus = demande.get("membres_attendus")
        if pre_flight and attendus is None:
            refus.append(_refus("membres_non_confirmes", i18n.t("regles.membres_non_confirmes"), regle))
        elif vus is None:
            refus.append(_refus("membre_inattendu", i18n.t("regles.membre_non_relu"), regle))
        else:
            attendus_norm = {str(m).strip().casefold() for m in (attendus or [])}
            en_trop = sorted({str(m).strip() for m in vus if str(m).strip().casefold() not in attendus_norm})
            if en_trop:
                raison = i18n.t("regles.membre_inattendu", n=len(en_trop), noms=", ".join(en_trop))
                if any(membres_mod.ADRESSE_NON_SURE in m for m in en_trop):
                    raison += i18n.sep_liste() + i18n.t("regles.membre_adresse_non_sure")
                refus.append(_refus("membre_inattendu", raison, regle))

    if demande.get("chat_individuel") and type_cible in ("chat", "canal_groupe"):
        vus = demande.get("membres_vus")
        if vus is None:
            if type_cible == "chat":
                refus.append(_refus("membre_inattendu", i18n.t("regles.membre_non_relu"), "membres du chat"))
        else:
            if len(vus) > 2:
                refus.append(_refus("membre_inattendu", i18n.t("regles.chat_individuel_trop_membres", n=len(vus)),
                                    "membres du chat"))
            presents = {str(m).strip().casefold() for m in vus}
            manquants = sorted(str(m) for m in (demande.get("membres_attendus") or [])
                               if str(m).strip().casefold() not in presents)
            if manquants:
                refus.append(_refus("membre_inattendu",
                                    i18n.t("regles.membre_absent", noms=", ".join(manquants)),
                                    "canal_membre.attendu"))
    return refus


def controler_envoi(demande):
    """Liste de TOUS les refus applicables ; liste vide = envoi autorisé.

    demande : voir CONTRATS.md. Clés optionnelles ajoutées : proposition["reponse"] (reponse_titulaire.reponse),
    mandat["expire_le"] + demande["maintenant"] (mandat échu = inactif), verification (`[approval] verify` :
    `none` accepte un accord déclaré ; absente = seule une parole vérifiée compte).
    """
    mode = demande.get("mode") or {}
    envoi = mode.get("envoi", "proposition")
    prop = demande.get("proposition")
    parole = demande.get("parole")
    mandat = demande.get("mandat")
    verification = demande.get("verification")
    refus = []

    voie = envoi
    if envoi == "auto" and demande.get("auto_suspendu"):
        if proposition_validee(prop, parole, verification):
            voie = "proposition"       # Le titulaire a validé lui-même : l'interrupteur ne bloque que l'auto
        else:
            refus.append(_refus("auto_suspendu", i18n.t("regles.auto_suspendu"), "reglage auto_suspendu"))

    regle_mode = f"regle_mode {mode.get('regle_mode_id')}" if mode.get("regle_mode_id") else i18n.t("regles.matrice_defaut")
    if envoi == "jamais":
        refus.append(_refus("mode_jamais", i18n.t("regles.mode_jamais"), regle_mode))

    if voie == "proposition":
        if not prop:
            refus.append(_refus("proposition_absente", mode.get("sur_accord") or i18n.t("regles.proposition_absente"), regle_mode))
        else:
            if prop.get("etat") not in ("decidee", "validee") or prop.get("reponse") in ("refuse", "sans_suite"):
                detail = i18n.t("regles.proposition_deja_envoyee") if prop.get("etat") == "envoyee" else i18n.t("regles.proposition_non_validee_detail")
                refus.append(_refus("proposition_non_validee", i18n.t("regles.proposition_non_validee", detail=detail), "proposition"))
            if not parole_acceptee(parole, verification):
                refus.append(_refus("parole_non_verifiee", i18n.t("regles.parole_non_verifiee_pont"), "parole"))
    elif voie == "auto":
        actif = bool(mandat) and mandat.get("etat") == "actif"
        if actif and mandat.get("expire_le") and demande.get("maintenant") \
                and mandat["expire_le"] <= demande["maintenant"]:
            actif = False
        if not actif:
            refus.append(_refus("mandat_inactif", i18n.t("regles.mandat_inactif"), regle_mode))
        if not mandat or not mandat.get("parole_id"):
            refus.append(_refus("mandat_sans_parole", i18n.t("regles.mandat_sans_parole"), "mandat"))
        elif not mandat_parole_acceptee(mandat, verification):
            refus.append(_refus("mandat_parole_non_verifiee", i18n.t("regles.mandat_parole_non_verifiee"), "mandat"))
    elif envoi != "jamais":
        refus.append(_refus("mode_inconnu", i18n.t("regles.mode_inconnu", envoi=envoi), regle_mode))

    if prop and prop.get("etat") in ("ouverte", "abandonnee") \
            and not any(r["code"] == "proposition_non_validee" for r in refus):
        etat_txt = i18n.t("regles.proposition_abandonnee") if prop["etat"] == "abandonnee" else i18n.t("regles.proposition_ouverte")
        refus.append(_refus("proposition_non_validee", i18n.t("regles.proposition_non_decidee", etat=etat_txt), "proposition"))

    type_cible = demande.get("type_cible")
    if type_cible == "mail" and not demande.get("message_cible_mail_titulaire"):
        refus.append(_refus("mail_hors_titulaire", i18n.t("regles.mail_hors_titulaire"), "mail"))

    refus += _refus_membres(demande, type_cible)

    texte_norm = normaliser(demande.get("texte") or "")
    trouves = [t for t in (demande.get("termes_interdits") or []) if _contient_terme(texte_norm, t)]
    if trouves:
        refus.append(_refus("terme_interdit", i18n.t("regles.terme_interdit", termes=", ".join(trouves)),
                            "canal_garde terme_interdit"))

    if (demande.get("pieces_non_lues") or 0) > 0:
        refus.append(_refus("pieces_non_lues", i18n.t("regles.pieces_non_lues", n=demande["pieces_non_lues"]),
                            "piece.lue_le"))
    return refus


def controler_reaction(demande):
    """Liste de TOUS les refus applicables à une réaction Teams ; liste vide = réaction autorisée (pur).

    Mêmes garde-fous qu'un envoi, sans texte, sans marque, sans proposition : la « décision » est soit le mandat (auto),
    soit la parole du titulaire qui dit « réagis » (proposition). Clés : mode, auto_suspendu, parole (ligne `parole` ou None),
    mandat (+ `parole_statut`, `parole_source`), type_cible ('chat' | 'canal_groupe' | autre), chat_individuel, membres_vus,
    membres_attendus, maintenant, verification (`[approval] verify`, voir `parole_acceptee`), parole_refusee (un
    `--approval` donné que la porte a refusé : pas de second « parole absente »). `jamais` refuse toujours ;
    l'interrupteur coupe l'auto, sauf si le titulaire a dit lui-même de réagir (parole acceptée) : même règle que
    `controler_envoi`.
    """
    mode = demande.get("mode") or {}
    envoi = mode.get("envoi", "proposition")
    parole = demande.get("parole")
    mandat = demande.get("mandat")
    verification = demande.get("verification")
    parole_ok = parole_acceptee(parole, verification)
    regle_mode = f"regle_mode {mode.get('regle_mode_id')}" if mode.get("regle_mode_id") else i18n.t("regles.matrice_defaut")
    refus = []

    voie = envoi
    if envoi == "auto" and demande.get("auto_suspendu"):
        if parole_ok:
            voie = "proposition"
        else:
            refus.append(_refus("auto_suspendu", i18n.t("regles.auto_suspendu"), "reglage auto_suspendu"))
    if envoi == "jamais":
        refus.append(_refus("mode_jamais", i18n.t("regles.mode_jamais"), regle_mode))
    elif voie == "proposition":
        if not parole:
            if not demande.get("parole_refusee"):      # given but refused: the gate's refusal already says why
                refus.append(_refus("parole_absente", i18n.t("regles.parole_absente_reaction"), "parole"))
        elif not parole_ok:
            refus.append(_refus("parole_non_verifiee", i18n.t("regles.parole_non_verifiee"), "parole"))
    elif voie == "auto":
        actif = bool(mandat) and mandat.get("etat") == "actif"
        if actif and mandat.get("expire_le") and demande.get("maintenant") \
                and mandat["expire_le"] <= demande["maintenant"]:
            actif = False
        if not actif:
            refus.append(_refus("mandat_inactif", i18n.t("regles.mandat_inactif_reaction"), regle_mode))
        if not mandat or not mandat.get("parole_id"):
            refus.append(_refus("mandat_sans_parole", i18n.t("regles.mandat_sans_parole"), "mandat"))
        elif not mandat_parole_acceptee(mandat, verification):
            refus.append(_refus("mandat_parole_non_verifiee", i18n.t("regles.mandat_parole_non_verifiee"), "mandat"))
    else:
        refus.append(_refus("mode_inconnu", i18n.t("regles.mode_inconnu", envoi=envoi), regle_mode))

    type_cible = demande.get("type_cible")
    if type_cible not in ("chat", "canal_groupe"):
        refus.append(_refus("canal_non_gere", i18n.t("regles.canal_non_gere"), "connecteurs"))
    else:
        refus += _refus_membres(demande, type_cible)
    return refus


def controler_agenda(demande):
    """Liste de TOUS les refus applicables à une écriture d'agenda (lot N10) ; liste vide = autorisée (pur).

    Mêmes garde-fous qu'une réaction : sans texte, sans marque, sans proposition. La « décision » est soit le mandat (auto),
    soit la parole du titulaire qui dit de le faire (proposition) ; `jamais` refuse toujours ; l'interrupteur coupe l'auto, sauf
    si le titulaire l'a dit lui-même. Clés : mode, auto_suspendu, parole, mandat (+ `parole_statut`, `parole_source`),
    maintenant, verification (`[approval] verify`, voir `parole_acceptee`), parole_refusee (un `--approval` donné que la
    porte a refusé : son refus suffit, pas de second « parole absente »)."""
    mode = demande.get("mode") or {}
    envoi = mode.get("envoi", "proposition")
    parole = demande.get("parole")
    mandat = demande.get("mandat")
    verification = demande.get("verification")
    parole_ok = parole_acceptee(parole, verification)
    regle_mode = f"regle_mode {mode.get('regle_mode_id')}" if mode.get("regle_mode_id") else i18n.t("regles.agenda_defaut")
    refus = []
    voie = envoi
    if envoi == "auto" and demande.get("auto_suspendu"):
        if parole_ok:
            voie = "proposition"
        else:
            refus.append(_refus("auto_suspendu", i18n.t("regles.auto_suspendu"), "reglage auto_suspendu"))
    if envoi == "jamais":
        refus.append(_refus("mode_jamais", i18n.t("regles.mode_jamais_agenda"), regle_mode))
    elif voie == "proposition":
        if not parole:
            if not demande.get("parole_refusee"):      # given but refused: the gate's refusal already says why
                refus.append(_refus("parole_absente", i18n.t("regles.parole_absente_agenda"), "parole"))
        elif not parole_ok:
            refus.append(_refus("parole_non_verifiee", i18n.t("regles.parole_non_verifiee"), "parole"))
    elif voie == "auto":
        actif = bool(mandat) and mandat.get("etat") == "actif"
        if actif and mandat.get("expire_le") and demande.get("maintenant") \
                and mandat["expire_le"] <= demande["maintenant"]:
            actif = False
        if not actif:
            refus.append(_refus("mandat_inactif", i18n.t("regles.mandat_inactif_agenda"), regle_mode))
        if not mandat or not mandat.get("parole_id"):
            refus.append(_refus("mandat_sans_parole", i18n.t("regles.mandat_sans_parole"), "mandat"))
        elif not mandat_parole_acceptee(mandat, verification):
            refus.append(_refus("mandat_parole_non_verifiee", i18n.t("regles.mandat_parole_non_verifiee"), "mandat"))
    else:
        refus.append(_refus("mode_inconnu", i18n.t("regles.mode_inconnu", envoi=envoi), regle_mode))
    return refus


def marquer_texte(texte, marque, texte_marque=None):
    """Marque « 🤖 Assistant » en tête, une seule fois, si 'marquee' ; 'ninja' : texte inchangé."""
    if marque != "marquee":
        return texte
    m = texte_marque or MARQUE_PAR_DEFAUT
    if texte.lstrip().startswith(m):
        return texte
    return f"{m}\n{texte}"


def sans_marque_mail(mode):
    """Mode d'un MAIL (pur) : la marque est toujours `ninja`, quelle que soit la règle ou le mandat. Seule la
    marque change : le mode d'envoi (`proposition`, `jamais`, `auto`) reste celui de la matrice."""
    mode = dict(mode)
    if mode.get("marque") == "marquee":
        mode["explication"] = list(mode.get("explication") or []) + [i18n.t("regles.raison_marque_mail")]
    mode["marque"] = "ninja"
    mode["texte_marque"] = None
    return mode


def phrase_marque(marque, texte_marque=None, mail=False):
    """La marque calculée en une ligne claire, à lire avant d'envoyer."""
    if mail:
        return i18n.t("regles.phrase_marque_mail", raison=i18n.t("regles.raison_marque_mail"))
    if marque == "marquee":
        return i18n.t("regles.phrase_marque_marquee", marque=texte_marque or MARQUE_PAR_DEFAUT)
    return i18n.t("regles.phrase_marque_ninja")


# ======================================================================
# Parole (D11)
# ======================================================================

def verifier_parole(message_pont, fil_attendu, auteur_attendu):
    """Verify a message returned by the control-channel bridge: exists, in expected channel, by expected author.

    A message from another channel is treated as `introuvable`.
    """
    vide = {"statut": "introuvable", "auteur": None, "dite_le": None, "citation": None}
    if not message_pont:
        return vide
    canal_recu = message_pont.get("channel") if message_pont.get("channel") is not None else message_pont.get("thread_id")
    if canal_recu is not None:
        if str(canal_recu).strip() != str(fil_attendu).strip():
            return vide
    auteur = message_pont.get("author")
    handle = auteur.get("handle") if isinstance(auteur, dict) else (auteur if isinstance(auteur, str) else None)
    contenu = message_pont.get("text") or message_pont.get("content") or message_pont.get("body") or ""
    statut = "verifiee" if handle and str(handle).strip().casefold() == str(auteur_attendu).strip().casefold() \
        else "auteur_faux"
    return {"statut": statut, "auteur": handle, "dite_le": message_pont.get("created_at"),
            "citation": contenu[:300]}


_RE_REF = re.compile(r"\b(?:fil|thread|channel)\s*#?\s*(\d+)\s*[,;:]?\s*(?:msgs?|message)\s*#?\s*(\d+)", re.IGNORECASE)
_RE_REF_COURTE = re.compile(r"\s*(\d+)\s*/\s*(\d+)\s*")
_RE_REF_NOTES = re.compile(r"(?<!\w)notes\s*#?\s*(\d+)\b", re.IGNORECASE)


def analyser_reference_parole(texte):
    """« fil 10 msg 42 » (n'importe où dans le texte) ou « 10/42 » (texte entier) -> (fil, msg) | None.
    « notes 1792147841937 » (id Graph) ou « notes 42 » (id de la ligne `message`) -> ("notes", "<id>") : parole
    prise dans le chat de notes du titulaire."""
    if not texte:
        return None
    m = _RE_REF.search(texte) or _RE_REF_COURTE.fullmatch(texte)
    if m:
        return int(m.group(1)), int(m.group(2))
    n = _RE_REF_NOTES.search(texte)
    return ("notes", n.group(1)) if n else None


_RE_MARQUE = re.compile(r"\s*" + re.escape(MARQUE_PAR_DEFAUT.split()[0]) + r"\s*Assistant", re.IGNORECASE)


def auteur_message_notes(texte, envoye_par_application=False):
    """Qui parle dans le chat de notes du titulaire ? Graph signe TOUT du nom du titulaire : « assistant » si le texte
    commence (après espaces) par la marque « 🤖 Assistant », ou si l'application l'a elle-même envoyé (id Graph dans
    `envoi.ref_message`) ; sinon « titulaire »."""
    if envoye_par_application or _RE_MARQUE.match(texte or ""):
        return "assistant"
    return "titulaire"


def verifier_parole_notes(message, canal_type, envoye_par_application):
    """Parole du titulaire prise dans le chat de notes (pur). `message` : ligne `message` ou None. Rend
    {"statut": "verifiee"|"introuvable"|"auteur_faux", "raison": str|None, "citation", "dite_le"}.
    Verifiee : le message existe, son canal est de type `notes`, il est du titulaire (`de_titulaire=1`), ne commence pas par la
    marque et n'a pas été envoyé par l'application."""
    vide = {"citation": None, "dite_le": None}
    if not message:
        return dict(vide, statut="introuvable", raison=i18n.t("msg.regles.notes_no_such_message"))
    r = dict(vide, citation=(message.get("corps_texte") or "")[:300], dite_le=message.get("recu_le"))
    if canal_type != "notes":
        return dict(r, statut="auteur_faux", raison=i18n.t("msg.regles.notes_not_in_notes_chat"))
    if not message.get("de_titulaire"):
        return dict(r, statut="auteur_faux", raison=i18n.t("msg.regles.notes_not_from_owner"))
    if envoye_par_application or auteur_message_notes(message.get("corps_texte")) == "assistant":
        return dict(r, statut="auteur_faux", raison=i18n.t("msg.regles.notes_marked_or_sent_by_app"))
    return dict(r, statut="verifiee", raison=None)


# ======================================================================
# Réveils (§7.2, §14 Q6/Q7)
# ======================================================================

# --- calme d'une discussion (lot N18) ---
CALME_MIN = 2               # le réveil attend que le dernier message d'autrui ait au moins 2 min
REPORT_MAX_MIN = 4          # un report ne dure jamais plus de 4 min (la passe suivante du timer de 5 min libère)
EMETTEURS_REPONSE = ("titulaire", "assistant", "assistant_presume")     # une réponse coupe la rafale
STATUTS_ACTIFS = ("nouveau", "a_lire", "a_repondre")
PRIORITE_MOTIFS_REVEIL = ("titulaire", "canal_auto", "urgent", "message_entrant", "sujet_a_cadrer")


def _est_reponse(m):
    return m.get("emetteur") in EMETTEURS_REPONSE or (m.get("emetteur") is None and bool(m.get("de_titulaire")))


def rafale(messages, statuts=STATUTS_ACTIFS, auteur_personne_id=None):
    """Ids de la rafale d'une discussion, du plus ancien au plus récent (pur) : les messages d'autrui postérieurs à la
    dernière réponse du titulaire ou de l'agent (`emetteur` titulaire | assistant | assistant_presume).

    messages : les messages de la discussion (id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id), ordre quelconque.
    statuts : ne garde que ces statuts (None = tous) ; `auteur_personne_id` : ne garde que cet auteur (rafale d'une personne
    dans un groupe). Le départage des égalités de `recu_le` se fait par id."""
    ordre = sorted(messages, key=lambda m: (temps.analyser(m["recu_le"]), m["id"]))
    depuis = 0
    for i, m in enumerate(ordre):
        if _est_reponse(m):
            depuis = i + 1
    return [m["id"] for m in ordre[depuis:]
            if (statuts is None or m.get("statut") in statuts)
            and (auteur_personne_id is None or m.get("auteur_personne_id") == auteur_personne_id)]


def cible_proposition(message_id, messages, exact=False):
    """Message que vise `proposer` (pur) : le dernier message de la rafale de la MÊME personne dans la même discussion.

    Rend (cible_id, ids_precedents) ; `ids_precedents` = messages de la rafale avant la cible (cités dans la question au
    titulaire). Rien ne change (cible = message_id, précédents vides) avec `exact`, ou si le message est antérieur à la dernière
    réponse du titulaire / de l'agent, ou s'il est déjà le dernier. Tous statuts confondus : la rafale se juge sur la discussion."""
    cible_msg = next((m for m in messages if m["id"] == message_id), None)
    if exact or cible_msg is None or _est_reponse(cible_msg) or cible_msg.get("auteur_personne_id") is None:
        return message_id, []
    ids = rafale(messages, statuts=None, auteur_personne_id=cible_msg.get("auteur_personne_id"))
    if message_id not in ids:
        return message_id, []
    # un message d'un autre membre du groupe entre deux ne coupe pas la rafale de la personne : seule une réponse du titulaire
    # ou de l'agent la coupe
    return ids[-1], ids[:-1]


RAISON_RAFALE_ENVOI = "burst_of_send"
_RE_RAISON_PROPOSITION = re.compile(r"^(?:proposal|proposition)\s+#(\d+)\b", re.IGNORECASE)


def raison_rafale_envoi(envoi_id):
    """Coded `message_statut.raison` for burst messages closed by a successful send (pur)."""
    return "%s #%d" % (RAISON_RAFALE_ENVOI, int(envoi_id))


def proposition_id_de_raison(raison):
    """Proposal id referenced by a `message_statut.raison` (`proposal #N`, `proposition #N (rafale)`, ...), or None (pur)."""
    m = _RE_RAISON_PROPOSITION.match((raison or "").strip())
    return int(m.group(1)) if m else None


def _dernieres_propositions_par_message(statuts_proposes):
    """{message_id: (latest proposition_id, latest status timestamp)} from `message_statut` rows with `statut='propose'` (pur)."""
    lignes = list(statuts_proposes or ())
    if any(r.get("le") is not None or r.get("id") is not None for r in lignes):
        lignes = sorted(lignes, key=lambda r: (r.get("le") or "", r.get("id") or 0))
    dernier = {}
    for r in lignes:
        mid = r.get("message_id")
        pid = proposition_id_de_raison(r.get("raison"))
        if mid is not None and pid is not None:
            dernier[mid] = (pid, r.get("le"))
    return dernier


def messages_de_proposition(proposition_id, cible_id, statuts_proposes):
    """Ids of the `propose` messages that wait on this proposal (pur, visum#133): those whose latest `propose` status
    references it, and its own message `cible_id` when that status names no proposal. `statuts_proposes` : the
    `message_statut` rows `propose` of messages that are still `propose`."""
    dernier = _dernieres_propositions_par_message(statuts_proposes)
    ids = {mid for mid, (pid, _) in dernier.items() if pid == proposition_id}
    if cible_id not in dernier and any(r.get("message_id") == cible_id for r in statuts_proposes or ()):
        ids.add(cible_id)
    return sorted(ids)


def _propositions_par_id(propositions):
    """Normalize `propositions` (dict `{id: row}` or iterable of rows) into `{id: row}` (pur)."""
    if not propositions:
        return {}
    if isinstance(propositions, dict):
        return {int(k): v for k, v in propositions.items() if k is not None and v is not None}
    return {int(p["id"]): p for p in propositions if p and p.get("id") is not None}


def _proposition_creee_apres(prop, envoi_le):
    """True when `prop` has a `cree_le` strictly later than `envoi_le` (pur)."""
    if not prop or not envoi_le or not prop.get("cree_le"):
        return False
    return temps.analyser(prop["cree_le"]) > temps.analyser(envoi_le)


def _protege_par_proposition_posterieure(prop_msg, statut_le, props_par_id, envoi_le):
    """True when the message's latest `propose` status points to an `ouverte` or `decidee` proposal created after
    `envoi_le` (or re-proposed after `envoi_le`). Never closed by that earlier send (pur)."""
    if prop_msg is None or not envoi_le or not props_par_id:
        return False
    prop = props_par_id.get(prop_msg)
    if not prop or prop.get("etat") not in ("ouverte", "decidee"):
        return False
    envoi_dt = temps.analyser(envoi_le)
    if prop.get("cree_le") and temps.analyser(prop["cree_le"]) > envoi_dt:
        return True
    if statut_le and temps.analyser(statut_le) > envoi_dt:
        return True
    return False


def _envoi_effectif(envoi):
    """True when an `envoi` row represents a completed non-simulated message or mail send (pur)."""
    if not envoi or envoi.get("simule"):
        return False
    if (envoi.get("type") or "message") not in ("message", "mail"):
        return False
    http = envoi.get("http")
    if http is None and not envoi.get("ref_message"):
        return False
    if http is not None and http >= 300:
        return False
    return True


def messages_rafale_envoi(
    cible_id,
    messages_canal,
    proposition_ids=None,
    statuts_proposes=None,
    inclure_cible=False,
    *,
    propositions=None,
    envoi_le=None,
):
    """Ids of `propose` messages covered by a completed send targeting `cible_id`, ordered chronologically (pur).

    Selects messages in `messages_canal` whose current `statut` is `'propose'` (excluding `cible_id` unless
    `inclure_cible` is True) that belong to this send:
    1. Any `propose` message whose latest `propose` status entry references one of `proposition_ids` (`proposal #N` or
       `proposition #N`, with or without `(burst)` / `(rafale)`), even if later replies happened in the channel.
    2. Any `propose` message in the same author's burst immediately preceding `cible_id` (back to the last owner or
       assistant reply before `cible_id`) whose latest `propose` entry does not reference a different proposal.

    A message whose latest `propose` status references an `ouverte` or `decidee` proposal created after `envoi_le` is
    never closed by this send. Messages in any other status (`nouveau`, `a_lire`, `a_repondre`, `envoye`, `clos`,
    `ignore`) are never selected.
    """
    cibles_props = {int(p) for p in (proposition_ids or ()) if p is not None}
    dernier_prop = _dernieres_propositions_par_message(statuts_proposes)
    props_par_id = _propositions_par_id(propositions)
    ordre = sorted(messages_canal or (), key=lambda m: (temps.analyser(m["recu_le"]), m["id"]))

    burst_ids = set()
    idx = next((i for i, m in enumerate(ordre) if m.get("id") == cible_id), None)
    if idx is not None:
        cible = ordre[idx]
        auteur = cible.get("auteur_personne_id")
        if not _est_reponse(cible) and auteur is not None:
            for j in range(idx - 1, -1, -1):
                precedent = ordre[j]
                if _est_reponse(precedent):
                    break
                if precedent.get("auteur_personne_id") == auteur:
                    burst_ids.add(precedent["id"])

    sortie, vus = [], set()
    for m in ordre:
        mid = m.get("id")
        if mid is None or mid in vus or m.get("statut") != "propose":
            continue
        if mid == cible_id and not inclure_cible:
            continue
        info_prop = dernier_prop.get(mid)
        prop_msg = info_prop[0] if info_prop else None
        statut_le = info_prop[1] if info_prop else None
        if _protege_par_proposition_posterieure(prop_msg, statut_le, props_par_id, envoi_le):
            continue
        par_prop = bool(cibles_props and prop_msg in cibles_props)
        par_rafale = mid in burst_ids and (prop_msg is None or prop_msg in cibles_props)
        par_cible = (
            inclure_cible
            and mid == cible_id
            and (prop_msg is None or not cibles_props or prop_msg in cibles_props)
        )
        if par_prop or par_rafale or par_cible:
            vus.add(mid)
            sortie.append(mid)
    return sortie


def plan_rattrapage_rafales(envois, propositions, messages_par_canal, statuts_proposes):
    """Pure backfill plan for `propose` burst messages left open after a completed send.

    Only completed non-simulated `message`/`mail` sends (`_envoi_effectif`) close messages; proposals in state
    `ouverte`, `abandonnee`, or `decidee` with no completed send are never closed, and a message re-proposed under an
    `ouverte` or `decidee` proposal created after the send is never closed by that earlier send.
    Returns a sorted list of `{"message_id", "canal_id", "envoi_id", "proposition_id", "raison"}` (at most one entry
    per message id).
    """
    props_par_id = _propositions_par_id(propositions)
    props_par_message = {}
    for p in props_par_id.values():
        if p.get("message_id") is not None:
            props_par_message.setdefault(p["message_id"], []).append(p["id"])

    envois_valides = sorted(
        (e for e in (envois or ()) if _envoi_effectif(e)),
        key=lambda e: (e.get("le") or "", e.get("id") or 0),
        reverse=True,
    )
    dernier_prop = _dernieres_propositions_par_message(statuts_proposes)
    par_message = {}
    for e in envois_valides:
        pid = e.get("proposition_id")
        prop = props_par_id.get(pid) if pid is not None else None
        cible_id = e.get("message_id") or (prop and prop.get("message_id"))
        canal_id = e.get("canal_id") or (prop and prop.get("canal_id"))
        if cible_id is None or canal_id is None:
            continue
        envoi_le = e.get("le")
        prop_ids = []
        if pid is not None:
            prop_ids.append(pid)
        for autre_pid in props_par_message.get(cible_id, ()):
            if autre_pid not in prop_ids and not _proposition_creee_apres(props_par_id.get(autre_pid), envoi_le):
                prop_ids.append(autre_pid)
        msgs_canal = (messages_par_canal or {}).get(canal_id) or ()
        ids = messages_rafale_envoi(
            cible_id,
            msgs_canal,
            proposition_ids=prop_ids,
            statuts_proposes=statuts_proposes,
            inclure_cible=True,
            propositions=props_par_id,
            envoi_le=envoi_le,
        )
        for mid in ids:
            if mid not in par_message:
                info_prop = dernier_prop.get(mid)
                par_message[mid] = {
                    "message_id": mid,
                    "canal_id": canal_id,
                    "envoi_id": e["id"],
                    "proposition_id": (info_prop[0] if info_prop else None) or pid,
                    "raison": raison_rafale_envoi(e["id"]),
                }
    return sorted(par_message.values(), key=lambda x: (x["envoi_id"], x["message_id"]))


# --- couverture par une réponse du titulaire (visum#22, visum#132) ---
# Une réponse du titulaire ne clôt jamais rien : le message devient `to_confirm` (`noyau/triage`), l'agent lit la réponse
# et tranche. Rien n'est jugé d'après les mots : seulement qui a écrit, où et quand.
# Un envoi tracé (`emetteur = assistant`) n'est pas jugé ici : `burst_of_send` (#23) clôt déjà ce qu'il couvre.
RAISON_COUVERTURE = "covered_by_reply"          # closures written before visum#132, still read (never written again)
REPONSE_DIRECTE = "owner_reply"     # la réponse suit de près : le message ne réveille plus, il attend le point
COUVERTURE_DIRECTE_JOURS = 7        # chat 1-à-1 ou fil de mail : réponse moins de 7 jours après
COUVERTURE_GROUPE_MIN = 60          # chat de groupe ou canal d'équipe : moins d'une heure, personne d'autre entre deux
CANAUX_COUVERTURE_DIRECTE = ("chat_1a1", "conversation_mail")
CANAUX_COUVERTURE_GROUPE = ("chat_groupe", "canal_equipe")
_RE_RAISON_COUVERTURE = re.compile(r"^%s\s+#(\d+)\b" % RAISON_COUVERTURE)


def couvrant_de_raison(raison):
    """Id of the covering message named by a `covered_by_reply #<id>` reason, or None (pur)."""
    m = _RE_RAISON_COUVERTURE.match((raison or "").strip())
    return int(m.group(1)) if m else None


def _cle_ordre(m):
    return (temps.analyser(m["recu_le"]), m["id"])


def _emetteur_reponse(m):
    """`titulaire`, `assistant` or `assistant_presume` for a reply, None otherwise (`emetteur` NULL: `de_titulaire`)."""
    e = m.get("emetteur")
    if e is None:
        return "titulaire" if m.get("de_titulaire") else None
    return e if e in EMETTEURS_REPONSE else None


def couverture_par_reponse(message, reponse, canal_type, discussion=()):
    """Why `reponse` may cover `message` (pur), None when it does not. It never closes anything: the agent reads the reply
    and decides (visum#132). Stable codes: `owner_reply` (soon after), `late_reply` (7 days or more in a one-to-one chat
    or a mail thread, one hour or more in a group), `group_interleaved` (someone else wrote in between, in a group),
    `agent_without_send` (an agent message without a traced send; a traced one closes by `burst_of_send`).

    A status set after the reply by anyone but the code (`statut_par`, `statut_le`) is a decision: that reply no longer
    covers the message, a later one does.

    `message` / `reponse` / `discussion` rows : id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id.
    `discussion` : the conversation (any order), to find who wrote between the two in a group."""
    if _est_reponse(message) or message.get("statut") not in STATUTS_ACTIFS:
        return None
    if _cle_ordre(reponse) <= _cle_ordre(message):
        return None
    if canal_type not in CANAUX_COUVERTURE_DIRECTE + CANAUX_COUVERTURE_GROUPE:
        return None
    recu_reponse = temps.analyser(reponse["recu_le"])
    if (message.get("statut_par") not in (None, "code") and message.get("statut_le")
            and temps.analyser(message["statut_le"]) > recu_reponse):
        return None
    emetteur = _emetteur_reponse(reponse)
    if emetteur is None or emetteur == "assistant":
        return None
    if emetteur == "assistant_presume":
        return "agent_without_send"
    delai = recu_reponse - temps.analyser(message["recu_le"])
    if canal_type in CANAUX_COUVERTURE_DIRECTE:
        return "late_reply" if delai >= timedelta(days=COUVERTURE_DIRECTE_JOURS) else REPONSE_DIRECTE
    debut, fin = _cle_ordre(message), _cle_ordre(reponse)
    auteur = message.get("auteur_personne_id")
    for autre in discussion or ():
        if (debut < _cle_ordre(autre) < fin and not _est_reponse(autre)
                and (auteur is None or autre.get("auteur_personne_id") != auteur)):
            return "group_interleaved"
    return "late_reply" if delai >= timedelta(minutes=COUVERTURE_GROUPE_MIN) else REPONSE_DIRECTE


def couverture(message, discussion, canal_type):
    """The reply of `discussion` that may cover `message` (pur) -> `{"cause", "couvrant"}` or None: the first
    `owner_reply`, else the first reply of any other cause."""
    ordre = sorted(discussion or (), key=_cle_ordre)
    premiere = None
    for r in ordre:
        if _emetteur_reponse(r) is None:
            continue
        cause = couverture_par_reponse(message, r, canal_type, ordre)
        if cause == REPONSE_DIRECTE:
            return {"cause": cause, "couvrant": r["id"]}
        if cause and premiere is None:
            premiere = {"cause": cause, "couvrant": r["id"]}
    return premiere


def doit_reporter(dernier_recu_le, reporte_le, maintenant, calme_min=CALME_MIN, report_max_min=REPORT_MAX_MIN):
    """Le réveil de cette discussion attend-il encore ? (pur)

    Libéré dès que le dernier message d'autrui a au moins `calme_min` minutes. Sinon reporté : la première fois
    (`reporte_le` None), puis tant que le report n'a pas `report_max_min` minutes (au-delà, le réveil part même si la
    discussion bouge : jamais un second report). Un report n'est donc ni prolongé ni renouvelé par un nouveau message."""
    now = temps.analyser(maintenant)
    if (now - temps.analyser(dernier_recu_le)).total_seconds() >= calme_min * 60:
        return False
    if reporte_le is not None and (now - temps.analyser(reporte_le)).total_seconds() >= report_max_min * 60:
        return False
    return True


# --- mode réactif d'une discussion ---
REACTIF_MIN_DEFAUT = 30      # minutes, par défaut
REACTIF_MIN_MAX = 120        # 2 h au plus : au-delà, c'est un réglage durable, pas un calage express


def est_reactif(reactif_jusqu_a, maintenant):
    """Cette discussion est-elle en mode réactif à cet instant ? (pur) `reactif_jusqu_a` (UTC ISO) strictement dans le
    futur. Retiré (NULL) ou échéance atteinte : la discussion retrouve le comportement normal, sans rien écrire."""
    return bool(reactif_jusqu_a) and temps.analyser(reactif_jusqu_a) > temps.analyser(maintenant)


def fin_mode_reactif(actuel, maintenant, minutes=REACTIF_MIN_DEFAUT):
    """Nouvelle valeur de `canal.reactif_jusqu_a` (pur). `minutes` None : retrait (rend None). Sinon de 1 à REACTIF_MIN_MAX
    (ValueError hors bornes) : la fenêtre dure `minutes` depuis `maintenant` ; elle PROLONGE une fenêtre encore active sans
    jamais la raccourcir (la fin la plus tardive l'emporte) et remplace une fenêtre échue."""
    if minutes is None:
        return None
    if not isinstance(minutes, int) or not 1 <= minutes <= REACTIF_MIN_MAX:
        raise ValueError(i18n.t("msg.regles.reactive_minutes_range", max=REACTIF_MIN_MAX, defaut=REACTIF_MIN_DEFAUT))
    nouvelle = temps.analyser(maintenant) + timedelta(minutes=minutes)
    if est_reactif(actuel, maintenant) and temps.analyser(actuel) > nouvelle:
        return actuel
    return temps.vers_utc_iso(nouvelle)


# --- rythme de réveil d'un groupe, posé par l'agent (visum#174) ---
RYTHME_MIN, RYTHME_MAX = 5, 240     # minutes entre deux réveils
RYTHME_JOURS = 7                    # un rythme finit toujours, au plus tard dans 7 jours


def minutes_rythme(texte):
    """« 2h », « 90m », « 1h30 », « 45min » -> minutes (pur). ValueError si illisible ou hors bornes."""
    m = re.fullmatch(r"(?:(\d{1,2})h(\d{2})?)|(?:(\d{1,3})\s*m(?:in)?)", str(texte or "").strip().lower().replace(" ", ""))
    minutes = (int(m[3]) if m[3] else int(m[1]) * 60 + int(m[2] or 0)) if m else 0
    if not RYTHME_MIN <= minutes <= RYTHME_MAX:
        raise ValueError(i18n.t("msg.regles.pace_every", min=RYTHME_MIN, max=RYTHME_MAX // 60))
    return minutes


def fin_rythme(texte, maintenant):
    """Fin d'un rythme, UTC ISO (pur) : sans texte, la fin de la journée locale ; une date seule, la fin de ce jour ; une
    heure seule (20:00, 20h), la prochaine à venir ; sinon l'instant donné. ValueError si illisible, passée ou à plus de RYTHME_JOURS jours (la fin du dernier jour est ramenée à
    cette limite)."""
    now = temps.analyser(maintenant)
    limite = now + timedelta(days=RYTHME_JOURS)
    texte = str(texte or temps.jour_local(maintenant)).strip()
    heure = re.fullmatch(r"(\d{1,2})(?::(\d{2})|h(\d{2})?)", texte.lower())
    try:
        if heure:       # une heure seule : la prochaine à venir
            jour = temps.vers_local(now).replace(tzinfo=None, hour=int(heure[1]), minute=int(heure[2] or heure[3] or 0),
                                                 second=0, microsecond=0)
            fin = temps.analyser(temps.localiser(jour))
            if fin <= now:
                fin = temps.analyser(temps.localiser(jour + timedelta(days=1)))
            return temps.vers_utc_iso(fin)
        fin = temps.analyser(temps.saisie_vers_utc_iso(texte))
        if re.fullmatch(r"\d{4}-?\d{2}-?\d{2}", texte):        # une date : jusqu'au minuit qui la termine
            debut = fin
            fin = temps.analyser(temps.localiser(temps.vers_local(debut).replace(tzinfo=None) + timedelta(days=1)))
            fin = min(fin, limite) if debut <= limite else fin
    except ValueError:
        raise ValueError(i18n.t("msg.regles.pace_until", jours=RYTHME_JOURS)) from None
    if not now < fin <= limite:
        raise ValueError(i18n.t("msg.regles.pace_until", jours=RYTHME_JOURS))
    return temps.vers_utc_iso(fin)


def echappe_au_rythme(m):
    """Ce message réveille-t-il quel que soit le rythme de sa discussion (pur) ? Hors d'un groupe (message direct, mail,
    agenda), urgent, nommant le titulaire, ou quand on ne sait pas s'il le nomme."""
    return m.get("canal_type") not in CANAUX_COUVERTURE_GROUPE or m.get("urgence") == "immediate" \
        or m.get("mentionne_titulaire") is not False


def rythme_retient(rythme, maintenant):
    """Le rythme d'une discussion retient-il encore (pur) ? `rythme` : {"minutes", "dernier_reveil"} ou None. Sans réveil
    précédent, jamais ; sinon jusqu'à `minutes` après lui."""
    if not rythme or not rythme.get("dernier_reveil"):
        return False
    ecoule = temps.analyser(maintenant) - temps.analyser(rythme["dernier_reveil"])
    return ecoule.total_seconds() < rythme["minutes"] * 60


def couverture_reveil(couvert, sujets_a_qualifier, reveille):
    """(couvert, sujets à qualifier) retenus pour le réveil `canal_auto` d'un message (pur, visum#432) : un mandat
    automatique ne réveille pas un message dont le niveau de suivi ne réveille pas (`mute`, `watch`, `checkpoint` sauf
    mention du titulaire, voir `suivi.reveille`). Rien à retenir alors : ni couverture, ni sujet à qualifier."""
    return (couvert, sujets_a_qualifier) if reveille else (False, [])


def motif_message(m):
    """Motif de réveil d'un message d'autrui (hors chat de notes), ou None (pur) : canal_auto > urgent > message_entrant >
    sujet_a_cadrer."""
    if m.get("couvert_par_mandat_auto"):
        return "canal_auto"
    if m.get("urgence") == "immediate":
        return "urgent"
    if m.get("message_entrant"):
        return "message_entrant"
    if m.get("sujet_a_cadrer"):
        return "sujet_a_cadrer"
    return None


def planifier_reveils(etat):
    """Réveils à émettre pour cette passe : [{"motif","message_ids","fusionner_dans","detail"}] (voir `planifier`)."""
    return planifier(etat)["reveils"]


def planifier(etat):
    """Plan d'une passe : {"reveils": [...], "reportes": [...]}.

    reveils : [{"motif","message_ids","fusionner_dans","detail"}], un seul élément par motif. Un message n'a qu'un motif
    (titulaire > canal_auto > urgent > message_entrant > sujet_a_cadrer).
    `message_entrant` (lot N12) : drapeau `message_entrant` posé à la collecte (voir `message_entrant_concerne`) ; un seul réveil
    par passe, fusionné comme les autres ; hors créneau, il n'émet rien (le prochain point liste ces messages).
    `titulaire` : message du titulaire dans le chat de notes (`notes_titulaire`), réveil immédiat (jamais reporté), jamais « à cadrer » ni
    soumis à l'urgence. Son item fusionne dans `etat["reveil_titulaire_ouvert"]` (réveil
    `titulaire` non pris en compte), pas dans un réveil d'un autre motif.
    Hors créneau : seulement `titulaire`, et l'urgent dont l'espace est ouvert (visum#143) : clé optionnelle
    etat["canaux_ouverts"], les canaux de ces espaces. Un urgent d'un espace fermé est reporté jusqu'à son ouverture.
    Si un réveil est ouvert (émis, non pris en compte), tout le reste lui est fusionné (fusionner_dans = son id). Point : seulement si quelque chose attend (comptes rendus compris).
    Santé : une fois par jour local, sauf un avertissement répété (`sante["avertissements_repetes"]`, visum#127) : la
    collecte ne le transmet qu'une fois par série. Clé optionnelle etat["points_emis"] : points déjà émis aujourd'hui.
    Pas de motif `relance` seul : les relances dues passent par le point.

    CALME (lot N18), actif quand `etat["calme_min"]` est posé (sinon comportement inchangé) : les messages
    candidats d'une discussion (`messages_nouveaux` + `messages_reportes`, ceux d'une passe précédente encore en attente, avec
    `reporte_le`) forment UN groupe. Tant que le dernier message d'autrui de la discussion a moins de `calme_min` minutes
    (`doit_reporter`), le groupe est REPORTÉ (rien n'est émis, `reportes` le liste) ; sinon il est émis, avec le motif le plus
    prioritaire du groupe (urgence comprise : regroupée et reportée de la même façon), et lie TOUTE la rafale de la
    discussion (`etat["rafales"]` : {canal_id: [{"id","recu_le","vu"}, …]}, messages d'autrui encore actifs depuis la dernière
    réponse), pas seulement les candidats de la passe, sauf ceux déjà vus (`vu` : dans un réveil pris en compte), que le
    `detail` ne fait que compter (visum#175). Un groupe déjà reporté (`reporte_le`) n'est jamais reporté plus de
    `report_max_min` minutes.

    ÉCHANGE DU TITULAIRE (visum#416) : un candidat marqué `deja_repondu` (auquel le titulaire a répondu de près : il ne
    réveille plus en `message_entrant`, il attendait le point) OU un message du titulaire (`de_titulaire`, hors chat de
    notes) forme, par discussion, un groupe d'échange : même attente du calme (`doit_reporter`, libéré par le mode
    réactif, sans rythme). Un message d'autrui déjà répondu n'y entre que s'il réveillait de lui-même (`motif_message`) :
    une discussion muette ou observée reste silencieuse. Le groupe sort en `message_entrant` (le CHECK de
    `reveil.motif` est immuable, pas de motif neuf) — un seul élément par passe, réuni à un `message_entrant` normal ;
    son `detail` dit que seuls les messages du titulaire sont des demandes. Hors créneau, il n'émet rien.

    MODE RÉACTIF, clé optionnelle etat["reactifs"] : {canal_id: canal.reactif_jusqu_a}. Une discussion dont la
    fenêtre est ouverte (`est_reactif`) n'attend pas : son groupe est émis à cette passe, qu'il soit neuf ou déjà reporté,
    avec le motif le plus prioritaire et toute sa rafale ; son `detail` le dit (« mode réactif ») — le réveil peut arriver en
    plein milieu d'une rafale. Les autres discussions, le chat de notes, hors créneau et la fusion dans un réveil ouvert ne
    changent pas ; échéance atteinte, retour au calme sans rien écrire.

    RYTHME (visum#174), clé optionnelle etat["rythmes"] : {canal_id: {"minutes", "dernier_reveil"}}, les groupes où l'agent a
    limité ses réveils. Tant que `rythme_retient`, leurs messages sont REPORTÉS comme pour le calme (donc gardés en base et
    relus à chaque passe), sauf si l'un d'eux y échappe (`echappe_au_rythme`) : tout le groupe part alors. Le mode réactif
    l'emporte sur le rythme."""
    maintenant = etat["maintenant"]
    ouvert = etat.get("reveil_ouvert")
    fusion = ouvert.get("id") if ouvert else None
    titulaire_ouvert = etat.get("reveil_titulaire_ouvert")
    calme_min = etat.get("calme_min")
    report_max = etat.get("report_max_min") or REPORT_MAX_MIN
    reactifs = etat.get("reactifs") or {}
    rythmes = etat.get("rythmes") or {}

    par_motif = {"titulaire": [], "canal_auto": [], "urgent": [], "message_entrant": [], "sujet_a_cadrer": []}
    echanges = {}         # canal_id -> [m] (visum#416 : messages du titulaire et réponses déjà données)
    fermes = {}         # canal_id -> urgents dont l'espace est fermé : ils attendent son ouverture
    groupes = {}        # canal_id -> [(message, motif)] (calme actif)
    sans_calme = {}     # motif -> discussions émises sans attendre le calme (mode réactif)
    deja_vus = {}       # motif -> messages encore ouverts de ces discussions, déjà dans un réveil pris en compte
    for m in list(etat.get("messages_nouveaux") or []) + list(etat.get("messages_reportes") or []):
        if m.get("notes_titulaire"):
            par_motif["titulaire"].append(m)
            continue
        if etat.get("hors_creneau"):
            if m.get("deja_repondu") or m.get("de_titulaire"):
                continue                     # visum#416 : l'échange du titulaire attend la fenêtre
            ouverts = etat.get("canaux_ouverts")
            if ouverts is None or m.get("urgence") != "immediate":
                continue
            if m.get("canal_id") not in ouverts:
                fermes.setdefault(m.get("canal_id"), []).append(m)
                continue
        if m.get("deja_repondu") or m.get("de_titulaire"):
            # visum#416 : un message d'autrui déjà répondu ne réveille que s'il réveillait de lui-même (un motif de
            # réveil) : une discussion muette ou observée, ou un expéditeur retenu, reste silencieux, réponse comprise.
            if m.get("deja_repondu") and motif_message(m) is None:
                continue
            echanges.setdefault(m.get("canal_id"), []).append(m)
            continue
        motif = motif_message(m)
        if motif is not None:
            if calme_min or m.get("canal_id") in rythmes:
                groupes.setdefault(m.get("canal_id"), []).append((m, motif))
            else:
                par_motif[motif].append(m)

    reportes = [{"canal_id": cid, "message_ids": [m["id"] for m in ms], "messages": ms,
                 "reporte_le": min([m["reporte_le"] for m in ms if m.get("reporte_le")] or [maintenant], key=temps.analyser),
                 "dernier_recu_le": max((m["recu_le"] for m in ms), key=temps.analyser)} for cid, ms in fermes.items()]
    liberes = set()      # discussions que le mode réactif a libérées sans attendre le calme
    for cid, membres in groupes.items():
        rafale_cid = (etat.get("rafales") or {}).get(cid) or []
        recus = [r["recu_le"] for r in rafale_cid] + [m["recu_le"] for m, _ in membres]
        dernier = max(recus, key=temps.analyser)
        anciens = [m["reporte_le"] for m, _ in membres if m.get("reporte_le")]
        premier_report = min(anciens, key=temps.analyser) if anciens else None
        attendre = doit_reporter(dernier, premier_report, maintenant, calme_min or 0, report_max) or (
            rythme_retient(rythmes.get(cid), maintenant) and not any(echappe_au_rythme(m) for m, _ in membres))
        if attendre and est_reactif(reactifs.get(cid), maintenant):
            attendre = False
            liberes.add(cid)
        if attendre:
            reportes.append({"canal_id": cid, "message_ids": [m["id"] for m, _ in membres],
                             "reporte_le": premier_report or maintenant, "dernier_recu_le": dernier,
                             "messages": [m for m, _ in membres]})
            continue
        motif = min((mo for _, mo in membres), key=PRIORITE_MOTIFS_REVEIL.index)
        sans_calme[motif] = sans_calme.get(motif, 0) + (1 if cid in liberes else 0)
        candidats = {m["id"] for m, _ in membres}
        vus = {r["id"] for r in rafale_cid if r.get("vu")} - candidats
        deja_vus[motif] = deja_vus.get(motif, 0) + len(vus)
        ids = []
        for i in [r["id"] for r in rafale_cid if r["id"] not in vus] + [m["id"] for m, _ in membres]:
            if i not in ids:
                ids.append(i)
        a_qualifier = sorted({x for m, _ in membres for x in (m.get("sujets_a_qualifier") or [])})
        par_motif[motif] += [{"id": i, "canal_id": cid, "sujets_a_qualifier": a_qualifier} for i in ids]

    # visum#416 : les groupes d'échange du titulaire attendent le calme de leur discussion comme les autres,
    # mais sans rythme ; le mode réactif les libère aussi.
    echanges_emis = []
    for cid, membres in echanges.items():
        rafale_cid = (etat.get("rafales") or {}).get(cid) or []
        recus = [r["recu_le"] for r in rafale_cid] + [m["recu_le"] for m in membres]
        dernier = max(recus, key=temps.analyser)
        anciens = [m["reporte_le"] for m in membres if m.get("reporte_le")]
        premier_report = min(anciens, key=temps.analyser) if anciens else None
        attendre = doit_reporter(dernier, premier_report, maintenant, calme_min or 0, report_max)
        if attendre and est_reactif(reactifs.get(cid), maintenant):
            attendre = False
        if attendre:
            reportes.append({"canal_id": cid, "message_ids": [m["id"] for m in membres],
                             "reporte_le": premier_report or maintenant, "dernier_recu_le": dernier,
                             "messages": membres})
            continue
        echanges_emis.append((cid, membres))

    sortie = []
    libelles = {"titulaire": "msg.regles.wakeup_owner_notes", "canal_auto": "msg.regles.wakeup_auto_channel",
                "urgent": "msg.regles.wakeup_urgent", "message_entrant": "msg.regles.wakeup_incoming",
                "sujet_a_cadrer": "msg.regles.wakeup_topic_to_frame"}
    for motif, msgs in par_motif.items():
        if not msgs:
            continue
        canaux = len({m.get("canal_id") for m in msgs})
        cible = (titulaire_ouvert.get("id") if titulaire_ouvert else None) if motif == "titulaire" else fusion
        detail = i18n.t("msg.regles.wakeup_detail", n=len(msgs), libelle=i18n.t(libelles[motif]), canaux=canaux)
        a_qualifier = sorted({x for m in msgs for x in (m.get("sujets_a_qualifier") or [])})
        if motif == "canal_auto" and a_qualifier:      # mandat par sujet, sujet pas encore qualifié
            detail += i18n.t("msg.regles.wakeup_topic_to_qualify", sujets=", ".join("#%s" % x for x in a_qualifier))
        if sans_calme.get(motif):                      # la rafale peut continuer
            detail += i18n.t("msg.regles.wakeup_reactive", n=sans_calme[motif])
        if deja_vus.get(motif):
            detail += i18n.t("msg.regles.wakeup_already_seen", n=deja_vus[motif])
        sortie.append({"motif": motif, "message_ids": [m["id"] for m in msgs], "fusionner_dans": cible,
                       "detail": detail})

    # visum#416 : l'échange du titulaire sort en `message_entrant` — le CHECK de `reveil.motif` est immuable, pas de
    # motif neuf. Un seul élément par motif : ses messages et son texte se réunissent à un `message_entrant` normal de
    # la passe. Son texte dit que seuls les messages du titulaire sont des demandes, et compte les messages déjà
    # répondus par le titulaire. Conséquence voulue : `wakeup incoming` coupé coupe aussi l'échange.
    if echanges_emis:
        liens = sorted((m for _, membres in echanges_emis for m in membres),
                       key=lambda m: (temps.analyser(m["recu_le"]), m["id"]))
        repondus = sum(1 for m in liens if m.get("deja_repondu"))
        detail = i18n.t("msg.regles.wakeup_echange", n=len(liens), canaux=len(echanges_emis))
        if repondus:
            detail += i18n.t("msg.regles.wakeup_echange_answered", n=repondus)
        entrant = next((s for s in sortie if s["motif"] == "message_entrant"), None)
        if entrant is not None:
            entrant["message_ids"] += [m["id"] for m in liens]
            entrant["detail"] += " ; " + detail
        else:
            sortie.append({"motif": "message_entrant", "message_ids": [m["id"] for m in liens],
                           "fusionner_dans": fusion, "detail": detail})

    # visum#30 : hors créneau, pas de point de reprise, sauf `point_hors_creneau` : la collecte le pose quand la passe
    # est hors du créneau global mais dans la fenêtre de l'espace de son compte (un point personnel à 19:00 un dimanche).
    if etat.get("hors_creneau") and not etat.get("point_hors_creneau"):
        return {"reveils": sortie, "reportes": reportes}

    point = etat.get("point_du_jour")
    if point and point not in (etat.get("points_emis") or []):
        att = etat.get("en_attente_pour_point") or {}
        cles = ("non_urgents", "relances_dues", "suites", "dossiers_dus", "mandats_proposes", "comptes_rendus")
        total = sum(int(att.get(k) or 0) for k in cles)
        if total > 0:
            parts = ", ".join(f"{k}={att[k]}" for k in cles if att.get(k))
            sortie.append({"motif": "point", "message_ids": [], "fusionner_dans": fusion,
                           "detail": i18n.t("msg.regles.wakeup_checkpoint", point=point, parts=parts)})

    if etat.get("hors_creneau"):
        return {"reveils": sortie, "reportes": reportes}

    sante = etat.get("sante") or {}
    pannes = []
    if (sante.get("collecte_echecs_consecutifs") or 0) >= 3:
        pannes.append(i18n.t("msg.regles.health_collect_failures", n=sante["collecte_echecs_consecutifs"]))
    if sante.get("jeton_valide") is False:
        pannes.append(i18n.t("msg.regles.health_invalid_token"))
    if sante.get("signe_refuse"):
        pannes.append(i18n.t("msg.regles.health_bridge_signal_refused"))
    if sante.get("chats_illisibles"):      # un chat (ex. le chat de notes) illisible plusieurs passes de suite
        pannes.append(i18n.t("msg.regles.health_chats_unreadable", chats=", ".join(sante["chats_illisibles"])))
    derniere = sante.get("derniere_alerte_sante")
    if derniere and temps.jour_local(derniere) == temps.jour_local(maintenant):
        pannes = []
    pannes += [i18n.t("msg.regles.health_repeated_warning", n=a["n"], texte=a["texte"])
               for a in sante.get("avertissements_repetes") or []]
    if pannes:
        sortie.append({"motif": "sante", "message_ids": [], "fusionner_dans": fusion, "detail": ", ".join(pannes)})
    return {"reveils": sortie, "reportes": reportes}


# visum#127: technical mailboxes only (no-reply, mail system), never an ordinary word a person or a company may bear.
_RE_AUTOMATE = re.compile(r"(no[-_.]?reply|do[-_.]?not[-_.]?reply|mailer-daemon|postmaster|microsoftexchange[0-9a-f]{32}@"
                          r"|\bnews@)", re.I)
JOURS_PARTICIPATION = 120


# Answers to a meeting invitation (visum#88). The subject prefixes Outlook writes, English and French, recognise an
# answer collected before `message.meeting_response` existed; a space or a no-break space may precede the colon.
PREFIXES_REPONSE_REUNION = {
    "accepted": ("accepted", "accepté"),  # fr-data
    "declined": ("declined", "refusé"),  # fr-data
    "tentative": ("tentative", "tentatively accepted", "provisoire", "accepté provisoirement"),  # fr-data
}
REPONSES_REUNION = ("accepted", "declined", "tentative", "unknown")
_RE_PREFIXE_REUNION = re.compile(r"^\s*([^:\uff1a]{1,40}?)[\s\u00a0\u202f]*[:\uff1a]")


def reponse_reunion_objet(objet):
    """Kind of meeting answer read from a subject prefix (`accepted` | `declined` | `tentative`), or None (pure)."""
    m = _RE_PREFIXE_REUNION.match(objet or "")
    if not m:
        return None
    prefixe = m.group(1).strip().lower()
    return next((k for k, v in PREFIXES_REPONSE_REUNION.items() if prefixe in v), None)


def reponse_reunion_nue(message):
    """A meeting answer without a comment (pure, visum#88): a mail marked `meeting_response` at collection, or, when
    the mark is absent (collected before it existed), a mail whose subject starts with an answer prefix; and in both
    cases an empty body. A bare answer writes nothing: it never needs the owner, whatever urgency rule matches its
    sender. An answer with a comment is an ordinary message."""
    if (message.get("corps_texte") or "").strip():
        return False
    if message.get("meeting_response") in REPONSES_REUNION:
        return True
    return message.get("canal_type") == "conversation_mail" and reponse_reunion_objet(message.get("objet")) is not None


def est_automate(nom, mail):
    """Adresse ou nom d'un automate reconnu à un signal technique (noreply, mailer-daemon, postmaster...) (pur)."""
    return bool(_RE_AUTOMATE.search(" ".join(x for x in (nom, mail) if x)))


def message_entrant_concerne(message, canal, contexte):
    """Ce message d'autrui doit-il réveiller l'assistant (motif `message_entrant`, lot N12, décision n° 11) ? (pur)

    message : emetteur, auteur_nom, auteur_mail, auteur_nature ('humain'|'machine'), destinataires [{mail, role}],
      classification (`inferenceClassification` d'un mail : 'focused'|'other'|None).
    canal : type. contexte : adresses_titulaire (ensemble de minuscules), groupe_suivi (`suivi.reveille` : le niveau du
      message réveille, ou le titulaire est mentionné dans un groupe sans règle ou sous une règle `checkpoint`).
    Périmètre : emetteur 'autrui' seulement ; (a) chat 1-à-1 ; (b) mail où le titulaire est destinataire direct `to` (ni copie, ni
    liste de diffusion), hors automate reconnu, hors auteur de nature machine, hors classification 'other' ; (c) groupe suivi
    (visum#134 : la règle posée, sinon la participation ou une mention). Auteur de nature `machine` : jamais. Le chat de notes garde son motif `titulaire`."""
    if message.get("emetteur") != "autrui" or message.get("auteur_nature") == "machine":
        return False
    type_ = canal.get("type")
    if type_ == "chat_1a1":
        return not est_automate(message.get("auteur_nom"), message.get("auteur_mail"))
    if type_ in ("chat_groupe", "canal_equipe"):
        if est_automate(message.get("auteur_nom"), message.get("auteur_mail")):
            return False
        return bool(contexte.get("groupe_suivi"))
    if type_ == "conversation_mail":
        if est_automate(message.get("auteur_nom"), message.get("auteur_mail")):
            return False
        if message.get("classification") == "other":
            return False
        moi = {a.lower() for a in contexte.get("adresses_titulaire") or ()}
        return any(d.get("role") == "to" and (d.get("mail") or "").lower() in moi
                   for d in message.get("destinataires") or [])
    return False


def ligne_signe(numero, motif):
    """Signe le pont de contrôle : « réveil N : motif », 200 caractères au plus, rien d'autre."""
    return i18n.t("msg.regles.wakeup_signal", numero=numero, motif=motif)[:200]


# ======================================================================
# Relances
# ======================================================================

_STATUTS_SANS_RELANCE = ("clos", "ignore", "envoye")


def echeance_relance(message, dossier, maintenant, delai_jours=2):
    """Échéance de relance (UTC ISO) d'un message en attente, ou None.

    None si le dossier est « ne jamais relancer » (ou clos/abandonné), ou le message déjà traité.
    Une échéance posée à la main (message["echeance_relance"]) prime ; sinon réception + delai_jours
    jours ouvrés (heure locale, défaut 2). `maintenant` sert de base si la réception manque.
    """
    if dossier and dossier.get("ne_jamais_relancer"):
        return None
    if dossier and dossier.get("etat") in ("clos", "abandonne"):
        return None
    if message.get("statut") in _STATUTS_SANS_RELANCE:
        return None
    if message.get("echeance_relance"):
        return message["echeance_relance"]
    return temps.ajouter_jours_ouvres(message.get("recu_le") or maintenant, delai_jours)


def relances_dues(messages, maintenant):
    """Messages dont l'échéance de relance est passée, triés par échéance. Clé optionnelle
    message["ne_jamais_relancer"] (jointe depuis le dossier) : exclu."""
    dues = []
    for m in messages:
        if m.get("ne_jamais_relancer") or m.get("statut") in _STATUTS_SANS_RELANCE:
            continue
        e = m.get("echeance_relance")
        if e and temps.analyser(e) <= temps.analyser(maintenant):
            dues.append(m)
    return sorted(dues, key=lambda m: temps.analyser(m["echeance_relance"]))


# ======================================================================
# Registre
# ======================================================================

def calculer_verdict(jugement_auto, reponse):
    """juste | a_tort_prudent | a_tort_audacieux | a_constater, d'après le jugement « auto oui/non » et la réponse du titulaire."""
    j = {"oui": "oui", "non": "non", True: "oui", False: "non"}.get(
        jugement_auto.casefold() if isinstance(jugement_auto, str) else jugement_auto)
    if reponse == "sans_suite" or j is None or reponse not in ("valide_tel_quel", "corrige", "refuse"):
        return "a_constater"
    if reponse == "valide_tel_quel":
        return "juste" if j == "oui" else "a_tort_prudent"
    return "a_tort_audacieux" if j == "oui" else "juste"


def mode_conversation(canal, derniers_messages, maintenant):
    """Un chat est « chaud » 15 min après son dernier message quand un échange est en cours.

    Échange en cours : un message du titulaire dans la fenêtre (une réponse est attendue), ou un message
    d'autrui dans un chat couvert par un mandat auto (canal["couvert_par_mandat_auto"]). Seulement
    pour les chats (chat_1a1, chat_groupe). Rend {"chaud":bool,"jusqu_a":iso|None}.
    """
    froid = {"chaud": False, "jusqu_a": None}
    if canal.get("type") not in ("chat_1a1", "chat_groupe"):
        return froid
    now = temps.analyser(maintenant)
    fenetre = []
    for m in derniers_messages or []:
        t = temps.analyser(m["recu_le"])
        if t <= now and (now - t).total_seconds() < DUREE_CHAUD_MIN * 60:
            fenetre.append((t, m))
    if not fenetre:
        return froid
    titulaire = any(m.get("de_titulaire") for _, m in fenetre)
    autrui = any(not m.get("de_titulaire") for _, m in fenetre)
    if not (titulaire or (autrui and canal.get("couvert_par_mandat_auto"))):
        return froid
    dernier = max(t for t, _ in fenetre)
    return {"chaud": True, "jusqu_a": temps.vers_utc_iso(dernier + timedelta(minutes=DUREE_CHAUD_MIN))}


def chaud_apres_envoi(canal, maintenant, duree_min=DUREE_CHAUD_MIN):
    """Compute `canal.chaud_jusqu_a` after a successful send (pure).

    Only chat channels (`chat_1a1`, `chat_groupe`) become hot, for `duree_min` minutes from
    `maintenant`. Never shortens an existing `chaud_jusqu_a` window that ends later. Mail,
    team channels, notes, and non-positive durations leave `chaud_jusqu_a` unchanged.
    """
    existant = canal.get("chaud_jusqu_a") if canal else None
    if not canal or canal.get("type") not in ("chat_1a1", "chat_groupe"):
        return existant
    if duree_min is None or duree_min <= 0:
        return existant
    cible = temps.analyser(maintenant) + timedelta(minutes=duree_min)
    if existant and temps.analyser(existant) >= cible:
        return existant
    return temps.vers_utc_iso(cible)


def phase_compte_rendu(phase, supervision_mandat):
    """Comptes rendus des envois automatiques -> {"apres_chaque":bool,"quotidien":bool,"hebdo":bool}.

    (Écart au contrat : dict plutôt que « chaque|point|aucun ».) Phase 'adoption' (défaut si inconnue) :
    après chaque envoi ET quotidien. 'croisiere' : hebdomadaire. Le réglage du mandat prime :
    compte_rendu_chaque -> après chaque envoi seul ; compte_rendu_point -> groupé au point du jour (quotidien) ;
    aucun -> rien ; selon_phase / vide -> la phase.
    """
    if supervision_mandat == "compte_rendu_chaque":
        return {"apres_chaque": True, "quotidien": False, "hebdo": False}
    if supervision_mandat == "compte_rendu_point":
        return {"apres_chaque": False, "quotidien": True, "hebdo": False}
    if supervision_mandat == "aucun":
        return {"apres_chaque": False, "quotidien": False, "hebdo": False}
    if phase == "croisiere":
        return {"apres_chaque": False, "quotidien": False, "hebdo": True}
    return {"apres_chaque": True, "quotidien": True, "hebdo": False}


def info_troncature(affiches, total):
    """Truncation summary for a capped listing -> `{"total": int, "tronque": bool}`."""
    n = max(0, int(affiches))
    m = max(0, int(total))
    return {"total": m, "tronque": n < m}
