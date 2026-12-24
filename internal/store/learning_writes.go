//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

var ErrLearningTrackingNotFound = errors.New("no tracking recorded for key")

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

// until is a UTC ISO timestamp.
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
