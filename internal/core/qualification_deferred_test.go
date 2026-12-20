package core

import (
	"reflect"
	"testing"
)

// owedRows are two sends to the same person, one to an address without a record, and a topic told twice.
func owedRows() []DeferredQualification {
	return []DeferredQualification{
		{Kind: DeferredPerson, PersonID: ptr(int64(5)), Identifier: "noor@example.com", Label: "Noor", Slug: "noor", SendID: ptr(int64(40))},
		{Kind: DeferredPerson, PersonID: ptr(int64(5)), Identifier: "noor@other.test", Label: "Noor", Slug: "noor", SendID: ptr(int64(41))},
		{Kind: DeferredPerson, Identifier: "New@example.com", SendID: ptr(int64(41))},
		{Kind: DeferredTopic, Identifier: "new-plan", Label: "New plan", SendID: ptr(int64(40))},
		{Kind: DeferredTopic, Identifier: "NEW-plan", Label: "x", SendID: ptr(int64(41))},
	}
}

func TestDeferredContactKey(t *testing.T) {
	keys := map[string]bool{}
	for _, row := range []DeferredQualification{{PersonID: ptr(int64(5)), Identifier: "a@example.com"}, {Identifier: "5"}, {Identifier: "#5"}, {Identifier: "a@example.com"}} {
		keys[DeferredContactKey(row)] = true
	}
	if len(keys) != 4 {
		t.Errorf("a person and an address were taken for the same contact: %v", keys)
	}
	if DeferredContactKey(DeferredQualification{Identifier: "A@Example.com"}) != DeferredContactKey(DeferredQualification{Identifier: "a@example.com"}) {
		t.Error("the case of an address makes another contact")
	}
}

// TestDeferredFromRequest checks that everything put off is kept, once.
func TestDeferredFromRequest(t *testing.T) {
	if rows := DeferredFromRequest(nil, nil); len(rows) != 0 {
		t.Errorf("no request owes %+v", rows)
	}
	noor := PersonToQualify{PersonID: ptr(int64(5)), Identifier: "noor@example.com", Name: "Noor"}
	address := PersonToQualify{Identifier: "new@example.com", Name: "New"}
	sameAddress := PersonToQualify{Identifier: "NEW@example.com", Name: "New"}
	request := &QualificationRequest{People: []PersonToQualify{noor, noor, address, sameAddress, {Name: "Nobody"}},
		Topic: &TopicToFrame{Name: "New plan", Slug: "new-plan"}}
	space := ptr(int64(2))
	want := []DeferredQualification{
		{Kind: DeferredPerson, PersonID: ptr(int64(5)), Identifier: "noor@example.com", Label: "Noor", SpaceID: space},
		{Kind: DeferredPerson, Identifier: "new@example.com", Label: "New", SpaceID: space},
		{Kind: DeferredTopic, Identifier: "new-plan", Label: "New plan", SpaceID: space},
	}
	if rows := DeferredFromRequest(request, space); !reflect.DeepEqual(rows, want) {
		t.Errorf("rows = %+v, want %+v", rows, want)
	}
	for _, c := range []struct {
		topic TopicToFrame
		want  int
	}{{TopicToFrame{Name: "New plan"}, 1}, {TopicToFrame{}, 0}} {
		if rows := DeferredFromRequest(&QualificationRequest{Topic: &c.topic}, nil); len(rows) != c.want {
			t.Errorf("topic %+v owes %+v", c.topic, rows)
		}
	}
}

// owedCommands settle what owedRows owe; the Python module gives the same.
var owedCommands = []string{
	`visum person trust noor --level medium --reason "…"`, `visum person fact noor --attribute owner_link --value "<role or link>" --source observed`,
	`visum person trust New@example.com --level medium --reason "…"`, `visum person fact New@example.com --attribute owner_link --value "<role or link>" --source observed`,
	`visum topic set new-plan --caption "New plan"`,
}

func TestSummarizeDeferred(t *testing.T) {
	tr := mustTranslator(t, "en")
	if owed := SummarizeDeferred(nil, tr); owed != nil {
		t.Errorf("no row owes %+v", owed)
	}
	want := &OwedQualifications{
		Contacts: []OwedContact{{Name: "Noor", Identifier: "noor@example.com", PersonID: ptr(int64(5)), Sends: 2, Repeated: true},
			{Name: "New@example.com", Identifier: "New@example.com", Sends: 1}},
		Topics: []OwedTopic{{Name: "New plan", Identifier: "new-plan"}}, NextCommands: owedCommands,
	}
	if owed := SummarizeDeferred(owedRows(), tr); !reflect.DeepEqual(owed, want) {
		t.Errorf("owed = %+v, want %+v", owed, want)
	}
	sameSend := owedRows()[:2]
	sameSend[1].SendID = ptr(int64(40))
	if owed := SummarizeDeferred(sameSend, tr); owed == nil || owed.Contacts[0].Sends != 1 || owed.Contacts[0].Repeated {
		t.Errorf("one send counted twice: %+v", owed)
	}
	if owed := SummarizeDeferred([]DeferredQualification{{Kind: DeferredPerson, Identifier: "a"}}, tr); owed == nil || owed.Contacts[0].Sends != 1 {
		t.Errorf("a row without a send: %+v", owed)
	}
	topic := DeferredQualification{Kind: DeferredTopic, Identifier: "new-plan"}
	if commands := DeferredCommands(topic, tr); !reflect.DeepEqual(commands, []string{`visum topic set new-plan --caption "new-plan"`}) {
		t.Errorf("commands of a topic without a caption: %q", commands)
	}
}

func TestQualificationReminder(t *testing.T) {
	tr := mustTranslator(t, "en")
	if owed := QualificationReminder(nil, nil, tr); owed != nil {
		t.Errorf("no row reminds %+v", owed)
	}
	rows := owedRows()
	first := []DeferredQualification{rows[0], rows[3]}
	const settle = "`visum person trust noor --level medium --reason \"…\"` ; `visum person fact noor --attribute owner_link --value \"<role or link>\" --source observed`"
	const frame = " ; `visum topic set new-plan --caption \"New plan\"`"
	if owed := QualificationReminder(first, nil, tr); owed == nil || owed.Reminder != "qualification put off and still to do for Noor, New plan: run "+settle+frame {
		t.Errorf("first reminder = %+v", owed)
	}
	owed := QualificationReminder(rows, map[string]int{DeferredContactKey(rows[0]): 2}, tr)
	want := "REPEATED deferral, qualify now — sends without qualification: Noor (2). Run " + settle +
		" ; `visum person trust New@example.com --level medium --reason \"…\"` ; `visum person fact New@example.com --attribute owner_link --value \"<role or link>\" --source observed`" + frame
	if owed == nil || owed.Reminder != want || !owed.Contacts[0].Repeated || owed.Contacts[1].Repeated {
		t.Errorf("repeated reminder = %+v, want %q", owed, want)
	}
}
