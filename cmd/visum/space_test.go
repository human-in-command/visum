// Pure unit tests of `visum space list` value shaping and rendering (no database opened).
package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestSpaceGroupDecl(t *testing.T) {
	g := groupDeclOf("space")
	if g.object != "space" {
		t.Fatalf("object = %q, want space", g.object)
	}
	if !slices.Equal(g.order, []string{"list"}) {
		t.Fatalf("verbs = %v, want [list]", g.order)
	}
	if got := g.verbs["list"].internal; got != "espace lister" {
		t.Fatalf("internal = %q, want espace lister", got)
	}
}

func TestSpaceListDataJSONAndText(t *testing.T) {
	tr, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	res := store.SpaceListResult{
		Spaces: []store.SpaceLine{
			{
				ID:       1,
				Slug:     "pro",
				Name:     "Larkspur",
				Category: "pro",
				Accounts: []store.SpaceAccountLine{
					{Slug: "work-m365", Connector: "m365"},
				},
			},
			{
				ID:       2,
				Slug:     "perso",
				Name:     "Home",
				Category: "perso",
				Accounts: []store.SpaceAccountLine{},
			},
		},
		Total: 2,
	}
	translated := core.Translate(spaceListData(res), tr)
	encoded, err := core.EncodeJSON(translated, true)
	if err != nil {
		t.Fatalf("EncodeJSON: %v", err)
	}
	for _, want := range []string{
		`"spaces":`, `"id": 1`, `"slug": "pro"`, `"name": "Larkspur"`,
		`"category": "work"`, `"accounts":`, `"slug": "work-m365"`, `"connector": "m365"`,
		`"category": "personal"`, `"total": 2`,
	} {
		if !strings.Contains(encoded, want) {
			t.Errorf("JSON missing %q:\n%s", want, encoded)
		}
	}
	text := core.RenderText(translated, core.LangEnglish)
	for _, want := range []string{
		"spaces:", "id: 1", "slug: pro", "name: Larkspur", "category: work",
		"accounts:", "slug: work-m365", "connector: m365", "accounts: []", "total: 2",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text missing %q:\n%s", want, text)
		}
	}
}

func TestSpaceListDataEmpty(t *testing.T) {
	tr, err := core.NewTranslator(core.LangEnglish)
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	translated := core.Translate(spaceListData(store.SpaceListResult{Spaces: []store.SpaceLine{}}), tr)
	encoded, err := core.EncodeJSON(translated, true)
	if err != nil {
		t.Fatalf("EncodeJSON: %v", err)
	}
	if !strings.Contains(encoded, `"spaces": []`) || !strings.Contains(encoded, `"total": 0`) {
		t.Errorf("empty JSON unexpected:\n%s", encoded)
	}
}
