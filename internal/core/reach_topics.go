// Topics under a reach (#929): they are the owner's and not cut by space.

package core

type TopicFacts struct {
	Attached []int64 // the spaces the owner attached it to, none for a shared one
	UsedHere bool
	Used     bool
}

type TopicAccess struct {
	Named  bool
	Listed bool
	Own    bool
}

// Attached elsewhere only, a topic is as if it did not exist for this reach.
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
