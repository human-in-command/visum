> 🇬🇧 [English version](../guides/TRIGGERS.md)

# Déclenchement : comment l'agent est réveillé

La collecte est du code planifié (timers utilisateur systemd sous Linux, LaunchAgents sous macOS, tâches planifiées sous Windows). Elle synchronise vos canaux de messagerie dans SQLite, et ne réveille l'agent que pour quelques motifs :

- `owner` : un message du titulaire dans son chat de notes (comptes Microsoft 365) ou dans le fil du titulaire d'un pont de contrôle ;
- `incoming_message` : un nouveau message d'autrui (phase d'adoption) ;
- `urgent` : une règle de suivi `urgent` posée en base (`visum follow …`) ;
- `auto_channel` : un message couvert par un mandat d'automatisation actif de l'agent qui lit le réveil (`incoming_message` pour les autres) ;
- `topic_to_scope`, `checkpoint` (8h, 13h, 17h, s'il y a quelque chose), `health` (la collecte va mal).

Le réveil ne porte **qu'un numéro et un motif** (« réveil N : motif »), jamais un résumé. L'agent lit tout à la source :
`visum wakeup show N --json`.

La collecte tourne jour et nuit ; le créneau ne décide que des réveils. Hors créneau (nuit, week-end), seuls partent les réveils `owner`, `health` pour une collecte morte, et `urgent` si l'espace de l'urgent est ouvert.

La passe des chats est `visum collect --teams`, aussi écrite `visum collect --chats` (la même passe, alias conservé pour la ligne 1.x). Elle lit les chats et le chat de notes des comptes qui en ont, et ignore les autres. La passe courrier et agenda est `visum collect`.

## Choisir le mode

Réglez le canal de réveil dans `assistant.ini`, section `[notification]`, clé `mode`. Par ordre de recommandation :

1. **`command`, détaché** (`detach = 1`) : Visum lance à chaque réveil un programme à vous, typiquement une CLI d'agent sans interface. Fonctionne avec tout compte, sans chat ni pont.
2. **`bridge`** : un adaptateur JSON entrée/sortie standard que vous exploitez, pour un fil de contrôle.
3. **`notes`** : le chat de notes du titulaire. C'est le **cas Microsoft 365 seulement**, pas un défaut pour tous les comptes.
4. **`none`** : rien ne réveille l'agent. Les réveils restent ouverts et se lisent à la demande.

Sans valeur, `mode` vaut `notes` si un compte Microsoft 365 est configuré, et `none` sinon. Une valeur inconnue est refusée, avec la liste des modes acceptés. Avec `none`, `visum welcome` signale que rien ne réveille l'agent.

## 1. Mode `command` (détaché : une CLI d'agent sans interface)

```ini
[notification]
mode = command
commande_reveil = my-agent -p
detach = 1
```

- À chaque réveil, Visum exécute `commande_reveil` avec la ligne de réveil (« réveil N : motif », 200 caractères au plus) en **dernier argument**.
- La commande est découpée comme un shell mais lancée **sans shell** (`shell=False`) : pas de `|`, `&&`, `$VAR`. Pour plus, pointez vers un petit script. La clé garde son nom français : `command` et `wake_command` ne sont pas lus.
- **Donnez un chemin absolu** pour le programme (`/home/vous/.local/bin/my-agent -p`), et dans vos scripts : sous `launchd` et `systemd`, les passes planifiées tournent avec un `PATH` minimal. `visum wakeup test` lancé d'un terminal utilise le `PATH` du terminal et ne le montre donc pas.
- Exemples :
  - une CLI d'agent (`claude -p`, `cursor-agent -p`, etc.) qui lit `AGENTS.md` puis lance `visum wakeup show N --json` ;
  - une simple notification du système (macOS `terminal-notifier`, Linux `notify-send`, script PowerShell de toast).
- **`detach = 1`** lance la commande dans sa propre session sans l'attendre : `delai_s` ne s'applique pas, et la sortie va dans `wake.log`, à côté du journal des écritures. Quand la passe planifiée tourne en service systemd, la commande reçoit son propre scope (`systemd-run --user --scope`), sinon la fin de la passe la tuerait. Si cela échoue, le réveil est noté en échec, jamais lancé.
- **Sans `detach`** (ou `detach = 0`), Visum attend la commande et l'arrête après `delai_s` secondes (30 par défaut) ; son code de sortie et sa sortie sont notés dans `reveil.notify_detail`. Bon pour un relais court, pas pour un agent.
- **Un seul agent à la fois** : tant que la dernière commande lancée tourne, un nouveau réveil reste ouvert, et le lancement suivant l'annonce. Une commande qui ne se termine jamais retient donc tous les réveils : arrêtez-la. Un programme qui passe son travail à un autre processus puis sort n'est pas suivi.
- **Essayez le chemin avant un vrai réveil** : `visum wakeup test --dry-run` montre la liste d'arguments que Visum lancerait ; `visum wakeup test` lance la commande une fois avec la ligne `wakeup test`. Le test lit la configuration comme un vrai réveil, `detach` compris.
- `visum help wake` affiche la page complète : lignes de commande prêtes pour les CLI d'agent usuelles, et les deux premiers appels d'un agent réveillé (`visum welcome --short`, puis `visum wakeup show N --json`).
- Aucun mode ne fait poster de carte de proposition par le code : l'agent demande au titulaire sur son propre canal et consigne la réponse avec `visum proposal decide`. Les comptes rendus d'envoi automatique sont relayés à l'agent (voir *Comptes rendus d'envoi automatique* plus bas).

