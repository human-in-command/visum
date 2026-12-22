// Which rows record the client key that created them (#796): pre-flights, proposals and sends, and no other. No test
// opens a database.

package store

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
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

// The cap of a key counts the sends that name it (#797): a send, a reaction or a calendar write inserted by a
// statement of its own would name none and escape the cap.
func TestNoSendIsInsertedAroundTheCreatorKey(t *testing.T) {
	raw := regexp.MustCompile(`(?i)INSERT\s+(OR\s+\w+\s+)?INTO\s+(main\.)?(envoi|preflight|proposition)\b`)
	if !raw.MatchString("INSERT INTO main.envoi (canal_id) VALUES (?)") {
		t.Fatal("the pattern finds no insert at all")
	}
	for _, dir := range []string{".", "../../cmd/visum"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no source in %s: %v", dir, err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if found := raw.Find(source); found != nil {
				t.Errorf("%s: %q: insert through insertOnConn, which records the client key", file, found)
			}
		}
	}
}
