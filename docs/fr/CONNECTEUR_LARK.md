> 🇬🇧 [English version](../guides/LARK_CONNECTOR.md)

# Connecteur Lark / Feishu (`lark`)

Connecte Visum à **Lark** (international) ou **Feishu** (Chine continentale) via l’API officielle Open Platform et OAuth 2.0 PKCE avec la seule bibliothèque standard Go (`internal/connectors/lark/`), via le client REST partagé (`internal/connectors/client.go`).

Ce connecteur est **100 % optionnel** : il se compose librement à côté des comptes Microsoft 365, Gmail, IMAP, SMS, WhatsApp et Google Messages dans la même base Visum et le même `assistant.ini`.

Mêmes garde-fous `preflight` (SHA-256), même parole du titulaire (`--approval`), mêmes mandats et styles. Texte brut uniquement (`TEXTE_BRUT = True`, `TEXTE_MAX = 4096`), pas d’images en ligne, pas de mail, pas d’agenda, pas de réactions, pas d’ouverture de nouveau fil (`OpenChat`), et **l’envoi direct reste fermé tant que le titulaire ne pose pas `ENVOI=direct`** dans le coffre.

## ⚠️ Pas encore testé sur un compte réel

Ce connecteur a été vérifié hors ligne sur des jeux de tests synthétiques et la suite contractuelle complète de Visum, mais **n’a pas encore été testé sur un compte réel Lark ou Feishu**. Toute aide ou vérification sur un tenant de test est la bienvenue.

## Prérequis dans la console développeur Lark / Feishu

### 1. Choisir le domaine

Lark et Feishu exposent la même API sur deux domaines distincts :

- **Lark (international, par défaut)** : `LARK_DOMAIN=lark` (`https://open.larksuite.com` / `https://accounts.larksuite.com`)
- **Feishu (Chine continentale)** : `LARK_DOMAIN=feishu` (`https://open.feishu.cn` / `https://accounts.feishu.cn`)

### 2. Créer une application interne et déclarer l’URL de redirection

Dans la console développeur Lark (ou Feishu Open Platform) :

1. Créer une **application interne** (*Internal App* / *Custom App*). Relever son **App ID** (`CLIENT_ID`) et son **App Secret** (`CLIENT_SECRET`).
2. Dans **Security Settings**, déclarer l’URL de redirection OAuth 2.0 (`LARK_REDIRECT_URI`). L’adresse par défaut attendue par Visum est :
   `http://127.0.0.1:8789/callback`
   (Toute adresse `http://127.0.0.1:<port>/...` ou `http://localhost:<port>/...` est acceptée.)

### 3. Activer les scopes OAuth demandés

Dans **Permissions & Scopes** (scopes utilisateur), activer les scopes de lecture :

- `offline_access` (jeton de renouvellement)
- `im:chat:readonly` (lister les groupes, et lire le détail d’une conversation)
- `im:message:readonly` (lire les messages et l’historique)
- `im:message.p2p_msg:get_as_user` (lire les messages 1-à-1 en tant qu’utilisateur)
- `im:message.group_msg:get_as_user` (lire les messages de groupe en tant qu’utilisateur)
- `im:resource` (télécharger les pièces jointes)
- `contact:user.base:readonly` (résoudre les noms des expéditeurs)

N’activer les scopes d’envoi **que si l’envoi direct est voulu** :

- `im:message`
- `im:message.send_as_user`

> [!NOTE]
> Dans une organisation réelle, les scopes de messagerie sont classés sensibles : après publication d’une version de l’application, un administrateur du tenant doit les approuver dans la console d’administration avant que le consentement utilisateur réussisse. Pour tester, la console développeur permet de créer gratuitement un **Test Company / Test Tenant** dont vous êtes administrateur et où vous pouvez vous auto-approuver immédiatement.

## Installation pas à pas

### 1. Déclarer le compte dans `assistant.ini`

Dans `~/.config/assistant/assistant.ini` :

```ini
[espace.pro]
nom = Travail
categorie = pro
actif = 1

[compte.lark-pro]
espace = pro
provider = lark
envoi_mode = brouillon
```

### 2. Ranger les réglages de l’application dans le coffre (jamais dans `assistant.ini`)

```bash
visum connection --settings --connector lark
```

Clés admises, une ligne `CLE=VALEUR` par ligne sur l’entrée standard :

