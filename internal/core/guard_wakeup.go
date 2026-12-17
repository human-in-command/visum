// The wake-up planner (ported from `planifier` of `assistant/noyau/regles.py`): from what a collection pass found,
// which wake-ups leave now and which conversations wait. One wake-up per reason, whole conversations at once; a
// conversation still moving, or held by a pace, is listed as postponed and never forgotten. Outside working hours only
// the owner's own messages leave, and the urgent ones of the spaces that are open. Pure: the caller reads the state
// and writes the plan.

package core

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// BurstMessage is a message of the current burst of a conversation; Seen marks one already in a wake-up the agent
// took.
type BurstMessage struct {
	ID         int64
	ReceivedAt string
	Seen       bool
}

// CheckpointBacklog counts what waits for the next checkpoint.
type CheckpointBacklog struct {
	NotUrgent        int64
	FollowUpsDue     int64
	NextSteps        int64
	CasesDue         int64
	ProposedMandates int64
	Reports          int64
}

// RepeatedWarning is a collection warning seen several passes in a row.
type RepeatedWarning struct {
	Passes int64
	Text   string
}

// CollectionHealth is the state of the collection. LastAlertAt is when a health wake-up last left: one a day at most,
// repeated warnings aside.
type CollectionHealth struct {
	ConsecutiveFailures int64
	TokenInvalid        bool
	SignalRefused       bool
	UnreadableChats     []string
	LastAlertAt         string
	RepeatedWarnings    []RepeatedWarning
}

// WakeupState is everything a pass decides from.
//
// OpenWakeupID and OpenOwnerWakeupID are the wake-ups sent and not taken yet: new ones merge into them. OpenChannels
// is the set of channels whose space is open outside working hours, nil when no space has hours of its own.
// CalmMinutes 0 is no calm rule; MaxPostponeMinutes 0 is the default.
type WakeupState struct {
	Now                    string
	Zone                   *time.Location
	NewMessages            []WakeupMessage
	PostponedMessages      []WakeupMessage
	OutsideHours           bool
	OpenChannels           map[int64]bool
	OpenWakeupID           *int64
	OpenOwnerWakeupID      *int64
	CalmMinutes            int
	MaxPostponeMinutes     int
	ReactiveUntil          map[int64]string
	Paces                  map[int64]ConversationPace
	Bursts                 map[int64][]BurstMessage
	Checkpoint             string
	CheckpointsDone        []string
	CheckpointOutsideHours bool
	Backlog                CheckpointBacklog
	Health                 CollectionHealth
}

// PlannedWakeup is one wake-up to send, merged into an open one when MergeInto is set.
type PlannedWakeup struct {
	Reason     string
	MessageIDs []int64
	MergeInto  *int64
	Detail     string
}

// PostponedConversation is a conversation whose wake-up waits.
type PostponedConversation struct {
	ChannelID      int64
	MessageIDs     []int64
	Messages       []WakeupMessage
	PostponedAt    string
	LastReceivedAt string
}

// WakeupPlan is the decision of a pass.
type WakeupPlan struct {
	Wakeups   []PlannedWakeup
	Postponed []PostponedConversation
}

// conversationGroup is the waiting messages of one conversation.
type conversationGroup struct {
	channelID int64
	messages  []WakeupMessage
}

// groupByChannel keeps the messages of each conversation together, in the order conversations first appear.
type groupByChannel struct {
	groups []*conversationGroup
	index  map[int64]*conversationGroup
}

func (g *groupByChannel) add(m WakeupMessage) {
	if g.index == nil {
		g.index = map[int64]*conversationGroup{}
	}
	group, known := g.index[m.ChannelID]
	if !known {
		group = &conversationGroup{channelID: m.ChannelID}
		g.index[m.ChannelID] = group
		g.groups = append(g.groups, group)
	}
	group.messages = append(group.messages, m)
}

// reasonBucket gathers what one reason will wake the agent for.
type reasonBucket struct {
	ids         []int64
	channels    map[int64]bool
	topics      map[int64]bool
	uncalmed    int64 // conversations sent without waiting for quiet
	alreadySeen int64 // messages still open, in a wake-up already taken
}

func (b *reasonBucket) add(channelID int64, ids, topics []int64) {
	if b.channels == nil {
		b.channels, b.topics = map[int64]bool{}, map[int64]bool{}
	}
	b.ids = append(b.ids, ids...)
	b.channels[channelID] = true
	for _, topic := range topics {
		b.topics[topic] = true
	}
}

