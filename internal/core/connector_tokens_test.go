package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestConnectorTokenIsRedactedUnderEveryVerb(t *testing.T) {
	token := ConnectorToken{Access: "synthetic-access-token", Refresh: "synthetic-refresh-token", Scope: "Mail.Read"}
	encoded, err := json.Marshal(map[string]any{"token": token, "pointer": &token})
	if err != nil {
		t.Fatal(err)
	}
	shown := string(encoded) + token.String() + token.GoString()
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%d", "%x"} {
		shown += fmt.Sprintf(verb, token) + fmt.Sprintf(verb, &token) + fmt.Sprintf(verb, []ConnectorToken{token})
	}
	for _, secret := range []string{token.Access, token.Refresh, fmt.Sprintf("%x", token.Access)} {
		if strings.Contains(shown, secret) {
			t.Errorf("a rendering shows %q", secret)
		}
	}
}

func TestConnectorTokenExpiry(t *testing.T) {
	now := time.Date(2026, time.January, 15, 9, 30, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		token           ConnectorToken
		expired, usable bool
	}{
		"far from its end":         {ConnectorToken{Access: "a", ExpiresAt: now.Add(time.Hour)}, false, true},
		"just before the margin":   {ConnectorToken{Access: "a", ExpiresAt: now.Add(TokenRenewalMargin + time.Second)}, false, true},
		"at the margin":            {ConnectorToken{Access: "a", ExpiresAt: now.Add(TokenRenewalMargin)}, true, false},
		"past its end":             {ConnectorToken{Access: "a", ExpiresAt: now.Add(-time.Hour)}, true, false},
		"without a known end":      {ConnectorToken{Access: "a"}, true, false},
		"without any access token": {ConnectorToken{ExpiresAt: now.Add(time.Hour)}, false, false},
	} {
		if c.token.Expired(now) != c.expired || c.token.Usable(now) != c.usable {
			t.Errorf("%s: expired=%t usable=%t", name, c.token.Expired(now), c.token.Usable(now))
		}
	}
}

func TestShortScopes(t *testing.T) {
	got := ShortScopes("openid https://graph.microsoft.com/Mail.Read  Chat.Read Mail.Read")
	if want := []string{"Chat.Read", "Mail.Read", "openid"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if none := ShortScopes(""); none == nil || len(none) != 0 {
		t.Errorf("no scope is an empty list, got %#v", none)
	}
}

func TestTokenRefusalText(t *testing.T) {
	tr, err := NewTranslator("en")
	if err != nil {
		t.Fatal(err)
	}
	for _, unknown := range []string{"", "not a date"} {
		if got := TokenRefusalText(unknown, "m365", "", time.UTC, tr); got != "" {
			t.Errorf("%q: got %q", unknown, got)
		}
	}
	got := TokenRefusalText("2026-01-15T09:30:00Z", "m365", "", time.UTC, tr)
	if !strings.Contains(got, "2026-01-15T09:30+00:00") || !strings.Contains(got, "--connector m365") {
		t.Errorf("got %q", got)
	}
	if got := TokenRefusalText("2026-01-15T09:30:00Z", "gmail", "perso", time.UTC, tr); !strings.Contains(got, "--account perso") {
		t.Errorf("got %q", got)
	}
}

func TestFinalTokenRefusals(t *testing.T) {
	for code, final := range map[string]bool{"invalid_grant": true, "interaction_required": true,
		"temporarily_unavailable": false, "invalid_client": false, "": false} {
		if IsFinalTokenRefusal(code) != final {
			t.Errorf("%q: final=%t", code, !final)
		}
	}
}