## 2. Mode `bridge` (pont de contrôle : adaptateur JSON entrée/sortie standard)

La même page est dans le binaire : `visum help bridge` affiche le bloc et le contrat ci-dessous, sans réseau ni sources.

```ini
[notification]
mode = bridge

[bridge]
cmd = /chemin/vers/mon-pont
channel = 11
owner_channel = 10
owner_author = titulaire@example.com
timeout_s = 60

[approval]
verify = bridge
```

- `cmd` : l'exécutable et ses arguments, lancés directement (guillemets et antislashs lus à la façon POSIX, `~` initial développé, **aucun shell**). Obligatoire dès que `[notification] mode` ou `[approval] verify` vaut `bridge`.
- `owner_channel` : le fil du titulaire, un nombre entier : les comptes rendus d'envoi automatique y sont postés, et une parole citée dans un autre fil est acceptée avec un avertissement, si le pont confirme son fil et son auteur. Obligatoire avec le pont.
- `owner_author` : qui est le titulaire, tel que le pont l'écrit dans `author` (casse et accents ignorés) ; une parole de quelqu'un d'autre est refusée (`wrong_author`). Obligatoire avec `[approval] verify = bridge`.
- `timeout_s` : secondes d'attente du pont (`60` par défaut, au moins `1`).
- `channel` : le fil où vont les réveils, envoyé comme `channel` dans la requête `wake` ; sans lui la requête n'a pas de `channel` et le pont choisit. Il n'est pas vérifié : un pont peut nommer ses fils. Les comptes rendus et les approbations utilisent `owner_channel`.
- Quand un appel a besoin du pont et que des clés manquent, une seule erreur `config_invalid` les liste toutes.
- Une section ou une clé que Visum ne lit pas est ignorée mais signalée par un avertissement (stderr ; dans `warnings` de l'enveloppe JSON de `welcome` et `state`), avec la clé probablement voulue.

Le pont est lancé une fois par action, avec **un objet JSON sur l'entrée standard** et **un objet JSON sur la sortie standard** (`internal/connectors/bridge/`). La réponse n'est un succès qu'avec `"ok": true` ; les champs non nommés ci-dessous sont ignorés :

  1. `{"action": "wake", "channel": "...", "text": "..."}` → `{"ok": true}`. `channel` est `[bridge] channel` en texte, envoyé seulement s'il est posé. `text` est une ligne de 1 à 200 caractères (sinon refusée avant tout appel) ; une chaîne `detail` facultative dans la réponse est consignée avec le réveil.
  2. `{"action": "post", "channel": "...", "text": "...", "summary": "...", "reply_to": ...}` → `{"ok": true, "message_id": ...}`. `channel` est `owner_channel` en texte ; `summary` (200 caractères au plus) et `reply_to` ne sont envoyés que s'ils sont posés (aucune commande ne pose `reply_to` aujourd'hui) ; `message_id` peut être n'importe quelle valeur JSON, gardée comme référence du message.
  3. `{"action": "ask", "channel": "...", "text": "...", "options": [...], "recommended": 1, "summary": "...", "to": "..."}` → `{"ok": true, "message_id": ...}`. Le client la gère ; aucune commande de cette version ne l'envoie encore.
  4. `{"action": "read", "channel": "...", "message_id": ...}` → `{"ok": true, "message": {"channel": "...", "author": "...", "text": "...", "created_at": "..."}}`, ou `"message": null` s'il n'existe pas. Lus : `author` (une chaîne, ou un objet avec `handle`), `text` (ou `content`, ou `body`), `created_at` ; `channel` (ou `thread_id`) doit être le fil demandé s'il est présent, et il est obligatoire quand la parole vient d'un autre fil que `owner_channel` : sans lui, la parole est refusée comme introuvable.
