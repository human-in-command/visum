"""Connecteur Microsoft 365 : les fonctions du contrat (`connecteurs/base.py`).

Lecture : mails (`/me/messages`, tous dossiers), agenda (`calendarView`), chats Teams (une liste paginée avec
`lastMessagePreview`), canaux d'équipe Teams (`/me/joinedTeams`, `/teams/{id}/channels`, messages et réponses).
Écriture : `envoyer_chat`, `envoyer_mail_titulaire`, `reagir` (appelées par `services` seulement).

PIÈGES DU TENANT (constatés, repris de l'ancien `m365/m365.py` et `m365-watch/watch.py`)
- `lastUpdatedDateTime` des chats est FAUX (un chat actif affichait juillet) : on lit `lastMessagePreview`
  via `$expand=lastMessagePreview,members&$top=50`, une liste paginée (~500 chats, 11 pages, ~8 s), 30 pages au plus.
- Un `$select` combiné sur `/me/chats` casse (BadRequest) : URL minimale, sans `$select`.
- Mails : `/me/messages` (tous dossiers), pas `/mailFolders/inbox` : les notifications Teams vivent hors de la boîte.
- `/me/todo` : sans `$select` (non utilisé ici, noté pour mémoire).
- Certains chats ou canaux d'équipe répondent 403/404 : ignorés, comptés dans `avertissements`, la collecte continue.
- Canaux d'équipe (`/me/joinedTeams` -> `/teams/{id}/channels` -> `messages` et `replies`) : lecture seule (les
  écritures dans un canal d'équipe restent hors périmètre) ; première passe bornée à 14 jours ; un 429 cède la passe
  sans faire échouer la collecte.
- le titulaire répond avant la sonde : l'aperçu ne garde que le DERNIER message d'un chat, qui peut être celui du titulaire
  et masquer celui d'autrui. Dès qu'un chat a bougé, on relit donc ses messages postérieurs au curseur.
- Transcriptions de réunions : désactivées par le tenant (403) ; non utilisées.

HEURES : l'agenda est demandé avec `Prefer: outlook.timezone="UTC"` (plutôt que Paris + conversion) : Graph rend
alors des heures sans fuseau mais en UTC, que `analyse.vers_utc_iso` étiquette `Z`. La fenêtre est calculée de
minuit local à +N jours, exprimée en UTC.

CURSEURS (dict JSON simple, stocké tel quel par l'orchestrateur, un seul jeu pour le connecteur) :

    {"v": 1,
     "mails_vus": [id, ...],                        # ids des mails déjà rendus, récents d'abord, 500 au plus
     "mails_reprise": {"jusqu_a": date, "avant": date},  # tout ce qui est reçu jusqu'à `jusqu_a` est lu ; `avant`
                                                    # (arriéré trop long pour une passe) : lire encore sous cette date
     "mails_indesirables": {id: [internetMessageId, date]},  # les indésirables connus, pour voir ceux qui en sortent
     "chats":         {chat_id: [date, msg_id]},    # dernier message vu : `createdDateTime` BRUT de Graph + id ; un
                                                    # troisième élément {"depuis", "avant"} : arriéré encore à lire
     "canaux_equipe": {"team/canal": [date, msg_id]},# dernier message/activité vu par canal d'équipe
     "canaux_equipe_le": iso_utc,                   # date de la dernière passe complète des canaux d'équipe
     "agenda":        {event_id: signature},        # signature = `analyse.signature_evenement`
     "notes":         {chat_ref: [date, msg_id]},   # chats de notes (« 48:notes »), curseur propre à chaque chat
     "limites_signalees": [...]}                    # limites déjà remontées en avertissement

Une section absente du curseur (premier passage, ou échec au passage précédent) est « initiale » : tout est lu et
rendu, et `premiere_passe` vaut True (l'appelant n'émet alors aucun réveil pour ce passage).
"""
import base64
import os
import time

from ... import i18n
from . import analyse, auth, graph
from .. import base
from ..base import ErreurEnvoiIncertain, ErreurMembresEcart, ErreurConnecteur
from ...noyau import mail as mailpur
from .auth import droits  # noqa: F401  (ré-exporté : fait partie du contrat)

IMAGES_EN_LIGNE = True     # visum#77 : images dans le corps d'un mail envoyé (`--inline`)
COPIE_CACHEE = True        # copie cachée déclarée (`--bcc`) : `bccRecipients` posé, relu avant l'envoi
IMAGES_CHAT = True         # visum#113 : images dans le corps d'un message Teams (`hostedContents`)
CHAMPS_MAIL = ("id,receivedDateTime,sentDateTime,subject,from,toRecipients,ccRecipients,bodyPreview,body,"
               "hasAttachments,conversationId,internetMessageId,isRead,inferenceClassification,isDraft,parentFolderId")
CHAMPS_MESSAGE_CHAT = ("id,createdDateTime,from,body,messageType,subject,replyToId,attachments,deletedDateTime,mentions,"
                       "reactions")
TOP_REACTIONS = 10      # derniers messages relus par chat pour leurs réactions (un appel)
CHAMPS_AGENDA = ("id,iCalUId,subject,start,end,lastModifiedDateTime,organizer,attendees,isCancelled,"
                 "isOnlineMeeting,isAllDay,responseStatus,isOrganizer,showAs,type,seriesMasterId")
PREFER_UTC = {"Prefer": 'outlook.timezone="UTC"'}
PAGES_CHATS_MAX = 30
PAGES_MAILS_MAX = 10      # par lecture : le haut de la liste, puis l'arriéré éventuel
PAGES_MESSAGES_CHAT_MAX = 5
PAGES_ARRIERE_CHATS_MAX = 20    # par passe, tous chats confondus : l'arriéré des chats (5 pages au plus par chat)
PAGES_INDESIRABLES_MAX = 3      # par dossier d'indésirables, 100 mails par page
RECHERCHES_INDESIRABLES_MAX = 20    # par passe : mails disparus des indésirables que l'on recherche
PAGES_EQUIPES_MAX = 10
PAGES_CANAUX_EQUIPE_MAX = 10
PAGES_MESSAGES_CANAL_MAX = 5
PAGES_REPONSES_CANAL_MAX = 5
JOURS_CANAUX_EQUIPE_DEFAUT = 14
JOURS_ARRIERE_MAILS = 30  # arriéré sans date de couverture connue : jusqu'où remonter sous le plus ancien mail lu

NOM = "m365"          # valeur de `canal.systeme`, `identite.systeme`, `lien.systeme`, `curseur.systeme`
MENTIONS = True       # visum#174 : les messages de chat disent s'ils nomment le titulaire
LIBELLE = "Graph"     # le système distant, tel que les messages le nomment
COMMENTAIRE_EXIGE_ENVOI = True    # Graph : une réponse d'agenda non envoyée ne porte pas de commentaire (visum#71)

# aides pures du contrat : le cœur les demande au connecteur actif, jamais à `analyse`
voie_piece = analyse.voie_piece
id_perime = analyse.id_graph_perime
decision_corps_relu = analyse.decision_corps_relu      # visum#70 : `mail refetch-bodies`


def __getattr__(nom):
    """`MESSAGE_ID_PERIME` : phrase traduite à la lecture (la langue est configurée après l'import)."""
    if nom == "MESSAGE_ID_PERIME":
        return analyse.ID_GRAPH_PERIME
    raise AttributeError(nom)
mail_retrouve = analyse.mail_retrouve

_cache = {"moi": None, "dossiers": None}


# ---- identité ---------------------------------------------------------------

def moi():
    """Identité du compte (`/me`), lue une fois par processus : {"mail","adresses","compte_id","nom"}."""
    if _cache["moi"] is None:
        r = graph.obtenir("/me?$select=id,displayName,mail,userPrincipalName")
        _cache["moi"] = analyse.identite_moi(r)
    return _cache["moi"]


# ---- lecture unitaire -------------------------------------------------------

MARQUE_ILLISIBLE = "chat illisible"  # marque d'un chat non lu (hors 403), comptée par la santé de la collecte  # fr-data


def _lire_brut(chat_ref, apres_iso=None, top=20, avertissements=None, coupure=None):
    """Messages Graph bruts d'un chat, du plus ancien au plus récent, postérieurs à `apres_iso` (instant strict).
    Avec `apres_iso`, suit les pages tant qu'elles ne contiennent que du neuf (5 pages au plus ; au-delà, avertissement).
: une page plus courte que `$top` est la dernière (Graph rend parfois un `nextLink` fantôme, dont la page
    répond 500) ; un 5xx sur une page SUIVANTE clôt la lecture sur ce qui est déjà lu (avertissement dans
    `avertissements` si fourni). Une erreur sur la page 1, ou hors 5xx, est levée comme avant. Lecture arrêtée avant
    `apres_iso` : la date du plus ancien message lu est ajoutée à `coupure` (liste), si fournie."""
    top = min(max(top, 1), 50)
    base = "/me/chats/%s/messages?$top=%d&$orderby=createdDateTime%%20desc" % (graph.quoter(chat_ref), top)
    try:
        r = graph.obtenir(base + "&$select=" + CHAMPS_MESSAGE_CHAT)
    except graph.ErreurGraph as e:
        if e.statut not in (400, 500):
            raise
        r = graph.obtenir(base)  # $select refusé (400) ou plante (500) sur ce chat : appel nu
    page = list(r.get("value", []))
    brut = list(page)
    suite, pages = r.get("@odata.nextLink"), 1
    seuil = analyse.epoch(apres_iso) if apres_iso else None
    while seuil is not None and suite and len(page) >= top and \
            all(analyse.epoch(m.get("createdDateTime")) > seuil for m in brut[-1:]):
        if pages >= PAGES_MESSAGES_CHAT_MAX:
            if avertissements is not None:
                avertissements.append(i18n.t("msg.m365_connecteur.chat_too_many", chat=chat_ref[:14], n=len(brut)))
            if coupure is not None:
                coupure.append(brut[-1].get("createdDateTime"))
            break
        try:
            r = graph.obtenir(suite)
        except graph.ErreurGraph as e:
            if not (e.statut or 0) >= 500:
                raise
            if avertissements is not None:
                avertissements.append(i18n.t("msg.m365_connecteur.chat_page_unreadable", chat=chat_ref[:14], page=pages + 1,
                                                     error=e, n=len(brut)))
            if coupure is not None:
                coupure.append(brut[-1].get("createdDateTime"))
            break
        page = list(r.get("value", []))
        brut += page
        suite, pages = r.get("@odata.nextLink"), pages + 1
    if seuil is not None:
        brut = [m for m in brut if analyse.epoch(m.get("createdDateTime")) > seuil]
    brut.sort(key=lambda m: analyse.epoch(m.get("createdDateTime")))
    return brut


def lire_chat(chat_ref, apres_iso=None, top=20):
    """Messages d'un chat (hors messages système et supprimés), du plus ancien au plus récent, `de_titulaire` renseigné.
    `apres_iso` : ne rend que les messages strictement postérieurs (instant comparé avec la sous-seconde de Graph :
    un `recu_le` normalisé à la seconde peut donc faire revenir le dernier message, à dédoublonner par
    `ref_message`). Lève ErreurGraph (403 possible)."""
    identite = moi()
    msgs = (analyse.analyser_message_chat(m, chat_ref, identite) for m in _lire_brut(chat_ref, apres_iso, top))
    return [m for m in msgs if m]


def _chemin_message_canal_equipe(team_id, channel_id, ref_message, parent_ref=None):
    base = "/teams/%s/channels/%s/messages" % (graph.quoter(team_id), graph.quoter(channel_id))
    if parent_ref:
        return "%s/%s/replies/%s" % (base, graph.quoter(str(parent_ref)), graph.quoter(str(ref_message)))
    return "%s/%s" % (base, graph.quoter(str(ref_message)))


def lire_message_canal_equipe(canal_ref, ref_message, parent_ref=None):
    """Read-only fresh read of a single Teams team channel message (or reply) -> Message or None."""
    ids = analyse.extraire_ids_canal_equipe(canal_ref)
    if not ids:
        return None
    team_id, channel_id = ids
    raw = graph.obtenir(_chemin_message_canal_equipe(team_id, channel_id, ref_message, parent_ref=parent_ref))
    return analyse.analyser_message_chat(raw, canal_ref, moi(), reply_to_id=parent_ref)


def membres_chat(chat_ref):
    """Membres du chat, relus à Graph à chaque appel (garde-fou d'envoi) : [{"nom","mail","compte_id"}], avec `mail_certain` faux
    pour l'adresse d'une autre organisation."""
    elements, _ = graph.pages("/chats/%s/members" % graph.quoter(chat_ref), max_pages=5)
    return analyse.membres_graph(elements, moi())


def lister_pieces_brutes(ref_message):
    """Pièces jointes BRUTES d'un mail, images « inline » comprises : dicts Graph
    `{"id","name","contentType","size","isInline","contentId"}`. Le contenu n'est pas lu."""
    chemin = "/me/messages/%s/attachments" % graph.quoter(ref_message)
    try:
        r = graph.obtenir(chemin + "?$select=id,name,contentType,size,isInline,contentId")
    except graph.ErreurGraph as e:
        if e.statut not in (400, 500):
            raise
        r = graph.obtenir(chemin)  # $select refusé : appel nu (rend aussi le contenu, plus lourd)
    return list(r.get("value", []))


def lister_pieces(ref_message):
    """Pièces jointes d'un MAIL (hors images « inline ») : [{"id","nom","type","taille"}]. Le contenu n'est pas lu."""
    return analyse.analyser_pieces(lister_pieces_brutes(ref_message))


def lire_mail(ref_message):
    """Un mail complet (corps en texte, pièces listées, images du corps marquées « [image N] ») -> Message.
    Pièces listées si `hasAttachments` OU un `cid:` dans le corps (hasAttachments ne compte pas les pièces « inline »)."""
    r = graph.obtenir("/me/messages/%s?$select=%s" % (graph.quoter(ref_message), CHAMPS_MAIL))
    if analyse.pieces_a_lister(r):
        return analyse.analyser_mail(r, moi(), attachments=lister_pieces_brutes(ref_message))
    return analyse.analyser_mail(r, moi())


