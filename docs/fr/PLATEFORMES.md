> 🇬🇧 [English version](../reference/PLATFORMS.md)

# L'assistant sous Linux, macOS et Windows

> Un seul code. Linux (le poste d'origine) : **aucun changement** (mêmes chemins,
> mêmes unités systemd). macOS : mêmes chemins que Linux, planification par launchd. Windows : chemins sous
> `%APPDATA%` et `%LOCALAPPDATA%`, verrou `LockFileEx`, ACL, Planificateur de tâches. Chaque système lance le même binaire `visum` natif.
> Code : `internal/platform/` et `internal/core/platform_pure.go`.

## Chemins par système

| Quoi | Linux et macOS | Windows |
|---|---|---|
| configuration (`assistant.ini`, sans secret) | `~/.config/assistant/` | `%APPDATA%\assistant\` |
| anciens fichiers Microsoft 365 (`app.env`, `token.json`) : versés dans la base à la première commande, renommés `*.migre` | `~/.config/m365/` | `%APPDATA%\m365\` |
| base `assistant.db` (jetons et réglages des connecteurs compris), verrous `*.lock`, `sauvegardes/`, `pieces/` | `~/.local/state/assistant/` | `%LOCALAPPDATA%\assistant\` |
| journal des écritures `ecritures.log` | à côté de la base (dans son dossier), ou `~/.local/state/m365/` si la base est celle par défaut | à côté de la base (dans son dossier), ou `%LOCALAPPDATA%\m365\` si la base est celle par défaut |
| journaux de la planification | journal systemd (Linux), `~/.local/state/assistant/journaux/` (macOS) | aucun (voir Limites) |
| recherche sémantique (ONNX Runtime, modèles) | `~/.local/share/assistant/` | `.local\share\assistant\` du profil utilisateur |

Les variables d'environnement gardent la priorité partout : `ASSISTANT_CONF` (fichier de configuration),
`ASSISTANT_DB` (base), `ASSISTANT_ECRITURES_LOG`, `ASSISTANT_PIECES`. Puis `[database] path` de `assistant.ini`, puis
le défaut du tableau.
Le journal des écritures (`ecritures.log`) suit la base en cours d'utilisation : `ASSISTANT_ECRITURES_LOG` lorsqu'il est défini ; sinon il reste au chemin historique par défaut lorsque la base est celle par défaut, et sinon il se trouve dans le dossier de cette base.

Sous Windows, dans `assistant.ini`, un `%` littéral s'écrit `%%`, et les variables
(`%LOCALAPPDATA%`) ne sont **pas** développées. Écrire un chemin absolu, ou ne rien écrire (défaut).

## Protection des fichiers

- **Linux, macOS** : comme avant, base, jeton, sauvegardes, verrous et pièces en `600`, dossiers en `700`. `visum state` signale une base lisible par d'autres.
- **Windows** : `chmod` ne protège rien. `installer.ps1` pose sur les quatre dossiers (configuration et état, `assistant`
  et `m365`) une ACL **réservée à l'utilisateur courant** : héritage retiré, contrôle total pour son seul SID, hérité par
  tout ce qui est créé dedans (`icacls <dossier> /inheritance:r /grant:r "*<SID>:(OI)(CI)F" /T`).
  `visum state` relit ces ACL (`icacls`) et avertit si un autre compte y a accès ou si l'héritage n'est pas retiré
  (`base.protection` : `acl réservée au titulaire` ou `acl à revoir`).
  Conséquence voulue : SYSTEM et Administrateurs n'y ont plus accès (un administrateur peut toujours en reprendre la
  propriété) ; un logiciel de sauvegarde qui tourne en SYSTEM ne lira pas ces dossiers.
- **Pièces jointes** (`visum mail …`, `--attach`) : jamais un fichier des dossiers de secrets ou d'état.
  Linux et macOS : `~/.config`, `~/.ssh`, `~/.gnupg`, `~/.local/state/m365*`, `~/.local/state/assistant` (macOS : sans
  tenir compte de la casse, comme APFS). Windows : `AppData\Roaming` entier (l'équivalent de `~/.config`),
  `AppData\Local\assistant`, `AppData\Local\m365*`, `.config`, `.ssh`, `.gnupg`, sans tenir compte de la casse.

## Installer la planification

Les planificateurs lancent `collect` toutes les 5 min, `collect --teams` chaque minute et `backup` une fois
par jour, comme les unités systemd, et `health --notify` toutes les 15 min (le signal d'absence de collecte). La fenêtre horaire (jours ouvrés, 8h-20h, heure locale) est décidée par le code, et
chaque passe prend un verrou : deux passes ne se chevauchent jamais. Aucun installateur n'**active** rien :
l'activation est la bascule, décidée avec le titulaire.

### Linux (poste d'origine, inchangé)

`deploy/linux-systemd/installer.sh` copie les unités user, puis
`systemctl --user enable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer assistant-sante.timer`.

Les minuteries utilisateur s'arrêtent à la fermeture de la dernière session. Sur un serveur sans session ouverte en permanence, lancez `loginctl enable-linger <utilisateur>` (l'installateur ne fait qu'afficher cette note). La minuterie de sauvegarde est en `Persistent=true` : une sauvegarde manquée pendant que le poste était éteint part au démarrage suivant.

Le signal d'absence de collecte (`assistant-sante.timer`, toutes les 15 min, `Persistent=true`) lance `visum health --notify`.
Les unités de collecte et de Teams le désignent par `OnFailure=` : après une passe en échec, la vérification part tout de
suite, et n'alerte que si un verdict est dégradé.

Regarder et arrêter :

```sh
systemctl --user list-timers 'assistant-*'
journalctl --user -u assistant-collecte.service -n 50
systemctl --user disable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer assistant-sante.timer
```

### macOS (launchd)

Prérequis : le binaire `visum` (`~/.local/bin/visum`, `/usr/local/bin/visum`, `/opt/homebrew/bin/visum`, ou dans le `PATH`).

```sh
sh deploy/macos/installer.sh                 # ou VISUM_BIN=/chemin/visum sh deploy/macos/installer.sh
```

Il crée `~/.config/assistant`, `~/.config/m365`, `~/.local/state/assistant/journaux` et `~/.local/state/m365` en `700`,
puis copie dans `~/Library/LaunchAgents` les quatre agents, qui lancent le binaire retenu :

| Agent | Commande | Période |
|---|---|---|
| `local.assistant.collecte` | `collect` | toutes les 5 min (`StartInterval` 300) |
| `local.assistant.teams` | `collect --teams` | chaque minute (`StartInterval` 60) |
| `local.assistant.sauvegarde` | `backup` | chaque jour à 12h30, heure locale |
| `local.assistant.sante` | `health --notify` | toutes les 15 min (`StartInterval` 900) |

Priorité basse (`Nice` 15, `LowPriorityIO`, `ProcessType` Background), comme les unités systemd. La sortie standard
est jetée ; la sortie d'erreur va dans `~/.local/state/assistant/journaux/<agent>.log`.

Activer, puis arrêter :

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.assistant.collecte.plist   # idem teams, sauvegarde, sante
launchctl bootout gui/$(id -u)/local.assistant.collecte
```

