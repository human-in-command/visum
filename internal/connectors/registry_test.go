package connectors_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/connectors/demo"
	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/gmessages"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/connectors/whatsapp"
	"github.com/human-in-command/visum/internal/core"
)

// silentReader is a connector that only reads, and finds nothing.
type silentReader struct {
	core.ConnectorRead // nil: a test that reads through it fails at once
	declared           core.ConnectorCapabilities
}

func (r silentReader) Capabilities() core.ConnectorCapabilities { return r.declared }

func (r silentReader) SearchMail(context.Context, string, int) ([]core.SourceMessage, error) {
	return nil, nil
}

// markingReader is a silentReader that also has the marks its descriptor lists.
type markingReader struct {
	silentReader
	core.ConnectorMarks // nil: a test that marks through it fails at once
}

func opens(declared core.ConnectorCapabilities) connectors.Factory {
	return func(connectors.Environment) (core.ConnectorRead, error) {
		if len(declared.Marks) > 0 {
			return markingReader{silentReader: silentReader{declared: declared}}, nil
		}
		return silentReader{declared: declared}, nil
	}
}

// reader declares a connector that reads, with the marks the descriptor of that name lists.
func reader(name string) core.ConnectorCapabilities {
	descriptor, _ := core.ConnectorDescriptorOf(name)
	return core.ConnectorCapabilities{Source: name, Label: name, CanRead: true, Marks: descriptor.Marks}
}

func registryOf(t *testing.T, names ...string) *connectors.Registry {
	t.Helper()
	registry := connectors.NewRegistry()
	for _, name := range names {
		if err := registry.Register(name, opens(reader(name)), nil); err != nil {
			t.Fatal(err)
		}
	}
	return registry
}

func expectConfigInvalid(t *testing.T, err error, part string) {
	t.Helper()
	var failure *core.AppError
	if !errors.As(err, &failure) || failure.Exit() != core.ExitUsage || !strings.Contains(failure.Reason, part) {
		t.Errorf("got %v, want config_invalid naming %q", err, part)
	}
}

func TestRegistryOpensByName(t *testing.T) {
	registry := registryOf(t, "m365", "imap")
	if got := registry.Names(); !slices.Equal(got, []string{"imap", "m365"}) {
		t.Errorf("names: %v", got)
	}
	for asked, want := range map[string]string{"imap": "imap", "": connectors.DefaultConnector} {
		connector, err := registry.Open(asked, connectors.Environment{})
		if err != nil || connector.Capabilities().Source != want {
			t.Errorf("open %q: %v, %v", asked, connector, err)
		}
	}
	_, err := registry.Open("nowhere", connectors.Environment{})
	expectConfigInvalid(t, err, "imap, m365")
	expectConfigInvalid(t, registry.Register("imap", opens(reader("imap")), nil), "twice")
	expectConfigInvalid(t, registry.Register(" ", opens(reader("x")), nil), "name")
}

func TestLockedRegistryOpensNothingElse(t *testing.T) {
	registry := registryOf(t, "m365", "demo")
	if err := registry.Lock("demo", nil); err != nil {
		t.Fatal(err)
	}
	_, err := registry.Open("m365", connectors.Environment{})
	expectConfigInvalid(t, err, "demo")
	expectConfigInvalid(t, registry.Lock("m365", nil), "demo")
	if connector, err := registry.Open("", connectors.Environment{}); err != nil || connector.Capabilities().Source != "demo" {
		t.Errorf("the default of a locked registry: %v, %v", connector, err)
	}
}

func TestRegistryRefusesAnAdapterThatLies(t *testing.T) {
	for part, declared := range map[string]core.ConnectorCapabilities{
		"capabilities.source": {Source: "other", Label: "x", CanRead: true},
		"can_read":            {Source: "x", Label: "x"},
		"label":               {Source: "x", CanRead: true},
		"ConnectorWrite":      {Source: "x", Label: "x", CanRead: true, CanWrite: true},
		"can_send":            {Source: "x", Label: "x", CanRead: true, CanSend: true},
		"ConnectorMailWrite":  {Source: "x", Label: "x", CanRead: true, Drafts: true},
	} {
		registry := connectors.NewRegistry()
		if err := registry.Register("x", opens(declared), nil); err != nil {
			t.Fatal(err)
		}
		_, err := registry.Open("x", connectors.Environment{})
		expectConfigInvalid(t, err, part)
	}
}

func TestAbility(t *testing.T) {
	connector := silentReader{declared: reader("demo")}
	if _, err := connectors.Ability[core.ConnectorMailSearch](connector, "chercher_mails", nil); err != nil {
		t.Errorf("an ability it has is refused: %v", err)
	}
	_, err := connectors.Ability[core.ConnectorWrite](connector, "write", nil)
	var failure *core.ConnectorError
	if !errors.As(err, &failure) || failure.Code != core.CodeUnsupportedCapability ||
		failure.Exit() != core.ExitGuardrail || core.WriteMayHaveLeft(err) || !strings.Contains(failure.Reason, "demo") {
		t.Errorf("got %v", err)
	}
}

func TestLoadSettings(t *testing.T) {
	const secret = "synthetic-password-value"
	stored := contracttest.Secrets{
		"imap":    `{"IMAP_HOST":"mail.example.com","IMAP_PASSWORD":"` + secret + `","IMAP_PORT":993,"IMAP_SSL":true,"ENVOI":null}`,
		"nested":  `{"KEY":{"a":"` + secret + `"}}`,
		"invalid": secret,
	}
	settings, err := connectors.LoadSettings(stored, "imap", "IMAP_HOST", "IMAP_PASSWORD")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"IMAP_PASSWORD": secret, "IMAP_PORT": "993", "IMAP_SSL": "true"} {
		if got, _ := settings.Get(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	if _, found := settings.Get("ENVOI"); found {
		t.Error("a null setting is read as a value")
	}
	if strings.Contains(fmt.Sprintf("%+v", settings), secret) {
		t.Error("the settings print a secret")
	}
	for name, required := range map[string]string{"imap": "SMTP_HOST", "nested": "KEY", "invalid": "KEY", "absent": "KEY"} {
		_, err := connectors.LoadSettings(stored, name, required)
		var failure *core.ConnectorError
		if !errors.As(err, &failure) || failure.Exit() != core.ExitAuth {
			t.Errorf("%s: got %v, want auth_required", name, err)
			continue
		}
		if strings.Contains(fmt.Sprintf("%+v", failure), secret) {
			t.Errorf("%s: the failure shows a secret: %v", name, err)
		}
	}
}

func TestRegistrySupportsChats(t *testing.T) {
	registry := connectors.NewRegistry()
	for _, register := range []func(*connectors.Registry, *core.Translator) error{
		demo.Register, gmail.Register, gmessages.Register, imap.Register, m365.Register, smsgateway.Register, whatsapp.Register,
	} {
		if err := register(registry, nil); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]bool{
		gmail.Name:      false,
		imap.Name:       false,
		m365.Name:       true,
		whatsapp.Name:   true,
		gmessages.Name:  true,
		smsgateway.Name: true,
		demo.Name:       true,
		"unknown":       true,
	}
	for provider, expected := range want {
		if got := registry.SupportsChats(provider); got != expected {
			t.Errorf("SupportsChats(%q) = %v, want %v", provider, got, expected)
		}
	}
	var nilRegistry *connectors.Registry
	if !nilRegistry.SupportsChats(gmail.Name) {
		t.Error("nil registry must default SupportsChats to true")
	}
}
