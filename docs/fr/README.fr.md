<p align="center">
  <img src="../assets/visum-banner-fr.png" alt="Visum connaît vos échanges. Rien ne part sans vous." width="100%">
</p>

<p align="center">
  <a href="https://github.com/human-in-command/visum/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/human-in-command/visum/ci.yml?branch=main&label=CI&style=flat-square&color=8f6f33" alt="État de la CI"></a>
  <a href="../../LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-8f6f33?style=flat-square" alt="Licence AGPL-3.0"></a>
  <img src="https://img.shields.io/badge/python-3.12%2B-141618?style=flat-square" alt="Python 3.12+">
  <img src="https://img.shields.io/badge/core%20deps-stdlib%20only-141618?style=flat-square" alt="Aucune dépendance externe dans le cœur">
  <a href="https://human-in-command.github.io/visum/"><img src="https://img.shields.io/badge/showcase-GitHub%20Pages-8f6f33?style=flat-square" alt="Vitrine interactive"></a>
</p>

<p align="center">
  <strong>Mémoire relationnelle SQLite locale</strong> et <strong>visa appliqué en code (<code>exit 3</code>)</strong> pour les mails, Teams et l'agenda de votre agent IA.<br>
  Compatible avec Claude Code, Codex, Gemini, Cursor, GitHub Copilot et les modèles locaux (Ollama, vLLM).
</p>

<p align="center">
  <a href="https://human-in-command.github.io/visum/"><strong>Vitrine (EN / FR)</strong></a> ·
  <a href="REFERENCE.fr.md">Référence technique complète</a> ·
  <a href="../../README.md">English version</a>
</p>

<p align="center">
  <img src="../assets/visum-demo-fr.svg" alt="Trois questions posées à un agent IA relié à Visum. Qu'est-ce qu'il me reste ? Quatre choses, en commençant par Daniel. Où on en est avec Brightwater ? Le tableau de bord avance, le contrat vous attend. Prépare ma réunion et ma réponse à Daniel : l'agent rédige une réponse, et rien ne part avant votre accord." width="100%">
</p>

> **Visum permet à un agent IA de gérer vos messages, sans lui laisser les clés.** Il se souvient, il conseille et il fait respecter ce qui a été décidé. Il ne décide jamais à votre place. → [Notre vision, en six principes](VISION.fr.md)

---

## Ce que vous pouvez demander

Visum relie l'agent que vous utilisez déjà à vos mails, à Teams et à votre agenda. Vous demandez avec vos mots :

- **« Qu'est-ce qu'il me reste ? »** Qui attend une réponse, quels brouillons vous attendent, à quelles invitations vous n'avez pas répondu. (`visum brief --today`)
- **« Où on en est avec Brightwater ? »** Ce qui s'est dit par mail et par messagerie, et les réunions autour. (`visum brief --about Brightwater`)
- **« Prépare ma réunion. »** Qui sera là, vos derniers échanges, ce qui reste ouvert. (`visum brief --meeting 1`)

Votre agent lit et rédige. Visum ne contient pas d'IA : il répond, il prévient, il retient.

---

## Commencer

### Installer

#### Binaire autonome (sans Python — Linux, macOS Apple Silicon, Windows)

Téléchargez l'exécutable de votre système depuis la [dernière release GitHub](https://github.com/human-in-command/visum/releases/latest) (`visum-linux-x86_64`, `visum-macos-arm64` ou `visum-windows-x86_64.exe`), vérifiez `SHA256SUMS.txt`, puis lancez :

```bash
sha256sum -c SHA256SUMS.txt --ignore-missing   # macOS : shasum -a 256 -c SHA256SUMS.txt --ignore-missing
chmod +x visum-linux-x86_64
mv visum-linux-x86_64 ~/.local/bin/visum      # ou n'importe où dans votre PATH
visum --version
visum demo                                    # essai avec des données inventées, sans compte
```

Les binaires ne sont pas encore signés. Sous macOS, si Gatekeeper bloque le fichier après la vérification de sa somme de contrôle : `xattr -d com.apple.quarantine visum-macos-arm64`. Sous Windows, SmartScreen peut demander une confirmation (« Informations complémentaires » → « Exécuter quand même »). Une fois un compte branché, `visum watch --interval 300` lance la collecte en arrière-plan sur n'importe quel système.

Ou installez avec Python 3.12+ :

```bash
pipx install "git+https://github.com/human-in-command/visum.git"
```

<details>
<summary><strong>Autres méthodes d'installation : <code>uv</code>, wheel de release, sources, Docker</strong></summary>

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

### Essayer la démo

