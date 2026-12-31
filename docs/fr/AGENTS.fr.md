> 🇬🇧 [English version](../../AGENTS.md)

# AGENTS.md — Point d'entrée des agents IA

Point d'entrée de tout agent IA (Claude Code, Codex, Gemini CLI, Cursor, GitHub Copilot ou tout agent capable d'utiliser une CLI) qui travaille avec **Visum**, sur n'importe quelle machine.

**Vision** : l'humain commande, l'agent comprend, Visum suggère et fait respecter ce qui a été décidé, sur des faits sûrs et jamais sur une ressemblance. Lis d'abord [VISION.fr.md](VISION.fr.md) : il tranche les choix de conception.

**Ce qu'est Visum** : une CLI sans interface, sans port et sans LLM (`visum`, un binaire unique en Go 1.24+ compilé avec `CGO_ENABLED=0`, et SQLite en local ; voir [README.fr.md](README.fr.md)) qui donne à un agent IA un accès encadré aux comptes de messagerie, de courriel et d'agenda d'un titulaire : collecte, mémoire locale, pre-flight SHA-256 et mandats révocables. Les règles sont dans le code, pas dans les prompts : toute violation sort avec le code `3` et explique pourquoi.

- **Faire fonctionner Visum pour un titulaire** (titulaire : vous n'avez rien à lire, donnez ce dossier à votre agent IA) : mène toi-même l'installation et le démarrage en lisant [DEMARRER.md](DEMARRER.md) → [INSTALLER.md](INSTALLER.md), puis [ASSISTANT.fr.md](ASSISTANT.fr.md) et `visum welcome` à chaque début de session. Ne demande au titulaire que les gestes que lui seul peut faire (code de connexion de l'appareil, identifiants d'application, validations, mandats, actions sur les comptes réels, accord de l'IT, scripts à privilèges ou de planification).
- **Développer ou maintenir Visum** : choisis ci-dessous les guides de [AGENT_GUIDES/](../../AGENT_GUIDES/) qui s'appliquent avant d'écrire du code. Les contributeurs humains commencent par [.github/CONTRIBUTING.md](../../.github/CONTRIBUTING.md).

**Règles locales** : si un fichier `AGENT.local.md` existe à la racine du dépôt principal (ignoré par Git), lis-le aussi : il contient ce qui est propre à une machine ou à un opérateur (fenêtre de publication, planificateur local, préférences de l'opérateur). Il complète ce fichier et n'affaiblit jamais une règle ci-dessous. Depuis un worktree : `"$(dirname "$(git rev-parse --path-format=absolute --git-common-dir)")/AGENT.local.md"`. Modèle : [AGENT_GUIDES/AGENT.local.example.md](../../AGENT_GUIDES/AGENT.local.example.md).

## Règles non négociables

1. **Proposer par défaut, pre-flight avant toute écriture** : rien ne part automatiquement hors d'un mandat actif ; ne jamais engager le titulaire (staffing, chiffres, budgets, réunions, prise en charge de sujets) sans son accord sur le texte exact ou un mandat d'engagement explicite ; toute écriture sortante passe par `visum preflight open` → `visum preflight confirm` → `--preflight PF-N`. Ne jamais appeler directement les API Microsoft Graph, Gmail ou IMAP/SMTP en contournant Visum. → [security](../../AGENT_GUIDES/security.md), [ASSISTANT.fr.md](ASSISTANT.fr.md)
2. **Accord du titulaire (`--approval`) et mandats** : les mandats et les styles d'écriture sont accordés ou validés par le titulaire seul. Dire où et quand le titulaire a donné son accord ; ne jamais déclarer un accord qu'il n'a pas donné (`[approval] verify = notes | bridge` impose la vérification). → [security](../../AGENT_GUIDES/security.md), [REFERENCE.fr.md](REFERENCE.fr.md)
3. **Lire à la source et attribuer avec exactitude** : ne jamais agir sur un aperçu ou un résumé (`visum wakeup show`, `visum message show`, `visum attachment read`) ; toujours lire `sender`, jamais le nom affiché ; qualifier chaque affirmation au titulaire de mesurée, dite ou supposée. → [ASSISTANT.fr.md](ASSISTANT.fr.md)
4. **Aucun test réel sur les comptes du titulaire** : ne jamais lancer de tests (même en lecture seule) sur des comptes réels, hors des routines convenues, sans permission explicite ; les tests du dépôt sont purs et hors ligne. → [testing](../../AGENT_GUIDES/testing.md)
5. **Go 1.24+ et cœur fonctionnel pur** : le binaire se compile avec `CGO_ENABLED=0` et garde un minimum de dépendances, vérifié dans `go.mod` (`modernc.org/sqlite` et `purego`) ; les règles métier et les garde-fous vivent dans des paquets purs sous `internal/core/` ; les commandes de lecture restent sans effet de bord. → [architecture](../../AGENT_GUIDES/architecture.md)
6. **Migrations SQLite immuables et numérotées** : ne jamais modifier une migration publiée dans `internal/store/` (chaîne déclarée dans `schema.go`, `BaseSQL` compris) ; ajouter la migration `N + 1` et mettre à jour les tests du schéma (`internal/store/schema_test.go`). → [database](../../AGENT_GUIDES/database.md)
7. **Surface publique en anglais uniquement et politique 1.0** : les commandes de la CLI, les options, les clés JSON, les codes d'erreur (`locales/errors.json` → [docs/reference/ERRORS.md](../reference/ERRORS.md)), les commits et la documentation publique sont en anglais ; à partir de `1.0`, un renommage ou une suppression sur cette surface est un changement cassant qui impose une nouvelle version majeure. → [command-contract](../../AGENT_GUIDES/command-contract.md), [release](../../AGENT_GUIDES/release.md)
8. **Rien de privé dans Git ni dans un texte public** : ne jamais mettre de jetons, d'identifiants secrets, de bases de données, de journaux, de données personnelles, de chemins de machine ni d'identifiants de suivi privés dans Git, les journaux ou les messages sortants. Les lots des agents passent par une branche, une pull request (`Closes #N`) au titre normalisé (`feat: … (#N)`, `fix: … (#N)`, `perf: … (#N)`, `feat!:` / `fix!:` / `perf!:` avec une section `## Breaking`, ou `refactor:` / `docs:` / `ci:` / `chore:` / `test:`) et la CI GitHub ; un agent ne fusionne jamais sa propre pull request, et `main` n'avance que par une pull request dont la vérification requise est au vert. Lancer `python3 tools/leak_gate.py check` avant chaque push et `python3 tools/leak_gate.py text` avant de publier une issue ou une pull request sur GitHub. → [workflow](../../AGENT_GUIDES/workflow.md)
9. **Aucune vulnérabilité non corrigée en public** : signaler et coordonner les failles de sécurité en privé via les GitHub Security Advisories, jamais dans une issue, une PR ou un message de commit publics avant la livraison du correctif. → [security](../../AGENT_GUIDES/security.md)
10. **L'état propre à la machine reste hors de Git** : les chemins de machine, les planificateurs locaux, les fenêtres de publication et les préférences de l'opérateur ont leur place dans `AGENT.local.md`. → [AGENT_GUIDES/AGENT.local.example.md](../../AGENT_GUIDES/AGENT.local.example.md)

## Autonomie et vérification

- **Mettre à jour ces fichiers** : ne mettre à jour un fait mesuré (chemin, commande, décompte) que dans la même PR que le changement de code qui l'a fait bouger ; signaler au mainteneur tout écart hors périmètre avant de modifier. Ajouter, changer ou assouplir une règle, ou toucher aux Règles non négociables ou à la présente clause, exige l'approbation du mainteneur.
- **Une seule place par information** : [docs/README.md](../README.md) dit où va chaque type de document et ce qui est tenu à jour. Un guide d'agent énonce des règles et dit où regarder. Il ne nomme du code qu'à l'intérieur d'une règle ou d'une étape, jamais pour le décrire.
- **L'origine d'une issue dit quoi vérifier, pas qui a raison** : confirmer d'abord le problème dans le code actuel, et demander avant de changer la logique du produit quand rien n'indique que le mainteneur l'a acceptée. → [issues](../../AGENT_GUIDES/issues.md)
- **Vérification** : `gofmt -l .` (n'affiche rien), `go vet ./...`, `golangci-lint run`, `go test ./...` et `python3 tools/leak_gate.py check` (ou suivre `AGENT.local.md` quand c'est la CI qui lance les tests). Les messages destinés à l'utilisateur vivent dans `locales/`, les règles dans `internal/core/`, le stockage dans `internal/store/`.

## Contrat CLI

```bash
visum [--json] <object> <verb> [options]
```

- Toujours passer `--json` pour une lecture par programme : enveloppe `{ok, command, local_time, data, warnings}` ou `{ok: false, error: {code, exit, message, reason, fix}, …}` (clés en anglais uniquement ; les refus comportent aussi `refusal` et `refusals`).
- Codes de sortie : `0` succès, `2` usage ou configuration, `3` **refus d'un garde-fou**, `4` erreur d'un connecteur externe ou du pont, `5` introuvable, `6` conflit ou état périmé (relire et refaire), `7` authentification (le titulaire se reconnecte), `8` limite de débit (attendre `retry_after`). Agir sur `error.code` et `fix` d'après [docs/reference/ERRORS.md](../reference/ERRORS.md), jamais sur la formulation de `reason`.
- Les horodatages s'affichent en heure locale (`[general] timezone`, par défaut le fuseau du système) ; SQLite stocke l'UTC. Les lectures sont strictement en lecture seule et se rejouent sans risque.
- Principaux points d'entrée : `visum welcome` (début de session), `visum state`, `visum to-handle`, `visum wakeup show N`, `visum preflight open`, `visum propose`, `visum auto suspend` (arrêt d'urgence). Catalogue complet : [REFERENCE.fr.md](REFERENCE.fr.md).

## Guides : à lire avant de travailler

Avant une tâche de développement ou de maintenance, choisis les guides qui s'appliquent et lis-les d'abord.

| Guide (`AGENT_GUIDES/`) | À lire quand… |
|---|---|
| [architecture.md](../../AGENT_GUIDES/architecture.md) | toujours avant d'écrire du code : organisation du dépôt, où va la logique, domaine et garde-fous |
| [database.md](../../AGENT_GUIDES/database.md) | base locale et migrations : schéma SQLite, migrations immuables numérotées |
| [command-contract.md](../../AGENT_GUIDES/command-contract.md) | contrat des commandes, i18n, codes d'erreur, enveloppe de sortie JSON |
| [testing.md](../../AGENT_GUIDES/testing.md) | tests unitaires purs et hors ligne, tests négatifs des garde-fous, lancement de la suite |
| [issues.md](../../AGENT_GUIDES/issues.md) | rédiger, étiqueter, attribuer ou prendre une issue |
| [workflow.md](../../AGENT_GUIDES/workflow.md) | worktrees, branches, pull requests, CI, leak gate, discipline des changements |
| [deployment.md](../../AGENT_GUIDES/deployment.md) | installer, planifier, faire tourner, sauvegarder ou mettre à niveau sur Linux, macOS, Windows, Docker |
| [release.md](../../AGENT_GUIDES/release.md) | versions, notes de version, `changelog.json`, tags, binaires, image GHCR |
| [agent-trials.md](../../AGENT_GUIDES/agent-trials.md) | essais joués par des agents avant une version stable, avec leurs critères d'acceptation |
| [security.md](../../AGENT_GUIDES/security.md) | garde-fous, pre-flight, accords, secrets, pièces jointes, divulgation des vulnérabilités |
| [connectors.md](../../AGENT_GUIDES/connectors.md) | connecteurs, routage multicompte, ajout d'un fournisseur |

## Documents de référence

| Document | Contenu |
|---|---|
| [docs/README.md](../README.md) | Où va chaque type de document, et ce qui est tenu à jour (en anglais) |
| [VISION.fr.md](VISION.fr.md) | Les six principes qui tranchent les choix de conception |
| [DEMARRER.md](DEMARRER.md) | Ce que fait Visum, la prise en main du jour 1, la phase d'adoption et l'autonomie gagnée |
| [INSTALLER.md](INSTALLER.md) | Installation du poste pas à pas (binaire, Docker, compilation depuis les sources, Linux, macOS, Windows) |
| [ASSISTANT.fr.md](ASSISTANT.fr.md) | La conduite du rôle d'assistant : jugement, ton et savoir-être (à lire en début de session) |
| [DECLENCHEMENT.md](DECLENCHEMENT.md) | Les modes de réveil (`notes`, `command`, `bridge` ou à la demande) |
| [PIEGES_GRAPH.md](PIEGES_GRAPH.md) | Les pièges connus de Microsoft Graph et les contraintes du tenant |
| [REFERENCE.fr.md](REFERENCE.fr.md) | La référence technique complète, le catalogue de la CLI et la carte du code |
| [docs/reference/ERRORS.md](../reference/ERRORS.md) | Chaque `error.code` : famille, code de sortie, sens, remède (généré depuis le code, en anglais) |
| [PLATEFORMES.md](PLATEFORMES.md) | Les chemins Linux, macOS et Windows, la protection des fichiers et les planificateurs natifs |
| [.github/CONTRIBUTING.md](../../.github/CONTRIBUTING.md) | Point d'entrée des contributeurs humains, mise en place et liste de contrôle des pull requests (en anglais) |
| [.github/SECURITY.md](../../.github/SECURITY.md) | Politique de sécurité, modèle de menace, garde-fous et signalement privé (en anglais) |
