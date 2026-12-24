// Pure test of the account lists a message names to a key with a reach.
package core

import (
	"errors"
	"strings"
	"testing"
)

func TestAccountListsFollowTheReach(t *testing.T) {
	tr, err := NewTranslator(LangEnglish)
	if err != nil {
		t.Fatal(err)
	}
	refusal := func() string {
		_, err := ChooseSource([]Compte{{Slug: "acc-a"}, {Slug: "acc-b"}}, "gone", "", "", "demo", tr)
		if err == nil {
			t.Fatal("an unknown account is refused")
		}
		var refused *AppError
		if !errors.As(err, &refused) {
			t.Fatal(err)
		}
		return refused.Reason
	}
	if got := refusal(); !strings.Contains(got, "acc-a, acc-b") {
		t.Errorf("without a reach the list is whole: %s", got)
	}
	tr.NameOnlyAccounts(map[string]bool{"acc-b": true})
	if got := refusal(); strings.Contains(got, "acc-a") || !strings.Contains(got, "acc-b") {
		t.Errorf("a reach names its own accounts only: %s", got)
	}
	if got := tr.Format("{accounts}", StringParam("accounts", "acc-a")); got != "-" {
		t.Errorf("no account in reach: %s", got)
	}
}
