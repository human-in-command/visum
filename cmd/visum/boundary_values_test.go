package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestShownAsTentativeRoundTrips(t *testing.T) {
	stored, ok := choiceInternal(core.CalendarShownAs, "tentative")
	if !ok || stored != "tentative" || choiceEnglish(stored) != "tentative" {
		t.Fatalf("slot: %q %t, printed %q", stored, ok, choiceEnglish(stored))
	}
	if _, ok := choiceInternal(core.CalendarShownAs, "attempt"); ok {
		t.Fatal("attempt is still accepted")
	}
	answer, ok := choiceInternal(agendaAnswers, "tentative")
	if !ok || answer != core.CalendarAnswerTentative || choiceEnglish(answer) != "tentative" {
		t.Fatalf("answer: %q %t", answer, ok)
	}
}

func TestFileLinkSystemRoundTrips(t *testing.T) {
	known := core.KnownLinkSystems(core.IntegratedConnectors)
	for _, system := range known {
		back, ok := choiceInternal(known, choiceEnglish(system))
		if !ok || back != system {
			t.Fatalf("%s: printed %q, read back %q %t", system, choiceEnglish(system), back, ok)
		}
	}
	if stored, ok := choiceInternal(known, "file"); !ok || stored != "fichier" {
		t.Fatalf("file: %q %t", stored, ok)
	}
	if _, ok := choiceInternal(known, "fichier"); ok {
		t.Fatal("fichier is still accepted")
	}
	if names := strings.Split(linkSystemList(known), "|"); !slices.Contains(names, "file") || slices.Contains(names, "fichier") {
		t.Fatalf("the refusal names %v", names)
	}
}

func TestSignalKeysRoundTrip(t *testing.T) {
	for stored, public := range map[string]string{
		"confiance:personne:4": "trust:person:4",
		"fiche:personne:4":     "card:person:4",
		"style:personne:4":     "style:person:4",
		"sujet:sujet":          "topic:sujet",
		"sujet:personne:x":     "topic:personne:x",
		"dossier:7":            "case:7",
		"mandat:1:2:3":         "mandate:1:2:3",
		"rule:duplicate:1-2":   "rule:duplicate:1-2",
	} {
		if got := publicSignalKey(stored); got != public {
			t.Fatalf("%s is printed %s, want %s", stored, got, public)
		}
		if got, err := internalSignalKey(public); err != nil || got != stored {
			t.Fatalf("%s is read %q (%v), want %s", public, got, err, stored)
		}
	}
	for typed, replacement := range map[string]string{
		"confiance:personne:4": "trust:person:4",
		"trust:personne:4":     "trust:person:4",
		"sujet:dossier":        "topic:dossier",
		"mandat:1:2:3":         "mandate:1:2:3",
	} {
		if _, err := internalSignalKey(typed); err == nil || !strings.HasSuffix(err.Error(), "(choose from: "+replacement+")") {
			t.Fatalf("%s: %v", typed, err)
		}
	}
	if list := publicFamilyList(); list != "trust, card, style, topic, case, mandate, rule" {
		t.Fatalf("families: %s", list)
	}
}

func TestWakeupIncomingPositionalHasItsOwnHelp(t *testing.T) {
	if help := wakeupIncomingDecl().decl.positionals[0].help; help != "arg.reveil entrants.action" {
		t.Fatalf("help key: %s", help)
	}
}

func TestLinkTypesRoundTrip(t *testing.T) {
	for _, stored := range core.StoredLinkTypes {
		printed := choiceEnglish(stored)
		if got, err := internalLinkType(printed); err != nil || got != stored || printed == stored {
			t.Fatalf("%s is printed %s, read back %q %v", stored, printed, got, err)
		}
		if _, err := internalLinkType(stored); err == nil || !strings.HasSuffix(err.Error(), "(choose from: "+printed+")") {
			t.Fatalf("%s: %v", stored, err)
		}
	}
	if got, err := internalLinkType("pull request"); err != nil || got != "pull request" {
		t.Fatalf("a free type: %q %v", got, err)
	}
}

func TestFrenchAgendaFieldNamesAreRefused(t *testing.T) {
	for stored, public := range core.StoredScheduleFields {
		if err := checkAgendaFieldNames("topic, " + stored); err == nil || !strings.HasSuffix(err.Error(), "(choose from: "+public+")") {
			t.Fatalf("%s: %v", stored, err)
		}
		if err := checkAgendaFieldNames(public); err != nil || core.AgendaModifyTimeFlags(public).Start == nil {
			t.Fatalf("%s: %v", public, err)
		}
	}
}
