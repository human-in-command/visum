"""Connecteur SMS/MMS via passerelle auto-hébergée (`capcom6/android-sms-gateway`, Apache-2.0).

Voir `connecteur.py` pour le contrat (`connecteurs/base.py`), `analyse.py` pour l'analyse pure des messages
r\u00e9els amont, `auth.py` pour les r\u00e9glages du coffre, et `docs/guides/SMS_CONNECTOR.md` pour l'activation pas \u00e0 pas.
Le registre charge ce paquet (`registre.INTEGRES["sms_gateway"]`) : constantes et contrat sont r\u00e9-export\u00e9s ici.
"""
from .connecteur import (CHATS, ENVOI_PAR_CANAL, LIBELLE, NOM, PREFIXE, TEXTE_BRUT, TEXTE_MAX,  # noqa: F401
                         appels_prevus, collecter, connexion, droits, envoyer_chat, envoyer_mail_titulaire,
                         envoyer_nouveau_chat, envoyer_nouveau_groupe, id_perime, lire_chat, lire_mail,
                         lister_pieces, membres_chat, moi, reagir, refus_envoi, statistiques,
                         telecharger_piece, telecharger_piece_detail, voie_piece)
