package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestStyleItemStored(t *testing.T) {
	item, refusals := styleItemStored(map[string]any{
		"person": "fixture-person", "channel_type": "one_on_one_chat", "address_form": "informal_address",
		"register": "cordial", "length": "short", "emojis": "rare", "trust": "medium", "opening": "tu",
	}, nil)
	want := map[string]any{
		"personne": "fixture-person", "canal_type": "chat_1a1", "tutoiement": "tu", //nolint:misspell // stored words
		"registre": "cordial", "longueur": "courte", "emojis": "rare", "confiance": "moyenne", "ouverture": "tu", //nolint:misspell // stored words
	}
	if len(refusals) != 0 || !reflect.DeepEqual(item, want) {
		t.Fatalf("item = %v, refusals = %v", item, refusals)
	}
}

func TestStyleItemStoredRefusesFormerWords(t *testing.T) {
	item, refusals := styleItemStored(map[string]any{
		"personne": "fixture-person", "channel_type": "chat_1a1", "address_form": "tu", //nolint:misspell // former words
	}, nil)
	all := strings.Join(refusals, "\n")
	for _, current := range []string{`"person"`, `"one_on_one_chat"`, `"informal_address"`} {
		if !strings.Contains(all, current) {
			t.Errorf("refusals %q do not name %s", refusals, current)
		}
	}
	if len(refusals) != 3 || item["personne"] != "fixture-person" { //nolint:misspell // stored field name
		t.Errorf("item = %v, refusals = %q", item, refusals)
	}
}

func TestStyleCorrectionsStored(t *testing.T) {
	var items []string
	for _, raw := range []string{"address_form=informal_address", "length=short", "opening=never"} {
		item, err := correctionKey(raw)
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	stored, refusals := styleCorrectionsStored(items, nil)
	want := []string{"tutoiement=tu", "longueur=courte", "ouverture=never"} //nolint:misspell // stored words
	if len(refusals) != 0 || !reflect.DeepEqual(stored, want) {
		t.Fatalf("corrections = %q, refusals = %q", stored, refusals)
	}
	_, refusals = styleCorrectionsStored([]string{"longueur=courte", "tutoiement=tu"}, nil) //nolint:misspell // former words
	all := strings.Join(refusals, "\n")
	if len(refusals) != 2 || !strings.Contains(all, `"short"`) || !strings.Contains(all, `"informal_address"`) {
		t.Errorf("refusals = %q", refusals)
	}
	for _, raw := range []string{"address=x", "confidence=high"} {
		got, err := correctionKey(raw)
		if err != nil || got != raw {
			t.Errorf("correctionKey(%q) = %q, %v; want %q unchanged", raw, got, err, raw)
		}
	}
	if _, err := correctionKey("tutoiement=tu"); err == nil || !strings.Contains(err.Error(), "address_form") { //nolint:misspell // former word
		t.Errorf("correctionKey(tutoiement=tu): err = %v, want refusal naming address_form", err)
	}
}
