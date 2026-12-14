"""Démarrer un chat Teams à deux.

Un premier message à une personne, sans message d'origine : `preflight ouvrir --action message --destinataire P` (sans
`--canal` ni `--message`), `proposer --personne P`, `envoyer --proposition ID` (ou `envoyer --personne P` sous mandat).
Mêmes garde-fous que tout envoi : matrice (la personne est l'interlocuteur), proposition validée par le titulaire ou mandat
actif, marque, engagement, interrupteur, pre-flight confirmé et consommé une fois, réservation avant l'écriture, jamais de
rejeu.

- Un chat 1-à-1 déjà connu en base avec la personne est RÉUTILISÉ (message posté dans ce chat, membres relus à Graph).
- Sinon un canal « pseudo » (`chat_1a1`, référence `chat-nouveau:<personne>`) est créé en base par le pre-flight ; le chat Teams
  n'est créé qu'à l'envoi (`connecteur.envoyer_nouveau_chat` : `POST /chats` oneOnOne, que Graph rend existant s'il y en a déjà
  un, membres relus et comparés, puis le message). Le canal pseudo prend alors l'identifiant réel (ou l'envoi est rattaché au
  canal déjà connu sous cet identifiant) et la collecte le suit comme tout chat.
Discussion à plusieurs : `preflight ouvrir --action message --destinataire A --destinataire B [--titre-discussion T]`
(2 destinataires ou plus, titulaire exclu) prépare un canal pseudo `chat_groupe` (`chat-groupe-nouveau:<ids>`) ; `proposer
--personne A --personne B`, `envoyer --proposition ID`. À l'envoi (`connecteur.envoyer_nouveau_groupe`) : `POST /chats` group
(Graph crée un NOUVEAU chat à chaque appel : jamais de rejeu), membres relus = exactement le titulaire et les destinataires,
puis le message. Un groupe créé resté sans message est retenu sur le canal pseudo (lien `graph/chat_cree`) : un nouvel essai y
poste au lieu d'en créer un autre. Une discussion de groupe déjà connue avec les mêmes membres n'est jamais réutilisée
(avertissement : y écrire avec `--canal`).
Règles pures : `noyau/chat.py`.
"""
import json
import sqlite3

from .connecteurs import registre
from . import i18n, notification, paroles, services_brief, services_envoi as se, services_memory_prompts, services_preflight as sp, services_regles as sr, services_style as ss
from . import services_qualification
from .erreurs import ErreurExterne, ErreurUsage, Refus
from .noyau import chat as ch, contenu, depot, mail as mailpur, preflight as pfl, regles, tone
from .services_memoire import resoudre_personne



# ====================================================================== résolutions

def titulaire_ids(con):
    return [r["id"] for r in depot.tous(con, "SELECT id FROM personne WHERE est_titulaire=1")]


def chats_connus(con, personne_id):
    """Chats 1-à-1 (Microsoft 365) où la personne est membre connu ou autrice, avec leurs membres connus (canal_membre et
    auteurs des messages) et leur dernière activité."""
    rows = depot.tous(con, """SELECT c.id, c.type, c.ref_externe,
            (SELECT MAX(recu_le) FROM message m WHERE m.canal_id=c.id) AS dernier
        FROM canal c WHERE c.systeme=? AND c.type='chat_1a1' AND (
            c.id IN (SELECT canal_id FROM canal_membre WHERE personne_id=? AND parti_le IS NULL)
            OR c.id IN (SELECT canal_id FROM message WHERE auteur_personne_id=?))""", (registre.systeme(), personne_id, personne_id))
    for r in rows:
        r["membres"] = sorted({x["pid"] for x in depot.tous(con, """
            SELECT personne_id AS pid FROM canal_membre WHERE canal_id=? AND parti_le IS NULL AND personne_id IS NOT NULL
            UNION SELECT DISTINCT auteur_personne_id FROM message WHERE canal_id=? AND auteur_personne_id IS NOT NULL""",
                                                             (r["id"], r["id"]))})
        if membre_inconnu(con, r["id"]):    # visum#144 : un compte sans fiche dans ce chat, ce n'est pas celui de la personne
            r["membres"].append(INCONNU)
    return rows


INCONNU = 0         # aucune fiche n'a cet id


def membre_inconnu(con, canal_id):
    """Un membre de ce chat, autre que le titulaire, a un compte noté mais pas de fiche (identité retirée)."""
    from . import services_canal_membres
    libres = depot.tous(con, "SELECT mail FROM canal_membre WHERE canal_id=? AND parti_le IS NULL AND personne_id IS NULL "
                             "AND ref_compte IS NOT NULL", (canal_id,))
    if not libres:
        return False
    moi = services_canal_membres.adresses_titulaire_en_base(con)
    return any((r["mail"] or "").lower() not in moi for r in libres)


def identites(con, personne_id):
    return depot.tous(con, "SELECT type, valeur FROM identite WHERE personne_id=? AND valide_au IS NULL", (personne_id,))


def _compte(con, ctx):
    """Le compte et l'espace d'un canal pseudo : ceux du compte qui créera le chat (visum#135)."""
    from . import collecte
    compte_id, espace_id = collecte.compte_lu(con, ctx.conf, registre.systeme())
    return {"compte_id": compte_id, "espace_id": espace_id}


def canal_pseudo(con, personne, ctx=None):
    """Le canal pseudo de cette personne ; avec `ctx`, créé s'il manque."""
    ref = ch.ref_pseudo(personne["id"])
    c = depot.un(con, "SELECT * FROM canal WHERE systeme=? AND ref_externe=?", (registre.systeme(), ref))
    if c is None and ctx is not None:
        with depot.transaction(con):
            cid = depot.inserer(con, "canal", {"systeme": registre.systeme(), "type": "chat_1a1", "ref_externe": ref,
                                               "titre": i18n.t("msg.services_chat.pseudo_title", nom=personne["nom"]),
                                               **_compte(con, ctx)}, par="code", tracer=True)
        c = depot.un(con, "SELECT * FROM canal WHERE id=?", (cid,))
    return c


