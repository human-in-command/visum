"""`brief --about X`: where things stand with a client, a topic or a person, in one read.

Reading only. What decides is whether a text says X (`vues.SEUIL_MOTS` of the weight of its words), never how close in
meaning it is: the model always finds something near, whether X exists or not. The search only chooses which
conversations to show when there are too many; they are shown by date. Nothing else is scored.
"""
from datetime import timedelta

from . import services_agenda as sa, services_brief as sb, services_etat as se, services_recherche as sre, \
    services_triage, embeddings as emb, i18n
from .erreurs import ErreurUsage
from .noyau import agenda as ag, conversations as conv, depot, recherche as rch, rule, temps, vues as pur
from .services_vues import _decision, _dit, _liste, _message, _section, _court, _suite_notee, _t
from .services_memoire import SEUIL_RECHERCHE, p, scorer_personnes

CHERCHES = 200              # messages the search gives, before they are gathered by conversation
JOURS_PERSONNE = 60         # a conversation of a person counts by itself when they wrote in it since
JOURS_REUNIONS = 30


def vue(con, ctx, texte, espace_id=None):
    texte = rch.nettoyer(texte)
    mots = rch.mots_utiles(texte)
    if not mots:
        raise ErreurUsage(i18n.t("msg.services_vues.about_what"))
    total = depot.un(con, "SELECT COUNT(*) AS n FROM message")["n"]
    parle = rch.Mots(rch.poids_des_mots({m: sre._compte_mot(con, m) for m in mots}, total), entiers=True)
    composes = rch.noms_composes(texte)
    dit = lambda t: parle.part(t or "") >= pur.SEUIL_MOTS and all(c.search(rch.sans_accent(t)) for c in composes)
    maintenant, canaux = ctx.maintenant(), se._canaux(con)
    visibles = {i for i, c in canaux.items() if c["type"] != "agenda" and espace_id in (None, c["espace_id"])}
    personnes, sujets = _personnes(con, texte), _sujets(con, texte)
    pid = personnes[0]["id"] if len(personnes) == 1 else None
    trouves, proches, automatiques, a_part = _messages(con, ctx, texte, dit, visibles, canaux)
    surs = _de_la_personne(con, pid, maintenant, visibles) if pid else []
    surs += _des_sujets(con, [s["id"] for s in sujets], visibles)
    par_recherche = list(dict.fromkeys(m["canal_id"] for m in trouves))
    recentes = list(dict.fromkeys(m["canal_id"] for m in sorted(trouves, key=lambda m: m["recu_le"], reverse=True)))
    par_recherche += [i for i in sorted(visibles, reverse=True) if i not in par_recherche and i not in a_part
                      and dit(canaux[i]["titre"])]
    choix, reste = pur.choisir(surs, par_recherche, recentes)
    sortie = {"vue": "about", "sujet": texte}
    if pid:
        sortie["personne"] = _fiche(con, personnes[0])
    elif personnes:
        sortie["personnes"] = [{"id": x["id"], "nom": x["nom"]} for x in personnes[:pur.PERSONNES]]
    directes = {i for i in surs if pid and canaux[i]["type"] == "chat_1a1"}
    coeur = pur.au_coeur(choix, [m["canal_id"] for m in trouves] if not pid else [], directes)
    etats = _etats(con, canaux, maintenant) if choix else {}
    fiches = [_discussion(con, i, canaux, i in coeur, trouves, pid, i in surs, etats, dit) for i in choix]
    sortie["discussions"] = sorted((f for f in fiches if f), key=lambda f: f["messages"][-1]["le"], reverse=True)
    if reste:
        sortie["discussions_autres"] = _t("more", n=reste)
    sortie.update(_liste("automatiques", "automatiques_autres", automatiques))
    sortie.update(_reunions(con, dit, pid, espace_id, maintenant))
    sortie.update(_liste("traces", "traces_autres", _traces(con, dit, espace_id, visibles), pur.TRACES))
    sortie.update(_liste("regles", "regles_autres", _regles(con, dit, pid, sujets, espace_id, maintenant), pur.REGLES))
    vide = not any(sortie.get(k) for k in ("personne", "personnes", "discussions", "automatiques", "reunions", "traces",
                                           "regles"))
    if not vide:
        return {**sortie, "consigne": _t("about_found")}
    noms = pur.noms_proches(texte, _noms(con, canaux, visibles))
    semblables = [x for x in scorer_personnes(con, texte) if x["score"] >= SEUIL_RECHERCHE]      # as `person search`
    semblables = sorted(semblables, key=lambda x: (-x["score"], x["nom"])) + [x for n in noms for x in _personnes(con, n)]
    if semblables:
        uniques = {x["id"]: {"id": x["id"], "nom": x["nom"]} for x in reversed(semblables)}
        sortie["personnes"] = list(reversed(uniques.values()))[:pur.LISTE]
    return {**sortie, "consigne": _t("about_nothing" if espace_id is None else "about_nothing_here", sujet=texte),
            **({"noms_proches": noms} if noms else {}),
            **({"proches": [dict(_message(con, i, canaux), titre=canaux[c]["titre"], conversation=c) for i, c in proches]}
               if proches else {})}


