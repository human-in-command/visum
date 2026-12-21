// Pure tests of what a send that went out answers: the report owed after an automatic send, the reminder of the
// qualifications still owed, and the answer itself, in Python's key order.

//nolint:misspell // the internal keys and values are French, translated at the boundary
package core

import (
	"reflect"
	"testing"
)

func TestPlanSendReport(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name        string
		autoWay     bool
		phase       string
		supervision string
		channelType string
		noBridge    bool
		want        *SendReport
		handOver    bool
	}{
		{"validated by the owner", false, PhaseAdoption, "", ChannelTypeChat1a1, false, nil, false},
		{"adoption: after each, over the bridge", true, PhaseAdoption, SupervisionPerPhase, ChannelTypeChat1a1, false,
			&SendReport{Phase: PhaseAdoption, AfterEach: true, Daily: true}, true},
		{"adoption without the bridge", true, PhaseAdoption, "", ChannelTypeChat1a1, true,
			&SendReport{Phase: PhaseAdoption, AfterEach: true, Daily: true}, false},
		{"cruise: weekly only", true, PhaseCruise, "", ChannelTypeChat1a1, false,
			&SendReport{Phase: PhaseCruise}, false},
		{"mandate: at the checkpoint", true, PhaseAdoption, SupervisionAtCheckpoint, ChannelTypeChat1a1, false,
			&SendReport{Phase: PhaseAdoption, Daily: true}, false},
		{"mandate: none", true, PhaseAdoption, SupervisionNone, ChannelTypeChat1a1, false,
			&SendReport{Phase: PhaseAdoption}, false},
		{"mandate: after each", true, PhaseCruise, SupervisionAfterEach, ChannelTypeGroupChat, false,
			&SendReport{Phase: PhaseCruise, AfterEach: true}, true},
	} {
		got, handOver := PlanSendReport(c.autoWay, c.phase, c.supervision, c.channelType, c.noBridge, tr)
		if !reflect.DeepEqual(got, c.want) || handOver != c.handOver {
			t.Errorf("%s: %+v, hand over %v; want %+v, %v", c.name, got, handOver, c.want, c.handOver)
		}
	}
}

// TestPlanSendReportNotes: the owner reads their notes chat live, so nothing is reported and nothing is handed over.
func TestPlanSendReportNotes(t *testing.T) {
	tr := mustTranslator(t, "en")
	report, handOver := PlanSendReport(true, PhaseAdoption, SupervisionAfterEach, ChannelNotes, false, tr)
	if handOver || report == nil || report.AfterEach || report.Daily || report.Reason == "" {
		t.Fatalf("notes: %+v, hand over %v", report, handOver)
	}
	value := SendReportValue(report)
	if got := value.Object.Keys(); !reflect.DeepEqual(got, []string{"phase", "apres_chaque", "quotidien", "envoye",
		"raison"}) {
		t.Errorf("keys %v", got)
	}
	if sent, _ := value.Object.Get("envoye"); sent.Bool {
		t.Error("a native report is never sent")
	}
	if SendReportValue(nil).Kind != ValueNull {
		t.Error("a send the owner validated reports nothing")
	}
}

