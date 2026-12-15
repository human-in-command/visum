"""The two views of `brief`: `--today` (what is left to do) and `--meeting ID` (what to have in mind for a meeting).

Reading only. They gather what took dozens of calls; they neither score nor sort by importance: the order is that of
`to-handle`, of the clock, or of the people. Whatever is left out is counted, with the command that gives it.
"""
from datetime import date, timedelta

from . import collecte, i18n, services_agenda as sa, services_brief as sb, services_echanges, services_envoi_reprise, \
    services_etat as se, services_mise_en_service, services_rule, services_sans_reponse, services_suite, services_triage
from .noyau import agenda as ag, conversations as conv, depot, emetteur as em, recherche as rch, rule, temps, triage, vues as pur
from . import services_qualification
from .services_memoire import p

JOURS_COLLECTE = 7


def _t(cle, **kw):
    return i18n.m("msg.services_vues." + cle, **kw)


def _message(con, mid, canaux, n=None, dit=None):
    """A message in brief: the beginning of what it says, without the quoted end nor the secrets.
    `n`: how many words at most; `dit`: shown around the place where it holds."""
    m = depot.un(con, "SELECT * FROM message WHERE id=?", (mid,))
    canal = canaux.get(m["canal_id"])
    texte = rch.sans_bandeau(se.corps_lisible(con, m, canal)["corps_texte"]) or m["objet"]
    n = min(n or pur.MOTS, pur.MOTS_TITULAIRE if _du_titulaire(m) else pur.MOTS)
    texte = rch.masquer_secrets(rch.lisible(texte or ""))
    return {"id": m["id"], "auteur": em.auteur_affiche(m), "le": p(m["recu_le"]),
            "extrait": pur.autour(texte, dit, n) if dit else pur.premiers_mots(texte, n)}


def _du_titulaire(m):
    return bool(m["de_titulaire"]) or m["emetteur"] in ("titulaire", "assistant", "assistant_presume")


def _regles(con, ctx, moment, s):
    toutes = services_rule.charger(con)
    montrees, _ = rule.a_montrer(toutes, (moment,), sb.contexte_regles(con, s), ctx.maintenant(), len(toutes))
    regles, reste = pur.couper([r for r, _ in montrees], pur.REGLES)
    return {"regles": [sb._regle(r) for r in regles],
            **({"regles_autres": _t("more", n=reste)} if reste else {})}


def _liste(cle, autres, lignes, maximum=pur.LISTE):
    gardees, reste = pur.couper(lignes, maximum)
    return {**({cle: gardees} if gardees else {}), **({autres: _t("more", n=reste)} if reste else {})}


# ---------------------------------------------------------------- the day
def _collecte(con, maintenant):
    """When each source was last read to the end."""
    depuis = temps.vers_utc_iso(temps.analyser(maintenant) - timedelta(days=JOURS_COLLECTE))
    return [{"connecteur": x["connecteur"], "le": p(x["fin"])} for x in depot.tous(
        con, "SELECT connecteur, MAX(fin) AS fin FROM passe WHERE mode<>'a_sec' AND erreurs IS NULL AND fin>? "
             "GROUP BY connecteur ORDER BY fin DESC", (depuis,))]


