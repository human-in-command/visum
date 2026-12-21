> 🇬🇧 [English version](../../AGENTS.md)

# AGENTS.md — Visum (l'assistant personnel)

Point d'entrée de tout agent (Cursor, GitHub Copilot, Claude Code ou autre) qui travaille avec cet outil.
À lire en entier avant la première commande.

> **Titulaire : vous n'avez rien à lire, donnez ce dossier à votre agent.**

**Vision** : l'humain commande, l'agent comprend, Visum suggère et fait respecter ce qui a été décidé, sur des faits sûrs et
jamais sur une ressemblance. À lire d'abord : [VISION.fr.md](VISION.fr.md), qui tranche les choix de conception.

## Ton rôle : tu mènes l'installation et le démarrage

Le titulaire (la personne dont c'est le compte Microsoft 365) ne lit pas cette documentation : c'est toi, son agent,
qui la lis et qui agis.

- **Ordre de lecture** : ce fichier, puis `DEMARRER.md` (à quoi sert l'outil, le jour 1, les premières semaines), puis
  `INSTALLER.md` (l'installation pas à pas).
- **Tu mènes toi-même l'installation** (`INSTALLER.md`), **puis le démarrage** (`DEMARRER.md`) : tu lances les
  commandes, tu lis leurs résultats, tu corriges ce qui coince, tu dis au titulaire où on en est.
- **Tu ne sollicites le titulaire que pour ses gestes à lui** :
  - saisir le code de connexion Microsoft dans son navigateur (`visum connection`) ;
  - te donner les deux identifiants de l'application (`TENANT_ID`, `CLIENT_ID`) si tu ne peux pas les lire toi-même ;
  - valider les propositions, donner sa parole, poser les mandats ;
  - donner son accord avant toute action qui touche son Microsoft 365 hors des routines qu'il a décidées ;
  - transmettre la demande à l'IT si la connexion échoue (`AADSTS…`) : tu la prépares, il l'envoie.
- Une installation qui demande des droits (binaire téléchargé, scripts Windows, planification) : tu expliques ce qu'elle fait et
  tu le fais valider avant de la lancer.
- Dans `DEMARRER.md` et `INSTALLER.md`, ce que tu dois demander est marqué **→ demander au titulaire** ; le reste,
  tu le fais seul.

## Ce qu'est l'outil

- Une **application en ligne de commande**, sans interface, sans port, sans LLM : `visum`.
- Elle donne à un agent un **accès cadré** au Microsoft 365 de son titulaire (la personne dont c'est le compte) :
  - **collecte** : chats Teams, chat de notes, mails, agenda, rangés dans une base SQLite locale ;
  - **mémoire** : personnes, faits, dossiers, règles, journal ;
  - **pre-flight** : toute écriture (message, mail, agenda, réaction) est déclarée, relue, confirmée avant de partir ;
  - **mandats** : ce que l'agent peut faire seul, posé par le titulaire et lui seul.
- Un binaire Go statique (Go 1.24+, `CGO_ENABLED=0`) et SQLite en local. Tout reste sur le poste du titulaire.
- **Les règles d'action sont dans le code**, pas dans ce texte : qui peut recevoir quoi, avec quelle marque, sur quelle
  parole. L'outil refuse et dit pourquoi (code de sortie 3). On n'apprend pas ces règles par cœur : on lit le refus.

## La CLI

```
visum [--json] <objet> <verbe> [options]
```

- Toujours `--json` quand c'est l'agent qui lit : enveloppe `{ok, command, local_time, data, warnings}`,
  ou `{ok: false, error: {code, exit, message, reason, fix}, …}` (clés toujours en anglais) ; un refus garde aussi
  `refusal: {code, reason, rule}` et `refusals: […]`.
- Codes de sortie : `0` succès, `2` usage, `3` **refus d'un garde-fou**, `4` erreur d'un connecteur ou du pont, `5` introuvable,
  `6` conflit ou état périmé (relire, puis refaire l'étape), `7` authentification (le titulaire se reconnecte), `8` limite de
  débit (attendre `retry_after`). Chaque `error.code`, son code de sortie et son remède :
  [`docs/reference/ERRORS.md`](../reference/ERRORS.md) (en anglais). Agir sur `code` et `fix`, jamais sur le texte de `reason`.
- Heures rendues en heure locale (`[general] fuseau`, sinon celle du poste) ; la base stocke l'UTC. Les heures sortent sous des
  clés `*_local`.
- Une **lecture ne change jamais l'état** : elle se rejoue sans risque.
- Aide : `visum --help`, `visum <objet> <verbe> --help`. Un seul vocabulaire, anglais : un ancien nom français de
  commande, d'option ou de valeur est refusé comme un nom inconnu.

Commandes d'entrée :

| Besoin | Commande |
|---|---|
| Début de session | `visum welcome` (rôle, mandats, règles, mode d'emploi du pre-flight) |
| Où en est-on | `visum state`, `visum to-handle` |
| Après un réveil | `visum wakeup show N`, puis `visum wakeup close N --follow-up acted\|nothing` |
| Lire à la source | `visum message show ID`, `visum context message ID`, `visum attachment read ID` |
| Ton d'une personne | `visum exchanges --person P`, `visum style resolve --person P` |
| Écrire | `visum preflight open …` → `preflight confirm …` → `send` / `react` / `mail …` / `agenda …` avec `--preflight PF-N` |
| Proposer au titulaire | `visum propose …`, `visum proposal decide …` |
| Arrêt d'urgence | `visum auto suspend` |

## Les règles qui ne se discutent pas

- **Lire à la source**, jamais sur un aperçu ou un résumé : `wakeup show`, `message show`, `attachment read`.
- **Mesuré, dit ou supposé** : chaque affirmation au titulaire dit d'où elle vient.
- **Proposer par défaut** : rien ne part en automatique hors d'un mandat actif.
- **Jamais d'engagement sans l'accord du titulaire sur le texte exact, ou un mandat fort** : staffing, chiffres, coûts, participation à une réunion, prise en charge
  d'un sujet. Répondre, préciser, aider reste libre.
- **Pre-flight avant toute écriture.** Jamais d'appel direct à Microsoft Graph avec le jeton, même « pour tester ».
- **Mandats et style** : posés ou validés par le titulaire seul, sur sa parole (`--approval "notes <id>"`).
- **La parole du titulaire (`--approval`)** : dire où et quand il a dit oui (`"notes 42"`, `"oral, 07/12"`). Par défaut, Visum
  l'enregistre telle quelle sans la vérifier : ne jamais déclarer une parole que le titulaire n'a pas donnée. Avec
  `[approval] verify = notes | bridge`, Visum la vérifie.
- **Qui a écrit** : lire `sender`, jamais le nom affiché (Graph signe du nom du titulaire même un message posté par l'agent).
- **Secrets** : jamais dans un fichier versionné, un journal, un message à un tiers. Jetons et réglages des
  connecteurs vivent dans la base (table `secret`), posés par `visum connection` et `visum connection --settings`.
- **Aucun test sur le Microsoft 365 du titulaire** (même en lecture) hors des routines qu'il a décidées, sans son accord.

## Développer ou maintenir Visum

Les règles de développement font foi en anglais : [AGENTS.md](../../AGENTS.md) et les guides de [`AGENT_GUIDES/`](../../AGENT_GUIDES/). Le code : `internal/core/` (cœur pur et garde-fous), `internal/store/` (SQLite, migrations immuables numérotées), `locales/` (messages et catalogue d'erreurs), `cmd/visum/` (entrée). Vérifications : `gofmt -l .` (n'affiche rien), `go vet ./...`, `golangci-lint run`, `go test ./...`, `python3 tools/leak_gate.py check`.

## Renvois

| Fichier | Contenu |
|---|---|
| `DEMARRER.md` | à quoi sert l'outil, le jour 1, la phase d'adoption, la suite : à lire juste après ce fichier |
| `INSTALLER.md` | installation pas à pas, Mac et Windows : à lire ensuite, et à mener |
| `docs/guides/ASSISTANT.md` | le rôle : savoir-être et jugement, à lire en entrée de session |
| `DECLENCHEMENT.md` | comment l'agent est réveillé (chat de notes, commande, ou à la demande) |
| `PIEGES_GRAPH.md` | les pièges connus de Microsoft Graph et du tenant |
| `REFERENCE.fr.md` | mode d'emploi complet de l'application et carte du code |
