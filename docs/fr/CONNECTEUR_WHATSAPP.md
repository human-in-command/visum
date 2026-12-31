> 🇬🇧 [English version](../guides/WHATSAPP_CONNECTOR.md)

# Connecteur WhatsApp (`whatsapp`) via GOWA

> **Merci, GOWA.** Ce connecteur parle au projet [**aldinokemal/go-whatsapp-web-multidevice** (`GOWA`)](https://github.com/aldinokemal/go-whatsapp-web-multidevice) (MIT), l’API REST WhatsApp open source sur laquelle cette intégration est construite. Tout le travail de protocole WhatsApp est le leur ; Visum ne fait que consommer leur API REST.

Connecte Visum à une passerelle WhatsApp auto-hébergée en HTTP/HTTPS, avec la seule bibliothèque standard Go (`internal/connectors/whatsapp/`), via le client REST partagé (`internal/connectors/client.go`).

Ce connecteur est **100 % optionnel** : il se compose librement à côté des comptes Microsoft 365, Gmail, IMAP et SMS, dans la même base Visum et le même `assistant.ini`. **GOWA tourne à côté de Visum, jamais dans Visum** — Visum n’embarque ni démon WhatsApp, ni magasin de médias, ni session d’appairage propre.

Mêmes garde-fous `preflight` (SHA-256), même parole du titulaire (`--approval`), mêmes mandats et styles. Texte brut uniquement (`TEXTE_BRUT = True`, `TEXTE_MAX = 4096`), pas d’images en ligne, pas de mail, pas de création de groupe (les réactions peuvent être envoyées, voir plus bas), et **l’envoi direct reste fermé tant que le titulaire ne pose pas `ENVOI=direct`** dans le coffre.

## ⚠️ À lire d’abord : un client non officiel, hors des conditions de Meta

GOWA est un **client WhatsApp Web non officiel** (il parle le protocole WhatsApp Web aux serveurs WhatsApp ; il n’est ni construit ni approuvé par Meta). L’utiliser se situe **hors des conditions d’utilisation grand public de Meta** : un numéro appairé par ce biais conserve donc un **risque résiduel de restriction ou de suspension par WhatsApp/Meta** que Visum ne peut pas supprimer. Les atténuations qui dépendent de vous : faire tourner GOWA comme un démon local stable et toujours actif, sur une connexion résidentielle (pas de reconnexions ni d’appairages en rafale, pas de blasts, pas d’automatisation à grande échelle), garder chaque envoi derrière le pre-flight validé par un humain dans Visum, et prévoir le repli sur l’application du téléphone si WhatsApp remet un jour la session en question. Si ce risque n’est pas acceptable pour un numéro, ne l’appairez pas ici.

## Installation pas à pas (humain ou agent IA, sur n’importe quel poste)

Utilisez de préférence un numéro secondaire : WhatsApp peut restreindre un numéro relié à un client non officiel.

### 1. Faire tourner GOWA en local, loopback uniquement

Option A — Docker (fichier compose sur votre propre disque ; épinglez un tag de release depuis la page des releases amont plutôt qu’un tag flottant) :

```yaml
services:
  gowa:
    image: aldinokemal2104/go-whatsapp-web-multidevice:latest
    container_name: gowa
    restart: unless-stopped
    environment:
      # Dans le conteneur, le serveur doit écouter sur toutes les interfaces pour
      # que le port publié l’atteigne ; le côté HÔTE ci-dessous reste loopback only.
      APP_HOST: "0.0.0.0"
      APP_PORT: "3000"
      APP_BASIC_AUTH: "visum:<choisissez-un-mot-de-passe>"
      APP_STATICS_REQUIRE_AUTH: "true"
    ports:
      - "127.0.0.1:3000:3000"
    volumes:
      - ./gowa-data:/app/storages
      - ./gowa-statics:/app/statics
```

Démarrez avec `docker compose up -d`, puis vérifiez la sonde de santé depuis la même machine : `curl -u visum:<choisissez-un-mot-de-passe> http://127.0.0.1:3000/health`. Ne publiez jamais le port GOWA sur un réseau local ni sur Internet : un port joignable signifie que quiconque devine le mot de passe Basic Auth possède votre session WhatsApp. Sur une machine multi-appareils, restreignez-le par pare-feu hôte ou liaison `127.0.0.1`, exactement comme ci-dessus.

Option B — binaire unique : téléchargez un binaire de release depuis le projet amont, puis lancez-le avec `APP_HOST=127.0.0.1`, `APP_PORT=3000`, le même `APP_BASIC_AUTH` et `APP_STATICS_REQUIRE_AUTH=true` dans son environnement. Le raccourci mono-hôte le garde loopback-only par construction. Gardez son répertoire de données sauvegardé comme une base : il contient les clés de session WhatsApp.

Dans les deux cas : **un serveur GOWA par numéro de téléphone** appairé via Visum, un stockage stable sur disque (jamais en mémoire), et les logs de debug éteints en usage normal (GOWA prévient que les traces de debug peuvent contenir des numéros de téléphone).

### 2. Déclarer le compte dans Visum

Dans `~/.config/assistant/assistant.ini` (un numéro de téléphone est nécessaire pour que Visum vous reconnaisse comme titulaire ; voir « Numéros & routage » ci-dessous) :

```ini
[general]
default_country_code = 33

[espace.perso]
nom = Personnel
categorie = perso
actif = 1

[compte.wa-perso]
espace = perso
provider = whatsapp
envoi_mode = brouillon
```

### 3. Ranger les réglages de la passerelle dans le coffre (jamais dans `assistant.ini`)

```bash
visum connection --settings --connector whatsapp
```

Clés admises, une ligne `CLE=VALEUR` par ligne sur l’entrée standard : `WHATSAPP_URL` (par exemple `http://127.0.0.1:3000`), `WHATSAPP_USER`, `WHATSAPP_PASSWORD`, `WHATSAPP_DEVICE` (l’identifiant du slot d’appareil GOWA, envoyé comme en-tête `X-Device-Id` ; vide si un seul slot GOWA), `WHATSAPP_PHONE` (votre numéro en E.164, par exemple `+33639980102`), et `ENVOI` (`direct` uniquement lorsque vous ouvrez délibérément l’envoi direct ; toute autre valeur garde les envois fermés). `http://` n’est autorisé que vers loopback (`127.0.0.1`, `localhost`, `::1`), les réseaux privés RFC 1918, `100.64.0.0/10` et `*.ts.net` ; tout hôte public exige `https://`. Le connecteur vérifie l’URL avec `rest.verifier_url` (`internal/connectors/client.go`) avant chaque appel.

### 4. Appairage par code — pas de scan QR

```bash
visum connection --connector whatsapp
```

Visum demande à GOWA de démarrer l’appairage par numéro de téléphone pour le slot d’appareil configuré et vous affiche un code d’appairage à usage unique (jamais rangé dans le coffre ni en base). Sur le téléphone : **WhatsApp > Appareils connectés > Connecter un appareil > Connecter avec un numéro de téléphone**, puis saisissez le code. Si l’appareil est déjà appairé, la commande se contente de rapporter l’état connecté au lieu de recommencer. Vérifiez l’état rangé, en lecture seule, avec :

```bash
visum connection --state --connector whatsapp
```

Cette vue d’état montre les *noms* des réglages, les scopes et si l’envoi est ouvert — jamais le mot de passe, jamais un code d’appairage.

### 5. Rattacher les identités téléphoniques

Rattacher un numéro E.164 à une fiche existante (WhatsApp utilise un identifiant `wa:` connu, sinon `<chiffres>@s.whatsapp.net` depuis un numéro unique) :

```bash
visum person identity-add <person> --phone +33639980102
```

Faites-le pour vous-même (depuis `WHATSAPP_PHONE`) et pour chaque contact habituel. Pour un premier message 1-à-1, ciblez explicitement le compte WhatsApp avec `--account` :

```bash
visum preflight open --action message --recipient <person> --account wa-perso --topic general --commitment no
visum propose --person <person> --account wa-perso --text "Bonjour" --judgment no --reason "accord titulaire"
visum send --proposal ID --preflight PF-N
```

### Première collecte

Les chats sont lus par `visum collect --teams` : l'option garde son nom historique et vaut pour tous les connecteurs de chat. `visum collect` seul lit le mail et l'agenda, que ce connecteur n'a pas, et dit que rien n'a été lu. Convenez avec le titulaire jusqu'où remonter dans l'historique, puis lancez :

```bash
visum collect --teams --account wa-perso
```

La passe de chat planifiée du [guide d'installation](INSTALLER.md) lance la même commande chaque minute.

### 6. Rattrapage historique borné (optionnel)

Pour importer les anciens messages WhatsApp stockés par GOWA dans Visum comme messages clos (lecture seule, reprenable, borné, aucun réveil) :

```bash
visum collection history --connector whatsapp --days 30 --dry-run
visum collection history --connector whatsapp --days 30
visum collection history --connector whatsapp --days 90 --resume
```

Les messages plus récents que le curseur de collecte courante sont laissés à la collecte normale afin de pouvoir encore réveiller l’agent.

**Jusqu’où GOWA permet de remonter :** `GET /chats` (tous les chats actifs et archivés) et `GET /chat/{chat_jid}/messages` (`limit` / `offset`, jusqu’à 100 messages par page) lisent la base locale de GOWA sans déclencher de synchronisation WhatsApp à la demande. La profondeur disponible dépend donc de ce que le téléphone a poussé lors de l’appairage multi-appareil (`HistorySync`) plus les messages reçus depuis le démarrage de GOWA : quelques jours à quelques semaines avec la synchronisation standard de GOWA, ou un an et plus si GOWA a été appairé avec `WHATSAPP_FULL_HISTORY_SYNC=true` (`WHATSAPP_FULL_HISTORY_DAYS`).

## Comportement de la collecte et des envois

- **Collecte** : d’abord l’état de session de l’appareil (`GET /devices/{device_id}/status`, ou `GET /devices` sans `WHATSAPP_DEVICE`) : GOWA sert les chats depuis sa propre base, si bien qu’un appareil déconnecté ressemblerait sinon à une journée calme ; une telle passe échoue en `auth_required` (code `7`), que la santé de la collecte compte. Puis la liste des chats (`GET /chats`) et, pour chaque chat non ignoré dont le `last_message_time` est postérieur à son curseur (un chat sans cette heure est toujours lu), ses messages (`GET /chat/{chat_jid}/messages`), avec pagination bornée et un curseur par chat. La première passe est un historique clos (`sections_initiales = ["chats"]`) : elle marque chaque chat sans réveiller personne pour d’anciens messages. Un chat en échec avertit et gèle le curseur de CE chat seul ; les autres continuent. Les chats `status@broadcast` et `@newsletter` sont ignorés. Le rattrapage historique (`visum collection history --connector whatsapp`) parcourt les chats actifs et archivés page par page (`limit`/`offset`), enregistre les anciens messages en historique clos sans réveil et laisse intacts les messages à partir du curseur de collecte courante.
- **Limite de pages** : une passe lit au plus 3 pages de 100 messages par chat, à partir du curseur du chat. GOWA répond **du plus récent au plus ancien** : quand la troisième page est pleine, les messages plus anciens ne sont jamais lus ; la passe avertit et enregistre un trou `page_limit` pour ce chat, du curseur au plus ancien message lu (un début inconnu est complété par l’heure de la dernière lecture si elle n’est pas postérieure au plus ancien message lu, et reste inconnu sinon). Si un pont répondait du plus ancien au plus récent, rien ne serait sauté : la passe avertit seulement, et la suivante reprend la lecture. La première passe n’enregistre aucun trou.
- **Attribution des auteurs** par JID, jamais par nom affiché. Les suffixes d’appareil (`:4` et suivants) sont retirés. Un numéro de téléphone n’est dérivé que d’un JID `@s.whatsapp.net` ou d’un champ numéro explicite de GOWA. **Les identités `@lid` sont opaques** : un contact connu seulement comme `quelquechose@lid` garde cet identifiant (`wa:quelquechose@lid`) et n’est *jamais* fusionné avec une autre personne sous prétexte d’un même nom poussé (push name) ; rattachez un numéro explicitement (étape 5) pour les relier. Vos propres messages (`is_from_me`) sont marqués comme ceux du titulaire.
- **Pièces jointes** (images, documents, notes vocales/audio) : collectées comme pièces et téléchargées à la demande (`GET /message/{message_id}/download?phone=<chat_jid>`), avec contrôles de taille avant et après transfert et vérification du chemin de fichier rapporté par le serveur. Les écritures passent toujours par l’écriture sûre de pièces (`rest.ecrire_piece` dans `internal/connectors/client.go`) : fichiers `0600`, aucun écrasement, extensions interdites refusées.
- **Envois** : un seul `POST /send/message` par message, avec un `Idempotency-Key` dérivé du pre-flight confirmé ; jamais de rejeu aveugle. Un délai, un `5xx`, ou une réponse `2xx` sans `message_id` est classé incertain (`ErreurEnvoiIncertain`) pour que la réservation d’envoi se verrouille au lieu d’envoyer en double. Les réponses `4xx` sont des échecs certains. L’envoi est refusé net (zéro appel réseau) tant que `ENVOI=direct` n’est pas posé par le titulaire dans le coffre.
- **Réactions** : collectées sur la lecture des messages existante. GOWA les expose dans le champ `reactions` de chaque payload de `GET /chat/{chat_jid}/messages` (`emoji`, `sender_jid`, `sender_display_name`, `is_from_me`, `timestamp`), converties en entrées `SourceReaction` normalisées (emoji, auteur JID/nom, attribution au titulaire via `is_from_me`, horodatage UTC quand GOWA le donne). Aucun appel ni curseur supplémentaire : quand un message ne porte pas de réaction, la collecte et les curseurs ne changent pas.
- **Envoi d’une réaction** (ou retrait) : un seul `POST /message/{message_id}/reaction` par réaction, avec le JID du chat et l’emoji (`""` pour la retirer), derrière le même pre-flight SHA-256 (action `reaction` sur ce chat), un `Idempotency-Key` dérivé du pre-flight confirmé et `ENVOI=direct` : tant que le titulaire ne le pose pas, l’écriture est refusée net (zéro appel réseau). L’emoji est normalisé comme pour Microsoft 365 : un nom connu (`like`, `heart`, `laugh`, `surprised`, `sad`, `angry`) devient son emoji, un emoji littéral passe tel quel, tout le reste est un refus d’usage classé. Comme pour les messages, un délai ou un `5xx` est un envoi incertain (`ErreurEnvoiIncertain`) pour que personne ne rejoue avant d’avoir regardé ; un `4xx` est un échec certain.
- **Non pris en charge**, refusé de façon classée : les opérations de mail et la création de groupe. Les groupes WhatsApp dont vous faites déjà partie sont collectés en lecture ou écrits comme n’importe quel autre chat.

## Numéros & routage

Le routage multi-comptes réutilise les règles téléphoniques partagées (`internal/core/memory_phone.go`) : le connecteur `whatsapp` annonce `PREFIXE = "wa"`, donc un identifiant de messagerie `wa:` connu gagne, sinon `<chiffres>@s.whatsapp.net` est dérivé du numéro E.164 unique de la personne. Comme la collecte peut faire remonter des expéditeurs `@lid` sans aucun numéro, une telle personne peut tout de même recevoir une *réponse dans le même chat* — mais un nouveau 1-à-1 exige un identifiant `wa:` ou un numéro sur la fiche personne, exactement comme pour le SMS. Une ambiguïté (plusieurs identifiants `wa:`, plusieurs numéros) est un refus, jamais une devinette.

## Limites connues

- **Messages en retard** : chaque lecture d'une conversation repart 72 heures avant son curseur, pour un message livré en retard ; ce qui est déjà en base n'est pas ajouté deux fois. Une conversation que la liste dit inchangée est quand même relue : toutes les heures tant que son dernier message a moins de 24 heures, pour qu'un message en retard arrive en une heure environ ; une fois par jour tant qu'il a moins de 72 heures ; une conversation plus ancienne le reçoit avec son message suivant. **Définitivement perdu** : un message en retard de plus de 72 heures, et un message daté avant la première passe ou avant la mise à jour qui a ajouté cette marge.