def _noms(con, canaux, visibles):
    """What X may be a misspelling of: the names of the people, the topics and the conversations."""
    noms = [r["nom"] for r in depot.tous(con, "SELECT nom FROM personne WHERE archive_le IS NULL AND "
                                              "fusionnee_dans_id IS NULL AND est_titulaire=0")]
    return noms + [r["libelle"] for r in depot.tous(con, "SELECT libelle FROM sujet")] + [
        canaux[i]["titre"] for i in visibles if canaux[i]["titre"]]


# ---------------------------------------------------------------- what X is
def _personnes(con, texte):
    """The people X names: the one with exactly this name, else those whose name or alias holds all its words."""
    voulu = rch.sans_accent(texte)
    mots = set(voulu.replace("-", " ").split())
    noms = {}
    for r in depot.tous(con, "SELECT p.id, p.nom, p.slug, p.est_titulaire, a.alias FROM personne p LEFT JOIN personne_alias a "
                             "ON a.personne_id=p.id WHERE p.archive_le IS NULL AND p.fusionnee_dans_id IS NULL "
                             "AND p.nature='humain' AND p.est_titulaire=0 ORDER BY p.id"):
        noms.setdefault(r["id"], (r, set()))[1].update(rch.sans_accent(x) for x in (r["nom"], r["slug"], r["alias"]) if x)
    exacts = [r for r, n in noms.values() if voulu in n]
    return exacts or [r for r, n in noms.values() if any(mots <= set(x.replace("-", " ").split()) for x in n)]


def _sujets(con, texte):
    voulu = rch.sans_accent(texte)
    return [r for r in depot.tous(con, "SELECT id, slug, libelle FROM sujet") if voulu in (
        rch.sans_accent(r["slug"]), rch.sans_accent(r["libelle"]))]


def _fiche(con, pe):
    v = depot.un(con, "SELECT fonction, organisation FROM v_index WHERE personne_id=?", (pe["id"],)) or {}
    dits = depot.tous(con, "SELECT valeur FROM fait_personne WHERE personne_id=? AND valide_au IS NULL AND "
                           "source='dit_titulaire' ORDER BY id DESC", (pe["id"],))
    deja = (v.get("fonction"), v.get("organisation"))
    dit = pur.premiers_mots(" ; ".join(x["valeur"] for x in dits if x["valeur"] not in deja))
    return {"id": pe["id"], "nom": pe["nom"], **{k: v[k] for k in ("fonction", "organisation") if v.get(k)},
            **({"dit_par_titulaire": rch.masquer_secrets(dit)} if dit else {})}


