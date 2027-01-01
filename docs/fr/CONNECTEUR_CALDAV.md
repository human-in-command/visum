> 🇬🇧 [English version](../guides/CALDAV_CONNECTOR.md)

# Connecteur CalDAV : activation

> **Vérifié hors ligne sur des jeux de tests synthétiques et la suite contractuelle, pas encore testé sur un compte réel.** La découverte du principal et de l'espace agenda (`PROPFIND`), les lectures `REPORT` `calendar-query` (`VEVENT` et fenêtre UTC `time-range`), l'expansion des récurrences, les réponses aux invitations (`PARTSTAT`), la création (`If-None-Match: *`), la modification (`If-Match` ETag) et la suppression d'événements n'ont été vérifiées que sur des fixtures synthétiques et des échanges HTTP enregistrés. Le comportement en direct sur Apple iCloud, Fastmail, Nextcloud, Infomaniak, Radicale ou Baikal n'a pas encore été vérifié ; les retours d'essai sur un serveur CalDAV réel sont bienvenus. Commencez avec l'écriture fermée et vérifiez les changements dans votre client agenda.

Accède à tout serveur d'agendas **CalDAV** conforme RFC 4791 (Apple iCloud Calendar, Fastmail, Nextcloud, Infomaniak, Radicale, Baikal ou tout serveur CalDAV compatible) avec la seule bibliothèque standard Go.

Mêmes garde-fous `preflight` (SHA-256), même parole du titulaire (`--approval`), mêmes mandats.
Aucun événement n'est créé, modifié ou supprimé seul, et **par défaut l'écriture directe est fermée** : Visum lit les agendas et refuse les écritures tant que le titulaire n'a pas posé `SEND_MODE=direct`.

## 1. Prérequis et points d'entrée courants

Utilisez un **mot de passe d'application** (ou un jeton dédié CalDAV) avec le point d'entrée de votre fournisseur :

| Fournisseur / Serveur | URL CalDAV | Authentification |
|---|---|---|
| **Apple iCloud Calendar** | `https://caldav.icloud.com/` | Identifiant Apple + mot de passe d'application |
| **Fastmail** | `https://caldav.fastmail.com/` | Adresse Fastmail + mot de passe d'application |
| **Nextcloud** | `https://<hote>/remote.php/dav` | Identifiant Nextcloud + mot de passe d'application |
| **Infomaniak** | `https://sync.infomaniak.com/` | Adresse Infomaniak + mot de passe d'application |
| **Radicale / Baikal** (auto-hébergé) | `https://<hote>/...` (ou `http://` local loopback / réseau privé) | Identifiant + mot de passe du compte |

Visum accepte toute URL `https://`, ou une adresse `http://` locale (loopback ou réseau privé) sans identifiants intégrés dans l'URL.

## 2. Configuration unifiée multi-espaces / multi-comptes

Visum gère **tous vos espaces, comptes et connecteurs dans une seule base SQLite (`assistant.db`) et un seul `assistant.ini`**, avec cloisonnement strict du Pre-Flight par espace.

`~/.config/assistant/assistant.ini` (Windows : `%APPDATA%\assistant\assistant.ini`) :

```ini
[space.perso]
name = Personnel
category = personal
active = 1

[account.caldav_perso]
space = perso
provider = caldav
identifier = vous@exemple.com
calendars = Personnel, Famille
send_mode = draft

[notification]
; sans compte Microsoft 365, il n'y a pas de chat de notes Teams : none, ou command avec wakeup_command
mode = none
```

