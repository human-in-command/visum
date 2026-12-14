"""SQLite schema of Visum: one chain of numbered migrations, the same for every installation.

`depot.migrer` applies them in order, each in its own transaction; `PRAGMA user_version` holds the number of the
last one applied.

- `MIGRATIONS[BASE]` is the starting schema: the one Visum 0.3.2 shipped, kept byte for byte. A new database
  receives it, then every later migration (24, 25, ...).
- Visum 0.3.2 numbered that schema « 1 ». A database it created (`user_version` = VERSION_0_3_2) is recognised by its
  tables (`reconnaitre`), renumbered BASE without any other change, then receives the later migrations.
- A database below BASE that is not a 0.3.2 one predates this chain: it is refused, never guessed at.
- Add a migration, never modify a delivered one (BASE included). `tests/test_schema.py` holds the tables and columns
  the chain must produce: a new migration updates them in the same change.

Conventions:
- Every table: id INTEGER PRIMARY KEY, cree_le (UTC, ISO 8601 « 2026-10-16T09:59:04Z »).
- Versioned table: valide_du, valide_au (NULL = current), remplace_id. Changing a value closes the row and opens
  a new one (see depot.versionner).
- State log: *_etat tables are append-only; the etat column of the object is only a cache.
- Every change to a reference table goes through depot.py, which writes `historique`.
"""
import re

MIGRATIONS = {}

BASE = 23           # first migration of the chain: the 0.3.2 schema
VERSION_0_3_2 = 1   # `user_version` of a database created by Visum 0.3.2

