"""Collecte : une passe de lecture -> base -> réveils (ETUDE §7, §14 Q6-Q9).

Une passe (`une_passe`) :
  1. lit les curseurs en table `curseur`, appelle `connecteur.collecter(curseurs, options)` (hors transaction) ;
  2. dans UNE transaction : canaux et membres, messages (texte intégral, pièces, liens), événements, auteurs
     rattachés aux personnes, urgence, statuts, curseurs, ligne `passe`, puis planification des réveils
     (`regles.planifier_reveils`) et lignes `reveil` / `reveil_message` ;
  3. une fois la transaction validée seulement : notifications de réveil (réel), résultat noté sur la ligne `reveil`.
`--a-sec` : tout est calculé puis la transaction est annulée (rien n'est écrit, aucun signe).
Mode `ombre` : mêmes calculs, ligne `reveil` créée avec detail='ombre' et notify_ok NULL, aucun signe.

Idempotence : `ref_message` est UNIQUE, un message déjà connu est sauté ; rejouer une passe ne crée rien.
un mail déplacé dans Outlook garde son `internet_message_id` mais reçoit un NOUVEL id Graph — il n'est
pas recréé en doublon, l'id du message existant est mis à jour (`decider_mail_deplace`, `_deplacer_mail`), sans
réveil ni règle d'urgence.

Amorçage : les messages d'une section « initiale » du connecteur (premier passage de cette section) sont
enregistrés `clos` (raison « amorçage ») et ne réveillent rien ; les autres sections de la même passe restent actives.

SUJET À CADRER (règle exacte, `est_sujet_a_cadrer`) : message d'AUTRUI, d'un auteur de nature `humain`, dont
l'urgence n'est pas `aucune`, ET (l'auteur est une personne créée à l'instant par cette collecte, OU la discussion
n'a aucun message déjà rattaché à un sujet ou à un dossier). Un message qui hérite d'un sujet/dossier (dernier
message rattaché de la même discussion) n'est donc jamais « à cadrer ».

Mode conversation : après chaque lot, `regles.mode_conversation` marque `canal.chaud_jusqu_a` ; `executer`
continue ensuite en boucle (relecture des seuls chats chauds) jusqu'à ce qu'aucun ne le soit ou 4 min 45.
Mode réactif : un chat dont `canal.reactif_jusqu_a` est dans le futur (posé par la CLI `canal reactif`,
jamais ici) se relit comme un chat chaud (`chats_a_relire`) et son réveil n'attend pas le calme de 2 min
(`etat["reactifs"]`, `regles.planifier`).

CHAT DE NOTES (lot N) : `collecte.chats_notes` (« 48:notes ») est une section de collecte à part (curseur propre
`curseurs["notes"][ref]`, hors `/me/chats`). Graph signe tous ses messages du nom du titulaire : `regles.auteur_message_notes`
tranche (marque « 🤖 Assistant » ou id dans `envoi.ref_message` -> assistant, `de_titulaire=0`, clos, jamais de réveil ;
sinon le titulaire, `de_titulaire=1`, statut `nouveau`, réveil immédiat de motif `titulaire`). Ce chat est « chaud » en permanence dans
le créneau (relu à chaque tour de la boucle) ; hors créneau la passe ne lit que lui (`notes_hors_creneau`).

ÉCHANGE DU TITULAIRE (visum#416) : le message du titulaire d'une discussion qui peut réveiller (chats et mails, pas une
discussion muette ou observée, `suivi.conversation_peut_reveiller`, ni dans un chat 1-à-1 un expéditeur tenant
l'interlocuteur) reste clos à la collecte mais devient candidat d'un réveil `message_entrant` émis au calme de la discussion
— même quand il a déjà répondu, et même seul. Les messages d'autrui déjà répondus par le titulaire (`deja_repondu`, visum#132
les écartait) le rejoignent au lieu d'attendre le point, s'ils réveillaient de lui-même. Le réveil dit que seuls les messages
du titulaire sont des demandes ; un message de l'agent ne réveille jamais (pas de boucle).

Écritures : `depot.inserer/modifier/versionner/ajouter_etat/lier` partout où la table est de référence ou
historisée ; UPDATE directs réservés à l'état opérationnel volatil (`curseur`, `passe`, `canal.chaud_jusqu_a`).
`canal.reactif_jusqu_a` n'est jamais écrit par la collecte, qui ne fait que le lire.
"""
import copy
import json
import os
import re
import time
from datetime import timedelta

from . import i18n, plateforme
from .connecteurs import registre
from .noyau import depot, noms, points, regles, reglages, suivi, telephone as telephone_mod, temps, texte as mise_en_forme
from .noyau import espaces as esp_pur
from .noyau import agenda as ag_pur
from .noyau import emetteur as emetteur_mod
from .noyau import reactions as reactions_mod
from .noyau import lecture as lecture_mod
from .noyau import membres as membres_mod
from .noyau import triage as triage_mod

DUREE_BOUCLE_MAX_S = 285            # 4 min 45 : la passe de 5 min suivante prend le relais (le flock évite tout chevauchement)
FUSION_RESIGNE_MIN = 10             # un réveil ouvert n'est re-signé qu'après 10 min
FUSION_RESIGNE_TITULAIRE_MIN = 2        # ... 2 min pour un réveil `titulaire` (conversation)
OUVERT_MAX_MIN = 60                 # au-delà, un réveil jamais pris en compte n'absorbe plus les messages
RESIGNE_MAX_MIN = 60                # l'espacement entre deux tentatives ratées double, jusqu'à une heure
RAPPEL_MIN = 60                     # un réveil remis mais pas pris en compte : rappel après 1 h, puis 2, 4… (24 h au plus)
RAPPEL_MAX_MIN = 24 * 60
RESIGNE_JOURS = 7                   # au-delà, un réveil jamais pris en compte reste visible mais n'est plus signé
RESIGNES_PAR_PASSE = 3              # un canal en panne ne doit pas bloquer la passe
SEUIL_AVERTISSEMENT = 5             # passes de suite avec le même avertissement avant l'alerte santé
TYPES_CHAT = ("chat_1a1", "chat_groupe")
PRIORITE_MOTIFS = ("titulaire", "canal_auto", "urgent", "message_entrant", "sujet_a_cadrer", "point", "sante")

# visum#127: technical mailboxes only, never an ordinary word a person or a company may bear
_RE_MACHINE = re.compile(r"(no[-_.]?reply|do[-_.]?not[-_.]?reply|mailer-daemon|postmaster|microsoftexchange[0-9a-f]{32}@"
                         r"|teams\.mail)", re.I)


# ======================================================================
# Décisions pures
# ======================================================================

CLASSES_SOURCE = ("primary", "other")


def classe_source_stockee(valeur):
    """`message.source_class` written at collection (pure, visum#27): the connector's `classe_source` when it is
    `primary` or `other`, else None (a source with no classification: chats, IMAP). Written once, never updated."""
    return valeur if valeur in CLASSES_SOURCE else None


def nature_auteur(nom, mail, compte_id=None, telephone=None, messagerie_id=None):
    """'machine' pour une adresse technique (noreply, mailer-daemon, postmaster), ou un auteur sans mail ni identifiant
    (application Teams, numéro court/alphanumérique) ; sinon 'humain'."""
    if _RE_MACHINE.search(" ".join(x for x in (nom, mail) if x)):
        return "machine"
    tel = telephone_mod.essayer(telephone) if telephone else None
    msg_id = (messagerie_id or "").strip() or None
    if not mail and not compte_id and not tel and not msg_id:
        return "machine"
    return "humain"


def type_evenement(annule, changement):
    """Type de message d'agenda (axe `event_change` des règles de suivi, visum#26)."""
    if annule:
        return "agenda_annule"
    return "agenda_nouveau" if changement == "nouveau" else "agenda_modifie"


def est_sujet_a_cadrer(urgence, nature, personne_creee, canal_sans_rattachement):
    """Règle du docstring de module."""
    return (urgence != "aucune" and nature == "humain"
            and bool(personne_creee or canal_sans_rattachement))


def raison_id_maj():
    """Raison tracée quand l'id Graph d'un mail change (mail déplacé), dans la langue active."""
    return i18n.t("msg.collecte.graph_id_updated")


def __getattr__(nom):
    # `RAISON_ID_MAJ` reste lisible comme attribut du module (services_mail), dans la langue active à la lecture.
    if nom == "RAISON_ID_MAJ":
        return raison_id_maj()
    raise AttributeError(nom)


def decider_mail_deplace(existants, ref_message, canal_id, ref_conversation, recu_le, ids_passes=()):
    """ (pur) : un mail dont l'`internet_message_id` est déjà en base pour un AUTRE id Graph est-il le
    même mail, déplacé dans Outlook (Graph lui donne alors un nouvel id) ? ('deplace', message_id) si c'est sûr,
    sinon ('nouveau', None) (rien de connu) ou ('homonyme', None) : homonyme légitime — un mail envoyé à
    soi-même a un exemplaire dans Envoyés et un dans la Boîte de réception — et le comportement actuel (un second
    message) est gardé.

    Sûr = un SEUL message en base (hors `ignore`) de cet internet_message_id, le même canal OU la même
    conversation, le même `recu_le`, et l'ancien id Graph ne revient pas dans `ids_passes` (les ids de la passe en
    cours : les deux exemplaires d'un envoi à soi-même y seraient tous les deux)."""
    candidats = [r for r in existants if r.get("statut") != "ignore"]
    if not candidats:
        return "nouveau", None
    if len(candidats) > 1:
        return "homonyme", None
    c = candidats[0]
    if c["ref_message"] == ref_message:
        return "nouveau", None         # déjà connu : la collecte l'a sauté avant d'arriver ici
    meme_discussion = (c["canal_id"] == canal_id
                       or (ref_conversation and c.get("ref_conversation") == ref_conversation))
    if not meme_discussion or c["recu_le"] != recu_le or c["ref_message"] in set(ids_passes or ()):
        return "homonyme", None
    return "deplace", c["id"]


def chats_chauds(canaux, maintenant):
    """Références des chats dont `chaud_jusqu_a` est dans le futur (canaux = lignes de table)."""
    now = temps.analyser(maintenant)
    return [c["ref_externe"] for c in canaux
            if c.get("type") in TYPES_CHAT and c.get("chaud_jusqu_a")
            and temps.analyser(c["chaud_jusqu_a"]) > now]


def chats_reactifs(canaux, maintenant):
    """Références des chats en mode réactif, fenêtre ouverte : ils se relisent comme des chats chauds."""
    now = temps.analyser(maintenant)
    return [c["ref_externe"] for c in canaux
            if c.get("type") in TYPES_CHAT and c.get("reactif_jusqu_a")
            and temps.analyser(c["reactif_jusqu_a"]) > now]


def refs_boucle(refs_chauds, refs_notes):
    """Chats relus à chaque tour de la boucle : les chats chauds + les chats de notes (toujours chauds), sans doublon."""
    return list(dict.fromkeys(list(refs_chauds or []) + list(refs_notes or [])))


def refs_notes_configurees(texte):
    """« 48:notes, 19:xxx:notes » -> ["48:notes", ...] (config `collecte.chats_notes`)."""
    return [r.strip() for r in (texte or "").split(",") if r.strip()]


def apres_pour_lecture(derniere_en_base, curseur):
    """Borne `apres_iso` de la relecture d'un chat de notes : le dernier message en base, sinon la date du curseur
    (`[date, id]`), sinon None."""
    if derniere_en_base:
        return derniere_en_base
    if curseur and curseur[0]:
        return curseur[0]
    return None


# ----: deux passes, Teams chaque minute, mails + agenda toutes les 5 min --------------------------------
DUREE_BOUCLE_TEAMS_S = 50           # la passe Teams (timer 1 min) s'arrête avant la suivante ; le flock Teams évite tout chevauchement
RECUL_MIN_S = 120                   # premier recul après un 429
RECUL_MAX_S = 900                   # plafond du recul (15 min)
ECHECS_SANTE_TEAMS = 5              # une passe par minute : 5 échecs de suite (pas 3) avant l'alerte santé
SEUIL_CHAT_ILLISIBLE = 5            # passes de suite où un même chat est illisible avant l'alerte santé
SECTIONS_CURSEURS = {
    "complete": ("mails_vus", "mails_reprise", "mails_indesirables", "agenda", "chats", "canaux_equipe", "canaux_equipe_le", "canaux_equipe_incomplet", "canaux_equipe_pause_jusqu_a", "canaux_equipe_reprise_depuis", "notes"),
    "mails": ("mails_vus", "mails_reprise", "mails_indesirables", "agenda"),
    "teams": ("chats", "canaux_equipe", "canaux_equipe_le", "canaux_equipe_incomplet", "canaux_equipe_pause_jusqu_a", "canaux_equipe_reprise_depuis", "notes"),
    "notes": ("notes",),
}


def genre_passe(options):
    """Genre d'une passe d'après ses options (pur) : 'teams' (chats + chat de notes), 'notes' (chat de notes seul, hors
    créneau), 'mails' (mails + agenda), 'complete' (tout, ancien comportement : amorçage, `--complete`)."""
    options = options or {}
    if options.get("seulement_teams"):
        return "teams"
    if options.get("seulement_notes"):
        return "notes"
    if options.get("sans_teams"):
        return "mails"
    return "complete"


def etiquette_passe(systeme, genre):
    """Valeur de `passe.connecteur` : les passes Teams se distinguent des autres (santé, `collecte etat`)."""
    return systeme + ":teams" if genre in ("teams", "notes") else systeme


def fusion_curseurs(actuels, nouveaux, ecrites):
    """Curseurs à écrire (pur) : les sections `ecrites` viennent de la passe, les autres restent celles de la base AU
    MOMENT de l'écriture (deux passes de genres différents ne s'écrasent jamais). `limites_signalees` : union."""
    sortie = copy.deepcopy(actuels or {})
    for cle in ecrites:
        if cle in (nouveaux or {}):
            sortie[cle] = copy.deepcopy(nouveaux[cle])
    if ("canaux_equipe_incomplet" in ecrites and "canaux_equipe" in (nouveaux or {})
            and not (nouveaux or {}).get("canaux_equipe_incomplet")):
        sortie.pop("canaux_equipe_incomplet", None)
    sortie["v"] = (nouveaux or {}).get("v", sortie.get("v", 1))
    limites = list((actuels or {}).get("limites_signalees") or []) + list((nouveaux or {}).get("limites_signalees") or [])
    sortie["limites_signalees"] = list(dict.fromkeys(limites))
    return sortie


