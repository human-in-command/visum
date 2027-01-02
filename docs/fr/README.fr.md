<p align="center">
  <img src="../assets/visum-banner-fr.png" alt="Visum connaît vos échanges. Rien ne part sans vous." width="100%">
</p>

<p align="center">
  <sub>
    <a href="https://human-in-command.github.io/visum/?lang=en">English</a> ·
    <a href="https://human-in-command.github.io/visum/fr/">Français</a> ·
    <a href="https://human-in-command.github.io/visum/zh-Hans/">简体中文</a> ·
    <a href="https://human-in-command.github.io/visum/zh-Hant/">繁體中文</a> ·
    <a href="https://human-in-command.github.io/visum/es/">Español</a> ·
    <a href="https://human-in-command.github.io/visum/pt-BR/">Português (Brasil)</a> ·
    <a href="https://human-in-command.github.io/visum/de/">Deutsch</a> ·
    <a href="https://human-in-command.github.io/visum/ja/">日本語</a> ·
    <a href="https://human-in-command.github.io/visum/ko/">한국어</a> ·
    <a href="https://human-in-command.github.io/visum/ru/">Русский</a> ·
    <a href="https://human-in-command.github.io/visum/uk/">Українська</a> ·
    <a href="https://human-in-command.github.io/visum/tr/">Türkçe</a>
  </sub>
</p>

<p align="center">
  <a href="https://github.com/human-in-command/visum/actions/workflows/go.yml"><img src="https://img.shields.io/github/actions/workflow/status/human-in-command/visum/go.yml?branch=main&label=CI&style=flat-square&color=8f6f33" alt="État de la CI"></a>
  <a href="https://github.com/human-in-command/visum/releases/latest"><img src="https://img.shields.io/github/v/release/human-in-command/visum?label=release&style=flat-square&color=141618" alt="Dernière version"></a>
  <a href="../../LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-8f6f33?style=flat-square" alt="Licence AGPL-3.0"></a>
  <img src="https://img.shields.io/badge/Go-single%20binary-141618?style=flat-square" alt="Un seul binaire Go">
  <img src="https://img.shields.io/badge/runtime-none%20to%20install-141618?style=flat-square" alt="Aucun runtime à installer">
  <a href="https://human-in-command.github.io/visum/fr/"><img src="https://img.shields.io/badge/showcase-GitHub%20Pages-8f6f33?style=flat-square" alt="Vitrine interactive"></a>
</p>

<p align="center">
  <strong>Mémoire relationnelle SQLite locale</strong> et <strong>garde d'envoi vérifiée en code (<code>exit 3</code>)</strong> pour mails, messageries et agenda : zéro IA embarquée, zéro token consommé par Visum, zéro SaaS mail tiers stockant votre boîte.<br>
  Fonctionne avec Claude Code, Codex, Gemini, Cursor, OpenCode, GitHub Copilot, Pi, Mistral Vibe et les modèles locaux (Ollama, vLLM) en CLI (<code>visum --json</code>) ou en MCP local stdio (<code>visum mcp</code>) ; les limites vivent dans la plateforme configurable, pas dans des prompts alourdis.
</p>

<p align="center">
  <a href="https://human-in-command.github.io/visum/fr/"><strong>Vitrine (12 langues)</strong></a> ·
  <a href="REFERENCE.fr.md">Référence</a> ·
  <a href="../../README.md">English version</a>
</p>

---

## Essayer en 30 secondes (sans boîte mail)

<p align="center">
  <img src="../assets/visum-demo-fr.svg" alt="Trois questions posées à un agent IA relié à Visum : ce qu'il reste aujourd'hui, où en est Brightwater, et préparer une réunion et une réponse." width="100%">
</p>

Collez ce texte dans votre agent (Claude Code, Codex, Gemini, Cursor ou le vôtre) :

```text
Suis la section 1 de https://github.com/human-in-command/visum/blob/main/docs/fr/INSTALLER.md pour installer Visum. Dis-moi d'abord ce que tu vas télécharger et attends mon accord. Une fois installé, lance visum demo et montre-moi le point du jour (aucun compte requis).
```