MIGRATIONS[BASE] = """
CREATE TABLE personne (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  slug TEXT NOT NULL UNIQUE, nom TEXT NOT NULL,
  nature TEXT NOT NULL DEFAULT 'humain' CHECK (nature IN ('humain','machine','liste')),
  categorie TEXT, est_titulaire INTEGER NOT NULL DEFAULT 0, archive_le TEXT
, fusionnee_dans_id INTEGER REFERENCES personne(id));

CREATE TABLE relation (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  de_personne_id INTEGER NOT NULL REFERENCES personne(id), vers_personne_id INTEGER NOT NULL REFERENCES personne(id),
  type TEXT NOT NULL, source TEXT NOT NULL DEFAULT 'suppose', parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES relation(id)
);

CREATE TABLE confiance (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  personne_id INTEGER NOT NULL REFERENCES personne(id),
  niveau TEXT NOT NULL CHECK (niveau IN ('a_qualifier','moyenne','haute')),
  raison TEXT, source TEXT NOT NULL DEFAULT 'suppose', parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES confiance(id)
);

CREATE TABLE groupe (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  slug TEXT NOT NULL UNIQUE, nom TEXT NOT NULL
);

CREATE TABLE groupe_membre (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  groupe_id INTEGER NOT NULL REFERENCES groupe(id), personne_id INTEGER NOT NULL REFERENCES personne(id),
  parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES groupe_membre(id)
);

CREATE TABLE depot (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  nom TEXT NOT NULL UNIQUE, chemin TEXT, traite TEXT, indices TEXT,
  valide_du TEXT, valide_au TEXT, remplace_id INTEGER REFERENCES depot(id)
, statut_routage TEXT NOT NULL DEFAULT 'a_qualifier'
  CHECK (statut_routage IN ('qualifie','a_qualifier')));

CREATE TABLE personne_sujet (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  personne_id INTEGER NOT NULL REFERENCES personne(id), sujet_id INTEGER NOT NULL REFERENCES sujet(id),
  role TEXT, source TEXT NOT NULL DEFAULT 'import',
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES personne_sujet(id)
);

CREATE TABLE dossier_personne (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  dossier_id INTEGER NOT NULL REFERENCES dossier(id), personne_id INTEGER NOT NULL REFERENCES personne(id), role TEXT,
  UNIQUE (dossier_id, personne_id)
);

CREATE TABLE canal_membre (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  canal_id INTEGER NOT NULL REFERENCES canal(id), personne_id INTEGER REFERENCES personne(id),
  mail TEXT, nom TEXT, attendu INTEGER NOT NULL DEFAULT 0, vu_le TEXT, parti_le TEXT
);

CREATE TABLE passe (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  debut TEXT NOT NULL, fin TEXT, connecteur TEXT NOT NULL, nouveaux INTEGER NOT NULL DEFAULT 0,
  erreurs TEXT, mode TEXT NOT NULL DEFAULT 'reel' CHECK (mode IN ('ombre','reel','a_sec'))
, compte_id INTEGER REFERENCES compte(id));

CREATE VIRTUAL TABLE message_fts USING fts5 (objet, corps_texte, content='message', content_rowid='id');

CREATE TABLE message_statut (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  message_id INTEGER NOT NULL REFERENCES message(id),
  statut TEXT NOT NULL CHECK (statut IN ('nouveau','a_lire','a_repondre','propose','envoye','clos','ignore')),
  le TEXT NOT NULL, par TEXT NOT NULL DEFAULT 'code', raison TEXT, parole_id INTEGER REFERENCES parole(id)
);

CREATE TABLE piece (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  message_id INTEGER NOT NULL REFERENCES message(id), ref_piece TEXT, nom TEXT, type TEXT, taille INTEGER,
  lue_le TEXT
, genre TEXT NOT NULL DEFAULT 'fichier' CHECK (genre IN ('fichier','image')));

CREATE TABLE evenement_participant (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  evenement_id INTEGER NOT NULL REFERENCES evenement(id), personne_id INTEGER REFERENCES personne(id),
  nom TEXT, mail TEXT, reponse TEXT
, role TEXT CHECK (role IS NULL OR role IN ('requis','facultatif','ressource')));

CREATE TABLE journal (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  le TEXT NOT NULL,
  type TEXT NOT NULL CHECK (type IN ('interaction','correction','lecon','operation','audit')),
  titre TEXT NOT NULL, texte TEXT, personne_id INTEGER REFERENCES personne(id), dossier_id INTEGER REFERENCES dossier(id),
  sujet_id INTEGER REFERENCES sujet(id), message_id INTEGER REFERENCES message(id),
  parole_id INTEGER REFERENCES parole(id), ticket TEXT
);

CREATE TABLE journal_personne (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  journal_id INTEGER NOT NULL REFERENCES journal(id), personne_id INTEGER NOT NULL REFERENCES personne(id),
  UNIQUE (journal_id, personne_id)
);

CREATE TABLE lecon (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  texte TEXT NOT NULL,
  categorie TEXT NOT NULL DEFAULT 'pattern' CHECK (categorie IN ('outil','tri','ton','fuseau','verification','pattern')),
  journal_id INTEGER REFERENCES journal(id), parole_id INTEGER REFERENCES parole(id),
  statut TEXT NOT NULL DEFAULT 'active' CHECK (statut IN ('active','obsolete')), obsolete_le TEXT
);

CREATE TABLE decision (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  texte TEXT NOT NULL,
  categorie TEXT NOT NULL DEFAULT 'conduite' CHECK (categorie IN ('conduite','organisation','outil','relation')),
  portee_table TEXT, portee_id INTEGER, parole_id INTEGER REFERENCES parole(id), ticket TEXT, dite_le TEXT,
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES decision(id)
);

CREATE TABLE reveil_message (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  reveil_id INTEGER NOT NULL REFERENCES reveil(id), message_id INTEGER NOT NULL REFERENCES message(id),
  UNIQUE (reveil_id, message_id)
);

CREATE TABLE mandat_etat (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  mandat_id INTEGER NOT NULL REFERENCES mandat(id),
  etat TEXT NOT NULL CHECK (etat IN ('propose','actif','refuse','revoque','expire')),
  le TEXT NOT NULL, par TEXT NOT NULL DEFAULT 'assistant', parole_id INTEGER REFERENCES parole(id), raison TEXT
);

CREATE TABLE regle_mode (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  mandat_id INTEGER REFERENCES mandat(id),     -- NULL = défaut système (actif d'office)
  canal_id INTEGER REFERENCES canal(id), canal_type TEXT,
  personne_id INTEGER REFERENCES personne(id), groupe_id INTEGER REFERENCES groupe(id),
  sujet_id INTEGER REFERENCES sujet(id),
  envoi TEXT NOT NULL CHECK (envoi IN ('auto','proposition','jamais')),
  marque TEXT NOT NULL DEFAULT 'marquee' CHECK (marque IN ('marquee','ninja')),
  texte_marque TEXT, defaut_systeme INTEGER NOT NULL DEFAULT 0
, compte_id INTEGER REFERENCES compte(id), espace_id INTEGER REFERENCES espace(id), outil TEXT);

CREATE TABLE canal_garde (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  canal_id INTEGER NOT NULL REFERENCES canal(id),
  type TEXT NOT NULL CHECK (type IN ('membres_exacts','terme_interdit')), valeur TEXT NOT NULL,
  parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES canal_garde(id)
);

CREATE TABLE regle_urgence (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  type TEXT NOT NULL CHECK (type IN ('personne','mot','changement')),
  personne_id INTEGER REFERENCES personne(id), motif TEXT NOT NULL,
  effet TEXT NOT NULL DEFAULT 'reveil_immediat' CHECK (effet IN ('reveil_immediat','point_suivant','ignorer')),
  parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES regle_urgence(id)
);

CREATE TABLE reglage (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  cle TEXT NOT NULL UNIQUE, valeur TEXT, maj_le TEXT, parole_id INTEGER REFERENCES parole(id)
);

CREATE TABLE proposition (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  message_id INTEGER REFERENCES message(id), canal_id INTEGER REFERENCES canal(id),
  destinataires TEXT, texte TEXT, options TEXT,
  regle_mode_id INTEGER REFERENCES regle_mode(id), envoi_calcule TEXT, marque_calculee TEXT,
  jugement_auto TEXT CHECK (jugement_auto IN ('oui','non')), jugement_raison TEXT,
  action TEXT NOT NULL DEFAULT 'rien' CHECK (action IN ('rien','propose','envoye')),
  canal_fil INTEGER, canal_msg INTEGER,
  etat TEXT NOT NULL DEFAULT 'ouverte' CHECK (etat IN ('ouverte','decidee','envoyee','abandonnee'))
);

CREATE TABLE "reponse_titulaire" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  proposition_id INTEGER NOT NULL REFERENCES proposition(id),
  reponse TEXT NOT NULL CHECK (reponse IN ('valide_tel_quel','corrige','refuse','sans_suite')),
  texte_final TEXT, parole_id INTEGER REFERENCES parole(id),
  verdict TEXT NOT NULL DEFAULT 'a_constater' CHECK (verdict IN ('juste','a_tort_prudent','a_tort_audacieux','a_constater')),
  remarque TEXT
);

CREATE TABLE preflight (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  expire_le TEXT NOT NULL,
  action TEXT NOT NULL CHECK (action IN ('message','mail','agenda','reaction')),
  canal_id INTEGER NOT NULL REFERENCES canal(id),
  destinataires TEXT NOT NULL CHECK (json_valid(destinataires)),
  sujet_id INTEGER REFERENCES sujet(id), sujet_texte TEXT NOT NULL,
  engagement TEXT NOT NULL CHECK (engagement IN ('oui','non')),
  message_id INTEGER REFERENCES message(id),
  contexte TEXT CHECK (contexte IS NULL OR json_valid(contexte)),
  mode TEXT CHECK (mode IS NULL OR json_valid(mode)),
  etat TEXT NOT NULL DEFAULT 'ouvert' CHECK (etat IN ('ouvert','confirme','consomme','expire','annule')),
  texte_sha256 TEXT, texte_confirme TEXT, confirme_le TEXT, consomme_le TEXT,
  envoi_id INTEGER REFERENCES envoi(id),
  par TEXT NOT NULL DEFAULT 'assistant', evenement_id INTEGER REFERENCES evenement(id), messages_vus TEXT CHECK (messages_vus IS NULL OR json_valid(messages_vus)), relu_le TEXT, a_reconfirmer INTEGER NOT NULL DEFAULT 0 CHECK (a_reconfirmer IN (0,1)), mail_operation TEXT
  CHECK (mail_operation IS NULL OR mail_operation IN ('transferer','repondre','creer')), destinataires_mail TEXT CHECK (destinataires_mail IS NULL OR json_valid(destinataires_mail)), objet_confirme TEXT, pieces_jointes TEXT CHECK (pieces_jointes IS NULL OR json_valid(pieces_jointes)), mail_sha256 TEXT, compte_id INTEGER REFERENCES compte(id), espace_id INTEGER REFERENCES espace(id),
  CHECK (etat NOT IN ('confirme','consomme') OR texte_sha256 IS NOT NULL)
);

CREATE TABLE message_destinataire (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  message_id INTEGER NOT NULL REFERENCES message(id), personne_id INTEGER REFERENCES personne(id),
  nom TEXT, mail TEXT, role TEXT NOT NULL CHECK (role IN ('to','cc'))
);

CREATE TABLE agenda_lien (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  bloc_evenement_id INTEGER NOT NULL REFERENCES evenement(id),
  invitation_evenement_id INTEGER NOT NULL REFERENCES evenement(id),
  statut TEXT NOT NULL DEFAULT 'propose' CHECK (statut IN ('propose','confirme')),
  retrait_propose_le TEXT, retire_le TEXT, raison TEXT, parole_id INTEGER REFERENCES parole(id),
  par TEXT NOT NULL DEFAULT 'assistant',
  CHECK (bloc_evenement_id <> invitation_evenement_id),
  CHECK (statut <> 'confirme' OR parole_id IS NOT NULL)
);

CREATE TABLE fusion_personne (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  garde_id INTEGER NOT NULL REFERENCES personne(id), absorbe_id INTEGER NOT NULL REFERENCES personne(id),
  par TEXT NOT NULL DEFAULT 'assistant', parole_id INTEGER REFERENCES parole(id),
  a_sec INTEGER NOT NULL DEFAULT 0 CHECK (a_sec IN (0,1)),
  deplacements TEXT NOT NULL CHECK (json_valid(deplacements))
);

CREATE TABLE embedding (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  objet_table TEXT NOT NULL, objet_id INTEGER NOT NULL, modele TEXT NOT NULL, dim INTEGER NOT NULL,
  hash_texte TEXT NOT NULL, vecteur BLOB NOT NULL, maj_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE embedding_etat (
  cle TEXT PRIMARY KEY, valeur TEXT, maj_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE "envoi" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  proposition_id INTEGER REFERENCES proposition(id), message_id INTEGER REFERENCES message(id),
  canal_id INTEGER REFERENCES canal(id), ref_message TEXT,
  mode TEXT NOT NULL CHECK (mode IN ('auto','valide')), marque TEXT,
  mandat_id INTEGER REFERENCES mandat(id), regle_mode_id INTEGER REFERENCES regle_mode(id),
  parole_id INTEGER REFERENCES parole(id), taille INTEGER, http INTEGER, le TEXT NOT NULL,
  simule INTEGER NOT NULL DEFAULT 0,
  type TEXT NOT NULL DEFAULT 'message' CHECK (type IN ('message','reaction','agenda','mail')),
  evenement_id INTEGER REFERENCES evenement(id), operation TEXT
    CHECK (operation IS NULL OR operation IN ('repondre','creer','modifier','supprimer','transferer')),
  cle_agenda TEXT,
  cle_mail TEXT
, compte_id INTEGER REFERENCES compte(id), espace_id INTEGER REFERENCES espace(id));

CREATE TABLE signal_apprentissage (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  cle TEXT NOT NULL UNIQUE,
  famille TEXT NOT NULL CHECK (famille IN ('confiance','fiche','style','sujet','dossier','mandat')),
  etat TEXT NOT NULL CHECK (etat IN ('emis','reporte','ignore')),
  jusqu_a TEXT,
  raison TEXT,
  emis_le TEXT,
  maj_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE "personne_alias" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  personne_id INTEGER NOT NULL REFERENCES personne(id), alias TEXT NOT NULL, alias_normalise TEXT NOT NULL,
  origine TEXT NOT NULL DEFAULT 'signature' CHECK (origine IN ('dictee','annuaire','signature','correction_titulaire','import')),
  parole_id INTEGER REFERENCES parole(id),
  UNIQUE (personne_id, alias_normalise)
);

CREATE TABLE "fait_personne" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  personne_id INTEGER NOT NULL REFERENCES personne(id), attribut TEXT NOT NULL, valeur TEXT NOT NULL,
  source TEXT NOT NULL CHECK (source IN ('dit_titulaire','referentiel','observe','deduit','suppose')),
  preuve TEXT, parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES fait_personne(id)
);

CREATE TABLE "sujet" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  slug TEXT NOT NULL UNIQUE, libelle TEXT NOT NULL, depot_id INTEGER REFERENCES depot(id),
  perimetre TEXT NOT NULL DEFAULT 'assistant'
    CHECK (perimetre IN ('assistant','agent_de_projet','titulaire_seul','ne_pas_traiter')),
  projet_tracker TEXT, mots_cles TEXT
);

CREATE TABLE "dossier" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  titre TEXT NOT NULL, sujet_id INTEGER REFERENCES sujet(id),
  etat TEXT NOT NULL DEFAULT 'ouvert' CHECK (etat IN ('ouvert','attente_titulaire','attente_tiers','clos','abandonne')),
  echeance TEXT, ne_jamais_relancer INTEGER NOT NULL DEFAULT 0, ouvert_le TEXT, clos_le TEXT
);

CREATE TABLE "dossier_etat" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  dossier_id INTEGER NOT NULL REFERENCES dossier(id),
  etat TEXT NOT NULL CHECK (etat IN ('ouvert','attente_titulaire','attente_tiers','clos','abandonne')),
  le TEXT NOT NULL, par TEXT NOT NULL DEFAULT 'assistant', raison TEXT, parole_id INTEGER REFERENCES parole(id)
);

CREATE TABLE "message" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  canal_id INTEGER NOT NULL REFERENCES canal(id),
  ref_message TEXT UNIQUE, ref_conversation TEXT, internet_message_id TEXT,
  repond_a_id INTEGER REFERENCES message(id),
  auteur_personne_id INTEGER REFERENCES personne(id), auteur_nom TEXT, auteur_mail TEXT,
  de_titulaire INTEGER NOT NULL DEFAULT 0, recu_le TEXT NOT NULL, objet TEXT, corps_texte TEXT,
  a_pieces INTEGER NOT NULL DEFAULT 0, sujet_id INTEGER REFERENCES sujet(id), dossier_id INTEGER REFERENCES dossier(id),
  urgence TEXT NOT NULL DEFAULT 'aucune' CHECK (urgence IN ('immediate','point','aucune')),
  regle_urgence_id INTEGER, statut TEXT NOT NULL DEFAULT 'nouveau'
    CHECK (statut IN ('nouveau','a_lire','a_repondre','propose','envoye','clos','ignore')),
  echeance_relance TEXT, passe_id INTEGER REFERENCES passe(id)
, sujet_source TEXT CHECK (sujet_source IN ('herite','explicite')), emetteur TEXT
  CHECK (emetteur IS NULL OR emetteur IN ('titulaire','assistant','assistant_presume','autrui')), reveil_reporte_le TEXT, reveil_reporte_info TEXT CHECK (reveil_reporte_info IS NULL OR json_valid(reveil_reporte_info)));

CREATE TABLE "note" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  objet_table TEXT NOT NULL, objet_id INTEGER NOT NULL, texte TEXT NOT NULL,
  auteur TEXT NOT NULL DEFAULT 'assistant' CHECK (auteur IN ('assistant','titulaire')),
  source TEXT, parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES note(id)
);

CREATE TABLE "historique" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  table_nom TEXT NOT NULL, ligne_id INTEGER NOT NULL, champ TEXT NOT NULL, avant TEXT, apres TEXT,
  par TEXT NOT NULL DEFAULT 'code' CHECK (par IN ('code','assistant','titulaire')),
  parole_id INTEGER REFERENCES parole(id), le TEXT NOT NULL
);

CREATE TABLE "mandat" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  titre TEXT NOT NULL, texte TEXT,
  origine TEXT NOT NULL CHECK (origine IN ('titulaire','suggere','assistant','import')),
  etat TEXT NOT NULL DEFAULT 'propose' CHECK (etat IN ('propose','actif','refuse','revoque','expire')),
  parole_id INTEGER REFERENCES parole(id), actif_du TEXT, expire_le TEXT,
  supervision TEXT NOT NULL DEFAULT 'compte_rendu_chaque'
    CHECK (supervision IN ('compte_rendu_chaque','compte_rendu_point','aucun','selon_phase')),
  justification TEXT, ticket TEXT
, engagement INTEGER NOT NULL DEFAULT 0 CHECK (engagement IN (0,1)));

CREATE TABLE "reveil" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  le TEXT NOT NULL, agent TEXT NOT NULL,
  motif TEXT NOT NULL CHECK (motif IN ('titulaire','canal_auto','urgent','message_entrant','sujet_a_cadrer','point','sante','relance')),
  detail TEXT, notify_ok INTEGER, notify_detail TEXT, pris_en_compte_le TEXT,
  suite TEXT CHECK (suite IN ('agi','rien'))
);

CREATE TABLE "style_titulaire" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  personne_id INTEGER REFERENCES personne(id), groupe_id INTEGER REFERENCES groupe(id),
  canal_type TEXT CHECK (canal_type IS NULL OR canal_type IN
    ('conversation_mail','chat_1a1','chat_groupe','canal_equipe','notes','agenda')),
  canal_id INTEGER REFERENCES canal(id), sujet_id INTEGER REFERENCES sujet(id),
  tutoiement TEXT NOT NULL DEFAULT 'inconnu' CHECK (tutoiement IN ('tu','vous','variable','inconnu')),
  registre TEXT NOT NULL DEFAULT 'inconnu'
    CHECK (registre IN ('familier','cordial','neutre','formel','technique','inconnu')),
  longueur TEXT NOT NULL DEFAULT 'inconnu' CHECK (longueur IN ('courte','moyenne','detaillee','variable','inconnu')),
  ouverture TEXT, cloture TEXT,
  emojis TEXT NOT NULL DEFAULT 'inconnu' CHECK (emojis IN ('jamais','rare','frequent','inconnu')),
  langue TEXT, notes TEXT,
  exemples TEXT CHECK (exemples IS NULL OR json_valid(exemples)),
  confiance TEXT NOT NULL DEFAULT 'faible' CHECK (confiance IN ('faible','moyenne','haute')),
  source TEXT NOT NULL CHECK (source IN ('observe','deduit','suppose','dit_titulaire')),
  statut TEXT NOT NULL DEFAULT 'propose' CHECK (statut IN ('propose','valide','refuse')),
  parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES "style_titulaire"(id),
  CHECK (source <> 'dit_titulaire' OR parole_id IS NOT NULL),
  CHECK (statut <> 'valide' OR (source = 'dit_titulaire' AND parole_id IS NOT NULL))
);

CREATE TABLE "reunion_decision" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  cle TEXT NOT NULL, evenement_id INTEGER REFERENCES evenement(id), ical_uid TEXT,
  decision TEXT NOT NULL CHECK (decision IN
    ('j_y_vais','je_n_y_vais_pas_sans_repondre','je_decline','je_delegue','a_decider','provisoire')),
  raison TEXT,
  source TEXT NOT NULL CHECK (source IN ('dit_titulaire','assistant')),
  parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES reunion_decision(id),
  CHECK (evenement_id IS NOT NULL OR ical_uid IS NOT NULL),
  CHECK (source <> 'dit_titulaire' OR parole_id IS NOT NULL)
);

CREATE TABLE "message_reaction" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  message_id INTEGER NOT NULL REFERENCES message(id),
  reaction TEXT NOT NULL, compte_id TEXT NOT NULL, nom TEXT, personne_id INTEGER REFERENCES personne(id),
  emetteur TEXT NOT NULL CHECK (emetteur IN ('titulaire','assistant','autrui')),
  le TEXT, vu_le TEXT NOT NULL, retiree_le TEXT,
  UNIQUE (message_id, compte_id, reaction)
);

CREATE TABLE "lien" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  objet_table TEXT NOT NULL, objet_id INTEGER NOT NULL,
  systeme TEXT NOT NULL,
  type TEXT NOT NULL, valeur TEXT NOT NULL, libelle TEXT
);

CREATE TABLE "parole" (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  canal_fil INTEGER NOT NULL, canal_msg INTEGER NOT NULL, auteur TEXT, dite_le TEXT,
  citation TEXT,
  statut_verif TEXT NOT NULL CHECK (statut_verif IN ('verifiee','introuvable','auteur_faux','non_verifiee')),
  verifiee_le TEXT, source TEXT NOT NULL DEFAULT 'bridge', ref_externe TEXT,
  UNIQUE (canal_fil, canal_msg)
);

CREATE TABLE espace (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          slug TEXT NOT NULL UNIQUE,
          nom TEXT NOT NULL,
          categorie TEXT NOT NULL DEFAULT 'pro' CHECK (categorie IN ('perso','pro','autre')),
          actif INTEGER NOT NULL DEFAULT 1 CHECK (actif IN (0,1))
        );

CREATE TABLE compte (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          slug TEXT NOT NULL UNIQUE,
          espace_id INTEGER NOT NULL REFERENCES espace(id),
          provider TEXT NOT NULL,
          identifiant TEXT,
          envoi_mode TEXT NOT NULL DEFAULT 'brouillon' CHECK (envoi_mode IN ('brouillon','direct')),
          actif INTEGER NOT NULL DEFAULT 1 CHECK (actif IN (0,1))
        );

CREATE TABLE "identite" (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          personne_id INTEGER NOT NULL REFERENCES personne(id),
          systeme TEXT NOT NULL,
          type TEXT NOT NULL,
          valeur TEXT NOT NULL,
          valide_du TEXT NOT NULL,
          valide_au TEXT,
          remplace_id INTEGER REFERENCES identite(id),
          outil TEXT,
          espace_id INTEGER REFERENCES espace(id)
        );

CREATE TABLE "canal" (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          systeme TEXT NOT NULL,
          type TEXT NOT NULL CHECK (type IN ('conversation_mail','chat_1a1','chat_groupe','canal_equipe','notes','agenda')),
          ref_externe TEXT NOT NULL,
          titre TEXT,
          chaud_jusqu_a TEXT,
          reactif_jusqu_a TEXT,
          compte_id INTEGER REFERENCES compte(id),
          espace_id INTEGER REFERENCES espace(id),
          outil TEXT,
          droits TEXT NOT NULL DEFAULT 'ecriture' CHECK (droits IN ('lecture','ecriture')),
          UNIQUE (systeme, compte_id, ref_externe)
        );

CREATE TABLE "evenement" (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          ref_evenement TEXT NOT NULL,
          ical_uid TEXT,
          sujet TEXT,
          debut TEXT,
          fin TEXT,
          organisateur_id INTEGER REFERENCES personne(id),
          organisateur_nom TEXT,
          en_ligne INTEGER NOT NULL DEFAULT 0,
          annule INTEGER NOT NULL DEFAULT 0,
          modifie_source_le TEXT,
          dossier_id INTEGER REFERENCES dossier(id),
          signature TEXT,
          reponse_titulaire TEXT
            CHECK (reponse_titulaire IS NULL OR reponse_titulaire IN ('none','organizer','tentativelyAccepted','accepted','declined','notResponded')),
          est_organisateur INTEGER NOT NULL DEFAULT 0 CHECK (est_organisateur IN (0,1)),
          montre_comme TEXT,
          toute_journee INTEGER NOT NULL DEFAULT 0 CHECK (toute_journee IN (0,1)),
          type_evenement TEXT,
          signature_agenda TEXT,
          bloc INTEGER NOT NULL DEFAULT 0 CHECK (bloc IN (0,1)),
          vu_le TEXT,
          agenda_id TEXT,
          agenda_nom TEXT,
          canal_id INTEGER REFERENCES canal(id),
          compte_id INTEGER REFERENCES compte(id),
          espace_id INTEGER REFERENCES espace(id),
          UNIQUE (canal_id, ref_evenement)
        );

CREATE TABLE "curseur" (
          id INTEGER PRIMARY KEY,
          cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
          systeme TEXT NOT NULL,
          cle TEXT NOT NULL,
          valeur TEXT,
          maj_le TEXT,
          compte_id INTEGER NOT NULL DEFAULT 0,
          UNIQUE (systeme, compte_id, cle)
        );

CREATE INDEX confiance_pers ON confiance (personne_id);

CREATE INDEX canal_membre_c ON canal_membre (canal_id);

CREATE INDEX message_statut_m ON message_statut (message_id);

CREATE INDEX preflight_etat ON preflight (etat, expire_le);

CREATE UNIQUE INDEX preflight_envoi ON preflight (envoi_id) WHERE envoi_id IS NOT NULL;

CREATE INDEX message_destinataire_m ON message_destinataire (message_id);

CREATE INDEX message_destinataire_p ON message_destinataire (personne_id);

CREATE UNIQUE INDEX message_destinataire_u ON message_destinataire (message_id, COALESCE(lower(mail),''), COALESCE(nom,''), role);

CREATE UNIQUE INDEX agenda_lien_u ON agenda_lien (bloc_evenement_id, invitation_evenement_id);

CREATE INDEX agenda_lien_inv ON agenda_lien (invitation_evenement_id);

CREATE INDEX fusion_personne_absorbe ON fusion_personne (absorbe_id);

CREATE UNIQUE INDEX embedding_u ON embedding (objet_table, objet_id, modele);

CREATE INDEX embedding_modele ON embedding (modele, objet_table);

CREATE UNIQUE INDEX envoi_reel_unique ON envoi (proposition_id)
  WHERE simule=0 AND proposition_id IS NOT NULL AND type='message';

CREATE UNIQUE INDEX envoi_agenda_en_cours ON envoi (cle_agenda)
  WHERE type='agenda' AND simule=0 AND http IS NULL AND cle_agenda IS NOT NULL;

CREATE INDEX envoi_agenda_evt ON envoi (evenement_id) WHERE type='agenda';

CREATE UNIQUE INDEX envoi_mail_en_cours ON envoi (cle_mail)
  WHERE type='mail' AND simule=0 AND http IS NULL AND cle_mail IS NOT NULL;

CREATE INDEX envoi_mail_cle ON envoi (cle_mail) WHERE type='mail';

CREATE INDEX signal_apprentissage_etat ON signal_apprentissage (etat, jusqu_a);

CREATE INDEX alias_norm ON personne_alias (alias_normalise);

CREATE INDEX fait_pers ON fait_personne (personne_id, attribut);

CREATE INDEX message_canal ON message (canal_id, recu_le);

CREATE INDEX message_statut_i ON message (statut);

CREATE INDEX message_conv ON message (ref_conversation);

CREATE INDEX message_emetteur_i ON message (emetteur);

CREATE INDEX message_reporte ON message (reveil_reporte_info) WHERE reveil_reporte_info IS NOT NULL;

CREATE INDEX note_objet ON note (objet_table, objet_id);

CREATE INDEX historique_l ON historique (table_nom, ligne_id);

CREATE INDEX style_titulaire_personne ON "style_titulaire" (personne_id);

CREATE INDEX style_titulaire_en_cours ON "style_titulaire" (valide_au);

CREATE UNIQUE INDEX style_titulaire_perimetre ON "style_titulaire" (
  COALESCE(personne_id,0), COALESCE(groupe_id,0), COALESCE(canal_type,''), COALESCE(canal_id,0),
  COALESCE(sujet_id,0), statut) WHERE valide_au IS NULL AND statut IN ('valide','propose');

CREATE INDEX reunion_decision_cle ON reunion_decision (cle, valide_au);

CREATE INDEX reunion_decision_evt ON reunion_decision (evenement_id);

CREATE INDEX message_reaction_m ON message_reaction (message_id);

CREATE INDEX envoi_ref ON envoi (ref_message);

CREATE INDEX lien_objet ON lien (objet_table, objet_id);

CREATE INDEX lien_valeur ON lien (systeme, valeur);

CREATE INDEX compte_espace ON compte (espace_id);

CREATE INDEX identite_val ON identite (systeme, type, valeur);

CREATE INDEX canal_compte ON canal (compte_id);

CREATE INDEX canal_espace ON canal (espace_id);

CREATE INDEX evenement_canal ON evenement (canal_id);

CREATE INDEX evenement_espace ON evenement (espace_id);

CREATE VIEW v_index AS
  SELECT p.id AS personne_id, p.slug, p.nom, p.categorie,
    (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='fonction' AND f.valide_au IS NULL) AS fonction,
    (SELECT valeur FROM fait_personne f WHERE f.personne_id=p.id AND f.attribut='organisation' AND f.valide_au IS NULL) AS organisation,
    (SELECT niveau FROM confiance c WHERE c.personne_id=p.id AND c.valide_au IS NULL) AS confiance,
    (SELECT COUNT(*) FROM dossier_personne dp JOIN dossier d ON d.id=dp.dossier_id
       WHERE dp.personne_id=p.id AND d.etat NOT IN ('clos','abandonne')) AS dossiers_ouverts,
    (SELECT COUNT(*) FROM message m WHERE m.auteur_personne_id=p.id AND m.statut='a_repondre') AS a_repondre,
    (SELECT le FROM v_derniere_interaction v WHERE v.personne_id=p.id) AS derniere_interaction
  FROM personne p WHERE p.archive_le IS NULL;

CREATE VIEW v_registre AS
  SELECT pr.id AS proposition_id, pr.cree_le, pr.message_id, pr.canal_id, pr.destinataires,
    pr.jugement_auto, pr.jugement_raison, pr.action, pr.envoi_calcule,
    r.reponse, r.verdict, r.remarque, r.parole_id AS parole_reponse,
    m.auteur_personne_id AS personne_id, m.sujet_id AS sujet_id
  FROM proposition pr
  LEFT JOIN "reponse_titulaire" r ON r.proposition_id = pr.id
  LEFT JOIN message m ON m.id = pr.message_id;

CREATE VIEW v_candidats AS   -- Q3 : les chiffres, sans règle fixe ; la suggestion relève de l'agent
  SELECT canal_id, personne_id, sujet_id,
    COUNT(*) AS propositions,
    SUM(reponse='valide_tel_quel') AS validees_telles_quelles,
    SUM(reponse='corrige') AS corrigees,
    SUM(reponse='refuse') AS refusees,
    SUM(verdict='juste') AS justes,
    SUM(verdict IN ('a_tort_prudent','a_tort_audacieux')) AS a_tort,
    MAX(cree_le) AS derniere
  FROM v_registre WHERE reponse IS NOT NULL GROUP BY canal_id, personne_id, sujet_id;

CREATE VIEW v_a_reevaluer AS
  SELECT p.id AS personne_id, p.slug, c.niveau, c.valide_du,
    (SELECT le FROM v_derniere_interaction v WHERE v.personne_id=p.id) AS derniere_interaction
  FROM personne p JOIN confiance c ON c.personne_id=p.id AND c.valide_au IS NULL
  WHERE c.niveau='a_qualifier' AND p.archive_le IS NULL;

CREATE VIEW v_matrice AS
  SELECT rm.*, m.titre AS mandat_titre, m.etat AS mandat_etat, m.parole_id AS mandat_parole_id
  FROM regle_mode rm LEFT JOIN mandat m ON m.id = rm.mandat_id
  WHERE rm.mandat_id IS NULL OR m.etat = 'actif';

CREATE VIEW v_derniere_interaction AS
  SELECT personne_id, MAX(le) AS le FROM (
    SELECT personne_id, le FROM journal WHERE personne_id IS NOT NULL AND type='interaction'
    UNION ALL SELECT jp.personne_id, j.le FROM journal_personne jp JOIN journal j ON j.id=jp.journal_id
    UNION ALL SELECT auteur_personne_id, recu_le FROM message
      WHERE auteur_personne_id IS NOT NULL AND COALESCE(emetteur,'') NOT IN ('assistant','assistant_presume')
  ) GROUP BY personne_id;

CREATE TRIGGER message_ai AFTER INSERT ON message BEGIN
  INSERT INTO message_fts (rowid, objet, corps_texte) VALUES (new.id, new.objet, new.corps_texte);
END;

CREATE TRIGGER message_au AFTER UPDATE OF objet, corps_texte ON message BEGIN
  INSERT INTO message_fts (message_fts, rowid, objet, corps_texte) VALUES ('delete', old.id, old.objet, old.corps_texte);
  INSERT INTO message_fts (rowid, objet, corps_texte) VALUES (new.id, new.objet, new.corps_texte);
END;
"""

