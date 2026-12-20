"""Pre-flight d'écriture (lot N6) : `preflight ouvrir | confirmer | voir | annuler | lister`.

Demande du titulaire : dès que l'assistant agit vers l'extérieur (message, mail, agenda, réaction), le
système lui donne ses garde-fous, sans contournement possible. L'agent DÉCLARE (canal, destinataires, sujet, engagement) ;
le code RENDS tout ce qui est pertinent (mode, mandat, marque, style du titulaire, faits sur les personnes, décisions,
leçons, derniers échanges, alertes) ; l'agent adapte son texte puis CONFIRME (texte exact lié par sha256) ; `envoyer` et
`reagir` exigent `--preflight <référence>` et la consomment (une fois, validité courte) dans la transaction de
réservation. Lecture pure sauf `ouvrir`, `confirmer`, `annuler` (les seules écritures). Règles pures : noyau/preflight.py.
"""
from datetime import timedelta
import json
import re

from . import coupure, i18n
from . import services_regles as sr
from . import services_brief
from . import services_qualification
from . import services_style as ss
from .connecteurs import base, registre
from .erreurs import ErreurExterne, ErreurUsage, Refus
from .noyau import activite, contenu, depot, preflight as pf, regles, temps, tone
from .noyau import chat as chatpur, emetteur as em
from .services_memoire import (apercu, faits_dits_destinataire, historique_style,
                               p, resoudre_personne, trouver, _parole_ligne)

ACTIONS_CHAT = ("chat_1a1", "chat_groupe", "notes")
TYPE_CANAL_DE = {"message": ACTIONS_CHAT, "reaction": ACTIONS_CHAT, "mail": ("conversation_mail",), "agenda": ("agenda",)}


# ====================================================================== accès base

def lire_reference(texte):
    t = str(texte or "").strip()
    m = re.fullmatch(r"(?i)(?:pf-?)?(\d+)", t)
    if not m:
        raise ErreurUsage(i18n.t("msg.services_preflight.unreadable_reference", ref=texte))
    return int(m.group(1))


def libelle_reference(pid):
    return "PF-%d" % pid


def decoder(ligne):
    """Ligne `preflight` -> dict avec JSON décodés (destinataires, contexte, mode)."""
    if ligne is None:
        return None
    d = dict(ligne)
    for c in ("destinataires", "contexte", "mode", "messages_vus"):
        d[c] = json.loads(d[c]) if d.get(c) else ([] if c in ("destinataires", "messages_vus") else None)
    return d


def charger(con, reference):
    if reference is None or str(reference).strip() == "":
        return None
    try:
        pid = lire_reference(reference)
    except ErreurUsage:
        return None
    return decoder(depot.un(con, "SELECT * FROM preflight WHERE id=?", (pid,)))


def verifier(con, reference, demande, ligne=None):
    """Lecture : (pre-flight ou None, refus). `demande` : voir `pf.verifier_consommation` ; `maintenant` y est ajouté ici.
    `ligne` : pre-flight déjà chargé par l'appelant (évite une relecture, visum#319) ; chargé ici quand absent."""
    if ligne is None:
        ligne = charger(con, reference)
    return ligne, pf.verifier_consommation(ligne, demande, demande["maintenant"])


def consommer(con, ligne, texte_sha, maintenant, envoi_id):
    """DANS la transaction de réservation de l'envoi : consomme le pre-flight (une fois), ou lève Refus (donc annule
    la réservation)."""
    cur = con.execute("UPDATE preflight SET etat='consomme', consomme_le=?, envoi_id=? WHERE id=? AND etat='confirme' "
                      "AND envoi_id IS NULL AND texte_sha256=? AND expire_le>?",
                      (maintenant, envoi_id, ligne["id"], texte_sha, maintenant))
    if cur.rowcount != 1:
        from . import i18n
        raise Refus("preflight_deja_utilise",
                    i18n.t("refus.preflight.deja_utilise", ref=libelle_reference(ligne["id"])),
                    i18n.t("regle.preflight"))


def liberer(con, envoi_id):
    """Échec CERTAIN avant l'envoi (rien n'est parti) : le pre-flight redevient confirmé (dans sa validité), avant que la
    réservation soit supprimée."""
    con.execute("UPDATE preflight SET etat='confirme', envoi_id=NULL, consomme_le=NULL WHERE envoi_id=?", (envoi_id,))


def autorisation_envoi(ligne, canal_ref, maintenant=None):
    """Autorisation opaque pour les fonctions d'écriture du connecteur ; n'existe que pour un pre-flight CONFIRMÉ et
    valide (sinon Refus)."""
    maintenant = maintenant or depot.maintenant()
    etat = pf.etat_effectif(ligne, maintenant) if ligne else None
    if etat != "confirme":
        from . import i18n
        raise Refus("preflight_non_confirme",
                    i18n.t("refus.preflight.non_confirme", etat=etat or "absent"),
                    i18n.t("regle.preflight"))
    return base.creer_autorisation(ligne["id"], ligne["action"], canal_ref)


# ====================================================================== « la discussion a bougé » (lot N18)

CHATS_RELUS = ("chat_1a1", "chat_groupe")


def _ids_de_l_agent(con, gids):
    """Parmi ces ids Graph, ceux écrits par l'application ou l'agent : jamais des messages du titulaire."""
    ids = set()
    for i in range(0, len(gids), 200):
        morceau = gids[i:i + 200]
        trous = ",".join("?" * len(morceau))
        ids |= {r["ref_message"] for r in depot.tous(
            con, "SELECT ref_message FROM envoi WHERE ref_message IN (%s)" % trous, morceau)}
        ids |= {r["ref_message"] for r in depot.tous(
            con, "SELECT ref_message, emetteur FROM message WHERE ref_message IN (%s)" % trous, morceau)
            if r["emetteur"] in em.DE_AGENT}
    return ids


def reponses_du_titulaire(con, canal_id, lus, reponse_a):
    """Messages du titulaire lui-même après l'instant `reponse_a` (le message auquel on répond) : ceux relus à la source
    (`lus`) et ceux déjà en base, chacun une fois."""
    vus = {m.get("ref_message") for m in lus}
    tous = list(lus) + [m for m in depot.tous(
        con, "SELECT ref_message, recu_le, de_titulaire, corps_texte, objet, auteur_nom, auteur_mail FROM message "
             "WHERE canal_id=? AND de_titulaire=1 AND recu_le>=?", (canal_id, reponse_a[:19]))
        if m["ref_message"] not in vus]
    return pf.messages_du_titulaire(tous, reponse_a, _ids_de_l_agent(con, [m["ref_message"] for m in tous
                                                                          if m.get("ref_message")]))


def _seuil_fraicheur_min(ctx):
    """Configured collection staleness threshold in minutes (`[preflight] collection_freshness_min`)."""
    conf = getattr(ctx, "conf", None) if ctx is not None else None
    if conf is None:
        return activite.SEUIL_FRAICHEUR_MIN
    try:
        return conf.getint("preflight", "collection_freshness_min", fallback=activite.SEUIL_FRAICHEUR_MIN)
    except (TypeError, ValueError):
        return activite.SEUIL_FRAICHEUR_MIN


def _titulaire_ids(con):
    if con is None:
        return set()
    return {
        int(r["id"]) for r in depot.tous(con, "SELECT id FROM personne WHERE est_titulaire=1")
        if isinstance(r, dict) and r.get("id") is not None
    }


def max_message_id(con):
    """Current highest `message.id` in SQLite (snapshot recorded at `preflight open`), or None."""
    if con is None:
        return None
    r = depot.un(con, "SELECT COALESCE(MAX(id), 0) AS max_id FROM message")
    if isinstance(r, dict) and r.get("max_id") is not None:
        return int(r["max_id"])
    return None


def dernier_recu_du_canal(con, canal_id):
    """Latest `recu_le` in `canal_id`, or None when empty."""
    if con is None or canal_id is None:
        return None
    r = depot.un(con, "SELECT MAX(recu_le) AS dernier FROM message WHERE canal_id=?", (canal_id,))
    if isinstance(r, dict) and r.get("dernier"):
        return r["dernier"]
    return None


def passes_fraicheur(con):
    """Latest finished collection timestamp per connector from `passe` (dry runs and inactive accounts excluded)."""
    if con is None:
        return []
    rows = depot.tous(
        con,
        "SELECT p.connecteur, MAX(p.fin) AS fin "
        "FROM passe p LEFT JOIN compte cp ON cp.id = p.compte_id "
        "WHERE p.mode <> 'a_sec' AND (p.compte_id IS NULL OR cp.actif = 1) "
        "GROUP BY p.connecteur ORDER BY p.connecteur",
    )
    return [
        {"connecteur": r["connecteur"], "fin": r.get("fin")}
        for r in rows if isinstance(r, dict) and r.get("connecteur")
    ]


def verifier_fraicheur_collecte(con, ctx, maintenant):
    """Non-blocking collection freshness check from `passe`; returns None when fresh or empty."""
    passes = passes_fraicheur(con)
    return activite.evaluer_fraicheur_collecte(passes, maintenant, p, seuil_min=_seuil_fraicheur_min(ctx))


