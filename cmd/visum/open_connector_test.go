package main

import (
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/m365"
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
	want := []string{"bluesky", "caldav", "demo", "gmail", "gmessages", "imap", "jmap", "lark", m365.Name, "mattermost", "slack", smsgateway.Name, "whatsapp"}
	if got := registry.Names(); !slices.Equal(got, want) {
		t.Fatalf("ported connectors = %v, want %v", got, want)
	}
}

func TestTrialRegistryRefusesRealConnectors(t *testing.T) {
	registry := testRegistry(t, true)
	for _, name := range []string{imap.Name, m365.Name} {
		if _, err := registry.Open(name, connectors.Environment{}); err == nil {
			t.Fatalf("a trial registry must refuse %s", name)
		}
		if !slices.Contains(testRegistry(t, false).Names(), name) {
			t.Fatalf("a normal registry knows %s", name)
		}
	}
}

func TestConnectorSupportsChatsPredicate(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	supportsChats := connectorSupportsChats(tr, nil)
	if supportsChats == nil {
		t.Fatal("connectorSupportsChats must return a non-nil predicate")
	}
	for provider, want := range map[string]bool{
		"bluesky":       true,
		"slack":         true,
		"caldav":        false,
		"gmail":         false,
		imap.Name:       false,
		"jmap":          false,
		m365.Name:       true,
		"whatsapp":      true,
		"gmessages":     true,
		"lark":          true,
		"mattermost":    true,
		smsgateway.Name: true,
		"demo":          true,
		"unknown":       true,
	} {
		if got := supportsChats(provider); got != want {
			t.Errorf("connectorSupportsChats(%q) = %v, want %v", provider, got, want)
		}
	}
}

func TestOpenConnectorRefusesMissingParts(t *testing.T) {
	registry := testRegistry(t, false)
	if _, err := openConnector(nil, registry, "demo", nil, connectors.Environment{}); err == nil {
		t.Fatal("a nil database must be refused")
	}
}

// A client refuses to open without a transport, so the environment of a collection pass must carry one.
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
