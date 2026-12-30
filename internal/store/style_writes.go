//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

type StyleProposeInput struct {
	Cle      map[string]any // scope: personne_id, groupe_id, canal_type, canal_id, sujet_id
	Values   core.StyleProposalValues
	Source   string // "observe", "suppose", "deduit"
	By       string
	ParoleID int64  // 0 when no approval backs the row
	Now      string // UTC ISO instant for valide_du / valide_au
}

type styleProposeAnswer struct {
	Action string // "cree", "nouvelle_version", "inchange", "inchange_valide", "inchange_refuse"
	ID     int64
}

const styleProposeQuery = `SELECT * FROM style_titulaire
	WHERE personne_id IS ? AND groupe_id IS ? AND canal_type IS ? AND canal_id IS ? AND sujet_id IS ?
	ORDER BY id DESC`

// Never touches a line `valide` in force: only an in-progress proposal is closed and replaced.
func (d *DB) StyleProposeOnConn(ctx context.Context, c *sql.Conn, input StyleProposeInput) (styleProposeAnswer, error) {
	cle := []any{
		nullInt64(cleInt64(input.Cle, "personne_id")),
		nullInt64(cleInt64(input.Cle, "groupe_id")),
		nullString(cleText(input.Cle, "canal_type")),
		nullInt64(cleInt64(input.Cle, "canal_id")),
		nullInt64(cleInt64(input.Cle, "sujet_id")),
	}
	rows, err := rowMap(ctx, c, styleProposeQuery, cle...)
	if err != nil {
		return styleProposeAnswer{}, err
	}
	var enCoursP, enCoursV *core.StyleLine
	var refusee *core.StyleLine
	for i := range rows {
		line := styleLineOf(rows[i])
		// The query is newest-first: the first row of each kind is the one kept.
		switch {
		case line.ValidTo == "" && line.Status == core.StyleStatusProposed && enCoursP == nil:
			enCoursP = &line
		case line.ValidTo == "" && line.Status == core.StyleStatusValidated && enCoursV == nil:
			enCoursV = &line
		case line.Status == core.StyleStatusRefused && refusee == nil:
			refusee = &line
		}
	}
	if enCoursP != nil && core.SameStyleValues(*enCoursP, input.Values) {
		return styleProposeAnswer{Action: "inchange", ID: enCoursP.ID}, nil
	}
	if enCoursV != nil && core.SameStyleValues(*enCoursV, input.Values) {
		return styleProposeAnswer{Action: "inchange_valide", ID: enCoursV.ID}, nil
	}
	if refusee != nil && core.SameStyleValues(*refusee, input.Values) {
		return styleProposeAnswer{Action: "inchange_refuse", ID: refusee.ID}, nil
	}
	var remplace any
	if enCoursP != nil {
		if _, err := d.updateTracedOnConn(ctx, c, "style_titulaire", enCoursP.ID, input.By,
			input.ParoleID, Field{Name: "valide_au", Value: input.Now}); err != nil {
			return styleProposeAnswer{}, err
		}
		remplace = enCoursP.ID
	} else if enCoursV != nil {
		remplace = enCoursV.ID
	}
	fields := styleProposeFields(input.Cle, input.Values, input.Source, input.Now, remplace)
	id, err := d.insertTracedOnConn(ctx, c, "style_titulaire", input.By, input.ParoleID, true, fields...)
	if err != nil {
		return styleProposeAnswer{}, err
	}
	if remplace != nil {
		return styleProposeAnswer{Action: "nouvelle_version", ID: id}, nil
	}
	return styleProposeAnswer{Action: "cree", ID: id}, nil
}

// Zero when absent or NULL.
func cleInt64(cle map[string]any, key string) int64 {
	v, _ := mapInt(cle, key)
	return v
}

// Empty when absent or NULL.
func cleText(cle map[string]any, key string) string {
	v, _ := mapText(cle, key)
	return v
}

