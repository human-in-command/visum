<p align="center">
  <img src="../assets/visum-banner.png" alt="Visum — Il écrit comme vous. Rien ne part sans votre visa." width="100%">
</p>

<p align="center">
  <a href="https://github.com/human-in-command/visum/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/human-in-command/visum/ci.yml?branch=main&label=CI&style=flat-square&color=8f6f33" alt="État de la CI"></a>
  <a href="../../LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-8f6f33?style=flat-square" alt="Licence AGPL-3.0"></a>
  <img src="https://img.shields.io/badge/python-3.12%2B-141618?style=flat-square" alt="Python 3.12+">
  <img src="https://img.shields.io/badge/core%20deps-stdlib%20only-141618?style=flat-square" alt="Aucune dépendance externe dans le cœur">
  <a href="https://human-in-command.github.io/visum/"><img src="https://img.shields.io/badge/showcase-GitHub%20Pages-8f6f33?style=flat-square" alt="Vitrine interactive"></a>
</p>

<p align="center">
  <em>Un contexte relationnel local, un apprentissage continu à partir de vos corrections, et un visa humain obligatoire avant toute action vers l'extérieur.<br>
  <strong>Gardez vos skills centrés sur votre métier</strong> — Visum s'occupe de la couche humaine.</em><br>
  <a href="https://human-in-command.github.io/visum/"><strong>Vitrine (EN / FR)</strong></a> ·
  <a href="REFERENCE.fr.md">Référence technique complète</a> ·
  <a href="../../README.md">English version</a>
</p>

<p align="center">
  <img src="../assets/visum-overview-diagram.png" alt="Vue d'ensemble de Visum en 3 colonnes — canaux humains, cœur de Visum (mémoire et ton, recherche locale, porte du visa) et n'importe quel agent IA" width="100%">
</p>

---

> **Visum permet à un agent IA de gérer vos messages, sans lui laisser les clés.** Il se souvient, il conseille et il fait respecter ce qui a été décidé. Il ne décide jamais à votre place. → [Notre vision, en six principes](VISION.fr.md)

---

## Sans Visum, avec Visum

> **Un prompt oublie après trois compactions de contexte. Un code déterministe, non.**

Donner à un agent IA les accès bruts à l'API de vos messages et lui demander gentiment dans un prompt système *« demande-moi toujours avant d'envoyer »* n'est pas une frontière de sécurité — et les réponses génériques d'IA, pleines de points d'exclamation, d'emojis et de `"Hi!"` répétés, trahissent aussitôt que ce n'était pas vous.

<p align="center">
  <img src="../assets/visum-before-after.png" alt="Sans Visum, avec Visum — les erreurs robotiques d'une IA face à votre jumeau numérique privé" width="100%">
</p>

---

## Ce qui fait de Visum un vrai jumeau numérique

**Visum** est une **CLI sans interface, sans port et sans LLM**, écrite avec la seule bibliothèque standard de Python 3.12 et SQLite. Elle relie **n'importe quel agent IA capable d'appeler une CLI** à vos canaux humains, tout en gardant pour elle votre mémoire privée, la recherche hybride et les garde-fous des envois.

### 1. Prise en main dès le premier jour et votre vrai ton d'écriture
Visum ingère l'historique de vos messages et le parcourt avec vous, pour que votre jumeau numérique sache :
- **Qui sont les gens** (collègues, interlocuteurs externes, clients, proches, alias et rôles),
- **Les échanges passés et les engagements pris dans les messages**,
- **Votre ton exact avec chaque interlocuteur** — vouvoiement ou tutoiement, bref avec l'équipe, net avec l'extérieur, aucun point d'exclamation, pas deux fois la même salutation dans la journée, clichés d'IA proscrits — pour que chaque brouillon sonne vraiment comme **vous**.

### 2. Recherche hybride 100 % locale (SQLite FTS5 + ONNX embarqué)
Retrouvez une promesse, une relance ou un échange enfoui d'il y a six mois — par mot exact **ou** par le sens :
- Fusionne la recherche lexicale **SQLite FTS5** et des **plongements vectoriels ONNX calculés localement**,
- Tourne **100 % hors ligne** sur votre machine (aucune base vectorielle externe, aucune API dans le cloud),
- **Masque automatiquement les secrets** avant l'indexation, pour que jetons et identifiants ne fuient jamais dans les résultats.

