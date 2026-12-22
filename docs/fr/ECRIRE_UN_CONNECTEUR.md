> 🇬🇧 [English version](../guides/WRITE_A_CONNECTOR.md)

# Écrire son propre connecteur

Ce guide mène un contributeur d'un dossier vide à un connecteur enregistré, testé hors ligne et documenté. Il vise une **source de chats ou de messagerie** (le cas courant : un pont ou une API qui donne des conversations) et dit où un connecteur de mail ou d'agenda diffère.

À lire d'abord : [`AGENTS.md`](../../AGENTS.md) et [`AGENT_GUIDES/connectors.md`](../../AGENT_GUIDES/connectors.md) (règles de conception), [`AGENT_GUIDES/testing.md`](../../AGENT_GUIDES/testing.md) (tests hors ligne uniquement), [`AGENT_GUIDES/workflow.md`](../../AGENT_GUIDES/workflow.md) (branche, pull request, CI).

Exemples à lire à côté de ce guide, du plus petit connecteur de chats au plus gros :

| Exemple | Paquet | Guide |
|---|---|---|
| Passerelle SMS | `internal/connectors/smsgateway/` | [CONNECTEUR_SMS.md](CONNECTEUR_SMS.md) |
| WhatsApp (pont) | `internal/connectors/whatsapp/` | [CONNECTEUR_WHATSAPP.md](CONNECTEUR_WHATSAPP.md) |
| Google Messages (pont) | `internal/connectors/gmessages/` | [CONNECTEUR_GMESSAGES.md](CONNECTEUR_GMESSAGES.md) |
| Mail : IMAP, Gmail | `internal/connectors/imap/`, `gmail/` | [CONNECTEUR_IMAP.md](CONNECTEUR_IMAP.md), [CONNECTEUR_GMAIL.md](CONNECTEUR_GMAIL.md) |

## 0. Règles qui ne plient pas

- **Bibliothèque standard seulement**, aucune dépendance nouvelle. Le HTTP passe par le client partagé (`internal/connectors/client.go`).
- **Un adaptateur exécute et rapporte des faits.** Il ne décide jamais si une écriture est permise : ce sont les règles pures de `internal/core`.
- **Aucun test ne touche le réseau, un vrai compte, une base ou un serveur.** Les jeux d'essai sont synthétiques.
- **Les secrets vivent seulement dans le coffre SQLite**, jamais dans un fichier du dépôt, un journal ou un message d'erreur.
- Un nouveau connecteur est une contribution publique : suivre les règles de contribution de l'organisation (`CONTRIBUTING.md` et `AI_POLICY.md` dans `human-in-command/.github`) et [`AGENT_GUIDES/workflow.md`](../../AGENT_GUIDES/workflow.md).

## 1. Le contrat

Trois fichiers de `internal/core/` forment tout le contrat :

| Fichier | Contenu |
|---|---|
| `connector_ports.go` | `ConnectorCapabilities`, le port de lecture `ConnectorRead`, le port d'écriture `ConnectorWrite`, et une petite interface par capacité facultative |
| `connector_types.go` | Les valeurs échangées : `CollectRequest`, `Collection`, `ConnectorCursors`, `SourceChannel`, `SourceMessage`, `ChatQuery`… |
| `connector_writes.go` | `WriteAuthorization`, `ChatMessageWrite`, `WriteReceipt`… |

**`ConnectorRead` n'est pas facultatif.** Tout connecteur l'implémente en entier, car le compilateur le vérifie : `Capabilities`, `Rights`, `Owner`, `Collect`, `ReadChat`, `ReadMail`, `ChatMembers`, `ListAttachments` et `ReadAttachment`. Une source de chats sans mail ni fichiers a quand même ces méthodes : elle les **refuse** par une `core.ConnectorError` (voir `unsupported()` dans `internal/connectors/whatsapp/whatsapp.go`), jamais par un panic ni un succès vide. Ce qui est vraiment facultatif, ce sont les interfaces en plus (`ConnectorWrite`, `ConnectorChatOpener`, `ConnectorReactions`, `ConnectorMailWrite`, `ConnectorSendMode`, `ConnectorHistoryChats`…) : l'appelant en demande une, et l'absente est refusée par son nom.

`connectors.Registry.Open` vérifie la déclaration (`DeclarationGaps` dans `internal/connectors/registry.go`) et refuse un adaptateur qui :

- se nomme autrement que le nom sous lequel il est enregistré (`Capabilities().Source`) ;
- n'a pas de `Label`, ou `CanRead` faux ;
- implémente `ConnectorWrite` sans `CanWrite`, ou l'inverse ; ou déclare `CanSend` sans `CanWrite` ;
- déclare `Drafts` sans `ConnectorMailWrite`.

