> 🇬🇧 [English version](../guides/IMAP_CONNECTOR.md)

# Connecteur IMAP / SMTP : activation

> **Essayé sur un serveur local Dovecot + Postfix, pas encore sur une boîte hébergée.** La connexion (IMAPS/SMTPS et STARTTLS), le verdict DMARC via `IMAP_AUTHSERV_ID`, la collecte en lecture seule, la lecture, la recherche, les pièces jointes, les brouillons, l'envoi direct et les messages non latins ont été essayés de bout en bout sur Dovecot + Postfix local ; aucun fournisseur hébergé (Fastmail, Proton Mail Bridge, iCloud, Infomaniak, OVH) n'a encore été essayé. Commencez en mode brouillon et vérifiez le résultat dans votre client mail.

Accède à toute boîte mail standard via **IMAP** et **SMTP**, avec la seule bibliothèque standard Go — prévu pour Fastmail, Proton Mail Bridge, iCloud Mail, Infomaniak, OVH, Postfix/Dovecot et tout fournisseur conforme RFC-5322.

Mêmes garde-fous `preflight` (SHA-256), même parole du titulaire (`--approval`), mêmes mandats et styles d'écriture.
Aucun mail ne part seul, et **par défaut rien ne part du tout** : Visum dépose uniquement un brouillon dans le dossier Brouillons IMAP (`APPEND \Draft`).

## 1. Configuration unifiée multi-espaces / multi-comptes

Visum gère **tous vos espaces, comptes et connecteurs dans une seule base SQLite (`assistant.db`) et un seul `assistant.ini`**, avec cloisonnement strict du Pre-Flight par espace.

`~/.config/assistant/assistant.ini` (Windows : `%APPDATA%\assistant\assistant.ini`) :

```ini
[espace.perso]
nom = Personnel
categorie = perso
actif = 1

[compte.mail-perso]
espace = perso
provider = imap
identifiant = vous@exemple.org
envoi_mode = brouillon

[notification]
; sans compte Microsoft 365, il n'y a pas de chat de notes Teams : none, ou command avec commande_reveil
mode = none
```

> **Rétrocompatibilité** : les configurations mono-connecteur (`[connecteur] module = imap`) ou multi-connecteurs simples (`[connecteurs] actifs = m365, gmail, imap`) restent 100 % prises en charge. Passez `actif = 0` sous `[espace.<slug>]` pour mettre en pause tout un espace.

Cibler ce compte depuis la CLI :

```bash
visum connection --account mail-perso
visum collect --account mail-perso
visum collect                      # collecte tous les comptes actifs (isolation d'erreur par compte)
```

*(Toute opération sur un objet existant — `mail thread --message ID`, `mail reply`, `attachment read` — route automatiquement vers le bon compte/connecteur sans avoir à préciser `--account`.)*

## 2. Identifiants dans la base

Lancer `visum connection --settings --connector imap`, saisir chaque ligne (la saisie est masquée), puis une ligne vide. Les identifiants sont rangés dans la table `secret` de `assistant.db` (en `0600`), jamais dans un fichier :

```ini
IMAP_HOST=imap.exemple.org
IMAP_USER=vous@exemple.org
IMAP_PASSWORD=votre-mot-de-passe-application
```

Clés facultatives (une ligne `CLE=VALEUR` chacune, sans commentaire sur la ligne : tout ce qui suit `=` est la valeur) :