### Windows (Planificateur de tâches)

Prérequis : le binaire de la release, par défaut en `%LOCALAPPDATA%\visum\visum.exe`.

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File deploy\windows\installer.ps1
```

Il :
1. trouve `visum.exe` (`-Visum C:\…\visum.exe`, `VISUM_BIN`, le chemin par défaut, puis le `PATH`) ;
2. crée `%APPDATA%\assistant`, `%APPDATA%\m365`, `%LOCALAPPDATA%\assistant`, `%LOCALAPPDATA%\m365` et y pose l'ACL ;
3. crée, **désactivées** quand elles sont nouvelles, les tâches du dossier `\Assistant\` du Planificateur :

| Tâche | Commande | Période | Durée au plus |
|---|---|---|---|
| `\Assistant\collecte` | `collect` | toutes les 5 min | 8 min |
| `\Assistant\teams` | `collect --teams` | chaque minute | 3 min |
| `\Assistant\sauvegarde` | `backup` | chaque jour à 12h30 (rattrapée si le poste était éteint) | 30 min |
| `\Assistant\sante` | `health --notify` | toutes les 15 min (rattrapée si le poste était éteint) | 2 min |

Elles lancent `visum.exe …` (une fenêtre de console peut clignoter), priorité basse, une seule instance à la fois, et seulement quand l'utilisateur a ouvert sa session. Activer, puis arrêter :

```powershell
Enable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte     # idem teams, sauvegarde, sante
Disable-ScheduledTask -TaskPath '\Assistant\' -TaskName collecte
```

L'installateur est rejouable : il repose l'ACL et recrée les tâches. Une tâche activée le reste, une tâche nouvelle ou désactivée reste désactivée ; une action personnalisée (script intermédiaire) est remplacée, avec un avertissement.

## Se connecter à Microsoft 365

1. `visum connection --settings`, puis saisir `TENANT_ID=…` et `CLIENT_ID=…` (reçus par un canal sûr ; saisie
   masquée) et une ligne vide : ils sont rangés dans la base, jamais dans un fichier ;
2. `visum connection` : la commande affiche une adresse
   (`https://microsoft.com/devicelogin`) et un code, à saisir dans le navigateur avec le compte du titulaire ; elle
   attend la validation (15 min au plus) puis range le jeton dans la base ;
3. `visum connection --state` : validité, expiration et droits du jeton, noms des réglages rangés (lecture de la base,
   sans appel réseau ; une connexion que le fournisseur a refusé de renouveler est dite telle, avec la commande pour se
   reconnecter).