def chat_de_personne(con, personne):
    """{canal, existant, pseudo, ecartes, cible}. `existant` : chat 1-à-1 déjà connu (réutilisé). Sinon le canal pseudo
    (None s'il manque : seul le pre-flight le crée), et la cible Graph de la création (`noyau.chat.cible_connecteur`)."""
    if personne["est_titulaire"]:
        raise ErreurUsage(i18n.t("msg.services_chat.owner_himself"))
    choix = ch.choisir_chat_existant(chats_connus(con, personne["id"]), personne["id"], titulaire_ids(con))
    if choix["canal_id"] is not None:
        return {"canal": depot.un(con, "SELECT * FROM canal WHERE id=?", (choix["canal_id"],)), "existant": True,
                "pseudo": False, "ecartes": choix["ecartes"], "cible": None}
    return {"canal": canal_pseudo(con, personne), "existant": False, "pseudo": True, "ecartes": [],
            "cible": ch.cible_connecteur(identites(con, personne["id"]))}


def personne_du_canal(con, canal):
    """La personne d'un chat à deux : celle du canal pseudo, ou l'unique membre connu autre que le titulaire d'un 1-à-1."""
    pid = ch.personne_de_ref(canal["ref_externe"])
    if pid is None and canal["type"] == "chat_1a1":
        titulaire = set(titulaire_ids(con))
        autres = {r["personne_id"] for r in depot.tous(
            con, "SELECT personne_id FROM canal_membre WHERE canal_id=? AND parti_le IS NULL AND personne_id IS NOT NULL",
            (canal["id"],))} - titulaire
        if len(autres) == 1:
            pid = autres.pop()
    if pid is None:
        raise ErreurUsage(i18n.t("msg.services_chat.not_known_pair_chat", canal=canal["id"]))
    return depot.un(con, "SELECT * FROM personne WHERE id=?", (pid,))


def personnes_du_canal(con, canal):
    """Destinataires d'un premier message : ceux d'un canal pseudo de groupe, sinon la personne du chat à deux."""
    ids = ch.personnes_de_ref_groupe(canal["ref_externe"])
    if ids is None:
        return [personne_du_canal(con, canal)]
    personnes = [depot.un(con, "SELECT * FROM personne WHERE id=?", (i,)) for i in ids]
    if any(x is None for x in personnes):
        raise ErreurUsage(i18n.t("msg.services_chat.group_recipient_gone", canal=canal["id"]))
    return personnes


def resoudre_destinataires(con, refs):
    """Personnes visées (sans doublon, titulaire exclu : il est toujours membre)."""
    personnes, vus = [], set()
    for ref in refs or []:
        if not str(ref).strip():
            continue
        pe = resoudre_personne(con, ref, None, exact=True)
        if pe["id"] not in vus and not pe["est_titulaire"]:
            vus.add(pe["id"])
            personnes.append(pe)
    return personnes


def groupes_connus(con, personne_ids):
    """Discussions de groupe déjà connues dont les membres connus, hors titulaire, sont exactement ces personnes."""
    marques = ",".join("?" * len(personne_ids))
    rows = depot.tous(con, """SELECT c.id, c.type, c.ref_externe, c.titre FROM canal c WHERE c.systeme=?
        AND c.type='chat_groupe' AND c.id IN (SELECT canal_id FROM canal_membre WHERE parti_le IS NULL AND personne_id IN (%s))"""
                      % marques, [registre.systeme()] + list(personne_ids))
    for r in rows:
        r["membres"] = sorted({x["pid"] for x in depot.tous(con, """
            SELECT personne_id AS pid FROM canal_membre WHERE canal_id=? AND parti_le IS NULL AND personne_id IS NOT NULL
            UNION SELECT DISTINCT auteur_personne_id FROM message WHERE canal_id=? AND auteur_personne_id IS NOT NULL""",
                                                             (r["id"], r["id"]))})
    ids = set(ch.choisir_groupe_existant(rows, personne_ids, titulaire_ids(con)))
    return [r for r in rows if r["id"] in ids]


def titre_groupe(personnes):
    return i18n.t("msg.services_chat.group_title", noms=", ".join(x["nom"] for x in personnes))


def canal_pseudo_groupe(con, personnes, ctx=None):
    ref = ch.ref_pseudo_groupe([x["id"] for x in personnes])
    c = depot.un(con, "SELECT * FROM canal WHERE systeme=? AND ref_externe=?", (registre.systeme(), ref))
    if c is None and ctx is not None:
        with depot.transaction(con):
            cid = depot.inserer(con, "canal", {"systeme": registre.systeme(), "type": "chat_groupe", "ref_externe": ref,
                                               "titre": titre_groupe(personnes), **_compte(con, ctx)},
                                par="code", tracer=True)
        c = depot.un(con, "SELECT * FROM canal WHERE id=?", (cid,))
    return c


def cibles_groupe(con, personnes):
    return ch.cibles_connecteur([{"personne_id": x["id"], "nom": x["nom"], "identites": identites(con, x["id"])}
                            for x in personnes])


def chat_cree_sans_message(con, canal):
    """Groupe déjà créé par un essai précédent resté sans message (lien `graph/chat_cree` du canal pseudo), sinon None."""
    r = depot.un(con, "SELECT valeur FROM lien WHERE objet_table='canal' AND objet_id=? AND systeme=? AND type='chat_cree' "
                      "ORDER BY id DESC LIMIT 1", (canal["id"], registre.systeme()))
    return r["valeur"] if r else None