def candidats_activite(con, personne_ids=(), sujet_ids=(), canal_id=None, depuis_iso=None,
                       min_id=None, post_preflight=False, limite=200):
    """Read-only SQLite fetch of cross-channel / same-topic candidate messages for pure `noyau.activite` filtering."""
    if con is None:
        return []
    pids = sorted({int(i) for i in (personne_ids or ()) if i is not None and not isinstance(i, bool)})
    sids = sorted({int(i) for i in (sujet_ids or ()) if i is not None and not isinstance(i, bool)})
    if not pids and not sids:
        return []

    branches, params = [], []
    if pids:
        ph_p = ",".join("?" * len(pids))
        cond_autre = " AND m.canal_id<>?" if canal_id is not None else ""
        arg_autre = [int(canal_id)] if canal_id is not None else []
        branches.append("(m.auteur_personne_id IN (%s)%s)" % (ph_p, cond_autre))
        params.extend(pids + arg_autre)
        branches.append(
            "(m.id IN (SELECT message_id FROM message_destinataire WHERE personne_id IN (%s))%s)" % (ph_p, cond_autre)
        )
        params.extend(pids + arg_autre)
        branches.append(
            "(c.type='chat_1a1'%s AND ("
            "m.canal_id IN (SELECT canal_id FROM canal_membre WHERE personne_id IN (%s) AND parti_le IS NULL) "
            "OR m.canal_id IN (SELECT canal_id FROM message WHERE auteur_personne_id IN (%s))"
            "))" % (cond_autre, ph_p, ph_p)
        )
        params.extend(arg_autre + pids + pids)
    if sids:
        ph_s = ",".join("?" * len(sids))
        branches.append("(m.sujet_id IN (%s))" % ph_s)
        params.extend(sids)

    conds = ["c.type NOT IN ('notes','agenda')", "(" + " OR ".join(branches) + ")"]
    if depuis_iso:
        borne_sql = temps.vers_utc_iso(temps.analyser(depuis_iso) - timedelta(days=1))[:19]
        if post_preflight:
            if min_id is not None:
                conds.append("(m.recu_le>=? OR m.id>?)")
                params.extend([borne_sql, int(min_id)])
            else:
                conds.append("(m.recu_le>=? OR m.cree_le>=?)")
                params.extend([borne_sql, borne_sql])
        else:
            conds.append("m.recu_le>=?")
            params.append(borne_sql)

    sql = (
        "SELECT m.id, m.canal_id, c.type AS canal_type, c.titre AS canal_titre, c.ref_externe AS canal_ref, "
        "m.ref_message, m.recu_le, m.cree_le, m.auteur_personne_id, "
        "COALESCE(m.auteur_nom, pe.nom) AS auteur_nom, m.auteur_mail, "
        "m.de_titulaire, m.emetteur, m.sujet_id, m.objet, m.corps_texte "
        "FROM message m JOIN canal c ON c.id=m.canal_id "
        "LEFT JOIN personne pe ON pe.id=m.auteur_personne_id "
        "WHERE " + " AND ".join(conds) + " ORDER BY m.recu_le DESC, m.id DESC LIMIT ?"
    )
    rows = [
        dict(r) for r in depot.tous(con, sql, params + [int(limite)])
        if isinstance(r, dict) and r.get("id") is not None and r.get("canal_id") is not None and r.get("recu_le")
    ]
    if not rows:
        return []

    mids = [int(r["id"]) for r in rows]
    dest_par_msg = {}
    for i in range(0, len(mids), 200):
        morceau = mids[i:i + 200]
        for r in depot.tous(
            con,
            "SELECT message_id, personne_id FROM message_destinataire "
            "WHERE personne_id IS NOT NULL AND message_id IN (%s)" % ",".join("?" * len(morceau)),
            morceau,
        ):
            if isinstance(r, dict) and r.get("message_id") is not None and r.get("personne_id") is not None:
                dest_par_msg.setdefault(int(r["message_id"]), set()).add(int(r["personne_id"]))

    cids_1a1 = sorted({int(r["canal_id"]) for r in rows if r.get("canal_type") == "chat_1a1"})
    membres_par_1a1 = {}
    for i in range(0, len(cids_1a1), 200):
        morceau = cids_1a1[i:i + 200]
        ph = ",".join("?" * len(morceau))
        for r in depot.tous(
            con,
            "SELECT canal_id, personne_id FROM canal_membre "
            "WHERE parti_le IS NULL AND personne_id IS NOT NULL AND canal_id IN (%s) "
            "UNION "
            "SELECT canal_id, auteur_personne_id AS personne_id FROM message "
            "WHERE auteur_personne_id IS NOT NULL AND canal_id IN (%s)" % (ph, ph),
            morceau + morceau,
        ):
            if isinstance(r, dict) and r.get("canal_id") is not None and r.get("personne_id") is not None:
                membres_par_1a1.setdefault(int(r["canal_id"]), set()).add(int(r["personne_id"]))

    for r in rows:
        r["destinataire_personne_ids"] = sorted(dest_par_msg.get(int(r["id"]), ()))
        if r.get("canal_type") == "chat_1a1":
            r["chat_1a1_membre_ids"] = sorted(membres_par_1a1.get(int(r["canal_id"]), ()))
    return rows


def activite_et_fraicheur(con, ctx, canal, personne_ids, sujet_ids, depuis_iso, exclure_message_ids=(),
                          maintenant=None):
    """Cross-channel / same-topic overview + non-blocking collection freshness for `preflight open` and `propose`."""
    if con is None or canal is None or canal.get("type") in activite.CANAUX_EXCLUS:
        return None, None
    maintenant = maintenant or ctx.maintenant()
    titulaires = _titulaire_ids(con)
    pids = [int(i) for i in (personne_ids or ()) if i is not None and int(i) not in titulaires]
    sids = [int(i) for i in (sujet_ids or ()) if i is not None]
    candidats = candidats_activite(con, pids, sids, canal_id=canal["id"], depuis_iso=depuis_iso, post_preflight=False)
    trouves = activite.selectionner_activite(
        candidats, personne_ids=pids, sujet_ids=sids, canal_id=canal["id"],
        depuis_iso=depuis_iso, exclure_message_ids=exclure_message_ids,
        titulaire_ids=titulaires, mode="apercu",
    )
    return activite.presenter_apercu(trouves, p), verifier_fraicheur_collecte(con, ctx, maintenant)


def _cibles_activite_preflight(con, ligne):
    """Target `(personne_ids, sujet_ids, exclure_message_ids)` for a preflight row."""
    titulaires = _titulaire_ids(con)
    dests = ligne.get("destinataires") or []
    pids = sorted({
        int(d["personne_id"]) for d in dests
        if isinstance(d, dict) and d.get("personne_id") is not None and int(d["personne_id"]) not in titulaires
    })
    sids = []
    if ligne.get("sujet_id") is not None:
        sids.append(int(ligne["sujet_id"]))
    mid = ligne.get("message_id")
    if mid is not None and con is not None:
        m_row = depot.un(con, "SELECT sujet_id FROM message WHERE id=?", (mid,))
        if isinstance(m_row, dict) and m_row.get("sujet_id") is not None and int(m_row["sujet_id"]) not in sids:
            sids.append(int(m_row["sujet_id"]))
    exclus = {int(mid)} if mid is not None else set()
    return pids, sids, exclus


def relire_activite_locale(con, ctx, ligne, canal, vus_supplementaires=()):
    """Local SQLite cross-channel & same-topic check after `preflight open` + non-blocking collection freshness."""
    if con is None or canal is None or ligne.get("action") == "agenda" or canal.get("type") in activite.CANAUX_EXCLUS:
        return {"nouveaux": [], "fraicheur": None, "actif": False}
    pids, sids, exclus = _cibles_activite_preflight(con, ligne)
    fraicheur = verifier_fraicheur_collecte(con, ctx, ctx.maintenant())
    if not pids and not sids:
        return {"nouveaux": [], "fraicheur": fraicheur, "actif": True}
    contexte = ligne.get("contexte") or {}
    max_id_ouverture = contexte.get("activite_max_message_id") if isinstance(contexte, dict) else None
    depuis_pf = ligne.get("cree_le")
    vus = set(ligne.get("messages_vus") or ()) | set(vus_supplementaires or ())
    candidats = candidats_activite(
        con, pids, sids, canal_id=canal["id"], depuis_iso=depuis_pf,
        min_id=max_id_ouverture, post_preflight=True,
    )
    nouveaux = activite.selectionner_activite(
        candidats, personne_ids=pids, sujet_ids=sids, canal_id=canal["id"],
        depuis_iso=depuis_pf, exclure_message_ids=exclus,
        mode="post_preflight", max_id_ouverture=max_id_ouverture, vus=vus,
    )
    return {"nouveaux": nouveaux, "fraicheur": fraicheur, "actif": True}


def relire_discussion(con, ctx, ligne, depuis_iso, reponse_a=None):
    """LECTURE à la source, chez le compte du canal (aucune écriture), des messages d'autrui arrivés dans le canal du pre-flight
    depuis `depuis_iso`,
    jamais montrés à l'agent (`ligne["messages_vus"]`), et des messages du titulaire lui-même depuis l'ouverture du
    pre-flight (`du_titulaire`). Rend {"nouveaux": [Message], "du_titulaire": [Message], "avertissement": str|None,
    "ignore": str|None}. Jamais pour le chat de notes du titulaire ni un agenda. Source injoignable, compte inconnu ou
    connecteur sans relecture de conversation : un avertissement (`controle_bouge` en fait un refus d'envoi automatique).
    `reponse_a` (envoi automatique) : l'instant du message auquel on répond ; ajoute `reponses` (`reponses_du_titulaire`),
    la base comptant même quand la source est injoignable."""
    canal_id = ligne.get("canal_id")
    canal = depot.un(con, "SELECT * FROM canal WHERE id=?", (canal_id,)) if canal_id is not None else None
    if canal is not None and canal["ref_externe"] == "mail-nouveau":       # canal pseudo des nouveaux mails (lot N19)
        return {"nouveaux": [], "avertissement": None, "ignore": i18n.t("msg.services_preflight.ignore_new_mail"), "canal": canal}
    if canal is not None and chatpur.est_ref_nouveau(canal["ref_externe"]):  # chat pas encore créé
        return {"nouveaux": [], "avertissement": None, "ignore": i18n.t("msg.services_preflight.ignore_new_chat"), "canal": canal}
    if canal is None or canal["type"] not in CHATS_RELUS + ("conversation_mail",):
        return {"nouveaux": [], "avertissement": None,
                "ignore": canal["type"] if canal else i18n.t("msg.services_preflight.channel_not_found"), "canal": canal}
    def reponses(lus=()):
        return reponses_du_titulaire(con, canal["id"], list(lus), reponse_a) if reponse_a else []

    apres = pf.depuis_pour_relecture(depuis_iso)
    borne = min(apres, reponse_a, key=temps.analyser) if reponse_a else apres
    from . import connecteurs
    try:
        conn, compte = connecteurs.source_du_canal(con, ctx.conf, canal)
        with connecteurs.avec_compte(compte):
            if canal["type"] in CHATS_RELUS:
                lus = conn.lire_chat(canal["ref_externe"], borne, 50)
            else:
                lire = getattr(conn, "lire_conversation", None)
                if lire is None:
                    return {"nouveaux": [], "ignore": None, "reponses": reponses(), "canal": canal,
                            "avertissement": i18n.t("msg.services_preflight.reread_unsupported")}
                lus = [m for m in lire(canal["ref_externe"], borne) if m.get("recu_le") and m["recu_le"] > borne]
    except Exception as e:      # source injoignable, 403, délai, compte inconnu : l'appelant décide
        return {"nouveaux": [], "ignore": None, "reponses": reponses(), "canal": canal,
                "avertissement": i18n.t("msg.services_preflight.reread_failed", erreur=str(e)[:200]
                                        if isinstance(e, ErreurExterne) else type(e).__name__)}
    gids = [m["ref_message"] for m in lus if m.get("ref_message")]
    connus = {}
    for i in range(0, len(gids), 200):
        morceau = gids[i:i + 200]
        for r in depot.tous(con, "SELECT ref_message, cree_le FROM message WHERE ref_message IN (%s)"
                            % ",".join("?" * len(morceau)), morceau):
            connus[r["ref_message"]] = r["cree_le"]
    recents = [m for m in lus if temps.analyser(m["recu_le"]) > temps.analyser(apres)]
    return {"du_titulaire": pf.messages_du_titulaire(lus, ligne["cree_le"], _ids_de_l_agent(con, gids)),
            "nouveaux": pf.messages_a_montrer(recents, connus, depuis_iso, ligne.get("messages_vus")),
            "reponses": reponses(lus), "canal": canal,
            "avertissement": None, "ignore": None}


