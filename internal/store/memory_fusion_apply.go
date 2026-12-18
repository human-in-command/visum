// The application of a merge plan (the `_appliquer` of `assistant/services_fusion.py`): the
// closings that free the unique indexes, the reports moved in batches, the new aliases, and the
// pieces the merge writes around the two people. The plan lives in internal/core; this file holds
// the SQL of the application.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// fusionGroupKey is one (table, column, action) of the plan.
type fusionGroupKey struct{ table, column, action string }

// fusionGroupsOf groups the plan's actions by table, column and action, keeping the first-seen order.
func fusionGroupsOf(actions []core.FusionAction) ([]fusionGroupKey, map[fusionGroupKey][]core.FusionAction) {
	groups := []fusionGroupKey{}
	members := map[fusionGroupKey][]core.FusionAction{}
	for _, x := range actions {
		key := fusionGroupKey{x.Table, x.Column, x.Action}
		if _, seen := members[key]; !seen {
			groups = append(groups, key)
		}
		members[key] = append(members[key], x)
	}
	return groups, members
}

// fusionApplyOnConn is `_appliquer`: the plan applied — the closings first (they free the unique
// indexes), then the reports in batches of 400, then the new aliases, each traced.
func (d *DB) fusionApplyOnConn(ctx context.Context, c *sql.Conn, plan core.FusionPlan, by, now string) error {
	groups, members := fusionGroupsOf(plan.Actions)
	if err := d.fusionCloseGroupsOnConn(ctx, c, groups, members, plan, by, now); err != nil {
		return err
	}
	if err := d.fusionReportGroupsOnConn(ctx, c, groups, members, plan.GardeID); err != nil {
		return err
	}
	for _, alias := range plan.AliasToAdd {
		if _, err := d.insertTracedOnConn(ctx, c, "personne_alias", by, 0, true,
			Field{Name: "personne_id", Value: plan.GardeID},
			Field{Name: "alias", Value: alias.Alias},
			Field{Name: "alias_normalise", Value: alias.Normalized},
			Field{Name: "origine", Value: alias.Origin}); err != nil {
			return err
		}
	}
	return nil
}

// fusionCloseGroupsOnConn closes the absorbed versions the plan closes, in the plan's order.
func (d *DB) fusionCloseGroupsOnConn(ctx context.Context, c *sql.Conn, groups []fusionGroupKey,
	members map[fusionGroupKey][]core.FusionAction, plan core.FusionPlan, by, now string) error {
	for _, key := range groups {
		if key.action != "fermer" {
			continue
		}
		if err := checkIdentifier(key.table); err != nil {
			return err
		}
		if err := checkIdentifier(key.column); err != nil {
			return err
		}
		for _, x := range members[key] {
			if err := d.fusionCloseOneOnConn(ctx, c, key, x, plan, by, now); err != nil {
				return err
			}
		}
	}
	return nil
}

// fusionCloseOneOnConn closes one absorbed line: its version, the journal of the closing, and the
// move to the kept one when the closed version follows it.
func (d *DB) fusionCloseOneOnConn(ctx context.Context, c *sql.Conn, key fusionGroupKey, x core.FusionAction,
	plan core.FusionPlan, by, now string) error {
	if _, err := c.ExecContext(ctx,
		fmt.Sprintf("UPDATE %s SET valide_au=? WHERE id=? AND valide_au IS NULL", key.table), now, x.ID); err != nil {
		return fmt.Errorf("close %s #%d: %w", key.table, x.ID, err)
	}
	if err := d.historizeOnConn(ctx, c, key.table, x.ID, "valide_au", nil, now, by, 0); err != nil {
		return err
	}
	why := "None"
	if x.Reason != nil {
		why = *x.Reason
	}
	if err := d.historizeOnConn(ctx, c, key.table, x.ID, "fermee_par", nil,
		fmt.Sprintf("fusion #%d : %s", plan.AbsorbeID, why), by, 0); err != nil {
		return err
	}
	if !x.Reste { // the closed version follows the kept one: its history stays readable there
		if _, err := c.ExecContext(ctx,
			fmt.Sprintf("UPDATE %s SET %s=? WHERE id=?", key.table, key.column), plan.GardeID, x.ID); err != nil {
			return fmt.Errorf("move %s #%d: %w", key.table, x.ID, err)
		}
	}
	return nil
}