// furthestInstant is the earliest, or the latest, of some instants, as written; "" for none.
func furthestInstant(instants []string, latest bool) (string, error) {
	best := ""
	var bestTime time.Time
	for _, instant := range instants {
		at, err := ParseUTC(instant)
		if err != nil {
			return "", err
		}
		if best == "" || (latest && at.After(bestTime)) || (!latest && at.Before(bestTime)) {
			best, bestTime = instant, at
		}
	}
	return best, nil
}

// waitingSince is the first postponement of some messages ("" for none) and their last reception, the rest of their
// burst included.
func waitingSince(messages []WakeupMessage, burst []BurstMessage) (string, string, error) {
	postponed, received := []string{}, []string{}
	for _, b := range burst {
		received = append(received, b.ReceivedAt)
	}
	for _, m := range messages {
		received = append(received, m.ReceivedAt)
		if m.PostponedAt != "" {
			postponed = append(postponed, m.PostponedAt)
		}
	}
	first, err := furthestInstant(postponed, false)
	if err != nil {
		return "", "", err
	}
	last, err := furthestInstant(received, true)
	return first, last, err
}

// postponedConversation lists a conversation as waiting.
func postponedConversation(group *conversationGroup, first, last, nowISO string) PostponedConversation {
	if first == "" {
		first = nowISO
	}
	ids := []int64{}
	for _, m := range group.messages {
		ids = append(ids, m.ID)
	}
	return PostponedConversation{ChannelID: group.channelID, MessageIDs: ids, Messages: group.messages,
		PostponedAt: first, LastReceivedAt: last}
}

// wakeupSorting is how a pass splits its messages before any decision on a whole conversation.
type wakeupSorting struct {
	buckets  map[string]*reasonBucket
	waiting  groupByChannel // calm or pace: decided conversation by conversation
	closed   groupByChannel // urgent, in a space that is closed: waits for its opening
	exchange groupByChannel // the owner's exchange (visum#416): calm alone holds it
}

// isOwnerExchange says whether a message belongs to the owner's exchange wake-up (visum#416): a message of the
// owner in a conversation that may wake, or one the owner already answered.
func isOwnerExchange(m WakeupMessage) bool {
	return m.Owner || m.Answered
}

// sortWakeupMessages gives each message its way: the owner's notes always leave at once; outside working hours only
// the urgent messages of open spaces go on, and the owner's exchange waits for the window.
func sortWakeupMessages(state WakeupState) wakeupSorting {
	sorting := wakeupSorting{buckets: map[string]*reasonBucket{}}
	for _, reason := range wakeupPriority {
		sorting.buckets[reason] = &reasonBucket{}
	}
	for _, m := range append(append([]WakeupMessage{}, state.NewMessages...), state.PostponedMessages...) {
		if m.OwnerNotes {
			sorting.buckets[WakeupOwner].add(m.ChannelID, []int64{m.ID}, m.TopicsToQualify)
			continue
		}
		if state.OutsideHours {
			if isOwnerExchange(m) {
				continue // the owner's exchange waits for the window (visum#416)
			}
			if state.OpenChannels == nil || m.Urgency != urgencyImmediate {
				continue
			}
			if !state.OpenChannels[m.ChannelID] {
				sorting.closed.add(m)
				continue
			}
		}
		if m.Owner {
			sorting.exchange.add(m)
			continue
		}
		if m.Answered {
			if WakeupReasonOf(m) == "" {
				continue // answered but silent on its own: a muted or observed conversation stays silent (visum#416 review)
			}
			sorting.exchange.add(m)
			continue
		}
		reason := WakeupReasonOf(m)
		if reason == "" {
			continue
		}
		if _, paced := state.Paces[m.ChannelID]; paced || state.CalmMinutes > 0 {
			sorting.waiting.add(m)
			continue
		}
		sorting.buckets[reason].add(m.ChannelID, []int64{m.ID}, m.TopicsToQualify)
	}
	return sorting
}

// conversationWaits decides whether a conversation is held back, and whether its reactive window let it go.
func conversationWaits(state WakeupState, group *conversationGroup, first, last string) (waits, freed bool, err error) {
	maxPostpone := state.MaxPostponeMinutes
	if maxPostpone == 0 {
		maxPostpone = MaxPostponeMinutes
	}
	waits, err = ShouldPostpone(last, first, state.Now, state.CalmMinutes, maxPostpone)
	if err != nil {
		return false, false, err
	}
	if pace, paced := state.Paces[group.channelID]; paced && !waits {
		held, err := PaceHolds(pace, state.Now)
		if err != nil {
			return false, false, err
		}
		waits = held
		for _, m := range group.messages {
			waits = waits && !EscapesPace(m)
		}
	}
	if !waits {
		return false, false, nil
	}
	freed, err = IsReactive(state.ReactiveUntil[group.channelID], state.Now)
	return !freed, freed, err
}