def _urgences(con, maintenant):
    """What asks for a gesture today and shows nowhere else in the view: one line each, the gravest first."""
    lignes, depuis = [], temps.vers_utc_iso(temps.analyser(maintenant) - timedelta(days=JOURS_COLLECTE))
    for x in (x for x in services_envoi_reprise._incertains(con) if x["le"] > depuis):
        lignes.append(_t("uncertain_send", id=x["id"], ou=x["canal"] or "-"))
    for c in depot.tous(con, "SELECT DISTINCT connecteur FROM passe WHERE mode<>'a_sec' AND debut>?",
                        (depuis,)):
        passes = depot.tous(con, "SELECT erreurs FROM passe WHERE connecteur IS ? AND mode<>'a_sec' ORDER BY id DESC "
                                 "LIMIT ?", (c["connecteur"], pur.PASSES_EN_PANNE))
        if pur.en_panne([x["erreurs"] for x in passes], collecte._PREFIXE_AVERTISSEMENTS):
            lignes.append(_t("collection_failing", source=c["connecteur"]))
    if depot.reglage(con, "auto_suspendu") == "1":
        lignes.append(_t("auto_suspended"))
    for x in _accords_non_envoyes(con, maintenant):
        lignes.append(_t("approved_not_sent", id=x["id"], ou=x["destinataires"] or x["titre"] or "-"))
    reveils = depot.tous(con, "SELECT id FROM reveil WHERE suite IS NULL AND pris_en_compte_le IS NULL "
                              "AND COALESCE(detail,'')<>'ombre' ORDER BY id DESC")
    if reveils:
        lignes.append(_t("wakeups", n=len(reveils), id=reveils[0]["id"]))
    for x in depot.tous(con, "SELECT id, titre FROM mandat WHERE etat='propose' ORDER BY id"):
        lignes.append(_t("mandate_proposed", id=x["id"], titre=x["titre"]))
    differee = services_qualification.dettes_actives(con)
    if differee:
        lignes.append(_t("deferred_qualification",
                         n=len(differee.get("contacts", ())) + len(differee.get("sujets", ()))))
    n = len(depot.envois_auto_non_rapportes(con))
    if n:
        lignes.append(_t("to_report", n=n))
    retards = se._relances(con, maintenant)
    for m in retards[:pur.LISTE]:
        lignes.append(_t("reply_late", id=m["id"], titre=pur.premiers_mots(m["objet"] or m["auteur_nom"], 12)))
    if len(retards) > pur.LISTE:
        lignes.append(_t("replies_late", n=len(retards) - pur.LISTE))
    decisions = sa.decisions_en_cours(con)
    invitations = [e for e in sa.invitations_sans_reponse(con, maintenant)
                   if (ag.decision_courante(e, decisions) or {}).get("decision") not in ag.SANS_REPONSE]
    for e in invitations[:pur.LISTE]:
        lignes.append(_t("invitation", id=e["id"], sujet=e["sujet"] or "-", le=_court(p(e["debut"]))))
    if len(invitations) > pur.LISTE:
        lignes.append(_t("invitations", n=len(invitations) - pur.LISTE))
    return lignes


def _accords_non_envoyes(con, maintenant):
    """The drafts the owner approved lately, with nothing sent or written on their side in that conversation since."""
    depuis = temps.vers_utc_iso(temps.analyser(maintenant) - timedelta(days=JOURS_COLLECTE))
    return depot.tous(con, """SELECT p.id, p.destinataires, c.titre FROM proposition p
        JOIN reponse_titulaire r ON r.id=(SELECT MAX(id) FROM reponse_titulaire WHERE proposition_id=p.id)
        LEFT JOIN canal c ON c.id=p.canal_id
        WHERE p.etat='decidee' AND r.reponse IN ('valide_tel_quel','corrige') AND r.cree_le>?
          AND NOT EXISTS (SELECT 1 FROM envoi e WHERE e.simule=0
                          AND (e.proposition_id=p.id OR (e.canal_id=p.canal_id AND e.le>=r.cree_le)))
          AND NOT EXISTS (SELECT 1 FROM message m WHERE m.canal_id=p.canal_id AND m.recu_le>=r.cree_le
                          AND m.emetteur IN ('titulaire','assistant','assistant_presume')) ORDER BY p.id""", (depuis,))


def _agenda(con, maintenant):
    """The meetings of the day that are not over yet, the cancelled ones too."""
    debut, fin = se.bornes_jour_paris(maintenant)
    evs = sa.evenements_fenetre(con, maintenant, fin, annules=True)
    decisions, heurts = sa.decisions_en_cours(con), {}
    prises = {e["id"]: ag.decision_courante(e, decisions) for e in evs}
    for c in ag.conflits([e for e in evs if not ag.sans_le_titulaire(prises[e["id"]])], sa.paires_liees(con)):
        heurts.setdefault(c["a"]["id"], []).append(c["b"]["id"])
        heurts.setdefault(c["b"]["id"], []).append(c["a"]["id"])
    return [{"id": e["id"], "debut_paris": p(e["debut"]), "fin_paris": p(e["fin"]), "sujet": e["sujet"],
             "organisateur": e["organisateur_nom"], "toute_journee": bool(e["toute_journee"]), "annule": bool(e["annule"]),
             **({"bloc": True} if e["bloc"] else {}),
             **({"decision": _decision(prises[e["id"]])} if prises[e["id"]] else {}),
             **({"en_conflit_avec": heurts[e["id"]]} if e["id"] in heurts else {})} for e in evs]