L'adaptateur normalise les valeurs : horodatages UTC ISO, corps en texte brut, une référence stable par message et par conversation. **Les références sont uniques dans toute la base, pas par connecteur** : donnez-leur un préfixe propre (`RefPrefix`, par exemple `wa`, `gm`, `sms`) et mettez-y ce qui les rend uniques entre vos comptes.

Capacités à décider pour une source de chats : `Chats: true` ; `RoutesByChannel` (le canal dit quel compte envoie) ; `PlainTextOnly` et `MaxTextRunes` ; `SocialNetwork` (un premier contact d'un inconnu attend le point de contrôle au lieu de réveiller l'agent : à poser là où n'importe qui peut écrire au titulaire) ; `MentionsOwner` (seulement si chaque message de groupe dit vraiment s'il nomme le titulaire ; ne jamais deviner).

## 2. Réglages et secrets

- L'adaptateur lit ses réglages dans le coffre par l'`Environment` avec lequel il est ouvert (`Secrets`, `Config`, `Clock`, `Translator`, `Transport`). Il ne lit **aucune variable d'environnement, aucun fichier et aucune horloge à lui**, et `Open` ne fait **aucun appel réseau**.
- Les réglages sont enregistrés par `visum connection --settings --connector <nom>`. Les clés acceptées forment une liste écrite à la main (`appKeysByProvider` dans `internal/core/vault.go`, voir la liste de contrôle).
- Tout masquer : donnez à votre connecteur et à ses réglages des méthodes `String`, `GoString`, `Format` et `MarshalText` qui n'impriment aucun champ (voir `whatsapp.Connector`), et ne mettez jamais un secret dans la raison d'une `ConnectorError`. La suite de contrat plante des secrets synthétiques (`Suite.SecretSettings`) et échoue si l'un apparaît dans une erreur ou un journal.
- `ENVOI` est le réglage usuel qui ouvre l'envoi direct. Un connecteur de chats est **fermé par défaut** : il n'envoie que si le titulaire pose `ENVOI=direct` (voir `DraftOnly`, `sendClosedKeys` plus bas).

## 3. Collecte et curseurs

`Collect` fait une passe et rend une `Collection` : canaux, messages (triés, ceux du titulaire compris), avertissements et **curseurs suivants**.

- `visum collect` fait la passe **mails et agenda** (`PassKindMails`) ; elle ne lit pas les chats. `visum collect --teams` fait la passe de **chats** (chats, chat de notes, chats chauds) pour chaque compte dont le connecteur déclare `Chats` ; le nom est historique. La passe complète (toutes les sections) n'existe que pour l'amorçage d'un compte. Un connecteur de chats est donc lu par la passe de chats et par l'amorçage, et son curseur `chats` est écrit par ces deux-là.
- **Le magasin ne garde que les sections de curseur que la passe possède.** La liste est figée dans `core.CursorSectionsForPass` (`internal/core/collect_cursors.go`) :
  - passe de chats : `chats`, `canaux_equipe`, `canaux_equipe_le`, `canaux_equipe_incomplet`, `canaux_equipe_pause_jusqu_a`, `canaux_equipe_reprise_depuis`, `notes` ;
  - passe de mails : `mails_vus`, `mails_reprise`, `mails_indesirables`, `agenda` ;
  - passe complète (amorçage seulement) : toutes.

  `v` et `limites_signalees` sont toujours gardées. **Toute autre clé rendue est abandonnée sans bruit** : votre passe suivante repartirait de rien et relirait les mêmes données pour toujours. Mettez le curseur d'un connecteur de chats sous `chats`, en objet indexé par la référence de la conversation (`wire.ParseChatCursors` et `wire.SetChatCursors` dans `internal/connectors/wire/people.go` le font pour vous).
- Une passe qui rend `Cursors == nil` n'écrit rien.
- **Le retour en arrière est par conversation.** Quand le magasin échoue à ranger une conversation, il remet l'entrée de cette conversation dans `chats` (et `canaux_equipe`, `notes`) à sa valeur précédente, pour que la passe suivante la relise. Il ne peut rien restaurer pour une source à **un seul décalage global** (une file où confirmer le décalage supprime les données à la source) : un tel connecteur doit garder une entrée par conversation de la page lue, pour qu'une conversation en échec retienne sa propre entrée, et ne doit pas confirmer le décalage global à la source avant que la passe soit rangée.
- Une section qui échoue est nommée dans `FailedSections` et un avertissement, et son curseur ne bouge pas ; la passe n'échoue que si toutes les sections ont échoué ou si la connexion est morte. Un échec partiel (un chat interdit) est un avertissement, pas une erreur.
- `FirstPass` et `InitialSections` disent au magasin que rien de ce qui est lu là ne réveille l'agent.

