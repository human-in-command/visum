// Pure unit tests of the sealed-derived-text exclusions of the wake-up, state and welcome
// reads (#695): the SQL fragments of the lot carry the matching unsealed condition, so
// all-sealed wake-ups, sealed sends and sealed styles never reach a read.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"strings"
	"testing"
)

func TestWakeupListConditionSQLExcludesSealed(t *testing.T) {
	open := wakeupListConditionSQL(false)
	if !strings.Contains(open, "suite IS NULL") {
		t.Fatalf("open listing lost its open-only filter: %s", open)
	}
	if !strings.Contains(open, unsealedWakeupCondition("reveil")) {
		t.Fatalf("open listing misses the sealed exclusion: %s", open)
	}
	every := wakeupListConditionSQL(true)
	if strings.Contains(every, "suite IS NULL") {
		t.Fatalf("--all listing must not filter on suite: %s", every)
	}
	if !strings.Contains(every, unsealedWakeupCondition("reveil")) {
		t.Fatalf("--all listing misses the sealed exclusion: %s", every)
	}
}

func TestWakeupVisibleMessageCountSQLExcludesSealed(t *testing.T) {
	if !strings.Contains(wakeupVisibleMessageCountSQL, unsealedMessageCondition("m")) {
		t.Fatalf("wake-up message count misses the sealed exclusion: %s", wakeupVisibleMessageCountSQL)
	}
}

func TestWelcomeSQLExcludesSealed(t *testing.T) {
	if !strings.Contains(welcomeOpenWakeupsSQL, unsealedWakeupCondition("reveil")) {
		t.Fatalf("welcome wake-ups miss the sealed exclusion: %s", welcomeOpenWakeupsSQL)
	}
	if !strings.Contains(welcomeStylesToValidateSQL, unsealedStyleCondition("style_titulaire")) {
		t.Fatalf("welcome style count misses the sealed exclusion: %s", welcomeStylesToValidateSQL)
	}
	if !strings.Contains(welcomeUncertainSendsSQL, unsealedSendCondition("envoi")) {
		t.Fatalf("welcome uncertain sends miss the sealed exclusion: %s", welcomeUncertainSendsSQL)
	}
}
