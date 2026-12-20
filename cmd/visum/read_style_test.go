// Pure unit tests of the native `style import` and `style seed` helpers (issue #445): the wildcard
// person references, the typed reading of one import item, the weak proposal built from profile
// facts and its weakest source. No database is opened here.
package main

import (
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestIsTous(t *testing.T) {
	for _, ref := range []string{"*", "tous", "TOUT", " défaut ", "default"} {
		if !isTous(ref) {
			t.Errorf("isTous(%q) = false, want true", ref)
		}
	}
	for _, ref := range []string{"", "claire-essai", "tout-le-monde"} {
		if isTous(ref) {
			t.Errorf("isTous(%q) = true, want false", ref)
		}
	}
}

func TestStyleProposalOfItem(t *testing.T) {
	raw := map[string]any{
		"personne":   "claire-essai",                                            //nolint:misspell // stored field name, shared with Python
		"tutoiement": "tu",                                                      //nolint:misspell // stored field name, shared with Python
		"registre":   "cordial",                                                 //nolint:misspell // stored field name, shared with Python
		"notes":      " keeps spaces ", "exemples": []any{"Bonjour !", "Merci"}, //nolint:misspell // stored field names, shared with Python
		"inconnu": "stray field",
	}
	prop := styleProposalOfItem(raw)
	if !prop.HasPerson || prop.Person != "claire-essai" {
		t.Errorf("person = %q (present: %v), want claire-essai", prop.Person, prop.HasPerson)
	}
	if prop.AddressForm == nil || *prop.AddressForm != "tu" {
		t.Errorf("address form = %v, want tu", prop.AddressForm)
	}
	if !prop.HasExamples || !prop.ExamplesValid || len(prop.Examples) != 2 {
		t.Errorf("examples = %v (valid: %v), want two valid ones", prop.Examples, prop.ExamplesValid)
	}
	if len(prop.ExtraFields) != 1 || prop.ExtraFields[0] != "inconnu" {
		t.Errorf("extra fields = %v, want [inconnu]", prop.ExtraFields)
	}
	if ok, errorsList := core.ValidateStyleProposal(prop, nil); ok || len(errorsList) != 1 {
		t.Errorf("validation of a stray field: ok=%v errors=%v, want one unknown-field refusal", ok, errorsList)
	}
}

func TestStyleProposalOfItemBoolPerson(t *testing.T) {
	prop := styleProposalOfItem(map[string]any{"personne": true}) //nolint:misspell // stored field name, shared with Python
	if prop.HasPerson {
		t.Error("a boolean person reference must be refused as a missing person")
	}
	if ok, _ := core.ValidateStyleProposal(prop, nil); ok {
		t.Error("a boolean person reference must not validate")
	}
}

func TestStyleSeedProposal(t *testing.T) {
	fact := func(valeur, source string) map[string]any { //nolint:misspell // stored column, shared with Python
		return map[string]any{"valeur": valeur, "source": source} //nolint:misspell // stored column, shared with Python
	}
	fs := map[string]any{
		"slug":             "claire-essai",
		"style_tutoiement": fact("elle me tutoie", "deduit"), //nolint:misspell // stored attribute, shared with Python
		"style_ton":        fact("cordial", "suppose"),       //nolint:misspell // stored attribute, shared with Python
		"style_moment":     fact("le matin", "observe"),      //nolint:misspell // stored attribute, shared with Python
	}
	prop := styleSeedProposal(fs)
	if prop.AddressForm == nil || *prop.AddressForm != "tu" {
		t.Errorf("address form = %v, want tu", prop.AddressForm)
	}
	if prop.Notes == nil || *prop.Notes != "ton : cordial ; moment : le matin" {
		t.Errorf("notes = %v, want the tone and moment facts joined", prop.Notes)
	}
	if prop.Trust == nil || *prop.Trust != core.StyleTrustLow {
		t.Errorf("trust = %v, want the low default", prop.Trust)
	}
	if got := styleSeedSource(fs); got != "suppose" {
		t.Errorf("source = %q, want suppose (the weakest wins)", got)
	}
	if got := styleSeedSource(map[string]any{"slug": "x", "style_ton": fact("cordial", "deduit")}); got != "deduit" { //nolint:misspell // stored attribute, shared with Python
		t.Errorf("source = %q, want deduit", got)
	}
	if got := styleSeedSource(map[string]any{"slug": "x", "style_ton": fact("cordial", "observe")}); got != "observe" { //nolint:misspell // stored attribute, shared with Python
		t.Errorf("source = %q, want observe", got)
	}
}

func TestStyleSeedProposalNothingUsable(t *testing.T) {
	prop := styleSeedProposal(map[string]any{
		"slug":             "daniel-okafor",
		"style_tutoiement": map[string]any{"valeur": "rien de clair", "source": "observe"}, //nolint:misspell // stored attribute, shared with Python
	})
	if ok, _ := core.ValidateStyleProposal(prop, nil); ok {
		t.Error("an unknown address form and no notes must not validate (nothing usable)")
	}
}