def noter_montres(con, ligne, nouveaux, maintenant):
    """Enregistre que ces messages ont été montrés à l'agent et que le pre-flight est à reconfirmer."""
    vus = list(ligne.get("messages_vus") or [])
    vus += [m["ref_message"] for m in nouveaux if m["ref_message"] not in vus]
    with depot.transaction(con):
        con.execute("UPDATE preflight SET messages_vus=?, relu_le=?, a_reconfirmer=1 WHERE id=?",
                    (json.dumps(vus), maintenant, ligne["id"]))


def controle_bouge(con, ctx, ligne, depuis_iso, simule=False, reponse_a=None, auto=False):
    """Garde-fou INDICATIF de l'envoi (`envoyer`, `reagir`, `mail …`) : relit la discussion et vérifie en base locale
    l'activité cross-canal (même `person_id`) ou même `sujet_id` arrivée après l'ouverture du pre-flight ; montre les
    nouveaux messages (texte entier, secrets masqués) et exige une reconfirmation. Si le titulaire a écrit lui-même
    dans le fil depuis l'ouverture du pre-flight : ses messages sont montrés et il faut un nouveau pre-flight.
    Fraîcheur de collecte : avertit visiblement si la dernière passe date, sans jamais bloquer.
    Rend {"nouveaux": [présentés], "refus": [...]}. Simulation : relit, rapporte, n'exige rien et n'écrit rien.
    `reponse_a` : l'instant du message auquel un envoi AUTOMATIQUE répond. Si le titulaire a écrit après lui, l'envoi est
    refusé, simulation comprise, et aucun nouveau pre-flight n'y change rien : il devient une proposition.
    Discussion impossible à relire : un envoi automatique (`reponse_a`, ou `auto` quand il ne répond à aucun message) est refusé,
    simulation comprise ; un envoi validé passe, avec un avertissement."""
    rel = relire_discussion(con, ctx, ligne, depuis_iso, reponse_a)
    auto = auto or reponse_a is not None
    if rel["avertissement"]:
        ctx.avertir(rel["avertissement"])
    deja_relus = {
        m["ref_message"]
        for liste in (rel["nouveaux"], rel.get("du_titulaire") or (), rel.get("reponses") or ())
        for m in liste if m.get("ref_message")
    }
    local = relire_activite_locale(con, ctx, ligne, rel.get("canal"), vus_supplementaires=deja_relus)
    if local["fraicheur"]:
        ctx.avertir(local["fraicheur"]["avertissement"])
    tous_nouveaux = list(rel["nouveaux"]) + list(local["nouveaux"])
    montres = pf.presenter_nouveaux(rel["nouveaux"], p) + activite.presenter_bouge(local["nouveaux"], p)
    controle_actif = (rel["ignore"] is None) or local["actif"]
    decision = pf.decision_bouge(bool(ligne.get("a_reconfirmer")) and controle_actif, tous_nouveaux, simule,
                                 rel.get("du_titulaire"))
    reponses = rel.get("reponses") or []
    du_titulaire = pf.presenter_nouveaux(reponses or rel.get("du_titulaire") or [], p)
    refus = []
    if reponses:
        decision = "proposition"
        refus.append({"code": pf.CODE_TITULAIRE, "regle": i18n.t("msg.services_preflight.rule_owner_wrote"),
                      "raison": pf.raison_titulaire(du_titulaire, reponse_auto=True),
                      "messages": [m["ref_message"] for m in du_titulaire]})
    elif auto and rel["avertissement"]:
        decision = "proposition"
        refus.append({"code": pf.CODE_NON_RELUE, "regle": i18n.t("msg.services_preflight.rule_not_reread"),
                      "raison": i18n.t("msg.services_preflight.reread_auto_refused", detail=rel["avertissement"])})
    elif decision == "nouveau_preflight":
        mode_auto = (ligne.get("mode") or {}).get("envoi") == "auto"
        refus.append({"code": pf.CODE_TITULAIRE, "regle": i18n.t("msg.services_preflight.rule_owner_wrote"),
                      "raison": pf.raison_titulaire(du_titulaire, mode_auto),
                      "messages": [m["ref_message"] for m in du_titulaire]})
    if decision == "montrer":
        noter_montres(con, ligne, tous_nouveaux, ctx.maintenant())
        refus.append({"code": pf.CODE_BOUGE, "regle": i18n.t("msg.services_preflight.rule_moved"),
                      "raison": pf.raison_bouge(montres), "messages": [m["ref_message"] for m in montres]})
    elif decision == "reconfirmer":
        refus.append({"code": pf.CODE_BOUGE, "regle": i18n.t("msg.services_preflight.rule_moved"),
                      "raison": pf.raison_bouge(None, True)})
    return {"nouveaux": montres + du_titulaire, "refus": refus, "decision": decision}


# ====================================================================== membres confirmés

def membres_a_confirmer(con, canal, action):
    """Vrai pour un pre-flight: action message ou réaction sur un chat de groupe RÉEL sans garde
    `membres_exacts` — ses membres y sont relus à Graph, montrés, puis liés à la confirmation (empreinte). Le Canal
    automatique (garde : chemin strict inchangé) et les canaux pseudo d'/59 (chat pas encore créé : membres
    contrôlés par le connecteur à la création) restent hors de ce chemin."""
    return (action in ("message", "reaction") and canal is not None and canal["type"] == "chat_groupe"
            and not chatpur.est_ref_nouveau(canal["ref_externe"])
            and not depot.un(con, "SELECT 1 FROM canal_garde WHERE canal_id=? AND type='membres_exacts' "
                                  "AND valide_au IS NULL", (canal["id"],)))


def lire_membres_groupe(ctx, canal, con=None):
    """membres d'un chat de groupe relus au connecteur (lecture seule), même forme qu'à l'envoi
    (`services_envoi.membres_vus_depuis_connecteur`). Rend (liste ou None si illisible, avertissement ou None) : jamais
    bloquant ici, la confirmation et l'envoi refusent sans eux."""
    from . import connecteurs
    from .services_envoi import connecteur_du_canal, membres_vus_depuis_connecteur
    try:
        conn, compte = connecteur_du_canal(con, ctx, canal)
        with connecteurs.avec_compte(compte):
            return membres_vus_depuis_connecteur(conn.membres_chat(canal["ref_externe"])), None
    except ErreurExterne as e:
        return None, i18n.t("msg.services_preflight.members_not_read", erreur=e)


# ====================================================================== résolutions

def trouver_canal(con, ref):
    """Canal par id, identifiant externe exact (48:notes), sinon titre EXACT ; un doute est une erreur."""
    ref = str(ref).strip()
    if ref.isdigit():
        r = depot.un(con, "SELECT * FROM canal WHERE id=?", (int(ref),))
        if r:
            return r
    rs = depot.tous(con, "SELECT * FROM canal WHERE ref_externe=?", (ref,)) or \
        depot.tous(con, "SELECT * FROM canal WHERE titre=?", (ref,))
    if not rs:
        raise ErreurUsage(i18n.m("msg.services_preflight.channel_unknown", ref=ref), code="canal_introuvable")
    if len(rs) > 1:
        raise ErreurUsage(i18n.t("msg.services_preflight.channel_ambiguous", ref=ref, n=len(rs),
                                 ids=", ".join(str(x["id"]) for x in rs)), code="reference_ambigue")
    return rs[0]


def trouver_sujet(con, ref):
    """(sujet ou None, texte). Slug ou libellé exact -> sujet connu ; sinon texte libre."""
    texte = str(ref or "").strip()
    s = depot.un(con, "SELECT * FROM sujet WHERE slug=?", (texte,)) or \
        depot.un(con, "SELECT * FROM sujet WHERE lower(libelle)=lower(?)", (texte,))
    return s, (s["slug"] if s else texte)


def action_par_defaut(canal_type):
    return {"conversation_mail": "mail", "agenda": "agenda"}.get(canal_type, "message")


# ====================================================================== contexte rendu

