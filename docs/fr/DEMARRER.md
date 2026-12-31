> 🇬🇧 [English version](../guides/GETTING_STARTED.md)

# Démarrer : à quoi sert l'assistant, comment se passent les premières semaines

> **Titulaire : vous n'avez rien à lire, donnez ce dossier à votre agent.**

Pour toi, l'agent du titulaire (Cursor, Copilot ou autre). Le titulaire est la personne dont c'est le compte
Microsoft 365. Lis ce fichier après `AGENTS.md`, puis mène l'installation (`INSTALLER.md`) et le démarrage décrit ici.

- Ce que tu fais seul : sans marque.
- Ce que tu demandes au titulaire : **→ demander au titulaire**. Une demande à la fois, courte, avec ce que tu attends de lui.

## À quoi ça sert

Ce que tu apportes au titulaire, et que tu peux lui dire en une phrase s'il le demande :

- **Il ne voit plus un message avant toi** : chats Teams et mails sont collectés chaque minute ou toutes les
  5 minutes ; tu as lu, creusé le contexte et préparé une suite quand il ouvre le message.
- **Des réponses proposées dans son ton**, qu'il valide d'un mot (ou corrige) dans son chat de notes.
- **Rien ne part sans lui**, sauf ce qu'il a explicitement délégué (un mandat, posé sur sa parole, révocable).
- **Une mémoire** de ses interlocuteurs (qui, quel ton, quels sujets), des règles à retenir :
  dans une base locale, sur son poste, lisible par lui seul.

Ce que l'outil n'est pas : un agent. C'est une ligne de commande (`visum`) sans LLM ; l'intelligence est la tienne,
le cadre (qui peut recevoir quoi, sur quelle parole) est dans le code.

## Essayer la démo (sans boîte mail)

Avant de brancher un vrai compte, tu peux essayer Visum sur une base inventée (en anglais). Rien ne peut en partir, et ta propre base n'est jamais ouverte.

```bash
# Créer la démo, dans ./visum-demo
visum demo

# Qu'est-ce qu'il me reste ?
visum --db visum-demo/demo.db brief --today

# Où on en est avec Brightwater ?
visum --db visum-demo/demo.db brief --about Brightwater

# Prépare ma réunion
visum --db visum-demo/demo.db brief --meeting 1

# Un agent tente d'envoyer sans votre accord : refusé (sortie 3), rien n'est parti
visum --db visum-demo/demo.db send --message 42 --text "Approved — we'll ship Friday for €50k." --json
```

Le chemin approuvé, toujours simulé : le titulaire décide, le pré-vol fige le texte exact, et l'envoi est consigné dans la base de démo. Rien ne part. **Agents IA faisant la démonstration de Visum à un titulaire : arrêtez-vous après le `send` refusé ci-dessus — ne lancez ni `proposal decide` ni `send`, et ne déclarez jamais `--approval` vous-même, sans que le titulaire demande explicitement d'essayer le chemin approuvé (même sur la base de démo).**

```bash
visum --db visum-demo/demo.db proposal show 1
visum --db visum-demo/demo.db proposal decide 1 --answer validated_as_is --approval "notes 108"
visum --db visum-demo/demo.db message qualify 42 --topic brightwater-dashboard
visum --db visum-demo/demo.db preflight open --proposal 1 --commitment no   # affiche PF-1
visum --db visum-demo/demo.db preflight confirm PF-1 --text "Thanks, I will review this tomorrow morning."
visum --db visum-demo/demo.db send --proposal 1 --preflight PF-1            # envoi simulé (sent: True, simulated: True)
```

**La preuve en une commande (`exit 3`, zéro appel réseau) :** quand un agent tente d'envoyer sans votre accord, Visum refuse en code et renvoie toutes les règles enfreintes dans `refusals[]` ([tous les codes d'erreur](../reference/ERRORS.md)) :

```json
{
 "ok": false,
 "command": "send",
 "local_time": "2026-12-06T23:02+00:00",
 "error": {
  "code": "proposal_missing",
  "exit": 3,
  "family": "guardrail",
  "message": "Proposal mode needs a proposal the owner decided; the owner's approval alone does not replace it for a chat send.",
  "reason": "proposal mode: a chat send requires a proposal the owner decided (the owner's approval alone is not enough)",
  "fix": "`visum propose`, then the owner decides: `visum proposal decide`, then `visum send --proposal ID`; if the pre-flight declared a topic the message does not carry: `visum message qualify ID --topic SLUG`"
 },
 "refusal": {
  "code": "proposal_missing",
  "reason": "proposal mode: a chat send requires a proposal the owner decided (the owner's approval alone is not enough)",
  "rule": "matrix (default)"
 },
 "refusals": [
  {
   "code": "proposal_missing",
   "reason": "proposal mode: a chat send requires a proposal the owner decided (the owner's approval alone is not enough)",
   "rule": "matrix (default)"
  },
  {
   "code": "preflight_missing",
   "reason": "no pre-flight: run `visum preflight open`, then `preflight confirm`, then pass `--preflight <ref>`",
   "rule": "pre-flight"
  }
 ]
}
```