def lire_corps_mail(ref_message):
    """LECTURE SEULE (visum#70) : le seul champ `body` d'un mail, `{"contentType","content"}`. Aucune pièce n'est listée
    ni lue. Une erreur Graph remonte telle quelle (id périmé, 429 avec `retry_after`) : l'appelant la classe."""
    r = graph.obtenir("/me/messages/%s?$select=body" % graph.quoter(ref_message))
    return r.get("body") if isinstance(r, dict) else None


def lire_classe_source(ref_message):
    """LECTURE SEULE (visum#27, `message refetch-source-class`) : le seul champ `inferenceClassification` d'un mail ->
    `primary` | `other` | None. Une erreur Graph remonte telle quelle (id périmé, 429 avec `retry_after`)."""
    r = graph.obtenir("/me/messages/%s?$select=inferenceClassification" % graph.quoter(ref_message))
    return analyse.classe_source(r.get("inferenceClassification") if isinstance(r, dict) else None)


def lire_conversation(ref_conversation, apres_iso=None, top=30):
    """Mails d'une conversation (lecture seule, lot N18 : « la discussion a bougé »), du plus ancien au plus récent, ceux
    reçus strictement après `apres_iso`. Brouillons, indésirables et corbeille sont écartés. NON ÉPROUVÉ sur le tenant réel : le filtre
    `conversationId` est celui de la documentation Graph ; toute erreur remonte et l'appelant la traite en avertissement."""
    chemin = "/me/messages?$filter=%s&$top=%d&$select=%s" % (
        graph.quoter("conversationId eq '%s'" % str(ref_conversation).replace("'", "''")), min(max(top, 1), 50),
        CHAMPS_MAIL)
    r = graph.obtenir(chemin)
    identite = moi()
    msgs = [m for m, _ in _mails_retenus(r.get("value", []), identite)]
    if apres_iso:
        seuil = analyse.epoch(apres_iso)
        msgs = [m for m in msgs if analyse.epoch(m["recu_le"]) > seuil]
    return sorted(msgs, key=lambda m: analyse.epoch(m["recu_le"]))


def retrouver_mail(internet_message_id, top=10):
    """LECTURE SEULE : mails de Graph (brouillons écartés) portant cet `internetMessageId` — un mail déplacé
    change d'id Graph, jamais d'internet message id. `GET /me/messages?$filter=internetMessageId eq '…'` avec un
    `$select` minimal : l'appelant relit le mail retenu par `lire_mail`. -> dicts Graph bruts ; le choix 0/1/N reste à
    l'appelant (`analyse.mail_retrouve` : jamais de devinette)."""
    chemin = "/me/messages?$filter=%s&$top=%d&$select=id,internetMessageId,isDraft" % (
        graph.quoter(analyse.filtre_internet_message_id(internet_message_id)), min(max(top, 1), 50))
    r = graph.obtenir(chemin)
    return [m for m in r.get("value", []) if not m.get("isDraft")]


def _nom_sur(nom):
    nom = os.path.basename((nom or "").replace("\x00", "").replace("\\", "/")).strip().lstrip(".")
    return nom or "piece"


def telecharger_piece(ref_message, piece_id, dossier):
    """Télécharge UNE pièce jointe de mail dans `dossier` (créé en 0700, fichier en 0600, jamais écrasé) ; rend le chemin.
    Pièces « fichier » et mails joints (voir `telecharger_piece_detail`) ; pas les références cloud ni les
    autres éléments joints, pas les pièces de chat."""
    return telecharger_piece_detail(ref_message, piece_id, dossier)[0]


def telecharger_piece_detail(ref_message, piece_id, dossier):
    """LECTURE SEULE : comme `telecharger_piece`, rend (chemin, mail_joint). `mail_joint` est None pour un
    fichier ; pour un MAIL JOINT (`itemAttachment` de type message) c'est son analyse (`analyse.analyser_eml` : expéditeur,
    date, objet, texte, pièces imbriquées) et le fichier écrit est un `.eml`. Voie : `GET …/attachments/{id}/$value` rend le
    MIME d'un élément joint (documentation Graph, « Get attachment »). Le type de l'élément se lit avec
    `$expand=microsoft.graph.itemattachment/item` (seulement pour un élément joint : le chemin d'un fichier est inchangé).
    Un élément joint non message et une référence cloud sont refusés, chacun avec sa phrase. Aucun nouveau droit."""
    chemin = "/me/messages/%s/attachments/%s" % (graph.quoter(ref_message), graph.quoter(piece_id))
    r = graph.obtenir(chemin)
    if r.get("@odata.type") == "#microsoft.graph.itemAttachment":
        r = graph.obtenir(chemin + "?$expand=microsoft.graph.itemattachment/item")
    nature = analyse.nature_piece_mail(r)
    if nature == "fichier":
        return _ecrire_fichier_sur(dossier, r.get("name"), base64.b64decode(r.get("contentBytes", ""))), None
    if nature != "message":
        raise ErreurConnecteur(analyse.refus_piece_mail(nature, r))
    octets, _ = graph.lire_octets(chemin + "/$value", PIECE_LECTURE_MAX)
    nom = _nom_sur(r.get("name") or (r.get("item") or {}).get("subject"))
    if not nom.lower().endswith(".eml"):
        nom += ".eml"
    return _ecrire_fichier_sur(dossier, nom, octets), analyse.analyser_eml(octets)


