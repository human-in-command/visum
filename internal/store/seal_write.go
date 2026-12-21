// The writes of a sealed person (#352, #668): the seal and its removal on the person row, and the purge of their
// sealed messages, counted and carried out in one transaction from the SQL of seal_purge_sql.go.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// SealState is a person's seal after a write.
type SealState struct {
	SealedAt string // "" when not sealed
	Changed  bool
}

// sealedAtOnConn reads the `scelle_le` of one person, "" when not sealed.
func sealedAtOnConn(ctx context.Context, c *sql.Conn, personID int64) (string, error) {
	row, err := oneRow(ctx, c, "SELECT scelle_le FROM personne WHERE id=?", personID)
	if err != nil {
		return "", err
	}
	if row == nil {
		return "", fmt.Errorf("%w: #%d", ErrPersonNotFound, personID)
	}
	return rowString(row, "scelle_le"), nil
}

// PersonSeal seals a person on the owner's approval (paroleID); an already sealed one keeps its instant.
func (d *DB) PersonSeal(ctx context.Context, personID int64, by string, paroleID int64, now string) (SealState, error) {
	var out SealState
	err := d.tx(ctx, func(c *sql.Conn) error {
		current, err := sealedAtOnConn(ctx, c, personID)
		if err != nil {
			return err
		}
		out.SealedAt, out.Changed = core.SealDecision(current, now)
		if !out.Changed {
			return nil
		}
		_, err = d.updateOnConn(ctx, c, "personne", personID, by, paroleID, Field{Name: "scelle_le", Value: out.SealedAt})
		return err
	})
	return out, err
}

// PersonUnseal lifts the seal of a person; what a purge removed stays removed.
func (d *DB) PersonUnseal(ctx context.Context, personID int64, by string, paroleID int64) (SealState, error) {
	var out SealState
	err := d.tx(ctx, func(c *sql.Conn) error {
		current, err := sealedAtOnConn(ctx, c, personID)
		if err != nil || !core.IsPersonSealed(current) {
			return err
		}
		out.Changed = true
		_, err = d.updateOnConn(ctx, c, "personne", personID, by, paroleID, Field{Name: "scelle_le", Value: nil})
		return err
	})
	return out, err
}

// PersonPurge counts the sealed messages of a sealed person and what hangs on them and, when apply, removes them.
// The counts are taken before the first change, from the same selection, so a dry run announces what an apply does.
func (d *DB) PersonPurge(ctx context.Context, personID int64, by string, paroleID int64, now string,
	apply bool) (core.SealPurgeCounts, error) {
	var counts core.SealPurgeCounts
	err := d.tx(ctx, func(c *sql.Conn) error {
		if apply {
			// Freed pages are overwritten rather than left readable in the file.
			if _, err := c.ExecContext(ctx, "PRAGMA secure_delete=ON"); err != nil {
				return fmt.Errorf("ask for secure deletion: %w", err)
			}
		}
		if err := selectPurge(ctx, c, personID); err != nil {
			return err
		}
		steps := purgeSteps()
		if err := countPurge(ctx, c, steps, &counts); err != nil {
			return err
		}
		if apply {
			if err := applyPurge(ctx, c, steps, now); err != nil {
				return err
			}
			if err := d.historizeOnConn(ctx, c, "personne", personID, "purge", nil, counts.Messages, by,
				paroleID); err != nil {
				return err
			}
		}
		for _, statement := range purgeDropSQL {
			if _, err := c.ExecContext(ctx, statement); err != nil {
				return fmt.Errorf("drop the purge selection: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return core.SealPurgeCounts{}, err
	}
	if apply {
		// Best effort: the write-ahead log still holds the old pages until it is truncated.
		_ = d.readConn(ctx, func(c *sql.Conn) error {
			_, err := c.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
			return err
		})
	}
	return counts, nil
}

// selectPurge materializes what the purge of one person is about, before anything changes.
func selectPurge(ctx context.Context, c *sql.Conn, personID int64) error {
	if _, err := c.ExecContext(ctx, purgeSelectionSQL(), personID, personID); err != nil {
		return fmt.Errorf("select the sealed messages: %w", err)
	}
	if _, err := c.ExecContext(ctx, purgeTitleSelectionSQL(), personID); err != nil {
		return fmt.Errorf("select the sealed conversations: %w", err)
	}
	return nil
}

func countPurge(ctx context.Context, c *sql.Conn, steps []purgeStep, counts *core.SealPurgeCounts) error {
	for _, step := range steps {
		if step.count == nil {
			continue
		}
		var n int64
		if err := c.QueryRowContext(ctx, step.countSQL).Scan(&n); err != nil {
			return fmt.Errorf("%s: %w", firstLine(step.countSQL), err)
		}
		*step.count(counts) += n
	}
	return nil
}

func applyPurge(ctx context.Context, c *sql.Conn, steps []purgeStep, now string) error {
	for _, step := range steps {
		var args []any
		if step.takesNow {
			args = []any{now}
		}
		for _, statement := range step.apply {
			if _, err := c.ExecContext(ctx, statement, args...); err != nil {
				return fmt.Errorf("%s: %w", firstLine(statement), err)
			}
		}
	}
	return nil
}