def rendu_groupe(canal, personnes, cg, titre_discussion=None, existants=(), chat_cree=None):
    """Bloc `nouveau_chat` d'une discussion à plusieurs : les membres EXACTS qui seront invités."""
    return {"discussion_a_plusieurs": True, "chat_existant": False, "canal_id": canal["id"] if canal else None,
            "titre_discussion": titre_discussion or None,
            "membres_invites": [{"personne": "titulaire", "invite": i18n.t("msg.services_chat.me_owner_account"), "par": "jeton"}] + [
                {"personne": c["nom"], "personne_id": c["personne_id"], "invite": c["utilisateur"], "par": c["par"]}
                for c in cg["cibles"]],
            "avertissements": cg["avertissements"], "refus": cg["refus"],
            "groupes_connus_memes_membres": [{"canal_id": g["id"], "titre": g["titre"]} for g in existants],
            "chat_deja_cree": chat_cree,
            "note": i18n.t("msg.services_chat.group_already_created", chat=chat_cree) if chat_cree else
                    i18n.t("msg.services_chat.group_created_on_send")}


def rendu_chat(res, personne):
    """Bloc `nouveau_chat` du pre-flight et de l'envoi."""
    if res["existant"]:
        return {"personne": personne["nom"], "chat_existant": True, "canal_id": res["canal"]["id"],
                "note": i18n.t("msg.services_chat.pair_chat_reused")
                        + (i18n.t("msg.services_chat.other_pair_chats_skipped", ids=", ".join("#%s" % i for i in res["ecartes"]))
                           if res["ecartes"] else "")}
    c = res["cible"]
    return {"personne": personne["nom"], "chat_existant": False, "canal_id": res["canal"]["id"] if res["canal"] else None,
            "invite": c["utilisateur"], "par": c["par"], "avertissement": c["avertissement"], "refus": c["refus"],
            "note": i18n.t("msg.services_chat.pair_chat_created_on_send")}


# ====================================================================== pre-flight

def preparer_ouverture(con, ctx, args):
    """`preflight ouvrir --action message --destinataire P` sans --canal ni --message : le chat à deux avec P (réutilisé ou
    pseudo, créé en base) ; avec 2 destinataires ou plus (titulaire exclu), une NOUVELLE discussion à plusieurs.
    Rend {canal, rendu}."""
    dest = [x for x in (args.get("destinataire") or []) if str(x).strip()]
    personnes = resoudre_destinataires(con, dest)
    if len(personnes) >= 2:
        return preparer_groupe(con, ctx, personnes, args.get("titre_discussion"))
    if args.get("titre_discussion"):
        raise ErreurUsage(i18n.t("msg.services_chat.title_only_for_group"))
    if len(dest) != 1:
        raise ErreurUsage(i18n.t("msg.services_chat.first_message_recipients"))
    personne = resoudre_personne(con, dest[0], None, exact=True)
    res = chat_de_personne(con, personne)
    if res["pseudo"]:
        if res["cible"]["refus"]:
            raise Refus("nouveau_chat_impossible", "%s : %s" % (personne["nom"], res["cible"]["refus"]),
                        i18n.t("msg.services_chat.rule_pair_chat"))
        res["canal"] = canal_pseudo(con, personne, ctx)
        if res["cible"]["avertissement"]:
            ctx.avertir(res["cible"]["avertissement"])
    else:
        ctx.avertir(i18n.t("msg.services_chat.pair_chat_known_with", nom=personne["nom"], canal=res["canal"]["id"]))
    return {"canal": res["canal"], "rendu": rendu_chat(res, personne)}


def preparer_groupe(con, ctx, personnes, titre_discussion=None):
    """Discussion à plusieurs : cibles Graph de chacun (refus si une identité manque ou est ambiguë), canal pseudo
    créé en base, avertissement si un groupe connu a déjà exactement ces membres (jamais réutilisé)."""
    cg = cibles_groupe(con, personnes)
    if cg["refus"]:
        raise Refus("nouveau_chat_impossible", i18n.sep_liste().join(cg["refus"]), i18n.t("msg.services_chat.rule_group"))
    for w in cg["avertissements"]:
        ctx.avertir(w)
    existants = groupes_connus(con, [x["id"] for x in personnes])
    if existants:
        ctx.avertir(i18n.t("msg.services_chat.group_same_members_known", ids=", ".join("#%s" % g["id"] for g in existants)))
    canal = canal_pseudo_groupe(con, personnes, ctx)
    titre = str(titre_discussion or "").strip() or None
    return {"canal": canal, "rendu": rendu_groupe(canal, personnes, cg, titre, existants, chat_cree_sans_message(con, canal))}


# ====================================================================== proposer

def noms(personnes):
    return ", ".join(x["nom"] for x in personnes)


def mode_personnes(con, ctx, canal, personnes, lecture=False):
    """Mode de la matrice pour un premier message à ces personnes (pas de message d'origine, donc aucun sujet explicite).
    Plusieurs destinataires : chacun résolu, le plus prudent gagne (`regles.resoudre_mode`)."""
    if not lecture:
        sr.expirer_echus(con, ctx)
    contexte = sr.contexte_mode(con, canal, None, personne_id=personnes[0]["id"])
    contexte["interlocuteurs"] = [{"personne_id": x["id"], "groupes": sr.groupes_de(con, x["id"])} for x in personnes]
    mode = regles.resoudre_mode(sr.charger_matrice(con, ctx.maintenant() if lecture else None), contexte)
    mode["explication"] = list(mode["explication"]) + [
        i18n.t("msg.services_chat.mode_first_message", noms=noms(personnes))]
    return sr.en_reponse(con, mode, canal, None)


def mode_personne(con, ctx, canal, personne, lecture=False):
    return mode_personnes(con, ctx, canal, [personne], lecture)


def _refs_personnes(valeur):
    return [x for x in (valeur if isinstance(valeur, (list, tuple)) else [valeur]) if x is not None and str(x).strip()]


