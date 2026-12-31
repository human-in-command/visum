> 🇬🇧 [English version](../guides/SLACK_CONNECTOR.md)

# Connecteur Slack (`slack`)

> **État de vérification** : ce connecteur a été vérifié **hors ligne sur des jeux de test synthétiques et la suite contractuelle uniquement, et n'a pas encore été testé sur un espace ou une sandbox Slack réelle**.

Connecte Visum à un espace **Slack** via la Web API Slack en utilisant uniquement la bibliothèque standard Go (`internal/connectors/slack/`), à travers le client REST partagé (`internal/connectors/client.go`).

Ce connecteur est **optionnel** : il se compose aux côtés des autres connecteurs dans la même base Visum et le même `assistant.ini`.

Mêmes garde-fous `preflight` (SHA-256), même validation du titulaire (`--approval`), mêmes mandats et styles. Texte brut uniquement, jusqu'à `4000` caractères, et **l'envoi direct reste fermé tant que le titulaire ne pose pas `ENVOI=direct`** dans le coffre.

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
| Envoyer, seulement si `ENVOI=direct` est posé | `chat:write` |

Un droit d'historique manquant arrête toute la passe de collecte avec une erreur d'authentification, et pas seulement les canaux de ce type.

Installer l'application dans l'espace et copier le **User OAuth Token** (`xoxp-...`).

### Qui peut accorder ces droits

Un membre peut créer et installer une application dans son espace si l'administrateur de l'espace ne restreint pas l'installation d'applications. Dans un espace contrôlé, un administrateur d'espace ou d'organisation doit approuver l'application et ses droits.

## Installation pas à pas

### 1. Déclarer l'espace et le compte dans `assistant.ini`

Les instances multi-espaces et multi-comptes partagent une seule base SQLite et un seul `assistant.ini` :

```ini
[espace.pro]
nom = Travail
categorie = pro
actif = 1

[compte.slack-pro]
espace = pro
provider = slack
envoi_mode = brouillon
```

### 2. Ranger les réglages dans le coffre (jamais dans `assistant.ini`)

```bash
visum connection --settings --connector slack
```

Clés admises, une ligne `CLE=VALEUR` par ligne sur l'entrée standard :

- `SLACK_TOKEN` (obligatoire) : votre User OAuth Token. Stocké uniquement dans le coffre SQLite, jamais affiché ni journalisé.
- `SLACK_API_URL` (optionnel, par défaut `https://slack.com/api`) : URL de base de la Web API. Doit utiliser `https://` (ou `http://` sur boucle locale, réseau privé ou Tailscale), sans identifiants intégrés, sans paramètres de requête ni fragment.
- `ENVOI` (optionnel) : `direct` uniquement lorsque le titulaire ouvre délibérément l'envoi direct ; toute autre valeur le garde fermé.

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

L'envoi direct est **fermé par défaut** : le connecteur refuse tout envoi, sans aucun appel HTTP, tant que le titulaire ne pose pas `ENVOI=direct`.

Même avec `ENVOI=direct`, un envoi passe par les garde-fous habituels : Pre-Flight SHA-256 (`visum preflight open`, `visum preflight confirm`), puis `--approval` ou un mandat actif. Le texte brut est plafonné à `4000` caractères.

**Les réponses arrivent à la racine de la conversation.** `visum send` transmet au connecteur la référence de la conversation (`sl:<channel_id>`) : répondre à un message situé dans un fil Slack ne poste donc pas dans ce fil. Le connecteur lui-même accepte une cible `sl:<channel_id>:<thread_ts>` (`thread_ts`), mais aucune commande Visum n'en transmet aujourd'hui.

## Capacités exactes et limites actuelles

- **Interrogation de la Web API** : chaque passe appelle `users.conversations`, `conversations.history`, et `conversations.replies` sur les messages parents ayant des réponses, avec un curseur par conversation (`oldest_ts` et un anneau de références déjà vues, `vus`). Ni Socket Mode ni WebSocket temps réel.
- **Quelles conversations** : seulement les conversations non archivées dont le titulaire est membre, telles que `users.conversations` les renvoie. Les canaux publics que le titulaire n'a pas rejoints ne sont pas listés. La liste s'arrête après 10 pages de 200.
- **Pages bornées par passe** : chaque passe suit la pagination Slack jusqu'à 5 pages de 100 messages par conversation, et 5 pages de 100 par fil. S'il en reste, la passe émet un avertissement ; le curseur avance quand même, donc certains de ces messages peuvent ne jamais être collectés par l'interrogation.
- **Fils anciens manqués** : `conversations.history` est demandé à partir du curseur du canal ; une réponse postée dans un fil dont le message parent précède ce curseur n'est donc pas collectée. La reprise d'historique et la lecture à la demande ne vont pas non plus chercher les réponses en fil : une telle réponse reste invisible, sauf si elle a aussi été envoyée dans le canal.
- **Modifications** : un message modifié après le passage du curseur n'est pas collecté de nouveau par l'interrogation.
- **Mapping des canaux** : `is_im` -> `chat_1a1`, `is_mpim` -> `chat_groupe`, `is_channel`, `is_group` ou `is_private` -> `canal_equipe`, avec des références `sl:`. Les canaux archivés sont ignorés.
- **Expéditeurs** : le titulaire est reconnu par son seul identifiant utilisateur Slack. Un message sans utilisateur, ou dont le sous-type n'est ni `thread_broadcast`, ni `file_share`, ni `me_message` (dont les entrées système et `bot_message`), est ignoré.
- **Détection des mentions personnelles** : `MentionsOwner` est activé lorsqu'un message mentionne `<@USER_ID>` du titulaire ; les mentions de diffusion (here, channel, everyone) et les mentions de groupes d'utilisateurs ne comptent pas comme mention personnelle.
- **Reprise d'historique, lecture et membres** : l'historique paginé (`visum collection history --connector slack`), la lecture d'une conversation à la demande et la liste des membres sont pris en charge. La liste des membres s'arrête après 5 pages de 200.
- **Limites actuelles** :
  - pas de pièces jointes ni d'images ;
  - pas de réactions ;
  - pas d'envoi HTML ;
  - pas d'ouverture de nouvelles conversations ;
  - pas de mail ni d'agenda ;
  - **pas encore testé sur un espace ou une sandbox Slack réelle**.