def _decision(d):
    """What was decided about a meeting, why, and whether it is only a note of the agent."""
    return {"decision": d["decision"], "libelle": ag.LIBELLES_DECISION[d["decision"]], "source": d["source"],
            **({"raison": d["raison"]} if d["raison"] else {})}


def _dit(d):
    return " — ".join(x for x in (d["libelle"], d.get("raison")) if x) + (
        " (%s)" % _t("agent_note") if d["source"] != "dit_titulaire" else "")


def _suite_notee(con, ids):
    """{"a_faire", "ticket"}: what was noted about these messages."""
    marques, sortie = ",".join("?" * len(ids)), {}
    for i in ids:
        jid = services_suite.courante(con, i)
        j = depot.un(con, "SELECT titre, ticket FROM journal WHERE id=?", (jid,)) if jid else None
        if j:
            sortie["a_faire"] = j["titre"]
    t = depot.un(con, "SELECT ticket FROM journal WHERE ticket IS NOT NULL AND message_id IN (%s) ORDER BY id DESC LIMIT 1"
                 % marques, ids) or depot.un(
        con, "SELECT valeur AS ticket FROM lien WHERE objet_table='message' AND systeme IN ('tracker','forge') AND "
             "objet_id IN (%s) ORDER BY id DESC LIMIT 1" % marques, ids)
    if t:
        sortie["ticket"] = t["ticket"]
    return sortie


def _point(con, c, canaux):
    dernier = c["ids"][-1]
    sortie = {"conversation": c["conversation"], "titre": c["titre"], "canal_type": c["canal_type"], "etat": c["etat"],
              "urgence": c["urgence"], "messages": c["messages"], "dernier_message": _message(con, dernier, canaux)}
    mot = depot.un(con, "SELECT m.id, m.recu_le FROM message m WHERE m.canal_id=? AND %s ORDER BY m.recu_le DESC, m.id DESC "
                        "LIMIT 1" % services_echanges.COTE_TITULAIRE, (c["conversation"],))
    if mot:
        sortie["dernier_mot_titulaire"] = _message(con, mot["id"], canaux)
    prop = depot.un(con, "SELECT id FROM proposition WHERE canal_id=? AND etat='ouverte' AND action='propose' "
                         "ORDER BY id DESC LIMIT 1", (c["conversation"],))
    if prop:
        sortie["proposition"] = prop["id"]
    return {**sortie, **_suite_notee(con, c["ids"])}


def vue_jour(con, ctx):
    maintenant, canaux = ctx.maintenant(), se._canaux(con)
    paires = services_triage.liste(con)
    v = se.vue_conversations(paires, canaux, len(paires), maintenant,
                             dossiers=depot.tous(con, se.SQL_DOSSIERS_ATTENTE))
    ouverts = [c for nom in (conv.A_TRAITER, conv.PREMIERS_CONTACTS, conv.A_CONFIRMER) for c in v[nom]]
    points, reste = pur.couper(ouverts, pur.POINTS)
    attente = [{"conversation": x["conversation"], "titre": x["titre"], "le": x["dernier_paris"]}
               for x in reversed(se.a_traiter(con, {"attente_reponse": True}, ctx)["attente_reponse"])]
    brouillons = [{"proposition": p["id"], "destinataires": p["destinataires"] or p["titre"]} for p in depot.tous(
        con, "SELECT p.id, p.destinataires, c.titre FROM proposition p LEFT JOIN canal c ON c.id=p.canal_id "
             "WHERE p.etat='ouverte' AND p.action='propose' ORDER BY p.id DESC")]
    lire = [{"conversation": c["conversation"], "titre": c["titre"]} for c in v[conv.A_LIRE]]
    differee = services_qualification.dettes_actives(con)
    bloc_mise = sb._essayer(ctx, "mise_en_service",              # visum#342 : l'amorçage en tête, jamais bloquant
                            lambda: services_mise_en_service.bloc(con, maintenant))
    return {"vue": "today", "consigne": _t("all_here"),
            **({"mise_en_service": bloc_mise} if bloc_mise else {}), "maintenant": p(maintenant),
            "derniere_collecte": _collecte(con, maintenant),
            **_liste("urgences", "urgences_autres", _urgences(con, maintenant), pur.URGENCES),
            **_liste("agenda", "agenda_autres", _agenda(con, maintenant), pur.REUNIONS),
            "points_total": len(ouverts), "points": [_point(con, c, canaux) for c in points],
            **({"points_autres": _t("more", n=reste)} if reste else {}),
            **({"qualification_differee": differee} if differee else {}),
            **_liste("dossiers", "dossiers_autres", _dossiers(con, maintenant), pur.DOSSIERS),
            **_liste("suites", "suites_autres", services_suite.vue(con, maintenant)),
            **_liste("clos_sans_reponse", "clos_autres", services_sans_reponse.vue(con, maintenant)),
            **_liste("attente", "attente_autres", attente, pur.ATTENTE),
            **_liste("a_lire", "a_lire_autres", lire),
            **_liste("brouillons", "brouillons_autres", brouillons),
            **_regles(con, ctx, "resuming", sb.situation(con)), "en_entier": _t("in_full")}


