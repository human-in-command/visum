package main

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors/bluesky"
	"github.com/human-in-command/visum/internal/connectors/gmessages"
	"github.com/human-in-command/visum/internal/connectors/imap"
	"github.com/human-in-command/visum/internal/connectors/lark"
	"github.com/human-in-command/visum/internal/connectors/m365"
	"github.com/human-in-command/visum/internal/connectors/mattermost"
	"github.com/human-in-command/visum/internal/connectors/slack"
	"github.com/human-in-command/visum/internal/connectors/smsgateway"
	"github.com/human-in-command/visum/internal/connectors/whatsapp"
	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// Microsoft 365 sends HTML/MIME: it must never sit in plainTextConnectors.
func TestM365IsRoutedButNeverPlainText(t *testing.T) {
	if !slices.Contains(routedConnectors, m365.Name) {
		t.Fatalf("m365 must be routed to Go, routed = %v", routedConnectors)
	}
	if slices.Contains(plainTextConnectors, m365.Name) {
		t.Fatal("m365 sends HTML/MIME, it must never be a plain-text connector")
	}
	want := []string{bluesky.Name, gmessages.Name, lark.Name, mattermost.Name, slack.Name, smsgateway.Name, whatsapp.Name}
	if !slices.Equal(plainTextConnectors, want) {
		t.Fatalf("plain-text connectors = %v, want %v", plainTextConnectors, want)
	}
}

// The token must never appear in the answer.
func TestM365ConnectionRightsRendering(t *testing.T) {
	expires := "2027-01-01T00:00:00Z"
	problem := "the token expired"
	res := &store.ConnectionStateResult{
		Kind: "m365", Valid: false, ExpiresAt: &expires,
		Scopes: []string{"Chat.Read", "Mail.Read"}, Err: &problem,
	}
	raw, err := core.PythonJSON(core.ObjectValue(m365ConnectionRights(res)))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"valide": false, "expire_le": expires, "erreur": problem,
	} {
		if got, ok := fields[key]; !ok || got != want {
			t.Fatalf("rights %q = %v (%v), want %v", key, got, ok, want)
		}
	}
	if scopes, ok := fields["scopes"].([]any); !ok || len(scopes) != 2 || scopes[0] != "Chat.Read" || scopes[1] != "Mail.Read" {
		t.Fatalf("rights scopes = %v", fields["scopes"])
	}
	for _, forbidden := range []string{"agenda_actif", "avertissement", "envoi"} { //nolint:misspell // keys absent from m365
		if _, ok := fields[forbidden]; ok {
			t.Fatalf("m365 rights must not carry %q: %s", forbidden, raw)
		}
	}
}

func TestStaleIDDetailForM365(t *testing.T) {
	trEN, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	trFR, err := core.NewTranslator("fr")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		provider string
		tr       *core.Translator
		want     string
	}{
		{"m365 en", m365.Name, trEN, trEN.T("msg.m365_analyse.graph_id_stale")},
		{"m365 fr", m365.Name, trFR, trFR.T("msg.m365_analyse.graph_id_stale")},
		{"m365 nil", m365.Name, nil, "mail not found under this Graph id: it has probably moved to another folder; the next collection will update the id"},
		{"imap en", imap.Name, trEN, trEN.T("msg.services_mail.imap_uid_stale")},
		{"imap fr", imap.Name, trFR, trFR.T("msg.services_mail.imap_uid_stale")},
		{"imap nil", imap.Name, nil, "mail not found under this IMAP UID (deleted or moved?)"},
		{"gmail en", "gmail", trEN, trEN.T("msg.services_mail.remote_id_stale")},
		{"gmail fr", "gmail", trFR, trFR.T("msg.services_mail.remote_id_stale")},
		{"gmail nil", "gmail", nil, "mail not found"},
	}
	for _, tc := range tests {
		got := staleIDDetailFor(tc.provider, tc.tr)
		if got != tc.want || got == "" {
			t.Fatalf("%s: staleIDDetailFor(%q) = %q, want %q", tc.name, tc.provider, got, tc.want)
		}
	}
}

func TestM365ConfirmsNativelyExceptTeamChannels(t *testing.T) {
	for _, chType := range []string{core.ChannelTypeChat1a1, core.ChannelTypeGroupChat, core.ChannelNotes} {
		if !core.ConfirmsNatively(core.ConfirmFacts{
			Action: core.PreflightActionMessage, ChannelType: chType, Text: "Hello.",
			Readable: true, SourceNative: true,
		}) {
			t.Fatalf("m365 %s must confirm natively", chType)
		}
	}
	if core.ConfirmsNatively(core.ConfirmFacts{
		Action: core.PreflightActionMessage, ChannelType: core.ChannelTypeTeam, Text: "Hello.",
		Readable: true, SourceNative: true,
	}) {
		t.Fatal("a team channel confirmation must not be native")
	}
	if !core.ConfirmsNatively(core.ConfirmFacts{
		Action: core.PreflightActionMail, ChannelType: core.ChannelMail, Text: "Hello.",
		Readable: true, MailSourceNative: true,
	}) {
		t.Fatal("m365 mail confirmation must confirm natively")
	}
}

type failingOwnerConnector struct{ core.ConnectorRead }

func (failingOwnerConnector) Owner(context.Context) (core.SourceAccount, error) {
	return core.SourceAccount{}, &core.ConnectorError{Code: core.CodeAuthRequired, Reason: "not connected"}
}

type okOwnerConnector struct{ core.ConnectorRead }

func (okOwnerConnector) Owner(context.Context) (core.SourceAccount, error) {
	return core.SourceAccount{Mail: "owner@example.com", Addresses: []string{"owner@example.com"}}, nil
}

func TestHistoryOwnerOrEmptySwallowsErrors(t *testing.T) {
	if got := historyOwnerOrEmpty(context.Background(), failingOwnerConnector{}); got.Mail != "" || len(got.Addresses) != 0 {
		t.Fatalf("failing owner must return empty SourceAccount, got %+v", got)
	}
	if got := historyOwnerOrEmpty(context.Background(), okOwnerConnector{}); got.Mail != "owner@example.com" {
		t.Fatalf("ok owner = %+v", got)
	}
}

func TestHistoryReportObjectKeyOrder(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	native := nativeRead{rt: runtimeConfig{tr: tr, loc: time.UTC}}
	report := store.HistoryReport{
		Mode:              "a_sec", //nolint:misspell // report value shared with Python
		Days:              90,
		StartISO:          "2026-07-22T00:00:00Z",
		UntilISO:          "2026-10-20T00:00:00Z",
		ChatListError:     "ErreurAuth", //nolint:misspell // Python exception class name shared for parity
		ChatListTruncated: true,
		Stop:              "termine", //nolint:misspell // report value shared with Python
		Finished:          true,
		WriteErrors:       []string{"error"},
		CorrectedSenders:  2,
		ElapsedSec:        0.1,
	}
	got := historyReportObject(native, report).Keys()
	want := []string{
		"mode", "jours", "depuis", "sources", "messages", //nolint:misspell // internal keys shared with Python
		"personnes_a_creer", "destinataires_a_ajouter", "appels_connecteur", "arret", "termine", //nolint:misspell // internal keys shared with Python
		"note", "jusqu_a", "erreur_liste_chats", "liste_chats_tronquee", //nolint:misspell // internal keys shared with Python
		"erreurs_ecriture", "emetteurs_corriges", "duree_s", "fait", //nolint:misspell // internal keys shared with Python
	}
	if !slices.Equal(got, want) {
		t.Fatalf("historyReportObject keys =\n  %v\nwant\n  %v", got, want)
	}
}
