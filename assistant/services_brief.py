"""The `to_know` block (`noyau/a_savoir.py`) read from the database, and `visum brief`, which gives it before drafting.

Reading only, and never blocking: a part that fails is left out, with a warning. The one thing written is the trace of
the rules shown (`rule_shown`), by the commands that write anyway: never by `brief`.
"""
from datetime import timedelta

from . import i18n, services_echanges, services_rule, services_regles as sr
from .erreurs import ErreurUsage
from .noyau import a_savoir as pur, depot, echanges as ech, emetteur as em, recherche as rch, rule, rule_signals, temps
from .services_memoire import apercu, faits_dits_destinataire, historique_personnes, note_pieces_a_lister, p, trouver, trouver_sujet

REFUS_REPONSES = ("corrige", "refuse")
A_VERIFIER = "a_verifier"        # in a trace, in the place of the moment: the signal shown, not a rule


# ---------------------------------------------------------------- the situation
def situation(con, personnes=(), canal=None, sujet_id=None, message=None, espace_id=None, dossiers=(), precedents=()):
    """What the block is about: ids of the people (the owner left out), conversation, topic, message (and the ones of
    its burst), space."""
    if message is not None:
        sujet_id = sujet_id if sujet_id is not None else message.get("sujet_id")
        dossiers = [i for i in (*dossiers, message.get("dossier_id")) if i is not None]
    if espace_id is None and canal:
        espace_id = canal.get("espace_id")
    return {"personnes": pur.ordre_personnes(message.get("auteur_personne_id") if message else None, list(personnes)),
            "canal": canal, "sujet_id": sujet_id, "message": message, "espace_id": espace_id,
            "dossiers": list(dict.fromkeys(dossiers)), "precedents": list(precedents)}


def contexte_regles(con, s):
    ctx = services_rule.contexte(con, s["personnes"], s["canal"], s["sujet_id"], s["dossiers"],
                                 s["message"]["id"] if s["message"] else None)
    if not ctx["espace"] and s["espace_id"] is not None:
        ctx["espace"] = [s["espace_id"]]
    return ctx


def _essayer(ctx, partie, fn, vide=None):
    """`fn()`, or `vide` and a warning: a part that fails never stops a command."""
    try:
        return fn()
    except Exception as e:                                                  # noqa: BLE001 : never blocking
        ctx.avertir(i18n.t("msg.services_brief.part_missing", partie=i18n.nom_en("keys", partie),
                           erreur="%s: %s" % (type(e).__name__, str(e)[:120])))
        return vide


# ---------------------------------------------------------------- the five parts
def _personnes(con, s, coupes):
    ids, reste = pur.couper(s["personnes"], pur.MAX_PERSONNES)
    if reste:
        coupes.append(i18n.t("msg.services_brief.more_people", n=reste))
    reperes = historique_personnes(con, ids, attributs=None)
    sortie = []
    for pid in ids:
        pe = depot.un(con, "SELECT * FROM personne WHERE id=?", (pid,))
        if pe is None or pe["est_titulaire"]:
            continue
        v = depot.un(con, "SELECT fonction, organisation, confiance FROM v_index WHERE personne_id=?", (pid,)) or {}
        fiche = {"id": pid, "nom": pe["nom"]}
        for cle in ("fonction", "organisation", "confiance"):
            if v.get(cle):
                fiche[cle] = v[cle]
        fiche.update(faits_dits_destinataire(con, pe))
        incertains = ["%s=%s (%s)" % (i18n.nom_en("values", f["attribut"]), f["valeur"], i18n.valeur(f["source"]))
                      for f in depot.tous(con, "SELECT attribut, valeur, source FROM fait_personne WHERE personne_id=? AND "
                                               "valide_au IS NULL AND source IN ('suppose','deduit') ORDER BY attribut", (pid,))]
        if incertains:
            fiche["faits_non_certains"] = incertains
        notes = depot.tous(con, "SELECT texte FROM note WHERE objet_table='personne' AND objet_id=? AND valide_au IS NULL "
                                "ORDER BY id DESC", (pid,))
        if notes:
            fiche["note"] = apercu(notes[0]["texte"], pur.EXTRAIT)
            if len(notes) > 1:
                fiche["autres_notes"] = i18n.m("msg.services_brief.more_notes", n=len(notes) - 1, slug=pe["slug"])
        if reperes.get(pid):
            fiche["historique"] = reperes[pid]
        sortie.append(fiche)
    return sortie


