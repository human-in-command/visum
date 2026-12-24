// The person merge writes (ported from `assistant/services_fusion.py`): the coverage guard that
// refuses a schema the merge does not cover, the row loading and the reference counts around two
// people, the application of a plan inside one transaction, the dry run that computes it and rolls
// it back, and the dismissed pairs of `person distinct`. The pure rules live in internal/core.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// fusionTable is one table whose columns refer to a person, as the merge reads it. Simples: only
// the ids count (the author of a reaction follows the person).
type fusionTable struct {
	Table   string
	Cols    []string
	Simples bool
}

// fusionTraitees is the TRAITEES table of the reference, in order: the tables the merge moves, and
// for each the columns referring to a person. The order is the order of the plan and of the
// counts; it is the order of `noyau/fusion.py`, byte for byte.
var fusionTraitees = []fusionTable{
	{Table: "identite", Cols: []string{"personne_id"}},
	{Table: "personne_alias", Cols: []string{"personne_id"}},
	{Table: "fait_personne", Cols: []string{"personne_id"}},
	{Table: "confiance", Cols: []string{"personne_id"}},
	{Table: "relation", Cols: []string{"de_personne_id", "vers_personne_id"}},
	{Table: "groupe_membre", Cols: []string{"personne_id"}},
	{Table: "personne_sujet", Cols: []string{"personne_id"}},
	{Table: "dossier_personne", Cols: []string{"personne_id"}},
	{Table: "canal_membre", Cols: []string{"personne_id"}, Simples: true},
	{Table: "message", Cols: []string{"auteur_personne_id"}, Simples: true},
	{Table: "message_destinataire", Cols: []string{"personne_id"}, Simples: true},
	{Table: "evenement", Cols: []string{"organisateur_id"}, Simples: true},
	{Table: "evenement_participant", Cols: []string{"personne_id"}},
	{Table: "journal", Cols: []string{"personne_id"}, Simples: true},
	{Table: "journal_personne", Cols: []string{"personne_id"}},
	{Table: "regle_mode", Cols: []string{"personne_id"}},
	{Table: "follow_rule", Cols: []string{"personne_id"}},
	{Table: "follow_condition", Cols: []string{"personne_id"}, Simples: true},
	{Table: "style_titulaire", Cols: []string{"personne_id"}},
	{Table: "message_reaction", Cols: []string{"personne_id"}, Simples: true},
	{Table: "rule_target", Cols: []string{"personne_id"}},
	{Table: "qualification_differee", Cols: []string{"personne_id"}, Simples: true},
}

// fusionPolymorphes are the references without a foreign key (objet_table = 'personne'): the type
// column and the id column, in the order of the reference.
var fusionPolymorphes = []struct{ Table, TypeCol, IDCol string }{
	{Table: "note", TypeCol: "objet_table", IDCol: "objet_id"},
	{Table: "lien", TypeCol: "objet_table", IDCol: "objet_id"},
}

// fusionIgnored are the columns referring to a person that the merge leaves alone, on purpose.
var fusionIgnored = map[string]bool{
	"personne.fusionnee_dans_id":       true, // the merge itself
	"fusion_personne.garde_id":         true, // merge log
	"fusion_personne.absorbe_id":       true, // merge log
	"personne_distincte.personne_a_id": true, // read through the merges
	"personne_distincte.personne_b_id": true, // read through the merges
	"regle_urgence.personne_id":        true, // read-only history since visum#26
}

// fusionBatch is the size of the batches the postponed ids move in.
const fusionBatch = 400

// FusionCoverageError lists the columns referring to a person that the merge does not handle: a
// schema the merge would silently forget a table of.
type FusionCoverageError struct {
	Columns []string
}

func (e *FusionCoverageError) Error() string {
	return "the merge does not cover: " + strings.Join(e.Columns, ", ")
}

// errFusionDryRun rolls the dry-run transaction back once the plan was computed.
var errFusionDryRun = errors.New("dry run")

