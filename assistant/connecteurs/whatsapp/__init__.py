"""Bouchon du connecteur WhatsApp (`whatsapp`) — socle #324 (l'implémentation complète arrive en #326).

Tient le contrat `FONCTIONS_CONTRAT` de `connecteurs/base.py` ; chaque appel lève `ErreurConnecteur`.
"""
from ... import i18n
from ..base import ErreurConnecteur

NOM = "whatsapp"
LIBELLE = "WhatsApp"
PREFIXE = "wa"
ENVOI_PAR_CANAL = True
TEXTE_BRUT = True
TEXTE_MAX = 4096


def _non_implemente(*_a, **_k):
    raise ErreurConnecteur(i18n.t("msg.whatsapp.not_implemented"))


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