# Connector tokens and secret settings (M365, Gmail, IMAP) live in the database, never in files. Only access:
# assistant/coffre.py; never written to `historique`, never printed by a command (key names only).
# compte '' = default account of the provider; nature 'jeton' (OAuth) or 'app' (application settings); valeur: JSON.
MIGRATIONS[24] = """
CREATE TABLE IF NOT EXISTS secret (
    id INTEGER PRIMARY KEY,
    provider TEXT NOT NULL,
    compte TEXT NOT NULL DEFAULT '',
    nature TEXT NOT NULL CHECK (nature IN ('jeton','app')),
    valeur TEXT NOT NULL,
    source TEXT,
    cree_le TEXT NOT NULL,
    maj_le TEXT NOT NULL,
    UNIQUE (provider, compte, nature)
);
"""

# Routing map (repositories, machines, agents, subject -> repository), with generic column names: the external
# directory of projects is configured (`[routage] routeur`), never named here.
SQL_ROUTAGE = """
CREATE TABLE IF NOT EXISTS depot_poste (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  depot_id INTEGER NOT NULL REFERENCES depot(id), poste TEXT NOT NULL, ordre INTEGER NOT NULL DEFAULT 1,
  chemin TEXT, coche_annuaire INTEGER NOT NULL DEFAULT 0 CHECK (coche_annuaire IN (0,1)), nom_annuaire TEXT,
  outil TEXT, modele TEXT, note TEXT,
  source TEXT NOT NULL DEFAULT 'suppose' CHECK (source IN ('observe','referentiel','dit_titulaire','suppose')),
  parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES depot_poste(id),
  CHECK (source <> 'dit_titulaire' OR parole_id IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS depot_poste_depot ON depot_poste (depot_id);

CREATE TABLE IF NOT EXISTS depot_agent (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  depot_id INTEGER NOT NULL REFERENCES depot(id), role TEXT, adresse TEXT NOT NULL, fil INTEGER, note TEXT,
  source TEXT NOT NULL DEFAULT 'suppose' CHECK (source IN ('observe','referentiel','dit_titulaire','suppose')),
  parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES depot_agent(id),
  CHECK (source <> 'dit_titulaire' OR parole_id IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS depot_agent_depot ON depot_agent (depot_id);

CREATE TABLE IF NOT EXISTS sujet_depot (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  sujet_id INTEGER NOT NULL REFERENCES sujet(id), depot_id INTEGER NOT NULL REFERENCES depot(id),
  rang INTEGER NOT NULL DEFAULT 1, raison TEXT,
  source TEXT NOT NULL DEFAULT 'suppose' CHECK (source IN ('observe','referentiel','dit_titulaire','suppose')),
  parole_id INTEGER REFERENCES parole(id),
  valide_du TEXT NOT NULL, valide_au TEXT, remplace_id INTEGER REFERENCES sujet_depot(id),
  CHECK (source <> 'dit_titulaire' OR parole_id IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS sujet_depot_sujet ON sujet_depot (sujet_id);
CREATE INDEX IF NOT EXISTS sujet_depot_depot ON sujet_depot (depot_id);
"""

