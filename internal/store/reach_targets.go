// A sealed person or message is unknown to a key with a reach (#911); without a reach nothing changes.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import "context"

// Adds the sealed persons to the cut of the people, which already stands.
func (d *DB) reachPersonCondition(alias string) string {
	if d.reach == nil {
		return "1=1"
	}
	return alias + ".id NOT IN (" + sealedPersonIDsSQL + ")"
}

// ReachHidesPerson says a key with a reach is answered as if this person did not exist: a sealed one.
func (d *DB) ReachHidesPerson(ctx context.Context, personID int64) (bool, error) {
	if d.reach == nil {
		return false, nil
	}
	return d.AnyPersonSealed(ctx, []int64{personID})
}