// fusionReportGroupsOnConn moves the postponed rows of the plan to the kept one, in batches.
func (d *DB) fusionReportGroupsOnConn(ctx context.Context, c *sql.Conn, groups []fusionGroupKey,
	members map[fusionGroupKey][]core.FusionAction, gardeID int64) error {
	for _, key := range groups {
		if key.action != "reporter" {
			continue
		}
		ids := make([]any, 0, len(members[key]))
		for _, x := range members[key] {
			ids = append(ids, x.ID)
		}
		if err := checkIdentifier(key.table); err != nil {
			return err
		}
		if err := checkIdentifier(key.column); err != nil {
			return err
		}
		for start := 0; start < len(ids); start += fusionBatch {
			end := min(start+fusionBatch, len(ids))
			placeholders := strings.TrimSuffix(strings.Repeat("?,", end-start), ",")
			args := append([]any{gardeID}, ids[start:end]...)
			if _, err := c.ExecContext(ctx, fmt.Sprintf(
				"UPDATE %s SET %s=? WHERE id IN (%s)", key.table, key.column, placeholders), args...); err != nil {
				return fmt.Errorf("report %s rows: %w", key.table, err)
			}
		}
	}
	return nil
}

// fusionPeopleOnConn reads the two people of the merge; either missing refuses.
func fusionPeopleOnConn(ctx context.Context, c *sql.Conn, gardeID, absorbeID int64) (map[string]any, map[string]any, error) {
	gardeRow, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", gardeID)
	if err != nil {
		return nil, nil, err
	}
	absorbeRow, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", absorbeID)
	if err != nil {
		return nil, nil, err
	}
	if gardeRow == nil || absorbeRow == nil {
		return nil, nil, fmt.Errorf("%w: merge people %d and %d", ErrPersonNotFound, gardeID, absorbeID)
	}
	return gardeRow, absorbeRow, nil
}

// fusionArchiveOnConn applies the merge to the two people: the category takeover, the archive of
// the absorbed, and the record of the union.
func (d *DB) fusionArchiveOnConn(ctx context.Context, c *sql.Conn, plan core.FusionPlan, in MergePersonInput) error {
	if plan.Category != nil {
		if _, err := d.updateTracedOnConn(ctx, c, "personne", in.GardeID, in.By, 0,
			Field{Name: "categorie", Value: *plan.Category}); err != nil {
			return err
		}
	}
	if _, err := d.updateTracedOnConn(ctx, c, "personne", in.AbsorbeID, in.By, 0,
		Field{Name: "archive_le", Value: in.Now}); err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx, "UPDATE personne SET fusionnee_dans_id=? WHERE id=?",
		in.GardeID, in.AbsorbeID); err != nil {
		return err
	}
	return d.historizeOnConn(ctx, c, "personne", in.AbsorbeID, "fusionnee_dans", nil,
		in.GardeID, in.By, 0)
}

// fusionRecordOnConn stores the merge record when the merge is not a dry run: the displacements as
// written, the two people, the author. It answers the record id, or nil for a dry run.
func (d *DB) fusionRecordOnConn(ctx context.Context, c *sql.Conn, in MergePersonInput, plan core.FusionPlan,
	before, after core.OrderedObject) (*int64, error) {
	if in.DryRun {
		return nil, nil
	}
	deplacements := core.NewOrderedObject(
		core.Field{Key: "actions", Value: core.ObjectValue(core.FusionRegroup(plan.Actions))},
		core.Field{Key: "alias_ajoutes", Value: fusionAliasListValue(plan.AliasToAdd)},  //nolint:misspell // internal key, stored as Python writes it
		core.Field{Key: "categorie_reprise", Value: fusionCategoryValue(plan.Category)}, //nolint:misspell // internal key, stored as Python writes it
		core.Field{Key: "comptes_avant", Value: core.ObjectValue(before)},               //nolint:misspell // internal key, stored as Python writes it
		core.Field{Key: "comptes_apres", Value: core.ObjectValue(after)},                //nolint:misspell // internal key, stored as Python writes it
	)
	encoded, err := core.EncodeJSON(core.ObjectValue(deplacements), false)
	if err != nil {
		return nil, err
	}
	id, err := d.insertTracedOnConn(ctx, c, "fusion_personne", in.By, 0, false,
		Field{Name: "garde_id", Value: in.GardeID},
		Field{Name: "absorbe_id", Value: in.AbsorbeID},
		Field{Name: "par", Value: in.By},
		Field{Name: "a_sec", Value: int64(0)},
		Field{Name: "deplacements", Value: encoded})
	if err != nil {
		return nil, err
	}
	return &id, nil
}
