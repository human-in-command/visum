"""Bouchon du connecteur SMS Gateway (`sms_gateway`) — socle #324 (l'implémentation complète arrive en #325).

Tient le contrat `FONCTIONS_CONTRAT` de `connecteurs/base.py` ; chaque appel lève `ErreurConnecteur`.
"""
from ... import i18n
from ..base import ErreurConnecteur

NOM = "sms_gateway"
LIBELLE = "SMS Gateway"
PREFIXE = "sms"
ENVOI_PAR_CANAL = True
TEXTE_BRUT = True
TEXTE_MAX = 1600


def _non_implemente(*_a, **_k):
    raise ErreurConnecteur(i18n.t("msg.sms_gateway.not_implemented"))


droits = _non_implemente
collecter = _non_implemente
lire_chat = _non_implemente
lire_mail = _non_implemente
membres_chat = _non_implemente
lister_pieces = _non_implemente
telecharger_piece = _non_implemente
envoyer_chat = _non_implemente
envoyer_mail_titulaire = _non_implemente
envoyer_nouveau_chat = _non_implemente
connexion = _non_implemente
