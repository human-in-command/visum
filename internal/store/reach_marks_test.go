//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestMarkReadsTheMailThroughTheCut(t *testing.T) {
	for name, query := range map[string]string{"mail": markMailSQL, "problems": markProblemsSQL} {
		if strings.Contains(query, "main.") || !regexp.MustCompile(`(FROM|JOIN) message m\b`).MatchString(query) {
			t.Errorf("%s does not read the message through the cut: %s", name, query)
		}
	}
	if !slices.Contains(ReachShadowedTables(), "message") {
		t.Error("message is not cut")
	}
}

func TestApprovalUseIsReadAroundTheCut(t *testing.T) {
	for _, query := range approvalUsedQueries {
		if !strings.Contains(query, "FROM main.") {
			t.Errorf("read through the cut: %s", query)
		}
	}
}

func TestUnmarkedMailSQL(t *testing.T) {
	query := unmarkedMailSQL()
	for _, want := range []string{triageOpenWhere("m"), "FROM message m", "k.message_id IS NULL", "m.cree_le>=?"} {
		if !strings.Contains(query, want) {
			t.Errorf("missing %q in %s", want, query)
		}
	}
}
