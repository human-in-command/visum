package mattermost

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
	testBaseURL = "https://chat.example.test"
	testToken   = "synthetic-mattermost-pat-token"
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
		if !strings.Contains(ce.Reason, settingURL) || !strings.Contains(ce.Reason, settingToken) {
			t.Fatalf("expected missing keys in reason, got %q", ce.Reason)
		}
	})

	t.Run("allowed urls and api v4 suffix stripping", func(t *testing.T) {
		cases := []struct {
			raw  string
			want string
		}{
			{"https://chat.example.test/", "https://chat.example.test"},
			{"https://chat.example.test/api/v4/", "https://chat.example.test"},
			{"https://chat.example.test/subpath/api/v4", "https://chat.example.test/subpath"},
			{"http://localhost:8065", "http://localhost:8065"},
			{"http://127.0.0.1:8065/", "http://127.0.0.1:8065"},
			{"http://[::1]:8065", "http://[::1]:8065"},
			{"http://100.64.0.1:8065", "http://100.64.0.1:8065"},
		}
		for _, tc := range cases {
			c, err := openTestConnector(t, map[string]string{
				"mattermost_url":   tc.raw,
				"mattermost_token": testToken,
			}, nil)
			if err != nil {
				t.Fatalf("url %q failed: %v", tc.raw, err)
			}
			if c.settings.baseURL != tc.want {
				t.Fatalf("url %q: got %q, want %q", tc.raw, c.settings.baseURL, tc.want)
			}
		}
	})

	t.Run("rejected urls", func(t *testing.T) {
		cases := []string{
			"http://chat.example.test",
			"https://user:pass@chat.example.test",
			"https://chat.example.test?token=abc",
			"https://chat.example.test#frag",
			"ftp://chat.example.test",
			"not-a-url",
		}
		for _, raw := range cases {
			_, err := openTestConnector(t, map[string]string{
				settingURL:   raw,
				settingToken: testToken,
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

func TestSecretRedactionAndRights(t *testing.T) {
	c, err := openTestConnector(t, map[string]string{
		settingURL:      testBaseURL,
		settingToken:    testToken,
		settingSendMode: "direct",
	}, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	for _, rendered := range []string{
		fmt.Sprintf("%v", c),
		fmt.Sprintf("%+v", c),
		fmt.Sprintf("%#v", c),
		fmt.Sprintf("%v", c.settings),
		fmt.Sprintf("%+v", c.settings),
		fmt.Sprintf("%#v", c.settings),
	} {
		if strings.Contains(rendered, testToken) {
			t.Fatalf("secret leaked in %q", rendered)
		}
	}
	rawJSON, err := json.Marshal(c.settings)
	if err != nil {
		t.Fatalf("marshal settings: %v", err)
	}
	if strings.Contains(string(rawJSON), testToken) {
		t.Fatalf("secret leaked in JSON: %s", rawJSON)
	}

	rights, err := c.Rights(context.Background())
	if err != nil || !rights.Valid || len(rights.Scopes) != 2 {
		t.Fatalf("unexpected rights: %+v, err=%v", rights, err)
	}
	draftOnly, err := c.DraftOnly(context.Background())
	if err != nil || draftOnly {
		t.Fatalf("expected direct send, draftOnly=%v err=%v", draftOnly, err)
	}
}
