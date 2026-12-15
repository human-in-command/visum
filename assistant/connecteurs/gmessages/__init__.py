"""Google Messages connector (`gmessages`) via a self-hosted loopback REST bridge.

The registry loads this package (`registre.INTEGRES["gmessages"]`), so the full
`connecteurs/base.py` contract is re-exported here: see `connecteur.py` for the
transport and bounded collection/backfill, `analyse.py` for pure payload analysis,
`auth.py` for vault settings and read-only bridge status, and
`docs/guides/GMESSAGES_CONNECTOR.md` for setup and risks.

Protocol credit: the companion bridge (`visum-gmessages-bridge`) runs BESIDE Visum
and relies on `mautrix/gmessages` (`pkg/libgm`, AGPL-3.0-or-later); Visum itself
remains pure Python standard library and only consumes the bridge REST API.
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
