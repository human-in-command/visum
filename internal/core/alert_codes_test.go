package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/human-in-command/visum"
)

// TestEveryEmittedAlertIsCatalogued fails when an alert code that core or cmd/visum emits is missing from the catalogue,
// or listed twice in the emitted list.
func TestEveryEmittedAlertIsCatalogued(t *testing.T) {
	cat := AlertDocCatalogue()
	seen := map[string]bool{}
	for _, code := range emittedAlertCodes {
		if seen[code] {
			t.Errorf("alert %q is listed twice", code)
		}
		seen[code] = true
		found := false
		for _, a := range cat.Alerts {
			if a.Internal == code {
				found = true
			}
		}
		if !found {
			t.Errorf("alert %q is emitted but missing from locales/alerts.json", code)
		}
	}
	if len(cat.Alerts) != len(emittedAlertCodes) {
		t.Errorf("the catalogue has %d alerts, the emitted list %d", len(cat.Alerts), len(emittedAlertCodes))
	}
}

// TestAlertCatalogueRefusesBrokenNames checks the rules the loader enforces: lower snake case, no name twice, a known
// severity, a meaning. Pure.
func TestAlertCatalogueRefusesBrokenNames(t *testing.T) {
	cases := map[string]string{
		"camel case":       `{"schema_version":1,"alerts":[{"internal":"a","code":"Bad","severity":"info","meaning":"x"}]}`,
		"public twice":     `{"schema_version":1,"alerts":[{"internal":"a","code":"same","severity":"info","meaning":"x"},{"internal":"b","code":"same","severity":"info","meaning":"x"}]}`,
		"internal twice":   `{"schema_version":1,"alerts":[{"internal":"a","code":"one","severity":"info","meaning":"x"},{"internal":"a","code":"two","severity":"info","meaning":"x"}]}`,
		"unknown severity": `{"schema_version":1,"alerts":[{"internal":"a","code":"one","severity":"bloquant","meaning":"x"}]}`,
		"no meaning":       `{"schema_version":1,"alerts":[{"internal":"a","code":"one","severity":"info","meaning":""}]}`,
		"other schema":     `{"schema_version":2,"alerts":[]}`,
	}
	for name, doc := range cases {
		if _, err := LoadAlertCatalogue([]byte(doc)); err == nil {
			t.Errorf("%s: the loader accepted it", name)
		}
	}
	if _, err := LoadAlertCatalogue(visum.AlertsJSON); err != nil {
		t.Errorf("the shipped catalogue is refused: %v", err)
	}
}

// TestAlertNamesAgreeWithNamesJSON fails when locales/names.json gives one alert a public name other than the catalogue's.
// The file is nested by section (commands, keys, options, values...): every section that maps a name to a text is read.
func TestAlertNamesAgreeWithNamesJSON(t *testing.T) {
	sections := map[string]json.RawMessage{}
	if err := json.Unmarshal(visum.NamesJSON, &sections); err != nil {
		t.Fatal(err)
	}
	for section, raw := range sections {
		names := map[string]string{}
		if err := json.Unmarshal(raw, &names); err != nil {
			continue // a section that is not a flat name map, such as a nested one
		}
		for _, a := range AlertDocCatalogue().Alerts {
			if public, ok := names[a.Internal]; ok && public != a.Public {
				t.Errorf("alert %q is %q in locales/names.json (%s) and %q in locales/alerts.json", a.Internal, public, section, a.Public)
			}
		}
	}
}

// TestPreflightContextIsAnsweredPublic checks that the stored context, read back by `preflight show`, carries the public
// code and severity of its alerts, and keeps the rest. Pure.
func TestPreflightContextIsAnsweredPublic(t *testing.T) {
	raw := json.RawMessage(`{"mode":"x","alertes":[{"code":"sujet_ne_pas_traiter","gravite":"bloquant","texte":"t"}]}`)
	value, ok := PreflightContextValue(raw)
	if !ok {
		t.Fatal("the stored context does not decode")
	}
	out, err := value.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"code":"topic_do_not_handle"`, `"gravite":"blocking"`, `"texte":"t"`, `"mode":"x"`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("context %s lacks %s", out, want)
		}
	}
	if strings.Contains(string(out), "sujet_ne_pas_traiter") || strings.Contains(string(out), "bloquant") {
		t.Errorf("context %s still shows an internal name", out)
	}
}

// TestBlockingRefusalNamesThePublicAlert checks that a blocking alert is refused under its public code, and that the
// stored internal name still reads as the alert it was. Pure.
func TestBlockingRefusalNamesThePublicAlert(t *testing.T) {
	r := Refusal{Code: codeBlockingAlertSubcoded + ":" + alertCodeModeJamais, Reason: "x"}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"code":"preflight_blocking_alert:mode_never"`) {
		t.Errorf("refusal %s does not name the public alert", raw)
	}
	block := NewErrorBlock(r.Code, "x", nil, nil)
	if block.Subcode != "mode_never" {
		t.Errorf("subcode %q, want the public alert mode_never", block.Subcode)
	}
}

// TestAlertSeveritiesArePublic checks the severities of the JSON output: `bloquant` is `blocking`, the others keep
// their names, and an unknown severity is left as written. Pure.
func TestAlertSeveritiesArePublic(t *testing.T) {
	want := map[string]string{AlertBlocking: "blocking", AlertAttention: "attention", AlertInfo: "info", "zzz": "zzz"}
	for internal, public := range want {
		if got := PublicAlertSeverity(internal); got != public {
			t.Errorf("PublicAlertSeverity(%q) = %q, want %q", internal, got, public)
		}
	}
}