def _personne(con, pe, style_res):
    v = depot.un(con, "SELECT * FROM v_index WHERE personne_id=?", (pe["id"],)) or {}
    conf = depot.un(con, "SELECT niveau, raison, source FROM confiance WHERE personne_id=? AND valide_au IS NULL "
                         "ORDER BY id DESC LIMIT 1", (pe["id"],))
    incertains = depot.tous(con, "SELECT attribut, valeur, source FROM fait_personne WHERE personne_id=? AND "
                                 "valide_au IS NULL AND source IN ('suppose','deduit') ORDER BY attribut", (pe["id"],))
    notes = depot.tous(con, "SELECT texte FROM note WHERE objet_table='personne' AND objet_id=? AND valide_au IS NULL "
                            "ORDER BY id DESC LIMIT 5", (pe["id"],))
    sortie = {"id": pe["id"], "slug": pe["slug"], "nom": pe["nom"], "est_titulaire": bool(pe["est_titulaire"]),
              "fonction": v.get("fonction"), "organisation": v.get("organisation"),
              "confiance": conf["niveau"] if conf else None,
              "confiance_detail": ({"raison": conf["raison"], "source": conf["source"]} if conf else None),
              **faits_dits_destinataire(con, pe),
              "faits_non_certains": ["%s=%s (%s)" % (f["attribut"], f["valeur"], f["source"]) for f in incertains],
              "derniere_interaction": p(v.get("derniere_interaction")),
              "notes": [apercu(n["texte"], 300) for n in notes],
              "style_validation": style_res["validation"] if style_res else None}
    return sortie


def _style(pe, res, hist=None):
    s = res["style"]
    portee = res.get("portee", "aucune")
    usage = i18n.t({"valide": "msg.services_preflight.style_valid",
                    "non_validee": "msg.services_preflight.style_hypothesis",
                    "aucun": "msg.services_preflight.style_none"}[res["validation"]])
    if portee == "defaut" and res["validation"] != "aucun":
        usage = i18n.t("msg.services_preflight.style_default", nom=pe["nom"]) + usage
    elif portee == "groupe" and res["validation"] != "aucun":
        usage = i18n.t("msg.services_preflight.style_group", nom=pe["nom"]) + usage
    sortie = {"personne": pe["nom"], "validation": res["validation"], "portee": portee, "lignes": res["lignes_utilisees"],
              "tutoiement": s["tutoiement"], "registre": s["registre"], "longueur": s["longueur"], "emojis": s["emojis"],
              "ouverture": s["ouverture"], "cloture": s["cloture"], "langue": s["langue"], "notes": s["notes"],
              "exemples": s["exemples"], "confiance": s["confiance"],
              "usage": usage}
    if hist:
        sortie["historique"] = hist
    return sortie


def _mode(con, ctx, canal, pids, sujet_id, mail=False):
    """Mode de la matrice (filtré par espace/compte/outil du canal). `mail` (lot N19) : le défaut système
    `conversation_mail -> jamais` est écarté ; seule une règle plus spécifique peut encore dire `jamais`."""
    inter = [{"personne_id": i, "groupes": sr.groupes_de(con, i)} for i in pids] or [{"personne_id": None, "groupes": []}]
    matrice = sr.charger_matrice(con, ctx.maintenant())
    esp_id, cpt_id, outil = canal.get("espace_id"), canal.get("compte_id"), canal.get("outil")
    matrice = [
        r for r in matrice
        if (r.get("espace_id") is None or esp_id is None or r["espace_id"] == esp_id)
        and (r.get("compte_id") is None or cpt_id is None or r["compte_id"] == cpt_id)
        and (not r.get("outil") or not outil or r["outil"] == outil)
    ]
    mode = regles.resoudre_mode(regles.sans_defaut_mail(matrice) if mail else matrice, {
        "canal_id": canal["id"], "canal_type": canal["type"], "sujet_id": sujet_id, "interlocuteurs": inter})
    mode["explication"] = list(mode["explication"])
    if mail or canal["type"] == "conversation_mail":
        mode = regles.sans_marque_mail(mode)
    if canal["type"] == "notes" and mode["marque"] != "marquee":
        mode["marque"] = "marquee"
        mode["texte_marque"] = None
        mode["explication"].append(i18n.t("msg.services_preflight.notes_tag_enforced", marque=regles.MARQUE_PAR_DEFAUT))
    if sujet_id is not None:
        mode["explication"].append(i18n.m("msg.services_preflight.topic_declared_note"))
    return mode


def _mandat(con, mode):
    if not mode.get("mandat_id"):
        return None
    m = depot.un(con, "SELECT id, titre, engagement, parole_id, expire_le, supervision FROM mandat WHERE id=?",
                 (mode["mandat_id"],))
    if not m:
        return None
    return {"id": m["id"], "titre": m["titre"], "engagement": bool(m["engagement"]), "expire_paris": p(m["expire_le"]),
            "parole": _parole_ligne(con, m["parole_id"]), "supervision": m["supervision"]}


def engagement_du_mandat(con, mode):
    """Vrai si un mandat actif correspondant au contexte porte le champ `engagement` (sauf mode `jamais`)."""
    if not mode or mode.get("envoi") == "jamais":
        return False
    mid = mode["engagement_mandat_id"] if "engagement_mandat_id" in mode else mode.get("mandat_id")
    if not mid:
        return False
    m = depot.un(con, "SELECT engagement FROM mandat WHERE id=? AND etat='actif'", (mid,))
    return bool(m and m["engagement"])


def implication_mode(mode):
    return i18n.t({"auto": "msg.services_preflight.mode_auto",
                   "proposition": "msg.services_preflight.mode_proposal",
                   "jamais": "msg.services_preflight.mode_never"}[mode["envoi"]])


# ====================================================================== commandes

def _qualification_a_chaud_active(conf, espace_slug=None):
    """Vrai si la qualification à chaud est bloquante pour cet espace (ou globalement dans `[preflight]`)."""
    def _vrai(v):
        return str(v or "").strip().lower() in ("1", "true", "oui", "yes", "on")
    if espace_slug and conf.has_option("espace.%s" % espace_slug, "qualification_a_chaud"):
        return _vrai(conf.get("espace.%s" % espace_slug, "qualification_a_chaud"))
    return _vrai(conf.get("preflight", "qualification_a_chaud", fallback="0"))


def _evaluer_qualification(con, ctx, canal, personnes, fiches, sujet_info, mail, sujet_par_defaut):
    """Construit le bloc `qualification_requise` via le module pur `noyau/qualification.py` (ou None si rien à qualifier)."""
    from .noyau import qualification as qual_pur
    esp_row = depot.un(con, "SELECT slug, categorie FROM espace WHERE id=?", (canal.get("espace_id"),)) \
        if canal.get("espace_id") else None
    esp_slug = esp_row["slug"] if esp_row else None
    esp_cat = esp_row["categorie"] if esp_row else None
    adresses_tit = [a for a in (depot.reglage(con, "adresses_titulaire", "") or "").split(",") if a]
    nom_tit = depot.reglage(con, "titulaire_nom")

    pe_par_id = {x["id"]: x for x in personnes}
    fiches_enrichies = []
    pids_vus = set()
    for f in fiches:
        pid = f["id"]
        pids_vus.add(pid)
        pe = pe_par_id.get(pid) or {}
        faits = depot.tous(con, "SELECT attribut, valeur FROM fait_personne WHERE personne_id=? AND valide_au IS NULL", (pid,))
        mails = [r["valeur"] for r in depot.tous(
            con, "SELECT valeur FROM identite WHERE personne_id=? AND type='mail' AND valide_au IS NULL", (pid,))]
        fiches_enrichies.append(dict(f, nature=pe.get("nature"), faits=faits, adresses=mails))

    # Destinataires mail bruts sans fiche personne en base
    if mail is not None:
        from . import services_mail as sm
        for d in sm.pids_et_destinataires(mail)[1]:
            if d.get("personne_id") is None or d["personne_id"] not in pids_vus:
                fiches_enrichies.append({
                    "id": d.get("personne_id"),
                    "slug": d["adresse"],
                    "nom": d.get("nom") or d["adresse"],
                    "adresse": d["adresse"],
                    "adresses": [d["adresse"]],
                    "est_titulaire": False,
                    "nature": "humain",
                    "confiance": None,
                    "faits": [],
                    "style_validation": None,
                })

    return qual_pur.evaluer_qualification(
        fiches_enrichies,
        sujet_info,
        adresses_titulaire=adresses_tit,
        nom_titulaire=nom_tit,
        categorie_espace=esp_cat,
        espace_slug=esp_slug,
        sujet_par_defaut=sujet_par_defaut,
    ), esp_slug


