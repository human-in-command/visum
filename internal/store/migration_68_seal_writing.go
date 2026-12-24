// Migration 68 (visum#914): a sealed person may stay writable. personne.scelle_ecriture says the seal closes their
// reading only; it starts at 0, so a person sealed before stays sealed both ways.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

func init() {
	registerMigration(68, addColumn("personne", "scelle_ecriture",
		"ALTER TABLE personne ADD COLUMN scelle_ecriture INTEGER NOT NULL DEFAULT 0"))
}
