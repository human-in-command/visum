// Reading the owner's style lines (ported from `resume`, `_noms`, `_filtre_lister` and
// `style_lister` of `assistant/services_style.py`): `style list`, and the shared line view the other
// style reads rest on. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// StyleLineView is one style line as shown (`resume`).
type StyleLineView struct {
	ID          int64    `json:"id"`
	Status      string   `json:"status"`
	Source      string   `json:"source"`
	Trust       string   `json:"trust"`
	Person      *string  `json:"person"`
	Topic       *string  `json:"topic"`
	Channel     *string  `json:"channel"`
	AddressForm string   `json:"address_form"`
	Register    string   `json:"register"`
	Length      string   `json:"length"`
	Emojis      string   `json:"emojis"`
	Opening     *string  `json:"opening"`
	Closing     *string  `json:"closing"`
	Language    *string  `json:"language"`
	Notes       *string  `json:"notes"`
	Examples    []string `json:"examples"`
	InProgress  bool     `json:"in_progress"`
	ApprovalID  *int64   `json:"approval_id"`
	ReplacesID  *int64   `json:"replaces_id"`
}

// styleNoms is the readable names of a style line (`_noms`).
type styleNoms struct {
	PersonSlug   *string
	PersonName   *string
	GroupSlug    *string
	TopicSlug    *string
	ChannelTitle *string
	ChannelType  *string
}

// styleJoinedQuery reads style rows with their readable names joined.
const styleJoinedQuery = `SELECT st.*, p.slug AS n_p_slug, p.nom AS n_p_nom, g.slug AS n_g_slug,
	s.slug AS n_s_slug, s.libelle AS n_s_libelle, c.titre AS n_c_titre, c.type AS n_c_type, c.id AS n_c_id
	FROM style_titulaire st
	LEFT JOIN personne p ON p.id=st.personne_id LEFT JOIN groupe g ON g.id=st.groupe_id
	LEFT JOIN sujet s ON s.id=st.sujet_id LEFT JOIN canal c ON c.id=st.canal_id`

// styleNomsOf reads the joined names of one row.
func styleNomsOf(row map[string]any, tr *core.Translator) styleNoms {
	noms := styleNoms{
		PersonSlug: textPtr(row, "n_p_slug"), PersonName: textPtr(row, "n_p_nom"),
		GroupSlug: textPtr(row, "n_g_slug"), TopicSlug: textPtr(row, "n_s_slug"),
		ChannelType: textPtr(row, "canal_type"),
	}
	if channelID, ok := mapInt(row, "n_c_id"); ok {
		title := textPtr(row, "n_c_titre")
		if title == nil || *title == "" {
			label := ruleTranslator(tr).T("msg.services_style.channel_label", core.IntParam("id", channelID))
			title = &label
		}
		noms.ChannelTitle = title
		if noms.ChannelType == nil {
			noms.ChannelType = textPtr(row, "n_c_type")
		}
	}
	return noms
}

// styleViewOf is `resume`.
func styleViewOf(row map[string]any, tr *core.Translator) StyleLineView {
	tr = ruleTranslator(tr)
	noms := styleNomsOf(row, tr)
	person := noms.PersonSlug
	if person == nil {
		person = noms.GroupSlug
	}
	topic := noms.TopicSlug
	if topic == nil {
		text := tr.T("msg.services_style.all")
		topic = &text
	}
	channel := noms.ChannelTitle
	if channel == nil {
		channel = noms.ChannelType
	}
	if channel == nil {
		text := tr.T("msg.services_style.all")
		channel = &text
	}
	return StyleLineView{
		ID: mustInt(row, "id"), Status: rowString(row, "statut"), Source: rowString(row, "source"),
		Trust: rowString(row, "confiance"), Person: person, Topic: topic, Channel: channel,
		AddressForm: rowString(row, "tutoiement"), Register: rowString(row, "registre"),
		Length: rowString(row, "longueur"), Emojis: rowString(row, "emojis"),
		Opening: textPtr(row, "ouverture"), Closing: textPtr(row, "cloture"),
		Language: textPtr(row, "langue"), Notes: textPtr(row, "notes"),
		Examples:   core.ParseStyleExamples(rowString(row, "exemples")),
		InProgress: !hasTextValue(row, "valide_au"),
		ApprovalID: intPtr(row, "parole_id"), ReplacesID: intPtr(row, "remplace_id"),
	}
}

// hasTextValue says whether a row column holds a non-empty text.
func hasTextValue(row map[string]any, key string) bool {
	value, ok := mapText(row, key)
	return ok && value != ""
}