La connexion demande une liste **fixe** de droits (`internal/connectors/m365/signin.go`) : ceux du renouvellement plus
`Calendars.ReadWrite` et `Mail.ReadWrite`, rien de plus (le tenant interdit le consentement utilisateur : un droit hors
du consentement de l'administrateur bloquerait la connexion). Les [clés `mail`, `calendar` et `chat`](INSTALLER.md#choisir-ce-que-visum-peut-faire--mail-calendar-chat) d'un compte réduisent cette liste. Le jeton, le refresh token et le device code ne sont
jamais affichés ni rendus ; un refus de Microsoft rend son code `AADSTS…` et son message.
Le jeton se renouvelle seul ensuite ; s'il meurt ou si Microsoft le refuse, lancer `visum connection --connector m365`.

Ordre conseillé : installateur (dossiers protégés) → `assistant.ini` → `connection --settings` → `connection` → `state` (droits,
protection) → activation de la planification.

## Cloisonnement par utilisateur séparé (facultatif)

Mode facultatif : Visum tourne sous un utilisateur système dédié et l'agent ne lui parle que par un socket Unix local (`visum serve`, aucun port réseau). Mise en place et vérification complètes : [docs/fr/INSTALLER.md](INSTALLER.md#cloisonnement-par-utilisateur-séparé-facultatif) ; modèles Linux durcis dans `deploy/linux-systemd-separate-user/` (en anglais).

- **Linux** : activation de socket par systemd (`visum.socket` crée le socket en `0660`, `visum.service` lance le démon en bac à sable sous l'utilisateur `visum`). Le serveur journalise une ligne d'audit par requête, avec l'uid de l'appelant (`journalctl -u visum.service`).
- **macOS** : pas d'activation de socket par launchd dans Visum — un LaunchDaemon lance `visum serve --socket CHEMIN` sous l'utilisateur `visum`, dans un répertoire à cet utilisateur, partagé avec le groupe des agents, non accessible en écriture au groupe. L'uid de l'appelant n'est **pas** journalisé sous macOS (`uid ?`).
- **Windows** : indisponible (pas de mode socket Unix).

## Limites

- **Recherche sémantique** : indisponible sur les Mac Intel (aucune version figée d'ONNX Runtime pour eux) ; la recherche par mots exacts reste.
- **Windows, journaux** : la sortie des tâches planifiées n'est pas conservée. Les passes en échec restent visibles dans la base : `visum collection state`, `visum state` (`recent_failures`).
- **Windows, session** : les tâches ne tournent que session ouverte (comme un agent launchd de l'utilisateur).
- **Windows, jeton sous `%APPDATA%`** : avec un profil itinérant (entreprise), ce dossier est copié
  sur le serveur du domaine ; sur un poste personnel ou Azure AD sans itinérance, rien ne sort du poste.
- **Windows, `AppData` redirigé** hors du profil : les dossiers interdits aux pièces jointes sont cherchés sous le
  profil (`%USERPROFILE%`) ; une redirection ailleurs n'est pas couverte.
- **macOS** : `StartInterval` ne rattrape pas les passes manquées pendant la veille (la suivante suffit) ; la
  sauvegarde manquée pendant la veille est lancée au réveil, pas si le Mac était éteint. Les journaux d'erreur
  (`journaux/*.log`) ne tournent pas. macOS affiche une notification « éléments d'arrière-plan ajoutés » à l'activation.
- **Sans pont de contrôle** : un titulaire sans pont de contrôle règle `[notification] mode = command` (avec `detach = 1`), ou `none` ; `notes` seulement avec un compte Microsoft 365.

## État de la vérification par système

Le développement et la CI tournent sous Linux (tests purs avec systèmes simulés). Le workflow de release compile aussi les binaires macOS et Windows. Restent à vérifier sur un vrai poste :

- **macOS** : `installer.sh` (`plutil -lint`, `launchctl bootstrap`), les quatre agents (périodes, `Nice`, journal
  d'erreur), `collect` sous launchd ;
- **Windows** :
  - `installer.ps1` sous Windows PowerShell 5.1 ; le déclencheur répété sans `-RepetitionDuration` doit durer indéfiniment ;
  - l'ACL posée par SID, et sa relecture par `visum state` (sortie d'`icacls` en page de code OEM, compte Azure AD
    affiché `AzureAD\nom`) ;
  - le verrou de fichier entre deux passes (une deuxième `collect --teams` lancée pendant la première doit rendre
    « une autre collecte Teams est en cours ») et le verrou bloquant du renouvellement du jeton ;
  - les accents à la console et les tâches planifiées ;
  - la réexécution d'`icacls /inheritance:r /grant:r "*<SID>:(OI)(CI)F" /T` sur des fichiers déjà présents (ils doivent rester lisibles et modifiables par le titulaire) ;
  - `visum search install` ;
- **les deux** : `visum connection` contre Microsoft (testé avec un faux client HTTP seulement).
