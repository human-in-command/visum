"""Agenda (lot N10) : règles PURES (ni base, ni réseau, ni horloge).

Demande du titulaire : « tout ce qu'on met en place pour les messages, il faut aussi que tu aies les mêmes
choses côté outils pour les agendas ». Ce module décide ; `services_agenda.py` lit et écrit la base.

- conflits entre événements (chevauchement, tout-jour, annulé, décliné, `showAs=free`, changement d'heure) ;
- décisions du titulaire sur une réunion (état courant, contradiction avec une réponse envisagée) ;
- personnes présentes marquées « direction » / « client » ;
- engagement : accepter, répondre « provisoire » ou créer un créneau engage le titulaire ; décliner ou ne pas répondre non, sauf si
  la décision enregistrée dit le contraire ;
- texte canonique d'une écriture d'agenda (c'est LUI que le pre-flight lie par sha256, commentaire joint compris) ;
- alertes du pre-flight d'agenda ; mode par défaut de l'agenda (jamais pour ce qui engage) ; blocs et liens ;
- réunion avec invités (opération `reunion`) : invités explicites normalisés et triés, hors domaine, comparaison avec
  la liste déclarée ; elle engage toujours le titulaire.

Les événements sont des dicts de la table `evenement` (heures en UTC ISO) : id, ref_evenement, ical_uid, sujet, debut, fin,
annule, reponse_titulaire, montre_comme, toute_journee, est_organisateur, bloc, type_evenement, vu_le.
"""
import json
import re
from collections.abc import Mapping
from datetime import datetime, timedelta, timezone

from .. import i18n
from . import temps

DECISIONS = ("j_y_vais", "je_n_y_vais_pas_sans_repondre", "je_decline", "je_delegue", "a_decider", "provisoire",
             "annulee_organisateur")
ANNULEE = "annulee_organisateur"     # a fact the agent noted, never a decision of the owner; no answer may leave


class _LibellesDecision(Mapping):
    """Libellés des décisions, traduits à la lecture (la langue se configure après l'import)."""

    def __getitem__(self, decision):
        if decision not in DECISIONS:
            raise KeyError(decision)
        return i18n.t("msg.agenda.decision_" + decision)

    def __iter__(self):
        return iter(DECISIONS)

    def __len__(self):
        return len(DECISIONS)


LIBELLES_DECISION = _LibellesDecision()
# Réponses compatibles avec une décision du titulaire (`repondre`) ; vide = aucune réponse ne doit partir.
REPONSES_PERMISES = {
    "j_y_vais": {"accepter", "provisoire"}, "provisoire": {"provisoire"}, "je_decline": {"decliner"},
    "je_delegue": {"decliner"}, "je_n_y_vais_pas_sans_repondre": set(), "a_decider": set(),
    ANNULEE: set()}
SANS_LE_TITULAIRE = ("je_decline", "je_delegue", "je_n_y_vais_pas_sans_repondre", ANNULEE)
SANS_REPONSE = ("je_n_y_vais_pas_sans_repondre", ANNULEE)
OPERATIONS = ("repondre", "creer", "modifier", "supprimer", "reunion")
# une réunion est une création (POST /me/events) ; la table `envoi` garde `creer` (pas de migration), la clé de
# réservation et la ligne `ecritures.log` (`agenda-reunion`) la distinguent d'un bloc.
OPERATION_ENVOI = {"reunion": "creer"}
ROLES_INVITE = ("requis", "facultatif")
REPONSES = ("accepter", "decliner", "provisoire")
SANS_BLOC_CONFLIT = ("free", "workingElsewhere")     # showAs qui ne bloque pas le créneau
JOURNEE_QUI_BLOQUE = ("busy", "oof")                 # un tout-jour ne compte que s'il bloque vraiment (congés, absence)


# ====================================================================== heures

def parse_heure(texte, tz_defaut=None):
    """Heure donnée à la main -> UTC ISO. `2026-10-20T14:00` / `2026-10-20 14:00` (heure locale par défaut), ou avec `Z` /
    décalage (+02:00). ValueError si illisible."""
    t = (texte or "").strip().replace(" ", "T", 1)
    if not re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d(:\d\d)?(Z|[+-]\d\d:\d\d)?", t):
        raise ValueError(i18n.t("msg.agenda.time_unreadable", text=texte))
    if t.endswith("Z") or re.search(r"[+-]\d\d:\d\d$", t):
        return temps.vers_utc_iso(temps.analyser(t))
    naif = datetime.fromisoformat(t)
    if tz_defaut is None:
        return temps.vers_utc_iso(temps.localiser(naif))
    from zoneinfo import ZoneInfo
    return temps.vers_utc_iso(naif.replace(tzinfo=ZoneInfo(tz_defaut)))


def minuit_local(jour):
    """Minuit (heure locale) du `jour` (date) -> UTC ISO. Tient compte du changement d'heure."""
    return temps.vers_utc_iso(temps.localiser(datetime(jour.year, jour.month, jour.day)))


def _jour_de_borne(instant):
    """Jour d'une borne de journée entière : Graph la rend à minuit UTC (la date UTC fait foi, aussi à l'ouest de
    Greenwich) ou à minuit local (la date locale)."""
    if (instant.hour, instant.minute, instant.second) == (0, 0, 0):
        return instant.date()
    return temps.vers_local(instant).date()


