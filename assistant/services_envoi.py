"""Registre de décision, propositions et envois (ETUDE §5-§6, §14 Q2 et Q5).

Chaîne : `registre noter` (message sans action) | `proposer` (brouillon enregistré pour l'agent, sans carte) -> `proposition decider`
(parole vérifiée, verdict) -> `envoyer` (toutes les vérifications du §6.2, marque imposée par le code, traces).

Les écritures M365 passent par le seul `connecteur` (injectable via `CONNECTEUR`) et seulement après
`regles.controler_envoi`. Les parties pures (texte, HTML, journal, demande de contrôle) sont des fonctions
simples, testées sans base ni réseau.
"""
import html as _html
import json
import os
import re
import sqlite3
from datetime import timedelta

from . import coupure, i18n, notification, paroles, plateforme, services_brief, services_memory_prompts, services_preflight as sp, services_regles as sr, services_style as ss, services_suite
from . import services_qualification
from .connecteurs import registre
from .connecteurs.base import ErreurConnecteur, ErreurEnvoiIncertain
from .erreurs import ErreurExterne, ErreurUsage, Refus
from .services_memoire import note_pieces_a_lister
from .noyau import activite, chat as chatpur, contenu, depot, mail as mailpur, membres as membres_mod, preflight as pfl, regles, temps, texte as mise_en_forme, tone

CONNECTEUR = None   # module connecteur de remplacement (tests, essais) ; sinon le connecteur actif du registre
JOURNAL_ECRITURES = plateforme.chemin_ecritures_log()   # Windows : %LOCALAPPDATA%\\m365\\ecritures.log
class _OptionsDefaut:
    """Options proposées par défaut au titulaire, traduites à chaque lecture (la langue se configure après l'import)."""
    CLES = ("msg.services_envoi.option_send_as_is", "msg.services_envoi.option_correct",
            "msg.services_envoi.option_no_reply")

    def __iter__(self):
        return iter([i18n.t(c) for c in self.CLES])

    def __len__(self):
        return len(self.CLES)

    def __getitem__(self, i):
        return list(self)[i]


OPTIONS_DEFAUT = _OptionsDefaut()
APERCU = 220


def _connecteur():
    if CONNECTEUR is not None:
        return CONNECTEUR
    return registre.actif()


def connecteur_du_canal(con, ctx, canal):
    """(connecteur, compte_cfg) pour un canal.
    Si le connecteur du canal déclare `ENVOI_PAR_CANAL`, résout par `connecteurs.source_du_canal` (routage
    multi-comptes) ; sinon garde le chemin existant (`_connecteur()`, préservant le double de test `CONNECTEUR`)."""
    if canal is None or not canal.get("systeme"):
        return _connecteur(), None
    if CONNECTEUR is not None:
        nom_double = getattr(CONNECTEUR, "NOM", None)
        if nom_double is None or nom_double == canal["systeme"] or canal["systeme"] == registre.systeme():
            return CONNECTEUR, None
    sys_canal = canal["systeme"]
    if sys_canal != registre.systeme():
        try:
            mod = registre.charger(sys_canal)
        except Exception:
            return _connecteur(), None
        if getattr(mod, "ENVOI_PAR_CANAL", False) is True:
            from . import connecteurs
            return connecteurs.source_du_canal(con, ctx.conf if ctx is not None else None, canal)
        return _connecteur(), None
    conn = _connecteur()
    if getattr(conn, "ENVOI_PAR_CANAL", False) is True:
        from . import connecteurs
        return connecteurs.source_du_canal(con, ctx.conf if ctx is not None else None, canal)
    return conn, None


def _chemin_journal():
    return os.environ.get("ASSISTANT_ECRITURES_LOG") or JOURNAL_ECRITURES


# ====================================================================== parties pures

def apercu(texte, n=APERCU):
    t = re.sub(r"\s+", " ", texte or "").strip()
    return t if len(t) <= n else t[:n - 1] + "…"


def html_message(texte, marque, texte_marque=None):
    """HTML Teams d'un message. 'marquee' : marque en gras en tête, ligne vide, puis texte échappé (même mise en
    forme que l'ancien `m365.html_canal`) ; 'ninja' : texte échappé seul. La marque n'est jamais écrite deux fois."""
    if marque == "marquee":
        m = texte_marque or regles.MARQUE_PAR_DEFAUT
        reste = texte.lstrip("\n")
        if reste.startswith(m):
            reste = reste[len(m):].lstrip("\n")
        return "<b>%s</b><br><br>%s" % (_html.escape(m), mise_en_forme.texte_vers_html(reste))
    return mise_en_forme.texte_vers_html(texte)


_DISCLAIMER = re.compile(r"(?i)\ben tant qu.{0,3}(assistant|ia\b|intelligence)|\bje suis un(e)? (assistant|ia\b)|"  # fr-data
                         r"\bmod[eè]le de langage\b")  # fr-data


def avertissements_texte(texte):
    """Rappels du guide sur un texte rédigé au nom du titulaire : pas de disclaimer, première personne, aéré."""
    w = []
    if _DISCLAIMER.search(texte or ""):
        w.append(i18n.t("msg.services_envoi.disclaimer_warning"))
    if len(texte or "") > 400 and "\n" not in texte.strip():
        w.append(i18n.t("msg.services_envoi.long_single_block"))
    return w


def type_cible(canal_type, a_garde_membres):
    """'mail' | 'chat' | 'canal_groupe' | None (non envoyable : agenda, canal d'équipe non couvert)."""
    if canal_type == "conversation_mail":
        return "mail"
    if canal_type in ("chat_1a1", "notes"):
        return "canal_groupe" if a_garde_membres else "chat"
    if canal_type == "chat_groupe":
        return "canal_groupe"
    return None


def nb_pieces_non_lues(a_pieces, pieces):
    """Pièces jointes non lues d'un message. Un message à pièces sans aucune pièce enregistrée compte pour 1
    (jamais lues : prudence)."""
    if not a_pieces:
        return 0
    if not pieces:
        return 1
    return sum(1 for p in pieces if not p.get("lue_le"))


def membres_vus_depuis_connecteur(membres):
    """Adresses des membres relus à Graph ; sans adresse sûre : nom ou adresse, et id de compte."""
    return [membres_mod.etiquette(m) for m in membres]


def comptes_des_membres(con, canal_id):
    """[(nom, id de compte)] des membres sans adresse notés dans ce chat, même partis (visum#144)."""
    return [(r["nom"], r["ref_compte"]) for r in depot.tous(
        con, "SELECT nom, ref_compte FROM canal_membre WHERE canal_id=? AND mail IS NULL AND ref_compte IS NOT NULL "
             "ORDER BY id", (canal_id,))]


# Teams refuse un message au-delà d'environ 28 Ko (« Request Entity Too Large ») ; la limite, approximative, compte
# tout le corps HTML. On refuse AVANT tout appel au-delà de LIMITE_HTML_TEAMS octets (UTF-8), on avertit au-delà de
# AVERTIR_HTML_TEAMS. Jamais de troncature : découper le texte en plusieurs messages.
LIMITE_HTML_TEAMS = 28000
AVERTIR_HTML_TEAMS = 24000


def controle_taille_teams(html):
    """(refus, avertissement) pour la taille du HTML d'un message Teams (pur)."""
    n = len((html or "").encode("utf-8"))
    if n > LIMITE_HTML_TEAMS:
        return [{"code": "message_trop_long", "regle": i18n.t("regle.limite_teams"),
                 "raison": i18n.t("msg.services_envoi.message_too_long", n=n, limite=LIMITE_HTML_TEAMS)}], None
    if n > AVERTIR_HTML_TEAMS:
        return [], i18n.t("msg.services_envoi.message_long_warning", n=n)
    return [], None


def controle_taille_texte(texte, limite):
    """(refus, avertissement) pour la taille en caractères d'un message en texte brut (`TEXTE_MAX`) (pur)."""
    n = len(texte or "")
    if isinstance(limite, int) and not isinstance(limite, bool) and limite and n > limite:
        return [{"code": "message_trop_long", "regle": i18n.t("regle.limite_texte"),
                 "raison": i18n.t("msg.services_envoi.text_too_long", n=n, limite=limite)}], None
    return [], None


def controles_locaux(canal, texte, mode, html=None, conn=None, texte_marque=None):
    """Refus propres à l'envoi, ajoutés à ceux de `regles.controler_envoi`. `html` : le HTML Teams qui partira (contrôle de
    taille). Avec `conn` : respecte `ENVOI_PAR_CANAL`, `TEXTE_BRUT`/`TEXTE_MAX` et `refus_envoi()`."""
    refus = []
    texte_brut = conn is not None and getattr(conn, "TEXTE_BRUT", False) is True
    if texte_brut:
        limite = getattr(conn, "TEXTE_MAX", None)
        if texte_marque is not None:
            refus += controle_taille_texte(texte_marque, limite)[0]
    elif html is not None:
        refus += controle_taille_teams(html)[0]
    par_canal = bool(conn is not None and getattr(conn, "ENVOI_PAR_CANAL", False) is True
                     and getattr(conn, "NOM", None) == canal["systeme"])
    if canal["systeme"] != registre.systeme() and not par_canal:
        refus.append({"code": "canal_non_gere",
                      "raison": i18n.t("msg.services_envoi.no_send_connector", systeme=canal["systeme"]),
                      "regle": "connecteurs"})
    if type_cible(canal["type"], False) is None:
        refus.append({"code": "canal_non_gere",
                      "raison": i18n.t("msg.services_envoi.channel_type_unsupported", type=canal["type"]),
                      "regle": "connecteurs"})
    if mode.get("marque") != "marquee" and (texte or "").lstrip().startswith(regles.MARQUE_PAR_DEFAUT):
        refus.append({"code": "marque_manuelle",
                      "raison": i18n.t("refus.preflight.marque_manuelle", marque=regles.MARQUE_PAR_DEFAUT),
                      "regle": i18n.t("regle.marque_manuelle")})
    ferme = getattr(conn, "refus_envoi", None) if conn is not None else None
    if callable(ferme):
        motif = ferme()
        if isinstance(motif, str) and motif:
            refus.append({"code": "canal_non_gere", "regle": "connecteur", "raison": motif})
    return refus