// FusionCoverage is the read of `verifier_couverture`: every column of the schema referring to a
// person must be handled or ignored by the merge. It answers the uncovered columns, sorted; an
// empty answer means the merge can run.
func (d *DB) FusionCoverage(ctx context.Context) ([]string, error) {
	handled := map[string]bool{}
	for _, table := range fusionTraitees {
		for _, col := range table.Cols {
			handled[table.Table+"."+col] = true
		}
	}
	for key := range fusionIgnored {
		handled[key] = true
	}
	var uncovered []string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		tables, err := rowMap(ctx, c,
			"SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'")
		if err != nil {
			return err
		}
		for _, table := range tables {
			name := rowString(table, "name")
			if !identifierPattern.MatchString(name) {
				continue
			}
			err := eachRow(ctx, c, fmt.Sprintf("PRAGMA foreign_key_list(%s)", name), func(scan scanFunc) error {
				var id, seq int64
				var refTable, fromCol, toCol, onUpdate, onDelete, match string
				if err := scan(&id, &seq, &refTable, &fromCol, &toCol, &onUpdate, &onDelete, &match); err != nil {
					return err
				}
				if refTable == "personne" && !handled[name+"."+fromCol] {
					uncovered = append(uncovered, name+"."+fromCol)
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(uncovered)
	return uncovered, nil
}

// fusionRowOf reads one stored row into the shape the planner reads: every column a rule reads has
// a field, a table that does not select it leaves it nil.
func fusionRowOf(row map[string]any) core.FusionRow {
	return core.FusionRow{
		ID:            mustInt(row, "id"),
		ValidUntil:    textPtr(row, "valide_au"),
		Type:          textPtr(row, "type"),
		Value:         textPtr(row, "valeur"),
		Attribute:     textPtr(row, "attribut"),
		Level:         textPtr(row, "niveau"),
		Axis:          textPtr(row, "axe"),
		FromID:        intPtr(row, "de_personne_id"),
		ToID:          intPtr(row, "vers_personne_id"),
		GroupID:       intPtr(row, "groupe_id"),
		SubjectID:     intPtr(row, "sujet_id"),
		CaseID:        intPtr(row, "dossier_id"),
		EventID:       intPtr(row, "evenement_id"),
		LogID:         intPtr(row, "journal_id"),
		RuleID:        intPtr(row, "rule_id"),
		MandateID:     intPtr(row, "mandat_id"),
		CanalID:       intPtr(row, "canal_id"),
		CanalType:     textPtr(row, "canal_type"),
		Status:        textPtr(row, "statut"),
		Send:          textPtr(row, "envoi"),
		Mark:          textPtr(row, "marque"),
		MarkText:      textPtr(row, "texte_marque"),
		DefaultSystem: intPtr(row, "defaut_systeme"),
		Text:          textPtr(row, "texte"),
		System:        textPtr(row, "systeme"),
		Normalized:    textPtr(row, "alias_normalise"),
	}
}

// fusionLoadOnConn is `charger`: the rows of every table touching the two people, in the order the
// reference iterates them.
func (d *DB) fusionLoadOnConn(ctx context.Context, c *sql.Conn, gardeID, absorbeID int64) (map[string]core.FusionTableRows, error) {
	out := map[string]core.FusionTableRows{}
	for _, table := range fusionTraitees {
		for _, person := range [2]int64{gardeID, absorbeID} {
			rows, err := d.fusionLinesOnConn(ctx, c, table, person)
			if err != nil {
				return nil, err
			}
			side := out[table.Table]
			if person == gardeID {
				side.Garde = append(side.Garde, rows...)
			} else {
				side.Absorbe = append(side.Absorbe, rows...)
			}
			out[table.Table] = side
		}
	}
	for _, poly := range fusionPolymorphes {
		for _, person := range [2]int64{gardeID, absorbeID} {
			rows, err := rowMap(ctx, c,
				fmt.Sprintf("SELECT * FROM %s WHERE %s='personne' AND %s=?", poly.Table, poly.TypeCol, poly.IDCol),
				person)
			if err != nil {
				return nil, err
			}
			converted := make([]core.FusionRow, 0, len(rows))
			for _, row := range rows {
				converted = append(converted, fusionRowOf(row))
			}
			side := out[poly.Table]
			if person == gardeID {
				side.Garde = append(side.Garde, converted...)
			} else {
				side.Absorbe = append(side.Absorbe, converted...)
			}
			out[poly.Table] = side
		}
	}
	return out, nil
}

// fusionLinesOnConn reads the rows of one table touching one person (`_lignes`).
func (d *DB) fusionLinesOnConn(ctx context.Context, c *sql.Conn, table fusionTable, personID int64) ([]core.FusionRow, error) {
	columns := table.Cols
	conditions := make([]string, len(columns))
	args := make([]any, len(columns))
	for i, col := range columns {
		conditions[i] = col + "=?"
		args[i] = personID
	}
	selection := "*"
	if table.Simples {
		selection = "id"
	}
	rows, err := rowMap(ctx, c,
		fmt.Sprintf("SELECT %s FROM %s WHERE %s", selection, table.Table, strings.Join(conditions, " OR ")), args...)
	if err != nil {
		return nil, err
	}
	out := make([]core.FusionRow, 0, len(rows))
	for _, row := range rows {
		line := fusionRowOf(row)
		if table.Table == "follow_rule" {
			if line.Conditions, err = fusionFollowConditions(ctx, c, line.ID, personID); err != nil {
				return nil, err
			}
		}
		out = append(out, line)
	}
	return out, nil
}

// fusionFollowConditions is what a follow rule is about beside the merged person, so that the merge only
// closes a rule saying the same thing as one of the kept person.
func fusionFollowConditions(ctx context.Context, c *sql.Conn, ruleID, personID int64) (*string, error) {
	rows, err := rowMap(ctx, c, `SELECT clause, fact, value, personne_id, groupe_id, canal_id, sujet_id, compte_id,
		espace_id FROM follow_condition WHERE rule_id=? ORDER BY clause, fact, value, groupe_id, canal_id,
		sujet_id, compte_id, espace_id, personne_id`, ruleID)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	for _, row := range rows {
		ref := ""
		for _, column := range []string{"personne_id", "groupe_id", "canal_id", "sujet_id", "compte_id", "espace_id"} {
			if id, ok := mapInt(row, column); ok {
				ref = strconv.FormatInt(id, 10)
				if column == "personne_id" && id == personID {
					ref = "merged"
				}
			}
		}
		fmt.Fprintf(&out, "%d %s %q %s;", mustInt(row, "clause"), rowString(row, "fact"), rowString(row, "value"), ref)
	}
	// a rule of a key and a common one never say the same thing (visum#961)
	owner, err := oneRow(ctx, c, "SELECT client_key_id FROM follow_rule WHERE id=?", ruleID)
	if err != nil {
		return nil, err
	}
	if owner != nil {
		if keyID, ok := mapInt(owner, "client_key_id"); ok {
			fmt.Fprintf(&out, "key %d;", keyID)
		}
	}
	signature := out.String()
	return &signature, nil
}

// fusionCountsOnConn is `comptes_references`: per table.column, how many rows point at each of the
// two people; a column with no row on either side is left out.
func (d *DB) fusionCountsOnConn(ctx context.Context, c *sql.Conn, gardeID, absorbeID int64) (core.OrderedObject, error) {
	out := core.NewOrderedObject()
	count := func(table, column, condition string) error {
		var gardeCount, absorbeCount int64
		if err := c.QueryRowContext(ctx,
			fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s", table, condition), gardeID).Scan(&gardeCount); err != nil {
			return err
		}
		if err := c.QueryRowContext(ctx,
			fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s", table, condition), absorbeID).Scan(&absorbeCount); err != nil {
			return err
		}
		if gardeCount == 0 && absorbeCount == 0 {
			return nil
		}
		out.Set(table+"."+column, core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "garde", Value: core.IntValue(gardeCount)},     //nolint:misspell // internal key, translated at the boundary
			core.Field{Key: "absorbe", Value: core.IntValue(absorbeCount)}, //nolint:misspell // internal key, translated at the boundary
		)))
		return nil
	}
	for _, table := range fusionTraitees {
		for _, col := range table.Cols {
			if err := count(table.Table, col, col+"=?"); err != nil {
				return out, err
			}
		}
	}
	for _, poly := range fusionPolymorphes {
		if err := count(poly.Table, poly.IDCol,
			poly.TypeCol+"='personne' AND "+poly.IDCol+"=?"); err != nil {
			return out, err
		}
	}
	return out, nil
}

// FusionCounts is FusionCounts on an open connection.
func (d *DB) FusionCounts(ctx context.Context, gardeID, absorbeID int64) (core.OrderedObject, error) {
	var out core.OrderedObject
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		out, err = d.fusionCountsOnConn(ctx, c, gardeID, absorbeID)
		return err
	})
	return out, err
}