def plage_journee(texte, max_jours=366):
    """`AAAA-MM-JJ` ou `AAAA-MM-JJ..AAAA-MM-JJ` (derniers jours INCLUS, heure locale) -> (début, fin) UTC ISO : minuit local du
    premier jour, minuit local du lendemain du dernier (fin EXCLUSIVE, comme Graph exige pour un événement de journée entière).
    ValueError si illisible, à l'envers ou trop longue (pur)."""
    t = (texte or "").strip()
    m = re.fullmatch(r"(\d{4}-\d\d-\d\d)(?:\.\.(\d{4}-\d\d-\d\d))?", t)
    if not m:
        raise ValueError(i18n.t("msg.agenda.day_unreadable", text=texte))
    try:
        d0 = datetime.strptime(m.group(1), "%Y-%m-%d").date()
        d1 = datetime.strptime(m.group(2) or m.group(1), "%Y-%m-%d").date()
    except ValueError:
        raise ValueError(i18n.t("msg.agenda.day_nonexistent", text=texte))
    if d1 < d0:
        raise ValueError(i18n.t("msg.agenda.day_reversed", last=d1, first=d0))
    if (d1 - d0).days + 1 > max_jours:
        raise ValueError(i18n.t("msg.agenda.day_too_long", max=max_jours))
    return minuit_local(d0), minuit_local(d1 + timedelta(days=1))


def fenetre_jours(maintenant_iso, jours, decalage=0):
    """(début, fin) UTC ISO : de minuit local du jour courant (+`decalage` jours) à minuit local `jours` jours plus tard
    (arithmétique de dates, pas de 24 h : un jour de changement d'heure dure 23 ou 25 h)."""
    j0 = temps.vers_local(maintenant_iso).date() + timedelta(days=decalage)
    return minuit_local(j0), minuit_local(j0 + timedelta(days=jours))


JOURS_COLLECTE = 14             # fenêtre que lit la collecte (config `collecte.jours_agenda`)
VALIDITE_LECTURE_MIN = 5        # un événement lu à la demande n'est pas relu avant 5 minutes


def hors_fenetre_collecte(debut_iso, maintenant_iso, jours=JOURS_COLLECTE):
    """Cet événement commence-t-il au-delà de la fenêtre que lit la collecte (pur) ? La collecte ne le relit pas :
    sa ligne en base est périmée, ou absente."""
    return bool(debut_iso) and debut_iso >= fenetre_jours(maintenant_iso, jours)[1]


def a_relire(ligne, maintenant_iso, jours=JOURS_COLLECTE, validite_min=VALIDITE_LECTURE_MIN):
    """Faut-il lire cet événement dans Graph à la demande (pur) ? Oui s'il n'est pas en base, ou s'il est hors de la
    fenêtre de la collecte et n'a pas été lu depuis `validite_min` minutes. Un événement DANS la fenêtre est celui de la collecte."""
    if ligne is None:
        return True
    if not hors_fenetre_collecte(ligne.get("debut"), maintenant_iso, jours):
        return False
    vu = ligne.get("vu_le")
    return not vu or (temps.analyser(maintenant_iso) - temps.analyser(vu)).total_seconds() > validite_min * 60


# --- a meeting that someone else moves or cancels (visum#167)
RELECTURES_PAR_PASSE = 10       # vanished meetings read again by id, per pass
ABSENCE_JOURS = 7               # a meeting last seen before that is an old story
RELECTURE_HEURES = 24           # the same vanished meeting is read again once a day at most


def changement_reunion(avant, ev):
    """`cancelled`, `moved`, or None: what a fresh reading `ev` changes of a known meeting `avant` (pure). An edit that
    moves no time changes nothing; nor does anything in a meeting the owner declined."""
    if not avant or avant.get("annule") or "declined" in (avant.get("reponse_titulaire"), ev.get("reponse_titulaire")):
        return None
    if ev.get("annule"):
        return "cancelled"
    return "moved" if (avant.get("debut"), avant.get("fin")) != (ev.get("debut"), ev.get("fin")) else None


def changement_proche(avant, ev, maintenant, jours):
    """Is the old or the new time of a changed meeting within the next `jours` days, one under way included (pure)?"""
    borne = temps.vers_utc_iso(temps.analyser(maintenant) + timedelta(days=jours))
    return any(e.get("debut") and e.get("fin") and e["debut"] <= borne and e["fin"] > maintenant for e in (avant, ev))


def suite_changement(mouvement, proche, niveau, par_regle):
    """What a calendar change gives (pure): `rule` (a follow-up rule makes it urgent or a checkpoint matter), `wake`,
    `checkpoint`, or None. `mouvement`: `changement_reunion`; `niveau`: the level, when a rule gives one (`par_regle`).
    A `follow` rule leaves a moved or cancelled meeting to the default; `watch` and `mute` silence it."""
    if par_regle and niveau in ("urgent", "checkpoint"):
        return "rule"
    if not mouvement or (par_regle and niveau != "follow"):
        return None
    return "wake" if proche else "checkpoint"


# --- calendar dedup: one reschedule, one wake-up (visum#320)
FENETRE_DEDUP_AGENDA_MINUTES = 120