# ---------------------------------------------------------------- the conversations
def _messages(con, ctx, texte, dit, visibles, canaux):
    """The messages that say X, the best first [{id, canal_id, recu_le, passage}]; the three closest in meaning
    [(id, conversation)], whether they say it or not; the automated senders that say X [{auteur, messages, dernier}], the most
    first; the conversations these alone speak of it in."""
    ailleurs = {("message", r["id"]) for r in con.execute("SELECT id, canal_id FROM message") if r["canal_id"] not in visibles}
    res = sre.chercher(con, emb.Reglages(ctx.conf), texte, ["message"], CHERCHES, exclure=ailleurs, avec_automates=True,
                       repli_lexical=True)
    if res.get("semantique") == "indisponible":
        ctx.avertir(i18n.t("msg.services_recherche.lexical_only", raison=res.get("raison_semantique")))
    auto = sre.ids_automates(con) | _sens_unique(con)
    sortie, proches, senders, a_part = [], [], {}, set()
    for x in res["resultats"]:
        m = depot.un(con, "SELECT id, canal_id, recu_le, objet, corps_texte, auteur_nom, auteur_mail FROM message WHERE id=?", (x["id"],))
        corps = rch.masquer_secrets(rch.lisible(rch.sans_bandeau(m["corps_texte"]) or ""))
        if m["id"] in auto:
            if dit("%s %s" % (m["objet"] or "", corps)):
                senders.setdefault(m["auteur_nom"] or m["auteur_mail"] or "?", []).append((m["recu_le"], m["id"]))
                a_part.add(m["canal_id"])
            continue
        if len(proches) < pur.LISTE and m["canal_id"] not in [c for _, c in proches]:
            proches.append((m["id"], m["canal_id"]))
        if dit("%s %s" % (m["objet"] or "", corps)):
            passage = x.get("extrait") or ""
            sortie.append({"id": m["id"], "canal_id": m["canal_id"], "recu_le": m["recu_le"],
                           "passage": passage if dit(passage) else corps})
    a_part -= {m["canal_id"] for m in sortie}
    automatiques = [{"auteur": a, "messages": len(x), "dernier": max(x)[1]} for a, x in senders.items()]
    return sortie, proches, sorted(automatiques, key=lambda x: -x["messages"]), a_part


def _sens_unique(con):
    """The mails of those who write and write again to someone who never wrote to them: in three conversations or more,
    the owner in none. No newsletter has to be recognised by its words."""
    from .services_triage import personnes_connues
    connus = personnes_connues(con)
    fils = {r["canal_id"] for r in con.execute("SELECT DISTINCT canal_id FROM message WHERE de_titulaire=1 OR emetteur IN "
                                               "('titulaire','assistant','assistant_presume')")}
    par = {}
    for r in con.execute("SELECT m.id, m.canal_id, m.auteur_personne_id FROM message m JOIN canal c ON c.id=m.canal_id "
                         "WHERE c.type='conversation_mail' AND m.auteur_personne_id IS NOT NULL"):
        if r["auteur_personne_id"] not in connus:
            par.setdefault(r["auteur_personne_id"], []).append((r["id"], r["canal_id"]))
    sortie = set()
    for mails in par.values():
        siens = {c for _, c in mails}
        if len(siens) >= pur.FILS_SENS_UNIQUE and not siens & fils:
            sortie.update(i for i, _ in mails)
    return sortie


def _de_la_personne(con, pid, maintenant, visibles):
    """The conversations this person wrote in lately, the latest first."""
    depuis = temps.vers_utc_iso(temps.analyser(maintenant) - timedelta(days=JOURS_PERSONNE))
    return [r["canal_id"] for r in depot.tous(
        con, "SELECT canal_id, MAX(recu_le) AS le FROM message WHERE auteur_personne_id=? AND recu_le>=? GROUP BY canal_id "
             "ORDER BY le DESC", (pid, depuis)) if r["canal_id"] in visibles]


def _des_sujets(con, ids, visibles):
    return [r["canal_id"] for i in ids for r in depot.tous(
        con, "SELECT canal_id, MAX(recu_le) AS le FROM message WHERE sujet_id=? GROUP BY canal_id ORDER BY le DESC", (i,))
            if r["canal_id"] in visibles]


def _etats(con, canaux, maintenant):
    paires = services_triage.liste(con)
    v = se.vue_conversations(paires, canaux, len(paires), maintenant)
    return {c["conversation"]: c["etat"] for nom in (conv.A_TRAITER, conv.PREMIERS_CONTACTS, conv.A_CONFIRMER, conv.A_LIRE)
            for c in v[nom]}


