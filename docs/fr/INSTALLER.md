> 🇬🇧 [English version](../guides/INSTALL.md)

# Installer l'assistant (Linux, Mac et Windows)

> **Titulaire : vous n'avez rien à lire, donnez ce dossier à votre agent.**

Pas à pas, pour toi, l'agent du titulaire : tu mènes l'installation, après avoir lu `AGENTS.md` et `DEMARRER.md`.
Visum est un seul binaire : aucun langage ni paquet à installer d'abord. Compter 20 minutes. Aucun secret d'application : c'est un client public.

- Ce que tu fais seul : sans marque. Ce que tu demandes au titulaire : **→ demander au titulaire**.
- Avant d'installer un logiciel ou de lancer un script qui demande des droits (binaire téléchargé, script PowerShell,
  planification) : explique au titulaire ce que ça fait, et fais-le valider avant de lancer.

## 1. Obtenir le binaire

Seul, vérifie d'abord ce qui est déjà là (`visum --version`).
**Arrête-toi ici avant de télécharger quoi que ce soit : → demander au titulaire** son accord, et attends sa réponse. Dis-lui ce que tu vas télécharger, d'où, et où cela ira sur sa machine. « Installe Visum » est une demande, pas cette réponse : il ne sait pas encore ce que cela y dépose.

Dis-lui dans le même message ce que Visum fera pour lui :
- ses messages sont collectés et gardés sur cette machine ;
- tu prépares, il décide ;
- rien ne part sans son oui, ou sans un mandat : une permission qu'il donne pour un type de message, et qu'il peut reprendre.

### Installation en une ligne (recommandé)

L'installateur détecte ton système et ton processeur, télécharge la dernière version stable et `SHA256SUMS.txt`, vérifie la somme de contrôle avant de toucher quoi que ce soit, installe le binaire (`~/.local/bin/visum` sous macOS et Linux ; `%LOCALAPPDATA%\visum\visum.exe` sous Windows), et ajoute ce dossier à ton `PATH` utilisateur :

- **Mac et Linux** :
  ```sh
  curl -fsSL https://human-in-command.github.io/visum/install.sh | sh
  ```
- **Windows** (PowerShell) :
  ```powershell
  irm https://human-in-command.github.io/visum/install.ps1 | iex
  ```

