package caldav

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

const testPassword = "synthetic-caldav-password-123456"

func baseTestSettings(direct bool) map[string]string {
	m := map[string]string{
		settingURL:      "https://dav.example.test/calendars/camille/",
		settingUser:     "camille",
		settingPassword: testPassword,
		settingEmail:    "camille.demo@example.test",
	}
	if direct {
		m[settingSend] = "direct"
	}
	return m
}

func openTestConnector(t testing.TB, settingsMap map[string]string, transport http.RoundTripper) *Connector {
	t.Helper()
	raw, err := json.Marshal(settingsMap)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	c, err := Open(connectors.Environment{
		Config:    contracttest.NoConfig{},
		Secrets:   contracttest.Secrets{Name: string(raw)},
		Clock:     contracttest.Clock{},
		Transport: transport,
		Sleep:     func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return c.(*Connector)
}

func TestSettingsMissingRequired(t *testing.T) {
	raw, _ := json.Marshal(map[string]string{settingUser: "camille"})
	_, err := Open(connectors.Environment{
		Config:    contracttest.NoConfig{},
		Secrets:   contracttest.Secrets{Name: string(raw)},
		Clock:     contracttest.Clock{},
		Transport: contracttest.NewTape(),
	})
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired {
		t.Fatalf("got %v, want CodeAuthRequired", err)
	}
}

func TestSettingsURLValidation(t *testing.T) {
	cases := []struct {
		name string
		url  string
		ok   bool
	}{
		{"https public", "https://dav.example.test/cal/", true},
		{"http localhost", "http://localhost:5232/camille/", true},
		{"http loopback", "http://127.0.0.1:5232/camille/", true},
		{"http ipv6 loopback", "http://[::1]:5232/camille/", true},
		{"http cgnat", "http://100.64.0.1:5232/camille/", true},
		{"http public refused", "http://dav.example.test/cal/", false},
		{"embedded creds refused", "https://user:pass@dav.example.test/cal/", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := baseTestSettings(false)
			cfg[settingURL] = tc.url
			raw, _ := json.Marshal(cfg)
			_, err := Open(connectors.Environment{
				Config:    contracttest.NoConfig{},
				Secrets:   contracttest.Secrets{Name: string(raw)},
				Clock:     contracttest.Clock{},
				Transport: contracttest.NewTape(),
			})
			if tc.ok && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("expected error for %s", tc.url)
			}
		})
	}
}

func TestSettingsAndConnectorRedactSecrets(t *testing.T) {
	c := openTestConnector(t, baseTestSettings(true), contracttest.NewTape())
	checks := []string{
		fmt.Sprintf("%v", c),
		fmt.Sprintf("%+v", c),
		fmt.Sprintf("%#v", c),
		fmt.Sprintf("%v", c.settings),
		fmt.Sprintf("%+v", c.settings),
		fmt.Sprintf("%#v", c.settings),
	}
	rawJSON, _ := json.Marshal(c.settings)
	checks = append(checks, string(rawJSON))
	for _, out := range checks {
		if strings.Contains(out, testPassword) {
			t.Fatalf("secret leaked in %q", out)
		}
	}
}

func TestRightsAndOwnerOffline(t *testing.T) {
	c := openTestConnector(t, baseTestSettings(false), contracttest.NewTape())
	rights, err := c.Rights(context.Background())
	if err != nil || !rights.Valid || len(rights.Scopes) != 1 || rights.Scopes[0] != "caldav:read" {
		t.Fatalf("got rights=%+v err=%v", rights, err)
	}
	draftOnly, err := c.DraftOnly(context.Background())
	if err != nil || !draftOnly {
		t.Fatalf("got draftOnly=%v err=%v", draftOnly, err)
	}
	owner, err := c.Owner(context.Background())
	if err != nil || owner.Mail != "camille.demo@example.test" || owner.AccountID != "camille" {
		t.Fatalf("got owner=%+v err=%v", owner, err)
	}

	cDirect := openTestConnector(t, baseTestSettings(true), contracttest.NewTape())
	rightsDirect, err := cDirect.Rights(context.Background())
	if err != nil || len(rightsDirect.Scopes) != 2 {
		t.Fatalf("got direct rights=%+v err=%v", rightsDirect, err)
	}
}
