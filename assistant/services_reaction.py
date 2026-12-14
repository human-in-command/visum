"""Réactions Teams : accuser réception d'un message par un emoji, sans écrire de message.

`reagir` est soumise aux garde-fous d'un envoi (mode de la matrice, mandat ou parole du titulaire, interrupteur
`auto_suspendu`, membres du chat relus à Graph) mais sans texte, sans marque, sans proposition ni compte rendu au titulaire.
Trace : une ligne `envoi` de type 'reaction' (réservée AVANT le POST ; `message_id` = message réagi, `ref_message`
reste vide : il désigne les messages que nous avons postés), une ligne d'historique avec la réaction, une ligne
`ecritures.log` (`teams-reaction`, sans contenu). `message_statut` ne change pas.
"""
from . import i18n, paroles, services_envoi as se, services_preflight as sp, services_regles as sr
from . import services_qualification
from .connecteurs import registre
from .erreurs import ErreurExterne, ErreurUsage, Refus
from .noyau import depot, preflight as pfl, regles

TYPES_CHAT = ("chat_1a1", "chat_groupe", "notes")


def controles_locaux_reaction(canal, message):
    """Refus propres à la réaction, ajoutés à ceux de `regles.controler_reaction` (pur)."""
    refus = []
    if canal["systeme"] != registre.systeme():
        refus.append({"code": "canal_non_gere", "raison": i18n.t("msg.services_reaction.no_reaction_connector", systeme=canal["systeme"]),
                      "regle": "connecteurs"})
    if canal["type"] not in TYPES_CHAT:
        refus.append({"code": "canal_non_gere", "raison": i18n.t("msg.services_reaction.channel_type_unsupported", type=canal["type"]),
                      "regle": "connecteurs"})
    if not message.get("ref_message"):
        refus.append({"code": "message_sans_id_graph", "raison": i18n.t("msg.services_reaction.no_graph_id"),
                      "regle": "connecteurs"})
    return refus


def refus_reaction_incertaine(existante):
    """Refus (dict) quand une réaction précédente sur ce message est d'issue inconnue (pur)."""
    return {"code": "reaction_incertaine", "regle": i18n.t("regle.envoi_unique"),
            "raison": i18n.m("msg.services_reaction.uncertain_reaction_pending", id=existante["id"])}