def extraire_ical(texte):
    """iCalendar text -> {"ical_uid", "type_message_reunion"} (pure). RFC 5545 unfolding first
    (`\\r?\\n[ \\t]` removed); `UID` only inside a `VEVENT` and outside any `VALARM`;
    `METHOD` `REQUEST` -> `"request"`, `CANCEL` -> `"cancel"`, anything else None.
    Never a fallback on a subject: no `UID` line, no identifier."""
    if isinstance(texte, bytes):
        texte = texte.decode("utf-8", "replace")
    if not texte:
        return {"ical_uid": None, "type_message_reunion": None}
    deplie = re.sub(r"\r?\n[ \t]", "", str(texte))
    uid, methode, dans_vevent, dans_valarm = None, None, False, False
    for ligne in re.split(r"\r\n|\n|\r", deplie):
        s = ligne.strip()
        haut = s.upper()
        if haut == "BEGIN:VEVENT":
            dans_vevent, dans_valarm = True, False
            continue
        if haut == "END:VEVENT":
            dans_vevent = dans_valarm = False
            continue
        if haut == "BEGIN:VALARM":
            dans_valarm = dans_vevent
            continue
        if haut == "END:VALARM":
            dans_valarm = False
            continue
        if dans_valarm or ":" not in s:
            continue
        nom = s.split(":", 1)[0].split(";", 1)[0].strip().upper()
        valeur = s.split(":", 1)[1].strip()
        if nom == "METHOD" and methode is None:
            methode = {"REQUEST": "request", "CANCEL": "cancel"}.get(valeur.upper())
        elif nom == "UID" and dans_vevent and uid is None and valeur:
            uid = valeur
    return {"ical_uid": uid, "type_message_reunion": methode}


def identifiants_evenement(ical_uid=None, evenement_ref=None):
    """Deterministic identifiers of one event (pure): a set of `("ical_uid", uid)` /
    `("event_id", ref)` pairs, blank values dropped."""
    sortie = set()
    if ical_uid and str(ical_uid).strip():
        sortie.add(("ical_uid", str(ical_uid).strip()))
    if evenement_ref and str(evenement_ref).strip():
        sortie.add(("event_id", str(evenement_ref).strip()))
    return sortie


def _paires_identifiants(valeur):
    if isinstance(valeur, Mapping):
        return identifiants_evenement(valeur.get("ical_uid"), valeur.get("evenement_ref"))
    sortie = set()
    for paire in valeur or ():
        try:
            type_, val = paire
        except (TypeError, ValueError):
            continue
        if type_ and val:
            sortie.add((str(type_), str(val).strip()))
    return sortie


def correspond_evenement(candidat_ids, candidat_le, existants, fenetre_min=FENETRE_DEDUP_AGENDA_MINUTES):
    """Message id of the exact, not-yet-paired match for a candidate event (pure), else None.
    `candidat_ids`: pairs from `identifiants_evenement` (or an `ical_uid`/`evenement_ref` dict);
    `candidat_le`: the candidate's received/modified time (UTC ISO). `existants`: mappings
    `{"message_id", "identifiants", "recu_le", "apparie"}` (aliases `id`/`ids` accepted) or
    `(message_id, identifiants, recu_le[, apparie])` tuples. A match shares at least one
    identifier and lies within `fenetre_min` minutes; the closest wins, then the smallest id."""
    candidat = _paires_identifiants(candidat_ids)
    if not candidat or not candidat_le:
        return None
    try:
        candidat_dt = temps.analyser(candidat_le)
    except Exception:
        return None
    meilleurs = []
    for e in existants or ():
        if isinstance(e, Mapping):
            mid = e.get("message_id", e.get("id"))
            ids = _paires_identifiants(e.get("identifiants", e.get("ids")))
            le = e.get("recu_le") or e.get("le") or e.get("date")
            apparie = bool(e.get("apparie") or e.get("paired"))
        else:
            try:
                mid, brut, le = e[0], e[1], e[2]
                apparie = bool(e[3]) if len(e) > 3 else False
            except (TypeError, IndexError, KeyError):
                continue
            ids = _paires_identifiants(brut)
        if mid is None or apparie or not ids or not (ids & candidat):
            continue
        try:
            ecart = abs((candidat_dt - temps.analyser(le)).total_seconds()) / 60.0
        except Exception:
            continue
        if ecart <= fenetre_min:
            try:
                mid = int(mid)
            except (TypeError, ValueError):
                pass
            meilleurs.append((ecart, mid))
    if not meilleurs:
        return None
    meilleurs.sort(key=lambda x: (x[0], x[1] if isinstance(x[1], int) else 0, str(x[1])))
    return meilleurs[0][1]


def raison_doublon_agenda(message_id):
    """Stable closure reason code naming the calendar message that covers a duplicate invite
    mail (pure, never translated): `covered_by_calendar_event #<id>`."""
    return "covered_by_calendar_event #%d" % int(message_id)


def plage_claire(debut, fin):
    """`2026-12-11 14:00-15:00`, local time (pure)."""
    d, f = temps.vers_local(debut), temps.vers_local(fin)
    return "%s-%s" % (d.strftime("%Y-%m-%d %H:%M"), f.strftime("%H:%M" if d.date() == f.date() else "%Y-%m-%d %H:%M"))


def absents(connus, lus, fenetre, maintenant):
    """The known upcoming meetings a complete reading of `fenetre` (start, end) should have shown and did not (pure), the
    earliest first. `connus`: rows of `evenement`; `lus`: the refs read."""
    debut, fin = max(fenetre[0], maintenant), fenetre[1]
    recent = temps.vers_utc_iso(temps.analyser(maintenant) - timedelta(days=ABSENCE_JOURS))
    return sorted((e for e in connus
                   if e["ref_evenement"] not in lus and e.get("debut") and debut < e["debut"] < fin
                   and (e.get("vu_le") or "") >= recent and not e.get("annule") and not e.get("est_organisateur")
                   and not e.get("bloc") and e.get("reponse_titulaire") != "declined"),
                  key=lambda e: (e["debut"], e["id"]))