func TestQualificationReminderValue(t *testing.T) {
	tr := mustTranslator(t, "en")
	if QualificationReminderValue(nil).Kind != ValueNull {
		t.Fatal("nothing owed is null")
	}
	person := int64(7)
	rows := []DeferredQualification{
		{Kind: DeferredPerson, PersonID: &person, Identifier: "dana", Label: "Dana", Slug: "dana"},
		{Kind: DeferredPerson, Identifier: "new@example.org"},
		{Kind: DeferredTopic, Identifier: "budget", Label: "Budget"},
	}
	owed := QualificationReminder(rows, map[string]int{"#7": 2}, tr)
	value := QualificationReminderValue(owed).Object
	if got := value.Keys(); !reflect.DeepEqual(got, []string{"rappel", "contacts", "sujets", "commandes_suivantes"}) {
		t.Fatalf("keys %v", got)
	}
	contacts, _ := value.Get("contacts")
	if len(contacts.List) != 2 {
		t.Fatalf("contacts %d", len(contacts.List))
	}
	if got := contacts.List[0].Object.Keys(); !reflect.DeepEqual(got, []string{"nom", "identifiant", "personne_id",
		"occurrences", "repeated"}) {
		t.Errorf("a known contact: %v", got)
	}
	if got := contacts.List[1].Object.Keys(); !reflect.DeepEqual(got, []string{"nom", "identifiant", "occurrences",
		"repeated"}) {
		t.Errorf("an address alone: %v", got)
	}
	if repeated, _ := contacts.List[0].Object.Get("repeated"); !repeated.Bool {
		t.Error("the second send to a contact is repeated")
	}
	if count, _ := contacts.List[1].Object.Get("occurrences"); count.Int != 1 {
		t.Errorf("a contact without a count was owed once, got %d", count.Int)
	}
	topicsOnly := QualificationReminderValue(QualificationReminder(rows[2:], nil, tr)).Object
	if got := topicsOnly.Keys(); !reflect.DeepEqual(got, []string{"rappel", "sujets", "commandes_suivantes"}) {
		t.Errorf("a topic alone: %v", got)
	}
}

func TestSendDoneValue(t *testing.T) {
	tr := mustTranslator(t, "en")
	html := "<p>Hi</p>"
	summary := SendSummary{Mode: SendMode{Send: SendProposal, Mark: MarkMarquee}, DefaultMark: MarkMarquee,
		TargetKind: TargetChat, MarkedText: "Hi", HTML: &html, Refusals: []Refusal{}, Channel: "Daniel",
		Preflight: "PF-1"}
	bare := SendDoneValue(summary, SendDone{SendID: 3, ProposalID: 5, MessageID: 42, Approval: "- ; PF-1",
		Journal: "/j", HTML: &html}, tr).Object
	want := append(SendSummaryValue(summary, tr).Object.Keys(), "envoye", "envoi_id", "proposition_id", "ref_message",
		"http", "message_statut", "parole", "journal", "compte_rendu", "html")
	if got := bare.Keys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("keys %v, want %v", got, want)
	}
	for _, key := range []string{"ref_message", "http", "compte_rendu"} {
		if v, _ := bare.Get(key); v.Kind != ValueNull {
			t.Errorf("%s without a value is null, got %v", key, v.Kind)
		}
	}
	block := NewOrderedObject(Field{Key: "unqualified_people", Value: ListValue(nil)})
	full := SendDoneValue(summary, SendDone{SendID: 3, ProposalID: 5, MessageID: 42, MessageRef: "m-1", Status: 201,
		Report: &SendReport{Phase: PhaseAdoption, AfterEach: true}, Commitment: true, ClosedIDs: []int64{40, 41},
		Deferred:      QualificationReminder([]DeferredQualification{{Kind: DeferredTopic, Identifier: "budget"}}, nil, tr),
		MemoryPrompts: &block}, tr).Object
	want = append(want, "a_noter", "messages_clos_rafale", "qualification_differee", "memory_prompts")
	if got := full.Keys(); !reflect.DeepEqual(got, want) {
		t.Fatalf("keys %v, want %v", got, want)
	}
	if ref, _ := full.Get("ref_message"); ref.Text != "m-1" {
		t.Errorf("ref %q", ref.Text)
	}
	if status, _ := full.Get("http"); status.Int != 201 {
		t.Errorf("http %d", status.Int)
	}
	if sent, _ := full.Get("envoye"); !sent.Bool {
		t.Error("a send that went out is sent")
	}
	if authorized, _ := full.Get("autorise"); !authorized.Bool {
		t.Error("a send that went out was authorized")
	}
}
