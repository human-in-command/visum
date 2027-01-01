> 🇬🇧 [English version](../guides/JMAP_CONNECTOR.md)

# Connecteur JMAP (Fastmail) : activation

> **Vérifié hors ligne sur des jeux de tests synthétiques et la suite contractuelle, pas encore testé sur un compte réel.** La découverte de session, la synchronisation incrémentale (`Email/changes` et repli), la lecture de fils, la recherche, les pièces jointes, les drapeaux `$flagged`, les brouillons et la soumission n'ont été vérifiés que sur des fixtures synthétiques et des échanges HTTP enregistrés. Le comportement en direct sur Fastmail, Stalwart ou Cyrus n'a pas encore été vérifié ; les retours d'essai sur un serveur JMAP réel sont bienvenus. Commencez en mode brouillon et vérifiez le résultat dans votre client mail.

Accède à toute boîte mail **JMAP** conforme RFC 8620 / RFC 8621 (Fastmail, Stalwart, Cyrus ou tout serveur JMAP compatible) avec la seule bibliothèque standard Go.

Mêmes garde-fous `preflight` (SHA-256), même parole du titulaire (`--approval`), mêmes mandats et styles d'écriture.
Aucun mail ne part seul, et **par défaut rien ne part du tout** : Visum crée uniquement des brouillons (`Email/set` avec `$draft`) sans appeler `EmailSubmission/set`.

## 1. Prérequis

1. **Créer un jeton API personnel** :
   - **Fastmail** : ouvrir `Settings -> Privacy & Security -> Integrations -> API tokens`, créer un jeton avec les droits **Mail**, et le copier.
   - **Stalwart / Cyrus / autre serveur JMAP** : générer un jeton Bearer disposant des capacités JMAP Core, Mail et Submission.
2. **Noter l'URL de session** si vous n'utilisez pas Fastmail : par défaut Visum utilise `https://api.fastmail.com/jmap/session`. Toute URL `https://` (ou adresse locale `http://` sur loopback) est acceptée via `JMAP_SESSION_URL`.

## 2. Configuration unifiée multi-espaces / multi-comptes

Visum gère **tous vos espaces, comptes et connecteurs dans une seule base SQLite (`assistant.db`) et un seul `assistant.ini`**, avec cloisonnement strict du Pre-Flight par espace.

`~/.config/assistant/assistant.ini` (Windows : `%APPDATA%\assistant\assistant.ini`) :

```ini
[space.perso]
name = Personnel
category = personal
active = 1

[account.fastmail]
space = perso
provider = jmap
identifier = vous@exemple.com
send_mode = draft

[notification]
; sans compte Microsoft 365, il n'y a pas de chat de notes Teams : none, ou command avec wakeup_command
mode = none
```

Cibler ce compte depuis la CLI :

```bash
visum connection --account fastmail
visum collect --account fastmail
visum collect                      # collecte tous les comptes actifs (isolation d'erreur par compte)
```

*(Toute opération sur un objet existant, comme `mail thread --message ID`, `mail reply` ou `attachment read`, route automatiquement vers le bon compte et le bon connecteur sans avoir à préciser `--account`.)*

## 3. Identifiants dans la base

Lancer `visum connection --settings --connector jmap`, saisir chaque ligne (la saisie est masquée), puis une ligne vide. Les identifiants sont rangés dans la table `secret` de `assistant.db` (en `0600`), jamais dans un fichier :

```ini
JMAP_TOKEN=votre-jeton-api-personnel
```

Clés facultatives (une ligne `CLE=VALEUR` chacune, sans commentaire sur la ligne : tout ce qui suit `=` est la valeur) :

| Clé | Défaut | Sens |
|---|---|---|
| `JMAP_SESSION_URL` | `https://api.fastmail.com/jmap/session` | URL de découverte de session JMAP (`https://` ou `http://` local loopback) |
| `FROM_EMAIL` | identité de session | adresse d'expédition lorsque plusieurs identités existent dans la session JMAP |
| `SEND_MODE` | `draft` | `draft` (défaut sûr) ou `direct` (uniquement sur ordre explicite du titulaire) |

Relancer `--settings` ne change que les clés saisies ; une valeur vide (`SEND_MODE=`) retire la clé. Une clé inconnue est refusée.

> **Sécurité** : `JMAP_TOKEN` n'est jamais renvoyé par `visum connection --state` (qui ne liste que les noms des clés rangées), jamais journalisé et jamais inclus dans un message d'erreur ; `visum backup` le copie avec le reste de la base. Préférez un **jeton API dédié** limité au courriel plutôt qu'un identifiant global du compte.

## 4. Vérification et première passe

```bash
visum connection --state --connector jmap     # vérification hors ligne (droits et mode d'envoi, sans réseau)
visum connection --state --account fastmail     # même vérification pour un compte nommé
visum collect --account fastmail                # collecte initiale des mails (lecture seule)
visum state                                     # vérifier la santé du compte et l'état du curseur
```

## 5. Sécurité d'envoi et pré-vol

- **Mode brouillon par défaut** : lorsque `SEND_MODE` est absent ou vaut `draft`, `visum send` (ainsi que les réponses, transferts et nouveaux mails) crée un brouillon JMAP (`Email/set` avec `$draft` dans la boîte Brouillons) et ne le soumet jamais.
- **Envoi direct** : seul le titulaire peut ouvrir l'envoi direct en posant `SEND_MODE=direct` via `visum connection --settings --connector jmap` (et `send_mode = direct` dans `assistant.ini` le cas échéant).
- **Pré-vol SHA-256 et relecture du brouillon** : chaque envoi sortant reste soumis à `visum preflight open` -> `visum preflight confirm` -> `--preflight PF-N`. Avant d'appeler `EmailSubmission/set`, le connecteur crée le brouillon, le relit via `Email/get` et vérifie que les destinataires (`To`, `Cc`, `Bcc`), l'objet et les pièces jointes correspondent exactement au pré-vol déclaré. En cas d'écart, la soumission est annulée.

## 6. Capacités et limites

- **Lecture et synchronisation incrémentale** : `Mailbox/get`, `Email/query`, `Email/get` et `Email/changes` pour la synchronisation incrémentale, avec repli automatique sur `Email/query` si le serveur renvoie `cannotCalculateChanges` (état de synchronisation expiré).
- **Fils et recherche** : lecture complète des fils (`ReadConversation`), recherche côté serveur (`SearchMail`, `FindMail`).
- **Pièces jointes** : téléchargement et envoi de pièces jointes jusqu'à 25 Mio (`uploadUrl` / `downloadUrl`).
- **Drapeaux** : marquage des messages avec `$flagged` (`MarkFlag`).
- **Brouillons et envoi** : prise en charge de `To`, `Cc` et `Bcc` sur les brouillons et les soumissions.
- **Limites actuelles** :
  - **Pas de discussions** : connecteur mail uniquement (`visum collect --teams` l'ignore).
  - **Pas d'agenda** : les agendas JMAP ne sont pas pris en charge (voir CalDAV si besoin).
  - **Pas d'images inline** : les images intégrées dans les mails sortants sont refusées.
  - **Rattrapage d'historique fenêtré** : les trous de courriels enregistrés peuvent être comblés avec `visum collection fill-gaps`. `ReadBack` est activé pour cet historique fenêtré.
  - **Pas encore testé sur compte réel** : vérifié uniquement hors ligne sur fixtures synthétiques et suite contractuelle.
