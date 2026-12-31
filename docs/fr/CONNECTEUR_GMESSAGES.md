> 🇬🇧 [English version](../guides/GMESSAGES_CONNECTOR.md)

# Connecteur Google Messages (`gmessages`)

> **Merci, `mautrix/gmessages`.** La prise en charge du protocole dans le pont compagnon (`visum-gmessages-bridge`) repose sur [**`mautrix/gmessages`**](https://github.com/mautrix/gmessages) (`pkg/libgm`, AGPL-3.0-or-later). Tout le travail sur le protocole « Google Messages pour le web » est le leur ; Visum reste avec la seule bibliothèque standard Go et ne fait que consommer l’API REST locale du pont.

Connecte Visum à un pont Google Messages auto-hébergé en HTTP/HTTPS local, avec la seule bibliothèque standard Go (`internal/connectors/gmessages/`), via le client REST partagé (`internal/connectors/client.go`).

Ce connecteur est **100 % optionnel** : il se compose librement à côté des comptes Microsoft 365, Gmail, IMAP, SMS Gateway et WhatsApp, dans la même base Visum et le même `assistant.ini`. **Le pont tourne à côté de Visum, jamais dans Visum** — Visum n’embarque ni protocole Google Messages, ni session d’appairage, ni cache de médias propre.

Par rapport au connecteur Android SMS Gateway (`sms_gateway`), `gmessages` collecte les conversations **SMS, MMS et RCS** (1-à-1 et groupes existants), reprend **l’état lu/non lu** du téléphone (`source_read`), reprend **les messages envoyés depuis le téléphone** (`de_titulaire = 1`), et permet un **rattrapage historique borné** (`visum collection history`).

Mêmes garde-fous `preflight` (SHA-256), même parole du titulaire (`--approval`), mêmes mandats et styles. Texte brut uniquement (`TEXTE_BRUT = True`, `TEXTE_MAX = 4096`), pas d’images en ligne, pas de mail, pas de réactions, pas de création de groupe, et **l’envoi direct reste fermé tant que le titulaire ne pose pas `ENVOI=direct`** dans le coffre.

## ⚠️ À lire d’abord : risques et frontières de confidentialité

Avant d’appairer votre téléphone, assurez-vous d’accepter ces trois faits :

1. **Client non officiel** : le pont compagnon parle le protocole rétro-ingénieré « Google Messages pour le web » (`mautrix/gmessages`) ; il n’est ni construit ni approuvé par Google. Google peut modifier le protocole, contester la session ou révoquer l’appairage à tout moment.
2. **Passage par les serveurs de Google** : tout comme l’interface officielle « Google Messages pour le web », le trafic appairé transite par les serveurs de Google et votre téléphone (le chiffrement de bout en bout RCS se termine sur l’hôte du pont ; les SMS/MMS transitent par votre opérateur et le relais d’appairage de Google).
3. **La session appairée ouvre l’accès à tous les messages du téléphone** : une fois appairée, la session du pont peut lire tout votre historique SMS, MMS et RCS et envoyer des messages depuis votre téléphone. Gardez le pont lié uniquement en loopback (`127.0.0.1` / `::1`), protégez son fichier de session en `0600` dans un dossier `0700`, utilisez un jeton Bearer aléatoire robuste (au moins 16 octets), et n’exposez jamais le port du pont sur un réseau local ni sur Internet.

Si l’un de ces compromis n’est pas acceptable pour un numéro, ne l’appairez pas ici.

## Installation pas à pas (humain ou agent IA, sur n’importe quel poste)

### 1. Appairer et faire tourner `visum-gmessages-bridge` en local (loopback uniquement)

L’appairage utilise des cookies de compte Google et une confirmation par emoji sur le téléphone ; il n’est donc exposé **que** par la CLI du pont (`visum-gmessages-bridge pair`), jamais par HTTP :

- Extrayez les cookies Google depuis **Firefox** dans un profil isolé dédié, puis **fermez ce profil sans vous déconnecter** — ou depuis un **Chrome/Chromium isolé avec DBSC désactivé** (lancé avec un `--user-data-dir` jetable et `--disable-features=DeviceBoundSessions,EnableBoundSessionCredentials`, puis fermé sans vous déconnecter). **N’exportez jamais depuis un profil Chrome ordinaire** (DBSC fait tourner `__Secure-1PSIDTS`, provoquant `HTTP 401` au bout de ~20–30 minutes).
- Appairez une fois sur l’hôte du pont (`visum-gmessages-bridge pair`), en gardant les cookies dans un fichier `0600` (ou sur l’entrée standard) et en écrivant la session de façon atomique en `0600` dans un dossier `0700`.
- Quand les cookies doivent être renouvelés plus tard sans réappairer le téléphone, utilisez la sous-commande `visum-gmessages-bridge reauth`, puis redémarrez `visum-gmessages-bridge serve`.
- Compilation et référence complète du pont : [`bridges/gmessages/README.md`](../../bridges/gmessages/README.md) et [`bridges/gmessages/API.md`](../../bridges/gmessages/API.md).
- Démarrez le démon du pont lié strictement en loopback (`http://127.0.0.1:8765` ou `http://[::1]:8765`), avec un jeton Bearer obligatoire d’au moins 16 octets. Ne publiez jamais le port du pont sur un réseau local ni sur Internet.
- Le pont ne journalise jamais le texte des messages, les sujets, les noms de fichiers, les contacts, les numéros, les titres de conversations, les identifiants, les cookies, les jetons ni les clés de déchiffrement.

### 2. Déclarer le compte dans Visum

Dans `~/.config/assistant/assistant.ini` (réglez `default_country_code` pour normaliser proprement les numéros nationaux en E.164) :

```ini
[general]
default_country_code = 33

[espace.perso]
nom = Personnel
categorie = perso
actif = 1

[compte.gm-perso]
espace = perso
provider = gmessages
envoi_mode = brouillon
```

### 3. Ranger les réglages du pont dans le coffre (jamais dans `assistant.ini`)

```bash
visum connection --settings --connector gmessages
```

Clés admises, une ligne `CLE=VALEUR` par ligne sur l’entrée standard :

- `GMESSAGES_URL` : URL loopback du pont (par exemple `http://127.0.0.1:8765`). `http://` n’est autorisé que vers loopback (`127.0.0.1`, `localhost`, `::1`), les réseaux privés RFC 1918, `100.64.0.0/10` et `*.ts.net` ; tout hôte public exige `https://`, et les identifiants dans l’URL sont toujours refusés (`rest.verifier_url` dans `internal/connectors/client.go`).
- `GMESSAGES_TOKEN` : jeton Bearer obligatoire (`Authorization: Bearer <token>`, au moins 16 octets côté pont). Stocké uniquement dans la table SQLite `secret`, jamais affiché, journalisé ni inclus dans une erreur.
- `GMESSAGES_PHONE` : numéro E.164 optionnel du titulaire (par exemple `+33639980101`), utilisé hors ligne par `moi()` en complément des numéros SIM remontés par le pont.
- `ENVOI` : poser `ENVOI=direct` uniquement lorsque le titulaire ouvre délibérément l’envoi direct ; toute autre valeur garde l’envoi fermé.

### 4. Vérifier la session appairée (lecture seule)

```bash
visum connection --state --connector gmessages
```

Ce contrôle en lecture seule appelle `GET /status` sur le pont et indique si la session est appairée, connectée et si le téléphone répond — en n’affichant que les *noms* des réglages et les scopes, jamais le jeton Bearer.

```bash
visum connection --connector gmessages
```

Réussit lorsque le pont est appairé, connecté et que le téléphone répond ; renvoie le code de sortie `7` (`auth_required`) si la session n’est pas appairée ou a été révoquée (renouveler les cookies via `visum-gmessages-bridge reauth`, ou réappairer via `visum-gmessages-bridge pair`), ou `4` si le pont ou le téléphone est temporairement injoignable.

### 5. Rattacher les identités téléphoniques et envoyer sous pre-flight

Rattachez un numéro E.164 à chaque contact habituel :

```bash
visum person identity-add <person> --phone +33639980102
```

Pour démarrer un nouveau message 1-à-1, ciblez explicitement le compte Google Messages avec `--account` :

```bash
visum preflight open --action message --recipient <person> --account gm-perso --topic general --commitment no
visum propose --person <person> --account gm-perso --text "Bonjour" --judgment no --reason "accord titulaire"
visum send --proposal ID --preflight PF-N
```

### Première collecte

Les chats sont lus par `visum collect --teams` : l'option garde son nom historique et vaut pour tous les connecteurs de chat. `visum collect` seul lit le mail et l'agenda, que ce connecteur n'a pas, et dit que rien n'a été lu. Convenez avec le titulaire jusqu'où remonter dans l'historique, puis lancez :

```bash
visum collect --teams --account gm-perso
```

La passe de chat planifiée du [guide d'installation](INSTALLER.md) lance la même commande chaque minute.

### 6. Rattrapage historique borné (optionnel)

Pour importer l’historique SMS, MMS et RCS ancien dans Visum comme messages clos (lecture seule, reprenable, borné, aucun réveil) :

```bash
visum collection history --connector gmessages --days 30 --dry-run
visum collection history --connector gmessages --days 30
visum collection history --connector gmessages --days 90 --resume
```

Les messages plus récents que le curseur de collecte courante sont laissés à la collecte normale afin de pouvoir encore réveiller l’agent.

## Comportement de la collecte, du lu/non lu et des envois

- **Collecte** : liste les conversations de la boîte de réception (`GET /chats?folder=inbox`, pagination par curseur bornée) et s'arrête à la première page qui finit sur une conversation inchangée, sauf si une conversation à relire, ou un changement signalé par le pont, se trouve plus bas ; la première passe, puis une passe par heure, liste tout, de même que chaque passe tant que les messages d'une conversation échouent à la lecture. Elle lit ensuite les messages (`GET /chats/{conversation_id}/messages`, pagination par curseur avec `since`) pour les conversations nouvelles ou modifiées. La première passe est un amorçage clos (`sections_initiales = ["chats"]`), sans réveil pour les anciens messages. Les conversations supprimées, indésirables, bloquées ou en corbeille, ainsi que les événements système (tombstones) et messages supprimés, sont écartés. Une conversation en échec avertit et gèle uniquement son propre curseur ; les autres continuent.
- **État lu/non lu (`source_read` / `source_unread`)** : collecté sans jamais marquer les conversations comme lues sur le téléphone (aucune route `GET` n’appelle `POST /chats/{id}/read`). Quand le titulaire lit une conversation sur le téléphone ou la marque non lue, Visum met à jour cet état (visible dans `visum to-handle`, `visum wakeup show N`, `visum context message ID` et `visum message show ID --json`) sans clore le message automatiquement : avoir lu un message est un fait, pas une réponse.
- **Messages envoyés depuis le téléphone** (`is_from_me`) : collectés comme ceux du titulaire (`de_titulaire = 1`, `emetteur = "titulaire"`), clos comme messages du titulaire sans réveiller l’agent, et reconnus comme réponses couvrant les messages entrants précédents.
- **Attribution des auteurs et noms de contacts** : par identifiant, jamais par nom affiché : le numéro E.164 quand l’expéditeur en a un (`internal/core/memory_phone.go`), sinon l’identifiant nettoyé lui-même comme identifiant de messagerie (`gm:<id>`). Aucun expéditeur n’est trié d’après sa forme ([#355](https://github.com/human-in-command/visum/issues/355)) : un numéro court, un expéditeur alphanumérique ou un numéro vert reçoit une fiche créée `human` comme les autres ; l’agent propose les fiches qui ressemblent à des services et vous décidez (voir plus bas). Quand le téléphone connaît le nom du contact (`participants[].name` / `first_name`, ou `chat.name` sur un chat 1-à-1 s’il ne s’agit pas d’un numéro brut), ce nom est repris sur la fiche tandis que le rattachement d’identité reste strictement sur l’identifiant.
- **Pièces jointes** (photos, audio, documents MMS/RCS) : collectées comme pièces et téléchargées à la demande (`GET /chats/{conversation_id}/messages/{message_id}/attachments/{part_id}`), déchiffrées par le pont, bornées à 25 Mio et écrites via `rest.ecrire_piece` (fichiers `0600` dans des dossiers `0700`, sans écrasement, extensions interdites refusées).
- **Envois** : un seul `POST /send` par message (`conversation_id` pour les chats 1-à-1 ou groupes existants, `phone` pour un nouveau 1-à-1) avec un `Idempotency-Key` dérivé du pre-flight confirmé, sans jamais rejouer aveuglément. L’envoi est refusé sans aucun appel réseau tant que `ENVOI=direct` n’est pas posé dans le coffre.
  - `200 OK` avec un `message_id` final réussit.
  - `202 Accepted` (`pending: true`, `message_id: null`), `5xx`, délai dépassé ou coupure réseau lèvent `ErreurEnvoiIncertain` (`write_uncertain`, sortie `4`), verrouillant la réservation pour empêcher tout double envoi ; vérifier sur le téléphone puis trancher avec `visum delivery uncertain` / `visum delivery resolve`.
  - Les réponses `4xx` sont des échecs certains (`401` -> sortie `7`, `429` -> sortie `8`).
- **Non pris en charge**, refusé de façon classée : opérations mail, réactions, images en ligne et création de nouveaux groupes. Les groupes MMS/RCS existants sont collectés et acceptent les réponses comme n’importe quel autre chat.

## Batterie du téléphone : ce qui le réveille

Chaque demande du pont au téléphone le réveille. Le pont `0.2.0` ou plus récent garde la liste de la boîte de réception en mémoire, la tient à jour avec les événements en direct de la session appairée, et répond à `GET /chats` depuis cette mémoire. Il relit la liste sur le téléphone au démarrage, quand des événements ont pu être manqués (liaison perdue ou rétablie, téléphone muet ou revenu, présence navigateur prise par une autre session, fin d'une synchronisation de la base du téléphone), et au moins une fois par heure. Il ne sert jamais l'ancienne liste quand cette relecture échoue : la demande échoue, et les essais suivants sont espacés de 1, 2, 4, 8 puis 15 minutes tant que ni le téléphone ni la liaison ne donnent signe de vie. Le signal de liaison du protocole passe d'un par minute à un toutes les 15 minutes.

**Recompiler et réinstaller le pont pour en profiter** : il se compile et s'installe à part de Visum, donc mettre Visum à jour ne le met pas à jour.

```bash
cd bridges/gmessages
CGO_ENABLED=0 go build -o visum-gmessages-bridge ./cmd/visum-gmessages-bridge
```

Remplacer le binaire installé, relancer `visum-gmessages-bridge serve` (sans nouvel appairage), et vérifier que `bridge_version` dans `visum --json connection --state --account <slug>` vaut `0.2.0` ou plus ; le pont `0.1.0` n'en annonce aucune.

Les deux moitiés se mettent à jour dans l'ordre qu'on veut. Un Visum à jour avec un pont `0.1.0` demande déjà au téléphone une page par minute au lieu de cinq. Un Visum plus ancien avec un pont à jour reçoit ses réponses depuis la mémoire.

## Numéros & routage

Le routage multi-comptes réutilise les règles téléphoniques partagées (`internal/core/memory_phone.go`) : `gmessages` annonce `PREFIXE = "gm"`, `ENVOI_PAR_CANAL = True`, `TEXTE_BRUT = True` et `TEXTE_MAX = 4096`. Les conversations 1-à-1 et groupes existants sont routés par leur canal `gm:<conversation_id>` ; démarrer une nouvelle conversation 1-à-1 exige un unique numéro E.164 sur la fiche personne (ambiguïté ou absence = refus, jamais une devinette).

## Corriger des fiches déjà créées

Si une première collecte (ou un service émettant depuis un numéro ordinaire à 10 chiffres joignable) a déjà créé des fiches à nettoyer, utilisez les commandes `person` existantes — sans jamais modifier SQLite à la main :

1. **Lister les fiches humaines à qualifier :**

```bash
visum person inventory --status to_qualify --limit 0
visum person show <ref>
```

2. **Reclasser un automate (numéro court, service ou bot) créé en `human` :**

```bash
visum person nature <ref> --nature machine
```

Cela coupe les réveils pour cet expéditeur, classe ses messages en `informational` dans `visum to-handle` et le retire de `visum person inventory`.

3. **Remplacer un numéro brut par le vrai nom du contact** (en conservant tous les messages, appartenances aux canaux et identités téléphoniques) :
   - Si le contact a déjà une fiche nommée dans Visum, prévisualisez puis fusionnez la fiche portant le numéro dedans :

```bash
visum person merge <kept> <absorbed> --dry-run
visum person merge <kept> <absorbed>
```

   - Si aucune fiche nommée n’existe encore, créez-la puis fusionnez la fiche portant le numéro dedans (ou ajoutez un alias recherchable sans changer l’identifiant via `visum person alias <ref> "Nom complet"`) :

```bash
visum person add "Nom complet"
visum person merge <new-slug> <raw-number-ref> --dry-run
visum person merge <new-slug> <raw-number-ref>
```

## Limites connues

- **Lu/non lu vu en retard** : la bibliothèque du protocole jette les événements de conversation rejoués quand son flux d'écoute se rouvre. Une conversation lue ou marquée non lue sur le téléphone dans ce court instant apparaît à la relecture suivante de la liste, en une heure au plus. Avec le pont `0.1.0`, ou au-delà des 200 conversations les plus récentes, le même délai vaut pour un lu/non lu changé sur une ancienne conversation.
- **Téléphone éteint** : avec le signal toutes les 15 minutes, le pont peut mettre environ 23 minutes à signaler un téléphone qui ne répond plus (environ 8 auparavant). D'ici là, il répond avec la liste qu'il avait.
- **Messages en retard** : chaque lecture d'une conversation repart 72 heures avant son curseur, pour un message livré en retard ; ce qui est déjà en base n'est pas ajouté deux fois. Une conversation que la liste dit inchangée est quand même relue : toutes les heures tant que son dernier message a moins de 24 heures, pour qu'un message en retard arrive en une heure environ ; une fois par jour tant qu'il a moins de 72 heures ; une conversation plus ancienne le reçoit avec son message suivant. **Définitivement perdu** : un message en retard de plus de 72 heures, et un message daté avant la première passe ou avant la mise à jour qui a ajouté cette marge.
