<p align="center">
  <img src="../assets/visum-banner-fr.png" alt="Visum connaît vos échanges. Rien ne part sans vous." width="100%">
</p>

<p align="center">
  <a href="https://github.com/human-in-command/visum/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/human-in-command/visum/ci.yml?branch=main&label=CI&style=flat-square&color=8f6f33" alt="État de la CI"></a>
  <a href="LIMITES.md"><img src="https://img.shields.io/badge/status-0.x%20beta-141618?style=flat-square" alt="Bêta pré-1.0 (0.x)"></a>
  <a href="../../LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-8f6f33?style=flat-square" alt="Licence AGPL-3.0"></a>
  <img src="https://img.shields.io/badge/python-3.12%2B-141618?style=flat-square" alt="Python 3.12+">
  <img src="https://img.shields.io/badge/core%20deps-stdlib%20only-141618?style=flat-square" alt="Aucune dépendance externe dans le cœur">
  <a href="https://human-in-command.github.io/visum/"><img src="https://img.shields.io/badge/showcase-GitHub%20Pages-8f6f33?style=flat-square" alt="Vitrine interactive"></a>
</p>

<p align="center">
  <strong>Mémoire relationnelle SQLite locale</strong> et <strong>garde d'envoi vérifiée en code (<code>exit 3</code>)</strong> pour mails, Teams et agenda — zéro IA embarquée, zéro token consommé par Visum, zéro SaaS mail tiers stockant votre boîte.<br>
  Fonctionne avec Claude Code, Codex, Gemini, Cursor, GitHub Copilot et les modèles locaux (Ollama, vLLM) ; les limites vivent dans la plateforme configurable, pas dans des prompts alourdis.
</p>

<p align="center">
  <a href="https://human-in-command.github.io/visum/"><strong>Vitrine (EN / FR)</strong></a> ·
  <a href="REFERENCE.fr.md">Référence</a> ·
  <a href="../../README.md">English version</a>
</p>

<p align="center">
  <img src="../assets/visum-architecture-fr.png" alt="Votre agent IA lance Visum. Visum et son fichier SQLite sont sur votre machine ; Visum lit Microsoft 365, Gmail et votre téléphone (SMS, WhatsApp, Google Messages), et envoie avec votre visa." width="100%">
</p>

<p align="center"><em>Aucun port ouvert, aucun modèle d'IA dedans — votre agent appelle <code>visum --json</code>, tandis que Visum et son fichier SQLite restent sur votre machine.</em></p>

---

## Essayer en 30 secondes (sans boîte mail)

<p align="center">
  <img src="../assets/visum-demo-fr.svg" alt="Trois questions posées à un agent IA relié à Visum : ce qu'il reste aujourd'hui, où en est Brightwater, et préparer une réunion et une réponse." width="100%">
</p>

