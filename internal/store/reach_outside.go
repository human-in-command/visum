// What a write of a key with a reach runs on the whole database (#794): the sync of the configured spaces and
// accounts, the storing of events read or written through an account of the reach, and the notice of a send to the
// owner. The first two copy what the configuration or the source holds over rows the cut would hide, the last writes
// the code's own line in the notes chat; none shows anything of what is out of reach.

package store

import (
	"context"
	"database/sql"
	"fmt"
)

// SetReachWriting marks the call as an opened write of a key with a reach. A read never lifts the cut.
func (d *DB) SetReachWriting() { d.reachWriting = true }

// OwnerNotice runs the notice of a write to the owner, composed by the code, on the whole database.
func (d *DB) OwnerNotice(ctx context.Context, fn func() error) error { return d.outsideCut(ctx, fn) }

// outsideCut runs fn on the connection with no cut, then the cut stands again from the next use. Without a reach, or
// outside an opened write, fn runs as it is.
func (d *DB) outsideCut(ctx context.Context, fn func() error) error {
	if d.reach == nil || !d.reachWriting {
		return fn()
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for _, stmt := range reachDropStatements() {
			if _, err := c.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("lift the cut of the call: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	reach := d.reach
	d.reach = nil
	defer func() { d.reach = reach }()
	return fn()
}