// styleLineOf is one row as the pure resolution reads it.
func styleLineOf(row map[string]any) core.StyleLine {
	return core.StyleLine{
		ID: mustInt(row, "id"), PersonID: intPtr(row, "personne_id"), GroupID: intPtr(row, "groupe_id"),
		ChannelType: rowString(row, "canal_type"), ChannelID: intPtr(row, "canal_id"), TopicID: intPtr(row, "sujet_id"),
		AddressForm: rowString(row, "tutoiement"), Register: rowString(row, "registre"),
		Length: rowString(row, "longueur"), Emojis: rowString(row, "emojis"),
		Opening: textPtr(row, "ouverture"), Closing: textPtr(row, "cloture"),
		Language: textPtr(row, "langue"), Notes: textPtr(row, "notes"),
		Examples: core.ParseStyleExamples(rowString(row, "exemples")),
		Trust:    rowString(row, "confiance"), Status: rowString(row, "statut"),
		ValidTo: rowString(row, "valide_au"),
	}
}

// ResolveStyleTopicOnConn resolves a topic by numeric id or exact slug
// (`services_memoire.trouver_sujet`, the one the style service imports).
func (d *DB) ResolveStyleTopicOnConn(ctx context.Context, c *sql.Conn, ref string) (map[string]any, error) {
	ref = strings.TrimSpace(ref)
	query := "SELECT * FROM sujet WHERE slug=?"
	args := []any{ref}
	if isDigits(ref) {
		query = "SELECT * FROM sujet WHERE id=?"
		args = []any{mustParseDigits(ref)}
	}
	row, err := oneRow(ctx, c, query+d.namedTopic(), args...)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("%w: %s", ErrTopicNotFound, ref)
	}
	return row, nil
}

// StyleListOptions is the read of `style list`.
type StyleListOptions struct {
	All        bool
	PersonRef  string
	Status     string
	TopicRef   string
	Limit      *int
	Warn       func(string)
	Translator *core.Translator
}

// StyleListResult is the answer of `style list`, with its cutoff summary.
type StyleListResult struct {
	Count     int             `json:"count"`
	Total     int             `json:"total"`
	Truncated bool            `json:"truncated"`
	Lines     []StyleLineView `json:"lines"`
}

// StyleList is `style list` (style_lister). The second answer is the person-resolution note.
func (d *DB) StyleList(ctx context.Context, opts StyleListOptions) (StyleListResult, string, error) {
	if opts.Status != "" && opts.Status != core.StyleStatusProposed &&
		opts.Status != core.StyleStatusValidated && opts.Status != core.StyleStatusRefused {
		return StyleListResult{}, "", fmt.Errorf("%w: %s", ErrInvalidStyleStatus, opts.Status)
	}
	tr := ruleTranslator(opts.Translator)
	note := ""
	where := ""
	args := []any{}
	var rows []map[string]any
	err := d.readConn(ctx, func(c *sql.Conn) error {
		conds := []string{}
		params := []any{}
		if !opts.All {
			conds = append(conds, "valide_au IS NULL")
		}
		if opts.PersonRef != "" {
			person, resolutionNote, err := resolvePersonOnConn(ctx, c, opts.PersonRef)
			if err != nil {
				return err
			}
			note = resolutionNote
			conds = append(conds, "personne_id=?")
			params = append(params, mustInt(person, "id"))
		}
		if opts.Status != "" {
			conds = append(conds, "statut=?")
			params = append(params, opts.Status)
		}
		if opts.TopicRef != "" {
			topic, err := d.ResolveStyleTopicOnConn(ctx, c, opts.TopicRef)
			if err != nil {
				return err
			}
			conds = append(conds, "sujet_id=?")
			params = append(params, mustInt(topic, "id"))
		}
		// Styles scoped to a sealed person or conversation stay hidden (#695); the condition reads always
		// true when nobody is sealed. It qualifies with `st.`, so the cutoff count aliases the table too.
		conds = append(conds, unsealedStyleCondition("st"))
		if len(conds) > 0 {
			where = " WHERE " + strings.Join(conds, " AND ")
		}
		args = params
		query := styleJoinedQuery + where + " ORDER BY st.id DESC LIMIT ?"
		var err error
		rows, err = rowMap(ctx, c, query, append(append([]any{}, params...), listLimitValue(opts.Limit, 50))...)
		return err
	})
	if err != nil {
		return StyleListResult{}, "", err
	}
	result := StyleListResult{Lines: []StyleLineView{}}
	for _, row := range rows {
		result.Lines = append(result.Lines, styleViewOf(row, tr))
	}
	result.Count = len(result.Lines)
	info, err := d.ListCutoff(ctx, len(result.Lines), "style_titulaire st"+where, args, opts.Warn)
	if err != nil {
		return StyleListResult{}, "", err
	}
	result.Total = info.Total
	result.Truncated = info.Truncated
	return result, note, nil
}
