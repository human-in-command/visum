// A row a key's reach does not show is answered as a missing one (#796): no label, and nothing says it is there.
// No test opens a database.

package core

import (
	"errors"
	"strings"
	"testing"
)

func TestARowNotShownAnswersAsAMissingOne(t *testing.T) {
	tr := testTranslator(t)
	by := KeyCaller{ID: 4, Role: RoleSender}
	other := RowCreator{KeyID: 3, Label: "Alpha"}
	for _, table := range []string{OwnedPreflight, OwnedProposal} {
		row := Designation{Table: table, ID: 7}
		// a target: the verb answers it as not found
		if err := UseRefusal(row, other, true, false, false, by, ApprovalAskBridge, tr); err != nil {
			t.Errorf("%s target: got %v", table, err)
		}
		// an approval: one refusal, whether the row is there or not
		there := UseRefusal(row, other, true, false, true, by, ApprovalAskBridge, tr)
		missing := UseRefusal(row, RowCreator{}, false, false, true, by, ApprovalAskBridge, tr)
		if there == nil || missing == nil || there.Error() != missing.Error() {
			t.Fatalf("%s cited: there %v, missing %v", table, there, missing)
		}
		if strings.Contains(there.Error(), "Alpha") {
			t.Errorf("%s cited: the label is named: %v", table, there)
		}
		var refusals, scoped *RefusalsError
		if !errors.As(there, &refusals) || !errors.As(ScopedApprovalRefusal(ApprovalAskBridge, tr), &scoped) ||
			refusals.Refusals[0].Code != scoped.Refusals[0].Code || refusals.Refusals[0].Reason != scoped.Refusals[0].Reason {
			t.Errorf("%s cited: not the one refusal of an approval: %v", table, there)
		}
	}
}

func TestARowShownKeepsItsRefusal(t *testing.T) {
	tr := testTranslator(t)
	by := KeyCaller{ID: 4, Role: RoleSender}
	row := Designation{Table: OwnedProposal, ID: 7}
	for _, cited := range []bool{false, true} {
		var refusals *RefusalsError
		err := UseRefusal(row, RowCreator{KeyID: 3, Label: "Alpha"}, true, true, cited, by, ApprovalAskBridge, tr)
		if !errors.As(err, &refusals) || refusals.Refusals[0].Code != CodeCreatedByAnotherKey ||
			!strings.Contains(refusals.Refusals[0].Reason, "Alpha") {
			t.Errorf("cited=%v: got %v", cited, err)
		}
		if err := UseRefusal(row, RowCreator{KeyID: 4}, true, true, cited, by, ApprovalAskBridge, tr); err != nil {
			t.Errorf("own row, cited=%v: got %v", cited, err)
		}
		if err := UseRefusal(row, RowCreator{}, false, true, cited, by, ApprovalAskBridge, tr); err != nil {
			t.Errorf("missing row without a reach, cited=%v: got %v", cited, err)
		}
	}
	if err := UseRefusal(row, RowCreator{}, false, false, true, KeyCaller{}, ApprovalAskBridge, tr); err != nil {
		t.Errorf("no key: got %v", err)
	}
}
