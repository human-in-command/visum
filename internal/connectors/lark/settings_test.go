package lark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors"
	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func TestSettingsDomainsRedirectsAndRedaction(t *testing.T) {
	registry := connectors.NewRegistry()
	if err := Register(registry, nil); err != nil {
		t.Fatalf("register lark: %v", err)
	}
	encoded, _ := json.Marshal(map[string]string{
		" client_id ":       testClientID,
		"client_secret":     testClientSecret,
		"lark_domain":       "feishu",
		"lark_redirect_uri": "http://localhost:9001/cb",
	})
	token := storedToken(0)
	conn, err := registry.Open(Name, connectors.Environment{
		Secrets:   contracttest.Secrets{Name: string(encoded)},
		Tokens:    contracttest.NewTokens(Name, token),
		Clock:     contracttest.Clock{},
		Transport: contracttest.NewTape(),
	})
	if err != nil {
		t.Fatalf("open feishu connector: %v", err)
	}
	if gaps := connectors.DeclarationGaps(Name, conn); len(gaps) != 0 {
		t.Fatalf("declaration gaps: %v", gaps)
	}
	caps := conn.Capabilities()
	if caps.Source != "lark" || caps.Label != "Lark (Feishu)" || caps.RefPrefix != "lk" ||
		caps.MaxTextRunes != 4096 || !caps.CanRead || !caps.CanWrite || !caps.CanSend ||
		!caps.SupportsPreflight || !caps.SupportsAttachments || !caps.Chats ||
		!caps.MentionsOwner || !caps.RoutesByChannel || !caps.PlainTextOnly ||
		caps.SocialNetwork || caps.Drafts || caps.ChatImages {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	if _, isOpener := conn.(core.ConnectorChatOpener); isOpener {
		t.Fatal("ConnectorChatOpener must not be implemented in Lot 1")
	}

	lk := conn.(*Connector)
	if lk.settings.apiBase != feishuAPIBase || lk.settings.authBase != feishuAuth ||
		lk.settings.redirectURI != "http://localhost:9001/cb" || lk.settings.redirectListenAddr != "localhost:9001" {
		t.Fatalf("unexpected feishu settings resolution")
	}
	if draftOnly, err := lk.DraftOnly(context.Background()); err != nil || !draftOnly {
		t.Fatalf("expected DraftOnly=true when ENVOI absent, got %t %v", draftOnly, err)
	}

	for _, rendered := range []string{
		fmt.Sprint(lk),
		fmt.Sprintf("%v", lk),
		fmt.Sprintf("%+v", lk),
		fmt.Sprintf("%#v", lk),
		fmt.Sprintf("%+v", *lk),
		fmt.Sprintf("%#v", *lk),
		fmt.Sprintf("%v", lk.settings),
		fmt.Sprintf("%+v", lk.settings),
		fmt.Sprintf("%#v", lk.settings),
	} {
		for _, secret := range []string{testClientID, testClientSecret} {
			if strings.Contains(rendered, secret) {
				t.Fatalf("secret %q leaked into %q", secret, rendered)
			}
		}
	}
	if rawJSON, err := json.Marshal(lk); err != nil || strings.Contains(string(rawJSON), testClientSecret) {
		t.Fatalf("json.Marshal leaked or failed: %v %s", err, rawJSON)
	}
	if rawSettings, err := lk.settings.MarshalText(); err != nil || strings.Contains(string(rawSettings), testClientSecret) {
		t.Fatalf("MarshalText leaked or failed: %v %s", err, rawSettings)
	}
}

func TestSettingsValidationRejectsInvalidValues(t *testing.T) {
	openRaw := func(m map[string]string) error {
		encoded, _ := json.Marshal(m)
		_, err := Open(connectors.Environment{
			Secrets:   contracttest.Secrets{Name: string(encoded)},
			Tokens:    &contracttest.Tokens{},
			Clock:     contracttest.Clock{},
			Transport: contracttest.NewTape(),
		})
		return err
	}

	cases := []struct {
		name     string
		settings map[string]string
	}{
		{"missing client id", map[string]string{settingClientSecret: testClientSecret}},
		{"missing client secret", map[string]string{settingClientID: testClientID}},
		{"arbitrary domain url", map[string]string{
			settingClientID: testClientID, settingClientSecret: testClientSecret,
			settingDomain: "https://evil.example.com",
		}},
		{"unknown domain", map[string]string{
			settingClientID: testClientID, settingClientSecret: testClientSecret,
			settingDomain: "custom",
		}},
		{"non-loopback redirect", map[string]string{
			settingClientID: testClientID, settingClientSecret: testClientSecret,
			settingRedirectURI: "http://example.com:8789/callback",
		}},
		{"https redirect", map[string]string{
			settingClientID: testClientID, settingClientSecret: testClientSecret,
			settingRedirectURI: "https://127.0.0.1:8789/callback",
		}},
		{"redirect without port", map[string]string{
			settingClientID: testClientID, settingClientSecret: testClientSecret,
			settingRedirectURI: "http://127.0.0.1/callback",
		}},
		{"redirect with userinfo", map[string]string{
			settingClientID: testClientID, settingClientSecret: testClientSecret,
			settingRedirectURI: "http://user:pass@127.0.0.1:8789/callback",
		}},
		{"redirect with traversal", map[string]string{
			settingClientID: testClientID, settingClientSecret: testClientSecret,
			settingRedirectURI: "http://127.0.0.1:8789/../cb",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := openRaw(tc.settings)
			var ce *core.ConnectorError
			if !errors.As(err, &ce) || ce.Code != core.CodeAuthRequired {
				t.Fatalf("expected CodeAuthRequired, got %v", err)
			}
			if strings.Contains(ce.Reason, testClientSecret) {
				t.Fatalf("secret leaked in error: %s", ce.Reason)
			}
		})
	}
}

func TestPlannedCallsAndUnsupportedMail(t *testing.T) {
	token := storedToken(0)
	c, _ := openTestConnector(t, baseSettings(), &token, nil)

	calls, ok := c.PlannedCalls(core.ChatTarget{Ref: "lk:oc_chat_p2p_1"})
	if !ok || calls.Kind != core.ValueList || len(calls.List) != 1 {
		t.Fatalf("unexpected planned calls: ok=%t val=%+v", ok, calls)
	}
	if _, ok := c.PlannedCalls(core.ChatTarget{Ref: "wa:33600000001@s.whatsapp.net"}); ok {
		t.Fatal("expected non-lark target to return ok=false")
	}
	if _, ok := c.PlannedCalls(core.ChatTarget{Ref: "lk:bad/id"}); ok {
		t.Fatal("expected invalid chat id to return ok=false")
	}

	if _, err := c.ReadMail(context.Background(), "mail-1"); err == nil {
		t.Fatal("expected ReadMail to refuse")
	}
	rights, err := c.Rights(context.Background())
	if err != nil {
		t.Fatalf("Rights failed: %v", err)
	}
	if !rights.Valid {
		t.Fatalf("expected valid rights with refresh token, got %+v", rights)
	}

	cNoTok, _ := openTestConnector(t, baseSettings(), nil, nil)
	noRights, err := cNoTok.Rights(context.Background())
	if err != nil || noRights.Valid || noRights.Problem == "" {
		t.Fatalf("expected invalid rights without token, got %+v %v", noRights, err)
	}
}
