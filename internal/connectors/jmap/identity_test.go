package jmap

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/connectors/contracttest"
	"github.com/human-in-command/visum/internal/core"
)

func settingsWithoutFrom() map[string]string {
	settings := baseTestSettings(false)
	delete(settings, settingFromEmail)
	return settings
}

func TestCollectFailsWhenIdentitiesCannotBeRead(t *testing.T) {
	for name, answer := range map[string]contracttest.Exchange{
		"method error":       jmapErrorExchange("serverFail", "try later", "id0"),
		"no method response": responsesExchange(),
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape(
				sessionExchange(), mailboxExchange(), answer,
			))
			_, err := c.Collect(context.Background(), core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
			var ce *core.ConnectorError
			if !errors.As(err, &ce) || ce.Code != core.CodeExternal {
				t.Fatalf("expected the pass to fail, got %v", err)
			}
		})
	}
}

func TestWildcardIdentityAttributesByDomainAndIsNeverTheSender(t *testing.T) {
	wildcard := map[string]any{"id": "id-any", "name": "Camille Demo", "email": "*@Example.test"}
	concrete := map[string]any{"id": "id-1", "name": "Camille Demo", "email": "camille@example.test"}
	alias := sampleEmail("M1", "T1", "mb-sent", "2026-01-15T09:00:00Z", "From an alias")
	alias.From = []jmapAddress{{Email: "Sales@example.test"}}
	outside := sampleEmail("M2", "T2", "mb-inbox", "2026-01-15T09:10:00Z", "From outside")
	outside.From = []jmapAddress{{Email: "alex@other-example.test"}}
	c, _ := openTestConnector(t, settingsWithoutFrom(), contracttest.NewTape(
		sessionExchange(),
		mailboxExchange(),
		identitiesExchange(wildcard, concrete),
		queryAndGetExchange("s1", []jmapEmail{alias, outside}),
	))
	col, err := c.Collect(context.Background(), core.CollectRequest{Now: core.ToUTCISO(contracttest.Now)})
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(col.Messages) != 2 || !col.Messages[0].FromOwner || col.Messages[1].FromOwner {
		t.Fatalf("unexpected attribution: %+v", col.Messages)
	}
	owner, err := c.Owner(context.Background())
	if err != nil {
		t.Fatalf("Owner: %v", err)
	}
	if owner.Mail != "camille@example.test" || slices.ContainsFunc(owner.Addresses, isWildcardAddress) {
		t.Fatalf("a wildcard was taken as an address: %+v", owner)
	}
}

func TestPickIdentity(t *testing.T) {
	wildcard := jmapIdentity{ID: "id-any", Email: "*@example.test"}
	first := jmapIdentity{ID: "id-1", Email: "first@example.test"}
	second := jmapIdentity{ID: "id-2", Email: "second@example.test"}
	for _, c := range []struct {
		name       string
		identities []jmapIdentity
		sender     string
		want       string
	}{
		{"exact match before the wildcard", []jmapIdentity{wildcard, first, second}, "second@example.test", "id-2"},
		{"wildcard of the sender domain", []jmapIdentity{first, wildcard}, "alias@example.test", "id-any"},
		{"concrete identity by default", []jmapIdentity{wildcard, first}, "", "id-1"},
		{"wildcard of another domain", []jmapIdentity{wildcard}, "camille@other.test", ""},
		{"wildcard without a sender", []jmapIdentity{wildcard}, "", ""},
	} {
		if got := pickIdentity(c.identities, c.sender); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestWildcardFromSettingIsRefused(t *testing.T) {
	c, _ := openTestConnector(t, baseTestSettings(false), contracttest.NewTape())
	c.env.Secrets = contracttest.Secrets{Name: `{"` + settingToken + `":"` + testToken + `","` + settingFromEmail + `":"*@example.test"}`}
	rights, err := c.Rights(context.Background())
	if err != nil || rights.Valid {
		t.Fatalf("expected the wildcard sender to be refused, got %+v, %v", rights, err)
	}
}

func TestRequireOwnerAddressesMentionsFromEmailWhenNoIdentity(t *testing.T) {
	sess := jsonEx(http.MethodGet, testSessionURL, false, map[string]any{
		"capabilities": map[string]any{urnCore: map[string]any{}, urnMail: map[string]any{}, urnSubmission: map[string]any{}},
		"primaryAccounts": map[string]string{
			urnMail:       "acc-1",
			urnSubmission: "acc-1",
		},
		"username":    "camille",
		"apiUrl":      testAPIURL,
		"downloadUrl": testDownload,
		"uploadUrl":   testUpload,
	})
	c, _ := openTestConnector(t, settingsWithoutFrom(), contracttest.NewTape(
		sess,
		identitiesExchange(),
	))
	_, err := c.requireOwnerAddresses(context.Background())
	var ce *core.ConnectorError
	if !errors.As(err, &ce) || ce.Code != core.CodeExternal || !strings.Contains(ce.Reason, "FROM_EMAIL") {
		t.Fatalf("expected ConnectorError mentioning FROM_EMAIL, got %v", err)
	}
}
