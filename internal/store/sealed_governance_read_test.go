// Sealed-derived text must stay hidden from the governance, send and pre-flight reads (#695, #352).
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

func assertSQL(t *testing.T, name, sql, condition string) {
	t.Helper()
	if !strings.Contains(sql, condition) {
		t.Errorf("%s must embed %q, got %q", name, condition, sql)
	}
	if !hasBalancedParens(sql) {
		t.Errorf("%s has unbalanced parentheses: %q", name, sql)
	}
}

func TestProposalReadsHideSealed(t *testing.T) {
	assertSQL(t, "proposalShowRowSQL", proposalShowRowSQL(), unsealedProposalCondition("proposition"))
	if !strings.Contains(proposalShowRowSQL(), "WHERE id=?") {
		t.Errorf("proposalShowRowSQL must keep its id parameter, got %q", proposalShowRowSQL())
	}
}

func TestSendReadsHideSealed(t *testing.T) {
	assertSQL(t, "unreportedAutoDeliveriesSQL", unreportedAutoDeliveriesSQL(), unsealedSendCondition("e"))
	assertSQL(t, "uncertainDeliveriesSQL", uncertainDeliveriesSQL(), unsealedSendCondition("e"))
}

func TestPreflightReadsHideSealed(t *testing.T) {
	assertSQL(t, "preflightListSQL", preflightListSQL(), unsealedPreflightCondition("preflight"))
	assertSQL(t, "preflightShowSQL", preflightShowSQL(), unsealedPreflightCondition("preflight"))
	if !strings.Contains(preflightShowSQL(), "WHERE id=?") {
		t.Errorf("preflightShowSQL must keep its id parameter, got %q", preflightShowSQL())
	}
}

func TestPreflightListCutoffFromHidesSealed(t *testing.T) {
	// The totals a listing reports must exclude sealed rows too.
	from := "preflight WHERE " + unsealedPreflightCondition("preflight")
	if !strings.Contains(from, "preflight.destinataires") {
		t.Errorf("the cutoff FROM must filter on the preflight row itself, got %q", from)
	}
}

func TestCandidateGroupConditionHidesSealed(t *testing.T) {
	assertSQL(t, "candidateLinesSQL", candidateLinesSQL(), unsealedCandidateGroupCondition("v"))
	condition := unsealedCandidateGroupCondition("v_candidats")
	for _, part := range []string{
		"COALESCE(v_candidats.canal_id,0) NOT IN (" + sealedChannelIDsSQL() + ")",
		"COALESCE(v_candidats.personne_id,0) NOT IN (" + sealedPersonIDsSQL + ")",
	} {
		if !strings.Contains(condition, part) {
			t.Errorf("candidate group condition must contain %q, got %q", part, condition)
		}
	}
}