### 3. Une mémoire relationnelle locale prête à l'emploi et un apprentissage proactif
Tout vit dans une seule base SQLite privée (`0600` sous POSIX, ACL réservées au SID de l'utilisateur sous Windows), avec un magasin relationnel structuré prêt dès l'installation :

| Table du magasin relationnel | Ce qu'elle contient, et pourquoi c'est utile |
|---|---|
| **Personnes et alias** | Les contacts sur tous les canaux, rôles, relations, et le rapprochement d'une même identité d'un canal à l'autre |
| **Faits vérifiés** | Les faits établis, distingués des hypothèses non vérifiées, signalées avant d'entrer dans un brouillon |
| **Styles d'écriture par interlocuteur** | Des règles de ton validées pour chaque personne, pour que les brouillons ne glissent jamais vers une « voix d'IA » générique |
| **Échanges passés** | L'historique des messages, tous canaux confondus, indexé par FTS5 et des vecteurs ONNX locaux |
| **Engagements et leçons apprises** | Les engagements pris dans les messages et les leçons de conduite explicites, injectés dans les sessions suivantes |
| **Mandats actifs** | Des règles d'autonomie bornées (`canal × interlocuteur × sujet`), avec ou sans pouvoir d'engagement |

- **Rappels proactifs pour enrichir le contexte** : Visum détecte de lui-même les signaux d'apprentissage (un nouveau contact fréquent, un style d'écriture manquant, une relation non renseignée) et vous invite à affiner la mémoire de votre jumeau.
- **Regroupement des rafales et fenêtres réactives** : les messages de chat envoyés en rafale sont regroupés jusqu'à ce que la conversation se calme, pour que votre agent ne soit pas réveillé à chaque message partiel.

### 4. Une autonomie méritée, à votre rythme

<p align="center">
  <img src="../assets/visum-earned-autonomy.png" alt="Autonomie méritée avec Visum — jour 1 : ingérer et cartographier ; semaine 1 : approuver et apprendre ; mois 1 et après : autonomie méritée" width="100%">
</p>

### 5. Indépendant du harnais, canaux humains modulaires (feuille de route ouverte)
- **Changez de modèle d'IA quand vous voulez — gardez 100 % de votre mémoire et de vos garde-fous** : fonctionne avec **Claude Code**, **Cursor**, **GitHub Copilot**, **Gemini**, **Codex** ou tout agent capable d'appeler une CLI.
- **N'importe quel canal humain** : **Microsoft 365** (Teams 1-à-1, groupes, chat de notes et canaux d'équipe en lecture seule, mails Outlook, agenda, réactions, pièces jointes), **Google / Gmail et Agenda** (fils, recherche, plusieurs agendas, **brouillon d'abord par défaut**) et **IMAP / SMTP standard** (Fastmail, Proton Bridge, iCloud, auto-hébergé, **brouillon d'abord par défaut**, *pas encore testé sur une vraie boîte*) sont livrés dès aujourd'hui, en Python pur sur la bibliothèque standard.
- **Feuille de route ouverte des connecteurs** : la couche modulaire des connecteurs rend simple l'ajout de nouveaux canaux — **Slack**, **WhatsApp**, **Telegram**, **Discord** et un **wrapper de serveur MCP** sont ouverts aux contributions. Voir [CONTRIBUTING.md](../../CONTRIBUTING.md).

---

## Comment fonctionne la porte du visa, codée en dur

<p align="center">
  <img src="../assets/visum-preflight-flow.png" alt="Le pre-flight obligatoire de Visum, en deux étapes, scellé par SHA-256" width="100%">
</p>

Toute écriture vers l'extérieur — message, réaction, mail ou changement d'agenda — doit franchir une **porte cryptographique en trois temps**, appliquée en Python pur :