def recul_apres_429(recul_actuel_s, retry_after_s):
    """(recul suivant, pause avant la prochaine tentative), en secondes (pur). Le recul double (120, 240, … 900) ; la
    pause n'est jamais plus courte que le `Retry-After` demandé par Microsoft."""
    recul = min(RECUL_MAX_S, max(RECUL_MIN_S, 2 * int(recul_actuel_s or 0)))
    return recul, max(recul, int(-(-(retry_after_s or 0) // 1)))


def pause_en_cours(pause_jusqu_a, maintenant):
    """Reste-t-il du recul à tenir ? (pur ; ISO UTC ou None). Rend les secondes restantes (0 si terminé)."""
    if not pause_jusqu_a:
        return 0
    reste = (temps.analyser(pause_jusqu_a) - temps.analyser(maintenant)).total_seconds()
    return int(reste) + 1 if reste > 0 else 0


def echecs_sante(genre, statuts):
    """Échecs consécutifs comptés pour la santé (pur) : les passes Teams (une par minute) en exigent
    `ECHECS_SANTE_TEAMS`, sinon une coupure de 3 minutes alerterait ; en dessous, 0."""
    n = echecs_en_tete(statuts)
    return n if genre not in ("teams", "notes") or n >= ECHECS_SANTE_TEAMS else 0


_RE_ILLISIBLE = re.compile(r"chat illisible (\S+)")  # fr-data


def chats_illisibles_dans(texte):
    """Refs (tronquées à 14 caractères par le connecteur) des chats marqués « chat illisible » dans le texte d'erreurs
    d'une passe (pur)."""
    return set(_RE_ILLISIBLE.findall(texte or ""))


def chats_illisibles_persistants(statuts, seuil=SEUIL_CHAT_ILLISIBLE):
    """chats illisibles dans CHACUNE des `seuil` dernières passes (`statuts` : textes d'erreurs, récents
    d'abord) (pur). Liste triée ; vide s'il y a moins de `seuil` passes."""
    if len(statuts) < seuil:
        return []
    communs = None
    for s in statuts[:seuil]:
        refs = chats_illisibles_dans(s)
        communs = refs if communs is None else communs & refs
        if not communs:
            return []
    return sorted(communs)


_PREFIXE_AVERTISSEMENTS = "avertissements : "  # fr-data


def avertissements_dans(texte):
    """{key: text} of the warnings held in a pass's errors (pure, see `texte_avertissements`). The key leaves the digits
    out, so a warning that only differs by a count or a time is the same one. Unreadable chats have their own alert."""
    sortie = {}
    for bloc in (texte or "").split(" // "):
        if not bloc.startswith(_PREFIXE_AVERTISSEMENTS):
            continue
        for a in bloc[len(_PREFIXE_AVERTISSEMENTS):].split(" | "):
            cle = re.sub(r"\d+", "#", a).strip()
            if cle and not _RE_ILLISIBLE.search(a):
                sortie.setdefault(cle, a.strip())
    return sortie


def avertissements_repetes(statuts, seuil=SEUIL_AVERTISSEMENT):
    """{key: text} of the warnings present in EACH of the last `seuil` passes (`statuts`: errors, most recent first)
    (pure, visum#127). Empty with fewer passes."""
    if len(statuts) < seuil:
        return {}
    communs = avertissements_dans(statuts[0])
    for s in statuts[1:seuil]:
        presents = avertissements_dans(s)
        communs = {k: v for k, v in communs.items() if k in presents}
    return communs


def serie_interrompue(cle, statuts):
    """Did the warning `cle` miss at least one of these passes (pure)? `statuts`: the errors of the passes since it was
    last alerted. An unbroken streak is alerted once."""
    return any(cle not in avertissements_dans(s) for s in statuts)


def texte_avertissements(avertissements):
    """Texte d'erreurs d'une passe (600 caractères, 120 par avertissement) ; les « chat illisible » d'abord, pour que
    la santé les retrouve même quand la passe en porte beaucoup (pur)."""
    tries = sorted(avertissements, key=lambda a: not _RE_ILLISIBLE.search(a[:120]))
    return (_PREFIXE_AVERTISSEMENTS + " | ".join(a[:120] for a in tries))[:600]


def continuer_boucle(ecoule_s, refs_chauds, pause_s, limite_s=DUREE_BOUCLE_MAX_S, en_creneau=True):
    """Faut-il refaire un tour (dormir `pause_s` puis relire) ? Oui s'il reste un chat chaud, si l'on est dans
    le créneau et si le tour suivant tient avant la limite."""
    return bool(refs_chauds) and bool(en_creneau) and ecoule_s + pause_s < limite_s


def delai_resigne_min(motif):
    """Minutes avant de re-signer un réveil ouvert : 2 pour `titulaire`, 10 pour les autres."""
    return FUSION_RESIGNE_TITULAIRE_MIN if motif == "titulaire" else FUSION_RESIGNE_MIN


def doit_signer(dernier_signe, maintenant, echecs_consecutifs, delai_min=FUSION_RESIGNE_MIN):
    """Signer (ou re-signer) un réveil ? Jamais tenté : oui. Sinon pas avant `delai_min` (10 par défaut, 2 pour
    `titulaire`) minutes après la dernière tentative ; chaque échec de suite double ce délai, jusqu'à `RESIGNE_MAX_MIN`.
    On n'abandonne jamais (visum#127)."""
    if dernier_signe is None:
        return True
    if echecs_consecutifs > 1:
        delai_min = min(RESIGNE_MAX_MIN, delai_min * 2 ** min(echecs_consecutifs - 1, 10))
    return (temps.analyser(maintenant) - temps.analyser(dernier_signe)).total_seconds() >= delai_min * 60


def reveils_a_resigner(reveils, maintenant, en_creneau=True, maximum=RESIGNES_PAR_PASSE, point_ouvert=False):
    """The unacknowledged wake-ups to signal again at this pass (pure, visum#127): most important reason first, then the
    most recent. `reveils`: id, motif, le, notify_ok, dernier_signe, echecs (in a row), reussites (delivered signals),
    nouveaux (its messages nobody has handled), urgent_ouvert (one of them is urgent and its space is open), actuel (it carries the latest checkpoint or the latest health alert).

    - A wake-up with nothing left to say (messages handled, older checkpoint or alert) is left alone.
    - Not delivered: retried, spaced by `doit_signer`. Delivered but not acknowledged: reminded after 1 h, then 2, 4…
    - Outside the window: the owner's own messages, a failure less than an hour old, an urgent message whose space is
      open (visum#143), and a checkpoint inside its space's window (`point_ouvert`).
    - Never signalled: another process may be doing it right now, so it counts from its creation."""
    dus = []
    for r in reveils:
        if not (r.get("nouveaux") or r.get("actuel")):
            continue
        remis = r.get("notify_ok") == 1
        age_min = (temps.analyser(maintenant) - temps.analyser(r["le"])).total_seconds() / 60
        if not (en_creneau or r["motif"] == "titulaire" or r.get("urgent_ouvert")
                or (point_ouvert and r["motif"] == "point") or (not remis and age_min < OUVERT_MAX_MIN)):
            continue
        if remis:
            delai = min(RAPPEL_MAX_MIN, RAPPEL_MIN * 2 ** min(max(0, (r.get("reussites") or 1) - 1), 10))
            du = doit_signer(r.get("dernier_signe") or r["le"], maintenant, 0, delai)
        else:
            du = doit_signer(r.get("dernier_signe") or r["le"], maintenant, r.get("echecs") or 0,
                             delai_resigne_min(r["motif"]))
        if du:
            dus.append(r)
    return sorted(dus, key=lambda r: (PRIORITE_MOTIFS.index(r["motif"]), -r["id"]))[:maximum]


def echecs_en_tete(statuts):
    """Nombre d'échecs consécutifs en tête d'une liste (récents d'abord) de valeurs 'ECHEC…' / autre."""
    n = 0
    for s in statuts:
        if s and str(s).startswith("ECHEC"):
            n += 1
        else:
            break
    return n


def motif_principal(motifs):
    return sorted(motifs, key=PRIORITE_MOTIFS.index)[0]


# ======================================================================
# Personnes
# ======================================================================

def _titulaire_id(con, lot):
    if "titulaire" not in lot:
        r = depot.un(con, "SELECT id FROM personne WHERE est_titulaire=1 ORDER BY id LIMIT 1")
        lot["titulaire"] = r["id"] if r else None
    return lot["titulaire"]


def _par_identite(con, type_, valeur):
    if not valeur:
        return None
    r = depot.un(con, "SELECT personne_id FROM identite WHERE type=? AND lower(valeur)=lower(?) AND valide_au IS NULL "
                      "ORDER BY id DESC LIMIT 1", (type_, valeur))
    return r["personne_id"] if r else None


def decider_rattachement(identifiants):
    """Décision pure du rattachement d'un auteur : (voie, personne, identifiants à lui ajouter), visum#144.

    `identifiants` : [(type, valeur, personne qui le porte ou None)], le plus sûr d'abord (id de compte, puis adresse).
    - ('identite', pid, libres) : la personne qui porte le premier identifiant connu ; elle reçoit ceux que personne ne
      porte. Deux personnes différentes : rien ne passe de l'une à l'autre, c'est une suggestion (`noyau/fusion`).
    - ('creer', None, tous) : aucun n'est connu -> une personne distincte, « à qualifier ».
    - ('inconnu', None, []) : pas d'identifiant, donc personne. Un nom n'identifie jamais : au plus il suggère."""
    if not identifiants:
        return "inconnu", None, []
    libres = [(t, v) for t, v, pid in identifiants if pid is None]
    porteur = next((pid for _, _, pid in identifiants if pid is not None), None)
    return ("creer" if porteur is None else "identite"), porteur, libres


def _nature_de(con, pid):
    r = depot.un(con, "SELECT nature FROM personne WHERE id=?", (pid,))
    return r["nature"] if r else "humain"


def _origine(con, lot, canal_id=None):
    """(systeme, compte_id, espace_id) d'où vient ce qu'on lit (visum#144) : le compte du lot ; un lot sans compte
    (rattrapage, réparation) : celui de la discussion."""
    if lot.get("compte_id") is not None or canal_id is None:
        return lot["systeme"], lot.get("compte_id"), lot.get("espace_id")
    origines = lot.setdefault("origines", {})
    if canal_id not in origines:
        r = depot.un(con, "SELECT systeme, compte_id, espace_id FROM canal WHERE id=?", (canal_id,))
        origines[canal_id] = (r["systeme"], r["compte_id"], r["espace_id"]) if r else (lot["systeme"], None, None)
    return origines[canal_id]


def _lier_identites(con, lot, pid, identifiants, now, canal_id=None):
    """Ajoute à la personne les identifiants [(type, valeur)], avec le système et le compte où ils ont été vus."""
    systeme, compte, espace = _origine(con, lot, canal_id)
    for type_, valeur in identifiants:
        depot.versionner(con, "identite", {"personne_id": pid, "systeme": systeme, "compte_id": compte,
                                           "espace_id": espace, "type": type_, "valeur": valeur}, {}, le=now, par="code")


def _slug_libre(con, base):
    base = base or "inconnu"
    slug, n = base, 1
    while depot.un(con, "SELECT id FROM personne WHERE slug=?", (slug,)):
        n += 1
        slug = "%s-%d" % (base, n)
    return slug


def _creer_personne(con, lot, nom, mail, compte_id, now, identifiants=None, canal_id=None,
                    telephone=None, messagerie_id=None):
    """Crée une personne « à qualifier » avec ses identifiants ([(type, valeur)] ; à défaut ceux fournis)."""
    nature = nature_auteur(nom, mail, compte_id, telephone=telephone, messagerie_id=messagerie_id)
    tel = telephone_mod.essayer(telephone) if telephone else None
    msg_id = (messagerie_id or "").strip() or None
    base = noms.slug(nom) if nom else ""
    if not base and mail:
        base = noms.slug(mail.split("@")[0].replace(".", " ").replace("_", " "))
    if not base and tel:
        base = noms.slug(tel)
    if not base and msg_id:
        base = noms.slug(msg_id)
    pid = depot.inserer(con, "personne", {"slug": _slug_libre(con, base), "nom": nom or mail or tel or msg_id or base,
                                          "nature": nature, "est_titulaire": 0}, par="code", tracer=True)
    if identifiants is None:
        identifiants = _identifiants(mail, compte_id, telephone=telephone, messagerie_id=messagerie_id)
    _lier_identites(con, lot, pid, identifiants, now, canal_id)
    depot.versionner(con, "confiance", {"personne_id": pid},
                     {"niveau": "a_qualifier", "raison": i18n.t("msg.collecte.created_unknown_author"), "source": "observe"},
                     le=now, par="code")
    lot["creees"].add(pid)
    return pid, nature


def _identifiants(mail, compte_id, application_id=None, telephone=None, messagerie_id=None):
    """Identifiants certains d'un auteur, le plus sûr d'abord : [(type, valeur)] (pur)."""
    tel = telephone_mod.essayer(telephone) if telephone else None
    msg_id = (messagerie_id or "").strip() or None
    return [(t, v) for t, v in (("compte_id", compte_id), ("application_id", application_id),
                                ("mail", (mail or "").strip().lower()),
                                ("telephone", tel), ("messagerie_id", msg_id)) if v]


def _lien_a_confirmer(con, lot, identifiant):
    """Cet identifiant (type, valeur) a été rattaché par le nom seul et l'agent ne l'a pas confirmé : il désigne toujours sa
    personne, sans lui en apporter d'autres (visum#144)."""
    if "liens_a_confirmer" not in lot:
        from . import services_identites
        lot["liens_a_confirmer"] = services_identites.a_confirmer(con)
    ids = lot["liens_a_confirmer"]
    if not ids:
        return False
    r = depot.un(con, "SELECT id FROM identite WHERE type=? AND lower(valeur)=lower(?) AND valide_au IS NULL "
                      "ORDER BY id DESC LIMIT 1", identifiant)
    return bool(r) and r["id"] in ids


def rattacher_auteur(con, lot, nom, mail, compte_id, now, creer=True, application_id=None, canal_id=None,
                     telephone=None, messagerie_id=None):
    """(personne_id|None, cree: bool, nature|None) : par un identifiant certain (id de compte ou d'application, adresse,
    téléphone E.164, identifiant messagerie), jamais par le nom (visum#144) ; inconnu -> création `a_qualifier`.
    `canal_id` : la discussion où on l'a vu."""
    identifiants = _identifiants(mail, compte_id, application_id, telephone=telephone, messagerie_id=messagerie_id)
    if not identifiants:
        return None, False, (nature_auteur(nom, mail, compte_id, telephone=telephone, messagerie_id=messagerie_id)
                             if nom else None)
    cle = tuple(identifiants)
    if cle in lot["auteurs"]:
        pid = lot["auteurs"][cle]
        return pid, pid in lot["creees"], _nature_de(con, pid)
    voie, pid, libres = decider_rattachement([(t, v, _par_identite(con, t, v)) for t, v in identifiants])
    if voie == "identite":
        if libres and not _lien_a_confirmer(con, lot, next(x for x in identifiants if x not in libres)):
            _lier_identites(con, lot, pid, libres, now, canal_id)
    elif creer:
        pid, _ = _creer_personne(con, lot, nom, mail, compte_id, now, identifiants, canal_id,
                                 telephone=telephone, messagerie_id=messagerie_id)
    if pid is None:
        return None, False, None
    lot["auteurs"][cle] = pid
    return pid, voie == "creer", _nature_de(con, pid)


def _groupes_de(con, lot, pid):
    if pid is None:
        return []
    if pid not in lot["groupes"]:
        lot["groupes"][pid] = [r["groupe_id"] for r in depot.tous(
            con, "SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL", (pid,))]
    return lot["groupes"][pid]


def couverture_mandat_auto(con, lot, canal_id, canal_type, pid, sujet_pressenti=None):
    """(couvert, sujets à qualifier) : couvert si le message est automatique sous mandat sans sujet, OU s'il le deviendrait
    une fois son sujet qualifié (mandat par sujet ; `sujets` non vide = « sous réserve de qualifier »). Le
    sujet hérité n'engage toujours pas la matrice : il ne fait que passer en tête des sujets à qualifier."""
    contexte = {"canal_id": canal_id, "canal_type": canal_type, "sujet_id": None,
                "interlocuteurs": [{"personne_id": pid, "groupes": _groupes_de(con, lot, pid)}]}
    mode = regles.resoudre_mode(lot["matrice"], contexte)
    sujets = [s["sujet_id"] for s in regles.auto_si_qualifie(lot["matrice"], contexte, sujet_pressenti)]
    return bool(sujets) or (mode["envoi"] == "auto" and mode["mandat_id"] is not None), sujets


def couvert_par_mandat_auto(con, lot, canal_id, canal_type, pid):
    return couverture_mandat_auto(con, lot, canal_id, canal_type, pid)[0]


# ======================================================================
# Canaux, événements, messages
# ======================================================================

def _poser_lien_unique(con, objet_table, objet_id, systeme, type_, valeur):
    """Stores or updates a single metadata link in `lien` (no schema migration, no duplicate)."""
    r = depot.un(con, "SELECT id, valeur FROM lien WHERE objet_table=? AND objet_id=? AND systeme=? AND type=? "
                      "ORDER BY id DESC LIMIT 1", (objet_table, objet_id, systeme, type_))
    if r is None:
        depot.inserer(con, "lien", {"objet_table": objet_table, "objet_id": objet_id, "systeme": systeme,
                                    "type": type_, "valeur": str(valeur)})
    elif r["valeur"] != str(valeur):
        con.execute("UPDATE lien SET valeur=? WHERE id=?", (str(valeur), r["id"]))


def _appliquer_etats_lecture(con, lot, resultat):
    """Updates source read/unread metadata links (`non_lu_source` on channels, `lu_source` on messages)
    without closing any message (reading at the source is a fact, never an automatic closure).

    Supports both conversation-level updates (`{"canal_ref", "non_lu", "dernier_message_ref"}`)
    and message-level updates (`{"canal_ref", "ref_message", "lu"}`).
    """
    etats = resultat.get("etats_lecture") or ()
    if not etats:
        return
    systeme = lot["systeme"]
    compte_id = lot.get("compte_id")
    for item in etats:
        if not isinstance(item, dict):
            continue
        ref = item.get("canal_ref")
        if not ref:
            continue
        if compte_id is not None:
            row = depot.un(con, "SELECT id FROM canal WHERE systeme=? AND compte_id=? AND ref_externe=?",
                           (systeme, compte_id, ref))
            if row is None:
                row = depot.un(con, "SELECT id FROM canal WHERE systeme=? AND compte_id IS NULL AND ref_externe=?",
                               (systeme, ref))
        else:
            row = depot.un(con, "SELECT id FROM canal WHERE systeme=? AND ref_externe=? ORDER BY id LIMIT 1",
                           (systeme, ref))
        if row is None:
            continue
        cid = row["id"]
        if "ref_message" in item and isinstance(item.get("lu"), bool):
            cible = depot.un(con, "SELECT id, recu_le FROM message WHERE canal_id=? AND ref_message=? AND de_titulaire=0",
                             (cid, item["ref_message"]))
            if cible is None:
                continue
            if item["lu"]:
                for msg in depot.tous(con, "SELECT id FROM message WHERE canal_id=? AND de_titulaire=0 AND recu_le<=?",
                                      (cid, cible["recu_le"])):
                    _poser_lien_unique(con, "message", msg["id"], systeme, "lu_source", "1")
            else:
                _poser_lien_unique(con, "message", cible["id"], systeme, "lu_source", "0")
            continue
        non_lu = item.get("non_lu")
        if not isinstance(non_lu, bool):
            continue
        _poser_lien_unique(con, "canal", cid, systeme, "non_lu_source", "1" if non_lu else "0")
        if not non_lu:
            for msg in depot.tous(con, "SELECT id FROM message WHERE canal_id=? AND de_titulaire=0", (cid,)):
                _poser_lien_unique(con, "message", msg["id"], systeme, "lu_source", "1")
        else:
            dernier_ref = item.get("dernier_message_ref")
            cible = (depot.un(con, "SELECT id FROM message WHERE canal_id=? AND ref_message=? AND de_titulaire=0",
                              (cid, dernier_ref))
                     if dernier_ref else None)
            if cible is None:
                cible = depot.un(con, "SELECT id FROM message WHERE canal_id=? AND de_titulaire=0 "
                                      "ORDER BY recu_le DESC, id DESC LIMIT 1", (cid,))
            if cible is not None:
                _poser_lien_unique(con, "message", cible["id"], systeme, "lu_source", "0")


def _canal(con, lot, ref, c, now):
    """(canal_id, type) : le crée (avec ses liens) ou le met à jour (titre) ; membres vus enregistrés."""
    if ref in lot["canaux"]:
        return lot["canaux"][ref]
    systeme = lot["systeme"]
    compte_id = lot.get("compte_id")
    espace_id = lot.get("espace_id")
    if compte_id is not None:
        row = depot.un(con, "SELECT id, type, titre FROM canal WHERE systeme=? AND compte_id=? AND ref_externe=?",
                       (systeme, compte_id, ref))
        if row is None:
            row = depot.un(con, "SELECT id, type, titre FROM canal WHERE systeme=? AND compte_id IS NULL AND ref_externe=?",
                           (systeme, ref))
            if row is not None:
                con.execute("UPDATE canal SET compte_id=?, espace_id=COALESCE(espace_id, ?), outil=COALESCE(outil, ?) WHERE id=?",
                            (compte_id, espace_id, esp_pur.outil_de(systeme, row["type"]), row["id"]))
    else:
        row = depot.un(con, "SELECT id, type, titre FROM canal WHERE systeme=? AND ref_externe=? ORDER BY id LIMIT 1",
                       (systeme, ref))
    if row is None:
        type_ = (c or {}).get("type") or "chat_groupe"
        outil = (c or {}).get("outil") or esp_pur.outil_de(systeme, type_)
        cid = depot.inserer(con, "canal", {
            "systeme": systeme, "type": type_, "ref_externe": ref,
            "titre": (c or {}).get("titre"), "compte_id": compte_id, "espace_id": espace_id, "outil": outil,
        }, par="code", tracer=True)
        depot.lier(con, "canal", cid, systeme, "chat_id" if type_ != "conversation_mail" else "conversation_id", ref)
        row = {"id": cid, "type": type_, "titre": (c or {}).get("titre")}
    elif c and c.get("titre") and c["titre"] != row["titre"]:
        depot.modifier(con, "canal", row["id"], {"titre": c["titre"]}, par="code")
    lot["canaux"][ref] = (row["id"], row["type"])
    if c:
        rattacher_membres(con, lot, row["id"], c.get("membres") or [], now, row["type"])
        if isinstance(c.get("non_lu"), bool):
            _poser_lien_unique(con, "canal", row["id"], systeme, "non_lu_source", "1" if c["non_lu"] else "0")
    return lot["canaux"][ref]


def rattacher_membres(con, lot, canal_id, membres, now, canal_type=None):
    """Écrit `canal_membre` AVEC la personne (lot N11) : par identifiant (adresse, id de compte, téléphone E.164,
    messagerie_id), jamais par le nom (visum#144) -> création `a_qualifier` dans un chat 1-à-1 (l'interlocuteur est
    forcément quelqu'un). Les adresses ou téléphones du titulaire le rattachent au titulaire. Un membre porte
    `ref_compte = compte_id or messagerie_id`, mais `messagerie_id` n'est jamais écrit comme identité `compte_id`."""
    lignes = depot.tous(con, "SELECT id, mail, nom, personne_id, ref_compte FROM canal_membre WHERE canal_id=? "
                             "AND parti_le IS NULL ORDER BY id", (canal_id,))
    adresses = lot.get("adresses_titulaire") or ()
    telephones = lot.get("telephones_titulaire") or ()
    for m in membres:
        compte = m.get("compte_id") or None
        msg_id = (m.get("messagerie_id") or "").strip() or None
        tel = m.get("telephone") or None
        ref_compte = compte or msg_id
        if not (ref_compte or tel or (m.get("mail") or "").strip() or noms.normaliser(m.get("nom"))):
            continue
        deja = membres_mod.ligne_du_membre(lignes, m)
        if deja is not None and deja["personne_id"] is not None and (deja["ref_compte"] or not ref_compte):
            con.execute("UPDATE canal_membre SET vu_le=? WHERE id=?", (now, deja["id"]))
            continue
        mail = (m.get("mail") or "").strip().lower() if m.get("mail_certain", True) else ""
        tel_norm = telephone_mod.essayer(tel) if tel else None
        if (mail and mail in adresses) or (tel_norm and tel_norm in telephones):
            pid = _titulaire_id(con, lot)
        else:
            creer = (canal_type == "chat_1a1"
                     and (bool(adresses) or bool(telephones) or bool(tel_norm) or bool(msg_id))
                     and (deja is None or deja["personne_id"] is None))
            pid, _, _ = rattacher_auteur(con, lot, m.get("nom"), mail, compte, now, creer=creer, canal_id=canal_id,
                                         telephone=tel, messagerie_id=msg_id)
        if deja is not None:
            con.execute("UPDATE canal_membre SET vu_le=?, personne_id=COALESCE(personne_id, ?), "
                        "ref_compte=COALESCE(ref_compte, ?) WHERE id=?", (now, pid, ref_compte, deja["id"]))
            deja.update(personne_id=deja["personne_id"] or pid, ref_compte=deja["ref_compte"] or ref_compte)
            continue
        ligne = {"canal_id": canal_id, "personne_id": pid, "mail": m.get("mail"), "nom": m.get("nom"), "attendu": 0,
                 "vu_le": now, "ref_compte": ref_compte}
        lignes.append(dict(ligne, id=depot.inserer(con, "canal_membre", ligne)))


def _canal_agenda(con, lot, now):
    return _canal(con, lot, "agenda", {"type": "agenda", "titre": "Agenda", "membres": []}, now)


def analyse_est_bloc(sujet):
    return mise_en_forme.est_bloc(sujet)


def _ecrit_par_nous(con, gid, now, minutes=15):
    """Une écriture d'agenda de l'application sur cet événement date de moins de `minutes` minutes (curseur
    `agenda`/`ecrit:<id>`, posé par `services_agenda`) : le changement vu est le nôtre, pas une nouvelle."""
    le = depot.lire_curseur(con, "agenda", "ecrit:%s" % gid)
    return bool(le) and temps.analyser(now) - temps.analyser(le) < timedelta(minutes=minutes)


def _ecrire_champs_agenda(con, lot, eid, ev, now, canal_id=None):
    """Champs d'agenda du lot N10 et participants (remplacés) d'un événement déjà en base."""
    con.execute("UPDATE evenement SET reponse_titulaire=?, est_organisateur=?, montre_comme=?, toute_journee=?, "
                "type_evenement=?, signature_agenda=?, bloc=MAX(bloc, ?), agenda_id=?, agenda_nom=? WHERE id=?",
                (ev.get("reponse_titulaire"), int(bool(ev.get("est_organisateur"))), ev.get("montre_comme"),
                 int(bool(ev.get("toute_journee"))), ev.get("type_evenement"), ev.get("signature_agenda"),
                 int(analyse_est_bloc(ev.get("sujet"))), ev.get("agenda_id"), ev.get("agenda_nom"), eid))
    con.execute("DELETE FROM evenement_participant WHERE evenement_id=?", (eid,))
    for p in ev.get("participants") or []:
        ppid, _, _ = rattacher_auteur(con, lot, p.get("nom"), p.get("mail"), None, now, creer=False,
                                      canal_id=canal_id)
        depot.inserer(con, "evenement_participant", {"evenement_id": eid, "personne_id": ppid, "nom": p.get("nom"),
                                                     "mail": p.get("mail"), "reponse": p.get("reponse"),
                                                     "role": p.get("role")})


def _etendre_identifiants(con, lot, ids):
    """Identifiers bridged through the `evenement` table (scope of the lot): an `event_id` gains
    the row's `ical_uid`, an `ical_uid` gains the row's `ref_evenement`. Deterministic only:
    a row outside `(systeme, compte_id, espace_id)` never bridges."""
    ids = set(ids or ())
    if not ids:
        return ids
    refs = [v for t, v in ids if t == "event_id"]
    uids = [v for t, v in ids if t == "ical_uid"]
    clauses, params = [], [lot["systeme"], lot.get("compte_id"), lot.get("espace_id")]
    if refs:
        clauses.append("e.ref_evenement IN (%s)" % ",".join("?" * len(refs)))
        params += refs
    if uids:
        clauses.append("e.ical_uid IN (%s)" % ",".join("?" * len(uids)))
        params += uids
    if not clauses:
        return ids
    for r in depot.tous(con, "SELECT e.ref_evenement, e.ical_uid FROM evenement e "
                             "JOIN canal c ON c.id=e.canal_id WHERE c.systeme=? "
                             "AND (e.compte_id IS ?) AND (e.espace_id IS ?) AND (%s)"
                             % " OR ".join(clauses), params):
        if r.get("ical_uid") and r["ref_evenement"] in refs:
            ids.add(("ical_uid", r["ical_uid"]))
        if r.get("ref_evenement") and r["ical_uid"] in uids:
            ids.add(("event_id", r["ref_evenement"]))
    return ids


def _candidats_dedup_base(con, lot, sorte):
    """Messages already stored that a calendar dedup may pair with (visum#320): rows of `lien`
    (`ical_uid`/`event_id`) on a mail canal (`mails`) or on the agenda canal (`agenda`), in the
    lot's `(systeme, compte_id, espace_id)` scope, not ignored, not from the owner, and not
    already paired (`agenda_dedup` link; a handled first wake-up still pairs within the window).
    `[{message_id, identifiants, recu_le, apparie}]`."""
    systeme, compte_id, espace_id = lot["systeme"], lot.get("compte_id"), lot.get("espace_id")
    canal_type = "conversation_mail" if sorte == "mails" else "agenda"
    lignes = depot.tous(con, """
        SELECT l.objet_id AS message_id, l.type AS type_lien, l.valeur, m.recu_le
        FROM lien l JOIN message m ON m.id=l.objet_id JOIN canal c ON c.id=m.canal_id
        WHERE l.objet_table='message' AND l.systeme=? AND l.type IN ('ical_uid','event_id')
          AND c.systeme=? AND c.type=? AND (c.compte_id IS ?) AND (c.espace_id IS ?)
          AND m.statut <> 'ignore' AND m.de_titulaire = 0""",
                        (systeme, systeme, canal_type, compte_id, espace_id))
    if not lignes:
        return []
    dedup = depot.tous(con, "SELECT objet_id, valeur FROM lien WHERE objet_table='message' "
                            "AND systeme=? AND type='agenda_dedup'", (systeme,))
    apparies = {r["objet_id"] for r in dedup}
    if sorte == "agenda":       # an Ordre 2 link sits on the mail, its value naming the agenda message
        for r in dedup:
            try:
                apparies.add(int(r["valeur"]))
            except (TypeError, ValueError):
                pass
    par_id = {}
    for l in lignes:
        e = par_id.setdefault(l["message_id"], {"message_id": l["message_id"], "identifiants": set(),
                                                "recu_le": l["recu_le"],
                                                "apparie": l["message_id"] in apparies})
        e["identifiants"].add((l["type_lien"], l["valeur"]))
    return list(par_id.values())


def _existants_dedup(con, lot, sorte):
    """Candidates of one kind (`mails`/`agenda`) from this pass's lot and from the database,
    merged by message id, identifiers bridged through `evenement`."""
    cle = "reunions_mails" if sorte == "mails" else "reunions_agenda"
    par_id = {}
    for e in lot.get(cle) or ():
        par_id[e["message_id"]] = {"message_id": e["message_id"],
                                   "identifiants": set(e.get("identifiants") or ()),
                                   "recu_le": e.get("recu_le"), "apparie": bool(e.get("apparie"))}
    for e in _candidats_dedup_base(con, lot, sorte):
        deja = par_id.get(e["message_id"])
        if deja is None:
            par_id[e["message_id"]] = e
        else:
            deja["identifiants"] |= e["identifiants"]
            deja["apparie"] = deja["apparie"] or e["apparie"]
            deja["recu_le"] = deja["recu_le"] or e["recu_le"]
    sortie = list(par_id.values())
    for e in sortie:
        e["identifiants"] = _etendre_identifiants(con, lot, e["identifiants"])
    return sortie


def _marquer_apparie(lot, cle, message_id):
    for e in lot.get(cle) or ():
        if e["message_id"] == message_id:
            e["apparie"] = True


def _enregistrer_evenement(con, lot, ev, now, amorce, infos):
    """Insère ou met à jour un événement ; rend 'nouveau'|'modifie'|'inchange'. Un changement notable hors
    amorçage devient un message de l'agenda si une règle de suivi le met en `urgent` ou `checkpoint` (visum#26), ou, sans
    règle (ou en `follow`), si c'est une réunion déplacée ou annulée par un autre (visum#167) : elle réveille quand son
    ancienne ou sa nouvelle heure est proche, sinon elle attend le point. Le reste ne dit rien."""
    gid = ev["ref_evenement"]
    ag_id = ev.get("agenda_id")
    ref_canal_ag = ("agenda:%s" % ag_id) if ag_id else "agenda"
    canal_ag_id, _ = _canal(con, lot, ref_canal_ag, {"type": "agenda", "titre": ev.get("agenda_nom") or "Agenda", "membres": []}, now)
    compte_id, espace_id = lot.get("compte_id"), lot.get("espace_id")
    if compte_id is None:       # lecture hors d'une passe : l'événement a le compte de son agenda (visum#135)
        agenda = depot.un(con, "SELECT compte_id, espace_id FROM canal WHERE id=?", (canal_ag_id,)) or {}
        compte_id, espace_id = agenda.get("compte_id"), agenda.get("espace_id")
    champs = "id, signature, signature_agenda, debut, fin, annule, reponse_titulaire, organisateur_id"
    ligne = depot.un(con, "SELECT %s FROM evenement WHERE canal_id=? AND ref_evenement=?" % champs, (canal_ag_id, gid))
    if ligne is None:
        ligne = depot.un(con, "SELECT %s FROM evenement WHERE canal_id IS NULL AND ref_evenement=?" % champs, (gid,))
    if ligne and ligne["signature"] == ev["signature"]:
        # lot N10 : même événement pour les réveils, mais les champs d'agenda (réponse du titulaire, showAs, rôles…) ont pu
        # changer ou n'avoir jamais été lus : mise à jour SILENCIEUSE (aucun message, aucun réveil)
        con.execute("UPDATE evenement SET vu_le=?, annule=?, canal_id=?, compte_id=COALESCE(?, compte_id), "
                    "espace_id=COALESCE(?, espace_id) WHERE id=?",
                    (now, int(bool(ev.get("annule"))), canal_ag_id, compte_id, espace_id, ligne["id"]))
        if ligne["signature_agenda"] != ev.get("signature_agenda"):
            _ecrire_champs_agenda(con, lot, ligne["id"], ev, now, canal_ag_id)
        return "inchange"
    avant = ligne or ev.get("ancien")       # visum#167 : la date que remplace celle d'une série déplacée
    changement = "modifie" if avant else "nouveau"
    if not avant and ev.get("changement") == "inchange":
        changement = "inchange"                 # connu du curseur, pas de la base : on enregistre sans rien signaler
    pid, _, _ = rattacher_auteur(con, lot, ev.get("organisateur_nom"), ev.get("organisateur_mail"), None, now, creer=False,
                                 canal_id=canal_ag_id)
    if pid is None and ligne and ev.get("relu"):
        pid = ligne["organisateur_id"]      # une annulation relue peut ne plus nommer l'organisateur
    valeurs = {"ical_uid": ev.get("ical_uid"), "sujet": ev.get("sujet"), "debut": ev.get("debut"), "fin": ev.get("fin"),
               "organisateur_id": pid, "organisateur_nom": ev.get("organisateur_nom"),
               "en_ligne": int(bool(ev.get("en_ligne"))), "annule": int(bool(ev.get("annule"))),
               "modifie_source_le": ev.get("modifie_source_le"), "signature": ev["signature"],
               "canal_id": canal_ag_id, "compte_id": compte_id, "espace_id": espace_id}
    if ligne:
        eid = ligne["id"]
        depot.modifier(con, "evenement", eid, valeurs, par="code")
    else:
        valeurs["ref_evenement"] = gid
        eid = depot.inserer(con, "evenement", valeurs)
        depot.lier(con, "evenement", eid, lot["systeme"], "event_id", gid)
    _ecrire_champs_agenda(con, lot, eid, ev, now, canal_ag_id)
    con.execute("UPDATE evenement SET vu_le=? WHERE id=?", (now, eid))
    if amorce or changement == "inchange":
        return changement
    if ev.get("est_organisateur") or analyse_est_bloc(ev.get("sujet")) or _ecrit_par_nous(con, gid, now):
        return changement       # lot N10 : un changement qu'a fait le titulaire (ou l'assistant) lui-même n'est pas une nouvelle
    if ev.get("fin") and ev["fin"] < now:
        return changement       # événement déjà terminé : rien à signaler (un réveil pour une réunion passée n'a aucun sens)
    typ = type_evenement(ev.get("annule"), changement)
    verbe = i18n.t({"agenda_annule": "msg.collecte.event_cancelled", "agenda_modifie": "msg.collecte.event_modified",
                    "agenda_nouveau": "msg.collecte.event_new"}[typ])
    objet = ev.get("sujet")
    corps = i18n.t("msg.collecte.event_body", verbe=verbe, objet=objet or i18n.t("msg.collecte.untitled"),
                   debut=temps.heure_locale(ev["debut"]), fin=temps.heure_locale(ev["fin"]))
    # visum#26 : un changement d'agenda ne devient un message que si une règle de suivi le met en `urgent` ou
    # `checkpoint` (axe `event_change`, ou l'organisateur...), comme les règles d'urgence avant
    res = niveau_message(con, lot, {"auteur_personne_id": pid, "auteur_mail": ev.get("organisateur_mail"),
                                    "type": typ, "canal_type": "agenda", "compte_id": compte_id}, None)
    mouvement = ag_pur.changement_reunion(avant, ev)
    suite = ag_pur.suite_changement(
        mouvement, bool(mouvement) and ag_pur.changement_proche(avant, ev, now, reglages.entier("meeting_change_days")),
        res["niveau"], res["regle"] is not None)
    if suite is None:
        return changement
    serie = ev.get("serie") or ev.get("ical_uid")
    if serie:                               # un changement de toute une série : un seul message
        if serie in lot.setdefault("series_agenda", set()):
            return changement
        lot["series_agenda"].add(serie)
    if mouvement:
        ancienne, nouvelle = (ag_pur.plage_claire(e["debut"], e["fin"]) for e in (avant, ev))
        cle = "moved" if mouvement == "moved" else "gone" if ev.get("relu") else "cancelled"
        corps = i18n.t("msg.collecte.meeting_" + cle, objet=objet or i18n.t("msg.collecte.untitled"), ancienne=ancienne,
                       nouvelle=nouvelle)
        if ev.get("serie"):
            corps += i18n.t("msg.collecte.meeting_series")
    u = {"urgence": "aucune", "regle_suivi_id": None} if suite != "rule" else {
        "urgence": suivi.urgence_de(res), "regle_suivi_id": suivi.regle_d_urgence(res)}     # visum#137
    ids_agenda = ag_pur.identifiants_evenement(ev.get("ical_uid"), gid)     # visum#320
    if changement != "nouveau":
        # Ordre 1 (mail then agenda): a meeting mail already collected covers this reschedule
        # or cancellation; the event above stays updated, no second synthetic wake-up is made.
        mail_mid = ag_pur.correspond_evenement(
            _etendre_identifiants(con, lot, ids_agenda), ev.get("modifie_source_le") or now,
            _existants_dedup(con, lot, "mails"))
        if mail_mid:
            _marquer_apparie(lot, "reunions_mails", mail_mid)
            depot.lier(con, "message", mail_mid, lot["systeme"], "agenda_dedup", ev["signature"])
            return changement
    ref = "evt:%s:%s" % (gid, ev["signature"])
    if depot.un(con, "SELECT id FROM message WHERE ref_message=?", (ref,)):      # revenue à un état déjà signalé
        ref += ":" + now
    canal_id, canal_type = _canal_agenda(con, lot, now)
    mid = depot.inserer(con, "message", {
        "canal_id": canal_id, "ref_message": ref, "auteur_personne_id": pid,
        "auteur_nom": ev.get("organisateur_nom"), "auteur_mail": ev.get("organisateur_mail"), "de_titulaire": 0,
        "recu_le": ev.get("modifie_source_le") or now, "objet": objet, "corps_texte": corps, "a_pieces": 0,
        "urgence": u["urgence"], "regle_suivi_id": u["regle_suivi_id"], "statut": "nouveau",
        "passe_id": lot["passe_id"]})
    depot.ajouter_etat(con, "message_statut", "message_id", mid, "nouveau", par="code", raison="collecte (agenda)", le=now)
    for type_, valeur in sorted(ids_agenda):       # visum#320: a later invite mail may pair with this one
        depot.lier(con, "message", mid, lot["systeme"], type_, valeur)
    lot.setdefault("reunions_agenda", []).append(
        {"message_id": mid, "identifiants": set(ids_agenda),
         "recu_le": ev.get("modifie_source_le") or now, "apparie": False})
    infos.append({"id": mid, "canal_id": canal_id, "canal_type": canal_type, "urgence": u["urgence"],
                  "couvert_par_mandat_auto": False, "sujet_a_cadrer": False, "recu_le": now, "de_titulaire": False,
                  "message_entrant": suite == "wake" and bool(lot.get("message_entrant_actif")), "nature": "agenda"})
    return changement


def relire_absents(con, connecteur, resultat, now, opts, compte_id=None):
    """Les réunions à venir connues que l'agenda, lu en entier, ne montre plus (visum#167) : déplacées hors de la fenêtre,
    annulées, ou retirées. Chacune est relue par son id (lecture seule, `RELECTURES_PAR_PASSE` au plus) et rejoint les
    événements du résultat ; une introuvable est notée retirée, sans rien signaler. Ne touche pas à la base."""
    lire = getattr(connecteur, "lire_evenement", None)
    if not resultat.get("agenda_lu") or lire is None:
        return
    systeme = getattr(connecteur, "NOM", None) or registre.systeme()
    connus = depot.tous(con, "SELECT e.* FROM evenement e JOIN canal c ON c.id=e.canal_id WHERE c.systeme=? AND e.fin>? "
                             "AND (? IS NULL OR e.compte_id=?)", (systeme, now, compte_id, compte_id))
    evenements = resultat["evenements"]
    manquants = ag_pur.absents(connus, {e["ref_evenement"] for e in evenements}, resultat["agenda_lu"], now)
    retires, relus = resultat.setdefault("evenements_retires", []), resultat.setdefault("evenements_relus", [])
    deplacees = ag_pur.series_deplacees(manquants, connus, evenements, now)
    for ligne, neuf in deplacees.values():
        neuf["ancien"] = {k: ligne[k] for k in ("debut", "fin", "annule", "reponse_titulaire")}
    retires += [e["id"] for e in manquants if e.get("ical_uid") in deplacees]
    limite = temps.vers_utc_iso(temps.analyser(now) - timedelta(hours=ag_pur.RELECTURE_HEURES))
    a_lire = [e for e in manquants if e.get("ical_uid") not in deplacees and (
        depot.lire_curseur(con, "agenda", "relu:%s" % e["ref_evenement"]) or "") < limite]
    filtre = {"filtre": opts.get("agendas_gmail") or "*"} if getattr(connecteur, "FILTRE_AGENDAS", False) else {}
    for ligne in a_lire[:ag_pur.RELECTURES_PAR_PASSE]:
        try:
            trouves = lire(ligne["ref_evenement"], **filtre)
        except Exception as e:
            if getattr(e, "statut", None) not in (404, 410):        # relue à la passe suivante
                resultat.setdefault("avertissements", []).append(
                    i18n.t("msg.collecte.meeting_reread_failed", erreur=type(e).__name__))
                break
            trouves = []
        relus.append(ligne["ref_evenement"])
        if not trouves:
            retires.append(ligne["id"])
            continue
        ev = dict(trouves[0], ref_evenement=ligne["ref_evenement"], changement="modifie", relu=True)
        for k in ("debut", "fin", "sujet", "ical_uid", "organisateur_nom", "agenda_id", "agenda_nom"):
            ev[k] = ev.get(k) or ligne[k]           # une annulation peut revenir presque vide
        if ev.get("annule") or ev["signature"] != ligne["signature"]:
            evenements.append(ev)


def relire_absents_sans_risque(con, connecteur, resultat, now, opts, compte_id=None):
    """`relire_absents`, dont un échec est un avertissement, jamais une passe ratée : le résultat reste celui de la
    lecture, sans rien de partiel."""
    evenements = list(resultat.get("evenements") or [])
    try:
        relire_absents(con, connecteur, resultat, now, opts, compte_id)
    except Exception as e:
        resultat["evenements"] = evenements
        for ev in evenements:
            ev.pop("ancien", None)
        for cle in ("evenements_retires", "evenements_relus"):
            resultat.pop(cle, None)
        resultat.setdefault("avertissements", []).append(
            i18n.t("msg.collecte.meeting_reread_failed", erreur=type(e).__name__))


def _rattachement_canal(con, lot, canal_id):
    """Dernier (sujet_id, dossier_id) rattaché dans la discussion, ou (None, None)."""
    if canal_id not in lot["rattachement"]:
        r = depot.un(con, "SELECT sujet_id, dossier_id FROM message WHERE canal_id=? AND (sujet_id IS NOT NULL "
                          "OR dossier_id IS NOT NULL) ORDER BY recu_le DESC, id DESC LIMIT 1", (canal_id,))
        lot["rattachement"][canal_id] = (r["sujet_id"], r["dossier_id"]) if r else (None, None)
    return lot["rattachement"][canal_id]


def decider_emetteur(message, ids_envoi, marque=None, ecritures=None, titre_canal=None):
    """Qui a écrit ce message (pur) : voir `noyau/emetteur.py`. `message["de_titulaire"]` : l'auteur Graph est le titulaire."""
    return emetteur_mod.decider_emetteur(message, ids_envoi, marque, ecritures, titre_canal)


def lire_journal_ecritures(chemin=None):
    """`ecritures.log` en lecture seule -> écritures Teams exploitables ; [] si illisible (jamais d'échec de collecte)."""
    chemin = chemin or os.environ.get("ASSISTANT_ECRITURES_LOG") or plateforme.chemin_ecritures_log()
    try:
        with open(chemin, encoding="utf-8", errors="replace") as f:
            return emetteur_mod.lire_ecritures(f.read())
    except OSError:
        return []


def corriger_emetteurs_envoyes(con):
    """Course : l'id Graph d'un envoi est écrit APRÈS la collecte du message. À chaque passe, tout message dont l'id est
    dans `envoi` devient `assistant` (nombre de lignes corrigées rendu)."""
    return con.execute("""UPDATE message SET emetteur='assistant'
        WHERE ref_message IN (SELECT ref_message FROM envoi WHERE ref_message IS NOT NULL)
          AND (emetteur IS NULL OR emetteur<>'assistant')""").rowcount


def enregistrer_destinataires(con, lot, message_id, destinataires, now, creer=False, canal_id=None):
    """Destinataires (to/cc) d'un mail dans `message_destinataire` (lot N9) ; idempotent (index unique). Rattachés comme
    des auteurs de mail (par l'adresse, jamais par le nom) ; `creer` : les inconnus sont créés
    « à qualifier » (mails ENVOYÉS par le titulaire seulement : on ne crée pas une personne par adresse en copie d'un reçu).
    Rend le nombre de lignes ajoutées."""
    ajoutes = 0
    for d in destinataires or []:
        if not (d.get("mail") or d.get("nom")) or d.get("role") not in ("to", "cc"):
            continue
        # Le titulaire est enregistré comme les autres : « le titulaire : to » doit se lire. L'inventaire l'écarte lui-même
        # (`noyau/inventaire.agreger`), et on ne crée jamais sa fiche ici.
        est_titulaire = (d.get("mail") or "").lower() in (lot.get("adresses_titulaire") or ())
        pid, _, _ = rattacher_auteur(con, lot, d.get("nom"), d.get("mail"), None, now, creer=creer and not est_titulaire,
                                     canal_id=canal_id)
        cur = con.execute("INSERT OR IGNORE INTO message_destinataire (message_id, personne_id, nom, mail, role) "
                          "VALUES (?,?,?,?,?)", (message_id, pid, d.get("nom"), (d.get("mail") or "").lower() or None, d["role"]))
        ajoutes += cur.rowcount
    return ajoutes


def _enregistrer_message(con, lot, m, canal_id, canal_type, now, amorce, infos, compte, raison_amorce=None):
    gid = m["ref_message"]
    if depot.un(con, "SELECT id FROM message WHERE ref_message=?", (gid,)):
        compte["deja_connus"] += 1
        return
    if m.get("internet_message_id"):
        # même internet_message_id sous un autre id Graph = mail déplacé (Outlook) : pas de doublon,
        # l'id du message existant est mis à jour, sans urgence ni réveil.
        existants = depot.tous(con, "SELECT id, canal_id, ref_conversation, ref_message, recu_le, statut "
                                    "FROM message WHERE internet_message_id=?", (m["internet_message_id"],))
        voie, cible = decider_mail_deplace(existants, gid, canal_id, m.get("ref_conversation"), m["recu_le"],
                                           lot.get("ids_passes"))
        if voie == "deplace":
            _deplacer_mail(con, cible, m, now)
            compte["deplaces"] += 1
            return
    if "ids_envoi" not in lot:
        lot["ids_envoi"] = {r["ref_message"] for r in depot.tous(
            con, "SELECT ref_message FROM envoi WHERE ref_message IS NOT NULL")}
        lot["ecritures"] = lire_journal_ecritures()
    titres = lot.setdefault("titres", {})
    if canal_id not in titres:
        r = depot.un(con, "SELECT titre FROM canal WHERE id=?", (canal_id,))
        titres[canal_id] = r["titre"] if r else None
    titre = titres[canal_id]
    emetteur = decider_emetteur(m, lot["ids_envoi"], ecritures=lot["ecritures"], titre_canal=titre)
    de_titulaire = bool(m.get("de_titulaire"))
    notes, auteur_nom = canal_type == "notes", m.get("auteur_nom")
    if notes:       # Graph signe tout du nom du titulaire : la marque et les envois de l'application départagent
        envoye = depot.un(con, "SELECT 1 FROM envoi WHERE ref_message=?", (gid,)) is not None
        de_titulaire = regles.auteur_message_notes(m.get("corps_texte"), envoye) == "titulaire"
        if not de_titulaire:
            auteur_nom = "assistant"
    if de_titulaire:
        pid, cree, nature = _titulaire_id(con, lot), False, "humain"
    elif notes:
        pid, cree, nature = None, False, "humain"
    else:
        pid, cree, nature = rattacher_auteur(con, lot, m.get("auteur_nom"), m.get("auteur_mail"),
                                             m.get("auteur_compte_id"), now,
                                             application_id=m.get("auteur_application_id"), canal_id=canal_id,
                                             telephone=m.get("auteur_telephone"),
                                             messagerie_id=m.get("auteur_messagerie_id"))
    sujet_id, dossier_id = _rattachement_canal(con, lot, canal_id)
    dossier = depot.un(con, "SELECT * FROM dossier WHERE id=?", (dossier_id,)) if dossier_id else None
    if notes:
        clos_raison = i18n.t("msg.collecte.reason_seeding") if amorce else (
            None if de_titulaire else i18n.t("msg.collecte.reason_assistant_notes"))
    else:
        clos_raison = i18n.t("msg.collecte.reason_owner_message") if de_titulaire else (
            i18n.t("msg.collecte.reason_seeding") if amorce else None)
    if amorce and raison_amorce:        # rattrapage historique (lot N9) : tout est clos « historique », même du titulaire
        clos_raison = raison_amorce
    urgence, regle_id, relance = "aucune", None, None
    reponse_reunion = m.get("reponse_reunion") if m.get("reponse_reunion") in regles.REPONSES_REUNION else None
    # visum#88 : une réponse de réunion sans commentaire n'écrit rien : aucune règle d'urgence, aucun réveil
    nue = regles.reponse_reunion_nue({"meeting_response": reponse_reunion, "corps_texte": m.get("corps_texte")})
    niveau = None
    if not clos_raison and not notes and not nue:
        niveau = _niveau_entrant(con, lot, m, canal_id, canal_type, pid, cree, nature, sujet_id, now)
        urgence = suivi.urgence_de(niveau)
        regle_id = suivi.regle_d_urgence(niveau)        # visum#137
        if dossier:
            relance = regles.echeance_relance({"statut": "nouveau", "recu_le": m["recu_le"]}, dossier, now,
                                              reglages.entier("reply_late_days"))
    repond = None
    if m.get("repond_a_ref"):
        r = depot.un(con, "SELECT id FROM message WHERE ref_message=?", (m["repond_a_ref"],))
        repond = r["id"] if r else None
    mid = depot.inserer(con, "message", {
        "canal_id": canal_id, "ref_message": gid, "ref_conversation": m.get("ref_conversation"),
        "internet_message_id": m.get("internet_message_id"), "repond_a_id": repond, "auteur_personne_id": pid,
        "auteur_nom": auteur_nom, "auteur_mail": m.get("auteur_mail"), "de_titulaire": int(de_titulaire),
        "emetteur": emetteur, "recu_le": m["recu_le"], "objet": m.get("objet"), "corps_texte": m.get("corps_texte"),
        "a_pieces": int(bool(m.get("a_pieces"))), "sujet_id": sujet_id, "dossier_id": dossier_id,
        "sujet_source": "herite" if sujet_id is not None else None, "urgence": urgence, "regle_suivi_id": regle_id, "statut": "nouveau", "echeance_relance": relance,
        "passe_id": lot["passe_id"], "source_class": classe_source_stockee(m.get("classe_source")),
        "meeting_response": reponse_reunion})
    depot.ajouter_etat(con, "message_statut", "message_id", mid, "nouveau", par="code", raison="collecte", le=now)
    for p in m.get("pieces") or []:
        depot.inserer(con, "piece", {"message_id": mid, "ref_piece": p.get("id"), "nom": p.get("nom"),
                                     "type": p.get("type"), "taille": p.get("taille")})
    for img in m.get("images") or []:
        # image collée (Teams : contenu hébergé ; mail : pièce « inline » cid:) enregistrée comme pièce,
        # SANS son contenu ; `ref_piece` = id du contenu hébergé (chat) ou de la pièce Graph (mail)
        depot.inserer(con, "piece", {"message_id": mid, "ref_piece": img.get("id"), "nom": img.get("nom"),
                                     "type": img.get("type"), "taille": img.get("taille"), "genre": "image"})
    depot.lier(con, "message", mid, lot["systeme"], "message_id", gid)
    if m.get("lu") is not None:
        _poser_lien_unique(con, "message", mid, lot["systeme"], "lu_source", "1" if m["lu"] else "0")
    ids_mail = ag_pur.identifiants_evenement(m.get("ical_uid"), m.get("evenement_ref"))     # visum#320
    if m.get("destinataires"):
        enregistrer_destinataires(con, lot, mid, m["destinataires"], now, creer=de_titulaire and canal_type == "conversation_mail",
                                  canal_id=canal_id)
    compte["inseres"] += 1
    if clos_raison:
        depot.ajouter_etat(con, "message_statut", "message_id", mid, "clos", par="code", raison=clos_raison, le=now)
        compte["de_titulaire" if de_titulaire else "amorces"] += 1
        # visum#416 : le message du titulaire reste clos (seul le réveil change) : il devient candidat du réveil
        # `message_entrant` de sa discussion — jamais un message de l'agent (pas de boucle), ni à l'amorçage,
        # ni en rattrapage historique, ni une réponse de réunion nue (visum#88), ni dans une discussion muette,
        # observée, ou un chat 1-à-1 dont l'interlocuteur est retenu par une règle d'expéditeur.
        if (de_titulaire and not notes and not amorce and not raison_amorce and not nue
                and emetteur not in emetteur_mod.DE_AGENT
                and peut_reveiller_echange(con, lot, canal_id, canal_type, sujet_id)):
            infos.append({"id": mid, "canal_id": canal_id, "canal_type": canal_type, "urgence": "aucune",
                          "recu_le": m["recu_le"], "de_titulaire": True, "emetteur": emetteur, "nature": "humain",
                          "message_entrant": False, "couvert_par_mandat_auto": False, "sujet_a_cadrer": False})
        return
    if notes:       # Le titulaire parle à l'assistant : réveil immédiat `titulaire`, ni « à cadrer » ni urgence
        infos.append({"id": mid, "canal_id": canal_id, "canal_type": canal_type, "urgence": "aucune",
                      "recu_le": m["recu_le"], "de_titulaire": True, "notes_titulaire": True, "nature": "humain",
                      "couvert_par_mandat_auto": False, "sujet_a_cadrer": False})
        return
    if nue:         # visum#88 : rien à signaler, le tri la range en `informational`
        return
    if m.get("type_message_reunion") in ("request", "cancel"):
        # visum#320: identity links only for a meeting invite or cancellation mail; an
        # informational calendar part (no type) never pairs and never suppresses a wake-up.
        for type_, valeur in sorted(ids_mail):
            depot.lier(con, "message", mid, lot["systeme"], type_, valeur)
        # Ordre 2 (agenda then mail, visum#320): a synthetic agenda message already collected
        # covers this invite mail. The mail stays in base, closed by code, and wakes nothing;
        # an ordinary or human mail (no type) never reaches here and is never closed by this.
        agenda_mid = ag_pur.correspond_evenement(
            _etendre_identifiants(con, lot, ids_mail), m["recu_le"],
            _existants_dedup(con, lot, "agenda")) if ids_mail else None
        if agenda_mid:
            _marquer_apparie(lot, "reunions_agenda", agenda_mid)
            depot.ajouter_etat(con, "message_statut", "message_id", mid, "clos", par="code",
                               raison=ag_pur.raison_doublon_agenda(agenda_mid), le=now)
            depot.lier(con, "message", mid, lot["systeme"], "agenda_dedup", str(agenda_mid))
            return
        lot.setdefault("reunions_mails", []).append(
            {"message_id": mid, "identifiants": set(ids_mail), "recu_le": m["recu_le"], "apparie": False})
    if canal_id not in lot["sans_rattachement"]:
        lot["sans_rattachement"][canal_id] = (sujet_id is None and dossier_id is None)
    # visum#26 : seuls `urgent` et `follow` gardent les réveils ; `checkpoint`, `watch` et `mute` ne réveillent plus
    reveille = niveau is None or suivi.reveille(niveau)
    entrant = False
    # visum#134, #175 : dans un groupe, une mention du titulaire réveille sans règle, et sous une règle `checkpoint`
    candidat = reveille or suivi.reveille(niveau, canal_type, m.get("mentionne_titulaire"))
    if lot.get("message_entrant_actif") and not de_titulaire and candidat:
        entrant = regles.message_entrant_concerne(
            {"emetteur": emetteur, "auteur_nom": m.get("auteur_nom"), "auteur_mail": m.get("auteur_mail"),
             "auteur_nature": nature, "destinataires": m.get("destinataires"), "classification": m.get("classification")},
            {"type": canal_type}, {"adresses_titulaire": lot.get("adresses_titulaire") or (),
                                   "groupe_suivi": candidat})
    couvert, a_qualifier = couverture_mandat_auto(con, lot, canal_id, canal_type, pid, sujet_pressenti=sujet_id)
    # visum#432 : un mandat auto ne lève `canal_auto` que si le niveau de suivi réveille (`candidat`, mention comprise)
    couvert, a_qualifier = regles.couverture_reveil(couvert, a_qualifier, candidat)
    infos.append({
        "id": mid, "canal_id": canal_id, "canal_type": canal_type, "urgence": urgence, "recu_le": m["recu_le"],
        "de_titulaire": False, "nature": nature, "message_entrant": entrant,
        "mentionne_titulaire": m.get("mentionne_titulaire"),
        "couvert_par_mandat_auto": couvert, "sujets_a_qualifier": a_qualifier,
        "sujet_a_cadrer": reveille and est_sujet_a_cadrer(urgence, nature, cree, lot["sans_rattachement"][canal_id])})


def _niveau_entrant(con, lot, m, canal_id, canal_type, pid, cree, nature, sujet_id, now):
    """Niveau de suivi d'un message d'autrui collecté (visum#26) -> {niveau, regle}."""
    canaux = lot.setdefault("canaux_suivi", {})
    if canal_id not in canaux:
        r = depot.un(con, "SELECT ref_externe, compte_id FROM canal WHERE id=?", (canal_id,))
        canaux[canal_id] = dict(r) if r else {}
    canal = canaux[canal_id]
    participe = False
    if canal_type in triage_mod.CANAUX_GROUPE:      # relu à chaque message : le lot peut contenir ceux du titulaire
        from . import services_triage
        participe = suivi.participe(services_triage.dernier_ecrit(con, canal_id), m["recu_le"],
                                    reglages.entier("group_active_days"))
    connu = pid is not None and not cree and pid in _connus(con, lot)
    classe = classe_source_stockee(m.get("classe_source"))
    defaut = suivi.niveau_defaut({
        "connu": connu, "automate": regles.est_automate(m.get("auteur_nom"), m.get("auteur_mail")),
        "auteur_nature": nature, "source_class": classe, "canal_type": canal_type, "titulaire_participe": participe,
        "reseau_social": registre.reseau_social(lot.get("systeme")),
        "role_titulaire": triage_mod.role_titulaire(m.get("destinataires"), lot.get("adresses_titulaire"))
        if canal_type == "conversation_mail" else None})
    return niveau_message(con, lot, {
        "auteur_personne_id": pid, "auteur_mail": m.get("auteur_mail"),
        "canal_id": canal_id, "canal_type": canal_type, "ref_externe": canal.get("ref_externe"), "sujet_id": sujet_id,
        "compte_id": lot.get("compte_id") or canal.get("compte_id"), "source_class": classe,
        "reseau_social": registre.reseau_social(lot.get("systeme"))}, defaut)


SQL_DISCUSSIONS = """SELECT m.id, m.canal_id, c.type AS canal_type, m.recu_le, m.emetteur, m.de_titulaire, m.statut,
    m.auteur_personne_id, s.par AS statut_par, s.le AS statut_le
    FROM message m JOIN canal c ON c.id=m.canal_id
    LEFT JOIN message_statut s ON s.id=(SELECT s2.id FROM message_statut s2 WHERE s2.message_id=m.id
                                        ORDER BY s2.le DESC, s2.id DESC LIMIT 1)
    WHERE m.canal_id IN (SELECT canal_id FROM message WHERE id IN (%s))
      AND m.recu_le>=(SELECT MIN(recu_le) FROM message WHERE id IN (%s))"""


def ids_repondus(lignes, ids):
    """Among `ids`, the messages the owner answered soon after (`regles.REPONSE_DIRECTE`), pur: they do not wake the
    agent, who settles them at the checkpoint (`to_confirm`, visum#132). `lignes` : rows of `SQL_DISCUSSIONS`."""
    par_canal = {}
    for l in lignes:
        par_canal.setdefault(l["canal_id"], []).append(l)
    sortie = set()
    for l in lignes:
        if l["id"] in ids:
            c = regles.couverture(l, par_canal[l["canal_id"]], l["canal_type"])
            if c and c["cause"] == regles.REPONSE_DIRECTE:
                sortie.add(l["id"])
    return sortie


def repondus(con, ids):
    """`ids_repondus` read from the database (nothing is written)."""
    ids = {int(i) for i in ids}
    if not ids:
        return set()
    marques = ",".join("?" * len(ids))
    return ids_repondus(depot.tous(con, SQL_DISCUSSIONS % (marques, marques), (*ids, *ids)), ids)


def marquer_repondus(infos, faits):
    """visum#416 : les candidats déjà répondus par le titulaire (`faits`) sont MARQUÉS `deja_repondu` au lieu d'être
    écartés du plan (visum#132 les attendait au point) : le réveil `message_entrant` les porte, en disant que seuls
    les messages du titulaire sont des demandes. Rend la liste (les dicts sont marqués sur place)."""
    for i in infos:
        if i["id"] in faits:
            i["deja_repondu"] = True
    return infos


def compter_nouveaux(infos):
    """Le travail neuf d'une passe (`passe.nouveaux`, `nouveaux_a_traiter`) : le compte d'avant visum#416 (pur). Les
    candidats d'échange (messages du titulaire clos, sans `notes_titulaire`) et les messages déjà répondus
    (`deja_repondu`) ne demandent rien — le réveil les porte, mais ils ne sont pas du neuf à traiter ; les messages
    du titulaire du chat de notes (`notes_titulaire`) et les messages d'autrui neuves comptent, comme avant."""
    return sum(1 for i in infos
               if not i.get("deja_repondu")
               and not (i.get("de_titulaire") and not i.get("notes_titulaire")))


def apparier_pieces(lignes, fraiches):
    """[(fresh attachment, id of its known row or None)] (pure): by remote id first, then by name among the rows no
    fresh id claims. The same listing twice pairs everything: nothing is added."""
    par_id = {l["ref_piece"]: l["id"] for l in lignes if l["ref_piece"]}
    pris = {par_id[f["id"]] for f in fraiches if f.get("id") in par_id}
    sortie = []
    for f in fraiches:
        pid = par_id.get(f.get("id"))
        if pid is None:
            pid = next((l["id"] for l in lignes if l["id"] not in pris and l["nom"] == f.get("nom")), None)
            pris.add(pid)
        sortie.append((f, pid))
    return sortie


def _pieces_du_message(m):
    return ([dict(p, genre="fichier") for p in m.get("pieces") or []]
            + [dict(i, genre="image") for i in m.get("images") or []])


def enregistrer_pieces(con, message_id, m):
    """The attachments of one message just read at the source, as the collection stores them, without duplicates.
    `a_pieces` follows: a mail that turns out to have none no longer counts as unread. Call inside a transaction."""
    _maj_pieces_deplacees(con, message_id, _pieces_du_message(m))
    connues = depot.un(con, "SELECT 1 FROM piece WHERE message_id=? LIMIT 1", (message_id,))
    depot.modifier(con, "message", message_id, {"a_pieces": int(bool(m.get("a_pieces") or connues))}, par="code")


def _maj_pieces_deplacees(con, message_id, fraiches):
    """id Graph des pièces d'un message déplacé — l'id d'une pièce dépend du message. `fraiches` :
    [{"id","nom","type","taille","genre"}] du listage frais (le plus récent). Par id s'il est déjà le bon, sinon
    par nom ; une pièce jamais vue est ajoutée ; une ligne sans correspond reste (un listage partiel ne doit pas
    perdre ce qui est su)."""
    lignes = depot.tous(con, "SELECT id, ref_piece, nom FROM piece WHERE message_id=?", (message_id,))
    for p, pid in apparier_pieces(lignes, fraiches):
        if pid is None:
            depot.inserer(con, "piece", {"message_id": message_id, "ref_piece": p.get("id"),
                                         "nom": p.get("nom"), "type": p.get("type"), "taille": p.get("taille"),
                                         "genre": p.get("genre") or "fichier"})
            continue
        depot.modifier(con, "piece", pid, {"ref_piece": p.get("id")}, par="code")


def _deplacer_mail(con, message_id, m, now):
    """le mail a changé de dossier côté Outlook (même internet_message_id, nouvel id Graph) : le
    message existant garde tout (statut, sujet, dossier…), seuls changent son id Graph et ceux de ses pièces.
    Aucune règle d'urgence, aucun réveil ; trace en `message_statut`."""
    avant = depot.un(con, "SELECT m.statut, c.systeme FROM message m JOIN canal c ON c.id=m.canal_id WHERE m.id=?",
                     (message_id,))
    depot.modifier(con, "message", message_id,
                   {"ref_message": m["ref_message"], "a_pieces": int(bool(m.get("a_pieces")))}, par="code")
    depot.lier(con, "message", message_id, avant["systeme"], "message_id", m["ref_message"])
    _maj_pieces_deplacees(con, message_id, _pieces_du_message(m))
    depot.ajouter_etat(con, "message_statut", "message_id", message_id, avant["statut"], par="code",
                       raison=raison_id_maj(), le=now)


def _section_message(canal_type):
    if canal_type == "notes":
        return "notes"
    if canal_type == "canal_equipe":
        return "canaux_equipe"
    return "mails" if canal_type == "conversation_mail" else "chats"


# visum#416 : les discussions qui ont un « échange du titulaire » : les chats et les mails. Le chat de notes a son
# motif `titulaire` immédiat ; l'agenda a ses règles ; le reste (notes, agenda, autres) n'a pas d'échange.
CANAUX_ECHANGE = ("chat_1a1", "chat_groupe", "canal_equipe", "conversation_mail")


def peut_reveiller_echange(con, lot, canal_id, canal_type, sujet_id=None):
    """visum#416 : cette discussion peut-elle réveiller l'agent sur l'échange du titulaire ? Une discussion muette
    ou observée reste silencieuse (`suivi.conversation_peut_reveiller`) ; seules les discussions de `CANAUX_ECHANGE`
    ont un échange. Dans un chat 1-à-1, une règle d'expéditeur tenant l'interlocuteur (mute/watch) rend la discussion
    silencieuse dans les deux sens (`suivi.interlocuteur_peut_reveiller`). Lecture seule."""
    if canal_type not in CANAUX_ECHANGE:
        return False
    ref = depot.un(con, "SELECT ref_externe, compte_id FROM canal WHERE id=?", (canal_id,)) or {}
    canal = {"canal_id": canal_id, "canal_type": canal_type, "ref_externe": ref.get("ref_externe"),
             "sujet_id": sujet_id, "compte_id": lot.get("compte_id") or ref.get("compte_id")}
    if not suivi.conversation_peut_reveiller(lot["regles_suivi"], canal):
        return False
    if canal_type != "chat_1a1":
        return True
    return suivi.interlocuteur_peut_reveiller(lot["regles_suivi"], _interlocuteur_1a1(con, lot, canal_id), canal)


def _interlocuteur_1a1(con, lot, canal_id):
    """visum#416 : la personne de l'autre côté d'un chat 1-à-1, sinon None. D'abord le membre du canal qui n'est pas
    le titulaire (`canal_membre`) ; sinon l'unique auteur `autrui` du canal. Un nom n'identifie jamais."""
    titulaire = _titulaire_id(con, lot)
    membres = depot.tous(con, "SELECT DISTINCT personne_id FROM canal_membre WHERE canal_id=? "
                              "AND parti_le IS NULL AND personne_id IS NOT NULL", (canal_id,))
    candidats = [m["personne_id"] for m in membres if m["personne_id"] != titulaire]
    if len(candidats) == 1:
        return candidats[0]
    autrui = depot.tous(con, "SELECT DISTINCT auteur_personne_id FROM message WHERE canal_id=? "
                             "AND emetteur='autrui' AND auteur_personne_id IS NOT NULL", (canal_id,))
    if len(autrui) == 1:
        return autrui[0]["auteur_personne_id"]
    return None


_CACHES_LOT = ("auteurs", "creees", "groupes", "canaux", "rattachement", "sans_rattachement",
               "reunions_mails", "reunions_agenda", "series_agenda")


def _sous_savepoint(con, lot, nom, fonction):
    """Exécute `fonction()` dans un SAVEPOINT. Rend (résultat, None) ou (None, exception) après ROLLBACK TO du
    savepoint et restauration des caches du lot (un id créé puis annulé ne doit pas survivre en mémoire)."""
    copie = {k: copy.deepcopy(lot[k]) for k in _CACHES_LOT if k in lot}
    con.execute("SAVEPOINT %s" % nom)
    try:
        r = fonction()
    except Exception as e:
        con.execute("ROLLBACK TO %s" % nom)
        con.execute("RELEASE %s" % nom)
        lot.update(copie)
        return None, e
    con.execute("RELEASE %s" % nom)
    return r, None


def curseurs_apres_erreurs(anciens, nouveaux, chats_en_erreur, mails_en_erreur, evenements_en_erreur):
    """Curseurs à écrire quand certains éléments ont échoué à l'écriture (pur) : le curseur d'un chat en erreur
    reste à sa valeur précédente (ou disparaît), un mail en erreur sort de `mails_vus`, un événement en erreur
    retrouve sa signature précédente (ou disparaît) : tous seront relus à la passe suivante."""
    sortie = copy.deepcopy(nouveaux)
    anciens = anciens or {}
    for ref in chats_en_erreur:
        if "notes" not in anciens and ref in (sortie.get("notes") or {}):
            sortie.pop("notes")             # amorçage du chat de notes incomplet : la section reste « initiale »
            continue
        for cle in ("chats", "canaux_equipe", "notes"):      # chats, canaux d'équipe et notes ont chacun leur curseur
            if isinstance(sortie.get(cle), dict):
                av = (anciens.get(cle) or {}).get(ref)
                if av is None:
                    sortie[cle].pop(ref, None)
                else:
                    sortie[cle][ref] = av
    if mails_en_erreur and isinstance(sortie.get("mails_vus"), list):
        sortie["mails_vus"] = [i for i in sortie["mails_vus"] if i not in set(mails_en_erreur)]
    for gid in evenements_en_erreur:
        if isinstance(sortie.get("agenda"), dict):
            av = (anciens.get("agenda") or {}).get(gid)
            if av is None:
                sortie["agenda"].pop(gid, None)
            else:
                sortie["agenda"][gid] = av
    return sortie


def ecrire_resultat(con, lot, resultat, now, sections_amorce):
    """Écrit canaux, messages, événements d'un résultat de connecteur. Rend (infos pour les réveils, comptes).

    Chaque message (et chaque événement) est écrit dans un SAVEPOINT : une exception sur l'un l'annule seul, est
    notée dans `lot["erreurs"]` (type d'exception + identifiant Graph, jamais le texte) et le chat / mail / événement
    concerné est mémorisé dans `lot["en_erreur"]` pour que son curseur n'avance pas. La passe continue."""
    infos = []
    compte = {"inseres": 0, "deja_connus": 0, "deplaces": 0, "amorces": 0, "de_titulaire": 0,
              "evenements": {"nouveau": 0, "modifie": 0, "inchange": 0}}
    lot.setdefault("erreurs", [])
    err = lot.setdefault("en_erreur", {"chats": set(), "mails": set(), "evenements": set()})
    # ids de cette passe : si l'ancien id d'un mail revient dans la passe, ses deux exemplaires
    # (envoi à soi-même) y sont tous les deux — jamais de déplacement d'id alors.
    lot["ids_passes"] = {m["ref_message"] for m in resultat.get("messages") or [] if m.get("ref_message")}
    canaux = {c["ref"]: c for c in resultat.get("canaux") or []}
    for ref, c in canaux.items():
        _canal(con, lot, ref, c, now)
    for m in sorted(resultat.get("messages") or [], key=lambda x: x["recu_le"]):
        if not m.get("ref_message"):
            continue

        def ecrire(m=m):
            canal_id, canal_type = _canal(con, lot, m["canal_ref"], canaux.get(m["canal_ref"]), now)
            tmp_infos, tmp_compte = [], {"inseres": 0, "deja_connus": 0, "deplaces": 0, "amorces": 0, "de_titulaire": 0}
            _enregistrer_message(con, lot, m, canal_id, canal_type, now,
                                 _section_message(canal_type) in sections_amorce, tmp_infos, tmp_compte)
            return canal_type, tmp_infos, tmp_compte

        r, e = _sous_savepoint(con, lot, "msg", ecrire)
        if e is not None:
            lot["erreurs"].append(i18n.t("msg.collecte.message_skipped", erreur=type(e).__name__, ref=m["ref_message"]))
            err["chats"].add(m["canal_ref"])            # l'un ou l'autre selon le type : sans effet sur l'autre
            err["mails"].add(m["ref_message"])
            continue
        _, tmp_infos, tmp_compte = r
        infos += tmp_infos
        for k, v in tmp_compte.items():
            compte[k] += v
    for eid in resultat.get("evenements_retires") or []:
        depot.modifier(con, "evenement", eid, {"annule": 1}, par="code")
    for ref in resultat.get("evenements_relus") or []:
        depot.poser_curseur(con, "agenda", "relu:%s" % ref, now)
    for ev in sorted(resultat.get("evenements") or [], key=lambda e: e.get("debut") or ""):
        c, e = _sous_savepoint(con, lot, "evt", lambda ev=ev: _enregistrer_evenement(
            con, lot, ev, now, "agenda" in sections_amorce, infos))
        if e is not None:
            lot["erreurs"].append(i18n.t("msg.collecte.event_skipped", erreur=type(e).__name__, ref=ev.get("ref_evenement")))
            err["evenements"].add(ev.get("ref_evenement"))
            continue
        compte["evenements"][c] += 1
    r, e = _sous_savepoint(con, lot, "reac", lambda: enregistrer_reactions(con, lot, resultat, now))
    if e is not None:       # jamais d'échec de la passe pour des réactions
        lot["erreurs"].append(i18n.t("msg.collecte.reactions_skipped", erreur=type(e).__name__))
    else:
        compte["reactions"] = r
        if r["clos"]:       # un message « pris en compte » par une réaction du titulaire ne réveille pas
            infos = [i for i in infos if i.get("id") not in set(r["clos"])]
    if resultat.get("etats_lecture"):
        _sous_savepoint(con, lot, "lu", lambda: _appliquer_etats_lecture(con, lot, resultat))
    lot["touches"] = {cid for cid, _ in lot["canaux"].values()}
    return infos, compte


# ======================================================================
# Réactions
# ======================================================================

STATUTS_REACTIONS = ("nouveau", "a_lire", "a_repondre", "propose")


def chats_pour_reactions(con, conf, now, systeme=None, compte_id=0):
    """Chats dont relire les réactions à cette passe Teams : un message d'autrui encore à traiter (ou proposé) reçu depuis
    `reactions_jours`, relu au plus toutes les `reactions_intervalle_min`, `reactions_par_passe` au plus (budget)."""
    systeme = systeme or registre.systeme()
    try:
        n = conf.getint("collecte", "reactions_par_passe")
        intervalle = conf.getint("collecte", "reactions_intervalle_min")
        jours = conf.getint("collecte", "reactions_jours")
    except (ValueError, KeyError):
        return []
    depuis = temps.vers_utc_iso(temps.analyser(now) - timedelta(days=jours))
    candidats = depot.tous(con, """SELECT c.ref_externe AS ref, MAX(m.recu_le) AS dernier FROM message m
        JOIN canal c ON c.id=m.canal_id
        WHERE c.systeme=? AND c.type IN ('chat_1a1','chat_groupe') AND m.de_titulaire=0
          AND COALESCE(m.emetteur,'autrui')='autrui' AND m.statut IN (%s) AND m.recu_le>=?
        GROUP BY c.id""" % ",".join("?" * len(STATUTS_REACTIONS)), (systeme, *STATUTS_REACTIONS, depuis))
    limites = set(lire_curseurs(con, systeme, compte_id=compte_id or 0).get("limites_signalees") or [])
    candidats = [c for c in candidats if ("m365_reactions_403:%s" % c["ref"]) not in limites]
    relus = {r["cle"]: r["valeur"] for r in depot.tous(con, "SELECT cle, valeur FROM curseur WHERE systeme='reactions'")}
    return reactions_mod.chats_a_relire(candidats, relus, now, n, intervalle)


def enregistrer_reactions(con, lot, resultat, now):
    """Écrit les réactions lues (relecture dédiée `resultat["reactions"]` et messages de chat lus par la passe) : ajouts,
    retraits ; une réaction du TITULAIRE (pas une réaction posée par l'application) clôt « pris en compte » le message
    d'autrui encore actif et les précédents de sa rafale (`noyau/reactions`). Rend des comptes et les ids clos."""
    items = []
    for bloc in resultat.get("reactions") or []:
        items += [(x["ref_message"], x["reactions"]) for x in bloc.get("messages") or []]
    for m in resultat.get("messages") or []:
        if m.get("reactions") is not None:
            items.append((m["ref_message"], m["reactions"]))
    sortie = {"ajoutees": 0, "retirees": 0, "du_titulaire": 0, "clos": []}
    refs_lues = [bloc["canal_ref"] for bloc in (resultat.get("reactions") or [])]
    refs_lues += list(resultat.get("reactions_ignorees") or [])
    for ref in refs_lues:
        # shared by every account (compte_id = 0); the target must match UNIQUE (systeme, compte_id, cle) (#35)
        con.execute("INSERT INTO curseur (systeme, compte_id, cle, valeur, maj_le) VALUES ('reactions', 0, ?, ?, ?) "
                    "ON CONFLICT(systeme, compte_id, cle) DO UPDATE SET valeur=excluded.valeur, maj_le=excluded.maj_le",
                    (ref, now, now))
    if not items:
        return sortie
    app = {r["message_id"] for r in depot.tous(
        con, "SELECT DISTINCT message_id FROM envoi WHERE type='reaction' AND simule=0 AND message_id IS NOT NULL")}
    for gid, lues in items:
        msg = depot.un(con, "SELECT id, canal_id FROM message WHERE ref_message=?", (gid,))
        if msg is None:
            continue
        connues = depot.tous(con, "SELECT id, compte_id, reaction FROM message_reaction WHERE message_id=? AND retiree_le IS NULL",
                             (msg["id"],))
        ajouts, retraits = reactions_mod.differences(connues, lues)
        for r in ajouts:
            em = reactions_mod.emetteur(r, msg["id"] in app)
            pid = _titulaire_id(con, lot) if r.get("de_titulaire") else _par_identite(con, "compte_id", r["compte_id"])
            con.execute("""INSERT INTO message_reaction (message_id, reaction, compte_id, nom, personne_id, emetteur, le, vu_le)
                VALUES (?,?,?,?,?,?,?,?) ON CONFLICT (message_id, compte_id, reaction) DO UPDATE SET retiree_le=NULL,
                vu_le=excluded.vu_le, emetteur=excluded.emetteur""",
                        (msg["id"], r["reaction"], r["compte_id"], r.get("nom"), pid, em, r.get("le"), now))
            sortie["ajoutees"] += 1
            if em != "titulaire":
                continue
            sortie["du_titulaire"] += 1
            discussion = depot.tous(con, "SELECT id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id FROM message "
                                         "WHERE canal_id=? ORDER BY recu_le DESC, id DESC LIMIT 200", (msg["canal_id"],))
            for i in reactions_mod.messages_pris_en_compte(discussion, msg["id"]):
                depot.ajouter_etat(con, "message_statut", "message_id", i, "clos", par="code", le=now,
                                   raison=i18n.t("msg.collecte.acknowledged_by_reaction", reaction=r["reaction"],
                                                 message=msg["id"]))
                sortie["clos"].append(i)
        for i in retraits:
            con.execute("UPDATE message_reaction SET retiree_le=? WHERE id=?", (now, i))
            sortie["retirees"] += 1
    return sortie


# ======================================================================
# Curseurs, passes, état de santé
# ======================================================================

def choisir_ligne_curseurs(lignes, compte_id=0):
    """La ligne `etat` à lire parmi celles d'un système (pur) : celle du compte, sinon la ligne héritée
    (`compte_id` = 0, d'avant le multi-comptes), sinon None. Jamais la ligne d'un autre compte (visum#1)."""
    par_compte = {int(l["compte_id"] or 0): l for l in lignes}
    return par_compte.get(int(compte_id or 0)) or par_compte.get(0)


def valeur_curseurs(ligne):
    """Les curseurs (dict) d'une ligne `etat`, {} si absente ou illisible (pur)."""
    if ligne and ligne["valeur"]:
        try:
            return json.loads(ligne["valeur"])
        except ValueError:
            return {}
    return {}


def ligne_curseurs(con, systeme, compte_id=0):
    """La ligne `etat` (compte_id, valeur, maj_le) du compte, avec repli sur la ligne héritée : `choisir_ligne_curseurs`."""
    return choisir_ligne_curseurs(depot.tous(
        con, "SELECT compte_id, valeur, maj_le FROM curseur WHERE systeme=? AND cle='etat'", (systeme,)), compte_id)


def lire_curseurs(con, systeme, compte_id=0):
    return valeur_curseurs(ligne_curseurs(con, systeme, compte_id))


def compte_actif(con, conf, systeme):
    """Id (`compte.id`) du premier compte actif de `systeme`, dans l'ordre de la configuration, déjà connu en base ;
    0 sinon (on lit alors la ligne héritée). Lecture seule : ne synchronise pas `compte`, pour les commandes d'état."""
    esps, cpts = esp_pur.lire_config(conf)
    for c in esp_pur.filtrer_comptes(cpts, {e["slug"]: e for e in esps}, seulement_actifs=True):
        if c["provider"] == systeme:
            ligne = depot.un(con, "SELECT id FROM compte WHERE slug=?", (c["slug"],))
            if ligne:
                return ligne["id"]
    return 0


def compte_lu(con, conf, systeme):
    """(compte_id, espace_id) de ce qu'une commande lit ou écrit avec le connecteur par défaut `systeme`, hors d'une passe :
    son premier compte actif ; (None, None) s'il n'est pas en base."""
    ligne = depot.un(con, "SELECT id, espace_id FROM compte WHERE id=?", (compte_actif(con, conf, systeme),))
    return (ligne["id"], ligne["espace_id"]) if ligne else (None, None)


def ecrire_curseurs(con, systeme, curseurs, now, compte_id=0):
    cid = int(compte_id or 0)
    con.execute("INSERT INTO curseur (systeme, compte_id, cle, valeur, maj_le) VALUES (?, ?, 'etat', ?, ?) "
                "ON CONFLICT(systeme, compte_id, cle) DO UPDATE SET valeur=excluded.valeur, maj_le=excluded.maj_le",
                (systeme, cid, json.dumps(curseurs, ensure_ascii=False), now))


def message_entrant_actif(con):
    """Le réveil `message_entrant` est-il actif ? Phase d'adoption ET réglage `reveil_message_entrant` à 1 (lot N12)."""
    return (depot.reglage(con, "phase", "adoption") == "adoption"
            and depot.reglage(con, "reveil_message_entrant", "1") == "1")


def _nouveau_lot(con, systeme, now, passe_id, compte_id=None, espace_id=None):
    return {"systeme": systeme, "compte_id": compte_id, "espace_id": espace_id,
            "now": now, "passe_id": passe_id, "auteurs": {}, "creees": set(), "groupes": {},
            "canaux": {}, "rattachement": {}, "sans_rattachement": {}, "touches": set(),
            "regles_suivi": _regles_suivi(con),
            "matrice": depot.tous(con, "SELECT * FROM v_matrice")}


def _regles_suivi(con):
    from . import services_suivi
    return services_suivi.regles_actives(con)


def _connus(con, lot):
    """Les personnes connues (définition de visum#24), lues une fois par lot, au premier message qui en a besoin."""
    if "connus" not in lot:
        from . import services_triage
        lot["connus"] = services_triage.personnes_connues(con)
    return lot["connus"]


def niveau_message(con, lot, carac, defaut):
    """Niveau de suivi d'un message à la collecte (visum#26) : la règle qui s'applique, sinon `defaut` (les
    valeurs par défaut du code, `suivi.niveau_defaut`). -> {niveau, regle}"""
    return suivi.resoudre(lot.get("regles_suivi") or (), carac, defaut)


def adresses_titulaire(connecteur):
    """Adresses du compte du titulaire (`connecteur.moi()["adresses"]`), en minuscules ; vide si inconnues."""
    try:
        return {a.lower() for a in (connecteur.moi() or {}).get("adresses") or []}
    except Exception:
        return set()


def telephones_titulaire(connecteur):
    """Numéros E.164 du compte du titulaire (`connecteur.moi()["telephone"]`/`["telephones"]`) ; vide si inconnus."""
    try:
        info = connecteur.moi() or {}
    except Exception:
        return set()
    bruts = list(info.get("telephones") or [])
    if info.get("telephone"):
        bruts.append(info["telephone"])
    return {t for t in (telephone_mod.essayer(x) for x in bruts) if t}


def nom_titulaire(connecteur):
    """Nom affiché du compte (`connecteur.moi()["nom"]`), sans espaces superflus ; None si inconnu."""
    try:
        nom = ((connecteur.moi() or {}).get("nom") or "").strip()
    except Exception:
        return None
    return nom or None


def _filtre_famille(famille):
    return "COALESCE(detail,'')='ombre'" if famille == "ombre" else "COALESCE(detail,'')<>'ombre'"


def _jour(iso):
    return temps.jour_local(iso)


def _etat_sante(con, connecteur, now, famille, statuts_passes, genre="complete"):
    f = _filtre_famille(famille)
    droits = None
    try:
        droits = connecteur.droits() if hasattr(connecteur, "droits") else None
    except Exception:
        droits = None
    dernier_signe = depot.un(con, "SELECT notify_ok FROM reveil WHERE %s AND notify_ok IS NOT NULL ORDER BY id DESC LIMIT 1" % f)
    # an alert for a repeated warning does not use up the daily alert of a real failure (visum#127)
    alerte = depot.un(con, "SELECT le FROM reveil WHERE motif='sante' AND %s AND NOT EXISTS (SELECT 1 FROM historique h "
                           "WHERE h.table_nom='reveil' AND h.ligne_id=reveil.id AND h.champ='avertissement') "
                           "ORDER BY id DESC LIMIT 1" % f)
    return {"collecte_echecs_consecutifs": echecs_sante(genre, statuts_passes),
            "jeton_valide": (droits.get("valide") if isinstance(droits, dict) else True) is not False,
            "signe_refuse": bool(dernier_signe and dernier_signe["notify_ok"] == 0),
            "derniere_alerte_sante": alerte["le"] if alerte else None,
            "chats_illisibles": chats_illisibles_persistants(statuts_passes)}


def _avertissements_a_alerter(con, famille, etiquette, passe_id, statuts):
    """[{"cle", "texte", "n"}]: the repeated warnings of this kind of pass not alerted yet in their current streak."""
    sortie = []
    for cle, texte in avertissements_repetes(statuts).items():
        marque = "%s : %s" % (etiquette, cle)
        deja = depot.un(con, "SELECT le FROM historique WHERE table_nom='reveil' AND champ='avertissement' AND avant=? "
                             "AND apres=? ORDER BY id DESC LIMIT 1", (famille, marque))
        if deja and not serie_interrompue(cle, [r["erreurs"] for r in depot.tous(
                con, "SELECT DISTINCT erreurs FROM passe WHERE connecteur=? AND mode<>'a_sec' AND fin>? "
                     "AND compte_id IS (SELECT compte_id FROM passe WHERE id=?)", (etiquette, deja["le"], passe_id))]):
            continue
        sortie.append({"cle": marque, "texte": texte, "n": SEUIL_AVERTISSEMENT})
    return sortie


def en_attente_point(paires, signales):
    """Pending count of a checkpoint wake-up (pur, visum#24): messages of the shared triage list that still wait for
    someone (`to_handle`, `to_confirm`, `to_read`) and that no successful wake-up has already signalled."""
    return sum(1 for m, e in paires if e["state"] in triage_mod.EN_ATTENTE and m["id"] not in signales)


def _horaires_comptes(con):
    """{compte_id: schedule} of every account (visum#30: account > space > defaults)."""
    return {r["id"]: points.resoudre(r["slug"], r["espace"]) for r in depot.tous(
        con, "SELECT c.id, c.slug, e.slug AS espace FROM compte c LEFT JOIN espace e ON e.id=c.espace_id")}


def du_point(paires, point, now, horaires_comptes, defaut=None):
    """The pairs whose account's schedule has this checkpoint today (pur, visum#30): a message is shown at the
    checkpoints of its own scope. A message with no known account follows the default schedule."""
    defaut = defaut or points.resoudre()
    jour = temps.vers_local(now).weekday()

    def sonne(h):
        return jour in h["days"] and point in {points.etiquette(hm) for hm in h["times"]}
    sortie = []
    for m, e in paires:
        cid = m.get("compte_id") or m.get("canal_compte_id")
        if sonne(horaires_comptes.get(cid) or defaut):
            sortie.append((m, e))
    return sortie


def horaire_passe(con, ctx, compte_id):
    """(schedule, window) of a pass: its account's checkpoint schedule, and its space's collection window
    (`heure_debut`, `heure_fin`, `jours_ouvres_seulement`, else `[collecte]`)."""
    debut, fin, jo = esp_pur.fenetre(ctx.conf)
    if not compte_id:
        return points.resoudre(), (debut, fin, jo)
    r = depot.un(con, "SELECT c.slug, e.slug AS espace FROM compte c LEFT JOIN espace e ON e.id=c.espace_id "
                      "WHERE c.id=?", (compte_id,))
    if not r:
        return points.resoudre(), (debut, fin, jo)
    try:
        cfg = {e["slug"]: e for e in esp_pur.lire_config(ctx.conf)[0]}.get(r["espace"]) or {}
    except ValueError:
        cfg = {}
    debut = debut if cfg.get("heure_debut") is None else cfg["heure_debut"]
    fin = fin if cfg.get("heure_fin") is None else cfg["heure_fin"]
    jo = jo if cfg.get("jours_ouvres_seulement") is None else cfg["jours_ouvres_seulement"]
    return points.resoudre(r["slug"], r["espace"]), (debut, fin, jo)


def canaux_ouverts(con, ctx, now, canal_ids, compte_id=None):
    """The conversations, among `canal_ids`, whose space is open now (visum#143). A conversation without an account
    follows the account of the pass."""
    sortie, ouverts = set(), {}
    for cid in canal_ids:
        r = depot.un(con, "SELECT compte_id FROM canal WHERE id=?", (cid,))
        compte = (r and r["compte_id"]) or compte_id
        if compte not in ouverts:
            debut, fin, ouvres = horaire_passe(con, ctx, compte)[1]
            ouverts[compte] = temps.en_creneau(temps.analyser(now), debut, fin, jours_ouvres_seulement=ouvres)
        if ouverts[compte]:
            sortie.add(cid)
    return sortie


def _reveil_abouti(famille):
    """SQL condition on `reveil r`: the agent did get it (signal delivered, or acknowledged). A failed wake-up signalled
    nothing: its messages stay in the checkpoint (visum#127). A shadow wake-up is never signalled, so it counts as is."""
    abouti = "(r.notify_ok=1 OR r.pris_en_compte_le IS NOT NULL)"
    return "(%s OR COALESCE(r.detail,'')='ombre')" % abouti if famille == "ombre" else abouti


def _en_attente(con, now, famille, point, phase, paires=None, horaire=None):
    f = _filtre_famille(famille)
    from . import services_triage       # visum#24 : le même compte que to-handle, welcome et le point
    signales = {r["message_id"] for r in depot.tous(
        con, "SELECT DISTINCT rm.message_id FROM reveil_message rm JOIN reveil r ON r.id=rm.reveil_id "
             "WHERE r.motif<>'point' AND %s" % _reveil_abouti(famille))}
    non_urgents = en_attente_point(services_triage.liste(con) if paires is None else paires, signales)
    messages = depot.tous(con, """
        SELECT m.id, m.statut, m.echeance_relance, COALESCE(d.ne_jamais_relancer,0) AS ne_jamais_relancer
        FROM message m LEFT JOIN dossier d ON d.id=m.dossier_id
        WHERE m.echeance_relance IS NOT NULL AND m.statut NOT IN ('clos','ignore','envoye')""")
    relances = len(regles.relances_dues(messages, now))
    from . import services_suite
    suites = len(services_suite.a_faire(con, now))
    proposes = depot.un(con, "SELECT COUNT(*) AS n FROM mandat WHERE etat='propose'")["n"]
    from .noyau import dossiers as dossiers_mod     # visum#28 : un dossier qui attend le titulaire, échéance passée
    dossiers_dus = len(dossiers_mod.dus(depot.tous(
        con, "SELECT id, etat, echeance FROM dossier WHERE etat='attente_titulaire' AND echeance IS NOT NULL"), now))
    cr = regles.phase_compte_rendu(phase, None)
    comptes = 0
    if cr["quotidien"] or (cr["hebdo"] and points.est_hebdo("weekly_report", point, now, horaire)):
        comptes = len(depot.envois_auto_non_rapportes(con))
    return {"non_urgents": non_urgents, "relances_dues": relances, "suites": suites, "dossiers_dus": dossiers_dus,
            "mandats_proposes": proposes, "comptes_rendus": comptes}


def _points_emis(con, now, famille):
    return [r["apres"] for r in depot.tous(
        con, "SELECT apres, le FROM historique WHERE table_nom='reveil' AND champ='point' AND avant=?", (famille,))
        if _jour(r["le"]) == _jour(now)]


def _points_examines(con, now, famille):
    """The checkpoints of today a pass has already considered, emitted or not (visum#127)."""
    depuis = temps.vers_utc_iso(temps.analyser(now) - timedelta(days=1))
    return [r["apres"] for r in depot.tous(
        con, "SELECT apres, le FROM historique WHERE table_nom='passe' AND champ='point' AND avant=? AND le>=?",
        (famille, depuis)) if _jour(r["le"]) == _jour(now)]


def _reveil_ouvert(con, now, famille):
    limite = temps.vers_utc_iso(temps.analyser(now).replace(microsecond=0) - _minutes(OUVERT_MAX_MIN))
    r = depot.un(con, "SELECT * FROM reveil WHERE pris_en_compte_le IS NULL AND %s AND le>=? ORDER BY id DESC LIMIT 1"
                 % _filtre_famille(famille), (limite,))
    if r:
        r["motifs"] = [r["motif"]]
    return r


def _reveil_titulaire_ouvert(con, now, famille):
    """Réveil de motif `titulaire` encore ouvert (non pris en compte, moins d'une heure), ou None."""
    limite = temps.vers_utc_iso(temps.analyser(now).replace(microsecond=0) - _minutes(OUVERT_MAX_MIN))
    r = depot.un(con, "SELECT * FROM reveil WHERE motif='titulaire' AND pris_en_compte_le IS NULL AND %s AND le>=? "
                      "ORDER BY id DESC LIMIT 1" % _filtre_famille(famille), (limite,))
    if r:
        r["motifs"] = [r["motif"]]
    return r


def _minutes(n):
    return timedelta(minutes=n)


def _historique_signe(con, rid):
    """(dernier signe iso | None, échecs consécutifs en tête)."""
    rows = depot.tous(con, "SELECT le, apres FROM historique WHERE table_nom='reveil' AND ligne_id=? AND champ='signe' "
                           "ORDER BY id DESC", (rid,))
    if not rows:
        return None, 0
    n = 0
    for r in rows:
        if r["apres"] == "0":
            n += 1
        else:
            break
    return rows[0]["le"], n


def _messages_reportes(con):
    """Messages d'une passe précédente dont le réveil attend le calme de leur discussion (lot N18) : les infos de collecte
    figées en JSON à leur report, plus `reporte_le`. Seuls les messages encore actifs (jamais traités entre-temps), et
    les messages du titulaire (clos à la collecte, visum#416) : le report de leur échange doit survivre à la passe."""
    sortie = []
    for r in depot.tous(con, "SELECT id, reveil_reporte_le, reveil_reporte_info FROM message "
                             "WHERE reveil_reporte_info IS NOT NULL "
                             "AND (statut IN ('nouveau','a_lire','a_repondre') OR de_titulaire=1) "
                             "ORDER BY recu_le, id"):
        info = json.loads(r["reveil_reporte_info"])
        info.update({"id": r["id"], "reporte_le": r["reveil_reporte_le"]})
        sortie.append(info)
    return sortie


def messages_vus(con, ids, avant=None):
    """Those of `ids` already in an acknowledged wake-up (visum#175); `avant`: only wake-ups before this one."""
    ids = list(ids)
    return {r["message_id"] for r in depot.tous(con, """SELECT DISTINCT rm.message_id FROM reveil_message rm
        JOIN reveil r ON r.id=rm.reveil_id WHERE r.pris_en_compte_le IS NOT NULL AND (? IS NULL OR r.id<?)
        AND rm.message_id IN (%s)""" % ",".join("?" * len(ids)), [avant, avant] + ids)} if ids else set()


def _rafales(con, infos):
    """{canal_id: [{"id","recu_le","vu"}]} : la rafale (messages d'autrui actifs depuis la dernière réponse du titulaire ou de
    l'agent) des discussions qui ont un candidat de réveil. Le chat de notes n'en a pas (réveil immédiat). `vu` : déjà dans
    un réveil pris en compte (visum#175)."""
    sortie = {}
    for cid in {i["canal_id"] for i in infos if not i.get("notes_titulaire")}:
        lignes = depot.tous(con, "SELECT id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id FROM message "
                                 "WHERE canal_id=? ORDER BY recu_le DESC, id DESC LIMIT 200", (cid,))
        ids = regles.rafale(lignes)
        par_id = {l["id"]: l for l in lignes}
        vus = messages_vus(con, ids)
        sortie[cid] = [{"id": i, "recu_le": par_id[i]["recu_le"], "vu": i in vus} for i in ids]
    return sortie


def _rythmes(con, now, famille, infos, compte_id=None):
    """{canal_id: {"minutes","dernier_reveil"}}: the wake-up pace of the groups that have a wake-up candidate
    (visum#174), and the last wake-up that reached the agent for this conversation. Read at every pass."""
    from . import services_rythme
    rythmes = services_rythme.par_canal(con, now, {i["canal_id"] for i in infos if i.get("canal_type") in suivi.CANAUX_GROUPE},
                                        compte_id)
    return {cid: {"minutes": r["minutes"], "dernier_reveil": depot.un(con, """SELECT MAX(r.le) AS le FROM reveil r
        JOIN reveil_message rm ON rm.reveil_id=r.id JOIN message m ON m.id=rm.message_id
        WHERE m.canal_id=? AND %s AND %s""" % (_filtre_famille(famille), _reveil_abouti(famille)), (cid,))["le"]}
        for cid, r in rythmes.items()}


def _noter_reportes(con, reportes):
    """Écrit le report des messages reportés cette passe (leur premier report seulement : jamais renouvelé). Rend un
    résumé sans texte : [{"canal_id","messages","reporte_le","dernier_recu_le"}]."""
    for r in reportes:
        for m in r["messages"]:
            if m.get("reporte_le"):
                continue
            info = {k: m.get(k) for k in ("canal_id", "canal_type", "urgence", "recu_le", "de_titulaire", "nature",
                                          "message_entrant", "mentionne_titulaire", "couvert_par_mandat_auto", "sujets_a_qualifier",
                                          "sujet_a_cadrer", "deja_repondu")}
            con.execute("UPDATE message SET reveil_reporte_le=?, reveil_reporte_info=? WHERE id=?",
                        (r["reporte_le"], json.dumps(info), m["id"]))
    return [{"canal_id": r["canal_id"], "messages": len(r["message_ids"]), "reporte_le": r["reporte_le"],
             "dernier_recu_le": r["dernier_recu_le"]} for r in reportes]


def _liberer_reportes(con, message_ids):
    """Les messages liés à un réveil n'attendent plus (le report reste tracé dans `reveil_reporte_le`)."""
    for i in set(message_ids):
        con.execute("UPDATE message SET reveil_reporte_info=NULL WHERE id=? AND reveil_reporte_info IS NOT NULL", (i,))


# ======================================================================
# Réveils
# ======================================================================

def _emettre_plan(con, plan, ouvert, now, famille, point, signer, titulaire_ouvert=None, ids_lecture=()):
    """Crée ou fusionne les réveils du plan. Rend (lignes de rapport, [(reveil_id, motif) à signer]).

    Le motif `titulaire` ne fusionne que dans un réveil `titulaire` ouvert (`titulaire_ouvert`), jamais dans un réveil d'un autre
    motif : sans réveil `titulaire` ouvert, il en crée un nouveau (même si un autre réveil est ouvert). Les autres motifs
    fusionnent dans le réveil ouvert (`ouvert`), sinon dans le premier réveil créé par ce plan."""
    rapport, a_signer = [], []
    plan = sorted(plan, key=lambda i: PRIORITE_MOTIFS.index(i["motif"]))
    cible = ouvert["id"] if ouvert else None
    nouveau, motif_row = None, None         # premier réveil créé par ce plan (pour les motifs autres que titulaire)
    creations = []                          # (reveil_id, motif) créés par ce plan
    fusion_titulaire = None
    for item in plan:
        if item["motif"] == "titulaire":
            if titulaire_ouvert:
                rid, fusionne, fusion_titulaire = titulaire_ouvert["id"], True, titulaire_ouvert["id"]
            else:
                rid = depot.inserer(con, "reveil", {"le": now, "agent": "assistant", "motif": "titulaire",
                                                    "detail": "ombre" if famille == "ombre" else item["detail"]})
                creations.append((rid, "titulaire"))
                fusionne = False
                if cible is None:
                    nouveau, cible, motif_row = rid, rid, "titulaire"
        elif cible is None:
            rid = depot.inserer(con, "reveil", {"le": now, "agent": "assistant", "motif": item["motif"],
                                                "detail": "ombre" if famille == "ombre" else item["detail"]})
            nouveau = cible = rid
            motif_row = item["motif"]
            creations.append((rid, item["motif"]))
            fusionne = False
        else:
            rid = cible
            fusionne = nouveau is None
            if nouveau is not None and famille != "ombre":
                lignes = depot.un(con, "SELECT detail FROM reveil WHERE id=?", (rid,))
                depot.modifier(con, "reveil", rid, {"detail": "%s ; %s" % (lignes["detail"], item["detail"])}, par="code")
        for mid in item["message_ids"]:
            con.execute("INSERT OR IGNORE INTO reveil_message (reveil_id, message_id) VALUES (?,?)", (rid, mid))
        if item["motif"] == "point":
            depot.inserer(con, "historique", {"table_nom": "reveil", "ligne_id": rid, "champ": "point", "avant": famille,
                                              "apres": point, "par": "code", "le": now})
            if ids_lecture:     # visum#29 : les `to_read` que ce point montre, hors `reveil_message` (ce qui a réveillé)
                depot.inserer(con, "historique", {"table_nom": "reveil", "ligne_id": rid, "champ": lecture_mod.CHAMP_LECTURE,
                                                  "avant": famille, "apres": lecture_mod.valeur_lecture(ids_lecture),
                                                  "par": "code", "le": now})
        rapport.append({"reveil_id": rid, "motif": item["motif"], "detail": item["detail"],
                        "messages": len(item["message_ids"]), "fusionne_dans_ouvert": fusionne})
    if not signer:
        for r in rapport:
            r["signe"] = i18n.t("msg.collecte.sign_no_shadow" if famille == "ombre" else "msg.collecte.sign_no_dry_run")
        return rapport, []
    statuts = {}
    for rid, motif in creations:
        a_signer.append((rid, motif))
        statuts[rid] = i18n.t("msg.collecte.sign_yes")
    vus = {rid for rid, _ in creations}
    if fusion_titulaire is not None:        # re-signe d'un réveil `titulaire` ouvert : au bout de 2 min seulement
        dernier, echecs = _historique_signe(con, fusion_titulaire)
        if doit_signer(dernier, now, echecs, delai_resigne_min("titulaire")):
            a_signer.append((fusion_titulaire, "titulaire"))
            statuts[fusion_titulaire] = i18n.t("msg.collecte.sign_yes_resign")
        else:
            statuts[fusion_titulaire] = i18n.t("msg.collecte.sign_no_recent", minutes=FUSION_RESIGNE_TITULAIRE_MIN)
        vus.add(fusion_titulaire)
    autres = [i for i in plan if i["motif"] != "titulaire"]
    if ouvert and autres and ouvert["id"] not in vus:
        dernier, echecs = _historique_signe(con, ouvert["id"])
        delai = delai_resigne_min(ouvert["motif"])
        if doit_signer(dernier, now, echecs, delai):
            a_signer.append((ouvert["id"], motif_principal([i["motif"] for i in autres])))
            statuts[ouvert["id"]] = i18n.t("msg.collecte.sign_yes_resign")
        else:
            statuts[ouvert["id"]] = i18n.t("msg.collecte.sign_no_recent", minutes=delai)
        vus.add(ouvert["id"])
    for r in rapport:
        r["signe"] = statuts.get(r["reveil_id"], "-")
    return rapport, a_signer


def _resigner(con, ctx, now, famille, deja, en_creneau, point_ouvert, compte_id=None):
    """The unacknowledged wake-ups to signal again (`reveils_a_resigner`), besides those this pass already handles
    (`deja`: ids). Returns (report lines, [(reveil_id, motif)]). Nothing is created."""
    depuis = temps.vers_utc_iso(temps.analyser(now) - timedelta(days=RESIGNE_JOURS))
    lignes = [r for r in depot.tous(con, """SELECT r.id, r.motif, r.le, r.notify_ok,
        (SELECT COUNT(*) FROM historique h WHERE h.table_nom='reveil' AND h.ligne_id=r.id AND h.champ='signe'
           AND h.apres='1') AS reussites
        FROM reveil r WHERE r.pris_en_compte_le IS NULL AND r.suite IS NULL AND r.le>=? AND %s ORDER BY r.id"""
        % _filtre_famille(famille), (depuis,)) if r["id"] not in deja and r["motif"] in PRIORITE_MOTIFS]
    if not lignes:
        return [], []
    actuels = {depot.un(con, "SELECT MAX(ligne_id) AS n FROM historique WHERE table_nom='reveil' AND champ='point' "
                             "AND avant=?", (famille,))["n"],
               depot.un(con, "SELECT MAX(id) AS n FROM reveil WHERE motif='sante' AND %s" % _filtre_famille(famille))["n"]}
    liens = depot.tous(con, """SELECT rm.reveil_id, rm.message_id, m.urgence, m.canal_id FROM reveil_message rm JOIN message m ON m.id=rm.message_id
        WHERE rm.reveil_id IN (%s) AND m.statut='nouveau' AND NOT EXISTS (SELECT 1 FROM reveil_message x
        WHERE x.message_id=rm.message_id AND x.reveil_id>rm.reveil_id)""" % ",".join("?" * len(lignes)),
                       tuple(r["id"] for r in lignes))
    faits = repondus(con, [l["message_id"] for l in liens])     # visum#132 : déjà répondu = plus de rappel
    urgents = [l for l in liens if l["urgence"] == "immediate" and l["message_id"] not in faits]
    ouverts = canaux_ouverts(con, ctx, now, {l["canal_id"] for l in urgents}, compte_id)     # visum#143
    for r in lignes:
        r["urgent_ouvert"] = any(l["reveil_id"] == r["id"] and l["canal_id"] in ouverts for l in urgents)
        r["nouveaux"] = sum(1 for l in liens if l["reveil_id"] == r["id"] and l["message_id"] not in faits)
        r["actuel"] = r["id"] in actuels
        r["dernier_signe"], r["echecs"] = _historique_signe(con, r["id"])
    dus = reveils_a_resigner(lignes, now, en_creneau, point_ouvert=point_ouvert)
    return ([{"reveil_id": r["id"], "motif": r["motif"], "detail": i18n.t("msg.collecte.sign_retry_detail"),
              "messages": 0, "fusionne_dans_ouvert": True, "signe": i18n.t("msg.collecte.sign_yes_retry")} for r in dus],
            [(r["id"], r["motif"]) for r in dus])


def _signer(con, ctx, notifieur, a_signer, horloge):
    """Après validation de la transaction : un signe par réveil, résultat noté. Jamais de relance immédiate :
    `_resigner` reprend à une passe suivante."""
    resultats = []
    for rid, motif in a_signer:
        try:
            ok, sortie = notifieur.wake(ctx.conf, regles.ligne_signe(rid, motif))
        except Exception as e:      # un échec de signe est un état, pas une exception
            ok, sortie = False, "%s: %s" % (type(e).__name__, e)
        now = horloge()
        with depot.transaction(con):
            depot.modifier(con, "reveil", rid, {"notify_ok": 1 if ok else 0, "notify_detail": (sortie or "")[:300]},
                           par="code")
            depot.inserer(con, "historique", {"table_nom": "reveil", "ligne_id": rid, "champ": "signe", "avant": None,
                                              "apres": "1" if ok else "0", "par": "code", "le": now})
        resultats.append({"reveil_id": rid, "ok": bool(ok)})
    return resultats


# ======================================================================
# Chats chauds (mode conversation)
# ======================================================================

def mettre_a_jour_chauds(con, lot, canal_ids, now):
    """Pose ou lève `canal.chaud_jusqu_a` des chats touchés. Rend le nombre de chats chauds."""
    for cid in canal_ids:
        c = depot.un(con, "SELECT id, type, chaud_jusqu_a FROM canal WHERE id=?", (cid,))
        if not c or c["type"] not in TYPES_CHAT:
            continue
        derniers = depot.tous(con, "SELECT recu_le, de_titulaire, auteur_personne_id FROM message WHERE canal_id=? "
                                   "ORDER BY recu_le DESC LIMIT 20", (cid,))
        autrui = next((m["auteur_personne_id"] for m in derniers if not m["de_titulaire"]), None)
        couvert = couvert_par_mandat_auto(con, lot, cid, c["type"], autrui)
        res = regles.mode_conversation({"type": c["type"], "couvert_par_mandat_auto": couvert}, derniers, now)
        nouveau = res["jusqu_a"] if res["chaud"] else None
        if nouveau != c["chaud_jusqu_a"]:
            con.execute("UPDATE canal SET chaud_jusqu_a=? WHERE id=?", (nouveau, cid))
    return depot.un(con, "SELECT COUNT(*) AS n FROM canal WHERE chaud_jusqu_a>?", (now,))["n"]


def canaux_notes(con, conf, systeme=None, compte_id=0):
    """Références des chats de notes à relire en permanence : configurés, déjà connus en base (type `notes`) et dont
    la section a été amorcée dans les curseurs du compte (sinon la relecture prendrait des messages anciens pour du
    neuf)."""
    systeme = systeme or registre.systeme()
    refs = refs_notes_configurees(conf.get("collecte", "chats_notes"))
    if not refs or "notes" not in lire_curseurs(con, systeme, compte_id=compte_id):
        return []
    connus = {r["ref_externe"] for r in depot.tous(
        con, "SELECT ref_externe FROM canal WHERE systeme=? AND type='notes'", (systeme,))}
    return [r for r in refs if r in connus]


def canaux_chauds(con, now):
    return depot.tous(con, "SELECT * FROM canal WHERE chaud_jusqu_a IS NOT NULL AND chaud_jusqu_a>?", (now,))


def canaux_reactifs(con, now):
    """Lignes de `canal` en mode réactif, fenêtre ouverte. La collecte ne lit que cette colonne : `canal reactif`
    (CLI) est le seul à la poser, à la prolonger ou à la retirer."""
    return depot.tous(con, "SELECT id, systeme, compte_id, type, titre, ref_externe, reactif_jusqu_a FROM canal "
                           "WHERE reactif_jusqu_a IS NOT NULL AND reactif_jusqu_a>?", (now,))


def canaux_du_compte(canaux, systeme, compte_id=None):
    """(pur) Les canaux que lit un compte : ceux de son système, sauf ceux d'un autre compte (visum#135)."""
    return [c for c in canaux if c.get("systeme") == systeme
            and (not compte_id or c.get("compte_id") in (None, compte_id))]


def chats_a_relire(con, maintenant, systeme, compte_id=None):
    """Références des chats du compte relus comme des chats chauds, sans doublon : chauds (mode conversation) et en mode
    réactif. La passe les relit même si leur aperçu n'a pas bougé ; la boucle de conversation les relit à chaque tour."""
    canaux = canaux_du_compte(canaux_chauds(con, maintenant) + canaux_reactifs(con, maintenant), systeme, compte_id)
    return list(dict.fromkeys(chats_chauds(canaux, maintenant) + chats_reactifs(canaux, maintenant)))


# ======================================================================
# Une passe
# ======================================================================

def _transaction_lot(con, ctx, connecteur, resultat, erreur, mode, a_sec, passe_id, now, famille, avertissements,
                     amorcage, sections_amorce, plan_actif=True, debut=None, genre="complete",
                     compte_id=None, espace_id=None):
    """Toute l'écriture d'un lot, en UNE transaction. Rend un rapport partiel + les signes à faire.
    `genre` : voir `genre_passe` ; il borne les sections de curseurs écrites et l'étiquette de la passe."""
    systeme = getattr(connecteur, "NOM", None) or registre.systeme()
    etiquette = etiquette_passe(systeme, genre)
    con.execute("BEGIN IMMEDIATE")
    try:
        if passe_id is None:
            passe_id = depot.inserer(con, "passe", {"debut": debut or now, "connecteur": etiquette,
                                                    "compte_id": compte_id,
                                                    "mode": "a_sec" if a_sec else mode})
        depot.expirer_mandats_echus(con, now)   # l'expiration par le temps s'écrit ici (et à l'envoi), jamais à la lecture
        lot = _nouveau_lot(con, systeme, now, passe_id, compte_id=compte_id, espace_id=espace_id)
        lot["adresses_titulaire"] = adresses_titulaire(connecteur) if resultat is not None else set()
        lot["telephones_titulaire"] = telephones_titulaire(connecteur) if resultat is not None else set()
        if lot["adresses_titulaire"]:
            existantes = {a for a in (depot.reglage(con, "adresses_titulaire", "") or "").split(",") if a}
            union = sorted(existantes | lot["adresses_titulaire"])
            if ",".join(union) != depot.reglage(con, "adresses_titulaire"):
                # lot N10 : l'agenda reconnaît le titulaire parmi les participants (union multi-comptes)
                depot.poser_reglage(con, "adresses_titulaire", ",".join(union), par="code")
        nom = nom_titulaire(connecteur) if resultat is not None else None
        if nom and depot.reglage(con, "titulaire_nom") != nom:
            # le nom du titulaire vient de son compte, jamais d'une constante (accueil)
            depot.poser_reglage(con, "titulaire_nom", nom, par="code")
        lot["message_entrant_actif"] = message_entrant_actif(con)
        infos, compte = [], {"inseres": 0, "deja_connus": 0, "deplaces": 0, "amorces": 0, "de_titulaire": 0,
                             "evenements": {"nouveau": 0, "modifie": 0, "inchange": 0}}
        if resultat is not None:
            infos, compte = ecrire_resultat(con, lot, resultat, now, sections_amorce)
            faits = repondus(con, [i["id"] for i in infos])     # visum#416 : déjà répondu = marqué, plus écarté
            marquer_repondus(infos, faits)
            if resultat.get("curseurs") is not None:
                en_erreur = lot.get("en_erreur") or {"chats": (), "mails": (), "evenements": ()}
                actuels = lire_curseurs(con, systeme, compte_id=compte_id or 0)
                ecrire_curseurs(con, systeme, curseurs_apres_erreurs(
                    actuels, fusion_curseurs(actuels, resultat["curseurs"], SECTIONS_CURSEURS[genre]),
                    en_erreur["chats"], en_erreur["mails"], en_erreur["evenements"]), now, compte_id=compte_id or 0)
            avertissements = list(avertissements or []) + lot.get("erreurs", [])
        corriger_emetteurs_envoyes(con)     # course : id d'envoi écrit après la collecte du message
        nouveaux_reels = compter_nouveaux(infos)     # visum#416 (revue) : ni candidats d'échange, ni déjà répondus
        texte_erreur = None
        if erreur:
            texte_erreur = "ECHEC : " + erreur[:400]
        elif avertissements:
            texte_erreur = texte_avertissements(avertissements)
        con.execute("UPDATE passe SET fin=?, nouveaux=nouveaux+?, "
                    "erreurs=CASE WHEN ? IS NULL THEN erreurs WHEN erreurs IS NULL THEN ? ELSE erreurs || ' // ' || ? END "
                    "WHERE id=?", (now, nouveaux_reels, texte_erreur, texte_erreur, texte_erreur, passe_id))
        chauds = mettre_a_jour_chauds(con, lot, lot["touches"], now)
        reveils, a_signer, reportes = [], [], []
        if plan_actif and not amorcage:
            creneau = temps.en_creneau(temps.analyser(now), *esp_pur.fenetre(ctx.conf))
            horaire, (h_debut, h_fin, ouvres) = horaire_passe(con, ctx, compte_id)     # visum#30
            creneau_point = temps.en_creneau(temps.analyser(now), h_debut, h_fin, jours_ouvres_seulement=ouvres)
            points_emis, points_examines = _points_emis(con, now, famille), _points_examines(con, now, famille)
            point = points.point_a_emettre(temps.analyser(now), horaire, points_emis + points_examines)     # visum#127
            statuts = [r["erreurs"] for r in depot.tous(
                con, "SELECT erreurs FROM passe WHERE (mode<>'a_sec' OR id=?) AND connecteur=? AND compte_id IS "
                     "(SELECT compte_id FROM passe WHERE id=?) ORDER BY id DESC LIMIT 10",
                (passe_id, etiquette, passe_id))]
            repetes = _avertissements_a_alerter(con, famille, etiquette, passe_id, statuts) if creneau else []
            reportes_avant = _messages_reportes(con)
            calme = reglages.entier("quiet_minutes")
            faits = repondus(con, [i["id"] for i in reportes_avant])    # visum#416 : répondu pendant le report = marqué
            marquer_repondus(reportes_avant, faits)
            etat = {"maintenant": now,
                    # visum#416 : les messages du titulaire sont des candidats : notes (`titulaire`) ou échange
                    "messages_nouveaux": infos,
                    "calme_min": calme, "report_max_min": max(regles.REPORT_MAX_MIN, 2 * calme),
                    "messages_reportes": reportes_avant,
                    "reveil_ouvert": _reveil_ouvert(con, now, famille),
                    "reveil_titulaire_ouvert": _reveil_titulaire_ouvert(con, now, famille), "point_du_jour": point,
                    "points_emis": points_emis, "hors_creneau": not creneau,
                    "sante": _etat_sante(con, connecteur, now, famille, statuts, genre) if creneau else {}}
            if repetes:
                etat["sante"]["avertissements_repetes"] = repetes
            ids_lecture = []
            etat["point_hors_creneau"] = bool(creneau_point and not creneau)      # visum#30 : fenêtre de l'espace
            if creneau_point and point and point not in etat["points_emis"]:
                from . import services_lecture, services_triage
                paires = du_point(services_triage.liste(con), point, now, _horaires_comptes(con))    # visum#30
                etat["en_attente_pour_point"] = _en_attente(con, now, famille, point,
                                                            depot.reglage(con, "phase", "adoption"), paires, horaire)
                ids_lecture = services_lecture.ids_a_montrer(con, paires)    # visum#29 : ce que le point montre
                if point not in points_examines:    # visum#127 : rien à dire maintenant = rien à rattraper plus tard
                    depot.inserer(con, "historique", {"table_nom": "passe", "ligne_id": passe_id, "champ": "point",
                                                      "avant": famille, "apres": point, "par": "code", "le": now})
            etat["rafales"] = _rafales(con, etat["messages_nouveaux"] + etat["messages_reportes"])
            if not creneau:     # visum#143 : l'urgent suit les heures de son espace
                etat["canaux_ouverts"] = canaux_ouverts(
                    con, ctx, now, {i["canal_id"] for i in etat["messages_nouveaux"] + etat["messages_reportes"]
                                    if i.get("urgence") == "immediate"}, compte_id)
            etat["reactifs"] = {c["id"]: c["reactif_jusqu_a"] for c in canaux_reactifs(con, now)}   # 
            etat["rythmes"] = _rythmes(con, now, famille, etat["messages_nouveaux"] + etat["messages_reportes"],
                                       compte_id)      # visum#174
            plan_complet = regles.planifier(etat)
            plan = plan_complet["reveils"]
            reportes = _noter_reportes(con, plan_complet["reportes"])
            reveils, a_signer = _emettre_plan(con, plan, etat["reveil_ouvert"], now, famille, point,
                                              signer=(famille == "reel" and not a_sec),
                                              titulaire_ouvert=etat["reveil_titulaire_ouvert"], ids_lecture=ids_lecture)
            for r in [r for r in reveils if r["motif"] == "sante" and repetes]:      # visum#127 : une alerte par série
                rid = r["reveil_id"]
                if r["fusionne_dans_ouvert"] and famille != "ombre":       # émise une fois : son texte ne doit pas se perdre
                    avant = depot.un(con, "SELECT detail FROM reveil WHERE id=?", (rid,))["detail"]
                    depot.modifier(con, "reveil", rid, {"detail": " ; ".join(x for x in (avant, r["detail"]) if x)},
                                   par="code")
                for a in repetes:
                    depot.inserer(con, "historique", {"table_nom": "reveil", "ligne_id": rid, "champ": "avertissement",
                                                      "avant": famille, "apres": a["cle"], "par": "code", "le": now})
            if famille == "reel" and not a_sec:
                lignes, repris = _resigner(con, ctx, now, famille, {rid for rid, _ in a_signer}, creneau,
                                           creneau_point, compte_id)
                reveils, a_signer = reveils + lignes, a_signer + repris
            _liberer_reportes(con, [i for item in plan for i in item["message_ids"]])
        con.execute("ROLLBACK" if a_sec else "COMMIT")
    except Exception:
        con.execute("ROLLBACK")
        raise
    return {"passe_id": passe_id, "messages": compte, "nouveaux_a_traiter": nouveaux_reels,
            "personnes_creees": len(lot["creees"]), "canaux": len(lot["canaux"]), "chats_chauds": chauds,
            "reveils": reveils, "reportes": reportes}, a_signer


def une_passe(con, ctx, connecteur, notifieur, mode, a_sec, options=None, amorcage=False, horloge=None,
              compte_id=None, espace_id=None):
    """Une passe complète (voir le docstring du module). Rend un rapport de comptes (aucun texte de message).

    mode : 'ombre'|'reel' ; a_sec : rien n'est écrit ni signé ; amorcage : curseurs ignorés, tout est clos, aucun réveil.
    """
    horloge = horloge or ctx.maintenant
    debut = horloge()
    systeme = getattr(connecteur, "NOM", None) or registre.systeme()
    famille = "ombre" if mode == "ombre" else "reel"
    conf = ctx.conf
    opts = {"top_mails": conf.getint("collecte", "top_mails"), "jours_agenda": conf.getint("collecte", "jours_agenda"),
            "jours_canaux_equipe": conf.getint("collecte", "jours_canaux_equipe", fallback=14),
            "canaux_equipe_intervalle_min": 0 if amorcage else conf.getint("collecte", "canaux_equipe_intervalle_min", fallback=5),
            "chats_chauds": chats_a_relire(con, debut, systeme, compte_id), "complet_chats": False,
            "chats_notes": refs_notes_configurees(conf.get("collecte", "chats_notes")), "seulement_notes": False,
            "agendas_gmail": conf.get("gmail", "agendas", fallback="*")}
    opts.update(options or {})
    if opts.get("seulement_teams") and not amorcage and "reactions_a_relire" not in opts:
        opts["reactions_a_relire"] = chats_pour_reactions(con, conf, debut, systeme, compte_id=compte_id or 0)     # , borné
    genre = "complete" if amorcage else genre_passe(opts)
    curseurs = {} if amorcage else lire_curseurs(con, systeme, compte_id=compte_id or 0)
    resultat, erreur = None, None
    try:
        resultat = connecteur.collecter(curseurs, opts)
    except Exception as e:
        erreur = "%s: %s" % (type(e).__name__, str(e)[:300])
    if resultat is not None and not amorcage:
        relire_absents_sans_risque(con, connecteur, resultat, debut, opts, compte_id)
    avertissements = list((resultat or {}).get("avertissements") or [])
    sections = {"mails", "chats", "canaux_equipe", "agenda"}
    if resultat is not None and not amorcage and "sections_initiales" in resultat:
        sections = set(resultat["sections_initiales"])
    elif resultat is not None and not amorcage and not resultat.get("premiere_passe"):
        sections = set()
    if amorcage:
        sections = {"mails", "chats", "canaux_equipe", "agenda", "notes"}
    try:
        rapport, a_signer = _transaction_lot(con, ctx, connecteur, resultat, erreur, mode, a_sec, None, horloge(),
                                             famille, avertissements, amorcage, sections, debut=debut, genre=genre,
                                             compte_id=compte_id, espace_id=espace_id)
    except Exception as e:      # l'écriture a échoué : rien n'est gardé, mais l'échec est tracé (santé)
        erreur = i18n.t("msg.collecte.write_failed", erreur=type(e).__name__, detail=str(e)[:300])
        rapport, a_signer = _transaction_lot(con, ctx, connecteur, None, erreur, mode, a_sec, None, horloge(),
                                             famille, [], amorcage, set(), debut=debut, genre=genre,
                                             compte_id=compte_id, espace_id=espace_id)
    rapport.update({"mode": "a_sec" if a_sec else mode, "amorcage": amorcage, "erreur": erreur,
                    "avertissements": len(avertissements),
                    "sections_initiales": sorted(sections) if resultat is not None else [],
                    "signes": _signer(con, ctx, notifieur, a_signer, horloge) if a_signer else []})
    ctx_av = getattr(ctx, "avertir", None)
    if ctx_av:
        for a in avertissements:
            ctx_av(a)
    return rapport


# ======================================================================
# Exécution complète : passe + boucle de conversation
# ======================================================================

def _lot_conversation(con, ctx, connecteur, notifieur, mode, a_sec, passe_id, horloge, refs, notes_refs=(),
                      compte_id=None, espace_id=None):
    """Un tour de la boucle : relit les chats chauds, traite le neuf comme une passe (même compte, donc mêmes horaires),
    même chemin de réveil."""
    systeme = getattr(connecteur, "NOM", None) or registre.systeme()
    messages, erreurs = [], 0
    for ref in refs:
        c = next(iter(canaux_du_compte(depot.tous(
            con, "SELECT id, systeme, compte_id FROM canal WHERE systeme=? AND ref_externe=? "
                 "ORDER BY compte_id IS NULL, id", (systeme, ref)), systeme, compte_id)), None)
        apres = depot.un(con, "SELECT MAX(recu_le) AS r FROM message WHERE canal_id=?", (c["id"],))["r"] if c else None
        if c and ref in notes_refs:
            apres = apres_pour_lecture(apres, (lire_curseurs(con, systeme, compte_id=compte_id or 0).get("notes")
                                               or {}).get(ref))
        try:
            messages += connecteur.lire_chat(ref, apres)
        except Exception:
            erreurs += 1
    inconnus = [m for m in messages if not depot.un(con, "SELECT id FROM message WHERE ref_message=?",
                                                    (m["ref_message"],))]
    now = horloge()
    famille = "ombre" if mode == "ombre" else "reel"
    rapport, a_signer = _transaction_lot(con, ctx, connecteur, {"canaux": [], "messages": inconnus, "evenements": []},
                                         None, mode, a_sec, passe_id, now, famille, [], False, set(),
                                         compte_id=compte_id, espace_id=espace_id)
    rapport["signes"] = _signer(con, ctx, notifieur, a_signer, horloge) if a_signer else []
    rapport["erreurs_lecture"] = erreurs
    return rapport


def executer(con, ctx, connecteur, notifieur, mode, a_sec=False, conversation=True, options=None, amorcage=False,
             horloge=None, dormir=None, limite_s=DUREE_BOUCLE_MAX_S, compte_id=None, espace_id=None, indexer=True):
    """`une_passe`, puis (hors à sec / amorçage) la boucle de conversation : relecture des seuls chats chauds
    toutes les `conversation_secondes`, jusqu'à ce qu'aucun ne le soit, que le créneau finisse ou que `limite_s`
    s'écoule depuis le début de l'exécution. Le chat de notes du titulaire est toujours relu (donc, dans le créneau, la
    boucle va jusqu'à `limite_s` à chaque exécution) ; hors créneau, pas de boucle."""
    horloge = horloge or ctx.maintenant
    dormir = dormir or time.sleep
    debut = horloge()
    rapport = une_passe(con, ctx, connecteur, notifieur, mode, a_sec, options, amorcage, horloge,
                        compte_id=compte_id, espace_id=espace_id)
    rapport["tours_conversation"] = 0
    genre = genre_passe(options)
    # la passe Teams (une par minute) n'indexe pas ; l'indexation se fait à la passe mails + agenda (5 min)
    if indexer and not (a_sec or amorcage) and genre != "teams":       # lot N15 : indexation bornée, jamais bloquante (voir services_recherche)
        from . import services_recherche
        restant = limite_s - (temps.analyser(horloge()) - temps.analyser(debut)).total_seconds()
        notes = bool((options or {}).get("seulement_notes"))
        rapport["indexation"] = services_recherche.indexer_fin_de_passe(con, ctx, not notes, restant)
    if a_sec or amorcage or not conversation or rapport.get("erreur"):
        return rapport
    pause = ctx.conf.getint("collecte", "conversation_secondes")
    systeme = getattr(connecteur, "NOM", None) or registre.systeme()
    fenetre = esp_pur.fenetre(ctx.conf)
    echecs = 0
    while True:
        now = horloge()
        notes_refs = canaux_notes(con, ctx.conf, systeme, compte_id=compte_id or 0)
        refs = refs_boucle(chats_a_relire(con, now, systeme, compte_id), notes_refs)
        ecoule = (temps.analyser(now) - temps.analyser(debut)).total_seconds()
        if not continuer_boucle(ecoule, refs, pause, limite_s, temps.en_creneau(temps.analyser(now), *fenetre)):
            break
        dormir(pause)
        stats = getattr(connecteur, "statistiques", None)
        if stats and stats().get("http_429"):       # Microsoft limite — on n'insiste pas, la passe recule
            rapport["avertissements"] += 1
            break
        tour = _lot_conversation(con, ctx, connecteur, notifieur, mode, a_sec, rapport["passe_id"], horloge, refs,
                                 notes_refs, compte_id=compte_id, espace_id=espace_id)
        rapport["tours_conversation"] += 1
        rapport["messages"]["inseres"] += tour["messages"]["inseres"]
        rapport["reveils"] += tour["reveils"]
        rapport["reportes"] = tour["reportes"]
        rapport["signes"] += tour["signes"]
        rapport["chats_chauds"] = tour["chats_chauds"]
        echecs = echecs + 1 if tour["erreurs_lecture"] and tour["erreurs_lecture"] >= len(refs) else 0
        if echecs >= 3:
            rapport["avertissements"] += 1
            break
    return rapport