def series_deplacees(manquants, connus, evenements, maintenant):
    """The whole series that moved (pure): {ical_uid: (missing row, new event)}. Some sources give every date of a moved
    series a new id: all the dates known to come are missing, and the same reading brings unknown ones instead."""
    refs = {e["ref_evenement"] for e in connus}
    sortie = {}
    for ligne in manquants:
        uid = ligne.get("ical_uid")
        if not uid or uid in sortie:
            continue
        dates = [e for e in evenements if e.get("ical_uid") == uid and not e.get("annule")
                 and (e.get("debut") or "") > maintenant]
        neufs = [e for e in dates if e["ref_evenement"] not in refs]
        if neufs and len(neufs) == len(dates):
            sortie[uid] = (ligne, min(neufs, key=lambda e: e["debut"]))
    return sortie


def jour_de(debut_iso):
    """(début, fin) UTC ISO du jour local de cet instant (pur) : sert à relire les voisins d'un événement pour les conflits."""
    jour = temps.jour_local(debut_iso)
    return fenetre_dates(jour, jour)


def fenetre_dates(du, au):
    """`du`, `au` : dates locales AAAA-MM-JJ (au inclus) -> (début, fin) UTC ISO."""
    try:
        d0 = datetime.strptime(du, "%Y-%m-%d").date()
        d1 = datetime.strptime(au, "%Y-%m-%d").date()
    except ValueError:
        raise ValueError(i18n.t("msg.agenda.dates_format"))
    if d1 < d0:
        raise ValueError(i18n.t("msg.agenda.to_before_from"))
    return minuit_local(d0), minuit_local(d1 + timedelta(days=1))


def bornes(ev):
    """(début, fin) en secondes (époque) d'un événement. Un tout-jour est ramené à minuit-minuit heure locale, quelle que
    soit la façon dont Graph a rendu ses bornes (00:00 UTC ou minuit local) : on prend le JOUR de chaque borne (voir `_jour_de_borne`)."""
    d, f = temps.analyser(ev["debut"]), temps.analyser(ev["fin"])
    if ev.get("toute_journee"):
        d0 = _jour_de_borne(d)
        d1 = _jour_de_borne(f)
        if d1 <= d0:
            d1 = d0 + timedelta(days=1)
        return (temps.analyser(minuit_local(d0)).timestamp(), temps.analyser(minuit_local(d1)).timestamp())
    return d.timestamp(), f.timestamp()


def vers_iso(epoch):
    return temps.vers_utc_iso(datetime.fromtimestamp(epoch, tz=timezone.utc))


# ====================================================================== conflits

def compte_pour_conflit(ev):
    """Cet événement occupe-t-il le titulaire ? Non si annulé, décliné par le titulaire, `showAs` libre (free, workingElsewhere), ou
    tout-jour qui ne bloque pas (un tout-jour est « libre » par défaut dans Outlook)."""
    if ev.get("annule") or ev.get("reponse_titulaire") == "declined":
        return False
    montre = ev.get("montre_comme")
    if montre in SANS_BLOC_CONFLIT:
        return False
    if ev.get("toute_journee") and montre not in JOURNEE_QUI_BLOQUE:
        return False
    return True


def chevauchement_minutes(a, b):
    """Minutes de chevauchement de deux événements (0 s'ils se touchent seulement). Bornes strictes."""
    a0, a1 = bornes(a)
    b0, b1 = bornes(b)
    debut, fin = max(a0, b0), min(a1, b1)
    return max(0.0, (fin - debut) / 60.0)


def conflits(evenements, liens=()):
    """Paires d'événements qui se chevauchent, parmi ceux qui comptent. `liens` : paires d'ids (bloc, invitation) à ne pas
    compter (un bloc recouvre normalement l'invitation qui le remplace). Rend [{a, b, debut, fin, minutes}] triés par début ;
    `a` commence avant `b` (à égalité, l'id le plus petit)."""
    ignorer = {frozenset(p) for p in liens}
    comptes = sorted((e for e in evenements if compte_pour_conflit(e)), key=lambda e: (bornes(e)[0], e.get("id") or 0))
    sortie = []
    for i, a in enumerate(comptes):
        a0, a1 = bornes(a)
        for b in comptes[i + 1:]:
            b0, b1 = bornes(b)
            if b0 >= a1:
                break
            if frozenset((a.get("id"), b.get("id"))) in ignorer:
                continue
            debut, fin = max(a0, b0), min(a1, b1)
            if fin > debut:
                sortie.append({"a": a, "b": b, "debut": vers_iso(debut), "fin": vers_iso(fin),
                               "minutes": int(round((fin - debut) / 60.0))})
    sortie.sort(key=lambda c: (c["debut"], c["a"].get("id") or 0, c["b"].get("id") or 0))
    return sortie