def _regle(r):
    """A rule, in the block: what to do. The rest (who said so, what it is attached to) is in `rule show`."""
    sortie = {"id": r["id"], "texte": r["texte"]}
    if r["a_trier"]:
        sortie["a_trier"] = True
    if r["fin_le"]:
        sortie["fin_le"] = temps.heure_locale(r["fin_le"])
    return sortie


def _regles(con, ctx, s, moments, a_trier, coupes, bref=False, compact_generales=False):
    """(the rules shown, the trace of ALL the rules shown, the ids of the general ones left out when compact).
    Compact: the general rules of `montrees` leave the shown list for one line of ids; the trace keeps them, so
    `rule_shown` and the upkeep signals still see every rule that applied."""
    maintenant = ctx.maintenant()
    toutes = services_rule.charger(con)
    situation_ = contexte_regles(con, s)
    montrees, reste = rule.a_montrer(toutes, moments, situation_, maintenant, pur.MAX_GENERALES)
    for moment, n in reste.items():
        coupes.append(i18n.m("msg.services_brief.more_rules", n=n, moment=moment))
    trace = [(r["id"], moment) for r, moment in montrees]
    regles = [r for r, _ in montrees]
    gen_ids = []
    if compact_generales:
        _, gen_ids = rule.separer_generales(montrees)
        if gen_ids:
            regles = [r for r in regles if not rule.est_generale(r)]
    if bref and s["sujet_id"] is not None and "writing" not in moments:     # a known topic: what to write about it too
        for r, _ in rule.a_montrer(toutes, ("writing",), situation_, maintenant, 0)[0]:
            if r["cibles"].get("sujet") and r not in regles:
                regles.append(r)
                trace.append((r["id"], "writing"))
    if a_trier:
        anciennes, reste = rule.a_trier_pour_ecrire(toutes, situation_, maintenant)
        if reste:
            coupes.append(i18n.m("msg.services_rule.more_to_sort", n=reste))
        regles += anciennes
        trace += [(r["id"], moments[0]) for r in anciennes]
    return [_regle(r) for r in regles], trace, gen_ids


def _extrait(texte, n=pur.EXTRAIT):
    return ech.extrait(rch.masquer_secrets(rch.lisible(texte or "")), n)[0]


def espace_incertain(con, s):
    """Several spaces, and nothing says which one: what belongs to a space is not shown."""
    return s["espace_id"] is None and depot.un(con, "SELECT COUNT(*) AS n FROM espace WHERE actif=1")["n"] > 1


