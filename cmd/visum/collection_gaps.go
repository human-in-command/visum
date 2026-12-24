// #766: a gap is a window a connector could not read while its cursor moved past it.
package main

import (
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// A bound nobody knows is null.
func collectionGapsValue(gaps []core.RecordedGap, loc *time.Location, now string) core.Value {
	items := make([]core.Value, len(gaps))
	for i, gap := range gaps {
		account := core.NullValue()
		if gap.Account != "" {
			account = core.StringValue(gap.Account)
		}
		items[i] = objectOf(
			fld("id", core.IntValue(gap.ID)),
			fld("connector", core.StringValue(gap.Connector)),
			fld("account", account),
			fld("channel", core.StringValue(gap.Channel)),
			fld("from", localTextValue(textOrNil(gap.From), loc)),
			fld("to", localTextValue(textOrNil(gap.To), loc)),
			fld("reason", core.StringValue(gap.Reason)),
			fld("recorded_at", localTextValue(textOrNil(gap.RecordedAt), loc)),
			fld("reported", core.BoolValue(gap.ReportedAt != "")),
			fld("fill", core.StringValue(core.GapFillStateOf(core.GapCandidate{Gap: gap, Attempts: gap.FillAttempts}, now))),
			fld("attempts", core.IntValue(int64(gap.FillAttempts))),
			fld("given_up_at", localTextValue(textOrNil(gap.FillGivenUpAt), loc)),
		)
	}
	return core.ListValue(items)
}

// The block is added only when a gap waits.
func withCollectionGaps(data core.Value, gaps []core.RecordedGap, loc *time.Location, now string) core.Value {
	if len(gaps) == 0 || data.Kind != core.ValueObject {
		return data
	}
	data.Object.Set("collection_gaps", collectionGapsValue(gaps, loc, now))
	return data
}

func textOrNil(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}
