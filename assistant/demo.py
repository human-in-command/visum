"""Base d'essai (`visum demo`) : une installation fictive, pour voir Visum marcher sans brancher de compte.

Tout est inventé et en anglais : la société (Larkspur Analytics), ses personnes, ses conversations, ses mails, un
rendez-vous, un mandat et un sujet « do not handle ». Les domaines sont réservés (`.example`). Deux numéros sont fixes
pour que les exemples du README marchent tels quels : le message #42 (une demande d'un client) et le message #108 du
chat de notes (l'accord du titulaire, cité par `--approval "notes 108"`).

La base est marquée (`reglage demo = 1`) : la CLI qui l'ouvre prend alors la configuration d'essai et le connecteur
`demo`, quelle que soit la configuration du poste ; rien ne peut partir vers un compte réel.
"""
import os
from datetime import datetime, timedelta, timezone

from . import i18n
from .erreurs import ErreurUsage
from .noyau import depot

MARQUE = "demo"
DOSSIER_DEFAUT = "visum-demo"
FICHIER = "demo.db"
SYSTEME = "demo"
DOMAINE = "larkspur.example"
MESSAGE_DEMANDE = 42
MESSAGE_ACCORD = 108
TEXTE_PROPOSE = "Thanks, I will review this tomorrow morning."

# slug, nom, mail, catégorie, fonction, organisation
PERSONNES = [
    ("alex-morgan", "Alex Morgan", "alex.morgan@larkspur.example", "titulaire", "Head of Delivery", "Larkspur Analytics"),
    ("daniel-okafor", "Daniel Okafor", "daniel.okafor@brightwater-foods.example", "client", "Operations Director",
     "Brightwater Foods"),
    ("priya-raman", "Priya Raman", "priya.raman@larkspur.example", "collegue", "Data Engineer", "Larkspur Analytics"),
    ("tomas-ibarra", "Tomás Ibarra", "tomas.ibarra@larkspur.example", "collegue", "Product Designer",
     "Larkspur Analytics"),
    ("hannah-becker", "Hannah Becker", "hannah.becker@larkspur.example", "manager", "Chief Operating Officer",
     "Larkspur Analytics"),
    ("kofi-mensah", "Kofi Mensah", "kofi.mensah@larkspur.example", "collegue", "Account Manager",
     "Larkspur Analytics"),
    ("elena-petrova", "Elena Petrova", "elena.petrova@quillon-legal.example", "externe", "Contract Lawyer",
     "Quillon Legal"),
    ("marcus-chen", "Marcus Chen", "marcus.chen@brightwater-foods.example", "client", "IT Manager", "Brightwater Foods"),
    ("leila-haddad", "Leila Haddad", "leila.haddad@larkspur.example", "collegue", "Finance Officer",
     "Larkspur Analytics"),
    ("sofia-lindqvist", "Sofia Lindqvist", "sofia@northfjord-recruiting.example", "externe", "Recruiter",
     "Northfjord Recruiting"),
]

# membres des chats fictifs (le connecteur d'essai les rend pour le contrôle des membres)
MEMBRES = {"chat-daniel": ("alex-morgan", "daniel-okafor"),
           "chat-delivery": ("alex-morgan", "priya-raman", "tomas-ibarra", "kofi-mensah")}


def membres(chat_ref):
    """[{nom, mail}] d'un chat fictif ; None s'il est inconnu."""
    if chat_ref not in MEMBRES:
        return None
    return [{"nom": p[1], "mail": p[2]} for slug in MEMBRES[chat_ref] for p in PERSONNES if p[0] == slug]


SUJETS = [
    # slug, libellé, périmètre, mots-clés
    ("brightwater-dashboard", "Brightwater dashboard", "assistant", "dashboard,brightwater,status"),
    ("quarterly-budget", "Quarterly budget", "titulaire_seul", "budget,forecast"),
    ("recruiting-offers", "Recruiting offers", "ne_pas_traiter", "recruiting,job offer,position"),
]