def _etat(con, ctx, s, sans_proposition=None):
    maintenant = ctx.maintenant()
    m, canal, sortie = s["message"], s["canal"], {}
    if m and canal:
        r = depot.un(con, "SELECT id, recu_le, emetteur, corps_texte FROM message WHERE canal_id=? AND recu_le>? AND "
                          "emetteur IN ('titulaire','assistant','assistant_presume') ORDER BY recu_le DESC LIMIT 1",
                     (canal["id"], m["recu_le"]))
        if r:
            sortie["deja_repondu"] = {"message_id": r["id"], "par": i18n.valeur(r["emetteur"]), "le": p(r["recu_le"]),
                                      "extrait": _extrait(r["corps_texte"])}
    if canal:
        pr = depot.un(con, "SELECT id, cree_le, message_id, canal_id, texte FROM proposition WHERE canal_id=? AND etat='ouverte' AND "
                           "action='propose' AND id IS NOT ? ORDER BY id DESC LIMIT 1", (canal["id"], sans_proposition))
        if pr:
            from . import services_brouillon
            depassee, note = services_brouillon.etat(con, pr)
            sortie["proposition_depassee" if depassee else "proposition_ouverte"] = {
                "id": pr["id"], "le": p(pr["cree_le"]), "message_id": pr["message_id"],
                **({"a_noter": note} if note else {}), "extrait": _extrait(pr["texte"])}
    if not s["personnes"] or espace_incertain(con, s):
        return sortie
    pe = depot.un(con, "SELECT * FROM personne WHERE id=?", (s["personnes"][0],))
    connus = {x["id"] for x in (m, *s["precedents"]) if x}
    trouves = [x for x in services_echanges.selection(con, pe, espace_id=s["espace_id"]) if x["id"] not in connus]
    if trouves:
        d = depot.un(con, "SELECT m.*, c.titre AS canal_titre FROM message m JOIN canal c ON c.id=m.canal_id WHERE m.id=?",
                     (ech.derniers(trouves, 1)[-1]["id"],))
        sortie["dernier_echange"] = {
            "message_id": d["id"], "auteur": em.auteur_affiche(d), "le": p(d["recu_le"]),
            "extrait": _extrait(d["corps_texte"] or d["objet"]),
            "suite": i18n.m("msg.services_brief.exchanges", slug=pe["slug"])}
    ids = s["personnes"][:pur.MAX_PERSONNES]
    fin = temps.vers_utc_iso(temps.analyser(maintenant) + timedelta(days=pur.JOURS_RENDEZ_VOUS))
    ev = depot.un(con, "SELECT e.id, e.sujet, e.debut FROM evenement e WHERE e.annule=0 AND e.bloc=0 AND e.debut>? AND "
                       "e.debut<? AND (? IS NULL OR e.espace_id=?) AND EXISTS (SELECT 1 FROM "
                       "evenement_participant ep WHERE ep.evenement_id=e.id AND ep.personne_id IN (%s)) "
                       "ORDER BY e.debut LIMIT 1" % ",".join("?" * len(ids)),
                  [maintenant, fin, s["espace_id"], s["espace_id"], *ids])
    if ev:
        sortie["prochain_rendez_vous"] = {"id": ev["id"], "sujet": ev["sujet"], "le": p(ev["debut"])}
    seul = _a_deux(con, s, maintenant) if m and m["auteur_personne_id"] == s["personnes"][0] else None
    if seul:
        if ev and ev["id"] == seul["id"]:
            del sortie["prochain_rendez_vous"]
        sortie["rendez_vous_a_deux"] = {"id": seul["id"], "sujet": seul["sujet"], "le": p(seul["debut"]),
                                        "suite": i18n.m("msg.services_brief.one_to_one", id=seul["id"])}
    return sortie


def _a_deux(con, s, maintenant):
    """Their next meeting of two, soon, that nothing was decided about: a message often cancels it, and the calendar
    does not know."""
    from . import services_agenda as sa
    from .noyau import agenda as ag
    fin = temps.vers_utc_iso(temps.analyser(maintenant) + timedelta(days=pur.JOURS_A_DEUX))
    decisions, infos = sa.decisions_en_cours(con), sa._Infos(con)
    for e in sa.evenements_fenetre(con, maintenant, fin):
        if e["bloc"] or s["espace_id"] not in (None, e["espace_id"]) or ag.decision_courante(e, decisions):
            continue
        if [x["personne_id"] for x in sa.presents(con, e, infos) if not x["est_titulaire"]] == s["personnes"][:1]:
            return e
    return None


def _sujets_connus(con, s):
    """Slugs of the topics already seen in this conversation, then of the people: what the missing one may be."""
    slugs = []
    if s["canal"]:
        slugs += [x["slug"] for x in depot.tous(
            con, "SELECT s.slug FROM message m JOIN sujet s ON s.id=m.sujet_id WHERE m.canal_id=? GROUP BY s.id "
                 "ORDER BY MAX(m.recu_le) DESC", (s["canal"]["id"],))]
    for pid in s["personnes"][:pur.MAX_PERSONNES]:
        slugs += [x["slug"] for x in depot.tous(
            con, "SELECT s.slug FROM personne_sujet ps JOIN sujet s ON s.id=ps.sujet_id WHERE ps.personne_id=? AND "
                 "ps.valide_au IS NULL ORDER BY ps.id", (pid,))]
    return list(dict.fromkeys(slugs))


