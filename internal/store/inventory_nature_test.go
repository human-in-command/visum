// Pure tests of the nature filter of `person inventory --nature` (issue #671): the SQL condition
// keeps the collection default (humain, every new sender is created so), a known nature filters on
// it, and anything else is refused. No database, no server.

//nolint:misspell // the stored natures shared with Python are French, byte for byte
package store

import (
	"errors"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

// TestInventoryNatureWhere proves the pure condition builder of the nature filter: the empty
// filter keeps the collection default, each stored nature filters on itself, and the rest is
// refused with ErrInvalidInventoryNature.
func TestInventoryNatureWhere(t *testing.T) {
	if where, err := InventoryNatureWhere(""); err != nil || where != "nature='humain'" {
		t.Errorf("empty nature: %q %v, want the collection default nature='humain'", where, err)
	}
	for _, nature := range core.PersonNatures {
		where, err := InventoryNatureWhere(nature)
		if err != nil {
			t.Fatalf("nature %q: unexpected refusal: %v", nature, err)
		}
		want := "nature='" + nature + "'"
		if where != want {
			t.Errorf("nature %q: condition %q, want %q", nature, where, want)
		}
	}
	for _, unknown := range []string{"robot", "HUMAIN", "humain "} {
		_, err := InventoryNatureWhere(unknown)
		if !errors.Is(err, ErrInvalidInventoryNature) {
			t.Errorf("nature %q: got %v, want ErrInvalidInventoryNature", unknown, err)
		}
	}
}