Aucun compte nécessaire. Tout y est inventé, en anglais, et rien ne peut en partir.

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

**La preuve en une commande (`exit 3`, zéro appel réseau) :** quand un agent tente d'envoyer sans votre accord, Visum refuse en code et renvoie toutes les règles enfreintes dans `refusals[]` ([tous les codes d'erreur](../ERRORS.md)) :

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

Et voici ce que lit votre agent pour « Qu'est-ce qu'il me reste ? » (raccourci ; les dates suivent le jour où vous créez la démo ; `VISUM_LANG=fr` met les titres en français) :

```text
── To settle today
   ! invitation without an answer: Brightwater dashboard review, 12/12 09:30 (meeting 1)
── Open points
   Daniel Okafor · to_validate
     #42 Daniel Okafor, 11/12 06:30 : Hi Alex, could you send me a short status update on the Brightwater dashboard before Friday? Our board meets on Monday.
     → draft 1 waiting
   Brightwater contract renewal · to_handle
     #48 Elena Petrova, 10/12 08:30 : Please find the renewal draft attached. Could you confirm the service levels on page 4?
   Q3 budget review · to_handle
     #46 Hannah Becker, 10/12 12:30 : Alex, please send me your delivery forecast for Q3 by Thursday. Numbers only, I will consolidate.
```

`visum demo --dir` choisit un autre dossier ; `visum demo --force` recommence la démo. Votre propre base n'est jamais ouverte.

### Brancher vos comptes

Ouvrez celui que vous utilisez. Le travail et le personnel peuvent cohabiter, bien séparés.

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

### Le dire à votre agent

Donnez à votre agent [skills/visum/SKILL.md](../../skills/visum/SKILL.md) : un fichier qui lui apprend à se servir de Visum. Cela marche avec Claude Code, Codex, Gemini, Cursor, GitHub Copilot, les modèles locaux (Ollama, vLLM) et tout agent capable de lancer une commande.

**Pas un énième pack de skills qui alourdit vos prompts :** votre agent reste concentré sur son objectif métier au lieu de mémoriser ce qu'il a le droit de faire. C'est la plateforme — configurable par vous (mandats, règles, espaces), jamais figée en dur — qui ne lui laisse faire que ce que vous autorisez.

### Mettre à jour

Votre base, votre configuration et vos jetons vivent hors du programme, dans votre profil (`~/.local/state/assistant/`, `~/.config/assistant/` ; voir [INSTALLER.md](INSTALLER.md)) : une mise à jour n'y touche jamais. Le schéma de la base est migré automatiquement la première fois que la nouvelle version l'ouvre. Faites-en d'abord une copie si vous voulez : `visum backup`.