# An older database already has the routing tables, with columns named after the directory tool it used: they take
# the generic name (table, prefix of the old column, generic name). Nothing else is renamed.
RENOMMAGES_ROUTAGE = (
    ("depot_poste", "coche_", "coche_annuaire"),
    ("depot_poste", "nom_", "nom_annuaire"),
    ("depot_agent", "adresse_", "adresse"),
    ("depot_agent", "fil_", "fil"),
)


def instructions(script):
    """Split a SQL script into statements (`sqlite3.complete_statement` handles triggers). Pure: no database."""
    import sqlite3
    morceau = ""
    for ligne in script.splitlines(keepends=True):
        morceau += ligne
        if sqlite3.complete_statement(morceau):
            if morceau.strip():
                yield morceau
            morceau = ""
    if morceau.strip():
        yield morceau


def _migration_25(con):
    """Routing tables: old column names made generic where the tables exist, then the tables created if missing (a
    0.3.2 database has none; a new one receives them here)."""
    for table, prefixe, nom in RENOMMAGES_ROUTAGE:
        cols = [r[1] for r in con.execute("PRAGMA table_info(%s)" % table).fetchall()]
        if cols and nom not in cols:
            for col in cols:
                if col.startswith(prefixe) and col != nom:
                    con.execute("ALTER TABLE %s RENAME COLUMN %s TO %s" % (table, col, nom))
                    break
    for instr in instructions(SQL_ROUTAGE):
        con.execute(instr)


