package core

import (
	"maps"
	"slices"
)

// Delivered: postponed messages already woken for this path, so none is told twice.
type WakeupPathState struct {
	OpenWakeupID      *int64
	OpenOwnerWakeupID *int64
	Paces             map[int64]ConversationPace
	Bursts            map[int64][]BurstMessage
	Delivered         map[int64]bool
	Reports           int64
	NewReports        int64
	Checkpoint        *OwnCheckpoint // nil takes the pass's own (a key with a reach has its own)
	Counts            *PointCounts
	Follows           map[int64]KeyFollow
}

type KeyFollow struct {
	Urgency  string
	Silent   bool
	Incoming bool
	ToScope  bool
}

func (f KeyFollow) applied(m WakeupMessage) WakeupMessage {
	m.Urgency, m.Incoming, m.ToScope = f.Urgency, f.Incoming, f.ToScope
	if f.Silent { // no mandate wakes it either
		m.AutoMandate, m.TopicsToQualify = false, nil
	}
	return m
}

// "" when the key's rule does not wake it.
func markOwnReasons(facts map[int64]WakeupRouteMessage, own map[int64]WakeupPathState, keys []subscribedKey) {
	for _, key := range keys {
		for id, follows := range own[key.ID].Follows {
			message, known := facts[id]
			if !known {
				continue
			}
			reasons := maps.Clone(message.OwnReasons)
			if reasons == nil {
				reasons = map[int64]string{}
			}
			reasons[key.ID] = WakeupReasonOf(follows.applied(message.WakeupMessage))
			message.OwnReasons = reasons
			facts[id] = message
		}
	}
}

func SilentForEveryClaimant(channel int64, silent map[int64]bool, claims map[int64]map[int64]bool) bool {
	claimants := 0
	for key, claimed := range claims {
		if key == MainWakeupKey || !claimed[channel] {
			continue
		}
		if !silent[key] {
			return false
		}
		claimants++
	}
	return claimants > 0
}

func pathFacts(facts map[int64]WakeupRouteMessage, follows map[int64]KeyFollow) map[int64]WakeupRouteMessage {
	if len(follows) == 0 {
		return facts
	}
	out := maps.Clone(facts)
	for id, f := range follows {
		if message, known := out[id]; known {
			message.WakeupMessage = f.applied(message.WakeupMessage)
			out[id] = message
		}
	}
	return out
}

type PointCounts struct {
	Backlog    CheckpointBacklog
	ReadingIDs []int64
}

type WakeupPathPlan struct {
	KeyID   int64
	Wakeups []PlannedWakeup
	Point   string
	OwnDay  bool
	Counts  *PointCounts
}

type RoutedWakeupPlan struct {
	Paths         []WakeupPathPlan
	Postponed     []PostponedConversation
	Done          []int64
	GapsTold      []int64
	HealthAlerted bool
}

// A key absent from own has no open wake-up and no pace of its own.
func PlanWakeupsByKey(state WakeupState, own map[int64]WakeupPathState, routing WakeupRouting,
	tr *Translator) (RoutedWakeupPlan, error) {
	keys := subscribedKeys(routing)
	if len(keys) == 0 {
		plan, err := PlanWakeups(state, tr)
		if err != nil {
			return RoutedWakeupPlan{}, err
		}
		return RoutedWakeupPlan{Paths: []WakeupPathPlan{{Wakeups: plan.Wakeups}}, Postponed: plan.Postponed,
			Done: plannedMessageIDs(plan.Wakeups), GapsTold: plan.GapsTold, HealthAlerted: plan.HealthAlerted}, nil
	}
	out := RoutedWakeupPlan{Postponed: []PostponedConversation{}}
	planned := []int64{}
	markOwnReasons(routing.Messages, own, keys)
	for _, path := range wakeupPaths(keys) {
		plan, err := PlanWakeups(pathState(state, path, own[path]), tr)
		if err != nil {
			return RoutedWakeupPlan{}, err
		}
		ofPath := routing
		ofPath.Messages = pathFacts(routing.Messages, own[path].Follows)
		routed, err := RouteWakeups(plan.Wakeups, ofPath, tr)
		if err != nil {
			return RoutedWakeupPlan{}, err
		}
		kept := WakeupPathPlan{KeyID: path, Wakeups: []PlannedWakeup{}, Point: state.Checkpoint, Counts: own[path].Counts}
		if c := own[path].Checkpoint; c != nil {
			kept.Point, kept.OwnDay = c.Point, true
		}
		// a key with a reach is told a checkpoint from its own counts only, never from the installation's
		borrowed := own[path].Checkpoint == nil && slices.ContainsFunc(keys, func(k subscribedKey) bool {
			return k.ID == path && k.Reach != nil
		})
		for _, share := range routed {
			if share.KeyID == path && (!borrowed || share.Wakeup.Reason != WakeupCheckpoint) {
				kept.Wakeups = append(kept.Wakeups, share.Wakeup)
			}
		}
		if path == MainWakeupKey {
			kept.Wakeups = keepSharedCheckpoint(kept.Wakeups, plan.Wakeups, state, own[path], tr)
		}
		planned = append(planned, plannedMessageIDs(kept.Wakeups)...)
		out.Paths = append(out.Paths, kept)
		out.Postponed = mergePostponed(out.Postponed, pathPostponed(plan.Postponed, path, keys, routing.Messages))
		out.GapsTold, out.HealthAlerted = plan.GapsTold, plan.HealthAlerted
	}
	out.Done = doneMessages(state.PostponedMessages, planned, out.Postponed, own, keys, routing.Messages)
	return out, nil
}

