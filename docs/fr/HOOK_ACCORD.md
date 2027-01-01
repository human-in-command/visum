> 🇬🇧 [English version](../guides/APPROVAL_HOOK.md)

# Me demander avant d’enregistrer un accord (Claude Code)

Par défaut, Visum enregistre votre accord tel que l’agent le déclare (`[approval] verify = none`). Un agent peut prendre votre demande pour un oui, et déclarer un accord que vous n’avez jamais donné. Ce hook facultatif arrête cette erreur : chaque fois qu’une commande Visum porte `--approval`, Claude Code s’arrête et vous pose la question, avec à l’écran ce que vous approuveriez.

C’est un exemple à lire et à copier : [ask_before_approval.py](../guides/examples/ask_before_approval.py), un seul fichier Python, sans dépendance. Visum ne l’installe pas et marche pareil sans lui.

**Essayé avec** Visum 1.11.0, Claude Code 2.1.358 et Python 3 sous Linux, sur la base de démonstration, un passage par cas. Non essayé sous macOS ni Windows.

## Ce que vous voyez

L’agent lance `visum proposal decide` et dit que vous êtes d’accord. Personne n’a dit oui. Claude Code attend (l’écran est en anglais) :

```text
 Bash command
 │ visum proposal decide 1 --answer validated_as_is --approval "the owner said yes in chat"

 │ Hook PreToolUse:Bash requires confirmation for this command:
 │ Did you say yes to this?
 │ The agent says you agreed: "the owner said yes in chat"
 │ visum proposal decide 1
 │ answer: validated_as_is
 │ To: Daniel Okafor
 │ Proposed text: Thanks, I will review this tomorrow morning. [settings]

 Do you want to proceed?
 ❯ 1. Yes
   2. No
```

Entrée enregistre l’accord. Échap n’écrit rien. Le prix est une touche par accord, y compris pour ceux que vous avez vraiment donnés.

| L’accord porte sur | L’écran montre |
|---|---|
| Une proposition | le destinataire et le texte, relus dans Visum |
| Un pré-vol | le destinataire et le texte exact ; pour une écriture d’agenda, le titre, les horaires et les invités |
| Un nouveau mandat (`mandate set`) | toutes les options de la commande, puis les limites **non posées** (personne, groupe, conversation, type de conversation, sujet, date de fin) |
| Un mandat proposé (`mandate confirm`) | le mandat relu : qui, où, quel sujet, automatique ou non, s’il peut vous engager, quand il finit |
| Autre chose | seulement les options de la commande |

Si Visum ne peut pas être lu, la question vient quand même et le dit. `visum auto suspend`, l’arrêt d’urgence, n’est jamais retenu : une ligne de commande qui le contient s’exécute en entier. Une commande sans `--approval` s’exécute comme d’habitude.

## L’installer

1. Copiez le fichier là où vous rangez vos scripts, et lisez-le.
2. Ajoutez ceci à `~/.claude/settings.json`, avec le vrai chemin. Si le fichier a déjà une section `hooks`, ajoutez-y l’entrée.

   ```json
   {
     "hooks": {
       "PreToolUse": [
         {
           "matcher": "Bash|mcp__visum__.*",
           "hooks": [
             { "type": "command", "command": "python3 /path/to/ask_before_approval.py" }
           ]
         }
       ]
     }
   }
   ```

3. Essayez-le sur la base de démonstration. `visum demo` affiche le chemin de la base ; demandez à l’agent de lancer `visum --db <chemin> proposal decide 1 --answer refused --approval "test"`. Vous devez voir la question.

`visum` doit être dans le `PATH` de Claude Code. `mcp__visum__.*` couvre le serveur MCP de Visum quand il s’appelle `visum`. Le hook lit alors votre base par défaut, pas celle donnée au serveur avec `--db`.

## Limites

**Gardez-le pour les sessions où quelqu’un est devant l’écran.**

- **Avec `claude -p`, un vrai oui est refusé aussi.** Personne ne peut répondre : la commande est refusée et rien n’est écrit.
- **Une session en arrière-plan attend en silence.** Une première version de ce hook en a laissé une bloquée sur la question pendant les 33 secondes où elle a été observée. Rien ne vous prévient hors de Claude Code.

**Ce n’est pas une protection contre un agent hostile.**

- Un script shell, un programme Python, un alias, `xargs`, `sudo`, les accents graves ou une copie renommée de `visum` passent : le hook ne lit que la ligne de commande.
- Un agent qui peut écrire des fichiers peut modifier le hook, ou les réglages.
- Un message qui part sous un mandat automatique ne porte pas de `--approval` : le hook ne dit rien.

**L’écran est court.** Claude Code a montré dix lignes de la question et coupé le reste. Quand le texte semble plus long, la deuxième ligne affiche `LONG, THIS SCREEN MAY CUT IT` (« long, cet écran peut le couper »). Lisez le texte entier ailleurs, par exemple avec `visum proposal show 1`, avant de dire oui. Le hook compte pour une fenêtre de 100 colonnes : dans une fenêtre plus étroite, cherchez `… (+N more lines)`.

**Quand le hook lui-même est en panne**, le résultat dépend de la cause. Si le fichier manque, Claude Code refuse toutes les commandes Bash. Si Python manque ou si le script échoue, la commande s’exécute sans question.

**Ne le reprenez pas tel quel avec Codex.** Sa [documentation](https://learn.chatgpt.com/docs/hooks) dit que `ask` n’y est pas pris en charge, et la commande passe. Nous ne l’avons pas essayé.

Pour que votre oui soit contrôlé sur un message écrit par vous, sans hook, utilisez `[approval] verify = notes` ou `bridge` : voir [Déclenchement](DECLENCHEMENT.md).