MIGRATIONS[25] = _migration_25


# A cursor row written before multi-account support has `compte_id` = 0. Once an active account has its own row for the
# same (systeme, cle), the legacy row is dead state: `collecte.lire_curseurs` falls back to it only when the account
# has no row, and its first write already copied the legacy sections into that row. Left in place, it shadowed the
# active row in `collection state` (visum#1). A legacy row with no active account row stays: it is still the fallback.
def curseurs_supplantes(lignes, comptes_actifs):
    """Ids of the legacy cursor rows (`compte_id` = 0) superseded by a row of an active account with the same `systeme`
    and `cle`. `lignes`: (id, systeme, cle, compte_id); `comptes_actifs`: ids of the active accounts. Never returns an
    account row. Pure."""
    actifs = set(comptes_actifs)
    couverts = {(systeme, cle) for _, systeme, cle, compte_id in lignes if compte_id and compte_id in actifs}
    return sorted(i for i, systeme, cle, compte_id in lignes if compte_id == 0 and (systeme, cle) in couverts)


def _migration_26(con):
    """Deletes the legacy cursor rows superseded by an active account row (`curseurs_supplantes`). Idempotent."""
    lignes = [tuple(r) for r in con.execute("SELECT id, systeme, cle, compte_id FROM curseur").fetchall()]
    actifs = {r[0] for r in con.execute("SELECT id FROM compte WHERE actif = 1").fetchall()}
    for i in curseurs_supplantes(lignes, actifs):
        con.execute("DELETE FROM curseur WHERE id = ? AND compte_id = 0", (i,))