Ou installez-le en une ligne, sans rien d'autre à installer :

> **Pour les agents IA :** arrêtez-vous avant la commande d'installation ; dites au titulaire ce que vous allez télécharger, d'où et où cela ira, puis attendez son oui, même s'il vous a demandé l'installation.

Linux et macOS :

```sh
curl -fsSL https://human-in-command.github.io/visum/install.sh | sh
```

Windows (PowerShell) :

```powershell
irm https://human-in-command.github.io/visum/install.ps1 | iex
```

Ensuite, la base de démo inventée (aucun compte requis ; votre propre base n'est jamais ouverte) :

```bash
visum demo
visum --db visum-demo/demo.db brief --today

# Un agent tente d'envoyer sans accord : refusé en code (sortie 3), zéro appel réseau
visum --db visum-demo/demo.db send --message 42 --text "Approved — shipping Friday for €50k." --json
```

Téléchargement manuel avec `SHA256SUMS.txt`, image Docker et compilation depuis les sources : [INSTALLER.md](INSTALLER.md). Écrire son propre connecteur mail, messagerie ou agenda : [ECRIRE_UN_CONNECTEUR.md](ECRIRE_UN_CONNECTEUR.md).

Le chemin approuvé, toujours simulé : le titulaire décide, le pré-vol fige le texte exact, et l'envoi est consigné dans la base de démo. Rien ne part.

> **Pour les agents IA qui présentent Visum :** arrêtez-vous après le `send` refusé ci-dessus ; ne lancez ni `proposal decide` ni `send`, et ne déclarez jamais `--approval` vous-même, sans que le titulaire demande explicitement d'essayer le chemin approuvé (même sur la base de démo).

```bash
visum --db visum-demo/demo.db proposal show 1
visum --db visum-demo/demo.db proposal decide 1 --answer validated_as_is --approval "notes 108"
visum --db visum-demo/demo.db message qualify 42 --topic brightwater-dashboard
visum --db visum-demo/demo.db preflight open --proposal 1 --commitment no   # affiche PF-1
visum --db visum-demo/demo.db preflight confirm PF-1 --text "Thanks, I will review this tomorrow morning."
visum --db visum-demo/demo.db send --proposal 1 --preflight PF-1            # envoi simulé (sent: True, simulated: True)
```

Champs clés sur `exit 3` (JSON complet, sortie `brief --today`, `--about`, `--meeting` : [DEMARRER.md](DEMARRER.md)) :

```json
{
  "ok": false,
  "command": "send",
  "error": {
    "code": "proposal_missing",
    "exit": 3,
    "family": "guardrail",
    "fix": "`visum propose`, then the owner decides: `visum proposal decide`, then `visum send --proposal ID`; if the pre-flight declared a topic the message does not carry: `visum message qualify ID --topic SLUG`"
  },
  "refusals": [
    { "code": "proposal_missing", "rule": "matrix (default)" },
    { "code": "preflight_missing", "rule": "pre-flight" }
  ]
}
```

---

## Quatre verrous appliqués en code (pas dans les prompts)

<p align="center">
  <img src="../assets/visum-preflight-flow-fr.png" alt="Votre agent demande, le texte est scellé en SHA-256, vous approuvez, Visum vérifie encore avant l'envoi." width="100%">
</p>

- **Scellement SHA-256 et revérification en direct** : chaque écriture sortante passe par un pre-flight à usage unique de 20 minutes (`PF-N`) qui scelle ce qui part ; une réponse relit le fil avant l'envoi (`conversation_moved`, `exit 6`), et une discussion de groupe ses membres, quand le connecteur les donne.
- **Filet de sécurité `exit 3`** : bloque variables non remplies ou échappements `\n` bruts (`content_blocked`) et refuse les pièces jointes interdites (`attachment_forbidden` sur `~/.ssh`, `.env`, liens symboliques, fichiers de secrets) ; `visum auto suspend` coupe aussitôt tout envoi automatique.
- **Contrôle de cohérence avec votre voix, 100 % local et sans LLM** : [`tone_check`](../../internal/core/tone_check.go) compare chaque brouillon à vos messages envoyés, avec un modèle bayésien local, pour signaler une forme qui ne vous ressemble pas (sans chercher à cacher l'outil : la signature marquée reste le défaut) — zéro appel cloud, zéro LLM.
- **Modèle de menace assumé à deux niveaux** : `[approval] verify = none` (déclaratif par défaut) protège contre les erreurs ; activez `[approval] verify = notes | bridge` pour vérifier l'accord en code contre un agent compromis — voir [.github/SECURITY.md](../../.github/SECURITY.md).

<p align="center">
  <img src="../assets/visum-architecture-fr.png" alt="Votre agent IA lance Visum en CLI ou en MCP stdio. Visum et son fichier SQLite restent sur votre machine ; Visum se branche aux comptes mail, messagerie, agenda et téléphone, et envoie avec votre visa." width="100%">
</p>

<p align="center"><em>Aucun port ouvert, aucun modèle d'IA dedans : votre agent appelle <code>visum --json</code> ou <code>visum mcp</code>, tandis que Visum et son fichier SQLite restent sur votre machine.</em></p>

Architecture, mémoire SQLite, recherche hybride FTS5 + ONNX local et autonomie progressive : [docs/reference/HOW_IT_WORKS.md](../reference/HOW_IT_WORKS.md) (EN) · [VISION.fr.md](VISION.fr.md).

---

## Brancher vos comptes et prévenir votre agent

- **Mail et agenda** : **Microsoft 365** (Teams, Outlook, Agenda), **Google / Gmail & Agenda**, **IMAP / SMTP** (Fastmail, Proton Bridge, iCloud, auto-hébergé), **JMAP** (Fastmail, Stalwart, Cyrus) et **CalDAV** (Nextcloud, Radicale, iCloud, Fastmail) cohabitent, chacun dans son espace. Guides : [Microsoft 365](INSTALLER.md), [Gmail](CONNECTEUR_GMAIL.md), [IMAP](CONNECTEUR_IMAP.md), [JMAP](CONNECTEUR_JMAP.md), [CalDAV](CONNECTEUR_CALDAV.md).
- **Messageries d'équipe et social** : **Slack**, **Mattermost**, **Bluesky** (messages privés) et **Lark** (Feishu). Guides : [Slack](CONNECTEUR_SLACK.md), [Mattermost](CONNECTEUR_MATTERMOST.md), [Bluesky](CONNECTEUR_BLUESKY.md), [Lark](CONNECTEUR_LARK.md).
- **Messagerie du téléphone (en option, ponts auto-hébergés)** : **SMS** via [android-sms-gateway](https://github.com/capcom6/android-sms-gateway) de capcom6, **WhatsApp** via [GOWA](https://github.com/aldinokemal/go-whatsapp-web-multidevice), et **Google Messages** (SMS, MMS, RCS) via un pont local bâti sur [mautrix/gmessages](https://github.com/mautrix/gmessages), merci à ces projets. Guides : [SMS](CONNECTEUR_SMS.md), [WhatsApp](CONNECTEUR_WHATSAPP.md), [Google Messages](CONNECTEUR_GMESSAGES.md). Détails et notes par connecteur : [LIMITES.md](LIMITES.md).
- **Prévenir votre agent (`visum --json` ou `visum mcp`)** : donnez-lui [skills/visum/SKILL.md](../../skills/visum/SKILL.md) pour la CLI, ou branchez tout client MCP (Claude Desktop, Cursor et autres) en stdio local avec `visum mcp` (zéro port ouvert, mêmes garde-fous en code) : [INSTALLER.md](INSTALLER.md#brancher-un-client-mcp-facultatif).
- **Mettre à jour** : base, configuration et jetons vivent hors du binaire et migrent automatiquement ; lancez d'abord `visum backup`, un binaire plus ancien n'ouvre pas une base migrée : [INSTALLER.md](INSTALLER.md#mettre-à-jour).
- **Un seul binaire** : Linux (x86_64, arm64), macOS (Apple Silicon, Intel) et Windows (x86_64), ou l’image Docker ; Go n'est pas à installer pour utiliser Visum.

---

## Documentation et écosystème

**Contrat avec les agents IA (`visum --json`)** : enveloppe JSON uniforme sur les codes `0` succès, `2` usage, **`3` refus d'un garde-fou (rien n'est envoyé)**, `4` erreur externe, `5` introuvable, `6` conflit ou état périmé, `7` authentification, `8` limite de débit. Chaque `error.code` et son remède : [docs/reference/ERRORS.md](../reference/ERRORS.md) ; catalogue CLI complet et lecture pure : [REFERENCE.fr.md](REFERENCE.fr.md).

| Document | Description |
|---|---|
| [Vitrine (12 langues)](https://human-in-command.github.io/visum/fr/) | Une matinée avec Visum, en trois questions |
| [DEMARRER.md](DEMARRER.md) | Démo complète, premier jour, phase d'adoption et autonomie progressive |
| [INSTALLER.md](INSTALLER.md) | Binaire, Docker, compilation, M365 / Gmail / IMAP, planificateurs et mise à jour |
| [PLUSIEURS_AGENTS.md](PLUSIEURS_AGENTS.md) | Plusieurs agents sur une installation, chacun sur sa part, avec une démo pour l'essayer |
| [ECRIRE_UN_CONNECTEUR.md](ECRIRE_UN_CONNECTEUR.md) | Écrire son propre connecteur : contrat, liste d'enregistrement, curseurs, tests hors ligne |
| [docs/reference/HOW_IT_WORKS.md](../reference/HOW_IT_WORKS.md) | Séquence pre-flight, mémoire relationnelle SQLite, recherche hybride et architecture locale (EN) |
| [REFERENCE.fr.md](REFERENCE.fr.md) | Référence technique complète, catalogue de la CLI et matrice des règles |
| [docs/reference/ERRORS.md](../reference/ERRORS.md) | Chaque `error.code`, code de sortie et remède (généré depuis le code, EN) |
| [.github/SECURITY.md](../../.github/SECURITY.md) | Un garde-fou, pas un coffre-fort : modèle de menace à deux niveaux, garde-fous en code et signalement privé (EN) |
| [LIMITES.md](LIMITES.md) | Ce contre quoi Visum ne protège pas, et ce qui n'est pas encore fait |
| [FEUILLE_DE_ROUTE.md](FEUILLE_DE_ROUTE.md) | Ce qui est prévu, sans date, une issue par point |
| [JOURNAL_DES_VERSIONS.md](JOURNAL_DES_VERSIONS.md) | Où vit l'historique des versions (GitHub Releases, `changelog.json`) |

**Contribuer** : retours d'essai sur les connecteurs, signalements et pull requests sont les bienvenus. Commencez par [.github/CONTRIBUTING.md](../../.github/CONTRIBUTING.md), parcourez les tickets ouverts [good first issue](https://github.com/human-in-command/visum/labels/good%20first%20issue) ou [help wanted](https://github.com/human-in-command/visum/labels/help%20wanted), ou suivez [ECRIRE_UN_CONNECTEUR.md](ECRIRE_UN_CONNECTEUR.md) pour ajouter un connecteur.

**Par Human in Command** : projet de **[Human in Command](https://human-in-command.github.io/)** — des outils open source où l'humain reste aux commandes des flux IA.

---

## Licence

Microsoft 365, Teams, Gmail, Slack, Mattermost, Bluesky, Lark, WhatsApp et Google Messages sont des marques de leurs propriétaires respectifs. Visum n’est affilié à aucun d’eux.

**Visum** est distribué sous la **GNU Affero General Public License v3.0 (AGPL-3.0)** — voir [LICENSE](../../LICENSE).

Utiliser Visum sans le modifier, sur votre poste ou dans votre entreprise, n'oblige à partager ni vos données ni vos propres dépôts ; l'AGPL-3.0 demande de publier les changements du code source seulement si vous distribuez une version modifiée ou la proposez comme service hébergé.
