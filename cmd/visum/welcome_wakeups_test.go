package main

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestAppendWelcomeWakeupsOldSummary(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		tr, err := core.NewTranslator(lang)
		if err != nil {
			t.Fatal(err)
		}
		without := core.NewOrderedObject()
		appendWelcomeWakeups(&without, store.WelcomeResult{OpenWakeups: []store.WelcomeWakeup{}}, tr)
		if _, ok := without.Get("old_wakeups"); ok {
			t.Errorf("%s: old_wakeups should be absent when nil", lang)
		}

		with := core.NewOrderedObject()
		appendWelcomeWakeups(&with, store.WelcomeResult{
			OpenWakeups: []store.WelcomeWakeup{},
			OldWakeups:  &store.WelcomeOldWakeups{Count: 3, OldestLocal: "2026-10-15"},
		}, tr)
		line, ok := with.Get("old_wakeups")
		if !ok {
			t.Fatalf("%s: old_wakeups missing", lang)
		}
		for _, want := range []string{"3", "2026-10-15", "wakeup close N", "wakeup list"} {
			if !strings.Contains(line.Text, want) {
				t.Errorf("%s: old_wakeups %q missing %q", lang, line.Text, want)
			}
		}
		if strings.Contains(line.Text, "{") {
			t.Errorf("%s: unexpanded placeholder in %q", lang, line.Text)
		}
	}
}

func TestWelcomeShorterFormsAndWakeupListToClose(t *testing.T) {
	for _, lang := range []string{"en", "fr"} {
		tr, err := core.NewTranslator(lang)
		if err != nil {
			t.Fatal(err)
		}
		shorter := tr.T("accueil.shorter_forms")
		for _, want := range []string{"welcome --short", "to-handle --space SPACE", "brief --today --space SPACE"} {
			if !strings.Contains(shorter, want) {
				t.Errorf("%s: shorter_forms %q missing %q", lang, shorter, want)
			}
		}
		note := tr.T("msg.services_etat.wakeup_list_to_close", core.IntParam("n", 2))
		for _, want := range []string{"2", "wakeup close N"} {
			if !strings.Contains(note, want) {
				t.Errorf("%s: wakeup_list_to_close %q missing %q", lang, note, want)
			}
		}
		if strings.Contains(shorter, "{") || strings.Contains(note, "{") {
			t.Errorf("%s: unexpanded placeholder in %q or %q", lang, shorter, note)
		}
	}
}
