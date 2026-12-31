package core

import (
	"strings"
	"time"
)

type CalendarSummaryEvent struct {
	Subject *string
	Start   string
	End     string
	AllDay  bool
}

type calendarSummary struct {
	lines []string
	loc   *time.Location
	tr    *Translator
}

func (s *calendarSummary) add(key string, params ...Param) {
	s.lines = append(s.lines, s.tr.T("agenda.summary."+key, params...))
}

func (s *calendarSummary) text(key string, value *string) {
	if value != nil && *value != "" {
		s.add(key, StringParam("value", *value))
	}
}

func (s *calendarSummary) when(key, start, end string) {
	from, errFrom := ParseUTC(start)
	to, errTo := ParseUTC(end)
	switch {
	case start == "" && end == "":
	case errFrom != nil && errTo != nil:
		s.add(key, StringParam("value", strings.TrimSpace(start+" "+end)))
	case errTo != nil:
		s.add(key+"_start", StringParam("value", s.instant(from)))
	case errFrom != nil:
		s.add(key+"_end", StringParam("value", s.instant(to)))
	default:
		last := to.In(s.loc).Format("15:04")
		if from.In(s.loc).Format(time.DateOnly) != to.In(s.loc).Format(time.DateOnly) ||
			from.In(s.loc).Format("-07:00") != to.In(s.loc).Format("-07:00") {
			last = s.instant(to)
		}
		s.add(key, StringParam("value", s.tr.T("agenda.summary.range",
			StringParam("start", s.instant(from)), StringParam("end", last))))
	}
}

func (s *calendarSummary) instant(at time.Time) string {
	local := at.In(s.loc)
	zone := "UTC" + local.Format("-07:00")
	if name := s.loc.String(); name != "" && name != "Local" && name != "UTC" {
		zone = name + ", " + zone
	}
	return local.Format("2006-01-02 15:04") + " (" + zone + ")"
}

func (s *calendarSummary) yesNo(key string, value *bool) {
	if value == nil {
		return
	}
	suffix := "_no"
	if *value {
		suffix = "_yes"
	}
	s.add(key + suffix)
}

func (s *calendarSummary) event(event *CalendarSummaryEvent, ref string) {
	if event == nil {
		s.add("event_ref", StringParam("value", ref))
		return
	}
	title := s.tr.T("agenda.summary.no_title")
	if event.Subject != nil && *event.Subject != "" {
		title = *event.Subject
	}
	s.add("current_title", StringParam("value", title))
	switch {
	case event.AllDay && len(event.Start) >= len(time.DateOnly):
		s.add("current_day", StringParam("value", event.Start[:len(time.DateOnly)]))
	default:
		s.when("current_when", event.Start, event.End)
	}
}

func (s *calendarSummary) invitees(invitees []CalendarInvitee, names map[string]string) {
	for _, invitee := range SortInvitees(invitees) {
		who := invitee.Address
		if name := names[invitee.Address]; name != "" && name != who {
			who = name + " <" + who + ">"
		}
		key := "invitee"
		if invitee.Role == InviteeOptional {
			key = "invitee_optional"
		}
		s.add(key, StringParam("value", who))
	}
}

func (s *calendarSummary) fields(fields CalendarFields, names map[string]string) {
	s.text("title", fields.Subject)
	var start, end string
	if fields.Start != nil {
		start = *fields.Start
	}
	if fields.End != nil {
		end = *fields.End
	}
	if fields.AllDay != nil && *fields.AllDay && len(start) >= len(time.DateOnly) && len(end) >= len(time.DateOnly) {
		s.add("all_day", StringParam("start", start[:len(time.DateOnly)]), StringParam("end", end[:len(time.DateOnly)]))
	} else {
		s.when("when", start, end)
	}
	s.invitees(fields.Invitees, names)
	s.text("location", fields.Location)
	s.text("body", fields.Body)
	s.text("calendar", fields.Calendar)
	if fields.ShownAs != nil {
		s.add("shown_as", StringParam("value", s.tr.Value(*fields.ShownAs)))
	}
	s.yesNo("private", fields.Private)
	s.yesNo("online", fields.Teams)
}

func CalendarSummary(write CalendarWrite, event *CalendarSummaryEvent, names map[string]string,
	loc *time.Location, tr *Translator) []string {
	s := &calendarSummary{loc: loc, tr: tr}
	switch write.Operation {
	case CalendarReply:
		s.add("reply_" + write.Answer)
		s.event(event, write.EventRef)
		s.text("comment", &write.Comment)
		s.yesNo("send_answer", &write.SendAnswer)
	case CalendarCreate:
		s.add("create")
		s.fields(write.Fields, names)
	case CalendarMeeting:
		s.add("meeting")
		s.fields(write.Fields, names)
	case CalendarModify:
		s.add("modify")
		s.event(event, write.EventRef)
		s.fields(write.Fields, names)
	case CalendarDelete:
		s.add("delete")
		s.event(event, write.EventRef)
	default:
		s.add("unknown", StringParam("value", write.Operation))
	}
	return s.lines
}
