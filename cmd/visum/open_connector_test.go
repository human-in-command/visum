package main

import (
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/core"
)

func testRegistry(t *testing.T, trial bool) *connectors.Registry {
	t.Helper()
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	registry, err := newConnectorRegistry(tr, trial)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestConnectorRegistryNames(t *testing.T) {
	registry := testRegistry(t, false)
	want := []string{"demo", "gmessages", "imap", smsgateway.Name, "whatsapp"}
	if got := registry.Names(); !slices.Equal(got, want) {
		t.Fatalf("ported connectors = %v, want %v", got, want)
	}
	if slices.Contains(registry.Names(), "m365") {
		t.Fatal("m365 must stay handed to Python")
	}
}

func TestTrialRegistryRefusesRealConnectors(t *testing.T) {
	registry := testRegistry(t, true)
	if _, err := registry.Open(imap.Name, connectors.Environment{}); err == nil {
		t.Fatal("a trial registry must refuse imap")
	}
	if !slices.Contains(testRegistry(t, false).Names(), imap.Name) {
		t.Fatal("a normal registry knows imap")
	}
}

func TestOpenConnectorRefusesMissingParts(t *testing.T) {
	registry := testRegistry(t, false)
	if _, err := openConnector(nil, registry, "demo", nil, connectors.Environment{}); err == nil {
		t.Fatal("a nil database must be refused")
	}
}
