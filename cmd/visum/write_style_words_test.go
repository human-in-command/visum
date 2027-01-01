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
