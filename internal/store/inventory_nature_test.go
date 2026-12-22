// Pure tests of the options of `person inventory`: the nature filter (issue #671), whose SQL
// condition keeps the collection default (humain, every new sender is created so), filters on a
// known nature and refuses anything else; and the refusal of an unknown sort or status before any
// read (#759). No database, no server.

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

// TestInventoryOptionsWhere proves the options are checked before any read: the defaults pass, an
// unknown sort, status or nature is refused with its own error, and a valid set answers the nature
// condition.
func TestInventoryOptionsWhere(t *testing.T) {
	if where, err := inventoryOptionsWhere(InventoryOptions{}); err != nil || where != "nature='humain'" {
		t.Fatalf("the defaults: %q %v", where, err)
	}
	where, err := inventoryOptionsWhere(InventoryOptions{Sort: "recent", Status: "sans_mandat", Nature: "machine"})
	if err != nil || where != "nature='machine'" {
		t.Fatalf("a valid set: %q %v", where, err)
	}
	refusals := []struct {
		opts InventoryOptions
		want error
	}{
		{InventoryOptions{Sort: "size"}, ErrInvalidInventorySort},
		{InventoryOptions{Status: "done"}, ErrInvalidInventoryStatus},
		{InventoryOptions{Nature: "robot"}, ErrInvalidInventoryNature},
	}
	for _, tc := range refusals {
		if _, err := inventoryOptionsWhere(tc.opts); !errors.Is(err, tc.want) {
			t.Errorf("%+v: got %v, want %v", tc.opts, err, tc.want)
		}
	}
}