- Un échec est un code de sortie non nul (la raison est ce que le pont a écrit sur stderr, sinon sur stdout), ou `{"ok": false, "error": "..."}` ; aussi : aucune sortie, une sortie qui n'est pas un objet JSON, un exécutable introuvable, ou aucune réponse dans `timeout_s`. Il est rapporté sous le code `bridge_failed` (sortie `4`) là où une commande a besoin du pont. Un échec de `read` dont le texte contient `denied` ou `refus` est rapporté comme une parole invérifiable.
- Avec `[approval] verify = bridge`, une parole peut citer `--approval "fil N msg M"`, `--approval "thread N msg M"` ou `--approval "channel N msg M"`, vérifiée par l'action `read` contre `[bridge] owner_author`. Par défaut (`verify = none`) la parole est déclarée et rien n'est lu.
- Une base d'essai (`visum demo`) n'utilise jamais ces réglages.

## 3. Mode `notes` (comptes Microsoft 365 seulement)

```ini
[notification]
mode = notes

[collecte]
chats_notes = 48:notes
```

- Réveils et comptes rendus d'envoi automatique arrivent dans le **chat Teams avec soi-même** (« chat de notes », `48:notes`), marqués « 🤖 Assistant ». `48:notes` est l'identifiant Microsoft Teams de ce chat : il n'existe que pour un compte Microsoft 365.
- Le titulaire **répond dans ce chat**. Sa réponse :
  - réveille l'agent (motif `owner`) ;
  - **peut être citée comme parole** : `--approval "notes <id>"`. Par défaut (`[approval] verify = none`), l'accord est déclaré et enregistré tel quel ; avec `[approval] verify = notes` ou `bridge`, il est vérifié en base (message du titulaire, sans la marque, postérieur à la carte pour décider une proposition).
- Aucun serveur externe ni pont n'est nécessaire.
- Sans compte Microsoft 365, il n'y a pas de chat de notes où poster : utilisez `command`, `bridge` ou `none`.

## 4. Mode `none` (aucun canal de réveil)

```ini
[notification]
mode = none
```

- Rien ne réveille l'agent. Les réveils restent en base et sont listés par `visum welcome` et `visum to-handle` ; `welcome` signale que rien ne réveille l'agent.
- L'agent est lancé à la demande (voir plus bas) et lit les réveils à ce moment-là.
- Les comptes rendus d'envoi automatique sont relayés à l'agent (voir plus bas), jamais postés dans un chat.

## Plusieurs agents : un chemin de réveil par clé client

Une installation peut faire tourner plusieurs agents, chacun avec sa clé client (`visum client-key create --label NOM --role R`). Par défaut ils partagent tous un seul chemin de réveil, le chemin **principal**. Abonner une clé lui donne le sien :

```sh
visum client-key subscribe 3 --space lab           # aussi --account C, --topic S ; chacun répétable
visum client-key subscribe 3 --reason owner        # réveillée dès que le titulaire écrit
visum client-key wake 3 --command "lab-agent -p" --detach
visum client-key unsubscribe 3 --space lab         # ou --all
```

