// What a key closes and reads at a checkpoint (#797). Pure: the rows are given, no database is opened.

package store

import (
	"slices"
	"strings"
	"testing"

	"github.com/human-in-command/visum/internal/core"
)

func TestAKeyMarksItsOwnSendsAtACheckpointClose(t *testing.T) {
	for by, want := range map[core.KeyCaller][]int64{
		{ID: 3, Role: core.RoleDrafter}: {1},
		{ID: 3, Role: core.RoleSender}:  {1},
		{ID: 9, Role: core.RoleOwner}:   {1, 2, 3},
		{ID: 9, Role: core.RoleAdmin}:   {1, 2, 3},
		{}:                              {1, 2, 3},
	} {
		if got := (&DB{keyCaller: by}).reportedAtClose(deliveryRows(), nil); !slices.Equal(got, want) {
			t.Errorf("%+v: got %v, want %v", by, got, want)
		}
	}
}

// Two keys with their own cursor mark none of each other's sends, whatever their role.
func TestAKeyMarksNothingOfAnotherCursor(t *testing.T) {
	holders := core.CursorHolders{3: nil, 9: nil}
	owner := &DB{keyCaller: core.KeyCaller{ID: 9, Role: core.RoleOwner}}
	for _, id := range owner.reportedAtClose(deliveryRows(), holders) {
		if id == 1 { // the send of key 3
			t.Errorf("key 9 marks the send of key 3")
		}
	}
}

// The cut reads the creator of the send and of its mandate: both reads must select them.
func TestCheckpointReadsSelectTheCreatorKeys(t *testing.T) {
	if !strings.Contains(closeReportsSQL(false), "e.client_key_id") {
		t.Error("checkpoint close does not read the creator of a send")
	}
	for _, column := range []string{"e.client_key_id", "m.client_key_id AS " + mandateKeyColumn} {
		if !strings.Contains(autoReportsSQL(), column) {
			t.Errorf("auto reports do not read %s", column)
		}
	}
}
