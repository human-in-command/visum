package core

import (
	"slices"
	"testing"
	"time"
)

func TestTrialTablesAreClassifiedOnce(t *testing.T) {
	seen := map[string]bool{}
	for _, action := range []TrialTableAction{TrialTableKept, TrialTableEmptied, TrialTableScrubbed} {
		for _, table := range TrialTables(action) {
			if seen[table] {
				t.Errorf("%s is classified twice", table)
			}
			seen[table] = true
		}
	}
}

func TestTrialSecretsNeverStay(t *testing.T) {
	for table, want := range map[string]TrialTableAction{
		"secret":            TrialTableEmptied,
		"client_key_wake":   TrialTableEmptied,
		"wake_subscription": TrialTableEmptied,
		"piece_fichier":     TrialTableEmptied,
		"client_key":        TrialTableScrubbed,
		"curseur":           TrialTableScrubbed,
		"client_key_reach":  TrialTableKept,
	} {
		if got, known := TrialActionOf(table); !known || got != want {
			t.Errorf("%s: got %d (known %t), want %d", table, got, known, want)
		}
	}
}

func TestUnclassifiedTrialTables(t *testing.T) {
	got := UnclassifiedTrialTables([]string{"message", "zeta_new", "sqlite_sequence", "alpha_new"})
	if !slices.Equal(got, []string{"alpha_new", "zeta_new"}) {
		t.Errorf("got %v", got)
	}
}

func TestTrialCopyNameIsNotABackupName(t *testing.T) {
	at := time.Date(2026, 3, 4, 5, 6, 0, 0, time.UTC)
	first := FreeTrialCopyName(at, func(string) bool { return false })
	second := FreeTrialCopyName(at, func(name string) bool { return name == first })
	if first != "visum-trial-20260304-0506.db" || second != "visum-trial-20260304-0506_02.db" {
		t.Errorf("got %q then %q", first, second)
	}
	if IsBackupName(first) || IsBackupName(second) {
		t.Error("a trial copy would enter the rotation of the backups")
	}
	if FreeTrialCopyName(at, func(string) bool { return true }) != "" {
		t.Error("a full minute still gave a name")
	}
}
