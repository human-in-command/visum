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
	if j.operation == core.CalendarMeeting {
		return meetingByInvitees(ctx, native, j)
	}
	if j.operation == core.CalendarReply {
		return replyByOrganizer(ctx, native, res, j)
	}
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

func replyByOrganizer(ctx context.Context, native nativeRead, res store.PreflightModeResult,
	j agendaJudged) (store.PreflightModeResult, error) {
	tr := native.rt.tr
	aimed, err := native.db.CalendarRulesModeFor(ctx, j.channel, j.contacts[0], j.topicID, j.msg, j.mark, j.now,
		native.rt.loc, tr)
	if err != nil {
		return res, err
	}
	mode := core.ReplyUnderCalendarRules(res.Mode,
		core.CalendarModeFor(aimed.Mode, j.required, j.operation, j.event, tr), tr)
	if mode.Send != res.Mode.Send {
		res.MandateValue = core.NullValue()
	}
	res.Mode = mode
	return res, nil
}

func meetingByInvitees(ctx context.Context, native nativeRead, j agendaJudged) (store.PreflightModeResult, error) {
	tr := native.rt.tr
	contacts := j.contacts
	if len(contacts) == 0 {
		contacts = [][]int64{nil}
	}
	var res store.PreflightModeResult
	for i, pids := range contacts {
		all, err := native.db.PreflightModeFor(ctx, j.channel, pids, j.topicID, j.msg,
			core.PreflightActionAgenda, false, j.mark, j.now, native.rt.loc, tr)
		if err != nil {
			return res, err
		}
		aimed, err := native.db.CalendarRulesModeFor(ctx, j.channel, pids, j.topicID, j.msg, j.mark, j.now,
			native.rt.loc, tr)
		if err != nil {
			return res, err
		}
		mode := core.MeetingContactMode(aimed.Mode, all.Mode, j.required, tr)
		covered := aimed.CommitmentMandate && all.CommitmentMandate && mode.CommitmentMandateID != nil
		if i == 0 {
			res = aimed
			res.CommitmentMandate = covered
			if mode.Send != aimed.Mode.Send {
				res.MandateValue = core.NullValue()
			}
			res.Mode = mode
			continue
		}
		held := core.HeldByContext(res.Mode, mode)
		if held.Send != res.Mode.Send {
			res.MandateValue = core.NullValue()
		}
		res.CommitmentMandate = res.CommitmentMandate && covered && held.CommitmentMandateID != nil
		res.Mode = held
	}
	return res, nil
}
