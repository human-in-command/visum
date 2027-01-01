// It WRITES, on the first call only: the acknowledgement before the `to_know` reads, the trace of the
// rules shown after them (the reference's order). A second call writes nothing.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type WakeupShowInput struct {
	ID             int64
	FullRules      bool // the general rules in full, not as one line of ids
	By             string
	Now            string
	Location       *time.Location
	Translator     *core.Translator
	DefaultMark    string
	EmbeddingModel string
}

type WakeupToKnowEntry struct {
	ChannelID int64
	Title     *string
	Block     core.OrderedObject
}

type WakeupShowResult struct {
	Wakeup      WakeupRow // with AcknowledgedAt reflecting the acknowledgement
	FirstCall   bool
	Messages    []WakeupShownMessage
	Context     WakeupContext
	ToKnow      []WakeupToKnowEntry
	Required    core.OrderedObject
	HasRequired bool
	Warnings    []string
}

// Acknowledges on the first call of the caller the wake-up waits for.
func (d *DB) WakeupShowFull(ctx context.Context, in WakeupShowInput) (WakeupShowResult, error) {
	data, found, err := d.WakeupShow(ctx, in.ID)
	if err != nil {
		return WakeupShowResult{}, err
	}
	if !found {
		return WakeupShowResult{}, ErrWakeupNotFound
	}
	tr := in.Translator
	summaries, err := d.wakeupSummaries(ctx, in.ID, ContextOptions{
		Location: in.Location, Now: in.Now, DefaultMark: in.DefaultMark, Translator: tr})
	if err != nil {
		return WakeupShowResult{}, fmt.Errorf("summarize the messages of wake-up %d: %w", in.ID, err)
	}
	wakeCtx, err := d.WakeupContext(ctx, in.ID, data.Messages, tr)
	if err != nil {
		return WakeupShowResult{}, err
	}
	out := WakeupShowResult{Wakeup: data.Wakeup, Context: wakeCtx,
		FirstCall: data.Wakeup.AcknowledgedAt == nil && data.Wakeup.ForCaller,
		Messages:  shapeWakeupMessages(data, summaries, wakeCtx.MergeHints, tr)}
	for i := range out.Messages {
		if out.Messages[i].Notes, err = d.MessageNotes(ctx, out.Messages[i].Row.ID, in.Location, tr); err != nil {
			return WakeupShowResult{}, err
		}
	}
	rendered := make([]int64, len(data.Messages))
	for i, m := range data.Messages {
		rendered[i] = m.ID
	}
	acknowledged, err := d.recordWakeupShown(ctx, in, rendered, out.FirstCall)
	if err != nil {
		return WakeupShowResult{}, err
	}
	if acknowledged {
		out.Wakeup.AcknowledgedAt = &in.Now
	}
	trace, err := d.wakeupToKnowBlocks(ctx, in, &out)
	if err != nil {
		return WakeupShowResult{}, err
	}
	if out.FirstCall && len(trace) > 0 {
		if err := d.traceToKnow(ctx, trace, in); err != nil {
			out.Warnings = append(out.Warnings, briefPartMissingWarning(tr, "regles", err))
		}
	}
	required := make([]RequiredMessage, 0, len(data.Messages))
	for _, m := range data.Messages {
		required = append(required, m.Required())
	}
	out.Required, out.HasRequired, err = d.RequiredActions(ctx, required, wakeCtx.Groups, tr)
	return out, err
}

func (d *DB) wakeupToKnowBlocks(ctx context.Context, in WakeupShowInput, out *WakeupShowResult) ([]ruleTraceEntry, error) {
	sits, err := d.WakeupToKnowSituations(ctx, in.ID)
	if err != nil {
		return nil, fmt.Errorf("read the situations of wake-up %d: %w", in.ID, err)
	}
	var trace []ruleTraceEntry
	withCheck := true
	for _, sit := range sits {
		res := d.ToKnowBlock(ctx, sit, ToKnowBlockOptions{
			ToKnowOptions:  ToKnowOptions{NowISO: in.Now, Location: in.Location, Compact: !in.FullRules},
			EmbeddingModel: in.EmbeddingModel, WithCheck: withCheck}, in.Translator)
		out.Warnings = append(out.Warnings, res.Warnings...)
		trace = append(trace, res.Trace...)
		if _, has := res.Block.Get("a_verifier"); has {
			withCheck = false
		}
		if res.Block.Len() > 0 {
			out.ToKnow = append(out.ToKnow, WakeupToKnowEntry{
				ChannelID: mustInt(sit.Channel, "id"), Title: textPtr(sit.Channel, "titre"), Block: res.Block})
		}
	}
	return trace, nil
}

// A shown line of upkeep is recorded as a signal emitted now, so it is not said again at once.
func (d *DB) traceToKnow(ctx context.Context, trace []ruleTraceEntry, in WakeupShowInput) error {
	by := in.By
	if by == "" {
		by = "assistant"
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, item := range trace {
			if item.moment == toCheckMoment {
				now := in.Now
				if _, err := d.upsertLearningTrackingOnConn(ctx, c, LearningTrackingUpsert{
					Key: item.signalKey, Family: "rule", State: "emis", IssuedAt: &now, Now: in.Now, By: by}); err != nil {
					return err
				}
				continue
			}
			if _, err := c.ExecContext(ctx,
				"INSERT INTO rule_shown (rule_id, moment, proposition_id, cree_le) VALUES (?,?,NULL,?)",
				item.ruleID, item.moment, in.Now); err != nil {
				return fmt.Errorf("trace rule_shown #%d: %w", item.ruleID, err)
			}
		}
		return nil
	})
}