def evenements_vivants(evenements, ancre_vu_le, fin_fenetre=None):
    """Écarte les événements qui ont DISPARU de l'agenda (supprimés côté Microsoft 365 : la collecte ne supprime rien en
    base). `ancre_vu_le` : la dernière lecture de l'agenda (max de `vu_le`). Un événement du jour de l'ancre ou d'après qui
    n'a pas été revu à cette lecture a disparu ; avant toute lecture (ancre vide), tout est tenu pour vivant. Les événements
    d'avant le jour de l'ancre ne sont plus relus (hors fenêtre) : conservés tels quels. `fin_fenetre` : ceux qui
    commencent AU-DELÀ de la fenêtre de la collecte ne sont lus qu'à la demande : conservés aussi (leur disparition ne se voit pas)."""
    if not ancre_vu_le:
        return list(evenements)
    jour = minuit_local(temps.vers_local(ancre_vu_le).date())
    marge = temps.vers_utc_iso(temps.analyser(ancre_vu_le) - timedelta(minutes=10))
    return [e for e in evenements if (fin_fenetre and e["debut"] >= fin_fenetre) or e["debut"] < jour
            or (e.get("vu_le") and e["vu_le"] >= marge)]


def chevauchements_avec(candidat, autres):
    """Événements de `autres` (qui comptent) qui chevauchent `candidat` : [{evenement, minutes}] — sert aux conflits qu'une
    action engagerait (accepter, créer, déplacer) ou lèverait (décliner, supprimer)."""
    sortie = []
    for e in autres:
        if e.get("id") == candidat.get("id") or not compte_pour_conflit(e):
            continue
        m = chevauchement_minutes(candidat, e)
        if m > 0:
            sortie.append({"evenement": e, "minutes": int(round(m))})
    sortie.sort(key=lambda x: (bornes(x["evenement"])[0], x["evenement"].get("id") or 0))
    return sortie


# ====================================================================== décisions

def cle_decision(ev, serie=None):
    """Clé de la décision : la série (`serie:<ical_uid>`) par défaut, l'occurrence (`evt:<ref_evenement>`) si l'événement est
    une occurrence/exception d'une série et que `serie` n'est pas demandé (ou s'il n'a pas d'ical_uid)."""
    uid = ev.get("ical_uid")
    occurrence = ev.get("type_evenement") in ("occurrence", "exception")
    if uid and (serie or not occurrence):
        return "serie:%s" % uid
    if serie and not uid:
        raise ValueError(i18n.t("msg.agenda.no_ical_uid"))
    return "evt:%s" % ev["ref_evenement"]


def cles_possibles(ev):
    """Clés qui peuvent porter une décision sur cet événement, de la plus précise à la plus large."""
    cles = ["evt:%s" % ev["ref_evenement"]]
    if ev.get("ical_uid"):
        cles.append("serie:%s" % ev["ical_uid"])
    return cles


def decision_courante(ev, decisions):
    """Décision en cours (valide_au vide) qui s'applique à l'événement : l'occurrence d'abord, puis la série. None sinon."""
    en_cours = [d for d in decisions if not d.get("valide_au")]
    for cle in cles_possibles(ev):
        for d in sorted((x for x in en_cours if x["cle"] == cle), key=lambda x: x["id"], reverse=True):
            return d
    return None


def sans_le_titulaire(decision):
    """Whether this decision, whoever noted it, says the owner will not be there (pur)."""
    return bool(decision) and decision["decision"] in SANS_LE_TITULAIRE


def decision_du_titulaire(decision):
    """La décision n'engage l'outil que si le titulaire l'a dite (avec parole) ; une note de l'assistant est informative."""
    return decision if decision and decision.get("source") == "dit_titulaire" else None


def contradiction(operation, reponse, decision):
    """Texte du refus si l'opération contredit une décision DITE par le titulaire, sinon None. Seule `repondre` est concernée : une
    réponse à une invitation ne part pas contre ce que le titulaire a décidé (y compris « ne pas répondre »). Nor does any answer leave to a
    meeting noted as called off, even by the agent: the owner's word about it lifts that."""
    if operation == "repondre" and decision and decision["decision"] == ANNULEE:
        return i18n.t("msg.agenda.called_off", label=LIBELLES_DECISION[ANNULEE],
                      reason=" — %s" % decision["raison"] if decision.get("raison") else "",
                      ref=i18n.t("msg.agenda.decision_ref", id=decision["id"]))
    d = decision_du_titulaire(decision)
    if not d or operation != "repondre":
        return None
    permises = REPONSES_PERMISES.get(d["decision"], set())
    if reponse in permises:
        return None
    attendu = (i18n.t("msg.agenda.no_reply_allowed") if not permises
               else i18n.t("msg.agenda.expected_reply", answers=i18n.t("msg.agenda.or").join(
                   i18n.valeur(r) for r in sorted(permises))))
    return i18n.t("msg.agenda.contradiction", label=LIBELLES_DECISION[d["decision"]],
                  reason=" — %s" % d["raison"] if d.get("raison") else "",
                  ref=i18n.t("msg.agenda.decision_ref", id=d["id"]), answer=i18n.valeur(reponse), expected=attendu)


CHAMPS_HORAIRE = frozenset(("debut", "fin", "montre_comme", "journee", "start", "end", "shown_as", "shown-as", "day"))


def est_modifiable(ev):
    """Can this event be modified or deleted by the assistant (pure)? Only an assistant block or an event the owner
    organizes; someone else's meeting is declined, never modified or deleted."""
    return bool(ev) and bool(ev.get("bloc") or ev.get("est_organisateur"))


