package bluesky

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

const (
	testBaseURL     = "https://pds.example.test"
	testDelegated   = "https://personal-pds.example.test"
	testHandle      = "camille.example.test"
	testAppPassword = "synthetic-app-password-xxxx"
	testOwnerDID    = "did:plc:owner111"
	testPeerDID     = "did:plc:peer222"
	testAccessJWT   = "synthetic-access-jwt-token"
	testRefreshJWT  = "synthetic-refresh-jwt-token"
)

func openTestConnector(
	t testing.TB,
	settingsMap map[string]string,
	transport http.RoundTripper,
) (*Connector, error) {
	t.Helper()
	encoded, err := json.Marshal(settingsMap)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	if transport == nil {
		transport = contracttest.NewTape()
	}
	conn, err := Open(connectors.Environment{
		Config:    contracttest.NoConfig{},
		Secrets:   contracttest.Secrets{Name: string(encoded)},
		Clock:     contracttest.Clock{},
		Transport: transport,
		Sleep:     func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	})
	if err != nil {
		return nil, err
	}
	return conn.(*Connector), nil
}

func TestLoadSettingsAndURLValidation(t *testing.T) {
	t.Run("missing required keys", func(t *testing.T) {
		_, err := openTestConnector(t, map[string]string{}, nil)
		if err == nil {
			t.Fatal("expected error for missing settings")
		}
		var ce *core.ConnectorError
		if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired {
			t.Fatalf("expected CodeAuthRequired, got %+v", err)
		}
		if !strings.Contains(ce.Reason, settingHandle) || !strings.Contains(ce.Reason, settingAppPassword) {
			t.Fatalf("expected missing keys in reason, got %q", ce.Reason)
		}
	})

	t.Run("default and allowed pds urls", func(t *testing.T) {
		defConn, err := openTestConnector(t, map[string]string{
			"bluesky_handle":       testHandle,
			"bluesky_app_password": testAppPassword,
		}, nil)
		if err != nil {
			t.Fatalf("default url failed: %v", err)
		}
		if defConn.settings.pdsURL != DefaultPDSURL {
			t.Fatalf("got %q, want %q", defConn.settings.pdsURL, DefaultPDSURL)
		}

		cases := []struct {
			raw  string
			want string
		}{
			{"https://pds.example.test/", "https://pds.example.test"},
			{"https://pds.example.test/xrpc/", "https://pds.example.test"},
			{"https://pds.example.test/subpath/xrpc", "https://pds.example.test/subpath"},
			{"http://localhost:2583", "http://localhost:2583"},
			{"http://127.0.0.1:2583/", "http://127.0.0.1:2583"},
			{"http://[::1]:2583", "http://[::1]:2583"},
			{"http://100.64.0.1:2583", "http://100.64.0.1:2583"},
		}
		for _, tc := range cases {
			c, err := openTestConnector(t, map[string]string{
				settingHandle:      testHandle,
				settingAppPassword: testAppPassword,
				settingPDSURL:      tc.raw,
			}, nil)
			if err != nil {
				t.Fatalf("url %q failed: %v", tc.raw, err)
			}
			if c.settings.pdsURL != tc.want {
				t.Fatalf("url %q: got %q, want %q", tc.raw, c.settings.pdsURL, tc.want)
			}
		}
	})

	t.Run("rejected urls", func(t *testing.T) {
		cases := []string{
			"http://pds.example.test",
			"https://user:pass@pds.example.test",
			"https://pds.example.test?token=abc",
			"https://pds.example.test#frag",
			"ftp://pds.example.test",
			"not-a-url",
		}
		for _, raw := range cases {
			_, err := openTestConnector(t, map[string]string{
				settingHandle:      testHandle,
				settingAppPassword: testAppPassword,
				settingPDSURL:      raw,
			}, nil)
			if err == nil {
				t.Fatalf("expected error for url %q", raw)
			}
			var ce *core.ConnectorError
			if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired {
				t.Fatalf("url %q: expected CodeAuthRequired, got %+v", raw, err)
			}
		}
	})
}

func TestSecretRedactionRightsAndCapabilities(t *testing.T) {
	c, err := openTestConnector(t, map[string]string{
		settingHandle:      testHandle,
		settingAppPassword: testAppPassword,
		settingPDSURL:      testBaseURL,
		settingSendMode:    directSendValue,
	}, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	sess := sessionState{
		did:        testOwnerDID,
		handle:     testHandle,
		pdsURL:     testBaseURL,
		accessJwt:  testAccessJWT,
		refreshJwt: testRefreshJWT,
	}
	for _, rendered := range []string{
		fmt.Sprintf("%v", c),
		fmt.Sprintf("%+v", c),
		fmt.Sprintf("%#v", c),
		fmt.Sprintf("%v", c.settings),
		fmt.Sprintf("%+v", c.settings),
		fmt.Sprintf("%#v", c.settings),
		fmt.Sprintf("%v", sess),
		fmt.Sprintf("%+v", sess),
		fmt.Sprintf("%#v", sess),
	} {
		for _, secret := range []string{testAppPassword, testAccessJWT, testRefreshJWT} {
			if strings.Contains(rendered, secret) {
				t.Fatalf("secret leaked in %q", rendered)
			}
		}
	}
	for _, val := range []any{c.settings, sess} {
		rawJSON, err := json.Marshal(val)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		for _, secret := range []string{testAppPassword, testAccessJWT, testRefreshJWT} {
			if strings.Contains(string(rawJSON), secret) {
				t.Fatalf("secret leaked in JSON: %s", rawJSON)
			}
		}
	}

	caps := c.Capabilities()
	if !caps.SocialNetwork || !caps.Chats || !caps.PlainTextOnly || caps.MaxTextRunes != MaxTextRunes || caps.RefPrefix != RefPrefix {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}

	rights, err := c.Rights(context.Background())
	if err != nil || !rights.Valid || len(rights.Scopes) != 2 {
		t.Fatalf("unexpected rights: %+v, err=%v", rights, err)
	}
	draftOnly, err := c.DraftOnly(context.Background())
	if err != nil || draftOnly {
		t.Fatalf("expected DraftOnly=false, got %v, err=%v", draftOnly, err)
	}
}