# ====================================================================== images dans un message Teams (visum#113)
# Même forme et même code qu'un mail (visum#77) : repère `[image: NOM]`, `--inline NOM=CHEMIN`, mêmes contrôles de fichier,
# de type et de taille, scellement (nom, taille, sha256) à la confirmation du pre-flight. Chez Graph : `hostedContents`.

def exiger_reperes_message(texte, inline):
    """Avant tout appel : un repère sans `--inline`, ou un `--inline` sans repère, est refusé (ErreurUsage)."""
    from . import services_mail as sm
    sm.exiger_reperes(texte, inline)


def inspecter_images_message(ctx, conn, inline):
    """Les `--inline` d'un message Teams -> (images numérotées pour `hostedContents`, contenus {nom: octets}, refus).
    Mêmes contrôles qu'une image de mail ; un connecteur sans `IMAGES_CHAT` refuse toute image."""
    if not inline:
        return [], {}, []
    from . import services_mail as sm
    infos, contenus, refus = sm.inspecter_images(inline, sm.reglages(ctx)[1])
    if infos and conn is not None and (getattr(conn, "TEXTE_BRUT", False) is True or not getattr(conn, "IMAGES_CHAT", False)):
        refus.append({"code": "image_refusee", "regle": i18n.t("msg.mail.rule_inline_images"),
                      "raison": i18n.t("msg.services_envoi.inline_not_supported",
                                       connecteur=getattr(conn, "LIBELLE", None) or getattr(conn, "NOM", "?"))})
    return chatpur.images_hebergees(infos), contenus, refus


def html_avec_images(html, images):
    """Le HTML Teams, chaque repère remplacé par `<img src="../hostedContents/N/$value">` (pur)."""
    return mailpur.html_avec_images(html, images, chatpur.source_hebergee) if images else html


def images_scellees(ligne_pf):
    """Les images en ligne scellées à la confirmation du pre-flight (colonne `pieces_jointes`)."""
    brut = (ligne_pf or {}).get("pieces_jointes")
    valeur = json.loads(brut) if isinstance(brut, str) and brut else (brut or [])
    return [x for x in valeur if mailpur.est_en_ligne(x)]


def public_images(images):
    """Ce que l'agent voit des images (jamais leur contenu)."""
    return [{k: x[k] for k in ("nom", "taille", "sha256", "mime", "id_temporaire") if k in x} for x in images]


def images_pour_connecteur(images, contenus):
    return [{"id_temporaire": x["id_temporaire"], "mime": x["mime"], "contenu": contenus[x["nom"]]} for x in images]


def relecture_images(ctx, images, res):
    """Après l'envoi : une image hébergée par image déclarée ? Un écart s'affiche (avertissement), jamais de renvoi.
    Rend le bloc `inline_images_check` du résultat, ou None sans image."""
    if not images:
        return None
    vues = (res or {}).get("images_hebergees")
    ecart = chatpur.ecart_images_postees(len(images), vues)
    if ecart:
        ctx.avertir(ecart)
    return {"declarees": len(images), "hebergees": vues, "ecart": ecart}


def images_pour_preflight(ctx, inline, texte=None, declarees=(), conn=None):
    """Les images d'un message Teams au pre-flight -> (images, colonne `pieces_jointes` en JSON ou None). À l'ouverture,
    `texte` est inconnu ; à la confirmation, les repères du texte sont contrôlés AVANT toute lecture de fichier, et les
    images sont relues (sha256 à cet instant) : re-déclarées par `--inline`, sinon celles déclarées à l'ouverture.
    Tout refus est dur (Refus)."""
    inline = inline or ["%s=%s" % (x["nom"], x["chemin"]) for x in declarees or ()]
    if texte is not None:
        exiger_reperes_message(texte, inline)
    images, _, refus = inspecter_images_message(ctx, conn if conn is not None else _connecteur(), inline)
    if refus:
        raise Refus(refus[0]["code"], refus[0]["raison"], refus[0].get("regle"), refus=refus)
    return images, (json.dumps(images, ensure_ascii=False) if images else None)


def assembler_demande(mode, auto_suspendu, cible, proposition, parole, mandat, mail_titulaire, membres_vus,
                      membres_attendus, termes, texte, pieces_non_lues, maintenant, verification=None):
    """Demande pour `regles.controler_envoi`, rassemblée depuis la base (une seule forme, testable).
    `verification` : `[approval] verify` (`paroles.verification`) ; absente, seule une parole vérifiée compte."""
    return {"mode": mode, "auto_suspendu": bool(auto_suspendu), "type_cible": cible, "proposition": proposition,
            "parole": parole, "mandat": mandat, "message_cible_mail_titulaire": bool(mail_titulaire),
            "membres_vus": membres_vus, "membres_attendus": membres_attendus, "termes_interdits": termes,
            "texte": texte, "pieces_non_lues": pieces_non_lues, "maintenant": maintenant,
            "verification": verification}


def ligne_journal(maintenant_iso, type_, cible, parole, texte):
    """Ligne d'`ecritures.log`, même format que `m365.journaliser_ecriture` : date, type, cible, parole, taille. Sans contenu."""
    d = temps.analyser(maintenant_iso).strftime("%Y-%m-%d %H:%M:%SZ")
    nettoyer = lambda s: re.sub(r"[\t\r\n]+", " ", str(s))
    return "%s\t%s\t%s\t%s\t%s\n" % (d, type_, nettoyer(cible), nettoyer(parole), "%d car." % len(texte))


def composer_compte_rendu(envoi_id, mandat, canal_titre, destinataires, message, texte_envoye, maintenant):
    """Compte rendu d'un envoi automatique, pour le fil du titulaire (Q5)."""
    return "\n".join([
        i18n.t("msg.services_envoi.report_title", envoi_id=envoi_id, mandat_id=mandat["id"],
               titre=mandat.get("titre") or ""),
        i18n.t("msg.services_envoi.report_to", destinataires=destinataires or "?", canal=canal_titre or "?",
               heure=temps.heure_locale(maintenant)),
        i18n.t("msg.services_envoi.report_in_reply_to",
               apercu=apercu(message.get("corps_texte") or message.get("objet"), 160)),
        i18n.t("msg.services_envoi.report_sent", apercu=apercu(texte_envoye, 500)),
        i18n.m("msg.services_envoi.report_how_to_stop", id=mandat["id"]),
    ])


# ====================================================================== lecture en base

def _message(con, mid):
    m = depot.un(con, "SELECT * FROM message WHERE id=?", (mid,))
    if not m:
        raise ErreurUsage(i18n.t("msg.services_envoi.message_not_found", id=mid), code="message_introuvable")
    return m, depot.un(con, "SELECT * FROM canal WHERE id=?", (m["canal_id"],))


def _destinataires(con, canal, message):
    inter = sr.interlocuteurs(con, canal, message)
    noms = [depot.un(con, "SELECT nom FROM personne WHERE id=?", (i["personne_id"],))["nom"]
            for i in inter if i["personne_id"] is not None]
    return ", ".join(noms) or (message.get("auteur_nom") or "")


def _texte_arg(args):
    if args.get("texte") and args.get("fichier"):
        raise ErreurUsage(i18n.t("msg.services_envoi.text_or_file"))
    if args.get("fichier"):
        from . import services_mail
        try:
            return services_mail.lire_texte_fichier(args["fichier"]).strip()
        except (OSError, ValueError) as e:
            raise ErreurUsage(i18n.t("msg.services_envoi.file_unreadable", erreur=e))
    return (args.get("texte") or "").strip()


def marque_imposee(canal_type, marque):
    """Marque effective (pur). Dans le chat de notes du titulaire, Graph signe TOUT du nom du titulaire : seul le texte marqué
    distingue l'assistant, donc la marque y est toujours imposée, quelle que soit la matrice."""
    return "marquee" if canal_type == "notes" else marque


def _mode(con, ctx, canal, message, reaction=False, declares=()):
    """Mode of a message (or of a `reaction`) about `message`; `declares`: the topic its pre-flight declared."""
    sr.expirer_echus(con, ctx)
    mode = regles.resoudre_mode(sr.charger_matrice(con), sr.contexte_mode(con, canal, message))
    if not reaction:
        mode = sr.en_reponse(con, mode, canal, message, *declares)
    if canal["type"] == "conversation_mail":
        mode = regles.sans_marque_mail(mode)
    if marque_imposee(canal["type"], mode["marque"]) != mode["marque"]:
        mode["marque"] = "marquee"
        mode["explication"].append(i18n.t("msg.services_envoi.notes_mark_imposed", marque=regles.MARQUE_PAR_DEFAUT))
    if message.get("sujet_id") is not None and message.get("sujet_source") != "explicite":
        mode["explication"].append(i18n.m(
            "msg.services_envoi.topic_ignored", id=message["sujet_id"],
            origine=i18n.t("msg.services_envoi.topic_inherited") if message.get("sujet_source") == "herite"
            else i18n.t("msg.services_envoi.topic_unknown_origin")))
    return mode


def _pieces(con, message):
    return depot.tous(con, "SELECT * FROM piece WHERE message_id=?", (message["id"],))


def _proposition(con, pid):
    p = depot.un(con, "SELECT * FROM proposition WHERE id=?", (pid,))
    if not p:
        raise ErreurUsage(i18n.t("msg.services_envoi.proposal_not_found", id=pid), code="proposition_introuvable")
    if isinstance(p.get("tone_check"), str) and p["tone_check"].strip():
        try:
            p = dict(p, tone_check=json.loads(p["tone_check"]))
        except ValueError:
            pass
    return p


