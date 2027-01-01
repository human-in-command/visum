> 🇬🇧 [English version](../guides/SLACK_CONNECTOR.md)

# Connecteur Slack (`slack`)

> **État de vérification** : essayé sur un espace Slack de test à deux membres fictifs : mise en place, première passe, collecte (dont un canal de plus de 250 messages, avec 120 nouveaux entre deux passes), réponses en fil, mentions, liens, historique, un envoi en privé et les erreurs. **Non essayés** : les conversations de groupe, un grand espace, les limites de débit.

Connecte Visum à un espace **Slack** via la Web API Slack en utilisant uniquement la bibliothèque standard Go (`internal/connectors/slack/`), à travers le client REST partagé (`internal/connectors/client.go`).

Ce connecteur est **optionnel** : il se compose aux côtés des autres connecteurs dans la même base Visum et le même `assistant.ini`.

Mêmes garde-fous `preflight` (SHA-256), même validation du titulaire (`--approval`), mêmes mandats et styles. Texte brut uniquement, jusqu'à `4000` caractères, et **l'envoi direct reste fermé tant que le titulaire ne pose pas `SEND_MODE=direct`** dans le coffre.

## Prérequis Slack

### 1. Créer sa propre application interne

Visum n'embarque aucune application Slack. Chaque titulaire crée sa propre application interne dans son espace, sur `api.slack.com/apps`.

C'est important : Slack impose des limites fortement réduites sur `conversations.history` et `conversations.replies` à une application non listée dans sa Marketplace et installée hors de l'organisation qui l'a créée (Tier 1 : une requête par minute et 15 messages au plus par requête). Une application interne conserve les limites normales.

### 2. Accorder les droits utilisateur

Ajouter ces droits dans **User Token Scopes** (et non dans les droits du bot) :

| Usage | Droits |
|---|---|
| Lister les conversations (les quatre sont requis : Visum demande les quatre types en un seul appel) | `channels:read`, `groups:read`, `im:read`, `mpim:read` |
| Lire l'historique et les fils | `channels:history`, `groups:history`, `im:history`, `mpim:history` |
| Résoudre les noms d'affichage (recommandé ; sans ce droit une personne apparaît sous `sl:<user_id>`) | `users:read` |
| Envoyer, seulement si `SEND_MODE=direct` est posé | `chat:write` |

Un droit d'historique manquant arrête toute la passe de collecte avec une erreur d'authentification, et pas seulement les canaux de ce type.

Installer l'application dans l'espace et copier le **User OAuth Token** (`xoxp-...`).

### Qui peut accorder ces droits

Un membre peut créer et installer une application dans son espace si l'administrateur de l'espace ne restreint pas l'installation d'applications. Dans un espace contrôlé, un administrateur d'espace ou d'organisation doit approuver l'application et ses droits.

## Installation pas à pas

### 1. Déclarer l'espace et le compte dans `assistant.ini`

