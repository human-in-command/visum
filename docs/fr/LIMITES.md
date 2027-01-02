> 🇬🇧 [English version](../reference/LIMITATIONS.md)

# Limites connues

Cette page dit franchement ce qu’il ne fait pas, ou pas encore. Ce qui est prévu : [FEUILLE_DE_ROUTE.md](FEUILLE_DE_ROUTE.md).

## Sécurité

- **Un garde-fou, pas un coffre-fort.** Visum arrête les erreurs du quotidien et les injections de consignes ordinaires, tant que l’agent continue de l’appeler. Il ne tient pas face à un agent hostile qui a tous les droits sur votre compte utilisateur : un tel agent peut contourner la commande ou lire la base. Voir [.github/SECURITY.md](../../.github/SECURITY.md) (en anglais).
- **Votre accord est déclaré par défaut.** Avec `[approval] verify = none`, l’agent indique où et quand vous avez dit oui, et Visum l’enregistre sans le vérifier. Activez `verify = notes` ou `verify = bridge` pour que votre « oui » soit contrôlé sur un message écrit par vous. Un petit modèle prend parfois votre demande pour un accord. Pour une écriture d’agenda, `preflight approve` refuse un oui déclaré dans les 3 secondes qui suivent la confirmation : cela rend la faute rare, cela ne vérifie pas que vous avez dit oui. Avec Claude Code et quelqu’un devant l’écran, un hook facultatif peut vous demander d’abord : [HOOK_ACCORD.md](HOOK_ACCORD.md).
- **Visum tourne sous votre propre compte par défaut** : qui peut lire vos fichiers peut lire `assistant.db` et ses jetons. Pour les mettre hors de portée de l’agent, faites tourner l’agent sous un autre utilisateur système, qui passe par le mode socket (`visum serve`, [#338](https://github.com/human-in-command/visum/issues/338)) ; voir [Mode socket](REFERENCE.fr.md#mode-socket-visum-serve).
- **Une purge n'efface pas toutes les traces.** Le texte dérivé (propositions, pré-vols, journal, notes, styles, détails des réveils, dossiers scellés seuls) est masqué en lecture dès qu'une personne est scellée et supprimé par `person seal --purge --apply` ([#695](https://github.com/human-in-command/visum/issues/695)), avec ces limites qui demeurent :
  - Les sauvegardes antérieures (y compris celle que `--apply` prend) et votre fournisseur gardent leurs copies.
  - Les fichiers de pièces jointes enregistrés sont supprimés par `--apply` ; seuls ceux téléchargés avant la migration 46 restent non suivis sur le disque ([#700](https://github.com/human-in-command/visum/issues/700)).
  - Les citations d'une personne scellée dans les messages d'autres personnes restent, car c'est le texte de ces personnes.
  - Le texte écrit par le titulaire reste visible : règles permanentes, mandats et règles de mode (dont les titres et cibles peuvent nommer la personne), notes de style sur d'autres personnes qui la mentionnent par son nom, et texte d'un accord ; rien ne part vers une personne scellée sans votre accord, et rien du tout avec un sceau complet. Une clé limitée à des espaces ou des comptes lit encore le titre de ses propres mandats, et le numéro de la personne qu'ils visent : pour les cacher, révoquez le mandat.
  - Un dossier partagé avec d'autres personnes reste visible, avec son titre et ses états ; seul un dossier qui n'existe que pour des personnes scellées est masqué et purgé.
  - Les statistiques de propositions groupées par canal ou personne (`candidates`, suggestions de mandat) ne masquent un groupe que lorsque son canal ou sa personne est scellé.
  - Les lignes d'envoi sont conservées (détachées, sans texte) pour les compteurs d'audit.
  - Après `--apply`, relancez le comptage à sec jusqu'à ce qu'il affiche zéro : une conversation peut devenir scellée une fois supprimés les mails qui étaient seuls à nommer ses autres participants.
- **Un sceau vous ferme aussi des choses à vous**, quelle que soit la clé, tant que vous ne le levez pas avec `visum person unseal` :
  - Les réunions que cette personne organise, et vos tête-à-tête avec elle, gardent leur créneau et s'affichent « occupé » : ni titre, ni organisateur, ni raison de votre décision, et `search` ne les trouve pas. Dans une réunion plus large, la personne manque parmi les invités.
  - Vous ne modifiez ni n'annulez plus par Visum votre propre réunion si cette personne y est invitée, et vous ne répondez plus à ses invitations, même pour décliner : passez par votre agenda.
  - Un sceau de la lecture seule (`--allow-writing`) ouvre les nouveaux messages et les nouveaux mails, rien d'autre : répondre, transférer et réagir restent refusés.
  - Vos brouillons pour cette personne, écrits avant le sceau, ne sont plus montrés.
  - Un pré-vol ouvert avant le sceau ne peut plus être confirmé ni envoyé, même pour quelqu'un d'autre : rouvrez-le. Vous lisez encore son résumé, sans son contexte.
  - `person merge` refuse d'absorber une fiche dans une fiche moins fermée, et `person identity-unlink` refuse de détacher une de ses adresses.
- **Visum ne sait pas de quel texte parle votre accord.** Avec `[approval] verify = notes` ou `bridge`, il vérifie que le message est de vous, qu'il a moins de 24 heures et qu'il ne sert qu'une fois, pas ce à quoi il répond. Un texte reconfirmé après votre oui part avec ce oui : relisez le dernier texte que votre agent vous montre.
- **Un accord repris compte encore pour proposer un mandat.** `visum proposal drop` retire un accord enregistré et pas envoyé, qui ne compte plus comme verdict juste, mais les candidats au mandat que Visum suggère comptent toujours la réponse. Tout mandat, c'est vous qui l'approuvez.
- **Le texte masqué dans les messages HTML n'est signalé que pour les motifs HTML et CSS courants.** À la lecture entrante (IMAP, JMAP, Gmail et Microsoft 365 : mails, messages Microsoft Teams et mails en pièce jointe sous Microsoft 365), Visum marque le texte masqué par les éléments ou styles courants (`[hidden in HTML: ...]`) et retire les caractères invisibles de bourrage. Visum n'embarque pas un moteur de mise en page complet : du texte masqué par des moyens moins courants peut encore atteindre l'agent sans marque. Les messages déjà enregistrés gardent le texte extrait lors de leur collecte ; `visum message show ID --fresh` relit à la source. Les écritures sortantes restent protégées indépendamment par le contrôle préalable, les accords, les sceaux et les mandats.

## Mode automatique

- **Plafonds et blocage des pièces jointes désactivés par défaut** : réglez `auto_cap_hourly`, `auto_cap_daily` (`0` = pas de plafond) et `auto_block_attachments` avec `visum setting set` ([#339](https://github.com/human-in-command/visum/issues/339)). Sans eux, seuls les contrôles de fichiers interdits de tout envoi s’appliquent (`attachment_forbidden`).
- **Pas de délai de veto** : une réponse automatique part dès qu’elle est permise, sans fenêtre pour l’annuler (non prévu, [#340](https://github.com/human-in-command/visum/issues/340)). `visum auto suspend` coupe tous les envois automatiques d’un coup.

## Plusieurs agents

- **Une clé ne retient un agent qu'en mode protégé.** Avec `access_mode = open`, le réglage par défaut, une clé ne limite rien : chaque agent lit et écrit tout ([PLUSIEURS_AGENTS.md](PLUSIEURS_AGENTS.md)).
- **Une clé limitée enregistre elle-même votre accord**, comme toute autre clé, avec `[approval] verify = none` : Visum ne vérifie pas que vous l'avez donné. Choisissez `notes` ou `bridge` pour qu'il soit contrôlé, jamais vieux de plus de 24 heures ni utilisé deux fois.
- **Des éléments d'une fiche n'ont pas d'origine.** Ceux écrits avant la 1.4, et ceux qu'un appel sans périmètre écrit ensuite sans preuve `message:N` ni `--space`, ne sont pas montrés à une clé à périmètre tant que le titulaire ne les a pas placés (`person place`) ([#930](https://github.com/human-in-command/visum/issues/930)). `person search` ne trouve une personne que par les surnoms montrés à la clé, mais `person alias` ou `person identity-add` répondent qu'un surnom ou un numéro existe déjà même quand il n'est pas montré à la clé. Un élément écrit par une clé garde cette origine : `person place` ne peut pas encore le rendre commun.
- **Une personne fusionnée a un seul nom pour tous.** Quand vous fusionnez les fiches de deux espaces, chaque clé qui atteint la personne lit le nom que vous avez gardé, même si son espace connaissait l'autre. Les règles et le style d'écriture des deux fiches se lisent alors aussi des deux côtés, sauf une règle posée pour un seul espace. La fusion vous prévient : gardez la fiche dont le nom peut se lire des deux côtés.
- **Le contrôle des envois d'une clé à périmètre peut manquer un écart** : quand un envoi ne laisse pas de trace et qu'un autre part dans la même minute, `visum state` peut ne montrer aucun écart à la clé. Une clé sans périmètre le voit toujours.
- **Un sujet est partagé tant que vous ne le rattachez pas à un espace.** Toute clé limitée qui connaît son nom exact ou son numéro peut s'en servir. Gardez-le à un espace avec `visum topic scope SUJET --space ESPACE --approval "…"` ([REFERENCE.fr.md](REFERENCE.fr.md)).
- **Ce qu'une clé limitée prend à son point quitte celui de l'agent principal.** Si cet agent ne tourne plus, retirez son abonnement ou sa clé : tout revient. Gardez une clé sans abonnement au point pour lire le point commun.
- **Les comptes qui partagent une connexion Microsoft 365 partagent le niveau le plus bas** choisi pour les mails, l'agenda et les discussions. C'est Visum qui tient ce niveau ; l'accord donné chez Microsoft peut rester plus large tant que vous ne le révoquez pas.

## Règles de suivi

- **Les règles ne lisent jamais les mots** : elles testent des faits (qui écrit, le canal, les champs typés d'un courriel), jamais le texte d'un sujet ou d'un corps ([ASSISTANT.fr.md](ASSISTANT.fr.md), section « Écrire une règle de suivi »).
- **Certains faits dépendent du connecteur** : un fait que le connecteur ne remplit pas ne satisfait aucune clause, donc une règle dessus ne décide rien pour cette source. Les champs de courriel ne valent que pour les courriels.
- **Sur une boîte Microsoft 365, une règle sur un champ posé par l'expéditeur ne décide rien** (lien de désabonnement, identifiant de liste, envoi automatique, importance) : Visum n'y lit aucun verdict qui prouve l'expéditeur. Pour y taire des lettres d'information, posez la règle sur la personne ou le domaine.
- **La règle d'un seul agent ne crée pas d'alerte d'agenda.** Une réunion annulée ou déplacée est enregistrée, sauf si une règle commune la met au niveau `watch`. Tout autre changement ne l'est que si une règle commune le retient ou le rend muet : posez alors une règle commune ([#961](https://github.com/human-in-command/visum/issues/961)).
- **Une règle d'un seul agent posée après l'arrivée d'un message ne le rend pas au point commun.** Un message déjà en attente que cet agent rend muet ensuite n'est compté à aucun point ; il reste dans `visum to-handle` de l'agent principal.
- **Une conversation que les règles communes rendent muette ne réveille aucun agent quand vous y écrivez**, même un agent dont la règle la suit : retirez la règle commune, ou posez-la pour les autres agents.
- **Quand vous écrivez vous-même dans une conversation, seule une règle sur cette conversation, ou sur son sujet, son compte ou son équipe, évite de réveiller un agent.** Dans une discussion à deux, une règle sur la personne suffit aussi. Une règle sur un domaine, ou sur une personne dans un mail, tait ce qu'ils envoient, pas votre propre réponse.

## Points de reprise

- **Un message stocké dans la même seconde que la lecture d'un point n'est pas une nouveauté du suivant.** `to-handle --checkpoint` note `read_at`, et `checkpoint close` (ou `wakeup close` d'un point ; `--read-at` prime) avance le curseur à cet instant : ce qui arrive après la lecture est une nouveauté du point suivant. Les curseurs et les dates des messages gardent la seconde entière : un message stocké dans la seconde même de `read_at` n'est pas compté. Il reste dans `visum to-handle`, et dans la liste d'attente donnée avec le point.

## Connecteurs

- **Microsoft 365 ne lit aucun verdict DMARC, et IMAP n'en lit un qu'une fois `IMAP_AUTHSERV_ID` nommant le serveur de son fournisseur** : sans lui, les champs du courriel posés par l'expéditeur (identifiant de liste, envoi automatique, importance…) y sont aussi ignorés, dans `message show` comme dans les règles de suivi ([Champs typés d'un courriel](REFERENCE.fr.md#champs-typés-dun-courriel) ; [réglage IMAP](CONNECTEUR_IMAP.md#nommer-le-serveur-qui-contrôle-dmarc)). Pour Microsoft 365, jusqu'à vérification sur un tenant de test.
- **IMAP / SMTP n’a pas encore été essayé sur une boîte hébergée** : essayé de bout en bout contre un serveur local Dovecot + Postfix seulement. Il démarre en mode brouillon ([CONNECTEUR_IMAP.md](CONNECTEUR_IMAP.md)).
- **SMS (`sms_gateway`)** : SMS classiques seulement (désactivez les chats RCS sur le téléphone), et les SMS tapés à la main sur le téléphone ne remontent pas ([CONNECTEUR_SMS.md](CONNECTEUR_SMS.md)).
- **WhatsApp (`whatsapp`)** : GOWA est un client non officiel, hors des conditions de Meta ; un numéro appairé peut donc être restreint. L’historique ne va pas plus loin que ce que GOWA a stocké ([CONNECTEUR_WHATSAPP.md](CONNECTEUR_WHATSAPP.md)).
- **Google Messages (`gmessages`)** : le pont est un client non officiel de Google Messages pour le web ; Google peut changer le protocole ou révoquer l’appairage. L’historique ne va pas plus loin que ce que la session appairée donne au pont ; un lu/non lu changé sur le téléphone peut apparaître avec une heure de retard, et un téléphone qui ne répond plus met jusqu’à environ 23 minutes à être signalé ([CONNECTEUR_GMESSAGES.md](CONNECTEUR_GMESSAGES.md)).
- **JMAP (`jmap`)** : pas encore testé sur un compte réel ; il démarre en mode brouillon (`SEND_MODE=draft`) ([CONNECTEUR_JMAP.md](CONNECTEUR_JMAP.md)).
- **CalDAV (`caldav`)** : pas encore testé sur un serveur réel ; l’écriture directe reste fermée jusqu’à `SEND_MODE=direct` ([CONNECTEUR_CALDAV.md](CONNECTEUR_CALDAV.md)).
- **Lark / Feishu (`lark`)** : pas encore testé sur un compte réel ; l’envoi direct reste fermé jusqu’à `SEND_MODE=direct`. La collecte couvre les groupes que Lark liste, jamais les 1-à-1, et manque une réponse quand le message qui ouvre son fil est plus ancien que la fenêtre lue ([CONNECTEUR_LARK.md](CONNECTEUR_LARK.md)).
- **Mattermost (`mattermost`)** : pas encore testé sur un serveur réel ; l’envoi direct reste fermé jusqu’à `SEND_MODE=direct`, et `visum send` publie à la racine du canal ([CONNECTEUR_MATTERMOST.md](CONNECTEUR_MATTERMOST.md)).
- **Bluesky (`bluesky`)** : pas encore testé sur un compte réel ; messages directs uniquement (`SocialNetwork`), et l’envoi direct reste fermé jusqu’à `SEND_MODE=direct` ([CONNECTEUR_BLUESKY.md](CONNECTEUR_BLUESKY.md)).
- **Slack (`slack`)** : pas encore testé sur un espace ou une sandbox réelle ; l’envoi direct reste fermé jusqu’à `SEND_MODE=direct`, et `visum send` publie à la racine de la conversation. La collecte manque les réponses dans d’anciens fils, et les éditions faites après le passage du curseur ([CONNECTEUR_SLACK.md](CONNECTEUR_SLACK.md)).

## Maturité

- **Versions** : [versionnage sémantique](https://semver.org/lang/fr/) ; un changement qui casse des commandes, des options ou la configuration arrive avec une nouvelle version majeure. Les exceptions sont notées dans l'[ADR 0003](../adr/0003-1x-compatibility.md). Les migrations de base s'appliquent seules.
- **Recherche sémantique** indisponible sur les Mac Intel ; la recherche par mots exacts reste.
