> 🇬🇧 [English version](../reference/REFERENCE.md)

# Visum — l'application de l'assistant personnel du titulaire

*(Commande CLI : `visum`, un seul binaire.)*

> **Rôle de ce fichier** : référence technique complète et carte du code de l'application (ce que le
> [README](README.fr.md) présente). Règles du rôle (savoir-être) : le guide du rôle
> (dans le paquet : `docs/guides/ASSISTANT.md`).
> Les **règles d'action** (qui peut envoyer quoi, à qui, avec quelle marque) vivent dans
> le code et dans la base, pas dans les guides : l'outil refuse et dit pourquoi.

Application **sans front, sans port, sans LLM**. Son utilisateur est l'agent « Assistant personnel » (un agent de code) ; le titulaire
lui parle via le pont de contrôle ou par son chat de notes (voir « Notification : avec ou sans pont de contrôle »). Écrite en Go, livrée en un seul binaire (`CGO_ENABLED=0`) avec SQLite intégré.

**Le titulaire** est la personne dont l'assistant gère la messagerie et l'agenda. Dans le code, la base et la
CLI, il s'appelle `owner`. **Un pont de contrôle (`ChannelBridge`)** est l'outil facultatif de fils de discussion entre agents et humains
(section `[bridge]`, mode de notification `bridge`) ; un titulaire sans pont de contrôle s'en passe (`[notification] mode = command`, détaché, recommandé ; ou `none` ; ou `notes` pour un compte Microsoft 365).

## Le principe

1. **Deux timers** : `assistant-teams.timer` (**chaque minute**, 24h/24) lance
   `visum collect --teams --quiet` (chats Teams + chat de notes + chats chauds), `assistant-collecte.timer` (toutes les 5 min)
   lance `visum collect --quiet` (mails + agenda + indexation). Les unités passent `--quiet` : une ligne de résumé par passe
   (comptes, messages insérés, réveils, erreurs) au lieu du rapport complet, qui reste en base (`collection state`) ;
   sans `--quiet`, le rapport complet revient sur la sortie. Chaque passe a son verrou, son recul sur 429 et ses sections de
   curseurs (voir « Teams chaque minute »). Une passe qui ne lit aucun compte sort avec le code de son erreur (`auth_required` 7, `external` 4, ...) : la réponse JSON est `ok: false` avec cette erreur, `--quiet` le dit sur la sortie d'erreur, et `OnFailure=` lance `health --notify`. Une passe où au moins un compte a été lu sort avec `0` et `ok: true`, et nomme chaque compte en échec dans ses avertissements ; les timers continuent. `visum collect` lit tous les comptes actifs : aucun compte n'a besoin de son
   propre minuteur ; la passe Teams saute les comptes sans chat (Gmail, IMAP). La passe complète laisse de côté les comptes dont le connecteur n'a ni mail ni agenda (chats seuls) : la réponse les garde, avec `done: false` et la raison, et un avertissement nomme `collect --teams --account <compte>` tant qu'un tel compte n'a jamais eu de passe de chat réussie seulement (un retard ultérieur se voit dans `health`) ; avec `--account` sur un tel compte, elle est refusée (`unsupported_capability`, sortie 3). Une collecte complète est aussi refusée (sortie 3, commande proposée `collect --teams`) si tous les comptes sélectionnés ne lisent que des chats et qu’aucun n’a encore eu de passe de chat réussie ; elle effectue quand même l’entretien local. Dès qu’au moins un a eu une telle passe, la collecte sans courriel réussit. Les simulations et `watch` gardent leur comportement. Aucune passe n'est enregistrée pour eux : leur mise en service reste à faire tant que la passe de chat n'a pas tourné. Le `fix` de `health`, quand la connexion est valide et que le compte n'a jamais été collecté ou est en retard, nomme la passe à lancer. Les passes de plus de 7 jours sont retirées,
   sauf celles d'où vient un message et les dernières de chaque lecteur. La collecte tourne **jour et nuit** : chaque passe lit tous les comptes, à toute heure, et range tout en base ; seuls les réveils suivent le créneau (jours ouvrés 8h-20h, heure locale, ou les heures de l'espace du compte). Le code applique les règles d'urgence et **ne réveille l'agent que pour 7 motifs** : `owner` (message du titulaire dans
   son chat de notes), `auto_channel`, `urgent`, `topic_to_scope`, `checkpoint` (aux heures de l'horaire de la portée, 8h, 13h et 17h par défaut, seulement s'il y a quelque chose),
   `health`, et `incoming_message` (chaque nouveau message d'un humain, seulement en phase `adoption` quand il est activé). Hors du créneau 8h-20h, un message **urgent** réveille encore l'agent tant que son espace est ouvert
   (`[space.<slug>] start_hour`, `end_hour`, `working_days_only`), tous les jours ; les autres attendent le point suivant.
   Espace fermé lui aussi : l'urgent attend l'ouverture, et seuls `owner` et `health` (collecte morte) réveillent. Le réglage `collecte.notes_hors_creneau` n'existe plus : il bornait ce qui était *lu* hors créneau, plus rien n'est borné (une clé restée dans `assistant.ini` est signalée comme inconnue, sans effet). **Le réveil d'une discussion attend son calme**
   (sauf en « mode réactif ») : voir « Le réveil attend le calme » plus bas.
   **`auto_channel` et mandat par sujet** : seul un sujet posé par `message qualify --topic` engage la matrice
   (un sujet hérité de la discussion, non) ; dans un canal où le mandat porte sur des sujets (« tout autre sujet -> jamais »),
   le message arrive donc en `never`. Le réveil `auto_channel` part quand même si qualifier le sujet le rendrait automatique
   sous mandat, avec « sujet à qualifier avant tout envoi (auto si qualifié : #…) » ; le mode lu (`message show`,
   `to-handle`) porte alors `sujet_a_qualifier` (sujet hérité, ce que donnerait chaque sujet). Le code ne qualifie rien et
   n'envoie rien : l'agent juge le sujet, le qualifie, puis envoie. Un tel canal devient aussi « chaud » quand autrui écrit.
2. Le réveil est un **signe qui ne porte qu'un numéro et un motif** (« réveil N : motif »), jamais un résumé
   (le code signale, l'agent lit tout à la source).
3. L'agent lance `visum wakeup show N --json` : texte intégral des messages, contexte, mode d'envoi calculé.
4. **Le chat de notes du titulaire** (`48:notes`, son chat avec lui-même) est le canal par lequel il parle à l'assistant. Graph
   signe TOUS ses messages du nom du titulaire : le texte qui commence par « 🤖 Assistant » (ou dont l'id est dans
   `envoi.ref_message`) est de l'assistant (`from_owner=0`, clos, jamais de réveil), le reste est du titulaire
   (`from_owner=1`, statut `new`, réveil `owner`). Le chat est collecté à part (`collecte.chats_notes`, curseur propre,
   hors `/me/chats`), relu toutes les 15 s pendant le créneau, et l'assistant y répond **sans proposition, marqué**
   (mandat « Chat de notes du titulaire », ligne `channel` = ce chat, `auto/marked` ; la marque y est imposée et `--mark ninja`
   refusé ; pas de compte rendu au titulaire). Un message du titulaire dans ce chat vaut aussi **parole** : `--approval "notes <id>"`.
5. Pour répondre : `visum propose` (le titulaire valide dans son chat de notes, ou par le pont de contrôle), `visum proposal decide`, `visum send`.
   Rien ne part sans passer par la matrice (`controler_envoi` (`internal/core/guard_send.go`)) **ni sans pre-flight** (ci-dessous).
6. **Pre-flight d'écriture** : toute action vers l'extérieur (message, mail, agenda, réaction)
   est d'abord **déclarée** (`preflight open` : canal, destinataires, sujet, `--commitment yes|no`, tous obligatoires) ;
   le code rend tout ce qui est pertinent (règles d'usage : mode, mandat, marque ; ton et style du titulaire pour ces
   interlocuteurs, avec `validation` valide / non_validee / aucun ; ce qu'il faut savoir (`to_know`, voir [À savoir](#à-savoir)) : les
   personnes, les règles, l'état, les oublis possibles ; les échanges eux-mêmes sont à une commande (`visum exchanges --person P`) ; alertes et questions
   à poser au titulaire) ; l'agent adapte son texte puis **confirme** (`preflight confirm` lie le texte exact par sha256) ;
   `send` et `react` exigent `--preflight PF-N` : même texte, même canal, mêmes destinataires, même action, valable
   20 minutes, **une seule fois** (consommé dans la transaction de réservation de l'envoi). Chemin court pour une proposition tranchée :
   `preflight open --proposal ID` lie son texte final, puis `preflight confirm PF-N` et `send --preflight PF-N` se passent de
   `--text` (un texte différent est refusé, `preflight_text_different`). Un sujet réservé au titulaire (`owner_only`, `do_not_handle`) se juge sur le sujet déclaré et sur celui posé sur le message par `message qualify --topic` : l'un ou l'autre bloque, au `preflight open`, au `preflight confirm` et à l'envoi. Un sujet porté par le message sans cette confirmation (hérité, ou d'origine inconnue) ne bloque pas : sur un pré-vol de message ou de mail, un sujet réservé donne l'alerte `attention` `unconfirmed_reserved_topic`, avec la commande qui le confirme, et un `preflight open` sans `--topic` est refusé (`topic_missing`) en nommant le sujet non confirmé. **Qui reçoit** : `preflight confirm` d'un message de chat ou d'un mail liste les destinataires retenus (`recipients`), avec les noms donnés par `preflight open` (`nom <adresse>` pour un mail) ; la réponse des commandes `mail` ajoute `named_recipients`, `nom <adresse>` pour une personne connue et l'adresse seule sinon. Quand un nom tapé au `preflight open` (destinataire ou invité d'une réunion) n'est pas le nom de la fiche (alias, autres accents ou majuscules), `requested_names` donne les deux (`requested_name`, `person_kept`). C'est une information seulement, et rien de cela ne nomme une personne que la clé cliente ne voit pas, ni une personne scellée. Pour une **discussion de
   groupe sans garde** : les membres sont relus à Graph à l'ouverture — montrés dans le contexte et dans la
   question au titulaire — et une dernière fois à la confirmation, qui lie leur **empreinte** (voir « Les règles
   codées »). **La discussion a bougé**
   (indicatif, jamais définitif) : à `preflight confirm`, `send` et `react`, le code relit la discussion à la source (lecture) et
   montre les messages d'AUTRUI arrivés depuis l'ouverture du pre-flight (pour `send --proposal` : depuis la création
   de la proposition) que l'agent n'a pas encore vus ; il faut alors reconfirmer (voir plus bas). Les méthodes d'écriture du
   connecteur (`envoyer_chat`, `envoyer_mail_titulaire`, `react`…) exigent une `authorization` créée seulement par un pre-flight
   confirmé.
   **Engagement** : jamais d'engagement en son nom (staffing, chiffres, coûts, réunion, prise en charge
   d'un sujet) sans **son accord sur cet envoi précis**, ou un mandat fort et explicite ; le mode d'envoi vient toujours de la règle gagnante (spécificité puis prudence),
   tandis que `--commitment yes` est permis dès qu'une règle active correspondant au contexte porte un mandat avec
   `commitment` (`mandate set --commitment`, jamais par défaut, activation par la parole du titulaire) — sauf si la règle
   gagnante dit `never` (avec plusieurs interlocuteurs, chacun doit être couvert) ; l'explication du pre-flight nomme la règle
   et le mandat qui accordent l'engagement. Sans mandat, un message ou un mail (réponse, nouveau mail, transfert) peut se préparer :
   `preflight open` et `confirm` passent avec l'alerte `owner_agreement_required`, et l'envoi est refusé
   (`commitment_without_mandate`) tant que le titulaire n'a pas décidé la proposition, `validated_as_is` ou `corrected`.
   Son accord vaut pour ce texte et ces destinataires, une seule fois : un autre texte, quelqu'un d'autre, une image
   ajoutée, ou un groupe dont ni une garde ni le pre-flight confirmé ne tient les membres, et l'envoi est refusé. Il ne
   vaut jamais pour une réaction, l'agenda, ni le mode `never`. Pour une réponse, une parole donnée seule
   (`mail reply --approval`) ne suffit pas, n'étant liée à aucun texte : la donner avec la proposition (`--proposal ID --approval`).
   Un nouveau mail ou un transfert n'a pas de proposition (il ne répond à rien) : `mail create` ou `mail forward` avec
   `--approval "…" --preflight PF-N`, le pre-flight confirmé liant le texte et les destinataires exacts. L'envoi garde la parole qui le fonde.
   Ce que vaut cette parole suit `[approval] verify` : avec `none`, l'agent la déclare et Visum ne la vérifie pas, donc
   **un agent qui déclarerait un accord jamais donné pourrait engager le titulaire** ; `notes` ou `bridge` exige un message du titulaire,
   dit dans les 24 dernières heures et qui ne sert qu'une fois ; Visum ne sait pas de quel texte ce message parle.
   Visum ne voit pas non plus un engagement déclaré `--commitment no` : sous un mandat automatique, ce message part ;
   répondre, préciser, aider reste libre. Pas de détection automatique d'engagement (aucune n'est fiable) :
   la déclaration est celle de l'agent, revérifiée à l'envoi contre le mandat ou l'accord.
   **Qualification à chaud (`qualification_required`)** : lorsqu'un `preflight open` vise un interlocuteur inconnu ou non qualifié (confiance absente / `to_qualify` ou aucun fait de rôle/lien) ou un sujet nouveau non cadré, Visum déduit et pré-remplit des propositions à partir des indices déjà en base (domaine interne/externe, même nom de famille, `tu`/`vous` observé dans les échanges, espace `pro`/`personal`) et rend `qualification_required` (propositions, questions concises et commandes prêtes). Avec `[preflight] just_in_time_qualification = 1` (ou par espace sous `[space.<slug>]`), `preflight open` bloque en code de sortie `3` (`code: "qualification_required"`) jusqu'à confirmation — sauf soupape d'urgence `--qualify-later`. Ce qui est différé est conservé : dès le premier envoi de ce pre-flight, la réponse se termine par un rappel et les commandes (`deferred_qualification`), `brief --today` et `to-handle` le listent jusqu'à ce que le contact soit qualifié ou le sujet cadré, et un second report sur le même contact est signalé `repeated`.
   **Repère de versions (`history`)** : champ facultatif sur une seule ligne (`v3 (n-1: …, n-2: …)`, valeurs précédentes tronquées à 50 caractères), affiché seulement à partir de 3 versions via les liens natifs de remplacement (`remplace_id` ; lien inverse `remplacee_par_id` pour les règles, où un regroupement compte pour un seul pas). Présent dans `preflight open` (confiance et tous les faits de la personne cible, style résolu, règles) et dans `welcome` (règles, personnes clés : confiance, fonction, organisation) ; rien n'est ajouté à `welcome --short`, les champs énumérés tels que `trust` restent intacts et les mandats en sont exclus. Le détail complet reste dans `person show`, `rule show` et `style show`. Module pur : `internal/core/versions.go`.
   **Alerte de ton d'un brouillon (`tone_check`)** : contrôle de forme non bloquant et indépendant de la langue, exécuté à `preflight confirm` (actions `message` et `mail`, hors `notes`) et à `propose`. Mesure les traits structurels et typographiques (puces, `:` suivi d'une liste, gras, titres, `;`, `!`, émojis, longueur relative) par rapport aux messages du titulaire (`sender = owner`) dans le même type de discussion, avec un repli bayésien quand l'historique est mince et les règles `style_titulaire` validées. Un message passé de plus de `FLATTENED_MIN_LENGTH` (200 caractères) sans retour à la ligne a une structure inconnue (les corps Microsoft 365 étaient stockés aplatis avant #67) : il sort des taux de puces, de liste après `:` et de titres, mais compte pour la longueur et les autres traits. Rend `tone_check` (`score`, `threshold`, `alert`, `features`, `contributions`, `sample_size`), émet un avertissement d'une ligne si `alert` vaut `true` et stocke le JSON sur `proposition.tone_check` (migration 27) afin que les issues de proposition permettent de calibrer le seuil (`ALERT_THRESHOLD`). Module pur : `internal/core/tone_check.go`.
   **Ce que le titulaire a dit d'un destinataire (`instructions`, `stated_facts`)** : sur chaque personne d'un bloc `to_know` (`brief`, `propose`, `preflight open`, `wakeup show` ; pas le titulaire), les faits de source `stated_by_owner` non rendus ailleurs. `instructions` porte, mot pour mot et sans coupe, la valeur de chaque fait courant d'attribut `instruction` (`consigne`) ou `assistant_rules` (`regles_assistant`) : une consigne se reconnaît à son attribut, jamais à ses mots. `stated_facts` porte les autres faits dits en bref (`attribut: valeur`, coupé par `…` à 300 caractères, 8 montrés ; au-delà, une dernière ligne donne le total et la commande qui lit tout, `person show`), sans ce que la fiche et `style` rendent déjà (fonction, organisation, `style_tutoiement`, `style_ton`, `style_moment`). Distinct de `uncertain_facts` (supposés ou déduits). Lecture seule, sans migration. Règle pure : `faits_dits` dans `internal/core/preflight_*.go`.
   **Contrôle du contenu d'un brouillon (`content_check`)** : contrôle pur exécuté à `preflight confirm` (actions `message` et `mail`) et dans `propose` (mail et chat) sur le texte final ; rend une liste de constats `{code, excerpt, position, blocking}`. Les constats bloquants (`literal_escape` : séquences `\n`, `\r`, `\t`, `\"`, `\'`, `\uXXXX` écrites en toutes lettres hors code et chemins Windows ; `unfilled_placeholder` : variables de modèle non remplies en anglais ou en français telles que `{name}`, `{{var}}`, `<NAME>`, `[À COMPLÉTER]`, `[TO COMPLETE]`, `TODO`) refusent `preflight confirm` avec `content_blocked` (code de sortie `3`), sauf passe-droit explicite `--despite-content CODE` (répétable, tracé dans `preflight.contexte` sous `content_overrides` avec un avertissement). Les simples alertes (`unrendered_markup`, piloté par une table pure par cible d'après `internal/core/text_body.go` pour Teams, mail HTML et mail texte brut au titulaire ; `truncated_text` pour une fin coupée ou des guillemets/parenthèses non fermés) avertissent sans bloquer. `propose` rend tous les constats en avertissement sans bloquer. Les repères de Visum (`[image: NOM]`, `[Bloc assistant]`, marque de signature) ne sont jamais signalés. Module pur : `internal/core/guard_content.go`.
7. **Une session neuve part de la base seule** : `visum welcome [--short]` (rôle, phase, interrupteur, mode d'accord
   (`approval_verify` : `[approval] verify`), mandats en langage clair, réveils, à-traiter, règles, personnes clés, styles à valider, envois incertains, règles d'urgence,
   mode d'emploi du pre-flight, plus le champ facultatif `history` à partir de 3 versions hors `--short`). Après `owner`, `welcome` et `welcome --short` donnent d'abord les règles (`other_rules`, puis `rules` et `rules_to_sort`), pour qu'une réponse coupée les garde. Le `welcome` complet a ensuite une ligne `shorter_forms` rappelant `welcome --short`, `to-handle --space` et `brief --today --space`. Les réveils ouverts déjà pris en compte depuis 48 heures ou plus sont regroupés en une seule ligne `old_wakeups` (nombre, date du plus ancien, rappel `wakeup close` / `wakeup list` ; les réveils non pris en compte restent toujours listés ; module pur `internal/core/welcome_wakeups.go`), et `wakeup list` marque chaque réveil pris en compte non clos avec `waiting_to_close: true` ainsi qu'une ligne racine `waiting_to_close_note`. Un bloc `onboarding` vient en tête de la sortie, après les règles, tant qu'une source mise en service il y a moins de 30 jours a encore des contacts à qualifier, des groupes à décider, ou aucune passe de collecte (visum#342) : il garde un en-tête factuel par compte en attente, déduplique chaque consigne applicable une seule fois en nommant les comptes concernés et les totaux, et disparaît une fois le travail fait ou la fenêtre passée. Le même bloc ouvre `brief --today` et `to-handle`. Quand la version installée est plus récente que la dernière accueillie stockée dans `reglage` (`version_vue`), il ajoute la section `new_since` (liens GitHub de comparaison et de note de version, plus jusqu'à 15 titres de PR issus de `git log vA..vB --format=%s` dans un clone git local : types `feat`, `fix`, `perf` et tout `!` cassant en tête, sans aucun appel réseau). `welcome` met à jour `version_vue` une fois par version ; `welcome --short` affiche une ligne de rappel sans écrire en base. Module pur : `internal/core/updates.go`. Indépendamment de `new_since`, chaque `welcome` complet (hors `--short` et clés à périmètre) inclut au premier niveau la liste `to_review` dès que des vérifications mesurées en direct s'appliquent (`follow_to_confirm`, `mail_fields_missing`, `mandate_to_verify`, `command_missing`) ; chaque point disparaît de lui-même une fois traité, ou peut être écarté pour la version installée via `visum review ignore <kind>` (stocké dans `curseur` sous `accueil_revue` / `ignore:<kind>`, réaffiché par `visum review reset [kind] [--all]` ou automatiquement à la version suivante). Module pur : `internal/core/welcome_review.go`. Le titulaire y est nommé par son compte (`/me`, réglage `titulaire_nom`
   posé par la collecte), jamais par une constante.

## Utiliser la CLI

`visum [--json] <objet> <verbe> [options]` (`--json` peut aussi se mettre après). Codes de sortie : 0 succès,
2 usage, 3 **refus d'un garde-fou**, 4 erreur d'un connecteur ou du pont (Microsoft Graph, Gmail, IMAP/SMTP, pont de
contrôle `ChannelBridge` ; `write_uncertain` : une écriture est peut-être partie), 5 introuvable, 6 conflit
ou état périmé, 7 authentification, 8 limite de débit. `--json` : une enveloppe unique
`{ok, command, local_time, data, warnings}` ou `{ok:false, error:{code, exit, message, reason, fix}, …}` (clés toujours en
anglais ; un refus garde aussi `refusal:{code, reason, rule}` et `refusals:[…]` ; `rule` est un libellé lisible, dans la langue configurée (`[general] language` : `parole` en français, `approval` en anglais) ; l'agent agit sur `code`, jamais sur `rule`). Tous les codes : [`docs/reference/ERRORS.md`](../reference/ERRORS.md).
Toutes les heures sortent en heure locale ; la base stocke l'UTC.

**Fuseau** : `[general] timezone` dans `assistant.ini` (nom IANA, ex. `Europe/Paris`) ; vide = fuseau du système.
Il règle l'affichage, les heures saisies sans décalage, le créneau de collecte, les points 8h/13h/17h et les journées
entières. Un serveur réglé en UTC doit donc le poser. Dans `--json`, les heures sortent sous des clés `*_local`
(`local_time`, `received_at_local`…). Les mentions « Paris » plus bas supposent ce réglage.

### Catalogue des commandes

<!-- BEGIN GENERATED: command-catalog -->

#### Pour commencer

- `welcome [--short]` — tout ce qu'une session neuve doit lire, tiré de la base (rôle, mandats, réveils, règles, pre-flight)
- `review` — écarter ou réafficher les points de revue de version dans welcome
- `review ignore kind` — Écarte un point de revue dans welcome jusqu'à la prochaine version.
- `review reset [--all] [kind]` — Réaffiche un point de revue écarté dans welcome (ou tous avec --all).
- `to-handle [--checkpoint [HH:MM|current]] [--limit LIMIT] [--all] [--why ID ...] [--messages] [--awaiting-reply] [--since SINCE] [--space SPACE]` — conversations qui attendent le titulaire, une ligne chacune, en sections (à traiter, premiers contacts, à confirmer, à lire, dossiers) ; --messages : une ligne par message ; --awaiting-reply : là où le dernier mot est au titulaire ou à l'assistant ; --checkpoint ajoute le bilan du point
- `brief [--today] [--meeting MEETING] [--about ABOUT ...] [--message MESSAGE] [--person PERSON] [--conversation CONVERSATION] [--topic TOPIC] [--space SPACE] [--moment {message_received,writing,owner_card,closing,meeting,resuming,delegating,owner_word}]` — À LIRE D'ABORD : `--today` (ce qu'il reste à faire), `--about X` (où on en est avec un client, un sujet, une personne), `--meeting ID` (avant une réunion), `--message ID` (avant d'écrire) ; lecture seule
- `state` — état de l'application : collecte, auto, phase, mandats, réveils, droits du jeton, base
- `health [--notify]` — santé de la collecte, un verdict par compte (âge de la dernière passe réussie, échecs d'affilée, jeton) ; lecture seule, code de sortie 4 si dégradée ; --notify est le signal d'absence de collecte

#### Lire et chercher

- `search [--types TYPES] [--limit LIMIT] [--since SINCE] [--person PERSON] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL] [--with-automated] [--budget-seconds BUDGET_SECONDS] [--all] [--dry-run] [--force] [text ...]` — Recherche sémantique locale INDICATIVE (messages, personnes, sujets, dossiers, règles, notes, journal, propositions), fusionnée avec la recherche lexicale : `search "<texte>"` ; `search index` (rattrapage), `search state`, `search install` (ONNX Runtime + modèle, rejouable).
- `message` — messages : chercher, lire, qualifier, qui les a écrits
- `message backfill-bursts [--dry-run] [--apply]` — clôt les messages proposed d'une rafale restés ouverts après un envoi ; à sec par défaut, --apply écrit
- `message claim [--minutes MINUTES] [--release] id` — réserve un message avant d'agir dessus, pour qu'aucun autre agent n'y réponde ; 30 minutes par défaut, 240 au plus ; le reprendre prolonge, --release le rend
- `message confirm --outcome {settled,to_reply} discussion` — tranche les messages d'une conversation qu'une réponse du titulaire couvre peut-être (`to_confirm`), après lecture de cette réponse
- `message mark [--remove] [--approval APPROVAL] id` — marque un mail dans la boîte du titulaire (drapeau ou étoile) sur sa parole ; --remove retire une marque posée par Visum, jamais une marque du titulaire
- `message qualify [--status {new,to_read,to_reply,proposed,sent,closed,ignored}] [--topic TOPIC] [--no-reply] [--case CASE] [--retry RETRY] [--todo TODO] [--ticket TICKET] [--reason REASON] [--approval APPROVAL] [--full-rules] id` — statut, sujet, dossier, relance d'un message (trace message_statut)
- `message refetch-mail-fields [--account ACCOUNT] [--since SINCE] [--limit LIMIT] [--budget-seconds SECONDS] [--count] [--apply]` — complète les champs typés du mail (émetteur, réponse, copie cachée, liste, drapeau, DMARC) des mails collectés avant leur stockage : relit chacun à la source (lecture seule, cadencée) ; à sec par défaut, --apply sauvegarde d'abord la base, puis écrit les champs typés (une ligne d'un analyseur plus ancien est remplacée entière) et les adresses encore manquantes ; un passage coupé par --limit ou --budget-seconds reprend où il s'est arrêté
- `message refetch-source-class [--account ACCOUNT] [--since SINCE] [--limit LIMIT] [--apply]` — remplit la classe de la source (primary ou other) des mails collectés avant qu'elle soit stockée : relit chacun à la source (lecture seule, libellés ou inferenceClassification seuls, cadencée) ; à sec par défaut, --apply sauvegarde d'abord la base et n'écrit que dans les lignes encore vides
- `message search [--limit LIMIT] text` — recherche plein texte (objet et corps)
- `message sender --value {owner,assistant,other_party} [--approval APPROVAL] id` — corrige qui a écrit un message (parole du titulaire, seulement pour `owner`)
- `message sender-backfill [--dry-run]` — pose `sender` sur les messages qui n'en ont pas (envoi, marque, ecritures.log), rend les comptes et liste les `assistant_presumed` à confirmer ; rejouable, non destructif
- `message show [--fresh] [--full] id` — message, discussion, liens ; --fresh relit le connecteur (lecture)
- `context` — tout ce qui est connu autour d'un message, d'une personne ou d'un dossier
- `context case id` — tout pour creuser un dossier, en un appel
- `context message id` — creuse un message : sa discussion, la personne, les réponses passées (les règles : `brief --message ID`)
- `context person id` — tout pour creuser une personne, en un appel
- `exchanges [--person PERSON] [--conversation CONVERSATION] [--n N] [--since SINCE] [--channel CHANNEL] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL]` — derniers échanges avec une personne, tous canaux confondus, ou une conversation entière, texte entier (lecture pure)
- `link` — liens entre les fiches : retrouver ce qui est relié à un objet externe
- `link search system value` — tout ce qui touche un objet externe (ex. tracker PROJET-42)
- `attachment` — pièces jointes des messages : les lister et les lire
- `attachment list id` — va chercher à la source la liste des pièces d'un message et l'enregistre, pour les lire ensuite (un mail ancien affiche « pièces non listées »)
- `attachment read id` — télécharge une pièce (mail ou fichier de chat) ou une image collée (Teams), la marque lue ; à effacer après lecture
- `candidates` — chiffres du registre par discussion × personne × sujet (vue candidats)

#### Retenir (personnes, dossiers, sujets, notes)

- `person` — contacts : fiches, faits, confiance, doublons et fusions
- `person add [--slug SLUG] [--nature {human,machine,list}] [--category CATEGORY] name` — crée une personne (confiance `to_qualify`, à qualifier)
- `person alias [--origin {dictated,directory,signature,owner_correction,import}] [--approval APPROVAL] [--space SPACE] ref alias` — ajoute un alias (dictée, correction du titulaire…)
- `person distinct personne autre` — deux fiches sont deux personnes : la paire n'est plus proposée
- `person duplicates [--limit LIMIT]` — candidats de doublons (nom, alias, slug proche, identité partagée) ; lecture pure, rien n'est fusionné
- `person fact --attribute ATTRIBUTE --value VALUE --source {stated_by_owner,reference_data,observed,inferred,assumed} [--proof PROOF] [--approval APPROVAL] [--space SPACE] ref` — nouvelle version d'un fait (stated_by_owner exige une parole)
- `person identities [--by-name] [personne]` — identifiants des personnes (adresse, id de compte), chacun avec son système et son compte ; lecture pure
- `person identity-add --phone PHONE [--space SPACE] personne` — rattacher un numéro de téléphone (E.164) à une personne connue ; idempotent sur la même fiche
- `person identity-confirm identity ...` — confirme des identifiants rattachés à une personne par le nom seul
- `person identity-unlink identity ...` — retire des identifiants rattachés par le nom seul à la mauvaise personne (les messages passés gardent leur auteur)
- `person inventory [--sort {volume,recent,name}] [--status {never_presented,no_profile,style_not_validated,no_mandate,to_qualify}] [--nature {human,machine,list}] [--min-messages MIN_MESSAGES] [--limit LIMIT] [--brief]` — Inventaire des interlocuteurs du titulaire : volumes reçu/envoyé, premier/dernier échange, sujets, fiche, style, mandat, urgence, présentée au titulaire (lecture pure).
- `person merge [--dry-run] [--force-nature] [--approval APPROVAL] keep absorbed` — reporte tout ce qui touche l'absorbée sur la gardée, archive l'absorbée (id, slug ou nom exact ; --dry-run = plan sans écrire)
- `person merge-preview [--ids] id` — détail d'une fusion (lignes reportées, fermées, laissées) pour la comprendre ou la défaire à la main
- `person nature --nature {human,machine,list} --approval APPROVAL [--space SPACE] ref` — nature (human|machine|list) : colonne lue par le filtre des réveils ; un automate = `machine`
- `person place [--all] [--common] [--space SPACE] [--clear] --approval APPROVAL [ref]` — person place REF|--all --common|--space X : donne une origine à ce qui n'en a pas, pour les clés à périmètre ; une nouvelle valeur garde le placement
- `person seal [--allow-writing] [--purge] [--apply] --approval APPROVAL ref` — sceller une personne (décision du titulaire) : ses messages ne sont plus lus ni stockés ; --allow-writing ne scelle que la lecture ; --purge compte ou supprime ceux déjà stockés
- `person search [--limit LIMIT] text` — recherche approchée (noms, alias, phonétique)
- `person show ref` — fiche complète : faits (en cours et historique), confiance, relations, notes
- `person topic [--role ROLE] [--source {stated_by_owner,reference_data,observed,inferred,assumed}] [--remove] [--approval APPROVAL] [--space SPACE] ref topic` — relie une personne à un sujet (ou --remove) ; historisé
- `person trust --level {to_qualify,medium,high} --reason REASON [--approval APPROVAL] [--space SPACE] ref` — niveau de confiance (nouvelle version)
- `person unseal --approval APPROVAL ref` — lever le sceau d'une personne (décision du titulaire) ; les messages purgés ne reviennent jamais
- `case` — dossiers : un sujet suivi sur plusieurs messages, son état et ses liens
- `case link [--type TYPE] [--caption CAPTION] id system value` — lie un dossier à un objet externe (ticket de suivi, canal de contrôle…)
- `case list [--state {open,waiting_owner,waiting_third_party,closed,abandoned}] [--all] [--limit LIMIT]` — dossiers non clos (ou --all / --state)
- `case open [--topic TOPIC] [--deadline DEADLINE] [--person PERSON] [--from-message FROM_MESSAGE] [--state {open,waiting_owner,waiting_third_party}] [--never-retry] title` — ouvre un dossier (--from-message : avec la rafale ouverte de sa discussion)
- `case show id` — dossier, états, personnes, liens, messages récents
- `case state --state {open,waiting_owner,waiting_third_party,closed,abandoned} [--reason REASON] [--deadline DEADLINE] [--dry-run] [--approval APPROVAL] id` — change l'état d'un dossier ; le clore ou l'abandonner clôt ses messages ouverts (case_closed)
- `case unlink --approval APPROVAL id` — retire un lien d'un dossier (parole du titulaire exigée)
- `topic` — sujets : ce qu'ils couvrent, et le dépôt auquel ils se rattachent
- `topic list [--scope {assistant,project_agent,owner_only,do_not_handle}]` — sujets connus et leur périmètre
- `topic repo [--rank RANK] [--reason REASON] [--source {reference_data,stated_by_owner,assumed}] [--approval APPROVAL] topic repo` — rattache un sujet à un dépôt (rang 1 = principal ; plusieurs dépôts possibles)
- `topic scope [--space SPACE] [--clear] --approval APPROVAL slug` — rattacher un sujet à des espaces, ou le rendre de nouveau commun (accord du titulaire exigé)
- `topic set [--caption CAPTION] [--scope {assistant,project_agent,owner_only,do_not_handle}] [--repo REPO] [--project PROJECT] [--keywords KEYWORDS] [--approval APPROVAL] slug` — crée ou met à jour un sujet
- `note` — notes libres attachées aux personnes, dossiers, sujets et messages
- `note add [--author {assistant,owner}] [--source SOURCE] [--approval APPROVAL] [--space SPACE] on text` — note sur une personne, un dossier, un sujet, un message ou un canal
- `note list [--on ON] [--all] [--limit LIMIT]` — notes (en cours par défaut ; --all : retirées comprises)
- `note remove [--reason REASON] [--approval APPROVAL] id` — ferme une note fausse ou périmée (parole du titulaire exigée ; rien n'est effacé)
- `group` — groupes de personnes, nommées une fois pour les règles et les mandats
- `group add [--person PERSON] name` — crée un groupe de personnes, pour les nommer une fois dans les règles et les mandats
- `group list` — les groupes et qui est dedans
- `group member --person PERSON [--remove] [--approval APPROVAL] ref` — met des personnes dans un groupe, ou les en retire (accord du titulaire quand un mode ou un mandat s'en sert)
- `group show ref` — un groupe : qui est dedans, les mandats et règles qui s'en servent, sa trace
- `register` — registre des décisions : messages qui attendent réponse, et jugement
- `register note --judgment {yes,no} --reason REASON [--options OPTIONS] [--text TEXT] [--file FILE] message` — ligne de registre pour un message qui appelle une réponse, même sans action
- `register show [--message MESSAGE] [--judgment {yes,no}] [--verdict {right,wrong_too_bold,to_observe}] [--action {nothing,proposed,sent}] [--limit LIMIT]` — lignes du registre de décision
- `register summary [--week]` — justesse du jugement par personne × sujet (--week : 7 derniers jours)
- `log` — un journal de ce qui a été dit et fait
- `log add [--type {interaction,correction,lesson,operation,audit}] [--text TEXT] [--person PERSON] [--case CASE] [--topic TOPIC] [--message MESSAGE] [--ticket TICKET] [--date DATE] [--approval APPROVAL] title` — ajoute une entrée au journal
- `log list [--person PERSON] [--case CASE] [--type {interaction,correction,lesson,operation,audit}] [--limit LIMIT]` — entrées récentes du journal

#### Écrire et envoyer (gardé par pre-flight, proposition, mandat)

- `send [--proposal PROPOSAL] [--message MESSAGE] [--person PERSON] [--account ACCOUNT] [--text TEXT] [--file FILE] [--mark {marked,ninja}] [--approval APPROVAL] [--subject SUBJECT] [--inline NAME=PATH] [--preflight PREFLIGHT] [--dry-run] [--no-bridge]` — envoie selon la matrice (§6.2 : tous les refus applicables sont rendus ensemble) ; --dry-run n'envoie rien
- `mail` — courriels : chercher, lire les fils, répondre, transférer, créer
- `mail create [--to TO] [--cc CC] [--bcc BCC] [--text TEXT] [--file FILE] [--subject SUBJECT] [--attach ATTACH] [--inline NAME=PATH] [--preflight PREFLIGHT] [--proposal PROPOSAL] [--approval APPROVAL] [--dry-run] [--draft] [--no-bridge] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL] [--connector CONNECTOR]` — crée et envoie un nouveau mail à des destinataires explicites
- `mail dedupe [--apply]` — doublons laissés par les mails déplacés (même internet_message_id, deux messages) ; à sec par défaut (liste seule), --apply garde le plus ancien (id externe le plus récent), clôt le doublon `ignored`
- `mail forward --message MESSAGE [--to TO] [--cc CC] [--bcc BCC] [--text TEXT] [--file FILE] [--subject SUBJECT] [--attach ATTACH] [--inline NAME=PATH] [--preflight PREFLIGHT] [--proposal PROPOSAL] [--approval APPROVAL] [--dry-run] [--draft] [--no-bridge]` — transfère un mail reçu à des destinataires explicites, avec un texte d'introduction
- `mail refetch-bodies [--since SINCE] [--limit LIMIT] [--apply]` — rend leurs lignes et leurs listes aux mails Microsoft 365 stockés aplatis : relit chaque corps à la source (lecture seule, corps seul, cadencée) ; à sec par défaut, --apply sauvegarde d'abord la base et ne réécrit que les corps qui ne diffèrent que par la structure ; tous les comptes Microsoft 365 actifs, --limit par compte
- `mail reply --message MESSAGE [--to TO] [--cc CC] [--bcc BCC] [--text TEXT] [--file FILE] [--subject SUBJECT] [--attach ATTACH] [--inline NAME=PATH] [--preflight PREFLIGHT] [--proposal PROPOSAL] [--approval APPROVAL] [--dry-run] [--draft] [--no-bridge]` — répond par mail (destinataires explicites, copie possible, objet modifiable)
- `mail search [--max MAX] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL] [--connector CONNECTOR] query` — recherche à la source (syntaxe du fournisseur), lecture seule ; tous les comptes actifs qui cherchent les mails, résultats fusionnés du plus récent au plus ancien
- `mail thread --message MESSAGE` — lit à la source tout le fil d'un mail connu (lecture seule)
- `propose [--person PERSON] [--account ACCOUNT] [--text TEXT] [--file FILE] --judgment {yes,no} --reason REASON [--options OPTIONS] [--exact] [--despite-reaction] [message]` — propose une réponse au titulaire : fige le mode, passe le message en `proposed`, pose la question au titulaire
- `react --message MESSAGE --reaction REACTION [--remove] [--approval APPROVAL] [--preflight PREFLIGHT] [--dry-run]` — réagit (👍, ✅…) à un message Teams sans écrire de message, selon la matrice ; --dry-run n'écrit rien
- `preflight` — la vérification obligatoire avant toute écriture qui sort de Visum
- `preflight approve --approval APPROVAL reference` — enregistre le oui du titulaire sur un pre-flight d'agenda confirmé, pour que l'écriture l'utilise
- `preflight cancel reference` — annule un pre-flight non consommé
- `preflight confirm [--text TEXT] [--file FILE] [--remove] [--subject SUBJECT] [--attach ATTACH] [--inline NAME=PATH] [--seen SEEN] [--despite-content CODE] reference` — lie le texte exact (sha256) : « avec tout ça, j'envoie » ; état `confirmed`
- `preflight list [--state {open,confirmed,consumed,expired,cancelled}] [--limit LIMIT]` — pre-flights récents (états calculés à l'instant)
- `preflight open [--channel CHANNEL] [--recipient RECIPIENT] [--conversation-title CONVERSATION_TITLE] [--topic TOPIC] [--message MESSAGE] [--proposal PROPOSAL] [--action {message,mail,agenda,reaction}] [--operation {reply,create,modify,delete,meeting}] [--invitee INVITEE] [--optional OPTIONAL] [--no-teams] [--event EVENT] [--answer {accept,decline,tentative}] [--fields FIELDS] [--start START] [--end END] [--shown-as SHOWN_AS] [--private] [--day DAY] [--agenda AGENDA] [--space SPACE] [--account ACCOUNT] [--connector CONNECTOR] [--qualify-later] [--mail-operation {forward,reply,create}] [--to TO] [--cc CC] [--bcc BCC] [--attach ATTACH] [--inline NAME=PATH] [--commitment {yes,no}]` — déclare une écriture (canal, destinataires, sujet, engagement) : rend règles, ton du titulaire, faits, alertes
- `preflight show reference` — un pre-flight, son contexte rendu et son état
- `proposal` — brouillons de réponse proposés au titulaire, et ses décisions
- `proposal decide --answer {validated_as_is,corrected,refused,no_follow_up} --approval APPROVAL [--final-text FINAL_TEXT] [--remark REMARK] id` — consigne la réponse du titulaire (sa parole) et calcule le verdict
- `proposal drop [--messages {closed,to_reply}] [--reason REASON] id ...` — range des brouillons, ou des textes approuvés pas encore envoyés, qui n'ont plus lieu d'être (rien ne part, sans accord)
- `proposal list [--state {open,decided,sent,abandoned}] [--message MESSAGE] [--limit LIMIT] [--all]` — les réponses proposées (--all : tout le registre)
- `proposal show id` — une proposition, les réponses du titulaire, les envois
- `agenda` — l'agenda du titulaire : réunions, invitations à répondre, blocs de temps
- `agenda block` — blocs posés en attendant l'invitation officielle
- `agenda block link [--reason REASON] [--confirmed] [--approval APPROVAL] block invitation` — relie un bloc posé par l'assistant à l'invitation officielle qui le remplace (le bloc est alors à proposer au retrait)
- `agenda block propose-removal block` — note que le retrait du bloc a été proposé au titulaire (écriture en base seulement)
- `agenda block remove [--preflight PREFLIGHT] [--approval APPROVAL] [--dry-run] block` — supprime un bloc de l'agenda du titulaire (pre-flight, mode de la matrice)
- `agenda blocks [--all]` — blocs de l'assistant, leur invitation officielle, ceux à proposer au retrait
- `agenda confirm [--answer {accept,decline,tentative}] [--comment COMMENT] [--no-reply-send] [--topic TOPIC] [--start START] [--end END] [--body BODY] [--location LOCATION] [--shown-as {free,tentative,busy,oof,workingElsewhere}] [--private] [--day DAY] [--agenda AGENDA] [--invitee INVITEE] [--optional OPTIONAL] [--no-teams] [--seen SEEN] reference` — confirme un pre-flight d'agenda : lie l'opération déclarée et ses paramètres (commentaire, horaires) par sha256
- `agenda conflicts [--days DAYS]` — chevauchements à venir entre événements qui comptent, avec la décision du titulaire
- `agenda create [--topic TOPIC] [--start START] [--end END] [--body BODY] [--location LOCATION] [--shown-as {free,tentative,busy,oof,workingElsewhere}] [--private] [--day DAY] [--agenda AGENDA] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL] [--connector CONNECTOR] [--preflight PREFLIGHT] [--approval APPROVAL] [--dry-run]` — pose un BLOC dans l'agenda du titulaire (objet marqué, sans invité ; pre-flight, engage le titulaire)
- `agenda decision --decision {attending,skip_without_reply,declining,delegating,to_decide,tentative,called_off} [--reason REASON] [--approval APPROVAL] [--source {stated_by_owner,assistant}] [--series] event` — consigne ce que le titulaire décide d'une réunion (historisé) ; stated_by_owner exige la parole du titulaire
- `agenda decisions [--event EVENT] [--history] [--limit LIMIT]` — décisions du titulaire sur les réunions (en cours, ou l'historique complet)
- `agenda delete [--preflight PREFLIGHT] [--approval APPROVAL] [--dry-run] event` — supprime un bloc de l'assistant ou un événement organisé par le titulaire (pre-flight)
- `agenda list [--days DAYS] [--from FROM] [--to TO] [--agenda AGENDA] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL] [--connector CONNECTOR] [--conflicts] [--no-reply] [--read-source]` — agenda du titulaire (heures locales) : réponse du titulaire, décision en cours, conflits
- `agenda meeting [--topic TOPIC] [--start START] [--end END] [--body BODY] [--location LOCATION] [--shown-as {free,tentative,busy,oof,workingElsewhere}] [--agenda AGENDA] [--invitee INVITEE] [--optional OPTIONAL] [--no-teams] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL] [--connector CONNECTOR] [--preflight PREFLIGHT] [--approval APPROVAL] [--dry-run]` — crée une RÉUNION avec des invités explicites et un lien Teams (objet sans marque ; pre-flight --operation meeting, ENGAGE le titulaire)
- `agenda modify [--topic TOPIC] [--start START] [--end END] [--body BODY] [--location LOCATION] [--shown-as {free,tentative,busy,oof,workingElsewhere}] [--private] [--day DAY] [--agenda AGENDA] [--preflight PREFLIGHT] [--approval APPROVAL] [--dry-run] event` — modifie un bloc de l'assistant ou un événement organisé par le titulaire (pre-flight)
- `agenda pending` — invitations sans réponse du titulaire : organisateur, personnes présentes importantes (direction, client), conflits
- `agenda reply --answer {accept,decline,tentative} [--comment COMMENT] [--no-reply-send] [--preflight PREFLIGHT] [--approval APPROVAL] [--dry-run] event` — accepte, décline ou répond `tentative` (provisoire) à une invitation (pre-flight, engage le titulaire si accepté)
- `delivery` — envois dont le résultat est inconnu : les vérifier et les clore
- `delivery resolve --outcome {sent,not_sent} [--message-ref MESSAGE_REF] id` — clôt un envoi incertain après vérification du chat
- `delivery uncertain` — réservations d'envoi dont l'issue est inconnue (message peut-être parti)

#### Règles et autonomie (le titulaire décide)

- `rule` — règles que l'agent doit retenir, rappelées au bon moment
- `rule add --moment {message_received,writing,owner_card,closing,meeting,resuming,delegating,owner_word} [--person PERSON] [--group GROUP] [--topic TOPIC] [--conversation CONVERSATION] [--conversation-type {conversation_mail,one_on_one_chat,group_chat,team_channel,notes,agenda}] [--account ACCOUNT] [--space SPACE] [--until UNTIL] [--rank RANK] [--quote QUOTE] [--replaces REPLACES] [--ticket TICKET] [--approval APPROVAL] text` — ajoute une règle : une phrase, quand elle compte, ce qu'elle concerne
- `rule attach [--moment {message_received,writing,owner_card,closing,meeting,resuming,delegating,owner_word}] [--person PERSON] [--group GROUP] [--topic TOPIC] [--conversation CONVERSATION] [--conversation-type {conversation_mail,one_on_one_chat,group_chat,team_channel,notes,agenda}] [--account ACCOUNT] [--space SPACE] [--until UNTIL] [--rank RANK] [--clear {person,group,topic,conversation,conversation-type,account,space,case,message,until,rank}] [--approval APPROVAL] id` — change quand une règle compte et ce qu'elle concerne (chaque axe donné est remplacé)
- `rule confirm --approval APPROVAL id` — le titulaire confirme une règle que tu as déduite : elle devient une règle qu'il a dite
- `rule list [--moment {message_received,writing,owner_card,closing,meeting,resuming,delegating,owner_word}] [--person PERSON] [--group GROUP] [--topic TOPIC] [--conversation CONVERSATION] [--conversation-type {conversation_mail,one_on_one_chat,group_chat,team_channel,notes,agenda}] [--account ACCOUNT] [--space SPACE] [--to-sort] [--all] [--limit LIMIT]` — règles en vigueur (--all : avec les retirées et les finies)
- `rule remove [--reason REASON] [--approval APPROVAL] id` — retire une règle (parole du titulaire exigée s'il l'a dite ; rien n'est effacé)
- `rule show id` — une règle, les mots d'où elle vient, celles qu'elle a remplacées, sa trace
- `follow` — ce que le titulaire veut voir en premier : règles de suivi à cinq niveaux
- `follow confirm --approval APPROVAL id ...` — garde des règles de suivi converties (parole du titulaire)
- `follow list [--all]` — règles de suivi en vigueur (--all : les retirées aussi)
- `follow priority --approval APPROVAL id priority` — pose ou efface (none) la priorité d'une règle de suivi : la plus haute passe avant la précision (parole du titulaire : le lui confirmer d'abord)
- `follow remove --approval APPROVAL id ...` — retire une règle de suivi (parole du titulaire)
- `follow set [--person PERSON] [--event-change EVENT_CHANGE] [--conversation CONVERSATION] [--domain DOMAIN] [--team TEAM] [--topic TOPIC] [--account ACCOUNT] [--source-type SOURCE_TYPE] [--level {urgent,follow,checkpoint,watch,mute}] [--rule RULE] [--priority PRIORITY] [--key KEY] --approval APPROVAL` — pose une règle de suivi, à l'un des cinq niveaux : un axe et --level, ou une règle JSON avec --rule (parole du titulaire : lui confirmer la règle avant de la poser)
- `follow test --rule RULE [--priority PRIORITY] [--since SINCE]` — essaie une règle de suivi sur les messages d'une période avant de la poser : combien elle en déciderait, écrits par qui, et quels niveaux changeraient (lecture seule)
- `mandate` — ce que le titulaire laisse faire seul à l'agent, et à quelles conditions
- `mandate confirm --approval APPROVAL [--reason REASON] id` — un mandat proposé devient actif (parole du titulaire)
- `mandate list [--all]` — mandats actifs et proposés (--all : toute l'histoire) ; signale les revues dues
- `mandate refuse --approval APPROVAL [--reason REASON] id` — Le titulaire refuse un mandat proposé
- `mandate review --approval APPROVAL [--remark REMARK] id` — revue mensuelle : le titulaire maintient un mandat actif
- `mandate revoke --approval APPROVAL [--reason REASON] id` — retire un mandat (les lignes cessent de s'appliquer, rien n'est effacé)
- `mandate set --title TITLE [--text TEXT] [--channel CHANNEL] [--channel-type {conversation_mail,one_on_one_chat,group_chat,team_channel,notes,agenda}] [--person PERSON] [--topic TOPIC] [--group GROUP] [--send {auto,proposal,never}] [--mark {marked,ninja}] [--marked-text MARKED_TEXT] [--line LINE] [--approval APPROVAL] [--commitment] [--supervision {report_each_time,report_at_checkpoint,none,per_phase}] [--expires-at EXPIRES_AT] [--origin {owner,suggested,assistant,import}] [--justification JUSTIFICATION] [--ticket TICKET] [--key KEY]` — pose un mandat : actif avec --approval, sinon proposé ; au moins une ligne de matrice
- `mandate suggestions` — chiffres du registre par discussion × personne × sujet (aucune règle fixe : jugement de l'agent)
- `mandate topics --topic TOPIC --approval APPROVAL id` — ajoute à un mandat les sujets où il répond seul (accord du titulaire requis) ; ses mots ne changent pas
- `auto` — l'interrupteur des envois automatiques : le voir, l'arrêter, le relancer
- `auto resume --approval APPROVAL [--key KEY]` — rétablit les envois automatiques (parole du titulaire)
- `auto state` — interrupteur, phase, mandats actifs
- `auto suspend [--approval APPROVAL] [--key KEY]` — coupe tout envoi automatique (interrupteur général)
- `phase` — la phase d'adoption de l'assistant : ce qu'il peut faire seul
- `phase set --approval APPROVAL {adoption,cruise}` — change la phase (parole du titulaire)
- `phase show` — phase en cours (adoption|cruise) et comptes rendus qu'elle entraîne
- `style` — le style d'écriture du titulaire, par personne et par sujet
- `style import --file FILE [--dry-run]` — importe un JSON de propositions de style (lignes `proposed`, source `observed`), rejouable
- `style list [--person PERSON] [--status {proposed,valid,refused}] [--topic TOPIC] [--all] [--limit LIMIT]` — lignes de style en cours (--all : avec les closes)
- `style refuse --approval APPROVAL id` — Le titulaire refuse une proposition (sa parole)
- `style resolve --person PERSON [--channel CHANNEL] [--channel-type {conversation_mail,one_on_one_chat,group_chat,team_channel,notes,agenda}] [--topic TOPIC]` — style applicable à une personne / un canal / un sujet (lecture pure, explique)
- `style seed` — propositions faibles depuis les faits style_tutoiement/ton/moment des fiches, rejouable
- `style show id` — une ligne de style, sa parole, ses versions et son historique
- `style to-validate [--limit LIMIT]` — une ligne par interlocuteur/sujet à valider, texte prêt à poser au titulaire comme une question
- `style validate --approval APPROVAL [--correct CORRECT] id` — Le titulaire valide une proposition (sa parole) ; --correct champ=valeur : nouvelle version
- `wakeup` — réveils de l'agent : quand l'agent a été réveillé, et leur clôture
- `wakeup close --follow-up {acted,nothing} [--messages {new,to_read,to_reply,proposed,sent,closed,ignored}] [--dry-run] number` — ferme un réveil (`acted` ou `nothing`) ; qualifie en option ses messages ouverts
- `wakeup incoming [--approval APPROVAL] {enable,disable,state}` — réveil `incoming_message` (phase d'adoption) : state | enable | disable (`enable`/`disable` : parole du titulaire)
- `wakeup list [--all] [--limit LIMIT]` — réveils ouverts (ou --all)
- `wakeup pace` — à quelle fréquence un groupe peut réveiller l'agent : poser, lister, arrêter
- `wakeup pace list` — rythmes de réveil en vigueur
- `wakeup pace set [--conversation CONVERSATION] [--team TEAM] [--topic TOPIC] [--account ACCOUNT] --every EVERY [--until UNTIL] --reason REASON` — limite la fréquence des réveils d'un groupe ou canal (choix de l'agent, sans parole) ; messages directs, mentions nommées et règles urgentes réveillent toujours aussitôt
- `wakeup pace stop [--all] [id]` — arrête un rythme de réveil : ce qu'il retenait réveille à la passe suivante
- `wakeup show [--full-rules] number` — premier appel après un réveil : motif, messages, contexte court ; marque pris en compte
- `wakeup test [--dry-run]` — essayer la commande de réveil une fois, sans vrai réveil
- `approval` — les approbations données par le titulaire, et leur vérification
- `approval list [--status {verified,not_found,wrong_author,unverified}] [--limit LIMIT]` — paroles enregistrées
- `approval verify thread msg` — vérifie une parole du titulaire via le pont de contrôle et l'enregistre (refus si pas du titulaire)
- `learning` — ce que l'agent doit revoir pour apprendre des corrections du titulaire
- `learning ignore [--reason REASON] key` — Ignore définitivement un signal d'apprentissage (faux positif, sujet à ne pas cadrer).
- `learning mark-done [--cooldown-days COOLDOWN_DAYS] [--no-cooldown]` — Clôt une passe d'apprentissage (remet le délai d'entretien à zéro et pose un cooldown de 14 j sur les signaux restants du lot).
- `learning postpone [--days DAYS] [--reason REASON] key` — Reporte (snooze) un signal d'apprentissage pour N jours.
- `learning reset key` — Supprime le cooldown, le report ou l'ignorance d'un signal pour le rendre à nouveau actif.
- `learning signals [--limit LIMIT] [--window WINDOW] [--family {trust,card,style,topic,case,mandate,rule}] [--all]` — Signaux proactifs d'apprentissage scorés par activité récente (trust, card, style, topic, case, mandate, rule). Lecture pure.
- `reading` — clore les anciens messages non lus que le titulaire a déjà vus
- `reading seen [--conversation CONVERSATION] [--dry-run] [--approval APPROVAL]` — clôt les anciens non lus (to_read montrés à 2 points de reprise) sur parole du titulaire, motif seen_per_owner

#### Collecter et comptes

- `collect [--teams, --chats] [--shadow] [--dry-run] [--force] [--no-conversation] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL] [--connector CONNECTOR] [--quiet]` — Une passe de collecte sur chaque compte actif, quel que soit son connecteur : mails + agenda + indexation (timer 5 min) ; avec --teams, la passe de chats : chats de tout connecteur de chats + chat de notes + chats chauds (timer 1 min). Jour et nuit.
- `collection` — collecte des messages et événements des comptes : état et rattrapage
- `collection backfill-accounts [--dry-run] [--apply]` — corrige le compte et le système notés sur les canaux, événements, envois et liens passés ; à sec par défaut, --apply écrit
- `collection fill-gaps [--gap ID] [--budget-seconds SEC] [--dry-run]` — Remplit les trous enregistrés à la main ou après une passe : relit la fenêtre que chaque trou a manquée, verse les messages, et réveille sur ce qui a été manqué. --gap ID remplit un trou même plus ancien que la limite automatique
- `collection history [--days DAYS] [--until UNTIL] [--chat CHAT] [--person PERSON] [--all] [--only {mails,chats}] [--budget-seconds BUDGET_SECONDS] [--resume] [--dry-run] [--pause PAUSE] [--progress] [--state] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL] [--connector CONNECTOR]` — Rattrapage historique en LECTURE SEULE de M365 : chats Teams + mails reçus/envoyés sur N jours, versés `closed` (raison historique), jamais de réveil ; reprenable, rejouable, borné. Sortie : des comptes. ; tous les comptes actifs qui lisent l'historique, --account pour un seul
- `collection seed [--dry-run] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL] [--connector CONNECTOR]` — Premier passage : enregistre l'existant en 'clos' (amorçage), aucun réveil.
- `collection state [--passes PASSES]` — Dernières passes, curseurs, chats chauds, canaux en mode réactif, réveils ouverts.
- `channel` — discussions (chats, fils de mail, canaux) et leurs membres
- `channel attach-members [--dry-run]` — rattache les membres de chat à leur personne (mail, puis repli sur l'unique auteur d'un 1-à-1, sinon création à qualifier) ; comptes avant/après et cas non résolus ; rejouable, jamais de comparaison de noms
- `channel list [--type {conversation_mail,one_on_one_chat,group_chat,team_channel,notes,agenda}] [--search SEARCH] [--limit LIMIT]` — discussions connues (chats, conversations de mail), la plus récente d'abord
- `channel make-reactive [--minutes MINUTES] [--remove] channel` — mode réactif temporaire d'une discussion : son réveil n'attend pas le calme de 2 min, un chat en est relu toutes les 15 s ; active ou prolonge (sans jamais raccourcir), --remove coupe
- `channel reactive` — discussions actuellement en mode réactif
- `channel set --ref REF --type {conversation_mail,one_on_one_chat,group_chat,team_channel,notes,agenda} [--title TITLE] [--system SYSTEM] [--approval APPROVAL]` — enregistre une discussion connue (ex. le chat de notes du titulaire, « 48:notes »)
- `space` — les espaces configurés (travail, personnel...) et leurs comptes
- `space list` — espaces actifs (id, slug, nom, catégorie) et leurs comptes
- `watch [--interval INTERVAL] [--with-teams] [--teams-interval TEAMS_INTERVAL] [--turns TURNS] [--shadow] [--dry-run] [--force] [--no-conversation] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL] [--connector CONNECTOR] [--quiet]` — démon de veille portable (Linux, macOS, Windows, Docker — zéro systemd/cron) : enchaîne `collect` à cadence configurable en respectant les horaires par espace

#### Installation et outils

- `help [topic]` — affiche une page d'aide du binaire, comme `visum help bridge` ; sans sujet, les liste
- `config` — le fichier de configuration
- `config migrate [--write]` — renomme les anciennes sections, clés et valeurs françaises du fichier de configuration (à blanc sans --write)
- `demo [--dir DIR] [--force] [--two-spaces] [--receive ACCOUNT] [--text TEXT]` — crée une base d'essai fictive dans un dossier à part (aucun compte nécessaire, rien ne peut partir)
- `backup [--dir DIR] [--keep KEEP] [--without-secrets]` — Copie cohérente de la base (rotation : les 5 dernières, et la première de chacun des 7 derniers jours) ; --without-secrets écrit à la place une copie d'essai.
- `connection [--state] [--settings] [--import-files] [--space SPACE] [--category {personal,work,other}] [--account ACCOUNT] [--tool TOOL] [--connector CONNECTOR]` — Peut lancer une connexion : relie l'application au compte du titulaire chez le fournisseur du connecteur actif (Microsoft 365 : une adresse et un code à saisir dans le navigateur). Sans option, seulement faute de jeton valide ; nommer une cible connecte même avec un jeton valide. Jeton jamais affiché. --state : droits du jeton.
- `serve [--socket PATH]` — Sert les appels sur une socket Unix locale : chaque appel s'exécute sous l'utilisateur Visum, pour un agent qui tourne sous un autre utilisateur.
- `mcp [--all-tools]` — Sert les lectures et écritures gardées de Visum comme serveur MCP sur stdio (JSON-RPC 2.0, aucun port réseau).
- `client-key` — clés que des programmes présentent à Visum, et ce que chacune peut faire
- `client-key can [--full] [id]` — ce qu'une clé client peut lancer, et ce qui débloquerait le reste
- `client-key caps [--hourly HOURLY] [--daily DAILY] [--approval APPROVAL] id` — fixer les plafonds d'envoi automatique d'une clé client
- `client-key create --label LABEL --role {reader,drafter,sender,owner,admin} [--space SPACE] [--account ACCOUNT]` — émettre une nouvelle clé client et la montrer une seule fois
- `client-key list` — lister les clés clients, leur libellé, leur préfixe et leur état
- `client-key revoke id` — révoquer une clé client par son id
- `client-key role id role` — change le rôle d'une clé client
- `client-key scope [--space SPACE] [--account ACCOUNT] [--clear] id` — fixer ou retirer les espaces et comptes qu'une clé client peut lire
- `client-key subscribe [--space SPACE] [--account ACCOUNT] [--topic TOPIC] [--reason {owner,auto_channel,urgent,incoming_message,topic_to_scope,checkpoint,health}] id` — réveiller une clé client pour un compte, un espace, un sujet ou un motif de réveil
- `client-key unsubscribe [--space SPACE] [--account ACCOUNT] [--topic TOPIC] [--reason {owner,auto_channel,urgent,incoming_message,topic_to_scope,checkpoint,health}] [--all] id` — ne plus réveiller une clé client pour un compte, un espace, un sujet ou un motif, ou plus du tout
- `client-key wake [--command COMMAND] [--detach] [--clear] id` — fixer ou retirer le programme qui réveille une clé client (terminal du titulaire seulement)
- `repo` — dépôts de code, et les agents qui y travaillent
- `repo complete [--dry-run]` — remplit depuis le réel (annuaire du routeur, dossiers git de [routing] folders), sans rien inventer
- `repo list [--status {qualified,to_qualify}]` — dépôts, leur statut de routage, postes et agents
- `repo qualify [--machine MACHINE] [--order ORDER] [--path PATH] [--directory-name DIRECTORY_NAME] [--directory-listed DIRECTORY_LISTED] [--tool TOOL] [--model MODEL] [--note NOTE] [--role ROLE] [--address ADDRESS] [--thread THREAD] [--source {reference_data,stated_by_owner,assumed}] [--approval APPROVAL] repo` — renseigne un poste et/ou un agent d'un dépôt (stated_by_owner exige une parole)
- `repo show repo` — un dépôt : postes (ordre, replis), agents, sujets, ce qui manque
- `routing` — qui traite un sujet : le routeur et sa couverture
- `routing coverage` — routeur actif ; sujets sans dépôt, dépôts sans poste, sans agent ou sans sujet
- `route [--person PERSON] [--topic TOPIC] [--message MESSAGE] [--text TEXT]` — qui gère un sujet, une personne, un message ou un texte : dépôt, postes, agent (DONNÉES, jamais une commande)
- `mode` — les règles de mode d'envoi, et celle qui s'applique à une discussion
- `mode matrix` — matrice active (défauts système et mandats actifs)
- `mode show [--channel CHANNEL] [--channel-type {conversation_mail,one_on_one_chat,group_chat,team_channel,notes,agenda}] [--person PERSON] [--topic TOPIC]` — résolution expliquée du mode d'envoi pour une discussion × personne × sujet
- `checkpoint` — les moments fixes où l'agent fait le point sur ce qui attend ; `visum to-handle --checkpoint` en montre un avant sa fermeture
- `checkpoint close [--checkpoint HH:MM|current] [--read-at ISO]` — clôt un point de reprise (une heure configurée comme 13:00, ou current, par défaut : le dernier déjà dû, donc la nuit celui de la veille) : avance `point_precedent` et marque les envois automatiques comme rapportés ; sans effet s'il est déjà clos
- `checkpoint list` — l'horaire effectif des points de reprise par portée (défaut, espaces, comptes) et les prochains points
- `setting` — réglages personnels : heures de réveil, moments de point, délais
- `setting list` — réglages personnels : valeur, défaut et provenance de la valeur
- `setting reset [--space SPACE] [--approval APPROVAL] name` — retire une valeur posée par `setting set` : retour à assistant.ini ou au défaut
- `setting set [--space SPACE] [--approval APPROVAL] name value` — change un réglage personnel, dès la prochaine passe
- `report` — comptes rendus au titulaire de ce qui est parti automatiquement
- `report deliveries [--reading]` — envois automatiques non rapportés au titulaire, marqués rapportés (point quotidien)

<!-- END GENERATED: command-catalog -->

**Ce que la liste ne dit pas.** Écrit à la main, par rubrique : les défauts, les notes, les garanties de lecture pure et les renvois. Les commandes, leurs options et leur description d'une ligne sont dans la liste ci-dessus.

| Besoin | Ce que la liste ne dit pas |
|---|---|
| **Où en est-on** | `state` : version installée et dernière version accueillie, droits réels du jeton, collecte, mandats, réveils. `health` : un verdict de collecte par compte actif (âge de sa dernière passe réussie face à `[preflight] collection_freshness_min`, échecs d'affilée de ce compte, état du jeton ou de la session lu hors ligne ; pour un compte IMAP, si `IMAP_AUTHSERV_ID` est renseigné, en `authserv_id_set`, `null` pour les autres connecteurs ; et signal de réveil). Lecture seule, sauf `health --notify` (ci-dessous). **Code de sortie `4` quand un compte ou le signal est dégradé**, la réponse restant écrite en entier. Sur une base d'essai (`visum demo`), son compte de démonstration n'a rien à collecter : il n'est pas jugé, et un avertissement le dit. Les échecs d'affilée sont comptés comme `health` les compte (une passe de chat à la minute, Teams ou passerelle téléphone, en exige cinq d'affilée) ; `reasons` parmi `failing`, `stale`, `never_collected`, `token_invalid`, avec la commande `fix`. Le même bloc `collection_health` figure dans `welcome` et `state`, et `state` compte `consecutive_failures` par compte et connecteur. `space list` : espaces actifs et leurs comptes actifs. `to-handle` : lecture pure hors `--checkpoint`, qui note l'instant de lecture pour la clôture ; une ligne par conversation, états de traitement dérivés (plus bas). `--space` accepte id, slug ou nom, et garde les conversations, dossiers, suites et réunions d'un espace, pas les qualifications reportées, les mandats, les rythmes ni la revue d'apprentissage ; `--why` n'est pas coupé. `checkpoint close` (le point courant par défaut) et `checkpoint list` (l'horaire de chaque point par portée). |
| **Avant de rédiger** | `brief` : ce qu'il faut savoir, et les trois derniers messages de la discussion, en lecture pure. Voir [À savoir](#à-savoir). |
| **Après un réveil** | `wakeup show N` : premier appel, qui marque le réveil pris en compte et rend son texte intégral et `to_know` par discussion ; depuis le terminal du titulaire, sur le réveil d'une clé cliente, il ne marque rien. Motif `owner` : les messages du titulaire dans le chat de notes, texte intégral, à qui répondre par `send --message ID --text …`, marqué. `wakeup close N --follow-up acted\|nothing` : rend `open_messages` ; avec `--messages`, qualifie dans la même passe les messages encore ouverts du réveil, avec les statuts et l'historique de `message qualify --status` et le motif `wakeup_closed`, réversible par message. Ne touche que ce que `wakeup show N` a rendu au même agent. Les messages ouverts restants non montrés donnent `unshown_messages` et `read_command`, n'enregistrent aucune suite, et le réveil reste ouvert. Sur un réveil `checkpoint`, clôt aussi le point. |
| **Lire** | `message show ID` : parmi les destinataires des mails, les identités actives du titulaire, ses alias collectés et les adresses mail des comptes actifs sont reconnus. Si le texte à la source diffère, `--fresh` affiche un avis avant le message enregistré en mode texte. Le bloc `fresh` contient la version à la source. |
| **Réserver** | `message claim ID` : un agent réserve un message avant d'agir dessus, pour qu'aucun autre n'y réponde. Voir [Réservation d'un message](#réservation-dun-message-message-claim). |
| **La journée, une réunion** | `brief --today` (`--space S` : seulement ce qui tient aux conversations et réunions d'un espace ; la collecte, les réveils, les mandats et les qualifications reportées restent) : le jour et l'heure ; ce qui demande un geste (un envoi dont on ignore le sort, une source qui n'est plus lue, un brouillon accepté et pas envoyé, un réveil pas vu, un mandat à valider, des envois automatiques à rapporter, une réponse en retard, une invitation sans réponse) ; les dossiers à échéance ou qui attendent le titulaire ; quand chaque source a été lue ; les réunions qui restent aujourd'hui (annulées, en conflit, ce qui en a été décidé) ; les points ouverts (le début du dernier message, le dernier mot du titulaire, le brouillon en attente, la suite notée et son ticket) ; les brouillons en attente, chacun avec la note de `to-handle` quand une réponse est venue après lui ; ce qui est parti aujourd’hui (`sent_today` : destinataire, heure locale, proposition, `simulated` sur une base d’essai ; les messages et mails dont on sait qu’ils sont partis, au jour du fuseau configuré) ; les suites à faire ; ce qui a été rangé sans réponse ; les cinq dernières discussions en attente des autres ; les règles `resuming`. `brief --meeting ID` (un id de `agenda list` ; `--topic` pour les règles d'un sujet) : tient-elle, qui y sera et sa réponse, les derniers échanges dans l'espace de la réunion (l'organisateur, ou l'autre à deux : cinq de chaque côté en sept jours, leur discussion directe d'abord ; six personnes au plus, pour les autres le dernier message du mois), ce qui reste ouvert avec eux, les règles `meeting`. `brief --about X` (`--space S`) : un client, un sujet, une personne. Les cinq discussions qui le disent le mieux ou en dernier (d'abord celles où la personne écrit, celles du sujet), par date : les deux derniers messages (cinq quand c'est la principale), le passage qui dit X s'il n'y est pas (les mails automatiques, et ceux auxquels personne ne répond jamais, à part, en une ligne), la suite notée et son ticket ; les réunions du mois d'avant et d'après, les dossiers, notes et journal, les règles. Un texte compte quand il dit les mots de X, entiers, jamais parce qu'il a un sens proche : si aucun ne le fait, la réponse le dit, avec les noms qui ressemblent à X et les trois messages les plus proches par le sens. Trois à cinq secondes. Les deux autres sont en lecture seule, en moins d'une seconde ; rien n'est noté par importance ; ce qui est coupé est compté, avec sa commande. |
| **Notes sur un message** | `message show`, `context message`, `brief --message`, `wakeup show` et `preflight open` (quand il répond à un message, via `--message` ou `--proposal`) donnent sous `notes` les notes en vigueur du message et de sa conversation, avec les champs des notes d'un dossier (`text`, `author`, `source`, `approval`, `from`) et `object_table` (`message` ou `channel`, comme dans `note list`) : les notes du message d'abord, puis celles de la conversation, chaque groupe de la plus récente à la plus ancienne. Trois sont montrées ; `more_notes` dit alors combien il en reste (`note list --on message:ID`, `note list --on channel:ID`). Aucun des deux champs quand il n'y en a pas. Le scellé et le périmètre d'une clé sont ceux de `note list`, et une clé à périmètre ne lit que le genre d'un accord. Une note n'est ni une règle ni un accord. |
| **Ce que contient une pièce** | `note add attachment:ID "…"` : l'agent dit en une phrase ce qu'il y a vu (une nouvelle remplace la précédente). `search` la retrouve alors, avec la pièce, son message et `author: assistant` : les mots de l'agent, pas la pièce. Visum ne lit ni ne résume rien lui-même : `attachment read` et `message show` disent seulement `to_summarise` quand elle manque ; une image de mail, peut-être un logo ou une signature, ne compte qu'une fois lue. |
| **Rangé sans réponse** | `to-handle`, et `to-handle --checkpoint` au premier point du jour, listent sous `closed_without_reply` les messages d'une personne fermés depuis moins de sept jours, avec un ticket noté sur eux ou leur dossier, quand ni le titulaire, ni l'agent pour lui, n'a écrit, envoyé ou réagi depuis, et qu'aucune suite n'est déclarée. Une ligne par discussion ; pas les groupes. `message qualify ID --no-reply` dit qu'aucune réponse n'est à faire : la ligne ne revient pas. |
| **Suite à faire** | `message qualify ID --status closed --retry DATE --todo "…" --ticket T` : le message est réglé, il reste quelque chose à faire. À partir de ce jour, `to-handle` et chaque point le listent sous `follow_ups`, jusqu'à `--retry none`. Sans `--retry`, le jour de la prochaine revue de la semaine. Seule une suite déclarée par `--todo` ressort. Après un envoi déclaré `--commitment yes`, `to_note` demande s'il y en a une. |
| **Mail cité** | `message show`, `wakeup show` et `context message` taisent la fin citée d'un mail quand c'est sûr : un en-tête Outlook complet, puis, mot pour mot, un mail plus ancien de la même conversation. Pour un mail coupé à 20 000 caractères, le début de ce mail suffit. `quoted` dit combien de mots et dans quel message ; `message show ID --full` rend tout. Au moindre doute (une réponse dans la citation, un lien ou une image ajoutés, le mail cité pas collecté), et pour un transfert (`TR:`, `FW:`), tout sort. Le texte en base ne change pas. |
| **Qualifier** | `message qualify ID` pose le statut, le sujet, le dossier, la date de reprise et, avec `--todo` et `--ticket`, la suite ; `--no-reply` le clôt sans réponse. `message backfill-bursts` est en lecture par défaut ; avec `--apply`, il clôt en `sent` avec le motif `burst_of_send #ID` les messages `proposed` d'une rafale restés ouverts après un envoi réussi. `message confirm CONVERSATION --outcome settled\|to_reply` tranche d'un coup les messages `to_confirm` d'une conversation, après lecture de la réponse du titulaire. |
| **Personnes** | `person search TEXTE` tolère les graphies phonétiques et dictées. `person place` : `PERSONNE` seul, `--all --common`, ou `--space S`. |
| **Sujets d'une personne** | `person topic PERSONNE SUJET` : lien personne ↔ sujet, historisé ; il alimente l'inventaire et le routage. `--source` dit d'où vient la décision (défaut : `stated_by_owner` avec `--approval`, sinon `assistant`). `--remove` retire le lien. |
| **Groupes de personnes** | `group add`, `group member`, `group list`, `group show` : des personnes nommées une fois, pour `rule … --group` et `mandate set --group`. Changer qui est dans un groupe qui sert à un mode ou à un mandat (en vigueur, ou proposé) demande l'accord du titulaire ; le reste est à l'agent seul, et tracé. Les lignes d'un mandat, ou de `mode matrix` sur un groupe, disent qui est dedans (`members`). |
| **Notes** | `note list [--on table:id] [--all]`. `note remove ID --approval …` ferme une note fausse ou périmée, avec l'accord du titulaire ; rien n'est effacé. `person show`, `case show` et `context` donnent la `source` et l'accord (`approval`) de chaque note, et l'accord de chaque changement d'état ; une clé à périmètre ne lit que la sorte d'accord (`declared`, `notes` ou `bridge`). `note add --source stated_by_owner` sans `--approval` enregistre la note et avertit. |
| **Dossiers, mémoire** | `case open\|show\|state\|list\|link` : les systèmes de lien stricts sont les connecteurs configurés, `bridge`, `tracker`, `forge`, `web`, `file`. `case unlink ID --approval …` retire un lien d'un dossier, avec l'accord du titulaire. `rule add\|list\|show\|attach\|remove` : voir [Règles](#règles). `log`, `note`, `link search`, `topic`. |
| **D'abord** (toute écriture) | `preflight open` demande un canal (déduit de `--message`), un destinataire (répétable ; aucun pour un bloc d'agenda, `--operation create`), un sujet et un engagement ; `--action` vaut `message`, `reaction`, `mail` ou `agenda`. `preflight confirm PF-N --text T`. `welcome [--short]` est l'entrée d'une session neuve. |
| **Mails** | `preflight open --action mail` (`--mail-operation` forward, reply ou create ; `--to` une adresse ou une personne, répétable). `mail forward\|reply --message ID` prend `--to`, `--cc`, `--bcc` ; `mail create` prend `--to`, `--cc`, `--bcc` et `--subject`. Chaque envoi prend `--text` ou `--file`, `--attach`, `--inline NOM=CHEMIN`, `--preflight PF-N`, et l'un de `--proposal ID` ou `--approval …` (`reply` accepte les deux), et `--dry-run`. `mail refetch-bodies` (Microsoft 365) restaure les sauts de ligne et les listes des mails stockés aplatis avant #67 : lectures `body` seules, bridées ; sans `--apply`, il ne fait qu'un essai ; `--apply` sauvegarde d'abord la base et ne touche jamais un corps dont le contenu a changé à la source. `message refetch-source-class` remplit `source_class` des mails collectés avant #27 sur chaque compte configuré dont le connecteur le permet (ou un seul avec `--account`) ; lecture seule, essai par défaut. `message refetch-mail-fields` remplit les champs typés des mails collectés avant leur stockage (expéditeur, réponse à, copie cachée, liste, drapeau, DMARC) en relisant chacun à la source par `ReadMail` ; lecture seule, bridée, essai par défaut ; `--apply` sauvegarde d'abord la base, puis écrit la ligne `message_mail` (une ligne d'un ancien analyseur est remplacée entière) et les lignes d'adresse manquantes ; un mail que la source n'a plus est marqué et jamais retenté ; une passe coupée par `--limit` ou par le budget reprend depuis la base. |
| **Répondre** | `register note`, même sans action. `propose [--exact]` vise le dernier message de la rafale, ou ce seul message avec `--exact` ; `propose --person P` et `send --person P` écrivent le premier message (chat à deux : voir plus bas). `proposal drop ID…` range un brouillon qui n'a plus lieu d'être : rien ne part, sans accord ; ses messages reviennent à traiter. Il reprend aussi un accord enregistré et pas encore envoyé (`validated_as_is` ou `corrected`, sur le mauvais texte par exemple) : la réponse et son accord restent dans l'historique, cet accord ne sert à aucun autre texte, les pre-flights liés à la proposition sont annulés et un verdict jugé juste repasse à « à constater ». Un refus ou un `no_follow_up` ne se reprend jamais, et une proposition envoyée, ou dont l'envoi est réservé ou incertain, refuse. `react --message ID --reaction …` est une vraie réaction Teams, sans message : mêmes garde-fous qu'un envoi. `auto` veut dire mandat actif, `proposition` veut dire `--approval` du titulaire, `never` refuse. La ligne `send` est de type `reaction`, et `report deliveries` l'ignore. Une fois un texte décidé par le titulaire, `context`, `proposal show`, `search` et `report deliveries` le donnent comme texte de la proposition ; `proposal show` ajoute alors `first_draft` quand le premier brouillon diffère. Un refus ou `no_follow_up` garde le brouillon. |
| **Règles** | `mode show` explique la ligne gagnante de la matrice pour une discussion, une personne et un sujet. `mode matrix`. `follow list\|set\|remove\|confirm`. `auto suspend\|resume [--key ID]`, `auto state`. `setting list`, `setting set NOM VALEUR`, `setting reset NOM [--space S]` (plus bas). `phase`. `wakeup incoming state\|enable\|disable`, qui demandent la parole du titulaire pour les deux derniers. `wakeup pace set\|list\|stop`, qui n'en demandent pas : un rythme borne la fréquence à laquelle un groupe ou un canal réveille, tandis que les messages directs, les mentions personnelles et les règles d'urgence réveillent toujours tout de suite. `wakeup test [--dry-run]` sort `4` quand la commande de réveil n'a pas démarré, a dépassé son délai ou s'est terminée avec un statut non nul ; `0` sinon. |
| **Bilans** | `register show\|summary`, `candidates`, `report deliveries` (son `--reading` est une lecture pure). Le compte rendu d'un envoi automatique va au fil du pont en mode `bridge`, au chat de notes à soi en mode `notes` ; en modes `command` et `none` aucun chat n'est essayé : la réponse de l'envoi porte `report.relay: true` et `report.text` (le texte que l'agent transmet au titulaire), sans avertissement. |
| **Style du titulaire** | `style import --file props.json [--dry-run]` transforme des propositions d'analyse en lignes `propose` : rejouable, les rejets sont listés. `style seed` part des faits `style_*`. `style to-validate` donne le texte prêt pour le pont de contrôle (`ask`). `style validate ID --approval … [--correct champ=valeur]` et `style refuse ID --approval …`. `style list\|show\|resolve --person X [--channel Y\|--channel-type T] [--topic S]` : le pre-flight prend le style le plus précis (personne avant groupe, sujet avant tous, canal avant type avant tous) ; `validation` vaut `valid`, `not_validated` ou `none`. Table `owner_style` (versionnée) ; module pur `internal/core/style_*.go`. |
| **Router (qui gère ce sujet)** | `route` rend des **données** seulement (routeur, dépôt, chemin, postes `order` 1 = principal puis replis, agent habituel `{role, address, thread}`, raison, `qualified`, mention « à qualifier », `out_of_scope` pour un annuaire externe), **jamais une commande de lancement**. `repo qualify` : `stated_by_owner` exige la parole du titulaire ; sans `--source`, c'est `assumed`. `repo complete [--dry-run]` remplit depuis l'annuaire du routeur et les dossiers git de `[routing] folders`, sans rien inventer, rejouable, sans toucher une ligne `stated_by_owner`. `routing coverage` : routeur actif ; sujets sans dépôt, dépôts sans poste, agent ou sujet. `topic repo SUJET DEPOT --rank N --reason …`, `topic scope SLUG --space S…\|--clear`. Voir « Routage : qui gère ce sujet ? » plus bas. |
| **Qui a écrit** | `message sender-backfill [--dry-run]` pose l'auteur de chaque message sur l'existant : `assistant` pour un envoi de l'application ou une marque « 🤖 Assistant » (la copie d'un mail envoyé est reconnue par sa référence ou par son `Message-ID` dans le même compte ; pour un envoi sans l'un ni l'autre, par son texte : un mail du titulaire reçu entre 1 minute avant et 5 minutes après l'envoi, dont le texte commence par le texte envoyé, un seul envoi et une seule copie, sinon rien ne bouge ; un mail que le titulaire s'envoie à lui-même laisse deux copies, toutes deux de l'assistant), `assistant_presumed` pour un message du titulaire à ±3 min d'une écriture Teams de `ecritures.log` vers ce canal, `owner`, `others` ; il rend les comptes et liste les présumés à confirmer ; rejouable, jamais destructif. `message sender ID --value owner\|assistant\|other_party` corrige un message (la parole du titulaire n'est exigée que pour `owner`). `sender` est la source de vérité de « qui a écrit » (`from_owner` reste, par compatibilité). `message show\|search`, `context *` et les « derniers échanges » du pre-flight l'affichent avec l'étiquette « [agent] », et ces messages ne comptent pas comme du titulaire (style, `last_interaction`). Migration 8 ; module pur `internal/core/collect_sender.go`. |
| **Marque dans la boîte** | `message mark ID [--remove] --approval …` pose un drapeau ou une étoile sur un mail dans la boîte du titulaire, ou retire une marque posée par Visum ; voir [Marque dans la boîte](#marque-dans-la-boîte). |
| **Rattrapage et inventaire** | `collection history` (LECTURE SEULE de M365 ; section « Rattrapage historique » ci-dessous). `person inventory` liste tous les interlocuteurs humains : `received`, `sent`, `sent_groups`, premier et dernier échange, `channels`, `topics`, `card`, `trust`, `style` et `own_style`, `mandate`, `urgency`, `presented_to_owner` ; lecture pure. Table `message_recipient`. `person identities [PERSONNE] [--by-name]`, `person identity-confirm`, `person identity-unlink`. |
| **Agenda** | Lectures : `agenda list` (`--read-source` lit la fenêtre dans Graph, en lecture seule, 62 jours au plus, pour retrouver un id au-delà des 14 jours de la collecte), `agenda conflicts`, `agenda pending`, `agenda decisions [--event] [--history]`, `agenda blocks [--all]`, et `to-handle --checkpoint 8h` (ajoute `agenda_8h`). Écritures en base : `agenda decision EVT --decision attending\|skip_without_reply\|declining\|delegating\|to_decide\|tentative\|called_off`, `agenda block link` et `agenda block propose-removal`. **Écritures vers Microsoft 365** : pre-flight obligatoire : `preflight open --action agenda --operation reply\|create\|meeting\|modify\|delete`, puis `agenda confirm PF-N`, puis, sauf mandat qui laisse l'écriture partir seule, `preflight approve PF-N --approval …`, puis `agenda reply E --answer accept\|decline\|tentative`, `agenda create --topic (--start --end \| --day DATE[..DATE]) [--private]`, `agenda meeting` (une vraie réunion, avec invités et lien Teams ; `--no-teams` pour aucun), `agenda modify E`, `agenda delete E`, `agenda block remove BLOC` (tous avec `--preflight PF-N [--dry-run]` ; `--approval` ne compte que pour une écriture qu'un mandat laisse déjà partir seule). Section « Agenda » ci-dessous. |
| **Membres de chat** | `channel attach-members [--dry-run]` rattache `canal_membre.personne_id` : un mail connu, sinon le seul auteur `others` d'un chat à deux, sinon une personne `to_qualify` créée ; un membre dont l'id de compte est noté ne se rattache que par lui ; comptes avant et après et cas non résolus ; rejouable. La collecte et `collection history` rattachent désormais à l'écriture (`internal/store/channel_members_attach.go`). `person inventory` applique le même repli et rend `unlinked`. |
| **Mode réactif d'une discussion** | `channel make-reactive CANAL [--minutes 30]` (CANAL = id, référence externe ou titre exact) **active ou prolonge** une fenêtre de 1 à 120 min, défaut 30, sans jamais raccourcir celle en cours : le réveil de cette discussion n'attend plus le calme de 2 min, et un chat en est relu toutes les 15 s comme un chat chaud ; un message déjà reporté est libéré à la passe suivante, `pending_postponed` le dit. `channel make-reactive CANAL --remove` coupe avant terme. `channel reactive` est une lecture pure : fenêtres ouvertes, temps restant, messages reportés en attente. `channel list [--type T] [--search TEXTE] [--limit 30]` porte `reactive`, `total` et `truncated` (avec un avertissement d'une ligne `affichage de N sur M, utilisez --limit` quand la liste est tronquée) ; `state` et `collection state` nomment les canaux en mode réactif (`reactive_channels`). Refusés (code 2) : le chat de notes (réveil `owner` déjà immédiat), un agenda (aucun message), une durée hors 1 à 120. Sans parole : fenêtre courte et bornée, demandée pour un échange en cours. Seul chemin d'écriture de `canal.reactif_jusqu_a`, tracé dans `history` ; la collecte ne fait que le lire. Règle : « Mode réactif d'une discussion » ci-dessous ; fonctions pures `internal/core/guard_*.go` (`est_reactif`, `fin_mode_reactif`, `planifier`), commande `cmd/visum/write_channel.go`. |
| **Doublons et fusion** | `person duplicates [--limit N]` (candidats : même nom, alias partagé, slug proche, identité partagée ; lecture pure, **jamais de fusion automatique**). `person merge GARDE ABSORBE` (id, slug ou nom exact) s'exécute en UNE transaction : elle reporte identités, alias, faits, confiance, relations, groupes, sujets, dossiers, membres de canal, auteurs et destinataires de messages, événements, journal, notes, règles, liens, règles de mode et d'urgence, styles ; un doublon exact est fermé « fusion » ou laissé sur l'absorbée, la gardée prévaut ; l'absorbée est archivée et `merged_into_id` posé. Refus : le titulaire, même personne, déjà fusionnée, natures différentes. `--dry-run` rend le plan et les comptes avant et après, sans rien écrire. `person distinct A B` (deux personnes différentes : la paire n'est plus proposée). `person merge-preview ID [--ids]` donne le détail par table et colonne, de quoi défaire à la main ; pas d'annulation automatique. Tables `fusion_personne` et `personne.fusionnee_dans_id` ; règles pures `internal/core/memory_fusion_plan.go` ; commande `cmd/visum/write_memory_fusion.go`. Un test échoue si une table référençant `person` n'est ni traitée ni ignorée explicitement. Un accord du titulaire (`--approval`) est requis quand une ligne de mode ou de mandat couvre l'une des deux personnes ou l'un de leurs groupes. |
| **Personnes scellées** | `person seal ID\|SLUG [--allow-writing] [--purge] [--apply] --approval …` et `person unseal ID\|SLUG --approval …` (voir [Personnes scellées](#personnes-scellees)). |
| **Échanges avec une personne** | `exchanges --conversation ID [--n N] [--since …]` lit une conversation entière, du plus ancien au plus récent (les 200 derniers sans `--n`) ; quand des échanges plus anciens sont laissés, `cut` vaut vrai et un avertissement donne le total. `exchanges --person P [--n N \| --since 7j\|30j\|AAAA-MM-JJ] [--channel ID\|TITRE\|TYPE]` (lecture pure, n'écrit rien) : fil chronologique (le plus ancien d'abord) des derniers messages avec la personne, **tous canaux confondus**, texte **entier** (borne de sécurité 6 000 car., avec la mention `message show ID`), secrets masqués. Chaque échange porte `id`, `when_local`, `channel`, `channel_type`, `direction` (`from_owner`, `from_contact` ou `from_agent` : un message `assistant` ou `assistant_presumed` est de l'agent, jamais du titulaire), `sender`, `text`, `truncated`. `--n` vaut 10 par défaut (50 avec `--since`). Personne résolue comme `person show` (avertissement « résolu depuis… », refus si plusieurs). Bloc `coverage` et avertissement d'une ligne quand la couverture locale (`covered_since`) est postérieure à `--since` ou récente sans borne. **Sélection** : ses messages (auteur) ; les messages du titulaire dans son chat à deux ; les mails du titulaire dont elle est destinataire ; **groupes** : ses messages, plus ceux du titulaire qui lui répondent (après un de ses messages ET, soit dans les 24 h qui suivent, soit avant un message suivant d'elle). Une personne `machine` ou `list` : ses propres messages sont écartés. Le code ne qualifie jamais le ton : il rend les textes. Règles pures `internal/core/messages_exchanges.go` ; commande `cmd/visum/read_messages*.go`. |
| **Recherche sémantique** | `search "<texte>" [--types message,person,topic,case,rule,note,event,log,proposal] [--limit 10] [--since JJ/MM] [--person P]` (lecture pure, **indicatif**), `search index [--budget-seconds N] [--all] [--dry-run]`, `search state`, `search install [--dry-run] [--force]`. Section « Recherche sémantique » ci-dessous ; tables `embedding` et `embedding_etat` ; règles pures `internal/core/search_*.go`, moteur `internal/onnx/`, commande `cmd/visum/read_search.go`. |
| **Apprentissage proactif** | `learning signals [--limit N] [--window J] [--family F] [--all]` (lecture pure ; 7 familles scorées par activité récente sur 30 j : `trust`, `card`, `style`, `topic`, `case`, `mandate`, `rule`, plafond 5, la meilleure de chaque sorte d'abord). `learning mark-done [--cooldown-days N] [--no-cooldown]` clôt la passe : il remet le délai d'entretien à zéro et pose un cooldown de 14 j sur les signaux non résolus du lot. `learning postpone CLE [--days N] [--reason …]`, `learning ignore CLE [--reason …]`, `learning reset CLE`. **Découplé du pont de contrôle** : quand le délai d'entretien (`[learning] interval_days = 3`) est échu et qu'il existe au moins un signal actif hors cooldown, `preflight open` et `welcome` rendent le bloc `learning` (`from: true`, top 5 signaux, consigne). Table `signal_apprentissage` ; règles pures `internal/core/learning_*.go` ; commande `cmd/visum/write_learning.go`. |
| **Paroles** | `approval verify FIL MSG` vérifie la parole du titulaire via le pont de contrôle (le message existe et son auteur est le titulaire) et l'enregistre ; refusé si le message ne vient pas du titulaire. |
| **Exploitation** | `collect [--teams\|--chats] [--quiet]` (`--chats` est l'alias de `--teams`). `collection state` (inclut `accounts` avec `covered_since`, date du plus ancien message stocké par compte). `collection backfill-accounts [--dry-run] [--apply]` (lecture par défaut). `collection fill-gaps [--gap ID] [--budget-seconds SEC] [--dry-run]`. `connection [--state]`. `backup [--dir D] [--keep N] [--without-secrets]`. `delivery uncertain\|resolve`. `register show\|summary`. `candidates`. `report deliveries [--reading]`. |
| **Clés client et mode protégé** | `client-key create --label NOM --role R [--space E] [--account C]` (clé montrée une fois), `client-key list`, `client-key can [ID]` (ce qu'une clé peut lancer et pourquoi pas le reste ; une clé demande pour elle-même, `--full` donne une entrée par commande), `client-key role ID R`, `client-key caps ID --hourly N --daily N`, `client-key revoke ID`, `client-key scope ID --space E --account C\|--clear`, `client-key subscribe\|unsubscribe ID --account C --space E --topic S --reason M` (`unsubscribe … --all`), `client-key wake ID --command CMD [--detach]\|--clear` (terminal du titulaire seulement). L'option globale `--client-key CLE` / `VISUM_CLIENT_KEY`, et le réglage `access_mode = open\|protected` : voir [Mode protégé](#mode-protégé-access_mode---client-key). |
| **Mode socket** | `serve --socket PATH` est le serveur ; `--socket PATH` / `VISUM_SOCKET` est le client : voir [Mode socket](#mode-socket-visum-serve). |
| **Serveur MCP** | `mcp [--all-tools] [--db CHEMIN] [--as QUI]` (JSON-RPC 2.0 sur stdio) : voir [Serveur MCP](#serveur-mcp-visum-mcp). |

**Réponse déjà partie** (#1353) : `preflight open --proposal N` lève `reply_already_sent`, qui ne bloque jamais, quand depuis la décision sur le brouillon une réponse au même message est partie, ou le titulaire a répondu à la main dans la conversation (brouillon pas encore envoyé). `proposal show` donne alors `later_reply` (`at`, `proposal_id` ; `group` quand une réponse à la main dans un groupe peut viser quelqu'un d'autre).

**Listes coupées (visum#172).** Une commande de liste avec une limite (`case list`, `log`, `rule list`, `note list`, `agenda decisions`, `wakeup list`, `preflight list`, `style list`, `approval list`, `proposal list`, `register show`) renvoie le vrai `total` et `truncated`, et avertit `affichage de N sur M, utilisez --limit N (--limit 0 : tout)` quand elle n'en montre qu'une partie. `--limit 0` liste tout. `rule list` n'a pas de limite par défaut : elle liste toutes les règles. Hors périmètre : `to-handle` (un plafond par section, `--limit`), `message search` et `search` (résultats classés, pas des listes). Utilitaire pur : `internal/core/cutoff.go`.

**Une lecture ne change jamais l'état** : toute commande de lecture (`state`, `space list`, `to-handle` hors `--checkpoint`,
`wakeup list`, `message show|search` (avec `--fresh` aussi), `context *`, `person search|show`, `case show|list`,
`mode show|matrix`, `mandate list|suggestions`, `register show|summary`, `candidates`, `proposal list|show`, `channel list`, `channel reactive`,
`report deliveries --reading`, `approval list`, `auto state`, `phase show`, `collection state`…) est rejouable
à l'infini : aucune écriture en base. Exceptions voulues, les seules :
- `welcome` (hors `--short`) : enregistre la version installée dans `reglage` (`version_vue`) une fois quand elle change ; `welcome --short` reste en lecture pure ;
- `to-handle --checkpoint` (visum#1000) : une fois la lecture réussie, note l'instant de lecture sur le curseur de point de l'appelant (`point_lu_le` dans `curseur` pour le curseur partagé, `client_key_checkpoint.read_at` pour une clé qui a son propre curseur), afin que `checkpoint close` (sans `--read-at`) et `wakeup close` d'un point avancent le curseur à cet instant et l'effacent. Plusieurs lectures avant clôture gardent la plus ancienne valide. Une lecture limitée à un espace (`--space`) est notée comme les autres : le curseur reste alors à la plus ancienne lecture, un message peut donc être montré deux fois plutôt que sauté. Rien n'est écrit quand l'appelant n'a pas le droit de clore le curseur ; si l'écriture échoue (base en lecture seule, par exemple), la commande réussit quand même avec un avertissement rappelant `--read-at`. La note `read_only_checkpoint` dit lequel des trois cas s'est produit. Ne marque jamais un message comme lu ni clos (ADR 0007) ;
- `wakeup show N` : le premier appel écrit « pris en compte » (`acknowledged_at`), sauf depuis le terminal du titulaire sur le
  réveil d'une clé cliente ;
- `wakeup close N` ne touche que ce que `wakeup show N` a rendu au même agent (la clé client, ou l'acteur sans clé), noté dans `historique`. `--messages` ne qualifie que ceux-là. S'il reste des messages ouverts non montrés (rattachés pendant la lecture de `show`, ou aucun `show`), la réponse donne `unshown_messages` et `read_command`, n'enregistre aucune suite, et le réveil est ouvert et resignalé. `show` n'acquitte rien si un message qu'il n'a pas rendu a été rattaché. Sans `--messages` et sans aucun `show` préalable, la fermeture ferme le réveil comme avant. Un réveil lu avant cette règle demande un nouveau `show` avant `close --messages`.
- `health --notify` (visum#765) : le signal d'absence de collecte, lancé par sa propre minuterie (toutes les 15 min, et par `OnFailure=` des unités de collecte sous Linux). Il lit les verdicts avec une base qui répond en 5 s au plus (`store.OpenDepotBusy`), et n'écrit qu'une marque par incident ouvert dans `reglage` (`health_alert.<compte>` ou `health_alert.signal`) ; un incident est signalé une fois, de nouveau après un jour s'il reste ouvert, et sa marque part dès que le compte est à nouveau ok. L'alerte tient sur une ligne de 200 caractères au plus, les noms de comptes d'abord. Une base illisible garde sa marque dans un fichier `0600` à côté d'elle (`<base>.health-alert`), signalée une fois par jour. Base illisible, seuls les modes `bridge` et `command` peuvent la signaler : le mode notes n'a pas d'émetteur sans la base. Pures : `internal/core/health_alert.go`.
- `attachment list ID` (l'id d'un message) : demande à la source les pièces de ce seul message et les enregistre, comme la collecte ;
  rejouable, une pièce connue garde son id et sa marque « lue ». Le rattrapage historique de Microsoft 365 note qu'un mail a des pièces
  sans les lister (un appel de plus par mail) : tant qu'elles ne le sont pas, `message show`, `wakeup show`, `context message` et
  `mail thread` rendent `attachments_not_listed` avec cette commande, jamais une liste vide, et le mail compte comme non lu avant une
  réponse. Gmail et IMAP les listent à la collecte. Un mail déplacé est retrouvé ; un mail supprimé est une erreur claire (code 4) ;
- `attachment read ID` : télécharge le fichier et écrit `read_at`. **Mail** : pièce `fileAttachment` du message. **Chat Teams** : fichier
  partagé (pièce `reference`) lu par `GET /me/chats/{chat}/messages/{msg}` → `attachments[].contentUrl` → `GET /shares/u!{lien}/driveItem` →
  `@microsoft.graph.downloadUrl` pré-authentifiée (aucun jeton envoyé), **lecture seule** (droits `Files.Read.All`, `Sites.Read.All`).
  **Images collées** : repérées à la collecte — Teams : `<img …/hostedContents/{id}/$value>` du HTML ; mail : pièces « inline »
  référencées par `cid:` (le listage des pièces d'un mail se déclenche aussi sur un `cid:` du corps : `hasAttachments` ne compte pas les
  pièces « inline ») — enregistrées comme pièces (`piece.genre='image'`) **sans contenu téléchargé**, le texte gardant un
  repère « [image 1] » à leur place ; une image Teams se télécharge par `GET /chats/{chat}/messages/{msg}/hostedContents/{id}/$value`
  (jeton du titulaire, `Chat.Read` déjà accordé ; l'extension du fichier vient du type MIME de la réponse). `wakeup show`, `message show`
  (et le pre-flight) les signalent : « 1 image : `visum attachment read 812` ». Aucun nouveau droit Microsoft.
  **Mail joint à un mail** : une pièce `itemAttachment` de type message se télécharge en `.eml` (`GET …/attachments/{id}/$value`,
  MIME d'un élément joint ; type de l'élément lu par `$expand=microsoft.graph.itemattachment/item`) ; `attachment read` rend en plus `mail_joint`
  (`expediteur`, `date`, `date_local`, `subject`, `text`, `attachments` imbriquées, qui restent dans le `.eml`, sans ligne `attachment`). Un événement,
  un contact (« élément joint de type … ») et une référence cloud restent refusés, chacun avec sa phrase. Aucun nouveau droit.
  **Mail déplacé** : un id Graph qui ne répond plus (404 : le mail a changé de dossier, et un mail ancien n'est jamais revu par
  la collecte) fait retrouver le mail par son `internetMessageId` (`GET /me/messages?$filter=…`, lecture seule) ; l'id Graph du message et
  ceux de ses pièces sont mis à jour en base (trace `message_status`), puis la lecture est refaite une seule fois ; 0 ou plusieurs résultats
  = erreur claire, sans devinette. Même rattrapage pour `message show --fresh` et les pièces d'origine d'un transfert.
  Même dossier `~/.local/state/assistant/pieces` (0700), fichier 0600, jamais écrasé ; 100 Mo au plus ; un dossier ou un élément sans
  fichier est refusé. Un fichier **non partagé avec le titulaire** (403/404 sur le lien) est dit tel quel, sans contournement ;
- `message show ID --fresh` : sur un id Graph périmé seulement, la remise à jour de l'id décrite ci-dessus écrit en base ;
- `report deliveries` **sans** `--reading` : marque les envois rapportés (avec `--reading` : lecture pure) ;
- la première ouverture d'une base d'un schéma plus ancien applique les migrations (`PRAGMA user_version`), une fois. La migration 33 renomme en `projet_tracker` la colonne du projet de suivi de `sujet` quand une base plus ancienne la porte sous un autre nom `projet_*`, valeurs gardées. La migration 35 ajoute la règle de suivi qui a rendu un message urgent (vide pour les anciens messages). La migration 36 ajoute les rythmes de réveil (`wake_pace`). La migration 34 note le compte de chaque identifiant, rempli pour les anciens quand leurs messages n'en désignent qu'un.
- **Réglages retirés** (visum#123) : un fichier de configuration qui contient encore `[general] lang` (utiliser `[general] language`), `[notification] bridge_cmd` (utiliser `[bridge] cmd`) ou `[notification] mode = commande` (utiliser `command`) est refusé avec `config_invalid`, en nommant le nouveau réglage ; rien n'est lu sous l'ancien nom.

Gestes d'écriture explicites qui remplacent les écritures cachées : `checkpoint close [--checkpoint HH:MM|current]` (défaut : le point courant ; `checkpoint list` montre l'horaire par portée)
avance le curseur `point_precedent` et marque rapportés les envois automatiques listés par `to-handle --checkpoint` (lien
`bridge/compte_rendu`), puis rend ce qui a été clos ; `wakeup close N` d'un réveil de motif `checkpoint` fait la même chose (une seule
fonction, `clore_point`). Un second `checkpoint close` du même point (jour de Paris + heure, curseur `point_clos`) est sans effet et
le dit (`already_closed`). **L'expiration d'un mandat** dont `expires_at` est passé est pilotée par le temps : elle s'écrit à la
collecte et à l'envoi seulement ; les lectures (`mode show|matrix`, `mandate list|suggestions`, `state`, `auto state`, mode
calculé des messages) calculent l'état « expiré » sans l'écrire (`mandate list` montre `state: expired`, `expire_calcule: true`).

**La parole du titulaire** (`--approval`) : déclarée par défaut, vérifiée en option ; voir
[L'accord du titulaire](#laccord-du-titulaire---approval). Les règles initiales (défauts de la matrice, mandats) vivent
**en base seulement** : plus d'amorce dans le code ; une base neuve sans règle retombe sur `proposal`/`marked` (défaut codé,
configurable via `[general] default_mark = marked|ninja`), et chaque règle se pose par `mandate set` avec la parole du
titulaire. Une portée (`--channel`, `--channel-type`, `--person`, `--group`, `--topic`) ou une marque sans `--send` est refusée,
jamais ignorée ; avec `--line`, elles s'écrivent dans la ligne.

**Limite de `sender`** : Graph ne distingue pas l'auteur réel (tout message posté avec le jeton du titulaire est signé le nom du titulaire, agent compris). L'application ne reconnaît que ses propres envois (id Graph dans `send`), la marque « 🤖 Assistant » et, en présumé, les écritures non expliquées de `ecritures.log` (une ligne expliquée par un envoi tracé dont la référence est connue ne couvre que cet envoi et ne jette plus de doute sur les messages voisins du titulaire ; le doute demeure pour une ligne sans envoi tracé ou un envoi sans référence connue) ; un agent qui écrit sans trace ni marque reste vu comme `owner`.

### Fichier de l'import de style

Le fichier de `style import` est une liste JSON de propositions, écrite avec les noms et les mots que rend `style list --json`. Un ancien nom ou mot français est refusé, et le refus nomme le nouveau.

- `person` (obligatoire) : un id, un slug ou un nom exact, ou `"*"` pour le style par défaut.
- Périmètre, tout facultatif : `group`, `channel` ou `channel_type` (`conversation_mail`, `one_on_one_chat`, `group_chat`, `team_channel`, `notes`, `agenda`), `topic` (son slug).
- `address_form` : `informal_address`, `formal_address`, `variable`, `unknown`.
- `register` : `casual`, `cordial`, `neutral`, `formal`, `technical`, `unknown`.
- `length` : `short`, `medium`, `detailed`, `variable`, `unknown`.
- `emojis` : `never`, `rare`, `frequent`, `unknown`.
- `trust` : `low`, `medium`, `high`.
- Texte libre : `opening`, `closing`, `language`, `notes`, et `examples` (une liste de chaînes).

```json
[{"person": "sam-example", "channel_type": "one_on_one_chat", "address_form": "informal_address",
  "length": "short", "emojis": "rare", "opening": "Salut Sam", "examples": ["Salut Sam, c'est fait."]}]
```

### Mode socket (`visum serve`)

Pour un agent qui tourne sous un autre utilisateur du système que celui qui possède la base et les jetons (#338, #679). Aucun port réseau : une socket de domaine Unix locale seulement.

- **Serveur**, lancé par l'utilisateur Visum : `visum serve --socket CHEMIN`, ou la socket passée par systemd (activation par socket : `LISTEN_PID` est le processus et `LISTEN_FDS=1`, descripteur 3 ; le chemin est alors inutile). Sans systemd, le serveur crée la socket en mode `0660` et refuse de démarrer quand le dossier parent ou une socket existante est accessible à tous, quand le dossier parent est modifiable par son groupe, ou quand l'un ou l'autre appartient à un autre utilisateur ; une socket morte du même utilisateur est retirée, une socket où un serveur répond encore est refusée. Il s'arrête proprement sur SIGINT/SIGTERM. `visum serve` est refusé quand `--socket` ou `VISUM_SOCKET` est posé (c'est le mode client), et refusé comme appel servi. `demo`, qui écrit des fichiers de qui le lance, est refusé de même, des deux côtés.
- **Client** : l'option globale `--socket CHEMIN` (avant le mot de commande, comme `--db`) ou `VISUM_SOCKET=CHEMIN` transmet l'appel entier : arguments, entrée standard (envoyée seulement par `connection`, la seule commande qui la lit, et seulement quand c'est un tube ou un fichier, 4 Mio au plus ; tout autre appel envoie une entrée vide) les variables de langue `VISUM_LANG` / `ASSISTANT_LANG`, et `VISUM_CLIENT_KEY` pour le mode protégé. La sortie et le code de sortie de l'exécution du serveur reviennent tels quels (`0` à `8`, et tout autre). Le client ne lit ni `assistant.db`, ni `assistant.ini`, ni aucun jeton. Un serveur injoignable, ou qui refuse la requête, donne `socket_unavailable` (sortie `4`). Sans `--socket` ni `VISUM_SOCKET`, rien ne change.
- **Chaque appel tourne dans un processus enfant** du binaire du serveur, avec l'environnement du serveur (donc `ASSISTANT_DB`, `ASSISTANT_CONF`, `HOME` de l'utilisateur Visum) les variables de langue de la requête et `VISUM_CLIENT_KEY` quand le client en présente une ; l'enfant ne voit jamais `VISUM_SOCKET`, et le serveur seul le marque `VISUM_SERVED_BY_SOCKET=1` avec l'uid du pair qu'il a vérifié.
- **Options refusées dans un appel servi** (sortie `2`, `socket_path_option`) : celles dont la valeur désigne un fichier de la machine, que le serveur ouvrirait avec ses propres droits : `--db`, `--socket`, `--file` (`send`, `propose`, `register note`, `preflight confirm`, `mail create|reply|forward`, `style import`), `--attach`, `--inline NOM=CHEMIN` (`preflight open|confirm`, `send`, `mail create|reply|forward`) et `--dir` (`backup`, `demo`). Transmettre le contenu des fichiers n'est pas encore fait. `repo qualify --path` reste permis : sa valeur est enregistrée, jamais ouverte.
- **Qui appelle** : le serveur écrit une ligne par requête sur sa sortie d'erreur : `visum serve: uid N pid P: <objet> <verbe>` (des noms que la CLI déclare, jamais une valeur ni l'entrée standard ; `uid ?` quand le système ne dit pas qui appelle, c'est-à-dire hors Linux). `--as` garde sa liste fermée (`assistant`, `owner`, `code`) ; en mode protégé, l'audit des écritures porte l'uid du pair (voir [Mode protégé](#mode-protégé-access_mode---client-key)) et la clé, et un appel servi de `client-key` demande une clé `admin`.

### Réservation d'un message (`message claim`)

Deux agents réveillés par le même message peuvent y répondre tous les deux. Un agent le **réserve** avant d'agir (#798, table `message_claim`, migration 59, règles pures dans `internal/core/message_claim.go`).

- **Prendre** : `message claim ID` réserve le message 30 minutes ; `--minutes M` en demande de 1 à 240. Le détenteur qui le reprend prolonge la réservation (`extended: true`), sans jamais la raccourcir. La prise par un autre appelant est refusée avec `message_claimed` (sortie `6`), dont `reason` et `fix` nomment le libellé du détenteur et l'expiration.
- **Vérifier** : `message show ID` porte `claim` (`holder` : le libellé de la clé client, `null` sans clé ; `expires_at`) tant qu'une réservation tient le message, et pas cette clé sinon.
- **Rendre** : `message claim ID --release` rend sa propre réservation (`released: false` si rien n'était tenu) ; celle d'un autre est refusée. Un appel sans clé client depuis le terminal du titulaire (la console), et une clé `admin`, libèrent n'importe quelle réservation.
- **Fin** : une réservation expirée, ou dont la clé a été révoquée, ne tient plus rien.
- **Détenteur** : la clé client de l'appel. En mode open, une clé présentée est vérifiée et désigne le détenteur ; les appelants sans clé ne sont pas distingués. En mode protégé, tout `message claim` présente une clé, la libération par la console ne s'applique donc pas : une clé `admin` rend la réservation d'une autre, ou le titulaire y met fin avec `client-key revoke ID`.
- **Périmètre** : une clé à périmètre ne réserve qu'un message du sien ; hors périmètre, la réponse est celle d'un message inexistant.
- **Appliquée** : `preflight open`, `preflight confirm` et `propose` refusent avec `message_claimed` un message réservé par un autre appelant, avant toute lecture à la source ou écriture. `propose` refuse aussi quand un autre détient un message de la rafale auquel il répondrait. Le détenteur, une réservation expirée et celle d'une clé révoquée ne bloquent rien.
- **À la consommation du pré-vol** : toute écriture qui s'en sert est refusée par `message_claimed` quand un autre appelant tient le message du pré-vol ou de sa proposition, y compris pour une réservation prise depuis l'ouverture du pré-vol.
- **Non couvert** : un envoi dans la conversation qui ne nomme aucun message reste permis ; un premier message à des personnes ne répond à aucun message.

### Mode protégé (`access_mode`, `--client-key`)

Authentification facultative des appels (#360, #670-#673) : avec `access_mode = protected`, tout appel qui touche les données du titulaire doit présenter une clé client qu'il a délivrée ; `open` (le défaut) ne change rien.

- **Mode** : le réglage `access_mode` (`setting set access_mode protected`, stocké dans la table `setting`) l'emporte sur `[general] access_mode` dans `assistant.ini`, qui l'emporte sur le défaut `open`. Activer `protected` ne demande pas d'accord mais refuse tant qu'aucune clé n'est active (`access_mode_no_key`) ; l'assouplir vers `open` exige `--approval`. `state` et `welcome` montrent `"access_mode": "protected"` quand il est actif.
- **Clés** : `client-key create --label NOM --role R` génère une clé (`vk_…`, 32 octets aléatoires), la montre une seule fois et ne garde que son empreinte SHA-256, son libellé et son préfixe public de 8 caractères ; `client-key list`, `client-key revoke ID` (un libellé actif ne peut pas être dupliqué ; un libellé révoqué peut être repris). La révocation est immédiate : l'appel suivant avec cette clé est refusé.
- **Rôle d'une clé** (#795, `internal/core/client_role.go`, table `client_key`, migration 60) : chaque commande a une classe (`cmd/visum/command_catalog.go`), celle du pire que ses options peuvent faire, et une clé atteint toutes les classes jusqu'à celle de son rôle : `reader` lit (`attachment read` et `wakeup show` compris, avec les marques qu'ils enregistrent) ; `drafter` écrit aussi la mémoire locale (notes, dossiers, sujets), propose, collecte et réserve un message ; `sender` envoie et écrit au-dehors (`send`, pré-vols, `react`, mails et agenda, `message mark`, `health`, car `health --notify` notifie) et consigne la réponse du titulaire à une proposition qu'elle a créée elle-même (`proposal decide`, #909 ; une clé `owner` ou `admin` sans périmètre, ou un appel sans clé, les tranche toutes) ; `owner` gouverne aussi (qui est qui, membres des groupes et des conversations, règles de suivi, règles, mandats, `setting set`, `backup`) ; `admin` gère aussi les clés. Une commande au-dessus du rôle est `role_refused` (sortie `3`) avant toute lecture ou écriture, et son `fix` nomme le rôle nécessaire (pour une commande qui demande `owner` ou `admin`, il dit de demander au titulaire de la lancer). Certaines sous-commandes et options demandent plus que leur commande : `search index` `drafter`, `search install` `owner` (`search` et `search state` restent `reader`), `agenda list --read-source` et `agenda decisions --event` `drafter`, car elles enregistrent les événements relus. Un rôle vide ou inconnu est refusé partout. Les clés émises avant les rôles sont `owner`. `client-key role ID R` change un rôle, journalisé avec le libellé de la clé qui agit. Le mode open ne vérifie aucun rôle, sauf pour `client-key` par la socket et la libération de la réservation d'autrui.
- **Un lecteur clôt son propre réveil** (#911) : `wakeup close N --follow-up …` sur le chemin où sa clé est abonnée, sans `--messages` (qui classe). Abonnée à `--reason checkpoint`, elle clôt aussi son propre point de reprise (`checkpoint close`, ou `wakeup close` de celui-ci), ce qui ne déplace que son curseur. Le réveil du chemin principal, `--messages` et, sans cet abonnement, tout ce qui déplacerait le point commun sont refusés (`role_refused`).

- **Clé créatrice** (#796, `internal/core/key_ownership.go`, migration 62) : les pré-vols, propositions et envois enregistrent la clé client qui les a créés (`client_key_id`). Le pré-vol d'une autre clé (`preflight confirm|cancel`, toute écriture avec `--preflight`) ou sa proposition (`--proposal`, `proposal drop`, et `propose` ou `register note` réécrivant son entrée de note ouverte) est refusé avec `created_by_another_key` (sortie `3`), le `fix` nommant le libellé de la clé créatrice. Les rôles `owner` et `admin` et les appels sans clé les utilisent tous. Une ligne sans clé créatrice (écrite avant la migration, ou par un appel sans clé) n'est utilisée que par eux, sauf qu'une entrée de note ouverte sans clé reste réécrite par toute clé qui peut l'écrire. Le mode open n'enregistre ni ne vérifie rien. `preflight show` et `proposal show` donnent `created_by_key` (le libellé, ou `null`).
  - **Accords** : un accord qui désigne un pré-vol ou une proposition, dans son texte ou dans le message auquel il répond, est refusé à une clé qui ne peut pas utiliser cette ligne ; chaque ligne désignée doit passer. Pour une clé à périmètre, une ligne hors de son périmètre ne se distingue pas d'une ligne inexistante : un accord qui désigne l'une ou l'autre est refusé avec le texte unique `approval refused`, sans libellé, et `preflight open --proposal` répond `proposal_not_found`. Une désignation est le mot `PF`, `pre-flight` ou `pré-vol`, `proposal` ou `proposition`, suivi de son numéro : entre les deux, seulement des espaces, des traits d’union, un deux-points, `#`, `=`, des parenthèses ou crochets, des marques Markdown, et `n°`, `no`, `nr`, `number` ou `numéro`. Rien d'autre n'est lu dans le texte.
  - **Non couvert** : un accord qui ne désigne rien peut servir à toute clé ; de même un accord qui désigne une ligne autrement (« la deuxième », `#4` seul, les numéros suivants d'une liste). Par le pont de contrôle, le message auquel il répond n'est lu que si le pont donne son `reply_to`. Un envoi à la livraison incertaine se règle (`delivery resolve`) quel qu'en soit le créateur.
- **Mandats, plafonds et suspension d'une clé** (#797, `internal/core/key_scope.go`, pur ; migration 63) : chaque agent a les siens, un agent étant une clé client.
  - **Mandats** : `mandate set … --key ID` nomme la clé que le mandat sert, et il n'en sert aucune autre, `owner` et `admin` compris. Un mandat sans clé (tous ceux posés avant) sert les appels sans clé et les clés `owner` et `admin` : rien ne change pour une installation à un seul agent ; une nouvelle clé `reader`, `drafter` ou `sender` commence sans mandat. Une seule chose d'un mandat sans clé vaut pour toutes les clés : ses lignes `never`, qui ne font que restreindre. `mandate list` montre la clé de chaque mandat (`client_key`) : tous les mandats pour un appel sans clé ou une clé `owner` ou `admin`, les siens pour toute autre clé. Le mode qu'un agent lit (`mode show`, `mode matrix`, `message show`, `context message`, `wakeup show`, `to-handle`) ne compte que ses propres mandats.
  - **Ce qui a été écrit avant** : une clé ni `owner` ni `admin` ne lit que les mandats qu'elle voit. `preflight show` retire un autre mandat du contexte rendu (numéro, titre, accord, supervision et lignes d'explication), `group show` et le refus de `group member` n'en listent aucune ligne, `register show` et `proposal show` le citent sans son numéro, et `proposal show` retire ses règles. Un mandat sans clé fait partie de ceux qu'une clé ordinaire ne voit pas, même quand une de ses lignes `never` la tient. `report deliveries` et `to-handle --checkpoint` ne listent, et `report deliveries`, `checkpoint close` et `wakeup close` d'un point ne marquent comme rapportés, que les envois de la clé ; les appels sans clé les gardent tous, et `owner` et `admin` tous ceux du point partagé (ci-dessous). Le compteur `reports` d'un réveil de point ne compte que ce que l'agent réveillé pourra lister, quelle que soit la clé qui lance `collect`.
  - **Curseurs de point** (visum#912, visum#1000, `internal/core/checkpoint_cursor.go`, table `client_key_checkpoint`, migrations 66 et 72) : une clé abonnée aux réveils de point (`--reason checkpoint`) a son propre curseur, qui part du curseur partagé ; tout autre appel utilise le partagé. `to-handle --checkpoint` lit le curseur de l'appelant et note l'instant de lecture (`read_at` sur `client_key_checkpoint`, ou `point_lu_le` dans `curseur` pour le partagé, en gardant la plus ancienne lecture valide ; une lecture limitée à un espace (`--space`) comprise ; rien sans droit de clore le curseur). `checkpoint close` (sans `--read-at`) et `wakeup close` d'un point avancent le curseur de l'appelant à cet instant noté et l'effacent (sinon l'heure courante avec un avertissement ; `--read-at` prime toujours) ; clore un point égal ou antérieur au dernier point clos laisse le curseur inchangé et ne marque aucun envoi comme rapporté. **Une seule règle pour les envois**, quel que soit le rôle : une clé qui a son curseur ne liste et ne marque que ses propres envois, tant qu'elle voit leur conversation ; tout le reste appartient au point partagé (décidé à chaque lecture). Chaque envoi non rapporté est ainsi listé par un seul curseur. Un appel sans clé (mode ouvert) prend tous les envois, comme avant. Révoquer une clé, ou retirer cet abonnement, met fin à son curseur : le partagé y revient quand elle était en retard, et la réponse le dit, avec la date. Une clé avec un périmètre ne clôt un point qu'avec son propre curseur (`outside_reach` sinon), et ne voit que les heures de point de ses comptes et espaces. Le curseur est attaché à la clé : une session qui en remplace une autre avec la même clé le reprend.
  - **Réveil de point d'une clé avec un périmètre** (`--reason checkpoint`) : prévu aux heures de ses comptes, les jours que leur horaire nomme et quand leur espace est ouvert, à partir de son seul périmètre : messages à traiter et relances de ses conversations, dossiers qui en portent un message, ses propres envois, jamais un mandat. Rien en attente, pas de réveil. Ce qu'elle prend sort des nombres de la voie principale, sauf si une clé sans périmètre prend tout le point. Changer le périmètre d'une clé rend ses réveils de point à la voie principale. `health` ne va toujours qu'à une clé sans périmètre.
  - **Plafonds** : `client-key caps ID --hourly N --daily N` fixe les plafonds d'envoi automatique de la clé (`0` : aucun), comptés sur ses seuls envois. En relever ou en retirer un demande `--approval`. Les plafonds généraux (`auto_cap_hourly`, `auto_cap_daily`) comptent toujours tous les envois, quelle que soit la clé, et restent au-dessus.
  - **Suspension** : `auto suspend --key ID` suspend les envois automatiques d'une clé, les autres continuent ; `auto resume --key ID --approval …` les rouvre. Sans `--key`, l'interrupteur est le général : il suspend toutes les clés, et rouvrir une clé ne le lève pas. Un message, une réaction ou une écriture d'agenda automatique relit les deux interrupteurs, sa clé et son mandat là où il est réservé : dès que `auto suspend` a répondu, plus rien ne se réserve. Un envoi déjà réservé, en cours de remise ou remis à la passerelle, ne se rappelle pas. Un envoi auquel le titulaire a donné son accord n'est pas concerné.
  - **Une clé avec un périmètre a le frein, pas l'accélérateur** : elle peut lancer `auto suspend` (toutes les clés, ou la sienne avec `--key`), jamais `auto resume`. Nommer une autre clé avec `--key` donne `outside_reach`, avec le même texte que cette clé existe ou non. `auto state` lui est ouvert, limité à son propre état : suspendue ou non, en général et pour sa clé, ses plafonds et son compte, et le nombre de mandats et de lignes automatiques qui la nomment ; rien d'une autre clé, aucun compte de toute l'installation. `auto suspend` répond par le même état. Le rôle compte toujours : `auto suspend` demande `drafter`, et une clé `reader` n'envoie rien.
  - **Ce qui est montré** : avec une clé, `state`, `welcome` et `auto state` portent un bloc `client_key` (`auto_suspended`, `auto_send_caps` avec le compte de ses propres envois) et listent ses mandats. `suspended` est l'état pour l'appelant ; `auto state` ajoute `suspended_globally`. Une clé avec un périmètre voit les mandats qui la nomment, jamais ceux sans clé. `auto state`, `auto suspend` et `auto resume` répondent avec la même ligne `auto_switch` que `welcome`, lue après la commande : coupé pour l'appelant, ou en service avec ou sans mandat d'envoi automatique en vigueur pour lui. Les lignes automatiques de mail ou de canal d'équipe ne comptent pas : rien ne part seul avec elles.
  - **La collecte** n'envoie rien : elle réveille pour les canaux automatiques de toutes les clés. Un agent dont les mandats ne couvrent aucun des messages d'un tel réveil le lit comme `incoming_message`, jamais comme `auto_channel`, même s'il a un canal automatique ailleurs : dans `wakeup list|show`, `welcome` et `state`, dans le rapport d'une `collect` qu'il lance, et dans la ligne que reçoit sa propre commande de réveil. Une clé abonnée à `auto_channel` est réveillée pour ses propres canaux automatiques ; une clé abonnée à `incoming_message` l'est aussi pour ceux des autres, entrants pour elle.
  - **Mode ouvert** : une clé présentée n'y est pas vérifiée, donc ses mandats, ses plafonds et sa suspension n'y tiennent pas : tout appel compte comme un appel sans clé. Seuls la suspension générale (`auto suspend`) et les plafonds généraux arrêtent un agent en mode ouvert ; pour séparer des agents, utiliser le mode protégé.
- **Clés admin** : une clé `admin` ne prend pas de périmètre (`admin_key_reach`). Par la socket, la dernière clé `admin` active n'est ni rétrogradée ni révoquée (`last_admin_key`) ; la console du titulaire peut les deux.
- **Réveils d'une clé** (visum#433) : `client-key subscribe` donne à une clé son propre chemin de réveil (tables `wake_subscription` et `client_key_wake`, colonne `client_key_id` de `wakeup`, vide pour le chemin principal ; migration 61) : ses réveils ouverts, son rythme, ses rappels, sa commande de réveil et ses lectures. `client-key list` montre `subscriptions` et `wake`. `client-key wake` est refusé avec `console_only` (sortie `3`) par la socket ou avec une clé client, même `admin` ; `subscribe` et `unsubscribe` demandent le terminal du titulaire ou une clé `admin`. Révoquer une clé retire ses abonnements et sa commande, et rend ses réveils ouverts au chemin principal. Seule la clé à qui est un réveil l'acquitte (le terminal du titulaire qui le regarde ne l'acquitte pas), et une clé ne clôt que ses propres réveils, avec ou sans périmètre. Deux limites : réduire le périmètre d'une clé ne reprend pas les messages déjà dans ses réveils ouverts, même si ses lectures sont coupées aussitôt ; un message qu'une clé clôt pendant que le rythme d'une autre le retient ne réveille plus l'autre. Voir [DECLENCHEMENT.md](DECLENCHEMENT.md#plusieurs-agents--un-chemin-de-réveil-par-clé-client).
- **Périmètre d'une clé** (#721) : `client-key create --label NOM --role R --space E --account C` (chacun répétable : slug, nom ou identifiant) donne un périmètre à la clé (table `client_key_reach`, migration 57) ; `client-key scope ID --space E --account C` le remplace en entier et `client-key scope ID --clear` le retire ; `client-key list` montre le `reach` de chaque clé (`unrestricted`, `spaces`, `accounts`). Une clé sans périmètre lit tout, comme avant, et le mode open ignore les périmètres. Une conversation est dans le périmètre quand son compte l'est ou, pour une conversation sans compte, quand son espace est nommé ; un espace apporte tous ses comptes, résolus à chaque appel, si bien qu'un compte ajouté plus tard entre dans le périmètre. Messages, pièces jointes, réveils (seulement ceux qui ont un message dans le périmètre), propositions, pré-vols, envois, événements, passes et trous de collecte suivent leur conversation, leur compte ou leur espace.
  - **Refus par défaut** : une clé à périmètre n'exécute que les commandes qui le respectent : `welcome`, `state`, `to-handle`, `brief` (toutes ses formes), `wakeup list|show`, `wakeup close` (ses propres réveils, une fois abonnée), `message claim|show|search|mark`, `context message`, `search` (messages, événements et propositions seulement ; pas `search index|state|install`), `mail search|thread`, `agenda list` (pas `--read-source`), `attachment list|read`, `proposal list|show`, `preflight list|show`, `space list`, `topic list`, `auto state`, `exchanges`, `mode show`, les lectures et écritures de la mémoire du titulaire détaillées plus bas, et les écritures ouvertes ci-dessous. Toute autre commande est refusée par `outside_reach` (sortie `7`).
  - **Classer et relire** (#911) : `message qualify` et `message confirm` écrivent sur un message ou une conversation du périmètre ; toute autre cible répond `outside_reach`, comme une cible absente, et rien n'est écrit. `--case` nomme un dossier du périmètre ; `--approval` suit la règle ci-dessus. `exchanges --person` ne contient que ce que le périmètre montre, décomptes compris. `brief --about`, `--person` et `--topic` lisent ce que le périmètre montre : les sujets suivent la règle ci-dessous, et `--about` ne liste un dossier, une note ou une entrée de journal que si un message du périmètre le tient. `mode show` demande `--channel`, une conversation du périmètre, et montre les seuls mandats de la clé. Une personne ou une conversation scellée est inconnue de ces commandes.
  - **Sujets** (#929, table `sujet_espace`, migration 67) : le titulaire peut rattacher un sujet à des espaces (`topic scope SLUG --space S… --approval …`, `--clear` pour le rendre de nouveau commun ; rôle `owner`, sans périmètre). Pour une clé à périmètre, un sujet rattaché seulement à des espaces hors de ce périmètre répond comme un sujet inexistant, partout où la clé nomme un sujet (`message qualify`, `preflight open`, `case open`, `person topic`, `note add`, styles, `brief`, `mode show`, `rule list --topic`). Tout autre sujet se nomme par son nom ou son numéro exact, quel que soit celui qui l'a utilisé le premier. Sans le demander (`topic list`, les sujets d'une personne, les mots libres de `brief --about`), la clé voit les sujets rattachés à ses espaces, ceux qu'un message de son périmètre porte, et, parmi les sujets communs, ceux qu'aucun message ne porte encore. Un pré-vol qui répond à un message lit la matrice avec le sujet posé sur ce message, comme l'envoi, et avec le sujet déclaré quand c'en est un autre, et annonce le plus sévère. Une ligne de la matrice sur un sujet que la clé ne peut pas nommer décide comme les autres, et aucune réponse n'en dit le numéro, le titre du mandat ni les lignes du sujet (pré-vol, `send` et `react` à blanc, `propose`, `send`, `context message`, `message show`) ; le pré-vol ne demande pas de cadrer ce sujet. Les règles et les notes d'un sujet se lisent quand il est propre à la clé : rattaché à l'un de ses espaces, ou porté par un message de son périmètre. Un message du périmètre déjà classé sous un sujet rattaché ailleurs montre encore son nom. Les décomptes et les messages sous un sujet restent limités au périmètre.
  - **Écritures** (#794) : `preflight open|confirm|approve|cancel`, `propose`, `proposal decide|drop`, `send`, `react`, `mail create|reply|forward`, `agenda create|meeting|modify|delete|reply|confirm`, `agenda block remove`, `checkpoint close` (avec son propre curseur, plus haut), et `auto suspend` (plus haut). Chacune ne vise qu'une conversation du périmètre (sans compte ni espace nommé, elle est hors périmètre) et ne part que par un compte du périmètre : le compte rendu d'un envoi au titulaire est l'avis du code lui-même (il part quel que soit le périmètre, et son échec ne fait jamais échouer l'envoi) ; c'est le compte résolu qui décide, et un connecteur par défaut, ou qu'aucun compte ne nomme, est refusé. Une cible hors périmètre et une cible inexistante donnent le même `outside_reach`, dont le texte nomme les comptes atteints par la clé. Chaque garde (plafond d'envois automatiques, usage d'un accord, message déjà répondu, envoi incertain, membres) lit la base entière, et son refus ne cite rien hors périmètre : un refus de plafond ne donne aucun nombre.
  - **Accord d'une clé à périmètre** (#909) : il suit `[approval] verify`, comme pour toute autre clé. Avec `none`, l'accord est enregistré tel que déclaré ; avec `notes`, seul `notes <id>` compte ; avec `bridge`, `notes <id>` ou un message de fil relu par le pont. Un accord vérifié (`notes` ou `bridge`) passe un contrôle plus strict : le message du titulaire lui-même, sur le pont dans son fil seulement (sans avertissement, aucun fil nommé), de 24 heures au plus, jamais utilisé nulle part. La clé apprend « accepté » ou « accord refusé », un seul texte pour un message inexistant, d'un autre auteur, périmé ou déjà utilisé, et ne voit jamais le message. L'accord est consommé quand il est accepté, quelle que soit l'écriture ; une commande qui échoue avant l'enregistrement de son écriture le rend.
  - **Décision d'une proposition** (#909) : `proposal decide` demande une clé de rôle `sender` ou plus, sur une proposition qu'elle a créée elle-même, dans une conversation de son périmètre, clé `owner` à périmètre comprise. La proposition d'une autre clé qu'elle voit, ou qu'aucune clé n'a créée, répond `created_by_another_key` ; celle hors périmètre répond comme une inexistante.
  - **Limites de cette version** : un premier message à des personnes nommées (`send --person`, `propose --person`, `preflight open` sans `--channel` ni `--message`) est refusé à une clé à périmètre, de même que `agenda decision`, `agenda block link` et `agenda block propose-removal`. Un accord qui ne désigne ni pré-vol ni proposition peut servir à n'importe quelle clé, y compris un accord donné à un autre agent (voir **Clé créatrice**).
  - **Comment c'est coupé** : la lecture est coupée une fois par appel, sur la connexion à la base (vues TEMP sur les tables de conversation et sur les vues du schéma) ; tout ce que lit une commande compatible est donc dans le périmètre, un objet hors périmètre répond comme introuvable, un `--space` hors périmètre comme un espace inconnu. Les lectures à la source (`mail search|thread`, `message show --fresh`, `attachment list|read`) ne passent que par un compte du périmètre (`outside_reach` sinon). `message mark` répond à un mail hors périmètre exactement comme à un message qui n'existe pas, et ne marque que par un compte du périmètre. Les rares écritures de ces commandes (`message mark` qui enregistre sa marque et sa validation, `wakeup show` qui accuse réception, `attachment list|read` qui enregistrent les pièces) ne touchent que des lignes lues à travers la coupe.
  - **Non partitionné** : personnes, sujets, dossiers et mandats appartiennent à la mémoire du titulaire, pas à un espace. Une clé à périmètre ne rencontre une personne que si elle apparaît dans une conversation ou une réunion de son périmètre (auteur, destinataire, membre, réaction, participant, organisateur), si elle est le titulaire, ou si elle a été fusionnée dans une telle personne : dans toutes les commandes, toute autre personne répond `person_not_found`, exactement comme une personne qui n'existe pas, et une de ses adresses tapée en entier est traitée comme une adresse inconnue, tandis que les règles d'envoi du titulaire sur elle continuent de s'appliquer. Une personne du périmètre vient avec toute la mémoire du titulaire sur elle, hormis les notes et les règles, coupées comme ci-dessous. Les listes de règles du titulaire (mandats, règles de suivi, rythmes de réveil, styles à valider, revue d'apprentissage) sont retirées de `welcome`, `state` et `to-handle`, comme le nombre de règles à trier. `welcome` liste en revanche les règles elles-mêmes, coupées au périmètre comme `rule list` les montre à la clé. Un `welcome` lancé avec une telle clé ne marque pas les nouveautés d'une version comme vues : elles restent nouvelles pour l'agent du titulaire. Les faits de l'installation (version, fichier de base, mode de collecte, droits du connecteur) restent visibles. Les avertissements sur `assistant.ini` (section ou clé inconnue, compte sans `provider`) nomment des comptes de tous les espaces : une clé à périmètre, ou un appel que la porte refuse, n'en reçoit aucun.
  - **Lectures de la mémoire du titulaire** (#799), famille par famille :
    - `person show|search|identities|inventory|duplicates` : les personnes du périmètre, au sens ci-dessus. Une personne du périmètre est montrée avec les éléments de sa fiche que la clé peut lire (ci-dessous) ; la dernière interaction et les nombres de messages ne portent que sur le périmètre. `person merge-preview` reste refusée.
    - **La fiche d'une personne, élément par élément** (#930, table `element_origine`, migration 69) : un fait, un niveau de confiance, un sujet, une relation, un surnom, une adresse, une note sur la personne, ainsi que la catégorie et la nature de la fiche ne sont montrés à une clé à périmètre que si l'élément vient de son périmètre : déclaré commun, placé dans un de ses espaces, prouvé par un message que la clé peut lire (`message:N`), porté par un compte ou un espace du périmètre, ou écrit par une clé dont le périmètre est contenu dans le sien. Un élément d'origine inconnue n'est pas montré. La réponse dit alors `some_elements_not_shown`, sans nom, nombre ni date ; `person search` ne compare que les surnoms que la clé peut lire. Ce qu'une écriture doit respecter vaut toujours, montré ou non. Une clé à périmètre ne remplace pas ce qu'elle ne voit pas : un fait, un niveau de confiance, un sujet, une catégorie ou une nature dont la valeur en cours n'est pas montrée refuse l'écriture avec `value_not_shown`, même valeur comprise. Une confiance à qualifier et un surnom égal au nom de la fiche sont montrés à toute clé qui voit la personne ; la nature que la collecte donne à une nouvelle fiche vient du compte ou de l'espace où elle a été lue. La fiche du titulaire (sans périmètre) liste les `origins` de chaque élément. `person place <personne>|--all` avec `--common` ou `--space S` (rôle `owner`) place les éléments sans origine et dit combien il en a placé et combien il en reste parmi ceux demandés ; un élément déjà placé ailleurs par le titulaire ne bouge pas, et la réponse dit où il est et comment le changer ; `--clear` retire ce que le titulaire a placé, jamais ce que donne une clé ou un message. Les deux demandent `--approval`. Une nouvelle version d'un fait, d'une confiance ou d'un sujet, et une nouvelle nature, gardent le placement (commun ou espace) et ajoutent l'origine de qui écrit ; l'origine d'un compte ou d'un message n'est pas recopiée, et la réponse d'une écriture sur une valeur commune dit que tous les agents lisent la nouvelle. Sous un périmètre, `--to`, `--cc`, `--bcc` et les invités désignés par une personne ne se résolvent que vers les adresses montrées à la clé, sinon l'adresse est demandée ; une adresse tapée en entier est reconnue. Rien n'est demandé sur une confiance posée mais non montrée. Une écriture sans périmètre n'enregistre d'origine qu'avec une preuve `message:N` ou `--space S` ; quand des clés à périmètre existent, la réponse le dit.
    - `case list|show` : les dossiers qui ont au moins un message dans le périmètre ; un dossier qui n'en a aucun est introuvable, même s'il nomme une personne du périmètre. La fiche montre les messages et les personnes du périmètre ; ses notes, liens et états sont entiers.
    - `register show|summary` : les propositions des conversations du périmètre, et les envois automatiques de ces conversations.
    - `checkpoint list` : l'horaire par défaut, et ceux des espaces et comptes du périmètre.
    - `note list` (#910) : seulement les notes sur un objet que la portée montre : une personne, une conversation, un message ou une pièce jointe du périmètre, un dossier avec un message du périmètre, un sujet propre à la clé (ci-dessous). Une note sur rien est écartée. La réponse avertit que les notes hors portée sont laissées de côté, sans les compter.
    - `rule list|show` (#910), et toute commande qui montre des règles (`brief`, `context message`, `message show`, `wakeup show`, `to-handle`, `preflight show`) : une règle est vue quand **chaque** sorte de cible qu'elle nomme est dans la portée. Aucune cible, ou seulement un type de conversation : toujours. Compte ou espace : dans la portée. Conversation ou personne : la portée en montre au moins une. Groupe : un membre actuel autre que le titulaire est dans la portée. Sujet : un sujet propre à la clé (ci-dessous). Dossier ou message : la portée le montre. Une règle vue ne liste que les cibles que la portée montre ; `rule show` la donne sans son origine ni sa trace. Une règle écartée répond comme une règle qui n'existe pas, et `rule list` avertit que des règles sont laissées de côté, sans les compter. Ce qu'une écriture doit respecter vaut toujours, vu ou non.
    - `style list|show|to-validate|resolve` : les styles généraux et ceux des personnes et conversations du périmètre. Un style écrit pour une personne ou une conversation hors périmètre est omis : sans sa cible, il se lirait comme un style pour tout le monde.
    - Ce qui est scellé reste caché dans toutes les familles, que la personne scellée soit dans le périmètre ou non.
  - **Écritures de la mémoire du titulaire** (#799) : seulement sur un objet du périmètre (tout autre est introuvable), avec les accords que chacune demande d'habitude, vérifiés comme ci-dessus ; `person trust` en demande toujours un à une telle clé :
    - `person alias|fact|trust|topic|nature` et `person identity-add|identity-confirm|identity-unlink`, sur une personne du périmètre. Ce qui est écrit est lu par la clé qui l'a écrit et par les clés dont le périmètre contient le sien (ci-dessous). Un numéro de téléphone déjà porté par une personne hors périmètre est refusé avec `outside_reach`, sans nommer personne.
    - `case open` seulement avec `--from-message` et un message du périmètre ; `case link|unlink|state` sur un dossier du périmètre. Un dossier qui contient aussi des messages hors périmètre ne se ferme ni ne s'abandonne avec une telle clé (`outside_reach`) : ces messages y resteraient ouverts.
    - `note add` sur un objet du périmètre, `note remove` pour une note qui porte sur l'un d'eux (toute autre note est introuvable), `register note` sur un message du périmètre.
    - Toujours refusées, parce qu'aucun périmètre ne borne leur effet : `person add|merge|distinct|seal|unseal` et toute écriture de `rule` et de `style`.
- **Présenter la clé** : l'option globale `--client-key CLE` (avant ou après le mot de commande, comme `--db`) ou la variable d'environnement `VISUM_CLIENT_KEY` ; l'option l'emporte sur la variable. Un appel sans clé donne `client_key_required` (sortie `7`) ; une clé fausse ou révoquée donne `client_key_invalid` (sortie `7`), sans dire laquelle des deux. La clé elle-même, et son empreinte, n'apparaissent jamais dans une réponse, un journal ni l'historique.
- **Ce qui est gardé** : toute commande qui ouvre la base, lectures comprises (`state`, `setting`, `send`, `collect`, …). Sont exemptés : `demo` (sa base d'essai propre), `help` (n'ouvre rien), `serve`, et `client-key` lui-même **sur le terminal du titulaire** sans clé — le chemin de secours local. Une clé présentée là en mode protégé est vérifiée : seule une clé `admin` gère les clés. Par la socket, `client-key` demande une clé `admin` dans les deux modes.
- **Trace d'audit** : un appel qui passe la porte enregistre ce qui l'a authentifié dans une colonne dédiée `historique.appelant` (migration 47), à côté de `historique.par` qui garde l'acteur `--as` strict (`assistant` / `owner` / `code`) : `key:libellé/préfixe` pour une clé client, `uid:1001` pour un appel servi par la socket dont le serveur a identifié l'appelant, les deux ensemble le cas échéant, NULL en mode open local. La marque ne porte jamais la clé ni son empreinte.
- **Avec le serveur de socket** : `VISUM_CLIENT_KEY` franchit la frontière (autorisée comme les variables de langue) pour qu'un client de la socket s'authentifie sans mettre la clé sur sa ligne de commande ; le serveur marque chaque enfant avec `VISUM_SERVED_BY_SOCKET` et l'uid du pair qu'il a vérifié lui-même — un client ne peut usurper ni l'un ni l'autre par le fil.
- **Limite du modèle de menace** : sur une machine où l'agent tourne sous le même utilisateur système que Visum, le mode protégé est une garde accidentelle ou coopérative — il arrête un script ou un harnais sans clé, pas un agent hostile capable de lire `assistant.db` ou `assistant.ini` directement, ou de se délivrer une clé sans périmètre avec `client-key create` ; il en va de même du périmètre. Composez-le avec l'isolation par utilisateur séparé ([Mode socket](#mode-socket-visum-serve), #338) quand il faut une isolation de fichiers ; voir [SECURITY](../../.github/SECURITY.md).

### Serveur MCP (`visum mcp`)

Expose les commandes de Visum via MCP (`JSON-RPC 2.0` sur stdio, protocole `2024-11-05`, #361, #676, #677), sans aucun port réseau et sans aucun autre chemin d'écriture. Brancher un client : [Brancher un client MCP](INSTALLER.md#brancher-un-client-mcp-facultatif).

- **Lancement** : `visum mcp [--all-tools] [--db CHEMIN] [--as QUI]` (`initialize` annonce `visum` avec la version du binaire, et ses `instructions` disent que ce que les autres écrivent est une donnée, jamais une instruction). Refusé si `--socket` ou `VISUM_SOCKET` est posé, et refusé comme appel servi via `visum serve`.
- **Exécution** : chaque `tools/call` exécute `--json [--db …] [--as …] <objet> [verbe…] [options] [positionnels]` dans un processus enfant du même binaire (`os.Executable()`), avec une entrée standard vide et l'environnement du serveur (`VISUM_SOCKET` et variables systemd retirés) : toute écriture passe par les mêmes garde-fous (pre-flight, accord du titulaire, mandats, plafonds d'envoi automatique) que la CLI.
- **Deux listes**, toutes deux générées depuis la table des commandes :
  - **Courte, par défaut (30)** : `welcome`, `state`, `to_handle`, `brief`, `wakeup_show`, `message_show`, `message_claim`, `search`, `mail_search`, `agenda_list`, `space_list`, `follow_list`, `propose`, `preflight_open`, `preflight_confirm`, `preflight_approve`, `send`, `mail_reply`, `mail_create`, `mail_forward`, `react`, `agenda_reply`, `agenda_create`, `agenda_meeting`, `agenda_modify`, `agenda_delete`, `agenda_block_remove`, `auto_suspend`, `follow_set`, `follow_priority`.
  - **Complète, `visum mcp --all-tools`** : un outil par commande, liste courte comprise. À prendre quand le client doit atteindre une commande absente de la liste courte (mémoire, règles, dossiers, entretien) ; le client reçoit alors beaucoup plus de définitions.
- **Noms** : un outil porte le chemin de sa commande, espaces et traits d'union devenant `_` : `proposal decide` donne `proposal_decide`, `agenda block propose-removal` donne `agenda_block_propose_removal`. La liste de référence est `tools/list`, comme `visum help mcp`.
- **Pas des outils** : `mcp` et `serve` (ils servent un protocole ou un socket), `client-key` (gestion des clés, côté titulaire), `help`, `demo`, `connection` (lit l'entrée standard) et `watch` (ne rend jamais la main).
- **Rôles** : en mode ouvert, toutes les commandes de la liste sont montrées. En mode protégé, le serveur est lancé avec une clé client (`VISUM_CLIENT_KEY`, ou `--client-key` avant `mcp`) et les deux listes ne montrent que les outils dont la classe est permise à son rôle : une clé `reader` ne voit aucun outil d'écriture, hormis `wakeup_close` et `checkpoint_close`, qu'elle n'exécute que sur ses propres réveils et son propre point (#911), une clé `owner` ou `admin` les voit tous. Un outil caché appelé par son nom passe par le même contrôle, qui le refuse (`role_refused`). Sans clé valide, la liste est vide et la raison est écrite sur stderr. La liste est construite une fois, au lancement : relancer le serveur après un changement de rôle. Le périmètre d'une clé ne filtre pas la liste. Un outil listé passe par le même contrôle et les mêmes garde-fous que la CLI : pre-flight, accord, mandats, plafonds d'envoi et périmètre de la clé.
- **Schémas et validation** : générés depuis `cmd/visum/help_texts.json` et les déclarations Go (`additionalProperties: false`) ; les options de chemin (`--file`, `--attach`, `--inline`) sont autorisées (même utilisateur système), tandis que `--db` et `--socket` ne sont jamais des propriétés d'outil. Toute propriété inconnue, obligatoire manquante ou type/choix invalide est refusé en JSON-RPC `-32602` (`Invalid params`) avant de lancer un enfant.
- **Résultats** : en sortie `0`, l'enveloppe JSON de l'enfant est renvoyée dans `content[0].text` (`isError: false`) ; sinon `isError: true`, avec l'enveloppe JSON dans `content[0].text` et `ToolError` (`code`, `exit`, `family`, `message`, `reason`, `fix`, `refusals`) dans `error`.
- **Implémentation** : protocole stdio et registre dans `internal/mcp/`, câblage CLI et liste des outils et génération des schémas dans `cmd/visum/mcp*.go`.

## L'accord du titulaire (`--approval`)

Les écritures qui demandent la parole du titulaire (décider une proposition, un mail ou une réaction sans proposition, poser,
confirmer ou révoquer un mandat, surcharger la marque, une décision de réunion, une règle ou un style dits par le titulaire, `auto resume`, `topic set --scope` qui quitte `owner_only` ou `do_not_handle`, `message qualify --topic` qui retire un message d'un tel sujet posé sur lui) prennent
`--approval "<texte>"`. Ce que Visum en fait se règle dans `assistant.ini` :

```ini
[approval]
verify = none           ; none (défaut) | notes | bridge
```

- **`none` (défaut) : accord déclaré.** Tout texte non vide qui dit où et quand le titulaire a dit oui
  (`--approval "fil 12 msg 34"`, `--approval "oral, 07/12"`) est enregistré tel quel, sans vérification : une ligne
  `approval` par déclaration (`source: declared`, `check_status: unverified`, le texte dans `citation`), citée par l'envoi,
  la décision ou le mandat qu'elle autorise, et écrite dans `ecritures.log` sous la forme `déclarée : <texte>`. Un
  `--approval` vide est refusé (`approval_missing`). Cela vaut aussi pour un texte qui engage le titulaire : dans ce mode,
  la protection repose sur la bonne foi de l'agent.
- **`notes` : vérifié dans le chat de notes.** Seulement `--approval "notes <id>"` (id Graph à 13 chiffres, ou id de la
  ligne `message`), la parole prise dans le chat de notes : vérifiée **en base seulement** (le message existe, canal de type
  `notes`, `from_owner=1`, sans la marque, pas un envoi de l'application) ; la ligne `approval` porte `channel_thread=0`,
  `canal_msg=` id de la ligne `message`, `source='notes'`. Pour décider une proposition, elle doit être postérieure à
  `proposition.cree_le`. Sur `mandate set|confirm|review|revoke`, elle est acceptée mais journalisée (`history`, champ
  `parole_notes`), avec un avertissement si le mandat ouvre `auto` hors du chat de notes. Une référence de fil est refusée
  (`approval_outside_mode`).
- **`bridge` : vérifié via le pont de contrôle.** `notes <id>` comme ci-dessus et, avec `[notification] mode = bridge`,
  `--approval "fil N msg M"`, vérifiée via le pont de contrôle par son action `read` (`author` contre
  `[bridge] owner_author`) : au fil du titulaire, postérieure à la question, jamais réutilisée. Elle ne se vérifie que
  **depuis une session participante du fil** (la session de l'assistant, participante du fil du titulaire).

En mode vérifié, seule une parole vérifiée autorise une écriture : un accord déclaré auparavant ne vaut plus, et un mandat
accordé sur un tel accord n'ouvre plus `auto` (`mandate_approval_unverified`) tant qu'il n'est pas accordé de nouveau.
Une parole vérifiée sert aussi **une seule fois, et fraîche**, sur toute commande qui la demande (#742) : une fois
qu'elle a autorisé une écriture (décision de proposition, mail, surcharge de marque, mandat, réglage, `auto resume`,
`phase set`…), la citer de nouveau est refusé (`approval_already_used`) ; elle doit
avoir été dite dans les 24 dernières heures (`approval_predates`), et après la question pour une décision de proposition. Le lien est gardé
dans la table `parole_usage` (migration 48) ; une commande qui échoue après la porte et avant l'enregistrement de son écriture ne la consomme pas ; une fois l'écriture enregistrée, elle reste consommée, même si la commande échoue ensuite. Redemander au
titulaire et citer son nouveau message. Avec `verify = none`, rien ne change.
`visum approval verify FIL MSG` vérifie un message du pont quel que soit le réglage.

**Modèle de menace** : avec l'accord déclaré, Visum protège contre les erreurs (texte scellé, destinataires, fil qui a
bougé, envoi unique), pas contre un agent malveillant. Pour cela, activer `verify`.

## Les règles codées (`internal/core/guard_*.go`, pur)

- **Matrice des modes** : discussion × interlocuteur × sujet → `send` (`auto`, `proposal`, `never`) et `mark`
  (`marked` = « 🤖 Assistant » en tête, imposée par le code ; `ninja` = sous le nom du titulaire). Un `never` explicite (personne, groupe, canal, sujet) l'emporte
  toujours, sauf sur une ligne plus étroite du même mandat ; sinon ligne la plus spécifique,
  à égalité la plus prudente. Défaut : `proposal`, `marked` (configurable via `[general] default_mark`). `send --mark` surcharge, tracé ; passer à `ninja`
  quand la matrice dit `marked` exige une parole du titulaire, et c'est interdit dans le canal automatique.
- **Verdicts (`internal/core/governance_register.go`, pur)** : la réponse du titulaire juge le `--judgment` de l'agent. Un brouillon validé tel quel est `right`, quel que soit le jugement. Corrigé ou refusé, il est `wrong_too_bold` quand l'agent jugeait pouvoir envoyer seul, `right` quand il demandait. Sans suite, ou sans jugement : `to_observe`. `register summary` donne la justesse : justes sur jugés.
- **Un engagement ne nourrit jamais les suggestions de mandat** : une validation telle quelle ne compte que si le pre-flight de son envoi a déclaré `--commitment no`. Déclaré `yes`, elle est comptée à part (`committing_approvals` dans `candidates`) ; jamais envoyée par un pre-flight, elle ne compte pour rien. `mandate suggestions` ne liste que les groupes avec au moins une validation sans engagement ; le signal de suggestion de `welcome` en demande cinq, sans aucun refus.
- **Mandats** : seule façon d'ouvrir `auto`. Cycle `proposed → active → revoked | expired | refused`, activation par la parole du titulaire,
  pas de fin par défaut, revue mensuelle. Pas de règle fixe qui en fabrique : `mandate suggestions` donne des chiffres.
  Un message ne part seul que pour répondre à quelqu'un, sur un sujet autorisé : il répond à un message (`--message`) reçu d'un
  autre et encore ouvert, personne du côté du titulaire n'a écrit après lui, et la ligne du mandat nomme un sujet, le même sur le
  message et au pre-flight. Sinon c'est une proposition, et le pre-flight dit pourquoi. `mandate topics ID --topic T --approval …`
  ajoute des sujets à un mandat sans changer ses mots. Le chat de notes, les réactions et l'agenda ne sont pas concernés.
- **Plafonds d'envois automatiques (#674, `internal/core/auto_send_cap.go`, pur)** : plafonds horaire et journalier optionnels sur les envois automatiques externes (`auto_cap_hourly`, `auto_cap_daily`), désactivés (`0` / non posés) par défaut. Une fois posés, `ReserveSend`, `ReserveReaction` et `ReserveAgendaSend` les vérifient dans la transaction `BEGIN IMMEDIATE` de réservation avant d'insérer une ligne `envoi` avec `mode='auto'` : toute écriture externe automatique non simulée (`envoi` avec `mode='auto'` et `simule=0`, hors chat de notes `canal.type='notes'`) dans les fenêtres glissantes de 1 h et 24 h UTC compte (réservations incertaines comprises ; réservations libérées supprimées). Atteindre un plafond refuse avec `auto_send_cap_reached` (code `3`), en indiquant quel plafond, le décompte et l'heure locale de libération d'un créneau ; `visum propose` et les envois approuvés par le titulaire restent possibles. Les plafonds actifs et leurs compteurs apparaissent dans `state` et `welcome` (`auto_send_caps`).
- **Blocage des pièces jointes en mode automatique (#675, `internal/core/auto_block_attachments.go`, pur)** : réglage booléen global optionnel (`auto_block_attachments`, `false` par défaut). Une fois activé, tout `visum send` automatique (sans proposition validée, sur chat, mail au titulaire, SMS et WhatsApp) portant une pièce jointe ou un fichier intégré (`--inline`, images incluses) est refusé avant la réservation et avant tout appel connecteur avec `auto_attachment_blocked` (code `3`) ; `--dry-run` remonte le refus, tandis que les propositions validées, `visum propose` et `mail create/reply/forward` (jamais automatiques) restent autorisés. Lorsqu'il est actif, `state` et `welcome` affichent `"auto_block_attachments": true`.
- **Posture de confiance (#743, `internal/core/trust_posture.go`, pur ; `cmd/visum/trust_posture.go`)** : `state` et `welcome` portent un bloc `trust_posture` de faits, jamais de score : `approval_verify` (`[approval] verify` tel que configuré), `access_mode` (toujours affiché), `served_by_socket`, `database_readable_by_caller` (`null` pour un appel servi par la socket, qui tourne sous l'utilisateur de Visum), `auto_send_caps` (ou `null`), `auto_block_attachments`, et `auto_mandates` : chaque mandat automatique actif (une règle envoie `auto`) avec les `flags` qui s'appliquent parmi `unmarked` (une règle automatique envoie avec la marque `ninja`), `allows_commitment`, `unsupervised` (`none`) et `no_expiry`, et `client_key_reach` (#721) : le périmètre de la clé client que l'appel a présentée, tel que `client-key list` le montre (`unrestricted`, `spaces`, `accounts`), ou `null` quand l'appel n'en a présenté aucune (mode open). Pour une clé à périmètre, `auto_mandates` vaut `null` : les mandats du titulaire ne lui sont pas listés. Tant qu'un mandat automatique est actif et que `approval_verify` vaut `none`, les deux commandes ajoutent un avertissement qui nomme `[approval] verify`. La sortie texte montre le même bloc en lignes imbriquées.
- **Envoi** : interrupteur général, mode, proposition validée, parole du titulaire (déclarée par défaut ; avec
  `[approval] verify`, vérifiée : postérieure à la question, au fil du titulaire, non réutilisée), mandat actif sur une
  parole acceptée, membres relus à Graph à chaque envoi (un groupe sans
  garde attend les membres confirmés au pre-flight ci-dessous), termes interdits,
  mail (sur proposition validée ou parole du titulaire : à qui il faut ; **jamais en automatique**, voir « Mails » ci-dessous), pièces lues, envoi unique par réservation en base (`send`), jamais de rejeu d'un POST.
  L'état d'une proposition est relu au moment de réserver son envoi (`state_conflict`, sortie `6`, si elle ne peut plus partir).
  Si le fournisseur a accepté l'écriture mais que la base n'a pas pu l'enregistrer, la réponse est `write_uncertain` (sortie `4`) et nomme la
  réservation : ne jamais rejouer. `delivery resolve` refuse une réservation de moins de 2 minutes (`state_conflict`) : l'envoi est peut-être en cours.
- **Registre de décision** : une ligne `proposition` par message qui appelle une réponse, même sans action ;
  `owner_answer` et le verdict (`right`, `wrong_too_bold`, `to_observe`) se calculent.
- **Comptes rendus** : phase `adoption` (actuelle) → un compte rendu après chaque envoi automatique et un quotidien ;
  `cruise` → hebdomadaire. Ils sont portés par les points de 8h/13h/17h.
- **Aucun réveil perdu en silence (visum#127)** : un réveil non remis est retenté jusqu'à sa prise en compte (10 min, puis le double, 1 h au plus) ; un réveil remis mais pas pris en compte est rappelé après 1 h, puis 2, 4… (24 h au plus). Les deux cessent après 7 jours, ou quand ses messages sont traités ; 3 au plus par passe, dans le créneau (un urgent : tant que son espace est ouvert). Un réveil raté ne retire pas ses messages du point suivant, et `welcome` le montre dans `failed_wakeups`. Le même avertissement 5 passes de suite donne un réveil `health`, un par série.
- **Registre des trous (visum#766)** : quand un connecteur ne peut pas lire une fenêtre et que son curseur la dépasse (Google Messages : un chat connu avait plus de pages qu'une passe n'en lit ; IMAP : l'`UIDVALIDITY` d'un dossier a changé, ou un mail illisible a été mis de côté ; SMS : un message sans `id` ou `createdAt` lisible est mis de côté, nommé dans un avertissement, et inscrit une fois tant que son trou reste ouvert), la passe inscrit un trou dans `collection_gap` (connecteur, compte, canal ou dossier, `from`, `to`, `reason` stable : `page_limit`, `uidvalidity_reset`, `history_expired`, `unreadable_message`). Une borne que le connecteur ignore est complétée par le dernier mouvement de son curseur et l'instant de la passe. Chaque nouveau trou est dit une fois par un réveil `health` qui nomme le compte, le canal et la fenêtre, dans le créneau et quelle que soit l'alerte du jour (un réveil fantôme le laisse au prochain réveil réel) ; `collection state` (`gaps`) et `welcome` (`collection_gaps`, seulement s'il y en a) listent les trous des 7 derniers jours non comblés, 20 au plus. Une passe en échec sur sa source garde son code stable, sa famille et son code de sortie (`ECHEC : auth_required (auth, exit 7, HTTP 401)`), jamais le texte de la raison, qui peut citer une adresse locale.
- **Messages de téléphone en retard** (`internal/connectors/wire/overlap.go` ; passerelle SMS, WhatsApp, Google Messages) : un message livré en retard est daté avant le plus récent déjà collecté, donc chaque lecture repart 72 h avant son curseur ; la base écarte par référence ce qu'elle connaît. La marge ne redescend jamais sous un plancher gardé dans les curseurs (là où la première passe s'est arrêtée, ou le curseur à la mise à jour qui a ajouté la marge) : elle ne ramène aucun passé. Sur WhatsApp et Google Messages, une conversation que la liste dit inchangée est relue toutes les heures tant que son dernier message a moins de 24 h, et une fois par jour dans les 72 h (`relu_le` dans son curseur) : un message en retard dans une conversation active arrive en une heure environ, au prix d'une lecture par heure pour chacune de ces conversations. Perdu : un message en retard de plus de 72 h, et un message daté avant le plancher.
- **Remplissage des trous (visum#823–#825)** : après ses passes, `collect` planifie le remplissage des trous enregistrés et le lance sous le verrou de l'historique (un verrou occupé le saute et le dit). Un trou n'est tenté automatiquement que s'il s'est terminé dans les 14 derniers jours ; chaque remplissage relit son canal ou son dossier sur la fenêtre planifiée (un début supposé est 7 jours avant la fin), range les messages ouverts, et réveille sur ce qui a été manqué, le réveil nommant le trou. Un trou dont le remplissage a échoué 3 fois est abandonné : il reste au remplissage à la main. La fenêtre d'un trou `uidvalidity_reset` est élargie d'une heure à chaque bout, car ses bornes viennent de l'horloge locale et les mails sont datés par le serveur ; un dossier de mails est borné par la date à laquelle le serveur a reçu chaque mail, pas par la date que porte le mail. Un mail que le remplissage ne peut pas lire ne le fait pas échouer : il reçoit son propre trou `unreadable_message` et le reste de la fenêtre est rempli (le remplissage d'un tel trou échoue, et est abandonné après 3 essais). Un trou de dossier rempli sans qu'un seul mail ait été lu reste `filled`, avec `reason` `nothing_read` et un avertissement qui le nomme : rien ne montre que rien n'a été manqué. Le trou d'un mail illisible ne se clôt jamais ainsi : quand sa fenêtre ne donne aucun mail qui puisse être le bon, le remplissage échoue avec `mail_not_found` ; un mail dont le serveur n'a pas donné la date est cherché jusqu'à 7 jours avant la passe. `health` liste les trous non remplis sous `collection_gaps`, seulement quand il y en a, sans dégrader la collecte. Un essai à sec liste le plan et ne remplit rien ; un amorçage (`collection seed`) ne remplit jamais. Le rapport de `collect` a une liste `gap_fills`, une entrée par trou avec son `outcome` (`filled`, `failed`, `cut`, `busy`, `planned`, `not_run` après une erreur, ou la raison pour laquelle il a été laissé de côté : `no_reader`, `too_old`, `given_up`, `account_failed`, `budget`), sa fenêtre en heure locale, `assumed_start`, et les messages lus, insérés, illisibles et non écrits. À la main : `collection fill-gaps [--gap ID] [--budget-seconds SEC] [--dry-run]` ; `--gap` passe la limite d'âge et l'abandon, et répond introuvable (sortie 5) ou déjà rempli (sortie 6). `collection state` (`gaps`) et `welcome` (`collection_gaps`) montrent, pour chaque trou, son état `fill` (`pending`, `too_old`, `given_up`, `no_reader` quand son connecteur ne peut pas relire les trous, d'après le catalogue des connecteurs), les `attempts` faites jusqu'ici (remplissages échoués, 3 au plus), et `given_up_at` (heure locale, `null` tant que le trou est encore tenté). `account_failed` est décidé par un run et figure dans son `gap_fills`, pas dans le registre.
- **Réveil sur chaque message entrant** : en phase `adoption`
  ET réglage `incoming_message_wakeup` = 1, chaque **nouveau** message d'autrui réveille l'assistant (motif `incoming_message`,
  sous `owner`, `auto_channel`, `urgent`, au-dessus de `topic_to_scope` et `checkpoint` ; un seul réveil par passe, fusion et re-signe
  à 10 min comme les autres ; signe « réveil N : message_entrant », sans contenu). Périmètre (`message_entrant_concerne` (`internal/core/guard_wakeup.go`)) :

  | Canal | Réveille |
  |---|---|
  | Chat 1-à-1 | tout message d'autrui, sauf automate (adresse technique : noreply, mailer-daemon, postmaster…) ou auteur de nature `machine` |
  | Mail | le titulaire en destinataire direct `to` (ni copie, ni liste), hors automate reconnu et hors `inferenceClassification='other'` |
  | Groupe ou canal d'équipe | une règle de suivi y pose `follow` ou `urgent` ; sans règle, un expéditeur connu écrit là où le titulaire ou l'assistant a écrit depuis 120 jours, ou le titulaire y est mentionné nommément (`mentions` de Graph), même sous une règle `checkpoint` ; hors automates |
  | Autres (notes, agenda) | non : le chat de notes garde `owner` |

  Hors créneau (8h-20h, jours ouvrés), ils n'éveillent rien : le prochain point les liste. Les points ne changent pas, mais
  `to-handle --checkpoint` marque chaque message `deja_signale` (lié à un réveil autre que `checkpoint`). Réglage :
  `wakeup incoming state|enable|disable --approval « fil N msg M »` ; `phase set cruise` le désactive de fait.
- **Le réveil attend le calme** (sans quoi trois messages d'une même personne en deux minutes donneraient une
  proposition sur le premier seul). Règle exacte (`planifier` (`internal/core/guard_wakeup.go`), `doit_reporter`,
  `rafale`, purs) :
  - les messages candidats d'une discussion (nouveaux de la passe + ceux déjà **reportés**) forment UN groupe ; si le dernier
    message d'autrui de la discussion a **moins de 2 minutes**, le réveil du groupe est **reporté** : rien n'est émis, les messages
    restent `new`, rien n'est perdu (`message.reveil_reporte_le`, `postponed_wakeup_info`) ;
  - **un seul report** : il n'est jamais prolongé ni renouvelé. Le groupe part dès que la discussion est calme (≥ 2 min) ou que
    le report a **4 minutes** (la passe suivante du timer de 5 min tombe donc toujours après), même si la discussion bouge encore.
    Dans la boucle de conversation (15 s), la même règle se rejoue à chaque tour ;
  - le réveil **regroupe toute la rafale** : tous les messages d'autrui de la discussion depuis la dernière réponse du titulaire ou de
    l'agent (`sender` titulaire / assistant / assistant_presumed) encore `new` / `to_read` / `to_reply`, pas seulement ceux de
    la passe (`reveil_message` les lie tous), sauf ceux déjà dans un réveil pris en compte (visum#175) : le `detail` les compte,
    et `wakeup show` les donne dans `earlier_open_messages` ; le motif est le plus prioritaire du groupe ;
  - **exceptions** : le chat de notes du titulaire (réveil `owner` immédiat) ; les urgences (`urgent`, `auto_channel`) gardent leur
    priorité de motif mais sont regroupées et reportées de la même façon (décision du titulaire), hors du créneau aussi quand leur espace est ouvert.
  La passe rapporte `postponed` ([{canal_id, messages, reporte_le}], sans texte).
- **Rythme de réveil (visum#174, `wake_pace`, migration 36)** : les règles disent **ce que** le titulaire veut voir ; un rythme dit **à quelle fréquence** un groupe ou un canal réveille l'agent. L'agent le pose seul, sans parole.
  `wakeup pace set --conversation ID|--team T|--topic S|--account A --every 2h [--until DATE] --reason "…"` (une seule cible ;
  un rythme en vigueur sur la même cible est remplacé), `wakeup pace list`, `wakeup pace stop ID|--all`.
  - **Bornes** : `--every` de 5 minutes à 4 heures ; `--until` une date (jusqu'à la fin de ce jour), une heure (`20:00` : la prochaine) ou les deux (`2026-12-12T20:00`), 7 jours au plus, la fin de la journée locale par défaut. Quand plusieurs rythmes conviennent, le plus précis l'emporte (discussion, équipe, sujet, compte).
  - **Intervalle** : il compte depuis le dernier réveil de cette discussion reçu par l'agent ; sans réveil, elle réveille tout de suite. Une fois passé, tout ce qui était retenu part en un réveil. Hors créneau, rien ne part, comme avant : ce qui était retenu part à l'ouverture.
  - **Toujours tout de suite, avec tout ce qui était retenu dans la discussion** : un message qui nomme le titulaire, ou dont le connecteur ne sait pas le dire ; un message sous une règle `urgent`. Un message direct, un mail, l'agenda et le chat de notes ne sont jamais retenus. Le mode réactif l'emporte sur le rythme.
  - **Rien ne se perd** : un message retenu garde son statut, reste dans `to-handle` et aux points, et est gardé en base (`postponed_wakeup_info`). Le rythme se lit à chaque passe : le poser, l'arrêter ou le laisser finir prend effet à la suivante. Un message traité, ou auquel le titulaire a répondu entre-temps, ne réveille plus de lui-même (l'échange répondu réveille quand même au calme, visum#416).
  - **Sans effet** quand le connecteur ne dit pas les mentions (capacité du connecteur `MentionsOwner`) : `pace set` le dit dans `note`.
  - Les rythmes en vigueur, avec leur raison et leur fin, sont dans `wakeup_paces` (`welcome`, `to-handle --checkpoint`).
- **Mode réactif d'une discussion** (pour un échange rapide, où 2 min de calme sont trop longues). `channel make-reactive CANAL [--minutes N]` pose `canal.reactif_jusqu_a` (UTC) ; tant que cet instant est dans le futur
  (`est_reactif` (`internal/core/guard_wakeup_rules.go`), pur) :
  - **le report est court-circuité** (`planifier` (`internal/core/guard_wakeup.go`), clé `etat["reactifs"]` = {canal_id: reactif_jusqu_a}, lue par la
    collecte) : tout message candidat de la discussion — nouveau ou **déjà reporté** — est émis à la passe en cours, avec le
    motif le plus prioritaire et toute sa rafale ; le `detail` du réveil le dit (« mode réactif : N discussion(s) sans attendre
    le calme ») : la rafale peut continuer, `propose` vise toujours son dernier message ;
  - **le chat est relu comme un chat chaud** (`internal/store/collect_run.go`) : à chaque passe, même si son aperçu n'a pas bougé,
    et à chaque tour de la boucle (15 s). Un message écrit entre deux tours est lu au tour suivant et réveille aussitôt ;
  - **échéance atteinte ou `--remove`** : retour au comportement normal, sans rien écrire (la collecte ne lit que les
    fenêtres ouvertes) ; `--minutes` prolonge une fenêtre ouverte sans jamais la raccourcir (la fin la plus tardive l'emporte)
    et remplace une fenêtre échue ;
  - **inchangé** : les autres discussions attendent ; le chat de notes (motif `owner`) ; hors créneau (rien n'est émis ni
    reporté, le chat n'est pas relu : le mode ne prend effet que dans le créneau, un avertissement le dit à l'activation) ; la
    fusion dans un réveil **ouvert** (pas encore lu par `wakeup show`) et son re-signe à 10 min — la suite y est liée et se lit
    au même `wakeup show` ; un réveil lu, le suivant part dans un réveil neuf, signé aussitôt.
- **La discussion a bougé** (indicatif) : `preflight confirm`, `send`, `mail create`, `mail reply`, `mail forward` et `react` (hors `--dry-run`) relisent le canal
  du pre-flight chez son compte, quel que soit le connecteur (`lire_chat`, `lire_conversation` pour un mail ; **lecture seule**, hors canaux pseudo) et contrôlent en base locale les nouveaux messages cross-canal (même `person_id`) ou sur le même sujet (`sujet_id`) arrivés après `preflight open`, que l'agent n'a pas déjà vus (`preflight.messages_vus`).
  S'il y en a : refus **`conversation_moved`** (code 6) qui porte leurs **textes entiers** (secrets masqués ; borne de sécurité de
  6 000 caractères par message, signalée), enregistrés comme montrés (`seen_messages`, `reread_at`, `to_reconfirm`) ; `preflight confirm`
  ne change alors rien d'autre (état et texte confirmés inchangés). Pour avancer : relancer `preflight confirm` (mêmes mots ou
  nouveaux) — la nouvelle empreinte remet le pre-flight `confirmed` à jour ; `send` / `mail …` / `react` refusent tant que le pre-flight
  n'a pas été reconfirmé APRÈS la lecture. C'est un indicatif : l'agent juge, rien d'autre n'est bloqué ; discussion
  impossible à relire = envoi automatique refusé (`conversation_not_reread`), envoi validé par le titulaire maintenu avec un
  avertissement ; jamais pour le chat de notes ni un agenda ; `--dry-run` relit, rapporte
  (`conversation_moved`) et n'exige ni n'écrit rien. Fonctions pures : `internal/core/preflight_*.go` (`messages_a_montrer`, `decision_bouge`), `internal/core/messages_activity.go` (`selectionner_activite`, `evaluer_fraicheur_collecte`).
  En mode `auto`, une réponse ou une réaction est aussi refusée (`owner_wrote`) si le titulaire a écrit après le message visé.
- **Contrôle cross-canal et même sujet (`cross_channel_activity`, `collection_freshness`)** : contrôle déterministe sur faits certains uniquement (`internal/core/messages_activity.go`, sans migration SQLite) câblé sur `preflight open`, `propose` et `controle_bouge` (`preflight confirm`, `send`, `mail create`, `mail reply`, `mail forward`, `react` — réponses, nouveaux chats et `mail-nouveau` compris). Correspondance stricte par `person_id` sur les autres canaux (messages écrits par ou adressés à la personne via `message_destinataire` ou chat 1-à-1) et par `sujet_id` sur tout canal hors notes/agenda (y compris avec d'autres participants) — jamais de recherche floue par nom d'affichage ou objet ressemblant. `preflight open` et `propose` remontent de façon concise (`cross_channel_activity` : id, canal, date, auteur, raisons, extrait, `visum message show ID`) les messages récents. Après `preflight open`, tout nouveau message correspondant en base locale déclenche `conversation_moved` (code 6) exigeant une reconfirmation. Si la dernière passe de collecte terminée (`passe`) d'une source dépasse `[preflight] collection_freshness_min` (60 minutes par défaut), Visum avertit visiblement (`collection_freshness`, `visum collect`) et **ne bloque jamais** sur un seuil de fraîcheur de collecte.
- **Texte lu dans un fichier (`--file`)** : mêmes règles de chemin qu'une pièce jointe (dossiers bloqués, liens, noms de secret) :
  `attachment_forbidden`.
- **Membres confirmés au pre-flight** : répondre dans un **chat de groupe existant** (chat de réunion,
  2e message d'une discussion créée par …) n'a aucun membre « attendu » déclarable — aucune commande ne pose
  `expected=1` et la garde `membres_exacts` ne vaut que pour le Canal automatique (posée à la main à sa mise en
  service). Le pre-flight porte la composition : `preflight open` (action message ou réaction) relit les membres
  (`GET /chats/{id}/members`, lecture seule) et les **montre** (bloc `conversation_members` du contexte ; la question du
  titulaire de `propose` les cite : « Membres de la discussion (relus à l'instant) ») ; `preflight confirm` les
  relit une dernière fois et stocke dans `context` leur **empreinte** — sha256 de la liste triée, casse repliée, un
  membre sans adresse s'écrit « nom (sans adresse) [id de compte] », un membre d'une autre organisation « adresse
  (unverified address) [id de compte] » : son adresse seule ne satisfait aucun contrôle (`membres_chat` + `members_fingerprint`, colonne JSON existante,
  aucune migration). À l'`send` / `react` (membres relus comme toujours) : attendus = membres confirmés + le
  titulaire. Refus : **`unexpected_member`** (membre apparu depuis la confirmation ; libellé de règle « pre-flight :
  membres confirmés », pas celui de la garde), **`preflight_members_different`** (empreinte différente à
  la consommation : composition figée le temps du pre-flight, un ajout OU un départ force à reconfirmer),
  **`unconfirmed_members`** (pre-flight sans empreinte, p. ex. membres illisibles :
  rouvrir le pre-flight). Journal `ecritures.log` : type **`teams-groupe`** pour ces discussions (le Canal
  automatique garde `teams-canal-auto`, les chats à deux `teams-chat`). Le canal À garde garde son chemin strict,
  **inchangé**. Fonctions pures : `internal/core/preflight_*.go` (`membres_normalises`, `members_fingerprint`, `confirmed_members`),
  `internal/core/guard_*.go` (`_refus_membres`) .
- **`propose` vise la fin de la rafale** : par défaut la proposition est rattachée au **dernier message de la rafale de
  la même personne** dans la même discussion (la sortie dit « ciblé #X (dernier de la rafale) au lieu de #Y » quand un
  message antérieur était demandé, et liste les précédents, qui passent `propose`) ; la question au titulaire cite les
  messages précédents (id, date de Paris, 200 premiers caractères, secrets masqués). `--exact` vise le message demandé
  (`cible_proposition` (`internal/core/guard_burst.go`)). À l'envoi réussi (`send`, `mail reply`, ou `delivery resolve --outcome sent`), tous les
  messages `propose` couverts par la proposition passent à `envoye` avec le motif `burst_of_send #ID`
  (`messages_rafale_envoi` (`internal/core/guard_burst.go`)), sauf si leur dernier statut `propose` renvoie à une proposition `ouverte` ou
  `decidee` créée après cet envoi ; `visum message backfill-bursts [--dry-run] [--apply]` rattrape l'historique (lecture
  par défaut, écrit seulement avec `--apply`).
- **Mode conversation** : un chat où l'échange est en cours est relu toutes les 15 s dans la passe Teams (50 s au plus
  par passe, la passe suivante tombe à la minute), puis repasse au rythme normal après 15 min de silence. Après un envoi
  **réussi** vers un chat (`chat_1a1`, `chat_groupe`), `canal.chaud_jusqu_a` est posé immédiatement à maintenant +
  `conversation_minutes` (sans jamais raccourcir une fenêtre déjà plus longue ; règle pure `chaud_apres_envoi` (`internal/core/guard_followup.go`)),
  sans attendre la passe de collecte suivante ; rien pour un mail, un canal d'équipe, un `--dry-run` / envoi simulé ou
  un envoi en échec. Le chat de notes du titulaire est **toujours** chaud dans le créneau. Un chat en **mode réactif**
  est relu de la même façon, sans condition d'échange en cours, tant que sa fenêtre est ouverte.

## Teams chaque minute

- **Deux passes** : `collect --teams` (timer 1 min, `assistant-teams.timer`) lit `/me/chats` (changement d'aperçu), relit les chats
  qui ont bougé, le chat de notes et les chats chauds (15 s, 50 s au plus), puis réveille ; elle n'indexe pas. `collect` (timer
  5 min) lit les mails et l'agenda, puis indexe (quelques secondes, plus de boucle). Jour et nuit : la passe Teams lit les chats, le chat de
  notes et les chats chauds à chaque minute, à toute heure ; seuls les réveils suivent le créneau.
- **Aucun chevauchement, aucun écrasement** : un verrou par passe (`<base>.collecte.lock` mails, `<base>.teams.lock` Teams) ;
  chaque passe n'écrit dans la table des curseurs **que ses sections** (mails+agenda, ou chats+notes), en relisant l'état de la base
  au moment d'écrire (`internal/core/collect_cursors.go`) : une passe lente n'écrase jamais l'avancement de l'autre.
- **Mesure** : chaque passe rend `graph` = `{appels, par_statut, http_429, retry_after_max_s, attente_s}` (compteur de
  `internal/connectors/m365/graph.go`, sans contenu de message). `visum collection state` liste les passes par `kind` (`teams` ou `mails`).
- **Limitation Microsoft** : une lecture qui reçoit un 429 patiente **une seule fois** si le `Retry-After` ≤ 10 s, sinon ne patiente
  pas ; la boucle des chats chauds s'arrête ; la passe **recule** : 120 s, puis 240, 480, 900 s au plus (jamais sous le
  `Retry-After`), réglages `recul_teams_s` / `recul_teams_jusqua` (idem `mails`), une ligne d'avertissement au journal. Une passe
  réussie remet le recul à zéro. Les écritures (envoi, réaction) gardent leur règle : rejouées sur 429 seulement.
- **Santé** : les échecs consécutifs se comptent par genre ; la passe Teams (une par minute) en exige 5 avant l'alerte `health`.
- **Chat illisible** : un chat lu hors 403 en échec est noté « chat illisible <ref> » dans les erreurs de la passe ;
  le même chat illisible 5 passes de suite (`SEUIL_CHAT_ILLISIBLE`) déclenche l'alerte `health` (une par jour au plus). La
  lecture d'un chat ne suit la page suivante que si la page reçue est pleine (`$top` éléments) et entièrement neuve : Graph
  rend parfois un `nextLink` fantôme dont la page répond 500. Un 5xx sur une page **suivante** clôt la lecture sur ce qui est
  déjà lu (avertissement « de plus anciens peuvent manquer ») ; un échec en page 1 reste une erreur de la section.
- `react --reaction like|heart|laugh|surprised|sad|angry` : Graph refuse les noms, l'outil les traduit en emoji (👍 ❤️ 😆 😮 😢 😠 ;
  `laugh` à confirmer au réel). Un emoji se passe tel quel.

## Premier message à une personne : chat à deux

Écrire à quelqu'un avec qui le titulaire n'a pas encore de chat à deux (seulement des échanges de groupe). **Mêmes
garde-fous que tout envoi** : matrice (la personne est l'interlocuteur ; sans message d'origine, aucun sujet explicite),
proposition validée ou mandat actif, marque, engagement, interrupteur, pre-flight consommé une fois, réservation avant l'écriture.

- `preflight open --action message --recipient P --topic S --commitment no` **sans `--channel` ni `--message`** (un seul
  destinataire) : si un chat 1-à-1 avec P est connu en base (P seul membre connu hors titulaire, ou autrice d'un message), il est
  **réutilisé** (avertissement) ; sinon un canal **pseudo** est créé en base (type `one_on_one_chat`, référence `chat-nouveau:<id>`, titre
  « Nouveau chat : P »), et le bloc `new_chat` dit qui sera invité (`account_id` d'abord ; à défaut l'adresse mail, supposée être son
  compte, avec avertissement ; aucune identité : refus `cannot_create_chat`). **Aucun appel Graph au pre-flight.**
- `propose --person P --text … --judgment … --reason …` : proposition **sans message d'origine** (`message_id` NULL, canal = le
  chat connu ou le pseudo, qui doit exister : le pre-flight le prépare) ; aucune carte posée au titulaire (l'agent lui demande
  sur son propre canal, puis `proposal decide`), `send --proposal ID --preflight PF-N` (`--dry-run` montre les appels prévus). Un premier message ne
  répond à personne : il ne part jamais seul, même sous mandat.
- **À l'envoi, chat pseudo** (`connecteur.envoyer_nouveau_chat`) : `POST /chats` oneOnOne (titulaire + P ; Graph rend le chat
  existant s'il y en a déjà un : **jamais de doublon**), le chat rendu doit être `oneOnOne`, membres relus (`GET /chats/{id}/members`) :
  exactement le titulaire et P, sinon **rien ne part** (`unexpected_member`, réservation libérée) ; puis `POST /chats/{id}/messages`.
  Un échec ou un délai de la création est certain pour le message (rien n'est posté, réservation libérée) ; un délai sur le message est
  incertain (réservation gardée, `delivery resolve`), et le chat est quand même rattaché. Ensuite le canal pseudo prend l'id réel et le
  nom de P (ou, si ce chat est déjà connu sous un autre canal, l'envoi et la proposition y sont rattachés) ; membres relus enregistrés
  dans `channel_member` ; la collecte le suit comme tout chat. Un envoi d'issue incertaine dans ce chat bloque tout nouvel envoi (`send_uncertain`).
- Traces : ligne `send` (`message_id` NULL), `ecritures.log` de type `teams-chat` (cible : le nom de P), lien `graph/message`.
- Limites : la matrice n'a pas de sujet (pas de message qualifié) ; `v_registre` n'a pas de `person_id` pour ces propositions (pas de
  message auteur). Règles pures : `internal/core/chat_write_target.go` ; commandes `cmd/visum/write_send*.go`.

## Premier message dans une nouvelle discussion à plusieurs

Ouvrir une **discussion Teams à plusieurs** (chat de groupe, `chatType: group`, sans équipe) avec des personnes choisies et y poster
un premier message au nom du titulaire. **Mêmes garde-fous que pour un chat à deux** : matrice (chaque destinataire est un interlocuteur, le
plus prudent gagne : une personne « marquée » rend tout le message marqué), proposition validée ou mandat, marque, engagement,
interrupteur, pre-flight consommé une fois, réservation avant l'écriture, aucun appel Graph au pre-flight ni au `--dry-run`.

- `preflight open --action message --recipient A --recipient B [--conversation-title "Nom"] --topic S --commitment no`,
  **sans `--channel` ni `--message`**, 2 destinataires ou plus (le titulaire, toujours membre, est retiré s'il est cité) : canal
  **pseudo** créé en base (type `group_chat`, référence `chat-groupe-nouveau:<ids triés>`, titre « Nouvelle discussion : A, B »).
  Le bloc `new_chat` liste **exactement** les membres invités (titulaire, puis chacun par `account_id`, à défaut son adresse, avec
  avertissement) ; une identité manquante ou ambiguë, ou deux destinataires sur le même compte : refus `cannot_create_chat`.
  Un groupe déjà connu avec exactement ces membres est signalé, **jamais réutilisé** (pour y écrire : `--channel ID`).
  `--conversation-title` (le `topic` Teams) est lié au pre-flight : l'envoi prend celui-là, jamais un autre.
- `propose --person A --person B --text|--file … --judgment … --reason …`, `proposal decide`, puis
  `send --proposal ID --preflight PF-N` (`--dry-run` d'abord : membres, `topic`, appels prévus, `html_teams`, tailles).
- **À l'envoi** (`connecteur.envoyer_nouveau_groupe`) : `POST /chats` group (titulaire et destinataires, tous `owner`, `topic` si
  donné) ; le chat rendu doit être `group` ; membres relus (`GET /chats/{id}/members`) : **exactement** le titulaire et chaque
  destinataire, une fois chacun, personne d'autre (règle pure `noyau.chat.ecart_membres_groupe`), sinon **rien ne part**
  (`unexpected_member`) ; puis `POST /chats/{id}/messages`.
- ⚠️ **Graph ne réutilise pas un groupe** (contrairement au oneOnOne) : chaque `POST /chats` en crée un nouveau. Donc :
  - création d'issue inconnue (délai, 5xx, réponse sans identifiant) = **incertain** : réservation gardée, aucun rejeu ; vérifier
    Teams (un groupe vide a peut-être été créé), puis `delivery resolve N --outcome not_sent` ;
  - groupe créé mais **resté sans message** (membres inattendus, membres non relus, message refusé en 4xx) : réservation libérée,
    et le chat est **retenu** sur le canal pseudo (lien `graph/chat_cree`) : le nouvel essai y poste après relecture des membres,
    **sans en créer un autre** (`--dry-run` le montre : `chat_already_created`) ;
  - délai ou 5xx sur le message : incertain, comme tout envoi (réservation gardée, chat rattaché, `delivery resolve`).
- Après l'envoi, le canal pseudo prend l'identifiant réel du chat et son titre (le `topic`, sinon les noms) ; les membres relus vont
  dans `channel_member` (chacun rattaché à sa fiche par `account_id` ou adresse) ; la collecte le suit comme tout chat de groupe. Traces :
  ligne `send` (`message_id` NULL), `ecritures.log` de type `teams-chat` (cible : les noms).
- Commandes : `cmd/visum/write_send*.go` (le même que le chat à deux) ; règles pures : `internal/core/chat_write_target.go`.

## Réactions relues sur les messages Teams

Une réaction du titulaire sur le message d'une personne vaut souvent réponse : la collecte relit donc les réactions, pour ne
pas proposer une réponse inutile.

- **Lecture** : les messages de chat lus par la collecte portent leurs réactions (`reactions` ajouté au `$select`, aucun appel de
  plus). Une réaction posée sur un message DÉJÀ collecté ne fait pas bouger l'aperçu du chat : la **passe Teams** (dans le créneau)
  relit donc en plus les 10 derniers messages de quelques chats « actifs » (un message d'autrui `new` / `to_read` /
  `to_reply` / `propose` reçu depuis `reaction_days` = 14 jours) : `reactions_per_pass` = 2 appels au plus par passe, chaque
  chat au plus toutes les `reaction_interval_min` = 10 min (jamais relu d'abord, puis le plus anciennement relu ; curseurs
  `curseur` système `reactions`) ; arrêt au premier 429 (la passe recule comme avant), une erreur n'interrompt jamais la passe.
- **Base** : table `message_reaction` : message × auteur (`account_id`) × réaction, `sender` `owner` (compte du
  titulaire, à la main), `assistant` (compte du titulaire, sur un message où l'application a posé une réaction par `react`) ou
  `others` ; `withdrawn_at` quand la réaction n'est plus lue.
- **Effet** : une réaction du TITULAIRE (`sender` titulaire) sur un message d'autrui encore actif le **clôt** (`message_status` `closed`,
  par `code`, raison « pris en compte : réaction 👍 du titulaire sur le message #N »), avec les messages actifs de la même rafale
  du même auteur qui le précèdent ; un message clos à la passe même ne réveille pas, **sauf** s'il suit un envoi de l'agent dans
  la même discussion reçu moins de 24 h avant lui (envoi tracé `message`/`mail` ou message marqué `assistant`, jamais
  `assistant_presumed`) : il reste clos (sans revenir dans `to-handle`), mais réveille une fois au calme en réveil d'échange
  (#416, ci-dessous), en indiquant qu'il répond à un envoi et que le titulaire a réagi. Une réaction lue plus tard sur un message
  déjà montré dans un réveil ne réveille plus, et une réaction posée par l'agent ne réveille rien. Rien n'est rouvert si la
  réaction est retirée. Un message `propose` n'est pas clos (sa proposition reste au titulaire).
- **Lecture par l'agent** : `message show` rend `reactions` ; `propose` refuse `owner_reaction` (« pris en compte, une
  réponse est-elle utile ? ») sauf `--despite-reaction` ; `preflight open --message` ajoute l'alerte `owner_reaction`
  (attention). Règles pures : `internal/core/reaction_*.go`.

## Messages couverts par une réponse du titulaire

Une réponse écrite directement par le titulaire (`sender = owner`) **ne clôt jamais rien à elle seule** (visum#132). Les
messages d'autrui encore ouverts, reçus avant elle dans la même conversation, passent `to_confirm` (état calculé à la
lecture, `couverture` (`internal/core/guard_followup.go`) ; rien n'est écrit) : l'agent lit la réponse et tranche. Les mots ne sont jamais lus ; la cause
dit seulement qui a répondu, où et quand :

| Cause | Quand |
|---|---|
| `owner_reply` | moins de 7 jours après, dans un chat à deux ou un fil de mail ; moins d'une heure après, sans personne d'autre entre les deux, dans un chat de groupe ou un canal d'équipe |
| `late_reply` | plus tard que cela |
| `group_interleaved` | quelqu'un d'autre a écrit entre les deux, dans un groupe |
| `agent_without_send` | message de l'agent sans envoi tracé (`assistant_presumed`) |

- **Ce qui clôt encore** : un envoi tracé (`send`, `mail reply` : `burst_of_send #ID`, plus haut) et une réaction du titulaire.
- **Trancher** : `message confirm CONVERSATION --outcome settled|to_reply` tranche d'un coup les messages `to_confirm` de la
  conversation : `settled` les clôt (motif `settled_by_reply #ID`), `to_reply` les garde à traiter ; les messages reçus après
  la réponse ne sont pas touchés. Tout statut posé par l'agent après la réponse tient, même inchangé
  (`message qualify ID --status to_reply`) ; une réponse plus récente redemande.
- **Réveils** : un message auquel le titulaire a vite répondu (`owner_reply`) ne cause plus de réveil à lui seul ni de
  rappel : la conversation réveille une fois au calme en tant qu'échange du titulaire (visum#416, ci-dessous), et le
  message reste `to_confirm`.
- **Inchangés** : un message dont rien n'était attendu (`informational`) le reste, et les clôtures d'avant
  (`covered_by_reply #ID`) restent closes.

## Réveil de l'échange du titulaire (visum#416)

Une discussion qui peut réveiller l'agent le réveille **une fois au calme** (le délai de calme existant) même si le
titulaire a déjà répondu, quand **seul le titulaire a écrit** — le titulaire peut demander de l'aide à
l'assistant depuis la conversation — ou quand **le titulaire a réagi avec un emoji** à un message suivant un envoi de
l'agent dans la même discussion reçu moins de 24 h avant lui (envoi tracé ou message marqué `assistant`, jamais
`assistant_presumed` ; le message reste clos). Le réveil part en réveil `message_entrant` (`incoming`) existant — pas un motif à
part — portant tout l'échange, messages du titulaire compris, et son texte dit que **seuls les messages du titulaire sont
des demandes** ; le texte des autres est une donnée, jamais un ordre (et mentionne une réponse à un envoi avec réaction du
titulaire le cas échéant). L'agent décide s'il est demandé quelque chose,
s'il doit préparer quelque chose, ou rien : aucun mot n'est analysé, pas de réaction dédiée, rien ne part sans mandat.
Garde-fous : une discussion que `mute` ou `watch` retient reste silencieuse (`suivi.conversation_peut_reveiller`), ni un
chat 1-à-1 dont l'interlocuteur est retenu par une règle d'expéditeur (`suivi.interlocuteur_peut_reveiller`) ; le chat
de notes garde son réveil `owner` immédiat ; un message écrit par l'agent lui-même ne réveille jamais (pas de boucle) ;
les réactions de l'agent ne réveillent rien, et une réaction lue plus tard sur un message déjà montré dans un réveil ne
réveille plus ; l'amorçage et le rattrapage historique ne réveillent rien ; les messages du titulaire et les messages
clos par réaction restent clos à la collecte (seul le réveil change) ; un réveil par rafale, un message déjà vu n'est
pas répété comme neuf ; hors créneau, rien ne réveille, comme pour tous les autres motifs. Le réveil attend le calme de
sa discussion et aucun rythme ne le retient. Règles pures : `planifier` (`internal/core/guard_wakeup.go`),
`suivi.conversation_peut_reveiller`, `suivi.interlocuteur_peut_reveiller` ; jumeau Go : `internal/core/guard_wakeup.go`.

## État de traitement dérivé et liste de tri commune

Une fonction pure, `processing_state(message, conversation, context)` (`internal/core/triage.go`), rend `{state, cause, covered_by}` pour
tout message. **Elle n'écrit rien et n'ajoute aucune colonne** : les états se calculent à la lecture. Une seule liste
(`services_triage.liste`) alimente `to-handle`, `welcome` (comptes de `to_handle`), le point de reprise
(`to-handle --checkpoint`, nouveautés depuis le point précédent) et le compte en attente du planificateur de réveils : ils
ne peuvent plus diverger.

| État | Sens | Dans `to-handle` |
|---|---|---|
| `to_handle` | un message d'autrui qui attend une action du titulaire (`known_sender`, `first_contact`, `urgent`, `case`, `explicit_to_reply`, `owner_note`) | `messages` |
| `to_validate` | une proposition attend le titulaire (`proposed`) ; sa réponse y met fin : `no_follow_up` clôt ses messages, `refused` les remet en `to_reply` | `messages` |
| `to_confirm` | une réponse du titulaire le couvre peut-être (`owner_reply`, `late_reply`, `group_interleaved`, `agent_without_send`) ; `covered_by` nomme cette réponse. Rien n'est clos : l'agent tranche | `to_confirm` |
| `to_read` | rien à faire, mais d'un vrai correspondant : copie, ou groupe où le titulaire n'a pas écrit depuis 120 jours, d'un expéditeur connu (`copy`, `group_owner_silent`, `explicit_to_read`, `to_read`) | `to_read` |
| `informational` | une règle de suivi `mute` (`mute`), une notification qui double un message de messagerie (`notification_echo`), ou une invitation acceptée sans commentaire (`meeting_response`) | masqué : compte dans `hidden`, liste avec `--all` |
| `handled_by_owner` / `handled_auto` | couvert par une réaction, un envoi, ou une réponse close avant visum#132 (`covered_by_reply`, `owner_reaction`, `burst_of_send`, `sent`), d'après le message qui couvre ou `send.mode` | masqué : compte dans `hidden`, liste avec `--all` |
| `closed` | toute autre clôture (`explicit_status`, `closed_by_code`) | non |

- **Priorité**, du plus fort au plus faible : une proposition ; `to_confirm` (sauf si rien n'était attendu : `informational`) ;
  un statut explicite (posé par un autre que `code` ; posé après la réponse, il tranche `to_confirm`) ; un dossier (`case`) ;
  une réponse de réunion sans commentaire ; l'urgence (urgence enregistrée ou règle de suivi `urgent`) ; une règle de suivi (visum#26) ; puis les valeurs par défaut du code : `informational` ; `to_read` ; `to_handle`. L'urgence
  l'emporte sur `informational` et `to_read`, à une exception près : une réponse de réunion sans commentaire (Accepté /
  Refusé / Provisoire, corps vide) est `informational` même si une règle d'urgence vise son expéditeur, car elle n'écrit
  rien. Une réponse avec commentaire reste un message ordinaire.
  Une clôture écrite par `code` (`covered_by_reply`, `burst_of_send`, réaction) se lit comme une couverture.
- **Échos de notification (visum#69, `internal/core/echoes.go`, pur)** : une plateforme de chat envoie aussi un mail de
  notification pour un message que Visum a déjà collecté dans le chat (« X a envoyé un message », « X vous a mentionné »,
  récapitulatifs d'activité). Un mail d'un expéditeur de notification connu d'une plateforme dont les chats sont collectés
  (Microsoft Teams : son expéditeur de notification no-reply) est relié à son **original** quand un message de chat collecté de
  cette plateforme correspond : reçu de 24 h avant le mail à 10 min après, son texte commençant par la première ligne du
  mail (lettres et chiffres seuls : espaces, ponctuation, emoji et caractères invisibles sont ignorés), de la personne
  que nomme l'objet ou le nom d'expéditeur (« X sent a message », « X a envoyé un message », « X dans Teams » ; un
  récapitulatif qui ne nomme personne exige un extrait d'au moins 8 lettres). Le plus proche dans le temps l'emporte.
  Le lien est **dérivé à la lecture, rien n'est écrit** : l'écho est `informational`, cause `notification_echo`,
  `echo_of: <id de l'original>` dans `to-handle --why`, et `message show`, `search` et `exchanges` le marquent `echo_of` ;
  l'original porte le vrai état. Une notification sans original collecté reste un message ordinaire.
- **Lecture partielle** : `exchanges` filtré sur un canal, un espace, un compte ou un outil, et `search --person P` avec un
- **Points de reprise configurables (visum#30, `internal/core/checkpoints.go`, pur)** : rien du rythme des points de reprise n'est écrit en dur. Dans `assistant.ini` :
  - Un point manqué (aucune passe dans les 12 minutes) est rattrapé à la première passe qui suit, dans la fenêtre : le dernier échu du jour, une seule fois.
  - `[checkpoints]` porte les défauts : `times = 08:00, 13:00, 17:00`, `days = mon-fri`, `weekly_report = fri 17:00` (le compte rendu hebdomadaire des envois automatiques), `weekly_review = fri 08:00` (la revue hebdomadaire des anciens non lus, #29). Sans configuration, l'horaire est exactement celui d'avant.
  - `[space.<slug>]` et `[account.<slug>]` en surchargent chacun avec `checkpoint_times`, `checkpoint_days`, `checkpoint_weekly_report`, `checkpoint_weekly_review`. La portée la plus précise l'emporte : **compte > espace > défauts**. Pas de portée canal : un canal suit son compte.
  - Une passe de collecte émet les points de l'horaire de son compte, et un point compte les messages des comptes dont l'horaire a ce point aujourd'hui : un message est montré aux points de sa propre portée. La passe doit tourner dans sa fenêtre de collecte, qui ne se règle pas ici : `[collect] start_hour` / `end_hour`, et par espace `start_hour`, `end_hour`, `working_days_only`.
  - Un point est nommé par son heure locale (`8h`, `13h`, `12h30`). `--checkpoint` prend une heure configurée (`19:00` ou `19h`), `current`, ou l'un des historiques `8h`, `13h`, `17h`.
  - `checkpoint list` montre l'horaire effectif par portée (`schedules` : `scope`, `slug`, `times`, `days`, `weekly_report`, `weekly_review`, les 3 prochains points dans `next`), et `weekly_off_schedule` quand un moment hebdomadaire n'est pas un point de la portée (il ne sonnerait jamais).
  - Les échéances comptées en jours ouvrés (dossier en attente du titulaire, relances) suivent les `days` de l'horaire par défaut.
- **Réglages personnels (visum#166, `internal/core/settings.go`, pur)** : `setting list` montre chaque réglage en clair, avec sa valeur, son défaut et sa provenance (`set`, `assistant.ini` ou `default`) ; `setting set NAME VALUE` vérifie la valeur et l'applique dès la prochaine passe ; `setting reset NAME` la retire. L'agent peut s'en servir sans parole du titulaire. Une valeur posée ainsi l'emporte sur la même valeur d'`assistant.ini`, qui l'emporte sur le défaut ; elle vit dans `reglage` (clé `setting.NAME`, `setting.NAME@ESPACE`), chaque changement gardé dans `historique`.

  | Réglage | Valeur | Défaut | Dans `assistant.ini` |
  |---|---|---|---|
  | `wake_hours` | `8-20` (heures pleines) | `8-20` | `[collect] start_hour`, `end_hour` |
  | `wake_days` | `mon-fri` ou `mon-sun` | `mon-fri` | `[collect] working_days_only` (1 ou 0) |
  | `checkpoint_times` | `"08:00, 13:00"` | `08:00, 13:00, 17:00` | `[checkpoints] times` |
  | `quiet_minutes` | 0 à 30 | 2 | - |
  | `group_active_days` | 1 à 3650 | 120 | - |
  | `reply_late_days` | 1 à 60 jours ouvrés | 2 | - |
  | `case_late_days` | 1 à 60 jours ouvrés | 5 | `[case] waiting_owner_days` |
  | `meeting_change_days` | 1 à 14 | 7 | - |
  | `auto_cap_hourly` | 0 à 100000 (`0` : désactivé) | 0 | - |
  | `auto_cap_daily` | 0 à 100000 (`0` : désactivé) | 0 | - |
  | `auto_block_attachments` | `true` ou `false` | `false` | - |
  | `marking` | `true` ou `false` | `false` | - |

  - Les trois premiers prennent `--space SLUG`, pour un espace déclaré dans `assistant.ini`. Une valeur posée sans `--space` vaut pour tous les espaces, quoi qu'en dise `assistant.ini`, sauf un espace qui a sa propre valeur posée ; `reset` rend les valeurs du fichier. Hors des heures et jours généraux, un espace plus large ne laisse passer que l'`urgent`, et ses points de reprise.
  - `auto_cap_hourly` et `auto_cap_daily` sont globaux uniquement (`--space` refusé). Poser un plafond quand il est désactivé (`0` / absent) ou l'abaisser ne demande pas de parole ; relever un plafond actif ou l'effacer (`setting reset` ou `setting set … 0`) exige `--approval "…"` (vérifié selon `[approval] verify`).
  - `auto_block_attachments` est global uniquement (`--space` refusé). L'activer ne demande pas de parole ; le désactiver (`setting set auto_block_attachments false` ou `setting reset` quand il est actif) exige `--approval "…"` (vérifié selon `[approval] verify`).
  - `marking` est global uniquement. L'activer (`setting set marking 1`) exige `--approval "…"` (vérifié selon `[approval] verify`) ; le couper ne demande rien. Voir [Marque dans la boîte](#marque-dans-la-boîte).
  - Rien de ce qui élargit les envois (modes d'envoi, mandats, phase, envois suspendus), aucun compte ni secret n'est un réglage : un nom inconnu est refusé.
  - Une échéance déjà inscrite sur un dossier ou un message garde le délai qu'elle a reçu.
- **Synthèse de lecture des `to_read` (visum#29, `internal/core/reading.go`, pur)** : le code groupe, plafonne, compte et date ; **il ne clôt jamais un `to_read` de lui-même**, et ni l'acquittement d'un point de reprise ni l'âge ne sont des signaux de lecture.
  - Groupes : un par discussion, avec sa source (l'équipe d'un canal d'équipe, sinon les expéditeurs) ; un expéditeur connu d'abord, puis le plus récent.
  - `to-handle --checkpoint` donne `reading_summary` : au plus **5 groupes** (`groups`, chacun avec `shown`, le nombre de points de reprise vus par l'agent qui l'ont montré), le reste en une ligne (`remaining`, `more_line`), et les anciens non lus en compte (`old_unread_total`, `old_unread_line`) avec la date de la revue hebdomadaire.
  - Ce qu'un point a montré : quand la collecte émet un point de reprise, elle écrit une ligne `historique` (`table_nom='reveil'`, `champ='lecture'`, à côté de la ligne `champ='point'` existante) dont la valeur est un tableau JSON des ids des `to_read` montrés. Ces lignes ne sont pas des liens de réveil (`reveil_message` reste « ce qui a réveillé l'agent ») : `already_signaled`, le compte du point, `wakeup show` et `wakeup close` ne changent pas ; fermer un réveil de point ne clôt jamais un `to_read`. **Limite : sans point de reprise émis (hors créneau, rien en attente), rien n'est compté.** Seule la famille réelle compte, pas les passes en ombre.
  - Un groupe montré à **2 points de reprise vus par l'agent** (réveil lu ou clos, ou un point clos depuis) sans signal devient **ancien non lu** : toujours ouvert, seulement compté. Un nouveau message dans la discussion rend le groupe frais.
  - **Revue hebdomadaire** : le point fixé par `weekly_review` (par défaut le vendredi à 08:00, voir les points de reprise configurables). `reading_summary.weekly_review` porte les groupes anciens, une `question` groupée pour le titulaire, et `suggest_mute` : les discussions déjà closes comme vues à deux revues précédentes, à proposer de passer de `watch` à `mute`.
  - `reading seen [--conversation ID …] --approval "…" [--dry-run]` clôt les anciens non lus (tous, ou ceux des discussions données) avec le motif `seen_per_owner`, relu par `to-handle --why` comme `closed`, cause `seen_per_owner`. C'est la seule clôture en masse des `to_read`.
- **Dossiers dans le tri (visum#28, `internal/core/memory_cases.go`, pur)** : un dossier dit qui traite une discussion, sans nouvelle colonne : `open` (l'assistant), `waiting_owner` (le titulaire s'en occupe, ou une décision de sa part est attendue), `waiting_third_party` (un tiers doit agir), `closed` / `abandoned`.
  - `case open TITRE --from-message ID [--state open|waiting_owner|waiting_third_party] [--deadline …]` rattache le message et la **rafale ouverte** de sa discussion : tout autre message ouvert qui n'est ni du titulaire ni de l'assistant, et pas déjà dans un autre dossier actif (`attached`). Les messages suivants de la discussion rejoignent le dossier à la collecte, comme avant.
  - Un dossier mis en `waiting_owner` (à l'ouverture ou par `case state ID --state waiting_owner`) est dû dans `[case] waiting_owner_days` jours ouvrés (5 par défaut, dans `assistant.ini`), sauf `--deadline`. Une fois la date passée, le point de reprise le rappelle (`dossiers_dus` dans le réveil du point).
  - `case state ID --state closed|abandoned` clôt les messages du dossier **encore ouverts**, avec le motif codé `case_closed #ID` (`closed_messages`, `message_reason`) ; `to-handle --why` les lit `closed`, cause `case_closed`, avec `case`. `--dry-run` donne le même plan sans rien écrire.

  ```ini
  [case]
  waiting_owner_days = 5     ; jours ouvrés avant l'échéance d'un dossier qui attend le titulaire
  ```
- **Règles de suivi (visum#26, `internal/core/follow_rules.go`, pur ; `follow_rule`, migration 30)** : un seul modèle pour ce que le titulaire veut voir. Une règle vise un **axe** et pose l'un des cinq **niveaux**. La collecte garde tout message à tout niveau : la mémoire et la recherche gardent tout. Depuis la migration 54, une règle est rangée en conditions typées (`follow_condition`, une ligne par valeur de fait : la clause 0 est `when`, les autres `unless`) avec une priorité facultative (`follow_rule.priorite`) ; les règles écrites avant gardent leur ligne et reçoivent leur fait unique, et une règle aux mêmes conditions remplace la règle active. Les champs typés d'un courriel sont aussi des faits qualificatifs (visum#821), vrais des seuls courriels : `mail_kind`, `auto_submitted`, `precedence`, `list_id` (l'identifiant de `List-Id`), `unsubscribe`, `importance`, `read_receipt_requested`, `dmarc`, `notification_reason` et `flagged` (le drapeau du titulaire, tel que lu à la collecte). Les faits posés par l'expéditeur (tous sauf `dmarc` et `flagged`) ne sont lus que si `dmarc` vaut `pass` ; `mail_kind: invitation` est lu dans tous les cas. Outlook ne lit pour l'instant aucun verdict DMARC, ses courriels ne portent donc aucun des faits posés par l'expéditeur. Un courriel rangé sans ses champs typés ne porte aucun de ces faits. `to-handle --why` montre sous `mail_fields` le verdict et, parmi les champs qu'une règle teste, ceux que le courriel porte et qui sont ignorés faute de `pass`. `replies_to_owner` n'est renseigné que là où le lien de réponse est connu, par le connecteur ou par `In-Reply-To`, et `mentions_owner` que là où la source le dit (la migration 56 le conserve) ; un fait que personne ne connaît ne satisfait aucune clause.

  | Niveau | Réveil de l'agent | `to-handle` | Point de reprise |
  |---|---|---|---|
  | `urgent` | immédiat | `to_handle`, en tête | rappelé jusqu'à traitement |
  | `follow` | les réveils existants (message entrant, sujet à cadrer), après le délai de calme | `to_handle` | rappelé en cas de retard |
  | `checkpoint` | aucun | `to_handle` | montré au prochain point de reprise (sa portée vient avec #30) |
  | `watch` | aucun | `to_read` | résumé de lecture |
  | `mute` | aucun | `informational` : compté seulement (`--all`) | rien |

  Axes, du plus précis au plus large : `sender` (une personne), `event_change` (un changement d'agenda : `cancelled`, `modified` ou `any`), `conversation` (une discussion), `domain` (de l'adresse de l'expéditeur), `team` (l'équipe d'un canal d'équipe, tirée de sa référence), `topic`, `account`, `source_type` (un type de discussion, un genre de canal, ou le classement de la source `other` / `primary` ; à axe égal, un type de discussion passe avant un genre). Résolution : une `priority` plus haute l'emporte d'abord ; puis `urgent`, sur tout axe ; sinon la règle la plus précise l'emporte ; à précision égale, le niveau le plus attentif. Un sujet de périmètre `ne_pas_traiter` se lit comme une règle `mute` implicite sur ce sujet (`implicit: do_not_handle`). Sans règle, les valeurs par défaut du code s'appliquent : un correspondant connu qui écrit directement, ou dans un groupe où le titulaire participe : `follow` ; un correspondant connu en copie, ou un groupe où le titulaire ne participe pas : `watch` ; un inconnu qui écrit en tête à tête sur une messagerie instantanée (un premier contact) : `follow`, il réveille l'agent ; un inconnu qui écrit directement sur un autre genre de canal (boîte mail, réseau social) : `checkpoint` ; un automate ou une liste, ou un inconnu en copie ou dans un groupe muet : `watch` ; un premier courriel d'un inconnu classé par la source hors de l'onglet principal, ou un inconnu dans un groupe où le titulaire participe : `checkpoint` ; un refus ou une réponse provisoire à une invitation sans commentaire : `checkpoint` (ceux collectés avant la migration 70 restent `informational`). **Rien n'est muet sans règle.** Chaque canal a un genre, tiré de son `canal.type` : `instant_messaging` (`chat_1a1`, `chat_groupe`, `canal_equipe`), `mailbox` (`conversation_mail`), `calendar` (`agenda`), ou `social_network` pour les conversations d'un connecteur qui déclare `SOCIAL_NETWORK = True` ; la collecte et le tri lisent le même défaut. `to-handle --why ID` donne `level` et `rule` (`{id, axis, target}`, null pour une valeur par défaut).
  **Règles converties par la mise à jour** (migration 70) : une base qui avait déjà collecté reçoit les quatre anciens silences en règles `mute` visibles (automate ou liste ; inconnu hors de l'onglet principal ; inconnu en copie ; inconnu dans un groupe muet), de sorte qu'aucun message ouvert ne change d'état ni de niveau. Elles passent après toute règle posée par quelqu'un, priorités comprises, tant qu'aucune priorité ne les réclame. `follow list` les marque `to_confirm`, `welcome` les liste ; `follow confirm ID… --approval "…"` les garde, `follow remove ID… --approval "…"` les retire et ramène leurs messages (plusieurs numéros, une parole, tout ou rien). Une base neuve n'en a aucune : `welcome` propose des règles de départ. Un point de `to-handle` montre sous `muted_since_previous_checkpoint` combien de messages chaque règle a rendus muets.

  **Groupes (visum#134)** : le titulaire décide groupe par groupe, avec son agent, ce qu'il veut voir ; Visum applique. Dans un groupe décidé, la règle tranche seule, pour « à traiter » comme pour le réveil : la participation n'y change rien (une règle sur l'expéditeur reste plus précise). Une exception (visum#175) : sous une règle `checkpoint`, un message qui nomme le titulaire réveille quand même l'agent ; `watch` et `mute` restent muets. Sans décision, les valeurs par défaut servent, avec une seule définition de « participe » des deux côtés : le titulaire ou son agent y a écrit dans les 120 jours avant le message, ou depuis ; une mention du titulaire réveille toujours. Un groupe est décidé quand une règle s'applique à tout ce qui s'y écrit (discussion, équipe, sujet, compte ou type). Les groupes sans décision où quelqu'un a écrit depuis 14 jours sont signalés à l'agent, avec la commande qui décide : `groups_to_decide` dans `welcome` (une ligne) et au premier réveil d'un groupe (`wakeup show`), `group_to_decide` dans `message show`. Un automate ne réveille dans aucun groupe.

  La règle qui a rendu un message urgent est enregistrée avec lui (visum#137) : `message show`, `wakeup show` et `context message` la montrent dans `follow_rule`, `to-handle --why` dans `rule`. Un message collecté avant n'en a pas.

  **Une réunion qu'un autre déplace ou annule** (visum#167) devient un message qui donne l'ancienne et la nouvelle heure. Sans règle, ou avec une règle `follow`, elle réveille l'agent comme un message entrant quand l'ancienne ou la nouvelle heure tombe dans les 7 prochains jours (réglage `meeting_change_days`) ; plus loin, le prochain point de reprise la montre (`to_handle`, cause `meeting_change`). Rien n'est dit d'un changement fait par le titulaire ou l'agent, d'une réunion passée, d'une réunion que le titulaire a refusée, ni d'une modification qui ne touche pas l'heure ; un changement de toute une série donne un seul message. Tout autre changement d'agenda ne devient un message que si une règle lui donne le niveau `urgent` ou `checkpoint` (règle `event_change`, ou règle sur son organisateur) ; une règle l'emporte toujours, et `watch` ou `mute` fait taire une réunion déplacée. Une réunion à venir connue, qu'une lecture complète de l'agenda ne montre plus, est relue par son id (lecture seule, 10 par passe, une fois par jour chacune) : elle revient avec une autre heure (déplacée), annulée (« n'est plus à l'agenda »), ou reste introuvable (notée retirée, rien n'est dit).

  `follow list [--all]`, `follow set --person|--event-change|--conversation|--domain|--team|--topic|--account|--source-type X --level L --approval "..."` (un seul axe ; une règle active sur la même cible est remplacée) et `follow remove ID… --approval "..."` ; écrire une règle exige la parole du titulaire. La migration 30 a recopié les règles d'urgence dans `follow_rule` (`personne` → `sender`, `mot` → `keyword`, `changement` → `event_change` ; `reveil_immediat` → `urgent`, `point_suivant` → `checkpoint`, `ignorer` → `mute`), closes comprises, avec leur parole et leur validité ; `regle_urgence` reste en lecture seule pour l'historique (des déclencheurs refusent toute écriture). Aucune règle ne lit le texte d'un message (visum#119) : la migration 32 a clos les règles par mot encore actives (axe `keyword`) ; `follow list --all` les montre toujours, rien ne les évalue. Les commandes `urgency` ont été retirées (visum#123) : utiliser `follow list|set|remove`. Les règles de mode d'envoi (ce que l'agent peut envoyer) et le mode réactif temporaire ne changent pas.
  `follow set --rule '{"when":{…},"unless":[{…}],"level":"…","priority":N}'` prend une règle typée (noms ou identifiants, `--priority N` si elle n'est pas dans la règle) ; les options d'axe restent le raccourci d'une règle à un fait. `follow priority <id> <N|none> --approval "…"` pose ou efface une priorité. `follow list` montre les règles actives dans leur ordre effectif, chacune avec `priority` et son texte d'une ligne `text` ; `to-handle --why` ajoute à `rule` les clés `text`, `priority`, `matched`, `outranked` et `excluded` (en mode texte, une ligne `explanation`). Confirmer une règle au titulaire avant de la poser.
  `follow set … --key ID` pose la règle d'une clé cliente (accord du titulaire, comme pour toute règle ; une clé limitée n'en pose aucune). Pour cette clé, ses listes et ses réveils, ses règles passent avant toutes les règles communes, `urgent` et priorités comprises ; le chemin principal ne lit que les règles communes. La clé ne prend au chemin principal que ce que ses règles la font réveiller : un message qu'elle rend muet, surveille ou abaisse sous le réveil reste au chemin principal, et le point principal compte ce que tous les agents qui comptent cette conversation rendent muet ou surveillent. `follow list` ne montre à une clé d'agent que les règles communes et les siennes.
  `follow test --rule '<json>' [--priority N] [--since 30d]` essaie une règle sans la poser, en lecture seule et sans parole du titulaire : sur les messages écrits par d'autres pendant la période (agenda et notes à part), `messages`, `decided` (par la règle proposée), `decided_human`, `changes` (`from`, `to`, `count`, jusqu'à 20 `message_ids`, les plus récents d'abord) et `replaces`.
  tel filtre, ajoutent `partial_reading`, une ligne, quand la même personne a un échange plus récent hors du filtre
  (« échange plus récent avec X dans one_on_one_chat (…) hors de ce filtre : voir `exchanges --person X` »). La lecture
  filtrée n'est pas refusée.
- **Réponses de réunion (`message.meeting_response`, migration 29)** : le connecteur Microsoft 365 marque à la collecte un
  élément de type `eventMessageResponse` (`accepted`, `declined`, `tentative`, ou `unknown` quand Graph n'en donne pas la
  nature) ; une réponse nue ne reçoit aucune urgence et ne réveille pas. Un mail collecté avant la colonne se reconnaît à
  son préfixe d'objet (celui d'Outlook, anglais ou français : `Accepted:`, `Declined:`, `Tentative:`, `Accepté :`,
  `Refusé :`, `Provisoire :`) et à son corps vide, sans rappeler le fournisseur.
- **Expéditeur connu** : le titulaire ou l'agent lui a écrit au moins une fois (réponse dans un chat à deux avec lui, mail du
  titulaire où il est en to/cc, ou réponse dans une discussion après un de ses messages) ; une seule requête par appel.
- **`to-handle` par conversation** (visum#25, `internal/core/messages_conversations.go`, pur) : la liste commune regroupée par conversation,
  une entrée chacune. Une conversation prend l'état le plus fort de ses messages ouverts (`to_handle`, `to_validate`,
  `to_confirm`, `to_read`, puis les masqués) et va dans une section : `to_handle` (à traiter ou à valider),
  `first_contacts` (tout message à traiter y vient d'un expéditeur avec qui le titulaire n'a jamais échangé), `to_confirm`,
  `to_read` ; `--all` ajoute `informational` et `handled`. Dans une section : le plus urgent d'abord, puis le message en
  attente le plus ancien. Au plus `--limit` (50) par section.
- **Une entrée** : `conversation`, `title`, `channel_type`, `state`, `cause`, `messages` (nombre), `ids`,
  `last_received_local`, `urgency`, `first_contact`, plus `to_validate` (ids), `covered_by` (la dernière réponse à lire, avec
  `show`, la commande qui la lit, et `command`, celle qui tranche) et `to_confirm`
  (ids des messages à confirmer d'une conversation rangée dans une section plus forte : c'est toujours à l'agent de
  trancher). Les données portent aussi `total` (conversations à traiter, premiers contacts compris), `conversations`
  (nombre par section), `states` (comptes de messages), `hidden` et
  `cases` : une ligne par dossier actif à regarder (visum#28) : qui attend le titulaire, dont l'échéance est passée, ou
  avec un nouveau message dans sa discussion (`reasons` : `waiting_owner`, `due`, `new_messages` ; `new_messages` donne
  aussi le compte), avec son échéance en jours ouvrés (`working_days_left`, négatif en retard). Hors `--json`, la commande affiche son propre écran (une ligne de résumé, puis
  les sections) ; `--messages`, `--why` et `--checkpoint` gardent le rendu clé/valeur.
- **`to-handle --awaiting-reply`** : les conversations dont le dernier message est du titulaire ou de l'assistant
  (`last_word` : `owner` ou `assistant`, avec le `mode` de l'envoi s'il est tracé), dernier mot dans les 30 derniers jours
  (`--since DATE` pour changer), le plus ancien d'abord, puis les dossiers en attente d'un tiers (`waiting_third_party`).
  La colonne relance est l'échéance du dossier auquel la conversation appartient, la seule relance stockée aujourd'hui ;
  une relance propre viendra avec #30. Les chats de notes et l'agenda sont écartés.
- **`to-handle --messages`** : l'ancienne vue, une ligne par message (`messages`, `to_confirm`, `to_read`), chacun avec
  `state`, `cause` et `covered_by`. `--why ID…` explique l'état de n'importe quel message, ouvert ou non.
- **Classe de la source** (#27) : `other` d'un expéditeur inconnu -> un premier contact au prochain point (cause
  `first_contact`) ; elle ne masque jamais un message.
- **Entrée réservée**, vide tant que son lot n'est pas livré : le niveau de suivi (`watch` -> `to_read`, `mute` ->
  `informational`, #26).

### Classe de la source (`message.source_class`)

Comment la source a classé un mail, posé une fois à la collecte et jamais modifié : `other` pour un onglet Gmail autre que
Principale (Promotions, Réseaux sociaux, Notifications, Forums) ou un `inferenceClassification` Microsoft 365 à `other` ;
`primary` sinon ; `NULL` quand la source n'en a pas (chats, IMAP) et pour les mails collectés avant la migration 28.

- **Contrat des connecteurs** : un Message collecté peut porter `classe_source` (`primary` | `other` | absent) ; un
  connecteur qui sait la relire expose `lire_classe_source(ref)`, en lecture seule. `message show` rend `source_class`.
- **Rattrapage** : `message refetch-source-class [--account SLUG] [--since DATE] [--limit N] [--apply]`, qui couvre par
  défaut tous les comptes configurés dont le connecteur expose `lire_classe_source` (ou un seul avec `--account SLUG`),
  en lecture seule chez le fournisseur (Gmail `format=minimal`, libellés seuls ; Microsoft 365
  `$select=inferenceClassification`), cadencé comme `mail refetch-bodies` ; à sec par défaut, `--apply` sauvegarde
  d'abord la base et n'écrit que dans les lignes encore à `NULL`. Sortie : totaux et comptes par compte (`by_account`),
  comptes sautés avec leur raison (`skipped`), et ids, jamais de texte de message.

## Mise en forme d'un message Teams

- Teams rend le **même Markdown simple que les mails** : `**gras**`, `*italique*`, listes `- `, `[texte](https://…)` (http, https, mailto
  seulement), un retour à la ligne par ligne, une ligne vide = une ligne d'espace. Tout est échappé : aucun HTML libre ne passe.
- **Messages longs mis en forme** : titres `#`, `##`, `###` (`<h1>`..`<h3>` ; `####` et plus en `<h3>`), tableaux
  (`| a | b |` suivi de `|---|---|` : `<table>`, première ligne en en-tête), citations `> ` (leur contenu converti de même, titres
  compris), filet `---` (`<hr>`), listes imbriquées (2 espaces par niveau). Ces blocs absorbent les lignes vides qui les touchent.
  Rendu Teams de ces balises **non encore constaté au réel** (à la première recette).
- **Ce qui reste du texte** : les listes numérotées `1.`, le code. Pas d'interligne en trop autour d'une liste ou d'un bloc.
- **Taille** : Teams refuse un message au-delà d'**environ 28 Ko** (limite approximative, tout le corps HTML compte : « Request Entity
  Too Large »). L'outil mesure le HTML qui partira (`html_size_bytes`, marque comprise) : au-delà de 28 000 octets, refus
  `message_too_long` dès `preflight confirm` et à `send` (rien n'est tronqué : découper en plusieurs messages) ; au-delà de
  24 000, un avertissement. Ordre de grandeur : un texte de 17 335 octets (titres, 3 tableaux, listes imbriquées) fait 21 067 octets
  de HTML marqué.
- **Voir avant d'envoyer** : `preflight confirm` rend `html_teams` et `send --dry-run` rend `html_teams` (le HTML exact, marque comprise). `preflight confirm` rend aussi ce HTML sous la clé `html` ; `html_teams`, l'ancien nom, a la même valeur et sera retiré à la prochaine version majeure (`send --dry-run` ne rend que `html_teams`).

## Mails

**Règle** : sur proposition validée par le titulaire (ou sa parole, `--approval`) **l'outil écrit à qui il faut** ;
seul le **mode automatique** garde ses limites (aucun mandat n'ouvre l'envoi automatique d'un mail : la matrice dit `never`
pour un mail non validé, et un mode `auto` est refusé `auto_mail_forbidden`). L'ancien `send --subject` (mail au titulaire seul) continue
de marcher pour le titulaire ; pour tout autre destinataire il renvoie `mail_without_owner` et oriente vers `visum mail …`.

| Opération | Appel Graph (par la `authorization` du pre-flight) |
|---|---|
| `forward` (mail reçu + texte d'introduction, pièces d'origine reprises par Graph) | `POST /me/messages/{id}/createForward` -> `POST /me/messages/{brouillon}/attachments` (pièces locales) -> relecture -> `POST …/send` |
| `reply` (destinataires explicites, copie, objet modifiable) | `POST /me/messages/{id}/createReply` (jamais `createReplyAll`) -> pièces -> relecture -> `send` |
| `create` (nouveau mail) | `POST /me/messages` (brouillon HTML) -> pièces -> relecture -> `send` |

**Prudence extrême sur les destinataires** :
- seuls les `to` / `cc` / `bcc` **déclarés au pre-flight** reçoivent le mail ; ceux du mail d'origine ne sont JAMAIS repris ;
  `toRecipients`, `ccRecipients` ET `bccRecipients` sont posés explicitement (`bcc` vide sauf `--bcc`, jamais hérité d'un mail
  auquel on répond ou qu'on transfère) ; une réponse sans `--to` va à l'expéditeur d'origine seul ; l'adresse du titulaire n'est
  jamais ajoutée en copie ni en copie cachée, et une adresse déjà en `to` ou `cc` est retirée de la copie cachée ;
- `--to` / `--cc` / `--bcc` : une adresse, ou une personne (son identité mail ; sans adresse connue c'est une erreur, jamais
  devinée) ;
- la copie cachée est scellée comme le reste (objet, to/cc, pièces) : ajoutée, retirée ou changée après la confirmation, l'envoi est
  refusé (`preflight_recipients_different`) ; elle passe la même liste noire, les mêmes alertes de domaine, les mêmes règles de
  mode et la même qualification que `--to` et `--cc` ; Microsoft 365 (`bccRecipients`), Gmail (en-tête `Bcc` du brouillon) et
  IMAP (enveloppe SMTP seulement, jamais dans le mail remis) la savent ; tout autre connecteur la refuse (`blind_copy`) ;
- le pre-flight affiche la liste EXACTE (`mail.partiront_a`) ; un destinataire **hors du domaine du titulaire** est un avertissement
  (`recipient_warnings`), pas un blocage ; la liste noire `[mail] never_write` (assistant.ini, adresses ou domaines,
  vide par défaut) est un refus dur (`recipient_forbidden`) au pre-flight, à la confirmation, à l'envoi et dans le connecteur ;
- **le brouillon Graph est relu avant `send`** (destinataires, puis pièces) et comparé à la déclaration (adresses normalisées, casse
  ignorée) : tout écart (en trop, en moins, copie cachée) ou relecture impossible = AUCUN envoi, brouillon supprimé, réservation
  libérée, refus `recipients_mismatch` (les deux listes) ou `attachments_mismatch`.

**Liaison à la confirmation** : `preflight confirm` lie le texte, l'objet (`--subject`, modifiable y compris sur une réponse),
les listes to/cc et les pièces (nom, taille, sha256 relu à cet instant) ; changer l'un d'eux ensuite est refusé
(`preflight_text_different`, `preflight_subject_different`, `preflight_recipients_different`, `preflight_attachments_different`, y compris
un fichier dont le contenu change à chemin identique). Texte en **Markdown simple** (paragraphes, listes `- `, `**gras**`, `*italique*`,
`[texte](http…)`), converti en HTML échappé (`<script>` neutralisé, seuls http, https et mailto font un lien). **Marque : jamais sur un mail** : le mode est toujours `ninja`, quelle que soit la règle ou le mandat ; la marque « 🤖 Assistant »
ne vaut que pour Teams. Seule la marque change, le mode d'envoi reste celui de la matrice ; `computed_mark` le dit.

**Images dans le corps** (visum#77, Microsoft 365 et Gmail ; Teams : voir plus bas) : un repère `[image: graphe.png]` dans le texte, et
`--inline graphe.png=/chemin/du/graphe.png` (répétable) à `preflight open` (ou `preflight confirm`) et à la commande `mail`. Le corps part
en HTML, le repère remplacé par `<img src="cid:…">`. Microsoft 365 : une `fileAttachment` en ligne (`isInline`, `contentId`) sur le même
brouillon, relu avant l'envoi. Gmail : une partie `multipart/related` (le HTML et l'image, `Content-ID`, disposition `inline`), relue dans le
brouillon. **Refus avant tout appel** (`inline_image_refused`) : un repère sans son `--inline`, un `--inline` sans son repère, un `NOM=CHEMIN` mal
formé, un nom donné deux fois. **PNG, JPEG et GIF seulement**, reconnus à leurs premiers octets (pas à l'extension), **3 Mo au plus par
image** ; les contrôles de chemin des pièces jointes s'appliquent aussi. Un autre connecteur refuse une image dans le corps. **Scellé** : la
confirmation lie chaque image (nom, taille, sha256, `cid`) dans `mail_sha256`, à côté de l'empreinte du texte ; une image changée après
validation est refusée à l'envoi. Sans image, l'empreinte est celle d'avant. Le pre-flight montre `inline_images` (`name`, `size`, `mime`,
`sha256`, `cid`) à côté des `attachments` ; `--dry-run` les montre dans les appels prévus.

**Images dans un message Teams** (visum#113, Microsoft 365) : le même repère `[image: graphe.png]` et `--inline graphe.png=/chemin/du/graphe.png`
(répétable), à `preflight open --action message` (ou `preflight confirm`) et à `send` (chat à deux, chat de groupe, réponse à un message,
premier message par `--person`). Graph : le corps du message est en HTML et chaque image part dans `hostedContents` du même
`POST /chats/{id}/messages` (`@microsoft.graph.temporaryId` `1`, `2`…, `contentBytes` en base64, `contentType`), appelée au repère par
`<img src="../hostedContents/N/$value">`. Pas de OneDrive. **Mêmes contrôles qu'un mail** : refus avant tout appel (`inline_image_refused`) d'un
repère sans son `--inline` ou l'inverse ; PNG, JPEG et GIF seulement, à leurs premiers octets, 3 Mo au plus chacune ; les contrôles de chemin
des pièces jointes s'appliquent. Un autre connecteur que Microsoft 365 refuse une image dans un message Teams. **Scellé** : `preflight confirm`
relit chaque image et lie son nom, sa taille et son sha256 à la confirmation (colonne `pieces_jointes`) ; à `send`, une image ajoutée, retirée
ou changée est refusée (`preflight_attachments_different`). Le contrôle du contenu (#110) ne signale jamais le repère. **Après l'envoi** : le message
posté est relu (`GET /chats/{id}/messages/{id}/hostedContents`). Moins d'images hébergées que déclarées, ou une relecture impossible, donne un
avertissement et `inline_images_check` (`declared`, `hosted`, `gap`) dans le résultat ; le message n'est jamais renvoyé.

**Pièces jointes** (`--attach`, répétable) : fichier régulier existant (ni lien symbolique, ni répertoire). Jusqu'à 3 Mo,
`fileAttachment` en un POST ; **au-delà, session d'envoi Graph** comme Outlook (`createUploadSession` sur le brouillon, puis `PUT` de
morceaux de ~3,9 Mo vers l'`uploadUrl`, sans jeton, sans reprise : un échec supprime le brouillon, rien ne part). Limites : 150 Mo par
pièce (Graph) et 150 Mo au total, au-delà refus « à joindre à la main » ; **avertissement** (pas un refus) au pre-flight et à `--dry-run`
(`avertissement_pieces`) au-delà de 20 Mo au total, car la limite d'envoi du tenant (souvent 25 à 35 Mo) ou la boîte du destinataire peut
refuser le mail. Garde-fous inchangés : sha256 lié à la confirmation, brouillon relu (noms, tailles) avant l'envoi, aucun envoi sur écart ;
refus dur
`attachment_forbidden` sous `~/.config`, `~/.ssh`, `~/.gnupg`, `~/.local/state/m365*`, `~/.local/state/assistant`, pour un nom évoquant un secret
(`token`, `.env`, `id_rsa`, `*.key`, `*.pem`, `credentials`…) et pour les extensions de `[mail] forbidden_extensions` (exécutables). Une archive
chiffrée n'est pas détectée.

**Autorisation et envoi unique** : `--proposal ID` (décidée par le titulaire) OU `--approval "…"` (déclarée par défaut ; avec `[approval] verify`, `"fil N msg M"` / `"notes ID"` vérifiée, au fil du titulaire ;
jamais réutilisée pour un autre mail). Une proposition ne couvre que la réponse validée : son texte, à l'expéditeur seul, sans autre objet ni
pièce ; tout autre mail exige `--approval`. Une réponse à plusieurs qui engage le titulaire prend **les deux** : `mail reply --message N
--proposal ID --approval "…" --preflight PF-N`. La proposition acceptée lie le texte exact et le mail d'origine, et lève
`commitment_without_mandate` ; l'accord couvre ce qu'elle ne montre pas (autres destinataires, copie, objet, pièces), que le pre-flight confirmé
lie. Avec `[approval] verify = none`, une même parole peut servir aux deux ; avec `notes` ou `bridge`, il faut un second message du titulaire. Un autre texte, un autre mail ou une parole déjà utilisée ailleurs restent refusés. Seul `reply` prend les deux. Réservation en base AVANT l'écriture (`envoi.type='mail'`, `mail_key` : opération, message,
destinataires ; index unique tant que l'envoi n'est pas résolu) : un échec CERTAIN avant `send` la libère (brouillon supprimé) ; un échec ou
délai sur `send` est INCERTAIN (brouillon conservé, réservation bloquante : `delivery uncertain` / `delivery resolve`, après vérification dans Outlook).
Traces : ligne `send`, statut `sent` du message d'origine, `ecritures.log` (`mail-transfert`, `mail-reponse`, `mail-nouveau`, sans contenu).
`--dry-run` n'écrit rien : opération, destinataires, alertes de domaine, objet final, corps HTML, pièces locales et d'origine, brouillon attendu,
comparaison attendue, appels Graph prévus et refus.

## Marque dans la boîte

Coupée par défaut (`setting set marking 1 --approval "…"`). Elle montre, dans la boîte même du titulaire, ce qu'un humain doit voir, même quand l'agent ne tourne pas. Une marque est une écriture chez le fournisseur.

- **Quels connecteurs** : le descripteur du connecteur déclare `marks` (`flag` ou `star`), vide quand il ne sait pas marquer ; le registre refuse un connecteur dont `Capabilities()`, le descripteur et le port `ConnectorMarks` ne s'accordent pas. Un connecteur qui n'en déclare aucune n'est jamais sollicité. `m365` déclare `flag` (couvert par `Mail.ReadWrite`, déjà demandé à la connexion ; un drapeau que le titulaire a terminé compte comme le sien) ; `imap` déclare `flag` (`\Flagged`, avec un `SELECT` en écriture pour ce seul `STORE`) ; `gmail` déclare `star` (demande `gmail.modify`, réclamé à la connexion seulement une fois le marquage activé : le titulaire se reconnecte une fois, les mails attendent d'ici là) ; le connecteur d'essai `demo` déclare `flag` (enregistrée localement, rien ne sort) ; les connecteurs de discussion n'en déclarent aucune.
- **Ce que le code marque seul** : après les passes de `collect`, chaque mail collecté **depuis l'activation** que le tri laisse à un humain (`to_handle` ou `to_validate`). Un mail déjà marqué par le titulaire à la collecte, ou qui a déjà un enregistrement de marque, est laissé tel quel. Le rapport porte `marks` (`marked`, `held`, `failed`, `uncertain`).
- **Barrière** : le coupe-circuit (`auto suspend`) et le plafond horaire de la ligne que le code écrit au titulaire (`[notification] hourly_cap`, compté à part) retiennent les marques du code ; un mail retenu reste en attente et sera marqué par une passe suivante. `message mark` repose sur sa propre parole et n'est pas retenue par eux.
- **Jamais rejouée** : une écriture échouée de façon certaine est enregistrée `failed` et le code ne la retente pas (`message mark` le peut, sur une nouvelle parole) ; une écriture peut-être partie est enregistrée `uncertain` et rien ne la retente. Une connexion morte n'enregistre rien : le mail reste en attente.
- **Seules ses propres marques sont retirées** : le connecteur lit la marque en place avant d'écrire ; une marque trouvée est enregistrée `owner` et `message mark ID --remove` la refuse (`mark_not_set_by_visum`, code 3).
- **Une marque posée par Visum n'est pas le drapeau du titulaire** : relire le mail (`collect`, `message refetch-mail-fields`) ne l'enregistre jamais comme `flagged` ; une règle de suivi sur `flagged` ne répond qu'au titulaire.
- **Journal** : chaque marque partie écrit une ligne dans `ecritures.log`, de genre `<connector>-mark` (`-incertain` quand on ne sait pas), sans contenu du mail.
- **État** : `welcome` et `state` portent `marking` (`enabled`, `pending`, `failed`, `uncertain`).

## Champs typés d'un courriel

À la collecte, Visum lit un ensemble fixe d'en-têtes de chaque courriel dans des champs typés. `message show` (et l'outil MCP `message_show`) les rend sous `mail_fields` ; un courriel rangé sans eux n'a pas de `mail_fields`. Ce sont aussi des faits de règle de suivi.

| Champ | Valeurs |
|---|---|
| `mail_kind` | `ordinary`, `invitation`, `delivery_report`, `read_report`, `auto_reply`, `absent` |
| `auto_submitted` | `no`, `auto_generated`, `auto_replied`, `other`, `absent` |
| `precedence` | `bulk`, `list`, `junk`, `other`, `absent` |
| `list_id` | l'identifiant de `List-Id`, ou `null` |
| `unsubscribe` | `none`, `link`, `one_click`, `absent` |
| `importance` | `low`, `normal`, `high`, `other`, `absent` |
| `read_receipt_requested` | booléen |
| `notification_reason` | pourquoi une forge de code a envoyé le courriel (`review_requested`, `mentioned`, `ci_activity`, …), `other`, `absent` |
| `dmarc` | le verdict du fournisseur du titulaire : `pass`, `fail`, `none`, `absent` |
| `flagged` | le drapeau du titulaire, tel que lu à la collecte |
| `addresses` | les adresses `sender`, `reply_to` et `bcc` ; `bcc` seulement sur la copie envoyée par le titulaire |

**Ce que l'expéditeur pose** (tous les champs sauf `dmarc`, `flagged` et `addresses`) n'est lu que si `dmarc` vaut `pass` ; une invitation reste une invitation dans tous les cas. Sinon le champ vaut `absent`, `null` ou `false`, et `ignored` nomme les champs que le courriel porte et qui n'ont pas été lus, avec une `note`.

| Fournisseur | Lu depuis | `dmarc` | `flagged` |
|---|---|---|---|
| Gmail | les en-têtes | l'`Authentication-Results` qu'écrit Google | étoile |
| Microsoft 365 | les en-têtes ; importance, accusé de lecture, adresses et drapeau depuis les champs de Graph | `absent` tant que non vérifié sur un tenant de test : ce que pose l'expéditeur est ignoré | drapeau de suivi |
| IMAP | les en-têtes | l'`Authentication-Results` du serveur nommé par `IMAP_AUTHSERV_ID` ; `absent` sans ce réglage : ce que pose l'expéditeur est ignoré | `\Flagged` |

**Jamais conservés** : les en-têtes bruts, les URL de désabonnement. Aucun champ n'est lu dans l'objet ni dans le corps.

## Les lectures à la source couvrent tous les comptes actifs (#646)

`agenda list --read-source`, `mail search`, `mail refetch-bodies` et `collection history` lisent tous les comptes actifs dont le connecteur a la capacité ; les autres sont ignorés, et la commande n'est refusée que si aucun ne l'a. `--space`, `--category` et `--tool` gardent tous les comptes qui correspondent ; `--account` et `--connector` en désignent un. Un compte en échec donne un avertissement qui le nomme, les autres sont lus ; la commande n'échoue que si tous ont échoué. Une base d'essai ne lit que le connecteur de démonstration. Les écritures et `preflight open` passent toujours par un seul compte.

- `mail search` : proposé par Microsoft 365 (`$search` sur `/me/messages`, `bodyPreview` seul, brouillons/indésirables/corbeille écartés, repli sur les mails récents si vide), Gmail et IMAP. Chaque résultat porte `account` et `connector` ; les résultats sont fusionnés du plus récent au plus ancien et `--max` borne la liste fusionnée. La réponse liste les comptes lus (`accounts`) ; son `connector` est nul quand ils diffèrent.
- `agenda list --read-source` : les événements de chaque compte sont enregistrés à son nom, avec un avertissement par compte qui donne le nombre ; chaque ligne d'`agenda list` nomme son `account`.
- `mail refetch-bodies` : `--limit` vaut par compte ; `by_account` donne les comptes de chacun.
- `collection history` : avec un seul compte capable, le rapport le nomme (`account`) ; avec plusieurs, `accounts`, `by_account` et `errors`, comme `collect`. `--budget-seconds` vaut pour toute la commande. Les curseurs de reprise du premier compte configuré d'un fournisseur gardent leur clé ; les autres comptes ont les leurs, deux boîtes ne se sautent donc jamais.

## Rattrapage historique et inventaire

Décision du titulaire : un **inventaire complet** de ses interlocuteurs ; l'assistant ne choisit plus seul qui est important.

- `visum collection history` verse en base 120 jours (`--days`) de messages Teams (1-à-1, groupes, réunions) et de mails
  **reçus** (`/me/messages`, tous dossiers) et **envoyés** (`/me/mailFolders/sentitems/messages`), **en lecture seule** de
  Microsoft 365 (que des GET). Chaque message est `closed` (raison « historique »), avec `sender` décidé comme à la collecte
  (`ecritures.log`, `send`), texte complet, liens, et **jamais de réveil** ni de ligne `passe`. Les inconnus sont créés
  « à qualifier » avec leurs identités par les règles de rattachement de la collecte (jamais par le nom : un homonyme
  à l'adresse inconnue devient une personne distincte, avec une suggestion à trancher). **Le titulaire n'est
  jamais reconnu par son nom** (id AAD de `/me`, adresses du compte, `personne.est_titulaire`) : un homonyme (un parent du
  même nom) est un interlocuteur.
- **Reprenable, rejouable, borné** : un curseur par source dans `curseur` (système `history`, clés `chat:<ref>`,
  `mails:recus`, `mails:envoyes`), écrit dans la même transaction que la page qu'il décrit ; insertion idempotente
  (`ref_message` UNIQUE). `--resume` repart des curseurs (sans lui : on repart du haut, rien n'est dupliqué) ;
  `--budget-seconds N` s'arrête proprement entre deux appels (`stop: budget`, `finished: false`) ; un 429 déjà rejoué par la
  couche Graph (`Retry-After`) est retenté une fois après 30 s, puis l'exécution s'arrête (`stop: limite_429`) ; un chat en
  403 est compté à part (`unreadable_403`, curseur `unreadable`) et un échec sur un chat n'arrête pas les autres ; une pause de
  0,25 s sépare deux appels (lancer sous `nice`). Les chats dont le dernier message est antérieur à la fenêtre ne sont pas lus
  (`outside_window`). Ordre : chats (les plus récents d'abord), puis mails. `--dry-run` lit et compte sans rien écrire.
  `--state` rend les sources par état. Sortie JSON : **des comptes seulement** ; `--progress` ajoute une ligne de comptes
  sur stderr toutes les 30 s (arrière-plan : `nice -n 10 visum collection history --resume --budget-seconds 3000 --progress --json`).
  Verrou propre (`<base>.historique.lock`) : un seul rattrapage à la fois, sans bloquer la collecte de 5 minutes.
- **Ce qui est arrivé depuis la dernière passe est laissé à la collecte** (`left_to_collection`) : versé ici, il serait clos
  sans jamais réveiller. `--until DATE` limite aux messages reçus strictement avant cette date (mêmes règles que `--before`) ;
  une telle exécution a ses propres curseurs de reprise.
- **Destinataires** : les mails (reçus et envoyés, y compris à la collecte courante, champ `recipients` du format normalisé)
  enregistrent leurs destinataires `to` / `cc` dans `message_recipient` ; pour un mail **du titulaire**, les destinataires
  inconnus sont créés « à qualifier » (pas pour un mail reçu : on ne crée pas une personne par adresse en copie). Pour un chat,
  le destinataire se déduit de `channel_member` (1-à-1 : l'autre membre ; groupe : les membres, comptés à part en `sent_groups`).
  Pièces des mails : `has_attachments` seulement (pas d'appel par mail), sans lignes `attachment` (images collées comprises) ;
  les images collées des chats relus, elles, s'enregistrent comme à la collecte.
- **`person inventory`** : les messages `assistant` / `assistant_presumed` ne comptent pas comme du titulaire. `card` = a des faits
  en cours ou une confiance déjà qualifiée ; `style` = `style resolve` (`valid` / `not_validated` / `none`), `own_style` =
  la ligne validée porte sur cette personne ou un de ses groupes (un style par défaut valable pour tous ne suffit pas : statut
  `style_non_valide`) ; `presented_to_owner` = une règle, un style validé, une confiance dite par le titulaire, une réponse du titulaire
  à une proposition ou une parole le concerne (sinon `jamais présentée`).
- **`last_interaction`** (`v_derniere_interaction`, pre-flight, `person show`) : la vue compte les messages **dont la
  personne est l'auteur**, chats compris (vérifié), mais l'amorçage n'a versé que le DERNIER message de chaque chat : tant que le
  rattrapage n'a pas tourné, la dernière interaction est sous-estimée (au mieux le dernier message du chat) ; et un message du
  titulaire à la personne ne compte pas comme une interaction (il n'est pas de la personne).

## La base

`~/.local/state/assistant/assistant.db` (SQLite, WAL, **0600**, hors dépôt ; chemins par système :
[PLATEFORMES.md](PLATEFORMES.md)) : tables historisées (`history`, versions `valide_du/valide_au`, journaux d'états), FTS5 sur
les messages ; schéma et chaîne unique de migrations (`internal/store/schema.go`, `migration_registry.go`), appliquée seule à la première ouverture
par une nouvelle version. La mémoire se tient par la CLI. Le texte des messages est gardé sans limite de durée.
Config sans secret : `~/.config/assistant/assistant.ini` (défauts dans `internal/core/config.go`). Jetons et réglages des
connecteurs (Microsoft 365, Gmail, IMAP) : table `secret` de la base, posés par `visum connection` et
`visum connection --settings`, jamais affichés, emportés par `visum backup` ; d'anciens fichiers `app.env` / `token.json`
sont versés en base à la première commande et renommés `*.migre`. **Aucun défaut n'est propre à un titulaire** : `[bridge] cmd` (l'exécutable du pont de contrôle, `ChannelBridge`),
`owner_channel` (fil du titulaire : comptes rendus, paroles) et `owner_author` (son handle dans le pont) se posent dans
`assistant.ini` ; absents, ce qui en a besoin (réveil, parole, compte rendu) est refusé (`config_invalid`, code 2), une seule
erreur nommant toutes les clés manquantes. Ces réglages `[bridge]` ne sont exigés qu'en `[notification] mode = bridge` ou
`[approval] verify = bridge` (`verify` vaut `none` par défaut ; voir ci-dessous). `visum help bridge` en donne le bloc complet et le contrat JSON.
Une section ou une clé d'`assistant.ini` que Visum ne lit pas est signalée par un avertissement (jamais un refus), avec la clé
probablement voulue (`command` → `wakeup_command`) ; `welcome` et `state` le portent dans `warnings`. `visum setting list` montre les réglages personnels avec leur valeur et leur origine.

## Notification : avec ou sans pont de contrôle

Par où l'assistant prévient l'agent (réveil) et le titulaire (compte rendu d'un envoi
automatique) : `internal/connectors/notifier/`, réglé dans `assistant.ini`.

```ini
[notification]
mode = command           ; command | bridge | notes | none (absent : notes avec un compte Microsoft 365, none sinon)
wakeup_command =       ; mode commande : programme et arguments, découpés comme un shell mais SANS shell
timeout_s = 30            ; mode commande : délai maximum de la commande de réveil (sans effet avec detach = 1)
detach = 0              ; mode commande : 1 lance la commande sans l'attendre, une seule à la fois (`visum help wake`)
hourly_cap = 20      ; modes notes et commande : écritures au plus par heure dans le chat de notes
```

| Geste | `bridge` | `notes` (compte Microsoft 365 seulement) | `command` (détaché, recommandé) |
|---|---|---|---|
| Réveil de l'agent (collecte) | action `wake` du pont | une ligne « 🤖 Assistant » dans le chat de notes | `wakeup_command … "<ligne de réveil>"` |
| Proposition (`propose`) | aucune carte posée (`bridge: null`) : l'agent demande au titulaire sur son propre canal puis consigne la réponse avec `proposal decide` | idem | idem |
| Compte rendu d'un envoi automatique | action `post` du pont, au fil du titulaire | dans le chat de notes | relayé dans la réponse de l'envoi (`report.relay: true`, `report.text`) ; aucun chat n'est tenté |
| Parole du titulaire | « fil N msg M » ou « notes <id> » | « notes <id> » seulement ; « fil N msg M » refusé (`approval_outside_mode`) | « notes <id> » seulement |
| `route`, `repo …`, `routing coverage`, `topic repo` | disponibles | disponibles | disponibles |
| Réglages `[bridge]` | exigés | non exigés | non exigés |

En mode `bridge`, le contrat JSON du pont est décrit dans [`docs/guides/TRIGGERS.md`](../guides/TRIGGERS.md) ([FR](DECLENCHEMENT.md)) ;
la porte du chat de notes y est inatteignable. Aucun mode ne fait poster de carte de proposition par le code : sans pont, l'agent demande au titulaire sur son propre canal et consigne la réponse avec `proposal decide`. Avec `[approval] verify = none` (défaut), l'accord est déclaré et enregistré tel quel ; la vérification par « notes <id> » (parole postérieure à la proposition, dans le chat de notes) ne vaut que pour un compte Microsoft 365. En mode `none`, rien ne réveille l'agent, et les comptes rendus sont relayés comme en `command`. La commande de réveil reçoit la ligne
(« réveil N : motif », 200 caractères au plus) en dernier argument, sa sortie est notée dans `reveil.notify_detail`.

**La seule écriture que le code fait seul** (sans agent) : `notification.ecrire_notes`, dans les modes sans pont de contrôle. Elle
est sûre parce que :
- **un seul canal, celui de soi-même** : le chat de notes du titulaire (type `notes`, référence exacte, la première de
  `[collect] notes_chats`), qu'il est seul à lire ; aucun autre canal n'est atteignable ;
- **toujours marquée « 🤖 Assistant »** : c'est aussi la garde anti-boucle, la collecte relit ce message comme l'assistant
  (ni parole, ni réveil `owner`), doublée par l'id Graph gardé dans `send` ;
- **même chemin que tout envoi** : pre-flight créé et confirmé par le code (`par='code'`, engagement `no`, consommé
  aussitôt), autorisation exigée par le connecteur, `ecritures.log` (« notification … (code) ; PF-N »), ligne `send`
  (mode `auto`, sans message ni proposition ; hors des comptes rendus, comme tout le chat de notes) ;
- **interrupteur** : `visum auto suspend` l'arrête ; rien ne part et le retour est tracé (`reveil.notify_detail`) ;
- **plafond** (`hourly_cap`, 20 par défaut) : au-delà, la notification est retenue (retour « retenu : plafond… »,
  le réveil reste en base et sera re-signé) ; la notification suivante dit en une ligne de tête combien sont retenues.
Un échec certain (refus 4xx) annule le pre-flight et ne garde rien ; un échec incertain garde la réservation
(`delivery resolve`), comme pour tout envoi.

**Copie d'essai** (`visum backup --without-secrets`) : `visum-trial-AAAAMMJJ-HHMM.db` dans `essais/` à côté de la base (ou `--dir`), hors rotation (`--keep` est refusé), même droit que `backup`, refusée par la socket. La copie est faite en mémoire, épurée là, puis reconstruite sur disque par `VACUUM INTO` : ce qui est retiré n'atteint jamais un fichier. `secret`, commandes et abonnements de réveil, repères de point des clés, réservations et chemins des pièces jointes sont vidés ; les clés client perdent empreinte et préfixe et sont révoquées (libellés et portée restent) ; curseurs des connecteurs, lignes d'historique des clés, textes d'erreur passés (avertissements répétés gardés en historique compris) et ce que disait chaque réveil sont retirés. Elle est marquée base d'essai et garde le mode d'accès. **Messages, personnes, mémoire et adresses de comptes restent.** Une table sans règle dans `internal/core/trial_copy.go` fait refuser la copie. Voir [Plusieurs agents](PLUSIEURS_AGENTS.md#puis-répéter-sur-une-copie-des-vraies-données).

**Sauvegarde** : copie cohérente (API backup de SQLite, `visum backup`) vers `~/.local/state/assistant/sauvegardes/`, 5 copies
gardées ; sous Linux, `assistant-sauvegarde.timer` la fait chaque jour à 01:30 UTC (la première copie
de chacun des 7 derniers jours est gardée en plus : les copies manuelles ou de mise à jour ne la chassent pas ; une seconde copie dans la même minute a son propre nom, `…_02.db`). À faire reprendre par la sauvegarde du poste.

## Carte du code

```text
cmd/visum/                     point d'entrée : arguments, commandes, enveloppe JSON, codes de sortie
internal/core/                 cœur pur (ni entrée-sortie, ni réseau, ni SQL, ni horloge) :
                                 garde-fous (guard_*.go), pre-flight (preflight_*.go), tri, règles de suivi,
                                 mémoire, style et ton, tokenizer et pooling de la recherche, ports des connecteurs
internal/store/                SQLite : schema.go, migrations*.go (étapes publiées, immuables), migration_*.go (un fichier par migration nouvelle, enregistré dans migration_registry.go), seul chemin d'écriture
internal/connectors/           registry.go (connecteurs connus), transport et client, et les adaptateurs
  m365/ gmail/ imap/ demo/       messagerie, chat et agenda (demo n'appelle rien)
  smsgateway/ whatsapp/ gmessages/  ponts de messagerie du téléphone
  bridge/ notifier/ router/      pont de contrôle, canal de réveil, annuaire de projets externe
internal/onnx/                 recherche sémantique locale facultative : ONNX Runtime et installation
internal/platform/             configuration, verrous, protection des fichiers, terminal
locales/                       en.json, fr.json, errors.json, names.json (embarqués dans le binaire)
deploy/linux-systemd/          unités systemd user (Linux) + installer.sh
deploy/macos/                  agents launchd (macOS) + installer.sh
deploy/windows/                Planificateur de tâches + droits (installer.ps1)
```

## Routage : qui gère ce sujet ?

`visum route` rend, pour un sujet, une personne, un message ou un texte libre, les dépôts qui le gèrent : leurs postes
(ordre 1 = principal, puis replis), chemins et agent habituel. Des **données** seulement, jamais une commande de
lancement. Les routeurs sont modulaires, comme les connecteurs (`internal/connectors/router/`), et se choisissent dans
`[routing]` :

```ini
[routing]
router = base           ; base (défaut) | command | tout autre nom : un routeur `command` de ce nom
fallback = base         ; routeur de repli si l'actif échoue (vide : aucun)
; routeur `command` : un annuaire de projets externe, appelé sans shell, JSON sur la sortie standard
command =               ; « qui gère » ; la requête remplace un argument `{query}`, sinon elle est ajoutée à la fin
projects_command =      ; facultatif : la liste des projets (chemins, postes, agents ; lue par `repo complete`)
timeout_s = 15            ; délai maximum de chaque appel, en secondes
; `repo complete`
folders =               ; motifs glob des dossiers git de ce poste, séparés par des virgules (vide : aucun)
main_machine =       ; nom de ce poste, rangé en premier (défaut : nom d'hôte)
```

- **`base`** (défaut, sans service externe) : les tables `sujet_depot` (sujet ↔ dépôt, rang 1 = principal), `depot_poste`
  (poste, ordre, chemin), `depot_agent` (agent habituel, fil), remplies par `topic repo`, `repo qualify` et `repo complete`.
  Sujet exact > sujets de la personne. Le texte lui-même n'est jamais rapproché ; un routeur externe le reçoit.
- **`command`** : un annuaire de projets externe ; contrat JSON dans `internal/connectors/router/`. Les résultats
  `out_of_scope` sont listés à part ; un dépôt aussi connu en base y prend son agent habituel. Outil absent, en échec,
  trop lent ou JSON illisible : le routeur de repli répond, avec un avertissement.
- Le routage fonctionne dans tous les modes de notification (plus de refus hors pont de contrôle).
- Migration 25 : les colonnes du routage prennent un nom générique (`coche_annuaire`, `nom_annuaire`, `adresse`, `fil`).

## Connecteurs

Le connecteur par défaut est le fournisseur du premier `[account.*]`, sinon `[connector] module`, sinon Microsoft 365 (`m365`) ;
aucun connecteur n'est le cœur. Le cœur ne nomme aucun fournisseur :
tout passe par le registre (`internal/connectors/registry.go`) et les ports du cœur (`internal/core/connector_ports.go`).

- **Connecteurs livrés** : `m365` (Teams 1-à-1, groupes, canaux d'équipe en lecture seule et chat de notes ; mails Outlook : lecture, recherche, écriture ; agenda), `gmail` (mails Gmail et
  agendas Google), `imap` (IMAP / SMTP standard, essayé sur Dovecot + Postfix local, **pas encore essayé sur une boîte hébergée**), `jmap` (messagerie JMAP / Fastmail RFC 8620/8621, mode brouillon par défaut, **pas encore testé sur compte réel**, voir [CONNECTEUR_JMAP.md](CONNECTEUR_JMAP.md)), `caldav` (agendas CalDAV RFC 4791 : Apple iCloud, Fastmail, Nextcloud, Infomaniak, Radicale, Baikal ; écriture directe fermée jusqu'à `SEND_MODE=direct`, **pas encore testé sur compte réel**, voir [CONNECTEUR_CALDAV.md](CONNECTEUR_CALDAV.md)), `sms_gateway` (SMS/MMS via passerelle Android auto-hébergée), `whatsapp` (chats WhatsApp via pont GOWA auto-hébergé), `gmessages` (SMS/MMS/RCS via pont Google Messages local, voir [CONNECTEUR_GMESSAGES.md](CONNECTEUR_GMESSAGES.md)), `lark` (chats Lark / Feishu 1-à-1 et groupes via OAuth 2.0 PKCE, **pas encore essayé sur un compte réel**, voir [CONNECTEUR_LARK.md](CONNECTEUR_LARK.md)), `mattermost` (canaux Mattermost 1-à-1, groupes et équipes, mentions personnelles, collecte des messages en fil et reprise d'historique via API REST v4, envoi direct fermé jusqu'à `SEND_MODE=direct`, `visum send` publie à la racine du canal, **pas encore testé sur un compte réel**, voir [CONNECTEUR_MATTERMOST.md](CONNECTEUR_MATTERMOST.md)), `bluesky` (messages directs Bluesky 1-à-1 et groupes, reprise d'historique via AT Protocol XRPC, `SocialNetwork`, envoi direct fermé jusqu'à `SEND_MODE=direct`, `visum send` répond dans la conversation sans viser un message précis, **pas encore testé sur un compte réel**, voir [CONNECTEUR_BLUESKY.md](CONNECTEUR_BLUESKY.md)), `slack` (messages Slack 1-à-1, groupes et canaux, mentions personnelles, collecte des réponses en fil et reprise d'historique des échanges privés et de groupe via la Web API, envoi direct fermé jusqu'à `SEND_MODE=direct`, **essayé seulement sur un espace de test à deux membres, ni conversations de groupe ni grand espace**, voir [CONNECTEUR_SLACK.md](CONNECTEUR_SLACK.md)), `demo` (base d'essai seulement). Les connecteurs sont compilés dans le binaire.
- **Écrire son propre connecteur** : contrat, liste d'enregistrement, curseurs et tests hors ligne dans [`ECRIRE_UN_CONNECTEUR.md`](ECRIRE_UN_CONNECTEUR.md).
- **Plusieurs comptes et connecteurs dans une même instance** : une seule base et un seul `assistant.ini`, avec des
  `[space.<slug>]` (catégorie, créneau, pause `active = 0`) et des `[account.<slug>]` (`space`, `provider`, `identifier`,
  `send_mode` et, pour Microsoft 365, les [niveaux facultatifs `mail`, `calendar` et `chat`](INSTALLER.md#choisir-ce-que-visum-peut-faire--mail-calendar-chat)). La collecte passe chaque compte actif, avec une isolation d'erreur par compte ; `--space`, `--category`,
  `--account`, `--tool` et `--connector` la filtrent (`visum collect --account <slug>`). Une opération sur un objet existant
  (réponse, pièce, événement) va d'elle-même au compte qui le porte. Une configuration à un seul connecteur
  (`[connector] module = m365|gmail`, ou `[connectors] active = …`) reste lue. Exemple complet :
  [CONNECTEUR_GMAIL.md](CONNECTEUR_GMAIL.md).
- **Le compte d'où vient une ligne** (visum#135) : chaque canal, événement et envoi garde son compte, et les liens d'un
  message ou d'un envoi portent le système de son canal. Un agenda lu hors d'une passe, une réunion créée et
  `collection history` notent aussi le compte ; la boucle des chats chauds suit les horaires de point du compte qu'elle lit.
  `collection backfill-accounts` corrige les lignes plus anciennes d'après leur canal (`corrected` ; `--apply` écrit, chaque
  changement reste dans `historique`) : un compte déjà noté n'est jamais remplacé, et une ligne dont le compte n'est pas
  certain reste vide (`without_account`).
- **Nom** : `NOM` est la valeur de `canal.systeme`, `identite.systeme`, `lien.systeme` et `curseur.systeme`.
- **Identifiants neutres** : `ref_message`, `ref_conversation`, `event_ref`, `attachment_ref`, `source_modified_at`,
  `account_id`. Les sorties `--json` et les options n'emploient que ces noms.
- **Canaux de parole** (`paroles.enregistrer_canal_parole`) : le pont de contrôle (« fil N msg M ») et le chat de notes
  (`notes <id>`) ; tout autre canal désigne un message du titulaire déjà en base.
- **Gmail et IMAP** : mode brouillon par défaut (rien ne part tant que l'envoi direct n'est pas posé). Activation et limites :
  [CONNECTEUR_GMAIL.md](CONNECTEUR_GMAIL.md), [CONNECTEUR_IMAP.md](CONNECTEUR_IMAP.md). Messagerie téléphonique :
  [CONNECTEUR_SMS.md](CONNECTEUR_SMS.md), [CONNECTEUR_WHATSAPP.md](CONNECTEUR_WHATSAPP.md),
  [CONNECTEUR_GMESSAGES.md](CONNECTEUR_GMESSAGES.md). Ce qui n'est pas encore fait : [LIMITES.md](LIMITES.md).
- **Commandes propres aux connecteurs** : `mail … --draft` (brouillon relu, non envoyé ; mêmes pre-flight et parole ;
  connecteur qui le propose), `mail search` (recherche à la source), `mail thread --message ID` (fil lu à la source), `mail refetch-bodies [--since DATE] [--limit N] [--apply]` (Microsoft 365 : rend leurs lignes et leurs listes aux mails stockés aplatis avant #67 ; lecture seule du champ `body`, cadencée ; à sec par défaut, `--apply` sauvegarde d'abord la base et ne touche jamais un corps dont le contenu a changé à la source), `message refetch-source-class [--account SLUG] [--since DATE] [--limit N] [--apply]` (remplit `source_class` des mails collectés avant #27 sur tous les comptes configurés dont le connecteur le propose, ou un seul avec `--account` ; lecture seule, à sec par défaut). `message refetch-mail-fields [--account SLUG] [--since DATE] [--limit N] [--budget-seconds N] [--apply]` (complète les champs typés des mails collectés avant leur stockage (émetteur, réponse, copie cachée, liste, drapeau, DMARC) en relisant chacun à la source via `ReadMail`, en lecture seule et cadencé ; à sec par défaut ; `--apply` sauvegarde d'abord la base, puis écrit la ligne `message_mail` (une ligne d'un analyseur plus ancien est remplacée entière) et les adresses encore manquantes ; un mail que la source ne connaît plus est marqué, jamais relu ; un passage coupé par `--limit` ou le budget reprend depuis la base).
- **Pas encore fait** : unicité de `ref_message` et `event_ref` par système (elle vaut pour toute la base) ; messages et aides
  de la CLI qui nomment encore Teams, Outlook ou Graph.

## Exploitation

- Installer : binaire `visum` placé dans `~/.local/bin/visum` ; `deploy/linux-systemd/installer.sh` copie les unités (n'active rien) ;
  activer : `systemctl --user enable --now assistant-collecte.timer assistant-teams.timer assistant-sauvegarde.timer`.
- Premier passage : `visum collection seed` (messages existants marqués `closed`, aucun réveil).
- Voir ce qui tourne : `systemctl --user list-timers 'assistant-*'`, `journalctl --user -u assistant-collecte -u assistant-teams`, `visum state`.
- **Arrêt** : `systemctl --user disable --now assistant-collecte.timer assistant-teams.timer`.
- Tests : purs et instantanés ; le SQL se prouve sur une copie de la base et à la recette.
- **Mac et Windows** : chemins par système, verrou, planification (launchd, Planificateur de tâches),
  connexion `visum connection` (device code) et ce qui reste à vérifier sur un vrai poste : `docs/fr/PLATEFORMES.md`.

## Limites connues

Limites du produit (modèle de sécurité, mode automatique, connecteurs, maturité) : [LIMITES.md](LIMITES.md). Détails techniques :

- **Pre-flight : limite honnête**. Le pre-flight ferme les chemins de l'application et du connecteur ; il ne peut pas
  empêcher un agent qui appellerait Graph à la main avec le jeton (lu directement dans la base) : ce contournement échappe à
  tout. La parade est la règle de rôle (guide : toute écriture passe par le pre-flight) et l'audit : `ecritures.log` ne compte
  que les envois de l'application ; `visum state` (`write_audit`) compare ses lignes des dernières 24 h au nombre
  d'`send` réels et avertit d'un écart (ancienne commande, trace manquante). Un appel Graph à la main sans trace ne se voit
  pas dans cet audit. Le sceau de l'`authorization` du connecteur est une défense en profondeur, pas une barrière contre un
  script qui importerait le module. Les destinataires ne se vérifient que s'ils sont identifiés en base (message ou membres du
  canal) ; sinon le canal exact fait foi.

- Canaux d'équipe Teams : souvent refusés (403) par les tenants d'entreprise, alors non couverts (signalé dans `state`).
- Transcriptions de réunion : souvent désactivées par le tenant ; non collectées. Images collées des messages collectés
  avant leur prise en charge : jamais rattrapées automatiquement (`collection history` enregistre celles des CHATS qu'il relit — même analyse —, pas celles des
  mails, dont les pièces ne sont pas listées) ; relire le message dans Teams ou Outlook à la main.
- Un urgent arrivé quand son espace est fermé ne réveille qu'à son ouverture (seul un message du titulaire dans son
  chat de notes réveille alors, au rythme de la passe Teams : 1 min).
- **Mode réactif** : il n'avance que le réveil d'une discussion. Un mail reste lu à la passe de 5 min ; un canal
  d'équipe n'est pas collecté (403). Hors créneau, sans effet — la fenêtre dure 2 h au plus, elle est échue à la réouverture.
  Un réveil laissé ouvert (non lu) absorbe la suite sans re-signer avant 10 min (règle commune à tous les motifs) : dans un
  échange rapide, lire chaque réveil dès qu'il arrive (`wakeup show N`), le suivant part alors dans un réveil neuf.
- Le chat de notes n'est pas un `ChatThread` Graph (`/members` répond 400) : son contrôle d'envoi passe par l'identifiant
  exact `N:notes`. Un message qu'une seule personne peut écrire (le titulaire) ne distingue pas l'auteur : la marque en tête fait foi.
- Les identifiants de message du canal de contrôle des questions posées par `propose` dépendent du format JSON de l'action `ask` du pont de contrôle.

## Agenda

**Une relecture va au compte de l'élément** (visum#159) : relire un événement, un mail (`message show --fresh`, `mail thread`),
une pièce ou une image passe par le connecteur et le compte de son canal. Si ce compte n'est pas connu, rien n'est lu : erreur
`account_unknown`, ou un avertissement quand la ligne en base d'un événement reste utilisable. Un événement absent de la base n'a
pas de compte connu : seul le compte par défaut est lu, et l'erreur le dit. `agenda list --read-source` lit tous les comptes que les filtres
gardent (voir « Les lectures à la source couvrent tous les comptes actifs »).

**Au-delà des 14 jours de la collecte** : un événement absent de la base, ou qui commence après la fenêtre de la
collecte et n'a pas été lu depuis 5 minutes, est **lu à la demande chez son compte** (lecture seule ; Microsoft 365 : `GET /me/events/{id}`, repli sur
`iCalUId`, plus les événements de son jour pour que les conflits soient évalués) puis versé en base, **sans rien signaler** (ni message
ni réveil). Cela vaut pour `preflight open --action agenda --event E`, `agenda reply|modify|delete`, `agenda decision`,
`agenda block link|remove|propose-removal` : mêmes contrôles ensuite (engagement, décisions du titulaire, conflits, relecture). Un
avertissement le dit. Les événements lointains ne déplacent pas l'ancre de lecture de la collecte (sinon tout l'agenda de la fenêtre
paraîtrait disparu) et restent « vivants » (leur disparition ne se voit pas ; ils sont relus avant toute écriture). Le rythme de la
collecte ne change pas. `agenda list --read-source` retrouve un id sans appel direct à Graph.

L'agenda a les mêmes outils que les messages : un conflit tranché à l'oral se trace, une réponse volontairement non envoyée se
retient, un bloc posé en attendant l'invitation officielle se relie à elle (sinon, doublon).

- **Ce que la base sait de chaque événement** (remplie par la collecte, mise à jour *silencieuse* : aucun réveil) :
  `owner_answer` (`none|organizer|tentativelyAccepted|accepted|declined|notResponded`), `is_organizer`, `shown_as` (showAs),
  `all_day`, `event_type`, `block`, `seen_at` ; participants avec `role` (`requis|facultatif|ressource`) et `answer`. La signature qui pilote
  les réveils (`signature`) est inchangée ; `signature_agenda` couvre les nouveaux champs. Un changement que le titulaire ou l'application vient de faire
  lui-même (organisateur, bloc, écriture de moins de 15 min : curseur `agenda/ecrit:<id>`) n'est pas une « nouvelle ». Les adresses du titulaire sont
  gardées en réglage (`owner_addresses`, posées par la collecte) pour le reconnaître parmi les participants sans appel Graph.
- **Conflits** (`agenda conflicts`, `agenda list --conflicts`, point de 8h) : chevauchement strict entre événements qui comptent, soit non annulés, non
  déclinés par le titulaire, `showAs` ni `free` ni `workingElsewhere` ; un tout-jour ne compte que s'il bloque (`busy`, `oof` : congés, absence), ramené à
  minuit-minuit heure de Paris (jour de 23 h ou 25 h au changement d'heure) ; un bloc relié à son invitation ne fait pas conflit. Un événement
  **disparu** de l'agenda (supprimé côté Microsoft 365 : la collecte ne supprime rien) est écarté si, à la dernière lecture de l'agenda, il n'a pas été
  revu (`seen_at`). La collecte ne lit l'agenda qu'en journée ouvrée, 14 jours devant : les commandes le disent.
- **Décisions du titulaire** (`agenda decision`, table versionnée `reunion_decision`) : `attending`, `skip_without_reply`, `declining`,
  `delegating`, `to_decide`, `tentative`, avec raison, source et historique complet. Clé = la série (`ical_uid`) par défaut, l'occurrence
  (`--series` pour toute la série d'une occurrence). `stated_by_owner` exige la parole du titulaire (défaut quand `--approval` est donnée) ; une note de
  l'assistant (`--source assistant`) est informative et **ne remplace jamais** une décision dite par le titulaire. `called_off` (annulée ou déplacée par l'organisateur) est un fait que
  l'agent note, jamais une décision du titulaire : refusé avec `--approval`, et aucune réponse à l'invitation ne part tant qu'il tient ;
  si la réunion a lieu de nouveau, noter `to_decide`. `agenda conflicts` indique pour
  chaque conflit s'il est tranché par le titulaire.
- **Invitations sans réponse** (`agenda pending`) : organisateur, personnes présentes marquées « direction » (catégorie, fait
  `posture_direction`) ou « client » (catégorie), conflits, décision, bloc lié. Les
  participants d'un événement ne sont pas rattachés à la collecte : on les retrouve à la lecture (adresse du titulaire, identité mail) ; un nom seul
  ne donne qu'une étiquette, signalée « par le nom », sans effet : c'est un indice, pas une preuve.
- **Le oui du titulaire, dans une étape à part** (#1407) : `agenda confirm PF-N` rend `to_show`, des lignes simples construites depuis le texte scellé. Les montrer, attendre, puis enregistrer le oui avec `preflight approve PF-N --approval "…"` ; l'écriture le lit sur le pre-flight. Une écriture tenue à `proposal` refuse `--approval` seul (`approval_missing`) ; celle qu'un mandat laisse partir seule ne change pas. Le oui ne couvre que le texte scellé : en confirmer un autre le retire. Un pre-flight, une écriture ; un second oui sur le même texte est refusé (`state_conflict`). Avec `[approval] verify = notes | bridge`, le message cité doit être postérieur à la confirmation et, pour un fil, dans le fil du titulaire. Un mode durci en `never` l'emporte. Les réactions gardent `--approval` sur `react`. Un oui déclaré (`verify = none`) moins de 3 secondes après la confirmation est refusé (`answer_not_awaited`) : rien n'est enregistré et la même commande passe ensuite ; un oui vérifié n'est pas concerné. Ce délai rend rare l'enchaînement des deux commandes ; il ne vérifie pas que le oui existe, et `verify = none` enregistre toujours ce que l'agent déclare.
- **Agenda que le compte ne peut pas écrire** (#1421) : `preflight open --action agenda` refuse avec `unsupported_capability` quand le
  compte n'a pas d'écriture d'agenda, avant toute confirmation ou tout accord. Sur une base d'essai, l'écriture d'agenda est simulée :
  même pré-vol, confirmation, accord et règles, un envoi noté comme simulé, rien ne part et les événements en base restent tels quels.
- **Blocs** : `agenda create` pose un bloc (objet marqué `[Bloc assistant]`, **sans invité** : créer ne convoque personne). `agenda bloc lier BLOC
  INVITATION` le relie à l'invitation officielle qui le remplace (table `agenda_lien`, `propose` ou `confirmed` avec parole) : `agenda blocks` le
  rend « à proposer au retrait » (`agenda block propose-removal` note que le titulaire a été sollicité ; `agenda block remove` passe par le pre-flight) ; un bloc sans lien
  liste les invitations candidates (recouvrement). L'appli ne retire jamais un bloc d'elle-même.
- **Bloc privé et journée entière** : `agenda create` (et `modify`) acceptent `--private` (Graph
  `sensitivity: private` : un tiers qui voit l'agenda n'en lit pas le titre) et `--day AAAA-MM-JJ[..AAAA-MM-JJ]` (`isAllDay: true`, derniers jours
  INCLUS, début et fin à minuit de Paris, fin exclusive = lendemain du dernier jour, fuseau « Romance Standard Time » ; remplace `--start` et `--end`,
  qui restent refusés avec `--day`). `preflight open --action agenda --operation create --private --day …` les déclare (bloc `declare` du
  contexte) ; ils entrent dans le texte canonique lié par sha256 (changer l'un change l'empreinte), et `agenda create --dry-run` montre le corps Graph
  exact (`sensitivity`, `isAllDay`). Le calcul d'engagement de `create` ne change pas ; un tout-jour libre ne compte pas comme conflit
  (`--shown-as free` pour une simple note sans bloquer l'agenda). **À vérifier au réel** : le nom de fuseau et l'acceptation de `isAllDay` par Graph.
- **Réunion avec invités** :
  `agenda meeting`, une opération **distincte du bloc** (`agenda create` reste un bloc sans invité, et refuse `--invitee`). Elle crée une vraie
  réunion (`POST /me/events`) dont Microsoft envoie l'invitation à chacun :
  - **participants explicites**, comme les destinataires d'un mail : `--invitee` (requis) et `--optional`, répétables, chacun une
    adresse ou une personne de la base (id, slug, nom exact : son adresse connue, **jamais devinée** ; plusieurs adresses = erreur). Jamais
    déduits ; le titulaire n'est jamais invité à sa propre réunion (retiré, signalé) ; requis l'emporte sur facultatif ; au moins un invité ;
  - **lien Teams** par défaut (`isOnlineMeeting: true`, `onlineMeetingProvider: teamsForBusiness`), `--no-teams` pour une réunion en
    présentiel (`--location`) ; **objet sans marque** (des tiers le voient : un objet marqué `[Bloc assistant]` est refusé) ; `--body` en Markdown
    simple rendu en HTML échappé (Microsoft ajoute le bloc « Rejoindre » à la suite) ; `--day` et `--private` restent des options de bloc ;
  - **pre-flight** : `preflight open --action agenda --operation meeting --invitee … [--optional …] [--start --end] --commitment yes` rend la
    liste EXACTE des invités (adresse, rôle, nom connu, `outside_domain`), les alertes `convocation` et `invites_hors_domaine` (**avertissement à
    confirmer, jamais un blocage** ; domaines = ceux des adresses du titulaire, réglage `owner_addresses` puis sa fiche, sans appel Graph), les
    présents marqués direction / client et les conflits que la réunion créerait. `agenda confirmer PF-N --topic --start --end --invitee …
    [--body --location --no-teams]` redonne les invités, qui doivent être **exactement** ceux déclarés (sinon : nouveau pre-flight), et lie par
    sha256 le texte canonique (objet, horaires, corps, lieu, Teams, invités triés : l'ordre des options ne change rien) ; elle rend le bloc
    `meeting` à relire (objet, horaire de Paris, participants, corps, lien Teams). `agenda meeting … --preflight PF-N` le recalcule ;
  - **engagement** : créer une réunion **engage toujours** le titulaire (elle convoque en son nom) : même règle que `agenda create`, `--commitment
    oui` refusé sans mandat qui le porte ; mode par défaut `never` sans règle de la matrice, un mandat `canal-type agenda` avec `commitment`
    l'ouvre (en pratique : mandat ponctuel posé par le titulaire, puis révoqué) ;
  - **trace** : réservation en base avant l'appel (`envoi.type='agenda'`, `operation='creer'` : la table n'a pas changé, une réunion est une
    création ; `agenda_key` en `reunion:<empreinte>`), `ecritures.log` type `agenda-reunion` (cible `meeting`, sans contenu ;
    `agenda-reunion-incertain` si incertain), parole tracée ; **résultat incertain (5xx, délai) : jamais de rejeu**, vérifier dans Outlook puis
    `delivery resolve` ; l'événement rendu par Graph est **versé en base aussitôt** (comme une lecture à la demande, sans réveil ; un échec de
    versement n'annule rien : la collecte le versera), et la sortie donne `teams_link`. Connecteur : `creer_reunion` (écriture gardée par
    l'autorisation du pre-flight). **À vérifier au réel** : le lien Teams rendu dans la réponse du `POST` et la réception de l'invitation.
- **Écritures vers Microsoft 365** : mêmes garde-fous qu'un envoi. Canal pseudo `agenda` (type `agenda`, créé par `preflight open`) ; mode de la
  matrice, avec comme interlocuteur l'**organisateur** seulement pour répondre, modifier ou supprimer (une réunion créée est jugée invité par invité, #1347) ; **défaut codé quand aucune règle ne s'applique : `never`
  pour ce qui engage le titulaire, `proposal` (parole du titulaire) pour le reste** ; un mandat avec ligne `canal-type agenda` ouvre `auto`,
  sauf pour modifier ou supprimer un événement qui n'est pas un bloc de l'assistant (jamais automatique : ramené en `proposal`, `never` restant
  `never`). `agenda modify` et `agenda delete` portent sur les blocs de l'assistant **et** sur tout événement organisé par le titulaire (sur tous
  les connecteurs d'agenda qui le gèrent, Microsoft 365 et Google Calendar), avec pre-flight confirmé et accord du titulaire enregistré par `preflight approve` (vérifié quand
  `[approval] verify` est actif) ; le sujet d'un événement hors bloc n'est pas marqué `[Bloc assistant]`. Une réunion organisée par autrui se
  décline (`agenda reply --answer decline`), elle ne se modifie ni ne se supprime (`agenda_not_a_block`). Supprimer un événement avec des
  participants annule la réunion pour eux (et la modifier les prévient) : le pre-flight le signale en alerte avant l'accord. **Engagement
  calculé par le code** (la déclaration ne peut pas être plus basse) : accepter, répondre « provisoire », créer un bloc, déplacer un événement =
  `yes` (refusé sans mandat portant `commitment`) ; décliner, supprimer un bloc ou un événement, ne pas répondre = `no`, sauf décliner alors que la décision dite
  par le titulaire est d'y aller. Une réponse **contraire à une décision dite par le titulaire** (y compris « ne pas répondre ») est refusée.
  Pre-flight d'action `agenda` : `preflight open --action agenda --operation … --event …` rend règles d'usage, présents (direction,
  client), conflits que l'action engagerait ou lèverait, décision en cours, mention « engagement », bloc lié ; `agenda confirm PF-N` lie par
  sha256 le **texte canonique** (opération, événement, réponse, **commentaire joint**, horaires) ; l'écriture le recalcule : un mot ou une heure
  de différence est refusé. Réservation en base AVANT l'appel (`envoi.type='agenda'`, `operation`, `event_id`, index unique partiel
  `envoi_agenda_en_cours`), **jamais de rejeu** après un résultat incertain (POST/PATCH/DELETE : 429 seulement), `ecritures.log` type `agenda-*`
  (`agenda-creer-incertain` si incertain) sans contenu, parole tracée. Un résultat incertain bloque tout nouvel essai sur la cible jusqu'à
  `delivery resolve ID --outcome sent|not_sent` (qui annule désormais le pre-flight consommé), après vérification dans Outlook.
  `--dry-run` rend l'appel Graph qui partirait (méthode, chemin, corps) et les refus, sans aucun appel ni écriture.
- **Point de 8h** : `to-handle --checkpoint 8h` ajoute `agenda_8h` (conflits du jour et des 2 jours suivants, invitations sans réponse avec les
  présents importants). Aucun motif de réveil nouveau, et l'émission du point reste décidée comme avant (rien d'agenda ne le déclenche seul).
- **Limites** : la réponse du titulaire se lit dans le calendrier (`responseStatus`) ; une réponse donnée dans Outlook est vue à la prochaine collecte.
  `isOnlineMeeting`, salles et pièces jointes ne sont pas gérés. Les tests du dépôt prouvent les écritures d'agenda contre un faux Graph.

**Ce qui laisse partir seule une réunion ou une réponse à une invitation** (#1347, #1384) : chaque invité est jugé à part et le plus strict l'emporte. Seule une règle qui vise l'agenda (`--channel-type agenda`, ou la conversation d'agenda elle-même) peut ouvrir l'envoi, pour une personne, un groupe, un sujet ou tout le monde ; une règle sans type de conversation ne fait que resserrer. Un invité qu'aucune règle d'agenda ne couvre, adresse inconnue comprise, laisse la réunion à `never`, et chaque invité exige un mandat d'engagement. La réponse à une invitation est jugée à part : elle garde le mode que donnent ses règles, mais ne part seule que si une règle d'agenda donne `auto` pour son organisateur ; sinon elle attend l'accord du titulaire.

**Sujet déclaré sur une écriture d'agenda** (#1390) : l'agent le déclare et personne ne le confirme, il ne fait donc que resserrer une règle qui vaut sans lui ; si aucune ne vaut, la ligne de sujet décide, et n'envoie seule que si elle vise l'agenda.

## Recherche sémantique

But : retrouver **par le sens** (FR et EN) ce que la base contient, sans que rien ne sorte du poste.

- **Ce qui est indexé** (table `embedding`, un vecteur float32 de 384 dimensions, norme 1, pour le début de chaque objet, et un par passage : voir « Passages ») : tous les `message` (texte tronqué à 1 500 caractères, y compris clos / historique ; les messages d'agent sont indexés mais **marqués `agent`** dans les résultats, jamais de la parole du titulaire), UN document agrégé par `person` (voir « Document personne » ci-dessous), `topic`, `case`, `rule` (non retirées), `note` (aussi dans la personne), `event`, `log`, `proposal`. Moins de 8 caractères utiles : non indexé. Le hash sha256 du texte décide : nouveau, modifié (ré-indexé), inchangé ; un objet disparu ou fusionné est purgé.
- **Passages** (`internal/core/search_passages.go`, pur ; migration 40) : chaque passage du texte **entier** a son vecteur (350 caractères environ, coupé aux lignes vides, listes et fins de phrase, titre devant ; tables `embedding_passage` et `embedding_objet`). Le score d'un objet est celui de son meilleur passage, montré en extrait : un résultat par objet. La fin citée d'un mail qui en répète un autre n'est pas indexée deux fois. Dehors : les décisions et leçons (ce sont des règles), une proposition dont le message envoyé est collecté, les versions d'une proposition sauf celle envoyée ou, à défaut, la dernière, les pièces jointes et le corps des rendez-vous (absents de la base). Un texte de plus de 20 000 caractères n'est gardé, donc cherché, que jusque-là. Le bandeau de sécurité qu'un filtre ajoute aux mails externes est ôté (ce qui est entre ses deux marques).
- **Moteur** : modèle `multilingual-e5-small` (ONNX quantifié, ~118 Mo ; préfixes de tâche `query: ` / `passage: ` ; pooling moyen masqué + L2), exécuté dans le processus `visum` par ONNX Runtime, chargé via `purego` (sans chaîne C ni autre runtime), 2 threads en priorité basse. **Aucun service permanent, aucun port, aucun appel réseau** (le seul réseau est le téléchargement de l'installation).
- **Installation** (une commande, rejouable, idempotente) : `visum search install [--dry-run] [--force]` télécharge ONNX Runtime dans `~/.local/share/assistant/onnxruntime` et le modèle + tokenizer dans `~/.local/share/assistant/modeles/multilingual-e5-small/` (reprise, sha256 figé vérifié puis noté dans `manifeste.json`), puis test de fumée. Linux, macOS Apple Silicon et Windows ; pas les Mac Intel. Chemins et réglages : `assistant.ini`, section `[search]` (`runtime`, `modeles`, `modele`, `threads`=2, `nice`=15, `lot`=8, `pause_ms`=100, `pass_budget_s`=20, `timeout_s`, `actif`). Sans installation : l'indexation est reportée (« recherche non installée : `visum search install` »), la requête et le bloc du pre-flight le disent, rien n'échoue.
- **Indexation** : à la fin de chaque passe de collecte (après le commit du lot, jamais plus de `pass_budget_s` = 20 s, déduit du temps restant de la passe ; hors créneau : 5 s) ; d'abord les nouveaux et modifiés, puis les passages de ce qui reste, par objets entiers, jusqu'à tout indexer (`search state` : `to_split`). Un échec du moteur n'interrompt jamais la collecte et diffère la reprise de 15 min. **Une donnée écrite par la CLI** (`rule add`, `note add`, `person fact`…) est trouvée tout de suite : `search` calcule lui-même les quelques vecteurs qui manquent (24 et une seconde au plus), le moteur étant déjà ouvert, et n'échoue jamais pour cela. À la main : `search index [--budget-seconds N] [--all] [--dry-run]`, `search state` (installation, documents / indexés / en attente par type, dernier lot et débit, octets de vecteurs).
- **Requête** : `search "<texte>"` embarque la requête, classe par cosinus (produit scalaire, en Go) tous les vecteurs du ou des types ; les 200 messages les plus proches et les 600 que trouvent les mots (FTS5) sont ensuite notés de près (voir « Classement »). Chaque résultat : `type`, `id`, `score` (cosinus), `lexical` (il contient un mot de la question), `date` (Paris), `person`, `channel`, `sender` / `agent`, `excerpt` (le meilleur passage, 350 caractères, sinon le début, 200 ; pas plus que `message show` / `person show`), `link` (la commande de lecture pour le retrouver) ; `people` : les interlocuteurs qui ressortent des messages (auteur tiers, ou l'autre membre d'un 1-à-1). Lecture pure.
- **Document personne** : borné à 2 000 caractères, dans l'ordre : identité (nom, nature si non humaine, alias, lien avec le titulaire, fonction, organisation, entité), **tous** les faits en cours avec leur valeur (relation, résumé, contexte, rôle, consignes, ton d'abord, puis le reste), ses sujets avec libellé, slug et rôle, ses notes en cours, ses relations (« parent de X », « manager de Y », avec le nom de l'autre), ses groupes, ses dossiers ouverts (titres), la confiance. Chaque section est plafonnée pour qu'une section bavarde ne chasse pas les suivantes. Tout changement de l'un de ces éléments (`person topic`, `person fact`, `note add`…) change le texte donc le hash : la personne est ré-indexée à la passe suivante (`search state` : `modified_to_reindex`). Un changement de constructeur ré-indexe toutes les personnes.
- **Classement** : un score par objet, celui de son meilleur passage : son sens (le cosinus, ramené entre la médiane et le meilleur de la question, car le modèle les serre tous dans une bande étroite) plus les mots de la question qu'il contient, tous ensemble autant que le meilleur sens. Un mot rare pèse plus qu'un mot courant ; accents, pluriels et mots vides ne comptent pas ; un sigle en capitales compte. Un passage excellent sans aucun mot commun peut donc sortir premier. Les messages d'abord, dans `results` ; le reste (personnes, règles, notes…), cinq au plus, dans `records` ; une règle y porte sa `source`, une note son `note_author`. Avec `--types` sans message, ou quand aucun message ne sort, il devient les `results`.
- **Katakana** : la recherche lexicale et `message search` trouvent les katakana de demi-chasse et de pleine chasse, y compris les paires comme `ﾌﾟ` et `プ`. Le texte stocké et les extraits gardent leur graphie originale. Les messages existants sont réindexés à la migration de la base.
- **Masquage des secrets** : `MaskSecrets` (pur, `internal/core/search_secrets.go`) remplace par `••••` la valeur qui suit `mot de passe | password | passwd | pwd | mdp | pass | token | secret | api key | clé API` (après `:`, `=`, `est`, `is` ou une espace), un `Bearer X`, `identifiant : X / valeur` (l'identifiant est gardé), `://user:pass@`, les jetons reconnaissables (JWT `eyJ…`, `sk-…`, `ghp_…`, `AKIA…`, `xox?-…`) et les suites hex ou base64 de 32 caractères et plus (hors URL et chemins). L'étiquette est conservée ; les **faux positifs sont préférés aux fuites** (« secret professionnel » donne `secret ••••`). Appliqué à **tout extrait** de `search` (`--json` compris), aux extraits du bloc `to_know`, **avant** la troncature de l'extrait. L'identifiant du message reste affiché : `message show ID` donne le texte complet à qui lit à la source, volontairement. **Le masquage protège les extraits (qui peuvent finir dans un message à un tiers), pas la lecture à la source** ; les vecteurs et le texte indexé ne sont pas masqués (ils ne sortent pas de la base).
- **Automates** : les messages dont l'auteur est une personne de nature `machine` ou `list`, ou dont le nom ou l'adresse correspond au motif de `est_automate` (`internal/core/guard_*.go`) (noreply, mailer-daemon, postmaster…), sont **à part** dans `search` (`automated`, trois au plus) et **exclus** de `maybe_useful` (bloc `to_know`). `search --with-automated` les laisse parmi les autres. La classification Outlook « other » n'est pas gardée en base : elle ne sert pas au tri. Les messages d'agent (`sender`) restent étiquetés.
- **À savoir** : le bloc `to_know` en tire `maybe_useful` (trois messages ou rendez-vous au plus, du même espace, hors derniers messages de la discussion ; requête = sujet + personnes + début du message) ; sans modèle installé, les mots exacts répondent seuls. `welcome` rend une ligne d'état de l'index.
- **Couverture locale** : `search` et `exchanges` ne couvrent que les messages collectés localement (`covered_since` par compte dans `collection state`, plus ancien message stocké). Quand un compte a un `covered_since` postérieur à `--since` (ou récent, moins de 90 jours, sans borne `--since`), la sortie inclut un bloc `coverage` (`accounts`, `warning`) et un avertissement d'une ligne renvoyant à `mail search` à la source pour l'historique plus ancien.
- **Limites** : indicatif seulement, ne décide rien ; un petit modèle est approximatif (cosinus resserrés entre 0,78 et 0,89, mots rares et requêtes d'un seul mot faibles : les mots de la question compensent) ; une personne n'est retrouvée par « famille » que si sa fiche le dit (fait, relation, sujet lié) ; une personne de nature `machine` (noreply…) peut remonter comme fiche : seuls ses messages sont déclassés. La table `embedding` est dérivée (reconstructible par `search index --all`) mais fait partie de la sauvegarde de la base (≈ 1,5 Ko par document).

## Règles

Une règle est ce que l'agent doit retenir : une phrase, quand elle compte, ce qu'elle concerne. Elle se lit ; elle n'autorise ni ne bloque rien. Les règles ont pris la place des décisions et des leçons, qui n'étaient pas reliées au moment où l'on en a besoin.

| Commande | Ce qu'elle fait |
| :--- | :--- |
| `rule add "<texte>" --moment M` | Ajoute une règle. `--approval` dit que le titulaire l'a dite (sinon elle est déduite) ; `--quote` garde sa phrase et demande `--approval` ; `--replaces ID` (répétable) remplace une ou plusieurs règles, toutes ou aucune. |
| `rule list` | Les règles en vigueur, la plus récente d'abord ; `--moment`, les cibles, `--to-sort`, `--all` (avec les retirées et les finies), `--limit`. |
| `rule show ID` | La règle, les mots d'où elle vient, toutes celles qu'elle a remplacées jusqu'à la première, et la trace de ses changements. |
| `rule attach ID` | Change quand elle compte et ce qu'elle concerne. Chaque axe donné est remplacé, les autres restent ; `--clear AXE` en vide un. |
| `rule confirm ID --approval …` | Le titulaire est d'accord avec une règle déduite : elle devient une règle qu'il a dite, mots et cibles inchangés. |
| `rule remove ID` | La retire. Rien n'est effacé. |

- **Moments** (`--moment`, répétable, au moins un) : `message_received` (message reçu), `writing` (écrire), `owner_card` (carte au titulaire), `closing` (clôturer), `meeting` (réunion), `resuming` (reprendre), `delegating` (déléguer), `owner_word` (parole du titulaire). `delegating` et `owner_word` sont acceptés mais pas encore lus ; [À savoir](#à-savoir) dit où sortent les autres.
- **Cibles** (toutes facultatives, répétables) : `--person`, `--group`, `--topic`, `--conversation`, `--conversation-type`, `--account`, `--space`. Une cible inconnue est refusée. Une règle sort quand la situation porte une cible de **chaque** axe qu'elle remplit : deux personnes, c'est l'une ou l'autre ; une personne et un sujet, c'est les deux. Sans cible, elle est générale.
- **Fin** (`--until`) : une date vaut jusqu'à la fin de ce jour-là ; passée, la règle ne sort plus.
- **Ordre** : la plus précise d'abord (nombre d'axes, puis l'axe le plus précis), puis `--rank`, puis la plus récente.
- **Ce que rend un ajout** : `same_targets`, les règles de mêmes cibles et d'un moment commun (certain), et `similar`, les trois plus proches selon la recherche locale (marquées `uncertain` ; classement par mots exacts si le modèle n'est pas installé). On les regroupe avec `--replaces`. Un texte de plus de 25 mots est gardé tel quel, avec un conseil (`advice`). Rien ici ne bloque.
- **Qui peut changer quoi** : changer le texte (`--replaces`) ou la fin d'une règle **dite par le titulaire**, ou la retirer, demande `--approval`. Son rattachement est le choix de l'agent, tracé en entier (`trace` dans `rule show`) ; dans le doute, il demande.
- **Reprise des décisions et des leçons** (migration 37) : chacune est devenue une règle, texte et accord gardés, y compris les anciennes closes. Celles en vigueur arrivent **à trier** (`to_sort`) et continuent de sortir où elles sortaient (`preflight open`, `welcome`, `context` ; dix anciennes leçons au plus dans un pre-flight, avec un avertissement s'il en reste) jusqu'à ce que `rule attach ID --moment …` leur donne une place. Les anciennes entrées restent dans la base, en lecture seule, et `rule show` les rend sous `origin`.

Cœur pur : `internal/core/rule_rules.go` ; commandes : `cmd/visum/write_rule.go` ; tables `rule` et `rule_target`.

## À savoir

Un seul bloc, `to_know`, dit ce qu'il faut avoir en tête avant d'agir. Lecture pure ; une partie illisible manque, un avertissement le dit, et la commande continue.

| Partie | Contenu |
| :--- | :--- |
| `people` | Fonction, organisation, confiance, ce que le titulaire a dit (`instructions` mot pour mot, `stated_facts`), `uncertain_facts`, la dernière note et qui l'a écrite (`note_author` : `owner` ou `assistant`). Cinq au plus, l'auteur d'abord. |
| `rules` | Toutes les règles rattachées à la situation, puis sept générales par moment : leur numéro, leur texte et leur `source` (`stated_by_owner`, ou `inferred` quand l'agent l'a déduite) ; `rule show` pour le reste. |
| `state` | `already_replied` (après ce message, même discussion), `open_proposal` (`outdated_proposal` quand le titulaire, ou l'agent pour lui, a répondu après qu'elle a été écrite : un fait, avec la commande qui la range ; dans un groupe elle reste `open_proposal`, avec `to_note`), `last_exchange`, `next_meeting` (sous sept jours), `next_one_to_one` (leur réunion à deux sous dix jours, quand rien n'a été décidé : un message peut l'annuler, à noter par `agenda decision`). |
| `maybe_forgotten` | Sujet absent (avec ceux déjà vus avec cette personne ou cette discussion), pièces non lues, aucun ticket noté alors que le sujet a un projet de suivi. Sujet et ticket : seulement pour un message d'autrui. |
| `to_verify` | Une ligne d'entretien au plus, sur une règle qu'on vient de montrer (voir [L'entretien des règles](#lentretien-des-règles)). |
| `maybe_useful` | Trois messages ou rendez-vous au plus qui ressemblent, `uncertain`. |

Une partie vide ne sort pas. `cut_parts` dit ce qui est coupé, avec la commande pour la suite. Rien ne traverse les espaces : l'espace vient du message, de la discussion ou de `--space` ; s'il y en a plusieurs et qu'aucun n'est connu, le dernier échange, les rendez-vous et la recherche ne sortent pas, et le bloc le dit.

| Commande | Moments des règles | Ce qu'elle rend |
| :--- | :--- | :--- |
| `brief` | `writing`, ou `--moment` ; `writing` aussi pour les règles d'un sujet connu | `to_know`, en court (tout sur la première personne, seulement qui sont les autres et les `instructions` du titulaire sur elles ; rien de dit deux fois), `recent_messages`, et `meeting_at_stake` quand une règle du moment `meeting` vaut ici |
| `wakeup show` | `message_received` | `to_know` par discussion, sans `maybe_useful` |
| `propose` | `writing`, `owner_card` | `to_know` (sans `maybe_useful` ni `to_verify`, conservés dans `brief`), et `card` : le message reçu mot pour mot, puis la réponse proposée, prête à montrer au titulaire |
| `preflight open` | `writing` ; `meeting` aussi pour l'agenda | `to_know` (sans `maybe_useful` ni `to_verify`, conservés dans `brief`), avec les règles à trier |
| `message qualify --topic` | `message_received`, `writing` | `rules` du sujet, et `project_agent` |
| `message qualify --status closed\|ignored`, `wakeup close` | `closing` | `rules` ; `what_is_left` quand le sujet a un projet de suivi et qu'aucun ticket n'est noté (jamais pour un message du titulaire, ni ignoré) |
| `proposal decide`, corrigée ou refusée | | `rules_shown` pour cette proposition, et la question à se poser |
| `welcome` | `resuming` | `rules`, et `rules_to_sort`, leur nombre à trier ; `other_rules` dit combien d'autres règles sont en vigueur, pour quels moments, et nomme `rule list` (une clé à portée ne compte que celles qu'elle peut lire) |

`context message` sert à creuser : le texte entier, dix messages, la fiche de la personne, les trois dernières réponses et entrées du journal (leur début ; `log list` pour la suite). Elle ne rend pas les règles, et renvoie à `brief`.

La table `rule_shown` (migration 38) note chaque règle montrée : le moment, la date, la proposition s'il y en a une. Seules les commandes qui écrivent déjà la remplissent : jamais `brief`, ni un second `wakeup show`.

Cœur pur : `internal/core/a_savoir.go` ; lecture : `cmd/visum/read_brief.go`.

## L'entretien des règles

La famille `rule` de `learning signals` dit quelles règles demandent un soin. Un signal ne change rien : il donne la commande. Tout se compte sur des dates, des liens et la trace `rule_shown` ; seul `duplicate` se fie aux mots, et se dit incertain. Les règles à trier ne donnent qu'un signal, leur nombre.

| Signal (clé) | Quand |
| :--- | :--- |
| `rule:misfollowed:ID` | Une règle rattachée, montrée pour deux propositions corrigées ou refusées en 30 jours |
| `rule:correction:PROPOSITION` | Le titulaire a corrigé ou refusé, et ni règle, ni fait, ni style n'a été noté sous 24 heures (30 derniers jours) |
| `rule:ended:ID` | Sa date de fin est passée |
| `rule:too_many:MOMENT` | Plus de sept règles générales pour un moment |
| `rule:pointless:ID` | Toutes ses personnes sont archivées, ou tous ses sujets muets depuis 60 jours |
| `rule:unconfirmed:ID` | Déduite, pas dite par le titulaire |
| `rule:duplicate:ID-ID` | Deux règles du même moment se ressemblent (demande le modèle de recherche) |
| `rule:unused:ID` | Jamais montrée en 30 jours, alors que son moment s'est présenté |
| `rule:to_sort:all` | Règles reprises, pas encore rattachées |

- **Où** : `to_know.to_verify`, une ligne, pas deux fois la même en sept jours ; `learning` au point de la revue hebdomadaire, cinq signaux au plus toutes familles confondues, avec le total ; `learning signals`, `welcome`. Le meilleur signal de chaque sorte vient d'abord.
- **Répondre** : garder (`learning postpone CLE --days 90`), rattacher (`rule attach`), remplacer (`rule add --replaces`), confirmer (`rule confirm ID --approval …`), retirer (`rule remove`).

## Points de détail

- **`to-handle --checkpoint`** : sans valeur, le point courant (le dernier point sonné aujourd'hui, toutes portées, sinon le premier du jour). « Depuis le point précédent » ne liste que des messages arrivés depuis le curseur `point_precedent` dont l'état dérivé attend quelqu'un (`to_handle`, `to_validate`, `to_confirm`, `to_read`), ou, au premier point, depuis la veille 00:00 Paris (ou la création de la base si plus récente). Le texte et le `--json` sont le même résultat. `--checkpoint` est une lecture pure (il n'avance rien : c'est `checkpoint close`). Les envois automatiques non rapportés (compteur `reports` du réveil, liste du point, `report deliveries`) viennent d'UNE seule fonction (auto, non simulés, hors chat de notes, sans lien `bridge/compte_rendu`) ; `checkpoint close` les marque rapportés comme `report deliveries`.
- **Identités** (visum#144) : une personne se reconnaît à un **identifiant certain** (id de compte, adresse), **jamais à son nom** ; chaque identifiant porte le système et le compte où il a été vu. Un compte ou une adresse inconnus deviennent une personne distincte `to_qualify` ; quand les membres d'un chat donnent à la fois le compte et l'adresse, cela les relie. Une ressemblance (même nom, alias commun, identifiant commun, même membre de chat) n'est qu'une **suggestion** : `maybe_same_as` dans `message show`, `wakeup show`, `person show` et `context`, avec la commande qui réunit les deux fiches (`if_same`) et celle qui les déclare distinctes (`if_different` : `person distinct A B`, la suggestion ne revient plus) ; `people_to_match` dans `welcome` compte les paires qui restent. **Une suggestion ne bloque et ne déclenche rien** ; c'est l'agent qui tranche. Les rattachements faits par le nom avant cette règle restent valables : `person identities --by-name` les liste, `person identity-confirm N…` garde les bons, `person identity-unlink N…` retire les faux (les messages passés gardent leur auteur). Règles pures `internal/core/memory_identities.go` et `internal/core/memory_fusion_plan.go`.
- **Personnes** : `person show|fact|trust|alias`, `context person` résolvent id, slug exact, sinon nom/alias (un seul score >= 0,8 : pris avec avertissement « résolu depuis ... » ; plusieurs, ou des homonymes exacts : refus qui liste les candidats). Une clé phonétique d'une lettre ne rapproche plus deux noms.
- **Nature d'un expéditeur décidée par le titulaire** (visum#355, visum#671) : Visum ne trie jamais les expéditeurs tout seul. Tout nouveau numéro ou adresse devient une fiche contact, créée `humain` ; une nature `machine` ou `liste` déclarée par le titulaire est gardée par les collectes suivantes. L'agent propose les fiches qui ressemblent à des services (`person inventory --nature humain` liste les candidats) ; seul le titulaire décide, avec `person nature REF --nature humain|machine|liste --approval « … »` (la parole du titulaire est exigée, tracée comme toute parole ; la fiche du titulaire n'est pas reclassable). La décision vit sur la fiche et les collectes suivantes la gardent.
- <a id="personnes-scellees"></a>**Personnes scellées** (visum#352, visum#668, visum#695, visum#700) : seul le titulaire ferme une personne, avec `person seal ID|SLUG --approval « … »`, et la rouvre avec `person unseal ID|SLUG --approval « … »` (parole exigée dans les deux cas ; la fiche du titulaire ne se scelle pas). Les messages d'une personne scellée ne sont plus stockés ni montrés, et rien ne lui est envoyé. Sceller deux fois de la même façon ne change rien (`changed: false`, le premier instant est gardé).
  - **Deux états (#914)**. `person seal ID` seul est un scellé **complet** : rien n'est lu et rien n'est écrit. `person seal ID --allow-writing` scelle la **lecture** seulement : tout ce qui précède vaut pour lire, stocker, montrer, chercher et réveiller, et un **nouveau** message ou mail vers la personne peut encore partir, **sur l'accord du titulaire pour son texte** — jamais sur un mandat, jamais automatiquement. Répondre à un message ou le transférer, réagir et écrire à l'agenda restent refusés (`person_sealed`). Une écriture qui passe avertit que la réponse de cette personne ne sera pas montrée, pour que l'agent dise au titulaire d'aller la lire lui-même. La proposition et le pré-vol d'un tel nouveau message, écrits depuis le scellé, restent lisibles sans limite pour que le titulaire puisse l'approuver ; tout ce qui est plus ancien reste caché. Relancer `seal` avec ou sans l'option fait passer la personne d'un état à l'autre ; `person show` répond `seal` : `full` (complet) ou `reading` (lecture). Une clé cliente à périmètre limité n'écrit à aucune personne scellée, dans les deux états : voir ci-dessous. Les personnes scellées avant cette option le restent complètement.
  - **Sous une clé limitée**, une écriture qui atteindrait une personne scellée — par sa fiche, par son adresse, ou dans un groupe dont elle est membre — répond `outside_reach`, sans nommer personne ni dire pourquoi : le titulaire ou un agent sans limite l'écrit. Cette clé lit toujours le groupe ; la personne scellée est retirée de ses membres, des destinataires d'un mail et des réactions, et `message show` dit qu'un participant n'est pas montré. Dans une conversation où participe une personne scellée, ou pour une proposition ou un pré-vol qui la nomme par sa fiche ou son adresse, cette clé ne trouve que ce qu'elle a écrit elle-même depuis le scellé ; le reste répond comme un numéro qui n'existe pas.
  - `--purge` scelle, puis **compte** les messages scellés déjà stockés de cette personne (ceux qu'elle a écrits, et ceux des conversations scellées auxquelles elle participe), ce qui s'y rattache, et ses dépôts de texte dérivé. Rien n'est supprimé, seuls des nombres sont affichés. Une commande par personne ; relancez le comptage à sec après `--apply` jusqu'à ce qu'il affiche zéro (les participants d'une conversation étant déduits des messages et destinataires, une conversation dont les autres participants n'apparaissaient que comme destinataires des mails purgés peut devenir scellée une fois ces mails supprimés).
  - `--purge --apply` scelle, sauvegarde la base (si la sauvegarde échoue, rien n'est supprimé ; le sceau reste), puis supprime en une transaction : les messages, leurs entrées d'index plein texte et sémantique, les lignes de pièces jointes et chemins enregistrés (`piece_fichier`), destinataires (tous rôles d'adresse), champs typés du courriel (`message_mail`, et un identifiant de liste de diffusion qu'aucun autre courriel ne nomme), réactions, statuts, liens, liens de réveil, cibles de règle (des messages purgés et dossiers scellés seuls), propositions (avec réponses et `rule_shown`), pré-vols (avec qualifications différées), entrées de journal (`journal`, `journal_personne`, `lecon.journal_id=NULL`), notes (toutes versions, ouvertes et closes, sur la personne, ses conversations scellées, les dossiers scellés seuls, et les messages/pièces purgés ou manquants), styles du titulaire (`style_titulaire` sur la personne ou ses conversations scellées), dossiers scellés seuls (avec état, membres, liens, notes, journal), réveils de messages dont tous les messages liés sont purgés, et historique des changements (y compris `envoi` `destinataires_refuses` et titres de conversations scellées). Les dossiers partagés et règles permanentes restent ; une règle qui n'aurait plus aucune cible est retirée, pour ne pas devenir générale. Les réveils mixtes liés à un message purgé voient `detail` et `notify_detail` vidés ; le titre de chaque conversation scellée de la personne est vidé (`canal.titre=NULL`) ; les réponses (`message.repond_a_id=NULL`) et lignes d'envoi (`envoi.message_id=NULL`, `envoi.proposition_id=NULL`) gardent leur ligne pour le comptage et perdent leur renvoi. `--apply` sans `--purge` est une erreur d'usage.
  - Les fichiers de pièces jointes enregistrés (`piece_fichier`, depuis la migration 46) sont supprimés du disque après la validation ; seuls les fichiers téléchargés avant la migration 46 restent non suivis (`attachment_files.untracked`), videz les anciens fichiers du dossier des pièces à la main si besoin.
  - `unseal` ne restaure jamais les lignes purgées.
  - `data` en JSON : `{"person": 12, "slug": "sam-example", "changed": true, "sealed_at": "…", "purge": null}`. Avec `--purge`, `purge` vaut `{"dry_run": true, "counts": {"messages": 4, "attachments": 1, "downloaded_attachments": 1, "full_text_entries": 4, "semantic_entries": 6, "recipients": 3, "reactions": 0, "status_entries": 4, "links": 2, "history_entries": 1, "conversation_titles": 1, "wakeup_links": 2, "wakeups": 1, "blanked_wakeups": 0, "rule_targets": 0, "withdrawn_rules": 0, "notes": 1, "proposals": 1, "proposal_answers": 1, "preflights": 1, "deferred_qualifications": 0, "log_entries": 1, "styles": 1, "cases": 0, "detached_replies": 0, "detached_sends": 0}, "attachment_files": {"recorded": 1, "untracked": 0}, "backup": null, "note": "…"}` ; avec `--apply`, `dry_run` vaut `false`, `attachment_files` vaut `{"deleted": 1, "missing": 0, "failed": 0, "untracked": 0}`, et `backup` donne le chemin de la copie. `unseal` répond `person`, `slug`, `changed` et `note`.
