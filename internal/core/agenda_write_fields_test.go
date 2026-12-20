package core

import (
	"strings"
	"testing"
	"time"
)

func TestBlockFieldsCreate(t *testing.T) {
	tr := mustTranslator(t, "en")
	loc := time.UTC
	got, err := BlockFields(CalendarCreate, CalendarFieldArgs{Subject: strPtr("  Focus "), Start: strPtr("2026-10-20T14:00"),
		End: strPtr("2026-10-20T15:00"), Calendar: strPtr("  ")}, false, loc, tr)
	if err != nil {
		t.Fatal(err)
	}
	if *got.Subject != "[Bloc assistant] Focus" || *got.Start != "2026-10-20T14:00:00Z" || *got.ShownAs != "busy" || got.Calendar != nil {
		t.Errorf("fields %+v", got)
	}
	day, err := BlockFields(CalendarCreate, CalendarFieldArgs{Subject: strPtr("Away"), Day: strPtr("2026-10-20..2026-10-21"), Private: true}, false, loc, tr)
	if err != nil || day.AllDay == nil || !*day.AllDay || *day.Start != "2026-10-20T00:00:00Z" || *day.End != "2026-10-22T00:00:00Z" || !*day.Private {
		t.Errorf("all-day block %+v, %v", day, err)
	}
}

func TestBlockFieldsRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	loc := time.UTC
	for name, c := range map[string]struct {
		operation string
		args      CalendarFieldArgs
		block     bool
	}{
		"create without an end":   {CalendarCreate, CalendarFieldArgs{Subject: strPtr("x"), Start: strPtr("2026-10-20T14:00")}, false},
		"end before start":        {CalendarCreate, CalendarFieldArgs{Subject: strPtr("x"), Start: strPtr("2026-10-20T14:00"), End: strPtr("2026-10-20T13:00")}, false},
		"day and times":           {CalendarCreate, CalendarFieldArgs{Subject: strPtr("x"), Start: strPtr("2026-10-20T14:00"), Day: strPtr("2026-10-20")}, false},
		"unreadable time":         {CalendarCreate, CalendarFieldArgs{Subject: strPtr("x"), Start: strPtr("tomorrow"), End: strPtr("2026-10-20T13:00")}, false},
		"unknown shown as":        {CalendarCreate, CalendarFieldArgs{Subject: strPtr("x"), Start: strPtr("2026-10-20T14:00"), End: strPtr("2026-10-20T15:00"), ShownAs: strPtr("asleep")}, false},
		"modify nothing":          {CalendarModify, CalendarFieldArgs{}, true},
		"modify a blank subject":  {CalendarModify, CalendarFieldArgs{Subject: strPtr("  ")}, false},
		"modify end before start": {CalendarModify, CalendarFieldArgs{Start: strPtr("2026-10-20T14:00"), End: strPtr("2026-10-20T14:00")}, true},
		"day that does not exist": {CalendarCreate, CalendarFieldArgs{Subject: strPtr("x"), Day: strPtr("2026-02-30")}, false},
	} {
		if _, err := BlockFields(c.operation, c.args, c.block, loc, tr); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
	modified, err := BlockFields(CalendarModify, CalendarFieldArgs{Subject: strPtr(" New ")}, false, time.UTC, tr)
	if err != nil || *modified.Subject != "New" {
		t.Errorf("an event the owner organizes keeps its subject unmarked: %+v, %v", modified, err)
	}
	marked, err := BlockFields(CalendarModify, CalendarFieldArgs{Subject: strPtr("New")}, true, time.UTC, tr)
	if err != nil || *marked.Subject != "[Bloc assistant] New" {
		t.Errorf("a block keeps its mark: %+v, %v", marked, err)
	}
}

func TestMeetingFields(t *testing.T) {
	tr := mustTranslator(t, "en")
	invitees := []CalendarInvitee{{"z@y.example", InviteeOptional}, {"a@x.example", InviteeRequired}}
	args := CalendarFieldArgs{Subject: strPtr(" Review "), Start: strPtr("2026-10-20T14:00"), End: strPtr("2026-10-20T15:00")}
	got, err := MeetingFields(args, invitees, time.UTC, tr)
	if err != nil {
		t.Fatal(err)
	}
	if *got.Subject != "Review" || !*got.Teams || *got.ShownAs != "busy" || got.Invitees[0].Address != "a@x.example" {
		t.Errorf("meeting %+v", got)
	}
	args.NoTeams = true
	if noTeams, err := MeetingFields(args, invitees, time.UTC, tr); err != nil || *noTeams.Teams {
		t.Errorf("--no-teams: %+v, %v", noTeams, err)
	}
}

func TestMeetingFieldsRefusals(t *testing.T) {
	tr := mustTranslator(t, "en")
	invitees := []CalendarInvitee{{"a@x.example", InviteeRequired}}
	good := CalendarFieldArgs{Subject: strPtr("Review"), Start: strPtr("2026-10-20T14:00"), End: strPtr("2026-10-20T15:00")}
	with := func(change func(*CalendarFieldArgs)) CalendarFieldArgs {
		args := good
		change(&args)
		return args
	}
	for name, args := range map[string]CalendarFieldArgs{
		"an all-day meeting":  with(func(a *CalendarFieldArgs) { a.Day = strPtr("2026-10-20") }),
		"a private meeting":   with(func(a *CalendarFieldArgs) { a.Private = true }),
		"without a subject":   with(func(a *CalendarFieldArgs) { a.Subject = nil }),
		"a blank end":         with(func(a *CalendarFieldArgs) { a.End = strPtr("") }),
		"a block subject":     with(func(a *CalendarFieldArgs) { a.Subject = strPtr(" [Bloc assistant] Review") }),
		"end before start":    with(func(a *CalendarFieldArgs) { a.End = strPtr("2026-10-20T13:00") }),
		"an unknown shown as": with(func(a *CalendarFieldArgs) { a.ShownAs = strPtr("asleep") }),
		"an empty shown as":   with(func(a *CalendarFieldArgs) { a.ShownAs = strPtr("") }),
		"an unreadable start": with(func(a *CalendarFieldArgs) { a.Start = strPtr("soon") }),
	} {
		if _, err := MeetingFields(args, invitees, time.UTC, tr); err == nil {
			t.Errorf("%s must be refused", name)
		} else if strings.TrimSpace(err.Error()) == "" {
			t.Errorf("%s: empty refusal", name)
		}
	}
	if _, err := MeetingFields(good, nil, time.UTC, tr); err == nil {
		t.Error("a meeting without an invitee is a block")
	}
}
