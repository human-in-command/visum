package main

import (
	"errors"
	"slices"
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

func TestAuditCallerOf(t *testing.T) {
	rec := &store.ClientKeyRecord{Label: "laptop-agent", Prefix: "Ab3dEf6h"}
	cases := []struct {
		name    string
		rec     *store.ClientKeyRecord
		peerUID string
		want    string
	}{
		{"no key, no peer: empty, the open-mode default", nil, "", ""},
		{"a verified key", rec, "", "key:laptop-agent/Ab3dEf6h"},
		{"a socket peer", nil, "1001", "uid:1001"},
		{"both", rec, "1001", "key:laptop-agent/Ab3dEf6h uid:1001"},
	}
	for _, c := range cases {
		if got := auditCallerOf(c.rec, c.peerUID); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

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

func TestApplyOpenWakeupReachWarning(t *testing.T) {
	for _, tc := range []struct {
		lang       string
		wantPlain  string
		wantWakeup string
	}{
		{
			lang:       core.LangEnglish,
			wantPlain:  `the reach of the client key "lab-agent" is not applied: this answer is not cut. It applies only with ` + "`access_mode protected`",
			wantWakeup: `the reach of the client key "lab-agent" is not applied (it applies only with ` + "`access_mode protected`" + `); its wake-up subscription still limits wake-ups to its own`,
		},
		{
			lang:       core.LangFrench,
			wantPlain:  `le périmètre de la clé client « lab-agent » n'est pas appliqué : cette réponse n'est pas coupée. Il ne s'applique qu'avec ` + "`access_mode protected`",
			wantWakeup: `le périmètre de la clé client « lab-agent » n'est pas appliqué (il ne s'applique qu'avec ` + "`access_mode protected`" + `) ; son abonnement de réveil limite tout de même les réveils aux siens`,
		},
	} {
		tr := mustCmdTranslator(t, tc.lang)
		plain := tr.T("msg.client_keys.reach_not_applied", core.StringParam("label", "lab-agent"))
		if plain != tc.wantPlain {
			t.Fatalf("%s plain = %q, want %q", tc.lang, plain, tc.wantPlain)
		}

		sink := &warnSink{lines: []string{"before", plain, "after"}}
		applyOpenWakeupReachWarning(sink, tr, nil, 7, "lab-agent")
		wantReplaced := []string{"before", tc.wantWakeup, "after"}
		if !slices.Equal(sink.lines, wantReplaced) {
			t.Errorf("%s open subscribed: got %q, want %q", tc.lang, sink.lines, wantReplaced)
		}

		applyOpenWakeupReachWarning(sink, tr, nil, 7, "lab-agent")
		if !slices.Equal(sink.lines, wantReplaced) {
			t.Errorf("%s second call must not duplicate: got %q, want %q", tc.lang, sink.lines, wantReplaced)
		}

		unsubscribed := &warnSink{lines: []string{plain}}
		applyOpenWakeupReachWarning(unsubscribed, tr, nil, core.MainWakeupKey, "lab-agent")
		if !slices.Equal(unsubscribed.lines, []string{plain}) {
			t.Errorf("%s open unsubscribed: got %q, want %q", tc.lang, unsubscribed.lines, []string{plain})
		}

		noSeeWakeups := withGateWarnings(nativeRead{gateWarnings: &warnSink{lines: []string{plain}}}, []string{"cmd"})
		if !slices.Equal(noSeeWakeups, []string{plain, "cmd"}) {
			t.Errorf("%s command without seeWakeups: got %q", tc.lang, noSeeWakeups)
		}

		noReach := &warnSink{lines: []string{"other"}}
		applyOpenWakeupReachWarning(noReach, tr, nil, 7, "lab-agent")
		if !slices.Equal(noReach.lines, []string{"other"}) {
			t.Errorf("%s subscribed without reach: got %q", tc.lang, noReach.lines)
		}

		protected := &warnSink{lines: []string{plain}}
		applyOpenWakeupReachWarning(protected, tr, &store.ClientKeyRecord{ID: 7, Label: "lab-agent"}, 7, "lab-agent")
		if !slices.Equal(protected.lines, []string{plain}) {
			t.Errorf("%s protected mode must leave warnings untouched: got %q", tc.lang, protected.lines)
		}
	}
}
