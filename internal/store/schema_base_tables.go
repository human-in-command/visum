// The first half of the schema Visum 0.3.2 shipped (migration 23, BASE): its first tables, from personne to
// note. The text is the Python one byte for byte (assistant/noyau/schema.py, MIGRATIONS[BASE]): a byte changed
// here changes its fingerprint, and the tests refuse it. Never edit it; a change of schema is a new migration.

package store

// baseSQLHead is the first half of BaseSQL, up to the blank line after the table note.
//
//nolint:misspell // the shared French DDL of the Python schema, byte for byte
const baseSQLHead = `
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

`