def _dossiers(con, maintenant):
    """The cases late, due today, or waiting for the owner, in that order; the others ask for nothing today."""
    sortie = []
    for d in depot.tous(con, se.SQL_DOSSIERS_ATTENTE):
        raison = pur.raison_dossier(d["etat"], p(d["echeance"]), p(maintenant))
        if raison:
            sortie.append({"dossier": d["id"], "titre": d["titre"], "raison": raison})
    return sorted(sortie, key=lambda d: pur.RAISONS_DOSSIER.index(d["raison"]))


# ---------------------------------------------------------------- a meeting
def _echanges(con, pe, espace_id, proche, maintenant, vus, canaux):
    depuis = temps.vers_utc_iso(temps.analyser(maintenant) - timedelta(
        days=pur.JOURS_PROCHES if proche else pur.JOURS_AUTRES))
    ids = [m["id"] for m in services_echanges.selection(con, pe, depuis, espace_id=espace_id)][-200:]
    lignes = depot.tous(con, "SELECT m.id, m.recu_le, m.de_titulaire, m.emetteur, c.type FROM message m JOIN canal c ON "
                             "c.id=m.canal_id WHERE m.id IN (%s) ORDER BY m.recu_le, m.id" % ",".join("?" * len(ids)), ids)
    gardes = pur.derniers_echanges([dict(m, du_titulaire=_du_titulaire(m), direct=m["type"] == "chat_1a1")
                                    for m in lignes], proche, depuis, vus)
    vus.update(m["id"] for m in gardes)
    return [_message(con, m["id"], canaux) for m in gardes]


def vue_reunion(con, ctx, ref, sujet_id=None):
    maintenant, canaux = ctx.maintenant(), se._canaux(con)
    ev = sa.trouver_evenement(con, ref)
    resume = sa.resume_evenement(ev, sa.decisions_en_cours(con))
    presents = [x for x in sa.presents(con, ev) if not x["est_titulaire"]]
    noms, reste_noms = pur.couper(presents, pur.PRESENTS)
    sortie = {"vue": "meeting", "evenement": {k: resume[k] for k in (
                  "id", "sujet", "debut_paris", "fin_paris", "annule", "organisateur", "reponse_titulaire", "decision")},
              "presents": [{"nom": x["nom"], **({"reponse": x["reponse"]} if x["reponse"] else {}),
                            **({"role": x["role"]} if x["role"] != "requis" else {})} for x in noms],
              **({"presents_autres": _t("more", n=reste_noms)} if reste_noms else {})}
    ids = [x["personne_id"] for x in presents if x["personne_id"] is not None]
    s = sb.situation(con, ids, None, sujet_id, None, ev.get("espace_id"))
    if sb.espace_incertain(con, s):
        sortie["sans_echanges"] = _t("no_space")
    else:
        sortie.update(_personnes(con, ev, presents, ids, maintenant, canaux))
    regles_s = dict(s, canal={"espace_id": ev.get("espace_id")})
    return {**sortie, **_regles(con, ctx, "meeting", regles_s)}


