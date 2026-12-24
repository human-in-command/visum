package core

import (
	"strings"
	"time"
)

var CalendarShownAs = []string{"free", "tentative", "busy", "oof", "workingElsewhere"}

// Nil is an option not given.
type CalendarFieldArgs struct {
	Subject  *string
	Start    *string
	End      *string
	Body     *string
	Location *string
	ShownAs  *string
	Calendar *string
	Day      *string
	Private  bool
	NoTeams  bool
}

func calendarUsage(reason string) error { return &AppError{Reason: reason} }

// Nil when blank.
func trimmedCalendar(value *string) *string {
	if value == nil {
		return nil
	}
	text := strings.TrimFunc(*value, searchSpace)
	if text == "" {
		return nil
	}
	return &text
}

func parseCalendarBounds(fields *CalendarFields, loc *time.Location) error {
	for _, bound := range []**string{&fields.Start, &fields.End} {
		if *bound == nil {
			continue
		}
		parsed, err := ParseAgendaTime(**bound, loc)
		if err != nil {
			return calendarUsage(err.Error())
		}
		*bound = &parsed
	}
	return nil
}

func checkShownAs(shown *string, tr *Translator) error {
	if shown != nil && *shown != "" && !containsString(CalendarShownAs, *shown) {
		return calendarUsage(tr.T("msg.services_agenda.shown_as_choices",
			StringParam("choices", strings.Join(CalendarShownAs, "|"))))
	}
	return nil
}

func BlockFields(operation string, a CalendarFieldArgs, eventIsBlock bool, loc *time.Location,
	tr *Translator) (CalendarFields, error) {
	fields := CalendarFields{Subject: a.Subject, Start: a.Start, End: a.End, Body: a.Body, Location: a.Location,
		ShownAs: a.ShownAs, Calendar: trimmedCalendar(a.Calendar)}
	if a.Day != nil && *a.Day != "" && (nonEmpty(a.Start) || nonEmpty(a.End)) {
		return CalendarFields{}, calendarUsage(tr.T("msg.services_agenda.day_replaces_times"))
	}
	if err := parseCalendarBounds(&fields, loc); err != nil {
		return CalendarFields{}, err
	}
	if a.Day != nil && *a.Day != "" {
		start, end, err := DayWindow(*a.Day, loc, 0)
		if err != nil {
			return CalendarFields{}, calendarUsage(err.Error())
		}
		allDay := true
		fields.Start, fields.End, fields.AllDay = &start, &end, &allDay
	}
	if a.Private {
		private := true
		fields.Private = &private
	}
	if err := blockSubject(&fields, operation, eventIsBlock, tr); err != nil {
		return CalendarFields{}, err
	}
	if err := checkBlockOperation(operation, &fields, tr); err != nil {
		return CalendarFields{}, err
	}
	if err := checkShownAs(fields.ShownAs, tr); err != nil {
		return CalendarFields{}, err
	}
	return fields, nil
}

func nonEmpty(value *string) bool { return value != nil && *value != "" }

func (f CalendarFields) isEmpty() bool {
	return f.Calendar == nil && f.Body == nil && f.Start == nil && f.End == nil && f.AllDay == nil &&
		f.Location == nil && f.ShownAs == nil && f.Private == nil && f.Subject == nil && f.Teams == nil &&
		len(f.Invitees) == 0
}

func blockSubject(fields *CalendarFields, operation string, eventIsBlock bool, tr *Translator) error {
	if fields.Subject == nil {
		return nil
	}
	if operation == CalendarCreate || eventIsBlock {
		subject := BlockSubject(*fields.Subject)
		fields.Subject = &subject
		return nil
	}
	subject := strings.TrimFunc(*fields.Subject, searchSpace)
	if subject == "" {
		return calendarUsage(tr.T("msg.services_agenda.modify_nothing"))
	}
	fields.Subject = &subject
	return nil
}

func checkBlockOperation(operation string, fields *CalendarFields, tr *Translator) error {
	switch operation {
	case CalendarCreate:
		var missing []string
		for _, named := range []struct {
			name  string
			value *string
		}{{"sujet", fields.Subject}, {"debut", fields.Start}, {"fin", fields.End}} { //nolint:misspell // field names shared with Python
			if named.value == nil {
				missing = append(missing, named.name)
			}
		}
		if len(missing) > 0 {
			return calendarUsage(tr.T("msg.services_agenda.create_missing", StringParam("missing", strings.Join(missing, ", "))))
		}
		DefaultBusy(fields)
		if *fields.End <= *fields.Start {
			return calendarUsage(tr.T("msg.services_agenda.end_before_start"))
		}
	case CalendarModify:
		if fields.isEmpty() {
			return calendarUsage(tr.T("msg.services_agenda.modify_nothing"))
		}
		if fields.Start != nil && fields.End != nil && *fields.End <= *fields.Start {
			return calendarUsage(tr.T("msg.services_agenda.end_before_start"))
		}
	}
	return nil
}

func DefaultBusy(fields *CalendarFields) {
	if fields.ShownAs == nil {
		busy := "busy"
		fields.ShownAs = &busy
	}
}

func MeetingFields(a CalendarFieldArgs, invitees []CalendarInvitee, loc *time.Location,
	tr *Translator) (CalendarFields, error) {
	if a.Day != nil && *a.Day != "" {
		return CalendarFields{}, calendarUsage(tr.M("msg.services_agenda.block_only_option", StringParam("option", "--day")))
	}
	if a.Private {
		return CalendarFields{}, calendarUsage(tr.M("msg.services_agenda.block_only_option", StringParam("option", "--private")))
	}
	if len(invitees) == 0 {
		return CalendarFields{}, calendarUsage(tr.M("msg.services_agenda.meeting_needs_invitee"))
	}
	fields := CalendarFields{Subject: a.Subject, Start: a.Start, End: a.End, Body: a.Body, Location: a.Location,
		ShownAs: a.ShownAs, Calendar: trimmedCalendar(a.Calendar)}
	var missing []string
	for _, named := range []struct {
		name  string
		value *string
	}{{"sujet", fields.Subject}, {"debut", fields.Start}, {"fin", fields.End}} { //nolint:misspell // field names shared with Python
		if !nonEmpty(named.value) {
			missing = append(missing, named.name)
		}
	}
	if len(missing) > 0 {
		return CalendarFields{}, calendarUsage(tr.T("msg.services_agenda.meeting_missing",
			StringParam("missing", strings.Join(missing, ", "))))
	}
	subject := strings.TrimFunc(*fields.Subject, searchSpace)
	fields.Subject = &subject
	if IsBlockSubject(subject) {
		return CalendarFields{}, calendarUsage(tr.T("msg.services_agenda.meeting_subject_tagged",
			StringParam("mark", assistantBlockMark)))
	}
	if err := parseCalendarBounds(&fields, loc); err != nil {
		return CalendarFields{}, err
	}
	if *fields.End <= *fields.Start {
		return CalendarFields{}, calendarUsage(tr.T("msg.services_agenda.end_before_start"))
	}
	DefaultBusy(&fields)
	if err := checkShownAs(fields.ShownAs, tr); err != nil {
		return CalendarFields{}, err
	}
	if *fields.ShownAs == "" {
		return CalendarFields{}, calendarUsage(tr.T("msg.services_agenda.shown_as_choices",
			StringParam("choices", strings.Join(CalendarShownAs, "|"))))
	}
	teams := !a.NoTeams
	fields.Teams = &teams
	fields.Invitees = SortInvitees(invitees)
	return fields, nil
}