// strongestReason is the highest-ranked reason of some messages.
func strongestReason(messages []WakeupMessage) string {
	found := map[string]bool{}
	for _, m := range messages {
		found[WakeupReasonOf(m)] = true
	}
	for _, reason := range wakeupPriority {
		if found[reason] {
			return reason
		}
	}
	return WakeupTopicToScope
}

// releaseConversation puts a whole conversation in the bucket of its strongest reason: its burst and the waiting
// messages, less those a taken wake-up already showed, which are only counted.
func releaseConversation(bucket *reasonBucket, group *conversationGroup, burst []BurstMessage, freed bool) {
	candidates := map[int64]bool{}
	topics := []int64{}
	for _, m := range group.messages {
		candidates[m.ID] = true
		topics = append(topics, m.TopicsToQualify...)
	}
	ids, listed, seen := []int64{}, map[int64]bool{}, map[int64]bool{}
	list := func(id int64) {
		if !listed[id] {
			listed[id] = true
			ids = append(ids, id)
		}
	}
	for _, b := range burst {
		if b.Seen && !candidates[b.ID] {
			seen[b.ID] = true
		}
	}
	for _, b := range burst {
		if !seen[b.ID] {
			list(b.ID)
		}
	}
	for _, m := range group.messages {
		list(m.ID)
	}
	if freed {
		bucket.uncalmed++
	}
	bucket.alreadySeen += int64(len(seen))
	bucket.add(group.channelID, ids, topics)
}

// wakeupLabelKeys names each reason in the detail of a wake-up.
var wakeupLabelKeys = map[string]string{
	WakeupOwner:        "msg.regles.wakeup_owner_notes",
	WakeupAutoChannel:  "msg.regles.wakeup_auto_channel",
	WakeupUrgent:       "msg.regles.wakeup_urgent",
	WakeupIncoming:     "msg.regles.wakeup_incoming",
	WakeupTopicToScope: "msg.regles.wakeup_topic_to_frame",
}

// wakeupDetail writes what a wake-up is about, counts only.
func wakeupDetail(reason string, bucket *reasonBucket, tr *Translator) string {
	detail := tr.T("msg.regles.wakeup_detail", IntParam("n", int64(len(bucket.ids))),
		StringParam("libelle", tr.T(wakeupLabelKeys[reason])), IntParam("canaux", int64(len(bucket.channels)))) //nolint:misspell // catalogue parameters shared with Python
	if reason == WakeupAutoChannel && len(bucket.topics) > 0 {
		topics := []int64{}
		for topic := range bucket.topics {
			topics = append(topics, topic)
		}
		sort.Slice(topics, func(i, j int) bool { return topics[i] < topics[j] })
		names := []string{}
		for _, topic := range topics {
			names = append(names, fmt.Sprintf("#%d", topic))
		}
		detail += tr.T("msg.regles.wakeup_topic_to_qualify", StringParam("sujets", strings.Join(names, ", "))) //nolint:misspell // catalogue parameter shared with Python
	}
	if bucket.uncalmed > 0 {
		detail += tr.T("msg.regles.wakeup_reactive", IntParam("n", bucket.uncalmed))
	}
	if bucket.alreadySeen > 0 {
		detail += tr.T("msg.regles.wakeup_already_seen", IntParam("n", bucket.alreadySeen))
	}
	return detail
}

// checkpointWakeup is the checkpoint of the hour, when it was not sent and something waits for it.
func checkpointWakeup(state WakeupState, tr *Translator) *PlannedWakeup {
	if state.Checkpoint == "" || containsString(state.CheckpointsDone, state.Checkpoint) {
		return nil
	}
	b := state.Backlog
	var total int64
	parts := []string{}
	for _, part := range []struct {
		name  string
		count int64
	}{
		{"non_urgents", b.NotUrgent}, {"relances_dues", b.FollowUpsDue}, {"suites", b.NextSteps}, //nolint:misspell // names shared with Python
		{"dossiers_dus", b.CasesDue}, {"mandats_proposes", b.ProposedMandates}, {"comptes_rendus", b.Reports}, //nolint:misspell // names shared with Python
	} {
		total += part.count
		if part.count != 0 {
			parts = append(parts, fmt.Sprintf("%s=%d", part.name, part.count))
		}
	}
	if total <= 0 {
		return nil
	}
	return &PlannedWakeup{Reason: WakeupCheckpoint, MessageIDs: []int64{}, MergeInto: cloneInt64Ptr(state.OpenWakeupID),
		Detail: tr.T("msg.regles.wakeup_checkpoint", StringParam("point", state.Checkpoint), StringParam("parts", strings.Join(parts, ", ")))}
}