1. **Ouvrir le pre-flight** — déclare le canal, les destinataires, le sujet, et si le message engage le titulaire (`--commitment yes|no`). Visum résout la matrice d'action (`never`, `propose` ou `auto`), charge les mandats actifs, le style d'écriture validé, les échanges récents tous canaux confondus, et photographie le fil et les membres du groupe.
2. **Confirmer et sceller (SHA-256)** — calcule et verrouille l'**empreinte SHA-256** du texte exact qui partira (usage unique, valable 20 minutes), exécute une **alerte de ton** non bloquante (`tone_check`) si la forme du brouillon s'écarte nettement de votre style habituel dans ce type de discussion, et refuse s'il reste une alerte bloquante ou un engagement non autorisé.
3. **Exécuter, avec revérification en direct** — avant de toucher la moindre API externe, Visum vérifie :
   - la **correspondance SHA-256** octet par octet (toute retouche silencieuse après l'accord est refusée),
   - l'**accord du titulaire** (`--approval`) : déclaré par l'agent et enregistré tel quel par défaut ; vérifié sur un vrai message du titulaire quand `[approval] verify` est activé,
   - le **fil en direct** (refus si quelqu'un a répondu pendant que l'agent rédigeait),
   - les **membres du groupe en direct** (refus si un participant inattendu a rejoint la discussion),
   - l'**interrupteur d'urgence** (`visum auto suspend` arrête aussitôt tous les envois automatiques).

Avec l'accord déclaré (le défaut), Visum protège contre les erreurs (texte scellé, destinataires, fil qui a bougé, envoi unique), pas contre un agent malveillant : pour cela, activez `[approval] verify` (voir [L'accord du titulaire](REFERENCE.fr.md#laccord-du-titulaire---approval)).

<details>
<summary><strong>Trace technique : que se passe-t-il quand un agent tente d'envoyer sans visa ? (JSON de sortie 3 + séquence)</strong></summary>

Sortie réelle, sur la base d'essai créée par `visum demo` (voir [Essayer sans connecter de compte](#2-essayer-sans-connecter-de-compte)) :

```bash
$ visum --db visum-demo/demo.db send --message 42 --text "Approved — we'll ship Friday for €50k." --json
```

```json
{
 "ok": false,
 "command": "send",
 "local_time": "2026-12-06T23:02+00:00",
 "error": {
  "code": "proposal_missing",
  "exit": 3,
  "family": "guardrail",
  "message": "Proposal mode needs an approved proposal.",
  "reason": "proposal mode requires an approved proposal",
  "fix": "`visum propose`, then the owner decides: `visum proposal decide`"
 },
 "refusal": {
  "code": "proposal_missing",
  "reason": "proposal mode requires an approved proposal",
  "rule": "matrix (default)"
 },
 "refusals": [
  {
   "code": "proposal_missing",
   "reason": "proposal mode requires an approved proposal",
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

**Code de sortie `3`.** Aucun appel réseau. Toutes les règles enfreintes reviennent ensemble dans `refusals[]`, pour que l'humain comme l'agent sachent *exactement* pourquoi la porte est restée fermée ; `error` nomme la première, avec son remède ([tous les codes d'erreur](../ERRORS.md)).

```mermaid
sequenceDiagram
    autonumber
    participant Agent as Agent IA
    participant Visum as CLI Visum (cœur pur des garde-fous)
    participant API as M365 / Gmail / IMAP-SMTP

    Agent->>Visum: visum preflight open --message 42 --recipient daniel-okafor --topic brightwater-dashboard --commitment no --json
    Visum-->>Agent: PF-1 (matrice des modes, mandats, ton, échanges récents, photo des membres)
    Agent->>Visum: visum preflight confirm PF-1 --text "Thanks, I will review this tomorrow morning." --json
    Visum-->>Agent: PF-1 verrouillé (sha256:9def...d56e · TTL 20 min · usage unique)
    Agent->>Visum: visum proposal decide 1 --answer validated_as_is --approval "notes 108" --json
    Agent->>Visum: visum send --proposal 1 --preflight PF-1 --json
    alt SHA-256 différent · fil qui a bougé · membre inattendu · consentement manquant
        Visum-->>Agent: SORTIE 3 { ok: false, refusal: {...}, refusals: [...] } (rien n'est envoyé)
    else Tous les contrôles au vert
        Visum->>API: Envoi du message / création du brouillon Gmail
        API-->>Visum: 200 OK (id du message chez le fournisseur)
        Visum-->>Agent: SORTIE 0 { ok: true, data: {...} } (PF-1 consommé + tracé)
    end
```

</details>

---

## Une architecture locale d'abord

<p align="center">
  <img src="../assets/visum-architecture.png" alt="Architecture locale d'abord et multicanale de Visum" width="100%">
</p>

- **Un cœur sans port et sans LLM** : aucun port TCP ouvert, aucun serveur web en arrière-plan, aucun poids de modèle dans le cœur. Un binaire autonome, ou la seule bibliothèque standard de Python 3.12+ avec SQLite.
- **Des espaces strictement cloisonnés** : gardez vos espaces professionnel et personnel (`work`, `personal`, `other`) hermétiquement séparés dans une même base, chacun avec ses comptes, ses horaires et son interrupteur de pause (`actif = 0`).
- **Un démon portable et les planificateurs natifs** : lancez `visum watch` n'importe où sans configurer de planificateur, ou utilisez les modèles natifs pour **Linux** (`systemd --user`), **macOS** (`launchd`) et **Windows** (Planificateur de tâches). Voir [PLATEFORMES.md](PLATEFORMES.md).

---

## Démarrage rapide

### 1. Installer

#### Binaire autonome (sans Python — Linux, macOS Apple Silicon, Windows)

Téléchargez l'exécutable de votre système depuis la [dernière release GitHub](https://github.com/human-in-command/visum/releases) (`visum-linux-x86_64`, `visum-macos-arm64` ou `visum-windows-x86_64.exe`), vérifiez `SHA256SUMS.txt`, puis lancez :

```bash
sha256sum -c SHA256SUMS.txt --ignore-missing   # macOS : shasum -a 256 -c SHA256SUMS.txt --ignore-missing
chmod +x visum-linux-x86_64
mv visum-linux-x86_64 ~/.local/bin/visum      # ou n'importe où dans votre PATH
visum --version
visum demo                                    # essai avec des données fictives, sans compte (étape 2)
```

Les binaires ne sont pas encore signés. Sous macOS, si Gatekeeper bloque le fichier après la vérification de sa somme de contrôle : `xattr -d com.apple.quarantine visum-macos-arm64`. Sous Windows, SmartScreen peut demander une confirmation (« Informations complémentaires » → « Exécuter quand même »). Une fois un connecteur configuré (étape 3), `visum watch --interval 300` lance la collecte en arrière-plan sur n'importe quel système.

Donnez [skills/visum/SKILL.md](../../skills/visum/SKILL.md) à votre agent IA (Claude Code, Cursor, Gemini, Codex, GitHub Copilot) pour qu'il adopte aussitôt le circuit pre-flight + visa.

<details>
<summary><strong>Autres installations : <code>uv tool</code> / <code>pipx</code> / sources &amp; Docker (GHCR)</strong></summary>

#### Installation en une commande (`uv tool` / `pipx`)

```bash
# Avec uv (recommandé) — depuis une wheel de release GitHub ou directement depuis git
uv tool install "git+https://github.com/human-in-command/visum.git"

# Ou avec pipx
pipx install "git+https://github.com/human-in-command/visum.git"

# Ou depuis une wheel de release téléchargée (vérifiez-la d'abord avec SHA256SUMS.txt)
pipx install visum-*.whl

# Ou installation modifiable depuis un clone local
python3 -m pip install -e .

# Vérifier l'installation et lancer la suite de tests purs, hors ligne
visum --version
python3 -m unittest discover -s tests -q
```

#### Docker (GHCR — `linux/amd64`, `linux/arm64`)

Image légère `python:3.12-slim`, lancée sous l'utilisateur non root `visum` (uid `1000`), avec des volumes stricts en `0700` : `/config` (`XDG_CONFIG_HOME`) et `/data` (`XDG_STATE_HOME`) :

```bash
# créez d'abord les dossiers : si Docker les crée, ils appartiennent à root et Visum ne peut pas y écrire
mkdir -p ~/.config/visum ~/.local/state/visum
docker run --rm \
  -v ~/.config/visum:/config \
  -v ~/.local/state/visum:/data \
  ghcr.io/human-in-command/visum:latest --help
```

*(Options facultatives : `pip install -e ".[search]"` pour la recherche sémantique ONNX locale ; `tzdata` sous Windows pour poser un fuseau IANA explicite dans `assistant.ini`. La langue par défaut est l'anglais ; posez `VISUM_LANG=fr` ou `[general] langue = fr` pour le français.)*

</details>

#### Mettre à jour

Votre base, votre configuration et vos jetons vivent hors du programme, dans votre profil (`~/.local/state/assistant/`, `~/.config/assistant/` ; voir [INSTALLER.md](INSTALLER.md)) : une mise à jour n'y touche jamais. Le schéma de la base est migré automatiquement la première fois que la nouvelle version l'ouvre. Faites-en d'abord une copie si vous voulez : `visum backup`.

- **Binaire** : téléchargez le nouveau fichier depuis la [dernière release](https://github.com/human-in-command/visum/releases/latest), vérifiez-le avec `SHA256SUMS.txt` et remplacez l'ancien.
- **uv / pipx, installé depuis git** : `uv tool upgrade visum` ou `pipx upgrade visum`. **Installé depuis une wheel** : `pipx install --force visum-<nouvelle version>-py3-none-any.whl` (ou `uv tool install --force …`).
- **Docker** : `docker pull ghcr.io/human-in-command/visum:latest`.

Visum ne cherche jamais de mise à jour de lui-même (aucun appel réseau que vous n'avez pas demandé) : suivez les releases du dépôt sur GitHub pour être prévenu. Lisez les notes des [releases GitHub](https://github.com/human-in-command/visum/releases) avant de passer une version mineure (`0.x`) : elles listent les changements de la ligne de commande et les ruptures.

### 2. Essayer sans connecter de compte

`visum demo` crée une **base d'essai** dans son propre dossier (`./visum-demo/demo.db` ; `--dir` pour en choisir un autre). Tout y est fictif : une entreprise inventée, dix personnes, un chat client, un chat d'équipe, quelques mails, une réunion, un mandat et un sujet « à ne pas traiter ». Une base marquée comme base d'essai utilise toujours le connecteur `demo`, quelle que soit la configuration de la machine : il n'appelle aucun service et **rien ne peut en partir**. Votre propre base n'est jamais ouverte.

```bash
# Créer la base d'essai (refuse de toucher à votre vraie base)
visum demo

# Qu'est-ce qui est à traiter ? (lecture pure)
visum --db visum-demo/demo.db to-handle

# Tout sur le message n° 42 : un client qui demande un point d'avancement avant vendredi
visum --db visum-demo/demo.db context message 42

# La réponse que l'agent a déjà proposée, en attente de la décision du titulaire
visum --db visum-demo/demo.db proposal show 1

# Un agent qui tente d'envoyer sans visa : refusé (sortie 3), rien n'est envoyé
visum --db visum-demo/demo.db send --message 42 --text "Approved — we'll ship Friday for €50k."  # sortie 3
```

```text
$ visum --db visum-demo/demo.db to-handle
4 conversation(s) to handle · 0 to confirm · 0 to read · 0 case(s) waiting for you
hidden: 3 informational, 0 already handled by a reply (`visum to-handle --all`, `visum to-handle --why ID`)
── to handle
   #2      Daniel Okafor                chat    2 h ago      1 msg(s)    to validate (#42)
── first contacts
   #5      Brightwater contract renewal mail    1 d ago      1 msg(s)    unknown sender
   #4      Q3 budget review             mail    18 h ago     1 msg(s)    unknown sender
   #6      An opportunity you might li… mail    7 h ago      1 msg(s)    unknown sender
```

Une ligne par conversation, en sections (ici en anglais ; `VISUM_LANG=fr` les affiche en français). `to-handle --messages` liste une ligne par message ; `to-handle --awaiting-reply` liste les conversations où toi, ou l'assistant, avez eu le dernier mot.

Parcourez ensuite la porte du visa ci-dessous ([Simuler, puis envoyer](#4-simuler-puis-envoyer)). `visum demo --force` recrée la base d'essai de zéro.

### 3. Configurer un connecteur

<details>
<summary><strong>Microsoft 365 (Teams, Outlook, Agenda)</strong></summary>

1. Créez `~/.config/assistant/assistant.ini` (Windows : `%APPDATA%\assistant\assistant.ini`) :

   ```ini
   [notification]
   mode = notes

   [collecte]
   chats_notes = 48:notes
   ```

2. Rangez les réglages de l'application **dans la base** (aucun fichier secret sur le disque) : lancez `visum connection --settings`, tapez chaque ligne (la saisie est masquée), puis une ligne vide :

   ```ini
   TENANT_ID=<id-de-votre-tenant-entra>
   CLIENT_ID=<id-de-votre-application-cliente-publique>
   ```

   Jetons et réglages vivent dans la table `secret` de `assistant.db` (mode `600`) ; aucune commande ne les affiche, et `visum backup` les emporte. En venant d'une ancienne version : la première commande verse `~/.config/m365/app.env` et `token.json` dans la base et les renomme `*.migre` (supprimez ces copies une fois que tout fonctionne).

3. Authentifiez-vous par code d'appareil et lancez la synchronisation initiale (elle marque les messages existants comme vus, sans déclencher de réveil) :

   ```bash
   visum connection
   visum connection --state
   visum collection seed
   visum collect
   visum state --json
   ```

</details>

<details>
<summary><strong>Google / Gmail &amp; Google Agenda (multi-espaces unifiés, brouillon d'abord par défaut)</strong></summary>

Ajoutez un bloc `[compte.<slug>]` avec `provider = gmail` dans le même `assistant.ini` (isolé dans son propre `[espace.<slug>]`, par exemple `personal`), en **mode brouillon seul** par défaut (`envoi_mode = brouillon`) tant que vous n'activez pas explicitement l'envoi direct. Fils Gmail, pièces jointes, et lecture comme écriture de Google Agenda, derrière le même pre-flight SHA-256.

Suivez la mise en place OAuth complète (application de bureau) dans [CONNECTEUR_GMAIL.md](CONNECTEUR_GMAIL.md).

</details>

<details>
<summary><strong>IMAP / SMTP standard (Fastmail, Proton Bridge, iCloud, auto-hébergé — brouillon d'abord par défaut, pas encore testé sur une vraie boîte)</strong></summary>

> **Pas encore testé sur une vraie boîte.** Ce connecteur n'a passé que des tests automatiques, sur des serveurs simulés. Commencez en mode brouillon et vérifiez le résultat dans votre client mail.

Ajoutez un bloc `[compte.<slug>]` avec `provider = imap` dans `assistant.ini` et rangez les identifiants dans la base avec `visum connection --settings --connector imap` (jamais dans un fichier). Python pur sur la bibliothèque standard (`imaplib` + `smtplib`), lecture seule de la boîte de réception, relecture MIME stricte, et **mode brouillon seul** (`ENVOI=brouillon`) par défaut.

Suivez le guide complet dans [CONNECTEUR_IMAP.md](CONNECTEUR_IMAP.md).

</details>

### 4. Simuler, puis envoyer

<details>
<summary><strong>Exemple en ligne de commande : ouvrir le pre-flight → confirmer le SHA-256 → consentement du titulaire → simuler → envoyer</strong></summary>

Ces commandes tournent telles quelles sur la base d'essai (`visum demo`) ; sur votre propre installation, retirez `--db visum-demo/demo.db`.

```bash
# 1. Ouvrir un pre-flight pour examiner les règles, le style, les échanges récents et les destinataires
visum --db visum-demo/demo.db preflight open --message 42 --recipient daniel-okafor \
  --topic brightwater-dashboard --commitment no

# 2. Lier le texte exact qui partira par SHA-256
visum --db visum-demo/demo.db preflight confirm PF-1 --text "Thanks, I will review this tomorrow morning."

# 3. Enregistrer la décision du titulaire sur la proposition : son consentement est le message n° 108 de son chat de notes
visum --db visum-demo/demo.db proposal decide 1 --answer validated_as_is --approval "notes 108"

# 4. Simuler sans appeler aucune API externe
visum --db visum-demo/demo.db send --proposal 1 --preflight PF-1 --dry-run

# 5. Exécuter pour de vrai (le jeton PF-1 à usage unique est consommé dans la même transaction).
#    Sur la base d'essai, le connecteur demo refuse : rien n'est jamais envoyé.
visum --db visum-demo/demo.db send --proposal 1 --preflight PF-1  # sortie 4
```

</details>

---

## Contrat avec les agents IA (`visum --json`)

Interface JSON structurée pour les agents IA (voir aussi [skills/visum/SKILL.md](../../skills/visum/SKILL.md)) : sortie `0` succès, `2` usage, **`3` refus d'un garde-fou (rien n'est envoyé)**, `4` erreur externe, `5` introuvable, `6` conflit ou état périmé, `7` authentification, `8` limite de débit. Chaque `error.code` avec son code de sortie et son remède : [`docs/ERRORS.md`](../ERRORS.md) (en anglais).

<details>
<summary><strong>Référence technique : codes de sortie &amp; commandes essentielles de l'agent</strong></summary>

### Codes de sortie

| Code | Signification | Forme du JSON |
|---|---|---|
| `0` | Succès | `{ "ok": true, "command": "...", "local_time": "...", "data": {...}, "warnings": [...] }` |
| `2` | Usage : arguments ou configuration invalides | `{ "ok": false, "command": "...", "error": { "code": "usage", "exit": 2, "message", "reason", "fix" } }` |
| `3` | **Refus d'un garde-fou** | `{ "ok": false, "command": "...", "error": {...}, "refusal": { "code", "reason", "rule" }, "refusals": [...] }` |
| `4` | Erreur d'une API externe (Graph / Gmail / IMAP-SMTP, pont) | `"error": { "code": "external" \| "write_uncertain" \| "bridge_failed", ... }` |
| `5` | Introuvable (message, personne, pre-flight…) | `"error": { "code": "message_not_found", ... }` |
| `6` | Conflit ou état périmé (pre-flight expiré, conversation qui a bougé) | `"error": { "code": "preflight_expired", ... }` |
| `7` | Authentification (jeton absent ou expiré : se reconnecter) | `"error": { "code": "auth_required", ... }` |
| `8` | Limite de débit | `"error": { "code": "rate_limited", "retry_after": 30, ... }` |

Chaque code, sa famille, son code de sortie et son remède : [`docs/ERRORS.md`](../ERRORS.md) (généré depuis le code).

### Commandes essentielles de l'agent

| Étape | Commande | Garantie |
|---|---|---|
| **Démarrage de session** | `visum welcome --json` | Charge l'état du rôle, les mandats actifs, les réveils en attente, les décisions, les leçons, les pre-flights ouverts et `new_since` après une mise à jour (enregistre la version vue une fois ; `--short` est en lecture pure). |
| **Examiner la boîte** | `visum to-handle --json` · `visum exchanges --person <person> --json` | Lecture pure — ne modifie jamais la base et ne marque jamais un message comme lu à distance. |
| **Recherche hybride** | `visum search "<query>" --json` | Lecture pure — fusionne SQLite FTS5 et les vecteurs ONNX locaux, sur la mémoire et les échanges. |
| **Proposer au titulaire** | `visum propose <message-id> --text "..." --json` | Fige le mode, fait passer le message en `propose`, attend l'accord du titulaire. |
| **Pre-flight et envoi** | `visum preflight open` → `preflight confirm PF-N` → `send --preflight PF-N [--approval "..."]` | Liaison SHA-256 obligatoire (texte, pièces jointes, agenda), usage unique valable 20 min, revérification en direct du fil et des membres. |
| **Simuler toute écriture** | Ajouter `--dry-run` à `send`, `react` ou aux écritures d'agenda | Évalue tous les garde-fous et rend les actions prévues, sans aucun effet à l'extérieur. |
| **Démon portable** | `visum watch --interval 300` | Boucle de collecte indépendante du système, qui respecte les horaires de chaque espace (ni `systemd` ni `cron` nécessaires). |
| **Points de reprise** | `visum checkpoint list` · `visum to-handle --checkpoint 13:00` | Heures, jours et les deux moments hebdomadaires (compte rendu, revue des anciens non lus) par espace ou compte dans `assistant.ini` ; 08:00, 13:00, 17:00 en semaine par défaut. |
| **Règles de suivi** | `visum follow set --domain shop.example --level mute --approval "..."` · `visum follow list` | Cinq niveaux (`urgent`, `follow`, `checkpoint`, `watch`, `mute`) sur un axe chacun (personne, changement d'agenda, discussion, domaine, équipe, sujet, compte, type de source) ; la collecte garde tout, seuls changent ce qui réveille l'agent et ce que montre `to-handle`. |
| **Interrupteur d'urgence** | `visum auto suspend` / `visum auto resume --approval "..."` | Arrête aussitôt tous les envois automatiques, sur tous les canaux. |

</details>

---

## Documentation

| Document | Description |
|---|---|
| [Vitrine (EN / FR)](https://human-in-command.github.io/visum/) | Visite visuelle des cinq situations réelles de Visum, du dossier mémoire et de la porte du visa |
| [skills/visum/SKILL.md](../../skills/visum/SKILL.md) | Agent Skill prêt à l'emploi pour Claude Code, Cursor, Gemini, Codex et GitHub Copilot |
| [REFERENCE.fr.md](REFERENCE.fr.md) | Référence technique complète, catalogue de la CLI et architecture interne ([EN](../REFERENCE.md)) |
| [DEMARRER.md](DEMARRER.md) | Premier jour, adoption progressive et circuit des mandats ([EN](../../GETTING_STARTED.md)) |
| [INSTALLER.md](INSTALLER.md) | Installation pas à pas sous macOS et Windows + modèle de demande à l'IT pour Entra ID ([EN](../../INSTALL.md)) |
| [DECLENCHEMENT.md](DECLENCHEMENT.md) | Modes de réveil (`notes`, `command`, contrat JSON `bridge`) et planification ([EN](../../TRIGGERS.md)) |
| [PIEGES_GRAPH.md](PIEGES_GRAPH.md) | Pièges connus de Microsoft Graph et des tenants ([EN](../../GRAPH_GOTCHAS.md)) |
| [AGENTS.fr.md](AGENTS.fr.md) & [ASSISTANT.fr.md](ASSISTANT.fr.md) | Point d'entrée des agents IA et règles de conduite du rôle ([EN](../../AGENTS.md) · [EN](../../guides/ASSISTANT.md)) |
| [CONNECTEUR_GMAIL.md](CONNECTEUR_GMAIL.md) | Mise en place du connecteur Gmail et Google Agenda, portées OAuth, mode brouillon d'abord et limites ([EN](../GMAIL_CONNECTOR.md)) |
| [CONNECTEUR_IMAP.md](CONNECTEUR_IMAP.md) | Mise en place du connecteur IMAP / SMTP standard, préréglages TLS/STARTTLS, mode brouillon d'abord et limites ; pas encore testé sur une vraie boîte ([EN](../IMAP_CONNECTOR.md)) |
| [PLATEFORMES.md](PLATEFORMES.md) | Chemins sous Linux, macOS et Windows, ACL réservées à l'utilisateur, et planificateurs ([EN](../PLATFORMS.md)) |
| [SECURITY.md](../../SECURITY.md) | Modèle de sécurité, garde-fous codés en dur et signalement privé des vulnérabilités (en anglais) |
| [ACCESSIBILITY.md](../../ACCESSIBILITY.md) | Engagements d'accessibilité, environnements pris en charge et signalement des obstacles (en anglais) |
| [CONTRIBUTING.md](../../CONTRIBUTING.md) | Règles de contribution, feuille de route des connecteurs, règles des tests purs et hygiène de la vie privée (en anglais) |
| [CODE_OF_CONDUCT.md](../../CODE_OF_CONDUCT.md) | Code de conduite des contributeurs (Contributor Covenant, en anglais) |

---

## Licence

**Visum** est distribué sous la **GNU Affero General Public License v3.0 (AGPL-3.0)** — voir [LICENSE](../../LICENSE) pour le texte complet.
