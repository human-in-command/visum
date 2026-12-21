> 🇬🇧 [English version](../reference/GRAPH_GOTCHAS.md)

# Pièges de Microsoft Graph et du tenant

Constatés à l'usage. Le code les contourne déjà : ce fichier sert à **ne pas les redécouvrir**, et à lire un
avertissement de `visum state` sans s'inquiéter à tort. Source : la docstring de
`internal/connectors/m365/`.

## Chats Teams

- **`lastUpdatedDateTime` des chats est faux** (un chat actif peut afficher une date vieille de plusieurs mois).
  On lit `lastMessagePreview` via `$expand=lastMessagePreview,members&$top=50`, liste paginée (30 pages au plus).
- **Un `$select` combiné sur `/me/chats` casse** (BadRequest) : URL minimale, sans `$select`.
- **L'aperçu ne garde que le dernier message** d'un chat : s'il est du titulaire, il masque celui d'autrui juste avant.
  Dès qu'un chat a bougé, on relit tous ses messages postérieurs au curseur. Au-delà de 100, les plus anciens
  sont lus aux passes suivantes (250 par chat et 20 pages en tout par passe), jusqu'où la lecture précédente s'était arrêtée.
- **Les messages de chat n'acceptent que `lt` sur `createdDateTime`**, avec le `$orderby` décroissant correspondant.
- **Certains chats répondent 403** : ignorés, comptés en avertissement, la collecte continue.
- Sur certains chats, le `$select` des messages répond 400 ou 500 : repli sur un appel nu.
- **Lien « page suivante » fantôme du chat de notes** : Graph rend un `@odata.nextLink` alors que la page est incomplète,
  et cette page suivante répond **500**. Corrigé : une page plus courte que `$top` est la dernière ; un 5xx sur une page
  suivante clôt la lecture sur ce qui est lu (avertissement). Un chat illisible plusieurs passes de suite lève une alerte `health`.
- **Le chat de notes n'est pas un chat ordinaire** : `/members` y répond 400 ; il est collecté à part, par son
  identifiant `48:notes`.
- Pièces jointes de chat : ce sont des liens de partage ; un fichier non partagé avec le titulaire répond 403/404, dit tel quel.

## Canaux d'équipe et réunions

- **Canaux d'équipe Teams** (`/me/joinedTeams` → `/teams/{id}/channels` → `messages` et `replies`) : collectés en lecture seule (canaux standard, privés et partagés où le titulaire est membre), avec un curseur par canal et une première passe bornée à 14 jours. Les canaux répondant `403`/`404` sont ignorés et comptés en avertissement ; un `429` fait céder la passe sans faire échouer la collecte. Écrire ou réagir dans un canal d'équipe reste hors périmètre.
- **Transcriptions de réunion : désactivées par le tenant** (403). Non utilisées.

## Qui a écrit

- **Graph signe du nom du titulaire même un message posté par l'agent** avec son jeton.
  L'application ne reconnaît que ses propres envois (id gardé en base), la marque « 🤖 Assistant », et en présumé les
  écritures de `ecritures.log`. Toujours lire `sender`, jamais le nom affiché.

## Mails et agenda

- Mails : `/me/messages` (tous dossiers), pas `/mailFolders/inbox` : certaines notifications vivent hors de la boîte de réception.
  Brouillons, indésirables et corbeille sont écartés, avec tous leurs sous-dossiers (lus par `childFolders`). Chaque passe remonte jusqu'à un mail connu ou à
  la date déjà couverte ; au-delà de dix pages, elle avertit et reprend là à la passe suivante.
- **Un mail sorti des indésirables garde son ancien `receivedDateTime` et change d'`id`** : la lecture par date ne le voit
  jamais. Chaque passe liste les indésirables, retient leurs mails (500 au plus) et recherche par `internetMessageId` ceux
  qui ont disparu.
- **Une réponse du titulaire ne se reconnaît que dans les éléments envoyés** (`parentFolderId`) : l'adresse seule peut être celle
  d'un brouillon, ou usurpée. L'exemplaire reçu d'un mail présent dans Envoyés compte aussi.
- **`$search` sur `/me/messages` ne se combine jamais avec `$filter` ni `$orderby`** (Graph répond `400`). La recherche à la source (`visum mail search`) place la requête dans `$search="…"` en échappant `\` et `"`, ne demande que `bodyPreview` (sans `body`), écarte brouillons, indésirables et corbeille par dossier, et bascule sur `/me/messages?$orderby=receivedDateTime desc` (`$top` de 1 à 100, 20 par défaut) quand la requête est vide.
- Agenda demandé avec `Prefer: outlook.timezone="UTC"` : Graph rend des heures **sans fuseau** mais en UTC.
- Une réponse à une invitation donnée dans Outlook n'est vue qu'à la collecte suivante.

## Débit

- Sur un **429** (trop de requêtes), la collecte recule seule ; ne pas relancer à la main en boucle.
- Une écriture (POST, PATCH, DELETE) n'est **jamais rejouée** après un résultat incertain : vérifier dans Teams ou Outlook,
  puis `visum delivery resolve`.

## Droits et consentement

- **Le tenant interdit le consentement utilisateur** : un droit manquant ou un utilisateur non autorisé se règle par
  l'administrateur Entra (consentement administrateur), jamais par un contournement.
- Une erreur `AADSTS…` à la connexion : la noter **mot pour mot** et la porter à l'administrateur.
- Les droits réels se lisent dans le jeton (`visum connection --state`, `visum state`), pas par des essais d'API.
