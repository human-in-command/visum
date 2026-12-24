> 🇬🇧 [English version](../reference/LIMITATIONS.md)

# Limites connues

Cette page dit franchement ce qu’il ne fait pas, ou pas encore. Ce qui est prévu : [FEUILLE_DE_ROUTE.md](FEUILLE_DE_ROUTE.md).

## Sécurité

- **Un garde-fou, pas un coffre-fort.** Visum arrête les erreurs du quotidien et les injections de consignes ordinaires, tant que l’agent continue de l’appeler. Il ne tient pas face à un agent hostile qui a tous les droits sur votre compte utilisateur : un tel agent peut contourner la commande ou lire la base. Voir [.github/SECURITY.md](../../.github/SECURITY.md) (en anglais).
- **Votre accord est déclaré par défaut.** Avec `[approval] verify = none`, l’agent indique où et quand vous avez dit oui, et Visum l’enregistre sans le vérifier. Activez `verify = notes` ou `verify = bridge` pour que votre « oui » soit contrôlé sur un message écrit par vous.
- **Visum tourne sous votre propre compte par défaut** : qui peut lire vos fichiers peut lire `assistant.db` et ses jetons. Pour les mettre hors de portée de l’agent, faites tourner l’agent sous un autre utilisateur système, qui passe par le mode socket (`visum serve`, [#338](https://github.com/human-in-command/visum/issues/338)) ; voir [Mode socket](REFERENCE.fr.md#mode-socket-visum-serve).
- **Une purge n'efface pas toutes les traces.** Le texte dérivé (propositions, pré-vols, journal, notes, styles, détails des réveils, dossiers scellés seuls) est masqué en lecture dès qu'une personne est scellée et supprimé par `person seal --purge --apply` ([#695](https://github.com/human-in-command/visum/issues/695)), avec ces limites qui demeurent :
  - Les sauvegardes antérieures (y compris celle que `--apply` prend) et votre fournisseur gardent leurs copies.
  - Les fichiers de pièces jointes enregistrés sont supprimés par `--apply` ; seuls ceux téléchargés avant la migration 46 restent non suivis sur le disque ([#700](https://github.com/human-in-command/visum/issues/700)).
  - Les citations d'une personne scellée dans les messages d'autres personnes restent, car c'est le texte de ces personnes.
  - Le texte écrit par le titulaire reste visible : règles permanentes, mandats et règles de mode (dont les titres et cibles peuvent nommer la personne), et notes de style sur d'autres personnes qui la mentionnent par son nom ; tout envoi vers une personne scellée reste refusé.
  - Un dossier partagé avec d'autres personnes reste visible, avec son titre et ses états ; seul un dossier qui n'existe que pour des personnes scellées est masqué et purgé.
  - Les statistiques de propositions groupées par canal ou personne (`candidates`, suggestions de mandat) ne masquent un groupe que lorsque son canal ou sa personne est scellé.
  - Les lignes d'envoi sont conservées (détachées, sans texte) pour les compteurs d'audit.
  - Après `--apply`, relancez le comptage à sec jusqu'à ce qu'il affiche zéro : une conversation peut devenir scellée une fois supprimés les mails qui étaient seuls à nommer ses autres participants.

## Mode automatique

- **Plafonds et blocage des pièces jointes désactivés par défaut** : réglez `auto_cap_hourly`, `auto_cap_daily` (`0` = pas de plafond) et `auto_block_attachments` avec `visum setting set` ([#339](https://github.com/human-in-command/visum/issues/339)). Sans eux, seuls les contrôles de fichiers interdits de tout envoi s’appliquent (`attachment_forbidden`).
- **Pas de délai de veto** : une réponse automatique part dès qu’elle est permise, sans fenêtre pour l’annuler (non prévu, [#340](https://github.com/human-in-command/visum/issues/340)). `visum auto suspend` coupe tous les envois automatiques d’un coup.

## Plusieurs agents

- **Une clé ne retient un agent qu'en mode protégé.** Avec `access_mode = open`, le réglage par défaut, une clé ne limite rien : chaque agent lit et écrit tout ([PLUSIEURS_AGENTS.md](PLUSIEURS_AGENTS.md)).
- **Une clé limitée enregistre elle-même votre accord**, comme toute autre clé, avec `[approval] verify = none` : Visum ne vérifie pas que vous l'avez donné. Choisissez `notes` ou `bridge` pour qu'il soit contrôlé, jamais vieux de plus de 24 heures ni utilisé deux fois.
- **Des éléments d'une fiche n'ont pas d'origine.** Ceux écrits avant la 1.4, et ceux qu'un appel sans périmètre écrit ensuite sans preuve `message:N` ni `--space`, ne sont pas montrés à une clé à périmètre tant que le titulaire ne les a pas placés (`person place`) ([#930](https://github.com/human-in-command/visum/issues/930)). `person search` peut encore trouver une personne par un surnom qui n'est pas montré à la clé, et `person alias` ou `person identity-add` répondent qu'un surnom ou un numéro existe déjà même quand il n'est pas montré à la clé. Un élément écrit par une clé garde cette origine : `person place` ne peut pas encore le rendre commun.
- **Un sujet va à la première clé limitée qui s'en sert** : dès que l'une classe un message sous un sujet neuf, une clé d'un autre espace ne peut plus le nommer ([#929](https://github.com/human-in-command/visum/issues/929)). Classez avec la clé principale un message de chaque espace sous un sujet partagé.
- **Le point d'un agent principal qui a des abonnements compte aussi ce qu'une autre clé prend** ([#928](https://github.com/human-in-command/visum/issues/928)).
- **Ce qu'une clé limitée prend à son point quitte celui de l'agent principal.** Si cet agent ne tourne plus, retirez son abonnement ou sa clé : tout revient. Gardez une clé sans abonnement au point pour lire le point commun.
- **Les comptes qui partagent une connexion Microsoft 365 partagent le niveau le plus bas** choisi pour les mails, l'agenda et les discussions. C'est Visum qui tient ce niveau ; l'accord donné chez Microsoft peut rester plus large tant que vous ne le révoquez pas.
- **Sceller quelqu'un ferme la lecture et l'écriture ensemble** : on ne peut pas encore garder l'une sans l'autre ([#914](https://github.com/human-in-command/visum/issues/914)).

## Règles de suivi

- **Les règles ne lisent jamais les mots** : elles testent des faits (qui écrit, le canal, les champs typés d'un courriel), jamais le texte d'un sujet ou d'un corps ([ASSISTANT.fr.md](ASSISTANT.fr.md), section « Écrire une règle de suivi »).
- **Certains faits dépendent du connecteur** : un fait que le connecteur ne remplit pas ne satisfait aucune clause, donc une règle dessus ne décide rien pour cette source. Les champs de courriel ne valent que pour les courriels.

## Connecteurs

- **Microsoft 365 ne lit aucun verdict DMARC, et IMAP n'en lit un qu'une fois `IMAP_AUTHSERV_ID` nommant le serveur de son fournisseur** : sans lui, les champs du courriel posés par l'expéditeur (identifiant de liste, envoi automatique, importance…) y sont aussi ignorés, dans `message show` comme dans les règles de suivi ([Champs typés d'un courriel](REFERENCE.fr.md#champs-typés-dun-courriel) ; [réglage IMAP](CONNECTEUR_IMAP.md#nommer-le-serveur-qui-contrôle-dmarc)). Pour Microsoft 365, jusqu'à vérification sur un tenant de test.
- **IMAP / SMTP n’est pas encore testé sur une vraie boîte** : seulement contre des serveurs simulés. Il démarre en mode brouillon ([CONNECTEUR_IMAP.md](CONNECTEUR_IMAP.md)).
- **SMS (`sms_gateway`)** : SMS classiques seulement (désactivez les chats RCS sur le téléphone), et les SMS tapés à la main sur le téléphone ne remontent pas ([CONNECTEUR_SMS.md](CONNECTEUR_SMS.md)).
- **WhatsApp (`whatsapp`)** : GOWA est un client non officiel, hors des conditions de Meta ; un numéro appairé peut donc être restreint. L’historique ne va pas plus loin que ce que GOWA a stocké ([CONNECTEUR_WHATSAPP.md](CONNECTEUR_WHATSAPP.md)).
- **Google Messages (`gmessages`)** : le pont est un client non officiel de Google Messages pour le web ; Google peut changer le protocole ou révoquer l’appairage. L’historique ne va pas plus loin que ce que la session appairée donne au pont ([CONNECTEUR_GMESSAGES.md](CONNECTEUR_GMESSAGES.md)).

## Maturité

- **Versions** : [versionnage sémantique](https://semver.org/lang/fr/) ; un changement qui casse des commandes, des options ou la configuration arrive avec une nouvelle version majeure. Les exceptions sont notées dans l'[ADR 0003](../adr/0003-1x-compatibility.md). Les migrations de base s'appliquent seules.
- **Recherche sémantique** indisponible sur les Mac Intel ; la recherche par mots exacts reste.
