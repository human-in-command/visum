// Pure unit tests of the `message backfill-bursts` CLI declaration, output formatting, and
// `--dry-run --apply` mutual-exclusion refusal (issue #606). No database, no network, no server.

package main

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestMessageBackfillBurstsCLIOptions(t *testing.T) {
	decl := messageBackfillBurstsDecl()

	def := parseCommandArgs(nil, globalOpts{actor: "assistant"}, decl)
	if def.errReason != "" || len(def.unknown) != 0 || def.flag("a_sec") || def.flag("appliquer") { //nolint:misspell // internal dest names
		t.Fatalf("default parse: %+v", def)
	}

	dry := parseCommandArgs([]string{"--dry-run"}, globalOpts{actor: "assistant"}, decl)
	if dry.errReason != "" || len(dry.unknown) != 0 || !dry.flag("a_sec") || dry.flag("appliquer") { //nolint:misspell // internal dest names
		t.Fatalf("dry-run parse: %+v", dry)
	}

	app := parseCommandArgs([]string{"--apply"}, globalOpts{actor: "assistant"}, decl)
	if app.errReason != "" || len(app.unknown) != 0 || app.flag("a_sec") || !app.flag("appliquer") { //nolint:misspell // internal dest names
		t.Fatalf("apply parse: %+v", app)
	}

	both := parseCommandArgs([]string{"--dry-run", "--apply"}, globalOpts{actor: "assistant"}, decl)
	if both.errReason != "" || len(both.unknown) != 0 || !both.flag("a_sec") || !both.flag("appliquer") { //nolint:misspell // internal dest names
		t.Fatalf("both flags parse: %+v", both)
	}

	for _, bad := range []string{"--a-sec", "--appliquer", "--unknown"} { //nolint:misspell // rejected French options
		parsed := parseCommandArgs([]string{bad}, globalOpts{actor: "assistant"}, decl)
		if len(parsed.unknown) != 1 || parsed.unknown[0] != bad {
			t.Errorf("%s must be rejected as unknown, got %+v", bad, parsed)
		}
	}
}

func TestMessageBackfillBurstsDryRunAndApplyRefused(t *testing.T) {
	tr, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	native := nativeRead{
		rt:  runtimeConfig{tr: tr, loc: time.UTC, lang: core.LangEnglish},
		now: time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC),
	}
	parsed := parseCommandArgs([]string{"--dry-run", "--apply"}, globalOpts{actor: "assistant", json: true},
		messageBackfillBurstsDecl())

	var out, errs bytes.Buffer
	code := messageBackfillBurstsVerb(native, &parsed, "message rafale-reprendre", true, &out, &errs) //nolint:misspell // internal command name
	if code != exitUsage || errs.Len() != 0 {
		t.Fatalf("exit %d stderr %q stdout %s", code, errs.String(), out.String())
	}
	var env map[string]any
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if env["ok"] != false || env["command"] != "message backfill-bursts" {
		t.Fatalf("envelope %+v", env)
	}
	errObj, _ := env["error"].(map[string]any)
	if errObj["code"] != "usage" || errObj["exit"] != float64(exitUsage) {
		t.Fatalf("error %+v", errObj)
	}
	if errObj["reason"] != "--dry-run and --apply are mutually exclusive" {
		t.Fatalf("reason %q", errObj["reason"])
	}
}

func TestBackfillBurstsDataFormatAndTranslation(t *testing.T) {
	tr, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	result := store.BackfillBurstsResult{
		Plan: []core.BurstClosure{
			{MessageID: 101, ChannelID: 2, SendID: 50, ProposalID: 7, Reason: "burst_of_send #50"},
			{MessageID: 102, ChannelID: 2, SendID: 50, ProposalID: 0, Reason: "burst_of_send #50"},
		},
		ClosedIDs: []int64{},
	}

	emptyRaw := core.Translate(backfillBurstsData(store.BackfillBurstsResult{
		Plan: []core.BurstClosure{}, ClosedIDs: []int64{},
	}, false, tr), tr)
	emptyJSON, err := json.Marshal(emptyRaw)
	if err != nil {
		t.Fatal(err)
	}
	wantEmpty := `{"dry_run":true,"total":0,"messages":[],"closed_messages":[],"message":"dry run: nothing is written; --apply closes 0 burst message(s)"}`
	if string(emptyJSON) != wantEmpty {
		t.Fatalf("empty dry run json:\ngot:  %s\nwant: %s", emptyJSON, wantEmpty)
	}

	dryRaw := core.Translate(backfillBurstsData(result, false, tr), tr)
	dryJSON, err := json.Marshal(dryRaw)
	if err != nil {
		t.Fatal(err)
	}
	wantDry := `{"dry_run":true,"total":2,"messages":[` +
		`{"message_id":101,"channel_id":2,"send_id":50,"proposal_id":7,"reason":"burst_of_send #50"},` +
		`{"message_id":102,"channel_id":2,"send_id":50,"proposal_id":null,"reason":"burst_of_send #50"}],` +
		`"closed_messages":[],"message":"dry run: nothing is written; --apply closes 2 burst message(s)"}`
	if string(dryJSON) != wantDry {
		t.Fatalf("dry run json:\ngot:  %s\nwant: %s", dryJSON, wantDry)
	}

	result.ClosedIDs = []int64{101, 102}
	applyRaw := core.Translate(backfillBurstsData(result, true, tr), tr)
	applyJSON, err := json.Marshal(applyRaw)
	if err != nil {
		t.Fatal(err)
	}
	wantApply := `{"dry_run":false,"total":2,"messages":[` +
		`{"message_id":101,"channel_id":2,"send_id":50,"proposal_id":7,"reason":"burst_of_send #50"},` +
		`{"message_id":102,"channel_id":2,"send_id":50,"proposal_id":null,"reason":"burst_of_send #50"}],` +
		`"closed_messages":[101,102],"message":"2 burst message(s) closed as sent"}`
	if string(applyJSON) != wantApply {
		t.Fatalf("apply json:\ngot:  %s\nwant: %s", applyJSON, wantApply)
	}
}
