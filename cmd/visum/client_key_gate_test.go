// Tests of the client-key gate's pure halves (#673): which key a call presents, whether it was
// served over the socket, and how the audit actor is tagged. The gate itself needs the database and
// lives behind openNativeRead and runSetting; its decisions are core.ClientKeyGateRequired and
// core.VerifyClientKey, tested in the core package.
package main

import (
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func envOf(entries map[string]string) func(string) string {
	return func(key string) string { return entries[key] }
}

func TestResolvePresentedClientKey(t *testing.T) {
	getenv := envOf(map[string]string{envClientKey: "vk_from_env"})
	if got := resolvePresentedClientKey("", getenv); got != "vk_from_env" {
		t.Errorf("no flag: got %q, want the environment key", got)
	}
	if got := resolvePresentedClientKey("vk_from_flag", getenv); got != "vk_from_flag" {
		t.Errorf("the flag must win: got %q", got)
	}
	if got := resolvePresentedClientKey("vk_from_flag", envOf(nil)); got != "vk_from_flag" {
		t.Errorf("the flag alone: got %q", got)
	}
	if got := resolvePresentedClientKey("", envOf(nil)); got != "" {
		t.Errorf("nothing presented: got %q", got)
	}
}

func TestServedIdentity(t *testing.T) {
	for _, c := range []struct {
		name    string
		env     map[string]string
		served  bool
		peerUID string
	}{
		{"not served", nil, false, ""},
		{"another value is not the mark", map[string]string{envServedBySocket: "0", envServedPeerUID: "1001"}, false, ""},
		{"served with a peer", map[string]string{envServedBySocket: "1", envServedPeerUID: "1001"}, true, "1001"},
		{"served with an unknown peer", map[string]string{envServedBySocket: "1"}, true, ""},
		// A peer uid without the served mark is an unverified client env: worth nothing.
		{"a lone peer uid is dropped", map[string]string{envServedPeerUID: "1001"}, false, ""},
	} {
		served, peerUID := servedIdentity(envOf(c.env))
		if served != c.served || peerUID != c.peerUID {
			t.Errorf("%s: got (%v, %q), want (%v, %q)", c.name, served, peerUID, c.served, c.peerUID)
		}
	}
}

func TestAuditActorOf(t *testing.T) {
	rec := &store.ClientKeyRecord{Label: "laptop-agent", Prefix: "Ab3dEf6h"}
	cases := []struct {
		name    string
		rec     *store.ClientKeyRecord
		peerUID string
		want    string
	}{
		{"no key, no peer: unchanged, the open-mode default", nil, "", "assistant"},
		{"a verified key", rec, "", "assistant [key:laptop-agent/Ab3dEf6h]"},
		{"a socket peer", nil, "1001", "assistant [uid:1001]"},
		{"both", rec, "1001", "assistant [key:laptop-agent/Ab3dEf6h uid:1001]"},
	}
	for _, c := range cases {
		if got := auditActorOf(c.rec, c.peerUID, "assistant"); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	native := nativeRead{keyRec: rec, peerUID: "1002"}
	if got := native.auditTag("code"); got != "code [key:laptop-agent/Ab3dEf6h uid:1002]" {
		t.Errorf("auditTag: got %q", got)
	}
	plain := nativeRead{}
	if got := plain.auditTag("assistant"); got != "assistant" {
		t.Errorf("an open local call must keep its actor: got %q", got)
	}
}

// TestGateRefusalCodes pins the exit path of a gate refusal: the codes the CLI answers with.
func TestGateRefusalCodes(t *testing.T) {
	missing := core.VerifyClientKey("", "", "")
	wrong := core.VerifyClientKey("vk_wrong", "", "")
	var missingErr, wrongErr *core.AppError
	if !errors.As(missing, &missingErr) || !errors.As(wrong, &wrongErr) {
		t.Fatalf("the gate refusals are AppErrors: %v, %v", missing, wrong)
	}
	if missingErr.Code != "client_key_required" || wrongErr.Code != "client_key_invalid" {
		t.Errorf("codes: %q, %q", missingErr.Code, wrongErr.Code)
	}
	if code := core.ExitCode("client_key_required"); code != 7 {
		t.Errorf("client_key_required exits %d, want 7", code)
	}
	if code := core.ExitCode("client_key_invalid"); code != 7 {
		t.Errorf("client_key_invalid exits %d, want 7", code)
	}
}