def _ecrire_fichier_sur(dossier, nom, octets):
    """Écrit `octets` dans `dossier` (0700) sous un nom sûr, fichier en 0600, JAMAIS écrasé (« nom (2).ext ») ; rend le chemin."""
    os.makedirs(dossier, mode=0o700, exist_ok=True)
    nom = _nom_sur(nom)
    racine, ext = os.path.splitext(nom)
    chemin, n = os.path.join(dossier, nom), 1
    while True:
        try:
            fd = os.open(chemin, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            break
        except FileExistsError:
            n += 1
            chemin = os.path.join(dossier, "%s (%d)%s" % (racine, n, ext))
    with os.fdopen(fd, "wb") as f:
        f.write(octets)
    return chemin


PIECE_LECTURE_MAX = 100 * 1024 * 1024       # octets : au-delà, un fichier de chat ne se lit pas


def telecharger_piece_chat(chat_ref, ref_message, piece_id, dossier, nom=None, parent_ref=None):
    """LECTURE SEULE : télécharge UNE pièce d'un message de chat ou canal d'équipe Teams (fichier partagé, type
    `reference`) dans `dossier` (0700, fichier 0600, jamais écrasé) ; rend le chemin. Voie : message ->
    `attachments[].contentUrl` -> `GET /shares/u!{lien}/driveItem` -> `@microsoft.graph.downloadUrl` pré-authentifiée
    -> octets. Aucune écriture, aucun contournement : un fichier non partagé avec le titulaire (403) est dit tel quel."""
    ids = analyse.extraire_ids_canal_equipe(chat_ref)
    if ids:
        chemin_msg = _chemin_message_canal_equipe(ids[0], ids[1], ref_message, parent_ref=parent_ref)
    else:
        chemin_msg = "/me/chats/%s/messages/%s" % (graph.quoter(chat_ref), graph.quoter(ref_message))
    msg = graph.obtenir(chemin_msg)
    a = analyse.piece_du_message(msg.get("attachments"), piece_id, nom)
    if a is None:
        raise ErreurConnecteur(i18n.t("msg.m365_connecteur.chat_attachment_not_found"))
    lien = analyse.lien_fichier_de_piece(a)
    if lien is None:
        raise ErreurConnecteur(i18n.t("msg.m365_connecteur.attachment_without_link", name=a.get("name"),
                                      type=a.get("contentType")))
    try:
        item = graph.obtenir("/shares/%s/driveItem" % analyse.id_partage(lien))
    except graph.ErreurGraph as e:
        if e.statut in (401, 403, 404):
            raise ErreurConnecteur(i18n.t("msg.m365_connecteur.file_not_accessible", status=e.statut)) from e
        raise
    url = analyse.url_telechargement(item)
    if url is None:
        raise ErreurConnecteur(i18n.t("msg.m365_connecteur.link_not_a_file"))
    if (item.get("size") or 0) > PIECE_LECTURE_MAX:
        raise ErreurConnecteur(i18n.t("msg.m365_graph.file_too_large", size=item["size"], limit=PIECE_LECTURE_MAX))
    octets = graph.telecharger_octets(url, PIECE_LECTURE_MAX)
    return _ecrire_fichier_sur(dossier, item.get("name") or a.get("name"), octets)


def telecharger_image_chat(chat_ref, ref_message, contenu_id, dossier, nom=None, parent_ref=None):
    """LECTURE SEULE : télécharge une IMAGE COLLÉE d'un message de chat ou canal d'équipe Teams (contenu hébergé) dans
    `dossier` (0700, fichier 0600, jamais écrasé) ; rend le chemin. Voie : `…/hostedContents/{id}/$value` ; `contenu_id`
    est l'id extrait du HTML du message, remis TEL QUEL dans le chemin (déjà codé comme l'adresse l'était). Le nom garde
    son extension, ou prend celle du type MIME de la réponse (`image/png` -> `.png` ; inconnu : sans extension)."""
    ids = analyse.extraire_ids_canal_equipe(chat_ref)
    if ids:
        chemin = "%s/hostedContents/%s/$value" % (
            _chemin_message_canal_equipe(ids[0], ids[1], ref_message, parent_ref=parent_ref), contenu_id or "")
    else:
        chemin = "/chats/%s/messages/%s/hostedContents/%s/$value" % (
            graph.quoter(chat_ref), graph.quoter(str(ref_message or "")), contenu_id or "")
    try:
        octets, content_type = graph.lire_octets(chemin, PIECE_LECTURE_MAX)
    except graph.ErreurGraph as e:
        if e.statut in (401, 403, 404):
            raise ErreurConnecteur(i18n.t("msg.m365_connecteur.image_not_accessible", status=e.statut)) from e
        raise
    nom = _nom_sur(nom)
    racine, ext = os.path.splitext(nom)
    return _ecrire_fichier_sur(dossier, racine + (ext or analyse.extension_image(content_type) or ""), octets)


# ---- historique (lot N9, LECTURE SEULE) --------------------------------------

DOSSIERS_HISTO = {"recus": ("/me/messages", "receivedDateTime"),
                  "envoyes": ("/me/mailFolders/sentitems/messages", "sentDateTime")}
PAGES_CHATS_HISTO = 60
SAUT_PAGES_MAX = 400      # repli sans `$filter` : pages parcourues (sans rien écrire) pour retrouver le point de reprise


def lister_chats_historique():
    """Tous les chats du compte (membres inclus) pour le rattrapage : ([{"canal": Canal, "apercu": date UTC du dernier
    message ou None}], tronque). Le chat de notes n'y figure pas (hors `/me/chats`)."""
    identite = moi()
    elements, tronque = graph.pages("/me/chats?$expand=lastMessagePreview,members&$top=50", PAGES_CHATS_HISTO)
    return [{"canal": analyse.analyser_canal(c, identite),
             "apercu": analyse.vers_utc_iso((c.get("lastMessagePreview") or {}).get("createdDateTime"))}
            for c in elements], tronque


def _lire_page_historique(base, champ, avant_raw, suite):
    """(réponse Graph, brut des éléments à traiter). `suite` : nextLink de la page précédente. `avant_raw` : date BRUTE
    du plus ancien élément déjà lu (reprise) : `$filter champ le …` ; si Graph refuse le filtre (400), repli : on
    reparcourt les pages depuis le haut, sans rien traiter, jusqu'à passer sous cette date."""
    if suite:
        r = graph.obtenir(suite)
        return r
    if not avant_raw:
        return graph.obtenir(base)
    sep = "&" if "?" in base else "?"
    try:
        return graph.obtenir("%s%s$filter=%s%%20le%%20%s" % (base, sep, champ, avant_raw))
    except graph.ErreurGraph as e:
        if e.statut != 400:
            raise
    r = graph.obtenir(base)
    for _ in range(SAUT_PAGES_MAX):
        el = r.get("value", [])
        if not el or analyse.epoch(el[-1].get(champ)) <= analyse.epoch(avant_raw) or not r.get("@odata.nextLink"):
            return r
        r = graph.obtenir(r["@odata.nextLink"])
    return r


def page_messages_chat(chat_ref, suite=None, avant_raw=None, top=50):
    """Une page de messages d'un chat, du plus récent au plus ancien : {"messages":[Message] (système et supprimés
    écartés), "suite": nextLink|None, "plus_ancien": date BRUTE du dernier élément|None}. Lève ErreurGraph (403 possible)."""
    base = "/me/chats/%s/messages?$top=%d&$orderby=createdDateTime%%20desc" % (graph.quoter(chat_ref), min(max(top, 1), 50))
    r = _lire_page_historique(base, "createdDateTime", avant_raw, suite)
    brut = r.get("value", [])
    identite = moi()
    msgs = [m for m in (analyse.analyser_message_chat(b, chat_ref, identite) for b in brut) if m]
    return {"messages": msgs, "suite": r.get("@odata.nextLink"),
            "plus_ancien": brut[-1].get("createdDateTime") if brut else None}


def page_mails(dossier, suite=None, avant_raw=None, debut_iso=None, top=30):
    """Une page de mails (`dossier` : "recus" = tous dossiers, "envoyes" = éléments envoyés), du plus récent au plus
    ancien. Brouillons, indésirables et corbeille sont écartés ; l'arrêt a lieu quand la date dépasse `debut_iso` (`fini` vrai, éléments
    antérieurs écartés). {"messages":[Message avec destinataires], "canaux":[Canal], "suite", "plus_ancien", "fini"}.
    Pièces non listées (un appel par mail serait trop lourd) : `a_pieces` seulement."""
    chemin, champ = DOSSIERS_HISTO[dossier]
    base = "%s?$top=%d&$orderby=%s%%20desc&$select=%s" % (chemin, min(max(top, 1), 50), champ, CHAMPS_MAIL)
    r = _lire_page_historique(base, champ, avant_raw, suite)
    brut = r.get("value", [])
    identite, msgs, canaux, fini = moi(), [], {}, False
    seuil = analyse.epoch(debut_iso) if debut_iso else None
    dans_fenetre = []
    for m in brut:
        if seuil is not None and analyse.epoch(m.get(champ)) < seuil:
            fini = True
            continue
        dans_fenetre.append(m)
    for msg, m in _mails_retenus(dans_fenetre, identite, envoyes=dossier == "envoyes"):
        msgs.append(msg)
        c = analyse.canal_mail(m)
        canaux.setdefault(c["ref"], c)
    nxt = r.get("@odata.nextLink")
    return {"messages": msgs, "canaux": list(canaux.values()), "suite": None if fini else nxt,
            "plus_ancien": brut[-1].get(champ) if brut else None, "fini": fini or not nxt}


# ---- collecte ---------------------------------------------------------------

DOSSIERS_CONNUS = (("envoyes", "sentitems"), ("indesirables", "junkemail"), ("corbeille", "deleteditems"))


def _dossiers_mail(identite):
    """Ids des dossiers Envoyés, Indésirables et Corbeille, et des sous-dossiers des deux derniers (`sous_indesirables`,
    `sous_corbeille`), lus une fois par processus et par compte. Un dossier absent (404) vaut None ; toute autre
    erreur remonte : sans ces ids, rien ne distingue une réponse du titulaire."""
    compte = (identite or {}).get("compte_id")
    if _cache["dossiers"] and _cache["dossiers"][0] == compte:
        return _cache["dossiers"][1]
    ids = {}
    for nom, connu in DOSSIERS_CONNUS:
        r = {}
        try:
            r = graph.obtenir("/me/mailFolders/%s?$select=id,childFolderCount" % connu)
        except graph.ErreurGraph as e:
            if e.statut != 404:
                raise
        ids[nom] = r.get("id")
        if nom != "envoyes":
            ids["sous_" + nom] = _sous_dossiers(r)
    if ids["envoyes"]:
        _cache["dossiers"] = (compte, ids)
    return ids


def _sous_dossiers(dossier):
    """Ids de tous les sous-dossiers d'un dossier de mails, à toute profondeur. Un appel par dossier qui en contient."""
    sortie, a_lire, vus = [], [dossier], set()
    while a_lire:
        d = a_lire.pop()
        if not d.get("id") or d["id"] in vus or not d.get("childFolderCount"):
            continue
        vus.add(d["id"])
        try:
            enfants, tronque = graph.pages("/me/mailFolders/%s/childFolders?$top=100&$select=id,childFolderCount"
                                           % graph.quoter(d["id"]))
        except graph.ErreurGraph as e:
            if e.statut != 404:         # dossier supprimé entre-temps
                raise
            continue
        if tronque:     # une liste incomplète laisserait passer des mails écartés : mieux vaut le dire
            raise graph.ErreurGraph(i18n.t("msg.m365_connecteur.mail_folders_truncated"))
        sortie += [e["id"] for e in enfants if e.get("id")]
        a_lire += enfants
    return sortie


def _suivre_indesirables(anciens, vus, identite, sortie):
    """Mails sortis des indésirables depuis la passe précédente (leur date, ancienne, les cache à la lecture normale) ->
    (mails bruts retrouvés, mémoire des indésirables, dossiers|None). `anciens` : la mémoire de la passe précédente.
    Un disparu se recherche par son `internetMessageId` (son id a changé) ; rendu, il reste en mémoire jusqu'à ce que
    `vus` le connaisse (une écriture ratée est donc reprise). Une erreur est dite et ne perd rien."""
    try:
        dossiers = _dossiers_mail(identite)
        presents, plancher = {}, None
        for dossier in analyse.dossiers_indesirables(dossiers):
            elements, tronque = graph.pages(
                "/me/mailFolders/%s/messages?$top=100&$orderby=receivedDateTime%%20desc"
                "&$select=id,internetMessageId,receivedDateTime" % graph.quoter(dossier), PAGES_INDESIRABLES_MAX)
            presents.update(analyse.memoire_indesirables(elements))
            if tronque:
                plancher = analyse.date_la_plus_recente(plancher, analyse.plus_ancien_mail(elements))
    except graph.ErreurGraph as e:
        sortie["avertissements"].append(i18n.t("msg.m365_connecteur.junk_not_followed", error=e))
        return [], dict(anciens), None
    retrouves, memoire, echecs, recherches, erreur = [], dict(presents), {}, 0, None
    for ref, (ref_internet, date) in anciens.items():
        if ref in presents:
            continue
        au_dela = plancher and analyse.epoch(date) <= analyse.epoch(plancher)       # trop ancien pour la liste lue
        if au_dela or recherches >= RECHERCHES_INDESIRABLES_MAX or graph.STATS["par_statut"].get(429):
            memoire[ref] = [ref_internet, date]
            continue
        recherches += 1
        try:
            trouves = graph.obtenir("/me/messages?$filter=%s&$top=10&$select=%s" % (
                graph.quoter(analyse.filtre_internet_message_id(ref_internet)), CHAMPS_MAIL)).get("value", [])
        except graph.ErreurGraph as e:
            erreur, echecs[ref] = e, [ref_internet, date]
            continue
        memoire.update(analyse.memoire_indesirables(
            [m for m in trouves if m.get("parentFolderId") in analyse.dossiers_indesirables(dossiers)]))
        sortis = [m for m in trouves if not analyse.mail_ecarte(m, dossiers) and m.get("id") not in vus]
        if sortis:
            retrouves += sortis
            memoire[ref] = [ref_internet, date]
    memoire.update(echecs)      # en dernier : une recherche qui échoue toujours ne bloque pas les autres
    if erreur is not None:
        sortie["avertissements"].append(i18n.t("msg.m365_connecteur.junk_not_followed", error=erreur))
    return retrouves, memoire, dossiers


def _mails_retenus(bruts, identite, envoyes=False, connus=(), voisins=None):
    """[(Message, brut)] des mails à garder : ni brouillon, ni indésirable, ni corbeille, ni déjà connu. `de_titulaire` :
    son adresse ET le dossier Envoyés (ou l'exemplaire reçu d'un mail présent dans Envoyés, parmi `voisins`, défaut
    `bruts`). `envoyes` : tous viennent d'Envoyés (aucun appel). Les dossiers ne sont demandés que s'il y a du neuf."""
    neufs = [m for m in bruts if not m.get("isDraft") and m.get("id") not in connus]
    if not neufs:
        return []
    if envoyes:
        return [(analyse.analyser_mail(m, identite, envoye=True), m) for m in neufs]
    dossiers = _dossiers_mail(identite)
    vrais = analyse.ids_internet_envoyes(bruts if voisins is None else voisins, dossiers)
    return [(analyse.analyser_mail(m, identite, envoye=analyse.mail_envoye(m, dossiers, vrais)), m)
            for m in neufs if not analyse.mail_ecarte(m, dossiers)]


def _pages_mails(premiere, vus, plancher, une_page=False):
    """Suit les pages de mails (récents d'abord) jusqu'à un mail de `vus` ou reçu au plus tard à `plancher` ->
    (bruts, complet, erreur). `premiere()` rend la première page, dont l'erreur remonte ; une erreur ensuite arrête la
    lecture sur ce qui est lu (`complet` faux), comme la borne `PAGES_MAILS_MAX`."""
    r, bruts = premiere(), []
    for n in range(PAGES_MAILS_MAX):
        if n:
            try:
                r = graph.obtenir(suite)
            except graph.ErreurGraph as e:
                return bruts, False, e
        page = r.get("value", [])
        bruts += page
        suite = r.get("@odata.nextLink")
        if une_page or not suite or analyse.mails_rejoints(page, vus, plancher):
            return bruts, True, None
    return bruts, False, None


def _collecter_mails(curseurs, options, identite, sortie):
    """Les mails neufs : du plus récent jusqu'à un mail connu ou à la date de couverture (`mails_reprise`). Si la borne
    de pages est atteinte avant, la couverture n'avance pas : avertissement, et la passe suivante reprend sous le plus
    ancien mail lu (`avant`), après avoir lu ce qui est arrivé depuis."""
    top = int(options.get("top_mails", 25))
    base = "/me/messages?$top=%d&$orderby=receivedDateTime%%20desc&$select=%s" % (top, CHAMPS_MAIL)
    initiale = "mails_vus" not in curseurs
    vus = set(curseurs.get("mails_vus") or [])
    reprise = curseurs.get("mails_reprise") or {}
    jusqu_a, avant = reprise.get("jusqu_a"), reprise.get("avant")
    # avant la lecture des mails : un mail qui sort des indésirables entre les deux est vu par l'une ou par l'autre
    retrouves, indesirables, dossiers = _suivre_indesirables(curseurs.get("mails_indesirables") or {}, vus, identite, sortie)
    bruts, complet, erreur = _pages_mails(lambda: graph.obtenir(base), vus, jusqu_a, une_page=initiale)
    recent = analyse.plus_recent_mail(bruts)
    if not complet:         # ce trou-ci englobe un éventuel arriéré précédent, plus ancien
        avant = analyse.plus_ancien_mail(bruts) or avant
    elif avant and not initiale:
        try:
            arriere, complet, erreur = _pages_mails(
                lambda: _lire_page_historique(base, "receivedDateTime", avant, None), (), jusqu_a)
        except graph.ErreurGraph as e:
            arriere, complet, erreur = [], False, e
        if not complet:
            avant = analyse.plus_ancien_mail(arriere) or avant
        presents = {m.get("id") for m in bruts}
        bruts = bruts + [m for m in arriere if m.get("id") not in presents]
    presents = {m.get("id") for m in bruts}
    for m in retrouves:
        if m.get("id") not in presents:
            presents.add(m.get("id"))
            bruts = bruts + [m]
    if dossiers:
        indesirables.update(analyse.memoire_indesirables(
            [m for m in bruts if m.get("parentFolderId") in analyse.dossiers_indesirables(dossiers)]))
    canaux, lus = {}, []
    for msg, m in _mails_retenus(bruts, identite, connus=() if initiale else vus, voisins=bruts):
        evenement = None
        if analyse.type_message_reunion(m):
            # visum#320: the event linked to an invite mail, read apart (never in CHAMPS_MAIL:
            # an $expand there costs 400/500 on ordinary mail lists). Absent or 404: None, the
            # mail is collected without identifiers, never blocking.
            try:
                evenement = graph.obtenir("/me/messages/%s/microsoft.graph.eventMessage/event?$select=id,iCalUId"
                                          % graph.quoter(m["id"]))
            except ErreurConnecteur:
                evenement = None
        if analyse.pieces_a_lister(m):       # hasAttachments OU cid: (les pièces « inline » ne comptent pas dedans)
            try:
                # le listage rend aussi les images « inline » (cid:), marquées dans le corps du texte
                msg = analyse.analyser_mail(m, identite, attachments=lister_pieces_brutes(m["id"]),
                                            envoye=msg["de_titulaire"], evenement=evenement)
            except ErreurConnecteur as e:
                sortie["avertissements"].append(i18n.t("msg.m365_connecteur.mail_attachments_unreadable", mail=m["id"][:12], error=e))
                if evenement is not None:     # visum#320: keep the linked event despite the failed listing
                    msg = analyse.analyser_mail(m, identite, envoye=msg["de_titulaire"], evenement=evenement)
        elif analyse.type_message_reunion(m):
            msg = analyse.analyser_mail(m, identite, envoye=msg["de_titulaire"], evenement=evenement)
        sortie["messages"].append(msg)
        lus.append(m["id"])
        canal = analyse.canal_mail(m)
        canaux.setdefault(canal["ref"], canal)
    sortie["canaux"] += list(canaux.values())
    sortie["curseurs"]["mails_indesirables"] = analyse.borner_indesirables(indesirables)
    # un mail écarté n'est pas « vu » : un brouillon envoyé ou un indésirable repêché doit pouvoir revenir
    gardes = vus.union(lus)
    sortie["curseurs"]["mails_vus"] = analyse.fusion_mails_vus(
        [m["id"] for m in bruts if m["id"] in gardes], curseurs.get("mails_vus"))
    if complet:
        couvert = analyse.date_la_plus_recente(jusqu_a, recent)
        sortie["curseurs"]["mails_reprise"] = {"jusqu_a": couvert} if couvert else None
    else:
        jusqu_a = jusqu_a or analyse.il_y_a_jours(JOURS_ARRIERE_MAILS, avant)
        sortie["curseurs"]["mails_reprise"] = {"jusqu_a": jusqu_a, "avant": avant}
        sortie["avertissements"].append(i18n.t("msg.m365_connecteur.mails_backlog", n=len(lus), before=avant,
                                               since=jusqu_a))
        if erreur is not None:
            sortie["avertissements"].append(i18n.t("msg.m365_connecteur.mails_page_unreadable", error=erreur))
    return initiale


def borne_collecte(curseurs, genre, ref=None):
    """Ce que la collecte courante a déjà couvert d'une source (pur), pour le rattrapage historique -> (amorcée, date).
    `amorcée` faux : la collecte n'a jamais lu cette source. Date None : inconnue."""
    curseurs = curseurs or {}
    if genre == "mails":
        return "mails_vus" in curseurs, (curseurs.get("mails_reprise") or {}).get("jusqu_a")
    if "chats" not in curseurs:
        return False, None
    cur = (curseurs.get("chats") or {}).get(ref)
    trou = analyse.trou_chat(cur)
    if trou:        # au-dessus de `depuis`, l'arriéré appartient encore à la collecte
        return True, trou["depuis"]
    return True, cur[0] if cur else analyse.seuil_chat_inconnu(curseurs.get("chats"))


def _collecter_agenda(curseurs, options, sortie):
    debut, fin = analyse.fenetre_agenda(int(options.get("jours_agenda", 14)))
    chemin = ("/me/calendarView?startDateTime=%s&endDateTime=%s&$top=100&$select=%s"
              % (debut, fin, CHAMPS_AGENDA))
    elements, tronque = graph.pages(chemin, max_pages=10, en_tetes=PREFER_UTC)
    if tronque:
        sortie["avertissements"].append(i18n.t("msg.m365_connecteur.calendar_truncated"))
    initiale = "agenda" not in curseurs
    avant = curseurs.get("agenda") or {}
    nouveau = {}
    for raw in elements:
        ev = analyse.analyser_evenement(raw)
        nouveau[ev["ref_evenement"]] = ev["signature"]
        ancien = avant.get(ev["ref_evenement"])
        ev["changement"] = "nouveau" if ancien is None else ("inchange" if ancien == ev["signature"] else "modifie")
        sortie["evenements"].append(ev)
    sortie["curseurs"]["agenda"] = nouveau
    if not tronque:
        sortie["agenda_lu"] = (debut, fin)
    return initiale


def lire_agenda(debut_iso, fin_iso):
    """LECTURE SEULE, à la demande : les événements de [debut, fin[ (UTC ISO), même forme que la collecte
    (`analyser_evenement`), hors fenêtre de 14 jours de la collecte. `changement` = « inchange » : rien à signaler."""
    chemin = ("/me/calendarView?startDateTime=%s&endDateTime=%s&$top=100&$select=%s" % (debut_iso, fin_iso, CHAMPS_AGENDA))
    elements, tronque = graph.pages(chemin, max_pages=5, en_tetes=PREFER_UTC)
    evs = []
    for raw in elements:
        ev = analyse.analyser_evenement(raw)
        ev["changement"] = "inchange"
        evs.append(ev)
    return evs, tronque


def lire_evenement(ref):
    """LECTURE SEULE, à la demande : un événement par id Graph, sinon par iCalUId (une série peut rendre
    plusieurs occurrences). -> liste d'événements analysés (vide si rien)."""
    ref = (ref or "").strip()
    try:
        raw = graph.obtenir("/me/events/%s?$select=%s" % (graph.quoter(ref), CHAMPS_AGENDA), en_tetes=PREFER_UTC)
        ev = analyse.analyser_evenement(raw)
        ev["changement"] = "inchange"
        return [ev]
    except graph.ErreurGraph as e:
        if e.statut not in (400, 404):
            raise
    uid = ref.replace("'", "''")
    elements, _ = graph.pages("/me/events?$filter=iCalUId%%20eq%%20'%s'&$top=20&$select=%s" % (
        graph.urllib_quote(uid), CHAMPS_AGENDA), max_pages=1, en_tetes=PREFER_UTC)
    evs = []
    for raw in elements:
        ev = analyse.analyser_evenement(raw)
        ev["changement"] = "inchange"
        evs.append(ev)
    return evs


def _relire_chat_bouge(chat_id, cur, lm, identite, sortie, illisibles):
    """(messages, echec, coupure) : messages neufs d'un chat dont l'aperçu a bougé (relecture depuis le curseur `cur`) ;
    `echec` vrai si la relecture a échoué hors 403 (le curseur ne doit pas avancer) ; `coupure` : date du plus ancien
    message lu si la lecture s'est arrêtée avant le curseur, sinon None."""
    echec, coupure = False, []
    if cur is not None:
        try:
            brut = _lire_brut(chat_id, cur[0], 20, sortie["avertissements"], coupure)
            return [analyse.analyser_message_chat(m, chat_id, identite) for m in brut], False, (coupure or [None])[0]
        except graph.ErreurGraph as e:
            if e.statut == 403:
                illisibles.add(chat_id)
            else:
                echec = True
                sortie["avertissements"].append(i18n.t("msg.m365_connecteur.chat_reread_failed_next_pass", mark=MARQUE_ILLISIBLE,
                                                       chat=chat_id[:14], error=e))
    return [analyse.analyser_message_chat(lm, chat_id, identite)], echec, None


def _lire_arriere_chat(chat_ref, trou, pages_max, top=50):
    """Une tranche de l'arriéré d'un chat, du plus récent au plus ancien : (messages bruts, complet, pages lues, erreur).
    `lt` est le seul filtre que Graph accepte sur `createdDateTime` : borne décalée d'une milliseconde, pour ne pas
    perdre un message de la même date que le plus ancien déjà lu."""
    base = "/me/chats/%s/messages?$top=%d&$orderby=createdDateTime%%20desc&$filter=createdDateTime%%20lt%%20%s" % (
        graph.quoter(chat_ref), top, analyse.decaler_ms(trou["avant"], 1))
    seuil, brut, suite, pages = analyse.epoch(trou["depuis"]), [], None, 0
    while pages < pages_max:
        pages += 1
        try:
            if suite:
                r = graph.obtenir(suite)
            else:
                try:
                    r = graph.obtenir(base + "&$select=" + CHAMPS_MESSAGE_CHAT)
                except graph.ErreurGraph as e:
                    if e.statut not in (400, 500):
                        raise
                    r = graph.obtenir(base)     # $select refusé sur ce chat : appel nu
        except graph.ErreurGraph as e:
            return brut, False, pages, e
        page, suite = r.get("value", []), r.get("@odata.nextLink")
        brut += [m for m in page if analyse.epoch(m.get("createdDateTime")) > seuil]
        # une page plus courte que demandé est la dernière (suite fantôme, voir `_lire_brut`)
        if not suite or len(page) < top or analyse.epoch(page[-1].get("createdDateTime")) <= seuil:
            return brut, True, pages, None
    return brut, False, pages, None


def _rattraper_chat(chat_ref, cur, pages_max, identite, sortie):
    """Lit une tranche de l'arriéré d'un chat -> (curseur suivant, pages lues, des messages ont-ils été lus ?). Une erreur
    passagère garde l'arriéré pour la passe suivante ; un refus (400, 403, 404) l'abandonne, et le dit."""
    trou = analyse.trou_chat(cur)
    brut, complet, pages, erreur = _lire_arriere_chat(chat_ref, trou, pages_max)
    sortie["messages"] += [m for m in (analyse.analyser_message_chat(b, chat_ref, identite) for b in brut) if m]
    reste = analyse.trou_apres_lecture(trou, brut, complet)
    if erreur is not None and not brut and erreur.statut in (400, 403, 404):
        sortie["avertissements"].append(i18n.t("msg.m365_connecteur.chat_backlog_dropped", chat=chat_ref[:14],
                                               since=trou["depuis"], before=trou["avant"], error=erreur))
        reste = None
    elif erreur is not None:
        sortie["avertissements"].append(i18n.t("msg.m365_connecteur.chat_reread_failed_next_pass",
                                               mark=MARQUE_ILLISIBLE, chat=chat_ref[:14], error=erreur))
    return list(cur[:2]) + ([reste] if reste else []), pages, bool(brut)


def _collecter_chats(curseurs, options, identite, sortie):
    elements, tronque = graph.pages("/me/chats?$expand=lastMessagePreview,members&$top=50", PAGES_CHATS_MAX)
    if tronque:
        sortie["avertissements"].append(i18n.t("msg.m365_connecteur.chats_truncated", pages=PAGES_CHATS_MAX))
    initiale = "chats" not in curseurs
    cur_chats = dict(curseurs.get("chats") or {})
    nouveaux = dict(cur_chats)
    par_id = {c["id"]: c for c in elements}
    illisibles, deja = set(), set()
    complet = bool(options.get("complet_chats"))
    for c in elements:
        lm = c.get("lastMessagePreview") or {}
        date = lm.get("createdDateTime")
        if not date:
            continue  # chat sans message
        cur = cur_chats.get(c["id"])
        if not initiale and not analyse.chat_a_bouge(date, cur):
            continue
        echec, coupure = False, None
        if initiale and complet:
            try:
                msgs = [analyse.analyser_message_chat(m, c["id"], identite) for m in _lire_brut(c["id"], None, 20)]
            except graph.ErreurGraph as e:
                if e.statut == 403:
                    illisibles.add(c["id"])
                else:
                    echec = True
                    sortie["avertissements"].append(i18n.t("msg.m365_connecteur.chat_reread_failed", mark=MARQUE_ILLISIBLE,
                                                           chat=c["id"][:14], error=e))
                msgs = [analyse.analyser_message_chat(lm, c["id"], identite)]
        elif initiale:
            msgs = [analyse.analyser_message_chat(lm, c["id"], identite)]
        else:
            if cur is None:     # chat inconnu : ses messages récents, pas son historique (aucun réveil pour du vieux)
                cur = [analyse.seuil_chat_inconnu(cur_chats) or analyse.il_y_a_jours(1, date), None]
            msgs, echec, coupure = _relire_chat_bouge(c["id"], cur, lm, identite, sortie, illisibles)
        msgs = [m for m in msgs if m]
        sortie["messages"] += msgs
        sortie["canaux"].append(analyse.analyser_canal(c, identite))
        nouveau_cur = analyse.curseur_avec_trou(analyse.curseur_chat_apres(cur, date, lm.get("id"), echec), cur, coupure)
        if nouveau_cur is None:
            nouveaux.pop(c["id"], None)
        else:
            nouveaux[c["id"]] = nouveau_cur
        deja.add(c["id"])

    def canal_de(ref):
        raw_chat = par_id.get(ref)
        if raw_chat is None:
            try:
                raw_chat = graph.obtenir("/me/chats/%s?$expand=members" % graph.quoter(ref))
            except graph.ErreurGraph:
                raw_chat = {"id": ref}
        return analyse.analyser_canal(raw_chat, identite)

    # chats chauds (mode conversation) : toujours relus, même si l'aperçu n'a pas bougé
    for ref in options.get("chats_chauds") or []:
        if ref in deja:
            continue
        cur, coupure = nouveaux.get(ref), []
        try:
            brut = _lire_brut(ref, cur[0] if cur else None, 20, sortie["avertissements"], coupure)
        except graph.ErreurGraph as e:
            if e.statut == 403:
                illisibles.add(ref)
            else:
                sortie["avertissements"].append(i18n.t("msg.m365_connecteur.hot_chat_unreadable", mark=MARQUE_ILLISIBLE, chat=ref[:14],
                                                                error=e))
            continue
        if not brut:
            continue
        sortie["messages"] += [m for m in (analyse.analyser_message_chat(b, ref, identite) for b in brut) if m]
        derniere = brut[-1]
        nouveaux[ref] = analyse.curseur_avec_trou([derniere.get("createdDateTime"), derniere.get("id")], cur,
                                                  (coupure or [None])[0])
        deja.add(ref)
        sortie["canaux"].append(canal_de(ref))
    # arriéré des passes précédentes (celui ouvert à cette passe attend la suivante), borné sur toute la passe
    budget = PAGES_ARRIERE_CHATS_MAX
    for ref in [r for r, c in nouveaux.items() if analyse.trou_chat(c)
                and analyse.trou_chat(c) == analyse.trou_chat(cur_chats.get(r))]:
        if budget <= 0 or graph.STATS["par_statut"].get(429):
            break
        # remis en fin de liste : à la passe suivante, les autres passent d'abord
        cur, pages, lus = _rattraper_chat(ref, nouveaux.pop(ref), min(budget, PAGES_MESSAGES_CHAT_MAX), identite, sortie)
        nouveaux[ref] = cur
        budget -= pages
        if lus and ref not in deja:
            sortie["canaux"].append(canal_de(ref))
    sortie["curseurs"]["chats"] = nouveaux
    _relire_reactions(options, identite, sortie, illisibles)
    if illisibles:
        sortie["avertissements"].append(i18n.t("msg.m365_connecteur.chats_unreadable_403", n=len(illisibles)))
    return initiale


LIMITE_REACTIONS_403 = "m365_reactions_403:"


def _relire_reactions(options, identite, sortie, illisibles=None):
    """relit les `TOP_REACTIONS` derniers messages des chats `options["reactions_a_relire"]` (choisis et bornés
    par l'appelant), pour leurs réactions seulement (aucun message rendu : la collecte normale s'en charge). Un appel par
    chat ; un 403 est signalé une seule fois dans `limites_signalees` et ignoré ensuite, un 404 est compté avec les chats
    illisibles sans réveil santé ; arrêt au premier 429 (la passe recule) ou autre erreur. Rend dans
    `sortie["reactions"]` : [{"canal_ref", "messages": [{"ref_message", "reactions"}]}]."""
    limites = sortie.setdefault("curseurs", {}).setdefault("limites_signalees", [])
    for ref in options.get("reactions_a_relire") or []:
        if graph.STATS["par_statut"].get(429):      # Microsoft limite déjà cette passe : on n'insiste pas
            break
        cle_403 = LIMITE_REACTIONS_403 + ref
        if cle_403 in limites:
            continue
        try:
            brut = _lire_brut(ref, None, TOP_REACTIONS)
        except graph.ErreurGraph as e:
            if e.statut == 403:
                limites.append(cle_403)
                sortie["avertissements"].append(i18n.t("msg.m365_connecteur.reactions_not_reread", chat=ref[:14], error=e))
                continue
            if e.statut == 404:
                if illisibles is not None:
                    illisibles.add(ref)
                else:
                    sortie["avertissements"].append(i18n.t("msg.m365_connecteur.chats_unreadable_403", n=1))
                sortie.setdefault("reactions_ignorees", []).append(ref)
                continue
            sortie["avertissements"].append(i18n.t("msg.m365_connecteur.reactions_not_reread", chat=ref[:14], error=e))
            break
        sortie["reactions"].append({"canal_ref": ref, "messages": [
            {"ref_message": b.get("id"), "reactions": analyse.reactions_message(b.get("reactions") or [], identite)}
            for b in brut if b.get("id")]})


def _ref_courte_canal_equipe(team_id, channel_id):
    """Short token without whitespace for health warnings (`MARQUE_ILLISIBLE`)."""
    return "%s/%s" % (str(team_id or "")[:8], str(channel_id or "")[:14])


def _lire_pages_canal(base, canal_court, apres_iso, top, max_pages, activite_fn,
                      avertissements=None, message_id=None):
    """Follow Graph team-channel pages (root messages or replies) up to `max_pages`, stopping once
    activity drops to `apres_iso`, on HTTP 429, or on 5xx on page 2+ (with warning). Warns explicitly
    when `max_pages` is reached with older items still unread."""
    r = graph.obtenir(base)
    page = list(r.get("value", []))
    brut = list(page)
    suite, pages = r.get("@odata.nextLink"), 1
    seuil = analyse.epoch(apres_iso) if apres_iso else None
    while seuil is not None and suite and len(page) >= top and \
            not graph.STATS["par_statut"].get(429) and \
            all(activite_fn(m) > seuil for m in page[-1:]):
        if pages >= max_pages:
            if avertissements is not None:
                if message_id:
                    avertissements.append(i18n.t("msg.m365_connecteur.team_channel_replies_too_many",
                                                 channel=canal_court, message=str(message_id)[:14], n=len(brut)))
                else:
                    avertissements.append(i18n.t("msg.m365_connecteur.team_channel_too_many",
                                                 channel=canal_court, n=len(brut)))
            break
        try:
            r = graph.obtenir(suite)
        except graph.ErreurGraph as e:
            if e.statut == 429 or not (e.statut or 0) >= 500:
                raise
            if avertissements is not None:
                avertissements.append(i18n.t("msg.m365_connecteur.team_channel_page_unreadable",
                                             channel=canal_court, page=pages + 1, error=e, n=len(brut)))
            break
        page = list(r.get("value", []))
        brut += page
        suite, pages = r.get("@odata.nextLink"), pages + 1
    if seuil is not None:
        brut = [m for m in brut if activite_fn(m) > seuil]
    brut.sort(key=lambda m: analyse.epoch(m.get("createdDateTime")))
    return brut


def _lire_brut_canal(team_id, channel_id, apres_iso=None, top=50, max_pages=PAGES_MESSAGES_CANAL_MAX, avertissements=None):
    """Root Graph messages of a Teams channel, oldest to newest, with activity strictly after `apres_iso`.
    Follows `@odata.nextLink` up to `max_pages` while pages stay above `apres_iso` and no HTTP 429 occurred.
    Warns explicitly when `max_pages` is reached with older unread messages. A 5xx on page 2+ closes cleanly
    on what was already read (warning). 403/404/429/5xx on page 1 propagate."""
    top = min(max(top, 1), 50)
    base = "/teams/%s/channels/%s/messages?$top=%d" % (graph.quoter(team_id), graph.quoter(channel_id), top)
    return _lire_pages_canal(base, _ref_courte_canal_equipe(team_id, channel_id), apres_iso, top, max_pages,
                             analyse.activite_message_canal, avertissements=avertissements)


def _lire_reponses_canal(team_id, channel_id, message_id, apres_iso=None, top=50,
                         max_pages=PAGES_REPONSES_CANAL_MAX, avertissements=None):
    """Replies to a root Teams channel message, oldest to newest, created strictly after `apres_iso`.
    Warns explicitly when `max_pages` is reached with older unread replies."""
    top = min(max(top, 1), 50)
    base = "/teams/%s/channels/%s/messages/%s/replies?$top=%d" % (
        graph.quoter(team_id), graph.quoter(channel_id), graph.quoter(message_id), top)
    return _lire_pages_canal(base, _ref_courte_canal_equipe(team_id, channel_id), apres_iso, top, max_pages,
                             lambda m: analyse.epoch(m.get("createdDateTime")),
                             avertissements=avertissements, message_id=message_id)


def _attente_canaux_equipe_apres_429(retry_after_s, intervalle_min):
    """Seconds to wait before the next team channel sweep after a 429-interrupted one (pure): the `Retry-After`
    asked by Graph when known, else `intervalle_min` minutes. 0 when neither (no pause)."""
    if retry_after_s is not None:
        attente = int(retry_after_s)
        if attente < retry_after_s:
            attente += 1
        return max(0, attente)
    return int(intervalle_min or 0) * 60


def _iso_apres_s(instant_iso, secondes):
    """ISO UTC `secondes` after `instant_iso` (pure)."""
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(analyse.epoch(instant_iso) + secondes))