def cmd_ouvrir(con, args, ctx):
    nouveau_chat = None
    if not args.get("canal") and not args.get("message") and args.get("action") == "message":
        # premier message à une personne : son chat à deux connu, sinon un canal pseudo (le chat Teams n'est
        # créé qu'à l'envoi)
        from . import services_chat
        nouveau_chat = services_chat.preparer_ouverture(con, ctx, args)
        args = dict(args, canal=str(nouveau_chat["canal"]["id"]))
    canal = trouver_canal(con, args["canal"]) if args.get("canal") else None
    message = trouver(con, "message", args["message"], "message") if args.get("message") else None
    if message:       # le canal se déduit du message ; un --canal donné doit être le sien
        canal_message = depot.un(con, "SELECT * FROM canal WHERE id=?", (message["canal_id"],))
        if canal is None:
            canal = canal_message
            args = dict(args, canal=str(canal["id"]))
        elif canal["id"] != canal_message["id"]:
            raise ErreurUsage(i18n.t("msg.services_preflight.channel_mismatch", canal=canal["id"], message=message["id"],
                                     canal_message=canal_message["id"]))
    action = args.get("action") or ("mail" if args.get("mail_operation") else (action_par_defaut(canal["type"]) if canal else None))
    mail = None
    if args.get("mail_operation"):       # lot N19 : transférer, répondre par mail, créer un mail (destinataires EXACTS)
        if action != "mail":
            raise ErreurUsage(i18n.t("msg.services_preflight.mail_operation_needs_action"))
        from . import services_mail as sm
        mail = sm.preparer_ouverture(con, ctx, args, message, canal)
        canal = mail["canal"]
        message = mail["message"]
        args = dict(args, canal=str(canal["id"]), destinataire=[x["adresse"] for x in sm.pids_et_destinataires(mail)[1]])
    elif action == "mail" and (args.get("to") or args.get("cc") or args.get("bcc") or args.get("joindre") or args.get("inline")):
        raise ErreurUsage(i18n.t("msg.services_preflight.mail_options_need_operation"))
    images_message, colonne_images = [], None
    if args.get("inline") and mail is None:      # visum#113 : images dans un message Teams, lues et montrées ici
        if action != "message":
            raise ErreurUsage(i18n.t("msg.services_preflight.inline_needs_message_or_mail"))
        from . import services_envoi as se_images
        conn_open, _ = se_images.connecteur_du_canal(con, ctx, canal) if canal is not None else (None, None)
        images_message, colonne_images = se_images.images_pour_preflight(ctx, args["inline"], conn=conn_open)
    agenda = None
    sujet_par_defaut = False
    if action == "agenda":       # lot N10 : écriture d'agenda (canal, destinataires et engagement se déduisent de l'action)
        from . import services_agenda as sa
        agenda = sa.preparer_ouverture(con, ctx, args)
        canal = canal or agenda["canal"]
        sujet_par_defaut = not args.get("sujet")
        args = dict(args, canal=args.get("canal") or str(canal["id"]),
                    destinataire=args.get("destinataire") or agenda["destinataires_defaut"],
                    sujet=args.get("sujet") or ("agenda : %s" % agenda["operation"]))
        if args.get("engagement") == "non" and agenda["analyse"]["engagement"]["requis"] == "oui":
            raise Refus("engagement_sous_declare",
                        i18n.t("msg.services_preflight.agenda_commitment_undeclared",
                               raison=agenda["analyse"]["engagement"]["raison"]),
                        i18n.t("preflight.engagement_regle"))
    sujet, sujet_texte = trouver_sujet(con, args.get("sujet"))
    erreurs, avertissements = pf.valider_declaration({
        "canal": args.get("canal"), "destinataires": args.get("destinataire"), "sujet": args.get("sujet"),
        "engagement": args.get("engagement"), "action": action, "message": args.get("message"),
        "sujet_connu": (sujet is not None) if str(args.get("sujet") or "").strip() else None})
    if erreurs:
        raise ErreurUsage(i18n.t("msg.services_preflight.incomplete_declaration", erreurs=i18n.sep_liste().join(erreurs))
                          + "\n" + pf.rappel_engagement())
    if canal["type"] not in TYPE_CANAL_DE[action]:
        raise ErreurUsage(i18n.t("msg.services_preflight.action_wrong_channel_type", action=action, type=canal["type"],
                                 attendu=", ".join(TYPE_CANAL_DE[action])))
    if message and message["canal_id"] != canal["id"]:
        raise ErreurUsage(i18n.t("msg.services_preflight.message_not_in_channel", message=message["id"], canal=canal["id"]))
    if action == "reaction" and not message["ref_message"]:
        raise ErreurUsage(i18n.t("msg.services_preflight.message_without_remote_id", message=message["id"]))
    personnes, vus = [], set()
    if mail is not None:       # destinataires déjà résolus en adresses exactes (personnes connues rattachées)
        for ligne in sm.pids_et_destinataires(mail)[1]:
            if ligne["personne_id"] is not None and ligne["personne_id"] not in vus:
                vus.add(ligne["personne_id"])
                personnes.append(depot.un(con, "SELECT * FROM personne WHERE id=?", (ligne["personne_id"],)))
    else:
        for ref in args["destinataire"]:
            pe = resoudre_personne(con, ref, None, exact=True)
            if pe["id"] not in vus:
                vus.add(pe["id"])
                personnes.append(pe)
    pids = [x["id"] for x in personnes if not x["est_titulaire"]]
    if not pids and action == "message" and mail is None and agenda is None:
        pids = [x["id"] for x in personnes]
    sujet_id = sujet["id"] if sujet else None

    mode = _mode(con, ctx, canal, agenda["pids_mode"] if agenda is not None else pids, sujet_id, mail=mail is not None)
    if action == "message":
        explicite = message and (message["sujet_id"] if message["sujet_source"] == "explicite" else None)
        mode = sr.en_reponse(con, mode, canal, message, *((explicite,) if message else ()))
    if mail is not None and mode["envoi"] == "auto":
        mode["envoi"] = "proposition"
        mode["explication"].append(i18n.t("msg.services_preflight.mail_never_auto"))
    if agenda is not None:
        from .noyau import agenda as ag
        mode = ag.mode_agenda(mode, agenda["analyse"]["engagement"]["requis"], agenda["operation"], agenda["evenement"])
    refus = pf.controler_engagement(args["engagement"], engagement_du_mandat(con, mode), envoi=mode["envoi"])
    accord_attendu = bool(refus) and pf.engagement_sur_accord(action, mode["envoi"], mail and mail["operation"])
    if refus and not accord_attendu:
        raise Refus(refus[0]["code"], refus[0]["raison"], refus[0]["regle"], refus=refus)

    reels = [] if mail is not None else \
        [i["personne_id"] for i in sr.interlocuteurs(con, canal, message) if i["personne_id"] is not None]
    nom = lambda i: depot.un(con, "SELECT nom FROM personne WHERE id=?", (i,))["nom"]
    ecart = {"en_trop": [nom(i) for i in pids if reels and i not in reels],
             "manquants": [nom(i) for i in reels if i not in pids]} if reels else {}
    dossiers = depot.tous(con, """SELECT DISTINCT d.id, d.titre, d.etat, d.ne_jamais_relancer FROM dossier d
        LEFT JOIN dossier_personne dp ON dp.dossier_id=d.id WHERE d.etat NOT IN ('clos','abandonne') AND
        (dp.personne_id IN (%s) OR d.sujet_id IS ?) ORDER BY d.id""" % (",".join("?" * len(pids)) or "NULL"),
                          list(pids) + [sujet_id if sujet_id is not None else -1])
    styles, fiches = [], []
    for pe in personnes:
        res = None
        if not pe["est_titulaire"]:
            res = ss.resoudre_pour(con, pe["id"], canal["id"], None, sujet_id)
            styles.append(_style(pe, res, historique_style(con, res["lignes_utilisees"])))
        fiches.append(_personne(con, pe, res))
    garde = {x["type"] for x in depot.tous(con, "SELECT type FROM canal_garde WHERE canal_id=? AND valide_au IS NULL",
                                           (canal["id"],))}
    # un groupe sans garde montre ses membres relus (le titulaire doit voir à qui l'on répond avant de
    # valider ; l'empreinte se lie à la confirmation)
    a_confirmer = membres_a_confirmer(con, canal, action)
    membres_discussion = avertissement_membres = None
    if a_confirmer:
        membres_discussion, avertissement_membres = lire_membres_groupe(ctx, canal, con=con)
        if avertissement_membres:
            ctx.avertir(avertissement_membres)
    alertes, a_demander = pf.assembler_alertes(
        mode, sujet, None if sujet else sujet_texte, fiches, dossiers, message, "mail_op" if mail is not None else action,
        canal["type"], ecart,
        depot.reglage(con, "auto_suspendu", "0") == "1", garde)
    if message is not None and action in ("message", "mail"):       # le titulaire a déjà réagi à ce message
        from .services_envoi import phrase_reactions, reactions_titulaire
        reac = reactions_titulaire(con, [message["id"]])
        if reac:
            alertes = [{"code": "reaction_du_titulaire", "gravite": "attention",
                        "texte": i18n.t("msg.services_preflight.owner_already_reacted",
                                        reactions=phrase_reactions(reac))}] + list(alertes)
        from .services_etat import ligne_images                     # images collées du message d'origine
        ligne = ligne_images(depot.tous(con, "SELECT id FROM piece WHERE genre='image' AND message_id=?",
                                        (message["id"],)))
        if ligne:
            alertes = [{"code": "images_message", "gravite": "info",
                        "texte": i18n.t("msg.services_preflight.message_has_images", message=message["id"],
                                        images=ligne)}] + list(alertes)
    if agenda is not None:
        if sujet_par_defaut:      # le sujet « agenda : <opération> » est un repère, pas un sujet à cadrer
            alertes = [x for x in alertes if x["code"] != "sujet_a_cadrer"]
            question_repere = i18n.t("preflight.demander_sujet", sujet=sujet_texte)
            a_demander = [x for x in a_demander if x != question_repere]
        alertes = alertes + [x for x in agenda["analyse"]["alertes"]]
        a_demander = a_demander + agenda["analyse"]["a_demander"]
        ordre = {"bloquant": 0, "attention": 1, "info": 2}
        alertes.sort(key=lambda x: ordre[x["gravite"]])
    if accord_attendu:      # the text commits the owner: it may be prepared, the send will need their agreement
        alertes = [x for x in alertes if x["gravite"] == "bloquant"] + [
            pf.alerte_accord(mail)] + [x for x in alertes if x["gravite"] != "bloquant"]
    for a in avertissements:
        ctx.avertir(a)
    if mail is not None:
        for a in mail["avertissements"]:
            ctx.avertir(a)
    maintenant = ctx.maintenant()
    activite_bloc = fraicheur_bloc = None
    activite_max_id = None
    if action != "agenda" and canal["type"] not in activite.CANAUX_EXCLUS:
        sujets_activite = [x for x in dict.fromkeys((sujet_id, message.get("sujet_id") if message else None))
                           if x is not None]
        est_pseudo = canal["ref_externe"] == "mail-nouveau" or chatpur.est_ref_nouveau(canal["ref_externe"])
        if message is not None:
            depuis_act = message["recu_le"]
        elif not est_pseudo:
            depuis_act = dernier_recu_du_canal(con, canal["id"]) or activite.depuis_fenetre_recente(maintenant)
        else:
            depuis_act = activite.depuis_fenetre_recente(maintenant)
        activite_bloc, fraicheur_bloc = activite_et_fraicheur(
            con, ctx, canal, pids, sujets_activite, depuis_act,
            {message["id"]} if message else set(), maintenant=maintenant,
        )
        activite_max_id = max_message_id(con)
        if activite_bloc is not None:
            alertes = list(alertes) + [{
                "code": "activite_externe",
                "gravite": "attention",
                "texte": activite.texte_alerte_activite(activite_bloc),
            }]
        if fraicheur_bloc is not None:
            ctx.avertir(fraicheur_bloc["avertissement"])
            alertes = list(alertes) + [{
                "code": "collecte_obsolete",
                "gravite": "attention",
                "texte": fraicheur_bloc["avertissement"],
            }]
        if activite_bloc is not None or fraicheur_bloc is not None:
            ordre = {"bloquant": 0, "attention": 1, "info": 2}
            alertes.sort(key=lambda x: ordre[x["gravite"]])
    expire = pf.calculer_expiration(maintenant)
    mandat = _mandat(con, mode)
    sortie_mode = {"envoi": mode["envoi"], "implication": mode.get("sur_accord") or implication_mode(mode), "marque": mode["marque"],
                   "texte_marque": (mode.get("texte_marque") or regles.MARQUE_PAR_DEFAUT) if mode["marque"] == "marquee" else None,
                   "marque_regle": i18n.t("msg.services_preflight.tag_rule_marked",
                                          marque=mode.get("texte_marque") or regles.MARQUE_PAR_DEFAUT)
                   if mode["marque"] == "marquee" else i18n.t("msg.services_preflight.tag_rule_ninja"),
                   "mandat": mandat, "regle_mode": mode.get("regle_mode_id"), "explication": mode["explication"]}
    espace_id = canal.get("espace_id")
    compte_id = canal.get("compte_id")
    sujet_info = {"slug": sujet["slug"], "libelle": sujet["libelle"], "perimetre": sujet["perimetre"]} if sujet \
        else {"texte_libre": sujet_texte, "a_cadrer": True}
    qualif_bloc, esp_slug_qualif = _evaluer_qualification(
        con, ctx, canal, personnes, fiches, sujet_info, mail, sujet_par_defaut,
    )
    qualif_differee = False
    if qualif_bloc is not None and _qualification_a_chaud_active(ctx.conf, esp_slug_qualif):
        if args.get("qualifier_plus_tard"):
            qualif_differee = True
            ctx.avertir(i18n.t("msg.services_preflight.qualification_deferred",
                               n=len(qualif_bloc["personnes_a_qualifier"]),
                               sujet=i18n.t("msg.services_preflight.plus_new_topic") if qualif_bloc.get("sujet_a_cadrer") else ""))
        else:
            n_p = len(qualif_bloc["personnes_a_qualifier"])
            has_s = qualif_bloc.get("sujet_a_cadrer") is not None
            raison = i18n.t("msg.services_preflight.qualification_required", quoi=" + ".join(
                x for x in (i18n.t("msg.services_preflight.n_contacts", n=n_p) if n_p else None,
                            i18n.t("msg.services_preflight.new_topic") if has_s else None) if x))
            regle_qualif = i18n.t("msg.services_preflight.rule_qualification")
            raise Refus("qualification_requise", raison, regle_qualif, refus=[{
                "code": "qualification_requise",
                "raison": raison,
                "regle": regle_qualif,
                "qualification_requise": qualif_bloc,
            }])
    savoir, montrees = services_brief.a_savoir(
        con, ctx, ("writing", "meeting") if action == "agenda" else ("writing",),
        services_brief.situation(con, pids, canal, sujet_id, message, espace_id, [d["id"] for d in dossiers]),
        a_trier=True, utile=False, a_verifier=False)
    contexte = {
        "action": action, "canal": {"id": canal["id"], "titre": canal["titre"], "type": canal["type"],
                                    "compte_id": compte_id, "espace_id": espace_id, "outil": canal.get("outil")},
        "compte_id": compte_id, "espace_id": espace_id,
        "sujet": sujet_info,
        "engagement": args["engagement"],
        "style": styles, "a_savoir": savoir,
        "dossiers": [{"id": d["id"], "titre": d["titre"], "etat": d["etat"], "ne_jamais_relancer": bool(d["ne_jamais_relancer"])}
                     for d in dossiers],
        "alertes": alertes, "a_demander_au_titulaire": a_demander,
    }
    if agenda is not None:
        contexte["agenda"] = agenda["contexte"]
    if nouveau_chat is not None:
        contexte["nouveau_chat"] = nouveau_chat["rendu"]
    if a_confirmer:
        contexte["membres_chat"] = membres_discussion
    if activite_bloc is not None:
        contexte["activite_externe"] = activite_bloc
    if fraicheur_bloc is not None:
        contexte["fraicheur_collecte"] = fraicheur_bloc
    if activite_max_id is not None:
        contexte["activite_max_message_id"] = activite_max_id
    destinataires = [{"personne_id": x["id"], "nom": x["nom"]} for x in personnes]
    colonnes_mail = {}
    if mail is not None:
        destinataires = [{"personne_id": x["personne_id"], "nom": x["nom"], "adresse": x["adresse"]}
                         for x in sm.pids_et_destinataires(mail)[1]]
        colonnes_mail = sm.donnees_pf(mail)
    elif colonne_images:
        colonnes_mail = {"pieces_jointes": colonne_images}
    with depot.transaction(con):
        con.execute("UPDATE preflight SET etat='expire' WHERE etat IN ('ouvert','confirme') AND expire_le<=?", (maintenant,))
        pid = depot.inserer(con, "preflight", {
            "expire_le": expire, "action": action, "canal_id": canal["id"],
            "compte_id": compte_id, "espace_id": espace_id,
            "destinataires": json.dumps(destinataires, ensure_ascii=False), "sujet_id": sujet_id,
            "sujet_texte": sujet_texte, "engagement": args["engagement"], "message_id": message["id"] if message else None,
            "evenement_id": agenda["evenement"]["id"] if agenda and agenda["evenement"] else None,
            "contexte": json.dumps(dict(contexte, mode=sortie_mode), ensure_ascii=False, default=str),
            "mode": json.dumps(mode, ensure_ascii=False, default=str), "etat": "ouvert", "par": ctx.par,
            "cree_le": maintenant, **colonnes_mail})
        dettes = services_qualification.enregistrer_ouverture(con, pid, qualif_bloc, espace_id, maintenant) \
            if qualif_bloc is not None and args.get("qualifier_plus_tard") else []
    for d in dettes:
        if d["type"] == "personne":
            n = services_qualification.usages_precedents_contact(con, d["personne_id"], d["identifiant"])
            if n >= 1:
                ctx.avertir(i18n.m("msg.qualification.already_deferred", nom=d["libelle"] or d["identifiant"], n=n))
    services_brief.tracer(con, ctx, montrees, services_brief.proposition_du_message(con, message))
    en_tete = {}
    if mail is not None:       # lot N19 : la liste EXACTE des destinataires et les alertes de domaine d'abord
        en_tete = {"mail": sm.rendu_ouverture(mail)}
    marque_calculee = {} if agenda is not None else {
        "marque_calculee": regles.phrase_marque(mode["marque"], mode.get("texte_marque"), mail=mail is not None or canal["type"] == "conversation_mail")}
    return {**marque_calculee, **en_tete, "rappel": pf.rappel_engagement(), "reference": libelle_reference(pid), "expire_paris": p(expire),
            "valide_minutes": pf.DUREE_MINUTES, "action": action,
            "canal": "%s (#%s, %s)" % (canal["titre"] or canal["ref_externe"], canal["id"], i18n.valeur(canal["type"])),
            "destinataires": [x["nom"] for x in destinataires], "sujet": sujet_texte,
            "engagement": args["engagement"], "mode": sortie_mode, "style": contexte["style"],
            "a_savoir": savoir,
            "dossiers": contexte["dossiers"], "alertes": alertes, "a_demander_au_titulaire": a_demander,
            **({"activite_externe": activite_bloc} if activite_bloc is not None else {}),
            **({"fraicheur_collecte": fraicheur_bloc} if fraicheur_bloc is not None else {}),
            **({"qualification_requise": qualif_bloc} if qualif_bloc is not None else {}),
            **({"qualification_differee": True} if qualif_differee else {}),
            **({"membres_discussion": membres_discussion} if a_confirmer else {}),
            **({"agenda": contexte["agenda"]} if agenda is not None else {}),
            **({"nouveau_chat": nouveau_chat["rendu"]} if nouveau_chat is not None else {}),
            **({"images_en_ligne": se_images.public_images(images_message)} if images_message else {}),
            "etape_suivante": i18n.m("msg.services_preflight.next_step_agenda", ref=libelle_reference(pid))
            if agenda is not None else
            i18n.m("msg.services_preflight.next_step_mail", ref=libelle_reference(pid),
                   operation=i18n.nom_en("commands", mail["operation"])) if mail is not None else
            i18n.m("msg.services_preflight.next_step_message", ref=libelle_reference(pid))}