MIGRATIONS[26] = _migration_26


def _migration_27(con):
    """Store `tone_check` JSON on `proposition` (visum#20). Idempotent."""
    cols = [r[1] for r in con.execute("PRAGMA table_info(proposition)").fetchall()]
    if "tone_check" not in cols:
        con.execute(
            "ALTER TABLE proposition ADD COLUMN tone_check TEXT "
            "CHECK (tone_check IS NULL OR json_valid(tone_check))"
        )


MIGRATIONS[27] = _migration_27


def _migration_28(con):
    """Store how the source classified a message, `message.source_class` (visum#27): `primary` or `other` (Gmail
    category tab, Microsoft 365 `inferenceClassification`), NULL when the source has none (chats, IMAP) or before this
    migration. Set once at collection, never changed. Idempotent."""
    cols = [r[1] for r in con.execute("PRAGMA table_info(message)").fetchall()]
    if "source_class" not in cols:
        con.execute(
            "ALTER TABLE message ADD COLUMN source_class TEXT "
            "CHECK (source_class IS NULL OR source_class IN ('primary','other'))"
        )


MIGRATIONS[28] = _migration_28


def _migration_29(con):
    """Mark the answers to a meeting invitation, `message.meeting_response` (visum#88): `accepted`, `declined`,
    `tentative` or `unknown` (an answer whose kind the source did not give), NULL for any other message or before this
    migration. Set once at collection, never changed. Idempotent."""
    cols = [r[1] for r in con.execute("PRAGMA table_info(message)").fetchall()]
    if "meeting_response" not in cols:
        con.execute(
            "ALTER TABLE message ADD COLUMN meeting_response TEXT "
            "CHECK (meeting_response IS NULL OR meeting_response IN ('accepted','declined','tentative','unknown'))"
        )


MIGRATIONS[29] = _migration_29


FOLLOW_RULE = """CREATE TABLE IF NOT EXISTS follow_rule (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  axe TEXT NOT NULL CHECK (axe IN ('sender','keyword','event_change','conversation','domain','team','topic','account',
                                   'source_type')),
  cible TEXT, personne_id INTEGER REFERENCES personne(id), canal_id INTEGER REFERENCES canal(id),
  sujet_id INTEGER REFERENCES sujet(id), compte_id INTEGER,
  niveau TEXT NOT NULL CHECK (niveau IN ('urgent','follow','checkpoint','watch','mute')),
  parole_id INTEGER REFERENCES parole(id), valide_du TEXT NOT NULL, valide_au TEXT,
  remplace_id INTEGER REFERENCES follow_rule(id), regle_urgence_id INTEGER REFERENCES regle_urgence(id)
)"""


def _migration_30(con):
    """Follow-up rules, `follow_rule` (visum#26): one model, five levels. The urgency rules are copied in (axis `sender`,
    `keyword` or `event_change`; `reveil_immediat` -> `urgent`, `point_suivant` -> `checkpoint`, `ignorer` -> `mute`),
    closed ones included, with the same approval and validity; `regle_urgence` is kept read-only for history (triggers
    refuse any write). A rule already copied (`regle_urgence_id`) is not copied again."""
    from . import suivi
    con.execute(FOLLOW_RULE)
    con.execute("CREATE INDEX IF NOT EXISTS follow_rule_actives ON follow_rule (valide_au, axe)")
    copiees = {r[0] for r in con.execute("SELECT regle_urgence_id FROM follow_rule").fetchall()}
    colonnes = ("id", "cree_le", "type", "personne_id", "motif", "effet", "parole_id", "valide_du", "valide_au")
    lignes = con.execute("SELECT %s FROM regle_urgence ORDER BY id" % ", ".join(colonnes)).fetchall()
    for ligne in lignes:
        r = suivi.depuis_urgence(dict(zip(colonnes, ligne)))
        if r["regle_urgence_id"] in copiees:
            continue
        con.execute("INSERT INTO follow_rule (axe, cible, personne_id, niveau, parole_id, valide_du, valide_au, "
                    "regle_urgence_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
                    (r["axe"], r["cible"], r["personne_id"], r["niveau"], r["parole_id"], r["valide_du"],
                     r["valide_au"], r["regle_urgence_id"]))
    for operation in ("INSERT", "UPDATE", "DELETE"):
        con.execute("CREATE TRIGGER regle_urgence_lecture_seule_%s BEFORE %s ON regle_urgence BEGIN "
                    "SELECT RAISE(ABORT, 'regle_urgence is read-only since visum#26: use follow_rule'); END"
                    % (operation.lower(), operation))


MIGRATIONS[30] = _migration_30


def _migration_31(con):
    """Rename legacy link systems (deduced from link types) to `bridge` / `tracker` and drop exact duplicates
    (visum#105). Idempotent."""
    from ..connecteurs import registre
    from . import liens
    lignes = [tuple(r) for r in con.execute(
        "SELECT id, objet_table, objet_id, systeme, type, valeur, libelle FROM lien ORDER BY id"
    ).fetchall()]
    connus = set(liens.SYSTEMES_FIXES) | set(registre.noms())
    ren, doublons = liens.plan_migration(lignes, connus)
    for lid in doublons:
        con.execute("DELETE FROM lien WHERE id = ?", (lid,))
    for ancien, nouveau in sorted(ren.items()):
        con.execute("UPDATE lien SET systeme = ? WHERE systeme = ?", (nouveau, ancien))


MIGRATIONS[31] = _migration_31


def _migration_32(con):
    """End the word rules of `follow_rule` still in force (axis `keyword`, visum#119): closed (`valide_au`), never
    deleted, so that past messages keep their reference. The CHECK on `axe` still allows `keyword`: the closed rows hold
    it, and migration 30 may have just copied some. Idempotent."""
    from . import depot
    le = depot.maintenant()
    con.execute("INSERT INTO historique (table_nom, ligne_id, champ, avant, apres, par, le) "
                "SELECT 'follow_rule', id, 'valide_au', NULL, ?, 'code', ? FROM follow_rule "
                "WHERE axe='keyword' AND valide_au IS NULL", (le, le))
    con.execute("UPDATE follow_rule SET valide_au=? WHERE axe='keyword' AND valide_au IS NULL", (le,))


MIGRATIONS[32] = _migration_32


def colonne_projet_a_renommer(colonnes):
    """The column of `sujet` holding the tracker project under an older name: the first `projet_*` column when
    `projet_tracker` is absent, else None (nothing to rename). Pure."""
    if "projet_tracker" in colonnes:
        return None
    return next((c for c in colonnes if c.startswith("projet_")), None)


def _migration_33(con):
    """Rename the tracker-project column of `sujet` to `projet_tracker`, values kept (visum#123): an older database
    carries it under another `projet_*` name, and the code now reads `projet_tracker` only. Already named so: nothing
    to do. Idempotent."""
    ancien = colonne_projet_a_renommer([r[1] for r in con.execute("PRAGMA table_info(sujet)").fetchall()])
    if ancien:
        con.execute('ALTER TABLE sujet RENAME COLUMN "%s" TO projet_tracker' % ancien)


MIGRATIONS[33] = _migration_33


TYPES_CHAT = ("chat_1a1", "chat_groupe", "canal_equipe")


