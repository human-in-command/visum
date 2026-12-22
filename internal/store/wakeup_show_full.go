// The native `wakeup show` (ported from `reveil_voir` in `services_etat.py`): the first command after a
// wake-up. It reads the messages in full, then WRITES: the first call records that the wake-up was taken into
// account, and records which rules it showed. A second call writes nothing. The order is the reference's: the
// acknowledgement is written before the `to_know` blocks are read, the trace after them.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// WakeupShowInput is what one `wakeup show` needs.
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

// WakeupToKnowEntry is the `to_know` block of one conversation of the wake-up.
type WakeupToKnowEntry struct {
	ChannelID int64
	Title     *string
	Block     core.OrderedObject
}

// WakeupShowResult is the whole answer of `wakeup show`.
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

// WakeupShowFull answers `wakeup show`: the reads, the acknowledgement on the first call of the caller it waits for,
// the blocks, then the trace of the rules shown on the first call.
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
	if out.FirstCall {
		if err := d.acknowledgeWakeup(ctx, in); err != nil {
			return WakeupShowResult{}, err
		}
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

// acknowledgeWakeup records that the wake-up was taken into account.
func (d *DB) acknowledgeWakeup(ctx context.Context, in WakeupShowInput) error {
	by := in.By
	if by == "" {
		by = "assistant"
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		_, err := d.updateTracedOnConn(ctx, c, "reveil", in.ID, by, 0, Field{Name: "pris_en_compte_le", Value: in.Now})
		return err
	})
}

// wakeupToKnowBlocks reads the block of each conversation, and the trace of what they showed. The line of
// upkeep is asked of each block until one carries it.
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

// traceToKnow records which rules were shown (and which line of upkeep), in one transaction: a rule in
// `rule_shown`, a line of upkeep as a signal emitted now, so that it is not said again at once.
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
