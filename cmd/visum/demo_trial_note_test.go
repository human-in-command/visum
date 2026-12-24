package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestSimulationNote(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	sent := demoSimulatedAnswer("demo", objectOf(fld("envoye", core.BoolValue(true)))) //nolint:misspell // internal key
	note, ok := withSimulationNote(sent, tr).Object.Get(simulationNoteShown)
	if !ok || note.Kind != core.ValueString {
		t.Fatalf("a recorded trial write says nothing left: %v", note)
	}
	real := demoSimulatedAnswer("m365", objectOf(fld("envoye", core.BoolValue(true)))) //nolint:misspell // internal key
	if _, ok := withSimulationNote(real, tr).Object.Get(simulationNoteShown); ok {
		t.Error("a real database answers as before")
	}
}
