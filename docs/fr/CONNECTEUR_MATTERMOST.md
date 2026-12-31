> 🇬🇧 [English version](../guides/MATTERMOST_CONNECTOR.md)

# Connecteur Mattermost (`mattermost`)

> **État de vérification** : ce connecteur a été vérifié **hors ligne sur des jeux de test synthétiques et la suite contractuelle uniquement, et n'a pas encore été testé sur un serveur Mattermost réel**.

Connecte Visum à un serveur **Mattermost** via l'API REST v4 officielle en utilisant uniquement la bibliothèque standard Go (`internal/connectors/mattermost/`), à travers le client REST partagé (`internal/connectors/client.go`).

Ce connecteur est **optionnel** : il se compose librement aux côtés des comptes Microsoft 365, Gmail, IMAP, JMAP, CalDAV, SMS, WhatsApp, Google Messages et Lark dans la même base Visum et le même `assistant.ini`.

Mêmes garde-fous `preflight` (SHA-256), même validation du titulaire (`--approval`), mêmes mandats et styles. Texte brut uniquement (`TEXTE_BRUT = True`, `TEXTE_MAX = 4000`), pas d'images en ligne, pas de pièces jointes, pas de réactions, pas de mail, pas d'agenda, pas d'ouverture de nouveaux canaux (`OpenChat`), et **l'envoi direct reste fermé tant que le titulaire ne pose pas `ENVOI=direct`** dans le coffre.

## Prérequis côté serveur

### 1. Activer les Personal Access Tokens (administrateur Mattermost)

Dans la console système Mattermost :

1. Ouvrir **System Console -> Integrations -> Integration Management**.
2. Passer **Enable Personal Access Tokens** à `true` et enregistrer.

### 2. Créer un Personal Access Token (compte utilisateur)

Dans votre profil Mattermost :

1. Ouvrir **Profile -> Security -> Personal Access Tokens**.
2. Cliquer sur **Create Token**, saisir une description (par exemple `visum`) et copier le jeton généré (`MATTERMOST_TOKEN`).

## Installation pas à pas

### 1. Déclarer l'espace et le compte dans `assistant.ini`

Les instances multi-espaces et multi-comptes partagent une seule base SQLite et un seul `assistant.ini` :

```ini
[espace.pro]
nom = Travail
categorie = pro
actif = 1

[compte.mm-pro]
espace = pro
provider = mattermost
envoi_mode = brouillon
```

### 2. Ranger les réglages dans le coffre (jamais dans `assistant.ini`)

```bash
visum connection --settings --connector mattermost
```

Clés admises, une ligne `CLE=VALEUR` par ligne sur l'entrée standard :

- `MATTERMOST_URL` (obligatoire) : URL de base du serveur Mattermost (un suffixe `/api/v4` éventuel est retiré). Doit utiliser `https://` (ou `http://` sur boucle locale, réseau privé ou Tailscale), sans identifiants intégrés, sans paramètres de requête ni fragment.
- `MATTERMOST_TOKEN` (obligatoire) : le Personal Access Token Mattermost. Stocké uniquement dans le coffre SQLite, jamais affiché ni journalisé.
- `ENVOI` (optionnel) : `direct` uniquement lorsque le titulaire ouvre délibérément l'envoi direct ; toute autre valeur garde l'envoi fermé (`brouillon`).

Vérifier l'état enregistré (lecture seule, n'affiche jamais ni secret ni jeton) :

```bash
visum connection --state --connector mattermost
```

### Première collecte

Les chats sont lus par `visum collect --teams` : l'option garde son nom historique et vaut pour tous les connecteurs de chat. `visum collect` seul lit le mail et l'agenda, que ce connecteur n'a pas, et dit que rien n'a été lu. Convenez avec le titulaire jusqu'où remonter dans l'historique, puis lancez :

```bash
visum collect --teams --account mm-pro
```

La passe de chat planifiée du [guide d'installation](INSTALLER.md) lance la même commande chaque minute.

## Sécurité d'envoi et ouverture de l'envoi direct

L'envoi direct est **fermé par défaut**. Tant qu'il est fermé, `visum send` refuse sans aucun appel HTTP jusqu'à ce que le titulaire pose `ENVOI=direct` via `visum connection --settings --connector mattermost`.

Même avec `ENVOI=direct`, chaque message sortant passe par `visum preflight open`, `visum preflight confirm` et `visum send --proposal ID --preflight PF-N`, et `ReadChat` relit le canal à la source avant l'envoi.

**Les réponses arrivent à la racine du canal.** `visum send` passe au connecteur la référence de la conversation (`mm:<channel_id>`) : répondre à un message qui se trouve dans un fil Mattermost ne publie donc pas dans ce fil. Le connecteur sait recevoir une cible `mm:<channel_id>:<root_id>` (`root_id`), mais aucune commande Visum n'en passe aujourd'hui. Le texte brut est plafonné à `4000` caractères.

## Capacités exactes et limites actuelles

- **Collecte REST API v4 par interrogation** : interroge `GET /api/v4/users/me/channels` et `GET /api/v4/channels/{id}/posts` avec un curseur `since` en millisecondes par canal (couvrant les nouveaux posts et les posts édités). Aucune connexion WebSocket temps réel n'est utilisée.
- **Mapping des canaux** : les types de canaux Mattermost correspondent à `D` -> `chat_1a1`, `G` -> `chat_groupe`, `P` et `O` -> `canal_equipe`, avec des références `mm:`.
- **Détection des mentions personnelles** : `MentionsOwner` est activé lorsqu'un message mentionne `@username` personnellement ; les mentions globales (`@all`, `@channel`, `@here`) ne réveillent pas comme mention personnelle.
- **Reprise d'historique et membres** : la collecte historique paginée (`visum collection history --connector mattermost`, via `before`) et la liste des membres (`ChatMembers`) sont prises en charge.
- **Limites actuelles** :
  - pas de pièces jointes ni d'images en ligne ;
  - pas de réactions ;
  - pas d'envoi HTML (texte brut uniquement, jusqu'à `4000` caractères) ;
  - pas d'ouverture de nouveaux canaux (`OpenChat`) ;
  - pas de mail ni d'agenda ;
  - **pas encore testé sur un serveur Mattermost réel**.