## 4. `ReadChat` avant un envoi, et sources sans historique

Avant `preflight confirm` et `send`, Visum relit la conversation en direct par `ReadChat` (voir `rereadSend` dans `cmd/visum/write_send_moved.go` et `EvaluateMoved` dans `internal/core/preflight_moved.go`) pour s'assurer que rien de nouveau n'est arrivé depuis le pre-flight. La réponse a deux sens :

| `ReadChat` répond | Visum comprend | Effet |
|---|---|---|
| les messages après `query.After` (éventuellement aucun) | la conversation a été relue, rien d'autre n'est arrivé | l'envoi continue |
| une erreur | la conversation n'a pas pu être relue | un envoi **automatique** est refusé (`conversation_not_reread`) ; un envoi approuvé par le titulaire passe avec un avertissement |

Donc **une liste vide est une affirmation** : « j'ai regardé, rien de nouveau ». Une source qui ne peut pas regarder en arrière (un bot dont la file ne montre que les mises à jour non lues, un webhook, une passerelle en écriture seule) ne doit **pas** répondre une liste vide. Elle répond les nouveaux messages qu'elle voit, et rend une `ConnectorError` quand elle ne peut pas savoir, ce qui transforme un envoi automatique en proposition pour le titulaire. Dites-le dans votre guide d'activation. Documentez le trou qui reste : les messages déjà confirmés à la source ne sont jamais relus, et le contrôle local (`LocalActivity` dans `internal/store/preflight_activity.go`) ne couvre que les autres conversations.

`ReadMail`, `ChatMembers`, `ListAttachments` et `ReadAttachment` d'une source qui n'a rien de tout cela refusent de la même façon : une `ConnectorError` claire, au message traduit.

## 5. Écritures

Un connecteur qui envoie implémente `ConnectorWrite` (`SendChat`, `SendOwnerMail`) et déclare `CanWrite` et `CanSend`.