def _personnes(con, ev, presents, ids, maintenant, canaux):
    ouverts = {}                    # what is open with each: the ids of their messages to handle, in this space
    for m, e in services_triage.liste(con):
        if m.get("auteur_personne_id") in ids and e["state"] in (triage.A_TRAITER, triage.A_CONFIRMER, triage.A_VALIDER) \
                and (canaux.get(m["canal_id"]) or {}).get("espace_id") == ev.get("espace_id"):
            ouverts.setdefault(m["auteur_personne_id"], []).append(m["id"])
    organisateur = next((x["personne_id"] for x in presents if x["role"] == "organisateur"), None)
    ordre = pur.ordre_presents(ids, organisateur, ouverts)
    vus, fiches, reste = set(), [], []
    for pid in ordre:
        if len(fiches) == pur.PERSONNES:
            reste.append(pid)
            continue
        pe = depot.un(con, "SELECT * FROM personne WHERE id=?", (pid,))
        echanges = _echanges(con, pe, ev.get("espace_id"), pid == organisateur or len(presents) == 1, maintenant, vus, canaux)
        dossiers = [{"id": d["id"], "titre": d["titre"]} for d in depot.tous(
            con, "SELECT d.id, d.titre FROM dossier d JOIN dossier_personne x ON x.dossier_id=d.id WHERE x.personne_id=? "
                 "AND d.etat IN ('ouvert','attente_titulaire','attente_tiers') ORDER BY d.id DESC LIMIT ?", (pid, pur.LISTE))]
        fiches.append({"id": pid, "nom": pe["nom"], "slug": pe["slug"], **({"echanges": echanges} if echanges else {}),
                       **({"ouverts": ouverts[pid]} if pid in ouverts else {}), **({"dossiers": dossiers} if dossiers else {})})
    return {"personnes": fiches, **({"personnes_autres": _t("more", n=len(reste))} if reste else {})}


# ---------------------------------------------------------------- the screen
def _ligne_message(x):
    return "     #%d %s, %s : %s" % (x["id"], x["auteur"], _court(x["le"]), x["extrait"])


def _court(local):
    """"2026-12-11T09:30+01:00" -> "11/12 09:30"."""
    return "%s/%s %s" % (local[8:10], local[5:7], local[11:16]) if local else "-"


def _section(lignes, cle, contenu, autres=None):
    if contenu or autres:
        lignes.append("── " + _t("section_" + cle))
        lignes += contenu
        if autres:
            lignes.append("   " + autres)


def texte(donnees, maintenant):
    """The screen of the two views, or None for the other forms of `brief`."""
    vue = donnees.get("vue")
    if vue == "today":
        return _texte_jour(donnees)
    if vue == "about":
        from . import services_propos
        return services_propos.texte(donnees)
    return _texte_reunion(donnees) if vue == "meeting" else None


def _lignes_regles(d):
    return ["   #%d %s" % (r["id"], r["texte"]) for r in d["regles"]]


def _date(local):
    """"Friday 11/12 09:05"."""
    return _t("date", jour=_t("days").split()[date.fromisoformat(local[:10]).weekday()], le=_court(local))


