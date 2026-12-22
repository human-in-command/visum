> 🇬🇧 [English version](../guides/TRIGGERS.md)

# Déclenchement : comment l'agent est réveillé

La collecte est du code planifié (LaunchAgents sur Mac, tâches planifiées sous Windows). Elle lit Microsoft 365,
range tout en base, et ne réveille l'agent que pour quelques motifs :

- `owner` : un message du titulaire dans son chat de notes ;
- `incoming_message` : un nouveau message d'autrui (phase d'adoption) ;
- `urgent` : une règle de suivi `urgent` posée en base (`visum follow …`) ;
- `auto_channel` : un message qu'un mandat permet de traiter seul ;
- `topic_to_scope`, `checkpoint` (8h, 13h, 17h, s'il y a quelque chose), `health` (la collecte va mal).

Le réveil ne porte **qu'un numéro et un motif** (« réveil N : motif »), jamais un résumé. L'agent lit tout à la source :
`visum wakeup show N --json`.

La collecte tourne jour et nuit ; le créneau ne décide que des réveils. Hors créneau (nuit, week-end), seuls partent les réveils `owner`, `health` pour une collecte morte, et `urgent` si l'espace de l'urgent est ouvert.

Trois façons de réveiller l'agent, réglées dans `assistant.ini`, section `[notification]`. Sans valeur, `mode` vaut `notes` si un compte Microsoft 365 est configuré et `none` sinon : avec `none`, rien ne réveille l'agent, les réveils restent ouverts et `welcome` le signale.

## Mode `notes` (recommandé pour commencer)

```ini
[notification]
mode = notes

[collecte]
chats_notes = 48:notes
```

- Réveils, cartes de proposition et comptes rendus d'envoi automatique arrivent dans le **chat Teams avec soi-même**,
  marqués « 🤖 Assistant ».
- Le titulaire **répond dans ce chat**. Sa réponse :
  - réveille l'agent (motif `owner`) ;
  - **peut être citée comme parole** : `--approval "notes <id>"`. Par défaut (`[approval] verify = none`), l'accord est
    déclaré et enregistré tel quel ; avec `[approval] verify = notes` ou `bridge`, il est vérifié en base (message du
    titulaire, sans la marque, postérieur à la carte pour décider une proposition).
- En mode vérifié sans pont, une parole d'un autre canal est refusée (`parole_hors_mode`).
- Limite : l'agent n'est pas lancé par ce mode. Il faut qu'une session de l'agent lise le chat, ou combiner avec le mode
  `command` ci-dessous, ou le titulaire le sollicite (« fais le point », voir plus bas).

## Mode `command`

```ini
[notification]
mode = command
commande_reveil = cursor-agent -p
delai_s = 30

[collecte]
chats_notes = 48:notes
```

- À chaque réveil, le code lance `commande_reveil`, avec la ligne de réveil (« réveil N : motif », 200 caractères au plus)
  en **dernier argument**.
- La commande est découpée comme un shell mais lancée **sans shell** : pas de `|`, `&&`, `$VAR`. Pour plus, pointer vers un
  petit script.
- Exemples :
  - un agent en ligne de commande : `cursor-agent -p`, la CLI de GitHub Copilot, ou un autre agent qui accepte un prompt ;
    le prompt reçu est la ligne de réveil, l'agent lit `AGENTS.md` puis `visum wakeup show N` ;
  - une simple notification du système (Mac : `terminal-notifier -message` ; Windows : un script PowerShell de toast),
    et le titulaire ouvre son agent.
- `delai_s` : durée maximum de la commande ; sa sortie est notée en base (`reveil.notify_detail`).
- Cartes de proposition et comptes rendus partent comme en mode `notes` : `chats_notes` est exigé.

## Mode `bridge` (pont de contrôle : adaptateur JSON entrée/sortie standard)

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
- `owner_channel` : le fil du titulaire, un nombre entier : les comptes rendus d'envoi automatique y sont postés, et une parole citée dans un autre fil est acceptée avec un avertissement (seul son auteur est vérifié). Obligatoire avec le pont.
- `owner_author` : qui est le titulaire, tel que le pont l'écrit dans `author` (casse et accents ignorés) ; une parole de quelqu'un d'autre est refusée (`wrong_author`). Obligatoire avec `[approval] verify = bridge`.
- `timeout_s` : secondes d'attente du pont (`60` par défaut, au moins `1`).
- `channel` : le fil où vont les réveils, envoyé comme `channel` dans la requête `wake` ; sans lui la requête n'a pas de `channel` et le pont choisit. Il n'est pas vérifié : un pont peut nommer ses fils. Les comptes rendus et les approbations utilisent `owner_channel`.
- Quand un appel a besoin du pont et que des clés manquent, une seule erreur `config_invalid` les liste toutes.
- Une section ou une clé que Visum ne lit pas est ignorée mais signalée par un avertissement (stderr ; dans `warnings` de l'enveloppe JSON de `welcome` et `state`), avec la clé probablement voulue. La commande de réveil du mode `command` est `[notification] commande_reveil` (`command` et `wake_command` ne sont pas lus).

Le pont est lancé une fois par action, avec **un objet JSON sur l'entrée standard** et **un objet JSON sur la sortie standard** (`internal/connectors/bridge/`) ; la réponse n'est un succès qu'avec `"ok": true`, et les champs non nommés ci-dessous sont ignorés :

  1. `{"action": "wake", "channel": "...", "text": "..."}` → `{"ok": true}`. `channel` est `[bridge] channel` en texte, envoyé seulement s'il est posé. `text` est une ligne de 1 à 200 caractères (sinon refusée avant tout appel) ; une chaîne `detail` facultative dans la réponse est consignée avec le réveil.
  2. `{"action": "post", "channel": "...", "text": "...", "summary": "...", "reply_to": ...}` → `{"ok": true, "message_id": ...}`. `channel` est `owner_channel` en texte ; `summary` (200 caractères au plus) et `reply_to` ne sont envoyés que s'ils sont posés (aucune commande ne pose `reply_to` aujourd'hui) ; `message_id` peut être n'importe quelle valeur JSON, gardée comme référence du message.
  3. `{"action": "ask", "channel": "...", "text": "...", "options": [...], "recommended": 1, "summary": "...", "to": "..."}` → `{"ok": true, "message_id": ...}`. Le client la gère ; aucune commande de cette version ne l'envoie encore.
  4. `{"action": "read", "channel": "...", "message_id": ...}` → `{"ok": true, "message": {"channel": "...", "author": "...", "text": "...", "created_at": "..."}}`, ou `"message": null` s'il n'existe pas. Lus : `author` (une chaîne, ou un objet avec `handle`), `text` (ou `content`, ou `body`), `created_at` ; `channel` (ou `thread_id`), s'il est présent, doit être le fil demandé.
- Un échec est un code de sortie non nul (la raison est ce que le pont a écrit sur stderr, sinon sur stdout), ou `{"ok": false, "error": "..."}` ; aussi : aucune sortie, une sortie qui n'est pas un objet JSON, un exécutable introuvable, ou aucune réponse dans `timeout_s`. Il est rapporté sous le code `bridge_failed` (sortie `4`) là où une commande a besoin du pont. Un échec de `read` dont le texte contient `denied` ou `refus` est rapporté comme une parole invérifiable.
- Avec `[approval] verify = bridge`, une parole peut citer `--approval "fil N msg M"`, `--approval "thread N msg M"` ou `--approval "channel N msg M"`, vérifiée par l'action `read` contre `[bridge] owner_author`. Par défaut (`verify = none`) la parole est déclarée et rien n'est lu.
- Une base d'essai (`visum demo`) n'utilise jamais ces réglages.

## Agent dans l'éditeur, sans réveil

- Aucun réveil automatique de l'agent : la collecte tourne quand même, tout attend en base.
- Le titulaire ouvre son agent (Cursor, Copilot…) et dit **« fais le point »**.
- L'agent lance `visum welcome --short`, puis `visum to-handle`, puis lit chaque élément à la source
  (`wakeup show`, `message show`) avant de proposer quoi que ce soit.
- Compatible avec le mode `notes` : les cartes de proposition restent dans le chat de notes, le titulaire y répond.
- Un client MCP ([INSTALLER.md](INSTALLER.md), « Brancher un client MCP ») est une autre surface à la demande : `visum mcp` sert les lectures et écritures gardées en stdio, mais ne pousse jamais. Réveils et hooks restent liés à la CLI et au planificateur décrits plus haut ; une session MCP commence simplement par appeler `welcome` / `to_handle`.

## Les garde-fous (tous modes sans pont de contrôle)

La seule écriture que le code fait seul, sans agent, est la notification dans le chat de notes. Elle reste sûre :

- **un seul canal** : le chat de notes du titulaire, lu par lui seul ; aucun autre canal n'est atteignable ;
- **toujours marquée** « 🤖 Assistant » : c'est aussi la garde anti-boucle (la collecte relit ce message comme de
  l'assistant : ni parole, ni réveil) ;
- **même chemin que tout envoi** : pre-flight créé et confirmé par le code, ligne `send`, `ecritures.log` ;
- **plafond horaire** : `plafond_heure` (20 par défaut) ; au-delà, la notification est retenue, le réveil reste en base, et
  la notification suivante dit combien ont été retenues ;
- **interrupteur** : `visum auto suspend` arrête tout (`visum auto state`, `auto resume`).

Couper aussi les réveils `incoming_message` : `visum wakeup incoming disable --approval "notes <id>"` (parole du titulaire).
