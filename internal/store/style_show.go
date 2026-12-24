// Reading one style line and resolving a style (ported from `style_voir` and `style_resoudre` of
// `assistant/services_style.py`, with `trouver_canal` and `contexte_depuis_base`). Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// StyleChainLine is one step of a line's replacement chain (`remplace_chaine`).
type StyleChainLine struct {
	ID         int64  `json:"id"`
	Status     string `json:"status"`
	InProgress bool   `json:"in_progress"`
}

// StyleApprovalLine is the owner's word behind a style line, as stored.
type StyleApprovalLine struct {
	ID             int64   `json:"id"`
	ChannelThread  *int64  `json:"channel_thread"`
	ChannelMessage *int64  `json:"channel_msg"`
	Author         *string `json:"author"`
	StatedAt       *string `json:"stated_at"`
	CheckStatus    *string `json:"check_status"`
	Source         *string `json:"source"`
	Citation       *string `json:"citation"`
}

// StyleHistoryLine is one `historique` line of a style row, as stored.
type StyleHistoryLine struct {
	Field  string  `json:"field"`
	Before *string `json:"before"`
	After  *string `json:"after"`
	By     string  `json:"by"`
	At     *string `json:"at"`
}

// StyleShowResult is the answer of `style show`.
type StyleShowResult struct {
	StyleLineView
	ValidFrom     string             `json:"valid_from"`
	ValidTo       *string            `json:"valid_to"`
	ReplacesChain []StyleChainLine   `json:"replaces_chain"`
	Approval      *StyleApprovalLine `json:"approval,omitempty"`
	History       []StyleHistoryLine `json:"history"`
}

// styleShowSQL reads one joined style row, sealed scopes excluded (#695): a sealed style answers not found.
func styleShowSQL() string {
	return styleJoinedQuery + " WHERE st.id=? AND " + unsealedStyleCondition("st")
}

// StyleShow is `style show` (style_voir).
func (d *DB) StyleShow(ctx context.Context, id int64, tr *core.Translator) (StyleShowResult, error) {
	var result StyleShowResult
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, styleShowSQL(), id)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: #%d", ErrStyleNotFound, id)
		}
		result = StyleShowResult{
			StyleLineView: styleViewOf(row, tr),
			ValidFrom:     rowString(row, "valide_du"), ValidTo: textPtr(row, "valide_au"),
			ReplacesChain: []StyleChainLine{}, History: []StyleHistoryLine{},
		}
		// The replacement chain, newest replacement first, bounded as the Python walk is.
		current := row
		for steps := 0; steps < 20; steps++ {
			replacesID, ok := mapInt(current, "remplace_id")
			if !ok || replacesID == 0 {
				break
			}
			next, err := oneRow(ctx, c,
				"SELECT * FROM style_titulaire WHERE id=? AND "+unsealedStyleCondition("style_titulaire"), replacesID)
			if err != nil {
				return err
			}
			if next == nil {
				break
			}
			result.ReplacesChain = append(result.ReplacesChain, StyleChainLine{
				ID: mustInt(next, "id"), Status: rowString(next, "statut"),
				InProgress: !hasTextValue(next, "valide_au"),
			})
			current = next
		}
		if approvalID, ok := mapInt(row, "parole_id"); ok && approvalID != 0 {
			approval, err := oneRow(ctx, c,
				"SELECT id, canal_fil, canal_msg, auteur, dite_le, statut_verif, source, citation FROM parole WHERE id=?", approvalID)
			if err != nil {
				return err
			}
			if approval != nil {
				result.Approval = &StyleApprovalLine{
					ID: mustInt(approval, "id"), ChannelThread: intPtr(approval, "canal_fil"),
					ChannelMessage: intPtr(approval, "canal_msg"), Author: textPtr(approval, "auteur"),
					StatedAt: textPtr(approval, "dite_le"), CheckStatus: textPtr(approval, "statut_verif"),
					Source: textPtr(approval, "source"), Citation: textPtr(approval, "citation"),
				}
			}
		}
		historyRows, err := rowMap(ctx, c,
			"SELECT champ, avant, apres, par, le FROM historique WHERE table_nom='style_titulaire' AND ligne_id=? ORDER BY id", id)
		if err != nil {
			return err
		}
		for _, entry := range historyRows {
			result.History = append(result.History, StyleHistoryLine{
				Field: rowString(entry, "champ"), Before: textPtr(entry, "avant"),
				After: textPtr(entry, "apres"), By: rowString(entry, "par"), At: textPtr(entry, "le"),
			})
		}
		return nil
	})
	if err != nil {
		return StyleShowResult{}, err
	}
	return result, nil
}

// FindStyleChannelOnConn is `trouver_canal` of the style service: by numeric id, else by exact
// title, an ambiguous title refused.
func FindStyleChannelOnConn(ctx context.Context, c *sql.Conn, ref string, tr *core.Translator) (map[string]any, error) {
	ref = strings.TrimSpace(ref)
	translator := ruleTranslator(tr)
	if isDigits(ref) {
		row, err := oneRow(ctx, c,
			"SELECT * FROM canal WHERE id=? AND "+unsealedChannelCondition("canal"), mustParseDigits(ref))
		if err != nil {
			return nil, err
		}
		if row == nil {
			return nil, fmt.Errorf("%w: %s", ErrStyleChannelNotFound,
				translator.T("msg.services_style.channel_not_found", core.IntParam("id", mustParseDigits(ref))))
		}
		return row, nil
	}
	rows, err := rowMap(ctx, c, "SELECT * FROM canal WHERE titre=? AND "+unsealedChannelCondition("canal"), ref)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrStyleChannelNotFound,
			translator.T("msg.services_style.channel_no_exact_title", core.StringParam("ref", ref)))
	}
	if len(rows) > 1 {
		ids := make([]string, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, fmt.Sprintf("%d", mustInt(row, "id")))
		}
		return nil, fmt.Errorf("%w: %s", ErrStyleChannelAmbiguous,
			translator.T("msg.services_style.channel_ambiguous_title",
				core.StringParam("ref", ref), core.IntParam("n", int64(len(rows))),
				core.StringParam("ids", strings.Join(ids, ", "))))
	}
	return rows[0], nil
}

