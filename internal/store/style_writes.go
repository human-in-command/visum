// Writing style lines (ported from `proposer` of `assistant/services_style.py`): proposing a line
// for a scope never touches a line in force, closes an in-progress proposal when it is replaced,
// and inserts the new proposed row traced into the history journal. Strictly the write path; the
// pure checks live in `internal/core`.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// StyleProposeInput is the input of StyleProposeOnConn (`proposer`).
type StyleProposeInput struct {
	Cle      map[string]any           // scope: personne_id, groupe_id, canal_type, canal_id, sujet_id
	Values   core.StyleProposalValues // comparable normalized values
	Source   string                   // "observe", "suppose", "deduit"
	By       string                   // actor for the audit journal
	ParoleID int64                    // 0 when no approval backs the row
	Now      string                   // UTC ISO instant for valide_du / valide_au
}

// styleProposeAnswer is what StyleProposeOnConn answers.
type styleProposeAnswer struct {
	Action string // "cree", "nouvelle_version", "inchange", "inchange_valide", "inchange_refuse"
	ID     int64
}

// styleProposeQuery reads every row of style_titulaire matching one scope, newest first.
const styleProposeQuery = `SELECT * FROM style_titulaire
	WHERE personne_id IS ? AND groupe_id IS ? AND canal_type IS ? AND canal_id IS ? AND sujet_id IS ?
	ORDER BY id DESC`

// StyleProposeOnConn is the `proposer` of the style service on an open transaction connection:
// it never touches a line `valide` in force. When an in-progress `propose` line holds the same
// values, it answers `inchange`; when the in-force `valide` line holds them, `inchange_valide`;
// when a `refuse` line holds them, `inchange_refuse`. Otherwise it closes an in-progress proposal
// (valide_au = now), remembers a validated line as the replaced one, and inserts the new `propose`
// row traced into `historique`.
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
		// The query is newest-first: the first row of each kind is the one Python's `next()` keeps.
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

// cleInt64 reads an integer scope value from the cle map, zero when absent or NULL.
func cleInt64(cle map[string]any, key string) int64 {
	v, _ := mapInt(cle, key)
	return v
}

// cleText reads a text scope value from the cle map, empty when absent or NULL.
func cleText(cle map[string]any, key string) string {
	v, _ := mapText(cle, key)
	return v
}

// styleProposeFields builds the ordered insert fields for a new proposed style line.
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

// nullStringPtr renders a *string as a journal value: nil when the pointer is nil, NULL-wrapped
// when the text is empty, the text otherwise.
func nullStringPtr(v *string) any {
	if v == nil {
		return nil
	}
	return nullString(*v)
}

// styleFactAttributes are the profile facts `style seed` turns into weak proposals.
var styleFactAttributes = []string{"style_tutoiement", "style_ton", "style_moment"}

// styleFactsOnConn reads the current style facts of every non-owner, non-archived human person,
// grouped by person id (`style amorcer`'s facts query). Each person's entry also carries its slug.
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

// StyleFacts reads the current style facts of every non-owner, non-archived human person
// (`style amorcer`'s facts query), on a read connection.
func (d *DB) StyleFacts(ctx context.Context) (map[int64]map[string]any, error) {
	var out map[int64]map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		out, err = styleFactsOnConn(ctx, c)
		return err
	})
	return out, err
}

// StyleDecisionRow is one style row read before a validation or refusal decision.
type StyleDecisionRow struct {
	Line       core.StyleLine
	ReplacesID *int64
}

// StyleForDecision reads one style row by id (`trouver` on `style_titulaire`).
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

// StyleValidateInput is the validated write of `style validate` (`style_valider`).
type StyleValidateInput struct {
	Row            StyleDecisionRow
	HasCorrections bool
	Values         core.StyleProposalValues
	ApprovalID     int64
	By             string
	Now            string
	Translator     *core.Translator
}

// styleActiveValidatedQuery finds a standing validated row for the same scope other than the target.
const styleActiveValidatedQuery = `SELECT * FROM style_titulaire
	WHERE personne_id IS ? AND groupe_id IS ? AND canal_type IS ? AND canal_id IS ? AND sujet_id IS ?
	AND statut='valide' AND valide_au IS NULL AND id<>?`

// StyleValidate validates a proposed style row (`style_valider`): closes any standing validated row
// for the same scope, either promotes the proposal in place (when no `--correct` overrides were
// given) or closes it and inserts a new corrected validated row, and returns the resulting view.
func (d *DB) StyleValidate(ctx context.Context, in StyleValidateInput) (StyleLineView, error) {
	var view StyleLineView
	line := in.Row.Line
	err := d.tx(ctx, func(c *sql.Conn) error {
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

// StyleRefuse marks a style line refused and closes it (`style_refuser`), tracing every changed column.
func (d *DB) StyleRefuse(ctx context.Context, id, approvalID int64, by, now string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		_, err := d.updateTracedOnConn(ctx, c, "style_titulaire", id, by, approvalID,
			Field{Name: "statut", Value: core.StyleStatusRefused},
			Field{Name: "parole_id", Value: approvalID},
			Field{Name: "valide_au", Value: now},
		)
		return err
	})
}