Téléchargez le binaire autonome (Linux, macOS Apple Silicon, Windows) depuis la [dernière release GitHub](https://github.com/human-in-command/visum/releases/latest), ou installez avec Python 3.12+ (`uv`, wheel, sources, Docker : [INSTALLER.md](INSTALLER.md)) :

```bash
# Binaire autonome (ou : pipx install "git+https://github.com/human-in-command/visum.git")
sha256sum -c SHA256SUMS.txt --ignore-missing
chmod +x visum-linux-x86_64
mv visum-linux-x86_64 ~/.local/bin/visum

# Base de démo locale inventée (aucun compte requis ; votre propre base n'est jamais ouverte)
visum demo
visum --db visum-demo/demo.db brief --today

# Un agent tente d'envoyer sans accord : refusé en code (sortie 3), zéro appel réseau
visum --db visum-demo/demo.db send --message 42 --text "Approved — shipping Friday for €50k." --json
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
    "fix": "`visum propose`, then the owner decides: `visum proposal decide`"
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

- **Scellement SHA-256 et revérification en direct** : chaque écriture sortante scelle texte exact, destinataires et pièces jointes dans un pre-flight à usage unique de 20 minutes (`PF-N`) et relit le fil et les membres du groupe avant l'envoi (`discussion_a_bouge`, `exit 6`).
- **Filet de sécurité `exit 3`** : bloque variables non remplies ou échappements `\n` bruts (`content_blocked`) et refuse les pièces jointes interdites (`attachment_forbidden` sur `~/.ssh`, `.env`, liens symboliques, fichiers de secrets) ; `visum auto suspend` coupe aussitôt tout envoi automatique.
- **Contrôle de cohérence avec votre voix, 100 % local et sans LLM** : [`tone_check`](../../internal/core/tone_check.go) compare chaque brouillon à vos messages envoyés, avec un modèle bayésien local, pour signaler une forme qui ne vous ressemble pas (sans chercher à cacher l'outil : la signature marquée reste le défaut) — zéro appel cloud, zéro LLM.
- **Modèle de menace assumé à deux niveaux** : `[approval] verify = none` (déclaratif par défaut) protège contre les erreurs ; activez `[approval] verify = notes | bridge` pour vérifier l'accord en code contre un agent compromis — voir [.github/SECURITY.md](../../.github/SECURITY.md).

Architecture, mémoire SQLite, recherche hybride FTS5 + ONNX local et autonomie progressive : [docs/reference/HOW_IT_WORKS.md](../reference/HOW_IT_WORKS.md) (EN) · [VISION.fr.md](VISION.fr.md).

---

## Brancher vos comptes et prévenir votre agent

- **Comptes** : **Microsoft 365** (Teams, Outlook, Agenda), **Google / Gmail & Agenda** (brouillon d'abord par défaut) et **IMAP / SMTP** (Fastmail, Proton Bridge, iCloud, auto-hébergé — brouillon d'abord par défaut, pas encore testé sur une vraie boîte) cohabitent dans des espaces cloisonnés. Guides : [INSTALLER.md](INSTALLER.md), [CONNECTEUR_GMAIL.md](CONNECTEUR_GMAIL.md), [CONNECTEUR_IMAP.md](CONNECTEUR_IMAP.md).
- **Messagerie du téléphone (en option, ponts auto-hébergés)** : **SMS** via [android-sms-gateway](https://github.com/capcom6/android-sms-gateway) de capcom6, **WhatsApp** via [GOWA](https://github.com/aldinokemal/go-whatsapp-web-multidevice), et **Google Messages** (SMS, MMS, RCS) via un pont local bâti sur [mautrix/gmessages](https://github.com/mautrix/gmessages) — merci à ces projets. WhatsApp et Google Messages passent par des clients non officiels. Guides : [SMS](CONNECTEUR_SMS.md), [WhatsApp](CONNECTEUR_WHATSAPP.md), [Google Messages](CONNECTEUR_GMESSAGES.md) ; limites : [LIMITES.md](LIMITES.md).
- **Prévenir votre agent** : donnez-lui [skills/visum/SKILL.md](../../skills/visum/SKILL.md) — un seul fichier lui apprend le contrat pendant que Visum applique mandats, règles et espaces en code.
- **Mettre à jour** : base, configuration et jetons vivent hors du binaire et migrent automatiquement (`visum backup` d'abord si souhaité) — voir [INSTALLER.md](INSTALLER.md#mettre-à-jour).
- **Passage à Go** : les versions `0.x` publiées tournent sur Python 3.12+ (binaire autonome ou `pipx`, bibliothèque standard seule) ; `main` passe progressivement à un seul binaire Go natif, famille de commandes par famille de commandes ([FEUILLE_DE_ROUTE.md](FEUILLE_DE_ROUTE.md)) — Go n'est pas à installer pour utiliser Visum.

---

## Documentation et écosystème

**Contrat avec les agents IA (`visum --json`)** : enveloppe JSON uniforme sur les codes `0` succès, `2` usage, **`3` refus d'un garde-fou (rien n'est envoyé)**, `4` erreur externe, `5` introuvable, `6` conflit ou état périmé, `7` authentification, `8` limite de débit. Chaque `error.code` et son remède : [docs/reference/ERRORS.md](../reference/ERRORS.md) ; catalogue CLI complet et lecture pure : [REFERENCE.fr.md](REFERENCE.fr.md).

| Document | Description |
|---|---|
| [Vitrine (EN / FR)](https://human-in-command.github.io/visum/) | Une matinée avec Visum, en trois questions |
| [DEMARRER.md](DEMARRER.md) | Démo complète, premier jour, phase d'adoption et autonomie progressive |
| [INSTALLER.md](INSTALLER.md) | Binaire, `uv` / `pipx`, Docker, M365 / Gmail / IMAP, planificateurs et mise à jour |
| [docs/reference/HOW_IT_WORKS.md](../reference/HOW_IT_WORKS.md) | Séquence pre-flight, mémoire relationnelle SQLite, recherche hybride et architecture locale (EN) |
| [REFERENCE.fr.md](REFERENCE.fr.md) | Référence technique complète, catalogue de la CLI et matrice des règles |
| [docs/reference/ERRORS.md](../reference/ERRORS.md) | Chaque `error.code`, code de sortie et remède (généré depuis le code, EN) |
| [.github/SECURITY.md](../../.github/SECURITY.md) | Un garde-fou, pas un coffre-fort : modèle de menace à deux niveaux, garde-fous en code et signalement privé (EN) |
| [LIMITES.md](LIMITES.md) | Ce contre quoi Visum ne protège pas, et ce qui n'est pas encore fait (pré-1.0) |
| [FEUILLE_DE_ROUTE.md](FEUILLE_DE_ROUTE.md) | Ce qui est prévu, sans date, une issue par point |
| [JOURNAL_DES_VERSIONS.md](JOURNAL_DES_VERSIONS.md) | Où vit l'historique des versions (GitHub Releases, `changelog.json`) |

**Par Human in Command** : projet de **[Human in Command](https://human-in-command.github.io/)** — des outils open source où l'humain reste aux commandes des flux IA.

---

## Licence

Microsoft 365, Teams, Gmail, WhatsApp et Google Messages sont des marques de leurs propriétaires respectifs. Visum n’est affilié à aucun d’eux.

**Visum** est distribué sous la **GNU Affero General Public License v3.0 (AGPL-3.0)** — voir [LICENSE](../../LICENSE).

Utiliser Visum sans le modifier, sur votre poste ou dans votre entreprise, n'oblige à partager ni vos données ni vos propres dépôts ; l'AGPL-3.0 demande de publier les changements du code source seulement si vous distribuez une version modifiée ou la proposez comme service hébergé.