// StyleResolveContext is the context a resolution ran for, as shown.
type StyleResolveContext struct {
	Person      *string `json:"person"`
	Channel     *string `json:"channel"`
	ChannelType *string `json:"channel_type"`
	Topic       *string `json:"topic"`
}

// StyleResolveResult is the answer of `style resolve`.
type StyleResolveResult struct {
	Style            core.StyleValues       `json:"style"`
	UsedLines        []int64                `json:"used_lines"`
	Explanation      []string               `json:"explanation"`
	Validation       string                 `json:"validation"`
	SourceFields     core.StyleFieldSources `json:"source_fields"`
	SourceFieldOrder []string               `json:"-"`
	Reach            string                 `json:"reach"`
	Context          StyleResolveContext    `json:"context"`
	Warning          *string                `json:"warning,omitempty"`
}

// StyleResolveOptions is the read of `style resolve`: references as given, resolved here.
type StyleResolveOptions struct {
	PersonRef   string
	ChannelRef  string
	ChannelType string
	TopicRef    string
	Translator  *core.Translator
}

// StyleResolve is `style resolve` (style_resoudre). The second answer is the person-resolution note.
func (d *DB) StyleResolve(ctx context.Context, opts StyleResolveOptions) (StyleResolveResult, string, error) {
	tr := ruleTranslator(opts.Translator)
	var result StyleResolveResult
	note := ""
	err := d.readConn(ctx, func(c *sql.Conn) error {
		person, resolutionNote, err := resolvePersonOnConn(ctx, c, opts.PersonRef)
		if err != nil {
			return err
		}
		note = resolutionNote
		personID := mustInt(person, "id")
		var channel map[string]any
		if opts.ChannelRef != "" {
			channel, err = FindStyleChannelOnConn(ctx, c, opts.ChannelRef, tr)
			if err != nil {
				return err
			}
			if opts.ChannelType != "" && rowString(channel, "type") != opts.ChannelType {
				return fmt.Errorf("%w: %s", ErrStyleChannelTypeMismatch,
					tr.T("msg.services_style.channel_type_mismatch",
						core.StringParam("canal_type", opts.ChannelType),
						core.IntParam("id", mustInt(channel, "id")),
						core.StringParam("type", rowString(channel, "type"))))
			}
		}
		var topic map[string]any
		if opts.TopicRef != "" {
			topic, err = d.ResolveStyleTopicOnConn(ctx, c, opts.TopicRef)
			if err != nil {
				return err
			}
		}
		// The context from the base (`contexte_depuis_base`).
		groupRows, err := rowMap(ctx, c,
			"SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL", personID)
		if err != nil {
			return err
		}
		groups := []int64{}
		for _, row := range groupRows {
			if gid, ok := mapInt(row, "groupe_id"); ok {
				groups = append(groups, gid)
			}
		}
		context := core.StyleContext{PersonID: &personID, Groups: groups}
		if channel != nil {
			cid := mustInt(channel, "id")
			context.ChannelID = &cid
			context.ChannelType = rowString(channel, "type")
		}
		if opts.ChannelType != "" {
			context.ChannelType = opts.ChannelType
		}
		if topic != nil {
			tid := mustInt(topic, "id")
			context.TopicID = &tid
		}
		rows, err := rowMap(ctx, c,
			"SELECT * FROM style_titulaire WHERE valide_au IS NULL AND statut<>'refuse' AND "+
				unsealedStyleCondition("style_titulaire")+" ORDER BY id")
		if err != nil {
			return err
		}
		lines := make([]core.StyleLine, 0, len(rows))
		for _, row := range rows {
			lines = append(lines, styleLineOf(row))
		}
		resolution := core.ResolveStyle(lines, context, tr)
		result = StyleResolveResult{
			Style: resolution.Style, UsedLines: resolution.UsedLines, Explanation: resolution.Explanation,
			Validation: resolution.Validation, SourceFields: resolution.SourceFields,
			SourceFieldOrder: resolution.SourceFieldOrder, Reach: resolution.Reach,
		}
		channelType := opts.ChannelType
		if channelType == "" && channel != nil {
			channelType = rowString(channel, "type")
		}
		resolveContext := StyleResolveContext{
			Person: textPtr(person, "slug"),
		}
		if channel != nil {
			resolveContext.Channel = textPtr(channel, "titre")
		}
		if channelType != "" {
			resolveContext.ChannelType = &channelType
		}
		if topic != nil {
			resolveContext.Topic = textPtr(topic, "slug")
		}
		result.Context = resolveContext
		if resolution.Validation != core.StyleValidationValidated {
			var warning string
			if resolution.Validation == core.StyleValidationProposed {
				warning = tr.T("msg.services_style.not_validated")
			} else {
				warning = tr.T("msg.services_style.no_style")
			}
			result.Warning = &warning
		}
		return nil
	})
	if err != nil {
		return StyleResolveResult{}, "", err
	}
	return result, note, nil
}
