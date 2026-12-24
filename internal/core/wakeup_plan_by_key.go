// The plan of a pass, path by path (visum#433): the main path and each subscribed client key keep their own rhythm. A
// path has its own open wake-ups, its own last wake-up in each conversation (so its own pace) and its own idea of what
// was already seen. The rules are the ones of PlanWakeups, run once for each path, and RouteWakeups says what of the
// result is for that path. With no subscription there is one path and one plan, the same as before. Pure: the caller
// reads the state and writes the plan.

package core

import (
	"maps"
	"slices"
)

// WakeupPathState is what one path holds of its own. Delivered are the postponed messages already in a wake-up of
// this path: a message may wait for one key and have woken another, and it is not told twice to the same one.
type WakeupPathState struct {
	OpenWakeupID      *int64
	OpenOwnerWakeupID *int64
	Paces             map[int64]ConversationPace
	Bursts            map[int64][]BurstMessage
	Delivered         map[int64]bool
	Reports           int64          // the sends its checkpoint wake-up counts (InWakeupReports)
	NewReports        int64          // those sent since the previous checkpoint
	Checkpoint        *OwnCheckpoint // a key with a reach has its own; nil takes the pass's
	Counts            *PointCounts   // a key with no reach counts its own share of the pass's checkpoint
	// Follows is what the rules of this key decided for the messages of the pass they apply to (visum#961).
	Follows map[int64]KeyFollow
}

// KeyFollow takes the place, on the path of a key, of what the common rules decided for a message.
type KeyFollow struct {
	Urgency string
	// Silent is a level that calls for nothing, mute or watch: the key does not count the message.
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

// markOwnReasons says, on each message a key has a rule for, why that rule wakes the key, "" when it does not: a key
// takes from the main path only what wakes it.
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

// SilentForEveryClaimant says whether all the keys that count a conversation at their checkpoint are silent on a
// message of it, by their own rules: the main path then counts it.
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

// pathFacts are the routing facts as one path reads them.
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

// PointCounts is what waits at the checkpoint for one key, and the groups to read it is shown (visum#928).
type PointCounts struct {
	Backlog    CheckpointBacklog
	ReadingIDs []int64
}

// WakeupPathPlan is the wake-ups one path gets, MainWakeupKey for the main one.
type WakeupPathPlan struct {
	KeyID   int64
	Wakeups []PlannedWakeup
	Point   string // the checkpoint its wake-up names
	OwnDay  bool   // its checkpoints are sent and looked at on their own (OwnCheckpoint)
	Counts  *PointCounts
}

// RoutedWakeupPlan is the decision of a pass for every path. Postponed holds what waits for at least one path. Done
// are the messages no path waits for any more: they left, or every path they are for already had them.
type RoutedWakeupPlan struct {
	Paths         []WakeupPathPlan
	Postponed     []PostponedConversation
	Done          []int64
	GapsTold      []int64
	HealthAlerted bool
}

// PlanWakeupsByKey plans a pass for the main path, then for each subscribed key by id. state holds what the paths
// share and the main path's own part; own holds the part of each key, and under MainWakeupKey the Delivered of the
// main path. A key absent from own has no open wake-up and no pace of its own.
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
		out.GapsTold, out.HealthAlerted = plan.GapsTold, plan.HealthAlerted // the health of the collection is shared
	}
	out.Done = doneMessages(state.PostponedMessages, planned, out.Postponed, own, keys, routing.Messages)
	return out, nil
}

// keepSharedCheckpoint keeps a checkpoint to the main path while sends wait on the shared cursor (visum#912): a key
// without a reach takes the whole checkpoint but lists its own sends only, so the others are announced here, alone.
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

// wakeupPaths is the main path, then the subscribed keys.
func wakeupPaths(keys []subscribedKey) []int64 {
	paths := []int64{MainWakeupKey}
	for _, key := range keys {
		paths = append(paths, key.ID)
	}
	return paths
}

// withReports is backlog with the sends of one path, those of the news included.
func withReports(backlog CheckpointBacklog, own WakeupPathState) CheckpointBacklog {
	backlog.Reports = own.Reports
	if backlog.New != nil {
		news := *backlog.New
		news.Reports = own.NewReports
		backlog.New = &news
	}
	return backlog
}

// pathState is the state of a pass as one path sees it.
func pathState(state WakeupState, path int64, own WakeupPathState) WakeupState {
	if own.Counts != nil {
		state.Backlog = own.Counts.Backlog
	}
	state.Backlog = withReports(state.Backlog, own)
	if c := own.Checkpoint; c != nil { // the point is already open at the hours of its accounts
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

// takingPaths are the paths a message goes to for a reason: the keys subscribed to it that may see it, or the main
// path when there is none.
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

// postponedReason is the reason a waiting conversation would leave for.
func postponedReason(messages []WakeupMessage) string {
	for _, m := range messages {
		if isOwnerExchange(m) {
			return WakeupIncoming
		}
	}
	return strongestReason(messages)
}

// pathPostponed keeps, of the conversations a path's plan holds back, the messages that are for this path.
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

// mergePostponed adds what waits for one path to what waits for the others: a message waits once, whatever the number
// of paths it waits for. The owner's exchange of a conversation stays apart from its other messages, as in the plan.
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

// plannedMessageIDs are the messages of some wake-ups.
func plannedMessageIDs(wakeups []PlannedWakeup) []int64 {
	ids := []int64{}
	for _, w := range wakeups {
		ids = append(ids, w.MessageIDs...)
	}
	return ids
}

// doneMessages are the messages that stop waiting: planned now, or waiting before and already delivered to every path
// they are for, and in both cases held back for none.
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