- **Ce que reçoit une clé** : les messages des comptes, espaces et sujets auxquels elle est abonnée, quel que soit le motif, et tous les réveils des motifs auxquels elle est abonnée. Un message auquel deux clés sont abonnées réveille les deux. Ce à quoi aucune clé n'est abonnée reste sur le chemin principal : rien ne se perd. Les réveils `owner` ne suivent que le motif `owner`. Sans aucun abonnement, tout marche comme avec un seul agent.
- **Périmètre** : une clé n'est jamais réveillée pour un message hors de son périmètre (`client-key scope`), relu à chaque passe ; un abonnement hors périmètre ne réveille rien, et `subscribe` le dit. **Qui compte une conversation à un point** : chaque clé abonnée à `checkpoint` prend les conversations de son périmètre ou, sans périmètre, celles que nomment ses abonnements de compte, d'espace et de sujet. Une clé sans périmètre, et la voie principale, comptent ce qu'elles prennent et ce qu'aucune autre clé ne prend. `to-handle --checkpoint` liste tout et dit quel agent prend quoi (`taken_by`). Une clé avec un périmètre abonnée à `--reason checkpoint` reçoit son propre point, aux heures de ses comptes et compté dans son seul périmètre, et aucun quand rien n'y attend ; un réveil `health` ne va qu'à une clé sans périmètre. Si l'agent d'une clé ne tourne plus, retirer son abonnement ou révoquer la clé, et tout revient. Les envois qui attendent au point partagé réveillent toujours la voie principale.
- **Chaque chemin a les siens** : réveil ouvert, rythme et rappels. Une conversation retenue pour une clé en réveille quand même une autre.
- **Commande de réveil d'une clé** : le programme que Visum lance pour ses réveils, quoi que dise `[notification] mode` ; la ligne, `--detach` et `delai_s` marchent comme dans le mode `command`. Chaque clé a son propre « un seul agent à la fois », et son journal à côté de `wake.log` (`wake-key-3.log`). `--clear` la retire. Comme c'est un programme que Visum lance, **seul le terminal du titulaire l'écrit** : un appel par la socket ou avec une clé client, quelle qu'elle soit, est refusé (`console_only`). `client-key list` la montre.
- **Une clé sans commande de réveil** est réveillée par le canal principal, son libellé devant la ligne : `[lab-agent] réveil 12 : urgent`. Les comptes rendus des envois automatiques d'une clé abonnée portent le même libellé : le titulaire sait quel agent écrit dans son fil.
- **Lectures** : avec sa clé, un agent abonné ne voit que ses réveils dans `wakeup list|show|close`, `welcome`, `state`, `to-handle` et `brief --today` ; un agent sans abonnement voit ceux du chemin principal. Il faut la clé pour cela en mode open aussi (`--client-key` ou `VISUM_CLIENT_KEY`), et une clé fausse est refusée. Sur le terminal du titulaire, sans clé, `wakeup list` et `wakeup show` les donnent tous, `client_key` disant à qui est chacun.
- **Quand une clé s'arrête** : la révoquer, ou retirer son dernier abonnement, rend ses réveils ouverts au chemin principal, qui annonce ceux que personne n'avait lus. La révoquer, ou retirer son abonnement `checkpoint`, rend aussi au point partagé ce qu'elle n'avait pas rapporté.
- **Chaque clé abonnée à `checkpoint` a ses propres points** : elle ne liste et ne marque que ses propres envois, tout le reste restant au point partagé, aucun agent ne cache donc rien à un autre ([REFERENCE.fr.md](REFERENCE.fr.md)). Les clés ne sont distinguées qu'en mode protégé. Gardez toujours une clé sans abonnement à `checkpoint` (ou un appel sans clé, en mode ouvert) pour lire le point commun. Une clé limitée sans cet abonnement voit ses groupes à lire vieillir avec les points de l'agent principal : abonnez-la quand son agent les lit.
- **Qui acquitte et qui clôt** : seule la clé à qui est un réveil l'acquitte, par son premier `wakeup show` ; le terminal du titulaire qui le regarde ne l'acquitte pas. Une clé clôt ses propres réveils et aucun autre, avec ou sans périmètre (rôle `drafter` ou au-dessus). Le terminal du titulaire peut les clore tous.
- **Un point qui rejoint un réveil encore ouvert** est nommé dans son détail, avec ses nombres du moment. Clore ce réveil ne clôt pas le point : la réponse le dit et donne la commande. `checkpoint close` prend le dernier point déjà dû : une heure nommée avant qu'elle soit passée dans la journée (`--checkpoint 17h` le matin), ou aucune heure pendant la nuit, clôt celui de la veille.