def _equipes_a_partir_de(equipes, reprise_depuis):
    """Team list rotated so the team interrupted by a 429 (`reprise_depuis`, its id) comes first: its deferred
    channels are read before the others on the next sweep (pure). Unknown id: order unchanged."""
    if not reprise_depuis:
        return equipes
    for idx, equipe in enumerate(equipes):
        if equipe.get("id") == reprise_depuis:
            return equipes[idx:] + equipes[:idx]
    return equipes


def _nb_canaux_reports(canaux_eq, idx_c, illisibles, tid):
    """Exact number of the team's channels not yet read when the sweep stopped at `idx_c` (pure): channels
    without an id and those already marked 403/404 are not deferred."""
    n = 0
    for j in range(idx_c, len(canaux_eq)):
        cid = (canaux_eq[j] or {}).get("id")
        if cid and analyse.ref_canal_equipe(tid, cid) not in illisibles:
            n += 1
    return n


def _collecter_canaux_equipe(curseurs, options, identite, sortie):
    """Read-only collection of Teams team channels (standard, private, shared) from `/me/joinedTeams`.
    - Per-channel cursor in `curseurs["canaux_equipe"]["{team_id}/{channel_id}"] = [date_raw, msg_id]`.
    - First pass bounded to `jours_canaux_equipe` days (default 14).
    - 403/404 skipped and counted in warnings; 5xx/network recorded with `MARQUE_ILLISIBLE` (health).
    - HTTP 429 yields the rest of the pass cleanly without failing collection; partial cursors are kept,
      and if the initial pass is interrupted, `canaux_equipe_incomplet` keeps seeding active on next pass.
    - After a 429-interrupted sweep, `canaux_equipe_pause_jusqu_a` holds the next sweep back (the `Retry-After`
      when known, else `canaux_equipe_intervalle_min` minutes) and `canaux_equipe_reprise_depuis` (the team
      interrupted) is swept first, so deferred channels are read within a bounded number of sweeps; the warning
      counts deferred channels exactly for the teams listed, teams not reached are counted separately."""
    maintenant_iso = options.get("maintenant_iso") or time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    initiale = ("canaux_equipe" not in curseurs) or bool(curseurs.get("canaux_equipe_incomplet"))
    intervalle_min = int(options.get("canaux_equipe_intervalle_min") or 0)
    forcer = bool(options.get("forcer_canaux_equipe"))
    pause_jusqu_a = curseurs.get("canaux_equipe_pause_jusqu_a")
    if pause_jusqu_a and not forcer and analyse.epoch(maintenant_iso) < analyse.epoch(pause_jusqu_a):
        sortie["curseurs"]["canaux_equipe"] = dict(curseurs.get("canaux_equipe") or {})
        sortie["curseurs"]["canaux_equipe_le"] = curseurs.get("canaux_equipe_le")
        return initiale
    if intervalle_min > 0 and not initiale and not forcer:
        dernier_le = curseurs.get("canaux_equipe_le")
        if dernier_le and (analyse.epoch(maintenant_iso) - analyse.epoch(dernier_le)) < intervalle_min * 60:
            sortie["curseurs"]["canaux_equipe"] = dict(curseurs.get("canaux_equipe") or {})
            sortie["curseurs"]["canaux_equipe_le"] = dernier_le
            return False

    cur_canaux = dict(curseurs.get("canaux_equipe") or {})
    nouveaux = dict(cur_canaux)
    jours = int(options.get("jours_canaux_equipe", JOURS_CANAUX_EQUIPE_DEFAUT))
    fenetre_init = analyse.il_y_a_jours(jours, maintenant_iso)

    def _ceder_429(lus, restants, equipes_manquantes, retry_after_s=None, equipe_reprise=None):
        attente = _attente_canaux_equipe_apres_429(retry_after_s, intervalle_min)
        sortie["avertissements"].append(
            i18n.t("msg.m365_connecteur.team_channels_throttled_429",
                   read=lus, remaining=restants, equipes=equipes_manquantes))
        sortie["curseurs"]["canaux_equipe"] = nouveaux
        sortie["curseurs"]["canaux_equipe_pause_jusqu_a"] = (
            _iso_apres_s(maintenant_iso, attente) if attente > 0 else None)
        if equipe_reprise:
            sortie["curseurs"]["canaux_equipe_reprise_depuis"] = equipe_reprise
        else:
            sortie["curseurs"]["canaux_equipe_reprise_depuis"] = None
        if initiale:
            sortie["curseurs"]["canaux_equipe_incomplet"] = True
        return initiale

    resume_stocke = curseurs.get("canaux_equipe_reprise_depuis")
    if graph.STATS["par_statut"].get(429):
        return _ceder_429(0, "?", "?", retry_after_s=graph.STATS.get("retry_after_max") or None,
                          equipe_reprise=resume_stocke)
    try:
        equipes, tronque_eq = graph.pages("/me/joinedTeams", PAGES_EQUIPES_MAX)
    except graph.ErreurGraph as e:
        if e.statut == 429:
            return _ceder_429(0, "?", "?", retry_after_s=getattr(e, "retry_after", None),
                              equipe_reprise=resume_stocke)
        raise
    if tronque_eq:
        sortie["avertissements"].append(
            i18n.t("msg.m365_connecteur.team_channels_truncated", pages=PAGES_EQUIPES_MAX))
    equipes = _equipes_a_partir_de(equipes, resume_stocke)

    illisibles_403_404 = set()
    canaux_lus, interrompu_429 = 0, False
    restants, equipes_manquantes, retry_after_429, equipe_reprise = 0, 0, None, None
    for idx_eq, equipe in enumerate(equipes):
        tid = equipe.get("id")
        if not tid:
            continue
        equipe_reprise = tid
        if graph.STATS["par_statut"].get(429):
            interrompu_429 = True
            restants, equipes_manquantes = "?", len(equipes) - idx_eq
            break
        try:
            canaux_eq, tronque_c = graph.pages("/teams/%s/channels" % graph.quoter(tid), PAGES_CANAUX_EQUIPE_MAX)
        except graph.ErreurGraph as e:
            if e.statut == 429:
                interrompu_429 = True
                restants, equipes_manquantes = "?", len(equipes) - idx_eq
                retry_after_429 = getattr(e, "retry_after", None)
                break
            if e.statut in (403, 404):
                illisibles_403_404.add(tid)
                continue
            sortie["avertissements"].append(i18n.t("msg.m365_connecteur.team_channels_list_failed",
                                                   mark=MARQUE_ILLISIBLE, team=tid[:14], error=e))
            continue
        if tronque_c:
            sortie["avertissements"].append(
                i18n.t("msg.m365_connecteur.team_channels_truncated", pages=PAGES_CANAUX_EQUIPE_MAX))
        for idx_c, canal_raw in enumerate(canaux_eq):
            cid = canal_raw.get("id")
            if not cid:
                continue
            if graph.STATS["par_statut"].get(429):
                interrompu_429 = True
                restants = _nb_canaux_reports(canaux_eq, idx_c, illisibles_403_404, tid)
                equipes_manquantes = max(0, len(equipes) - idx_eq - 1)
                break
            canal_ref = analyse.ref_canal_equipe(tid, cid)
            cur = cur_canaux.get(canal_ref)
            apres_iso = cur[0] if cur else fenetre_init
            seuil = analyse.epoch(apres_iso)
            try:
                brut_racines = _lire_brut_canal(tid, cid, apres_iso=apres_iso, avertissements=sortie["avertissements"])
            except graph.ErreurGraph as e:
                if e.statut == 429:
                    interrompu_429 = True
                    restants = _nb_canaux_reports(canaux_eq, idx_c, illisibles_403_404, tid)
                    equipes_manquantes = max(0, len(equipes) - idx_eq - 1)
                    retry_after_429 = getattr(e, "retry_after", None)
                    break
                if e.statut in (403, 404):
                    illisibles_403_404.add(canal_ref)
                    continue
                sortie["avertissements"].append(i18n.t("msg.m365_connecteur.team_channel_reread_failed",
                                                       mark=MARQUE_ILLISIBLE,
                                                       channel=_ref_courte_canal_equipe(tid, cid), error=e))
                continue
            tous_bruts = list(brut_racines)
            reponses_par_parent = []
            canal_echoue = False
            for m in brut_racines:
                if m.get("messageType") not in (None, "message") or m.get("deletedDateTime") or m.get("isDeleted"):
                    continue
                mid = m.get("id")
                if not mid:
                    continue
                if graph.STATS["par_statut"].get(429):
                    interrompu_429, canal_echoue = True, True
                    break
                try:
                    reps = _lire_reponses_canal(tid, cid, mid, apres_iso=apres_iso,
                                                avertissements=sortie["avertissements"])
                except graph.ErreurGraph as e:
                    if e.statut == 429:
                        interrompu_429, canal_echoue = True, True
                        retry_after_429 = getattr(e, "retry_after", None)
                        break
                    if e.statut in (403, 404):
                        illisibles_403_404.add(canal_ref)
                        continue
                    sortie["avertissements"].append(i18n.t("msg.m365_connecteur.team_channel_reread_failed",
                                                           mark=MARQUE_ILLISIBLE,
                                                           channel=_ref_courte_canal_equipe(tid, cid), error=e))
                    canal_echoue = True
                    break
                tous_bruts += reps
                reponses_par_parent.append((mid, reps))
            if canal_echoue:
                if interrompu_429:
                    restants = _nb_canaux_reports(canaux_eq, idx_c, illisibles_403_404, tid)
                    equipes_manquantes = max(0, len(equipes) - idx_eq - 1)
                    break
                continue
            msgs = []
            for m in brut_racines:
                if analyse.epoch(m.get("createdDateTime")) > seuil:
                    am = analyse.analyser_message_chat(m, canal_ref, identite)
                    if am:
                        msgs.append(am)
            for parent_id, reps in reponses_par_parent:
                for rep in reps:
                    ar = analyse.analyser_message_chat(rep, canal_ref, identite, reply_to_id=parent_id)
                    if ar:
                        msgs.append(ar)
            sortie["canaux"].append(analyse.analyser_canal_equipe(equipe, canal_raw))
            if msgs:
                sortie["messages"] += msgs
            nouveau_cur = analyse.curseur_canal_equipe_apres(
                cur, tous_bruts, maintenant_iso=maintenant_iso if cur is None else None)
            if nouveau_cur is not None:
                nouveaux[canal_ref] = nouveau_cur
            canaux_lus += 1
        if interrompu_429:
            break

    if illisibles_403_404:
        sortie["avertissements"].append(
            i18n.t("msg.m365_connecteur.team_channels_unreadable_403_404", n=len(illisibles_403_404)))
    if interrompu_429:
        return _ceder_429(canaux_lus, restants, equipes_manquantes,
                          retry_after_s=retry_after_429, equipe_reprise=equipe_reprise)
    sortie["curseurs"]["canaux_equipe"] = nouveaux
    sortie["curseurs"]["canaux_equipe_le"] = maintenant_iso
    sortie["curseurs"].pop("canaux_equipe_incomplet", None)
    sortie["curseurs"]["canaux_equipe_pause_jusqu_a"] = None
    sortie["curseurs"]["canaux_equipe_reprise_depuis"] = None
    return initiale