1. **La première ligne de toute méthode d'écriture est `authorization.Permit(action, cible, tr)`.** Aucune requête ne part sans elle. La suite le vérifie, pour chaque écriture, avec une autorisation pour une autre cible et avec aucune.
2. Refuser ce que le connecteur ne fait pas (un mail, une image en ligne, une pièce jointe) avant toute requête, par un message traduit.
3. **Ne jamais rejouer une écriture.** Quand la requête a pu partir et que la réponse est inconnue (délai dépassé, connexion coupée, `5xx`), rendre une `ConnectorError` de code `core.CodeWriteUncertain` (les aides de `internal/connectors/failure.go` classent l'échec pour vous). Visum verrouille alors la réservation d'envoi. Ne jamais l'utiliser quand l'échec est certain avant l'envoi (un `4xx`).
4. Fermer l'envoi direct tant que le titulaire n'a pas ouvert, et rendre `DraftOnly` en conséquence (`ConnectorSendMode`).
5. Tout envoi passe aussi par le journal des écritures (`ecritures.log`), écrit par le cœur, pas par l'adaptateur. Le journal nomme le connecteur de l'envoi : Microsoft 365 garde ses kinds exactement (`teams-chat`, `teams-groupe`, `teams-canal-auto`, `teams-reaction`, `mail`, et le suffixe `-incertain`) ; tout autre connecteur écrit `<connector>-chat`, `<connector>-groupe`, `<connector>-reaction` (même suffixe `-incertain`), `<connector>` étant le nom stocké du connecteur du compte du canal (`whatsapp`, `gmessages`, `sms_gateway`, …). Le mail reste `mail` pour tout connecteur.

## 6. La liste de contrôle d'enregistrement

Le build n'**échoue pas** quand l'une de ces listes écrites à la main oublie votre connecteur : il fonctionne alors à moitié. Parcourez-les toutes, dans l'ordre. Les noms de fichiers sont ceux de `main` ; `<nom>` est le nom stocké (comme `sms_gateway`), `<pkg>.Name` sa constante. Un connecteur de chats avec ses propres réglages rejoint toutes les lignes ; un connecteur de mail seul saute celles marquées *(chat)*.

| # | Fichier et symbole | À ajouter |
|---|---|---|
| 1 | `internal/connectors/<pkg>/` | l'adaptateur : `Name`, `Label`, `RefPrefix`, `Open`, `Register(registry, tr)` (il appelle `RegisterWithCapabilities(Name, Open, capabilities, tr)` pour que le registre réponde à `SupportsChats` sans ouvrir de compte) |
| 2 | `cmd/visum/open_connector.go` : `newConnectorRegistry` | `<pkg>.Register` dans la liste |
| 3 | `internal/core/vault.go` : `VaultProviders` | le nom (des secrets peuvent être stockés pour lui) |
| 4 | `internal/core/vault.go` : `BuiltInConnectors` | le nom, trié : `connection --connector`, `watch` et les messages d'erreur s'en servent |
| 5 | `internal/core/vault.go` : `appKeysByProvider` | les clés de réglage que `connection --settings` accepte |
| 6 | `internal/core/memory_links.go` : `IntegratedConnectors` | le nom, trié (doublon de `BuiltInConnectors` : les systèmes qu'un lien de dossier peut nommer) |
| 7 | `internal/core/send_guards.go` : `sendClosedKeys` | la phrase traduite qu'un envoi donne quand l'envoi direct est fermé (`msg.<nom>.send_disabled`), pour un connecteur qui a `ENVOI` |
| 8 | `internal/store/vault_rights.go` : `ConnectorRights` et `appRights` | le cas qui lit les droits des réglages stockés (`<nom>:read`, `<nom>:send` quand `ENVOI=direct`) |
| 9 | `internal/store/vault_connection.go` : `ConnectionState` et `bridgeConnectionState` | le cas qui vérifie les réglages requis et l'URL (`connection --state`) ; un connecteur configuré par URL et jeton peut rejoindre `bridgeConnectionState` |
| 10 | `cmd/visum/write_preflight.go` : `staticPlainTextCapabilities` | libellé et limites d'un connecteur en texte brut, utilisés quand le connecteur ne peut pas s'ouvrir faute de réglages |
| 11 | `cmd/visum/write_preflight_open_chat.go` : `chatMetaFor` *(chat)* | `chats`, `prefix`, `label` (pour ouvrir un nouveau chat) |
| 12 | `cmd/visum/write_preflight_files.go` : `routedConnectors` | le nom, quand il lit et écrit par le compte du canal |
| 13 | `cmd/visum/write_send.go` : `routedSendConnectors` | le nom, quand ses envois passent par le compte du canal |
| 14 | `cmd/visum/write_propose.go` : `plainTextConnectors` | le nom, pour un connecteur en texte brut |
| 15 | `cmd/visum/write_mail_target.go` : `openMailConnector` | le nom dans la condition du bouchon hors ligne, pour un connecteur dont l'absence de réglages ne doit pas casser une commande de mail |
| 16 | `cmd/visum/read_agenda.go` : `connectorLabel` | le libellé du connecteur par défaut (sous-chaîne de son nom) |
| 17 | `locales/en.json` et `locales/fr.json` | chaque clé `msg.<nom>.*` utilisée, dans les deux fichiers, mêmes clés : `settings_missing`, `send_disabled`, `unsupported`, `invalid_target`, les messages d'appels prévus et de connexion |
| 18 | `cmd/visum/connection.go` : `settingsConnectionRights` et l'aiguillage de sortie de `connection` | seulement si la réponse de connexion de votre connecteur doit différer de la générique |
| 19 | le test de suite de contrat de votre paquet | voir plus bas |
| 20 | `docs/guides/<NOM>_CONNECTOR.md`, `docs/fr/CONNECTEUR_<NOM>.md`, `AGENT_GUIDES/connectors.md` (tableau des connecteurs intégrés), `docs/reference/REFERENCE.md` (Connectors) | le guide d'activation et les lignes qui listent les connecteurs |

Les lignes 3, 4 et 6 sont trois listes des mêmes noms ; gardez-les identiques. `internal/core/i18n_test.go` garde les deux catalogues en parité, mais rien ne vérifie les listes Go : après le changement, cherchez un connecteur frère (`grep -rn gmessages cmd internal locales`, hors de son propre paquet) et vérifiez que chaque occurrence hors test a son équivalent pour le vôtre. Un descripteur unique dont ces listes dériveraient est suivi dans #727.

## 7. Tests (hors ligne, en CI)

- **Tests unitaires à côté de l'adaptateur**, d'abord sur l'analyse pure (charge utile vers `SourceMessage` : horodatages, expéditeur, pièces jointes). Les jeux d'essai sont synthétiques : `@example.com`, noms fictifs, identifiants et jetons inventés.
- **La suite de contrat** (`internal/connectors/contracttest/`) : un `contracttest.Run(t, contracttest.Suite{...})` dans votre paquet, comme dans `whatsapp_test.go` ou `smsgateway_test.go`. Vous donnez la fabrique, des `Settings` synthétiques, les clés `SecretSettings`, un `ReadCase` par lecture et un `WriteCase` par écriture, chacun avec une **bande** d'échanges HTTP enregistrés (`contracttest.LoadExchanges` et un fichier JSON ; l'échange qui porte l'envoi a `"commits": true`). La suite rejoue chaque cas tel qu'enregistré, puis en dérive les échecs que le contrat tranche : une écriture sans autorisation, `4xx`, `429`, `5xx`, silence, connexion coupée, secrets dans une erreur ou un journal. Vous n'en écrivez aucun.
- Ajoutez des tests négatifs pour ce qui est à vous : un mail refusé, une cible invalide, l'envoi direct fermé.
- Lancez `gofmt`, `go vet` et les tests de vos paquets et de ceux que vous touchez (`internal/core`, `internal/store`, `cmd/visum`). Le test d'architecture (`internal/architecture_test.go`) borne la taille des fichiers (600 lignes) et exige un commentaire d'en-tête sur chaque fichier de production.
- Isolez tout essai qui dépasse le test unitaire : `ASSISTANT_DB`, `ASSISTANT_CONF` et `ASSISTANT_PIECES` dans un dossier temporaire, et `ASSISTANT_ECRITURES_LOG` aussi si le journal des écritures doit aller ailleurs qu'à côté de la base. Ne lancez jamais Visum sur l'installation d'un titulaire.

## 8. Une vérification de bout en bout hors ligne

La suite prouve l'adaptateur seul, pas que Visum garde votre curseur ni garde votre envoi. Prouvez-le une fois, contre un faux serveur à vous (un serveur `httptest` ou une bande), avec une base jetable, depuis un test Go sous `cmd/visum` qui n'existe que sur votre branche (le projet ne garde pas de test qui démarre un serveur) :

1. `connection --settings` enregistre les réglages synthétiques ; `connection --state` montre des droits valides et aucun secret.
2. `collect --teams` deux fois : le second appel doit partir du curseur du premier (votre faux serveur voit le nouveau décalage ou la nouvelle date), et les chats et messages sont rangés une fois.
3. `propose` une réponse, `proposal decide`, `preflight open`, `preflight confirm`, `send` : l'envoi atteint le faux serveur exactement une fois et `message_ref` porte votre préfixe. Rejouer le même `send` est refusé.
4. Avec l'envoi direct fermé (`ENVOI` absent), l'envoi est refusé avec la phrase de `sendClosedKeys`.
5. Réseau coupé, chaque erreur est claire et ne montre aucun secret.
6. `visum state` ne signale aucun écart du journal des écritures.

## 9. Le guide d'activation

Ajoutez `docs/guides/<NOM>_CONNECTOR.md` en anglais et son jumeau français `docs/fr/CONNECTEUR_<NOM>.md`, sur le modèle de [CONNECTEUR_WHATSAPP.md](CONNECTEUR_WHATSAPP.md) : ce dont le connecteur a besoin à côté de Visum (un pont, un bot, un compte), l'installation pas à pas avec `connection --settings --connector <nom>`, le bloc `[compte.<slug>]` de `assistant.ini`, le mode d'envoi et comment le titulaire l'ouvre, ce que la source ne sait pas faire (historique, pièces jointes, groupes, réactions), ce que répond `ReadChat`, et les risques (un client non officiel, une limite de conditions d'utilisation). Puis :

- ajoutez le connecteur au tableau de [`AGENT_GUIDES/connectors.md`](../../AGENT_GUIDES/connectors.md) et à la section Connectors de [REFERENCE.fr.md](REFERENCE.fr.md) ;
- avant de pousser, lancez `python3 tools/leak_gate.py check` et `python3 tools/leak_gate.py text <fichier>` sur les nouveaux documents : un dépôt public ne contient ni nom réel, ni numéro, ni jeton, ni chemin de machine.

## 10. Avant la pull request

- Une branche par issue, une pull request `Closes #N`, des commits en anglais. La CI lance les tests et les contrôles statiques.
- Un connecteur qui ne peut pas être testé sur un vrai compte le dit dans son guide (comme IMAP), et une première version peut être en lecture seule.
- Décrivez dans la pull request quelles lignes de la section 6 vous avez touchées, et lesquelles vous avez jugées sans objet, avec la raison.
