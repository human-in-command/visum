// Reading pre-flights (ported from `assistant/services_preflight.py`): the listing with its
// live computed states, and one card by reference with its confirmed text and rendered
// context. Strictly read-only: opening, confirming and cancelling stay with the write path.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var (
	// ErrInvalidPreflightState refuses a pre-flight state outside the known ones.
	ErrInvalidPreflightState = errors.New("unknown preflight state")
	// ErrPreflightNotFound refuses a reference that reads as no pre-flight
	// (`preflight_introuvable`).
	ErrPreflightNotFound = errors.New("preflight not found")
)

// preflightRecipient is one stored recipient of a pre-flight, as decoded from its JSON.
type preflightRecipient struct {
	PersonID *int64 `json:"personne_id"`
	Name     string `json:"nom"`
}

// decodePreflightRow maps one stored row to a pure record, decoding the recipients JSON.
// The rendered context answers raw when the row carries one.
func decodePreflightRow(row map[string]any) (core.PreflightRecord, json.RawMessage, error) {
	for _, column := range []string{"destinataires", "contexte", "mode", "messages_vus"} {
		if text, ok := mapText(row, column); ok && text != "" && !json.Valid([]byte(text)) {
			return core.PreflightRecord{}, nil, fmt.Errorf("read the preflight %s: invalid stored JSON", column)
		}
	}
	names := []string{}
	if text, ok := mapText(row, "destinataires"); ok && text != "" {
		recipients := []preflightRecipient{}
		if err := json.Unmarshal([]byte(text), &recipients); err != nil {
			return core.PreflightRecord{}, nil, fmt.Errorf("read the preflight recipients: %w", err)
		}
		for _, recipient := range recipients {
			names = append(names, recipient.Name)
		}
	}
	var rendered json.RawMessage
	if text, ok := mapText(row, "contexte"); ok && text != "" {
		rendered = json.RawMessage(text)
	}
	rec := core.PreflightRecord{
		ID: mustInt(row, "id"), State: rowString(row, "etat"), Action: rowString(row, "action"),
		ChannelID: mustInt(row, "canal_id"), RecipientNames: names, TopicText: rowString(row, "sujet_texte"),
		Commitment: rowString(row, "engagement"), MessageID: intPtr(row, "message_id"),
		CreatedAt: rowString(row, "cree_le"), ExpiresAt: rowString(row, "expire_le"),
		ConfirmedAt: rowString(row, "confirme_le"), ConsumedAt: rowString(row, "consomme_le"),
		SendID: intPtr(row, "envoi_id"), By: rowString(row, "par"), EventID: intPtr(row, "evenement_id"),
	}
	return rec, rendered, nil
}

// PreflightListOptions is the read of `preflight list`.
type PreflightListOptions struct {
	State    string // a live state, "" for all; filters the listed page, as in Python
	Limit    *int   // nil reads 20; 0 lists all
	Now      string
	Location *time.Location
	Warn     func(string)
}

// preflightListSQL reads the pre-flight rows, sealed targets excluded (#695): quoted context, seen messages
// and confirmed text stay hidden, listing and cutoff count alike.
func preflightListSQL() string {
	return "SELECT * FROM preflight WHERE " + unsealedPreflightCondition("preflight") + " ORDER BY id DESC LIMIT ?"
}

// PreflightListResult is the answer of `preflight list`, with its cutoff summary.
type PreflightListResult struct {
	Preflights []core.PreflightSummary `json:"preflights"`
	Total      int                     `json:"total"`
	Truncated  bool                    `json:"truncated"`
}

