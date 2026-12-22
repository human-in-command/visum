// Migration 59 (#798): the claim an agent takes on a message, one row per claimed message. A row without a client
// key is a claim taken without one. An expired row holds nothing and is replaced by the next take.

package store

func init() { registerMigration(59, createOnce("message_claim", sqlMessageClaim)) }

const sqlMessageClaim = `CREATE TABLE message_claim (
  message_id INTEGER PRIMARY KEY REFERENCES message(id),
  client_key_id INTEGER REFERENCES client_key(id),
  taken_at TEXT NOT NULL, expires_at TEXT NOT NULL
)`