Deux limites :

- Réduire le périmètre d'une clé ne reprend pas les messages déjà dans ses réveils ouverts ; ce que la clé lit est coupé au nouveau périmètre aussitôt.
- Un message est traité une fois pour tous : quand une clé le clôt (`wakeup close --messages`, `message qualify`) pendant que le rythme d'une autre le retient encore, l'autre n'est plus réveillée pour lui.

## Quand un point réveille

- **Le premier point de la journée** réveille pour tout ce qui attend.
- **Les suivants ne réveillent que s'il y a du nouveau** depuis le précédent : un message arrivé, un envoi automatique à rendre compte, ou une relance devenue due. Le détail dit les deux : `point de 13h : nouveau non_urgents=1 (en attente en tout : non_urgents=3)`. Les dossiers dus et les mandats proposés sont comptés, mais ne réveillent pas seuls après le premier.
- **Ses nombres peuvent différer de la liste de `to-handle --checkpoint`**, qui montre toute conversation en attente : le réveil compte des messages, pas des conversations, et laisse de côté ceux qu'un autre réveil a déjà annoncés, ceux qu'un autre agent prend et ceux d'un compte qui ne sonne pas à cette heure. `to-handle --checkpoint current` lit toute la liste à tout moment.
- **Une conversation à lire ne vieillit** qu'avec un point que l'agent a vu : son réveil lu ou clos, ou un `checkpoint close` lancé depuis. Un point passé sans être vu ne compte pas.

## Comptes rendus d'envoi automatique

Un envoi automatique (un mandat permet à Visum d'envoyer sans pre-flight du titulaire) produit un compte rendu. Sa destination dépend du mode :

- `bridge` : le fil du titulaire du pont (`owner_channel`) ;
- `notes` : le chat de notes ;
- `command` et `none` : aucun chat n'est tenté. La réponse de l'envoi est du JSON avec `report.relay: true` et `report.text`, le texte composé par le code et déjà marqué, à transmettre au titulaire ; aucun avertissement. L'envoi reste dans `visum report deliveries` jusqu'à ce qu'un checkpoint le clôture.

L'agent transmet `report.text` au titulaire **tel quel**, sans le reformuler : c'est le compte rendu du code. Voir [ASSISTANT.fr.md](ASSISTANT.fr.md#comptes-rendus-denvoi-automatique).

## Agent dans l'éditeur, sans réveil

- Le titulaire ouvre son agent (Cursor, Copilot…) et dit **« fais le point »**.
- L'agent lance `visum welcome --short`, puis `visum to-handle`, puis lit chaque élément à la source (`wakeup show`, `message show`) avant de proposer quoi que ce soit.
- Un client MCP ([INSTALLER.md](INSTALLER.md), « Brancher un client MCP ») est une autre surface à la demande : `visum mcp` sert les lectures et écritures gardées en stdio, mais ne pousse jamais. Réveils et hooks restent liés à la CLI et au planificateur décrits plus haut ; une session MCP commence simplement par appeler `welcome` / `to_handle`.

## Les garde-fous (notifications du chat de notes)

La seule écriture que le code fait seul, sans agent, est la notification dans le chat de notes. Elle reste sûre :

- **un seul canal** : le chat de notes du titulaire, lu par lui seul ; aucun autre canal n'est atteignable ;
- **toujours marquée** « 🤖 Assistant » : c'est aussi la garde anti-boucle (la collecte relit ce message comme de l'assistant : ni parole, ni réveil) ;
- **même chemin que tout envoi** : pre-flight créé et confirmé par le code, ligne `send`, `ecritures.log` ;
- **plafond horaire** : `plafond_heure` (20 par défaut) ; au-delà, la notification est retenue, le réveil reste en base, et la notification suivante dit combien ont été retenues ;
- **interrupteur** : `visum auto suspend` arrête tout (`visum auto state`, `auto resume`).

Couper aussi les réveils `incoming_message` : `visum wakeup incoming disable --approval "notes <id>"` (parole du titulaire).
