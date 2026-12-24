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
	SealedAt       string // "" when not sealed
	WritingAllowed bool   // the seal closes their reading only
	Changed        bool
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

// PersonSeal seals a person on the owner's approval (paroleID), their reading only when writingAllowed; an already
// sealed one keeps its instant and moves to the state asked for.
func (d *DB) PersonSeal(ctx context.Context, personID int64, writingAllowed bool, by string, paroleID int64,
	now string) (SealState, error) {
	out := SealState{WritingAllowed: writingAllowed}
	err := d.tx(ctx, func(c *sql.Conn) error {
		current, err := sealedAtOnConn(ctx, c, personID)
		if err != nil {
			return err
		}
		stored, err := oneRow(ctx, c, "SELECT scelle_ecriture FROM personne WHERE id=?", personID)
		if err != nil {
			return err
		}
		column := int64(0)
		if writingAllowed {
			column = 1
		}
		var sealedNow bool
		out.SealedAt, sealedNow = core.SealDecision(current, now)
		out.Changed = sealedNow || mustInt(stored, "scelle_ecriture") != column
		if !out.Changed {
			return nil
		}
		_, err = d.updateOnConn(ctx, c, "personne", personID, by, paroleID, Field{Name: "scelle_le", Value: out.SealedAt},
			Field{Name: "scelle_ecriture", Value: column})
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
		_, err = d.updateOnConn(ctx, c, "personne", personID, by, paroleID, Field{Name: "scelle_le", Value: nil},
			Field{Name: "scelle_ecriture", Value: int64(0)})
		return err
	})
	return out, err
}

// PurgeResult is what PersonPurge counted and, when applied, the recorded attachment file paths removed from the
// database so the caller can unlink them from disk after the transaction commits.
type PurgeResult struct {
	Counts    core.SealPurgeCounts
	FilePaths []string
}

// PersonPurge counts the sealed messages of a sealed person and what hangs on them and, when apply, removes them.
// The counts are taken before the first change, from the same selection, so a dry run announces what an apply does.
func (d *DB) PersonPurge(ctx context.Context, personID int64, by string, paroleID int64, now string,
	apply bool) (PurgeResult, error) {
	var out PurgeResult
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
		if err := countPurge(ctx, c, steps, &out.Counts); err != nil {
			return err
		}
		if apply {
			paths, err := readPurgedFilePaths(ctx, c)
			if err != nil {
				return err
			}
			out.FilePaths = paths
			if err := applyPurge(ctx, c, steps, now); err != nil {
				return err
			}
			if err := d.historizeOnConn(ctx, c, "personne", personID, "purge", nil, out.Counts.Messages, by,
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
		return PurgeResult{}, err
	}
	if apply {
		// Best effort: the write-ahead log still holds the old pages until it is truncated.
		_ = d.readConn(ctx, func(c *sql.Conn) error {
			_, err := c.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
			return err
		})
	}
	return out, nil
}

func readPurgedFilePaths(ctx context.Context, c *sql.Conn) ([]string, error) {
	rows, err := c.QueryContext(ctx, purgedFilePathsSQL())
	if err != nil {
		return nil, fmt.Errorf("read recorded attachment paths: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, fmt.Errorf("scan recorded attachment path: %w", err)
		}
		paths = append(paths, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recorded attachment paths: %w", err)
	}
	return paths, nil
}

// selectPurge materializes what the purge of one person is about, before anything changes.
func selectPurge(ctx context.Context, c *sql.Conn, personID int64) error {
	for _, s := range purgeSelections(personID) {
		if _, err := c.ExecContext(ctx, s.sql, s.args...); err != nil {
			return fmt.Errorf("select %s: %w", s.name, err)
		}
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
