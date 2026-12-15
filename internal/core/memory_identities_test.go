// Pure unit tests of by-name identity attachments (ported from TestRattacheesParLeNom of
// tests/test_identites.py): type and instant matching, the legacy type name, merges followed,
// loops that never hang, and the known-attribute english names.
package core

import "testing"

var identityRows = []IdentityLinkRow{
	{ID: 10, PersonID: 1, Type: "compte_id", CreatedAt: "2026-10-16T08:00:01Z"},
	{ID: 11, PersonID: 1, Type: "mail", CreatedAt: "2026-10-16T08:00:01Z"},
	{ID: 12, PersonID: 1, Type: "compte_id", CreatedAt: "2026-11-16T08:00:00Z"},
	{ID: 13, PersonID: 2, Type: "compte_id", CreatedAt: "2026-10-16T08:00:00Z"},
}

func linkedByName(after string, lineID int64, merges map[int64]int64) map[int64]bool {
	journal := []IdentityJournalRow{{LineID: lineID, After: after, At: "2026-10-16T08:00:00Z"}}
	return IdentitiesLinkedByName(journal, identityRows, merges)
}

func TestIdentitiesLinkedByNameTypeAndInstant(t *testing.T) {
	if got := linkedByName("graph:compte_id", 1, nil); !got[10] || len(got) != 1 {
		t.Fatalf("the account id born with the line: %v", got)
	}
	if got := linkedByName("graph:mail", 1, nil); !got[11] || len(got) != 1 {
		t.Fatalf("the address born with the line: %v", got)
	}
	if got := linkedByName("graph:aad_id", 1, nil); !got[10] {
		t.Fatalf("the legacy type name reads as compte_id: %v", got)
	}
	if got := linkedByName("graph:mail", 2, nil); len(got) != 0 {
		t.Fatalf("another person: %v", got)
	}
	// past the tolerance nothing attaches
	journal := []IdentityJournalRow{{LineID: 1, After: "graph:compte_id", At: "2026-10-16T08:05:00Z"}}
	if got := IdentitiesLinkedByName(journal, identityRows, nil); len(got) != 0 {
		t.Fatalf("five minutes later is too far: %v", got)
	}
}

func TestIdentitiesLinkedByNameThroughAMerge(t *testing.T) {
	if got := linkedByName("graph:mail", 7, map[int64]int64{7: 1}); !got[11] {
		t.Fatalf("an identity follows the kept card: %v", got)
	}
	if got := FinalPersonID(1, map[int64]int64{1: 2, 2: 1}); got != 1 {
		t.Fatalf("a loop never hangs: %d", got)
	}
	if got := FinalPersonID(1, map[int64]int64{1: 2, 2: 9, 9: 12}); got != 12 {
		t.Fatalf("to the final person: %d", got)
	}
}

func TestFactAttributeEnglishNames(t *testing.T) {
	cases := map[string]string{
		"fonction": "function", "organisation": "organization", "entite": "entity",
		"lien_titulaire": "owner_link", "consigne": "instruction", "regles_assistant": "assistant_rules",
		"custom": "custom",
	}
	for stored, want := range cases {
		if got := FactAttributeEnglish(stored); got != want {
			t.Errorf("FactAttributeEnglish(%q) = %q want %q", stored, got, want)
		}
	}
	if got := FactAttributeInternal("function"); got != "fonction" {
		t.Fatalf("back to the stored name: %q", got)
	}
	if got := FactAttributeInternal("custom"); got != "custom" {
		t.Fatalf("a free name passes: %q", got)
	}
	if got := TrustLevelEnglish("a_qualifier"); got != "to_qualify" {
		t.Fatalf("trust level: %q", got)
	}
	if got := TrustLevelEnglish("haute"); got != "high" {
		t.Fatalf("trust level: %q", got)
	}
}
