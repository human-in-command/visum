"""Rattrapage historique (lot N9) : verse en base 4 mois de Teams (chats 1-à-1, groupes, réunions) et de mails
(reçus ET envoyés), en LECTURE SEULE de Microsoft 365, pour que l'inventaire des interlocuteurs du titulaire soit complet.

- Chaque message : statut `clos` (raison « historique »), `emetteur` décidé par `noyau/emetteur.decider_emetteur`
  (avec `ecritures.log` et la table `envoi`), texte complet, liens, **jamais de réveil** (on appelle le même
  `collecte._enregistrer_message` que la collecte, en mode amorçage, sans rien planifier).
- Les inconnus sont créés « à qualifier » avec leurs identités (aad, mail) par les règles de rattachement de la collecte
  (`collecte.rattacher_auteur` : par un identifiant certain, jamais par le nom). **Le titulaire n'est identifié que par son
  identité** (`de_titulaire` du connecteur : id AAD de `/me` pour Teams, adresses du compte pour un mail ; `personne.est_titulaire`
  en base) : jamais par un fragment de nom (un homonyme, un parent du même nom par exemple, n'est pas le titulaire).
- **Ce qui est arrivé depuis la dernière passe est laissé à la collecte** (`laisses_a_la_collecte`) : versé ici, il serait
  clos sans jamais réveiller. La borne est le curseur de la collecte, par source (`connecteur.borne_collecte`).
- Reprenable et rejouable : un curseur par source dans `curseur` (système `historique`, clé `chat:<ref>`,
  `mails:recus`, `mails:envoyes`), écrit dans la MÊME transaction que la page qu'il décrit (reprise à la page près, donc
  au message près : l'insertion est idempotente, `ref_message` UNIQUE). `--budget-secondes` borne l'exécution (on
  sort proprement entre deux appels) ; un 429 déjà rejoué par la couche Graph (`Retry-After`) est retenté une fois après
  une pause, puis l'exécution s'arrête (`arret=limite_429`) sans boucle ; un échec sur un chat n'arrête pas les autres.
- Sortie : des comptes seulement, jamais de texte de message.

Pur (testé) : fenêtre de dates, décision de reprise, sélection des chats, arrêts. Le reste lit/écrit la base.
"""
import json
import sys
import time

from .connecteurs import registre
from . import collecte, i18n, plateforme
from . import sortie as sortie_noms
from .erreurs import ErreurExterne, ErreurUsage
from .noyau import depot, telephone as telephone_mod, temps

SYSTEME = "historique"
RAISON = "historique"
JOURS_DEFAUT = 120
PAUSE_DEFAUT_S = 0.25            # entre deux appels Graph (l'appelant lance en `nice`)
PAUSE_429_S = 30.0               # après un 429 que la couche Graph n'a pas pu absorber
ECHECS_MAX = 5                   # sources en échec de suite -> on s'arrête (réseau ou jeton mort)
SOURCES_MAILS = (("mails:recus", "recus"), ("mails:envoyes", "envoyes"))


# ======================================================================
# Décisions pures
# ======================================================================

def debut_fenetre(maintenant_iso, jours):
    """Début (UTC ISO) de la fenêtre : `jours` jours avant `maintenant_iso`."""
    from datetime import timedelta
    return temps.vers_utc_iso(temps.analyser(maintenant_iso) - timedelta(days=int(jours)))


def dans_fenetre(recu_le, debut_iso):
    """Le message est-il dans la fenêtre (date >= début) ? Date illisible : non."""
    try:
        return temps.analyser(recu_le) >= temps.analyser(debut_iso)
    except (ValueError, TypeError):
        return False


def est_avant(recu_le, borne_iso):
    """Le message est-il reçu strictement avant la borne (à la seconde : `recu_le` a perdu la sous-seconde de la borne) ?
    Pas de borne : oui. Date illisible : non."""
    if not borne_iso:
        return True
    try:
        return temps.analyser(recu_le) < temps.analyser(borne_iso).replace(microsecond=0)
    except (ValueError, TypeError):
        return False