def cible_proposer(con, ctx, args):
    """(personnes, canal, résolution) visés par `proposer --personne` (répétable) : une personne = le chat à deux connu, sinon
    le canal pseudo ; plusieurs = le canal pseudo de la discussion à plusieurs. Le canal pseudo doit exister (le pre-flight le
    crée)."""
    refs = _refs_personnes(args["personne"])
    personnes = resoudre_destinataires(con, refs)
    if len(personnes) >= 2:
        canal = canal_pseudo_groupe(con, personnes)
        if canal is None:
            raise ErreurUsage(i18n.m("msg.services_chat.no_group_prepared", noms=noms(personnes),
                                     destinataires=" ".join("--recipient %s" % x["id"] for x in personnes)))
        cg = cibles_groupe(con, personnes)
        if cg["refus"]:
            raise Refus("nouveau_chat_impossible", i18n.sep_liste().join(cg["refus"]), i18n.t("msg.services_chat.rule_group"))
        return personnes, canal, {"pseudo": True, "groupe": True, "cibles": cg, "canal": canal}
    if not personnes and len(refs) != 1:
        raise ErreurUsage(i18n.t("msg.services_chat.person_count"))
    # le titulaire seul : refusé par `chat_de_personne` (son chat de notes se vise par --canal)
    personne = personnes[0] if personnes else resoudre_personne(con, refs[0], None, exact=True)
    res = chat_de_personne(con, personne)
    if res["canal"] is None:
        raise ErreurUsage(i18n.m("msg.services_chat.no_pair_chat", nom=personne["nom"], id=personne["id"]))
    if res["pseudo"] and res["cible"]["refus"]:
        raise Refus("nouveau_chat_impossible", "%s : %s" % (personne["nom"], res["cible"]["refus"]),
                    i18n.t("msg.services_chat.rule_pair_chat"))
    return [personne], res["canal"], dict(res, groupe=False)


def rendu_resolution(con, personnes, res):
    if res.get("groupe"):
        return rendu_groupe(res["canal"], personnes, res["cibles"], i18n.t("msg.services_chat.title_from_preflight"), (),
                            chat_cree_sans_message(con, res["canal"]))
    return rendu_chat(res, personnes[0])


def cmd_proposer(con, args, ctx):
    """`proposer --personne P --texte …` : enregistre une proposition SANS message d'origine (aucune carte posée)."""
    texte = se._texte_arg(args)
    if not texte:
        raise ErreurUsage(i18n.t("msg.services_chat.text_required"))
    personnes, canal, res = cible_proposer(con, ctx, args)
    mode = mode_personnes(con, ctx, canal, personnes)
    if mode["envoi"] == "jamais":
        raise Refus("mode_jamais", i18n.t("msg.services_chat.matrix_forbids", noms=noms(personnes)),
                    "regle_mode %s" % mode["regle_mode_id"])
    for w in se.avertissements_texte(texte):
        ctx.avertir(w)
    marque_eff = mode.get("texte_marque") if mode.get("marque") == "marquee" else None
    content_check = contenu.controler_contenu(texte, cible=contenu.CIBLE_TEAMS, marque=marque_eff)
    for w in contenu.avertissements(content_check, inclure_bloquants=True):
        ctx.avertir(w)
    tone_check = ss.verifier_ton_ou_reutiliser(con, texte, canal, personne_ids=[x["id"] for x in personnes])
    if tone_check is not None:
        alerte_ton = tone.avertissement(tone_check)
        if alerte_ton:
            ctx.avertir(alerte_ton)
    options = args.get("options") or list(se.OPTIONS_DEFAUT)
    with depot.transaction(con):
        prop_id = depot.inserer(con, "proposition", {
            "message_id": None, "canal_id": canal["id"], "destinataires": noms(personnes), "texte": texte,
            "options": se._json_ou_none(options), "regle_mode_id": mode["regle_mode_id"], "envoi_calcule": mode["envoi"],
            "marque_calculee": mode["marque"], "jugement_auto": args["jugement"], "jugement_raison": args["raison"],
            "action": "propose",
            "tone_check": json.dumps(tone_check, ensure_ascii=False) if tone_check is not None else None}, par=ctx.par)
    prop = se._proposition(con, prop_id)
    sortie = {"proposition": prop, "mode": {k: mode[k] for k in ("envoi", "marque", "regle_mode_id", "explication")},
              **({"tone_check": tone_check} if tone_check is not None else {}),
              "content_check": content_check,
              "nouveau_chat": rendu_resolution(con, personnes, res), "bridge": None}
    sortie["carte"] = services_brief.carte(con, ctx, [], texte)
    savoir, montrees = services_brief.a_savoir(
        con, ctx, ("writing", "owner_card"), services_brief.situation(con, [x["id"] for x in personnes], canal),
        sans_proposition=prop_id, utile=False, a_verifier=False)
    sortie["a_savoir"] = savoir
    services_brief.tracer(con, ctx, montrees, prop_id)
    return sortie


# ====================================================================== envoyer

def envoi_incertain_du_canal(con, canal_id):
    return depot.un(con, "SELECT id, le FROM envoi WHERE canal_id=? AND type='message' AND simule=0 AND http IS NULL "
                         "AND ref_message IS NULL ORDER BY id DESC LIMIT 1", (canal_id,))


def appels_prevus(cible, ref_pseudo):
    return [{"methode": "POST", "chemin": "/chats", "role": i18n.t("msg.services_chat.call_create_pair"),
             "membres": [i18n.t("msg.services_chat.owner_me"), "%s (%s)" % (cible["utilisateur"], cible["par"])]},
            {"methode": "GET", "chemin": "/chats/{chat}/members", "role": i18n.t("msg.services_chat.call_reread_pair")},
            {"methode": "POST", "chemin": "/chats/{chat}/messages", "role": i18n.t("msg.services_chat.call_message")},
            {"base": i18n.t("msg.services_chat.call_channel_takes_id", ref=ref_pseudo)}]