def _discussion(con, canal_id, canaux, au_coeur, trouves, pid, sure, etats, dit):
    ids = [r["id"] for r in depot.tous(con, "SELECT id FROM message WHERE canal_id=? AND emetteur IS NOT NULL "
                                            "ORDER BY recu_le DESC, id DESC LIMIT 30", (canal_id,))]
    if not ids:
        return None
    canal = canaux[canal_id]
    n, longueur = (pur.MESSAGES_PEU, pur.MOTS) if au_coeur else (pur.MESSAGES_BEAUCOUP, pur.MOTS_BEAUCOUP)
    messages = [_message(con, i, canaux, longueur, dit) for i in reversed(ids[:n])]
    espace = depot.un(con, "SELECT nom FROM espace WHERE id=?", (canal["espace_id"],)) if canal["espace_id"] else None
    sortie = {"conversation": canal_id, "titre": canal["titre"], **({"espace": espace["nom"]} if espace else {}),
              **({"etat": etats[canal_id]} if canal_id in etats else {}), **({} if sure or dit(canal["titre"]) else {"incertain": True}),
              "dernier_mot": messages[-1]["auteur"], "messages": messages, **_suite_notee(con, ids)}
    montres = set(ids[:n])
    passage = next((t for t in trouves if t["canal_id"] == canal_id), None)
    vu = any(dit(m["extrait"]) for m in messages) or (dit(canal["titre"]) and any(t["id"] in montres for t in trouves))
    if passage and not (pid and sure) and not vu:
        sortie["passage"] = dict(_message(con, passage["id"], canaux), extrait=pur.autour(
            passage["passage"], dit, pur.MOTS_TITULAIRE))
    elif pid and sure:
        m = depot.un(con, "SELECT id FROM message WHERE canal_id=? AND auteur_personne_id=? ORDER BY recu_le DESC, id DESC "
                          "LIMIT 1", (canal_id, pid))
        if m and m["id"] not in montres:
            sortie["passage"] = _message(con, m["id"], canaux)
    return sortie


# ---------------------------------------------------------------- the rest
def _reunions(con, dit, pid, espace_id, maintenant):
    t = temps.analyser(maintenant)
    debut, fin = (temps.vers_utc_iso(t + timedelta(days=j)) for j in (-JOURS_REUNIONS, JOURS_REUNIONS))
    decisions = sa.decisions_en_cours(con)
    passees, futures = [], []
    for e in sa.evenements_fenetre(con, debut, fin, annules=True):
        if espace_id not in (None, e.get("espace_id")):
            continue
        if not dit(e["sujet"]) and not (pid and any(x["personne_id"] == pid for x in sa.presents(con, e))):
            continue
        d = ag.decision_courante(e, decisions)
        fiche = {"id": e["id"], "sujet": e["sujet"], "debut_paris": p(e["debut"]), "annule": bool(e["annule"]),
                 **({"decision": _decision(d)} if d else {})}
        (passees if e["fin"] < maintenant else futures).append(fiche)
    reste = max(0, len(passees) - pur.LISTE) + max(0, len(futures) - pur.LISTE)
    liste = passees[-pur.LISTE:] + futures[:pur.LISTE]
    return {**({"reunions": liste} if liste else {}), **({"reunions_autres": _t("more", n=reste)} if reste else {})}


def _traces(con, dit, espace_id, visibles):
    """The cases, the notes and the log entries that say X, the latest first. With a space: those of its messages."""
    ou = {"dossier": "SELECT 1 FROM message m WHERE m.dossier_id=%d",
          "journal": "SELECT 1 FROM journal j JOIN message m ON m.id=j.message_id WHERE j.id=%d",
          "note": "SELECT 1 FROM note n LEFT JOIN piece q ON n.objet_table='piece' AND q.id=n.objet_id JOIN message m "
                  "ON m.id=CASE n.objet_table WHEN 'message' THEN n.objet_id ELSE q.message_id END "
                  "WHERE n.objet_table IN ('message','piece') AND n.id=%d"}
    sortie = []
    for doc in sre.documents(con, {"dossier", "note", "journal"}):
        if not dit(rch.texte_entier(doc)):
            continue
        if espace_id is not None and not depot.un(con, ou[doc["table"]] % doc["id"] + " AND m.canal_id IN (%s)"
                                                  % ",".join(map(str, visibles or {0}))):
            continue
        meta = sre._meta(con, doc["table"], doc["id"]) or {}
        sortie.append({"type": doc["table"], "id": doc["id"], "le": meta.get("date"),
                       "extrait": pur.autour(rch.masquer_secrets(rch.lisible(doc["texte"])), dit, pur.MOTS_TITULAIRE),
                       **_etat_dossier(con, doc)})
    return sorted(sortie, key=lambda x: (x.get("etat") == "ouvert", x["le"] or ""), reverse=True)


