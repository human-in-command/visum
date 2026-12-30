package imap

import (
	"context"
	"encoding/json"
	"errors"
	"net"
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

func TestClearIMAPGoesToLocalOrPrivateHostsOnly(t *testing.T) {
	for _, c := range []struct {
		host   string
		dialed bool
	}{{"127.0.0.1", true}, {"::1", true}, {"100.64.0.1", true}, {"mail.example.com", false}} {
		dialed := false
		opts := adapterOptions{stats: &callStats{}, dial: func(context.Context, string, string) (net.Conn, error) {
			dialed = true
			return nil, errors.New("no server")
		}}
		cfg := config{imapHost: c.host, imapPort: 143, imapTLS: tlsModePlain}
		_, err := openIMAP(context.Background(), cfg, opts, cutTranslator(t))
		if err == nil || dialed != c.dialed {
			t.Errorf("%s: dialed=%v err=%v", c.host, dialed, err)
		}
		var ce *core.ConnectorError
		if !c.dialed && (!errors.As(err, &ce) || ce.Code != core.CodeConfigInvalid) {
			t.Errorf("%s: unexpected error %v", c.host, err)
		}
	}
}
