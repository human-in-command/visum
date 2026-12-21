// Pure tests of the collect command: its declaration, the statistics it reads, and the shape of its report. No
// database is opened and no connector is called.
package main

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestCollectDeclUsesTheEnglishPublicOptions(t *testing.T) {
	flags := map[string]string{}
	for _, opt := range collectDecl().decl.options {
		flags[opt.flag] = opt.dest
	}
	want := map[string]string{"--teams": "teams", "--shadow": "ombre", "--dry-run": "a_sec", "--force": "force",
		"--no-conversation": "sans_conversation", "--space": "espace", "--category": "categorie",
		"--account": "compte", "--tool": "outil", "--connector": "connecteur"}
	for flag, dest := range want {
		if flags[flag] != dest {
			t.Errorf("option %s: dest %q, want %q", flag, flags[flag], dest)
		}
	}
	if len(flags) != len(want) {
		t.Errorf("declared %d options, want %d: %v", len(flags), len(want), flags)
	}
	for flag := range flags {
		if !strings.HasPrefix(flag, "--") || strings.ContainsAny(flag, "éèàç") {
			t.Errorf("option %q is not a plain English public name", flag)
		}
	}
}

func TestThrottlingOf(t *testing.T) {
	quiet := core.NewOrderedObject(fld("appels", core.IntValue(0)))
	if count, after, shown := throttlingOf(quiet); count != 0 || after != 0 || shown != "?" {
		t.Errorf("quiet statistics: %d %v %q", count, after, shown)
	}
	limited := core.NewOrderedObject(fld("http_429", core.IntValue(3)), fld("retry_after_max_s", core.IntValue(12)))
	if count, after, shown := throttlingOf(limited); count != 3 || after != 12 || shown != "12" {
		t.Errorf("limited statistics: %d %v %q", count, after, shown)
	}
	noDelay := core.NewOrderedObject(fld("http_429", core.IntValue(1)), fld("retry_after_max_s", core.NullValue()))
	if count, after, shown := throttlingOf(noDelay); count != 1 || after != 0 || shown != "?" {
		t.Errorf("429 without Retry-After: %d %v %q", count, after, shown)
	}
	fractional := core.NewOrderedObject(fld("http_429", core.IntValue(2)), fld("retry_after_max_s", core.FloatValue(7.5)))
	if _, after, shown := throttlingOf(fractional); after != 7.5 || shown != "7.5" {
		t.Errorf("fractional Retry-After: %v %q", after, shown)
	}
}

func TestCollectMessagesOmitsReactionsOfAFailedPass(t *testing.T) {
	ok := collectMessages(store.PassReport{Messages: store.IngestCounts{Inserted: 2}})
	if _, has := ok.Object.Get("reactions"); !has {
		t.Error("a pass that read has a reactions block")
	}
	failed := collectMessages(store.PassReport{Error: "ECHEC : boom"}) //nolint:misspell // stored error prefix shared with Python
	if _, has := failed.Object.Get("reactions"); has {
		t.Error("a pass whose collection failed has no reactions block")
	}
	authFailed := collectMessages(store.PassReport{Error: "ErreurAuth: not connected"}) //nolint:misspell // Python exception class name shared for parity
	if _, has := authFailed.Object.Get("reactions"); has {
		t.Error("a pass whose collection failed with ErreurAuth has no reactions block")
	}
	if inserted, _ := ok.Object.Get("inseres"); inserted.Int != 2 { //nolint:misspell // internal key
		t.Errorf("inseres = %v", inserted)
	}
}

func TestCollectReportKeepsThePythonKeys(t *testing.T) {
	indexing := objectOf(fld("saute", core.BoolValue(true))) //nolint:misspell // internal key
	report := collectReport(store.PassReport{PassID: 4, Mode: "reel", Indexing: &indexing,
		Wakeups: []store.WakeupReportLine{{WakeupID: 9, Reason: "incoming", SignalStatus: "-"}}})
	keys := []string{}
	for _, f := range report.Fields() {
		keys = append(keys, f.Key)
	}
	want := "passe_id,messages,nouveaux_a_traiter,personnes_creees,canaux,chats_chauds,reveils,reportes,mode,amorcage," + //nolint:misspell // internal keys shared with Python
		"erreur,avertissements,sections_initiales,signes,tours_conversation,indexation" //nolint:misspell // internal keys shared with Python
	if strings.Join(keys, ",") != want {
		t.Errorf("report keys:\n got %s\nwant %s", strings.Join(keys, ","), want)
	}
	if v, _ := report.Get("erreur"); v.Kind != core.ValueNull {
		t.Errorf("a clean pass reports a null erreur, got %v", v)
	}
	lines, _ := report.Get("reveils")
	if len(lines.List) != 1 {
		t.Fatalf("reveils = %v", lines)
	}
	if signe, has := lines.List[0].Object.Get("signe"); !has || signe.Text != "-" {
		t.Errorf("a wake-up line carries its signal status, got %v", signe)
	}
}

func TestCollectReportOmitsIndexationWhenNothingIndexed(t *testing.T) {
	if _, has := collectReport(store.PassReport{}).Get("indexation"); has {
		t.Error("a pass that did not index has no indexation key")
	}
}
