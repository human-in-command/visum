package store

import (
	"slices"
	"testing"
)

func TestAddressesAmong(t *testing.T) {
	got := addressesAmong([]string{" Sealed@Example.com", "open@example.com"},
		map[string]bool{"sealed@example.com": true})
	if !slices.Equal(got, []string{" Sealed@Example.com"}) {
		t.Errorf("got %v", got)
	}
}
