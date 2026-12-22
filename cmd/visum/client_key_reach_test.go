// Pure tests of the reach of a client key on the command line (#721): every reach-aware leaf is a leaf of the
// catalogue, the gate finds the leaf of an internal command name, and the reach answers its spaces and accounts. No
// SQLite database is opened.
package main

import (
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
	"github.com/human-in-command/visum/internal/store"
)

func TestEveryReachAwareLeafIsACatalogueLeaf(t *testing.T) {
	cat, err := loadHelpCatalogue()
	if err != nil {
		t.Fatalf("catalogue: %v", err)
	}
	for _, leaf := range reachAwareLeaves() {
		entry, ok := cat.Commands[leaf]
		if !ok || entry.Kind != "leaf" {
			t.Errorf("%s is not a leaf of the catalogue", leaf)
			continue
		}
		internal := strings.TrimPrefix(entry.Description.Key, "cmd.")
		if got := catalogueLeafOf(internal); got != leaf {
			t.Errorf("the gate reads %q as %q, want %q", internal, got, leaf)
		}
	}
}

func TestCatalogueLeafOfAnInternalName(t *testing.T) {
	for internal, want := range map[string]string{ //nolint:misspell // internal command names, shared with Python
		"reveil voir": "wakeup show", "etat": "state", "accueil": "welcome", "a-traiter": "to-handle", //nolint:misspell // internal command names
		"cle-client perimetre": "client-key scope", "recherche": "search", "nothing at all": "", "": "", //nolint:misspell // internal command names
	} {
		if got := catalogueLeafOf(internal); got != want {
			t.Errorf("%q: got %q, want %q", internal, got, want)
		}
	}
}

func TestClientKeyScopeArgumentParsing(t *testing.T) {
	parsed := parseClientKeyLeaf(t, "scope", "3", "--space", "work", "--account", "home-mail", "--space", "lab")
	if parsed.errReason != "" || len(parsed.unknown) != 0 {
		t.Fatalf("scope: %+v", parsed)
	}
	if parsed.posInt(0) != 3 || strings.Join(parsed.all("espace"), ",") != "work,lab" || //nolint:misspell // internal dest name
		strings.Join(parsed.all("compte"), ",") != "home-mail" { //nolint:misspell // internal dest name
		t.Errorf("scope values: %+v", parsed)
	}
	parsed = parseClientKeyLeaf(t, "scope", "3", "--clear")
	if !parsed.flag("vider") || parsed.has("espace") { //nolint:misspell // internal dest names
		t.Errorf("scope --clear: %+v", parsed)
	}
	parsed = parseClientKeyLeaf(t, "create", "--label", "lab-agent", "--role", "owner", "--space", "lab")
	if parsed.text("libelle") != "lab-agent" || strings.Join(parsed.all("espace"), ",") != "lab" { //nolint:misspell // internal dest names
		t.Errorf("create with a reach: %+v", parsed)
	}
}

func TestClientKeyReachValue(t *testing.T) {
	tr, err := core.NewTranslator("en")
	if err != nil {
		t.Fatalf("translator: %v", err)
	}
	encode := func(v core.Value) string {
		t.Helper()
		text, err := core.EncodeJSON(core.Translate(v, tr), false)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		return text
	}
	if got := encode(clientKeyReachValue(nil)); got != `{"unrestricted":true,"spaces":[],"accounts":[]}` {
		t.Errorf("no reach: %s", got)
	}
	space, account := int64(1), int64(4)
	got := encode(clientKeyReachValue([]store.ClientKeyReachRow{
		{SpaceID: &space, SpaceSlug: "work"}, {AccountID: &account, AccountSlug: "home-mail"},
	}))
	if got != `{"unrestricted":false,"spaces":["work"],"accounts":["home-mail"]}` {
		t.Errorf("a reach: %s", got)
	}
}