def _ticket_absent(con, s):
    m = s["message"]
    if not m or s["sujet_id"] is None:
        return False
    sujet = depot.un(con, "SELECT projet_tracker FROM sujet WHERE id=?", (s["sujet_id"],)) or {}
    objets = [("message", m["id"])] + [("dossier", i) for i in s["dossiers"]]
    tickets = [x["ticket"] for x in depot.tous(
        con, "SELECT ticket FROM journal WHERE message_id=? OR dossier_id IN (%s)" % (
            ",".join("?" * len(s["dossiers"])) or "NULL"), [m["id"], *s["dossiers"]])]
    for table, i in objets:
        tickets += [x["valeur"] for x in depot.tous(
            con, "SELECT valeur FROM lien WHERE objet_table=? AND objet_id=? AND systeme IN ('tracker','forge')", (table, i))]
    return pur.ticket_absent(sujet.get("projet_tracker"), tickets)


def _oublis(con, s):
    m = s["message"]
    pieces = [x["id"] for x in depot.tous(con, "SELECT id FROM piece WHERE message_id=? AND lue_le IS NULL ORDER BY id",
                                          (m["id"],))] if m else []
    d_autrui = m is None or m.get("emetteur") in (None, "autrui")       # the owner's notes need neither topic nor ticket
    absent = d_autrui and s["sujet_id"] is None
    return pur.oublis(absent, _sujets_connus(con, s) if absent else (), m["id"] if m else None, pieces,
                      d_autrui and _ticket_absent(con, s), note_pieces_a_lister(con, m) if m else None)


def _utile(con, ctx, s, n=pur.EXTRAIT):
    """At most three messages or meetings of the space that look related, by the local search. Uncertain."""
    from . import embeddings, services_recherche
    if espace_incertain(con, s):
        return None
    m = s["message"]
    sujet = depot.un(con, "SELECT libelle FROM sujet WHERE id=?", (s["sujet_id"],)) if s["sujet_id"] is not None else None
    noms = [depot.un(con, "SELECT nom FROM personne WHERE id=?", (i,))["nom"] for i in s["personnes"][:pur.MAX_RESULTATS]]
    texte = " ".join(x for x in [(sujet or {}).get("libelle"), " ".join(noms),
                                 (m["corps_texte"] or m["objet"] or "")[:600] if m else None] if x).strip()
    if not texte:
        return None
    exclus = {("message", x["id"]) for x in (m, *s["precedents"]) if x}
    exclus |= {("message", i) for i in services_recherche.ids_automates(con)}
    if s["canal"]:          # the last messages of the conversation are known
        exclus |= {("message", r["id"]) for r in depot.tous(
            con, "SELECT id FROM message WHERE canal_id=? ORDER BY recu_le DESC LIMIT 10", (s["canal"]["id"],))}
    if s["espace_id"] is not None:
        exclus |= {("message", r["id"]) for r in depot.tous(
            con, "SELECT m.id FROM message m JOIN canal c ON c.id=m.canal_id WHERE "
                 "c.espace_id IS NOT ?", (s["espace_id"],))}
        exclus |= {("evenement", r["id"]) for r in depot.tous(
            con, "SELECT id FROM evenement WHERE espace_id IS NOT ?", (s["espace_id"],))}
    res = services_recherche.chercher(con, embeddings.Reglages(ctx.conf), texte, types=["message", "evenement"],
                                      limite=pur.MAX_RESULTATS, exclure=exclus, repli_lexical=True,
                                      separer=False)["resultats"]
    if not res:
        return None
    return {"incertain": True, "resultats": [
        dict({k: r[k] for k in ("type", "id", "date", "personne") if r.get(k)}, extrait=_extrait(r.get("extrait"), n))
        for r in res]}