| Clé | Défaut | Sens |
|---|---|---|
| `IMAP_SSL` | `1` | `1` = IMAPS (993), `starttls` = STARTTLS (143), `0` = clair (déconseillé) |
| `IMAP_PORT` | `993` | |
| `IMAP_FOLDER` | `INBOX` | |
| `IMAP_DRAFTS_FOLDER` | `Drafts` | |
| `IMAP_SENT_FOLDER` | vide | ex. `Sent` : si renseigné, aussi collecté et reçoit la copie des envois SMTP |
| `SMTP_HOST` | `IMAP_HOST` | |
| `SMTP_USER` | `IMAP_USER` | |
| `SMTP_PASSWORD` | `IMAP_PASSWORD` | |
| `SMTP_SSL` | `1` | `1` = SMTPS (465), `starttls` = STARTTLS (587), `0` = clair (déconseillé) |
| `SMTP_PORT` | `465` | |
| `FROM_EMAIL` | `IMAP_USER` | |
| `IMAP_AUTHSERV_ID` | vide | le serveur qui tamponne le courriel de votre fournisseur ; sans lui, DMARC vaut `absent` : voir [Nommer le serveur qui contrôle DMARC](#nommer-le-serveur-qui-contrôle-dmarc) |
| `IMAP_CA_CERT` | vide | chemin d'un fichier PEM contenant un certificat CA de confiance pour TLS IMAP (et SMTP si `SMTP_CA_CERT` est vide) |
| `SMTP_CA_CERT` | vide | chemin d'un fichier PEM contenant un certificat CA de confiance pour TLS SMTP ; repli sur `IMAP_CA_CERT` |
| `ENVOI` | `brouillon` | `brouillon` (défaut sûr) ou `direct` (uniquement sur ordre explicite) |

Relancer `--settings` ne change que les clés saisies ; une valeur vide (`ENVOI=`) retire la clé. Une clé inconnue est refusée.

> **Sécurité** : `IMAP_PASSWORD` et `SMTP_PASSWORD` ne sont jamais renvoyés par `visum connection --state` (qui ne liste que les noms des clés rangées), jamais journalisés et jamais inclus dans un message d'erreur ; `visum backup` les copie avec le reste de la base. Utilisez toujours un **mot de passe d'application** dédié plutôt que le mot de passe principal.
>
> **Mise à jour d'une version antérieure** : la première commande verse `~/.config/imap/app.env` (ou le fichier désigné par `VISUM_IMAP_ENV` / `IMAP_ENV`) dans la base et le renomme `app.env.migre` ; supprimer cette copie une fois tout vérifié.

### Exemples de fournisseurs courants

| Fournisseur | `IMAP_HOST` / `IMAP_SSL` / `IMAP_PORT` | `SMTP_HOST` / `SMTP_SSL` / `SMTP_PORT` | Remarques |
|---|---|---|---|
| **Fastmail** | `imap.fastmail.com` / `1` / `993` | `smtp.fastmail.com` / `1` / `465` | Créer un mot de passe d'application (`Settings → Privacy & Security`) |
| **iCloud Mail** | `imap.mail.me.com` / `1` / `993` | `smtp.mail.me.com` / `starttls` / `587` | Mot de passe d'application requis ; `IMAP_SENT_FOLDER=Sent Messages` |
| **Infomaniak** | `mail.infomaniak.com` / `1` / `993` | `mail.infomaniak.com` / `1` / `465` | `IMAP_SENT_FOLDER=Sent` |
| **Proton Mail Bridge** | `127.0.0.1` / `starttls` / `1143` | `127.0.0.1` / `starttls` / `1025` | Mot de passe et ports locaux fournis par Proton Bridge ; un abonnement Proton payant est requis |
| **Auto-hébergé (Dovecot/Postfix)** | `mail.votredomaine.org` / `1` / `993` | `mail.votredomaine.org` / `starttls` / `587` | Certificat TLS validé de façon standard |

### Certificat CA TLS personnalisé (Proton Mail Bridge et CA privées)

Proton Mail Bridge sert son propre certificat TLS, signé par une CA absente du magasin de confiance système. Pour s'y connecter, exporter le certificat de Bridge (« Export TLS certificates » dans les réglages avancés de Bridge) puis stocker son chemin :

```ini
IMAP_CA_CERT=/chemin/vers/proton-bridge-ca.pem
```

`SMTP_CA_CERT` est facultatif : vide, `IMAP_CA_CERT` est réutilisé pour SMTP. Ne le renseigner que si IMAP et SMTP utilisent des certificats différents. Un abonnement Proton payant est requis pour utiliser Bridge. Proton Mail Bridge n'a pas encore été vérifié contre une instance Bridge réelle.

### Nommer le serveur qui contrôle DMARC

Visum ne lit le verdict DMARC d'un courriel reçu que dans un en-tête `Authentication-Results` écrit par le serveur de votre fournisseur, celui que nomme `IMAP_AUTHSERV_ID`. Sans ce réglage, `dmarc` vaut `absent` et les règles de suivi ignorent ce que pose l'expéditeur (identifiant de liste, envoi automatique, importance…). Pour trouver le nom :

1. Faire envoyer un courriel à la boîte depuis une autre adresse, ou ouvrir un courriel reçu de l'extérieur de votre organisation.
2. Afficher ses en-têtes complets et prendre la première ligne `Authentication-Results:` (la plus haute). Le nom après les deux-points, avant le premier `;`, est le serveur, par exemple `mx.exemple.org`. Un numéro de version après lui (`mx.exemple.org 1`) ne fait pas partie du nom.
3. Relancer `visum connection --settings --connector imap` et ajouter `IMAP_AUTHSERV_ID=mx.exemple.org`.

Seul un en-tête portant exactement ce nom est lu : celui écrit sous un autre nom est ignoré, et un mauvais nom donne `absent`, comme l'absence de réglage. `visum health` montre `authserv_id_set` pour chaque compte IMAP : `true` dès que le réglage est présent.

Le réglage vaut pour les courriels collectés après sa pose. Un courriel déjà rangé garde le verdict avec lequel il a été lu : `message refetch-mail-fields` ne relit que les courriels rangés sans leurs champs typés ou avec des champs d'un analyseur plus ancien.

**Limite de confiance** : un expéditeur peut écrire lui-même un en-tête `Authentication-Results` au nom de votre fournisseur. Visum lit le plus haut à ce nom ; le réglage n'est donc sûr que si votre fournisseur appose cet en-tête sur chaque courriel reçu.

## 3. Connexion et première passe

```bash
visum connection --state --account mail-perso   # vérification hors ligne (droits et mode d'envoi, sans réseau)
visum connection --account mail-perso          # teste la connexion IMAP et l'accès au dossier (lecture seule)
visum collection seed --account mail-perso   # l'existant est enregistré « clos », aucun réveil
visum collect --account mail-perso          # collecte les nouveaux UID sans jamais marquer lu
```

La collecte ouvre les dossiers IMAP en mode `readonly=True` : l'état lu/non lu de votre boîte n'est jamais modifié.

Le délai réseau (30 s) court tant que rien n'arrive, pas sur la durée d'un mail entier.

**Aucun mail seul n'arrête un compte.** La taille d'un mail est demandée avant son contenu. Au-delà de 25 Mio, il est collecté coupé : ses en-têtes et son premier Mio (les en-têtes seuls si le serveur n'a pas la lecture partielle). Son corps se termine par une ligne qui le dit, et ses pièces jointes ne se téléchargent ni ne se transfèrent. Un mail que le serveur refuse de donner, vide ou illisible, est mis de côté : la passe continue, avertit en le nommant et inscrit un trou `unreadable_message`. Une coupure arrête toujours la passe, qui relit les mêmes mails ensuite.

Une passe dont le serveur refuse d'ouvrir `IMAP_FOLDER` échoue : son repère n'avance pas et `health` la compte. Un `IMAP_SENT_FOLDER` refusé donne un avertissement. Un dossier jamais lu fait sa première passe la première fois qu'il s'ouvre.

## 4. Lire, chercher et écrire

```bash
visum mail search "facture" --account mail-perso            # recherche IMAP SEARCH TEXT à la source
visum mail thread --message ID                                  # tout le fil (References / In-Reply-To)
visum preflight open --action mail --mail-operation reply --message ID --topic "…" --commitment no
visum preflight confirm PF-N --text "…"
visum mail reply --message ID --text "…" --preflight PF-N --approval "notes <id>" --draft
```

Chaque écriture construit le message RFC-5322 / MIME, **le relit en mémoire** et compare strictement destinataires (avec contrôle de liste noire), pièces jointes et sujet **avant** tout appel IMAP `APPEND` ou SMTP `sendmail`. Une copie cachée (`--bcc`) reste dans le brouillon et dans la copie de `IMAP_SENT_FOLDER`, part par l'enveloppe SMTP seulement et est retirée du mail remis (vérifié à nouveau avant `sendmail`) : les autres destinataires ne la voient jamais.

| Geste | Exige | Effet |
|---|---|---|
| `… --dry-run` | rien | évalue les garde-fous et montre les appels prévus, n'écrit rien |
| `… --draft` | pre-flight confirmé **et** proposition validée ou parole (`--approval`) | MIME vérifié, déposé dans `IMAP_DRAFTS_FOLDER` (`\Draft`) — **non envoyé** ; une seule fois par pre-flight |
| sans `--draft`, `ENVOI=brouillon` | — | refus `mode_brouillon` |
| sans `--draft`, `ENVOI=direct` | pre-flight confirmé **et** proposition validée ou parole (`--approval`) | MIME vérifié, envoyé via SMTP (et archivé dans `IMAP_SENT_FOLDER` si configuré) ; jamais rejoué sur erreur incertaine. Si le serveur refuse une partie des destinataires, l'envoi est enregistré comme parti, `refused_recipients` les liste et le message d'origine revient en `to_reply` |

`ENVOI=direct` ne se pose que sur ordre explicite du titulaire.

**Marque dans la boîte** (coupée par défaut, `setting set marking 1`, ou `message mark`) : pose `\Flagged`. Le drapeau est lu sous `EXAMINE` ; le dossier n'est ouvert avec `SELECT` que s'il diffère, pour ce seul `UID STORE`.

## 5. Limites

- **Mails seuls** : ni chat, ni réactions, ni agenda (IMAP/SMTP standard uniquement).
- **Pas de rattrapage historique** (`collection history`). La première passe lit les derniers mails de chaque dossier ; ensuite, seuls ceux qui arrivent après sont collectés, jamais les plus anciens. Un dossier ajouté plus tard (`IMAP_SENT_FOLDER`) commence lui aussi par ses derniers mails.
- **Un mail déplacé vers la boîte de réception** compte comme nouveau, sauf si Visum l'a déjà.
- **Un dossier renuméroté par son serveur** (`UIDVALIDITY`) repart de ce moment-là, avec un avertissement et un trou `uidvalidity_reset`. La même `collect` relit le dossier sur cette fenêtre, élargie d'une heure à chaque bout ; un mail que le serveur date plus loin que cela peut encore manquer. Un trou clos sans qu'un mail ait été lu le dit (`nothing_read`), et `health` liste les trous non remplis.
- **Domaines publics** (`gmail.com`, `fastmail.com`, `icloud.com`, `proton.me`, `outlook.com`, etc.) : pas de domaine « interne », tout destinataire est signalé comme externe. Les domaines propres d'entreprise ou personnels sont reconnus comme internes.
- **Taille maximale MIME** : 20 Mo pièces jointes comprises.
- **Une seule adresse principale** (`FROM_EMAIL`, par défaut `IMAP_USER`) : un mail adressé uniquement à un alias non configuré ne déclenche pas de réveil destinataire direct.
- **Un transfert** cite l'original en texte brut et reprend ses pièces jointes (pas les images intégrées dans le corps HTML).
- **Une réponse** renseigne les en-têtes `In-Reply-To` et `References` pour conserver le fil, sans citer le corps du message d'origine.