- `calendars` : filtre facultatif de noms ou d'identifiants d'agendas séparés par des virgules (`*` lit tous les agendas visibles ; s'il est omis, `CALDAV_CALENDARS` ou tous les agendas visibles sont lus).
- Cibler ce compte depuis la CLI :

```bash
visum connection --account caldav_perso
visum collect --account caldav_perso
visum collect                      # collecte tous les comptes actifs (isolation d'erreur par compte)
```

*(Toute opération sur un objet existant, comme `agenda list`, `agenda reply`, `agenda modify` ou `agenda delete`, route automatiquement vers le bon compte et le bon connecteur sans avoir à préciser `--account`.)*

## 3. Identifiants dans la base

Lancer `visum connection --settings --connector caldav`, saisir chaque ligne (la saisie est masquée), puis une ligne vide. Les identifiants sont rangés dans la table `secret` de `assistant.db` (en `0600`), jamais dans un fichier :

```ini
CALDAV_URL=https://caldav.icloud.com/
CALDAV_USER=vous@exemple.com
CALDAV_PASSWORD=votre-mot-de-passe-application
```

Clés facultatives (une ligne `CLE=VALEUR` chacune, sans commentaire sur la ligne : tout ce qui suit `=` est la valeur) :

| Clé | Défaut | Sens |
|---|---|---|
| `CALDAV_EMAIL` | `CALDAV_USER` (si adresse mail) | Adresse mail du titulaire utilisée pour reconnaître ses invitations `ATTENDEE` et répondre `PARTSTAT` |
| `CALDAV_CALENDARS` | tous les agendas visibles | Filtre d'agendas par défaut (séparés par des virgules) si `calendars` n'est pas défini dans `assistant.ini` |
| `SEND_MODE` | `draft` | `draft` (défaut sûr, écriture fermée) ou `direct` (uniquement sur ordre explicite du titulaire) |

Relancer `--settings` ne change que les clés saisies ; une valeur vide (`SEND_MODE=`) retire la clé. Une clé inconnue est refusée.

> **Sécurité** : `CALDAV_PASSWORD` n'est jamais renvoyé par `visum connection --state` (qui ne liste que les noms des clés rangées), jamais journalisé et jamais inclus dans un message d'erreur ; `visum backup` le copie avec le reste de la base. Préférez toujours un **mot de passe d'application** à votre mot de passe principal.

## 4. Vérification et première passe

```bash
visum connection --state --connector caldav    # vérification hors ligne (droits et mode d'envoi, sans réseau)
visum connection --state --account caldav_perso # même vérification pour un compte nommé
visum collect --account caldav_perso           # collecte initiale des agendas (lecture seule)
visum state                                    # vérifier la santé du compte et l'état du curseur
```

## 5. Garde-fous d'écriture et pré-vol

- **Écriture fermée par défaut** : lorsque `SEND_MODE` est absent ou vaut `draft`, toute écriture d'agenda (`agenda reply`, `agenda create`, `agenda meeting`, `agenda modify`, `agenda delete`) est refusée avec `msg.caldav.send_disabled`. Seul le titulaire peut ouvrir l'écriture directe en posant `SEND_MODE=direct` via `visum connection --settings --connector caldav`.
- **Pré-vol SHA-256** : chaque écriture sortante reste soumise à `visum preflight open` -> `visum preflight confirm` -> `--preflight PF-N` (un engagement demande aussi un mandat d'engagement actif ; sauf mandat qui laisse l'écriture partir seule, le oui du titulaire est d'abord enregistré avec `visum preflight approve PF-N`).
- **Concurrence optimiste (`If-None-Match` / `If-Match` ETag)** : la création d'événement (`PUT`) envoie `If-None-Match: *` pour éviter d'écraser un UID existant, tandis que les modifications, réponses et suppressions envoient l'ETag lu lors de la collecte (`If-Match: "<etag>"`) lorsque le serveur en fournit un. Si l'événement a changé sur le serveur CalDAV (`412 Precondition Failed`), Visum refuse l'écriture (`msg.caldav.etag_conflict`) afin de relire avant de recommencer.
- **Écritures incertaines** : un délai expiré, une coupure réseau ou une réponse `5xx` après le départ de la requête renvoie `write_uncertain`, ce qui verrouille la réservation sans jamais relancer automatiquement.

## 6. Capacités et limites

- **Lecture** : découverte WebDAV du principal et de `calendar-home-set` (`PROPFIND`), liste des agendas, requêtes RFC 4791 `REPORT` `calendar-query` filtrées sur `VEVENT` et une fenêtre UTC `time-range` (ainsi que lecture par `UID` pour `ReadEvent`).
- **Récurrences** : expansion des règles `RRULE` (`DAILY`, `WEEKLY`, `MONTHLY`, `YEARLY`), des exceptions `EXDATE` et des surcharges `RECURRENCE-ID` dans des bornes fixes.
- **Écritures** : `create`, `meeting`, `reply` (`PARTSTAT`), `modify` et `delete`.
- **Limites actuelles** :
  - **Agenda uniquement** : ni courriel ni discussion (`visum collect --teams` l'ignore ; les commandes `mail` sont refusées).
  - **Pas de requête free/busy serveur** : les vérifications de disponibilité s'appuient sur les événements collectés.
  - **Pas encore testé sur serveur réel** : vérifié uniquement hors ligne sur fixtures synthétiques et suite contractuelle.