def _collecter_notes(curseurs, options, identite, sortie):
    """Chats de notes du titulaire (`options["chats_notes"]`, ex. « 48:notes »), hors liste `/me/chats` : un appel Graph par
    chat (`lire_chat`), curseur propre `curseurs["notes"][ref]`. Section « initiale » tant que la clé `notes` manque
    du curseur (premier passage : tout est rendu, l'appelant l'enregistre `clos`, aucun réveil)."""
    refs = list(options.get("chats_notes") or [])
    if not refs:
        return False
    initiale = "notes" not in curseurs
    anciens = dict(curseurs.get("notes") or {})
    nouveaux = dict(anciens)
    for ref in refs:
        cur, coupure = anciens.get(ref), []
        try:
            brut = _lire_brut(ref, cur[0] if cur else None, 20, sortie["avertissements"], coupure)
        except graph.ErreurGraph as e:      # page 1 illisible : la section échoue (comme avant), le chat est nommé
            raise graph.ErreurGraph("%s %s : %s" % (MARQUE_ILLISIBLE, ref[:14], e), statut=e.statut,
                                    code=getattr(e, "code", None)) from e
        msgs = [m for m in (analyse.analyser_message_chat(b, ref, identite) for b in brut) if m]
        sortie["messages"] += msgs
        sortie["canaux"].append(analyse.canal_notes(ref))
        nouveau = analyse.curseur_avec_trou(analyse.curseur_notes_apres(cur, brut), cur, (coupure or [None])[0])
        if analyse.trou_chat(nouveau) and not coupure:      # arriéré d'une passe précédente
            nouveau, _, _ = _rattraper_chat(ref, nouveau, PAGES_MESSAGES_CHAT_MAX, identite, sortie)
        if nouveau is not None:
            nouveaux[ref] = nouveau
    sortie["curseurs"]["notes"] = nouveaux
    return initiale