def _a_verifier(con, ctx, trace):
    """One line of upkeep at most, about a rule just shown, with its command; its key joins the trace."""
    from . import services_apprentissage
    signal = services_apprentissage.a_verifier(con, ctx, [i for i, _ in trace]) if trace else None
    if signal is None:
        return None
    trace.append((signal["cle"], A_VERIFIER))
    return i18n.m("msg.a_savoir.to_check", titre=signal["titre"], raison=signal["raison"], action=signal["action"],
                  cle=signal["cle"], jours=rule_signals.JOURS_GARDER)


def a_savoir(con, ctx, moments, s, utile=True, a_trier=False, sans_proposition=None, a_verifier=True, bref=False,
             compact_generales=False):
    """(the block, the trace of the rules shown). `moments`: the first one is the main one. `utile`: with the search.
    `a_trier`: with the rules still to sort (the pre-flight). `a_verifier`: with a line of upkeep. `bref`: for `brief`,
    the shortest form. `compact_generales`: the general rules as one line of ids (`wakeup show`, `message qualify`).
    Reading only."""
    coupes = []
    regles, trace, gen_ids = _essayer(ctx, "regles",
                                      lambda: _regles(con, ctx, s, moments, a_trier, coupes, bref, compact_generales),
                                      ([], [], []))
    parties = {
        "personnes": _essayer(ctx, "personnes", lambda: pur.personnes_en_bref(_personnes(con, s, coupes)) if bref
                              else _personnes(con, s, coupes)),
        "regles": regles,
        "general_rules_applied": pur.ligne_regles_generales(gen_ids),
        "etat": _essayer(ctx, "etat", lambda: _etat(con, ctx, s, sans_proposition)),
        "oublis": _essayer(ctx, "oublis", lambda: _oublis(con, s)),
        "a_verifier": _essayer(ctx, "a_verifier", lambda: _a_verifier(con, ctx, trace)) if a_verifier else None,
        "utile": _essayer(ctx, "utile", lambda: _utile(con, ctx, s, pur.EXTRAIT_COURT if bref else pur.EXTRAIT)) if utile else None,
    }
    if s["personnes"] and _essayer(ctx, "etat", lambda: espace_incertain(con, s), False):
        coupes.append(i18n.t("msg.services_brief.which_space"))
    return pur.assembler(parties, coupes), trace


def regles_du_moment(con, ctx, moments, situations, garder=None):
    """(the rules of `moments` for several situations, the trace): what a command shows when it shows nothing else.
    `situations`: a function that reads them, so that a failure there does not stop the command either.
    `garder`: keep only the rules attached to that axis."""
    regles, _gen_ids, trace = regles_du_moment_compactes(con, ctx, moments, situations, garder, compact=False)
    return regles, trace


def regles_du_moment_compactes(con, ctx, moments, situations, garder=None, compact=True):
    """(shown rules, ids of the general ones compacted away, trace of ALL shown): `regles_du_moment` with the compact
    rendering (`message qualify`): in compact mode the general rules leave the shown list, their ids come back here
    for the one-line summary; the trace always keeps every rule shown."""
    def lire():
        toutes, maintenant, vues = services_rule.charger(con), ctx.maintenant(), {}
        for s in situations():
            for r, m in rule.a_montrer(toutes, moments, contexte_regles(con, s), maintenant, pur.MAX_GENERALES)[0]:
                if garder is None or r["cibles"].get(garder):
                    vues.setdefault(r["id"], (r, m))
        paires = list(vues.values())
        if compact:
            paires, gen_ids = rule.separer_generales(paires)
        else:
            gen_ids = []
        return [_regle(r) for r, _ in paires], gen_ids, [(i, m) for i, (_, m) in vues.items()]
    return _essayer(ctx, "regles", lire, ([], [], []))


def reste_a_faire(con, ctx, situations):
    """When something is closed: the messages from someone else whose topic has a tracker project and no ticket noted.
    `situations`: a function that reads them."""
    def lire():
        ids = [s["message"]["id"] for s in situations() if s["message"].get("emetteur") in (None, "autrui")
               and _ticket_absent(con, s)]
        return i18n.m("msg.services_brief.what_is_left", ids=", ".join(map(str, ids)), id=ids[0]) if ids else None
    reste = _essayer(ctx, "reste_a_faire", lire)
    return {"reste_a_faire": reste} if reste else {}


