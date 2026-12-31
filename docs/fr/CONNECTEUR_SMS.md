> 🇬🇧 [English version](../guides/SMS_CONNECTOR.md)

# Connecteur SMS Gateway (`sms_gateway`)

> **Crédit :** ce connecteur dialogue avec le projet open source [android-sms-gateway](https://github.com/capcom6/android-sms-gateway) de capcom6 (Apache-2.0). Merci à ce projet et à ses contributeurs : l'application Android, son serveur local et son API rendent ce connecteur possible.

Connecte Visum à une passerelle **Android SMS Gateway** auto-hébergée en HTTP/HTTPS, avec la seule bibliothèque standard Go (`internal/connectors/smsgateway/`). La lecture utilise la boîte de réception de la passerelle ; l'envoi poste un message puis relit son état. Les règles HTTP partagées vivent dans `internal/connectors/client.go`, et la normalisation des numéros dans `internal/core/memory_phone.go`.

Ce connecteur est **100 % optionnel**. Il se compose librement à côté des comptes Microsoft 365, Gmail et IMAP dans la même installation : rien n'impose son usage, et le désactiver ne touche jamais les autres comptes.

Mêmes garde-fous `preflight` (SHA-256), même parole du titulaire (`--approval`), mêmes mandats et styles d'écriture que les autres connecteurs. Texte brut uniquement (`TEXTE_BRUT = True`, `TEXTE_MAX = 1600`), images refusées, pas de création de groupe, et **l'envoi direct reste fermé tant que le titulaire ne pose pas `ENVOI=direct`** dans le coffre (voir ci-dessous).

## Installation pas à pas (humains et agents IA, sur n'importe quel poste)

### 1. Installer l'application sur le téléphone Android et activer son serveur local

1. Installer **SMS Gateway** depuis le projet amont lié en tête de page, et lui accorder les autorisations SMS demandées (lire et envoyer des SMS, état du téléphone, notifications).
2. Ouvrir les réglages de l'application et activer le mode **Local Server**.
3. Dans ce mode, créer l'utilisateur et le mot de passe locaux demandés par l'application, et noter l'adresse et le port que l'application affiche pour son serveur local. Garder ce mot de passe secret : il ne va que dans le coffre Visum (étape 3), jamais dans un fichier de configuration, un journal ou un message.

### 2. Joindre le téléphone uniquement par un réseau privé

Le téléphone et la machine qui fait tourner Visum doivent se joindre uniquement par un réseau privé : votre LAN domestique, ou un réseau privé superposé tel que Tailscale.

- Sur un LAN, utiliser l'adresse privée du téléphone affichée par l'application.
- Avec Tailscale, utiliser le nom du téléphone sur le tailnet (un nom `*.ts.net`) ou son adresse tailnet, tant que les deux appareils sont sur le même tailnet.

Le `http://` clair n'est accepté par Visum que pour le loopback, les réseaux privés RFC 1918, `100.64.0.0/10` et les noms `*.ts.net` ; tout hôte public exige `https://`, et les identifiants dans l'URL elle-même sont toujours refusés.

### 3. Enregistrer les réglages du connecteur dans le coffre

Dans `~/.config/assistant/assistant.ini` on déclare le compte (étape 4) ; les secrets eux-mêmes vivent uniquement dans le coffre SQLite, jamais dans ce fichier :

```bash
visum connection --settings --connector sms_gateway
```

Clés admises : `SMS_GATEWAY_URL` (l'adresse du serveur local de l'étape 1), `SMS_GATEWAY_USER`, `SMS_GATEWAY_PASSWORD`, `SMS_GATEWAY_PHONE` (le numéro propre du téléphone, en forme E.164 telle que `+33...`, utilisé pour reconnaître le titulaire), et `ENVOI`. Laisser `ENVOI` sans valeur, ou avec une valeur autre que `direct`, pendant les essais : alors chaque envoi est refusé avec une explication. Seul le titulaire ouvre l'envoi direct, en posant `ENVOI=direct` ici.

### 4. Déclarer le compte

```ini
[general]
default_country_code = 33

[espace.perso]
nom = Personnel
categorie = perso
actif = 1

[compte.sms-perso]
espace = perso
provider = sms_gateway
envoi_mode = brouillon
```

### 5. Rattacher des numéros aux personnes

Rattacher un numéro E.164 à une fiche existante, pour que les SMS entrants de ce numéro soient rangés sur la bonne personne :

```bash
visum person identity-add <person> --phone +33639980102
```

Les expéditeurs dont l'identifiant ne se lit pas comme un numéro de téléphone (numéros courts, expéditeurs alphanumériques) gardent leur message sans identité téléphonique : aucune personne n'est créée ni rattachée au seul nom.

### Première collecte

Les chats sont lus par `visum collect --teams` : l'option garde son nom historique et vaut pour tous les connecteurs de chat. `visum collect` seul lit le mail et l'agenda, que ce connecteur n'a pas, et dit que rien n'a été lu. Convenez avec le titulaire jusqu'où remonter dans l'historique, puis lancez :

```bash
visum collect --teams --account sms-perso
```

La passe de chat planifiée du [guide d'installation](INSTALLER.md) lance la même commande chaque minute.

## Usage

Pour un premier message 1-à-1, cibler explicitement le compte SMS avec `--account` :

```bash
visum preflight open --action message --recipient <person> --account sms-perso --topic general --commitment no
visum propose --person <person> --account sms-perso --text "Bonjour" --judgment no --reason "accord titulaire"
visum send --proposal ID --preflight PF-N
```

## Limites connues

- **Désactiver les Chats RCS sur Android** (la fonctionnalité « Chats » de l'application de messagerie du téléphone) : avec les RCS actifs, le téléphone fait passer le trafic des conversations hors des SMS classiques, et la boîte de la passerelle ne voit plus ces messages. SMS classiques uniquement.
- **V1 : les SMS tapés à la main sur le téléphone ne remontent pas.** Les messages écrits directement dans l'application du téléphone ne sont pas rapportés par le point d'entrée de boîte lu par ce connecteur : Visum ne voit que les SMS reçus sur le téléphone, plus ce que Visum envoie lui-même via la passerelle.
- **Chaque passe de collecte lit d'abord la santé de la passerelle** (`GET /health`) : une lecture refusée ou en échec fait échouer la passe avec son code (`auth_required`, `rate_limited`…), compté par la santé de la collecte ; une passerelle qui répond `fail` donne un avertissement nommant les contrôles en échec (par exemple `battery:level`), et sa boîte est quand même lue. Une passerelle sans route de santé est lue comme avant.
- **Limite de pages** : une passe lit au plus 10 pages de 100 messages de la boîte de réception, à partir de 72 heures avant son curseur (voir plus bas). La passerelle répond **du plus récent au plus ancien** : quand la dixième page est pleine, les messages plus anciens ne sont jamais lus ; la passe avertit et enregistre un trou `page_limit` sur le canal `inbox`, du curseur au plus ancien message lu (un début inconnu est complété par l’heure de la dernière lecture si elle n’est pas postérieure au plus ancien message lu, et reste inconnu sinon). Si une passerelle répondait du plus ancien au plus récent, rien ne serait sauté : la passe avertit seulement, et la suivante reprend la lecture. La première passe n’enregistre aucun trou. Le connecteur n’a pas de lecteur d’historique : un tel trou est signalé, pas rempli automatiquement.
- **Un SMS illisible n'est pas écarté en silence** : un SMS dont `id` ou `createdAt` manque ou ne se lit pas est nommé dans un avertissement de la passe (`sms:<id>`, ou `sms:?` et une courte empreinte de son contenu sans id) et inscrit comme trou `unreadable_message`, que `collection state` liste avec son état de remplissage `no_reader`. La marge relit le même SMS à chaque passe : le trou n'est inscrit qu'une fois tant qu'il reste ouvert. Son texte n'est jamais montré.
- **SMS en retard** : un SMS livré en retard (téléphone éteint ou injoignable, horloge qui retarde) est daté avant le plus récent déjà collecté, donc chaque passe redemande les 72 heures avant son curseur ; ce qui est déjà en base n'est pas ajouté deux fois et ne réveille rien. **Définitivement perdu** : un SMS en retard de plus de 72 heures, et un SMS daté avant la première passe ou avant la mise à jour qui a ajouté cette marge (la marge ne remonte jamais plus loin). Au-delà de 1 000 SMS dans la marge, les plus anciens ne sont pas redemandés.
- Texte brut uniquement, 1600 caractères au plus, un seul destinataire par discussion, pas de création de groupe, pas de réactions, pas de mail : ces opérations sont refusées avec une explication claire.