def _texte_jour(d):
    sources = ", ".join("%s %s" % (x["connecteur"], _court(x["le"])) for x in d["derniere_collecte"])
    lignes = [_date(d["maintenant"]), d["consigne"], _t("collected", sources=sources or "-")]
    _section(lignes, "mise_en_service", ["   " + x for x in (d.get("mise_en_service") or {}).get("lignes", ())])
    _section(lignes, "urgences", ["   ! " + x for x in d.get("urgences", ())], d.get("urgences_autres"))
    agenda = []
    for e in d.get("agenda", ()):
        notes = [] if e.get("bloc") else [e["organisateur"] or "-"]
        notes += [_t("cancelled")] if e["annule"] else []
        notes += [_dit(e["decision"])] if e.get("decision") else []
        notes += [_t("conflict", ids=", ".join(map(str, e["en_conflit_avec"])))] if e.get("en_conflit_avec") else []
        notes += [] if e.get("bloc") or e["annule"] else [_t("meeting", id=e["id"])]
        quand = _t("all_day") if e["toute_journee"] else "%s-%s" % (e["debut_paris"][11:16], e["fin_paris"][11:16])
        agenda.append("   %s %s" % (quand, " · ".join([e["sujet"] or "-"] + notes)))
    _section(lignes, "agenda", agenda, d.get("agenda_autres"))
    points = []
    for x in d["points"]:
        points.append(" %s %s · %s%s" % ("!" if x["urgence"] == "immediate" else " ", x["titre"] or "#%d" % x["conversation"],
                                         i18n.valeur(x["etat"]), _t("several", n=x["messages"]) if x["messages"] > 1 else ""))
        points.append(_ligne_message(x["dernier_message"]))
        if x.get("dernier_mot_titulaire"):
            points.append(_ligne_message(x["dernier_mot_titulaire"]))
        notes = [_t("draft", id=x["proposition"])] if x.get("proposition") else []
        notes += [v for v in (x.get("a_faire"), x.get("ticket")) if v]
        points += ["     → " + " · ".join(notes)] if notes else []
    _section(lignes, "points", points, d.get("points_autres"))
    differee = d.get("qualification_differee")
    if differee:
        noms = [x["nom"] for x in differee.get("contacts", []) + differee.get("sujets", [])]
        _section(lignes, "qualification_differee",
                 ["   " + ", ".join(noms)] + ["     → " + c for c in differee["commandes_suivantes"]])
    _section(lignes, "dossiers", ["   #%d %s · %s" % (x["dossier"], x["titre"], _t("case_" + x["raison"]))
                                  for x in d.get("dossiers", ())], d.get("dossiers_autres"))
    for cle, autres in (("suites", "suites_autres"), ("clos_sans_reponse", "clos_autres")):
        _section(lignes, cle, ["   #%d %s · %s" % (x["message_id"], x["titre"] or x["auteur"], " · ".join(
            v for v in (x.get("a_faire"), x.get("ticket"), _court(x.get("recu_paris") or x.get("relance_paris"))) if v))
            for x in d.get(cle, ())], d.get(autres))
    _section(lignes, "attente", ["   %s · %s · %s" % (x["titre"] or "-", _court(x["le"]), _t("conversation", id=x["conversation"]))
                                 for x in d.get("attente", ())], d.get("attente_autres"))
    _section(lignes, "a_lire", ["   %s · %s" % (x["titre"] or "-", _t("conversation", id=x["conversation"]))
                                for x in d.get("a_lire", ())],
             d.get("a_lire_autres"))
    _section(lignes, "brouillons", ["   %s · %s" % (x["destinataires"] or "-", _t("proposal", id=x["proposition"]))
                                    for x in d.get("brouillons", ())], d.get("brouillons_autres"))
    _section(lignes, "regles", _lignes_regles(d), d.get("regles_autres"))
    return lignes + [d["en_entier"]]


def _texte_reunion(d):
    e = d["evenement"]
    lignes = ["%s · %s-%s · %s" % (e["sujet"], _court(e["debut_paris"]), e["fin_paris"][11:16], e["organisateur"] or "-")]
    if e["annule"]:
        lignes.append("! " + _t("cancelled"))
    if e["reponse_titulaire"] and e["reponse_titulaire"] != "organizer":
        lignes.append(_t("owner_answer", reponse=e["reponse_titulaire"]))
    if e["decision"]:
        annulee = e["decision"]["decision"] == ag.ANNULEE          # noted by the agent: not a decision of the owner
        lignes.append("! " + _dit(e["decision"]) if annulee else _t("owner_decision", decision=_dit(e["decision"])))
    _section(lignes, "presents", ["   " + ", ".join(x["nom"] + (" (%s)" % i18n.valeur(x["reponse"]) if x.get("reponse") else "")
                                                  for x in d["presents"])] if d["presents"] else [], d.get("presents_autres"))
    qui = []
    for x in d.get("personnes", ()):
        notes = [_t("open_with", ids=", ".join(map(str, x["ouverts"][-3:])), n=len(x["ouverts"]))] if x.get("ouverts") else []
        notes += [_t("case", id=y["id"], titre=y["titre"]) for y in x.get("dossiers", ())]
        if notes or x.get("echanges"):
            qui.append("   " + " · ".join([x["nom"]] + notes))
            qui += [_ligne_message(m) for m in x.get("echanges", ())]
    _section(lignes, "echanges", qui, d.get("personnes_autres") or d.get("sans_echanges"))
    _section(lignes, "regles", _lignes_regles(d), d.get("regles_autres"))
    return lignes
