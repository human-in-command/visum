> 🇬🇧 [English version](../guides/BLUESKY_CONNECTOR.md)

# Connecteur Bluesky (`bluesky`)

> **État de vérification** : ce connecteur a été vérifié **hors ligne sur des jeux de test synthétiques et la suite contractuelle uniquement, et n'a pas encore été testé sur un compte Bluesky réel**.

Connecte Visum aux **messages directs Bluesky** via l'API XRPC AT Protocol en utilisant uniquement la bibliothèque standard Go (`internal/connectors/bluesky/`), à travers le client REST partagé (`internal/connectors/client.go`).

Ce connecteur est **optionnel** : il se compose librement aux côtés des comptes Microsoft 365, Gmail, IMAP, JMAP, CalDAV, SMS, WhatsApp, Google Messages, Lark et Mattermost dans la même base Visum et le même `assistant.ini`.

Mêmes garde-fous `preflight` (SHA-256), même validation du titulaire (`--approval`), mêmes mandats et styles. Texte brut uniquement (`TEXTE_BRUT = True`, `TEXTE_MAX = 1000` runes, `10000` octets), pas d'images en ligne, pas de pièces jointes, pas de réactions, pas de mail, pas d'agenda, pas de flux public Bluesky (messages directs uniquement), pas d'ouverture de nouvelles conversations (`OpenChat`), et **l'envoi direct reste fermé tant que le titulaire ne pose pas `ENVOI=direct`** dans le coffre.

## Prérequis : créer un App Password Bluesky

Dans votre compte Bluesky :

1. Ouvrir **Settings -> Privacy and Security -> App Passwords**.
2. Créer un nouveau mot de passe d'application (par exemple `visum`).
3. **Cocher obligatoirement l'option « Allow access to your direct messages »** avant de valider la création.
4. Copier le mot de passe d'application généré (`BLUESKY_APP_PASSWORD`).

Si l'accès aux messages directs n'est pas activé sur l'App Password, Bluesky rejette les appels chat avec `Bad token scope`. Un App Password existant ne peut pas être modifié : il faut en créer un nouveau avec l'accès aux messages directs activé.

## Installation pas à pas

### 1. Déclarer l'espace et le compte dans `assistant.ini`

Les instances multi-espaces et multi-comptes partagent une seule base SQLite et un seul `assistant.ini` :

```ini
[espace.social]
nom = Social
categorie = perso
actif = 1

[compte.bsky-perso]
espace = social
provider = bluesky
envoi_mode = brouillon
```

### 2. Ranger les réglages dans le coffre (jamais dans `assistant.ini`)

```bash
visum connection --settings --connector bluesky
```

Clés admises, une ligne `CLE=VALEUR` par ligne sur l'entrée standard :

- `BLUESKY_HANDLE` (obligatoire) : votre identifiant Bluesky (handle ou DID).
- `BLUESKY_APP_PASSWORD` (obligatoire) : l'App Password Bluesky créé avec l'accès aux messages directs activé. Stocké uniquement dans le coffre SQLite, jamais affiché ni journalisé.
- `BLUESKY_PDS_URL` (optionnel, défaut `https://bsky.social`) : URL de base du Personal Data Server (un suffixe `/xrpc` éventuel est retiré). Doit utiliser `https://` (ou `http://` sur boucle locale ou réseau privé), sans identifiants intégrés, sans paramètres de requête ni fragment.
- `ENVOI` (optionnel) : `direct` uniquement lorsque le titulaire ouvre délibérément l'envoi direct ; toute autre valeur garde l'envoi fermé (`brouillon`).

Vérifier l'état enregistré (lecture seule, n'affiche jamais ni secret ni App Password) :

```bash
visum connection --state --connector bluesky
```

### 3. Session et routage AT Protocol

La connexion passe par `com.atproto.server.createSession` sur `BLUESKY_PDS_URL`. Si le `didDoc` retourné déclare un service `#atproto_pds`, les appels suivants suivent cette URL PDS ; les appels chat XRPC sont routés avec l'en-tête `Atproto-Proxy: did:web:api.bsky.chat#bsky_chat`.

### Première collecte

Les chats sont lus par `visum collect --teams` : l'option garde son nom historique et vaut pour tous les connecteurs de chat. `visum collect` seul lit le mail et l'agenda, que ce connecteur n'a pas, et dit que rien n'a été lu. Convenez avec le titulaire jusqu'où remonter dans l'historique, puis lancez :

```bash
visum collect --teams --account bsky-perso
```

La passe de chat planifiée du [guide d'installation](INSTALLER.md) lance la même commande chaque minute.

## Comportement réseau social (`SocialNetwork: true`)

Bluesky déclare `SocialNetwork: true` (`channel_kind: "social_network"`). Les premiers contacts d'inconnus sur Bluesky attendent le point de contrôle au lieu de réveiller immédiatement l'agent.

## Sécurité d'envoi et ouverture de l'envoi direct

L'envoi direct est **fermé par défaut**. Tant qu'il est fermé, `visum send` refuse sans aucun appel HTTP jusqu'à ce que le titulaire pose `ENVOI=direct` via `visum connection --settings --connector bluesky`.

Même avec `ENVOI=direct`, chaque message sortant passe par `visum preflight open`, `visum preflight confirm` et `visum send --proposal ID --preflight PF-N`, et `ReadChat` relit la conversation à la source avant l'envoi.

**Les réponses ne sont pas rattachées à un message précis.** `visum send` passe au connecteur la seule référence de la conversation (`bsky:<convoId>`) : la réponse arrive dans la conversation sans cible `replyTo`. Le connecteur sait recevoir une cible `bsky:<convoId>:<replyToMessageId>`, mais aucune commande Visum n'en passe aujourd'hui. Le texte brut est plafonné à `1000` runes et `10000` octets.

## Capacités exactes et limites actuelles

- **Collecte initiale et incrémentale** : la collecte initiale lit `chat.bsky.convo.listConvos` et `chat.bsky.convo.getMessages`, puis les passes incrémentales interrogent `chat.bsky.convo.getLog` (`logCreateMessage`) avec un curseur de révision global du compte. En cas de `ExpiredToken` en lecture, la session est rafraîchie et l'appel rejoué une fois ; les écritures ne sont jamais rejouées.
- **Conversations et membres** : prend en charge les conversations directes (`chat_1a1`) et de groupe (`chat_groupe`) avec des références `bsky:`, la reprise d'historique paginée (`visum collection history --connector bluesky`, via `getMessages` et `cursor`), et la liste des membres (`ChatMembers` via `getConvo`).
- **Limites actuelles** :
  - pas de pièces jointes ni d'images ;
  - pas de réactions ;
  - pas d'envoi HTML ni de facettes riches (texte brut uniquement, jusqu'à `1000` runes / `10000` octets) ;
  - pas de détection de mentions (`MentionsOwner` non implémenté) ;
  - pas d'ouverture de nouvelles conversations (`OpenChat`) ;
  - pas de mail ni d'agenda ;
  - pas de flux public Bluesky (messages directs uniquement) ;
  - **pas encore testé sur un compte Bluesky réel**.