- **Binaire** : téléchargez le nouveau fichier depuis la [dernière release](https://github.com/human-in-command/visum/releases/latest), vérifiez-le avec `SHA256SUMS.txt` et remplacez l'ancien.
- **uv / pipx, installé depuis git** : `uv tool upgrade visum` ou `pipx upgrade visum`. **Installé depuis une wheel** : `pipx install --force visum-<nouvelle version>-py3-none-any.whl` (ou `uv tool install --force …`).
- **Docker** : `docker pull ghcr.io/human-in-command/visum:latest`.

Visum ne cherche jamais de mise à jour de lui-même (aucun appel réseau que vous n'avez pas demandé) : suivez les releases du dépôt sur GitHub pour être prévenu. Lisez les notes des [releases GitHub](https://github.com/human-in-command/visum/releases) avant de passer une version mineure (`0.x`) : elles listent les changements de la ligne de commande et les ruptures.

---

## Ce qu'il fait pour vous

Votre agent peut oublier de demander. Même alors, vous pouvez compter sur Visum.

### Visum répond

Votre agent demande qui est Daniel, ce que vous vous êtes dit, comment vous lui écrivez. Visum le sait : soutenu avec un client, une ligne avec un collègue. Quand vous corrigez un brouillon, votre agent peut proposer une règle ; elle compte une fois que vous l'avez approuvée.

### Visum prévient

Daniel écrit : Visum réveille votre agent et lui dit déjà qui c'est, ce qui s'est dit et les règles que vous avez posées. Quand plusieurs messages se suivent, il attend le dernier. Une lettre d'information arrive : silence, mais vous pourrez la retrouver. Vous choisissez qui compte, personne par personne ou groupe par groupe.

### Visum retient

Votre agent veut envoyer : le message attend votre accord. Visum vérifie ensuite que les mots sont ceux que vous avez approuvés, que personne d'imprévu n'a rejoint la discussion et que personne n'a répondu entre-temps. Si quelque chose a changé, il refuse. Le détail est dans [Comment part un message](#comment-part-un-message).

### Plus de liberté, un contact à la fois

Au début, chaque message vous attend. Ensuite, vous choisissez à qui votre agent peut répondre seul, et sur quoi. Il n'ouvre jamais une conversation seul : un message automatique répond toujours à quelqu'un. Les mails attendent toujours votre accord. `visum auto suspend` arrête tous les envois automatiques.

<p align="center">
  <img src="../assets/visum-earned-autonomy-fr.png" alt="Au début, chaque message vous attend. Puis vous corrigez, et Visum garde les règles que vous approuvez. Quand vous voulez, votre agent répond seul, à une personne, sur un sujet." width="100%">
</p>

---

## Sous le capot

<p align="center">
  <img src="../assets/visum-overview-diagram-fr.png" alt="Visum lit vos messages et retient qui sont les gens, ce qui s'est dit, votre ton et ce que vous permettez. Votre agent IA demande et rédige ; Visum envoie avec votre visa." width="100%">
</p>

### Comment part un message

<p align="center">
  <img src="../assets/visum-preflight-flow-fr.png" alt="Votre agent demande, le texte est scellé, vous dites oui, Visum vérifie encore. Le message part une fois, ou Visum le refuse." width="100%">
</p>

Toute écriture vers l'extérieur — message, réaction, mail ou changement d'agenda — doit franchir une **porte cryptographique en trois temps**, appliquée en Python pur :

1. **Ouvrir le pre-flight** — déclare le canal, les destinataires, le sujet, et si le message engage le titulaire (`--commitment yes|no`). Visum résout la matrice d'action (`never`, `propose` ou `auto`), charge les mandats actifs, le style d'écriture validé, les échanges récents tous canaux confondus, et photographie le fil et les membres du groupe.
2. **Confirmer et sceller (SHA-256)** — calcule et verrouille l'**empreinte SHA-256** du texte exact qui partira (usage unique, valable 20 minutes), bloque les brouillons cassés (`content_blocked`, `exit 3` : variables `{name}` non remplies ou échappements `\n` bruts) et les pièces jointes interdites (`attachment_forbidden`, `exit 3` : `~/.ssh`, `.env`, liens symboliques, noms de secrets), exécute un **détecteur bayésien anti-*Claude-speak* sans LLM** ([`tone_check`](../../assistant/noyau/tone.py) — alerte non bloquante, 100 % locale, zéro appel cloud), et refuse s'il reste une alerte bloquante ou un engagement non autorisé.
3. **Exécuter, avec revérification en direct** — avant de toucher la moindre API externe, Visum vérifie :
   - la **correspondance SHA-256** octet par octet (toute retouche silencieuse après l'accord est refusée, `exit 3`),
   - l'**accord du titulaire** (`--approval`) : déclaratif par défaut (`[approval] verify = none`), ou vérifié en code sur un vrai message écrit par le titulaire (`[approval] verify = notes | bridge`),
   - le **fil en direct** (`discussion_a_bouge`, `exit 6` : refus si quelqu'un a répondu pendant que l'agent rédigeait),
   - les **membres du groupe en direct** (refus si un participant inattendu a rejoint la discussion),
   - l'**interrupteur d'urgence** (`visum auto suspend` arrête aussitôt tous les envois automatiques).

**Modèle de menace à deux niveaux :** avec `[approval] verify = none` (le défaut), Visum protège contre les erreurs (texte scellé, destinataires, fil qui a bougé, envoi unique), pas contre un agent compromis. Activez `[approval] verify = notes | bridge` pour vous défendre contre un agent compromis ou détourné par injection de prompt (voir [L'accord du titulaire](REFERENCE.fr.md#laccord-du-titulaire---approval)).

<details>
<summary><strong>Trace technique : séquence du pre-flight (Mermaid)</strong></summary>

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

### Ce qu'il retient

Tout vit dans une seule base SQLite privée (`0600` sous POSIX, ACL réservées au SID de l'utilisateur sous Windows), avec un magasin relationnel structuré prêt dès l'installation :

| Table du magasin relationnel | Ce qu'elle contient, et pourquoi c'est utile |
|---|---|
| **Personnes et alias** | Les contacts sur tous les canaux, rôles, relations, et le rapprochement d'une même identité d'un canal à l'autre |
| **Faits vérifiés** | Les faits établis, distingués des hypothèses non vérifiées, signalées avant d'entrer dans un brouillon |
| **Styles d'écriture par interlocuteur** | Des règles de ton validées pour chaque personne, pour que chaque brouillon vous ressemble |
| **Échanges passés** | L'historique des messages, tous canaux confondus, indexé par FTS5 et des vecteurs ONNX locaux |
| **Engagements et règles** | Les engagements pris dans les messages, et les règles que l'agent doit retenir, rendues quand elles comptent |
| **Mandats actifs** | Des règles d'autonomie bornées (`canal × interlocuteur × sujet`), avec ou sans pouvoir d'engagement |

- **Rappels proactifs pour enrichir le contexte** : Visum détecte de lui-même les signaux d'apprentissage (un nouveau contact fréquent, un style d'écriture manquant, une relation non renseignée) et propose quoi ajouter.
- **Regroupement des rafales et fenêtres réactives** : les messages de chat envoyés en rafale sont regroupés jusqu'à ce que la conversation se calme, pour que votre agent ne soit pas réveillé à chaque message partiel.

### Comment il cherche

Retrouvez une promesse, une relance ou un échange enfoui d'il y a six mois — par mot exact **ou** par le sens :
- Fusionne la recherche lexicale **SQLite FTS5** et des **plongements vectoriels ONNX calculés localement**,
- Tourne **hors ligne** sur votre machine (aucune base vectorielle externe, aucune API dans le cloud),
- **Masque automatiquement les secrets** avant l'indexation, pour que jetons et identifiants ne fuient jamais dans les résultats.

### À quoi il se branche

- **Changez de modèle d'IA quand vous voulez, en gardant votre mémoire et vos règles** : fonctionne avec **Claude Code**, **Cursor**, **GitHub Copilot**, **Gemini**, **Codex**, les modèles locaux (**Ollama**, **vLLM**) ou tout agent capable d'appeler une CLI.
- **Les canaux** : **Microsoft 365** (Teams 1-à-1, groupes, chat de notes et canaux d'équipe en lecture seule, mails Outlook, agenda, réactions, pièces jointes), **Google / Gmail et Agenda** (fils, recherche, plusieurs agendas, **brouillon d'abord par défaut**) et **IMAP / SMTP standard** (Fastmail, Proton Bridge, iCloud, auto-hébergé, **brouillon d'abord par défaut**, *pas encore testé sur une vraie boîte*) sont livrés dès aujourd'hui, en Python pur sur la bibliothèque standard.
- **Feuille de route ouverte des connecteurs** : la couche modulaire des connecteurs rend simple l'ajout de nouveaux canaux — **Slack**, **WhatsApp**, **Telegram**, **Discord** et un **wrapper de serveur MCP** sont ouverts aux contributions. Voir [CONTRIBUTING.md](../../CONTRIBUTING.md).

### Où il tourne

<p align="center">
  <img src="../assets/visum-architecture-fr.png" alt="Votre agent IA lance Visum. Visum et son fichier SQLite sont sur votre machine ; Visum lit Microsoft 365 et Gmail, et envoie avec votre visa." width="100%">
</p>

- **Un cœur sans port et sans LLM** : aucun port TCP ouvert, aucun serveur web en arrière-plan, aucun poids de modèle dans le cœur. Un binaire autonome, ou la seule bibliothèque standard de Python 3.12+ avec SQLite (les contributeurs qui participent à la migration incrémentale vers Go décrite dans [ADR 0002](../adr/0002-go-incremental-migration.md) ont besoin de Python 3.12+ et Go 1.24+ ; les utilisateurs n'ont pas besoin de Go).
- **Des espaces strictement cloisonnés** : gardez vos espaces professionnel et personnel (`work`, `personal`, `other`) hermétiquement séparés dans une même base, chacun avec ses comptes, ses horaires et son interrupteur de pause (`actif = 0`).
- **Un démon portable et les planificateurs natifs** : lancez `visum watch` n'importe où sans configurer de planificateur, ou utilisez les modèles natifs pour **Linux** (`systemd --user`), **macOS** (`launchd`) et **Windows** (Planificateur de tâches). Voir [PLATEFORMES.md](PLATEFORMES.md).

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
| **Démarrage de session** | `visum welcome --json` | Charge l'état du rôle, les mandats actifs, les réveils en attente, les règles, les pre-flights ouverts et `new_since` après une mise à jour (enregistre la version vue une fois ; `--short` est en lecture pure). |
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
| [Vitrine (EN / FR)](https://human-in-command.github.io/visum/) | Une matinée avec Visum, en trois questions |
| [skills/visum/SKILL.md](../../skills/visum/SKILL.md) | Agent Skill prêt à l'emploi pour Claude Code, Cursor, Gemini, Codex, GitHub Copilot et les modèles locaux (Ollama, vLLM) |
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
