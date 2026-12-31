package main

import (
	"context"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

type agendaJudged struct {
	channel   store.PreflightChannelFull
	contacts  [][]int64
	operation string
	required  string
	event     *core.AgendaEvent
	topicID   *int64
	msg       *store.PreflightMessageRow
	mark, now string
}

func heldByAttendees(ctx context.Context, native nativeRead, res store.PreflightModeResult,
	j agendaJudged) (store.PreflightModeResult, error) {
	tr := native.rt.tr
	for _, pids := range j.contacts {
		one, err := native.db.PreflightModeFor(ctx, j.channel, pids, j.topicID, j.msg,
			core.PreflightActionAgenda, false, j.mark, j.now, native.rt.loc, tr)
		if err != nil {
			return res, err
		}
		mode := core.CalendarModeFor(one.Mode, j.required, j.operation, j.event, tr)
		held := core.HeldByContext(res.Mode, mode)
		if held.Send != res.Mode.Send {
			res.MandateValue = core.NullValue()
		}
		res.CommitmentMandate = res.CommitmentMandate && held.CommitmentMandateID != nil
		res.Mode = held
	}
	return res, nil
}