def engagement_requis(operation, reponse=None, decision=None, champs=None, ev=None):
    """{"requis": "oui"|"non", "raison": texte}. Accepter, répondre « provisoire » ou créer une réunion engage le titulaire ;
    décliner et ne pas répondre non, SAUF si la décision du titulaire dit le contraire (décliner alors qu'il y va) ; supprimer un
    bloc ou un événement non ; modifier oui seulement si l'horaire ou l'occupation change."""
    d = decision_du_titulaire(decision)
    if operation == "repondre":
        if reponse in ("accepter", "provisoire"):
            return {"requis": "oui", "raison": i18n.t("agenda.eng_accepter")}
        if reponse == "decliner" and d and d["decision"] == "j_y_vais":
            return {"requis": "oui", "raison": i18n.t("agenda.eng_decliner_decide")}
        return {"requis": "non", "raison": i18n.t("agenda.eng_decliner")}
    if operation == "creer":
        montre = (champs or {}).get("montre_comme")
        visible = {"free": i18n.t("agenda.visible_libre"), "tentative": i18n.t("agenda.visible_provisoire")}.get(
            montre if isinstance(montre, str) else "busy", i18n.t("agenda.visible_occupe"))
        return {"requis": "oui", "raison": i18n.t("agenda.eng_creer", visible=visible)}
    if operation == "reunion":
        n = len((champs or {}).get("invites") or [])
        qui = "%d" % n if n else "attendees"
        return {"requis": "oui", "raison": i18n.t("agenda.eng_reunion", invites=qui)}
    if operation == "modifier":
        if set(champs or {}) & CHAMPS_HORAIRE:
            return {"requis": "oui", "raison": i18n.t("agenda.eng_modifier_horaire")}
        return {"requis": "non", "raison": i18n.t("agenda.eng_modifier_sans_effet")}
    if operation == "supprimer":
        if ev is not None and not ev.get("bloc"):
            return {"requis": "non", "raison": i18n.t("agenda.eng_supprimer_evenement")}
        return {"requis": "non", "raison": i18n.t("agenda.eng_retirer_bloc")}
    raise ValueError(i18n.t("msg.agenda.unknown_operation", operation=operation))


# ====================================================================== personnes présentes

def etiquettes_personne(categorie, faits):
    """Étiquettes d'une personne présente : « direction » (catégorie `direction` ou fait `posture_direction`),
    « client » et « externe » (catégorie). Seulement ce qui est enregistré, jamais déduit d'un intitulé (visum#132).
    `faits` : {attribut: valeur}."""
    faits = faits or {}
    etiquettes = []
    if categorie == "direction" or faits.get("posture_direction"):
        etiquettes.append("direction")
    if categorie in ("client", "externe"):
        etiquettes.append(categorie)
    return etiquettes


def importantes(personnes):
    """Les présents qui comptent pour une décision : direction ou client (hors le titulaire)."""
    return [p for p in personnes or () if not p.get("est_titulaire")
            and any(e in ("direction", "client") for e in p.get("etiquettes") or [])]


# ====================================================================== écriture : texte canonique, mode, alertes

def texte_operation(operation, ref_evenement=None, reponse=None, commentaire=None, envoyer_reponse=True, champs=None):
    """Texte canonique d'une écriture d'agenda : celui que `preflight confirmer` lie par sha256 et que la commande d'écriture
    recalcule. Il contient l'opération, l'événement visé et TOUT ce qui part (commentaire, horaires…) : changer un mot ou une
    heure change l'empreinte."""
    if operation not in OPERATIONS:
        raise ValueError(i18n.t("msg.agenda.unknown_operation", operation=operation))
    corps = {"operation": operation, "evenement": ref_evenement}
    if operation == "repondre":
        if reponse not in REPONSES:
            raise ValueError(i18n.t("msg.agenda.unknown_answer", answer=reponse,
                                    answers="|".join(i18n.valeur(r) for r in REPONSES)))
        corps.update({"reponse": reponse, "envoyer_reponse": bool(envoyer_reponse),
                      "commentaire": (commentaire or "").strip()})
    elif operation in ("creer", "modifier"):
        corps["champs"] = {k: champs[k] for k in sorted(champs or {}) if champs[k] is not None}
    elif operation == "reunion":
        c = dict(champs or {})
        invites = trier_invites(c.get("invites") or [])
        if not invites:
            raise ValueError(i18n.m("msg.agenda.meeting_without_invitee"))
        c["invites"] = invites
        c["teams"] = bool(c.get("teams"))
        corps["champs"] = {k: c[k] for k in sorted(c) if c[k] is not None}
    return "agenda:" + json.dumps(corps, ensure_ascii=False, sort_keys=True, separators=(",", ":"))


def lire_texte_operation(texte):
    """Inverse (pour afficher/contrôler) : dict de l'opération, ou None si le texte n'est pas canonique."""
    if not (texte or "").startswith("agenda:"):
        return None
    try:
        return json.loads(texte[len("agenda:"):])
    except ValueError:
        return None


def cle_reservation(operation, ref_evenement, texte):
    """Clé unique d'une écriture d'agenda en cours : l'événement visé, ou l'empreinte du texte pour une création."""
    import hashlib
    if ref_evenement:
        return "%s:%s" % (operation, ref_evenement)
    return "%s:%s" % (operation, hashlib.sha256(texte.encode("utf-8")).hexdigest()[:24])