def _texte(args):
    if args.get("texte") is not None and args.get("fichier"):
        raise ErreurUsage(i18n.t("msg.services_preflight.text_or_file"))
    if args.get("fichier"):
        from . import services_mail
        try:
            return services_mail.lire_texte_fichier(args["fichier"])
        except (OSError, ValueError) as e:
            raise ErreurUsage(i18n.t("msg.services_preflight.file_unreadable", erreur=e))
    return args.get("texte") or ""


def cmd_confirmer(con, args, ctx):
    from . import i18n
    ligne = charger(con, args["reference"])
    if ligne is None:
        raise ErreurUsage(i18n.t("erreur.preflight.introuvable", ref=args["reference"]), code="preflight_introuvable")
    maintenant = ctx.maintenant()
    etat = pf.etat_effectif(ligne, maintenant)
    if etat not in ("ouvert", "confirme"):
        raise Refus({"expire": "preflight_expire", "consomme": "preflight_deja_utilise"}.get(etat, "preflight_non_confirme"),
                    i18n.t("refus.preflight.non_confirmable", ref=libelle_reference(ligne["id"]), etat=etat),
                    i18n.t("regle.preflight"))
    bloquantes = [a for a in (ligne["contexte"] or {}).get("alertes", []) if a["gravite"] == "bloquant"]
    if bloquantes:
        details = i18n.sep_liste().join(a["texte"] for a in bloquantes)
        raise Refus("preflight_alerte_bloquante", i18n.t("refus.preflight.alerte_bloquante", details=details),
                    i18n.t("regle.preflight"),
                    refus=[{"code": "preflight_alerte_bloquante:" + a["code"], "raison": a["texte"],
                            "regle": i18n.t("regle.preflight")} for a in bloquantes])
    refus = pf.controler_engagement(ligne["engagement"], engagement_du_mandat(con, ligne["mode"] or {}),
                                    envoi=(ligne["mode"] or {}).get("envoi"))
    if refus and not pf.engagement_sur_accord(ligne["action"], (ligne["mode"] or {}).get("envoi"), ligne.get("mail_operation")):
        raise Refus(refus[0]["code"], refus[0]["raison"], refus[0]["regle"], refus=refus)
    texte = pf.normaliser_texte(_texte(args))
    if ligne["action"] == "reaction":
        try:
            reaction = registre.capacite("valider_reaction")(texte)
        except ValueError as e:
            raise ErreurUsage(i18n.t("erreur.preflight.reaction_texte", detail=e))
        texte = pf.texte_de_reaction(reaction, bool(args.get("retirer")))
    elif ligne["action"] == "agenda":
        if not texte.startswith("agenda:"):
            raise ErreurUsage(i18n.t("erreur.preflight.agenda_texte", ref=libelle_reference(ligne["id"])))
    elif not texte:
        raise ErreurUsage(i18n.t("erreur.preflight.texte_vide"))
    elif ligne.get("mail_operation") is None and (args.get("objet") or args.get("joindre") or
                                                  (args.get("inline") and ligne["action"] != "message")):
        raise ErreurUsage(i18n.t("erreur.preflight.mail_options"))
    else:
        from .services_envoi import avertissements_texte
        for w in avertissements_texte(texte):
            ctx.avertir(w)
        mode = ligne["mode"] or {}
        if mode.get("marque") != "marquee" and texte.startswith(regles.MARQUE_PAR_DEFAUT):
            raise Refus("marque_manuelle",
                        i18n.t("refus.preflight.marque_manuelle", marque=regles.MARQUE_PAR_DEFAUT),
                        i18n.t("regle.marque_manuelle"))
    contournes, codes_inconnus = contenu.normaliser_contournements(args.get("malgre_contenu"))
    if codes_inconnus:
        raise ErreurUsage(i18n.t("msg.content.unknown_override",
                                 codes=", ".join(codes_inconnus),
                                 valid=", ".join(contenu.CODES_BLOQUANTS)))
    contexte = ligne["contexte"] or {}
    if args.get("vu"):
        contexte["vu_par_l_agent"] = args["vu"]
    canal_pf = depot.un(con, "SELECT * FROM canal WHERE id=?", (ligne["canal_id"],))
    from . import services_envoi
    conn_pf = (services_envoi.connecteur_du_canal(con, ctx, canal_pf)[0]
               if canal_pf is not None and ligne["action"] == "message" and not ligne.get("mail_operation") else None)
    texte_brut_pf = conn_pf is not None and getattr(conn_pf, "TEXTE_BRUT", False) is True
    content_check = None
    content_overrides = []
    if ligne["action"] in ("message", "mail"):
        canal_type = (canal_pf["type"] if canal_pf is not None else None) or (contexte.get("canal") or {}).get("type")
        cible = (contenu.CIBLE_TEXTE_BRUT if texte_brut_pf else contenu.cible_de(
            canal_type,
            mail_operation=bool(ligne.get("mail_operation")) if ligne["action"] == "mail" else None,
        ))
        mode_pf = ligne["mode"] or {}
        marque_eff = mode_pf.get("texte_marque") if mode_pf.get("marque") == "marquee" else None
        content_check = contenu.controler_contenu(texte, cible=cible, marque=marque_eff)
        restants, content_overrides = contenu.partitionner_blocages(content_check, contournes)
        if restants:
            regle_c = i18n.t("regle.contenu")
            raise Refus(
                "contenu_bloque",
                contenu.raison_blocage(restants),
                regle_c,
                refus=[{
                    "code": "contenu_bloque:" + c["code"],
                    "raison": i18n.t("msg.content.blocking_warning", code=c["code"],
                                     position=c["position"], excerpt=c["excerpt"]),
                    "regle": regle_c,
                    "excerpt": c["excerpt"],
                    "position": c["position"],
                } for c in restants],
            )
        contexte["content_check"] = content_check
        if content_overrides:
            contexte["content_overrides"] = content_overrides
            ctx.avertir(i18n.t("msg.content.overridden_warning", codes=", ".join(content_overrides)))
        else:
            contexte.pop("content_overrides", None)
        for w in contenu.avertissements(content_check, inclure_bloquants=False):
            ctx.avertir(w)
    sha = pf.hash_texte(texte)
    colonnes_mail, rendu_mail = {}, {}
    if ligne.get("mail_operation"):         # lot N19 : lie aussi l'objet, les listes to/cc et les pièces (sha256 d'ici)
        from . import services_mail as sm
        colonnes_mail, rendu_mail = sm.preparer_confirmation(con, ctx, ligne, dict(args, _texte=texte))
    # lot N18 : la discussion a-t-elle bougé depuis l'ouverture ? Indicatif : on montre, on note, l'agent reconfirme.
    images_message = []
    if ligne["action"] == "message" and not ligne.get("mail_operation"):     # trop long pour le connecteur, rien à confirmer
        # visum#113 : repères contrôlés avant toute lecture, images relues et scellées (nom, taille, sha256)
        images_message, colonne_images = services_envoi.images_pour_preflight(
            ctx, args.get("inline"), texte, services_envoi.images_scellees(ligne), conn=conn_pf)
        colonnes_mail = {"pieces_jointes": colonne_images}
        mode_pf = ligne["mode"] or {}
        if texte_brut_pf:
            texte_marque_pf = regles.marquer_texte(texte, mode_pf.get("marque"), mode_pf.get("texte_marque"))
            limite_pf = getattr(conn_pf, "TEXTE_MAX", None)
            trop = services_envoi.controle_taille_texte(texte_marque_pf, limite_pf)[0] if isinstance(limite_pf, int) else []
        else:
            trop = services_envoi.controle_taille_teams(services_envoi.html_avec_images(
                services_envoi.html_message(texte, mode_pf.get("marque"), mode_pf.get("texte_marque")), images_message))[0]
        if trop:
            raise Refus(trop[0]["code"], trop[0]["raison"], trop[0]["regle"], refus=trop)
    bouge = controle_bouge(con, ctx, ligne, ligne["cree_le"])
    if bouge["decision"] in ("montrer", "nouveau_preflight"):
        r = bouge["refus"][0]
        raise Refus(r["code"], r["raison"], r["regle"], refus=bouge["refus"])
    # un groupe sans garde relit ses membres une dernière fois et lie leur empreinte à la confirmation ;
    # un membre apparu ensuite (entre ici et l'envoi) = refus à l'envoi
    tone_check = None
    if ligne["action"] in ("message", "mail") and canal_pf is not None:
        tone_check = ss.verifier_ton_ou_reutiliser(con, texte, canal_pf, styles=contexte.get("style"),
                                                   message_id=ligne.get("message_id"), preflight=ligne)
        if tone_check is not None:
            contexte["tone_check"] = tone_check
            alerte_ton = tone.avertissement(tone_check)
            if alerte_ton:
                ctx.avertir(alerte_ton)
    a_confirmer_pf = membres_a_confirmer(con, canal_pf, ligne["action"])
    membres_confirmes = None
    if a_confirmer_pf:
        membres, avertissement_membres = lire_membres_groupe(ctx, canal_pf, con=con)
        if avertissement_membres:
            ctx.avertir(avertissement_membres)
        membres_confirmes = pf.membres_normalises(membres) if membres else None
        if membres_confirmes:
            anciens = pf.membres_normalises(contexte.get("membres_chat"))
            if anciens and anciens != membres_confirmes:
                ctx.avertir(i18n.t("warn.preflight.membres_changes", membres=", ".join(membres_confirmes)))
            contexte["membres_chat"] = membres_confirmes
            contexte["empreinte_membres"] = pf.empreinte_membres(membres_confirmes)
        else:
            contexte["membres_chat"] = None
            contexte.pop("empreinte_membres", None)
    with depot.transaction(con):
        extra = "".join(", %s=?" % c for c in colonnes_mail)
        cur = con.execute("UPDATE preflight SET etat='confirme', texte_sha256=?, texte_confirme=?, confirme_le=?, "
                          "contexte=?, a_reconfirmer=0" + extra + " WHERE id=? AND etat IN ('ouvert','confirme') "
                          "AND envoi_id IS NULL",
                          (sha, texte, maintenant, json.dumps(contexte, ensure_ascii=False, default=str),
                           *colonnes_mail.values(), ligne["id"]))
        if cur.rowcount != 1:
            raise Refus("preflight_deja_utilise", i18n.t("refus.preflight.deja_consomme"), i18n.t("regle.preflight"))
    rendu_teams = {}
    if ligne["action"] == "message" and not ligne.get("mail_operation"):     # le rendu qui partira, à relire
        mode_pf = ligne["mode"] or {}
        if texte_brut_pf:
            texte_marque_pf = regles.marquer_texte(texte, mode_pf.get("marque"), mode_pf.get("texte_marque"))
            rendu_teams = {"texte_final": texte_marque_pf, "taille_texte": len(texte_marque_pf)}
            limite_pf = getattr(conn_pf, "TEXTE_MAX", None)
            if isinstance(limite_pf, int):
                rendu_teams["limite"] = limite_pf
        else:
            html = services_envoi.html_avec_images(
                services_envoi.html_message(texte, mode_pf.get("marque"), mode_pf.get("texte_marque")), images_message)
            rendu_teams = {"html_teams": html, "taille_html_octets": len(html.encode("utf-8")),
                           "limite_html_octets": services_envoi.LIMITE_HTML_TEAMS}
            if images_message:
                rendu_teams["images_en_ligne"] = services_envoi.public_images(images_message)
            if services_envoi.controle_taille_teams(html)[1]:      # le refus, lui, est rendu avant toute écriture
                ctx.avertir(services_envoi.controle_taille_teams(html)[1])
    return {**({"mail": rendu_mail} if rendu_mail else {}), **rendu_teams,
            **({"membres_confirmes": membres_confirmes} if a_confirmer_pf else {}),
            **({"tone_check": tone_check} if tone_check is not None else {}),
            **({"content_check": content_check} if content_check is not None else {}),
            **({"content_overrides": content_overrides} if content_overrides else {}),
            "reference": libelle_reference(ligne["id"]), "etat": "confirme", "expire_paris": p(ligne["expire_le"]),
            "texte_sha256": sha, "taille": len(texte), "action": ligne["action"],
            "suite": i18n.m("msg.services_preflight.next_mail_send", operation=i18n.nom_en("commands", ligne["mail_operation"]),
                            ref=libelle_reference(ligne["id"])) if ligne.get("mail_operation")
            else i18n.m("msg.services_preflight.next_send", ref=libelle_reference(ligne["id"])) if ligne["action"] != "reaction"
            else i18n.m("msg.services_preflight.next_react", message=ligne["message_id"], ref=libelle_reference(ligne["id"]))}


