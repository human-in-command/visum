// The DDL texts of the migrations that create tables: 24 to 42 byte for byte the ones of assistant/noyau/schema.py
// (generated from the Python module), and the later ones written in Go (45, 46). SQLite keeps the text of a CREATE in
// sqlite_master, so a released text is never edited.

package store

//nolint:misspell // the shared French DDL of the Python schema, byte for byte
const (
	// sqlMigration24 is the secrets of the connectors (schema.MIGRATIONS[24]).
	sqlMigration24 = `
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
`

	// sqlRouting is the routing tables of migration 25 (schema.SQL_ROUTAGE).
	sqlRouting = `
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
`

	// sqlFollowRule is the follow rules of migration 30 (schema.FOLLOW_RULE).
	sqlFollowRule = `CREATE TABLE IF NOT EXISTS follow_rule (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  axe TEXT NOT NULL CHECK (axe IN ('sender','keyword','event_change','conversation','domain','team','topic','account',
                                   'source_type')),
  cible TEXT, personne_id INTEGER REFERENCES personne(id), canal_id INTEGER REFERENCES canal(id),
  sujet_id INTEGER REFERENCES sujet(id), compte_id INTEGER,
  niveau TEXT NOT NULL CHECK (niveau IN ('urgent','follow','checkpoint','watch','mute')),
  parole_id INTEGER REFERENCES parole(id), valide_du TEXT NOT NULL, valide_au TEXT,
  remplace_id INTEGER REFERENCES follow_rule(id), regle_urgence_id INTEGER REFERENCES regle_urgence(id)
)`

	// sqlPersonDistinct is the people said not to be the same, migration 34.
	sqlPersonDistinct = `CREATE TABLE personne_distincte (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  personne_a_id INTEGER NOT NULL REFERENCES personne(id), personne_b_id INTEGER NOT NULL REFERENCES personne(id),
  par TEXT NOT NULL, CHECK (personne_a_id < personne_b_id), UNIQUE (personne_a_id, personne_b_id)
)`

	// sqlWakePace is the wake-up paces of migration 36.
	sqlWakePace = `CREATE TABLE wake_pace (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  axe TEXT NOT NULL CHECK (axe IN ('conversation','team','topic','account')),
  cible TEXT, canal_id INTEGER REFERENCES canal(id), sujet_id INTEGER REFERENCES sujet(id),
  compte_id INTEGER REFERENCES compte(id), minutes INTEGER NOT NULL, raison TEXT NOT NULL, par TEXT NOT NULL,
  fin_le TEXT NOT NULL, arrete_le TEXT
)`

	// sqlRule is the one kind of rule of migration 37 (schema.RULE).
	sqlRule = `CREATE TABLE rule (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  texte TEXT NOT NULL, citation TEXT,
  moments TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(moments)),
  source TEXT NOT NULL CHECK (source IN ('dit_titulaire','deduit')),
  parole_id INTEGER REFERENCES parole(id), dite_le TEXT, fin_le TEXT, rang INTEGER, ticket TEXT,
  a_trier INTEGER NOT NULL DEFAULT 0 CHECK (a_trier IN (0,1)),
  retiree_le TEXT, remplacee_par_id INTEGER REFERENCES rule(id),
  origine_table TEXT CHECK (origine_table IN ('decision','lecon')), origine_id INTEGER, categorie TEXT,
  CHECK (remplacee_par_id IS NULL OR retiree_le IS NOT NULL)
)`

	// sqlRuleTarget is the targets of a rule, migration 37 (schema.RULE_TARGET).
	sqlRuleTarget = `CREATE TABLE rule_target (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  rule_id INTEGER NOT NULL REFERENCES rule(id),
  personne_id INTEGER REFERENCES personne(id), groupe_id INTEGER REFERENCES groupe(id),
  sujet_id INTEGER REFERENCES sujet(id), canal_id INTEGER REFERENCES canal(id), canal_type TEXT,
  compte_id INTEGER REFERENCES compte(id), espace_id INTEGER REFERENCES espace(id),
  dossier_id INTEGER REFERENCES dossier(id), message_id INTEGER REFERENCES message(id),
  CHECK ((personne_id IS NOT NULL) + (groupe_id IS NOT NULL) + (sujet_id IS NOT NULL) + (canal_id IS NOT NULL)
    + (canal_type IS NOT NULL) + (compte_id IS NOT NULL) + (espace_id IS NOT NULL) + (dossier_id IS NOT NULL)
    + (message_id IS NOT NULL) = 1)
)`

	// sqlRuleShown is the rules shown, migration 38 (schema.RULE_SHOWN).
	sqlRuleShown = `CREATE TABLE rule_shown (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  rule_id INTEGER NOT NULL REFERENCES rule(id), moment TEXT NOT NULL,
  proposition_id INTEGER REFERENCES proposition(id)
)`

	// sqlEmbeddingPassage is the vectors of passages, migration 40 (schema.EMBEDDING_PASSAGE).
	sqlEmbeddingPassage = `CREATE TABLE embedding_passage (
  id INTEGER PRIMARY KEY, objet_table TEXT NOT NULL, objet_id INTEGER NOT NULL, modele TEXT NOT NULL,
  rang INTEGER NOT NULL, hash_texte TEXT NOT NULL, vecteur BLOB NOT NULL
)`

	// sqlEmbeddingObject is the text the passages of an object came from, migration 40 (schema.EMBEDDING_OBJET).
	sqlEmbeddingObject = `CREATE TABLE embedding_objet (
  objet_table TEXT NOT NULL, objet_id INTEGER NOT NULL, modele TEXT NOT NULL, source TEXT NOT NULL,
  passages INTEGER NOT NULL, PRIMARY KEY (objet_table, objet_id, modele)
)`

	// sqlDeferredQualification is the qualifications put off, migration 42 (schema.QUALIFICATION_DIFFEREE).
	sqlDeferredQualification = `CREATE TABLE qualification_differee (
  id INTEGER PRIMARY KEY, cree_le TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  preflight_id INTEGER NOT NULL REFERENCES preflight(id), envoi_id INTEGER REFERENCES envoi(id),
  type TEXT NOT NULL CHECK (type IN ('personne','sujet')), personne_id INTEGER REFERENCES personne(id),
  identifiant TEXT NOT NULL, libelle TEXT, espace_id INTEGER REFERENCES espace(id), levee_le TEXT,
  CHECK (type <> 'personne' OR personne_id IS NOT NULL OR identifiant <> ''),
  CHECK (type <> 'sujet' OR identifiant <> '')
)`

	// sqlClientKey is the client keys of the agents, migration 45: the SHA-256 hash of a key, never the key itself.
	sqlClientKey = `CREATE TABLE client_key (
  id INTEGER PRIMARY KEY, label TEXT NOT NULL, key_hash TEXT NOT NULL UNIQUE, prefix TEXT NOT NULL,
  created_at TEXT NOT NULL, revoked_at TEXT
)`

	// sqlPieceFile records where each downloaded copy of an attachment was written, migration 46 (#700).
	sqlPieceFile = `CREATE TABLE piece_fichier (
  id INTEGER PRIMARY KEY, piece_id INTEGER NOT NULL REFERENCES piece(id),
  chemin TEXT NOT NULL, ecrit_le TEXT NOT NULL
)`

	// sqlApprovalUse links an owner's approval to the one write it authorized, migration 48 (#742): an approval serves
	// once, the UNIQUE parole_id refusing a second claim even from a concurrent command.
	sqlApprovalUse = `CREATE TABLE parole_usage (
  id INTEGER PRIMARY KEY, parole_id INTEGER NOT NULL UNIQUE REFERENCES parole(id),
  commande TEXT NOT NULL, le TEXT NOT NULL
)`

	// sqlCollectionGap is the gap ledger, migration 49 (#766): a window a pass could not read while its cursor moved
	// past it. The reason is a stable code checked by core.ValidGapReason; reported_at is set once a health wake-up
	// told it, filled_at once the history filled it.
	sqlCollectionGap = `CREATE TABLE collection_gap (
  id INTEGER PRIMARY KEY, recorded_at TEXT NOT NULL, connector TEXT NOT NULL,
  account_id INTEGER REFERENCES compte(id), channel TEXT NOT NULL, from_at TEXT, to_at TEXT,
  reason TEXT NOT NULL, reported_at TEXT, filled_at TEXT
)`
)