def partager(messages, debut_iso, jusqu_a=None, borne_collecte=None):
    """(gardés, hors fenêtre, laissés à la collecte). La fenêtre est [`debut_iso`, `jusqu_a`[ ; un message arrivé depuis
    `borne_collecte` n'a pas encore été vu par la collecte : versé ici, il serait clos sans jamais réveiller."""
    gardes, hors, laisses = [], [], []
    for m in messages:
        if not (dans_fenetre(m.get("recu_le"), debut_iso) and est_avant(m.get("recu_le"), jusqu_a)):
            hors.append(m)
        elif not est_avant(m.get("recu_le"), borne_collecte):
            laisses.append(m)
        else:
            gardes.append(m)
    return gardes, hors, laisses


def cle_bornee(cle, jusqu_a):
    """Curseur d'une exécution `--until` : le sien, pour ne pas déclarer faite la fenêtre entière."""
    return "%s@%s" % (cle, jusqu_a) if jusqu_a else cle


def cle_chat(ref):
    return "chat:" + ref


def _suite_reutilisable(valeur):
    """An opaque pagination cursor (not an expiring http(s) nextLink URL) can be resumed directly."""
    s = str(valeur or "").strip()
    if not s or s.startswith(("http://", "https://")):
        return None
    return s


def _plus_ancien_borne(a, b):
    """Older of two timestamps (monotonic cursor progress: never moves forward on resume). Pure."""
    if not a:
        return b
    if not b:
        return a
    try:
        return a if temps.analyser(a) <= temps.analyser(b) else b
    except (ValueError, TypeError):
        return a


def decision_reprise(curseur, reprendre, debut_iso):
    """Que faire d'une source ? -> {"action": "faire"|"reprendre"|"sauter", "avant": date brute|None, "raison"}
    (+ `"suite"` when an opaque non-URL pagination cursor was saved).
    Sans `reprendre` : on repart du haut (rejeu, idempotent). Avec : un curseur `fait` qui couvre la fenêtre est sauté ;
    `fait` mais sur une fenêtre plus courte (on élargit) ou `en_cours` : on reprend sous le plus ancien déjà lu ;
    `illisible` (403) : sauté."""
    if not reprendre or not curseur:
        return {"action": "faire", "avant": None, "raison": i18n.t("msg.historique.resume_from_top")}
    etat = curseur.get("etat")
    if etat == "illisible":
        return {"action": "sauter", "avant": None, "raison": i18n.t("msg.historique.resume_unreadable_403"),
                "illisible": True}
    if etat == "fait" and curseur.get("debut") and temps.analyser(curseur["debut"]) <= temps.analyser(debut_iso):
        return {"action": "sauter", "avant": None, "raison": i18n.t("msg.historique.resume_already_done")}
    suite = _suite_reutilisable(curseur.get("suite"))
    if curseur.get("plus_ancien") or suite:
        rep = {"action": "reprendre", "avant": curseur.get("plus_ancien"),
               "raison": i18n.t("msg.historique.resume_resume_below_oldest")}
        if suite:
            rep["suite"] = suite
        return rep
    return {"action": "faire", "avant": None, "raison": i18n.t("msg.historique.resume_cursor_without_position")}


def chat_dans_fenetre(apercu_iso, debut_iso):
    """Un chat dont le dernier message est antérieur à la fenêtre n'a rien à verser. Aperçu inconnu : on le lit."""
    if not apercu_iso:
        return True
    return dans_fenetre(apercu_iso, debut_iso)


def chat_concerne(canal, identites):
    """Le chat a-t-il pour membre l'une de ces identités (`aad`, `mail`, `telephone`, `messagerie_id`) ? Par identité seulement."""
    aads = set(identites.get("aad") or ())
    mails = {x.lower() for x in identites.get("mail") or ()}
    tels = {t for x in identites.get("telephone") or () for t in (telephone_mod.essayer(x),) if t}
    mids = {str(x).strip().lower() for x in identites.get("messagerie_id") or () if str(x or "").strip()}
    for m in canal.get("membres") or []:
        if (m.get("compte_id") and m["compte_id"] in aads) or (m.get("mail") and m["mail"].lower() in mails):
            return True
        if tels and m.get("telephone") and telephone_mod.essayer(m["telephone"]) in tels:
            return True
        if mids and m.get("messagerie_id") and str(m["messagerie_id"]).strip().lower() in mids:
            return True
    return False


def chat_correspond(canal, ref):
    """`--chat REF` : id Graph exact, ou titre exact (insensible à la casse)."""
    ref = (ref or "").strip()
    return bool(ref) and (canal.get("ref") == ref or (canal.get("titre") or "").strip().lower() == ref.lower())