def operation_envoi(operation):
    """Valeur de `envoi.operation` en base pour cette opération (une réunion est une création)."""
    return OPERATION_ENVOI.get(operation, operation)


def mode_agenda(mode, engagement, operation=None, ev=None):
    """Mode d'envoi pour l'agenda (pur). Aucune règle de la matrice ne s'applique (`regle_mode_id` vide) : **jamais** pour ce qui
    engage le titulaire, `proposition` (parole du titulaire) pour le reste. Une règle posée par mandat (canal agenda) prime,
    sauf pour modifier ou supprimer un événement qui n'est pas un bloc de l'assistant : jamais automatique, exige la parole
    du titulaire."""
    mode = dict(mode, explication=list(mode.get("explication") or []))
    if mode.get("regle_mode_id") is None:
        mode["envoi"] = "jamais" if engagement == "oui" else "proposition"
        mode["explication"].append(i18n.t("agenda.mode_defaut", mode=i18n.valeur(mode["envoi"])))
    if operation in ("modifier", "supprimer") and ev is not None and not ev.get("bloc") and mode.get("envoi") == "auto":
        mode["envoi"] = "proposition"
        mode["explication"].append(i18n.t("agenda.mode_hors_bloc"))
    return mode


# Code de refus de chaque alerte bloquante d'agenda (le pre-flight d'agenda la refuse) : explicites, le catalogue
# public (`erreurs.CATALOGUE`) les liste un par un.
REFUS_ALERTE = {"evenement_annule": "agenda_evenement_annule", "titulaire_organisateur": "agenda_titulaire_organisateur",
                "evenement_bloc": "agenda_evenement_bloc", "pas_un_bloc": "agenda_pas_un_bloc",
                "decision_contraire": "agenda_decision_contraire"}


def alertes(operation, reponse, ev, presents, engages, leves, decision, engagement, lien=None, autres_liens=(), invites=None,
            hors_domaine=None, teams=True):
    """Alertes du pre-flight d'agenda -> (alertes, a_demander). alerte : {code, gravite: bloquant|attention|info, texte}.
    ev : l'événement visé (None pour une création) ; presents : [{nom, role, reponse, etiquettes, est_titulaire, organisateur}] ;
    engages / leves : [{evenement, minutes}] ; decision : la décision en cours ou None ; lien : bloc lié à l'invitation."""
    al, demander = [], []

    def a(code, gravite, texte):
        al.append({"code": code, "gravite": gravite, "texte": texte})

    sans_titre = i18n.t("msg.agenda.untitled")
    decrire = lambda c: i18n.t("msg.agenda.describe", subject=c["evenement"].get("sujet") or sans_titre,
                               time=temps.heure_courte(c["evenement"]["debut"]), minutes=c["minutes"])
    if ev is not None and ev.get("annule"):
        a("evenement_annule", "bloquant", i18n.t("msg.agenda.alert_cancelled"))
    if operation == "repondre" and ev is not None:
        if ev.get("est_organisateur"):
            a("titulaire_organisateur", "bloquant", i18n.t("msg.agenda.alert_owner_organizer"))
        elif ev.get("bloc"):
            a("evenement_bloc", "bloquant", i18n.t("msg.agenda.alert_is_block"))
    if operation in ("modifier", "supprimer") and ev is not None and not est_modifiable(ev):
        a("pas_un_bloc", "bloquant", i18n.m("msg.agenda.alert_not_a_block"))
    autres_presents = [p for p in (presents or []) if not p.get("est_titulaire")]
    if operation == "supprimer" and est_modifiable(ev) and autres_presents:
        noms_presents = i18n.sep_liste().join(p.get("nom") or "?" for p in autres_presents)
        a("cancels_for_attendees", "attention", i18n.t("msg.agenda.alert_delete_with_attendees", attendees=noms_presents))
    if operation == "modifier" and est_modifiable(ev) and autres_presents:
        noms_presents = i18n.sep_liste().join(p.get("nom") or "?" for p in autres_presents)
        a("updates_for_attendees", "attention", i18n.t("msg.agenda.alert_modify_with_attendees", attendees=noms_presents))
    contra = contradiction(operation, reponse, decision)
    if contra:
        a("decision_contraire", "bloquant", contra)
    elif decision and operation == "repondre":
        a("decision_en_cours", "info", i18n.t(
            "msg.agenda.alert_current_decision", id=decision["id"], label=LIBELLES_DECISION[decision["decision"]],
            source=i18n.valeur(decision["source"]),
            note="" if decision["source"] == "dit_titulaire" else i18n.t("msg.agenda.alert_assistant_note")))
    if engagement["requis"] == "oui":
        a("engagement", "attention", i18n.t("msg.agenda.alert_commitment", reason=engagement["raison"]))
    if operation == "reunion":
        a("convocation", "attention", i18n.t("msg.agenda.alert_convocation", invitees=i18n.sep_liste().join(
            "%s (%s)" % (i["adresse"], i18n.valeur(i["role"])) for i in invites or [])))
        if hors_domaine:
            a("invites_hors_domaine", "attention", i18n.t("msg.agenda.alert_outside_domain",
                                                          invitees=", ".join(i["adresse"] for i in hors_domaine)))
        if not teams:
            a("sans_lien_teams", "info", i18n.t("msg.agenda.alert_no_teams"))
    imp = importantes(presents)
    if imp:
        a("personnes_importantes", "attention", i18n.t("msg.agenda.alert_key_attendees", people=i18n.sep_liste().join(
            "%s (%s)" % (p["nom"], ", ".join(p["etiquettes"])) for p in imp)))
    if engages:
        a("conflit_engage", "attention", i18n.t("msg.agenda.alert_conflict_committed",
                                                events=i18n.sep_liste().join(decrire(c) for c in engages)))
        if not decision_du_titulaire(decision):
            demander.append(i18n.t("msg.agenda.ask_conflict", events=", ".join(decrire(c) for c in engages)))
    if leves:
        a("conflit_leve", "info", i18n.t("msg.agenda.alert_conflict_lifted", events=i18n.sep_liste().join(decrire(c) for c in leves)))
    if lien:
        a("bloc_lie", "info", i18n.t("msg.agenda.alert_block_linked", id=lien["id"], subject=lien.get("sujet") or sans_titre))
    if operation == "supprimer" and autres_liens:
        a("bloc_lie_a_invitation", "info", i18n.t("msg.agenda.alert_block_linked_to_invitation", invitations=", ".join(
            i18n.t("msg.agenda.invitation_ref", id=i["id"], subject=i.get("sujet") or sans_titre,
                   answer=i.get("reponse_titulaire") or "?") for i in autres_liens)))
    ordre = {"bloquant": 0, "attention": 1, "info": 2}
    al.sort(key=lambda x: ordre[x["gravite"]])
    return al, demander