def comptes_des_identites(identites, vues):
    """{identity id: (system, account id)} for the identities seen in one account only (visum#144). Pure.

    `identites`: (id, person id, type, value); `vues`: (key, system, account id or None), the key being
    ("mail", address) for a message or a member, ("compte_id", person id) for a chat. Seen in several accounts, or
    in a conversation whose account is unknown: left out, nothing is guessed."""
    par_cle = {}
    for cle, systeme, compte in vues:
        par_cle.setdefault(cle, set()).add((systeme, compte))
    trouves = {}
    for ident, personne, type_, valeur in identites:
        cle = ("mail", (valeur or "").strip().lower()) if type_ == "mail" else (type_, personne)
        origines = par_cle.get(cle) or ()
        if len(origines) == 1:
            systeme, compte = next(iter(origines))
            if compte is not None:
                trouves[ident] = (systeme, compte)
    return trouves


def _migration_34(con):
    """People known by stable identifiers (visum#144). Idempotent.
    - `identite.compte_id`: the account an identifier was seen in. The existing rows, all recorded under the default
      system, take their system and account when their messages name only one (`comptes_des_identites`).
    - `canal_membre.ref_compte`: the account id of a chat member, as the source gives it.
    - `personne_distincte`: two people the agent said are not the same; the suggestion does not come back."""
    from . import depot
    colonnes = lambda table: [r[1] for r in con.execute("PRAGMA table_info(%s)" % table).fetchall()]      # noqa: E731
    if "compte_id" not in colonnes("identite"):
        con.execute("ALTER TABLE identite ADD COLUMN compte_id INTEGER REFERENCES compte(id)")
    if "ref_compte" not in colonnes("canal_membre"):
        con.execute("ALTER TABLE canal_membre ADD COLUMN ref_compte TEXT")
    if not colonnes("personne_distincte"):
        con.execute("""CREATE TABLE personne_distincte (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  personne_a_id INTEGER NOT NULL REFERENCES personne(id), personne_b_id INTEGER NOT NULL REFERENCES personne(id),
  par TEXT NOT NULL, CHECK (personne_a_id < personne_b_id), UNIQUE (personne_a_id, personne_b_id)
)""")
    vues = []
    for table, colonne, jointure in (("message", "auteur_mail", "t.canal_id"), ("canal_membre", "mail", "t.canal_id"),
                                     ("message_destinataire", "mail",
                                      "(SELECT m.canal_id FROM message m WHERE m.id=t.message_id)")):
        vues += [(("mail", (r[0] or "").strip().lower()), r[1], r[2]) for r in con.execute(
            "SELECT DISTINCT t.%s, c.systeme, c.compte_id FROM %s t JOIN canal c ON c.id=%s WHERE t.%s IS NOT NULL"
            % (colonne, table, jointure, colonne)).fetchall()]
    for table, colonne in (("message", "auteur_personne_id"), ("canal_membre", "personne_id")):
        vues += [(("compte_id", r[0]), r[1], r[2]) for r in con.execute(
            "SELECT DISTINCT t.%s, c.systeme, c.compte_id FROM %s t JOIN canal c ON c.id=t.canal_id "
            "WHERE t.%s IS NOT NULL AND c.type IN ('%s')" % (colonne, table, colonne, "','".join(TYPES_CHAT))).fetchall()]
    identites = [tuple(r) for r in con.execute(
        "SELECT id, personne_id, type, valeur, systeme, compte_id FROM identite WHERE valide_au IS NULL").fetchall()]
    avant = {r[0]: r[4:] for r in identites if r[5] is None}
    le = depot.maintenant()
    for ident, origine in sorted(comptes_des_identites([r[:4] for r in identites], vues).items()):
        if ident not in avant:
            continue
        con.execute("UPDATE identite SET systeme=?, compte_id=?, espace_id=COALESCE(espace_id, (SELECT espace_id "
                    "FROM compte WHERE id=?)) WHERE id=?", (*origine, origine[1], ident))
        for champ, ancien, nouveau in zip(("systeme", "compte_id"), avant[ident], origine):
            if ancien != nouveau:
                con.execute("INSERT INTO historique (table_nom, ligne_id, champ, avant, apres, par, le) "
                            "VALUES ('identite', ?, ?, ?, ?, 'code', ?)", (ident, champ, ancien, nouveau, le))


MIGRATIONS[34] = _migration_34


def _migration_35(con):
    """`message.regle_suivi_id`: the follow-up rule that gave the message its urgency at collection (visum#137). The
    messages already there keep none: nothing is guessed. Idempotent."""
    if "regle_suivi_id" not in [r[1] for r in con.execute("PRAGMA table_info(message)").fetchall()]:
        con.execute("ALTER TABLE message ADD COLUMN regle_suivi_id INTEGER REFERENCES follow_rule(id)")


MIGRATIONS[35] = _migration_35


def _migration_36(con):
    """Wake-up paces, `wake_pace` (visum#174): how often a group wakes the agent, set by the agent. Idempotent."""
    if con.execute("PRAGMA table_info(wake_pace)").fetchall():
        return
    con.execute("""CREATE TABLE wake_pace (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  axe TEXT NOT NULL CHECK (axe IN ('conversation','team','topic','account')),
  cible TEXT, canal_id INTEGER REFERENCES canal(id), sujet_id INTEGER REFERENCES sujet(id),
  compte_id INTEGER REFERENCES compte(id), minutes INTEGER NOT NULL, raison TEXT NOT NULL, par TEXT NOT NULL,
  fin_le TEXT NOT NULL, arrete_le TEXT
)""")


MIGRATIONS[36] = _migration_36


RULE = """CREATE TABLE rule (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  texte TEXT NOT NULL, citation TEXT,
  moments TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(moments)),
  source TEXT NOT NULL CHECK (source IN ('dit_titulaire','deduit')),
  parole_id INTEGER REFERENCES parole(id), dite_le TEXT, fin_le TEXT, rang INTEGER, ticket TEXT,
  a_trier INTEGER NOT NULL DEFAULT 0 CHECK (a_trier IN (0,1)),
  retiree_le TEXT, remplacee_par_id INTEGER REFERENCES rule(id),
  origine_table TEXT CHECK (origine_table IN ('decision','lecon')), origine_id INTEGER, categorie TEXT,
  CHECK (remplacee_par_id IS NULL OR retiree_le IS NOT NULL)
)"""

RULE_TARGET = """CREATE TABLE rule_target (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  rule_id INTEGER NOT NULL REFERENCES rule(id),
  personne_id INTEGER REFERENCES personne(id), groupe_id INTEGER REFERENCES groupe(id),
  sujet_id INTEGER REFERENCES sujet(id), canal_id INTEGER REFERENCES canal(id), canal_type TEXT,
  compte_id INTEGER REFERENCES compte(id), espace_id INTEGER REFERENCES espace(id),
  dossier_id INTEGER REFERENCES dossier(id), message_id INTEGER REFERENCES message(id),
  CHECK ((personne_id IS NOT NULL) + (groupe_id IS NOT NULL) + (sujet_id IS NOT NULL) + (canal_id IS NOT NULL)
    + (canal_type IS NOT NULL) + (compte_id IS NOT NULL) + (espace_id IS NOT NULL) + (dossier_id IS NOT NULL)
    + (message_id IS NOT NULL) = 1)
)"""