def _json_ou_none(liste):
    return json.dumps(list(liste), ensure_ascii=False) if liste else None


# ====================================================================== registre

def cmd_registre_noter(con, args, ctx):
    """Une ligne de registre pour un message qui appelle une réponse, même sans action (Q2)."""
    message, canal = _message(con, args["message"])
    mode = _mode(con, ctx, canal, message)
    texte = _texte_arg(args) or None
    with depot.transaction(con):
        prop_id = _reutiliser_ou_creer(con, ctx, message, canal, mode, texte, args.get("options"), args["jugement"],
                                       args["raison"], "rien")
    return {"proposition": _proposition(con, prop_id), "mode": {k: mode[k] for k in ("envoi", "marque", "regle_mode_id")}}


def _reutiliser_ou_creer(con, ctx, message, canal, mode, texte, options, jugement, raison, action, tone_check=None):
    valeurs = {"texte": texte, "options": _json_ou_none(options), "regle_mode_id": mode["regle_mode_id"],
               "envoi_calcule": mode["envoi"], "marque_calculee": mode["marque"],
               "jugement_auto": jugement, "jugement_raison": raison, "action": action}
    if tone_check is not None:
        valeurs["tone_check"] = json.dumps(tone_check, ensure_ascii=False)
    ancienne = depot.un(con, "SELECT * FROM proposition WHERE message_id=? AND action='rien' AND etat='ouverte' "
                             "ORDER BY id DESC LIMIT 1", (message["id"],))
    if ancienne:
        depot.modifier(con, "proposition", ancienne["id"], valeurs, par=ctx.par)
        return ancienne["id"]
    valeurs.update({"message_id": message["id"], "canal_id": canal["id"],
                    "destinataires": _destinataires(con, canal, message)})
    return depot.inserer(con, "proposition", valeurs, par=ctx.par)


# ====================================================================== proposer

def rafale_de(con, message, canal, exact=False):
    """(message visé, messages précédents de la rafale, note) : lot N18, le dernier message de la rafale de la même personne
    dans la même discussion (voir `regles.cible_proposition`). `exact` : le message demandé, rien d'autre."""
    metas = depot.tous(con, "SELECT id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id FROM message "
                            "WHERE canal_id=? ORDER BY recu_le DESC, id DESC LIMIT 200", (canal["id"],))
    cible_id, precedents_ids = regles.cible_proposition(message["id"], metas, exact)
    if cible_id == message["id"]:
        ouverts = {m["id"] for m in metas if m.get("statut") in (*regles.STATUTS_ACTIFS, "propose")}
        precedents = [_message(con, i)[0] for i in precedents_ids if i in ouverts]
        return message, precedents, None
    cible, _ = _message(con, cible_id)
    precedents = [_message(con, i)[0] for i in precedents_ids]
    return cible, precedents, i18n.t("msg.services_envoi.burst_targeted", cible=cible_id, demande=message["id"])


def reactions_titulaire(con, message_ids):
    """réactions du titulaire (à la main, pas celles de l'application), encore présentes, sur ces messages."""
    ids = [i for i in message_ids if i is not None]
    if not ids:
        return []
    return depot.tous(con, "SELECT message_id, reaction, le FROM message_reaction WHERE emetteur='titulaire' AND retiree_le IS NULL "
                           "AND message_id IN (%s) ORDER BY le" % ",".join("?" * len(ids)), ids)


def phrase_reactions(reactions):
    return ", ".join(i18n.t("msg.services_envoi.reaction_on_message", reaction=r["reaction"], id=r["message_id"],
                            heure=temps.heure_locale(r["le"]) if r["le"] else "?")
                     for r in reactions)


def cmd_proposer(con, args, ctx):
    if bool(args.get("message")) == bool(args.get("personne")):
        raise ErreurUsage(i18n.t("msg.services_envoi.propose_message_or_person"))
    if args.get("personne"):        # premier message à une personne (chat à deux existant ou nouveau)
        from . import services_chat
        return services_chat.cmd_proposer(con, args, ctx)
    message, canal = _message(con, args["message"])
    texte = _texte_arg(args)
    if not texte:
        raise ErreurUsage(i18n.t("msg.services_envoi.propose_text_required"))
    message, precedents, note_rafale = rafale_de(con, message, canal, bool(args.get("exact")))
    mode = _mode(con, ctx, canal, message)
    refus = []
    nb = sum(nb_pieces_non_lues(m["a_pieces"], _pieces(con, m)) for m in precedents + [message])
    if nb:
        a_lister = [x for x in (note_pieces_a_lister(con, m) for m in precedents + [message]) if x]
        refus.append({"code": "pieces_non_lues",
                      "raison": " ".join([i18n.m("msg.services_envoi.unread_attachments", n=nb) + ("." if a_lister else "")]
                                         + a_lister),
                      "regle": i18n.t("regle.piece_lue")})
    if mode["envoi"] == "jamais":
        refus.append({"code": "mode_jamais", "raison": i18n.t("msg.services_envoi.mode_never_propose"),
                      "regle": i18n.t("regle.regle_mode", id=mode["regle_mode_id"])})
    reac = reactions_titulaire(con, [m["id"] for m in precedents] + [message["id"]])
    if reac and not args.get("malgre_reaction"):
        refus.append({"code": "reaction_du_titulaire", "regle": i18n.t("msg.services_envoi.owner_reaction_rule"),
                      "raison": i18n.t("msg.services_envoi.owner_already_reacted", reactions=phrase_reactions(reac))})
    if refus:
        raise Refus(refus[0]["code"], refus[0]["raison"], refus[0]["regle"], refus=refus)
    if reac:
        ctx.avertir(i18n.t("msg.services_envoi.proposed_despite_reaction", reactions=phrase_reactions(reac)))
    for w in avertissements_texte(texte):
        ctx.avertir(w)
    conn_prop, _ = connecteur_du_canal(con, ctx, canal)
    cible_contenu = (contenu.CIBLE_TEXTE_BRUT if getattr(conn_prop, "TEXTE_BRUT", False) is True
                     else contenu.cible_de(canal["type"], mail_operation=True if canal["type"] == "conversation_mail" else None))
    marque_eff = mode.get("texte_marque") if mode.get("marque") == "marquee" else None
    content_check = contenu.controler_contenu(texte, cible=cible_contenu, marque=marque_eff)
    for w in contenu.avertissements(content_check, inclure_bloquants=True):
        ctx.avertir(w)
    inter_ids = [i["personne_id"] for i in sr.interlocuteurs(con, canal, message) if i["personne_id"] is not None]
    tone_check = ss.verifier_ton_ou_reutiliser(con, texte, canal, personne_ids=inter_ids,
                                             sujet_id=message.get("sujet_id"), message_id=message.get("id"))
    if tone_check is not None:
        alerte_ton = tone.avertissement(tone_check)
        if alerte_ton:
            ctx.avertir(alerte_ton)
    options = args.get("options") or list(OPTIONS_DEFAUT)
    with depot.transaction(con):
        prop_id = _reutiliser_ou_creer(con, ctx, message, canal, mode, texte, options, args["jugement"],
                                       args["raison"], "propose", tone_check=tone_check)
        depot.ajouter_etat(con, "message_statut", "message_id", message["id"], "propose", par=ctx.par,
                           raison=i18n.t("msg.services_envoi.status_reason_proposal", id=prop_id), le=ctx.maintenant())
        for m in precedents:        # les messages précédents de la rafale sont couverts par la même proposition
            if m["statut"] in (*regles.STATUTS_ACTIFS, "propose"):
                depot.ajouter_etat(con, "message_statut", "message_id", m["id"], "propose", par=ctx.par,
                                   raison=i18n.t("msg.services_envoi.status_reason_burst", id=prop_id), le=ctx.maintenant())
    prop = _proposition(con, prop_id)
    sortie = {"proposition": prop, "mode": {k: mode[k] for k in ("envoi", "marque", "regle_mode_id", "explication")},
              **({"tone_check": tone_check} if tone_check is not None else {}),
              "content_check": content_check,
              "bridge": None}
    sortie["carte"] = services_brief.carte(con, ctx, precedents + [message], texte)
    savoir, montrees = services_brief.a_savoir(
        con, ctx, ("writing", "owner_card"), services_brief.situation(con, inter_ids, canal, None, message,
                                                                     precedents=precedents), sans_proposition=prop_id,
        utile=False, a_verifier=False)
    sortie["a_savoir"] = savoir
    services_brief.tracer(con, ctx, montrees, prop_id)
    sujets_act = [message["sujet_id"]] if message.get("sujet_id") is not None else []
    exclus_act = {message["id"]} | {m["id"] for m in precedents}
    activite_bloc, fraicheur_bloc = sp.activite_et_fraicheur(
        con, ctx, canal, inter_ids, sujets_act, message["recu_le"], exclus_act, maintenant=ctx.maintenant(),
    )
    if activite_bloc is not None:
        sortie["activite_externe"] = activite_bloc
        ctx.avertir(activite.texte_alerte_activite(activite_bloc))
    if fraicheur_bloc is not None:
        sortie["fraicheur_collecte"] = fraicheur_bloc
        ctx.avertir(fraicheur_bloc["avertissement"])
    if note_rafale or precedents:
        sortie["rafale"] = {"note": note_rafale, "message_vise": message["id"],
                            "precedents": [m["id"] for m in precedents]}
    return sortie


# ====================================================================== décision du titulaire

def _question_le(con, prop):
    """Quand la proposition a été posée : sa création ou, pour une ligne de registre reprise par `proposer`, ce passage."""
    reprise = depot.un(con, "SELECT MAX(le) AS le FROM historique WHERE table_nom='proposition' AND ligne_id=? "
                            "AND champ='action' AND apres='propose'", (prop["id"],))
    return max([d for d in (prop["cree_le"], reprise and reprise["le"]) if d], key=temps.analyser)


