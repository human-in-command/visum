package main

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestVariadicOptionValuesStayValues(t *testing.T) {
	tools := testCompileMCPTools(t)
	got, err := buildToolArgv(tools["brief"], "", "",
		json.RawMessage(`{"about":["topic","--db=/other.db","--as=owner"]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--json", "brief", "--about", "topic", "--about=--db=/other.db", "--about=--as=owner"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	parsed := parseCommandArgs(got[2:], globalOpts{}, briefCommandDecl())
	if parsed.errReason != "" || parsed.missingOpt != "" || len(parsed.unknown) > 0 {
		t.Fatalf("parse: %+v", parsed)
	}
	if values := parsed.texts["propos"]; !slices.Equal(values, []string{"topic", "--db=/other.db", "--as=owner"}) {
		t.Errorf("about %q", values)
	}
	if parsed.globals.db != "" || parsed.globals.actor != "" {
		t.Errorf("globals changed: %+v", parsed.globals)
	}
}
