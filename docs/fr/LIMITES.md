> 🇬🇧 [English version](../reference/LIMITATIONS.md)

# Limites connues

Cette page dit franchement ce qu’il ne fait pas, ou pas encore. Ce qui est prévu : [FEUILLE_DE_ROUTE.md](FEUILLE_DE_ROUTE.md).

## Sécurité

- **Un garde-fou, pas un coffre-fort.** Visum arrête les erreurs du quotidien et les injections de consignes ordinaires, tant que l’agent continue de l’appeler. Il ne tient pas face à un agent hostile qui a tous les droits sur votre compte utilisateur : un tel agent peut contourner la commande ou lire la base. Voir [.github/SECURITY.md](../../.github/SECURITY.md) (en anglais).
- **Votre accord est déclaré par défaut.** Avec `[approval] verify = none`, l’agent indique où et quand vous avez dit oui, et Visum l’enregistre sans le vérifier. Activez `verify = notes` ou `verify = bridge` pour que votre « oui » soit contrôlé sur un message écrit par vous.
- **Visum tourne sous votre propre compte.** Il n’a pas encore d’utilisateur système à part : qui peut lire vos fichiers peut lire `assistant.db` et ses jetons ([#338](https://github.com/human-in-command/visum/issues/338)).
- **Une purge n'efface pas toutes les copies.** `person seal --purge --apply` ne nettoie que la base en service. Les sauvegardes antérieures gardent les données, y compris celle que `--apply` prend ; votre fournisseur garde sa propre copie ; les fichiers de pièces jointes téléchargés restent sur le disque ([#700](https://github.com/human-in-command/visum/issues/700)) ; une personne scellée citée dans le message d'un autre y reste, c'est le texte de cet autre ; le texte dérivé (propositions, journal, notes, détails des réveils, pré-vols) n'est pas encore purgé ([#695](https://github.com/human-in-command/visum/issues/695)).

## Mode automatique

- **Pas encore de plafond d’envois automatiques**, par heure ou par jour ([#339](https://github.com/human-in-command/visum/issues/339)).
- **Pas encore de blocage propre aux pièces jointes en mode automatique** : les contrôles de fichiers interdits de tout envoi s’appliquent (`attachment_forbidden`), rien de plus ([#339](https://github.com/human-in-command/visum/issues/339)).
- **Pas de délai de veto** : une réponse automatique part dès qu’elle est permise, sans fenêtre pour l’annuler ([#340](https://github.com/human-in-command/visum/issues/340)). `visum auto suspend` coupe tous les envois automatiques d’un coup.

## Connecteurs

- **IMAP / SMTP n’est pas encore testé sur une vraie boîte** : seulement contre des serveurs simulés. Il démarre en mode brouillon ([CONNECTEUR_IMAP.md](CONNECTEUR_IMAP.md)).
- **SMS (`sms_gateway`)** : SMS classiques seulement (désactivez les chats RCS sur le téléphone), et les SMS tapés à la main sur le téléphone ne remontent pas ([CONNECTEUR_SMS.md](CONNECTEUR_SMS.md)).
- **WhatsApp (`whatsapp`)** : GOWA est un client non officiel, hors des conditions de Meta ; un numéro appairé peut donc être restreint. L’historique ne va pas plus loin que ce que GOWA a stocké ([CONNECTEUR_WHATSAPP.md](CONNECTEUR_WHATSAPP.md)).
- **Google Messages (`gmessages`)** : le pont est un client non officiel de Google Messages pour le web ; Google peut changer le protocole ou révoquer l’appairage. L’historique ne va pas plus loin que ce que la session appairée donne au pont ([CONNECTEUR_GMESSAGES.md](CONNECTEUR_GMESSAGES.md)).
- **Tri des expéditeurs** : aujourd’hui, le connecteur Google Messages classe les numéros courts, les robots et numéros semblables comme expéditeurs automatiques, d’après leur forme. Ce tri automatique doit disparaître : chaque numéro aura une fiche, l’agent propose, vous décidez ([#355](https://github.com/human-in-command/visum/issues/355)).

## Maturité

- **Versions** : [versionnage sémantique](https://semver.org/lang/fr/) ; un changement qui casse des commandes, des options ou la configuration arrive avec une nouvelle version majeure. Les migrations de base s'appliquent seules.
- **Recherche sémantique** indisponible sur les Mac Intel ; la recherche par mots exacts reste.