def texte_de_la_decision(reponse, texte_propose, texte_final):
    """Le texte que la décision du titulaire autorise (pur). « Validé tel quel » avec un autre texte est refusé
    (ErreurUsage) : ce serait une correction."""
    final = (texte_final or "").strip()
    if reponse == "corrige" and not final:
        raise ErreurUsage(i18n.t("msg.services_envoi.corrected_needs_final_text"))
    if reponse != "valide_tel_quel":
        return final or None
    if final and pfl.normaliser_texte(final) != pfl.normaliser_texte(texte_propose):
        raise ErreurUsage(i18n.t("msg.services_envoi.as_is_with_other_text"))
    return texte_propose


def parole_deja_utilisee(con, parole_id, proposition_id=None):
    """Une parole ne sert qu'une fois : ni deux décisions, ni deux mails, ni l'une puis l'autre. `proposition_id` : la
    proposition envoyée avec cette parole ; l'avoir décidée n'est pas un autre usage."""
    if parole_id is None:
        return False
    return depot.un(con, "SELECT id FROM reponse_titulaire WHERE parole_id=? AND proposition_id IS NOT ?",
                    (parole_id, proposition_id)) is not None or depot.un(
        con, "SELECT id FROM envoi WHERE parole_id=? AND type='mail' AND simule=0", (parole_id,)) is not None


# visum#133: the status a negative decision gives the messages that waited on the proposal, and its coded reason
STATUT_APRES_DECISION = {"sans_suite": ("clos", "proposal_no_follow_up"), "refuse": ("a_repondre", "proposal_refused")}


def regler_messages(con, ctx, prop, statut, code, parole_id=None):
    """Settles the messages the proposal held in `to_validate`, with the coded reason: a decision of the owner ("no
    follow-up" closes them, "refused" puts them back to handle), or the agent putting the draft away. Caller must hold
    the transaction. Returns the ids."""
    statuts = depot.tous(con, "SELECT s.id, s.message_id, s.le, s.raison FROM message_statut s JOIN message m "
                              "ON m.id=s.message_id WHERE m.statut='propose' AND s.statut='propose' "
                              "AND (m.canal_id=? OR m.id=?) ORDER BY s.le, s.id", (prop["canal_id"], prop["message_id"]))
    ids = regles.messages_de_proposition(prop["id"], prop["message_id"], statuts)
    for mid in ids:
        depot.ajouter_etat(con, "message_statut", "message_id", mid, statut, par=ctx.par,
                           raison="%s #%d" % (code, prop["id"]), parole_id=parole_id, le=ctx.maintenant())
    return ids


def cmd_proposition_decider(con, args, ctx):
    prop = _proposition(con, args["id"])
    if prop["etat"] != "ouverte" or prop["action"] != "propose":
        raise ErreurUsage(i18n.t("msg.services_envoi.decide_bad_state", id=prop["id"],
                                 etat=i18n.valeur(prop["etat"]),
                                 action=i18n.valeur(prop["action"])), code="etat_conflit")
    reponse = args["reponse"]
    texte_final = texte_de_la_decision(reponse, prop["texte"], args.get("texte_final"))
    parole_id = paroles.exiger(con, ctx, args.get("parole"))
    ligne_parole = depot.un(con, "SELECT * FROM parole WHERE id=?", (parole_id,))
    refus = paroles.refus_liaison_decision(ligne_parole, notification.fil_titulaire(ctx.conf),
                                           parole_deja_utilisee(con, parole_id), _question_le(con, prop))
    if refus:
        raise Refus(refus[0]["code"], refus[0]["raison"], refus[0]["regle"], refus=refus)
    verdict = regles.calculer_verdict(prop["jugement_auto"], reponse)
    with depot.transaction(con):
        rid = depot.inserer(con, "reponse_titulaire", {
            "proposition_id": prop["id"], "reponse": reponse, "texte_final": texte_final,
            "parole_id": parole_id, "verdict": verdict, "remarque": args.get("remarque")},
            par=ctx.par, parole_id=parole_id)
        depot.modifier(con, "proposition", prop["id"], {"etat": "decidee"}, par=ctx.par, parole_id=parole_id)
        regles_ids = regler_messages(con, ctx, prop, *STATUT_APRES_DECISION[reponse], parole_id) if reponse in STATUT_APRES_DECISION else []
    sortie = {"reponse_titulaire": depot.un(con, "SELECT * FROM reponse_titulaire WHERE id=?", (rid,)),
              "proposition": _proposition(con, prop["id"]), "verdict": verdict,
              **services_brief.apres_decision(con, ctx, prop["id"], reponse)}
    if regles_ids:
        sortie["message_statut"], sortie["ids"] = STATUT_APRES_DECISION[reponse][0], regles_ids
        ctx.avertir(i18n.t("msg.services_envoi.decision_settled_" + reponse,
                           ids=", ".join("#%d" % i for i in regles_ids)))
    return sortie


def cmd_proposition_lister(con, args, ctx):
    sql, p = ("SELECT pr.id, pr.cree_le, pr.message_id, pr.canal_id, pr.destinataires, pr.action, pr.etat, pr.envoi_calcule, "
              "pr.jugement_auto, pr.canal_fil, pr.canal_msg FROM proposition pr"), []
    cond = []
    if args.get("etat"):
        cond.append("pr.etat=?")
        p.append(args["etat"])
    if args.get("message"):
        cond.append("pr.message_id=?")
        p.append(args["message"])
    if not args.get("toutes"):      # the entries of the decision log are not drafts (`register show`)
        cond.append("pr.action<>'rien'")
    ou = " WHERE " + " AND ".join(cond) if cond else ""
    rows = depot.tous(con, sql + ou + " ORDER BY pr.id DESC LIMIT ?", p + [coupure.limite_sql(args, 30)])
    from . import services_brouillon
    for r in rows:
        note = services_brouillon.etat(con, r)[1] if r["etat"] == "ouverte" and r["action"] == "propose" else None
        if note:
            r["a_noter"] = note
    return {"propositions": rows, **coupure.signaler(con, ctx, len(rows), "proposition pr" + ou, p)}


def cmd_proposition_voir(con, args, ctx):
    prop = _proposition(con, args["id"])
    return {"proposition": prop,
            "reponses": depot.tous(con, "SELECT * FROM reponse_titulaire WHERE proposition_id=? ORDER BY id", (prop["id"],)),
            "envois": depot.tous(con, "SELECT * FROM envoi WHERE proposition_id=? ORDER BY id", (prop["id"],)),
            "message": prop["message_id"] and depot.un(
                con, "SELECT id, canal_id, auteur_nom, recu_le, objet, statut FROM message WHERE id=?",
                (prop["message_id"],))}


# ====================================================================== envoyer

def _garde(con, canal_id):
    g = depot.tous(con, "SELECT * FROM canal_garde WHERE canal_id=? AND valide_au IS NULL", (canal_id,))
    membres = [x["valeur"] for x in g if x["type"] == "membres_exacts"]
    termes = [x["valeur"] for x in g if x["type"] == "terme_interdit"]
    if not membres:
        membres = [x["mail"] for x in depot.tous(
            con, "SELECT mail FROM canal_membre WHERE canal_id=? AND attendu=1 AND mail IS NOT NULL", (canal_id,))]
    return membres, termes


def surcharge_marque(con, ctx, args, defaut, garde_types=(), canal_type=None):
    """Surcharge explicite de la marque (--marque). Rend (marque choisie ou None, refus [], parole_id).
    Vers ninja quand la matrice dit marquee : parole vérifiée du titulaire exigée, au fil du titulaire, jamais déjà utilisée
    pour une autre surcharge ; INTERDITE dans une discussion à garde `terme_interdit` / `membres_exacts` (canal
    automatique : la marque y est imposée par le code) et dans le chat de notes du titulaire (`notes`, même raison).
    Vers marquee : libre."""
    choisie = args.get("marque")
    if not choisie or choisie == defaut:
        return None, [], None
    if canal_type == "conversation_mail":
        return choisie, [{"code": "marque_mail", "regle": "", "raison": i18n.t("regles.raison_marque_mail")}], None
    if choisie == "marquee":
        return choisie, [], None
    prefixe = i18n.t("msg.services_envoi.override_to_ninja_prefix")
    if canal_type == "notes":
        return choisie, [{"code": "marque_imposee", "regle": i18n.t("regle.chat_notes"),
                          "raison": prefixe + i18n.t("msg.services_envoi.notes_mark_imposed_by_code")}], None
    if {"terme_interdit", "membres_exacts"} & set(garde_types or ()):
        return choisie, [{"code": "marque_imposee", "regle": "canal_garde",
                          "raison": prefixe + i18n.t("msg.services_envoi.guarded_mark_imposed_by_code")}], None
    try:            # dry run: the approval is checked, nothing is written
        ligne = paroles.exiger_ligne(con, ctx, args.get("parole"), simuler=bool(args.get("simuler")))
    except Refus as r:
        return choisie, [dict(x, raison=prefixe + x["raison"]) for x in r.refus], None
    pid = ligne["id"]
    deja = pid is not None and depot.un(
        con, "SELECT id FROM historique WHERE table_nom='envoi' AND champ='marque' AND parole_id=?", (pid,)) is not None
    refus = paroles.refus_liaison_surcharge(ligne, notification.fil_titulaire(ctx.conf), deja)
    if refus:
        return choisie, [dict(x, raison=prefixe + x["raison"]) for x in refus], None
    return choisie, [], pid


