package core

import (
	"strings"
	"testing"
)

func TestDeclaredTopicDrives(t *testing.T) {
	seven, eight := int64(7), int64(8)
	for _, c := range []struct {
		name   string
		topic  *int64
		source string
		want   bool
	}{
		{"explicit same", &seven, "explicite", true},
		{"inherited", &seven, "herite", false},
		{"unknown origin", &seven, "", false},
		{"other topic", &eight, "explicite", false},
		{"no topic", nil, "", false},
	} {
		if got := DeclaredTopicDrives(7, c.topic, c.source); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestUndrivenTopicAlertNamesTheCommand(t *testing.T) {
	tr := mustTranslator(t, "en")
	c := PreflightContext{Mode: SendMode{Send: SendAuto}, Topic: &PreflightTopic{Label: "Budget"},
		UndrivenTopic: &UndrivenTopic{MessageID: 42, Slug: "budget"}}
	alerts, _ := PreflightAlerts(c, tr)
	for _, a := range alerts {
		if a.Code == "declared_topic_not_qualified" {
			if a.Blocks() || !strings.Contains(a.Text, "message qualify 42 --topic budget") {
				t.Fatalf("alert %+v", a)
			}
			return
		}
	}
	t.Fatalf("no alert in %+v", alerts)
}

func TestQualifyTopicFixNamesTheCommand(t *testing.T) {
	fix := QualifyTopicFix(mustTranslator(t, "en"), 42, "")
	if !strings.Contains(fix, "message qualify 42 --topic SLUG") {
		t.Fatalf("fix %q", fix)
	}
}

func TestAnnouncedModeKeepsTheStricterTopic(t *testing.T) {
	mandate := int64(4)
	proposal := SendMode{Send: SendProposal, Mark: MarkNinja, CommitmentMandateID: &mandate}
	never := SendMode{Send: SendNever, Mark: MarkMarquee}
	for _, c := range []struct {
		obeyed, asked SendMode
		send          string
		declared      bool
	}{
		{proposal, never, SendNever, true},
		{never, proposal, SendNever, false},
		{SendMode{Send: SendAuto}, proposal, SendProposal, true},
		{proposal, proposal, SendProposal, false},
	} {
		got, declared := AnnouncedMode(c.obeyed, c.asked)
		if got.Send != c.send || declared != c.declared || got.Mark != c.obeyed.Mark {
			t.Errorf("%s / %s: %+v, declared %v", c.obeyed.Send, c.asked.Send, got, declared)
		}
		if both := c.obeyed.CommitmentMandateID != nil && c.asked.CommitmentMandateID != nil; both != (got.CommitmentMandateID != nil) {
			t.Errorf("%s / %s: a commitment needs a mandate on both sides", c.obeyed.Send, c.asked.Send)
		}
	}
}

func TestMissingTopicRefusal(t *testing.T) {
	tr := mustTranslator(t, "en")
	for _, c := range []struct {
		name        string
		unconfirmed *UnconfirmedTopic
		reason, fix []string
	}{
		{"no topic", nil, []string{"no qualified topic"}, []string{"message qualify 42 --topic SLUG"}},
		{"unconfirmed", &UnconfirmedTopic{ID: 1, Slug: "salaries", Label: "Salaries"},
			[]string{"Salaries", "nobody confirmed"}, []string{"message qualify 42 --topic salaries"}},
		{"name out of reach", &UnconfirmedTopic{ID: 1},
			[]string{"nobody confirmed", tr.T("msg.services_preflight.hidden_topic")}, []string{"ask the owner", "--topic SLUG"}},
	} {
		got := MissingTopicRefusal(42, c.unconfirmed, tr)
		if got.Code != CodeTopicMissing {
			t.Errorf("%s: code %q", c.name, got.Code)
		}
		for _, want := range c.reason {
			if !strings.Contains(got.Reason, want) {
				t.Errorf("%s: reason %q lacks %q", c.name, got.Reason, want)
			}
		}
		for _, want := range c.fix {
			if got.Fix == nil || !strings.Contains(*got.Fix, want) {
				t.Errorf("%s: fix lacks %q", c.name, want)
			}
		}
	}
}

func TestWithUnconfirmedTopicAlert(t *testing.T) {
	tr := mustTranslator(t, "en")
	same, other := int64(1), int64(2)
	reserved := func(perimeter string) *UnconfirmedTopic {
		return &UnconfirmedTopic{ID: 1, Slug: "salaries", Label: "Salaries", Perimeter: perimeter}
	}
	for _, c := range []struct {
		name     string
		topic    *UnconfirmedTopic
		declared *int64
		want     bool
	}{
		{"owner only", reserved(topicOwnerOnly), nil, true},
		{"not to handle, another topic declared", reserved(topicNotToHandle), &other, true},
		{"the reserved topic is declared", reserved(topicOwnerOnly), &same, false},
		{"open topic", reserved("assistant"), nil, false},
		{"project agent", reserved(topicProjectAgent), nil, false},
		{"no unconfirmed topic", nil, nil, false},
	} {
		got := WithUnconfirmedTopicAlert(nil, 42, c.topic, c.declared, tr)
		if (len(got) == 1) != c.want {
			t.Errorf("%s: alerts %v", c.name, got)
			continue
		}
		if c.want && (got[0].Blocks() || got[0].Severity != AlertAttention ||
			!strings.Contains(got[0].Text, "Salaries") || !strings.Contains(got[0].Text, "--topic salaries")) {
			t.Errorf("%s: alert %+v", c.name, got[0])
		}
	}
	hidden := WithUnconfirmedTopicAlert(nil, 42, &UnconfirmedTopic{ID: 1, Perimeter: topicOwnerOnly}, nil, tr)
	if len(hidden) != 1 || !strings.Contains(hidden[0].Text, tr.T("msg.services_preflight.hidden_topic")) ||
		!strings.Contains(hidden[0].Text, "ask the owner") || !strings.Contains(hidden[0].Text, "--topic SLUG") {
		t.Errorf("name out of reach: alerts %v", hidden)
	}
}

func TestTopicNumber(t *testing.T) {
	for ref, want := range map[string]int64{
		"2": 2, "046": 46, "0": 0, "-2": 0, "+2": 0, "2.0": 0, "2 bis": 0, " 2": 0, "": 0, "budget": 0,
		"99999999999999999999": 0,
	} {
		if got, ok := TopicNumber(ref); got != want || ok != (want != 0) {
			t.Errorf("TopicNumber(%q) = %d, %v, want %d", ref, got, ok, want)
		}
	}
}