// MergePersonInput is one merge, both people already resolved exactly.
type MergePersonInput struct {
	GardeID   int64
	AbsorbeID int64
	DryRun    bool
	By        string
	Now       string
}

// MergeBrief is one person as the merge answers it.
type MergeBrief struct {
	ID     int64
	Slug   string
	Name   string
	Nature string
}

// MergePersonResult is what `person merge` answers: the record id (nil for a dry run), the two
// briefs, the plan counts, the reference counts before and after, the conflicts, the aliases.
type MergePersonResult struct {
	FusionID   *int64
	DryRun     bool
	Garde      MergeBrief
	Absorbe    MergeBrief
	Counts     core.OrderedObject
	Before     core.OrderedObject
	After      core.OrderedObject
	Conflicts  []core.FusionAction
	AliasAdded []core.FusionNewAlias
	// NameCrossesSpaces: the absorbed card is from a space the kept one is not, whose keys will read the kept name.
	NameCrossesSpaces bool
}

// MergePerson runs the merge in one transaction (`personne_fusionner`): the coverage guard first,
// then the counts, the plan, the application, the archive and the merge record. A dry run computes
// the same plan and rolls everything back.
func (d *DB) MergePerson(ctx context.Context, in MergePersonInput, tr *core.Translator) (MergePersonResult, error) {
	uncovered, err := d.FusionCoverage(ctx)
	if err != nil {
		return MergePersonResult{}, err
	}
	if len(uncovered) > 0 {
		return MergePersonResult{}, &FusionCoverageError{Columns: uncovered}
	}
	var out MergePersonResult
	err = d.tx(ctx, func(c *sql.Conn) error {
		before, err := d.fusionCountsOnConn(ctx, c, in.GardeID, in.AbsorbeID)
		if err != nil {
			return err
		}
		rows, err := d.fusionLoadOnConn(ctx, c, in.GardeID, in.AbsorbeID)
		if err != nil {
			return err
		}
		gardeRow, absorbeRow, err := fusionPeopleOnConn(ctx, c, in.GardeID, in.AbsorbeID)
		if err != nil {
			return err
		}
		plan := core.PlanFusion(core.FusionPlanInput{
			Garde: core.FusionMergePerson{
				ID: mustInt(gardeRow, "id"), Slug: rowString(gardeRow, "slug"),
				Name: personNameOf(gardeRow), Category: textPtr(gardeRow, "categorie"),
			},
			Absorbe: core.FusionMergePerson{
				ID: mustInt(absorbeRow, "id"), Slug: rowString(absorbeRow, "slug"),
				Name: personNameOf(absorbeRow), Category: textPtr(absorbeRow, "categorie"),
			},
			Rows: rows,
		}, tr)
		crosses, err := d.mergeCrossesSpacesOnConn(ctx, c, in.GardeID, in.AbsorbeID)
		if err != nil {
			return err
		}
		if err := d.fusionApplyOnConn(ctx, c, plan, in.By, in.Now); err != nil {
			return err
		}
		if err := d.fusionArchiveOnConn(ctx, c, plan, in); err != nil {
			return err
		}
		if date, later := core.MergedSealDate(rowString(gardeRow, "scelle_le"), rowString(absorbeRow, "scelle_le")); later {
			if _, err := d.updateTracedOnConn(ctx, c, "personne", in.GardeID, in.By, 0,
				Field{Name: "scelle_le", Value: date}); err != nil {
				return err
			}
		}
		after, err := d.fusionCountsOnConn(ctx, c, in.GardeID, in.AbsorbeID)
		if err != nil {
			return err
		}
		fusionID, err := d.fusionRecordOnConn(ctx, c, in, plan, before, after)
		if err != nil {
			return err
		}
		out = MergePersonResult{
			DryRun:   in.DryRun,
			FusionID: fusionID,
			Garde:    fusionBriefOf(gardeRow),
			Absorbe:  fusionBriefOf(absorbeRow),
			Counts:   plan.Counts, Before: before, After: after,
			Conflicts: plan.Conflicts, AliasAdded: plan.AliasToAdd, NameCrossesSpaces: crosses,
		}
		if in.DryRun {
			return errFusionDryRun
		}
		return nil
	})
	if errors.Is(err, errFusionDryRun) {
		return out, nil
	}
	return out, err
}