def reinitialiser_statistiques():
    """Remet à zéro le compteur d'appels Graph du processus."""
    graph.reinitialiser_statistiques()


def statistiques():
    """Appels Graph depuis la dernière remise à zéro : {appels, par_statut, http_429, retry_after_max_s, attente_s}."""
    return graph.statistiques()


def collecter(curseurs, options=None):
    """Une passe de lecture. `options` : {"top_mails":25, "jours_agenda":14, "chats_chauds":[ref], "complet_chats":False,
    "chats_notes":[ref], "seulement_notes":False, "jours_canaux_equipe":14, "canaux_equipe_intervalle_min":0,
    "forcer_canaux_equipe":False}. `seulement_notes` (hors créneau) : ne lit QUE les chats de notes
    (un appel Graph par chat), les curseurs des autres sections sont conservés tels quels.

    Rend {"canaux","messages","evenements","curseurs","avertissements","premiere_passe","sections_initiales",
    "sections_en_echec"} :
    - `messages` : mails neufs (hors ids déjà vus), messages Teams neufs d'autrui ET du titulaire (`de_titulaire` les
      distingue ; l'orchestrateur décide des réveils), triés par `recu_le` ;
    - `canaux` : ceux des messages rendus (pas les ~500 chats à chaque passe) ;
    - `evenements` : TOUS ceux de la fenêtre, chacun avec `changement` = nouveau | modifie | inchange (champ
      ajouté au contrat) et `toute_journee` ;
    - `premiere_passe` : True si les curseurs sont vides ou si une section est initiale (tout est rendu, ne rien
      réveiller) ; `sections_initiales` précise lesquelles ;
    - une section qui échoue (hors authentification) ne fait pas échouer la collecte : `sections_en_echec` +
      `avertissements`, et son curseur est conservé. Si TOUTES échouent, ou si l'authentification est morte,
      `ErreurConnecteur` est levée (santé).
    Premier passage : pour les chats, seul le dernier message de chaque chat (l'aperçu) est rendu ;
    `complet_chats=True` relit en plus 20 messages par chat (1 appel par chat, ~500 : à éviter en routine).
    """
    curseurs = dict(curseurs or {})
    options = options or {}
    identite = moi()
    sortie = {"canaux": [], "messages": [], "evenements": [], "avertissements": [], "reactions": [],
               "curseurs": {"v": 1, "mails_vus": curseurs.get("mails_vus"),
                           "mails_reprise": curseurs.get("mails_reprise"),
                           "mails_indesirables": curseurs.get("mails_indesirables"), "chats": curseurs.get("chats"),
                           "canaux_equipe": curseurs.get("canaux_equipe"),
                           "canaux_equipe_le": curseurs.get("canaux_equipe_le"),
                           "canaux_equipe_pause_jusqu_a": curseurs.get("canaux_equipe_pause_jusqu_a"),
                           "canaux_equipe_reprise_depuis": curseurs.get("canaux_equipe_reprise_depuis"),
                           "agenda": curseurs.get("agenda"), "notes": curseurs.get("notes"),
                           "limites_signalees": list(curseurs.get("limites_signalees") or [])},
              "sections_initiales": [], "sections_en_echec": []}
    if curseurs.get("canaux_equipe_incomplet"):
        sortie["curseurs"]["canaux_equipe_incomplet"] = True
    erreurs = []
    sections = [("mails", lambda: _collecter_mails(curseurs, options, identite, sortie)),
                ("agenda", lambda: _collecter_agenda(curseurs, options, sortie)),
                ("chats", lambda: _collecter_chats(curseurs, options, identite, sortie)),
                ("canaux_equipe", lambda: _collecter_canaux_equipe(curseurs, options, identite, sortie)),
                ("notes", lambda: _collecter_notes(curseurs, options, identite, sortie))]
    if options.get("seulement_notes"):
        sections = [x for x in sections if x[0] == "notes"]
    elif options.get("seulement_teams"):        # passe Teams (chats + canaux d'équipe + chat de notes), ni mails ni agenda
        sections = [x for x in sections if x[0] in ("chats", "canaux_equipe", "notes")]
        if not options.get("chats_notes"):
            sections = [x for x in sections if x[0] != "notes"]
    elif options.get("sans_teams"):             # passe mails + agenda (Teams a sa propre passe)
        sections = [x for x in sections if x[0] in ("mails", "agenda")]
    elif not options.get("chats_notes"):
        sections = [x for x in sections if x[0] != "notes"]
    for nom, fonction in sections:
        avant = {k: list(v) for k, v in sortie.items() if isinstance(v, list)}
        try:
            if fonction():
                sortie["sections_initiales"].append(nom)
        except auth.ErreurAuth:
            raise
        except ErreurConnecteur as e:
            erreurs.append(e)
            sortie["sections_en_echec"].append(nom)
            sortie["avertissements"].append("%s : %s" % (nom, e))
            for k, v in avant.items():  # rien de partiel d'une section en échec
                if k not in ("avertissements", "sections_en_echec", "sections_initiales"):
                    sortie[k] = v
    if erreurs and len(erreurs) == len(sections):
        raise erreurs[0]
    cur = sortie["curseurs"]
    for cle in ("mails_vus", "mails_reprise", "mails_indesirables", "chats", "canaux_equipe", "canaux_equipe_le",
                "agenda", "notes"):
        if cur[cle] is None:
            del cur[cle]  # section jamais réussie : reste « initiale »
    sortie["messages"].sort(key=lambda m: analyse.epoch(m["recu_le"]))
    # un canal par ref
    uniques = {}
    for c in sortie["canaux"]:
        uniques.setdefault(c["ref"], c)
    sortie["canaux"] = list(uniques.values())
    sortie["premiere_passe"] = (not curseurs) or bool(sortie["sections_initiales"])
    return sortie


# ---- ÉCRITURES (appelées par `services` après regles.controler_envoi ; jamais par un test) ----------------

def relire_images_postees(chat_id, ref_message):
    """LECTURE après l'envoi (visum#113) : le nombre d'images hébergées du message posté
    (`GET /chats/{chat}/messages/{id}/hostedContents`), ou None si la relecture échoue. Jamais d'écriture, jamais de renvoi."""
    if not ref_message:
        return None
    try:
        elements, _ = graph.pages("/chats/%s/messages/%s/hostedContents" % (graph.quoter(chat_id),
                                                                           graph.quoter(str(ref_message))), max_pages=3)
    except Exception:       # noqa: BLE001 : la relecture est indicative ; son échec se signale, l'envoi est fait
        return None
    return len(elements)


def _poster_message(chat_id, contenu, html=True, images=()):
    """POST du message (un seul), puis, s'il porte des images, la relecture de ses images hébergées. Rend
    {"ref_message", "http"} (+ "images_hebergees" quand des images sont parties)."""
    statut, r = graph.poster("/chats/%s/messages" % graph.quoter(chat_id), analyse.corps_message_chat(contenu, html, images))
    sortie = {"ref_message": r.get("id") if isinstance(r, dict) else None, "http": statut}
    if images:
        sortie["images_hebergees"] = relire_images_postees(chat_id, sortie["ref_message"])
    return sortie


def envoyer_chat(chat_ref, contenu, html=True, *, autorisation=None, images=()):
    """ÉCRITURE : poste un message dans un chat Teams au nom du titulaire. `html=True` : `contenu` est du HTML déjà
    prêt, envoyé tel quel ; `html=False` : texte brut, converti (échappé, sauts de ligne, listes `- `).
    `images` (visum#113) : [{"id_temporaire", "mime", "contenu"}] dans `hostedContents` du même POST ; le message posté
    est ensuite relu (`images_hebergees`).
    `autorisation` : obligatoire, issue d'un pre-flight confirmé, pour ce canal ; sinon `ErreurAutorisation`.
    Rend {"ref_message": id Graph du message créé (champ `id` de la réponse) ou None, "http": statut}."""
    base.exiger_autorisation(autorisation, "message", chat_ref)
    return _poster_message(chat_ref, contenu, html, images)


def envoyer_nouveau_chat(ref_pseudo, cible, contenu_html, *, autorisation=None, images=()):
    """ÉCRITURE : premier message à une personne sans chat à deux connu. Trois temps, au moment de l'envoi
    seulement :
    1. `POST /chats` oneOnOne (titulaire + `cible["utilisateur"]`, id AAD ou UPN) : Graph rend le chat existant s'il y en a un
       (jamais de doublon). Un échec ou un délai ici est CERTAIN pour le message (rien n'est posté) ;
    2. membres relus (`GET /chats/{id}/members`) et comparés (`noyau.chat.ecart_membres`) : un écart = `ErreurMembresEcart`,
       rien n'est posté ;
    3. `POST /chats/{id}/messages` : comme `envoyer_chat` (incertain sur 5xx ou délai, jamais rejoué) ; l'exception porte alors
       `chat_id`, pour que la base retrouve le chat.
    `autorisation` : pre-flight d'action `message` pour le canal pseudo `ref_pseudo` (`chat-nouveau:<personne>`).
    Rend {"chat_id", "ref_message", "http", "http_creation", "membres"}."""
    from ...noyau import chat as chatpur
    base.exiger_autorisation(autorisation, "message", ref_pseudo)
    identite = moi()
    try:
        corps = analyse.corps_creation_chat_1a1(identite.get("compte_id"), (cible or {}).get("utilisateur"))
    except ValueError as e:
        raise ErreurConnecteur(str(e))
    try:
        statut_creation, r = graph.poster("/chats", corps)
    except graph.ErreurEnvoiIncertain as e:
        # le chat a peut-être été créé, mais AUCUN message n'est parti : certain pour l'envoi (un nouvel essai rendra le chat)
        raise ErreurConnecteur(i18n.t("msg.m365_connecteur.chat_creation_unknown", detail=e))
    chat_id = r.get("id") if isinstance(r, dict) else None
    if not chat_id:
        raise ErreurConnecteur(i18n.t("msg.m365_connecteur.chat_creation_no_id", status=statut_creation))
    if r.get("chatType") not in (None, "oneOnOne"):
        raise ErreurMembresEcart(i18n.t("msg.m365_connecteur.chat_not_one_on_one", chat=chat_id, type=r.get("chatType")),
                                 chat_id, ["type %s" % r.get("chatType")])
    try:
        membres = membres_chat(chat_id)
    except ErreurConnecteur as e:
        raise ErreurConnecteur(i18n.t("msg.m365_connecteur.chat_members_not_reread", detail=e))
    ecarts = chatpur.ecart_membres(membres, identite, cible)
    if ecarts:
        raise ErreurMembresEcart(i18n.t("msg.m365_connecteur.chat_members_unexpected", chat=chat_id, gaps=i18n.sep_liste().join(ecarts)),
                                 chat_id, ecarts)
    try:
        poste = _poster_message(chat_id, contenu_html, True, images)
    except Exception as e:
        e.chat_id = chat_id
        raise
    return dict(poste, chat_id=chat_id, http_creation=statut_creation, membres=membres)


