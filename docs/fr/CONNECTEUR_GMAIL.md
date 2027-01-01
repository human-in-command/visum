> 🇬🇧 [English version](../guides/GMAIL_CONNECTOR.md)

# Connecteur Gmail & Google Calendar : activation

Mails d'un compte Google par l'API Gmail **et tous les agendas Google accessibles** (agenda principal + agendas partagés) par l'API Google Calendar v3, bibliothèque standard Go seule. Mêmes pre-flight, mêmes paroles (`--approval`), mêmes mandats.
Aucun mail ne part seul, et **par défaut rien ne part du tout** : l'application ne crée que des brouillons.

La collecte tourne sur un compte Google réel. Les tests du dépôt, eux, se jouent contre un double de l'API : ils
n'appellent jamais Google.

## 1. Configuration unifiée multi-espaces / multi-comptes

Visum gère désormais **tous vos espaces, comptes et connecteurs dans UNE seule base SQLite (`assistant.db`) et un seul `assistant.ini`**, avec cloisonnement strict du Pre-Flight par espace et détection de conflits croisés entre agendas. Il n'est plus nécessaire de créer une seconde base `gmail.db` séparée.

`~/.config/assistant/assistant.ini` :

```ini
[space.pro]
name = Entreprise A
category = work
active = 1

[space.perso]
name = Personnel
category = personal
active = 1

[account.m365-pro]
space = pro
provider = m365
identifier = vous@entreprise-a.test
send_mode = direct

[account.google-perso]
space = perso
provider = gmail
identifier = vous@gmail.com
send_mode = draft
; * = tous les agendas Google non masqués (principal + partagés) ; ou noms/IDs séparés par des virgules
calendars = *

[notification]
; sans compte Microsoft 365, il n'y a pas de chat de notes Teams : none, ou command avec wakeup_command
mode = none
```

> **Rétrocompatibilité** : les configurations mono-connecteur (`[connector] module = gmail`) ou multi-connecteurs simples (`[connectors] active = m365, gmail`) restent 100 % prises en charge. Pour mettre en pause tout un espace (ex. pendant des congés), passez `active = 0` sous `[space.<slug>]`.

Cibler ou filtrer un espace, un compte ou un outil depuis la CLI :

```bash
visum connection --account google-perso
visum collect --account google-perso
visum collect                                  # collecte tous les comptes actifs, erreurs isolées par compte (la passe planifiée : pas de minuteur par compte)
visum agenda list --days 14                   # vue unifiée + conflits croisés pro/perso
visum agenda list --category personal --agenda "Famille"
```

*(Toute opération sur un objet existant — `mail thread --message ID`, `mail reply`, `attachment read`, `agenda modify` — route automatiquement vers le bon compte/connecteur sans avoir à préciser `--account` ni `--connector`.)*

## 2. Client OAuth chez Google (une fois, par le titulaire)