func styleProposeFields(cle map[string]any, values core.StyleProposalValues, source, now string,
	remplace any) []Field {
	return []Field{
		{Name: "personne_id", Value: nullInt64(cleInt64(cle, "personne_id"))},
		{Name: "groupe_id", Value: nullInt64(cleInt64(cle, "groupe_id"))},
		{Name: "canal_type", Value: nullString(cleText(cle, "canal_type"))},
		{Name: "canal_id", Value: nullInt64(cleInt64(cle, "canal_id"))},
		{Name: "sujet_id", Value: nullInt64(cleInt64(cle, "sujet_id"))},
		{Name: "tutoiement", Value: values.AddressForm},
		{Name: "registre", Value: values.Register},
		{Name: "longueur", Value: values.Length},
		{Name: "emojis", Value: values.Emojis},
		{Name: "ouverture", Value: nullStringPtr(values.Opening)},
		{Name: "cloture", Value: nullStringPtr(values.Closing)},
		{Name: "langue", Value: nullStringPtr(values.Language)},
		{Name: "notes", Value: nullStringPtr(values.Notes)},
		{Name: "exemples", Value: nullStringPtr(values.Examples)},
		{Name: "confiance", Value: values.Trust},
		{Name: "source", Value: source},
		{Name: "statut", Value: core.StyleStatusProposed},
		{Name: "valide_du", Value: now},
		{Name: "remplace_id", Value: remplace},
	}
}

// nil for a nil pointer, a NULL-wrapped value for an empty text.
func nullStringPtr(v *string) any {
	if v == nil {
		return nil
	}
	return nullString(*v)
}

var styleFactAttributes = []string{"style_tutoiement", "style_ton", "style_moment"}

func styleFactsOnConn(ctx context.Context, c *sql.Conn) (map[int64]map[string]any, error) {
	query := `SELECT f.personne_id, p.slug, f.attribut, f.valeur, f.source FROM fait_personne f
		JOIN personne p ON p.id=f.personne_id
		WHERE f.valide_au IS NULL AND p.est_titulaire=0 AND p.nature='humain' AND p.archive_le IS NULL
		AND f.attribut IN (` + placeHolders(len(styleFactAttributes)) + `)
		ORDER BY f.personne_id, f.id`
	args := make([]any, 0, len(styleFactAttributes))
	for _, attr := range styleFactAttributes {
		args = append(args, attr)
	}
	rows, err := rowMap(ctx, c, query, args...)
	if err != nil {
		return nil, err
	}
	out := map[int64]map[string]any{}
	for _, row := range rows {
		pid := mustInt(row, "personne_id")
		entry, has := out[pid]
		if !has {
			entry = map[string]any{"slug": rowString(row, "slug")}
			out[pid] = entry
		}
		attr := rowString(row, "attribut")
		entry[attr] = row
	}
	return out, nil
}

func (d *DB) StyleFacts(ctx context.Context) (map[int64]map[string]any, error) {
	var out map[int64]map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		out, err = styleFactsOnConn(ctx, c)
		return err
	})
	return out, err
}

type StyleDecisionRow struct {
	Line       core.StyleLine
	ReplacesID *int64
}

func (d *DB) StyleForDecision(ctx context.Context, id int64) (StyleDecisionRow, error) {
	var out StyleDecisionRow
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM style_titulaire WHERE id=?", id)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrStyleNotFound, id)
		}
		out = StyleDecisionRow{
			Line:       styleLineOf(row),
			ReplacesID: intPtr(row, "remplace_id"),
		}
		return nil
	})
	return out, err
}

type StyleValidateInput struct {
	Row            StyleDecisionRow
	HasCorrections bool
	Values         core.StyleProposalValues
	ApprovalID     int64
	By             string
	Now            string
	Translator     *core.Translator
}

const styleActiveValidatedQuery = `SELECT * FROM style_titulaire
	WHERE personne_id IS ? AND groupe_id IS ? AND canal_type IS ? AND canal_id IS ? AND sujet_id IS ?
	AND statut='valide' AND valide_au IS NULL AND id<>?`

