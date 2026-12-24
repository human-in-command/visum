package main

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func TestMailFieldsCountRefusesApply(t *testing.T) {
	tr, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	native := nativeRead{
		rt:  runtimeConfig{tr: tr, loc: time.UTC, lang: core.LangEnglish},
		now: time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
	}
	parsed := parseCommandArgs([]string{"--count", "--apply"}, globalOpts{actor: "assistant", json: true},
		commandDecl{options: mailFieldsOptions()})
	if parsed.errReason != "" || len(parsed.unknown) != 0 {
		t.Fatalf("parse: %+v", parsed)
	}

	var out, errs bytes.Buffer
	code := messageRefetchMailFieldsVerb(native, &parsed, "message relire-champs-mail", true, &out, &errs) //nolint:misspell // internal command name
	if code != exitUsage || errs.Len() != 0 {
		t.Fatalf("exit %d stderr %q stdout %s", code, errs.String(), out.String())
	}
	var env map[string]any
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	errObj, _ := env["error"].(map[string]any)
	if env["ok"] != false || errObj["code"] != "usage" || errObj["exit"] != float64(exitUsage) {
		t.Fatalf("envelope %+v", env)
	}
}

func TestMailFieldsCountShape(t *testing.T) {
	tr, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	report := mailFieldsCountReport{
		selected: 2,
		sealed:   5,
		perAccount: []mailFieldsPlan{{
			account: core.Compte{Slug: "work", Provider: "m365"},
			chosen:  []core.RefetchMailLine{{ID: 1, Ref: "a"}, {ID: 2, Ref: "b"}},
		}},
		message: "count",
	}
	text, err := core.EncodeJSON(core.Translate(mailFieldsCountValue(report), tr), false)
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(text), &data); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, text)
	}
	if data["count_only"] != true || data["selected"] != float64(2) || data["sealed"] != float64(5) {
		t.Fatalf("counts %+v", data)
	}
	byAccount, _ := data["by_account"].([]any)
	if len(byAccount) != 1 {
		t.Fatalf("by_account %+v", data["by_account"])
	}
	line, _ := byAccount[0].(map[string]any)
	if line["account"] != "work" || line["connector"] != "m365" || line["selected"] != float64(2) {
		t.Fatalf("by_account line %+v", line)
	}
}

func TestMailFieldsSelectionFilters(t *testing.T) {
	lines := []core.RefetchMailLine{
		{ID: 1, Ref: "old", ReceivedAt: "2026-08-01T00:00:00Z"},
		{ID: 2, Ref: "new", ReceivedAt: "2026-10-01T00:00:00Z"},
		{ID: 3, Ref: "", ReceivedAt: "2026-11-01T00:00:00Z"},
		{ID: 4, Ref: "recent", ReceivedAt: "2026-12-01T00:00:00Z"},
	}
	if got := core.SelectRefetchMailFields(lines, "2026-09-01T00:00:00Z", 0); len(got) != 2 {
		t.Fatalf("--since keeps two lines, got %d", len(got))
	}
	if got := core.SelectRefetchMailFields(lines, "", 1); len(got) != 1 || got[0].ID != 4 {
		t.Fatalf("--limit keeps the most recent, got %+v", got)
	}
	if got := core.SelectRefetchMailFields(lines, "", 0); len(got) != 3 {
		t.Fatalf("a line without a reference is never selected, got %d", len(got))
	}
}
