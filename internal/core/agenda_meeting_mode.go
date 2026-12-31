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

func ReplyUnderCalendarRules(mode, aimed SendMode, tr *Translator) SendMode {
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
