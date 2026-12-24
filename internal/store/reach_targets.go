// What a command opened to a key with a reach (#911) finds beyond the cut of the tables: a sealed person or message
// is unknown to it, and a topic, which the cut does not partition, is unknown when it is carried only out of reach.
// Without a reach every condition holds, and nothing changes.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import "context"

// reachTopicCondition keeps a row of `sujet` the call may name, alias naming it in the query: one carried by a message
// in reach, or by no message at all (a new topic needs a first one). Every lookup of a topic by what was typed takes
// it, so one carried only out of reach answers as one that does not exist.
func (d *DB) reachTopicCondition(alias string) string {
	if d.reach == nil {
		return "1=1"
	}
	return "(EXISTS (SELECT 1 FROM message rt WHERE rt.sujet_id=" + alias + ".id AND " +
		unsealedMessageCondition("rt") + ") OR NOT EXISTS (SELECT 1 FROM main.message am WHERE am.sujet_id=" + alias + ".id))"
}

// reachPersonCondition keeps a row of `personne` the call may name, alias naming it in the query. The cut of the
// people already stands: this adds the sealed ones.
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

// ReachHidesMessage says a key with a reach is answered as if this message did not exist: a sealed one. The cut of
// the reach decides the rest.
func (d *DB) ReachHidesMessage(ctx context.Context, messageID int64) (bool, error) {
	if d.reach == nil {
		return false, nil
	}
	return d.countsSome(ctx, "SELECT COUNT(*) FROM message WHERE id=? AND "+sealedMessageCondition("message"), messageID)
}

// ReachHidesChannel says a key with a reach is answered as if this conversation did not exist: a sealed one.
func (d *DB) ReachHidesChannel(ctx context.Context, channelID int64) (bool, error) {
	if d.reach == nil {
		return false, nil
	}
	return d.countsSome(ctx, "SELECT COUNT(*) FROM canal WHERE id=? AND "+sealedChannelCondition("canal"), channelID)
}

// namedTopic cuts a query of `sujet` that already has a condition to the topics the call may name.
func (d *DB) namedTopic() string {
	return " AND " + d.reachTopicCondition("sujet")
}