def budget_epuise(ecoule_s, budget_s):
    return bool(budget_s) and ecoule_s >= budget_s


def page_terminee(plus_ancien, debut_iso, suite, avant_raw):
    """La source est-elle épuisée après cette page ? Oui : plus de page suivante, ou le plus ancien est sous la fenêtre,
    ou aucun progrès (même date que la borne de reprise et rien derrière)."""
    if not suite:
        return True
    if plus_ancien and not dans_fenetre(plus_ancien, debut_iso):
        return True
    return False


def conduite_erreur(statut, deja_retente_429, echecs_de_suite):
    """Que faire d'une erreur de connecteur ? 'illisible' (403 : compté à part), 'retenter_429' (une pause puis un essai),
    'limite' (429 persistant : on s'arrête), 'arret' (trop d'échecs de suite), sinon 'source_en_echec' (on passe à la suivante)."""
    if statut == 403:
        return "illisible"
    if statut == 429:
        return "limite" if deja_retente_429 else "retenter_429"
    if echecs_de_suite + 1 >= ECHECS_MAX:
        return "arret"
    return "source_en_echec"


def ordonner_sources(chats):
    """Chats [{"canal","apercu"}] : les plus récents d'abord (les plus parlants pour l'inventaire)."""
    return sorted(chats, key=lambda c: c.get("apercu") or "", reverse=True)


# ======================================================================
# Verrou, curseurs
# ======================================================================

class _Verrou:
    def __init__(self, con):
        base = collecte_chemin(con)
        self.chemin = (base + ".historique.lock") if base else None
        self.verrou = None

    def __enter__(self):
        self.verrou = plateforme.Verrou(self.chemin)        # non bloquant ; fcntl ou msvcrt selon le système
        return self.verrou.__enter__()

    def __exit__(self, *a):
        return self.verrou.__exit__(*a)


def collecte_chemin(con):
    for _, nom, fichier in con.execute("PRAGMA database_list"):
        if nom == "main" and fichier:
            return fichier
    return None


def lire_curseur(con, cle):
    brut = depot.lire_curseur(con, SYSTEME, cle)
    if not brut:
        return None
    try:
        return json.loads(brut)
    except ValueError:
        return None


def _poser_curseur(con, cle, valeur):
    depot.poser_curseur(con, SYSTEME, cle, json.dumps(valeur, ensure_ascii=False))


def etat_curseurs(con):
    """Lecture pure : comptes des sources par état et dernière mise à jour."""
    lignes = depot.tous(con, "SELECT cle, valeur, maj_le FROM curseur WHERE systeme=?", (SYSTEME,))
    par_etat, lus, inseres, maj = {}, 0, 0, None
    for l in lignes:
        try:
            v = json.loads(l["valeur"] or "{}")
        except ValueError:
            v = {}
        par_etat[v.get("etat", "?")] = par_etat.get(v.get("etat", "?"), 0) + 1
        lus += v.get("lus", 0)
        inseres += v.get("inseres", 0)
        if l["maj_le"] and (maj is None or l["maj_le"] > maj):
            maj = l["maj_le"]
    return {"sources": len(lignes), "par_etat": par_etat, "messages_lus": lus, "messages_inseres": inseres,
            "derniere_maj": temps.heure_locale(maj) if maj else None}


def _borne_collecte(con, connecteur, curseurs, derniere_passe, src):
    """Date à partir de laquelle une source appartient encore à la collecte courante, None si elle ne l'a jamais lue."""
    lire = getattr(connecteur, "borne_collecte", None)
    if lire is None:
        return None
    amorcee, borne = lire(curseurs, src["genre"], src["canal"]["ref"] if src["genre"] == "chat" else None)
    return (borne or derniere_passe) if amorcee else None


def _derniere_passe(con, systeme):
    """Début de la dernière passe réussie (complète, mails ou `:teams`), pour la borne après amorçage vide."""
    r = depot.un(con, "SELECT MAX(debut) AS d FROM passe WHERE connecteur IN (?, ?) AND mode<>'a_sec' AND fin IS NOT NULL "
                      "AND (erreurs IS NULL OR erreurs NOT LIKE 'ECHEC%')", (systeme, systeme + ":teams"))
    return r["d"] if r else None