// fusionBriefOf reads one person row into the brief the merge answers.
func fusionBriefOf(row map[string]any) MergeBrief {
	return MergeBrief{ID: mustInt(row, "id"), Slug: rowString(row, "slug"),
		Name: personNameOf(row), Nature: rowString(row, "nature")}
}

// fusionAliasListValue is the stored form of the new aliases: [{alias, alias_normalise, origine}].
func fusionAliasListValue(aliases []core.FusionNewAlias) core.Value {
	items := make([]core.Value, 0, len(aliases))
	for _, alias := range aliases {
		items = append(items, core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "alias", Value: core.StringValue(alias.Alias)},
			core.Field{Key: "alias_normalise", Value: core.StringValue(alias.Normalized)}, //nolint:misspell // internal key, stored as Python writes it
			core.Field{Key: "origine", Value: core.StringValue(alias.Origin)},
		)))
	}
	return core.ListValue(items)
}

// fusionCategoryValue is the stored category takeover: null when there is none.
func fusionCategoryValue(category *string) core.Value {
	if category == nil {
		return core.NullValue()
	}
	return core.StringValue(*category)
}

// DistinctResult is what `person distinct` answers: the two briefs, in the given order, and whether
// the pair was already dismissed.
type DistinctResult struct {
	Persons [2]MergeBrief
	Already bool
}

