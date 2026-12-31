package core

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

func MeetingContactMode(aimed, all SendMode, required string, tr *Translator) SendMode {
	return HeldByContext(CalendarModeFor(aimed, required, CalendarMeeting, nil, tr),
		CalendarModeFor(all, required, CalendarMeeting, nil, tr))
}