def echec_certain(exc):
    """Vrai si l'échec d'un envoi prouve que rien n'est parti (pur) : refus 4xx, erreur classée du connecteur avant
    le POST. Faux (incertain) : `ErreurEnvoiIncertain`, statut 5xx, ou toute exception non classée."""
    if isinstance(exc, ErreurEnvoiIncertain):
        return False
    if isinstance(exc, ErreurConnecteur):
        return not (getattr(exc, "statut", None) or 0) >= 500
    return isinstance(exc, ErreurExterne)


def _types_garde(con, canal_id):
    return {x["type"] for x in depot.tous(
        con, "SELECT type FROM canal_garde WHERE canal_id=? AND valide_au IS NULL", (canal_id,))}


def _journaliser(ctx, chemin, maintenant, type_, cible, ref_parole, texte_marque):
    try:
        os.makedirs(os.path.dirname(chemin), exist_ok=True)
        with open(chemin, "a", encoding="utf-8") as f:
            f.write(ligne_journal(maintenant, type_, cible, ref_parole, texte_marque))
    except OSError as e:
        ctx.avertir(i18n.t("msg.services_envoi.write_log_not_written", erreur=e))


def refus_reservation(existante):
    """Refus (dict) à rendre quand une réservation d'envoi existe déjà pour la proposition (pur)."""
    incertaine = existante.get("ref_message") is None and existante.get("http") is None
    raison = i18n.t("msg.services_envoi.reservation_uncertain" if incertaine else "msg.services_envoi.proposal_already_sent",
                    id=existante["id"], le=existante.get("le") or "?")
    return {"code": "envoi_deja_reserve", "raison": raison, "regle": i18n.t("regle.envoi_unique_proposition")}


def _reserver(con, ctx, prop, message, canal, mode, destinataires, texte, voie_auto, parole_trace, texte_marque,
              maintenant, preflight=None):
    """Réserve l'envoi AVANT le POST (BEGIN IMMEDIATE) : ligne `envoi` simule=0 sans id Graph ni statut HTTP, protégée
    par l'index unique partiel. Sans proposition (--message), la proposition est créée dans la même transaction.
    Rend (proposition_id, envoi_id, proposition_creee)."""
    with depot.transaction(con):
        if prop is None:
            deja = depot.un(con, "SELECT * FROM envoi WHERE message_id=? AND simule=0 AND type='message' "
                            "ORDER BY id DESC LIMIT 1",
                            (message["id"],))
            courant = depot.un(con, "SELECT statut FROM message WHERE id=?", (message["id"],))
            if deja or (courant and courant["statut"] == "envoye"):
                r = refus_reservation(deja) if deja else {
                    "code": "message_deja_envoye", "regle": i18n.t("regle.envoi_unique"),
                    "raison": i18n.t("msg.services_envoi.message_already_sent")}
                raise Refus(r["code"], r["raison"], r["regle"])
            prop_id = depot.inserer(con, "proposition", {
                "message_id": message["id"], "canal_id": canal["id"], "destinataires": destinataires, "texte": texte,
                "regle_mode_id": mode["regle_mode_id"], "envoi_calcule": mode["envoi"],
                "marque_calculee": mode["marque"], "jugement_auto": "oui",
                "jugement_raison": i18n.t("msg.services_envoi.auto_send_covered_by_mandate", id=mode["mandat_id"]),
                "action": "propose", "etat": "ouverte"}, par=ctx.par)
            creee = True
        else:
            prop_id, creee = prop["id"], False
            deja = depot.un(con, "SELECT * FROM envoi WHERE proposition_id=? AND simule=0 ORDER BY id DESC LIMIT 1",
                            (prop_id,))
            if deja:
                r = refus_reservation(deja)
                raise Refus(r["code"], r["raison"], r["regle"])
        try:
            envoi_id = depot.inserer(con, "envoi", {
                "proposition_id": prop_id, "message_id": message["id"], "canal_id": canal["id"],
                "compte_id": canal.get("compte_id"), "espace_id": canal.get("espace_id"),
                "ref_message": None, "mode": "auto" if voie_auto else "valide", "marque": mode["marque"],
                "mandat_id": mode["mandat_id"], "regle_mode_id": mode["regle_mode_id"],
                "parole_id": parole_trace and parole_trace["id"], "taille": len(texte_marque),
                "http": None, "le": maintenant, "simule": 0}, par=ctx.par)
        except sqlite3.IntegrityError:
            r = refus_reservation({"id": "?", "ref_message": None, "http": None})
            raise Refus(r["code"], r["raison"], r["regle"])
        if preflight is not None:      # même transaction que la réservation ; échec = rien n'est réservé
            sp.consommer(con, preflight, pfl.hash_texte(texte), maintenant, envoi_id)
    return prop_id, envoi_id, creee


def _liberer(con, envoi_id, proposition_a_supprimer=None):
    """Échec CERTAIN avant l'envoi : la réservation (et la proposition créée pour elle) disparaît."""
    with depot.transaction(con):
        sp.liberer(con, envoi_id)
        con.execute("DELETE FROM envoi WHERE id=?", (envoi_id,))
        if proposition_a_supprimer is not None:
            con.execute("DELETE FROM proposition WHERE id=?", (proposition_a_supprimer,))


def marquer_canal_chaud(con, ctx, canal_id, maintenant):
    """Mark a chat channel hot after a successful send (`regles.chaud_apres_envoi`)."""
    c = depot.un(con, "SELECT id, type, chaud_jusqu_a FROM canal WHERE id=?", (canal_id,))
    if not c:
        return None
    conf = getattr(ctx, "conf", None)
    duree = (conf.getint("collecte", "conversation_minutes", fallback=regles.DUREE_CHAUD_MIN)
             if conf else regles.DUREE_CHAUD_MIN)
    nouveau = regles.chaud_apres_envoi(c, maintenant, duree)
    if nouveau != c["chaud_jusqu_a"]:
        con.execute("UPDATE canal SET chaud_jusqu_a=? WHERE id=?", (nouveau, canal_id))
    return nouveau


def clore_rafale_envoi(con, ctx, canal_id, cible_id, envoi_id, proposition_id=None, maintenant=None, envoi_le=None):
    """Close `propose` burst messages covered by a completed send (status `envoye`, reason `burst_of_send #<id>`).
    Caller must hold the transaction. Returns the list of closed message ids."""
    if canal_id is None or cible_id is None or envoi_id is None:
        return []
    maintenant = maintenant or ctx.maintenant()
    date_envoi = envoi_le or maintenant
    propositions_canal = depot.tous(
        con, "SELECT id, message_id, canal_id, etat, cree_le FROM proposition WHERE canal_id=?", (canal_id,)
    )
    prop_ids = [proposition_id] if proposition_id is not None else []
    for r in propositions_canal:
        if r.get("message_id") == cible_id and r["id"] not in prop_ids and not regles._proposition_creee_apres(r, date_envoi):
            prop_ids.append(r["id"])
    msgs_canal = depot.tous(
        con,
        "SELECT id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id FROM message "
        "WHERE canal_id=? AND (statut='propose' OR id IN ("
        "SELECT id FROM message WHERE canal_id=? ORDER BY recu_le DESC, id DESC LIMIT 200))",
        (canal_id, canal_id),
    )
    statuts_proposes = depot.tous(
        con,
        "SELECT id, message_id, le, raison FROM message_statut "
        "WHERE statut='propose' AND message_id IN (SELECT id FROM message WHERE canal_id=? AND statut='propose') "
        "ORDER BY le, id",
        (canal_id,),
    )
    ids = regles.messages_rafale_envoi(
        cible_id,
        msgs_canal,
        proposition_ids=prop_ids,
        statuts_proposes=statuts_proposes,
        inclure_cible=False,
        propositions=propositions_canal,
        envoi_le=date_envoi,
    )
    raison = regles.raison_rafale_envoi(envoi_id)
    for mid in ids:
        depot.ajouter_etat(
            con, "message_statut", "message_id", mid, "envoye", par=ctx.par, raison=raison, le=maintenant
        )
    return ids


def membres_du_chat(conn, ctx, canal, cible, garde_membres, preflight=None, connus=tuple):
    """(membres vus à Graph ou None, membres attendus ou None) pour un chat individuel, à garde, ou —  — un
    chat de groupe SANS garde : ses attendus sont alors les membres confirmés au pre-flight (`pfl.membres_confirmes`),
    None sans pre-flight empreinté (refus « membres non confirmés » au contrôle). Même règle pour un envoi et une
    réaction. `connus()` : `comptes_des_membres`, lu seulement pour une garde posée par un nom (visum#144).
    Le chat de notes `N:notes` n'est pas un « ChatThread » (Graph 400 sur /members) : il est à lui seul par construction,
    l'identifiant exact fait foi."""
    chat_individuel = canal["type"] in ("chat_1a1", "notes")
    membres_vus = None
    if canal["type"] == "chat_groupe" and not garde_membres:        # groupe sans garde
        confirmes = pfl.membres_confirmes(preflight)[0]
        attendus = list(confirmes) if confirmes else None
    else:
        attendus = list(garde_membres)
    if cible == "canal_groupe" or (cible == "chat" and chat_individuel):
        moi = getattr(conn, "moi", None)
        try:
            mon_mail = moi().get("mail") if callable(moi) else None
        except ErreurExterne:
            mon_mail = None
        if canal["type"] == "notes" and re.fullmatch(r"\d+:notes", canal["ref_externe"] or "") and mon_mail:
            # le chat de notes du titulaire n'est pas un « ChatThread » (Graph 400 sur /members) : il est à lui seul
            # par construction ; l'identifiant exact « N:notes » fait foi, et seul ce type de canal en profite
            membres_vus = [mon_mail]
        else:
            try:
                relus = conn.membres_chat(canal["ref_externe"])
                membres_vus = membres_vus_depuis_connecteur(relus)
                if any(membres_mod.par_nom(a) for a in attendus or []):
                    attendus = membres_mod.gardes_par_compte(attendus, relus, connus())
            except ErreurExterne as e:
                ctx.avertir(i18n.t("msg.services_envoi.chat_members_not_reread", erreur=e))
        if attendus is not None and mon_mail and mon_mail not in attendus:
            attendus.append(mon_mail)
    return membres_vus, attendus


