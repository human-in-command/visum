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