def _etat_dossier(con, doc):
    d = depot.un(con, "SELECT etat FROM dossier WHERE id=?", (doc["id"],)) if doc["table"] == "dossier" else None
    return {"etat": d["etat"]} if d else {}


def _regles(con, dit, pid, sujets, espace_id, maintenant):
    cibles = {}
    for t in depot.tous(con, "SELECT * FROM rule_target"):
        cibles.setdefault(t["rule_id"], []).append(t)
    sortie = []
    for r in depot.tous(con, "SELECT * FROM rule ORDER BY id DESC"):
        siennes = cibles.get(r["id"], [])
        espaces = {t["espace_id"] for t in siennes if t["espace_id"] is not None}
        if not rule.active(r, maintenant) or (espace_id is not None and espaces and espace_id not in espaces):
            continue
        visee = any((pid and t["personne_id"] == pid) or t["sujet_id"] in [s["id"] for s in sujets] for t in siennes)
        if visee or dit(r["texte"]):
            sortie.append(dict(sb._regle(r), texte=pur.premiers_mots(r["texte"], pur.MOTS_TITULAIRE)))
    return sortie


# ---------------------------------------------------------------- the screen
def texte(d):
    lignes = [d["consigne"]]
    if d.get("noms_proches"):
        lignes.append(_t("look_alike", noms=", ".join(d["noms_proches"])))
    _section(lignes, "proches", ["   %s : #%d %s, %s : %s" % (x["titre"] or "-", x["id"], x["auteur"], _court(x["le"]),
                                                              pur.premiers_mots(x["extrait"], pur.MOTS_TITULAIRE))
                                 for x in d.get("proches", ())])
    if d.get("personne"):
        x = d["personne"]
        lignes.append(" · ".join(x[k] for k in ("nom", "fonction", "organisation", "dit_par_titulaire") if x.get(k)))
    _section(lignes, "personnes", ["   %s · person:%d" % (x["nom"], x["id"]) for x in d.get("personnes", ())])
    ecran = []
    for x in d["discussions"]:
        notes = [x.get("espace"), i18n.valeur(x["etat"]) if x.get("etat") else None,
                 _t("uncertain") if x.get("incertain") else None, _t("conversation", id=x["conversation"])]
        ecran.append("   " + " · ".join([x["titre"] or "-"] + [n for n in notes if n]))
        for m in ([x["passage"]] if x.get("passage") else []) + x["messages"]:
            ecran.append("     %s#%d %s, %s : %s" % (_t("found") + " " if m is x.get("passage") else "", m["id"], m["auteur"],
                                                    _court(m["le"]), m["extrait"]))
        suite = " · ".join(x[k] for k in ("a_faire", "ticket") if x.get(k))
        if suite:
            ecran.append("     → " + suite)
    _section(lignes, "discussions", ecran, d.get("discussions_autres"))
    if d.get("automatiques"):
        lignes.append("── " + _t("automated", qui=", ".join("%s (%d, #%d)" % (x["auteur"], x["messages"], x["dernier"]) for x in d["automatiques"])
                                 + (" " + d["automatiques_autres"] if d.get("automatiques_autres") else "")))
    _section(lignes, "reunions", ["   %s · %s" % (_court(x["debut_paris"]), " · ".join(
        [x["sujet"] or "-"] + ([_t("cancelled")] if x["annule"] else []) + ([_dit(x["decision"])] if x.get("decision") else [])
        + [_t("meeting", id=x["id"])])) for x in d.get("reunions", ())], d.get("reunions_autres"))
    _section(lignes, "traces", ["   %s %d%s%s : %s" % (i18n.nom_en("keys", x["type"]), x["id"],
                                                     " (%s)" % i18n.valeur(x["etat"]) if x.get("etat") else "",
                                                     ", " + _court(x["le"]) if x.get("le") else "", x["extrait"])
                                for x in d.get("traces", ())], d.get("traces_autres"))
    _section(lignes, "regles", ["   #%d %s" % (x["id"], x["texte"]) for x in d.get("regles", ())], d.get("regles_autres"))
    return lignes