1. [Google Cloud Console](https://console.cloud.google.com/) : créer un projet.
2. « API et services » → activer **Gmail API** et **Google Calendar API**.
3. Écran de consentement : type **Externe**, ajouter son adresse en utilisateur de test, droits
   `gmail.readonly`, `gmail.compose` et `https://www.googleapis.com/auth/calendar`.
4. « Identifiants » → « ID client OAuth » → type **Application de bureau**.

Ces droits sont « restreints/sensibles » chez Google : pour un usage personnel, l'avertissement « application non validée »
s'accepte. Tant que l'application reste à l'état « Test », Google fait expirer la connexion au bout de 7 jours ; la passer
« En production » l'évite.

> **Mise à jour d'un jeton existant** : si vous étiez déjà connecté avant l'ajout de Google Calendar, la collecte mails continue sans erreur (un simple avertissement signale le scope manquant). Lancez `visum connection --connector gmail` une fois pour accorder le droit `calendar`.

**Marque dans la boîte** (coupée par défaut) pose une étoile, ce qui demande `gmail.modify`. Ce droit n'est demandé à la connexion qu'une fois le marquage activé (`visum setting set marking 1`) : ajoutez-le à l'écran de consentement, puis relancez `visum connection --connector gmail`, une fois par compte. En attendant, les mails restent à marquer.

## 3. Réglages dans la base

Lancer `visum connection --settings --connector gmail`, saisir chaque ligne (la saisie est masquée), puis une ligne vide :

```
CLIENT_ID=…
CLIENT_SECRET=…
SEND_MODE=draft
```

Les réglages et le jeton OAuth sont rangés dans la table `secret` de `assistant.db` (en 600), jamais dans un fichier ;
aucune commande ne les affiche et `visum backup` les emporte. Un second compte Gmail (`[account.<slug>]` avec son propre
`folder`) a ses propres lignes : ajouter `--account <slug>`. Une valeur vide retire la clé (`SEND_MODE=` revient au mode
brouillon).

Mise à jour d'une version antérieure : la première commande verse `~/.config/assistant/gmail/app.env` et `token.json`
(ou ceux du `folder` d'un compte, ou de `ASSISTANT_GMAIL_DIR`) dans la base et les renomme `*.migre` ; supprimer ces
copies une fois tout vérifié.

## 4. Connexion

```bash
visum connection          # affiche une adresse à ouvrir
visum connection --state   # droits et mode d'envoi, sans réseau
visum collection seed   # l'existant est enregistré « clos », aucun réveil
visum collect          # ensuite : une passe (pas de passe --teams ici)
```

Navigateur sur un autre appareil que le poste : après l'accord, la page `http://127.0.0.1:…` ne s'affiche pas ; copier
son adresse entière et la coller dans le terminal.

Aucune unité systemd n'est livrée pour une seconde instance : copier le service et le timer de collecte (5 min) sous un
autre nom, avec les deux variables ci-dessus.

## 5. Lire et écrire

```bash
visum mail search "from:paul@exemple.test newer_than:7d"   # à la source
visum mail thread --message ID                                   # tout le fil
visum preflight open --action mail --mail-operation reply --message ID --topic "…" --commitment no
visum preflight confirm PF-N --text "…"
visum mail reply --message ID --text "…" --preflight PF-N --approval "fil N msg M" --draft
```

| Geste | Exige | Effet |
|---|---|---|
| `… --dry-run` | rien | montre les refus et les appels, n'écrit rien |
| `… --draft` | pre-flight confirmé **et** proposition validée ou parole | brouillon relu et comparé, **non envoyé** ; une seule fois par pre-flight |
| sans `--draft`, `SEND_MODE=draft` | — | refus `draft_mode` |
| sans `--draft`, `SEND_MODE=direct` | pre-flight confirmé et proposition validée ou parole | brouillon, relecture, envoi ; jamais rejoué |

`SEND_MODE=direct` ne se pose que sur ordre du titulaire.

### Commandes Google Calendar multi-agendas

```bash
visum agenda list --days 14                                   # affiche le nom de l'agenda pour les agendas partagés
visum agenda list --agenda "Famille"                           # filtrer par nom ou identifiant d'agenda
visum preflight open --action agenda --operation create --agenda "Famille" \
  --start 2026-12-10T10:00 --end 2026-12-10T11:00 --commitment yes
visum agenda confirm PF-N --topic "Dentiste" --agenda "Famille" \
  --start 2026-12-10T10:00 --end 2026-12-10T11:00
# montrer le résumé au titulaire et attendre son oui
visum preflight approve PF-N --approval "notes <id>"
visum agenda create --topic "Dentiste" --agenda "Famille" \
  --start 2026-12-10T10:00 --end 2026-12-10T11:00 --preflight PF-N
```

Toutes les écritures d'agenda (`create`, `meeting`, `modify`, `delete`, `reply`) appliquent les mêmes garde-fous `preflight` (SHA-256), mandats/engagements et accord du titulaire (`preflight approve`) que Microsoft 365. `--agenda` vaut `primary` par défaut.

## 6. Limites

- Mails et Google Calendar seuls : ni Google Chat, ni réactions.
- Pas de rattrapage historique (`collection history`).
- Onglets Promotions, Réseaux sociaux, Notifications et Forums : collectés, sans réveil. L'onglet est stocké comme classe de la source du message (`source_class` `other` ; Principale vaut `primary`) ; les mails collectés avant peuvent être remplis par `message refetch-source-class` (lecture seule, `format=minimal`, à sec par défaut).
- Une boîte `gmail.com` n'a pas de domaine « interne » : tout destinataire est signalé, aucun rattachement par le nom.
- Brouillon de 5 Mo au plus, pièces comprises.
- Les alias d'envoi (`sendAs`) comptent comme adresses du propriétaire. La collecte reprend à la position d'historique Gmail : aucun nouveau mail n'est sauté après une longue pause ; si Gmail ne garde plus cet historique, la passe liste les mails récents et avertit, en nommant le compte, que les plus anciens peuvent manquer.
- Un transfert cite l'original **en texte** et reprend ses pièces jointes, pas ses images affichées dans le corps.
- Une réponse ne cite pas le message d'origine ; changer l'objet la sort du fil.
- Certains messages de refus du cœur disent encore « Outlook » ou « Microsoft 365 ».