def _resume(l, maintenant):
    return {"reference": libelle_reference(l["id"]), "etat": pf.etat_effectif(l, maintenant), "action": l["action"],
            "canal": l["canal_id"], "destinataires": [d["nom"] for d in l["destinataires"]], "sujet": l["sujet_texte"],
            "engagement": l["engagement"], "message": l["message_id"], "cree_paris": p(l["cree_le"]),
            "expire_paris": p(l["expire_le"]), "confirme_paris": p(l["confirme_le"]), "consomme_paris": p(l["consomme_le"]),
            "envoi": l["envoi_id"], "par": l["par"], "evenement": l.get("evenement_id")}


def cmd_voir(con, args, ctx):
    l = charger(con, args["reference"])
    if l is None:
        raise ErreurUsage(i18n.t("erreur.preflight.introuvable", ref=args["reference"]), code="preflight_introuvable")
    sortie = _resume(l, ctx.maintenant())
    sortie["texte_sha256"] = l["texte_sha256"]
    sortie["texte_confirme"] = l["texte_confirme"]
    sortie["contexte_rendu"] = l["contexte"]
    return sortie


def cmd_annuler(con, args, ctx):
    l = charger(con, args["reference"])
    if l is None:
        raise ErreurUsage(i18n.t("erreur.preflight.introuvable", ref=args["reference"]), code="preflight_introuvable")
    with depot.transaction(con):
        cur = con.execute("UPDATE preflight SET etat='annule' WHERE id=? AND etat IN ('ouvert','confirme') "
                          "AND envoi_id IS NULL", (l["id"],))
    if cur.rowcount != 1:
        raise ErreurUsage(i18n.t("msg.services_preflight.nothing_to_cancel", ref=libelle_reference(l["id"]),
                                 etat=pf.etat_effectif(l, ctx.maintenant())), code="etat_conflit")
    return {"reference": libelle_reference(l["id"]), "etat": "annule"}