def cmd_envoyer(con, args, ctx):
    if args.get("personne") and args.get("message"):
        raise ErreurUsage(i18n.t("msg.services_envoi.person_or_message"))
    if not args.get("proposition") and args.get("personne"):
        from . import services_chat     # premier message à une personne, sous mandat
        return services_chat.envoyer(con, args, ctx)
    if args.get("proposition") and not args.get("message") and _proposition(con, args["proposition"])["message_id"] is None:
        from . import services_chat     # proposition sans message d'origine (premier message)
        return services_chat.envoyer(con, args, ctx)
    if bool(args.get("proposition")) == bool(args.get("message")) or args.get("personne"):
        raise ErreurUsage(i18n.t("msg.services_envoi.send_exactly_one", id=args.get("proposition")))
    if args.get("fichier"):
        raise ErreurUsage(i18n.t("msg.services_envoi.file_only_with_person"))
    prop = reponse = parole = None
    if args.get("proposition"):
        if args.get("texte"):
            raise ErreurUsage(i18n.t("msg.services_envoi.text_only_with_message"))
        prop = _proposition(con, args["proposition"])
        if not prop["message_id"]:
            raise ErreurUsage(i18n.t("msg.services_envoi.proposal_without_message", id=prop["id"]))
        message, canal = _message(con, prop["message_id"])
        reponse = depot.un(con, "SELECT * FROM reponse_titulaire WHERE proposition_id=? ORDER BY id DESC LIMIT 1", (prop["id"],))
        if reponse:
            parole = depot.un(con, "SELECT * FROM parole WHERE id=?", (reponse["parole_id"],))
        texte = ((reponse and reponse["texte_final"]) or prop["texte"] or "").strip()
    else:
        message, canal = _message(con, args["message"])
        texte = (args.get("texte") or "").strip()
    if not texte:
        raise ErreurUsage(i18n.t("msg.services_envoi.empty_text"))
    exiger_reperes_message(texte, args.get("inline"))        # visum#113 : avant tout appel
    conn, compte_cfg = connecteur_du_canal(con, ctx, canal)
    texte_brut = getattr(conn, "TEXTE_BRUT", False) is True

    declare = sp.charger(con, args["preflight"]) if args.get("preflight") else None
    mode = _mode(con, ctx, canal, message, declares=(declare["sujet_id"],) if declare else ())
    marque_defaut = mode["marque"]
    types_garde = _types_garde(con, canal["id"])
    surcharge, refus_marque, parole_marque = surcharge_marque(con, ctx, args, marque_defaut, types_garde, canal["type"])
    mode = dict(mode, marque=surcharge or marque_defaut)
    mandat = depot.un(con, "SELECT m.*, p.statut_verif AS parole_statut, p.source AS parole_source FROM mandat m "
                           "LEFT JOIN parole p ON p.id=m.parole_id WHERE m.id=?",
                      (mode["mandat_id"],)) if mode["mandat_id"] else None
    garde_membres, termes = _garde(con, canal["id"])
    cible = type_cible(canal["type"], bool(garde_membres) and canal["type"] != "conversation_mail")
    chat_individuel = canal["type"] in ("chat_1a1", "notes")
    groupe_sans_garde = canal["type"] == "chat_groupe" and not garde_membres
    # les membres confirmés au pre-flight se chargent AVANT la lecture Graph (attendus d'un groupe sans
    # garde) ; le pre-flight lui-même est vérifié plus bas, tous les refus ensemble
    pf_membres = declare if groupe_sans_garde else None
    from . import connecteurs
    with connecteurs.avec_compte(compte_cfg):
        membres_vus, attendus = membres_du_chat(conn, ctx, canal, cible, garde_membres, preflight=pf_membres,
                                                connus=lambda: comptes_des_membres(con, canal["id"]))
        texte_marque = regles.marquer_texte(texte, mode["marque"], mode["texte_marque"])
        images, contenus_images, refus_images = inspecter_images_message(ctx, conn, args.get("inline"))
        if images and cible == "mail":
            refus_images.append({"code": "image_refusee", "regle": i18n.t("msg.mail.rule_inline_images"),
                                 "raison": i18n.m("msg.services_envoi.inline_mail_use_mail_commands")})
        html = (None if (cible == "mail" or texte_brut)
                else html_avec_images(html_message(texte, mode["marque"], mode["texte_marque"]), images))
        refus_loc = controles_locaux(canal, texte, mode, html, conn=conn, texte_marque=texte_marque)
    auteur_est_titulaire = bool(message["de_titulaire"]) or bool(
        message["auteur_personne_id"] and depot.un(
            con, "SELECT est_titulaire FROM personne WHERE id=?", (message["auteur_personne_id"],))["est_titulaire"])
    maintenant = ctx.maintenant()
    demande = assembler_demande(
        mode, depot.reglage(con, "auto_suspendu", "0") == "1", cible,
        prop and {"etat": prop["etat"], "parole_id": reponse and reponse["parole_id"],
                  "reponse": reponse and reponse["reponse"]},
        parole, mandat, auteur_est_titulaire, membres_vus, attendus, termes, texte,
        nb_pieces_non_lues(message["a_pieces"], _pieces(con, message)), maintenant,
        verification=paroles.verification(ctx.conf))
    demande["chat_individuel"] = chat_individuel
    demande["membres_pre_flight"] = groupe_sans_garde       # attendus = membres confirmés au pre-flight
    refus = regles.controler_envoi(demande) + refus_loc + refus_marque + refus_images
    if html is not None and controle_taille_teams(html)[1]:
        ctx.avertir(controle_taille_teams(html)[1])
    if prop and not any(r["code"] == "proposition_non_validee" for r in refus):
        # même en mode auto : une proposition déjà envoyée ou refusée par le titulaire ne part pas
        if prop["etat"] == "envoyee" or (reponse and reponse["reponse"] in ("refuse", "sans_suite")):
            refus.append({"code": "proposition_non_validee", "regle": "proposition",
                          "raison": i18n.t("regles.proposition_non_validee", detail=(
                              i18n.t("regles.proposition_deja_envoyee") if prop["etat"] == "envoyee"
                              else i18n.t("msg.services_envoi.refused_by_owner")))})
    if prop is None and message["statut"] == "envoye":
        refus.append({"code": "message_deja_envoye", "regle": i18n.t("regle.envoi_unique"),
                      "raison": i18n.t("msg.services_envoi.message_already_sent_reply")})
    # ----: pre-flight confirmé, lié à ce texte, ce canal, ces destinataires, cette action
    inter_ids = [i["personne_id"] for i in sr.interlocuteurs(con, canal, message) if i["personne_id"] is not None]
    titulaire_ids = [r["id"] for r in depot.tous(con, "SELECT id FROM personne WHERE est_titulaire=1")]
    action_pf = "mail" if cible == "mail" else "message"
    accord = pfl.ecarts_accord(
        prop, reponse, parole, demande["verification"], texte, _destinataires(con, canal, message), bool(images),
        canal["type"] not in ("chat_groupe", "canal_equipe") or bool(garde_membres)
        or pfl.membres_confirmes(pf_membres)[0] is not None)
    ligne_pf = None
    if args.get("preflight") or not args.get("simuler"):
        ligne_pf, refus_pf = sp.verifier(con, args.get("preflight"), {
            "accord": accord, "action": action_pf, "canal_id": canal["id"], "texte_sha256": pfl.hash_texte(texte),
            "destinataires_ids": inter_ids, "ignorer_ids": titulaire_ids, "message_id": message["id"],
            "mandat_engagement": sp.engagement_du_mandat(con, mode),
            "empreinte_membres": pfl.empreinte_membres(membres_vus),      # composition du jour
            "maintenant": maintenant}, ligne=declare)
        refus += refus_pf
        if ligne_pf is not None:        # visum#113 : les images sont celles scellées à la confirmation
            refus += mailpur.verifier_images_scellees(images_scellees(ligne_pf), images)
    # ---- lot N18 : « la discussion a bougé » (indicatif) depuis la proposition, sinon depuis l'ouverture du pre-flight
    voie_auto = mode["envoi"] == "auto" and not demande["auto_suspendu"]
    bouge = None
    if ligne_pf is not None and pfl.etat_effectif(ligne_pf, maintenant) == "confirme":
        depuis = min(prop["cree_le"], ligne_pf["cree_le"]) if prop else ligne_pf["cree_le"]
        # envoi automatique : le titulaire ne doit pas avoir écrit après le message auquel on répond
        sans_accord = voie_auto and not regles.proposition_validee(demande["proposition"], parole, demande["verification"])
        bouge = sp.controle_bouge(con, ctx, ligne_pf, depuis, simule=bool(args.get("simuler")),
                                  reponse_a=message["recu_le"] if sans_accord else None)
        refus += bouge["refus"]
    texte_marque = regles.marquer_texte(texte, mode["marque"], mode["texte_marque"])
    resume = {"marque_calculee": regles.phrase_marque(mode["marque"], mode["texte_marque"], mail=cible == "mail"),
              "autorise": not refus, "simule": bool(args.get("simuler")), "mode": mode["envoi"],
              "voie": "auto" if voie_auto else "valide", "marque": mode["marque"],
              "marque_defaut": marque_defaut, "marque_surchargee": mode["marque"] != marque_defaut, "type_cible": cible,
              "texte_final": texte_marque, "html_teams": html, "refus": refus, "explication_mode": mode["explication"],
              "canal": canal.get("titre") or canal["ref_externe"],
              "preflight": args.get("preflight") or i18n.m("msg.services_envoi.preflight_absent")}
    if images:
        resume["images_en_ligne"] = public_images(images)
    if bouge is not None and bouge["nouveaux"]:
        resume["discussion_a_bouge"] = bouge["nouveaux"]
    if args.get("simuler"):
        return resume
    if refus:
        raise Refus(refus[0]["code"], refus[0]["raison"], refus[0].get("regle"), refus=refus)
    autorisation = sp.autorisation_envoi(ligne_pf, canal["ref_externe"] if cible != "mail" else None, maintenant)

    parole_trace = parole or (mandat and depot.un(con, "SELECT * FROM parole WHERE id=?", (mandat["parole_id"],)))
    ref_parole = paroles.libelle(parole_trace) if parole_trace else "-"
    if voie_auto:
        ref_parole = "mandat %s (%s)" % (mandat["id"], ref_parole)
    ref_parole += " ; %s" % sp.libelle_reference(ligne_pf["id"])
    type_journal = ("mail" if cible == "mail" else "teams-groupe" if groupe_sans_garde
                    else "teams-canal-auto" if cible == "canal_groupe" else "teams-chat")
    cible_journal = "titulaire-seul" if cible == "mail" else resume["canal"]
    destinataires = _destinataires(con, canal, message)

    # ---- RÉSERVATION atomique AVANT le POST : un seul envoi réel par proposition (index unique partiel)
    prop_id, envoi_id, proposition_creee = _reserver(
        con, ctx, prop, message, canal, mode, destinataires, texte, voie_auto, parole_trace, texte_marque, maintenant,
        preflight=ligne_pf)

    # ---- écriture externe : seulement ici, après tous les contrôles et la réservation
    libelle = getattr(conn, "LIBELLE", None) or canal["systeme"]
    try:
        with connecteurs.avec_compte(compte_cfg):
            if cible == "mail":
                sujet = args.get("objet") or "Re: %s" % (message.get("objet") or "")
                res = conn.envoyer_mail_titulaire(sujet, texte_marque, autorisation=autorisation)
            elif texte_brut:
                res = conn.envoyer_chat(canal["ref_externe"], texte_marque, html=False, autorisation=autorisation)
            else:
                extra = {"images": images_pour_connecteur(images, contenus_images)} if images else {}
                res = conn.envoyer_chat(canal["ref_externe"], html, html=True, autorisation=autorisation, **extra)
        http = (res or {}).get("http")
        if http and http >= 300:
            if http >= 500:
                raise ErreurEnvoiIncertain(i18n.t("msg.services_envoi.http_error_on_send", connecteur=libelle,
                                                  http=http), statut=http)
            raise ErreurExterne(i18n.t("msg.services_envoi.http_error_on_send", connecteur=libelle, http=http))
    except Exception as e:
        # certain : refus 4xx, erreur classée du connecteur avant le POST. Incertain : timeout, 5xx, tout le reste.
        certain = echec_certain(e)
        if certain:
            _liberer(con, envoi_id, prop_id if proposition_creee else None)
            raise
        _journaliser(ctx, _chemin_journal(), maintenant, type_journal + "-incertain", cible_journal, ref_parole,
                     texte_marque)
        raise ErreurExterne(i18n.t("msg.services_envoi.uncertain_send", id=envoi_id, type=type(e).__name__,
                                   detail=str(e)[:200]), code="ecriture_incertaine")
    ref_envoyee = (res or {}).get("ref_message")

    traces = {"journal": _chemin_journal()}
    _journaliser(ctx, traces["journal"], maintenant, type_journal, cible_journal, ref_parole, texte_marque)

    with depot.transaction(con):
        con.execute("UPDATE envoi SET ref_message=?, http=?, le=? WHERE id=?",
                    (ref_envoyee, (res or {}).get("http"), maintenant, envoi_id))
        depot.modifier(con, "proposition", prop_id, {"action": "envoye", "etat": "envoyee"}, par=ctx.par)
        depot.ajouter_etat(con, "message_statut", "message_id", message["id"], "envoye", par=ctx.par,
                           raison="envoi #%d" % envoi_id, le=maintenant)
        rafale_close = clore_rafale_envoi(con, ctx, canal["id"], message["id"], envoi_id, prop_id, maintenant)
        if ref_envoyee:
            depot.lier(con, "envoi", envoi_id, canal["systeme"], "message", ref_envoyee)
        if mode["marque"] != marque_defaut:
            depot.historiser(con, "envoi", envoi_id, "marque", marque_defaut, mode["marque"], ctx.par, parole_marque)
        marquer_canal_chaud(con, ctx, canal["id"], maintenant)
        differee = services_qualification.attacher_envoi(con, ctx, ligne_pf["id"], envoi_id, maintenant)

    compte_rendu = None
    if voie_auto:
        phase = depot.reglage(con, "phase", "adoption")
        cr = regles.phase_compte_rendu(phase, mandat.get("supervision"))
        compte_rendu = {"phase": phase, "apres_chaque": cr["apres_chaque"], "quotidien": cr["quotidien"],
                        "envoye": False}
        if canal["type"] == "notes":        # Le titulaire lit le chat en direct : ni compte rendu au titulaire, ni « à rapporter »
            compte_rendu["apres_chaque"] = compte_rendu["quotidien"] = False
            compte_rendu["raison"] = i18n.t("msg.services_envoi.notes_owner_reads_live")
        if compte_rendu["apres_chaque"] and not args.get("sans_pont"):
            try:
                r = notification.compte_rendu(con, ctx, composer_compte_rendu(
                    envoi_id, mandat, resume["canal"], destinataires, message, texte_marque, maintenant),
                    i18n.t("msg.services_envoi.report_summary", id=envoi_id))
                if r["canal"] == "bridge":
                    fil = r["fil"]
                    compte_rendu.update({"envoye": True, "canal_fil": int(fil), "canal_msg": r["message_id"]})
                    depot.lier(con, "envoi", envoi_id, "bridge", "compte_rendu", "%s/%s" % (fil, r["message_id"]))
                else:           # dans le chat de notes ; le lien `compte_rendu` le retire des « à rapporter »
                    compte_rendu.update({"envoye": True, "notes_envoi": r["envoi_id"]})
                    depot.lier(con, "envoi", envoi_id, "bridge", "compte_rendu", "notes/%s" % r["envoi_id"])
            except ErreurExterne as e:
                compte_rendu["erreur"] = str(e)
                ctx.avertir(i18n.m("msg.services_envoi.report_not_sent", erreur=e))
    resume.update({"envoye": True, "envoi_id": envoi_id, "proposition_id": prop_id, "ref_message": ref_envoyee,
                   "http": (res or {}).get("http"), "message_statut": "envoye", "parole": ref_parole,
                   "journal": traces["journal"], "compte_rendu": compte_rendu, "html": html,
                   **services_suite.apres_envoi(con, envoi_id, message["id"] if message else None)})
    controle_images = relecture_images(ctx, images, res)
    if controle_images is not None:
        resume["controle_images"] = controle_images
    if rafale_close:
        resume["messages_clos_rafale"] = rafale_close
    if differee:
        resume["qualification_differee"] = differee
    resume.update(services_brief._essayer(ctx, "memory_prompts", lambda: services_memory_prompts.pour_envoi(
        con, ctx, canal=canal, message=message, preflight=ligne_pf, destinataires_ids=inter_ids,
        exclure_non_qualifies=bool((resume.get("qualification_differee") or {}).get("contacts"))), {}))
    return resume


