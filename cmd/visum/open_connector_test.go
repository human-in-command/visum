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
	want := []string{"demo", "gmail", "gmessages", "imap", smsgateway.Name, "whatsapp"}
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

// An HTTP connector builds its client from the environment, and a client refuses to open without a transport: the
// environment of a collection pass must carry one.
func TestCollectEnvironmentCarriesATransport(t *testing.T) {
	env := (&collectCall{}).environment()
	if env.Transport == nil || env.Clock == nil {
		t.Fatalf("transport %v, clock %v", env.Transport, env.Clock)
	}
	if _, err := env.NewClient(connectors.ClientOptions{}); err != nil {
		t.Fatalf("a connector client does not open in the environment of a pass: %v", err)
	}
}

func TestWithTransportFillsOnlyAMissingTransport(t *testing.T) {
	filled := withTransport(connectors.Environment{})
	if filled.Transport == nil {
		t.Fatal("a missing transport must be the process's own")
	}
	if again := withTransport(connectors.Environment{}); again.Transport != filled.Transport {
		t.Error("the process has one transport")
	}
	own := connectors.NewTransport()
	if kept := withTransport(connectors.Environment{Transport: own}); kept.Transport != own {
		t.Error("a transport the caller brought must stay")
	}
}
