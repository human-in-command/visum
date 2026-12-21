// Pure tests of the live IMAP connection check, against the in-memory mail server.

package imap

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestConnectionCheck(t *testing.T) {
	cases := []struct {
		name   string
		folder string
		code   string
		want   string
	}{
		{name: "connected", folder: "INBOX", want: `{"connecte":true,"compte":"owner@company.example",` +
			`"serveur_imap":"imap.example.test:993","serveur_smtp":"smtp.example.test:465",` +
			`"envoi":"brouillon","droits":{}}`},
		{name: "folder not found", folder: "Absent", code: core.CodeExternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := seedFakeServer(t)
			settings := baseIMAPSettings("brouillon")
			settings["IMAP_FOLDER"] = tc.folder
			encoded, err := json.Marshal(settings)
			if err != nil {
				t.Fatalf("marshal settings: %v", err)
			}
			conn, err := NewFactory(WithDialer(srv.dial), WithTLSConfig(srv.tlsConfigFor), WithTimeout(3*time.Second))(
				connectors.Environment{Secrets: contracttest.Secrets{Name: string(encoded)}, Clock: contracttest.Clock{}})
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			probe, ok := conn.(core.ConnectorConnectionProbe)
			if !ok {
				t.Fatal("the adapter has no connection check")
			}
			got, err := probe.ConnectionCheck(context.Background(), false, core.NewOrderedObject())
			if srv.effects() != 0 {
				t.Error("the check wrote to the mailbox")
			}
			if tc.code != "" {
				var failure *core.ConnectorError
				if !errors.As(err, &failure) || failure.Code != tc.code {
					t.Fatalf("error = %v, want code %s", err, tc.code)
				}
				return
			}
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			raw, err := json.Marshal(got)
			if err != nil || string(raw) != tc.want {
				t.Errorf("answer = %s (%v), want %s", raw, err, tc.want)
			}
		})
	}
}
