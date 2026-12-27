package main

import (
	"reflect"
	"testing"

	"github.com/human-in-command/visum/internal/store"
)

func TestBriefCollectedSourcesSinglePass(t *testing.T) {
	lines := []store.BriefSourceLine{
		{Connector: "gmail", AtLocal: strPtr("2026-12-27T18:14:00+01:00")},
		{Connector: "whatsapp:teams", AtLocal: strPtr("2026-12-27T18:15:00+01:00")},
	}
	got := briefCollectedSources(lines)
	want := []string{"gmail 27/12 18:14", "whatsapp 27/12 18:15"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestBriefCollectedSourcesTwoPassesKeepsOlderTime(t *testing.T) {
	older := "2026-12-27T17:30:00+01:00"
	newer := "2026-12-27T18:14:00+01:00"

	got1 := briefCollectedSources([]store.BriefSourceLine{
		{Connector: "whatsapp:teams", AtLocal: strPtr(newer)},
		{Connector: "gmessages:teams", AtLocal: strPtr(older)},
		{Connector: "whatsapp", AtLocal: strPtr(older)},
	})
	want1 := []string{"whatsapp 27/12 17:30", "gmessages 27/12 17:30"}
	if !reflect.DeepEqual(got1, want1) {
		t.Fatalf("order 1: got %v, want %v", got1, want1)
	}

	got2 := briefCollectedSources([]store.BriefSourceLine{
		{Connector: "whatsapp", AtLocal: strPtr(older)},
		{Connector: "whatsapp:teams", AtLocal: strPtr(newer)},
	})
	want2 := []string{"whatsapp 27/12 17:30"}
	if !reflect.DeepEqual(got2, want2) {
		t.Fatalf("order 2: got %v, want %v", got2, want2)
	}
}

func TestBriefCollectedSourcesNilAtLocalStaysDash(t *testing.T) {
	got := briefCollectedSources([]store.BriefSourceLine{
		{Connector: "gmessages:teams", AtLocal: strPtr("2026-12-27T18:14:00+01:00")},
		{Connector: "gmessages", AtLocal: nil},
	})
	want := []string{"gmessages -"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