`assistant.ini` est `~/.config/assistant/assistant.ini` sous Linux et macOS et `%APPDATA%\assistant\assistant.ini` sous Windows ([guide d'installation](INSTALLER.md), section 5).

Les instances multi-espaces et multi-comptes partagent une seule base SQLite et un seul `assistant.ini` :

```ini
[space.pro]
name = Travail
category = work
active = 1

[account.slack-pro]
space = pro
provider = slack
send_mode = draft
```

### 2. Ranger les réglages dans le coffre (jamais dans `assistant.ini`)

```bash
visum connection --settings --connector slack
```

Clés admises, une ligne `CLE=VALEUR` par ligne sur l'entrée standard :

- `SLACK_TOKEN` (obligatoire) : votre User OAuth Token. Stocké uniquement dans le coffre SQLite, jamais affiché ni journalisé.
- `SLACK_API_URL` (optionnel, par défaut `https://slack.com/api`) : URL de base de la Web API. Doit utiliser `https://` (ou `http://` sur boucle locale, réseau privé ou Tailscale), sans identifiants intégrés, sans paramètres de requête ni fragment.
- `SEND_MODE` (optionnel) : `direct` uniquement lorsque le titulaire ouvre délibérément l'envoi direct ; toute autre valeur le garde fermé.

Vérifier l'état enregistré (lecture seule, n'affiche jamais le jeton ; aucun appel à Slack) :

```bash
visum connection --state --connector slack
```

### Première collecte

Les chats sont lus par `visum collect --teams` : l'option garde son nom historique et vaut pour tous les connecteurs de chat. `visum collect` seul lit le mail et l'agenda, que ce connecteur n'a pas, et dit que rien n'a été lu. Convenez avec le titulaire jusqu'où remonter dans l'historique, puis lancez :

```bash
visum collect --teams --account slack-pro
```

La passe de chat planifiée du [guide d'installation](INSTALLER.md) lance la même commande chaque minute.

## Sécurité d'envoi et ouverture de l'envoi direct

L'envoi direct est **fermé par défaut** : le connecteur ne poste rien tant que le titulaire ne pose pas `SEND_MODE=direct`. Le pré-vol et `visum send` lisent tout de même Slack (compte, membres, conversation) avant le refus.

**Visum n'écrit pas dans un canal** (public ou privé), ni un nouveau message ni une réponse : seuls les échanges à deux et les groupes peuvent être visés, car un message de canal est lu par tous ses membres.

Même avec `SEND_MODE=direct`, un envoi passe par les garde-fous habituels : Pre-Flight SHA-256 (`visum preflight open`, `visum preflight confirm`), puis `--approval` ou un mandat actif. Le texte brut est plafonné à `4000` caractères.

**Les réponses arrivent à la racine de la conversation.** `visum send` transmet au connecteur la référence de la conversation (`sl:<channel_id>`) : répondre à un message situé dans un fil Slack ne poste donc pas dans ce fil. Le connecteur lui-même accepte une cible `sl:<channel_id>:<thread_ts>` (`thread_ts`), mais aucune commande Visum n'en transmet aujourd'hui.

## Capacités exactes et limites actuelles

- **Interrogation de la Web API** : chaque passe appelle `users.conversations`, `conversations.history`, et `conversations.replies` sur les messages parents ayant de nouvelles réponses, avec un curseur par conversation (`oldest_ts`, un anneau de références déjà vues `vus` et la dernière réponse lue `fils_ts`). Ni Socket Mode ni WebSocket temps réel.
- **Quelles conversations** : seulement les conversations non archivées dont le titulaire est membre, telles que `users.conversations` les renvoie. Les canaux publics que le titulaire n'a pas rejoints ne sont pas listés. La liste s'arrête après 10 pages de 200.
- **Pages bornées par passe** : chaque passe suit la pagination Slack jusqu'à 5 pages de 100 messages par conversation, et 5 pages de 100 par fil, et émet un avertissement quand elle s'arrête là. Une conversation lue depuis son curseur reprend à la passe suivante là où elle s'est arrêtée ; la première passe ne garde que les 500 messages les plus récents. Au-delà de 500 réponses d'un même fil en une passe, le reste n'est pas collecté.
- **Fils surveillés** : une réponse est collectée à la passe suivante quand son message parent a été posté moins de trois jours avant le message le plus récent collecté dans la conversation **et** fait partie des 100 messages les plus récents de la conversation. Ceux-là sont lus en un appel. Quand ils sont tous postérieurs au curseur, la passe lit aussi à partir du curseur (des appels en plus pour cette conversation), pour qu'aucun message de la conversation ne soit sauté. Une réponse à un parent plus ancien n'est pas collectée, sauf si elle a aussi été envoyée dans la conversation. La reprise d'historique et la lecture à la demande ne vont pas chercher les réponses en fil.
- **Modifications** : un message modifié après le passage du curseur n'est pas collecté de nouveau par l'interrogation.
- **Mapping des canaux** : `is_im` -> `chat_1a1`, `is_mpim` -> `chat_groupe`, `is_channel`, `is_group` ou `is_private` -> `canal_equipe`, avec des références `sl:`. Les canaux archivés sont ignorés.
- **Texte** : la mention d'un utilisateur se lit avec le nom de la personne (son identifiant Slack quand le nom ne peut pas être lu), `<!channel>` se lit `@channel`, un canal se lit `#nom` (son identifiant quand le canal n'est pas parmi les vôtres), un lien se lit comme son adresse, précédée de son libellé quand il en a un. Les codes d'emoji comme `:tada:` restent tels que Slack les envoie. Dans le champ que Visum lit, un `&lt;` ou un `<@U…>` tapé à la main ne se distingue pas d'un vrai : le premier se lit `<`, le second compte comme une mention.
- **Expéditeurs** : le titulaire est reconnu par son seul identifiant utilisateur Slack. Un message sans utilisateur, ou dont le sous-type n'est ni `thread_broadcast`, ni `file_share`, ni `me_message` (dont les entrées système et `bot_message`), est ignoré.
- **Détection des mentions personnelles** : `MentionsOwner` est activé lorsqu'un message mentionne `<@USER_ID>` du titulaire ; les mentions de diffusion (here, channel, everyone) et les mentions de groupes d'utilisateurs ne comptent pas comme mention personnelle.
- **Reprise d'historique, lecture et membres** : l'historique paginé (`visum collection history --connector slack`) et la lecture à la demande (`visum message show --fresh`) couvrent les échanges à deux et les groupes, **pas les canaux**. La lecture à la demande ne retrouve pas une réponse dans un fil : « message introuvable chez le fournisseur » ne prouve pas que la réponse a été supprimée. Aucune commande ne liste les membres : Visum les lit quand il prépare un envoi (jusqu'à 5 pages de 200). L'historique ne crée aucun contact pour Slackbot ni pour la conversation du titulaire avec lui-même.
- **Limites actuelles** :
  - pas de pièces jointes ni d'images ;
  - pas de réactions ;
  - pas d'envoi HTML ;
  - pas d'ouverture de nouvelles conversations ;
  - pas de mail ni d'agenda ;
  - pas d'écriture dans les canaux ;
  - **non essayé sur des conversations de groupe ni un grand espace**.
