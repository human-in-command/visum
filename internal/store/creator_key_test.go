// Which rows record the client key that created them (#796): pre-flights, proposals and sends, and no other. No test
// opens a database.

package store

import (
	"reflect"
	"testing"
)

func TestWithCreatorKeyNamesTheKeyOnPreflightsProposalsAndSends(t *testing.T) {
	for _, table := range []string{"preflight", "proposition", "envoi"} {
		in := []Field{{Name: "canal_id", Value: int64(3)}}
		want := []Field{{Name: "canal_id", Value: int64(3)}, {Name: "client_key_id", Value: int64(7)}}
		if got := withCreatorKey(table, 7, in); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", table, got, want)
		}
	}
}

func TestWithCreatorKeyLeavesACallWithoutAKeyAlone(t *testing.T) {
	in := []Field{{Name: "canal_id", Value: int64(3)}}
	if got := withCreatorKey("envoi", 0, in); !reflect.DeepEqual(got, in) {
		t.Errorf("without a key: got %v, want %v", got, in)
	}
}

func TestWithCreatorKeyLeavesTheOtherTablesAlone(t *testing.T) {
	in := []Field{{Name: "nom", Value: "x"}}
	if got := withCreatorKey("personne", 7, in); !reflect.DeepEqual(got, in) {
		t.Errorf("another table: got %v, want %v", got, in)
	}
}