// Kept for visum#912: while sends wait on the shared cursor, a key with no reach lists only its own,
// so the others are announced here.
func keepSharedCheckpoint(kept, planned []PlannedWakeup, state WakeupState, own WakeupPathState,
	tr *Translator) []PlannedWakeup {
	isCheckpoint := func(w PlannedWakeup) bool { return w.Reason == WakeupCheckpoint }
	at := slices.IndexFunc(planned, isCheckpoint)
	if own.Reports == 0 || at < 0 || slices.ContainsFunc(kept, isCheckpoint) {
		return kept
	}
	state.Backlog = withReports(CheckpointBacklog{New: state.Backlog.New}, own)
	wakeup := checkpointWakeup(state, tr)
	if wakeup == nil { // none of them is new since the previous checkpoint
		return kept
	}
	shared := planned[at]
	shared.Detail = wakeup.Detail
	return append(kept, shared)
}

func wakeupPaths(keys []subscribedKey) []int64 {
	paths := []int64{MainWakeupKey}
	for _, key := range keys {
		paths = append(paths, key.ID)
	}
	return paths
}

func withReports(backlog CheckpointBacklog, own WakeupPathState) CheckpointBacklog {
	backlog.Reports = own.Reports
	if backlog.New != nil {
		news := *backlog.New
		news.Reports = own.NewReports
		backlog.New = &news
	}
	return backlog
}

func pathState(state WakeupState, path int64, own WakeupPathState) WakeupState {
	if own.Counts != nil {
		state.Backlog = own.Counts.Backlog
	}
	state.Backlog = withReports(state.Backlog, own)
	if c := own.Checkpoint; c != nil {
		state.Checkpoint, state.CheckpointsDone, state.Backlog = c.Point, c.Done, c.Backlog
		state.CheckpointOutsideHours = true
	}
	if path != MainWakeupKey {
		state.OpenWakeupID, state.OpenOwnerWakeupID = own.OpenWakeupID, own.OpenOwnerWakeupID
		state.Paces, state.Bursts = own.Paces, own.Bursts
	}
	waiting := []WakeupMessage{}
	for _, m := range state.PostponedMessages {
		if !own.Delivered[m.ID] {
			waiting = append(waiting, m)
		}
	}
	if len(own.Follows) > 0 {
		news := slices.Clone(state.NewMessages)
		for _, messages := range [][]WakeupMessage{news, waiting} {
			for i, m := range messages {
				if f, ok := own.Follows[m.ID]; ok {
					messages[i] = f.applied(m)
				}
			}
		}
		state.NewMessages = news
	}
	state.PostponedMessages = waiting
	return state
}

func takingPaths(id int64, reason string, keys []subscribedKey, facts map[int64]WakeupRouteMessage) []int64 {
	paths := []int64{}
	if message, known := facts[id]; known {
		for _, key := range keys {
			if key.takes(reason, &message) {
				paths = append(paths, key.ID)
			}
		}
	}
	if len(paths) == 0 {
		return []int64{MainWakeupKey}
	}
	return paths
}

func postponedReason(messages []WakeupMessage) string {
	for _, m := range messages {
		if isOwnerExchange(m) {
			return WakeupIncoming
		}
	}
	return strongestReason(messages)
}

func pathPostponed(postponed []PostponedConversation, path int64, keys []subscribedKey,
	facts map[int64]WakeupRouteMessage) []PostponedConversation {
	out := []PostponedConversation{}
	for _, p := range postponed {
		reason := postponedReason(p.Messages)
		kept := p
		kept.MessageIDs, kept.Messages = []int64{}, []WakeupMessage{}
		for _, m := range p.Messages {
			if slices.Contains(takingPaths(m.ID, reason, keys, facts), path) {
				kept.MessageIDs, kept.Messages = append(kept.MessageIDs, m.ID), append(kept.Messages, m)
			}
		}
		if len(kept.Messages) > 0 {
			out = append(out, kept)
		}
	}
	return out
}

func mergePostponed(all, more []PostponedConversation) []PostponedConversation {
	for _, p := range more {
		at := slices.IndexFunc(all, func(have PostponedConversation) bool {
			return have.ChannelID == p.ChannelID && isOwnerExchange(have.Messages[0]) == isOwnerExchange(p.Messages[0])
		})
		if at < 0 {
			all = append(all, p)
			continue
		}
		for i, id := range p.MessageIDs {
			if !slices.Contains(all[at].MessageIDs, id) {
				all[at].MessageIDs = append(all[at].MessageIDs, id)
				all[at].Messages = append(all[at].Messages, p.Messages[i])
			}
		}
	}
	return all
}

func plannedMessageIDs(wakeups []PlannedWakeup) []int64 {
	ids := []int64{}
	for _, w := range wakeups {
		ids = append(ids, w.MessageIDs...)
	}
	return ids
}

func doneMessages(waiting []WakeupMessage, planned []int64, postponed []PostponedConversation,
	own map[int64]WakeupPathState, keys []subscribedKey, facts map[int64]WakeupRouteMessage) []int64 {
	held := map[int64]bool{}
	for _, p := range postponed {
		for _, id := range p.MessageIDs {
			held[id] = true
		}
	}
	candidates := slices.Clone(planned)
	for _, m := range waiting {
		reason := postponedReason([]WakeupMessage{m})
		missing := func(path int64) bool { return !own[path].Delivered[m.ID] }
		if !slices.ContainsFunc(takingPaths(m.ID, reason, keys, facts), missing) {
			candidates = append(candidates, m.ID)
		}
	}
	done := []int64{}
	for _, id := range candidates {
		if !held[id] && !slices.Contains(done, id) {
			done = append(done, id)
		}
	}
	return done
}
