// Pure string-level tests for the sealed-derived filtering of the style and learning reads (#695, #352):
// each built query carries the matching unsealed condition with the right alias. No database.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

func TestStyleReadsHideSealed(t *testing.T) {
	assertSQL(t, "styleShowSQL", styleShowSQL(), unsealedStyleCondition("st"))
	if !strings.Contains(styleShowSQL(), "WHERE st.id=?") {
		t.Errorf("styleShowSQL must keep its id parameter, got %q", styleShowSQL())
	}
	assertSQL(t, "styleToValidateSQL", styleToValidateSQL(), unsealedStyleCondition("st"))
	for _, part := range []string{"st.statut='propose'", "st.valide_au IS NULL"} {
		if !strings.Contains(styleToValidateSQL(), part) {
			t.Errorf("styleToValidateSQL must keep %q, got %q", part, styleToValidateSQL())
		}
	}
}

func TestStyleListCutoffFromCarriesAlias(t *testing.T) {
	// The joined listing filters with `st.`; the cutoff count must alias the bare table the same way.
	where := " WHERE " + unsealedStyleCondition("st")
	if !strings.Contains("style_titulaire st"+where, "st.personne_id") {
		t.Errorf("the cutoff FROM must alias style_titulaire as st, got %q", where)
	}
}

func TestLearningReadsHideSealed(t *testing.T) {
	for name, sql := range map[string]string{
		"learningReceivedSQL":  learningReceivedSQL(),
		"learningSentMailsSQL": learningSentMailsSQL(),
		"learningSentChatsSQL": learningSentChatsSQL(),
	} {
		assertSQL(t, name, sql, unsealedMessageCondition("m"))
	}
	assertSQL(t, "learningPreflightRecipientsSQL", learningPreflightRecipientsSQL(), unsealedPreflightCondition("preflight"))
	assertSQL(t, "learningFreeTopicsSQL", learningFreeTopicsSQL(), unsealedPreflightCondition("preflight"))
	assertSQL(t, "learningPersonStylesSQL", learningPersonStylesSQL(), unsealedStyleCondition("style_titulaire"))
	assertSQL(t, "learningPeopleRowsSQL", learningPeopleRowsSQL(),
		"id NOT IN ("+sealedPersonIDsSQL+")")
	assertSQL(t, "learningCasesSQL", learningCasesSQL(), unsealedCaseCondition("d"))
	assertSQL(t, "learningCandidateRowsSQL", learningCandidateRowsSQL(), unsealedCandidateGroupCondition("v_candidats"))
	assertSQL(t, "learningCorrectionRowsSQL", learningCorrectionRowsSQL("1=1"), unsealedProposalCondition("p"))
	assertSQL(t, "learningWrittenSQL(style)", learningWrittenSQL("style_titulaire"), unsealedStyleCondition("style_titulaire"))
	if strings.Contains(learningWrittenSQL("fait_personne"), "scelle_le") {
		t.Error("owner facts carry no sealed condition")
	}
	assertSQL(t, "learningDormantSQL", learningDormantSQL(), unsealedPreflightCondition("p"))
	assertSQL(t, "learningMisfollowedSQL", learningMisfollowedSQL("1=1"), unsealedProposalCondition("sdp"))
}
