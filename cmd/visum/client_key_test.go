// Pure unit tests of the client-key command declarations and answers (#672): argument parsing
// against the declared leaves, and the JSON shapes of create, list and revoke — the plain key
// appears only in create, the hash never appears anywhere. No SQLite database is opened.
package main

import (
	"strings"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

// parseClientKeyLeaf reads the tokens of one client-key leaf against its declaration.
func parseClientKeyLeaf(t *testing.T, verb string, tokens ...string) leafValues {
	t.Helper()
	g := groupDeclOf("client-key")
	decl, known := g.verbs[verb]
	if !known {
		t.Fatalf("unknown verb %q", verb)
	}
	parsed := parseCommandArgs(tokens, globalOpts{}, decl.decl)
	parsed.checkRequired(decl.decl)
	return parsed
}

func TestClientKeyGroupDeclaresItsVerbs(t *testing.T) {
	g := groupDeclOf("client-key")
	if g.object != "client-key" {
		t.Errorf("object: %q", g.object)
	}
	if strings.Join(g.order, ", ") != "can, caps, create, list, revoke, role, scope, subscribe, unsubscribe, wake" {
		t.Errorf("verbs: %v", g.order)
	}
	for _, verb := range g.order {
		if g.verbs[verb].internal == "" || g.verbs[verb].native == nil {
			t.Errorf("verb %s is half-declared", verb)
		}
	}
}

func TestClientKeyCreateArgumentParsing(t *testing.T) {
	parsed := parseClientKeyLeaf(t, "create", "--label", "laptop", "--role", "reader")
	if parsed.errReason != "" || parsed.missingOpt != "" || len(parsed.unknown) != 0 {
		t.Fatalf("create --label laptop: %+v", parsed)
	}
	if got := parsed.text("libelle"); got != "laptop" { //nolint:misspell // internal dest name
		t.Errorf("label: %q", got)
	}
	if got := parsed.choice("role"); got != core.RoleReader {
		t.Errorf("role: %q", got)
	}
	parsed = parseClientKeyLeaf(t, "create")
	if parsed.errReason != "the following arguments are required: --label, --role" {
		t.Errorf("missing label: %q", parsed.errReason)
	}
	parsed = parseClientKeyLeaf(t, "create", "--label")
	if parsed.missingOpt != "--label" {
		t.Errorf("label without value: %q", parsed.missingOpt)
	}
	parsed = parseClientKeyLeaf(t, "create", "--label", "laptop", "--role", "owner", "extra")
	if strings.Join(parsed.unknown, ",") != "extra" {
		t.Errorf("extra positional: %v", parsed.unknown)
	}
	parsed = parseClientKeyLeaf(t, "create", "--label", "laptop", "--role", "root")
	if !strings.Contains(parsed.errReason, "invalid value 'root'") {
		t.Errorf("a role outside the list: %q", parsed.errReason)
	}
}

func TestClientKeyListArgumentParsing(t *testing.T) {
	parsed := parseClientKeyLeaf(t, "list")
	if parsed.errReason != "" || len(parsed.unknown) != 0 {
		t.Fatalf("list: %+v", parsed)
	}
	parsed = parseClientKeyLeaf(t, "list", "extra")
	if strings.Join(parsed.unknown, ",") != "extra" {
		t.Errorf("extra positional: %v", parsed.unknown)
	}
}

func TestClientKeyRevokeArgumentParsing(t *testing.T) {
	parsed := parseClientKeyLeaf(t, "revoke", "7")
	if parsed.errReason != "" || parsed.pos(0) != "7" || parsed.posInt(0) != 7 {
		t.Fatalf("revoke 7: %+v", parsed)
	}
	parsed = parseClientKeyLeaf(t, "revoke")
	if parsed.errReason != "the following arguments are required: id" {
		t.Errorf("missing id: %q", parsed.errReason)
	}
	parsed = parseClientKeyLeaf(t, "revoke", "seven")
	if parsed.errReason != "argument id: invalid int value: 'seven'" {
		t.Errorf("invalid id: %q", parsed.errReason)
	}
}

func TestClientKeyAnswerShapes(t *testing.T) {
	loc := time.UTC
	tr, _ := core.NewTranslator(core.DefaultLanguage)
	created := "2026-12-21T20:00:00Z"
	revoked := "2026-12-21T21:00:00Z"
	rec := store.ClientKeyRecord{ID: 3, Label: "laptop", Prefix: "AbCd1234", Role: core.RoleDrafter, CreatedAt: created}
	revokedRec := rec
	revokedRec.RevokedAt = &revoked
	jsonOf := func(v core.Value) string {
		t.Helper()
		text, err := core.EncodeJSON(core.Translate(v, tr), true)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		return text
	}

	create := jsonOf(clientKeyCreateData(rec, "vk_AbCd1234xxxx", nil, loc, tr))
	for _, want := range []string{`"id": 3`, `"label": "laptop"`, `"prefix": "AbCd1234"`,
		`"key": "vk_AbCd1234xxxx"`, `"role": "drafter"`, `"created_at"`, `"note"`, `"unrestricted": true`} {
		if !strings.Contains(create, want) {
			t.Errorf("create must hold %s: %s", want, create)
		}
	}
	if strings.Contains(create, "key_hash") {
		t.Errorf("create shape: %s", create)
	}

	spaceID, accountID := int64(2), int64(5)
	reaches := map[int64][]store.ClientKeyReachRow{3: {
		{SpaceID: &spaceID, SpaceSlug: "pro"}, {AccountID: &accountID, AccountSlug: "work-mail"},
	}}
	list := jsonOf(clientKeyListData([]store.ClientKeyRecord{rec, revokedRec}, reaches,
		map[int64][]store.WakeSubscriptionRow{3: {
			{WakeupSubscription: core.WakeupSubscription{KeyID: 3, Axis: core.SubscriptionTopic, TargetID: 9}, Name: "boiler"},
		}}, []core.KeyWakeCommand{{KeyID: 3, Command: "lab-agent -p", Detach: true}}, loc))
	if strings.Contains(list, "vk_") || strings.Contains(list, "key_hash") || strings.Contains(list, `"key"`) {
		t.Errorf("list must never show the key or its hash: %s", list)
	}
	for _, want := range []string{`"keys"`, `"label": "laptop"`, `"prefix": "AbCd1234"`,
		`"created_at"`, `"active": true`, `"active": false`, `"revoked_at": null`, `"unrestricted": false`,
		`"pro"`, `"work-mail"`, `"subscriptions"`, `"boiler"`, `"command": "lab-agent -p"`, `"detach": true`} {
		if !strings.Contains(list, want) {
			t.Errorf("list must hold %s: %s", want, list)
		}
	}

	revoke := jsonOf(clientKeyRevokeData(revokedRec, true, loc))
	if strings.Contains(revoke, "vk_") || strings.Contains(revoke, "key_hash") {
		t.Errorf("revoke must never show the key or its hash: %s", revoke)
	}
	for _, want := range []string{`"id": 3`, `"label": "laptop"`, `"prefix": "AbCd1234"`,
		`"revoked_at"`, `"changed": true`} {
		if !strings.Contains(revoke, want) {
			t.Errorf("revoke must hold %s: %s", want, revoke)
		}
	}
}
