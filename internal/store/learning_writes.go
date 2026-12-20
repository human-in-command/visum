// The learning signal tracking writes (ported from `_upsert_suivi`, `cmd_ignorer`, `cmd_reporter`,
// and `cmd_reinitialiser` of `assistant/services_apprentissage.py`): `learning ignore`, `learning
// postpone`, `learning reset`, and the shared upsert helper for `learning mark-done` (#444).
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// ErrLearningTrackingNotFound is returned by `learning reset` when no tracking row exists for the key.
var ErrLearningTrackingNotFound = errors.New("no tracking recorded for key")

// LearningTrackingUpsert describes one upsert into `signal_apprentissage` (`_upsert_suivi`).
type LearningTrackingUpsert struct {
	Key      string
	Family   string
	State    string
	Until    *string
	Reason   *string
	IssuedAt *string
	Now      string
	By       string
}

// LearningResetResult is what `learning reset` returns after removing a tracking row.
type LearningResetResult struct {
	Key           string
	PreviousState string
	Reset         bool
}

func textPtrValue(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

// upsertLearningTrackingOnConn inserts or updates one `signal_apprentissage` row on an open
// transaction (`_upsert_suivi`), journaling every changed or inserted column into `historique`.
func (d *DB) upsertLearningTrackingOnConn(ctx context.Context, c *sql.Conn, in LearningTrackingUpsert) (int64, error) {
	existing, err := oneRow(ctx, c, "SELECT * FROM signal_apprentissage WHERE cle=?", in.Key)
	if err != nil {
		return 0, err
	}
	if existing != nil {
		id := mustInt(existing, "id")
		changes := []Field{
			{Name: "etat", Value: in.State},
			{Name: "jusqu_a", Value: textPtrValue(in.Until)},
			{Name: "raison", Value: textPtrValue(in.Reason)},
			{Name: "maj_le", Value: in.Now},
		}
		if in.IssuedAt != nil {
			changes = append(changes, Field{Name: "emis_le", Value: *in.IssuedAt})
		}
		if _, err := d.updateTracedOnConn(ctx, c, "signal_apprentissage", id, in.By, 0, changes...); err != nil {
			return 0, err
		}
		return id, nil
	}
	return d.insertTracedOnConn(ctx, c, "signal_apprentissage", in.By, 0, true,
		Field{Name: "cle", Value: in.Key},
		Field{Name: "famille", Value: in.Family},
		Field{Name: "etat", Value: in.State},
		Field{Name: "jusqu_a", Value: textPtrValue(in.Until)},
		Field{Name: "raison", Value: textPtrValue(in.Reason)},
		Field{Name: "emis_le", Value: textPtrValue(in.IssuedAt)},
		Field{Name: "maj_le", Value: in.Now},
	)
}

// LearningIgnore permanently ignores a learning signal (`cmd_ignorer`).
func (d *DB) LearningIgnore(ctx context.Context, key, family string, reason *string, by, now string) (int64, error) {
	var id int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		var txErr error
		id, txErr = d.upsertLearningTrackingOnConn(ctx, c, LearningTrackingUpsert{
			Key:    key,
			Family: family,
			State:  core.LearningStateIgnored,
			Reason: reason,
			Now:    now,
			By:     by,
		})
		return txErr
	})
	return id, err
}

// LearningPostpone snoozes a learning signal until a UTC ISO timestamp (`cmd_reporter`).
func (d *DB) LearningPostpone(ctx context.Context, key, family, until string, reason *string, by, now string) (int64, error) {
	var id int64
	err := d.tx(ctx, func(c *sql.Conn) error {
		var txErr error
		id, txErr = d.upsertLearningTrackingOnConn(ctx, c, LearningTrackingUpsert{
			Key:    key,
			Family: family,
			State:  core.LearningStatePostponed,
			Until:  &until,
			Reason: reason,
			Now:    now,
			By:     by,
		})
		return txErr
	})
	return id, err
}

// LearningReset removes the tracking row for a signal key and journals the reset (`cmd_reinitialiser`).
func (d *DB) LearningReset(ctx context.Context, key, by string) (LearningResetResult, error) {
	var out LearningResetResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM signal_apprentissage WHERE cle=?", key)
		if err != nil {
			return err
		}
		if row == nil {
			return ErrLearningTrackingNotFound
		}
		id := mustInt(row, "id")
		prevState := rowString(row, "etat")
		if _, err := c.ExecContext(ctx, "DELETE FROM signal_apprentissage WHERE id=?", id); err != nil {
			return err
		}
		if err := d.historizeOnConn(ctx, c, "signal_apprentissage", id, "reinitialise", prevState, nil, by, 0); err != nil {
			return err
		}
		out = LearningResetResult{
			Key:           key,
			PreviousState: prevState,
			Reset:         true,
		}
		return nil
	})
	return out, err
}

// LearningMarkDone closes a learning pass (`cmd_marquer_fait`): updates the `dernier_entretien`
// cursor, journals the maintenance pass, and puts selected signals in cooldown when requested.
func (d *DB) LearningMarkDone(ctx context.Context, now, until, reason, by string,
	noCooldown bool, cooldownDays int64, signals []core.LearningSignal) ([]string, error) {
	inCooldown := []string{}
	err := d.tx(ctx, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx,
			"INSERT INTO curseur (systeme, compte_id, cle, valeur, maj_le) VALUES ('apprentissage', 0, 'dernier_entretien', ?, ?) "+
				"ON CONFLICT(systeme, compte_id, cle) DO UPDATE SET valeur=excluded.valeur, maj_le=excluded.maj_le",
			now, now); err != nil {
			return fmt.Errorf("write the learning maintenance cursor: %w", err)
		}
		if err := d.historizeOnConn(ctx, c, "curseur", 0, "apprentissage_entretien", nil, now, by, 0); err != nil {
			return err
		}
		if noCooldown || cooldownDays <= 0 {
			return nil
		}
		for _, sig := range signals {
			if _, err := d.upsertLearningTrackingOnConn(ctx, c, LearningTrackingUpsert{
				Key:      sig.Key,
				Family:   sig.Family,
				State:    core.LearningStateIssued,
				Until:    &until,
				Reason:   &reason,
				IssuedAt: &now,
				Now:      now,
				By:       by,
			}); err != nil {
				return err
			}
			inCooldown = append(inCooldown, sig.Key)
		}
		return nil
	})
	return inCooldown, err
}
