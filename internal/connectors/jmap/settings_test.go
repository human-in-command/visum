package jmap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestSettingsLoadAndRedaction(t *testing.T) {
	raw, err := json.Marshal(map[string]string{
		"  jmap_token ":    "secret-jmap-token-value",
		"JMAP_SESSION_URL": "http://127.0.0.1:8080/jmap/session",
		"from_email":       "Camille.Demo@Example.Test",
		"ENVOI":            "direct",
	})
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	c, err := Open(connectors.Environment{
		Config:    contracttest.NoConfig{},
		Secrets:   contracttest.Secrets{Name: string(raw)},
		Clock:     contracttest.Clock{},
		Transport: contracttest.NewTape(),
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	jc := c.(*Connector)
	if jc.settings.sessionURL != "http://127.0.0.1:8080/jmap/session" {
		t.Fatalf("unexpected sessionURL: %s", jc.settings.sessionURL)
	}
	if jc.settings.fromEmail != "camille.demo@example.test" {
		t.Fatalf("unexpected fromEmail: %s", jc.settings.fromEmail)
	}
	if !jc.settings.directSend {
		t.Fatalf("expected directSend=true")
	}
	draftOnly, err := jc.DraftOnly(context.Background())
	if err != nil || draftOnly {
		t.Fatalf("DraftOnly = %t, %v; want false, nil", draftOnly, err)
	}

	for _, formatted := range []string{
		jc.String(),
		jc.GoString(),
		fmt.Sprintf("%v", jc),
		fmt.Sprintf("%#v", jc),
		jc.settings.String(),
		jc.settings.GoString(),
		fmt.Sprintf("%v", jc.settings),
	} {
		if formatted == "" || formatted == "secret-jmap-token-value" {
			t.Fatalf("unexpected formatted output: %q", formatted)
		}
	}
}

func TestSettingsValidationErrors(t *testing.T) {
	cases := []struct {
		name     string
		settings map[string]string
	}{
		{
			name:     "missing token",
			settings: map[string]string{},
		},
		{
			name: "plain http remote host",
			settings: map[string]string{
				settingToken:      "tok",
				settingSessionURL: "http://mail.example.test/jmap/session",
			},
		},
		{
			name: "invalid scheme",
			settings: map[string]string{
				settingToken:      "tok",
				settingSessionURL: "ftp://mail.example.test/jmap/session",
			},
		},
		{
			name: "invalid from email",
			settings: map[string]string{
				settingToken:     "tok",
				settingFromEmail: "not-an-email",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(tc.settings)
			_, err := Open(connectors.Environment{
				Config:    contracttest.NoConfig{},
				Secrets:   contracttest.Secrets{Name: string(raw)},
				Clock:     contracttest.Clock{},
				Transport: contracttest.NewTape(),
			})
			var ce *core.ConnectorError
			if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired {
				t.Fatalf("expected CodeAuthRequired, got %v", err)
			}
		})
	}
}

func TestRightsWithoutNetworkCall(t *testing.T) {
	raw, _ := json.Marshal(map[string]string{
		settingToken: "tok",
	})
	c, err := Open(connectors.Environment{
		Config:    contracttest.NoConfig{},
		Secrets:   contracttest.Secrets{Name: string(raw)},
		Clock:     contracttest.Clock{},
		Transport: contracttest.NewTape(),
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	rights, err := c.Rights(context.Background())
	if err != nil {
		t.Fatalf("Rights: %v", err)
	}
	if !rights.Valid || len(rights.Scopes) != 2 {
		t.Fatalf("unexpected rights: %+v", rights)
	}
	draftOnly, err := c.(core.ConnectorSendMode).DraftOnly(context.Background())
	if err != nil || !draftOnly {
		t.Fatalf("expected DraftOnly=true by default, got %t, %v", draftOnly, err)
	}
}