// DistinctPersons dismisses a pair of people (`personne_distinguer`): the pair is no longer
// suggested, uniting them stays possible. An already dismissed pair changes nothing.
func (d *DB) DistinctPersons(ctx context.Context, firstID, secondID int64, by string) (DistinctResult, error) {
	var out DistinctResult
	err := d.tx(ctx, func(c *sql.Conn) error {
		firstRow, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", firstID)
		if err != nil {
			return err
		}
		secondRow, err := oneRow(ctx, c, "SELECT * FROM personne WHERE id=?", secondID)
		if err != nil {
			return err
		}
		if firstRow == nil || secondRow == nil {
			return fmt.Errorf("%w: people %d and %d", ErrPersonNotFound, firstID, secondID)
		}
		out.Persons = [2]MergeBrief{fusionBriefOf(firstRow), fusionBriefOf(secondRow)}
		pairFirst, pairSecond := min(firstID, secondID), max(firstID, secondID)
		existing, err := oneRow(ctx, c,
			"SELECT id FROM personne_distincte WHERE personne_a_id=? AND personne_b_id=?", pairFirst, pairSecond)
		if err != nil {
			return err
		}
		if existing != nil {
			out.Already = true
			return nil
		}
		_, err = d.insertTracedOnConn(ctx, c, "personne_distincte", by, 0, true,
			Field{Name: "personne_a_id", Value: pairFirst},
			Field{Name: "personne_b_id", Value: pairSecond},
			Field{Name: "par", Value: by})
		return err
	})
	return out, err
}