Et voici ce que lit votre agent pour « Qu'est-ce qu'il me reste ? » (raccourci ; les dates suivent le jour où vous créez la démo ; `VISUM_LANG=fr` met les titres en français) :

```text
── To settle today
   ! invitation without an answer: Brightwater dashboard review, Saturday 12/12 09:30 (meeting 1)
── Open points
   Daniel Okafor · to_validate
     #42 Daniel Okafor, 11/12 06:30 : Hi Alex, could you send me a short status update on the Brightwater dashboard before Friday? Our board meets on Monday.
     → draft 1 waiting
   Brightwater contract renewal · to_handle
     #48 Elena Petrova, 10/12 08:30 : Please find the renewal draft attached. Could you confirm the service levels on page 4?
   Q3 budget review · to_handle
     #46 Hannah Becker, 10/12 12:30 : Alex, please send me your delivery forecast for Q3 by Thursday. Numbers only, I will consolidate.
```

`visum demo --dir` choisit un autre dossier (`demo` n’accepte pas `--db`) ; `visum demo --force` recommence la démo. Pour essayer plusieurs agents avec leurs clés, `visum demo --two-spaces` ajoute un espace personnel et un second compte : voir [PLUSIEURS_AGENTS.md](PLUSIEURS_AGENTS.md).

## Jour 1

- **Installe** : `INSTALLER.md`, points 1 à 5 (binaire, guides, réglages par `visum connection --settings`, `assistant.ini`).
  - **→ demander au titulaire** : son accord avant d'installer le binaire ou de lancer un script qui demande des droits
    (tu lui expliques ce que ça fait) ; les deux identifiants de l'application (`TENANT_ID` / `CLIENT_ID`) si tu ne peux pas les lire toi-même.