class ErreurGroupeIncertain(graph.ErreurEnvoiIncertain):
    """Création d'une discussion à plusieurs d'issue inconnue (délai, 5xx, réponse sans identifiant) : un groupe a PEUT-ÊTRE été
    créé, aucun message n'est parti. Incertain pour l'envoi : la réservation est gardée, un nouvel essai créerait un second
    groupe (Graph ne réutilise pas un groupe) ; vérifier Teams puis `envoi resoudre`."""


def envoyer_nouveau_groupe(ref_pseudo, cibles, contenu_html, *, sujet=None, chat_id=None, autorisation=None, images=()):
    """ÉCRITURE : premier message dans une NOUVELLE discussion Teams à plusieurs. Au moment de l'envoi seulement :
    1. `POST /chats` `chatType: group` (titulaire + chaque `cibles[i]["utilisateur"]`, tous owner, `topic` = `sujet` s'il est
       donné). Graph crée un nouveau chat À CHAQUE appel : un délai, un 5xx ou une réponse sans identifiant est INCERTAIN
       (`ErreurGroupeIncertain`, jamais rejoué) ; un refus 4xx est certain (rien n'est créé). `chat_id` donné (groupe déjà créé
       par un essai précédent, resté sans message) : pas de création, on passe à 2 ;
    2. le chat rendu doit être `group` et ses membres relus (`GET /chats/{id}/members`) EXACTEMENT le titulaire et les cibles
       (`noyau.chat.ecart_membres_groupe`) : sinon `ErreurMembresEcart`, rien n'est posté ;
    3. `POST /chats/{id}/messages` : comme `envoyer_chat` (incertain sur 5xx ou délai, jamais rejoué).
    Toute exception levée après la création porte `chat_id` (le groupe existe : la base le retient pour ne pas en créer un autre).
    `autorisation` : pre-flight d'action `message` pour le canal pseudo `ref_pseudo` (`chat-groupe-nouveau:<ids>`).
    Rend {"chat_id", "ref_message", "http", "http_creation", "membres", "cree"}."""
    from ...noyau import chat as chatpur
    base.exiger_autorisation(autorisation, "message", ref_pseudo)
    identite = moi()
    statut_creation, cree = None, False
    if not chat_id:
        try:
            corps = analyse.corps_creation_chat_groupe(identite.get("compte_id"), [c.get("utilisateur") for c in cibles or []],
                                                       sujet)
        except ValueError as e:
            raise ErreurConnecteur(str(e))
        try:
            statut_creation, r = graph.poster("/chats", corps)
        except graph.ErreurEnvoiIncertain as e:
            raise ErreurGroupeIncertain(i18n.t("msg.m365_connecteur.group_creation_unknown", detail=e),
                                        statut=getattr(e, "statut", None))
        chat_id = r.get("id") if isinstance(r, dict) else None
        if not chat_id:
            raise ErreurGroupeIncertain(i18n.t("msg.m365_connecteur.group_creation_no_id", status=statut_creation))
        cree = True
        if r.get("chatType") not in (None, "group"):
            raise ErreurMembresEcart(i18n.t("msg.m365_connecteur.chat_not_group", chat=chat_id, type=r.get("chatType")),
                                     chat_id, ["type %s" % r.get("chatType")])
    try:
        membres = membres_chat(chat_id)
    except ErreurConnecteur as e:
        err = ErreurConnecteur(i18n.t("msg.m365_connecteur.group_members_not_reread", chat=chat_id, detail=e))
        err.chat_id = chat_id
        raise err
    ecarts = chatpur.ecart_membres_groupe(membres, identite, cibles)
    if ecarts:
        raise ErreurMembresEcart(i18n.t("msg.m365_connecteur.group_members_unexpected", chat=chat_id, gaps=i18n.sep_liste().join(ecarts)),
                                 chat_id, ecarts)
    try:
        poste = _poster_message(chat_id, contenu_html, True, images)
    except Exception as e:
        e.chat_id = chat_id
        raise
    return dict(poste, chat_id=chat_id, http_creation=statut_creation, membres=membres, cree=cree)


def reagir(chat_ref, ref_message, reaction, retirer=False, *, autorisation=None):
    """ÉCRITURE : pose (ou retire) une réaction Teams sur un message de chat, au nom du titulaire.
    `POST /chats/{chat}/messages/{message}/setReaction` (ou `unsetReaction`), corps `{"reactionType": …}`, 204 sans
    corps. Chemin `/chats/...` : sous `/me/chats/...` Graph répond 404 (mesuré le 16/10). Jamais rejouée sur 5xx ni
    délai dépassé (`ErreurEnvoiIncertain`, comme `graph.poster`). `reaction` : voir `analyse.valider_reaction`.
    `autorisation` : obligatoire (pre-flight d'action `reaction`, ce canal). Rend {"http": statut}."""
    base.exiger_autorisation(autorisation, "reaction", chat_ref)
    try:
        valeur = analyse.valider_reaction(reaction)
    except ValueError as e:
        raise ErreurConnecteur(str(e))
    statut, _ = graph.poster("/chats/%s/messages/%s/%s" % (graph.quoter(chat_ref), graph.quoter(str(ref_message)),
                                                          "unsetReaction" if retirer else "setReaction"),
                             analyse.corps_reaction(valeur))
    return {"http": statut}


def valider_reaction(texte):
    """Voir `analyse.valider_reaction` (ValueError si la réaction n'est pas valable)."""
    return analyse.valider_reaction(texte)


def envoyer_mail_titulaire(sujet, texte, *, autorisation=None):
    """ÉCRITURE : un mail en texte brut au titulaire SEUL (l'adresse est celle du compte), copie en éléments envoyés.
    `autorisation` : obligatoire (pre-flight d'action `mail`)."""
    base.exiger_autorisation(autorisation, "mail")
    adresse = moi().get("mail")
    if not adresse:
        raise ErreurConnecteur(i18n.t("msg.m365_connecteur.account_address_not_found"))
    statut, _ = graph.poster("/me/sendMail", analyse.corps_mail(sujet, texte, adresse))
    return {"http": statut}


# ---- ÉCRITURES DE MAIL (lot N19) : transférer, répondre, créer ------------------------------
# Prudence extrême sur les destinataires :
# 1. brouillon créé par Graph (`createForward`, `createReply` — jamais `createReplyAll` — ou `POST /me/messages`), avec
#    `toRecipients`, `ccRecipients` ET `bccRecipients` posés explicitement (la liste déclarée, vide si aucune) : rien n'est
#    hérité de l'origine ;
# 2. pièces locales ajoutées (`POST /me/messages/{brouillon}/attachments`, fileAttachment) ;
# 3. brouillon RELU (`GET /me/messages/{brouillon}?$select=toRecipients,ccRecipients,bccRecipients,subject,hasAttachments`
#    et `/attachments?$select=name,size,isInline`) et comparé à la déclaration : tout écart de destinataires ou de pièces, ou
#    une relecture impossible = AUCUN envoi, brouillon supprimé (échec CERTAIN : `ErreurDestinatairesEcart`,
#    `ErreurPiecesEcart`, `ErreurBrouillon`) ;
# 4. `POST /me/messages/{brouillon}/send`. Un échec ou délai à cette étape est INCERTAIN (`ErreurEnvoiIncertain`) : le brouillon
#    n'est PAS supprimé (le mail peut être parti). Aucun POST n'est rejoué sur 5xx / délai.

def _supprimer_brouillon(brouillon_id):
    """Tentative unique, sans rejeu. Rend True si le brouillon est supprimé."""
    if not brouillon_id:
        return None
    try:
        graph.supprimer("/me/messages/%s" % graph.quoter(brouillon_id))
        return True
    except Exception:       # noqa: BLE001 : la suppression est un nettoyage, jamais une raison d'envoyer
        return False


def _avant_envoi(brouillon_id, fn):
    """Exécute une étape d'avant l'envoi : toute erreur est un échec CERTAIN (rien n'est parti) ; le brouillon est supprimé."""
    try:
        return fn()
    except (base.ErreurBrouillon, base.ErreurAutorisation):
        raise
    except Exception as e:      # noqa: BLE001
        sup = _supprimer_brouillon(brouillon_id)
        raise base.ErreurBrouillon(i18n.t("msg.m365_connecteur.failed_before_send", type=type(e).__name__, detail=str(e)[:200],
                                          note="" if brouillon_id else i18n.t("msg.m365_connecteur.draft_may_remain")),
            brouillon_id=brouillon_id, brouillon_supprime=sup) from e


def _controle_entrees(to, cc, pieces, interdits, bcc=()):
    attendus = {"to": [], "cc": [], "bcc": []}
    for role, liste in (("to", to), ("cc", cc), ("bcc", bcc)):
        for a in liste or []:
            n = mailpur.normaliser_adresse(a)
            if n is None:
                raise ErreurConnecteur(i18n.t("msg.connecteurs.unreadable_address", address=repr(a)))
            if n not in attendus[role]:
                attendus[role].append(n)
    if not attendus["to"]:
        raise ErreurConnecteur(i18n.t("msg.connecteurs.no_primary_recipient"))
    noirs = mailpur.liste_noire(attendus, interdits or ())
    if noirs:
        raise ErreurConnecteur(i18n.t("msg.connecteurs.blacklisted_recipient", addresses=", ".join(t["adresse"] for t in noirs)))
    total = 0
    for p in pieces or []:
        if len(p["contenu"]) > mailpur.PIECE_MAX:
            raise ErreurConnecteur(i18n.t("msg.connecteurs.attachment_too_large", name=p["nom"]))
        total += len(p["contenu"])
    if total > mailpur.PIECES_TOTAL_MAX:
        raise ErreurConnecteur(i18n.t("msg.connecteurs.attachments_too_large_total"))
    return attendus


def _joindre(bid, p):
    """Joint UNE pièce locale au brouillon `bid` (déjà « quoté ») : en un POST jusqu'à 3 Mo, sinon par session d'envoi
    (`createUploadSession`, morceaux de ~3,9 Mo en `PUT` vers l'`uploadUrl`, comme Outlook ;). Toute erreur est un
    échec CERTAIN d'avant l'envoi (`_avant_envoi` supprime le brouillon)."""
    contenu = p["contenu"]
    if p.get("cid") or not mailpur.par_session(len(contenu)):      # une image en ligne : toujours en un POST (IMAGE_MAX)
        return graph.poster("/me/messages/%s/attachments" % bid, analyse.corps_piece(p["nom"], contenu, p.get("mime"),
                                                                                    p.get("cid")))
    _, session = graph.poster("/me/messages/%s/attachments/createUploadSession" % bid,
                              analyse.corps_session_piece(p["nom"], len(contenu), p.get("mime")))
    url = (session or {}).get("uploadUrl")
    if not url:
        raise ErreurConnecteur(i18n.t("msg.m365_connecteur.no_upload_url", name=p["nom"]))
    statut = None
    for debut, fin in mailpur.morceaux(len(contenu)):
        statut, _ = graph.televerser_morceau(url, contenu, debut, fin, len(contenu))
    # le dernier morceau rend 201 (200 avant) ; la relecture du brouillon (nom, taille) reste le juge : pièce incomplète = aucun envoi
    return statut


def _etat_brouillon(supprime):
    return i18n.t("msg.m365_connecteur.draft_deleted") if supprime else i18n.t("msg.m365_connecteur.draft_delete_manually")


def _verifier_et_envoyer(brouillon_id, attendus, pieces, pieces_origine):
    """Ajoute les pièces locales, RELIT le brouillon, le compare à la déclaration, puis l'envoie. Voir le bloc ci-dessus."""
    bid = graph.quoter(brouillon_id)
    for p in pieces or []:
        _avant_envoi(brouillon_id, lambda p=p: _joindre(bid, p))
    try:
        raw = graph.obtenir("/me/messages/%s?$select=toRecipients,ccRecipients,bccRecipients,subject,hasAttachments" % bid)
        # `contentId` only exists on `fileAttachment`: Graph refuses it in a `$select` on `attachment` (HTTP 400).
        elements, _ = graph.pages("/me/messages/%s/attachments?$select=id,name,size,isInline" % bid, max_pages=3)
        if any(p.get("cid") for p in pieces or []):     # visum#77: read the cid of each inline attachment
            for a in elements:
                if a.get("isInline") and a.get("id"):
                    a["contentId"] = graph.obtenir("/me/messages/%s/attachments/%s" % (bid, graph.quoter(a["id"]))
                                                   ).get("contentId")
    except Exception as e:      # noqa: BLE001 : relecture impossible = fail closed
        sup = _supprimer_brouillon(brouillon_id)
        raise base.ErreurBrouillon(i18n.t("msg.m365_connecteur.draft_not_reread", type=type(e).__name__, detail=str(e)[:160],
                                          draft=_etat_brouillon(sup)),
            brouillon_id=brouillon_id, brouillon_supprime=sup) from e
    reels = analyse.destinataires_brouillon(raw)
    cmp_ = mailpur.comparer_destinataires(attendus, reels)
    if not cmp_["ok"]:
        sup = _supprimer_brouillon(brouillon_id)
        raise base.ErreurDestinatairesEcart(
            i18n.t("msg.m365_connecteur.draft_recipients_differ", draft=_etat_brouillon(sup),
                   gaps=mailpur.libelle_ecart(attendus, reels)),
            attendus, reels, cmp_["ecarts"], brouillon_id=brouillon_id, brouillon_supprime=sup)
    annoncees = [{"nom": p["nom"], "taille": len(p["contenu"])} for p in pieces or [] if not p.get("cid")] + \
        list(pieces_origine or [])
    vues = analyse.pieces_brouillon(elements)
    cmp_p = mailpur.comparer_pieces(annoncees, vues)
    cmp_i = mailpur.comparer_images([{"nom": p["nom"], "cid": p["cid"], "taille": len(p["contenu"])}
                                     for p in pieces or [] if p.get("cid")], analyse.images_brouillon(elements))
    cmp_p = {"ok": cmp_p["ok"] and cmp_i["ok"], "ecarts": cmp_p["ecarts"] + cmp_i["ecarts"]}     # visum#77
    if not cmp_p["ok"]:
        sup = _supprimer_brouillon(brouillon_id)
        raise base.ErreurPiecesEcart(i18n.t("msg.m365_connecteur.draft_attachments_differ", draft=_etat_brouillon(sup),
                                            gaps=i18n.sep_liste().join(cmp_p["ecarts"])),
            cmp_p["ecarts"], brouillon_id=brouillon_id, brouillon_supprime=sup)
    try:
        statut, _ = graph.poster("/me/messages/%s/send" % bid, {})
    except graph.ErreurEnvoiIncertain:
        raise                   # incertain : le brouillon reste (il a pu partir)
    except ErreurConnecteur as e:
        sup = _supprimer_brouillon(brouillon_id)    # refus certain (4xx) ou échec avant l'envoi
        raise base.ErreurBrouillon(i18n.t("msg.m365_connecteur.send_refused", detail=str(e)[:200]), brouillon_id=brouillon_id,
                                   brouillon_supprime=sup) from e
    return {"http": statut, "ref_message": brouillon_id, "brouillon_id": brouillon_id,
            "verification": {"destinataires": reels, "pieces": vues, "sujet": raw.get("subject")}}