def cmd_rafale_reprendre(con, args, ctx):
    """Backfill `propose` burst messages left open after a completed send.
    Read-only by default (`--dry-run`); writes only with `--apply`."""
    if args.get("a_sec") and args.get("appliquer"):
        raise ErreurUsage(i18n.t("msg.services_envoi.dry_run_or_apply"))
    appliquer = bool(args.get("appliquer"))
    a_sec = not appliquer
    canaux = [r["canal_id"] for r in depot.tous(con, "SELECT DISTINCT canal_id FROM message WHERE statut='propose'")]
    if canaux:
        ph = ",".join("?" * len(canaux))
        envois = depot.tous(
            con,
            "SELECT id, proposition_id, message_id, canal_id, type, simule, http, ref_message, le FROM envoi "
            "WHERE simule=0 AND type IN ('message','mail') AND (http IS NOT NULL OR ref_message IS NOT NULL) "
            "AND canal_id IN (%s)" % ph,
            canaux,
        )
        propositions = depot.tous(
            con, "SELECT id, message_id, canal_id, etat, cree_le FROM proposition WHERE canal_id IN (%s)" % ph, canaux
        )
        messages = depot.tous(
            con,
            "SELECT id, canal_id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id FROM message "
            "WHERE canal_id IN (%s)" % ph,
            canaux,
        )
        messages_par_canal = {}
        for m in messages:
            messages_par_canal.setdefault(m["canal_id"], []).append(m)
        statuts_proposes = depot.tous(
            con,
            "SELECT id, message_id, le, raison FROM message_statut "
            "WHERE statut='propose' AND message_id IN ("
            "SELECT id FROM message WHERE canal_id IN (%s) AND statut='propose') ORDER BY le, id" % ph,
            canaux,
        )
        plan = regles.plan_rattrapage_rafales(envois, propositions, messages_par_canal, statuts_proposes)
    else:
        plan = []

    if appliquer and plan:
        maintenant = ctx.maintenant()
        with depot.transaction(con):
            for item in plan:
                depot.ajouter_etat(
                    con, "message_statut", "message_id", item["message_id"], "envoye",
                    par=ctx.par, raison=item["raison"], le=maintenant,
                )

    return {
        "a_sec": a_sec,
        "total": len(plan),
        "messages": plan,
        "messages_clos": [x["message_id"] for x in plan] if appliquer else [],
        "message": (i18n.t("msg.services_envoi.backfill_bursts_dry_run", n=len(plan)) if a_sec
                    else i18n.t("msg.services_envoi.backfill_bursts_applied", n=len(plan))),
    }


