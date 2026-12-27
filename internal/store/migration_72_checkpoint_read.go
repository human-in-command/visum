// Migration 72 (visum#1000): each client key with its own checkpoint cursor remembers when it last read a checkpoint,
// so closing the checkpoint moves its cursor to that instant instead of the current time.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

func init() {
	registerMigration(72, addColumn("client_key_checkpoint", "read_at",
		"ALTER TABLE client_key_checkpoint ADD COLUMN read_at TEXT"))
}