# ======================================================================
# Écriture d'une page
# ======================================================================

def _ecrire_page(con, lot, now, canaux, messages, curseur_cle, curseur, a_sec):
    """UNE transaction : canaux, messages (un SAVEPOINT par page, repli message par message en cas d'échec),
    destinataires, curseur. Rend les comptes. `a_sec` : tout est annulé."""
    compte = {"inseres": 0, "deja_connus": 0, "deplaces": 0, "erreurs": 0, "destinataires": 0, "personnes_creees": 0}
    con.execute("BEGIN IMMEDIATE")
    try:
        avant_creees = len(lot["creees"])
        for ref, c in canaux.items():
            collecte._canal(con, lot, ref, c, now)
        # ids de cette page, pour que les deux exemplaires d'un envoi à soi-même ne soient jamais
        # pris pour un mail déplacé (voir collecte.decider_mail_deplace)
        lot["ids_passes"] = {m["ref_message"] for m in messages if m.get("ref_message")}

        def un_message(m):
            canal_id, canal_type = collecte._canal(con, lot, m["canal_ref"], canaux.get(m["canal_ref"]), now)
            tmp = {"inseres": 0, "deja_connus": 0, "deplaces": 0, "amorces": 0, "de_titulaire": 0}
            collecte._enregistrer_message(con, lot, m, canal_id, canal_type, now, True, [], tmp, raison_amorce=RAISON)
            ajoutes = 0
            if m.get("destinataires"):
                ligne = depot.un(con, "SELECT id FROM message WHERE ref_message=?", (m["ref_message"],))
                if ligne and not depot.un(con, "SELECT id FROM message_destinataire WHERE message_id=? LIMIT 1", (ligne["id"],)):
                    ajoutes = collecte.enregistrer_destinataires(
                        con, lot, ligne["id"], m["destinataires"], now,
                        creer=bool(m.get("de_titulaire")) and canal_type == "conversation_mail", canal_id=canal_id)
            return tmp, ajoutes

        def toute_la_page():
            sortie = []
            for m in sorted(messages, key=lambda x: x["recu_le"]):
                if m.get("ref_message"):
                    sortie.append(un_message(m))
            return sortie

        r, e = collecte._sous_savepoint(con, lot, "page", toute_la_page)
        resultats = []
        if e is None:
            resultats = r
        else:                                        # un message fautif : on les reprend un par un
            for m in sorted(messages, key=lambda x: x["recu_le"]):
                if not m.get("ref_message"):
                    continue
                r1, e1 = collecte._sous_savepoint(con, lot, "msg", lambda m=m: un_message(m))
                if e1 is not None:
                    compte["erreurs"] += 1
                else:
                    resultats.append(r1)
        for tmp, ajoutes in resultats:
            compte["inseres"] += tmp["inseres"]
            compte["deja_connus"] += tmp["deja_connus"]
            compte["deplaces"] += tmp["deplaces"]
            compte["destinataires"] += ajoutes
        compte["personnes_creees"] = len(lot["creees"]) - avant_creees
        if curseur_cle and not a_sec:
            _poser_curseur(con, curseur_cle, curseur(compte) if callable(curseur) else curseur)
        con.execute("ROLLBACK" if a_sec else "COMMIT")
    except Exception:
        con.execute("ROLLBACK")
        raise
    return compte


# ======================================================================
# Exécution
# ======================================================================

class _Progres:
    """Sortie de progression sobre (stderr, JSON, comptes seulement) toutes les `tous_s` secondes."""

    def __init__(self, actif, horloge, tous_s=30):
        self.actif, self.horloge, self.tous_s, self.dernier = actif, horloge, tous_s, horloge()

    def emettre(self, rapport, force=False):
        if not self.actif or (not force and self.horloge() - self.dernier < self.tous_s):
            return
        self.dernier = self.horloge()
        ligne = sortie_noms.traduire({
            "progression": {"sources": rapport["sources"], "messages": rapport["messages"],
                            "appels_connecteur": rapport["appels_connecteur"]},
        })
        print(json.dumps(ligne, ensure_ascii=False), file=sys.stderr, flush=True)