# ====================================================================== registre : lecture et bilans

def cmd_registre_voir(con, args, ctx):
    cond, p = [], []
    for cle, col in (("message", "r.message_id"), ("jugement", "r.jugement_auto"), ("verdict", "r.verdict"),
                     ("action", "r.action")):
        if args.get(cle):
            cond.append(col + "=?")
            p.append(args[cle])
    rows = depot.tous(con, """
      SELECT r.*, pe.nom AS personne, s.slug AS sujet, c.titre AS canal, pr.texte AS texte_propose
      FROM v_registre r LEFT JOIN personne pe ON pe.id=r.personne_id LEFT JOIN sujet s ON s.id=r.sujet_id
      LEFT JOIN canal c ON c.id=r.canal_id LEFT JOIN proposition pr ON pr.id=r.proposition_id
      %s ORDER BY r.proposition_id DESC LIMIT ?""" % ("WHERE " + " AND ".join(cond) if cond else ""),
                      p + [coupure.limite_sql(args, 30)])
    info = coupure.signaler(con, ctx, len(rows), "v_registre r LEFT JOIN personne pe ON pe.id=r.personne_id "
                            "LEFT JOIN sujet s ON s.id=r.sujet_id LEFT JOIN canal c ON c.id=r.canal_id "
                            + ("WHERE " + " AND ".join(cond) if cond else ""), p)
    return {"lignes": rows, **info}


def cmd_registre_bilan(con, args, ctx):
    depuis = None
    if args.get("semaine"):
        depuis = temps.vers_utc_iso(temps.analyser(ctx.maintenant()) - timedelta(days=7))
    ou, p = ("WHERE r.cree_le>=?", [depuis]) if depuis else ("", [])
    lignes = depot.tous(con, """
      SELECT r.personne_id, r.sujet_id, pe.nom AS personne, s.slug AS sujet, COUNT(*) AS total,
        COALESCE(SUM(r.action='rien'),0) AS sans_action, COALESCE(SUM(r.action='propose'),0) AS proposees,
        COALESCE(SUM(r.action='envoye'),0) AS envoyees, COALESCE(SUM(r.reponse IS NOT NULL),0) AS decidees,
        COALESCE(SUM(r.verdict='juste'),0) AS justes,
        COALESCE(SUM(r.verdict='a_tort_prudent'),0) AS a_tort_prudent,
        COALESCE(SUM(r.verdict='a_tort_audacieux'),0) AS a_tort_audacieux,
        COALESCE(SUM(r.reponse IS NOT NULL AND r.verdict='a_constater'),0) AS a_constater
      FROM v_registre r LEFT JOIN personne pe ON pe.id=r.personne_id LEFT JOIN sujet s ON s.id=r.sujet_id
      %s GROUP BY r.personne_id, r.sujet_id ORDER BY total DESC""" % ou, p)
    for l in lignes:
        jug = l["justes"] + l["a_tort_prudent"] + l["a_tort_audacieux"]
        l["justesse"] = round(l["justes"] / jug, 2) if jug else None
    envois_auto = depot.un(con, "SELECT COUNT(*) AS n FROM envoi WHERE mode='auto' AND simule=0"
                                + (" AND le>=?" if depuis else ""), [depuis] if depuis else [])["n"]
    return {"depuis": depuis, "lignes": lignes, "total_lignes": len(lignes), "envois_automatiques": envois_auto,
            "note": i18n.t("msg.services_envoi.summary_accuracy_note")}


def cmd_candidats(con, args, ctx):
    lignes = sr.candidats(con)
    return {"candidats": lignes, "total": len(lignes),
            "note": i18n.t("msg.services_envoi.candidates_note")}


def cmd_compte_rendu_envois(con, args, ctx):
    """Envois automatiques non rapportés au titulaire ; les marque rapportés (sauf --lecture). Pour le point quotidien."""
    rows = depot.envois_auto_non_rapportes(con)
    if not args.get("lecture"):
        with depot.transaction(con):
            for r in rows:
                depot.lier(con, "envoi", r["id"], "bridge", "compte_rendu", "quotidien")
    for r in rows:
        r["le_paris"] = temps.heure_locale(r["le"])
    return {"non_rapportes": rows, "total": len(rows), "marques_rapportes": not args.get("lecture")}


# ====================================================================== déclaration

_JUGEMENT = [("--jugement", {"required": True, "choices": ("oui", "non"),
                             "help": "`auto YES/NO` judgment: could this reply have been sent on its own?"}),
             ("--raison", {"required": True, "help": "the \"because ...\" of the judgment"}),
             ("--options", {"action": "append", "help": "option offered to the owner (repeatable)"})]

COMMANDES = [
    {"nom": "registre noter", "aide": "add a decision-log entry for a message calling for a reply, even without action",
     "args": [("message", {"type": int}), *_JUGEMENT,
              ("--texte", {"help": "the reply the agent would have proposed"}), ("--fichier", {})],
     "fn": cmd_registre_noter},
    {"nom": "registre voir", "aide": "decision-log entries",
     "args": [("--message", {"type": int}), ("--jugement", {"choices": ("oui", "non")}),
              ("--verdict", {"choices": ("juste", "a_tort_prudent", "a_tort_audacieux", "a_constater")}),
              ("--action", {"choices": ("rien", "propose", "envoye")}), ("--limite", {"type": int})],
     "fn": cmd_registre_voir},
    {"nom": "registre bilan", "aide": "judgment accuracy by person x topic (--week: last 7 days)",
     "args": [("--semaine", {"action": "store_true"})], "fn": cmd_registre_bilan},
    {"nom": "candidats", "aide": "decision log stats by conversation x person x topic (candidates view)",
     "args": [], "fn": cmd_candidats},
    {"nom": "proposer",
     "aide": "propose a reply: locks the mode, marks the message as proposed, records the draft without posting a card",
     "args": [("message", {"type": int, "nargs": "?", "help": "message being replied to (or --person)"}),
              ("--personne", {"action": "append",
                              "help": "first message to this person, without an original message (existing one-to-one "
                                      "chat, otherwise created at send time); repeatable: new group conversation"}),
              ("--compte", {"help": "target account (slug or identifier), with --person"}),
              ("--texte", {}), ("--fichier", {}), *_JUGEMENT,
              ("--exact", {"action": "store_true", "help": "target exactly this message (not the last one of the same "
                                                           "person's burst in the conversation)"}),
              ("--malgre-reaction", {"action": "store_true", "dest": "malgre_reaction",
                                     "help": "propose even if the owner already reacted to the message"})],
     "fn": cmd_proposer},
    {"nom": "proposition decider", "aide": "log the owner's answer (verified word) and compute the verdict",
     "args": [("id", {"type": int}),
              ("--reponse", {"required": True, "choices": ("valide_tel_quel", "corrige", "refuse", "sans_suite")}),
              ("--parole", {"required": True, "help": "the owner's approval: where and when they said yes"}),
              ("--texte-final", {}), ("--remarque", {})], "fn": cmd_proposition_decider},
    {"nom": "proposition lister", "aide": "the replies proposed (--all: every entry of the decision log)",
     "args": [("--etat", {"choices": ("ouverte", "decidee", "envoyee", "abandonnee")}),
              ("--message", {"type": int}), ("--limite", {"type": int}),
              ("--toutes", {"action": "store_true", "help": "with the entries of the decision log that propose nothing"})],
     "fn": cmd_proposition_lister},
    {"nom": "proposition voir", "aide": "inspect a proposal, the owner's answers, and sends",
     "args": [("id", {"type": int})], "fn": cmd_proposition_voir},
    {"nom": "envoyer",
     "aide": "send according to the matrix (all applicable refusals returned together); --dry-run sends nothing",
     "args": [("--proposition", {"type": int}), ("--message", {"type": int}),
              ("--personne", {"action": "append",
                              "help": "first message to this person (one-to-one chat; under a mandate, with --text); "
                                      "repeatable: group conversation"}),
              ("--compte", {"help": "target account (slug or identifier), with --person"}),
              ("--texte", {}), ("--fichier", {"help": "with --person: read the text from a file"}),
              ("--marque", {"choices": ("marquee", "ninja"),
                            "help": "override the matrix mark; switching to ninja (matrix: marked) requires --approval"}),
              ("--parole", {"help": "the owner's approval, required to switch from marked to ninja"}),
              ("--objet", {"help": "mail subject (mail reply to the owner; for a third party: `mail forward|reply|create`)"}),
              ("--inline", {"action": "append", "metavar": "NAME=PATH",
                            "help": "Teams: image shown in the body at the placeholder [image: NAME] (PNG, JPEG, GIF; "
                                    "repeatable); must match the images sealed at the pre-flight confirmation"}),
              ("--preflight", {"help": "CONFIRMED pre-flight reference (PF-12): required unless --dry-run"}),
              ("--simuler", {"action": "store_true"}),
              ("--sans-pont", {"action": "store_true", "help": "skip immediate notification to the control bridge"})],
     "fn": cmd_envoyer},
    {"nom": "compte-rendu envois",
     "aide": "automatic sends not yet reported to the owner, marked as reported (daily check-in)",
     "args": [("--lecture", {"action": "store_true", "help": "do not mark them as reported"})],
     "fn": cmd_compte_rendu_envois},
    {"nom": "message rafale-reprendre",
     "aide": "close proposed burst messages left open after a completed send; dry run by default, --apply writes",
     "args": [("--a-sec", {"action": "store_true", "help": "dry run: list messages without writing (default)"}),
              ("--appliquer", {"action": "store_true",
                               "help": "mark the listed burst messages as sent (reason: burst_of_send #ID)"})],
     "fn": cmd_rafale_reprendre},
]