def _migration_37(con):
    """One kind of rule, `rule` and its targets `rule_target`: every decision and lesson becomes one (`rule.reprendre`),
    its text kept to the letter; `decision` and `lecon` stay, read-only (triggers refuse any write). Idempotent."""
    if con.execute("PRAGMA table_info(rule)").fetchall():
        return
    from . import rule, versions
    con.execute(RULE)
    con.execute(RULE_TARGET)
    con.execute("CREATE INDEX rule_target_rule ON rule_target (rule_id)")
    con.execute("CREATE UNIQUE INDEX rule_origine ON rule (origine_table, origine_id) WHERE origine_id IS NOT NULL")

    def lire(table, colonnes, ordre="id"):
        return [dict(zip(colonnes, tuple(r))) for r in con.execute(
            "SELECT %s FROM %s ORDER BY %s" % (", ".join(colonnes), table, ordre)).fetchall()]
    decisions = lire("decision", ("id", "cree_le", "texte", "categorie", "portee_table", "portee_id", "parole_id",
                                  "ticket", "dite_le", "valide_au", "remplace_id"))
    lecons = lire("lecon", ("id", "cree_le", "texte", "categorie", "journal_id", "parole_id", "statut",
                            "obsolete_le"))
    journaux = {}
    for j in lire("journal", ("id", "personne_id", "sujet_id")):
        journaux[j["id"]] = {axe: [j[c]] for axe, c in (("personne", "personne_id"), ("sujet", "sujet_id"))
                             if j[c] is not None}
    for jp in lire("journal_personne", ("journal_id", "personne_id")):
        journaux.setdefault(jp["journal_id"], {}).setdefault("personne", []).append(jp["personne_id"])
    existants = {axe: {r[0] for r in con.execute("SELECT id FROM %s" % table).fetchall()}
                 for axe, table in rule.TABLES.items()}
    hist = [dict(zip(("ligne_id", "apres"), tuple(r))) for r in con.execute(
        "SELECT ligne_id, apres FROM historique WHERE table_nom='lecon' AND champ='obsolete' ORDER BY id").fetchall()]
    regles = rule.reprendre(decisions, lecons, versions.lecons_remplacees(hist), journaux, existants)
    colonnes = ("id", "cree_le", "texte", "source", "parole_id", "dite_le", "ticket", "a_trier", "retiree_le",
                "origine_table", "origine_id", "categorie")
    for r in regles:
        con.execute("INSERT INTO rule (%s) VALUES (%s)" % (", ".join(colonnes), ", ".join("?" * len(colonnes))),
                    [r[c] for c in colonnes])
        for axe, i in r["cibles"]:
            con.execute("INSERT INTO rule_target (rule_id, %s) VALUES (?, ?)" % rule.TOUTES_COLONNES[axe],
                        (r["id"], i))
    for r in regles:
        if r["remplacee_par_id"] is not None:
            con.execute("UPDATE rule SET remplacee_par_id=? WHERE id=?", (r["remplacee_par_id"], r["id"]))
    for table in ("decision", "lecon"):
        for operation in ("INSERT", "UPDATE", "DELETE"):
            con.execute("CREATE TRIGGER %s_lecture_seule_%s BEFORE %s ON %s BEGIN "
                        "SELECT RAISE(ABORT, '%s is read-only since migration 37: use rule'); END"
                        % (table, operation.lower(), operation, table, table))


MIGRATIONS[37] = _migration_37


RULE_SHOWN = """CREATE TABLE rule_shown (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  rule_id INTEGER NOT NULL REFERENCES rule(id), moment TEXT NOT NULL,
  proposition_id INTEGER REFERENCES proposition(id)
)"""


def _migration_38(con):
    """Which rules were shown, at which moment, when, and for which proposal. Idempotent."""
    if con.execute("PRAGMA table_info(rule_shown)").fetchall():
        return
    con.execute(RULE_SHOWN)
    con.execute("CREATE INDEX rule_shown_rule ON rule_shown (rule_id)")
    con.execute("CREATE INDEX rule_shown_proposition ON rule_shown (proposition_id)")


MIGRATIONS[38] = _migration_38


def _migration_39(con):
    """The learning signals take a seventh family, `rule`. SQLite cannot change a CHECK: the table is made again, its
    rows kept. Idempotent."""
    ancienne = con.execute("SELECT sql FROM sqlite_master WHERE type='table' AND name='signal_apprentissage'").fetchone()[0]
    if "'rule'" in ancienne:
        return
    nouvelle = ancienne.replace("'mandat')", "'mandat','rule')")
    con.execute("ALTER TABLE signal_apprentissage RENAME TO signal_apprentissage_avant")
    con.execute(nouvelle)
    con.execute("INSERT INTO signal_apprentissage SELECT * FROM signal_apprentissage_avant")
    con.execute("DROP TABLE signal_apprentissage_avant")
    con.execute("CREATE INDEX signal_apprentissage_etat ON signal_apprentissage (etat, jusqu_a)")


MIGRATIONS[39] = _migration_39


EMBEDDING_PASSAGE = """CREATE TABLE embedding_passage (
  id INTEGER PRIMARY KEY, objet_table TEXT NOT NULL, objet_id INTEGER NOT NULL, modele TEXT NOT NULL,
  rang INTEGER NOT NULL, hash_texte TEXT NOT NULL, vecteur BLOB NOT NULL
)"""
EMBEDDING_OBJET = """CREATE TABLE embedding_objet (
  objet_table TEXT NOT NULL, objet_id INTEGER NOT NULL, modele TEXT NOT NULL, source TEXT NOT NULL,
  passages INTEGER NOT NULL, PRIMARY KEY (objet_table, objet_id, modele)
)"""


def _migration_40(con):
    """Search by passages: the vectors of the passages of an object (`embedding` keeps the one of its head), and, for
    each object, which text they were made from. Both can be made again (`search index --all`). Idempotent."""
    if con.execute("PRAGMA table_info(embedding_passage)").fetchall():
        return
    con.execute(EMBEDDING_PASSAGE)
    con.execute("CREATE UNIQUE INDEX embedding_passage_u ON embedding_passage (objet_table, objet_id, modele, rang)")
    con.execute(EMBEDDING_OBJET)


MIGRATIONS[40] = _migration_40


def _migration_41(con):
    """A meeting may be called off by its organiser (`annulee_organisateur`): a note of the agent, never a decision of
    the owner. SQLite cannot change a CHECK: the table is made again, its rows kept. Idempotent."""
    ancienne = con.execute("SELECT sql FROM sqlite_master WHERE type='table' AND name='reunion_decision'").fetchone()[0]
    if "'annulee_organisateur'" in ancienne:
        return
    nouvelle = ancienne.replace("'provisoire')", "'provisoire','annulee_organisateur')").replace(
        "CHECK (source <> 'dit_titulaire' OR parole_id IS NOT NULL)",
        "CHECK (source <> 'dit_titulaire' OR parole_id IS NOT NULL),\n"
        "  CHECK (decision <> 'annulee_organisateur' OR source = 'assistant')")
    con.execute("ALTER TABLE reunion_decision RENAME TO reunion_decision_avant")
    con.execute(nouvelle)
    con.execute("INSERT INTO reunion_decision SELECT * FROM reunion_decision_avant")
    con.execute("DROP TABLE reunion_decision_avant")
    con.execute("CREATE INDEX reunion_decision_cle ON reunion_decision (cle, valide_au)")
    con.execute("CREATE INDEX reunion_decision_evt ON reunion_decision (evenement_id)")


MIGRATIONS[41] = _migration_41


QUALIFICATION_DIFFEREE = """CREATE TABLE qualification_differee (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  preflight_id INTEGER NOT NULL REFERENCES preflight(id), envoi_id INTEGER REFERENCES envoi(id),
  type TEXT NOT NULL CHECK (type IN ('personne','sujet')), personne_id INTEGER REFERENCES personne(id),
  identifiant TEXT NOT NULL, libelle TEXT, espace_id INTEGER REFERENCES espace(id), levee_le TEXT,
  CHECK (type <> 'personne' OR personne_id IS NOT NULL OR identifiant <> ''),
  CHECK (type <> 'sujet' OR identifiant <> '')
)"""


def _migration_42(con):
    """Qualifications put off with `--qualify-later` are kept: one row per contact or topic of a pre-flight, shown from
    the send on (`envoi_id`) until resolved. Idempotent."""
    if con.execute("PRAGMA table_info(qualification_differee)").fetchall():
        return
    con.execute(QUALIFICATION_DIFFEREE)
    con.execute("CREATE INDEX qualification_differee_active ON qualification_differee (levee_le, envoi_id)")
    con.execute("CREATE INDEX qualification_differee_pers ON qualification_differee (personne_id, identifiant)")


MIGRATIONS[42] = _migration_42


# ---------------------------------------------------------------- recognising a database (pure)
_CREATE_TABLE = re.compile(r'CREATE\s+(?:VIRTUAL\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?"?(\w+)"?', re.IGNORECASE)


def tables_creees(sql):
    """Names of the tables a SQL script creates. Pure."""
    return {m.group(1) for m in _CREATE_TABLE.finditer(sql)}


TABLES_0_3_2 = frozenset(tables_creees(MIGRATIONS[BASE]))


def reconnaitre(version, tables):
    """What `depot.migrer` does with a database at `version` (`PRAGMA user_version`) holding `tables`. Pure.

    Returns (action, version to start from):
    - ("chaine", v): apply every migration above v (v = 0: a new, empty database receives BASE first);
    - ("0.3.2", BASE): a database created by Visum 0.3.2, renumbered BASE, then the migrations above BASE;
    - ("inconnue", version): neither, refused (an older numbering, or a database that is not Visum's)."""
    tables = {t for t in tables if not t.startswith("sqlite_")}
    if version == 0:
        return ("chaine", 0) if not tables else ("inconnue", 0)
    if version == VERSION_0_3_2 and TABLES_0_3_2 <= tables:
        return ("0.3.2", BASE)
    if version < BASE:
        return ("inconnue", version)
    return ("chaine", version)