def _identites_personne(con, personne_id):
    ident = {"aad": set(), "mail": set(), "telephone": set(), "messagerie_id": set()}
    for i in depot.tous(con, "SELECT type, valeur FROM identite WHERE personne_id=? AND valide_au IS NULL", (personne_id,)):
        if i["type"] == "compte_id":
            ident["aad"].add(i["valeur"])
        elif i["type"] == "mail":
            ident["mail"].add(i["valeur"].lower())
        elif i["type"] == "telephone":
            tel = telephone_mod.essayer(i["valeur"])
            if tel:
                ident["telephone"].add(tel)
        elif i["type"] == "messagerie_id" and str(i["valeur"] or "").strip():
            ident["messagerie_id"].add(str(i["valeur"]).strip().lower())
    return ident


def executer(con, ctx, connecteur, options=None, horloge=time.monotonic, dormir=time.sleep, progression=False):
    """Une exécution du rattrapage. `options` : jours, chat, personne_id, mails (bool), chats (bool), budget_secondes,
    a_sec, reprendre, pause_s. Rend un rapport de comptes."""
    o = dict(options or {})
    jours = int(o.get("jours") or JOURS_DEFAUT)
    budget, a_sec, reprendre = o.get("budget_secondes"), bool(o.get("a_sec")), bool(o.get("reprendre"))
    pause = PAUSE_DEFAUT_S if o.get("pause_s") is None else float(o["pause_s"])
    veut_chats, veut_mails = o.get("chats", True), o.get("mails", True)
    t0 = horloge()
    now = ctx.maintenant()
    debut, jusqu_a = debut_fenetre(now, jours), o.get("jusqu_a")
    cle_ins = "a_inserer" if a_sec else "inseres"
    cle_pers = "personnes_a_creer" if a_sec else "personnes_creees"
    cle_dest = "destinataires_a_ajouter" if a_sec else "destinataires_ajoutes"
    rapport = {"mode": "a_sec" if a_sec else "reel", "jours": jours, "depuis": temps.heure_locale(debut),
               "sources": {"total": 0, "faites": 0, "reprises": 0, "sautees": 0, "illisibles_403": 0, "en_echec": 0,
                           "hors_fenetre": 0, "restantes": 0},
               "messages": {"lus": 0, cle_ins: 0, "deja_connus": 0, "hors_fenetre": 0,
                            "laisses_a_la_collecte": 0, "erreurs": 0},
               cle_pers: 0, cle_dest: 0, "appels_connecteur": 0, "arret": "termine",
               "termine": False}
    if a_sec:
        rapport["note"] = i18n.t("msg.historique.dry_run_note")
    if jusqu_a:
        rapport["jusqu_a"] = temps.heure_locale(jusqu_a)
    prog = _Progres(progression, horloge)
    with _Verrou(con) as libre:
        if not libre:
            return {"fait": False, "raison": i18n.t("msg.historique.already_running")}
        etat = {"echecs": 0, "retente_429": False, "stop": None}

        def ecoule():
            return horloge() - t0

        def appeler(fonction, *a, **kw):
            """Un appel Graph : pause, budget, 429. Rend (résultat, erreur)."""
            if budget_epuise(ecoule(), budget):
                etat["stop"] = "budget"
                return None, None
            rapport["appels_connecteur"] += 1
            try:
                r = fonction(*a, **kw)
                etat["retente_429"] = False
                dormir(pause)
                return r, None
            except ErreurExterne as e:
                statut = getattr(e, "statut", None)
                if statut == 429:
                    c = conduite_erreur(429, etat["retente_429"], etat["echecs"])
                    if c == "retenter_429":
                        etat["retente_429"] = True
                        dormir(PAUSE_429_S)
                        return appeler(fonction, *a, **kw)
                    etat["stop"] = "limite_429"
                    return None, e
                return None, e

        # --- sources ---
        sources = []
        chats = []
        if veut_chats and callable(getattr(connecteur, "lister_chats_historique", None)):
            liste, err = appeler(connecteur.lister_chats_historique)
            if err is not None:
                rapport["erreur_liste_chats"] = "%s" % type(err).__name__
            elif liste is not None:
                chats = [c for c in liste[0] if c["canal"].get("type") in ("chat_1a1", "chat_groupe")]
                if liste[1]:
                    rapport["liste_chats_tronquee"] = True
        refs_chat = [o["chat"]] if isinstance(o.get("chat"), str) else list(o.get("chat") or [])
        if refs_chat:
            chats = [c for c in chats if any(chat_correspond(c["canal"], r) for r in refs_chat)]
            if not chats and etat["stop"] is None:
                raise ErreurUsage(i18n.t("msg.historique.no_chat_match", refs=", ".join(refs_chat)),
                                  code="canal_introuvable")
        if o.get("personne_id"):
            ident = _identites_personne(con, o["personne_id"])
            chats = [c for c in chats if chat_concerne(c["canal"], ident)]
        # chats d'abord : leurs membres donnent à la fois l'id de compte et l'adresse d'une personne ; puis les mails
        for c in ordonner_sources(chats):
            if not chat_dans_fenetre(c.get("apercu"), debut):
                rapport["sources"]["hors_fenetre"] += 1
                continue
            sources.append({"cle": cle_chat(c["canal"]["ref"]), "genre": "chat", "canal": c["canal"]})
        if veut_mails and callable(getattr(connecteur, "page_mails", None)) and not refs_chat and not o.get("personne_id"):
            for cle, dossier in SOURCES_MAILS:
                sources.append({"cle": cle, "genre": "mails", "dossier_mail": dossier})
        rapport["sources"]["total"] = len(sources)
        # lu AVANT les pages : une collecte qui avance pendant le rattrapage ne fait que rendre cette borne plus prudente
        systeme = getattr(connecteur, "NOM", None) or registre.systeme()
        compte_id_cur = None
        if o.get("compte_slug"):
            ligne_cpt = depot.un(con, "SELECT id, espace_id FROM compte WHERE slug=?", (o["compte_slug"],))
            if ligne_cpt:
                compte_id_cur = ligne_cpt["id"]
                compte_id, espace_id = ligne_cpt["id"], ligne_cpt["espace_id"]
            else:
                compte_id, espace_id = collecte.compte_lu(con, ctx.conf, systeme)
        else:
            compte_id, espace_id = collecte.compte_lu(con, ctx.conf, systeme)
        curseurs = collecte.lire_curseurs(con, systeme, compte_id_cur if compte_id_cur is not None
                                          else collecte.compte_actif(con, ctx.conf, systeme))
        derniere_passe = _derniere_passe(con, systeme)
        for src in sources:
            src["borne"] = _borne_collecte(con, connecteur, curseurs, derniere_passe, src)
            src["cle"] = cle_bornee(src["cle"], jusqu_a)

        lot = collecte._nouveau_lot(con, systeme, now, None, compte_id=compte_id, espace_id=espace_id)
        lot["adresses_titulaire"] = collecte.adresses_titulaire(connecteur)
        lot["telephones_titulaire"] = collecte.telephones_titulaire(connecteur)
        lot["ids_envoi"] = {r["ref_message"] for r in depot.tous(
            con, "SELECT ref_message FROM envoi WHERE ref_message IS NOT NULL")}
        lot["ecritures"] = collecte.lire_journal_ecritures()

        def lot_pour_page():
            if not a_sec:
                return lot
            # à sec : rien ne survit à l'annulation
            neuf = collecte._nouveau_lot(con, systeme, now, None, compte_id=compte_id, espace_id=espace_id)
            neuf.update({k: lot[k] for k in ("adresses_titulaire", "telephones_titulaire", "ids_envoi", "ecritures")})
            return neuf

        for src in sources:
            if etat["stop"]:
                break
            cle = src["cle"]
            dec = decision_reprise(lire_curseur(con, cle), reprendre, debut)
            if dec["action"] == "sauter":
                rapport["sources"]["sautees"] += 1
                if dec.get("illisible"):
                    rapport["sources"]["illisibles_403"] += 1
                continue
            avant, suite = dec["avant"] or jusqu_a, dec.get("suite")
            ancien = (lire_curseur(con, cle) or {}) if dec["action"] == "reprendre" else {}
            lus, inseres = ancien.get("lus", 0), ancien.get("inseres", 0)
            fini, echec, illisible = False, False, False
            while not fini and not etat["stop"]:
                if src["genre"] == "chat":
                    page, err = appeler(connecteur.page_messages_chat, src["canal"]["ref"], suite, avant)
                else:
                    page, err = appeler(connecteur.page_mails, src["dossier_mail"], suite, avant, debut)
                if etat["stop"]:
                    break
                if err is not None:
                    c = conduite_erreur(getattr(err, "statut", None), etat["retente_429"], etat["echecs"])
                    if c == "illisible":
                        illisible = True
                        if not a_sec:
                            _poser_curseur_hors_page(con, cle, {"etat": "illisible", "debut": debut, "maj": now})
                    elif c == "arret":
                        etat["stop"] = "echecs_repetes"
                    echec = c in ("source_en_echec", "arret")
                    break
                msgs = page["messages"]
                rapport["messages"]["lus"] += len(msgs)
                gardes, ecartes, laisses = partager(msgs, debut, jusqu_a, src["borne"])
                rapport["messages"]["hors_fenetre"] += len(ecartes)
                rapport["messages"]["laisses_a_la_collecte"] += len(laisses)
                if src["genre"] == "chat":
                    canaux = {src["canal"]["ref"]: src["canal"]}
                else:
                    canaux = {c["ref"]: c for c in page.get("canaux") or []}
                if src["genre"] == "mails":
                    terminee = bool(page.get("fini")) or not page.get("suite")
                else:
                    terminee = page_terminee(page.get("plus_ancien"), debut, page.get("suite"), avant)
                lus += len(msgs)
                p_lot = lot_pour_page()
                plus_ancien_suivant = _plus_ancien_borne(page.get("plus_ancien"), avant)
                suite_sauvee = (_suite_reutilisable(suite) if (terminee and ecartes)
                                else _suite_reutilisable(page.get("suite")))
                try:
                    c = _ecrire_page(con, p_lot, now, canaux, gardes, cle,
                                     lambda cpt, terminee=terminee, lus=lus, inseres=inseres,
                                     plus_ancien_suivant=plus_ancien_suivant, suite_sauvee=suite_sauvee: {
                                         "etat": "fait" if terminee else "en_cours",
                                         "plus_ancien": plus_ancien_suivant,
                                         **({"suite": suite_sauvee} if suite_sauvee else {}),
                                         "debut": debut, "lus": lus,
                                         "inseres": inseres + cpt["inseres"], "maj": now}, a_sec)
                except Exception as e:             # l'écriture de la page a échoué : source en échec, on continue
                    rapport["messages"]["erreurs"] += len(gardes)
                    echec = True
                    rapport.setdefault("erreurs_ecriture", []).append(type(e).__name__)
                    break
                inseres += c["inseres"]
                rapport["messages"][cle_ins] += c["inseres"]
                for k_src in ("deja_connus", "erreurs"):
                    rapport["messages"][k_src] += c[k_src]
                rapport[cle_dest] += c["destinataires"]
                rapport[cle_pers] += c["personnes_creees"]
                etat["echecs"] = 0
                avant, suite, fini = plus_ancien_suivant, page.get("suite"), terminee
                prog.emettre(rapport)
            if etat["stop"] == "budget" or (etat["stop"] == "limite_429"):
                break
            if illisible:
                rapport["sources"]["illisibles_403"] += 1
            elif echec:
                rapport["sources"]["en_echec"] += 1
                etat["echecs"] += 1
                if etat["echecs"] >= ECHECS_MAX:
                    etat["stop"] = "echecs_repetes"
            else:
                rapport["sources"]["reprises" if dec["action"] == "reprendre" else "faites"] += 1
                etat["echecs"] = 0
        if etat["stop"]:
            rapport["arret"] = etat["stop"]
        traitees = (rapport["sources"]["faites"] + rapport["sources"]["reprises"] + rapport["sources"]["sautees"]
                    + rapport["sources"]["illisibles_403"] + rapport["sources"]["en_echec"])
        rapport["sources"]["restantes"] = max(0, rapport["sources"]["total"] - traitees)
        rapport["termine"] = rapport["arret"] == "termine" and rapport["sources"]["restantes"] == 0
        if not a_sec and rapport["messages"]["inseres"]:
            with depot.transaction(con):
                rapport["emetteurs_corriges"] = collecte.corriger_emetteurs_envoyes(con)
    rapport["duree_s"] = round(horloge() - t0, 1)
    rapport["fait"] = True
    prog.emettre(rapport, force=True)
    return rapport


def _poser_curseur_hors_page(con, cle, valeur):
    with depot.transaction(con):
        _poser_curseur(con, cle, valeur)
