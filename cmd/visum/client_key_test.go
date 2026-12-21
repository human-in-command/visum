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
	g := clientKeyGroupDecl()
	decl, known := g.verbs[verb]
	if !known {
		t.Fatalf("unknown verb %q", verb)
	}
	parsed := parseCommandArgs(tokens, globalOpts{}, decl.decl)
	parsed.checkRequired(decl.decl)
	return parsed
}

func TestClientKeyGroupDeclaresItsVerbs(t *testing.T) {
	g := clientKeyGroupDecl()
	if g.object != "client-key" {
		t.Errorf("object: %q", g.object)
	}
	if strings.Join(g.order, ", ") != "create, list, revoke" {
		t.Errorf("verbs: %v", g.order)
	}
	for _, verb := range g.order {
		if g.verbs[verb].internal == "" || g.verbs[verb].native == nil {
			t.Errorf("verb %s is half-declared", verb)
		}
	}
}

func TestClientKeyCreateArgumentParsing(t *testing.T) {
	parsed := parseClientKeyLeaf(t, "create", "--label", "laptop")
	if parsed.errReason != "" || parsed.missingOpt != "" || len(parsed.unknown) != 0 {
		t.Fatalf("create --label laptop: %+v", parsed)
	}
	if got := parsed.text("libelle"); got != "laptop" { //nolint:misspell // internal dest name
		t.Errorf("label: %q", got)
	}
	parsed = parseClientKeyLeaf(t, "create")
	if parsed.errReason != "the following arguments are required: --label" {
		t.Errorf("missing label: %q", parsed.errReason)
	}
	parsed = parseClientKeyLeaf(t, "create", "--label")
	if parsed.missingOpt != "--label" {
		t.Errorf("label without value: %q", parsed.missingOpt)
	}
	parsed = parseClientKeyLeaf(t, "create", "--label", "laptop", "extra")
	if strings.Join(parsed.unknown, ",") != "extra" {
		t.Errorf("extra positional: %v", parsed.unknown)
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
	rec := store.ClientKeyRecord{ID: 3, Label: "laptop", Prefix: "AbCd1234", CreatedAt: created}
	revokedRec := rec
	revokedRec.RevokedAt = &revoked
	jsonOf := func(v core.Value) string {
		t.Helper()
		text, err := core.EncodeJSON(v, true)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		return text
	}

	create := jsonOf(clientKeyCreateData(rec, "vk_AbCd1234xxxx", loc, tr))
	if !strings.Contains(create, `"cle": "vk_AbCd1234xxxx"`) { //nolint:misspell // internal key, translated at the boundary
		t.Errorf("create must show the plain key once: %s", create)
	}
	if !strings.Contains(create, `"note"`) || strings.Contains(create, "key_hash") {
		t.Errorf("create shape: %s", create)
	}

	list := jsonOf(clientKeyListData([]store.ClientKeyRecord{rec, revokedRec}, loc))
	if strings.Contains(list, "vk_") || strings.Contains(list, "key_hash") || strings.Contains(list, `"cle"`) { //nolint:misspell // internal key, translated at the boundary
		t.Errorf("list must never show the key or its hash: %s", list)
	}
	if !strings.Contains(list, `"active": true`) || !strings.Contains(list, `"active": false`) {
		t.Errorf("list shapes: %s", list)
	}
	if !strings.Contains(list, `"revoquee_paris": null`) { //nolint:misspell // internal key, translated at the boundary
		t.Errorf("an active key shows no revocation instant: %s", list)
	}

	revoke := jsonOf(clientKeyRevokeData(revokedRec, true, loc))
	if strings.Contains(revoke, "vk_") || strings.Contains(revoke, "key_hash") {
		t.Errorf("revoke must never show the key or its hash: %s", revoke)
	}
	if !strings.Contains(revoke, `"changee": true`) { //nolint:misspell // internal key, translated at the boundary
		t.Errorf("revoke shape: %s", revoke)
	}
}
