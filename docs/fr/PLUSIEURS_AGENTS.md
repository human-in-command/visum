> 🇬🇧 [English version](../guides/SEVERAL_AGENTS.md)

# Plusieurs agents sur une même installation

Ce guide est pour toi, l'agent qui fait l'installation. Le titulaire veut plus d'un agent : ici un agent **pro**, un agent **perso** et un **lecteur**, chacun avec sa clé, chacun ne voyant que ce dont il a besoin. Suis-le de haut en bas. La dernière section défait tout.

Chaque commande ci-dessous se joue d'abord sur la base d'essai. Fais-le une fois avant de toucher à l'installation réelle.

## Ce qui sépare les agents

| Pièce | Ce qu'elle fait |
|---|---|
| **Clé client** | nomme un agent. Son **rôle** dit ce qu'il peut faire : `reader` lit, `drafter` écrit aussi la mémoire locale et propose, `sender` envoie aussi, `owner` gouverne aussi. |
| **Portée** | les espaces ou les comptes qu'une clé voit. Sans portée, elle voit tout. |
| **Mode protégé** | chaque appel doit présenter une clé. **En mode ouvert, les rôles et les portées ne sont pas appliqués.** |
| **Abonnement aux réveils** | donne à une clé ses propres réveils. |
| **Mandat** | ce qu'une clé peut envoyer sans demander à chaque fois. |

Dis-le au titulaire avant de commencer : quand les agents tournent sous le même compte système que Visum, cela arrête les erreurs, pas un agent hostile, qui pourrait lire le fichier de la base. Pour une vraie séparation, fais d'abord tourner Visum sous son propre utilisateur ([INSTALLER.md](INSTALLER.md), mode utilisateur séparé).

## 0. Répéter sur la base d'essai

```bash
visum demo --two-spaces
export ASSISTANT_DB="$PWD/visum-demo/demo.db"
```

Elle contient deux espaces, `larkspur` (pro, compte `work`) et `home` (compte `home`), avec dans chacun un chat, un mail et un réveil ouvert. Rien n'en part : un envoi y est enregistré comme simulé, et la section 6 y fait arriver de nouveaux messages. Avec `ASSISTANT_DB` posée, les commandes de ce guide sont celles que tu taperas sur l'installation réelle. **Retire-la avant de passer au réel.** Les numéros de message, de conversation, de proposition et de clé ci-dessous sont ceux de la base d'essai : en réel, lis-les dans tes propres réponses.

Sur l'installation réelle, liste d'abord les espaces et les comptes : `visum space list`. Sauvegarde : `visum backup`.

### Puis répéter sur une copie des vraies données

```bash
visum backup --without-secrets
```

La réponse donne le chemin de la copie et les premières commandes : ajoute `--db <copie>` à chacune. En mode protégé, une clé de rôle `owner` ou `admin` peut faire la copie, comme pour `backup` ; la copie reste protégée et ne contient aucune clé utilisable : crée d'abord dessus une nouvelle clé `owner`, sur le terminal du titulaire, sans `VISUM_CLIENT_KEY`.

**Elle contient toujours les vrais messages**, personnes, mémoire, règles et adresses de comptes. Garde-la aussi privée que la base et supprime le dossier `essais/` après l'essai. Ce n'est pas une sauvegarde.

Laissé de côté : les jetons et réglages de connexion stockés, les clés elles-mêmes (leurs lignes restent, révoquées, avec libellé et portée), les commandes de réveil et les abonnements, les curseurs de collecte des connecteurs, les chemins enregistrés des pièces jointes, les réservations, les textes d'erreur des passes passées et ce que disait chaque réveil passé (son motif et ses messages restent). La copie est marquée base d'essai : les comptes, espaces, horaires, pont, routage et notifications du fichier de configuration ne sont pas lus.

| On peut répéter | On ne peut pas |
|---|---|
| clés, rôles, portées, mode protégé | un envoi sur une vraie conversation : le pre-flight s'ouvre et se confirme, puis `send` est refusé (`unsupported_channel`) |
| lire : `brief`, `to-handle`, `message show`, `exchanges` | écrire un mail ou connecter un compte : le connecteur est refusé |
| `propose`, `proposal decide`, les pre-flights | collecter : aucun nouveau vrai message n'arrive |
| règles, mandats, abonnements | ce qui dépend des comptes, espaces ou horaires écrits dans le fichier de configuration |

