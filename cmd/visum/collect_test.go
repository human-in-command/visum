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
		"--account": "compte", "--tool": "outil", "--connector": "connecteur", "--quiet": "silencieux"}
	for flag, dest := range want {
		if flags[flag] != dest {
			t.Errorf("option %s: dest %q, want %q", flag, flags[flag], dest)
		}
	}
	for _, opt := range collectDecl().decl.options {
		if opt.flag == "--teams" && opt.alias != "--chats" {
			t.Errorf("--teams has alias %q, want --chats", opt.alias)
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

// quietReport is the answer of a single-account pass as `answer` writes it.
func quietReport(account string, inserted int, wakeups int, err string) core.Value {
	report := collectReport(store.PassReport{
		Messages: store.IngestCounts{Inserted: inserted},
		Wakeups:  make([]store.WakeupReportLine, wakeups),
	})
	if err != "" {
		report.Set("erreur", core.StringValue(err))
	} else {
		report.Set("erreur", core.NullValue()) //nolint:misspell // internal key
	}
	report.Set("fait", core.BoolValue(true))
	report.Set("compte", core.StringValue(account))
	return core.ObjectValue(report)
}

func TestCollectQuietSummaryOfASingleAccount(t *testing.T) {
	s := collectQuietSummary(quietReport("outlook-pro", 7, 2, ""))
	if !s.done || len(s.accounts) != 1 || s.accounts[0] != "outlook-pro" {
		t.Errorf("accounts: done=%v %v", s.done, s.accounts)
	}
	if s.messages != 7 || s.wakeups != 2 || len(s.errs) != 0 {
		t.Errorf("counts: messages=%d wakeups=%d errs=%v", s.messages, s.wakeups, s.errs)
	}
	s = collectQuietSummary(quietReport("outlook-pro", 0, 0, "ECHEC : boom")) //nolint:misspell // stored error prefix shared with Python
	if len(s.errs) != 1 || !strings.Contains(s.errs[0], "boom") {
		t.Errorf("error: %v", s.errs)
	}
}

func TestCollectQuietSummaryOfSeveralAccounts(t *testing.T) {
	failed := objectOf(fld("espace", core.StringValue("pro")), fld("provider", core.StringValue("imap")), //nolint:misspell // internal key
		fld("erreur", core.StringValue("refused")))
	data := objectOf(
		fld("fait", core.BoolValue(true)),
		fld("comptes", core.ListValue([]core.Value{core.StringValue("gmail-perso"), core.StringValue("imap-pro")})), //nolint:misspell // internal key
		fld("par_compte", core.ObjectValue(core.NewOrderedObject(
			fld("gmail-perso", core.ObjectValue(quietReport("gmail-perso", 3, 1, "").Object)),
			fld("imap-pro", failed)))), //nolint:misspell // internal key
	)
	s := collectQuietSummary(data)
	if len(s.accounts) != 2 || s.accounts[0] != "gmail-perso" {
		t.Errorf("accounts: %v", s.accounts)
	}
	if s.messages != 3 || s.wakeups != 1 {
		t.Errorf("counts: messages=%d wakeups=%d", s.messages, s.wakeups)
	}
	if len(s.errs) != 1 || s.errs[0] != "imap-pro : refused" {
		t.Errorf("errors: %v", s.errs)
	}
}

func TestCollectQuietSummaryOfAPassWithNothingToDo(t *testing.T) {
	s := collectQuietSummary(objectOf(fld("fait", core.BoolValue(false)), fld("raison", core.StringValue("hors creneau")))) //nolint:misspell // internal key
	if s.done || s.reason != "hors creneau" || len(s.accounts) != 0 {
		t.Errorf("nothing to do: done=%v reason=%q accounts=%v", s.done, s.reason, s.accounts)
	}
}