def cmd_lister(con, args, ctx):
    maintenant = ctx.maintenant()
    lignes = [decoder(x) for x in depot.tous(con, "SELECT * FROM preflight ORDER BY id DESC LIMIT ?", (coupure.limite_sql(args, 20),))]
    info = coupure.signaler(con, ctx, len(lignes), "preflight")
    sortie = [_resume(l, maintenant) for l in lignes]
    if args.get("etat"):
        sortie = [s for s in sortie if s["etat"] == args["etat"]]
    return {"preflights": sortie, **info}


_ENG = ("--engagement", {"choices": pf.ENGAGEMENTS, "help": "REQUIRED: does this text commit the owner (staffing, figures, "
                                                               "costs, meeting, taking ownership of a topic)? \"yes\" refused without a mandate"})
COMMANDES = [
    {"nom": "preflight ouvrir",
     "aide": "declare a write (channel, recipients, topic, commitment): returns rules, owner's tone, facts, alerts",
     "args": [("--canal", {"help": "id, external identifier (e.g. the notes chat's) or exact title; optional with --message (deduced from the message)"}),
              ("--destinataire", {"action": "append", "help": "person (id, slug, exact name), repeatable; the owner for their notes chat"}),
              ("--titre-discussion", {"help": "name (topic) of the NEW group chat (without --channel or --message, 2 "
                                              "or more recipients), optional"}),
              ("--sujet", {"help": "known slug or free text (flagged \"to be framed\")"}),
              ("--message", {"type": int, "help": "message being answered (required for a reaction); without --channel or "
                                                  "--message, `--action message --recipient P` targets the one-to-one chat with P "
                                                  "(created on send if it does not exist); several --recipient: "
                                                  "a new group chat"}),
              ("--action", {"choices": pf.ACTIONS, "help": "default from channel: message, mail, or agenda"}),
              ("--operation", {"choices": ("repondre", "creer", "modifier", "supprimer", "reunion"),
                               "help": "calendar: the declared write (commitment computed by the code); meeting = meeting with "
                                       "attendees and a Teams link, create = block without attendees"}),
              ("--invite", {"action": "append", "help": "calendar, meeting: required attendee, address or person (repeatable); "
                                                        "the EXACT list is bound to the confirmation"}),
              ("--facultatif", {"action": "append", "help": "calendar, meeting: optional attendee (repeatable)"}),
              ("--sans-teams", {"action": "store_true", "dest": "sans_teams", "help": "calendar, meeting: without a Teams link"}),
              ("--evenement", {"help": "calendar: database id, Graph id or ical_uid (except create)"}),
              ("--reponse", {"choices": ("accepter", "decliner", "provisoire"), "help": "calendar, reply"}),
              ("--champs", {"help": "calendar, modify: changed fields (start,end,topic…); without it: the schedule is assumed to change"}),
              ("--debut", {"help": "calendar, create/modify: to compute conflicts (local time)"}), ("--fin", {}),
              ("--montre-comme", {"dest": "montre_comme"}),
              ("--prive", {"action": "store_true", "help": "calendar, create/modify: private event (sensitivity private)"}),
              ("--journee", {"help": "calendar, create/modify: all day YYYY-MM-DD[..YYYY-MM-DD] (replaces --start/--end)"}),
              ("--agenda", {"help": "calendar, create/meeting/modify: name or identifier of the target calendar (default primary)"}),
              ("--espace", {"help": "target space (slug or name)"}),
              ("--compte", {"help": "target account (slug or identifier)"}),
              ("--connecteur", {"help": "target connector (e.g. m365, gmail)"}),
              ("--qualifier-plus-tard", {"action": "store_true", "dest": "qualifier_plus_tard",
                                         "help": "escape hatch: open pre-flight even if a recipient or topic is not yet qualified"}),
              ("--mail-operation", {"choices": ("transferer", "repondre", "creer"), "dest": "mail_operation",
                                    "help": "mail (--action mail): forward a received email, reply to it or create one; "
                                            "EXPLICIT --to / --cc / --bcc (address or person), never those of the original email"}),
              ("--to", {"action": "append", "help": "mail: primary recipient, address or person (repeatable)"}),
              ("--cc", {"action": "append", "help": "mail: CC, address or person (repeatable)"}),
              ("--bcc", {"action": "append", "help": "mail: BCC, address or person (repeatable); explicit, never inherited"}),
              ("--joindre", {"action": "append", "help": "mail: local file to attach (repeatable), shown with its sha256"}),
              ("--inline", {"action": "append", "metavar": "NAME=PATH",
                            "help": "mail or Teams message: image shown in the body at [image: NAME] (PNG, JPEG, GIF; "
                                    "repeatable), shown with its name, size, type and sha256"}),
              _ENG],
     "fn": cmd_ouvrir},
    {"nom": "preflight confirmer", "aide": "bind the exact text (sha256): confirms the pre-flight",
     "args": [("reference", {}), ("--texte", {"help": "final text (reaction: the emoji)"}), ("--fichier", {}),
              ("--retirer", {"action": "store_true", "help": "reaction: removal"}),
              ("--objet", {"help": "mail: the subject, bound to the confirmation (required for a new email)"}),
              ("--joindre", {"action": "append", "help": "mail: re-declares the attachments (otherwise those declared at opening, read again here)"}),
              ("--inline", {"action": "append", "metavar": "NAME=PATH",
                            "help": "mail or Teams message: re-declares the inline images (otherwise those declared at "
                                    "opening, read again here)"}),
              ("--vu", {"help": "summary of context reviewed (recorded for audit)"}),
              ("--malgre-contenu", {"action": "append", "dest": "malgre_contenu", "metavar": "CODE",
                                    "help": "override a blocking content-check finding (literal_escape, "
                                            "unfilled_placeholder); repeatable, recorded in the pre-flight context"})],
     "fn": cmd_confirmer},
    {"nom": "preflight voir", "aide": "inspect a pre-flight, its rendered context, and its state", "args": [("reference", {})], "fn": cmd_voir},
    {"nom": "preflight annuler", "aide": "cancel an unconsumed pre-flight", "args": [("reference", {})], "fn": cmd_annuler},
    {"nom": "preflight lister", "aide": "recent pre-flights (live computed states)",
     "args": [("--etat", {"choices": ("ouvert", "confirme", "consomme", "expire", "annule")}), ("--limite", {"type": int, "help": "at most N pre-flights, the most recent first (default 20; 0: all)"})],
     "fn": cmd_lister},
]