# ====================================================================== réunion avec invités

def trier_invites(invites):
    """Invités en ordre canonique (requis puis facultatifs, adresse) : l'ordre des options ne change pas l'empreinte."""
    return sorted(({"adresse": i["adresse"], "role": i["role"]} for i in invites),
                  key=lambda i: (ROLES_INVITE.index(i["role"]) if i["role"] in ROLES_INVITE else 9, i["adresse"]))


def invites_reunion(requis, facultatifs, moi=()):
    """Participants EXPLICITES d'une réunion (comme les destinataires d'un mail, lot N19 : jamais déduits) ->
    {"invites": [{adresse, role}], "erreurs": [...], "retires": [...]}. Adresses normalisées, sans doublon (requis l'emporte),
    le titulaire n'est jamais invité à sa propre réunion, au moins un invité."""
    from . import mail as mp
    mes = {m.strip().lower() for m in ([moi] if isinstance(moi, str) else (moi or [])) if m}
    erreurs, retires, vus, sortie = [], [], {}, []
    for role, liste in (("requis", requis), ("facultatif", facultatifs)):
        for brute in liste or []:
            a = mp.normaliser_adresse(brute)
            if a is None:
                erreurs.append(i18n.t("msg.agenda.address_unreadable", address=brute))
                continue
            if a in mes:
                retires.append(i18n.t("msg.agenda.owner_removed", address=a))
                continue
            if a in vus:
                if vus[a] != role:
                    retires.append(i18n.t("msg.agenda.already_invited", address=a, role=i18n.valeur(vus[a])))
                continue
            vus[a] = role
            sortie.append({"adresse": a, "role": role})
    if not sortie and not erreurs:
        erreurs.append(i18n.m("msg.agenda.at_least_one_invitee"))
    return {"invites": trier_invites(sortie), "erreurs": erreurs, "retires": retires}


def domaines_de(adresses):
    """Domaines des adresses du titulaire (alias compris) ; les illisibles sont ignorées."""
    from . import mail as mp
    return {d for d in (mp.domaine(a) for a in adresses or []) if d}


def invites_hors_domaine(invites, domaines_titulaire):
    """Invités hors des domaines du titulaire : AVERTISSEMENT à confirmer, jamais un blocage. Domaines inconnus : tous."""
    from . import mail as mp
    doms = {d.strip().lower().lstrip("@") for d in domaines_titulaire or [] if d}
    return [i for i in invites if not doms or mp.domaine(i["adresse"]) not in doms]


def comparer_invites(declares, donnes):
    """Liste déclarée au pre-flight contre celle donnée ensuite -> {"ok", "en_trop", "manquants"} ; un rôle changé compte."""
    cle = lambda i: (i["adresse"], i["role"])
    d, g = {cle(i) for i in declares or []}, {cle(i) for i in donnes or []}
    en_trop = [i for i in trier_invites(donnes or []) if cle(i) not in d]
    manquants = [i for i in trier_invites(declares or []) if cle(i) not in g]
    return {"ok": not en_trop and not manquants, "en_trop": en_trop, "manquants": manquants}


# ====================================================================== blocs

def bloc_a_proposer_au_retrait(lien, invitation, bloc):
    """Un bloc relié à son invitation officielle est « à proposer au retrait » : lien non encore proposé, bloc toujours là,
    invitation non annulée. Rend (vrai/faux, remarque)."""
    if lien.get("retire_le") or bloc.get("annule"):
        return False, i18n.t("msg.agenda.block_already_removed")
    if lien.get("retrait_propose_le"):
        return False, i18n.t("msg.agenda.removal_already_proposed")
    if invitation.get("annule"):
        return False, i18n.t("msg.agenda.invitation_cancelled")
    if invitation.get("reponse_titulaire") in ("accepted", "tentativelyAccepted", "organizer"):
        return True, i18n.t("msg.agenda.invitation_accepted")
    return True, i18n.t("msg.agenda.invitation_not_accepted", answer=invitation.get("reponse_titulaire") or "?")


minuit_paris = minuit_local      # alias de rétrocompatibilité
