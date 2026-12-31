package core

import "slices"

func CalendarRules(rules []SendRule, channelID *int64) []SendRule {
	aimed := []SendRule{}
	for _, r := range rules {
		if (r.ChannelType != nil && *r.ChannelType == ChannelAgenda) ||
			(r.ChannelID != nil && channelID != nil && *r.ChannelID == *channelID) {
			aimed = append(aimed, r)
		}
	}
	return aimed
}

func CalendarSendMode(rules []SendRule, ctx SendContext, defaultMark string, tr *Translator) SendMode {
	with := ResolveSendMode(rules, ctx, defaultMark)
	if ctx.TopicID == nil {
		return with
	}
	bare := ctx
	bare.TopicID = nil
	winners, _ := resolveEachContact(rules, bare, effectiveDefaultMark(defaultMark))
	if slices.ContainsFunc(winners, func(w int) bool { return w >= 0 }) {
		out, _ := AnnouncedMode(ResolveSendMode(rules, bare, defaultMark), with)
		return out
	}
	return UnderCalendarRules(with, ResolveSendMode(CalendarRules(rules, ctx.ChannelID), ctx, defaultMark), tr)
}

func UnderCalendarRules(mode, aimed SendMode, tr *Translator) SendMode {
	if mode.Send != SendAuto || aimed.Send == SendAuto {
		return mode
	}
	mode.Send = SendProposal
	mode.Explanation = append(slices.Clone(mode.Explanation), tr.T("agenda.mode_sans_regle_agenda"))
	return mode
}

func MeetingContactMode(aimed, all SendMode, required string, tr *Translator) SendMode {
	return HeldByContext(CalendarModeFor(aimed, required, CalendarMeeting, nil, tr),
		CalendarModeFor(all, required, CalendarMeeting, nil, tr))
}