def _canal_mail(operation):
    return "mail:%s" % operation


def transferer_mail(ref_message, to, cc, commentaire_html, objet=None, *, autorisation=None, pieces=(),
                    pieces_origine=(), interdits=(), bcc=()):
    """ÉCRITURE : transfère un mail reçu (`createForward`, `message` = to / cc / bcc explicites + objet, `comment` = notre HTML
    au-dessus du fil d'origine ; les pièces d'origine sont reprises par Graph), ajoute `pieces` ({"nom","mime","contenu"}),
    relit le brouillon, vérifie, envoie. `pieces_origine` : [{"nom","taille"}] annoncées par `lister_pieces` (attendues dans
    le brouillon). `autorisation` : pre-flight d'action `mail`, canal `mail:transferer`. Rend {"http","brouillon_id","verification"}."""
    base.exiger_autorisation(autorisation, "mail", _canal_mail("transferer"))
    attendus = _controle_entrees(to, cc, pieces, interdits, bcc)
    _, r = _avant_envoi(None, lambda: graph.poster("/me/messages/%s/createForward" % graph.quoter(ref_message),
                                                    analyse.corps_forward(attendus["to"], attendus["cc"], commentaire_html, objet,
                                                                          attendus["bcc"])))
    bid = (r or {}).get("id")
    if not bid:
        raise base.ErreurBrouillon(i18n.t("msg.m365_connecteur.no_draft_id", call="createForward"))
    return _verifier_et_envoyer(bid, attendus, pieces, pieces_origine)


def repondre_mail(ref_message, to_supplementaires, cc, commentaire_html, objet=None, *, autorisation=None, pieces=(),
                  interdits=(), bcc=()):
    """ÉCRITURE : répond par mail (`createReply`, jamais `createReplyAll`) à `to_supplementaires` + `cc` EXACTEMENT (rien n'est
    repris des destinataires d'origine), objet modifiable. Même relecture et même envoi que `transferer_mail`."""
    base.exiger_autorisation(autorisation, "mail", _canal_mail("repondre"))
    attendus = _controle_entrees(to_supplementaires, cc, pieces, interdits, bcc)
    _, r = _avant_envoi(None, lambda: graph.poster("/me/messages/%s/createReply" % graph.quoter(ref_message),
                                                    analyse.corps_reply(attendus["to"], attendus["cc"], commentaire_html, objet,
                                                                        attendus["bcc"])))
    bid = (r or {}).get("id")
    if not bid:
        raise base.ErreurBrouillon(i18n.t("msg.m365_connecteur.no_draft_id", call="createReply"))
    return _verifier_et_envoyer(bid, attendus, pieces, ())


def creer_mail(to, cc, objet, corps_html, *, autorisation=None, pieces=(), interdits=(), bcc=()):
    """ÉCRITURE : un NOUVEAU mail. Brouillon (`POST /me/messages`), pièces, relecture, envoi (jamais `sendMail` direct : la
    même vérification s'applique)."""
    base.exiger_autorisation(autorisation, "mail", _canal_mail("creer"))
    attendus = _controle_entrees(to, cc, pieces, interdits, bcc)
    _, r = _avant_envoi(None, lambda: graph.poster("/me/messages", analyse.corps_brouillon(attendus["to"], attendus["cc"], objet,
                                                                                      corps_html, attendus["bcc"])))
    bid = (r or {}).get("id")
    if not bid:
        raise base.ErreurBrouillon(i18n.t("msg.m365_connecteur.draft_creation_no_id"))
    return _verifier_et_envoyer(bid, attendus, pieces, ())


# ---- ÉCRITURES D'AGENDA (lot N10) : gardées comme `envoyer_chat` ------------------------------------

canal_agenda_ref = base.canal_agenda_ref


def repondre_evenement(event_id, reponse, commentaire=None, envoyer_reponse=True, *, autorisation=None):
    """ÉCRITURE : répond à une invitation au nom du titulaire. `reponse` : accepter | decliner | provisoire ->
    `POST /me/events/{id}/accept|decline|tentativelyAccept`, corps `{comment?, sendResponse}` (202 sans corps ; `comment` omis s'il est vide). Jamais
    rejouée sur 5xx ni délai dépassé (`ErreurEnvoiIncertain`). `autorisation` : pre-flight d'action `agenda` pour CET événement."""
    base.exiger_autorisation(autorisation, "agenda", canal_agenda_ref(event_id))
    try:
        suffixe = analyse.chemin_reponse(reponse)
        corps = analyse.corps_reponse(commentaire, envoyer_reponse)
    except ValueError as e:
        raise ErreurConnecteur(str(e))
    statut, _ = graph.poster("/me/events/%s/%s" % (graph.quoter(event_id), suffixe), corps)
    return {"http": statut}


def creer_evenement(sujet, debut_utc, fin_utc, *, corps=None, lieu=None, montre_comme="busy", prive=False, journee=False,
                    autorisation=None):
    """ÉCRITURE : crée un BLOC dans l'agenda du titulaire (`POST /me/events`, objet marqué « [Bloc assistant] », sans participant).
    Rend {"ref_evenement", "http"}. `autorisation` : pre-flight d'action `agenda`, opération de création."""
    base.exiger_autorisation(autorisation, "agenda", canal_agenda_ref())
    try:
        contenu = analyse.corps_creation(sujet, debut_utc, fin_utc, corps, lieu, montre_comme, prive, journee)
    except ValueError as e:
        raise ErreurConnecteur(str(e))
    statut, r = graph.poster("/me/events", contenu)
    return {"ref_evenement": r.get("id") if isinstance(r, dict) else None, "http": statut}


def creer_reunion(sujet, debut_utc, fin_utc, invites, *, corps=None, lieu=None, montre_comme="busy", teams=True,
                  autorisation=None):
    """ÉCRITURE : crée une RÉUNION dans l'agenda du titulaire (`POST /me/events`) avec les invités EXPLICITES donnés
    (`[{adresse, role requis|facultatif}]`) et un lien Teams (`isOnlineMeeting`, `teamsForBusiness`) ; Microsoft envoie
    l'invitation à chacun. Objet sans marque. Un seul appel, jamais rejoué (5xx ou délai = incertain, à vérifier dans Outlook).
    Rend {"ref_evenement", "http", "lien_teams", "evenement" (analysé comme une lecture, pour la base, ou None)}.
    `autorisation` : pre-flight d'action `agenda`, opération de création."""
    base.exiger_autorisation(autorisation, "agenda", canal_agenda_ref())
    try:
        contenu = analyse.corps_reunion(sujet, debut_utc, fin_utc, invites, corps, lieu, montre_comme, teams)
    except ValueError as e:
        raise ErreurConnecteur(str(e))
    statut, r = graph.poster("/me/events", contenu)
    r = r if isinstance(r, dict) else {}
    evenement = None
    if r.get("id") and r.get("start") and r.get("end"):
        try:
            evenement = analyse.analyser_evenement(r)
            evenement["changement"] = "inchange"
        except (ValueError, TypeError, KeyError):      # la réunion existe : ne jamais faire échouer l'écriture ici
            evenement = None
    return {"ref_evenement": r.get("id"), "http": statut, "lien_teams": analyse.lien_teams(r), "evenement": evenement}


def modifier_evenement(event_id, champs, *, autorisation=None):
    """ÉCRITURE : `PATCH /me/events/{id}` (champs : sujet, debut, fin, corps, lieu, montre_comme ; heures UTC ISO)."""
    base.exiger_autorisation(autorisation, "agenda", canal_agenda_ref(event_id))
    try:
        contenu = analyse.corps_modification(champs or {})
    except ValueError as e:
        raise ErreurConnecteur(str(e))
    statut, _ = graph.modifier("/me/events/%s" % graph.quoter(event_id), contenu)
    return {"http": statut}


def supprimer_evenement(event_id, *, autorisation=None):
    """ÉCRITURE : `DELETE /me/events/{id}` (204). Pour un bloc de l'assistant ; jamais rejouée sur 5xx."""
    base.exiger_autorisation(autorisation, "agenda", canal_agenda_ref(event_id))
    statut, _ = graph.supprimer("/me/events/%s" % graph.quoter(event_id))
    return {"http": statut}


# ---- aides du cœur ----------------------------------------------

def connexion(etat=False, **injections):
    """Commande `connexion` : device code Microsoft (voir `connexion.py`) ; `etat=True` : droits du jeton disque."""
    from . import connexion as flux
    return flux.cmd_connexion(etat, **injections)


def requete_agenda(operation, reponse, commentaire, envoyer_reponse, champs):
    """La requête qu'une écriture d'agenda ferait (`--simuler`), sans la faire. ValueError : champs refusés."""
    if operation == "repondre":
        return {"methode": "POST", "chemin": "/me/events/{id}/%s" % analyse.chemin_reponse(reponse),
                "corps": analyse.corps_reponse(commentaire, envoyer_reponse)}
    if operation == "creer":
        return {"methode": "POST", "chemin": "/me/events",
                "corps": analyse.corps_creation(champs["sujet"], champs["debut"], champs["fin"], champs.get("corps"),
                                                champs.get("lieu"), champs.get("montre_comme", "busy"),
                                                bool(champs.get("prive")), bool(champs.get("journee")))}
    if operation == "reunion":
        return {"methode": "POST", "chemin": "/me/events",
                "corps": analyse.corps_reunion(champs["sujet"], champs["debut"], champs["fin"], champs["invites"],
                                               champs.get("corps"), champs.get("lieu"),
                                               champs.get("montre_comme", "busy"), bool(champs.get("teams")))}
    if operation == "modifier":
        return {"methode": "PATCH", "chemin": "/me/events/{id}", "corps": analyse.corps_modification(champs)}
    return {"methode": "DELETE", "chemin": "/me/events/{id}", "corps": None}


def requetes_mail(operation, calc, objet, html, pieces):
    """Les appels Graph que `--simuler` MONTRE sans les faire (le contenu des pièces n'est pas affiché)."""
    if operation == "transferer":
        creation = {"methode": "POST", "chemin": "/me/messages/{id}/createForward",
                    "corps": analyse.corps_forward(calc["to"], calc["cc"], html, objet, calc.get("bcc") or ())}
    elif operation == "repondre":
        creation = {"methode": "POST", "chemin": "/me/messages/{id}/createReply" + i18n.t("msg.m365_connecteur.sim_never_reply_all"),
                    "corps": analyse.corps_reply(calc["to"], calc["cc"], html, objet, calc.get("bcc") or ())}
    else:
        creation = {"methode": "POST", "chemin": "/me/messages",
                    "corps": analyse.corps_brouillon(calc["to"], calc["cc"], objet, html, calc.get("bcc") or ())}
    appels = [creation]
    for x in pieces:
        if x.get("cid"):        # visum#77 : image dans le corps
            appels.append({"methode": "POST", "chemin": "/me/messages/{brouillon}/attachments",
                           "corps": {"@odata.type": "#microsoft.graph.fileAttachment", "name": x["nom"], "contentType": x["mime"],
                                     "isInline": True, "contentId": x["cid"],
                                     "contentBytes": i18n.t("msg.m365_connecteur.sim_base64_bytes", size=x["taille"])}})
            continue
        if mailpur.par_session(x["taille"]):
            plages = mailpur.morceaux(x["taille"])
            appels.append({"methode": "POST", "chemin": "/me/messages/{brouillon}/attachments/createUploadSession",
                           "corps": analyse.corps_session_piece(x["nom"], x["taille"], x["mime"])})
            appels.append({"methode": "PUT", "chemin": "{uploadUrl}" + i18n.t("msg.m365_connecteur.sim_no_token"),
                           "role": i18n.t("msg.m365_connecteur.sim_chunks", n=len(plages), size=mailpur.MORCEAU,
                                          range="bytes 0-%d/%d … %d-%d/%d" % (plages[0][1], x["taille"], plages[-1][0],
                                                                              plages[-1][1], x["taille"]))})
            continue
        appels.append({"methode": "POST", "chemin": "/me/messages/{brouillon}/attachments",
                       "corps": {"@odata.type": "#microsoft.graph.fileAttachment", "name": x["nom"], "contentType": x["mime"],
                                 "contentBytes": i18n.t("msg.m365_connecteur.sim_base64_bytes", size=x["taille"])}})
    appels += [{"methode": "GET", "chemin": "/me/messages/{brouillon}?$select=toRecipients,ccRecipients,bccRecipients,subject,"
                                            "hasAttachments", "role": i18n.t("msg.connecteurs.sim_reread_before_send")},
               {"methode": "GET", "chemin": "/me/messages/{brouillon}/attachments?$select=name,size,isInline,contentId",
                "role": i18n.t("msg.m365_connecteur.sim_reread_attachments")},
               {"methode": "POST", "chemin": "/me/messages/{brouillon}/send", "corps": {},
                "role": i18n.t("msg.connecteurs.sim_send_if_exact")}]
    return appels