# ---------------------------------------------------------------- the trace of what was shown
def tracer(con, ctx, trace, proposition_id=None):
    """Writes which rules (and which line of upkeep) were shown, when, and for which proposal. Never stops the command that calls it."""
    from . import services_apprentissage

    def ecrire():
        with depot.transaction(con):
            for regle_id, moment in trace:
                if moment == A_VERIFIER:
                    services_apprentissage.noter_montre(con, ctx, regle_id)
                    continue
                con.execute("INSERT INTO rule_shown (rule_id, moment, proposition_id, cree_le) VALUES (?,?,?,?)",
                            (regle_id, moment, proposition_id, ctx.maintenant()))
    if trace:
        _essayer(ctx, "regles", ecrire)


def proposition_du_message(con, message):
    """The open proposal about a message, which a pre-flight carries out."""
    r = depot.un(con, "SELECT id FROM proposition WHERE message_id=? AND action='propose' AND etat IN ('ouverte','decidee') "
                      "ORDER BY id DESC LIMIT 1", (message["id"],)) if message else None
    return r["id"] if r else None


def agent_du_sujet(con, ctx, sujet_id):
    """The agent of the project a topic belongs to, as the database knows it (`topic repo`), or None."""
    from .routeurs import base as routeur
    def lire():
        sujet = depot.un(con, "SELECT id, slug, libelle FROM sujet WHERE id=?", (sujet_id,))
        candidats = routeur.qui_gere({"sujet": sujet}, {"con": con})["candidats"]
        return next((dict({"depot": c["depot"]}, agent=c["agent"]) for c in candidats if c.get("agent")), None)
    return _essayer(ctx, "agent_projet", lire)


def apres_decision(con, ctx, proposition_id, reponse):
    """When the owner corrects or refuses a proposal: the rules shown for it, and the question to ask oneself."""
    if reponse not in REFUS_REPONSES:
        return {}

    def lire():
        ids = {r["rule_id"] for r in depot.tous(con, "SELECT DISTINCT rule_id FROM rule_shown WHERE proposition_id=?",
                                               (proposition_id,))}
        return [_regle(r) for r in services_rule.charger(con) if r["id"] in ids and rule.active(r, ctx.maintenant())]
    montrees = _essayer(ctx, "regles", lire, [])
    return {"regles_montrees": montrees, "question": i18n.m(
        "msg.services_brief.which_rule" if montrees else "msg.services_brief.missing_rule")}


# ---------------------------------------------------------------- the card
def carte(con, ctx, messages, reponse):
    """The card for a reply to `messages` (the burst, oldest first)."""
    return _essayer(ctx, "carte", lambda: pur.carte([{"auteur": em.auteur_affiche(m), "quand": p(m["recu_le"]),
                       "texte": m["corps_texte"] or m["objet"],
                       "pieces": [x["nom"] for x in depot.tous(con, "SELECT nom FROM piece WHERE message_id=? AND "
                                                                    "genre='fichier' ORDER BY id", (m["id"],)) if x["nom"]]}
                      for m in messages], reponse))


# ---------------------------------------------------------------- visum brief
def _derniers_messages(con, s):
    if not s["canal"]:
        return []
    lignes = depot.tous(con, "SELECT * FROM message WHERE canal_id=? AND id IS NOT ? ORDER BY recu_le DESC, id DESC LIMIT ?",
                        (s["canal"]["id"], s["message"]["id"] if s["message"] else None, pur.MAX_MESSAGES))
    return [{"id": m["id"], "auteur": em.auteur_affiche(m), "le": p(m["recu_le"]),
             "extrait": _extrait(m["corps_texte"] or m["objet"])} for m in reversed(lignes)]


def _rendez_vous(con, ctx, s, trace):
    """Does a rule of the moment `meeting` hold here, that was not shown?"""
    montrees = {i for i, _ in trace}
    return any(r["id"] not in montrees for r in rule.filtrer(services_rule.charger(con), "meeting", contexte_regles(con, s),
                                                              ctx.maintenant()))