Ouvre ensuite un nouveau terminal et lance `visum --version`. Si tu enchaînes dans la même session shell sans rouvrir de terminal (cas typique d'un agent), appelle directement `~/.local/bin/visum` (ou `export PATH="$HOME/.local/bin:$PATH"`) sous macOS et Linux, et `& "$env:LOCALAPPDATA\visum\visum.exe"` (ou `$env:PATH = "$env:LOCALAPPDATA\visum;$env:PATH"`) dans PowerShell sous Windows.

Pour désinstaller (supprime le binaire et la ligne `PATH` ajoutée par l'installateur ; ne supprime jamais ta base, tes réglages ni tes sauvegardes) :
- **Mac et Linux** : `curl -fsSL https://human-in-command.github.io/visum/install.sh | sh -s -- --uninstall`
- **Windows** (PowerShell) : `& ([scriptblock]::Create((irm https://human-in-command.github.io/visum/install.ps1))) -Uninstall`

### Installation manuelle

Télécharge le fichier de ton système depuis la [dernière release GitHub](https://github.com/human-in-command/visum/releases/latest), avec `SHA256SUMS.txt` :

| Système | Fichier |
|---|---|
| Linux x86_64 | `visum-linux-x86_64` |
| Linux arm64 | `visum-linux-arm64` |
| macOS, Apple Silicon | `visum-macos-arm64` |
| macOS, Intel | `visum-macos-x86_64` |
| Windows x86_64 | `visum-windows-x86_64.exe` |

Vérifie toujours la somme de contrôle avant de lancer le fichier.

- **Mac et Linux** :
  ```bash
  sha256sum -c SHA256SUMS.txt --ignore-missing   # macOS : shasum -a 256 -c SHA256SUMS.txt --ignore-missing
  chmod +x visum-macos-arm64
  mkdir -p ~/.local/bin
  mv visum-macos-arm64 ~/.local/bin/visum
  ~/.local/bin/visum --version
  ```
  Si `visum --version` seul répond « command not found », `~/.local/bin` n'est pas encore dans le `PATH`. Lance une fois la ligne de ton système, puis ouvre un nouveau terminal :
  ```bash
  echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zprofile   # macOS (zsh)
  echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc     # Linux (bash)
  ```
- **Windows** (PowerShell) : compare l'empreinte à la ligne de `SHA256SUMS.txt`, puis range le fichier là où l'installateur des tâches le cherche, et ajoute ce dossier au `PATH` de l'utilisateur.
  ```powershell
  Get-FileHash .\visum-windows-x86_64.exe -Algorithm SHA256
  New-Item -ItemType Directory -Force "$env:LOCALAPPDATA\visum"
  Move-Item .\visum-windows-x86_64.exe "$env:LOCALAPPDATA\visum\visum.exe"
  # ajoute le dossier au PATH de l'utilisateur, une fois ; sans droit d'administrateur
  $dir = "$env:LOCALAPPDATA\visum"
  $path = [Environment]::GetEnvironmentVariable('Path', 'User')
  if (($path -split ';') -notcontains $dir) { [Environment]::SetEnvironmentVariable('Path', (@($path, $dir) -ne '' -join ';'), 'User') }
  visum --version   # dans un nouveau terminal
  ```

Sous Linux, le fichier publié est lié dynamiquement à la bibliothèque C du système (`ldd` affiche `libc.so.6`) : le binaire est compilé avec `CGO_ENABLED=0`, mais son chargeur facultatif de recherche sémantique (`purego`) demande l'éditeur de liens dynamique. Les distributions fondées sur glibc (Debian, Ubuntu, Fedora, Arch…) l'ont, et rien d'autre n'est nécessaire. Sur un système musl comme Alpine, prenez l'image Docker.

Les binaires ne sont pas encore signés. Sous macOS, si Gatekeeper bloque le fichier après la vérification de sa somme de contrôle : `xattr -d com.apple.quarantine ~/.local/bin/visum`. Sous Windows, SmartScreen peut demander une confirmation (« Informations complémentaires » → « Exécuter quand même »).

Essai avec des données inventées, sans compte : `visum demo`. Sans planificateur natif, `visum watch --interval 300` relève au premier plan sur tout système.

Tout ce guide installe le mode **utilisateur unique** par défaut : un seul utilisateur système possède le binaire, la base et les jetons. Pour faire tourner Visum sous son propre utilisateur système, l'agent ne lui parlant que par un socket local, voir [Cloisonnement par utilisateur séparé (facultatif)](#cloisonnement-par-utilisateur-séparé-facultatif), à la fin de ce guide.

Ces liens pointent toujours sur la release stable. Pour essayer une version de test (`-rc`) : téléchargez les binaires depuis les [Pre-releases GitHub](https://github.com/human-in-command/visum/releases) ou tirez `ghcr.io/human-in-command/visum:rc`.

La langue par défaut est l'anglais (posez `VISUM_LANG=fr` ou `[general] language = fr` pour le français). Le fuseau est par défaut celui du poste ; pour en imposer un autre : `[general] timezone = Europe/Paris` (nom IANA) dans `assistant.ini`. La base des fuseaux est incluse dans le binaire.

### Autres façons d'installer

- **Docker (GHCR, `linux/amd64` et `linux/arm64`)** : petite image contenant le binaire, lancée sous l'utilisateur non-root `visum` (uid `1000`), avec des volumes stricts en `0700` : `/config` (`XDG_CONFIG_HOME`) et `/data` (`XDG_STATE_HOME`) :
  ```bash
  # créez d'abord les dossiers : si Docker les crée, ils appartiennent à root et Visum ne peut pas y écrire
  mkdir -p ~/.config/visum ~/.local/state/visum
  docker run --rm \
    -v ~/.config/visum:/config \
    -v ~/.local/state/visum:/data \
    ghcr.io/human-in-command/visum:latest --help
  ```
  Le conteneur écrit dans ces dossiers avec l'uid `1000`. Sous Linux, si votre uid n'est pas `1000` (`id -u`), donnez les dossiers à l'uid `1000` (`sudo chown -R 1000:1000 ~/.config/visum ~/.local/state/visum`), ou lancez le conteneur sous votre identité avec `--user "$(id -u):$(id -g)"`.
- **Depuis les sources** (Go 1.24+ et `git`) :
  ```bash
  git clone https://github.com/human-in-command/visum.git
  cd visum
  CGO_ENABLED=0 go build -o ~/.local/bin/visum ./cmd/visum
  ```
  Un programme compilé sans version refuse une base déjà utilisée par une version publiée, pour qu'un programme en cours de développement ne puisse pas la migrer. Pour passer une telle installation aux sources, place-toi sur le tag d'une version et compile avec son numéro : `go build -ldflags "-X main.version=$(git describe --tags --exact-match)"`.

## 2. Récupérer les guides et les scripts de planification

Le binaire suffit pour faire tourner Visum. Les guides d'agent et les installateurs des planificateurs (`deploy/`) sont dans le dépôt : si le titulaire ne t'a pas déjà donné le dossier, clone-le ou décompresse l'archive des sources de la même release dans un dossier stable (`~/visum`, `%USERPROFILE%\visum`), pas un dossier de téléchargements temporaire.

À sa racine : `AGENTS.md` (à lire en premier), `README.md`, `docs/fr/` (`DEMARRER.md`, ce fichier, `DECLENCHEMENT.md`, `PIEGES_GRAPH.md`, `PLATEFORMES.md`), `docs/guides/`, `deploy/` (planificateurs natifs ; unités systemd Linux sous `deploy/linux-systemd/`).

## 3. Réglages : l'application Microsoft

Deux valeurs, **jamais fournies dans le paquet** :
- `TENANT_ID` : l'identifiant du tenant (Entra ID → Vue d'ensemble) ;
- `CLIENT_ID` : l'identifiant de l'application (Entra ID → Inscriptions d'applications → l'application → « ID d'application (client) »).

Lis-les dans le portail Entra si tu y as accès ; sinon, **→ demander au titulaire** de te les donner (il les a dans le
portail, ou les demande à l'administrateur). Pas de secret client : l'application est un
**client public** (connexion par code d'appareil).

Range-les **dans la base**, jamais dans un fichier :

```
printf 'TENANT_ID=<à remplir>\nCLIENT_ID=<à remplir>\n' | visum connection --settings
```

- Sur un terminal, `visum connection --settings` seul demande les lignes, saisie masquée ; finir par une ligne vide.
- Les valeurs vont dans la table `secret` de `assistant.db` (lisible par le titulaire seul) ; aucune commande ne les
  réaffiche : `visum connection --state` ne liste que les noms des clés.
- `visum backup` les copie avec le reste de la base : une sauvegarde est aussi sensible que la base.
- Une installation antérieure avec `~/.config/m365/app.env` (Windows : `%APPDATA%\m365\app.env`) : la première commande
  le verse dans la base et le renomme `app.env.migre` ; supprimer cette copie une fois tout vérifié.

## 4. Se connecter : `visum connection`

```
visum connection
```

- Connexion par **code d'appareil** : la commande affiche une adresse (`https://microsoft.com/devicelogin`) et un code.
  - **→ demander au titulaire** : ouvrir l'adresse dans son navigateur, saisir le code, se connecter avec son compte.
    Donne-lui l'adresse et le code tels quels.
  - La commande attend la validation (15 minutes au plus) : lance-la de façon à lire sa sortie pendant qu'elle attend.
- Un refus `AADSTS…` : voir §9 ; tu prépares la demande à l'IT, le titulaire la transmet.
- Windows, sans `PATH` réglé : `& "$env:LOCALAPPDATA\visum\visum.exe" connection`.
- Le jeton est rangé dans la base (table `secret`, lisible par le titulaire seul) ; il n'est jamais affiché.
- Vérifie les droits obtenus : `visum connection --state` (lecture de la base, sans appel réseau).
- Le jeton se renouvelle seul. Une nouvelle connexion n'est utile que si l'outil dit « un login du titulaire est nécessaire » : lancer `visum connection --connector m365` (sans option, un jeton valide est seulement montré).

## 5. `assistant.ini` : la configuration, sans pont de contrôle

Seul. Fichier :
- Linux et Mac : `~/.config/assistant/assistant.ini`
- Windows : `%APPDATA%\assistant\assistant.ini`

Contenu minimal, pour réveiller une CLI d'agent sans interface (le mode recommandé ; remplacez `my-agent -p` par votre programme, qui reçoit la ligne de réveil en dernier argument) :

```ini
[notification]
mode = command
wakeup_command = my-agent -p
detach = 1
```

- Donnez le programme de `wakeup_command` en **chemin absolu** (`/home/vous/.local/bin/my-agent -p`) : sous `launchd` et `systemd`, les passes planifiées tournent avec un `PATH` minimal.
- `detach = 1` : Visum lance la commande sans l'attendre, une seule à la fois. Détails dans `visum help wake` ; essayez le chemin avec `visum wakeup test --dry-run`, puis `visum wakeup test`.
- Les autres modes, et les raisons de cet ordre : voir `DECLENCHEMENT.md`. Seul un compte Microsoft 365 a le chat Teams avec soi-même (`mode = notes`, avec `notes_chats = 48:notes`) ; `mode = none` ne réveille rien et laisse les réveils à lire à la demande.
- Aucune section `[bridge]` n'est nécessaire hors du mode `bridge`.
- Points de reprise (facultatif) : 08:00, 13:00 et 17:00 en semaine par défaut. Pour les changer, ou donner à un espace personnel son propre rythme :

  ```ini
  [checkpoints]
  times = 08:00, 13:00, 17:00
  days = mon-fri
  weekly_report = fri 17:00
  weekly_review = fri 08:00

  [space.personal]
  checkpoint_times = 19:00
  checkpoint_days = mon-sun
  checkpoint_weekly_review = sun 19:00
  ```

  Un compte surcharge son espace de la même façon (`[account.<slug>] checkpoint_times = 12:30`). `visum checkpoint list` montre le résultat. La fenêtre de collecte reste `[collect] start_hour` / `end_hour` (par espace : `start_hour`, `end_hour`, `working_days_only`).
- `visum setting list` montre chaque réglage personnel avec sa valeur, son défaut et son origine (sans réseau).

## 6. Première collecte, puis planification

### Première collecte

Seul.

```
visum collection seed
visum collect
visum state
```

- `collection seed` : les messages existants sont marqués « déjà vus » ; aucun réveil pour l'historique.
- `collect` : une passe (chats, chat de notes, mails, agenda).
- `state` : droits du jeton, résultat de la passe, avertissements.

Facultatif, pour l'inventaire des interlocuteurs (seul) : `visum collection history --days 120`, à relancer avec
`--resume` jusqu'à `finished: true` (lecture seule de Microsoft 365, sans réveil).

### Le mandat du chat de notes

Pour que tu puisses répondre au titulaire dans son chat de notes (marqué « 🤖 Assistant »), le titulaire pose
le mandat **lui-même**, sur sa parole :

1. **→ demander au titulaire** : écrire dans son chat de notes une phrase du type « j'autorise l'assistant à me répondre ici » ;
2. lance `visum collect`, retrouve l'id du message (`visum to-handle`) ;
3. puis : `visum mandate set --title "Chat de notes" --channel-type notes --send auto --mark marked --approval "notes <id>"`.

Vérifie les options exactes par `visum mandate set --help`, et le résultat par `visum mode show --channel-type notes`.

### Planification

Deux passes : Teams chaque minute (`visum collect --teams`), mails et agenda toutes les 5 minutes
(`visum collect`), plus une sauvegarde quotidienne et un contrôle de santé toutes les 15 minutes, qui alerte quand la collecte s'est arrêtée. La fenêtre horaire (jours ouvrés, 8h-20h, heure locale) est décidée par
le code ; deux passes ne se chevauchent jamais. **Aucun installateur n'active rien** : l'activation se décide avec le titulaire.

- Lancer l'installateur : **→ demander au titulaire** son accord d'abord (tu lui dis ce qu'il crée, ci-dessous ; sous Windows,
  qu'il lance PowerShell avec `-ExecutionPolicy Bypass` pour ce seul script et pose des ACL sur ses dossiers).
- Activer la planification : **→ demander au titulaire** son accord, quand il est prêt ; puis tu actives.
L'installateur peut aussi se lancer avant le point 3 : il crée et protège les dossiers ; rejoué après, il les reprotège,
contenu compris.

- **Linux** (unités utilisateur systemd) : `sh deploy/linux-systemd/installer.sh` copie les unités dans `~/.config/systemd/user/` et n'active rien. Les unités lancent `~/.local/bin/visum` : placez le binaire là d'abord. Activation, une fois le titulaire d'accord : `systemctl --user enable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer assistant-sante.timer` ; vérification : `systemctl --user list-timers`. La minuterie de santé lance `visum health --notify` toutes les 15 minutes. Sur un serveur sans session ouverte en permanence, les minuteries utilisateur s'arrêtent à la déconnexion : **→ demander au titulaire**, puis `loginctl enable-linger <utilisateur>`.
- **Mac** : `sh deploy/macos/installer.sh` (ou `VISUM_BIN=/chemin/visum sh deploy/macos/installer.sh`)
  - retient le premier `visum` exécutable parmi `~/.local/bin/visum`, `/usr/local/bin/visum`, `/opt/homebrew/bin/visum` et le `PATH` ; refuse un chemin relatif (`VISUM_BIN` doit commencer par `/`) ;
  - crée `~/.config/assistant`, `~/.config/m365`, `~/.local/state/assistant/journaux` et `~/.local/state/m365` (droits 700) ;
  - copie dans `~/Library/LaunchAgents/` quatre agents (`local.assistant.collecte`, `local.assistant.teams`,
    `local.assistant.sauvegarde`, chaque jour à 12h30, et `local.assistant.sante`, le contrôle de santé, toutes les 15 minutes), qui lancent le binaire retenu ;
  - ne les charge pas. Activer : `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.assistant.collecte.plist`
    (idem `teams`, `sauvegarde`, `sante`) ; vérifier : `launchctl list | grep assistant` ;
  - erreurs des passes : `~/.local/state/assistant/journaux/<agent>.log`.
- **Windows** : `powershell -NoProfile -ExecutionPolicy Bypass -File deploy\windows\installer.ps1`, dans la session du
  titulaire (option `-Visum C:\…\visum.exe` pour imposer un binaire)
  - trouve `visum.exe` (`-Visum`, `VISUM_BIN`, `%LOCALAPPDATA%\visum\visum.exe`, puis le `PATH`) ;
  - crée `%APPDATA%\assistant`, `%APPDATA%\m365`, `%LOCALAPPDATA%\assistant`, `%LOCALAPPDATA%\m365` et y pose une ACL
    réservée au titulaire ;
  - crée, **désactivées** quand elles sont nouvelles, les tâches `\Assistant\collecte`, `\Assistant\teams`, `\Assistant\sauvegarde` (12h30) et `\Assistant\sante` (contrôle de santé, toutes les 15 minutes) ;
    elles lancent `visum.exe …` (une fenêtre de console peut clignoter), session ouverte seulement ;
  - activer : `Enable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte` (idem `teams`, `sauvegarde`, `sante`) ;
  - rejouable : il repose l'ACL et recrée les tâches ; une tâche activée le reste, une tâche nouvelle ou désactivée reste désactivée ; une action personnalisée (script intermédiaire) est remplacée, avec un avertissement.
- Arrêter (seul si le titulaire le demande ou en cas de problème, en le lui disant) : `launchctl bootout gui/$(id -u)/local.assistant.collecte` (idem les autres) ou
  `Disable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte`. `visum auto suspend` coupe en plus toute
  écriture automatique.

## 7. Où sont les fichiers

| Quoi | Linux et Mac | Windows |
|---|---|---|
| Configuration | `~/.config/assistant/` | `%APPDATA%\assistant\` |
| Anciens fichiers Microsoft 365 (`app.env`, `token.json`), versés dans la base à la première commande | `~/.config/m365/` | `%APPDATA%\m365\` |
| Base (réglages de l'application et jetons compris), pièces, sauvegardes, journaux | `~/.local/state/assistant/` | `%LOCALAPPDATA%\assistant\` |
| Journal des écritures (`ecritures.log`) | à côté de la base (dans son dossier), ou `~/.local/state/m365/` si la base est celle par défaut | à côté de la base (dans son dossier), ou `%LOCALAPPDATA%\m365\` si la base est celle par défaut |
| Journaux de la planification | Mac : `~/.local/state/assistant/journaux/` ; Linux : `journalctl --user -u assistant-collecte` (idem pour les autres unités) | aucun (`visum state`, `visum collection state`) |
| Recherche sémantique (ONNX Runtime, modèle) | `~/.local/share/assistant/` | `.local\share\assistant\` du profil utilisateur |

- Les variables d'environnement passent avant ces défauts : `ASSISTANT_CONF`, `ASSISTANT_DB`, `ASSISTANT_ECRITURES_LOG`,
  `ASSISTANT_PIECES`. Sous Windows, `assistant.ini` ne développe pas `%LOCALAPPDATA%` : écrire un chemin absolu ou rien.

- Le journal des écritures (`ecritures.log`) suit la base en cours d'utilisation : `ASSISTANT_ECRITURES_LOG` lorsqu'il est défini ; sinon il reste au chemin historique par défaut lorsque la base est celle par défaut, et sinon il se trouve dans le dossier de cette base.
- Détail par système et limites : `docs/fr/PLATEFORMES.md`.

- Tout est local, lisible par le titulaire seul. La base contient des données personnelles professionnelles :
  ne jamais la copier dans un dépôt ni un service en ligne.

## 8. Recherche sémantique (facultative)

- `visum search install` télécharge ONNX Runtime et un petit modèle quantifié (environ 120 Mo pour le modèle) et vérifie chaque fichier contre un SHA-256 figé. Elle tourne dans le binaire `visum` : rien d'autre à installer. `--dry-run` montre d'abord le plan.
- Prise en charge : Linux (x86_64, arm64), macOS Apple Silicon, Windows. Indisponible sur les Mac Intel.
- Sans elle, tout fonctionne : la recherche par mots exacts reste, et la recherche comme le pre-flight disent que la recherche sémantique est indisponible.
- **→ demander au titulaire** son accord avant de l'installer (elle télécharge des fichiers).

## 9. Les droits Microsoft

### Ce qu'il faut

- Une **application inscrite dans Entra** : client public, connexion par code d'appareil, sans secret.
- Le titulaire parmi ses **utilisateurs autorisés** (l'application peut être réservée à des utilisateurs nommés).
- Le **consentement administrateur** sur la liste exacte des droits que demande `visum connection` : `signInScopes`
  dans `internal/connectors/m365/signin.go`, soit `defaultScopes` (lecture des mails, chats, agenda, fichiers partagés,
  contacts, présence ; écriture : `Mail.Send`, `Chat.ReadWrite`) **plus `Calendars.ReadWrite` et `Mail.ReadWrite`** :
  l'agenda est demandé en écriture (réponses, blocs, réunions) et les mails en brouillon (transférer, répondre, créer).
- Rien de plus : un droit hors du consentement de l'administrateur bloquerait la connexion. Ne retire jamais un droit à
  la main pour « faire passer » la connexion.
- Ce que tu fais : lire l'erreur, préparer la demande à l'IT (modèle ci-dessous, rempli). Ce que fait le titulaire
  (**→ demander au titulaire**) : la relire, l'envoyer à son IT, te prévenir quand l'approbation arrive.

### Comment ça s'est passé chez le premier titulaire

Le même parcours a de bonnes chances de se répéter : lis-le avant la première connexion.

- L'application a été **inscrite dans Entra par la DSI** : client public, code d'appareil, réservée à des utilisateurs nommés.
- Le tenant **interdit le consentement utilisateur**. Conséquence, à la première connexion :
  - le code d'appareil est bien émis, la page Microsoft l'accepte ;
  - mais **aucun jeton n'est délivré** tant qu'un administrateur n'a pas consenti : `visum connection` rend un code `AADSTS…`.
- La page de connexion propose d'envoyer une **demande d'approbation** à l'administrateur (le circuit Microsoft de
  « demande de consentement administrateur »). Elle a été envoyée, et elle est **restée en attente**, au statut « soumise » :
  personne ne la traitait.
- Ce qui a débloqué :
  - un **ticket au support IT**, avec les précisions qu'il a demandées : nom et identifiant de l'application, client public,
    code d'appareil, droits demandés, usage (un agent local qui lit l'agenda et les mails pour aider le titulaire) ;
  - l'**équipe Azure** l'a traité ;
  - Microsoft Entra a envoyé un mail « Demande d'accès … approuvée », motif « Admin consent granted » ;
  - la connexion a abouti aussitôt après (un nouveau `visum connection`).
- Les **droits d'écriture** (envoi de mails, chats, agenda, brouillons) ont fait l'objet du même consentement
  administrateur, demandé ensuite. Aujourd'hui la connexion demande tout d'un coup : une seule demande suffit.
- Leçons :
  - ne pas attendre la demande d'approbation de la page de connexion : ouvrir **en parallèle** un ticket au support IT ;
  - citer le code `AADSTS` **mot pour mot** ;
  - donner d'emblée la liste exacte des droits et l'usage : c'est ce que l'IT a demandé.

### Une application peut-être déjà approuvée

- Avant toute demande : **→ demander au titulaire** (ou à son IT) si une application Entra est déjà approuvée dans son
  organisation avec ces droits, **droits d'écriture compris**, et s'il peut être ajouté à ses utilisateurs autorisés.
- Si oui : ses identifiants se rangent par `visum connection --settings` (point 3) ; s'il manque aux utilisateurs autorisés, c'est le
  cas (a) du modèle ci-dessous.
- `visum connection --state` liste ensuite les droits réellement obtenus.

### Lire l'erreur

- Le message exact et le code `AADSTS` sont rendus par `visum connection` : note-les mot pour mot.
- Un code qui parle d'utilisateur non assigné ou non autorisé pour l'application : cas **(a)**.
- Un code qui parle de consentement requis ou d'approbation administrateur : cas **(b)**.
- Au doute, garde les deux dans la demande : l'IT tranchera.
- **Ne pas contourner** : ni autre application, ni droit retiré, ni essai d'API avec un jeton obtenu ailleurs.

### Modèle de demande à l'IT

Remplis les `<…>` toi-même (tu les trouves dans les identifiants rangés au point 3 et dans le message d'erreur ; le nom de l'application et
l'adresse du compte : **→ demander au titulaire** si tu ne les as pas) ; garde (a), (b) ou les deux. Puis
**→ demander au titulaire** de copier le texte dans un ticket au support IT, en son nom.

```
Objet : Application Entra « <nom de l'application> » : accès pour <prénom nom>

Bonjour,

J'utilise sur mon poste un agent local qui lit mon agenda, mes mails et mes chats Teams pour m'aider
à les traiter (propositions de réponse que je valide moi-même). Il se connecte par l'application Entra
suivante :

- Nom de l'application : <nom de l'application>
- ID d'application (client) : <CLIENT_ID>
- Tenant : <TENANT_ID>
- Type : client public, connexion par code d'appareil (device code), sans secret
- Droits délégués (au nom de l'utilisateur connecté, jamais en application) :
  openid profile offline_access email User.Read User.ReadBasic.All
  Calendars.Read Calendars.ReadWrite Mail.Read Mail.ReadWrite Mail.Send
  Chat.Read Chat.ReadWrite ChannelMessage.Read.All Channel.ReadBasic.All Team.ReadBasic.All
  Files.Read.All Sites.Read.All Contacts.Read People.Read Tasks.Read Presence.Read Notes.Read

À la connexion, Microsoft refuse le jeton avec l'erreur suivante :
<code AADSTS et message exact>

Pourriez-vous :
(a) m'ajouter comme utilisateur autorisé de cette application (<adresse mail du compte>) ;
(b) accorder le consentement administrateur sur la liste exacte des droits ci-dessus,
    le consentement utilisateur étant interdit sur le tenant.

La demande d'approbation envoyée depuis la page de connexion est au statut « soumise ».

Merci,
<prénom nom>
```

- La liste des droits du modèle est celle de la connexion à la date de cette version : recopie-la depuis
  `internal/connectors/m365/auth.go` et `signin.go` si le code a changé.
- Après l'approbation (souvent un mail de Microsoft Entra « Demande d'accès … approuvée », que le titulaire te signale) :
  lance `visum connection --connector m365` (**→ demander au titulaire** de saisir le nouveau code), puis `visum connection --state` pour lire les droits réellement accordés ; `visum state` aussi.

### Choisir ce que Visum peut faire : `mail`, `calendar`, `chat`

Trois clés facultatives d'un bloc `[account.<slug>]` avec `provider = m365` choisissent, brique par brique, ce que Visum demande à Microsoft, lit et écrit :

```ini
[account.work]
provider = m365
mail = draft
calendar = read
chat = off
```

| Clé | Valeurs | Droits demandés (en plus de la connexion : `openid profile offline_access email User.Read`) |
|---|---|---|
| `mail` | `off`, `read`, `draft`, `send` | `read` : `Mail.Read` ; `draft` ajoute `Mail.ReadWrite` ; `send` ajoute `Mail.Send` |
| `calendar` | `off`, `read`, `write` | `read` : `Calendars.Read` ; `write` ajoute `Calendars.ReadWrite` |
| `chat` | `off`, `read`, `send` | `read` : `Chat.Read ChannelMessage.Read.All Channel.ReadBasic.All Team.ReadBasic.All Presence.Read User.ReadBasic.All Files.Read.All Sites.Read.All` ; `send` ajoute `Chat.ReadWrite` |

- **Sans aucune des trois clés, rien ne change.** Dès que l'une est posée, une brique sans clé reste entière, et `Contacts.Read`, `People.Read`, `Tasks.Read` et `Notes.Read` ne sont plus demandés : rien ne les lit.
- **Tous les comptes Microsoft 365 d'une instance partagent une connexion** : le niveau le plus étroit de chaque brique vaut pour tous, et `visum state` et `visum connection` le disent quand ils diffèrent. Un compte en pause (`active = 0`, ou son espace) ne limite plus les autres tant qu'un autre est en service ; une écriture faite depuis lui suit toujours ses propres clés.
- Une valeur illisible, ou l'une de ces clés sur un compte qui n'est pas `m365`, arrête les écritures de ce seul connecteur ; `visum state` et `visum health` nomment la clé.
- Une brique à `off` n'est pas collectée, et n'est signalée ni en retard par `health` ni comme trou par `collection state`.
- Une écriture au-dessus d'un niveau est refusée avant tout appel (sortie 3, `part_level`), et le `fix` nomme la clé. Avec `mail = draft`, `mail reply`, `mail forward` et `mail create` prennent `--draft` et laissent un brouillon dans Outlook. Sous `draft`, aucun mail n'est marqué.
- Avec `chat` sous `send`, rien n'est écrit non plus dans le chat de notes : les lignes qu'un réveil y laisserait ne sont pas envoyées.
- **Après un changement de clé, se reconnecter** (`visum connection --connector m365`). **Baisser un niveau ne retire pas un droit déjà accordé** : le révoquer chez le fournisseur (les autorisations d'application du compte, ou demander à l'administrateur IT), puis se reconnecter. Dans le bloc `levels` de `visum state`, `lock: visum` dit que le jeton actuel permet davantage (`wider_rights`) ; `lock: token` dit que non, ce qui ne dit rien de l'accord que Microsoft conserve.
- Avec `chat = off`, le chat de notes n'est pas lu : un accord ne peut pas y être vérifié. Ne pas le combiner avec `[approval] verify = notes`.
- **Comptes Microsoft personnels** (pas encore essayé sur un vrai) : une inscription d'application qui accepte les comptes personnels, `TENANT_ID=consumers`, et `chat = off` ; sinon la connexion est refusée avant tout appel. Microsoft affiche « Non vérifié » à la place de l'éditeur tant que l'application n'est pas vérifiée.
- **Ce qu'un compte permet est la liste que son titulaire accepte** sur la page de Microsoft. Retirer `Mail.Send` de l'inscription n'est pas un verrou : une application peut demander d'autres droits à une connexion suivante ([Microsoft](https://learn.microsoft.com/entra/identity-platform/consent-types-developer)). Dis au titulaire de refuser une page qui demande un droit auquel il ne s'attend pas.

## Autres connecteurs : Gmail et IMAP / SMTP standard

Le travail et le personnel peuvent cohabiter dans le même `assistant.ini`, strictement cloisonnés dans des espaces séparés (`[space.<slug>]`).

- **Google / Gmail & Google Agenda (brouillon d'abord par défaut)** : ajoutez un bloc `[account.<slug>]` avec `provider = gmail` dans `assistant.ini` (isolé dans son propre `[space.<slug>]`, par exemple `personal`), en **mode brouillon seul** par défaut (`send_mode = draft`) tant que vous n'activez pas explicitement l'envoi direct. Fils Gmail, pièces jointes, et lecture comme écriture de Google Agenda derrière le même pre-flight SHA-256. Guide OAuth complet : [CONNECTEUR_GMAIL.md](CONNECTEUR_GMAIL.md).
- **IMAP / SMTP standard (Fastmail, Proton Bridge, iCloud, auto-hébergé — brouillon d'abord par défaut)** : essayé de bout en bout sur un serveur local Dovecot + Postfix, *pas encore essayé sur une boîte hébergée* — commencez en mode brouillon et vérifiez le résultat dans votre client mail. Ajoutez un bloc `[account.<slug>]` avec `provider = imap` dans `assistant.ini` et rangez les identifiants dans la base avec `visum connection --settings --connector imap` (jamais dans un fichier). Intégré au binaire (bibliothèque standard Go seule), lecture seule de la boîte de réception, relecture MIME stricte et **mode brouillon seul** (`SEND_MODE=draft`) par défaut. Guide complet : [CONNECTEUR_IMAP.md](CONNECTEUR_IMAP.md).
- **Connecteurs supplémentaires, qui arrivent avec la 1.7.0** : [`jmap`](CONNECTEUR_JMAP.md), [`caldav`](CONNECTEUR_CALDAV.md), [`lark`](CONNECTEUR_LARK.md), [`mattermost`](CONNECTEUR_MATTERMOST.md), [`bluesky`](CONNECTEUR_BLUESKY.md), [`slack`](CONNECTEUR_SLACK.md). Ils sont intégrés au binaire, vérifiés hors ligne seulement et pas encore testés sur des comptes réels.

## Cloisonnement par utilisateur séparé (facultatif)

Durcissement facultatif, quand l'agent tourne sous un **autre utilisateur système** que le propriétaire de la base et des jetons ([#338](https://github.com/human-in-command/visum/issues/338), [#681](https://github.com/human-in-command/visum/issues/681)). Un utilisateur système `visum` dédié possède tout ; l'agent ne parle à Visum que par un socket Unix local (`visum serve` / mode socket, [#679](https://github.com/human-in-command/visum/issues/679)) : aucun port réseau, et l'utilisateur de l'agent n'a jamais besoin de lire `assistant.db`, `assistant.ini` ni les jetons. Le reste de ce guide (points 3 à 6) va toujours : lance-le **en tant qu'utilisateur Visum** ; l'utilisateur de l'agent retrouve ensuite le résultat par le socket.

Ce n'est pas un coffre non plus : tout ce que la CLI elle-même autorise par le socket reste autorisé, `setting set` compris, et un utilisateur root lit toujours la base. Voir `.github/SECURITY.md` (en anglais).

**→ demander au titulaire** son accord avant : cela crée un utilisateur système, un groupe et un service système sur sa machine.

### Linux (systemd)

Les modèles durcis sont dans [deploy/linux-systemd-separate-user/](../../deploy/linux-systemd-separate-user/README.md) (en anglais) : un `visum.service` activé par socket qui lance `visum serve` sous l'utilisateur `visum` dans un bac à sable strict, avec `visum.socket` propriétaire de `/run/visum/visum.sock` (`0660`). Suis ce README pas à pas (comptes, répertoire d'exécution, unités) ; en bref :

1. Crée l'utilisateur du service et le groupe des clients, et ajoute-y chaque utilisateur agent :
   ```sh
   sudo useradd --system --home-dir /var/lib/visum --create-home --shell /usr/sbin/nologin visum
   sudo groupadd --system visum-clients
   sudo usermod -aG visum-clients <utilisateur-agent>
   ```
2. L'état et la configuration n'appartiennent qu'à l'utilisateur Visum : `/var/lib/visum` et `/etc/visum` en `0700`, `assistant.db` et `assistant.ini` en `0600` (les unités et le README l'imposent). Le socket `/run/visum/visum.sock` est en `0660`, propriétaire `visum:visum-clients` ; son répertoire parent n'est **pas** accessible en écriture à son groupe — sinon `visum serve` refuse d'y créer le socket.
3. Installe `visum.socket` et `visum.service` du README, puis `systemctl enable --now visum.socket`. Le démon démarre à la première connexion, et le serveur journalise une ligne d'audit par requête sur sa sortie d'erreur (`journalctl -u visum.service`) : `visum serve: uid N pid P: <objet> <verbe>`.

Pointe l'agent sur le socket : `VISUM_SOCKET=/run/visum/visum.sock` (ou l'option globale `visum --socket /run/visum/visum.sock state`). Chaque appel est transmis entier et tourne sous l'utilisateur Visum ; le code de sortie revient tel quel.

« En tant qu'utilisateur Visum » veut dire avec les variables du service, sinon les jetons vont dans une autre base que celle du démon :

```sh
sudo -u visum env HOME=/var/lib/visum ASSISTANT_CONF=/etc/visum/assistant.ini ASSISTANT_DB=/var/lib/visum/assistant.db ASSISTANT_PIECES=/var/lib/visum/pieces visum connection
```

L'installateur de l'étape 6 ne s'applique pas ici. Planifiez la collecte, la sauvegarde et le contrôle de santé par des unités **système** avec `User=visum` et les mêmes variables, comme le montre le [README](../../deploy/linux-systemd-separate-user/README.md#schedule-collection-backup-and-health). `detach = 1` ne marche pas dans ces unités (il demande `systemd-run --user`, et un compte système n'a pas de session utilisateur) : utilisez `mode = none`, une `command` sans `detach` servant de court relais vers un lanceur dédié, ou un pont. Voir [Wake-ups](../../deploy/linux-systemd-separate-user/README.md#wake-ups).

### macOS (LaunchDaemon)

Visum n'a pas d'activation de socket par launchd : le démon crée son propre socket. Un LaunchDaemon lance `visum serve` sous l'utilisateur Visum :

1. Crée l'utilisateur et le groupe des clients, et ajoute-y l'utilisateur agent :
   ```sh
   sudo sysadminctl -addUser visum -shell /usr/bin/false
   sudo dseditgroup -o create -r "Clients Visum" visum-clients
   sudo dseditgroup -o edit -a <utilisateur-agent> -t user visum-clients
   ```
2. Répertoires (le répertoire parent du socket doit appartenir à l'utilisateur Visum et n'être **pas** accessible en écriture à son groupe, sinon `visum serve` refuse de démarrer) :
   ```sh
   sudo mkdir -p /usr/local/var/visum
   sudo chown visum:visum-clients /usr/local/var/visum
   sudo chmod 0750 /usr/local/var/visum          # répertoire du socket : le groupe traverse, n'écrit pas
   sudo -u visum mkdir -p /usr/local/var/visum/etat /usr/local/var/visum/etc
   sudo -u visum chmod 0700 /usr/local/var/visum/etat /usr/local/var/visum/etc   # état et configuration : 0700
   ```
   La base et le fichier de configuration qu'ils contiennent sont en `0600` (défauts de Visum). Range `assistant.ini` en `/usr/local/var/visum/etc/assistant.ini`, propriétaire `visum`.
3. `/Library/LaunchDaemons/local.visum.serve.plist` (ajuste le chemin du binaire ; `/usr/local/bin/visum` doit être lisible par l'utilisateur `visum`) :
   ```xml
   <?xml version="1.0" encoding="UTF-8"?>
   <!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
   <plist version="1.0">
   <dict>
       <key>Label</key><string>local.visum.serve</string>
       <key>UserName</key><string>visum</string>
       <key>ProgramArguments</key>
       <array>
           <string>/usr/local/bin/visum</string>
           <string>serve</string>
           <string>--socket</string>
           <string>/usr/local/var/visum/visum.sock</string>
       </array>
       <key>EnvironmentVariables</key>
       <dict>
           <key>ASSISTANT_DB</key><string>/usr/local/var/visum/etat/assistant.db</string>
           <key>ASSISTANT_CONF</key><string>/usr/local/var/visum/etc/assistant.ini</string>
       </dict>
       <key>RunAtLoad</key><true/>
       <key>KeepAlive</key><true/>
       <key>StandardErrorPath</key><string>/usr/local/var/visum/etat/serve.log</string>
   </dict>
   </plist>
   ```
   Vérifie-le (`plutil -lint`), puis charge-le :
   ```sh
   sudo plutil -lint /Library/LaunchDaemons/local.visum.serve.plist
   sudo launchctl bootstrap system /Library/LaunchDaemons/local.visum.serve.plist
   ```
   Le socket est créé en `/usr/local/var/visum/visum.sock`, mode `0660`, groupe `visum-clients`. Une limite, dite clairement : sous macOS le serveur ne peut pas savoir qui l'appelle, il journalise `uid ?` là où Linux donne l'uid de l'appelant.

Pointe l'agent sur le socket : `VISUM_SOCKET=/usr/local/var/visum/visum.sock`.

**Windows** : le cloisonnement par utilisateur séparé n'existe pas (pas de mode socket Unix).

### Liste de vérification

Lance tout ceci en tant qu'**utilisateur agent** ; chaque ligne doit donner le résultat indiqué. `<sock>` est le chemin du socket ci-dessus, `<db>` celui de la base.

```sh
# La base, la configuration et leurs répertoires sont hors d'atteinte :
cat <db>                      # -> Permission denied (Accès refusé)
cat /etc/visum/assistant.ini  # Linux ; sous macOS : /usr/local/var/visum/etc/assistant.ini -> refusé

# Le socket répond, et l'appel tourne avec les données de l'utilisateur Visum :
VISUM_SOCKET=<sock> visum state        # -> sortie normale, code 0
visum --socket <sock> state            # idem

# Un appel servi ne peut pas passer en contrebande une option de fichier
# (le serveur l'ouvrirait avec ses propres droits) :
VISUM_SOCKET=<sock> visum --db /tmp/x.db state ; echo $?   # -> code 2 (socket_path_option)

# Sans le serveur, plus rien ne marche :
sudo systemctl stop visum.socket visum.service    # Linux ; macOS : sudo launchctl bootout system/local.visum.serve
VISUM_SOCKET=<sock> visum state ; echo $?          # -> code 4 (socket_unavailable)
```

Redémarre ensuite (`systemctl start visum.socket` / `launchctl bootstrap …`) : l'appel suivant se reconnecte.

### Composition avec les clés par client

Les clés par client ([#360](https://github.com/human-in-command/visum/issues/360), [#672](https://github.com/human-in-command/visum/issues/672)/[#673](https://github.com/human-in-command/visum/issues/673)) composent avec le mode utilisateur séparé : le titulaire Visum délivre une clé par agent (`visum client-key create --label NOM --role R`, sur son terminal, ou par la socket avec une clé `admin`) et pose `visum setting set access_mode protected` ; chaque client présente alors sa clé avec `VISUM_CLIENT_KEY` (autorisée à franchir la socket) ou `--client-key`, une clé révoquée perd l'accès à son prochain appel, et l'audit des écritures nomme le libellé et le préfixe de la clé — et l'uid du pair de la socket — à chaque écriture (`historique.appelant`, à côté de l'acteur strict de `historique.par`). Détails et limites du modèle de menace : [REFERENCE](REFERENCE.fr.md#mode-protégé-access_mode---client-key) et [SECURITY](../../.github/SECURITY.md). Installer plusieurs agents, de bout en bout : [PLUSIEURS_AGENTS.md](PLUSIEURS_AGENTS.md).

## Brancher un client MCP (facultatif)

Installe d'abord Visum : [obtenir le binaire](#1-obtenir-le-binaire), puis [relier un compte](#4-se-connecter--visum-connection) depuis un terminal, car la connexion d'un compte n'est pas un outil MCP.

`visum mcp` sert les commandes de Visum à un client MCP via l'entrée/sortie standard — stdio uniquement, aucun port réseau. Chaque appel d'outil exécute lui-même la CLI `visum` en processus fils : chaque garde-fou (pre-flight SHA-256, vérification des accords, mandats, plafonds d'envoi) s'applique exactement comme en ligne de commande. Exemple de configuration client stdio :

```json
{
  "mcpServers": {
    "visum": {
      "command": "visum",
      "args": ["mcp"],
      "env": {
        "ASSISTANT_DB": "/chemin/vers/assistant.db",
        "ASSISTANT_CONF": "/chemin/vers/assistant.ini"
      }
    }
  }
}
```

- `ASSISTANT_DB` et `ASSISTANT_CONF` désignent votre base et votre fichier de configuration (il n'existe pas d'option `--config`). `visum mcp` accepte aussi les options globales `--db` et `--as`, avant ou après `mcp` (ex. `visum mcp --db /chemin/vers/assistant.db`).
- Par défaut le serveur liste 30 outils (les lectures, les envois et écritures d'agenda gardés, le oui sur un pre-flight d'agenda, la prise d'un message), au nom de leurs commandes (`wakeup show` donne `wakeup_show`) ; `visum help mcp` les liste. Mettez `"args": ["mcp", "--all-tools"]` quand le client doit atteindre une autre commande (mémoire, règles, dossiers, entretien) : il reçoit alors beaucoup plus de définitions. La [référence du serveur MCP](REFERENCE.fr.md#serveur-mcp-visum-mcp) dit quelles commandes ne sont pas des outils. En mode protégé, donnez au serveur sa clé client (`"env": {"VISUM_CLIENT_KEY": "..."}`) : il ne liste alors que les outils permis au rôle de cette clé. Le résultat de chaque appel est l'enveloppe JSON de la CLI ; une sortie non nulle remonte en résultat d'erreur avec les codes de sortie et d'erreur.
- Une propriété d'outil inconnue est refusée par JSON-RPC `-32602` avant toute exécution, et le serveur refuse de démarrer en mode client socket (`--socket` / `VISUM_SOCKET`).
- Un client MCP va chercher à la demande : réveils et hooks passent toujours par la CLI et le planificateur — voir [DECLENCHEMENT.md](DECLENCHEMENT.md).

## Mettre à jour

Votre base, votre configuration et vos jetons vivent hors du programme, dans votre profil (`~/.local/state/assistant/`, `~/.config/assistant/` ; voir §7 ci-dessus) : une mise à jour n'y touche jamais. Quand la nouvelle version change le schéma de la base (ses notes de version le disent), la base est migrée automatiquement la première fois que cette version l'ouvre. Sur une grosse base (des centaines de milliers de messages), cette première commande prend plusieurs minutes : passé quelques secondes, elle dit sur stderr à quelle étape elle en est ; laissez-la finir, et donnez à l'agent qui la lance un délai d'attente assez long. Toute la migration tient dans une seule transaction : si elle échoue ou est interrompue, la base reste telle qu'avant et la commande suivante recommence. Il lui faut pour cela de la place libre sur le disque. **Faites d'abord une copie, avec la version que vous avez : `visum backup`.** Un binaire plus ancien n'ouvre pas une base migrée : cette copie est le seul retour possible.

- **Binaire** : relancez l'installateur en une ligne (il lance `visum backup` avec la version en place si une base existe, vérifie `SHA256SUMS.txt`, puis remplace le binaire de façon atomique), puis lancez `visum state`. Ou à la main : lancez `visum backup`, téléchargez le nouveau fichier depuis la [dernière release](https://github.com/human-in-command/visum/releases/latest), vérifiez-le avec `SHA256SUMS.txt`, remplacez l'ancien binaire, puis lancez `visum state`. Depuis une version de test (`-rc`), seule la voie manuelle marche : l'installateur en une ligne laisse une version de test en place.
- **Docker** : lancez `visum backup`, puis `docker pull ghcr.io/human-in-command/visum:latest`, et enfin `visum state`.
- **Depuis les sources** : lancez `visum backup`, récupérez le tag de la release dans votre clone, recompilez avec `go build` comme ci-dessus, puis `visum state`.
- **Mise à jour automatisée des mainteneurs** : `tools/update_runtime.py --binary` n'installe un binaire de release que si la CI est passée sur ce commit précis, après une sauvegarde, et garde le précédent ; voir (en anglais) [AGENT_GUIDES/deployment.md](../../AGENT_GUIDES/deployment.md#standalone-binary-update---binary).

**Depuis une installation `0.x`** : votre base, vos réglages et vos jetons sont repris. Lancez `visum backup`, retirez l'ancien paquet (ou l'ancien lien vers un clone) avec l'outil qui l'avait installé, installez le binaire, vérifiez que `visum --version` répond bien depuis lui, lancez `visum state`, puis relancez l'installateur de l'étape 6 pour que les planificateurs pointent sur le binaire. Si la recherche sémantique était installée, relancez `visum search install` ; l'ancien dossier `~/.local/share/assistant/venv` peut être supprimé.

**Depuis la `1.x`** : la 2.0 renomme en anglais les sections, clés et valeurs françaises de `assistant.ini`, et ne lit plus aucun ancien nom. Tant que le fichier n'est pas converti, toute commande qui le lit est refusée avec `config_invalid`, qui dit combien de noms sont à changer et donne les cinq premiers (`visum config migrate` les liste tous) : la collecte planifiée, les sauvegardes et les alertes de santé s'arrêtent, de même que `mcp`, `serve` et `demo`. Lancez `visum backup` avec la 1.x avant d'installer, puis `visum config migrate`, qui ne fait que montrer les changements. **→ demander au titulaire** : montre-lui les changements et attends son oui. Alors seulement, lance `visum config migrate --write`, qui garde une copie de l'ancien fichier à côté et laisse les commentaires et la mise en page tels quels. Terminez par `visum state`. La 2.0 ne change pas la base (schéma 76, comme la 1.11.0). Le réglage de connexion qui se tapait `ENVOI` s'appelle désormais `SEND_MODE`, avec `draft` ou `direct` : les comptes déjà réglés gardent leur mode, seule la saisie change. Un fichier qui porte à la fois l'ancien et le nouveau nom d'un réglage n'est pas touché tant que vous n'en retirez pas un. Un nom anglais que la 1.x ignorait, comme `[general] language` ou une section `[space.<slug>]`, prend désormais effet : lisez les changements avant d'écrire. Pour revenir à la 1.x, remettez d'abord la copie de l'ancien fichier : la 1.x ignore les noms anglais, avec au mieux un avertissement, et des réglages comme `never_write` ne s'appliqueraient plus. L'installateur en une ligne ne revient jamais à une version plus ancienne, et `tools/update_runtime.py` refuse ce cas.

Visum ne cherche jamais de mise à jour de lui-même (aucun appel réseau que vous n'avez pas demandé) : suivez les releases du dépôt sur GitHub pour être prévenu. Lisez les notes des [releases GitHub](https://github.com/human-in-command/visum/releases) : elles listent les changements de la ligne de commande et les ruptures. Si les modèles des planificateurs ont changé, relance l'installateur de l'étape 6 : **→ demander au titulaire** d'abord, comme à la première installation.

- **macOS** : l'installateur réécrit les plists, donc les `EnvironmentVariables` ajoutées à la main (`VISUM_CLIENT_KEY` par exemple) sont perdues : notez-les avant, remettez-les après. Un agent chargé garde son ancienne définition tant qu'il n'est pas rechargé : `launchctl bootout gui/$(id -u) <plist>`, puis `launchctl bootstrap gui/$(id -u) <plist>`.
- **Windows** : les tâches activées le restent, mais l'action de chaque tâche est réécrite pour lancer `visum.exe` directement. Si une tâche lançait un script intermédiaire (pour poser `VISUM_CLIENT_KEY`), remettez cette action.

## Après l'installation

- Reprends `DEMARRER.md` (jour 1, puis l'adoption) : tu mènes le démarrage.
- En entrée de chaque session : `AGENTS.md`, puis `docs/guides/ASSISTANT.md`, puis `visum welcome`.
- Comment tu es réveillé : `DECLENCHEMENT.md`.
