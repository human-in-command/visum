"""Connecteur d'essai (`visum demo`) : il tient le contrat de `base.py` sans aucun accès réseau.

Il n'importe aucune bibliothèque réseau et ne sait rien envoyer : toute écriture est refusée par le code
(`ErreurConnecteur`), même avec un pre-flight confirmé. La collecte ne ramène rien ; la lecture d'un chat ou d'un mail
rend ce que la base d'essai contient déjà (les données fictives de `assistant/demo.py`). `--dry-run` passe comme
ailleurs : il ne touche jamais le connecteur.
"""
from ... import i18n
from ..base import ErreurConnecteur

NOM = "demo"
LIBELLE = "demo"
BROUILLONS = False
DOMAINE = "larkspur.example"
MOI = "alex.morgan@larkspur.example"


def _refus(*_a, **_k):
    raise ErreurConnecteur(i18n.t("msg.demo.nothing_sent"))


envoyer_chat = envoyer_mail_titulaire = envoyer_nouveau_chat = envoyer_nouveau_groupe = _refus
reagir = creer_mail = repondre_mail = transferer_mail = _refus
repondre_evenement = creer_evenement = creer_reunion = modifier_evenement = supprimer_evenement = _refus


# Réactions : le côté lecture (validation de la réaction) est tenu, pour que `react --dry-run` et le pre-flight d'une
# réaction s'essaient sur la base d'essai ; poser la réaction (`reagir`) reste refusé. Mêmes noms que Teams.
REACTIONS = {"like": "\U0001F44D", "heart": "\u2764\ufe0f", "laugh": "\U0001F606", "surprised": "\U0001F62E",
             "sad": "\U0001F622", "angry": "\U0001F620"}


def valider_reaction(texte):
    """Nom (`like`, `heart`…) traduit en emoji, ou un emoji de 1 à 8 caractères sans ASCII ; sinon ValueError (pur)."""
    t = (texte or "").strip()
    if not t:
        raise ValueError(i18n.t("msg.m365_analyse.empty_reaction"))
    if t.isascii():
        if t.lower() in REACTIONS:
            return REACTIONS[t.lower()]
        raise ValueError(i18n.t("msg.m365_analyse.reaction_unknown", reaction=repr(t), names=", ".join(REACTIONS)))
    if len(t) > 8:
        raise ValueError(i18n.t("msg.m365_analyse.reaction_too_long", n=len(t)))
    if any(c.isascii() and c not in "0123456789#*" for c in t) or any(c.isspace() for c in t):
        raise ValueError(i18n.t("msg.m365_analyse.reaction_ascii_forbidden", reaction=repr(t), char=repr(t)))
    return t


def droits():
    return {"valide": True, "connecteur": NOM, "droits": [], "manquants": [], "demo": True}


def connexion(etat=False, **_):
    return droits()


def moi():
    return {"mail": MOI, "adresses": [MOI], "compte_id": None, "nom": "Alex Morgan"}


def domaine_interne():
    return DOMAINE


def voie_piece(canal_type):
    return "mail" if canal_type == "conversation_mail" else "chat"


def id_perime(_erreur):
    return False


def collecter(curseurs, options=None):
    """Rien de neuf : la base d'essai est déjà remplie."""
    return {"messages": [], "evenements": [], "curseurs": dict(curseurs or {}), "stats": {"demo": True}}


def lire_chat(chat_ref, apres_iso=None, top=20):
    return []


def lire_conversation(ref_conversation, apres_iso=None, top=30):
    return []


def lire_mail(ref_message):
    return None


def retrouver_mail(internet_message_id):
    return None


def membres_chat(chat_ref):
    from ... import demo
    return demo.membres(chat_ref) or []


def lister_pieces(ref_message):
    return []


def telecharger_piece(ref_message, piece_id, dossier):
    raise ErreurConnecteur(i18n.t("msg.demo.no_attachment"))


def telecharger_piece_detail(ref_message, piece_id, dossier):
    raise ErreurConnecteur(i18n.t("msg.demo.no_attachment"))


def statistiques():
    return {"appels": 0}


def reinitialiser_statistiques():
    return None
