"""WhatsApp connector (`whatsapp`) via a self-hosted GOWA REST bridge.

The registry loads this package (`registre.INTEGRES["whatsapp"]`), so the full
`connecteurs/base.py` contract is re-exported here: see `connecteur.py` for the
transport, `analyse.py` for the pure GOWA payload analysis, `auth.py` for vault
settings and QR-free pairing, and `docs/guides/WHATSAPP_CONNECTOR.md` for setup. GOWA
(`aldinokemal/go-whatsapp-web-multidevice`, MIT) runs BESIDE Visum; it is never
embedded in Visum.
"""
from .auth import droits, refus_envoi, connexion, envoi_direct, parametres  # noqa: F401
from .connecteur import (  # noqa: F401
    CHATS,
    ENVOI_PAR_CANAL,
    LIBELLE,
    MENTIONS,
    NOM,
    PREFIXE,
    RESEAU_SOCIAL,
    SOCIAL_NETWORK,
    TEXTE_BRUT,
    TEXTE_MAX,
    appels_prevus,
    borne_collecte,
    collecter,
    creer_mail,
    envoyer_chat,
    envoyer_mail_titulaire,
    envoyer_nouveau_chat,
    envoyer_nouveau_groupe,
    id_perime,
    lister_chats_historique,
    lister_pieces,
    lire_chat,
    lire_mail,
    membres_chat,
    moi,
    page_messages_chat,
    reagir,
    repondre_mail,
    retrouver_mail,
    telecharger_piece,
    telecharger_piece_detail,
    transferer_mail,
    voie_piece,
)
