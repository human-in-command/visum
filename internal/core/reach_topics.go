// The topics under a client key's reach (#929): who may name one, and who is shown it. Topics are the owner's, not
// partitioned by space; the owner may attach one to spaces.

package core

// TopicFacts is what decides what a reach makes of one topic.
type TopicFacts struct {
	Attached []int64 // the spaces the owner attached it to, none for a shared one
	UsedHere bool    // a message of the reach carries it
	Used     bool    // any message carries it
}

// TopicAccess is what a key with a reach may do with a topic.
type TopicAccess struct {
	Named  bool // typed by name or number, it is found
	Listed bool // shown unasked: `topic list`, the topics of a person, the free words of `brief --about`
	Own    bool // its rules and notes are the key's to read
}

// TopicInReach decides one topic for a reach over these spaces. Attached elsewhere only, it is as if it did not
// exist. Else it is named; it is the key's own when attached to one of its spaces or carried there; and it is listed
// when its own or when no message carries it yet.
func TopicInReach(t TopicFacts, spaces map[int64]bool) TopicAccess {
	here := false
	for _, id := range t.Attached {
		here = here || spaces[id]
	}
	if len(t.Attached) > 0 && !here {
		return TopicAccess{}
	}
	own := here || t.UsedHere
	return TopicAccess{Named: true, Own: own, Listed: own || !t.Used}
}
