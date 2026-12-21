package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/human-in-command/visum"
)

// jsonOf is a value as the envelope prints it: by an encoder that leaves `<`, `>` and `&` as written, as the Python
// implementation does. The newline the encoder adds is dropped.
func jsonOf(t *testing.T, v any) string {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatalf("cannot encode %v: %v", v, err)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// ptr is a pointer to v: the optional facts of a block are read through pointers.
func ptr[T any](v T) *T { return &v }

func TestSplitCode(t *testing.T) {
	for _, c := range []struct {
		code, base, subcode string
	}{
		{"", "usage", ""},
		{"usage", "usage", ""},
		{"preflight_alerte_bloquante:mode_jamais", "preflight_alerte_bloquante", "mode_jamais"},
		{"contenu_bloque:literal_escape", "contenu_bloque", "literal_escape"},
		{"a:b:c", "a", "b:c"}, // only the first colon separates
		{"a:", "a", ""},
		{":x", "", "x"},
	} {
		base, subcode := SplitCode(c.code)
		if base != c.base || subcode != c.subcode {
			t.Errorf("%q: got %q, %q; want %q, %q", c.code, base, subcode, c.base, c.subcode)
		}
	}
}

func TestCatalogueHoldsTheSevenFamiliesAndEveryCode(t *testing.T) {
	loaded, err := LoadCatalogue(visum.ErrorsJSON)
	if err != nil {
		t.Fatalf("the embedded catalogue is refused: %v", err)
	}
	want := []Family{
		{Name: "usage", Internal: "usage", Exit: ExitUsage},
		{Name: "guardrail", Internal: "refus", Exit: ExitGuardrail},
		{Name: "external", Internal: "externe", Exit: ExitExternal},
		{Name: "not_found", Internal: "introuvable", Exit: ExitNotFound},
		{Name: "conflict", Internal: "conflit", Exit: ExitConflict}, //nolint:misspell // French internal key from errors.json
		{Name: "auth", Internal: "auth", Exit: ExitAuth},
		{Name: "rate_limit", Internal: "limite", Exit: ExitRateLimit},
	}
	if len(loaded.Families) != len(want) {
		t.Fatalf("%d families in the catalogue, %d expected", len(loaded.Families), len(want))
	}
	for i, f := range loaded.Families {
		if f.Name != want[i].Name || f.Internal != want[i].Internal || f.Exit != want[i].Exit ||
			strings.TrimSpace(f.Meaning) == "" {
			t.Errorf("family %d: %s (internal %s), exit %d; want %s (internal %s), exit %d, and a meaning",
				i, f.Name, f.Internal, f.Exit, want[i].Name, want[i].Internal, want[i].Exit)
		}
	}

	// The file is read whole: the loader keeps every code it declares.
	var raw struct {
		Codes []json.RawMessage `json:"codes"`
	}
	if err := json.Unmarshal(visum.ErrorsJSON, &raw); err != nil {
		t.Fatalf("the embedded file is not JSON: %v", err)
	}
	if len(loaded.Codes) == 0 || len(loaded.Codes) != len(raw.Codes) {
		t.Fatalf("%d codes loaded, %d in the file", len(loaded.Codes), len(raw.Codes))
	}
	// Every family has its codes, so the loops of these tests run on each of them.
	perFamily := map[string]int{}
	for _, e := range loaded.Codes {
		perFamily[e.Family]++
	}
	for _, f := range loaded.Families {
		if perFamily[f.Name] == 0 {
			t.Errorf("family %s has no code", f.Name)
		}
	}
	// And the package answers from this very catalogue.
	if !reflect.DeepEqual(loaded, catalogue) {
		t.Error("the package does not answer from the embedded catalogue")
	}
}

func TestEveryCodeAnswersUnderBothNames(t *testing.T) {
	for _, e := range catalogue.Codes {
		f, ok := familyNamed(e.Family)
		if !ok {
			t.Errorf("code %s: no family %s", e.Public, e.Family)
			continue
		}
		public, byPublic := Lookup(e.Public)
		internal, byInternal := Lookup(e.Internal)
		if !byPublic || !byInternal || public != internal {
			t.Errorf("code %s (internal %s): found by public name %t, by internal name %t",
				e.Public, e.Internal, byPublic, byInternal)
		}
		if PublicCode(e.Internal) != e.Public {
			t.Errorf("internal name %s: public code %s", e.Internal, PublicCode(e.Internal))
		}
		want := ErrorBlock{Code: e.Public, Exit: f.Exit, Family: f.Name, Message: e.Message, Reason: "r"}
		if e.Fix != "" {
			want.Fix = ptr(e.Fix)
		}
		for _, name := range []string{e.Public, e.Internal} {
			if exit := ExitCode(name); exit != f.Exit {
				t.Errorf("code %s: exit %d, want %d", name, exit, f.Exit)
			}
			if block := NewErrorBlock(name, "r", nil, nil); !reflect.DeepEqual(block, want) {
				t.Errorf("code %s:\n got %s\nwant %s", name, jsonOf(t, block), jsonOf(t, want))
			}
		}
	}
}

// One code of each family, with the exit decided for it (the one the Python implementation gives).
func TestDecidedCodes(t *testing.T) {
	for _, c := range []struct {
		internal, public, family string
		exit                     int
	}{
		{"usage", "usage", "usage", ExitUsage},
		{"preflight_absent", "preflight_missing", "guardrail", ExitGuardrail},
		{"externe", "external", "external", ExitExternal},
		{"introuvable", "not_found", "not_found", ExitNotFound},
		{"preflight_expire", "preflight_expired", "conflict", ExitConflict},
		{"auth_requise", "auth_required", "auth", ExitAuth},
		{"limite_debit", "rate_limited", "rate_limit", ExitRateLimit},
	} {
		e, ok := Lookup(c.internal)
		if !ok || e.Public != c.public || e.Family != c.family || ExitCode(c.internal) != c.exit {
			t.Errorf("code %s: got %+v, found %t, exit %d; want public %s, family %s, exit %d",
				c.internal, e, ok, ExitCode(c.internal), c.public, c.family, c.exit)
		}
	}
}

// The codes published before the catalogue keep their original name as their public one: a calling script relies on it.
func TestHistoricalCodesKeepTheirName(t *testing.T) {
	for _, c := range []struct {
		name string
		exit int
	}{
		{"discussion_a_bouge", ExitConflict},
		{"message_sans_id_graph", ExitGuardrail},
		{"reaction_incertaine", ExitGuardrail},
		{"agenda_evenement_annule", ExitGuardrail},
		{"agenda_titulaire_organisateur", ExitGuardrail},
		{"agenda_evenement_bloc", ExitGuardrail},
		{"agenda_pas_un_bloc", ExitGuardrail},
		{"agenda_decision_contraire", ExitGuardrail},
		{"nature_differente", ExitGuardrail}, //nolint:misspell // French internal key from errors.json
		{"sans_pont", ExitGuardrail},
	} {
		e, ok := Lookup(c.name)
		if !ok || e.Internal != c.name || e.Public != c.name || ExitCode(c.name) != c.exit {
			t.Errorf("historical code %s: got %+v, found %t, exit %d; want exit %d",
				c.name, e, ok, ExitCode(c.name), c.exit)
		}
	}
}

func TestAnUnknownCodeIsNotInTheCatalogue(t *testing.T) {
	if _, ok := Lookup("not_in_catalogue"); ok {
		t.Error("an unknown code is in the catalogue")
	}
	if PublicCode("not_in_catalogue") != "not_in_catalogue" || ExitCode("not_in_catalogue") != ExitUsage {
		t.Errorf("public code %s, exit %d; want the name as written, exit %d",
			PublicCode("not_in_catalogue"), ExitCode("not_in_catalogue"), ExitUsage)
	}
}

func TestErrorBlockIsPrintedAsTheContractSays(t *testing.T) {
	blocked, _ := Lookup("contenu_bloque")
	usageFix := "`visum --help`, `visum <object> <verb> --help`"
	rateLimited := `{"code":"rate_limited","exit":8,"family":"rate_limit","message":"The external system is rate limiting (HTTP 429).","reason":"HTTP 429","fix":"wait ` +
		"`retry_after`" + ` seconds (when given), then retry once","retry_after":`
	for _, c := range []struct {
		name  string
		block ErrorBlock
		want  string
	}{
		{
			name:  "no remedy: fix is null, never omitted",
			block: NewErrorBlock("canal_non_gere", "x", nil, nil),
			want:  `{"code":"unsupported_channel","exit":3,"family":"guardrail","message":"The connector or channel type does not support this action.","reason":"x","fix":null}`,
		},
		{
			name:  "unsupported capability: guardrail with non-retryable fix",
			block: NewErrorBlock("unsupported_capability", "x", nil, nil),
			want:  `{"code":"unsupported_capability","exit":3,"family":"guardrail","message":"This connector does not support this ability.","reason":"x","fix":"use another account or connector that supports this ability"}`,
		},
		{
			name:  "subcode comes after fix",
			block: NewErrorBlock("contenu_bloque:literal_escape", "blocked", nil, nil),
			want:  `{"code":"content_blocked","exit":3,"family":"guardrail","message":"` + blocked.Message + `","reason":"blocked","fix":"` + blocked.Fix + `","subcode":"literal_escape"}`,
		},
		{
			name:  "an empty subcode prints none",
			block: NewErrorBlock("contenu_bloque:", "x", nil, nil),
			want:  `{"code":"content_blocked","exit":3,"family":"guardrail","message":"` + blocked.Message + `","reason":"x","fix":"` + blocked.Fix + `"}`,
		},
		{
			name:  "retry_after comes last, when the external system said so",
			block: NewErrorBlock("limite_debit", "HTTP 429", ptr(12.0), nil),
			want:  rateLimited + "12}",
		},
		{
			name:  "retry_after zero is a known value",
			block: NewErrorBlock("limite_debit", "HTTP 429", ptr(0.0), nil),
			want:  rateLimited + "0}",
		},
		{
			name:  "no retry_after when none is known",
			block: NewErrorBlock("limite_debit", "HTTP 429", nil, nil),
			want:  strings.Replace(rateLimited, `,"retry_after":`, "}", 1),
		},
		{
			name:  "a fix of the call replaces the remedy of the catalogue",
			block: NewErrorBlock("preflight_expire", "x", nil, ptr("do this")),
			want:  `{"code":"preflight_expired","exit":6,"family":"conflict","message":"The pre-flight expired (20 minutes).","reason":"x","fix":"do this"}`,
		},
		{
			name:  "an empty fix of the call erases the remedy of the catalogue",
			block: NewErrorBlock("preflight_expire", "x", nil, ptr("")),
			want:  `{"code":"preflight_expired","exit":6,"family":"conflict","message":"The pre-flight expired (20 minutes).","reason":"x","fix":null}`,
		},
		{
			name:  "an unknown code keeps its name and answers as usage",
			block: NewErrorBlock("not_in_catalogue", "x", nil, nil),
			want:  `{"code":"not_in_catalogue","exit":2,"family":"usage","message":"Invalid arguments or command.","reason":"x","fix":"` + usageFix + `"}`,
		},
		{
			name:  "an unknown code keeps its subcode",
			block: NewErrorBlock("not_in_catalogue:detail", "x", nil, nil),
			want:  `{"code":"not_in_catalogue","exit":2,"family":"usage","message":"Invalid arguments or command.","reason":"x","fix":"` + usageFix + `","subcode":"detail"}`,
		},
		{
			name:  "an empty code is usage",
			block: NewErrorBlock("", "missing command", nil, nil),
			want:  `{"code":"usage","exit":2,"family":"usage","message":"Invalid arguments or command.","reason":"missing command","fix":"` + usageFix + `"}`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := jsonOf(t, c.block); got != c.want {
				t.Errorf("\n got %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestTheFirstRefusalDecides(t *testing.T) {
	expired := Refusal{Code: "preflight_expire", Reason: "expired", Rule: "pre-flight"}
	never := Refusal{Code: "mode_jamais", Reason: "never", Rule: "matrix"}
	for _, c := range []struct {
		name     string
		refusals []Refusal
		code     string
		exit     int
	}{
		{name: "expired first", refusals: []Refusal{expired, never}, code: "preflight_expired", exit: ExitConflict},
		{name: "never first", refusals: []Refusal{never, expired}, code: "mode_never", exit: ExitGuardrail},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := NewRefusals(c.refusals...)
			block, exit := err.Block(), err.Exit()
			if block.Code != c.code || block.Exit != c.exit || exit != c.exit {
				t.Errorf("code %s, exit %d and %d; want code %s, exit %d", block.Code, block.Exit, exit, c.code, c.exit)
			}
			if err.Error() != c.refusals[0].Reason || block.Reason != c.refusals[0].Reason {
				t.Errorf("reason %q, %q; want %q", err.Error(), block.Reason, c.refusals[0].Reason)
			}
			if len(err.Refusals) != len(c.refusals) { // every refusal is kept
				t.Errorf("%d refusals kept, want %d", len(err.Refusals), len(c.refusals))
			}
		})
	}
}

func TestRefusalsAreKeptWithThePublicCode(t *testing.T) {
	refusals := []Refusal{
		{Code: "preflight_expire", Reason: "expired", Rule: "pre-flight"},
		{Code: "mode_jamais", Reason: "never", Rule: "matrix", Fix: ptr("do this")}, // never printed here
		{Code: "mode_never", Reason: "already public", Rule: ""},
		{Code: "not_in_catalogue", Reason: "unknown", Rule: ""},
	}
	want := `[{"code":"preflight_expired","reason":"expired","rule":"pre-flight"},` +
		`{"code":"mode_never","reason":"never","rule":"matrix"},` +
		`{"code":"mode_never","reason":"already public","rule":null},` +
		`{"code":"not_in_catalogue","reason":"unknown","rule":null}]`
	if got := jsonOf(t, refusals); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

func TestTheFixOfTheFirstRefusalIsTheOneOfTheError(t *testing.T) {
	err := NewRefusals(
		Refusal{Code: "mode_jamais", Reason: "never", Rule: "matrix", Fix: ptr("ask the owner")},
		Refusal{Code: "preflight_expire", Reason: "expired", Rule: "pre-flight", Fix: ptr("ignored")},
	)
	want := NewErrorBlock("mode_jamais", "never", nil, ptr("ask the owner"))
	if block := err.Block(); !reflect.DeepEqual(block, want) {
		t.Errorf("\n got %s\nwant %s", jsonOf(t, block), jsonOf(t, want))
	}
}

func TestARefusalWithoutOneAnswersAsUsage(t *testing.T) {
	err := NewRefusals()
	block, exit := err.Block(), err.Exit()
	if block.Code != "usage" || block.Exit != ExitUsage || block.Reason != "" || exit != ExitUsage || err.Error() != "" {
		t.Errorf("got %s, exit %d; want usage, exit %d, and no reason", jsonOf(t, block), exit, ExitUsage)
	}
}

func TestAppErrorAnswersFromTheCatalogue(t *testing.T) {
	notFound := ErrorBlock{Code: "preflight_not_found", Exit: ExitNotFound, Family: "not_found",
		Message: "No such pre-flight.", Reason: "PF-9 not found", Fix: ptr("`visum preflight list`")}
	for _, c := range []struct {
		name string
		err  *AppError
		want ErrorBlock
	}{
		{name: "an internal name", err: &AppError{Code: "preflight_introuvable", Reason: "PF-9 not found"}, want: notFound},
		{name: "a public name", err: &AppError{Code: "preflight_not_found", Reason: "PF-9 not found"}, want: notFound},
		{name: "rate limited: the wait is known", err: &AppError{Code: "limite_debit", Reason: "HTTP 429", RetryAfter: ptr(30.0)},
			want: ErrorBlock{Code: "rate_limited", Exit: ExitRateLimit, Family: "rate_limit",
				Message: "The external system is rate limiting (HTTP 429).", Reason: "HTTP 429",
				Fix: ptr("wait `retry_after` seconds (when given), then retry once"), RetryAfter: ptr(30.0)}},
		{name: "no code is usage", err: &AppError{},
			want: ErrorBlock{Code: "usage", Exit: ExitUsage, Family: "usage", Message: "Invalid arguments or command.",
				Fix: ptr("`visum --help`, `visum <object> <verb> --help`")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			block, exit := c.err.Block(), c.err.Exit()
			if !reflect.DeepEqual(block, c.want) || exit != c.want.Exit {
				t.Errorf("\n got %s, exit %d\nwant %s, exit %d", jsonOf(t, block), exit, jsonOf(t, c.want), c.want.Exit)
			}
			if c.err.Error() != c.want.Reason {
				t.Errorf("message %q, want %q", c.err.Error(), c.want.Reason)
			}
		})
	}
}

func TestAFailureIsFoundThroughTheChain(t *testing.T) {
	var failure Failure
	if !errors.As(fmt.Errorf("confirm: %w", NewRefusals(Refusal{Code: "mode_jamais", Reason: "never"})), &failure) {
		t.Fatal("the refusal is not found through the chain")
	}
	if block, exit := failure.Block(), failure.Exit(); block.Code != "mode_never" || exit != ExitGuardrail {
		t.Errorf("code %s, exit %d; want mode_never, exit %d", block.Code, exit, ExitGuardrail)
	}
	if !errors.As(fmt.Errorf("state: %w", &AppError{Code: "usage", Reason: "missing command"}), &failure) {
		t.Fatal("the application error is not found through the chain")
	}
	if failure.Error() != "missing command" || failure.Exit() != ExitUsage {
		t.Errorf("message %q, exit %d; want missing command, exit %d", failure.Error(), failure.Exit(), ExitUsage)
	}
}

// The least the loader accepts, in pieces: a family, and two codes among them `usage`.
const (
	familyUsage = `{"name":"usage","internal":"usage","exit":2,"meaning":"meaning"}`
	codeUsage   = `{"internal":"usage","code":"usage","family":"usage","message":"message","fix":""}`
	codeB       = `{"internal":"a","code":"b","family":"usage","message":"message","fix":"fix"}`
)

// document is the catalogue file of the given families and codes.
func document(families, codes string) string {
	return `{"schema_version":1,"families":[` + families + `],"codes":[` + codes + `]}`
}

func TestCatalogueIsRefusedWhenInvalid(t *testing.T) {
	changed := func(text, old, instead string) string { return strings.Replace(text, old, instead, 1) }
	valid := document(familyUsage, codeUsage+","+codeB)
	if loaded, err := LoadCatalogue([]byte(valid)); err != nil || len(loaded.Codes) != 2 {
		t.Fatalf("the least catalogue is refused: %v", err)
	}
	// The order of the file is free.
	if _, err := LoadCatalogue([]byte(document(familyUsage, codeB+","+codeUsage))); err != nil {
		t.Errorf("the codes in another order are refused: %v", err)
	}

	for _, c := range []struct {
		name, text, want string
	}{
		{"another schema version", changed(valid, `"schema_version":1`, `"schema_version":2`), "schema version 2"},
		{"no schema version", changed(valid, `"schema_version":1,`, ``), "schema version 0"},
		{"a key the schema does not declare", changed(valid, `"fix":"fix"}`, `"fix":"fix","note":"x"}`), `unknown field "note"`},
		{"data after the document", valid + "{}", "after the end"},
		{"a truncated document", valid[:len(valid)-1], "unexpected EOF"},
		{"no family", document("", codeUsage+","+codeB), "no family"},
		{"no code", document(familyUsage, ""), "no code"},
		{"a family outside the exit codes", document(changed(familyUsage, `"exit":2`, `"exit":9`), codeUsage+","+codeB),
			`family "usage" exits 9`},
		{"two families with one exit",
			document(familyUsage+","+changed(familyUsage, `"name":"usage","internal":"usage"`, `"name":"other","internal":"autre"`),
				codeUsage+","+codeB), `family "other" exits 2`},
		{"a family declared twice", document(familyUsage+","+familyUsage, codeUsage+","+codeB),
			`family "usage" is declared twice`},
		{"a family with an ill-formed name", document(changed(familyUsage, `"name":"usage"`, `"name":"Usage"`), codeUsage+","+codeB),
			`family "Usage" is not declared in full`},
		{"a family without a meaning", document(changed(familyUsage, `"meaning":"meaning"`, `"meaning":""`), codeUsage+","+codeB),
			`family "usage" is not declared in full`},
		{"a code without its family", document(familyUsage, codeUsage+","+changed(codeB, `"family":"usage"`, `"family":"guardrail"`)),
			`code "b" has no family "guardrail"`},
		{"a code declared twice", document(familyUsage, codeUsage+","+changed(codeB, `"code":"b"`, `"code":"usage"`)),
			`code "usage" is declared twice`},
		{"an internal name declared twice", document(familyUsage, codeUsage+","+changed(codeB, `"internal":"a"`, `"internal":"usage"`)),
			`internal name "usage" is declared twice`},
		{"a code that is the internal name of a later entry",
			document(familyUsage, changed(codeUsage, `"code":"usage"`, `"code":"a"`)+","+codeB),
			`"a" is a code and the internal name of another`},
		{"a code that is the internal name of an earlier entry",
			document(familyUsage, changed(codeUsage, `"internal":"usage","code":"usage"`, `"internal":"b","code":"c"`)+","+codeB),
			`"b" is a code and the internal name of another`},
		{"no usage code", document(familyUsage, changed(codeUsage, `"code":"usage"`, `"code":"c"`)+","+codeB),
			`no code "usage"`},
		{"an ill-formed code", document(familyUsage, codeUsage+","+changed(codeB, `"code":"b"`, `"code":"Not_Lower"`)),
			`code "Not_Lower" is not declared in full`},
		{"a code that holds the separator of a subcode", document(familyUsage, codeUsage+","+changed(codeB, `"code":"b"`, `"code":"b:c"`)),
			`code "b:c" is not declared in full`},
		{"a code without a message", document(familyUsage, codeUsage+","+changed(codeB, `"message":"message"`, `"message":" "`)),
			`code "b" is not declared in full`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := LoadCatalogue([]byte(c.text))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("refused with %v; want a refusal that says: %s", err, c.want)
			}
		})
	}

	t.Run("a binary does not start on it", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Error("the program went on with an invalid catalogue")
			}
		}()
		mustLoadCatalogue([]byte("{}"))
	})
}
