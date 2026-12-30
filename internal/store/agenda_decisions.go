//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type AgendaDecisionEventRef struct {
	ID         int64   `json:"id"`
	Subject    *string `json:"subject"`
	StartLocal *string `json:"start_local"`
	Cancelled  bool    `json:"cancelled"`
}

type AgendaDecisionFullLine struct {
	ID         int64                   `json:"id"`
	Decision   string                  `json:"decision"`
	Label      string                  `json:"label"`
	Source     string                  `json:"source"`
	Reason     *string                 `json:"reason"`
	SinceLocal *string                 `json:"since_local"`
	Scope      string                  `json:"scope"`
	Key        string                  `json:"key"`
	InProgress bool                    `json:"in_progress"`
	UntilLocal *string                 `json:"until_local"`
	Event      *AgendaDecisionEventRef `json:"event"`
	Approval   *int64                  `json:"approval"`
}

type AgendaDecisionsOptions struct {
	EventRef *string
	History  bool
	Limit    *int
	Location *time.Location
}

type AgendaDecisionsResult struct {
	Decisions []AgendaDecisionFullLine `json:"decisions"`
	Total     int                      `json:"total"`
	Truncated bool                     `json:"truncated"`
}

func (d *DB) AgendaDecisionsList(ctx context.Context, opts AgendaDecisionsOptions) (AgendaDecisionsResult, error) {
	result := AgendaDecisionsResult{Decisions: []AgendaDecisionFullLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		where, args, err := agendaDecisionsFilter(ctx, c, opts)
		if err != nil {
			return err
		}
		countRow, err := oneRow(ctx, c, "SELECT COUNT(*) AS n FROM reunion_decision "+where, args...)
		if err != nil {
			return err
		}
		total, _ := mapInt(countRow, "n")
		limit := listLimitValue(opts.Limit, 50)
		queryArgs := append(append([]any{}, args...), limit)
		rows, err := rowMap(ctx, c, "SELECT * FROM reunion_decision "+where+" ORDER BY id DESC LIMIT ?", queryArgs...)
		if err != nil {
			return err
		}
		seal, err := agendaSealOnConn(ctx, c)
		if err != nil {
			return err
		}
		for _, row := range rows {
			line, err := agendaDecisionFullLine(ctx, c, seal, row, opts.Location)
			if err != nil {
				return err
			}
			result.Decisions = append(result.Decisions, line)
		}
		result.Total = int(total)
		result.Truncated = len(result.Decisions) < result.Total
		return nil
	})
	if err != nil {
		return AgendaDecisionsResult{}, err
	}
	return result, nil
}

func agendaDecisionsFilter(ctx context.Context, c *sql.Conn, opts AgendaDecisionsOptions) (string, []any, error) {
	conditions := []string{}
	args := []any{}
	if opts.EventRef != nil && strings.TrimSpace(*opts.EventRef) != "" {
		ev, err := agendaEventByRefOnConn(ctx, c, *opts.EventRef)
		if err != nil {
			return "", nil, err
		}
		if ev == nil {
			return "", nil, fmt.Errorf("%w: %q", ErrEventNotFound, strings.TrimSpace(*opts.EventRef))
		}
		keys := core.AgendaDecisionKeys(*ev)
		conditions = append(conditions, "cle IN ("+placeHolders(len(keys))+")")
		for _, key := range keys {
			args = append(args, key)
		}
	}
	if !opts.History {
		conditions = append(conditions, "valide_au IS NULL")
	}
	where := ""
	if len(conditions) > 0 {
		where = "WHERE " + strings.Join(conditions, " AND ")
	}
	return where, args, nil
}

func agendaDecisionFullLine(ctx context.Context, c *sql.Conn, seal *agendaSeal, row map[string]any, loc *time.Location) (AgendaDecisionFullLine, error) {
	decision, err := shownDecision(ctx, c, seal, agendaDecisionOfRow(row))
	if err != nil {
		return AgendaDecisionFullLine{}, err
	}
	validTo := decision.ValidTo
	line := AgendaDecisionFullLine{
		ID: decision.ID, Decision: decision.Decision,
		Label: core.AgendaDecisionLabel(decision.Decision), Source: decision.Source,
		Reason: decision.Reason, SinceLocal: localPtr(decision.ValidFrom, loc),
		Scope: decisionScopeOf(decision), Key: decision.Key,
		InProgress: validTo == nil, UntilLocal: localPtr(stringOf(validTo), loc),
		Approval: decision.ApprovalID,
	}
	if decision.EventID != nil {
		line.Event, err = agendaDecisionEvent(ctx, c, *decision.EventID, loc)
		if err != nil {
			return AgendaDecisionFullLine{}, err
		}
	}
	return line, nil
}

func agendaDecisionEvent(ctx context.Context, c *sql.Conn, eventID int64, loc *time.Location) (*AgendaDecisionEventRef, error) {
	eventRow, err := oneRow(ctx, c, "SELECT sujet, debut, annule FROM evenement WHERE id=?", eventID)
	if err != nil || eventRow == nil {
		return nil, err
	}
	subject, err := shownEventSubject(ctx, c, eventID, textPtr(eventRow, "sujet"))
	if err != nil {
		return nil, err
	}
	return &AgendaDecisionEventRef{
		ID: eventID, Subject: subject,
		StartLocal: localPtr(rowString(eventRow, "debut"), loc),
		Cancelled:  mustInt(eventRow, "annule") != 0,
	}, nil
}

func stringOf(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func agendaDecisionsOnConn(ctx context.Context, c *sql.Conn) ([]core.AgendaDecision, error) {
	rows, err := rowMap(ctx, c, "SELECT * FROM reunion_decision WHERE valide_au IS NULL ORDER BY id")
	if err != nil {
		return nil, err
	}
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	out := make([]core.AgendaDecision, 0, len(rows))
	for _, row := range rows {
		decision, err := shownDecision(ctx, c, seal, agendaDecisionOfRow(row))
		if err != nil {
			return nil, err
		}
		out = append(out, decision)
	}
	return out, nil
}