def appels_prevus_groupe(cg, ref_pseudo, titre_discussion, chat_cree):
    appels = [] if chat_cree else [{
        "methode": "POST", "chemin": "/chats", "chatType": "group", "topic": titre_discussion,
        "role": i18n.t("msg.services_chat.call_create_group"),
        "membres": [i18n.t("msg.services_chat.owner_me") + ", owner"] + ["%s : %s (%s), owner" % (c["nom"], c["utilisateur"], c["par"])
                                                  for c in cg["cibles"]]}]
    return appels + [
        {"methode": "GET", "chemin": "/chats/%s/members" % (chat_cree or "{chat}"),
         "role": i18n.t("msg.services_chat.call_reread_group", n=len(cg["cibles"]))},
        {"methode": "POST", "chemin": "/chats/%s/messages" % (chat_cree or "{chat}"), "role": i18n.t("msg.services_chat.call_message")},
        {"base": i18n.t("msg.services_chat.call_channel_takes_id", ref=ref_pseudo)}]


def _correspondance(cibles, personnes):
    """[{personne_id, compte_id, mail}] pour rattacher les membres relus à leurs fiches."""
    sortie = []
    for i, x in enumerate(personnes):
        c = (cibles[i] if i < len(cibles) else None) or {}
        sortie.append({"personne_id": x["id"], "compte_id": c.get("compte_id"),
                       "mail": c.get("mail") or (c.get("utilisateur") if c.get("par") == "mail" else None)})
    return sortie


def rattacher_chat_cree(con, ctx, canal, chat_id, titre, correspondance, membres, maintenant):
    """Après création : le canal pseudo prend l'identifiant réel du chat (et `titre`), ou, si ce chat est déjà connu en base
    sous un autre canal, l'envoi y est rattaché. Membres relus enregistrés : le titulaire, et chaque destinataire reconnu par
    son id AAD ou son adresse (`correspondance` : [{personne_id, compte_id, mail}] ; une seule entrée = chat à deux, tout membre
    autre que le titulaire est elle). Rend l'id du canal final."""
    existant = depot.un(con, "SELECT * FROM canal WHERE systeme=? AND ref_externe=?", (registre.systeme(), chat_id))
    titulaire = titulaire_ids(con)
    moi = {}
    try:
        moi = se._connecteur().moi() or {}
    except Exception:       # noqa: BLE001 : la relecture d'identité ne doit pas faire perdre la trace de l'envoi
        moi = {}
    with depot.transaction(con):
        if existant is not None and existant["id"] != canal["id"]:
            cid = existant["id"]
        else:
            cid = canal["id"]
            depot.modifier(con, "canal", cid, {"ref_externe": chat_id, "titre": titre}, par=ctx.par)
            depot.lier(con, "canal", cid, registre.systeme(), "chat_id", chat_id)
        deja = {(r["mail"] or "").lower() for r in depot.tous(
            con, "SELECT mail FROM canal_membre WHERE canal_id=? AND parti_le IS NULL", (cid,))}
        for m in membres or []:
            mail = (m.get("mail") or "").lower()
            if mail and mail in deja:
                continue
            est_moi = (moi.get("compte_id") and m.get("compte_id") == moi.get("compte_id")) or \
                (mail and mail in [a.lower() for a in moi.get("adresses") or []])
            if est_moi:
                pid = titulaire[0] if titulaire else None
            elif len(correspondance) == 1:
                pid = correspondance[0]["personne_id"]
            else:
                pid = next((c["personne_id"] for c in correspondance if ch._est(m, c.get("compte_id"), [c.get("mail")])), None)
            depot.inserer(con, "canal_membre", {"canal_id": cid, "personne_id": pid,
                                                "mail": m.get("mail"), "nom": m.get("nom"), "attendu": 0, "vu_le": maintenant,
                                                "ref_compte": m.get("compte_id")})
    return cid