func (d *DB) StyleValidate(ctx context.Context, in StyleValidateInput) (StyleLineView, error) {
	var view StyleLineView
	line := in.Row.Line
	err := d.txKeeping(ctx, in.ApprovalID, func(c *sql.Conn) error {
		ancienne, err := oneRow(ctx, c, styleActiveValidatedQuery,
			optionalInt(line.PersonID), optionalInt(line.GroupID), nullString(line.ChannelType),
			optionalInt(line.ChannelID), optionalInt(line.TopicID), line.ID)
		if err != nil {
			return err
		}
		if ancienne != nil {
			if _, err := d.updateTracedOnConn(ctx, c, "style_titulaire", mustInt(ancienne, "id"),
				in.By, in.ApprovalID, Field{Name: "valide_au", Value: in.Now}); err != nil {
				return err
			}
		}
		nid := line.ID
		if !in.HasCorrections {
			remplace := in.Row.ReplacesID
			if ancienne != nil {
				aid := mustInt(ancienne, "id")
				remplace = &aid
			}
			if _, err := d.updateTracedOnConn(ctx, c, "style_titulaire", line.ID, in.By, in.ApprovalID,
				Field{Name: "statut", Value: core.StyleStatusValidated},
				Field{Name: "source", Value: core.StyleSourceOwner},
				Field{Name: "parole_id", Value: in.ApprovalID},
				Field{Name: "confiance", Value: core.StyleTrustHigh},
				Field{Name: "remplace_id", Value: optionalInt(remplace)},
			); err != nil {
				return err
			}
		} else {
			if _, err := d.updateTracedOnConn(ctx, c, "style_titulaire", line.ID, in.By, in.ApprovalID,
				Field{Name: "valide_au", Value: in.Now}); err != nil {
				return err
			}
			nid, err = d.insertTracedOnConn(ctx, c, "style_titulaire", in.By, in.ApprovalID, true,
				styleValidateInsertFields(line, in.Values, in.ApprovalID, in.Now)...)
			if err != nil {
				return err
			}
		}
		row, err := oneRow(ctx, c, styleJoinedQuery+" WHERE st.id=?", nid)
		if err != nil {
			return err
		}
		view = styleViewOf(row, in.Translator)
		return nil
	})
	return view, err
}

func styleValidateInsertFields(line core.StyleLine, values core.StyleProposalValues,
	approvalID int64, now string) []Field {
	return []Field{
		{Name: "personne_id", Value: optionalInt(line.PersonID)},
		{Name: "groupe_id", Value: optionalInt(line.GroupID)},
		{Name: "canal_type", Value: nullString(line.ChannelType)},
		{Name: "canal_id", Value: optionalInt(line.ChannelID)},
		{Name: "sujet_id", Value: optionalInt(line.TopicID)},
		{Name: "tutoiement", Value: values.AddressForm},
		{Name: "registre", Value: values.Register},
		{Name: "longueur", Value: values.Length},
		{Name: "emojis", Value: values.Emojis},
		{Name: "ouverture", Value: nullStringPtr(values.Opening)},
		{Name: "cloture", Value: nullStringPtr(values.Closing)},
		{Name: "langue", Value: nullStringPtr(values.Language)},
		{Name: "notes", Value: nullStringPtr(values.Notes)},
		{Name: "exemples", Value: nullStringPtr(values.Examples)},
		{Name: "confiance", Value: values.Trust},
		{Name: "source", Value: core.StyleSourceOwner},
		{Name: "statut", Value: core.StyleStatusValidated},
		{Name: "parole_id", Value: approvalID},
		{Name: "valide_du", Value: now},
		{Name: "remplace_id", Value: line.ID},
	}
}

func (d *DB) StyleRefuse(ctx context.Context, id, approvalID int64, by, now string) error {
	return d.txKeeping(ctx, approvalID, func(c *sql.Conn) error {
		_, err := d.updateTracedOnConn(ctx, c, "style_titulaire", id, by, approvalID,
			Field{Name: "statut", Value: core.StyleStatusRefused},
			Field{Name: "parole_id", Value: approvalID},
			Field{Name: "valide_au", Value: now},
		)
		return err
	})
}