- `CLIENT_ID` (obligatoire) : l’App ID Lark/Feishu
- `CLIENT_SECRET` (obligatoire) : l’App Secret Lark/Feishu
- `LARK_DOMAIN` (optionnel) : `lark` (par défaut) ou `feishu`
- `LARK_REDIRECT_URI` (optionnel) : par défaut `http://127.0.0.1:8789/callback`
- `ENVOI` (optionnel) : `direct` uniquement lorsque le titulaire ouvre délibérément l’envoi direct ; toute autre valeur garde les envois fermés

### 3. Se connecter en OAuth 2.0 PKCE

```bash
visum connection --connector lark
```

Visum ouvre une écoute locale temporaire sur `LARK_REDIRECT_URI` et affiche l’adresse d’autorisation. Ouvrez-la dans un navigateur et acceptez les droits demandés. Si le navigateur est sur un autre poste (ou si le port local est indisponible), copiez l’URL de retour complète depuis la barre d’adresse du navigateur et collez-la dans le terminal.

Vérifier l’état enregistré (lecture seule, n’affiche jamais ni secret ni jeton) :

```bash
visum connection --state --connector lark
```

### Première collecte

Les chats sont lus par `visum collect --teams` : l'option garde son nom historique et vaut pour tous les connecteurs de chat. `visum collect` seul lit le mail et l'agenda, que ce connecteur n'a pas, et dit que rien n'a été lu. Convenez avec le titulaire jusqu'où remonter dans l'historique, puis lancez :

```bash
visum collect --teams --account lark-pro
```

La passe de chat planifiée du [guide d'installation](INSTALLER.md) lance la même commande chaque minute.

## Sécurité d’envoi et ouverture de l’envoi direct

L’envoi direct est **fermé par défaut**. Tant qu’il est fermé, `visum send` refuse sans aucun appel HTTP tant que le titulaire n’a pas ouvert l’envoi direct.

Seul le titulaire peut l’ouvrir :

1. Poser `ENVOI=direct` via `visum connection --settings --connector lark`.
2. Relancer `visum connection --connector lark` pour accorder les scopes `im:message` et `im:message.send_as_user`.

Même avec `ENVOI=direct`, chaque message sortant reste protégé par `visum preflight open` → `visum preflight confirm` → `visum send --proposal ID --preflight PF-N`, et `ReadChat` relit la conversation à la source avant l’envoi.

## Capacités et limites

- **Conversations collectées d’elles-mêmes** : les groupes seulement (`chat_groupe`), avec références `lk:`. La collecte et le rattrapage historique couvrent les conversations que Lark liste dans `GET /im/v1/chats`, jusqu’à `2000` groupes ; au-delà, la passe avertit que des groupes n’ont pas été lus.
- **Les 1-à-1 ne sont pas collectés** : cette API Lark ne renvoie jamais les messages directs (`p2p`) ; ils n’entrent donc pas dans la mémoire locale et ne réveillent pas l’agent. Visum ne reconnaît un 1-à-1 (`chat_1a1`) que lorsqu’il le lit directement par sa référence.
- **Fils** : les réponses sont lues avec le message qui ouvre leur fil, jusqu’à `250` réponses par fil (les plus récentes d’abord). Une réponse n’est pas vue quand le message qui ouvre son fil est plus ancien que la fenêtre lue (au plus trois jours avant le dernier message collecté dans cette conversation). Un fil illisible est nommé dans un avertissement de la collecte ; une lecture en direct (`ReadChat`) et le rattrapage historique le laissent de côté sans avertissement.
- **Modifications** : un message modifié depuis la dernière passe est collecté de nouveau tant qu’il reste dans cette fenêtre.
- **Mentions** : `MentionsOwner` est renseigné par message d’après les métadonnées de mention Lark (`@_all` ne compte pas comme mention personnelle).
- **Texte** : texte brut uniquement, jusqu’à `4096` caractères. Un texte qui contient une balise de mention Lark (`<at ...>`) est refusé avant tout appel HTTP, car Lark notifierait la personne ou tout le groupe.
- **Pièces jointes** : lecture et téléchargement jusqu’à `25 Mio`.
- **Rattrapage historique** : collecte historique paginée prise en charge (`visum collection history --connector lark`).
- **Non pris en charge** : mail (`ReadMail`, `SendOwnerMail`), agenda, réactions, ouverture d’un nouveau fil (`OpenChat`), images en ligne.
- **Recherche sur le chinois sans espaces** : la recherche lexicale FTS5 actuelle de Visum (tokeniseur `unicode61` et filtrage à 2 caractères) ne retrouve pas les mots à l’intérieur d’une phrase chinoise sans espaces. La recherche sémantique ONNX optionnelle le couvre ; la recherche lexicale CJK fera l’objet d’un suivi.
- **État réel** : pas encore vérifié sur un vrai compte Lark ou Feishu.
