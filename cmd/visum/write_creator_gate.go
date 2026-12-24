// The gate of the creating key (#796), before any verb that writes runs: a pre-flight or a proposal the command line
// names is used by the key that created it, by an `owner` or `admin` key, or by a call without a key. What an approval
// names is checked where the approval is verified, in the store.

//nolint:misspell // the internal command and dest names are French, byte for byte
package main

import (
	"context"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// ownedRowsOf are the pre-flights and proposals the command line of a write names: the targets of writeTargetsOf, and
// the proposal `preflight open` binds. A reference that cannot be read names none. Pure.
func ownedRowsOf(internal string, v *leafValues) []core.Designation {
	targets, _ := writeTargetsOf(internal, v)
	if n, ok := v.intValue("proposition"); internal == "preflight ouvrir" && ok && n != 0 {
		targets = append(targets, writeTargetRef{targetProposal, strconv.FormatInt(n, 10)})
	}
	var rows []core.Designation
	for _, target := range targets {
		switch target.kind {
		case targetProposal:
			if id, err := strconv.ParseInt(strings.TrimSpace(target.ref), 10, 64); err == nil {
				rows = append(rows, core.Designation{Table: core.OwnedProposal, ID: id})
			}
		case targetPreflight:
			reference, readable := core.CalendarPreflightReference(target.ref)
			if !readable {
				continue
			}
			if id, err := core.ParsePreflightReference(reference); err == nil {
				rows = append(rows, core.Designation{Table: core.OwnedPreflight, ID: id})
			}
		}
	}
	return rows
}

// requireOwnedRows refuses a write on a pre-flight or a proposal another key created.
func requireOwnedRows(ctx context.Context, native nativeRead, internal string, v *leafValues) error {
	if native.db == nil {
		return nil
	}
	// an answer of the owner is recorded by the key that asked, a reach binding even a governing one (#909)
	if internal == "proposition decider" {
		return native.db.RequireDecidable(ctx, v.posInt(0))
	}
	for _, row := range ownedRowsOf(internal, v) {
		if err := native.db.RequireCreator(ctx, row.Table, row.ID); err != nil {
			return err
		}
	}
	return nil
}
