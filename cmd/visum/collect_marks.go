// The marks the collection sets by itself (visum#843): once the passes are done, every newly collected mail that the
// triage leaves to a human is marked, under the gate of the line the code writes to the owner: the kill switch and the
// hourly cap of `[notification]`. A mail the gate holds stays pending for a later pass.

package main

import (
	"context"
	"strconv"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// codeMarkApproval is what the write journal says a mark of the code rests on: the owner's turn-on of the setting.
const codeMarkApproval = "marking (code)"

// marks plans and writes the marks of this run; it answers null when marking is off or the run is dry. A failure is a
// warning: it never fails the collection.
func (r *collectRun) marks(ctx context.Context) core.Value {
	c := r.call
	if c.dryRun {
		return core.NullValue()
	}
	value, err := r.writeMarks(ctx)
	if err != nil {
		c.warnings = append(c.warnings, c.native.rt.tr.T("msg.marking.failed", core.StringParam("erreur", err.Error())))
		return core.NullValue()
	}
	return value
}

func (r *collectRun) writeMarks(ctx context.Context) (core.Value, error) {
	c := r.call
	db, tr := c.native.db, c.native.rt.tr
	enabled, since, err := db.MarkingSetting(ctx)
	if err != nil || !enabled {
		return core.NullValue(), err
	}
	gate := core.MarkGate{Enabled: true, Since: since}
	if gate.Suspended, err = db.AutoSuspended(ctx); err != nil {
		return core.NullValue(), err
	}
	if gate.SentLastHour, err = db.MarkAttemptsSince(ctx, core.ToUTCISO(time.Now().Add(-time.Hour))); err != nil {
		return core.NullValue(), err
	}
	raw, present := c.native.conf.Value("notification", "plafond_heure")
	if gate.HourlyCap, err = core.NotificationHourlyCap(raw, present, tr); err != nil {
		return core.NullValue(), err
	}
	candidates, err := db.MarkCandidates(ctx, since)
	if err != nil {
		return core.NullValue(), err
	}
	plan := core.PlanMarks(gate, candidates)
	writer := markWriter{native: c.native, warn: func(w string) { c.warnings = append(c.warnings, w) }}
	mails := make([]int64, len(plan.Mark))
	for i, planned := range plan.Mark {
		mails[i] = planned.MessageID
	}
	stored, err := db.MarkMails(ctx, mails)
	if err != nil {
		return core.NullValue(), err
	}
	marked, failed, uncertain := 0, 0, 0
	skipped := map[string]bool{} // the accounts that cannot mark in this run: their mails stay pending
	for _, planned := range plan.Mark {
		mail := stored[planned.MessageID]
		account := mail.Connector
		if mail.AccountID != nil {
			account = strconv.FormatInt(*mail.AccountID, 10)
		}
		if skipped[account] {
			continue
		}
		result, err := writer.write(ctx, markRequest{mail: mail, kind: planned.Kind, origin: core.MarkByCode,
			approval: codeMarkApproval}, core.ToUTCISO(time.Now()))
		if err == nil && result.released {
			err = result.failure
		}
		if err != nil {
			skipped[account] = true
			c.warnings = append(c.warnings, tr.T("msg.marking.failed", core.StringParam("erreur", err.Error())))
			continue
		}
		switch result.state { //nolint:exhaustive // only the outcomes of a mark that was tried
		case core.MarkSet:
			marked++
		case core.MarkFailed:
			failed++
			c.warnings = append(c.warnings, tr.T("msg.marking.failed",
				core.StringParam("erreur", result.failure.Error())))
		case core.MarkUncertain:
			uncertain++
			c.warnings = append(c.warnings, tr.T("msg.marking.uncertain", core.IntParam("id", mail.ID)))
		}
	}
	return objectOf(
		fld("marked", core.IntValue(int64(marked))),
		fld("held", core.IntValue(int64(len(plan.Held)))),
		fld("failed", core.IntValue(int64(failed))),
		fld("uncertain", core.IntValue(int64(uncertain))),
	), nil
}