// healthWakeup tells that the collection does not work: once per local day, a repeated warning aside.
func healthWakeup(state WakeupState, tr *Translator) (*PlannedWakeup, error) {
	h := state.Health
	troubles := []string{}
	if h.ConsecutiveFailures >= 3 {
		troubles = append(troubles, tr.T("msg.regles.health_collect_failures", IntParam("n", h.ConsecutiveFailures)))
	}
	if h.TokenInvalid {
		troubles = append(troubles, tr.T("msg.regles.health_invalid_token"))
	}
	if h.SignalRefused {
		troubles = append(troubles, tr.T("msg.regles.health_bridge_signal_refused"))
	}
	if len(h.UnreadableChats) > 0 {
		troubles = append(troubles, tr.T("msg.regles.health_chats_unreadable", StringParam("chats", strings.Join(h.UnreadableChats, ", "))))
	}
	if h.LastAlertAt != "" {
		alerted, err := ParseUTC(h.LastAlertAt)
		if err != nil {
			return nil, err
		}
		now, err := ParseUTC(state.Now)
		if err != nil {
			return nil, err
		}
		if LocalDay(alerted, state.Zone) == LocalDay(now, state.Zone) {
			troubles = []string{}
		}
	}
	for _, w := range h.RepeatedWarnings {
		troubles = append(troubles, tr.T("msg.regles.health_repeated_warning", IntParam("n", w.Passes), StringParam("texte", w.Text))) //nolint:misspell // catalogue parameter shared with Python
	}
	if len(troubles) == 0 {
		return nil, nil
	}
	return &PlannedWakeup{Reason: WakeupHealth, MessageIDs: []int64{}, MergeInto: cloneInt64Ptr(state.OpenWakeupID),
		Detail: strings.Join(troubles, ", ")}, nil
}

// decideConversations settles every conversation a closed space, the calm rule or a pace may hold.
func decideConversations(state WakeupState, sorting wakeupSorting) ([]PostponedConversation, error) {
	postponed := []PostponedConversation{}
	for _, group := range sorting.closed.groups {
		first, last, err := waitingSince(group.messages, nil)
		if err != nil {
			return nil, err
		}
		postponed = append(postponed, postponedConversation(group, first, last, state.Now))
	}
	for _, group := range sorting.waiting.groups {
		burst := state.Bursts[group.channelID]
		first, last, err := waitingSince(group.messages, burst)
		if err != nil {
			return nil, err
		}
		waits, freed, err := conversationWaits(state, group, first, last)
		if err != nil {
			return nil, err
		}
		if waits {
			postponed = append(postponed, postponedConversation(group, first, last, state.Now))
			continue
		}
		releaseConversation(sorting.buckets[strongestReason(group.messages)], group, burst, freed)
	}
	return postponed, nil
}

// decideExchanges settles the conversations of the owner's exchange (visum#416): the calm rule alone holds them —
// no pace does — and the reactive window frees them. It returns the conversations that leave and those that wait.
func decideExchanges(state WakeupState, sorting wakeupSorting) ([]*conversationGroup, []PostponedConversation, error) {
	fired, postponed := []*conversationGroup{}, []PostponedConversation{}
	for _, group := range sorting.exchange.groups {
		burst := state.Bursts[group.channelID]
		first, last, err := waitingSince(group.messages, burst)
		if err != nil {
			return nil, nil, err
		}
		maxPostpone := state.MaxPostponeMinutes
		if maxPostpone == 0 {
			maxPostpone = MaxPostponeMinutes
		}
		waits, err := ShouldPostpone(last, first, state.Now, state.CalmMinutes, maxPostpone)
		if err != nil {
			return nil, nil, err
		}
		if waits {
			freed, err := IsReactive(state.ReactiveUntil[group.channelID], state.Now)
			if err != nil {
				return nil, nil, err
			}
			waits = !freed
		}
		if waits {
			postponed = append(postponed, postponedConversation(group, first, last, state.Now))
			continue
		}
		fired = append(fired, group)
	}
	return fired, postponed, nil
}

