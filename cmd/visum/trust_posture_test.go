// Pure tests of the trust posture block (#743): its shape and English keys, the facts it carries for open and
// protected modes, declared and verified approvals, and the caps and attachment block it shares with `state`. No
// database, no server, no file: the block is built from values.
package main

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// postureObject reads one block value as its object, failing the test when it is not one.
func postureObject(t *testing.T, v core.Value) core.OrderedObject {
	t.Helper()
	if v.Kind != core.ValueObject {
		t.Fatalf("trust posture is not an object: %+v", v)
	}
	return v.Object
}

func TestTrustPostureValueKeysAndFacts(t *testing.T) {
	readable := true
	posture := core.TrustPostureOf(core.TrustInput{
		ApprovalVerify: core.ApprovalVerifyNone, AccessMode: core.AccessModeOpen,
		DatabaseReadable: &readable,
		AutoMandates:     []core.TrustMandate{{ID: 4, Flags: []string{core.TrustFlagUnmarked, core.TrustFlagNoExpiry}}},
	})
	obj := postureObject(t, trustPostureValue(posture, autoSendSafetyState{accessMode: core.AccessModeOpen}, time.UTC))

	wantKeys := []string{"approval_verify", "access_mode", "served_by_socket", "database_readable_by_caller",
		"auto_send_caps", "auto_block_attachments", "auto_mandates", "client_key_reach"}
	if !reflect.DeepEqual(obj.Keys(), wantKeys) {
		t.Fatalf("keys: got %v, want %v", obj.Keys(), wantKeys)
	}
	if v, _ := obj.Get("approval_verify"); v.Kind != core.ValueString || v.Text != core.ApprovalVerifyNone {
		t.Errorf("approval_verify: %+v", v)
	}
	if v, _ := obj.Get("access_mode"); v.Kind != core.ValueString || v.Text != core.AccessModeOpen {
		t.Errorf("access_mode is always shown: %+v", v)
	}
	if v, _ := obj.Get("served_by_socket"); v.Kind != core.ValueBool || v.Bool {
		t.Errorf("served_by_socket: %+v", v)
	}
	if v, _ := obj.Get("database_readable_by_caller"); v.Kind != core.ValueBool || !v.Bool {
		t.Errorf("database_readable_by_caller: %+v", v)
	}
	if v, _ := obj.Get("auto_send_caps"); v.Kind != core.ValueNull {
		t.Errorf("auto_send_caps is null when no cap is set: %+v", v)
	}
	if v, _ := obj.Get("auto_block_attachments"); v.Kind != core.ValueBool || v.Bool {
		t.Errorf("auto_block_attachments: %+v", v)
	}
	mandates, _ := obj.Get("auto_mandates")
	if mandates.Kind != core.ValueList || len(mandates.List) != 1 {
		t.Fatalf("auto_mandates: %+v", mandates)
	}
	first := postureObject(t, mandates.List[0])
	if id, _ := first.Get("id"); id.Kind != core.ValueInt || id.Int != 4 {
		t.Errorf("mandate id: %+v", id)
	}
	flags, _ := first.Get("flags")
	if flags.Kind != core.ValueList || len(flags.List) != 2 || flags.List[0].Text != core.TrustFlagUnmarked ||
		flags.List[1].Text != core.TrustFlagNoExpiry {
		t.Errorf("mandate flags: %+v", flags)
	}
}

func TestTrustPostureValueProtectedSocketAndUnreadable(t *testing.T) {
	posture := core.TrustPostureOf(core.TrustInput{
		ApprovalVerify: core.ApprovalVerifyBridge, AccessMode: core.AccessModeProtected,
		ServedBySocket: true, AutoBlockAttachments: true,
	})
	obj := postureObject(t, trustPostureValue(posture, autoSendSafetyState{accessMode: core.AccessModeProtected,
		blockAttachments: true}, time.UTC))
	if v, _ := obj.Get("access_mode"); v.Text != core.AccessModeProtected {
		t.Errorf("protected mode: %+v", v)
	}
	if v, _ := obj.Get("served_by_socket"); !v.Bool {
		t.Errorf("served_by_socket: %+v", v)
	}
	if v, _ := obj.Get("database_readable_by_caller"); v.Kind != core.ValueNull {
		t.Errorf("unknown readability reads null: %+v", v)
	}
	if v, _ := obj.Get("auto_block_attachments"); !v.Bool {
		t.Errorf("auto_block_attachments: %+v", v)
	}
	if v, _ := obj.Get("auto_mandates"); v.Kind != core.ValueList || len(v.List) != 0 {
		t.Errorf("no automatic mandate, empty list: %+v", v)
	}
}

func TestTrustPostureValueClientKeyReach(t *testing.T) {
	auto := []core.TrustMandate{{ID: 4, Flags: []string{}}}
	cases := []struct {
		name                    string
		reach                   *core.TrustKeyReach
		wantReach, wantMandates string
	}{
		{"no key presented", nil, `null`, `[{"id":4,"flags":[]}]`},
		{"a key with no reach", &core.TrustKeyReach{}, `{"unrestricted":true,"spaces":[],"accounts":[]}`,
			`[{"id":4,"flags":[]}]`},
		{"a key with a reach", &core.TrustKeyReach{Spaces: []string{"work"}, Accounts: []string{"home-mail"}},
			`{"unrestricted":false,"spaces":["work"],"accounts":["home-mail"]}`, `null`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			posture := core.TrustPostureOf(core.TrustInput{AccessMode: core.AccessModeProtected, AutoMandates: auto,
				KeyReach: c.reach})
			obj := postureObject(t, trustPostureValue(posture, autoSendSafetyState{}, time.UTC))
			for key, want := range map[string]string{"client_key_reach": c.wantReach, "auto_mandates": c.wantMandates} {
				v, _ := obj.Get(key)
				got, err := core.EncodeJSON(v, false)
				if err != nil || got != want {
					t.Errorf("%s: got %s (%v), want %s", key, got, err, want)
				}
			}
		})
	}
}

func TestTrustPostureValueCapsAndUnsetApproval(t *testing.T) {
	caps := core.AutoSendCaps{Hourly: 5}
	status := core.AutoSendCapStatus{}
	posture := core.TrustPostureOf(core.TrustInput{AccessMode: core.AccessModeOpen})
	obj := postureObject(t, trustPostureValue(posture, autoSendSafetyState{caps: caps, capStatus: status,
		accessMode: core.AccessModeOpen}, time.UTC))
	if v, _ := obj.Get("auto_send_caps"); v.Kind != core.ValueObject {
		t.Errorf("an active cap shows as an object: %+v", v)
	}
	if v, _ := obj.Get("approval_verify"); v.Kind != core.ValueNull {
		t.Errorf("an approval mode refused by the configuration reads null: %+v", v)
	}
}

func TestVerifyOrEmpty(t *testing.T) {
	if got := verifyOrEmpty(core.ApprovalVerifyNotes, nil); got != core.ApprovalVerifyNotes {
		t.Errorf("a valid mode is kept: %q", got)
	}
	if got := verifyOrEmpty("maybe", errors.New("refused")); got != "" {
		t.Errorf("a refused mode is empty: %q", got)
	}
}
