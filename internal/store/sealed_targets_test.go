package store

import (
	"slices"
	"strings"
	"testing"
)

func TestAddressesAmong(t *testing.T) {
	got := addressesAmong([]string{" Sealed@Example.com", "open@example.com"},
		map[string]bool{"sealed@example.com": true})
	if !slices.Equal(got, []string{" Sealed@Example.com"}) {
		t.Errorf("got %v", got)
	}
}

func TestChannelSealedSQLUsesPreparedTable(t *testing.T) {
	got := channelSealedSQL()
	want := "SELECT COUNT(*) FROM " + sealedChannelsTable + " WHERE id=?"
	if got != want {
		t.Fatalf("channelSealedSQL() = %q, want %q", got, want)
	}
	if strings.Contains(got, sealedChannelIDsSQL()) {
		t.Errorf("channelSealedSQL() must not embed sealedChannelIDsSQL: %s", got)
	}
}