def cmd_reagir(con, args, ctx):
    try:
        reaction = registre.capacite("valider_reaction")(args.get("reaction"))
    except ValueError as e:
        raise ErreurUsage(str(e))
    retirer = bool(args.get("retirer"))
    conn = se._connecteur()
    message, canal = se._message(con, args["message"])

    mode = se._mode(con, ctx, canal, message, reaction=True)
    mandat = depot.un(con, "SELECT m.*, p.statut_verif AS parole_statut, p.source AS parole_source FROM mandat m "
                           "LEFT JOIN parole p ON p.id=m.parole_id WHERE m.id=?",
                      (mode["mandat_id"],)) if mode["mandat_id"] else None
    garde_membres, _ = se._garde(con, canal["id"])
    cible = se.type_cible(canal["type"], bool(garde_membres))
    groupe_sans_garde = canal["type"] == "chat_groupe" and not garde_membres
    # attendus d'un groupe sans garde = membres confirmés au pre-flight, chargés avant la lecture Graph
    pf_membres = sp.charger(con, args.get("preflight")) if groupe_sans_garde else None
    membres_vus, attendus = se.membres_du_chat(conn, ctx, canal, cible, garde_membres, preflight=pf_membres,
                                               connus=lambda: se.comptes_des_membres(con, canal["id"]))

    refus, parole, parole_id, parole_refusee = [], None, None, False
    if paroles.donnee(args.get("parole")):          # given, even empty: the gate decides (one refusal)
        try:
            parole = paroles.exiger_ligne(con, ctx, args["parole"], simuler=bool(args.get("simuler")))   # dry run: rien d'écrit
            parole_id = parole["id"]
        except Refus as r:
            refus += r.refus
            parole_refusee = True
    maintenant = ctx.maintenant()
    demande = {"mode": mode, "auto_suspendu": depot.reglage(con, "auto_suspendu", "0") == "1", "parole": parole,
               "parole_refusee": parole_refusee, "mandat": mandat, "type_cible": cible,
               "chat_individuel": canal["type"] in ("chat_1a1", "notes"),
               "membres_vus": membres_vus, "membres_attendus": attendus,
               "membres_pre_flight": groupe_sans_garde, "maintenant": maintenant,
               "verification": paroles.verification(ctx.conf)}
    refus += regles.controler_reaction(demande) + controles_locaux_reaction(canal, message)
    # ----: pre-flight d'action `reaction`, lié à la réaction (et à son sens), au canal et au message
    texte_pf = pfl.texte_de_reaction(reaction, retirer)
    ligne_pf = None
    if args.get("preflight") or not args.get("simuler"):
        ligne_pf, refus_pf = sp.verifier(con, args.get("preflight"), {
            "action": "reaction", "canal_id": canal["id"], "texte_sha256": pfl.hash_texte(texte_pf),
            "destinataires_ids": [i["personne_id"] for i in sr.interlocuteurs(con, canal, message)
                                  if i["personne_id"] is not None],
            "ignorer_ids": [r["id"] for r in depot.tous(con, "SELECT id FROM personne WHERE est_titulaire=1")],
            "message_id": message["id"], "mandat_engagement": sp.engagement_du_mandat(con, mode),
            "empreinte_membres": pfl.empreinte_membres(membres_vus),      # composition du jour
            "maintenant": maintenant})
        refus += refus_pf
    # ---- lot N18 : « la discussion a bougé » (indicatif), depuis l'ouverture du pre-flight
    voie_auto = mode["envoi"] == "auto" and not demande["auto_suspendu"] and not parole       # parole, not its id: None in a dry run
    bouge = None
    if ligne_pf is not None and pfl.etat_effectif(ligne_pf, maintenant) == "confirme":
        bouge = sp.controle_bouge(con, ctx, ligne_pf, ligne_pf["cree_le"], simule=bool(args.get("simuler")),
                                  reponse_a=message["recu_le"] if voie_auto else None)     # visum#138
        refus += bouge["refus"]
    incertaine = depot.un(con, "SELECT * FROM envoi WHERE message_id=? AND type='reaction' AND simule=0 "
                               "AND ref_message IS NULL AND http IS NULL ORDER BY id DESC LIMIT 1", (message["id"],))
    if incertaine:
        refus.append(refus_reaction_incertaine(incertaine))
    resume = {"autorise": not refus, "simule": bool(args.get("simuler")), "mode": mode["envoi"],
              "voie": "auto" if voie_auto else "valide", "reaction": reaction, "retirer": retirer,
              "refus": refus, "explication_mode": mode["explication"], "canal": canal.get("titre") or canal["ref_externe"],
              "preflight": args.get("preflight") or i18n.m("msg.services_reaction.preflight_absent")}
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

    with depot.transaction(con):      # réservation AVANT le POST : un échec incertain laisse une trace bloquante
        envoi_id = depot.inserer(con, "envoi", {
            "type": "reaction", "proposition_id": None, "message_id": message["id"], "canal_id": canal["id"],
            "compte_id": canal.get("compte_id"), "espace_id": canal.get("espace_id"),
            "ref_message": None, "mode": "auto" if voie_auto else "valide", "marque": None,
            "mandat_id": mode["mandat_id"], "regle_mode_id": mode["regle_mode_id"],
            "parole_id": parole_trace and parole_trace["id"], "taille": len(reaction), "http": None,
            "le": maintenant, "simule": 0}, par=ctx.par)
        sp.consommer(con, ligne_pf, pfl.hash_texte(texte_pf), maintenant, envoi_id)
    journal = se._chemin_journal()
    try:
        res = conn.reagir(canal["ref_externe"], message["ref_message"], reaction, retirer=retirer,
                         autorisation=autorisation)
        http = (res or {}).get("http")
        if http and http >= 300:
            if http >= 500:
                raise se.ErreurEnvoiIncertain(i18n.t("msg.services_reaction.http_error", connecteur=registre.libelle(),
                                                     http=http), statut=http)
            raise ErreurExterne(i18n.t("msg.services_reaction.http_error", connecteur=registre.libelle(), http=http))
    except Exception as e:
        if se.echec_certain(e):
            with depot.transaction(con):
                sp.liberer(con, envoi_id)
                con.execute("DELETE FROM envoi WHERE id=?", (envoi_id,))
            raise
        se._journaliser(ctx, journal, maintenant, "teams-reaction-incertain", resume["canal"], ref_parole, reaction)
        raise ErreurExterne(i18n.m("msg.services_reaction.uncertain_reaction", id=envoi_id, type=type(e).__name__,
                                   detail=str(e)[:200]), code="ecriture_incertaine")
    se._journaliser(ctx, journal, maintenant, "teams-reaction", resume["canal"], ref_parole, reaction)
    with depot.transaction(con):
        con.execute("UPDATE envoi SET http=?, le=? WHERE id=?", ((res or {}).get("http") or 204, maintenant, envoi_id))
        depot.historiser(con, "envoi", envoi_id, "reaction", reaction if retirer else None,
                         None if retirer else reaction, ctx.par, parole_id)
        differee = services_qualification.attacher_envoi(con, ctx, ligne_pf["id"], envoi_id, maintenant)
    resume.update({"envoye": True, "envoi_id": envoi_id, "http": (res or {}).get("http"), "parole": ref_parole,
                   "journal": journal, "message_statut": "inchange"})
    if differee:
        resume["qualification_differee"] = differee
    return resume


COMMANDES = [
    {"nom": "reagir",
     "aide": "react (👍, ✅...) to a Teams message without sending text, according to the matrix; --dry-run writes nothing",
     "args": [("--message", {"type": int, "required": True, "help": "message id in the database (with a Graph identifier)"}),
              ("--reaction", {"required": True, "help": "emoji or like|heart|laugh|surprised|sad|angry"}),
              ("--retirer", {"action": "store_true", "help": "remove the reaction (unsetReaction)"}),
              ("--parole", {"help": "the owner's approval: required in proposal mode"}),
              ("--preflight", {"help": "CONFIRMED pre-flight reference for the reaction action (PF-12): required unless --dry-run"}),
              ("--simuler", {"action": "store_true"})],
     "fn": cmd_reagir},
]