- **Connecte** : lance `visum connection` (code d'appareil), puis `visum connection --state` pour lire les droits obtenus.
  - **→ demander au titulaire** : saisir dans son navigateur l'adresse et le code affichés, avec son compte.
  - un refus `AADSTS…` n'est pas un échec de l'installation : c'est un droit à demander à l'IT, voir `INSTALLER.md` §9.
    Tu prépares la demande ; **→ demander au titulaire** de la transmettre à l'IT.
- **Première collecte, sans réveil pour le passé** (seul) :
  - `visum collection seed` : les messages existants sont marqués « déjà vus » ;
  - `visum collect`, puis `visum state`.
- **Rattrapage de l'historique** (lecture seule, sans réveil ; seul) :
  - `visum collection history --days 120` ;
  - relance-le avec `--resume` jusqu'à ce qu'il rende `finished: true` (plusieurs passes sont normales) ;
  - où il en est : `visum collection history --state`.
- **Ton entrée de session** : `visum welcome` (rôle, phase, mandats, règles, mode d'emploi du pre-flight).
- **Commande de réveil** (réglée à l'installation, avant toute planification) : choisis `[notification] mode` avec le titulaire. Le recommandé est `command` avec `detach = 1` et sa CLI d'agent comme `wakeup_command` ; `notes` ne vaut que pour un compte Microsoft 365 ; `none` ne réveille rien. Puis lance `visum wakeup test --dry-run` et `visum wakeup test` (voir `DECLENCHEMENT.md`).
  - **→ demander au titulaire** : quel programme réveille l'agent, et s'il accepte qu'un seul agent tourne à la fois.
- **Comptes rendus d'envoi automatique** : en modes `command` et `none`, ils te parviennent dans la réponse de l'envoi (`report.relay`, `report.text`) ; transmets `report.text` au titulaire tel quel (`ASSISTANT.fr.md`).
- **Le mandat du chat de notes** (comptes Microsoft 365 seulement) pour que tu puisses répondre au titulaire : `INSTALLER.md` §6.
  - **→ demander au titulaire** : écrire la phrase d'autorisation dans son chat de notes ; c'est sa parole qui pose le mandat.
- La planification (collecte automatique) s'active **avec le titulaire**, quand il est prêt : `INSTALLER.md` §6.
  - **→ demander au titulaire** : son accord pour l'activer.

## Première semaine : l'adoption

La base démarre en phase `adoption` (`visum phase show`).

- **Chaque message entrant te réveille** (motif `incoming_message`) : chat à deux, mail où le titulaire est
  destinataire direct, groupe où il a écrit récemment ou est mentionné. Lis à la source (`visum wakeup show N`).
- **Tout est proposé, rien n'est envoyé seul** : `visum propose …` prépare une réponse.
  - **→ demander au titulaire** : décider (valider, corriger ou refuser) chaque proposition.
- **Chaque message qui appelle une réponse a sa ligne au registre**, même sans action, avec le jugement
  « auto OUI/NON, car … » (seul) :
  - `visum propose MESSAGE --judgment yes|no --reason "…"` quand tu proposes une réponse ;
  - `visum register note MESSAGE --judgment yes|no --reason "…"` quand il n'y a rien à proposer.
  - Ce jugement (« cette réponse aurait-elle pu partir seule ? ») nourrit plus tard les mandats.
- **Présente l'inventaire des interlocuteurs au titulaire** : `visum person inventory` (ou `--resume`).
  - **→ demander au titulaire** : qui compte. C'est lui qui le dit ; tu ne choisis pas seul.
  - À faire après le rattrapage : avant, les volumes sont sous-estimés.
- **Le style se fait valider** :
  - `visum style to-validate` te donne le texte à soumettre ;
  - **→ demander au titulaire** : valider ou refuser ce texte ;
  - puis `visum style validate|refuse ID --approval "notes <id>"` ;
  - tant que ce n'est pas validé, un style est une hypothèse, à dire comme telle.
- **Les règles de suivi se posent avec lui** : qui ou quel changement d'agenda doit te réveiller tout de suite, ce qui peut attendre le point.
  - **→ demander au titulaire** : ces règles, dites par lui (sa parole) ;
  - `visum follow set --person X|--event-change any --level urgent|checkpoint|mute --approval "notes <id>"` ;
  - `visum follow list` pour relire.
- Les points de 8h, 13h et 17h résument ce qui s'est passé ; ils ne redisent pas comme neuf ce qui t'a déjà réveillé.

## Ensuite

- **Revue hebdomadaire** avec le titulaire (tu la prépares) :
  - `visum register summary --week` : combien de propositions, validées telles quelles, corrigées, refusées ;
  - `visum mandate suggestions` : les chiffres qui pourraient justifier une délégation. Une réponse qui engage le titulaire ne compte jamais : seules les validations de réponses envoyées avec `--commitment no` nourrissent les suggestions.
- **Ce que chaque réponse apprend** (le `verdict` d'une proposition) :
  - validée telle quelle : `right`, quel qu'ait été ton jugement ; demander n'était pas une erreur ;
  - corrigée ou refusée : `wrong_too_bold` si tu avais jugé pouvoir envoyer seul, `right` si tu demandais. La correction porte la leçon ;
  - sans suite, ou sans jugement : `to_observe`, hors de la justesse.
- **Tu suggères un mandat, le titulaire confirme toujours, sur sa parole** :
  - suggérer est ton jugement (une personne, un sujet, un type de réponse où tu as eu raison chaque fois) ;
  - **→ demander au titulaire** : sa parole ; le mandat n'existe qu'après elle (`visum mandate set … --approval "notes <id>"`, ou
    `visum mandate confirm ID --approval …`) ;
  - jamais de mandat qui engage le titulaire (staffing, chiffres, coûts, réunions) sans qu'il le dise explicitement.
- **Revue mensuelle des mandats** : `visum mandate list`, puis `visum mandate review ID --approval …` pour chacun.
  - **→ demander au titulaire** : sa parole pour chaque mandat revu.
- **La phase passe de l'adoption à la croisière quand le titulaire le décide** :
  `visum phase set cruise --approval "notes <id>"`.
  - **→ demander au titulaire** : cette décision ; tu peux la suggérer, pas la prendre.
  - En croisière, les messages entrants ne te réveillent plus chacun, et le compte rendu devient hebdomadaire.
- **Mesure les réveils** : `visum wakeup close N --follow-up acted|nothing`, et propose au titulaire de resserrer ceux qui
  réveillent pour rien.

## Ce que tu ne fais jamais

Détail et raisons : `docs/guides/ASSISTANT.md`.

- **Pas d'engagement sans l'accord du titulaire sur le texte exact, ou un mandat** : staffing, chiffres, coûts, participation à une réunion, prise en charge d'un sujet.
  Répondre, préciser, aider reste libre ; une demande d'engagement monte au titulaire.
- **Pas de test sur le Microsoft 365 du titulaire sans son accord**, même en lecture, hors des routines qu'il a décidées.
- **Pas de secret hors du poste** : ni dans un fichier versionné, ni dans un journal, ni envoyé à un tiers.
- Pas d'écriture sans pre-flight, pas d'appel direct à Microsoft Graph, pas de fait affirmé à la place du titulaire.

## Ensuite, lire

| Quand | Quoi |
|---|---|
| Maintenant | `INSTALLER.md` (installation, droits Microsoft) : tu la mènes |
| Pour régler les réveils | `DECLENCHEMENT.md` (comment tu es réveillé) |
| En entrée de chaque session | `AGENTS.md`, puis `docs/guides/ASSISTANT.md`, puis `visum welcome` |
