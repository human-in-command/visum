// The whole `to_know` block of `wakeup show` for one conversation (ported from `a_savoir` in `services_brief.py`):
// the people, the rules, the general rules applied, the state, what may have been forgotten, and the one rule
// signal to check, in the fixed order of the block, with the trace of what was shown. Read-only: nothing is
// written here, the trace is returned for the caller to record once the acknowledgement is. Nothing calls this
// yet.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"

	"github.com/human-in-command/visum/internal/core"
)

// toCheckMoment is the moment a trace gives to the learning signal shown in the place of a rule.
const toCheckMoment = "a_verifier"

// ToKnowBlockOptions are the choices of one block.
type ToKnowBlockOptions struct {
	ToKnowOptions
	EmbeddingModel string // the vector model of the near-duplicate rules, "" without one
	WithCheck      bool   // the line of upkeep is asked until a block of the answer carries one
}

// ToKnowBlock is one block, the trace of what it showed, and the warnings of the parts it could not read.
type ToKnowBlock struct {
	Block    core.OrderedObject
	Trace    []ruleTraceEntry
	Warnings []string
}

// ToKnowBlock assembles the block of one situation: a part that cannot be read is left out with a warning.
func (d *DB) ToKnowBlock(ctx context.Context, sit ToKnowSituation, opts ToKnowBlockOptions, tr *core.Translator) ToKnowBlock {
	base := d.ToKnowBase(ctx, sit, opts.ToKnowOptions, tr)
	out := ToKnowBlock{Trace: base.Trace, Warnings: base.Warnings}
	state := core.NewOrderedObject()
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var serr error
		if state, serr = toKnowStateOnConn(ctx, c, sit, opts.ToKnowOptions, base.SpaceUncertain, tr); serr != nil {
			out.Warnings = append(out.Warnings, briefPartMissingWarning(tr, "etat", serr))
			state = core.NewOrderedObject()
		}
		return nil
	})
	if err != nil {
		out.Warnings = append(out.Warnings, briefPartMissingWarning(tr, "etat", err))
	}
	var check core.Value
	if opts.WithCheck {
		line, key, cerr := d.toKnowCheck(ctx, base.Trace, opts, tr)
		if cerr != nil {
			out.Warnings = append(out.Warnings, briefPartMissingWarning(tr, "a_verifier", cerr))
		} else if line != "" {
			check = core.StringValue(line)
			out.Trace = append(out.Trace, ruleTraceEntry{moment: toCheckMoment, signalKey: key})
		}
	}
	parts := core.ToKnowParts{
		People: core.ListValue(base.People), Rules: toKnowRuleValues(base.Rules),
		State: core.ObjectValue(state), Forgotten: stringList(base.Forgotten), ToCheck: check,
	}
	if line, ok := core.GeneralRulesLine(tr, base.GeneralRuleIDs); ok {
		parts.GeneralRulesApplied = core.StringValue(line)
	}
	out.Block = core.AssembleToKnow(parts, base.Cuts)
	return out
}

// toKnowCheck is `_a_verifier`: the line of upkeep about a rule just shown, and its key; "" when none.
func (d *DB) toKnowCheck(ctx context.Context, trace []ruleTraceEntry, opts ToKnowBlockOptions, tr *core.Translator) (string, string, error) {
	// the upkeep of the rules is the owner's, and its counts weigh what a reach does not show
	if len(trace) == 0 || d.reach != nil {
		return "", "", nil
	}
	shown := make([]int64, 0, len(trace))
	for _, entry := range trace {
		shown = append(shown, entry.ruleID)
	}
	var signals []core.LearningSignal
	tracking := map[string]core.LearningSignalTracking{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		if signals, rerr = learningRuleSignalsOnConn(ctx, c, opts.NowISO, opts.EmbeddingModel, opts.Location, tr); rerr != nil {
			return rerr
		}
		rows, rerr := rowMap(ctx, c, "SELECT cle, etat, jusqu_a, raison, emis_le FROM signal_apprentissage")
		if rerr != nil {
			return rerr
		}
		for _, row := range rows {
			tracking[rowString(row, "cle")] = core.LearningSignalTracking{State: rowString(row, "etat"),
				Until: textPtr(row, "jusqu_a"), Reason: textPtr(row, "raison"), IssuedAt: textPtr(row, "emis_le")}
		}
		return nil
	})
	if err != nil {
		return "", "", err
	}
	signal, ok := core.LearningRuleSignalToShow(signals, shown, tracking, opts.NowISO)
	if !ok {
		return "", "", nil
	}
	return core.ToCheckLine(signal, tr), signal.Key, nil
}

// toKnowRuleValues are the rules as the block shows them: what to do, whether it is still to sort, when it ends.
func toKnowRuleValues(rules []BriefRuleLine) core.Value {
	items := make([]core.Value, 0, len(rules))
	for _, rule := range rules {
		obj := core.NewOrderedObject(core.Field{Key: "id", Value: core.IntValue(rule.ID)},
			core.Field{Key: "texte", Value: core.StringValue(rule.Text)})
		if rule.ToSort {
			obj.Set("a_trier", core.BoolValue(true))
		}
		if rule.EndsAt != nil {
			obj.Set("fin_le", core.StringValue(*rule.EndsAt))
		}
		items = append(items, core.ObjectValue(obj))
	}
	return core.ListValue(items)
}

func stringList(texts []string) core.Value {
	items := make([]core.Value, len(texts))
	for i, text := range texts {
		items[i] = core.StringValue(text)
	}
	return core.ListValue(items)
}