Une commande de réveil que tu poses toi-même sur la copie s'exécute bien.

## 1. S'accorder sur le plan

**→ demander au titulaire** de confirmer un tableau comme celui-ci, une ligne par agent.

| Agent | Rôle | Portée | Réveillé pour |
|---|---|---|---|
| agent pro | `sender` | espace `larkspur` | son espace, ses points, et ce que le titulaire écrit dans le chat de notes |
| agent perso | `sender` | espace `home` | son espace |
| lecteur | `reader` | tout | ses points |

Donne le plus petit rôle qui suffit. Un lecteur sans portée lit tout : donne-lui une portée s'il ne doit pas.

## 2. Créer les clés

Ce sont des commandes du **terminal du titulaire** : lance-les là où Visum est installé, sans `VISUM_CLIENT_KEY` (avec elle, l'appel compte comme celui de cet agent).

```bash
visum client-key create --label owner --role owner
visum client-key create --label work-agent --role sender --space larkspur
visum client-key create --label home-agent --role sender --space home
visum client-key create --label reader --role reader
visum client-key create --label timers --role sender
visum client-key create --label backup --role owner
```

Chaque réponse montre sa clé (`key: vk_…`) **une seule fois**. Range-la aussitôt là où elle sert, dans un fichier que seul son utilisateur lit ; jamais dans un chat, un ticket ni un journal. Une clé perdue se révoque et se remplace.

- `owner` : pour les décisions du titulaire lui-même, et pour le retour en arrière. Aucun agent ne la reçoit.
- `timers` et `backup` : pour les tâches planifiées, qui ont elles aussi besoin d'une clé une fois le mode protégé actif. Elles n'ont pas de portée.

Pour la suite du guide, garde les clés dans des variables du shell (copie chaque valeur depuis sa réponse) :

```bash
OWNER_KEY=vk_… WORK_KEY=vk_… HOME_KEY=vk_… READER_KEY=vk_… TIMERS_KEY=vk_… BACKUP_KEY=vk_…
```

`visum client-key list` donne les identifiants utilisés ci-dessous (sur la démo : owner 1, work-agent 2, home-agent 3, reader 4).

## 3. Donner d'abord leur clé aux minuteurs

Fais-le **avant** le mode protégé : une tâche planifiée sans clé est refusée (`client_key_required`), et la collecte s'arrête.

| Tâche | Commande | Clé |
|---|---|---|
| collecte (deux minuteurs) | `visum collect` | `timers` |
| santé | `visum health --notify` | `timers` |
| sauvegarde | `visum backup` | `backup` |

Sous Linux (unités systemd utilisateur), mets chaque clé dans un fichier en mode `600`, par exemple `~/.config/assistant/timers.env` contenant `VISUM_CLIENT_KEY=vk_…`, et fais pointer l'unité dessus :

```ini
# ~/.config/systemd/user/assistant-collecte.service.d/key.conf
[Service]
EnvironmentFile=%h/.config/assistant/timers.env
```

Fais de même pour `assistant-teams.service` et `assistant-sante.service`, et pour `assistant-sauvegarde.service` avec `backup.env` ; puis `systemctl --user daemon-reload`. Sous macOS, ajoute `VISUM_CLIENT_KEY` aux `EnvironmentVariables` du fichier de chaque tâche. Sous Windows, fais lancer par chaque tâche un script qui pose la variable pour cette seule exécution. La base d'essai n'a aucun minuteur à régler.

## 4. Activer le mode protégé

```bash
visum setting set access_mode protected
```

À partir de là, un appel sans clé est refusé. Vérifie tout de suite les tâches (en réel, attends une passe, puis `visum health --client-key "$TIMERS_KEY"`) :

```bash
visum collect --quiet --client-key "$TIMERS_KEY"
visum health --client-key "$TIMERS_KEY"
visum backup --client-key "$BACKUP_KEY"
```

Donne ensuite à chaque agent sa clé, en `VISUM_CLIENT_KEY` dans son environnement (pour un client MCP, dans le `env` du serveur, voir [INSTALLER.md](INSTALLER.md)). Sur la base d'essai, passe plutôt `--client-key` à chaque appel.

## 5. Vérifier ce que voit chaque agent

```bash
visum welcome --short --client-key "$HOME_KEY"
visum to-handle --client-key "$HOME_KEY"
visum wakeup list --client-key "$HOME_KEY"
visum wakeup show 2 --client-key "$HOME_KEY"
```

L'agent perso voit Nina et le bail de l'appartement, et rien de Larkspur. Les mêmes commandes avec `$WORK_KEY` ne montrent que Larkspur, et `$READER_KEY` montre les deux. Ce qui est hors de portée répond comme quelque chose qui n'existe pas :

```bash
visum message show 42 --client-key "$HOME_KEY"      # message_not_found
visum message show 9999 --client-key "$HOME_KEY"    # message_not_found, la même réponse
```

Toute écriture est refusée au lecteur, sauf la clôture de ses propres réveils (section 6) :

```bash
visum propose 201 --text "Yes." --judgment no --reason "a try" --client-key "$READER_KEY"   # role_refused
```

`health`, `mandate list` et les autres commandes qui ne savent pas se limiter à une portée répondent `outside_reach` à une clé limitée.

Plutôt que d'essayer les commandes une à une, demandez ce qu'une clé peut lancer. La réponse groupe les commandes refusées par cause et dit ce qui débloquerait chaque groupe ; `--full` détaille chaque commande. Une clé demande pour elle-même ; pour une autre clé, c'est le terminal du titulaire, sans clé :

```bash
visum client-key can --client-key "$HOME_KEY"   # ce que cette clé peut lancer
visum client-key can 3                          # la clé 3, sur le terminal du titulaire
```

## 6. Donner à chaque agent ses réveils

De retour sur le terminal du titulaire :

```bash
visum client-key subscribe 2 --space larkspur --reason owner --reason checkpoint
visum client-key subscribe 3 --space home
visum client-key subscribe 4 --reason checkpoint       # le lecteur, pour qu'il ferme ce qui le réveille
visum client-key wake 3 --command "echo woken" --detach            # ici, la commande de votre agent
visum client-key list
```

`--space`, `--account` et `--topic` réveillent une clé pour ce qui les concerne. `--reason` la réveille pour une cause, quel que soit le compte : `owner` (le titulaire écrit dans la conversation de notes), `auto_channel` (un message couvert par un de ses mandats), `urgent`, `incoming_message`, `topic_to_scope` (un sujet nouveau à cadrer), `checkpoint` (le point programmé) et `health` (la collecte va mal). Répète-le pour en donner plusieurs. Abonne chaque agent qui doit fermer un réveil, le lecteur compris.

- Une clé abonnée ne voit plus **que ses propres** réveils, à partir de là. Ceux déjà ouverts restent sur le chemin principal : sur la base d'essai, les deux réveils de la démo ne se montrent donc plus aux deux agents.
- Une clé limitée, ou un lecteur, ne ferme un réveil qu'une fois abonné, et un point (`checkpoint close`) qu'une fois abonné à `checkpoint`. Chacun ne ferme que les siens. L'agent maison ci-dessus n'a pas de point : s'il doit en clore un, le titulaire ajoute `visum client-key subscribe 3 --reason checkpoint`.
- Une clé abonnée à `checkpoint` reçoit son propre point, limité à sa portée. Les réveils de santé vont au chemin principal, jamais à une clé limitée.
- Sans `wake --command`, une clé abonnée est réveillée par le canal principal, son libellé en tête. Voir [DECLENCHEMENT.md](DECLENCHEMENT.md).

Sur la base d'essai, fais arriver un message (`work` ou `home` ; `--text` en fixe les mots) et suis-le jusqu'à la fermeture :

```bash
visum demo --receive home                                    # message 203, pour l'agent perso
visum wakeup list --client-key "$HOME_KEY"                   # lis-y le numéro du réveil
WAKEUP=4   # ici 4 ; 3 quand aucun point n'était dû
visum wakeup show "$WAKEUP" --client-key "$HOME_KEY"
visum wakeup close "$WAKEUP" --follow-up nothing --client-key "$HOME_KEY"
visum wakeup list --client-key "$WORK_KEY"                   # aucun message de l'agent perso : au plus son propre point
```

`demo` ne demande pas de clé : il n'écrit jamais que dans une base d'essai. `--dir` nomme son dossier quand tu n'es pas là où tu l'as créée.

## 7. Un échange, du message à l'envoi

Ici l'agent perso répond à Nina. Il lit et classe :

```bash
visum brief --message 201 --client-key "$HOME_KEY"
visum exchanges --conversation 8 --client-key "$HOME_KEY"
visum message qualify 201 --topic family --client-key "$HOME_KEY"
```

Il propose, et demande au titulaire :

```bash
visum propose 201 --text "Yes, I will be there on Saturday." \
  --judgment no --reason "a family answer, the owner decides" --client-key "$HOME_KEY"   # proposition 2
```

**→ demander au titulaire.** Quand il dit oui, l'agent enregistre **cette** réponse, avec le lieu et le moment où elle a été donnée :

```bash
visum proposal decide 2 --answer validated_as_is --approval "said in the kitchen, 24/12" --client-key "$HOME_KEY"
visum preflight open --proposal 2 --topic family --commitment yes --client-key "$HOME_KEY"   # PF-1
visum preflight confirm PF-1 --client-key "$HOME_KEY"
visum send --proposal 2 --preflight PF-1 --client-key "$HOME_KEY"                       # simulé sur la démo
```

Un agent ne décide que ses propres propositions. Avec `[approval] verify = notes` ou `bridge`, `--approval` doit citer le message du titulaire (`notes <id>`), vieux d'au plus 24 heures et jamais utilisé. N'écris jamais un accord que le titulaire n'a pas donné.

Un mail se lie de la même façon :

```bash
visum preflight open --action mail --mail-operation reply --message 202 \
  --to omar.said@harbour-lettings.example --topic flat-lease --commitment no --client-key "$HOME_KEY"   # PF-2
visum preflight confirm PF-2 --text "Hello Omar, thank you, I have received it." \
  --subject "Re: Flat lease renewal" --client-key "$HOME_KEY"
visum mail reply --message 202 --preflight PF-2 --text "Hello Omar, thank you, I have received it." \
  --approval "said in the kitchen, 24/12" --client-key "$HOME_KEY"
```

La dernière commande envoie sur un compte réel. Sur la base d'essai elle va aussi jusqu'au bout, et répond `simulated: true`.

## 8. Mandats, règles et notes

Un mandat sert **une seule clé**. Une nouvelle clé `sender` n'en a aucun, et un mandat sans `--key` ne la sert pas. Seul le titulaire en accorde un :

```bash
visum mandate set --title "Home: answer Nina about family" --channel "Nina Morgan" --topic family \
  --send auto --key 3 --approval "said in the kitchen, 24/12" --client-key "$OWNER_KEY"
visum welcome --short --client-key "$HOME_KEY"      # il figure sous active_mandates
visum mode show --channel "Nina Morgan" --topic family --client-key "$HOME_KEY"
```

Plafonne ce qui part tout seul, si le titulaire le souhaite (terminal du titulaire) :

```bash
visum client-key caps 3 --hourly 3 --daily 10
```

Une règle attachée à un espace est lue par les agents de cet espace ; une règle attachée à rien est lue par tous :

```bash
visum rule add "Never give the flat address by message." --space home --moment writing \
  --approval "said in the kitchen, 24/12" --client-key "$OWNER_KEY"
visum rule list --client-key "$HOME_KEY"     # la montre
visum rule list --client-key "$WORK_KEY"     # non ; les deux réponses préviennent que les règles visant hors de la portée sont laissées de côté
visum note list --client-key "$WORK_KEY"     # seulement les notes sur ce que l'agent pro atteint
```

`rule add` revient au titulaire : une clé `sender` ou `drafter` est refusée (`role_refused`). Quand le titulaire donne à un tel agent une consigne durable sur une personne, l'agent l'enregistre sur cette personne, avec ses mots, et donne au titulaire la commande `rule add` si elle doit valoir comme règle :

```bash
visum person fact nina-morgan --attribute instruction --value "Ne jamais répondre à Nina sans me demander." \
  --source stated_by_owner --approval "dit dans la cuisine, 24/12" --client-key "$HOME_KEY"
```

Chaque agent qui atteint cette personne la lit sous `to_know` quand il prépare une réponse. Elle n'est ni dans `welcome` ni dans `brief --today` : un agent qui passe la main la dit.

Les sujets sont communs : chaque agent peut classer sous n'importe lequel, par son nom exact. `topic list` montre à un agent les sujets de ses espaces, ceux que portent ses messages et ceux que personne n'a encore utilisés. Pour réserver un sujet à certains agents, le titulaire le rattache à leurs espaces ; pour les autres, il n'existe alors plus :

```bash
visum topic scope flat-lease --space home --approval "said in the kitchen, 24/12" --client-key "$OWNER_KEY"
visum topic list --client-key "$HOME_KEY"    # flat-lease, avec son espace
visum topic list --client-key "$WORK_KEY"    # flat-lease n'y est pas
```

`--clear` à la place de `--space` le rend de nouveau commun.

## 9. Arrêter un agent, ou tout

Essaie-les sur la base d'essai. En réel, n'en lance une que quand le titulaire en a besoin : la dernière met l'agent perso dehors.

```bash
visum auto suspend --key 3 --client-key "$OWNER_KEY"   # plus d'envois automatiques de l'agent perso
visum auto resume --key 3 --approval "said on the phone, 24/12" --client-key "$OWNER_KEY"
visum auto suspend --client-key "$HOME_KEY"  # tout agent peut arrêter tous les envois automatiques
visum auto resume --approval "said on the phone, 24/12" --client-key "$OWNER_KEY"
visum client-key scope 3 --space home        # change ce qu'une clé atteint (terminal du titulaire)
visum client-key revoke 3                    # cet agent est dehors, à son prochain appel
```

**Pour remplacer un agent, garde sa clé** et donne-la au nouveau. Révoquer une clé supprime ses abonnements et sa commande de réveil, et rend ses réveils ouverts au chemin principal, où une nouvelle clé ne les trouve pas (la réponse les compte : `wakeups_returned`). Révoque une clé qui a fuité ou que personne ne remplace.

## 10. Revenir à un seul agent

**Une seule commande rend tout visible** : la première ci-dessous, `setting set access_mode open`. Elle vaut aussitôt pour un appel sans clé. Un agent qui garde sa clé voit tous les messages, mais pas les réveils du chemin principal tant que `VISUM_CLIENT_KEY` n'est pas retirée. Les autres commandes nettoient ce que les clés laissent.

Pas de clé `owner` sous la main ? `client-key` n'en demande aucune sur le terminal du titulaire : `visum client-key create --label recovery --role owner` en affiche une neuve, à mettre dans `OWNER_KEY` ci-dessous. Révoque-la en dernier, avec la clé `owner` qu'elle remplace.

Dans cet ordre :

```bash
visum setting set access_mode open --approval "owner: back to one agent, 24/12" --client-key "$OWNER_KEY"
visum mandate list                           # révoquer les mandats qui nomment une clé
visum mandate revoke 2 --approval "owner: back to one agent, 24/12"
visum client-key revoke 2
visum client-key revoke 3                    # déjà fait plus haut sur la base d'essai
visum client-key revoke 4
visum client-key revoke 5
visum client-key revoke 6
```

Retire ensuite `VISUM_CLIENT_KEY` de chaque agent, les fichiers `key.conf` des minuteurs et leurs fichiers `.env` (`systemctl --user daemon-reload`), et révoque la clé `owner` (`visum client-key revoke 1`).

Sur la base d'essai, termine par `unset ASSISTANT_DB`. `visum demo --two-spaces --force` la recommence.