def _iso(d):
    return d.strftime("%Y-%m-%dT%H:%M:%SZ")


def chemin(dossier=None):
    return os.path.abspath(os.path.join(dossier or DOSSIER_DEFAUT, FICHIER))


def est_demo(con):
    return depot.reglage(con, MARQUE) == "1"


def _refuser_si_base_reelle(cible, base_reelle):
    reelles = {os.path.abspath(os.path.expanduser(p)) for p in (base_reelle, depot.CHEMIN_DEFAUT) if p}
    if cible in reelles:
        raise ErreurUsage(i18n.t("msg.demo.default_database", chemin=cible))


def creer(dossier=None, force=False, base_reelle=None, maintenant=None):
    """Crée la base d'essai dans `dossier` ; refuse la base par défaut et toute base qui n'est pas déjà une démo."""
    cible = chemin(dossier)
    _refuser_si_base_reelle(cible, base_reelle)
    if os.path.exists(cible):
        con = depot.ouvrir(cible)
        try:
            demo = est_demo(con)
        finally:
            con.close()
        if not demo:
            raise ErreurUsage(i18n.t("msg.demo.not_a_demo", chemin=cible))
        if not force:
            raise ErreurUsage(i18n.t("msg.demo.exists", chemin=cible), code="deja_existant")
        for suffixe in ("", "-wal", "-shm"):
            if os.path.exists(cible + suffixe):
                os.remove(cible + suffixe)
    con = depot.ouvrir(cible)
    try:
        instant = maintenant or datetime.now(timezone.utc)
        resume = remplir(con, instant)
        resume["proposition"] = proposer(con, instant)
        con.commit()
    finally:
        con.close()
    return dict(resume, base=cible)


def proposer(con, maintenant):
    """L'agent a déjà proposé une réponse au message #42, il y a une heure ; l'accord du titulaire (#108, notes) est
    venu après. Passe par la vraie commande `propose` (sans pont), avec la configuration d'essai."""
    from . import config
    from .cli import Contexte
    from .services_envoi import cmd_proposer
    ctx = Contexte(config.charger_demo(), par="assistant")
    r = cmd_proposer(con, {"message": str(MESSAGE_DEMANDE), "texte": TEXTE_PROPOSE, "sans_pont": True,
                           "jugement": "non", "raison": "routine status reply, but no mandate for automatic sends"},
                     ctx)
    pid = r["proposition"]["id"]
    con.execute("UPDATE proposition SET cree_le=? WHERE id=?", (_iso(maintenant - timedelta(hours=1)), pid))
    return pid


