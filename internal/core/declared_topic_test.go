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
