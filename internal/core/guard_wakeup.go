// Outside working hours only the owner's messages and the urgent ones of open spaces wake the agent;
// a conversation still moving or held by a pace is postponed, never forgotten.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

type BurstMessage struct {
	ID         int64
	ReceivedAt string
	Seen       bool
}

type CheckpointBacklog struct {
	NotUrgent        int64
	FollowUpsDue     int64
	NextSteps        int64
	CasesDue         int64
	ProposedMandates int64
	Reports          int64
	// New is nil at the first checkpoint of the day: a later one wakes for what arrived since (visum#926).
	New *CheckpointBacklog
}

type RepeatedWarning struct {
	Passes int64
	Text   string
}

// LastAlertAt: a health wake-up leaves one a day at most, repeated warnings aside.
type CollectionHealth struct {
	ConsecutiveFailures int64
	TokenInvalid        bool
	SignalRefused       bool
	UnreadableChats     []string
	LastAlertAt         string
	RepeatedWarnings    []RepeatedWarning
	Account             string // slug of the account that fails, "" for a pass over every account
	Connector           string
	ErrorCode           string // public code of the last failure, "" when unknown

	Gaps []RecordedGap
}

// OpenChannels is nil when no space has hours of its own; CalmMinutes 0 is no calm rule,
// MaxPostponeMinutes 0 the default.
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

type PlannedWakeup struct {
	Reason     string
	MessageIDs []int64
	MergeInto  *int64
	Detail     string
}

type PostponedConversation struct {
	ChannelID      int64
	MessageIDs     []int64
	Messages       []WakeupMessage
	PostponedAt    string
	LastReceivedAt string
}

type WakeupPlan struct {
	Wakeups   []PlannedWakeup
	Postponed []PostponedConversation
	// GapsTold: the caller marks these gaps reported, so they are told once.
	GapsTold []int64
	// HealthAlerted: the wake-up carries a trouble of the day, the one alert of that day.
	HealthAlerted bool
}

type conversationGroup struct {
	channelID int64
	messages  []WakeupMessage
}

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