// exchangeWakeup writes the wake-up of the owner's exchange (visum#416): it leaves as `message_entrant` — the stored
// reason is fixed, no new one — carrying every conversation that left, its messages in reception order, its text
// telling that only the owner's messages are requests, and counting the messages the owner already answered. PlanWakeups
// merges it into the pass's `message_entrant` wake-up when one exists, so a pass holds one item per reason.
func exchangeWakeup(groups []*conversationGroup, mergeInto *int64, tr *Translator) (PlannedWakeup, error) {
	messages, channels, answered := []WakeupMessage{}, map[int64]bool{}, int64(0)
	for _, group := range groups {
		channels[group.channelID] = true
		messages = append(messages, group.messages...)
	}
	at := make([]time.Time, len(messages))
	for i, m := range messages {
		if m.Answered {
			answered++
		}
		parsed, err := ParseUTC(m.ReceivedAt)
		if err != nil {
			return PlannedWakeup{}, err
		}
		at[i] = parsed
	}
	order := make([]int, len(messages))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool {
		return at[order[i]].Before(at[order[j]]) ||
			(at[order[i]].Equal(at[order[j]]) && messages[order[i]].ID < messages[order[j]].ID)
	})
	ids := []int64{}
	for _, i := range order {
		ids = append(ids, messages[i].ID)
	}
	detail := tr.T("msg.regles.wakeup_echange", IntParam("n", int64(len(ids))), //nolint:misspell // catalogue parameter shared with Python
		IntParam("canaux", int64(len(channels)))) //nolint:misspell // catalogue parameter shared with Python
	if answered > 0 {
		detail += tr.T("msg.regles.wakeup_echange_answered", IntParam("n", answered)) //nolint:misspell // catalogue parameter shared with Python
	}
	return PlannedWakeup{Reason: WakeupIncoming, MessageIDs: ids, MergeInto: cloneInt64Ptr(mergeInto), Detail: detail}, nil
}

// PlanWakeups decides the wake-ups of a pass and the conversations that wait (`planifier`).
func PlanWakeups(state WakeupState, tr *Translator) (WakeupPlan, error) {
	sorting := sortWakeupMessages(state)
	postponed, err := decideConversations(state, sorting)
	if err != nil {
		return WakeupPlan{}, fmt.Errorf("plan the wake-ups: %w", err)
	}
	fired, waitingExchange, err := decideExchanges(state, sorting)
	if err != nil {
		return WakeupPlan{}, fmt.Errorf("plan the wake-ups: %w", err)
	}
	plan := WakeupPlan{Wakeups: []PlannedWakeup{},
		Postponed: append(append([]PostponedConversation{}, postponed...), waitingExchange...)}
	incomingIdx := -1
	for _, reason := range wakeupPriority {
		bucket := sorting.buckets[reason]
		if len(bucket.ids) == 0 {
			continue
		}
		merge := state.OpenWakeupID
		if reason == WakeupOwner {
			merge = state.OpenOwnerWakeupID
		}
		if reason == WakeupIncoming {
			incomingIdx = len(plan.Wakeups)
		}
		plan.Wakeups = append(plan.Wakeups, PlannedWakeup{Reason: reason, MessageIDs: bucket.ids,
			MergeInto: cloneInt64Ptr(merge), Detail: wakeupDetail(reason, bucket, tr)})
	}
	if len(fired) > 0 {
		exchange, err := exchangeWakeup(fired, state.OpenWakeupID, tr)
		if err != nil {
			return WakeupPlan{}, fmt.Errorf("plan the wake-ups: %w", err)
		}
		if incomingIdx >= 0 { // one item per reason: the exchange joins the pass's incoming wake-up
			plan.Wakeups[incomingIdx].MessageIDs = append(plan.Wakeups[incomingIdx].MessageIDs, exchange.MessageIDs...)
			plan.Wakeups[incomingIdx].Detail += " ; " + exchange.Detail
		} else {
			plan.Wakeups = append(plan.Wakeups, exchange)
		}
	}
	if state.OutsideHours && !state.CheckpointOutsideHours {
		return plan, nil
	}
	if checkpoint := checkpointWakeup(state, tr); checkpoint != nil {
		plan.Wakeups = append(plan.Wakeups, *checkpoint)
	}
	if state.OutsideHours {
		return plan, nil
	}
	health, err := healthWakeup(state, tr)
	if err != nil {
		return WakeupPlan{}, fmt.Errorf("plan the wake-ups: %w", err)
	}
	if health != nil {
		plan.Wakeups = append(plan.Wakeups, *health)
	}
	return plan, nil
}
