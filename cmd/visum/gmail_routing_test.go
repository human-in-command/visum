// Pure unit tests of the Gmail routing decisions of issue #576: which connectors Go answers for,
// which of them send plain text only, and how the Gmail connection rights are rendered. No
// database, no server, no network.

package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/gmail"
	"github.com/human-in-command/visum/internal/connectors/gmessages"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/connectors/whatsapp"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// Gmail is routed to Go, yet it composes MIME mail: it must never sit in the plain-text list, and
// the plain-text connectors must stay exactly the chat adapters.
func TestGmailIsRoutedButNeverPlainText(t *testing.T) {
	if !slices.Contains(routedConnectors, gmail.Name) {
		t.Fatalf("gmail must be routed to Go, routed = %v", routedConnectors)
	}
	if slices.Contains(plainTextConnectors, gmail.Name) {
		t.Fatal("gmail composes MIME mail, it must never be a plain-text connector")
	}
	want := []string{gmessages.Name, smsgateway.Name, whatsapp.Name}
	if !slices.Equal(plainTextConnectors, want) {
		t.Fatalf("plain-text connectors = %v, want %v", plainTextConnectors, want)
	}
	for _, name := range plainTextConnectors {
		if !slices.Contains(routedConnectors, name) {
			t.Fatalf("plain-text connector %q must stay routed", name)
		}
	}
}

// The `droits` object of a Gmail connection answer carries the token facts, never the token, and
// the calendar warning only when the calendar scope is missing.
func TestGmailConnectionRightsRendering(t *testing.T) {
	expires := "2027-01-01T00:00:00Z"
	problem := "the token expired"
	res := &store.ConnectionStateResult{Kind: "gmail", Valid: false, ExpiresAt: &expires,
		Scopes: []string{"gmail.read"}, AgendaEnabled: false, Warning: "calendar scope missing", Err: &problem}
	raw, err := core.PythonJSON(core.ObjectValue(gmailConnectionRights(res)))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"valide": false, "expire_le": expires, "agenda_actif": false,
		"erreur": problem, "avertissement": "calendar scope missing",
	} {
		if got, ok := fields[key]; !ok || got != want {
			t.Fatalf("rights %q = %v (%v), want %v", key, got, ok, want)
		}
	}
	if scopes, ok := fields["scopes"].([]any); !ok || len(scopes) != 1 || scopes[0] != "gmail.read" {
		t.Fatalf("rights scopes = %v", fields["scopes"])
	}

	res.Warning = ""
	raw, err = core.PythonJSON(core.ObjectValue(gmailConnectionRights(res)))
	if err != nil {
		t.Fatal(err)
	}
	fields = map[string]any{}
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["avertissement"]; ok {
		t.Fatalf("no warning must be said when the calendar scope is there: %s", raw)
	}
}