type reasonBucket struct {
	ids         []int64
	channels    map[int64]bool
	topics      map[int64]bool
	uncalmed    int64
	alreadySeen int64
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

// "" for none; the instant comes back as written.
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

// The first postponement is "" for none.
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

type wakeupSorting struct {
	buckets  map[string]*reasonBucket
	waiting  groupByChannel
	closed   groupByChannel
	exchange groupByChannel // the owner's exchange (visum#416): only calm holds it
}

// The owner's exchange wake-up (visum#416).
func isOwnerExchange(m WakeupMessage) bool {
	return m.Owner || m.Answered || m.ReactedAfterSend
}

// Outside working hours only the urgent messages of open spaces leave; the owner's notes always leave.
func sortWakeupMessages(state WakeupState) wakeupSorting {
	sorting := wakeupSorting{buckets: map[string]*reasonBucket{}}
	for _, reason := range wakeupPriority {
		sorting.buckets[reason] = &reasonBucket{}
	}
	for _, m := range append(append([]WakeupMessage{}, state.NewMessages...), state.PostponedMessages...) {
		sorting.place(state, m)
	}
	return sorting
}

func (s *wakeupSorting) place(state WakeupState, m WakeupMessage) {
	if m.OwnerNotes {
		s.buckets[WakeupOwner].add(m.ChannelID, []int64{m.ID}, m.TopicsToQualify)
		return
	}
	if state.OutsideHours && s.heldOutsideHours(state, m) {
		return
	}
	if m.Owner {
		s.exchange.add(m)
		return
	}
	if m.Answered || m.ReactedAfterSend {
		if WakeupReasonOf(m) == "" {
			return // answered but silent on its own: a muted or observed conversation stays silent (visum#416 review)
		}
		s.exchange.add(m)
		return
	}
	reason := WakeupReasonOf(m)
	if reason == "" {
		return
	}
	if _, paced := state.Paces[m.ChannelID]; paced || state.CalmMinutes > 0 {
		s.waiting.add(m)
		return
	}
	s.buckets[reason].add(m.ChannelID, []int64{m.ID}, m.TopicsToQualify)
}

func (s *wakeupSorting) heldOutsideHours(state WakeupState, m WakeupMessage) bool {
	if isOwnerExchange(m) {
		return true // the owner's exchange waits for the window (visum#416)
	}
	if state.OpenChannels == nil || m.Urgency != urgencyImmediate {
		return true
	}
	if !state.OpenChannels[m.ChannelID] {
		s.closed.add(m)
		return true
	}
	return false
}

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

// Messages a taken wake-up already showed are counted, not shown again.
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

var wakeupLabelKeys = map[string]string{
	WakeupOwner:        "msg.regles.wakeup_owner_notes",
	WakeupAutoChannel:  "msg.regles.wakeup_auto_channel",
	WakeupUrgent:       "msg.regles.wakeup_urgent",
	WakeupIncoming:     "msg.regles.wakeup_incoming",
	WakeupTopicToScope: "msg.regles.wakeup_topic_to_frame",
}

func wakeupCounts(label string, messages, channels int64, tr *Translator) string {
	return tr.T("msg.regles.wakeup_detail", IntParam("n", messages),
		StringParam("libelle", label), IntParam("canaux", channels)) //nolint:misspell // catalogue parameters shared with Python
}

func wakeupCountPattern(key, label string, tr *Translator) string {
	template := tr.T(key, StringParam("n", "\x00"),
		StringParam("libelle", label), StringParam("canaux", "\x00"))
	return strings.ReplaceAll(regexp.QuoteMeta(template), "\x00", "[0-9]+")
}

func hasOtherWakeupCount(rest, reason string, tr *Translator) bool {
	if !strings.Contains(rest, " ; ") {
		return false
	}
	patterns := []string{wakeupCountPattern("msg.regles.wakeup_echange", "", tr)} //nolint:misspell // catalogue key shared with Python
	for _, other := range wakeupPriority {
		if other != reason {
			patterns = append(patterns, wakeupCountPattern("msg.regles.wakeup_detail", tr.T(wakeupLabelKeys[other]), tr))
		}
	}
	return regexp.MustCompile(" ; (?:" + strings.Join(patterns, "|") + ")").MatchString(rest)
}

func RefreshWakeupDetail(previous, reason, joining string, messages, channels int64, tr *Translator) string {
	total := tr.T("msg.regles.wakeup_all_messages")
	for _, label := range []string{total, tr.T(wakeupLabelKeys[reason])} {
		if label == "" {
			continue
		}
		prefix := regexp.MustCompile("^" + wakeupCountPattern("msg.regles.wakeup_detail", label, tr))
		if old := prefix.FindString(previous); old != "" {
			rest := previous[len(old):]
			if reason != joining || hasOtherWakeupCount(rest, reason, tr) {
				label = total
			}
			return wakeupCounts(label, messages, channels, tr) + rest
		}
	}
	counts := wakeupCounts(total, messages, channels, tr)
	if previous == "" {
		return counts
	}
	return counts + " ; " + previous
}

// The detail carries counts only, never message content.
func wakeupDetail(reason string, bucket *reasonBucket, tr *Translator) string {
	detail := wakeupCounts(tr.T(wakeupLabelKeys[reason]), int64(len(bucket.ids)), int64(len(bucket.channels)), tr)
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

func checkpointWakeup(state WakeupState, tr *Translator) *PlannedWakeup {
	if state.Checkpoint == "" || containsString(state.CheckpointsDone, state.Checkpoint) {
		return nil
	}
	b := state.Backlog
	total, parts := b.sum(), b.parts(tr)
	if b.New != nil {
		total = b.New.sum()
		parts = tr.T("msg.regles.wakeup_checkpoint_new", StringParam("new", b.New.parts(tr)), StringParam("all", parts))
	}
	if total <= 0 {
		return nil
	}
	return &PlannedWakeup{Reason: WakeupCheckpoint, MessageIDs: []int64{}, MergeInto: cloneInt64Ptr(state.OpenWakeupID),
		Detail: tr.T("msg.regles.wakeup_checkpoint", StringParam("point", state.Checkpoint), StringParam("parts", parts))}
}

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

// The owner's exchange (visum#416): only calm holds it, no pace does; a reactive window frees it.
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

// The owner's exchange (visum#416) leaves as message_entrant: the stored reason set is fixed.
// It joins the pass's message_entrant wake-up, so a pass holds one item per reason.
func exchangeWakeup(groups []*conversationGroup, mergeInto *int64, tr *Translator) (PlannedWakeup, error) {
	messages, channels, answered, reacted := []WakeupMessage{}, map[int64]bool{}, int64(0), int64(0)
	for _, group := range groups {
		channels[group.channelID] = true
		messages = append(messages, group.messages...)
	}
	at := make([]time.Time, len(messages))
	for i, m := range messages {
		if m.Answered {
			answered++
		}
		if m.ReactedAfterSend {
			reacted++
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
	if reacted > 0 {
		detail += tr.T("msg.regles.wakeup_echange_reacted", IntParam("n", reacted)) //nolint:misspell // catalogue parameter shared with Python
	}
	return PlannedWakeup{Reason: WakeupIncoming, MessageIDs: ids, MergeInto: cloneInt64Ptr(mergeInto), Detail: detail}, nil
}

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
		if incomingIdx >= 0 {
			plan.Wakeups[incomingIdx].MessageIDs = append(plan.Wakeups[incomingIdx].MessageIDs, exchange.MessageIDs...)
			plan.Wakeups[incomingIdx].Detail += " ; " + exchange.Detail
		} else {
			plan.Wakeups = append(plan.Wakeups, exchange)
		}
	}
	if checkpoint := checkpointWakeup(state, tr); checkpoint != nil && (!state.OutsideHours || state.CheckpointOutsideHours) {
		plan.Wakeups = append(plan.Wakeups, *checkpoint)
	}
	health, told, err := healthPlan(state, tr)
	if err != nil {
		return WakeupPlan{}, fmt.Errorf("plan the wake-ups: %w", err)
	}
	if health != nil {
		plan.Wakeups = append(plan.Wakeups, *health)
		plan.GapsTold, plan.HealthAlerted = told.gaps, told.alerted
	}
	return plan, nil
}
