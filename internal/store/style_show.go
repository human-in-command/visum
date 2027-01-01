//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

type StyleChainLine struct {
	ID         int64  `json:"id"`
	Status     string `json:"status"`
	InProgress bool   `json:"in_progress"`
}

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

type StyleHistoryLine struct {
	Field  string  `json:"field"`
	Before *string `json:"before"`
	After  *string `json:"after"`
	By     string  `json:"by"`
	At     *string `json:"at"`
}

type StyleShowResult struct {
	StyleLineView
	ValidFrom     string             `json:"valid_from"`
	ValidTo       *string            `json:"valid_to"`
	ReplacesChain []StyleChainLine   `json:"replaces_chain"`
	Approval      *StyleApprovalLine `json:"approval,omitempty"`
	History       []StyleHistoryLine `json:"history"`
}

// Sealed scopes are excluded: a sealed style answers not found (#695).
func styleShowSQL() string {
	return styleJoinedQuery + " WHERE st.id=? AND " + unsealedStyleCondition("st")
}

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
		if err := styleShowChain(ctx, c, row, &result); err != nil {
			return err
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
				if d.reach != nil {
					result.Approval = &StyleApprovalLine{ID: result.Approval.ID, CheckStatus: result.Approval.CheckStatus,
						Source: result.Approval.Source}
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

func styleShowChain(ctx context.Context, c *sql.Conn, row map[string]any, result *StyleShowResult) error {
	// Bounded as the Python walk is.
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
	return nil
}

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

type StyleResolveContext struct {
	Person      *string `json:"person"`
	Channel     *string `json:"channel"`
	ChannelType *string `json:"channel_type"`
	Topic       *string `json:"topic"`
}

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

type StyleResolveOptions struct {
	PersonRef   string
	ChannelRef  string
	ChannelType string
	TopicRef    string
	Translator  *core.Translator
}

// The second answer is the person-resolution note.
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
		channel, err := findResolveChannelOnConn(ctx, c, opts, tr)
		if err != nil {
			return err
		}
		var topic map[string]any
		if opts.TopicRef != "" {
			topic, err = d.ResolveStyleTopicOnConn(ctx, c, opts.TopicRef)
			if err != nil {
				return err
			}
		}
		groups, err := styleGroupIDsOnConn(ctx, c, personID)
		if err != nil {
			return err
		}
		styleContext := styleContextOf(personID, groups, channel, topic, opts.ChannelType)
		lines, err := activeStyleLinesOnConn(ctx, c)
		if err != nil {
			return err
		}
		resolution := core.ResolveStyle(lines, styleContext, tr)
		result = StyleResolveResult{
			Style: resolution.Style, UsedLines: resolution.UsedLines, Explanation: resolution.Explanation,
			Validation: resolution.Validation, SourceFields: resolution.SourceFields,
			SourceFieldOrder: resolution.SourceFieldOrder, Reach: resolution.Reach,
			Context: styleResolveContextOf(person, channel, topic, styleContext.ChannelType),
			Warning: styleResolveWarning(resolution.Validation, tr),
		}
		return nil
	})
	if err != nil {
		return StyleResolveResult{}, "", err
	}
	return result, note, nil
}

func findResolveChannelOnConn(ctx context.Context, c *sql.Conn, opts StyleResolveOptions,
	tr *core.Translator) (map[string]any, error) {
	if opts.ChannelRef == "" {
		return nil, nil
	}
	channel, err := FindStyleChannelOnConn(ctx, c, opts.ChannelRef, tr)
	if err != nil {
		return nil, err
	}
	if opts.ChannelType != "" && rowString(channel, "type") != opts.ChannelType {
		return nil, fmt.Errorf("%w: %s", ErrStyleChannelTypeMismatch,
			tr.T("msg.services_style.channel_type_mismatch",
				core.StringParam("canal_type", opts.ChannelType),
				core.IntParam("id", mustInt(channel, "id")),
				core.StringParam("type", rowString(channel, "type"))))
	}
	return channel, nil
}

func styleGroupIDsOnConn(ctx context.Context, c *sql.Conn, personID int64) ([]int64, error) {
	groupRows, err := rowMap(ctx, c,
		"SELECT groupe_id FROM groupe_membre WHERE personne_id=? AND valide_au IS NULL", personID)
	if err != nil {
		return nil, err
	}
	groups := []int64{}
	for _, row := range groupRows {
		if gid, ok := mapInt(row, "groupe_id"); ok {
			groups = append(groups, gid)
		}
	}
	return groups, nil
}

func styleContextOf(personID int64, groups []int64, channel, topic map[string]any, channelType string) core.StyleContext {
	styleContext := core.StyleContext{PersonID: &personID, Groups: groups}
	if channel != nil {
		cid := mustInt(channel, "id")
		styleContext.ChannelID = &cid
		styleContext.ChannelType = rowString(channel, "type")
	}
	if channelType != "" {
		styleContext.ChannelType = channelType
	}
	if topic != nil {
		tid := mustInt(topic, "id")
		styleContext.TopicID = &tid
	}
	return styleContext
}

func activeStyleLinesOnConn(ctx context.Context, c *sql.Conn) ([]core.StyleLine, error) {
	rows, err := rowMap(ctx, c,
		"SELECT * FROM style_titulaire WHERE valide_au IS NULL AND statut<>'refuse' AND "+
			unsealedStyleCondition("style_titulaire")+" ORDER BY id")
	if err != nil {
		return nil, err
	}
	lines := make([]core.StyleLine, 0, len(rows))
	for _, row := range rows {
		lines = append(lines, styleLineOf(row))
	}
	return lines, nil
}

func styleResolveContextOf(person, channel, topic map[string]any, channelType string) StyleResolveContext {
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
	return resolveContext
}

func styleResolveWarning(validation string, tr *core.Translator) *string {
	if validation == core.StyleValidationValidated {
		return nil
	}
	var warning string
	if validation == core.StyleValidationProposed {
		warning = tr.T("msg.services_style.not_validated")
	} else {
		warning = tr.T("msg.services_style.no_style")
	}
	return &warning
}