def remplir(con, maintenant):
    """Les données fictives. `maintenant` : datetime UTC ; tout est daté par rapport à lui."""
    il_y_a = lambda **k: _iso(maintenant - timedelta(**k))      # noqa: E731
    dans = lambda **k: _iso(maintenant + timedelta(**k))        # noqa: E731
    ins = lambda table, ligne, **k: depot.inserer(con, table, ligne, tracer=False, **k)  # noqa: E731

    depot.poser_reglage(con, MARQUE, "1", par="code")
    depot.poser_reglage(con, "titulaire_nom", "Alex Morgan", par="code")
    espace = ins("espace", {"slug": "larkspur", "nom": "Larkspur Analytics", "categorie": "pro", "actif": 1})

    pid = {}
    for slug, nom, mail, categorie, fonction, organisation in PERSONNES:
        pid[slug] = ins("personne", {"slug": slug, "nom": nom, "categorie": categorie,
                                     "est_titulaire": 1 if categorie == "titulaire" else 0})
        ins("identite", {"personne_id": pid[slug], "systeme": SYSTEME, "type": "mail", "valeur": mail,
                         "valide_du": il_y_a(days=90), "espace_id": espace})
        for attribut, valeur in (("fonction", fonction), ("organisation", organisation)):
            ins("fait_personne", {"personne_id": pid[slug], "attribut": attribut, "valeur": valeur,
                                  "source": "referentiel", "valide_du": il_y_a(days=90)})

    sid = {}
    for slug, libelle, perimetre, mots in SUJETS:
        sid[slug] = ins("sujet", {"slug": slug, "libelle": libelle, "perimetre": perimetre, "mots_cles": mots})

    def canal(type_, ref, titre):
        return ins("canal", {"systeme": SYSTEME, "type": type_, "ref_externe": ref, "titre": titre,
                             "espace_id": espace, "outil": "demo"})

    notes = canal("notes", "48:notes", "Notes")
    chat_daniel = canal("chat_1a1", "chat-daniel", "Daniel Okafor")
    chat_equipe = canal("chat_groupe", "chat-delivery", "Delivery team")
    mail_budget = canal("conversation_mail", "conv-budget", "Q3 budget review")
    mail_contrat = canal("conversation_mail", "conv-contract", "Brightwater contract renewal")
    mail_offre = canal("conversation_mail", "conv-offer", "An opportunity you might like")
    agenda = canal("agenda", "agenda", "Calendar")
    for c, ref in ((chat_daniel, "chat-daniel"), (chat_equipe, "chat-delivery")):
        for slug in MEMBRES[ref]:
            nom, mail = next((p[1], p[2]) for p in PERSONNES if p[0] == slug)
            ins("canal_membre", {"canal_id": c, "personne_id": pid[slug], "nom": nom, "mail": mail,
                                 "vu_le": il_y_a(days=30)})

    def message(canal_id, auteur, quand, texte, *, objet=None, statut="nouveau", sujet=None, ident=None):
        nom, mail = next((p[1], p[2]) for p in PERSONNES if p[0] == auteur)
        ligne = {"canal_id": canal_id, "ref_message": "demo-%s-%s" % (canal_id, quand), "auteur_personne_id": pid[auteur],
                 "auteur_nom": nom, "auteur_mail": mail, "de_titulaire": 1 if auteur == "alex-morgan" else 0,
                 "emetteur": "titulaire" if auteur == "alex-morgan" else "autrui", "recu_le": quand,
                 "objet": objet, "corps_texte": texte, "statut": statut, "sujet_id": sid.get(sujet)}
        if ident is not None:
            ligne["id"] = ident
        return ins("message", ligne)

    # Chat 1:1 with a client: the request the README answers (#42).
    message(chat_daniel, "alex-morgan", il_y_a(days=6), "Hi Daniel, the first dashboard draft is ready for review.",
            statut="clos", sujet="brightwater-dashboard")
    message(chat_daniel, "daniel-okafor", il_y_a(days=6, hours=-1), "Thanks Alex, looks promising. I'll share it with "
            "the team.", statut="clos", sujet="brightwater-dashboard")
    message(chat_daniel, "daniel-okafor", il_y_a(hours=2),
            "Hi Alex, could you send me a short status update on the Brightwater dashboard before Friday? "
            "Our board meets on Monday.", statut="a_repondre", sujet="brightwater-dashboard", ident=MESSAGE_DEMANDE)

    # Team chat.
    message(chat_equipe, "priya-raman", il_y_a(hours=5), "The nightly data load for Brightwater finished without errors.",
            statut="a_lire", sujet="brightwater-dashboard")
    message(chat_equipe, "tomas-ibarra", il_y_a(hours=4), "I pushed the new chart colours, feedback welcome.",
            statut="a_lire", sujet="brightwater-dashboard")
    message(chat_equipe, "kofi-mensah", il_y_a(hours=3), "Daniel asked me about the renewal date, I said Alex would "
            "confirm.", statut="a_lire", sujet="brightwater-dashboard")

    # Mails.
    message(mail_budget, "hannah-becker", il_y_a(hours=20), "Alex, please send me your delivery forecast for Q3 by "
            "Thursday. Numbers only, I will consolidate.", objet="Q3 budget review", statut="a_repondre",
            sujet="quarterly-budget")
    message(mail_budget, "leila-haddad", il_y_a(hours=18), "Adding the finance template for the forecast.",
            objet="RE: Q3 budget review", statut="a_lire", sujet="quarterly-budget")
    message(mail_contrat, "elena-petrova", il_y_a(days=1), "Please find the renewal draft attached. Could you confirm "
            "the service levels on page 4?", objet="Brightwater contract renewal", statut="a_repondre")
    message(mail_offre, "sofia-lindqvist", il_y_a(hours=7), "Hello Alex, I have a Head of Data position that might "
            "interest you. Would you have 15 minutes this week?", objet="An opportunity you might like",
            statut="nouveau", sujet="recruiting-offers")

    # Self-notes chat: the owner's consent cited by the README (#108).
    message(notes, "alex-morgan", il_y_a(minutes=30), "OK to reply to Daniel: thanks, I will review this tomorrow "
            "morning.", statut="clos", ident=MESSAGE_ACCORD)

    # The client is qualified: trust level and a writing style the owner validated in the notes chat.
    regle_style = message(notes, "alex-morgan", il_y_a(days=20), "Style with Daniel: formal, short, no emojis, "
                          "open with 'Hi Daniel', close with 'Best, Alex'.", statut="clos")
    parole = ins("parole", {"canal_fil": 0, "canal_msg": regle_style, "auteur": "titulaire (notes)",
                            "dite_le": il_y_a(days=20), "citation": "Style with Daniel: formal, short, no emojis",
                            "statut_verif": "verifiee", "verifiee_le": il_y_a(days=20), "source": "notes",
                            "ref_externe": "demo-notes-style"})
    ins("confiance", {"personne_id": pid["daniel-okafor"], "niveau": "moyenne", "source": "observe",
                      "raison": "long-standing client contact", "valide_du": il_y_a(days=60)})
    ins("style_titulaire", {"personne_id": pid["daniel-okafor"], "tutoiement": "vous", "registre": "formel",
                            "longueur": "courte", "emojis": "jamais", "ouverture": "Hi Daniel", "cloture": "Best, Alex",
                            "langue": "en", "confiance": "haute", "source": "dit_titulaire", "statut": "valide",
                            "parole_id": parole, "valide_du": il_y_a(days=20)})

    # A meeting.
    ins("evenement", {"ref_evenement": "demo-ev-1", "sujet": "Brightwater dashboard review", "debut": dans(days=1, hours=1),
                      "fin": dans(days=1, hours=2), "organisateur_id": pid["daniel-okafor"],
                      "organisateur_nom": "Daniel Okafor", "en_ligne": 1, "reponse_titulaire": "notResponded",
                      "canal_id": agenda, "espace_id": espace})
    ev = con.execute("SELECT id FROM evenement WHERE ref_evenement='demo-ev-1'").fetchone()[0]
    for slug, reponse in (("daniel-okafor", "organizer"), ("marcus-chen", "accepted"), ("alex-morgan", None)):
        nom, mail = next((p[1], p[2]) for p in PERSONNES if p[0] == slug)
        ins("evenement_participant", {"evenement_id": ev, "personne_id": pid[slug], "nom": nom, "mail": mail,
                                      "reponse": reponse})

    # A mandate: the owner allows proposals (never automatic sends) on the client dashboard.
    ins("mandat", {"titre": "Brightwater dashboard: routine status replies", "origine": "titulaire", "etat": "actif",
                   "actif_du": il_y_a(days=10), "supervision": "compte_rendu_chaque",
                   "texte": "Routine status replies to Brightwater about the dashboard may be proposed. "
                            "No dates, prices or commitments without asking me."})

    return {"personnes": len(PERSONNES), "messages": con.execute("SELECT COUNT(*) FROM message").fetchone()[0],
            "sujets": len(SUJETS), "message_demande": MESSAGE_DEMANDE, "message_accord": MESSAGE_ACCORD}