def cmd_brief(con, args, ctx):
    if args.get("propos"):
        from . import services_propos
        return services_propos.vue(con, ctx, " ".join(args["propos"]),
                                   services_rule.cible(con, "espace", args["espace"]) if args.get("espace") else None)
    if args.get("aujourdhui") or args.get("reunion"):
        from . import services_vues
        if args.get("aujourdhui"):
            return services_vues.vue_jour(con, ctx)
        return services_vues.vue_reunion(con, ctx, args["reunion"],
                                         trouver_sujet(con, args["sujet"])["id"] if args.get("sujet") else None)
    if not any(args.get(k) for k in ("message", "personne", "discussion", "sujet")):
        raise ErreurUsage(i18n.t("msg.services_brief.about_what"))
    message = trouver(con, "message", args["message"], "message") if args.get("message") else None
    canal = sr.trouver_canal(con, args["discussion"]) if args.get("discussion") else None
    if message:
        if canal and canal["id"] != message["canal_id"]:
            raise ErreurUsage(i18n.t("msg.services_preflight.message_not_in_channel", message=message["id"], canal=canal["id"]))
        canal = depot.un(con, "SELECT * FROM canal WHERE id=?", (message["canal_id"],))
    espace_id = services_rule.cible(con, "espace", args["espace"]) if args.get("espace") else None
    if canal and espace_id is not None and canal["espace_id"] not in (None, espace_id):
        raise ErreurUsage(i18n.t("msg.services_brief.other_space", canal=canal["id"]))
    personnes = [services_rule.cible(con, "personne", x) for x in args.get("personne") or ()]
    if not personnes and canal:
        personnes = [i["personne_id"] for i in sr.interlocuteurs(con, canal, message) if i["personne_id"] is not None]
    sujet_id = trouver_sujet(con, args["sujet"])["id"] if args.get("sujet") else None
    s = situation(con, personnes, canal, sujet_id, message, espace_id)
    moments = tuple(args.get("moment") or ("writing",))
    bloc, trace = a_savoir(con, ctx, moments, s, bref=True)
    derniers = _essayer(ctx, "derniers_messages", lambda: _derniers_messages(con, s))
    if bloc.get("etat"):
        bloc["etat"] = pur.etat_sans_repeter(bloc["etat"], [x["id"] for x in derniers or ()])
    sortie = {"a_savoir": bloc, **({"derniers_messages": derniers} if derniers else {})}
    if message and "meeting" not in moments and _essayer(ctx, "regles", lambda: _rendez_vous(con, ctx, s, trace), False):
        sortie["rendez_vous_en_jeu"] = i18n.m("msg.services_brief.meeting", id=message["id"])
    return sortie


def _texte(donnees, maintenant):
    from . import services_vues
    return services_vues.texte(donnees, maintenant)


COMMANDES = [
    {"nom": "brief", "aide": "what to know: today (what is left to do), about a client or a topic, before a meeting, or before drafting (read-only)",
     "args": [("--aujourdhui", {"action": "store_true", "help": "what is left to do: today's meetings, the open points, the follow-ups, the rules"}),
              ("--reunion", {"help": "a meeting (id of `agenda list`): is it on, who is there, the last exchanges, what is open, the rules"}),
              ("--propos", {"nargs": "+", "help": "a client, a topic, a person: where things stand, in one read"}),
              ("--message", {"help": "the message you are about to answer (it gives the people, the conversation, the topic)"}),
              ("--personne", {"action": "append", "help": "a person (id, slug or exact name), repeatable"}),
              ("--discussion", {"help": "a conversation (id, title or external ref)"}),
              ("--sujet", {"help": "a topic (id or slug)"}),
              ("--espace", {"help": "the space (id or slug), when the rest does not say it"}),
              ("--moment", {"action": "append", "choices": rule.MOMENTS,
                            "help": "the moment whose rules are wanted (default: writing), repeatable"})],
     "fn": cmd_brief, "texte": _texte},
]