// PreflightList is `preflight list` (cmd_lister): the most recent first, states computed
// live at the reading instant; a state filter keeps only the matching lines of that page.
func (d *DB) PreflightList(ctx context.Context, opts PreflightListOptions) (PreflightListResult, error) {
	if opts.State != "" && !containsString(core.PreflightStates, opts.State) {
		return PreflightListResult{}, fmt.Errorf("%w: %q", ErrInvalidPreflightState, opts.State)
	}
	now := d.governanceNow(opts.Now)
	limit := listLimitValue(opts.Limit, 20)
	records := []core.PreflightRecord{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c, preflightListSQL(), limit)
		if err != nil {
			return err
		}
		for _, row := range rows {
			rec, _, err := decodePreflightRow(row)
			if err != nil {
				return err
			}
			records = append(records, rec)
		}
		return nil
	})
	if err != nil {
		return PreflightListResult{}, err
	}
	info, err := d.ListCutoff(ctx, len(records), "preflight WHERE "+unsealedPreflightCondition("preflight"), nil, opts.Warn)
	if err != nil {
		return PreflightListResult{}, err
	}
	result := PreflightListResult{Preflights: []core.PreflightSummary{}, Total: info.Total, Truncated: info.Truncated}
	for _, rec := range records {
		summary := core.SummarizePreflight(rec, now, opts.Location)
		if opts.State != "" && summary.State != opts.State {
			continue
		}
		result.Preflights = append(result.Preflights, summary)
	}
	return result, nil
}

// preflightShowSQL reads one pre-flight row, sealed targets excluded (#695): they answer not found.
func preflightShowSQL() string {
	return "SELECT * FROM preflight WHERE id=? AND " + unsealedPreflightCondition("preflight")
}

// PreflightShowResult is `preflight show`: the summary plus the bound text and context.
type PreflightShowResult struct {
	core.PreflightSummary
	TextSHA256      *string         `json:"text_sha256"`
	ConfirmedText   *string         `json:"confirmed_text"`
	RenderedContext json.RawMessage `json:"rendered_context"`
	ContextWithheld bool            // the context is older than a seal and is not read any more
}

// PreflightShowOptions is the read of `preflight show`.
type PreflightShowOptions struct {
	Now      string
	Location *time.Location
}

// PreflightShow is `preflight show` (cmd_voir). An unreadable or absent reference is refused.
func (d *DB) PreflightShow(ctx context.Context, reference string, opts PreflightShowOptions) (PreflightShowResult, error) {
	id, err := core.ParsePreflightReference(reference)
	if err != nil {
		return PreflightShowResult{}, fmt.Errorf("%w: %s", ErrPreflightNotFound, reference)
	}
	now := d.governanceNow(opts.Now)
	var result PreflightShowResult
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, preflightShowSQL(), id)
		if err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: %s", ErrPreflightNotFound, reference)
		}
		rec, rendered, err := decodePreflightRow(row)
		if err != nil {
			return err
		}
		since, err := sealSinceOnConn(ctx, c, rowString(row, "cree_le"))
		if err != nil {
			return err
		}
		if since != "" && d.reach != nil {
			return fmt.Errorf("%w: %s", ErrPreflightNotFound, reference)
		}
		sees, err := d.mandateSightOnConn(ctx, c)
		if err != nil {
			return err
		}
		rendered = core.SeenPreflightContext(rendered, rowString(row, "mode"), sees)
		if d.reach != nil {
			seenRules := map[int64]bool{}
			rules, err := rowMap(ctx, c, "SELECT id FROM rule")
			if err != nil {
				return err
			}
			for _, rule := range rules {
				seenRules[mustInt(rule, "id")] = true
			}
			rendered = core.SeenContextRules(rendered, func(id int64) bool { return seenRules[id] })
		}
		result = PreflightShowResult{
			PreflightSummary: core.SummarizePreflight(rec, now, opts.Location),
			TextSHA256:       textPtr(row, "texte_sha256"),
			ConfirmedText:    textPtr(row, "texte_confirme"),
			RenderedContext:  rendered,
		}
		if since != "" {
			result.RenderedContext, result.ContextWithheld = nil, true
		}
		return nil
	})
	if err != nil {
		return PreflightShowResult{}, err
	}
	return result, nil
}