def envoyer(con, args, ctx):
    """`envoyer --proposition ID` (proposition sans message d'origine) ou `envoyer --personne P [--personne Q …] --texte …`
    (mandat). Chat à deux ou nouvelle discussion à plusieurs."""
    conn = se._connecteur()
    prop = reponse = parole = None
    if args.get("proposition"):
        if args.get("texte"):
            raise ErreurUsage(i18n.t("msg.services_chat.text_only_with_person"))
        prop = se._proposition(con, args["proposition"])
        canal = depot.un(con, "SELECT * FROM canal WHERE id=?", (prop["canal_id"],))
        if canal is None:
            raise ErreurUsage(i18n.t("msg.services_chat.proposal_without_channel", proposition=prop["id"]))
        personnes = personnes_du_canal(con, canal)
        if args.get("personne") and {x["id"] for x in resoudre_destinataires(con, _refs_personnes(args["personne"]))} \
                != {x["id"] for x in personnes}:
            raise ErreurUsage(i18n.t("msg.services_chat.person_mismatch", proposition=prop["id"], noms=noms(personnes)))
        reponse = depot.un(con, "SELECT * FROM reponse_titulaire WHERE proposition_id=? ORDER BY id DESC LIMIT 1", (prop["id"],))
        if reponse:
            parole = depot.un(con, "SELECT * FROM parole WHERE id=?", (reponse["parole_id"],))
        texte = ((reponse and reponse["texte_final"]) or prop["texte"] or "").strip()
    else:
        personnes, canal, _ = cible_proposer(con, ctx, args)
        texte = se._texte_arg(args)
    if not texte:
        raise ErreurUsage(i18n.t("msg.services_chat.empty_text"))
    se.exiger_reperes_message(texte, args.get("inline"))        # visum#113 : avant tout appel
    groupe = ch.est_ref_pseudo_groupe(canal["ref_externe"])
    pseudo = groupe or ch.est_ref_pseudo(canal["ref_externe"])
    personne = personnes[0]
    cible_creation = ch.cible_connecteur(identites(con, personne["id"])) if pseudo and not groupe else None
    cg = cibles_groupe(con, personnes) if groupe else None
    chat_cree = chat_cree_sans_message(con, canal) if groupe else None

    mode = mode_personnes(con, ctx, canal, personnes)
    marque_defaut = mode["marque"]
    types_garde = se._types_garde(con, canal["id"])
    surcharge, refus_marque, parole_marque = se.surcharge_marque(con, ctx, args, marque_defaut, types_garde, canal["type"])
    mode = dict(mode, marque=surcharge or marque_defaut)
    mandat = depot.un(con, "SELECT m.*, p.statut_verif AS parole_statut, p.source AS parole_source FROM mandat m "
                           "LEFT JOIN parole p ON p.id=m.parole_id WHERE m.id=?",
                      (mode["mandat_id"],)) if mode["mandat_id"] else None
    garde_membres, termes = se._garde(con, canal["id"])
    # discussion à plusieurs pas encore créée : un « chat » dont les membres sont relus et comparés par le connecteur
    # (exactement le titulaire et les destinataires), contrôle plus strict qu'une garde `membres_exacts`
    cible = "chat" if groupe else se.type_cible(canal["type"], bool(garde_membres))
    if pseudo:      # membres relus APRÈS la création, avant de poster (connecteur) : rien ne part sur un écart
        membres_vus, attendus = None, []
    else:
        membres_vus, attendus = se.membres_du_chat(conn, ctx, canal, cible, garde_membres,
                                                   connus=lambda: se.comptes_des_membres(con, canal["id"]))
    maintenant = ctx.maintenant()
    demande = se.assembler_demande(
        mode, depot.reglage(con, "auto_suspendu", "0") == "1", cible,
        prop and {"etat": prop["etat"], "parole_id": reponse and reponse["parole_id"],
                  "reponse": reponse and reponse["reponse"]},
        parole, mandat, False, membres_vus, attendus, termes, texte, 0, maintenant,
        verification=paroles.verification(ctx.conf))
    demande["chat_individuel"] = not pseudo and canal["type"] == "chat_1a1"
    images, contenus_images, refus_images = se.inspecter_images_message(ctx, conn, args.get("inline"))
    html = se.html_avec_images(se.html_message(texte, mode["marque"], mode["texte_marque"]), images)
    refus = regles.controler_envoi(demande) + se.controles_locaux(canal, texte, mode, html) + refus_marque + refus_images
    if se.controle_taille_teams(html)[1]:
        ctx.avertir(se.controle_taille_teams(html)[1])
    if prop and not any(r["code"] == "proposition_non_validee" for r in refus):
        if prop["etat"] == "envoyee" or (reponse and reponse["reponse"] in ("refuse", "sans_suite")):
            refus.append({"code": "proposition_non_validee", "regle": "proposition",
                          "raison": i18n.t("regles.proposition_non_validee", detail=i18n.t(
                              "regles.proposition_deja_envoyee" if prop["etat"] == "envoyee"
                              else "msg.services_chat.refused_by_owner"))})
    if prop and prop["message_id"] is not None:
        refus.append({"code": "proposition_avec_message", "regle": "",
                      "raison": i18n.m("msg.services_chat.proposal_has_message", proposition=prop["id"],
                                         message=prop["message_id"])})
    if cible_creation and cible_creation["refus"]:
        refus.append({"code": "nouveau_chat_impossible", "regle": i18n.t("msg.services_chat.rule_pair_chat"),
                      "raison": cible_creation["refus"]})
    if cg and cg["refus"]:
        refus.append({"code": "nouveau_chat_impossible", "regle": i18n.t("msg.services_chat.rule_group"),
                      "raison": i18n.sep_liste().join(cg["refus"])})
    inc = envoi_incertain_du_canal(con, canal["id"])
    if inc:
        refus.append({"code": "envoi_incertain", "regle": i18n.t("msg.services_chat.rule_single_send"),
                      "raison": i18n.m("msg.services_chat.uncertain_send_in_chat", envoi=inc["id"])})
    # a discussion not created yet: the connector rereads its members, exactly these, before posting
    accord = pfl.ecarts_accord(prop, reponse, parole, demande["verification"], texte, noms(personnes), bool(images),
                               bool(pseudo) or canal["type"] not in ("chat_groupe", "canal_equipe") or bool(garde_membres))
    ligne_pf = None
    if args.get("preflight") or not args.get("simuler"):
        ligne_pf, refus_pf = sp.verifier(con, args.get("preflight"), {
            "accord": accord,
            "action": "message", "canal_id": canal["id"], "texte_sha256": pfl.hash_texte(texte),
            "destinataires_ids": [x["id"] for x in personnes], "ignorer_ids": titulaire_ids(con), "message_id": None,
            "mandat_engagement": sp.engagement_du_mandat(con, mode), "maintenant": maintenant})
        refus += refus_pf
        if ligne_pf is not None:        # visum#113 : les images sont celles scellées à la confirmation
            refus += mailpur.verifier_images_scellees(se.images_scellees(ligne_pf), images)
    # nom de la discussion : celui déclaré au pre-flight (lié à sa référence), jamais un autre
    titre_discussion = (((ligne_pf or {}).get("contexte") or {}).get("nouveau_chat") or {}).get("titre_discussion") \
        if groupe else None
    voie_auto = mode["envoi"] == "auto" and not demande["auto_suspendu"]
    bouge = None
    if ligne_pf is not None and not pseudo and pfl.etat_effectif(ligne_pf, maintenant) == "confirme":
        depuis = min(prop["cree_le"], ligne_pf["cree_le"]) if prop else ligne_pf["cree_le"]
        sans_accord = voie_auto and not regles.proposition_validee(demande["proposition"], parole, demande["verification"])
        bouge = sp.controle_bouge(con, ctx, ligne_pf, depuis, simule=bool(args.get("simuler")), auto=sans_accord)
        refus += bouge["refus"]
    texte_marque = regles.marquer_texte(texte, mode["marque"], mode["texte_marque"])
    resume = {"marque_calculee": regles.phrase_marque(mode["marque"], mode["texte_marque"]),
              "autorise": not refus, "simule": bool(args.get("simuler")), "mode": mode["envoi"],
              "voie": "auto" if voie_auto else "valide", "marque": mode["marque"], "marque_defaut": marque_defaut,
              "marque_surchargee": mode["marque"] != marque_defaut, "type_cible": cible, "texte_final": texte_marque,
              "taille_texte": len(texte_marque), "taille_html_octets": len(html.encode("utf-8")),
              "limite_html_octets": se.LIMITE_HTML_TEAMS,
              "html_teams": html, "refus": refus, "explication_mode": mode["explication"], "personne": noms(personnes),
              "canal": canal.get("titre") or canal["ref_externe"], "nouveau_chat": pseudo,
              "preflight": args.get("preflight") or i18n.m("msg.services_chat.preflight_missing")}
    if images:
        resume["images_en_ligne"] = se.public_images(images)
    if groupe:
        rendu = rendu_groupe(canal, personnes, cg, titre_discussion, (), chat_cree)
        if ligne_pf is None:
            rendu["titre_discussion"] = i18n.t("msg.services_chat.title_see_preflight")
        resume["creation_du_chat"] = dict(rendu, appels_graph_prevus=appels_prevus_groupe(
            cg, canal["ref_externe"], titre_discussion, chat_cree) if not cg["refus"] else [])
    elif pseudo:
        resume["creation_du_chat"] = dict(rendu_chat({"existant": False, "canal": canal, "cible": cible_creation}, personne),
                                          appels_graph_prevus=appels_prevus(cible_creation, canal["ref_externe"])
                                          if cible_creation["utilisateur"] else [])
    if bouge is not None and bouge["nouveaux"]:
        resume["discussion_a_bouge"] = bouge["nouveaux"]
    if args.get("simuler"):
        return resume
    if refus:
        raise Refus(refus[0]["code"], refus[0]["raison"], refus[0].get("regle"), refus=refus)
    autorisation = sp.autorisation_envoi(ligne_pf, canal["ref_externe"], maintenant)

    parole_trace = parole or (mandat and depot.un(con, "SELECT * FROM parole WHERE id=?", (mandat["parole_id"],)))
    ref_parole = paroles.libelle(parole_trace) if parole_trace else "-"
    if voie_auto:
        ref_parole = "mandat %s (%s)" % (mandat["id"], ref_parole)
    ref_parole += " ; %s" % sp.libelle_reference(ligne_pf["id"])
    # même format que tout message Teams (`noyau/emetteur.TYPES_LOG`) : la cible est le nom de la (des) personne(s)
    type_journal = "teams-canal-auto" if cible == "canal_groupe" else "teams-chat"
    cible_journal = noms(personnes) if pseudo else resume["canal"]
    titre_final = (titre_discussion or noms(personnes)) if groupe else personne["nom"]
    correspondance = _correspondance(cg["cibles"], personnes) if groupe else _correspondance([cible_creation], personnes)

    # ---- RÉSERVATION atomique AVANT toute écriture Microsoft 365
    creee = False
    try:
        with depot.transaction(con):
            if prop is None:
                prop_id = depot.inserer(con, "proposition", {
                    "message_id": None, "canal_id": canal["id"], "destinataires": noms(personnes), "texte": texte,
                    "regle_mode_id": mode["regle_mode_id"], "envoi_calcule": mode["envoi"],
                    "marque_calculee": mode["marque"], "jugement_auto": "oui",
                    "jugement_raison": i18n.t("msg.services_chat.auto_send_under_mandate", mandat=mode["mandat_id"]),
                    "action": "propose", "etat": "ouverte"}, par=ctx.par)
                creee = True
            else:
                prop_id = prop["id"]
                deja = depot.un(con, "SELECT * FROM envoi WHERE proposition_id=? AND simule=0 ORDER BY id DESC LIMIT 1",
                                (prop_id,))
                if deja:
                    r = se.refus_reservation(deja)
                    raise Refus(r["code"], r["raison"], r["regle"])
            envoi_id = depot.inserer(con, "envoi", {
                "proposition_id": prop_id, "message_id": None, "canal_id": canal["id"], "ref_message": None,
                "compte_id": canal.get("compte_id"), "espace_id": canal.get("espace_id"),
                "mode": "auto" if voie_auto else "valide", "marque": mode["marque"], "mandat_id": mode["mandat_id"],
                "regle_mode_id": mode["regle_mode_id"], "parole_id": parole_trace and parole_trace["id"],
                "taille": len(texte_marque), "http": None, "le": maintenant, "simule": 0}, par=ctx.par)
            sp.consommer(con, ligne_pf, pfl.hash_texte(texte), maintenant, envoi_id)
    except sqlite3.IntegrityError:
        r = se.refus_reservation({"id": "?", "ref_message": None, "http": None})
        raise Refus(r["code"], r["raison"], r["regle"])

    # ---- écriture Microsoft 365 : seulement ici
    from .connecteurs.base import ErreurMembresEcart
    extra = {"images": se.images_pour_connecteur(images, contenus_images)} if images else {}
    try:
        if groupe:
            res = conn.envoyer_nouveau_groupe(canal["ref_externe"], cg["cibles"], html, sujet=titre_discussion,
                                              chat_id=chat_cree, autorisation=autorisation, **extra)
        elif pseudo:
            res = conn.envoyer_nouveau_chat(canal["ref_externe"], cible_creation, html, autorisation=autorisation, **extra)
        else:
            res = conn.envoyer_chat(canal["ref_externe"], html, html=True, autorisation=autorisation, **extra)
        http = (res or {}).get("http")
        if http and http >= 300:
            if http >= 500:
                raise se.ErreurEnvoiIncertain(i18n.t("msg.services_chat.http_error", systeme=registre.libelle(), http=http),
                                              statut=http)
            raise ErreurExterne(i18n.t("msg.services_chat.http_error", systeme=registre.libelle(), http=http))
    except Exception as e:
        chat_id = getattr(e, "chat_id", None)
        if se.echec_certain(e):
            se._liberer(con, envoi_id, prop_id if creee else None)
            suite = ""
            if groupe and chat_id:      # le groupe existe, sans message : un nouvel essai y postera (jamais un 2e groupe)
                with depot.transaction(con):
                    depot.lier(con, "canal", canal["id"], registre.systeme(), "chat_cree", chat_id)
                suite = i18n.t("msg.services_chat.group_created_without_message", chat=chat_id, canal=canal["id"])
            if isinstance(e, ErreurMembresEcart):
                regle_membres = i18n.t("msg.services_chat.rule_members_reread")
                raise Refus("membre_inattendu", str(e) + suite, regle_membres, refus=[{
                    "code": "membre_inattendu", "raison": str(e) + suite, "regle": regle_membres,
                    "chat": e.chat_id, "ecarts": e.ecarts}])
            if suite:
                raise ErreurExterne("%s%s" % (e, suite))
            raise
        if pseudo and chat_id:          # le message est peut-être parti : la base doit suivre ce chat
            cid = rattacher_chat_cree(con, ctx, canal, chat_id, titre_final, correspondance, [], maintenant)
            if cid != canal["id"]:
                with depot.transaction(con):
                    con.execute("UPDATE envoi SET canal_id=? WHERE id=?", (cid, envoi_id))
                    con.execute("UPDATE proposition SET canal_id=? WHERE id=?", (cid, prop_id))
        se._journaliser(ctx, se._chemin_journal(), maintenant, type_journal + "-incertain", cible_journal, ref_parole,
                        texte_marque)
        if groupe and not chat_id:
            raise ErreurExterne(i18n.m("msg.services_chat.uncertain_group_creation", noms=noms(personnes), envoi=envoi_id,
                                        erreur=type(e).__name__, detail=str(e)[:200]), code="ecriture_incertaine")
        raise ErreurExterne(i18n.t("msg.services_chat.uncertain_send", noms=noms(personnes), envoi=envoi_id,
                                    erreur=type(e).__name__, detail=str(e)[:200]), code="ecriture_incertaine")
    ref_envoyee = (res or {}).get("ref_message")
    canal_final = canal["id"]
    if pseudo:
        canal_final = rattacher_chat_cree(con, ctx, canal, res["chat_id"], titre_final, correspondance, res.get("membres"),
                                          maintenant)
    se._journaliser(ctx, se._chemin_journal(), maintenant, type_journal, cible_journal, ref_parole, texte_marque)
    with depot.transaction(con):
        con.execute("UPDATE envoi SET ref_message=?, http=?, le=?, canal_id=? WHERE id=?",
                    (ref_envoyee, (res or {}).get("http"), maintenant, canal_final, envoi_id))
        if canal_final != canal["id"]:
            con.execute("UPDATE proposition SET canal_id=? WHERE id=?", (canal_final, prop_id))
        depot.modifier(con, "proposition", prop_id, {"action": "envoye", "etat": "envoyee"}, par=ctx.par)
        if ref_envoyee:
            depot.lier(con, "envoi", envoi_id, canal["systeme"], "message", ref_envoyee)
        if mode["marque"] != marque_defaut:
            depot.historiser(con, "envoi", envoi_id, "marque", marque_defaut, mode["marque"], ctx.par, parole_marque)
        se.marquer_canal_chaud(con, ctx, canal_final, maintenant)
        differee = services_qualification.attacher_envoi(con, ctx, ligne_pf["id"], envoi_id, maintenant)

    compte_rendu = None
    if voie_auto:
        phase = depot.reglage(con, "phase", "adoption")
        cr = regles.phase_compte_rendu(phase, mandat.get("supervision"))
        compte_rendu = {"phase": phase, "apres_chaque": cr["apres_chaque"], "quotidien": cr["quotidien"], "envoye": False}
        if compte_rendu["apres_chaque"] and not args.get("sans_pont"):
            try:
                r = notification.compte_rendu(con, ctx, se.composer_compte_rendu(
                    envoi_id, mandat, resume["canal"], noms(personnes),
                    {"corps_texte": i18n.t("msg.services_chat.first_message_no_origin")}, texte_marque, maintenant),
                    i18n.t("msg.services_chat.auto_send_summary", envoi=envoi_id))
                if r["canal"] == "bridge":
                    compte_rendu.update({"envoye": True, "canal_fil": int(r["fil"]), "canal_msg": r["message_id"]})
                    depot.lier(con, "envoi", envoi_id, "bridge", "compte_rendu", "%s/%s" % (r["fil"], r["message_id"]))
                else:
                    compte_rendu.update({"envoye": True, "notes_envoi": r["envoi_id"]})
                    depot.lier(con, "envoi", envoi_id, "bridge", "compte_rendu", "notes/%s" % r["envoi_id"])
            except ErreurExterne as e:
                compte_rendu["erreur"] = str(e)
                ctx.avertir(i18n.m("msg.services_chat.report_not_sent", erreur=e))
    resume.update({"envoye": True, "envoi_id": envoi_id, "proposition_id": prop_id, "ref_message": ref_envoyee,
                   "http": (res or {}).get("http"), "canal_id": canal_final, "chat": (res or {}).get("chat_id"),
                   "parole": ref_parole, "journal": se._chemin_journal(), "compte_rendu": compte_rendu, "html": html,
                   **se.services_suite.apres_envoi(con, envoi_id)})
    controle_images = se.relecture_images(ctx, images, res)
    if controle_images is not None:
        resume["controle_images"] = controle_images
    if differee:
        resume["qualification_differee"] = differee
    resume.update(services_brief._essayer(ctx, "memory_prompts", lambda: services_memory_prompts.pour_envoi(
        con, ctx, canal=canal, message=None, preflight=ligne_pf,
        destinataires_ids=[x["id"] for x in personnes],
        exclure_non_qualifies=bool((resume.get("qualification_differee") or {}).get("contacts"))), {}))
    return resume
