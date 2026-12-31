//nolint:misspell // the Python module name, kept as the reference
// Strict matching by id only: a display name or a subject resemblance never matches;
// notes and agenda channels are always excluded.

package core

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	RecentActivityDays        = 7
	CollectionStaleMinutes    = 60
	ActivityPreviewMax        = 5
	ActivityExcerptChars      = 160
	DefaultActivityWindowDays = RecentActivityDays
)

const (
	ActivityReasonSamePerson = "same_person"
	ActivityReasonSameTopic  = "same_topic"
	ActivityModePreview      = "preview"
	ActivityModeAfterOpen    = "after_open"
)

var ActivityExcludedChannelTypes = []string{"notes", "agenda"} //nolint:misspell // stored channel types, shared with Python

// Lookback bound when there is no reference message: now minus days, in UTC ISO.
func RecentWindowStart(nowISO string, days int) (string, error) {
	if days <= 0 {
		days = RecentActivityDays
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return "", err
	}
	return ToUTCISO(now.AddDate(0, 0, -days)), nil
}

func TrackingKey(refMessage *string, id int64) string {
	if refMessage != nil && strings.TrimSpace(*refMessage) != "" {
		return *refMessage
	}
	return "msg:" + strconv.FormatInt(id, 10)
}

type ActivityCandidate struct {
	ID                 int64
	ChannelID          *int64
	ChannelType        string
	ReceivedAt         string
	CreatedAt          *string
	RefMessage         *string
	TopicID            *int64
	AuthorPersonID     *int64
	RecipientPersonIDs []int64
	OneToOneMemberIDs  []int64
	ChannelTitle       *string
	ChannelRef         *string
	AuthorLabel        string
	Subject            string
	Body               string
	Reasons            []string
	TrackingRef        string
}

type ActivitySelection struct {
	PersonIDs  []int64
	TopicIDs   []int64
	ChannelID  *int64
	SinceISO   *string
	ExcludeIDs []int64
	OwnerIDs   []int64
	Mode       string
	MaxOpenID  *int64
	Seen       []string
}

func idSet(ids []int64) map[int64]bool {
	out := map[int64]bool{}
	for _, id := range ids {
		if id != 0 {
			out[id] = true
		}
	}
	return out
}

func MatchReasons(m ActivityCandidate, personIDs, topicIDs []int64, channelID *int64, ownerIDs []int64) []string {
	if containsString(ActivityExcludedChannelTypes, m.ChannelType) {
		return []string{}
	}
	owners := idSet(ownerIDs)
	people := map[int64]bool{}
	for _, id := range personIDs {
		if id != 0 && !owners[id] {
			people[id] = true
		}
	}
	topics := idSet(topicIDs)
	reasons := []string{}
	otherChannel := channelID == nil || m.ChannelID == nil || *m.ChannelID != *channelID
	if len(people) > 0 && otherChannel && involvesAnyPerson(m, people) {
		reasons = append(reasons, ActivityReasonSamePerson)
	}
	if len(topics) > 0 && m.TopicID != nil && topics[*m.TopicID] {
		reasons = append(reasons, ActivityReasonSameTopic)
	}
	return reasons
}

func involvesAnyPerson(m ActivityCandidate, people map[int64]bool) bool {
	if m.AuthorPersonID != nil && people[*m.AuthorPersonID] {
		return true
	}
	if anyIDIn(m.RecipientPersonIDs, people) {
		return true
	}
	return m.ChannelType == "chat_1a1" && anyIDIn(m.OneToOneMemberIDs, people) //nolint:misspell // stored channel type, shared with Python
}

func anyIDIn(ids []int64, set map[int64]bool) bool {
	for _, id := range ids {
		if set[id] {
			return true
		}
	}
	return false
}

type activityFilter struct {
	mode     string
	excluded map[int64]bool
	seen     map[string]bool
	since    *time.Time
	opts     ActivitySelection
}

func SelectActivity(candidates []ActivityCandidate, opts ActivitySelection) []ActivityCandidate {
	filter := newActivityFilter(opts)
	kept := map[int64]ActivityCandidate{}
	for _, m := range candidates {
		entry, ok := filter.match(m, kept)
		if !ok {
			continue
		}
		kept[m.ID] = entry
	}
	out := make([]ActivityCandidate, 0, len(kept))
	for _, entry := range kept {
		out = append(out, entry)
	}
	sortActivityCandidates(out, filter.mode)
	return out
}

func newActivityFilter(opts ActivitySelection) activityFilter {
	mode := opts.Mode
	if mode == "" {
		mode = ActivityModePreview
	}
	seen := map[string]bool{}
	for _, ref := range opts.Seen {
		seen[ref] = true
	}
	var since *time.Time
	if opts.SinceISO != nil && *opts.SinceISO != "" {
		if t, err := ParseUTC(*opts.SinceISO); err == nil {
			since = &t
		}
	}
	return activityFilter{
		mode:     mode,
		excluded: idSet(opts.ExcludeIDs),
		seen:     seen,
		since:    since,
		opts:     opts,
	}
}

func (f activityFilter) match(m ActivityCandidate, kept map[int64]ActivityCandidate) (ActivityCandidate, bool) {
	if m.ChannelID == nil || m.ReceivedAt == "" || f.excluded[m.ID] {
		return ActivityCandidate{}, false
	}
	if _, dup := kept[m.ID]; dup {
		return ActivityCandidate{}, false
	}
	key := TrackingKey(m.RefMessage, m.ID)
	if f.mode == ActivityModeAfterOpen && (f.seen[key] || (m.RefMessage != nil && f.seen[*m.RefMessage])) {
		return ActivityCandidate{}, false
	}
	reasons := MatchReasons(m, f.opts.PersonIDs, f.opts.TopicIDs, f.opts.ChannelID, f.opts.OwnerIDs)
	if len(reasons) == 0 {
		return ActivityCandidate{}, false
	}
	received, err := ParseUTC(m.ReceivedAt)
	if err != nil || !f.inTimeWindow(m, received) {
		return ActivityCandidate{}, false
	}
	m.Reasons = reasons
	m.TrackingRef = key
	return m, true
}

func (f activityFilter) inTimeWindow(m ActivityCandidate, received time.Time) bool {
	if f.mode == ActivityModePreview {
		return f.since == nil || received.After(*f.since)
	}
	if f.since == nil || received.After(*f.since) {
		return true
	}
	if f.opts.MaxOpenID != nil {
		return m.ID > *f.opts.MaxOpenID
	}
	if m.CreatedAt != nil {
		created, cerr := ParseUTC(*m.CreatedAt)
		return cerr == nil && created.After(*f.since)
	}
	return false
}

func sortActivityCandidates(out []ActivityCandidate, mode string) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].ReceivedAt != out[j].ReceivedAt {
			if mode == ActivityModePreview {
				return out[i].ReceivedAt > out[j].ReceivedAt
			}
			return out[i].ReceivedAt < out[j].ReceivedAt
		}
		if mode == ActivityModePreview {
			return out[i].ID > out[j].ID
		}
		return out[i].ID < out[j].ID
	})
}

type ActivityPreviewItem struct {
	ID          int64    `json:"id"`
	Channel     string   `json:"channel"`
	ChannelID   int64    `json:"channel_id"`
	ChannelType string   `json:"channel_type"`
	WhenLocal   string   `json:"when_local"`
	Author      string   `json:"author"`
	Reasons     []string `json:"reasons"`
	Command     string   `json:"command"`
	Excerpt     string   `json:"excerpt"`
}

type ActivityPreview struct {
	Messages  []ActivityPreviewItem `json:"messages"`
	Total     int                   `json:"total"`
	Remaining int                   `json:"remaining,omitempty"`
}

// The excerpt is masked before it is shown; empty input answers nil.
func PreviewActivity(messages []ActivityCandidate, limit int, whenLocal func(string) string, showCommand func(int64) string) *ActivityPreview {
	if len(messages) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = ActivityPreviewMax
	}
	shown := messages
	if len(shown) > limit {
		shown = shown[:limit]
	}
	items := []ActivityPreviewItem{}
	for _, m := range shown {
		body := m.Body
		subject := strings.TrimSpace(m.Subject)
		if subject != "" && !strings.HasPrefix(strings.TrimLeft(body, " \t\r\n"), subject) {
			if strings.TrimSpace(body) != "" {
				body = subject + " — " + body
			} else {
				body = subject
			}
		}
		excerpt, _ := ExtractLine(MaskSecrets(ReadableSearchText(body)), ActivityExcerptChars)
		author := m.AuthorLabel
		if author == "" {
			author = "?"
		}
		var channelID int64
		if m.ChannelID != nil {
			channelID = *m.ChannelID
		}
		when := ""
		if whenLocal != nil {
			when = whenLocal(m.ReceivedAt)
		}
		command := ""
		if showCommand != nil {
			command = showCommand(m.ID)
		}
		items = append(items, ActivityPreviewItem{
			ID: m.ID, Channel: ExchangeChannelTitle(m.ChannelTitle, m.ChannelRef, channelID),
			ChannelID: channelID, ChannelType: m.ChannelType, WhenLocal: when, Author: author,
			Reasons: append([]string{}, m.Reasons...), Command: command, Excerpt: excerpt,
		})
	}
	preview := &ActivityPreview{Messages: items, Total: len(messages)}
	if len(messages) > len(items) {
		preview.Remaining = len(messages) - len(items)
	}
	return preview
}

type CollectionPass struct {
	Connector  string
	FinishedAt *string
}

type StaleSource struct {
	Connector      string  `json:"connector"`
	LastFinishedAt *string `json:"last_finished_local,omitempty"`
	AgeMinutes     *int64  `json:"age_minutes,omitempty"`
}

type FreshnessReport struct {
	ThresholdMinutes int           `json:"threshold_minutes"`
	Sources          []StaleSource `json:"sources"`
	Warning          string        `json:"warning"`
}

const collectionTeamsSuffix = ":teams"

// A nil supportsChats keeps every ":teams" pass.
func FilterRelevantCollectionPasses(passes []CollectionPass, supportsChats func(provider string) bool) []CollectionPass {
	if len(passes) == 0 {
		return passes
	}
	kept := make([]CollectionPass, 0, len(passes))
	for _, pass := range passes {
		provider, isTeams := strings.CutSuffix(pass.Connector, collectionTeamsSuffix)
		chatsOff := supportsChats != nil && !supportsChats(provider)
		if !isTeams && ReadsOnlyChats(provider) && (chatsOff || hasPass(passes, provider+collectionTeamsSuffix)) {
			continue
		}
		if isTeams && provider != "" && supportsChats != nil && !supportsChats(provider) {
			continue
		}
		kept = append(kept, pass)
	}
	return kept
}

func hasPass(passes []CollectionPass, connector string) bool {
	return slices.ContainsFunc(passes, func(p CollectionPass) bool { return p.Connector == connector })
}

func staleCollectAdvice(sources []StaleSource) string {
	chats, other := false, false
	for _, source := range sources {
		if IsPassLabel(source.Connector) || ReadsOnlyChats(ConnectorOfPassLabel(source.Connector)) {
			chats = true
			continue
		}
		other = true
	}
	switch {
	case chats && other:
		return "msg.activite.collection_stale_both"
	case chats:
		return "msg.activite.collection_stale_teams"
	}
	return "msg.activite.collection_stale"
}

// Warns only, never blocks a send. No passes and fresh sources answer nil.
func EvaluateCollectionFreshness(passes []CollectionPass, nowISO string, loc *time.Location, thresholdMinutes int,
	tr *Translator) *FreshnessReport {
	if len(passes) == 0 || thresholdMinutes <= 0 {
		return nil
	}
	now, err := ParseUTC(nowISO)
	if err != nil {
		return nil
	}
	ordered := append([]CollectionPass{}, passes...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Connector < ordered[j].Connector })
	stale := []StaleSource{}
	for _, row := range ordered {
		if row.Connector == "" {
			continue
		}
		if row.FinishedAt == nil || *row.FinishedAt == "" {
			stale = append(stale, StaleSource{Connector: row.Connector})
			continue
		}
		finished, ferr := ParseUTC(*row.FinishedAt)
		if ferr != nil {
			continue
		}
		deltaSeconds := now.Sub(finished).Seconds()
		if deltaSeconds > float64(thresholdMinutes)*60 {
			age := int64(deltaSeconds / 60)
			local := LocalISO(finished, loc)
			stale = append(stale, StaleSource{Connector: row.Connector, LastFinishedAt: &local, AgeMinutes: &age})
		}
	}
	if len(stale) == 0 {
		return nil
	}
	details := []string{}
	for _, source := range stale {
		if source.AgeMinutes == nil {
			details = append(details, tr.T("msg.activite.source_never_finished", StringParam("source", source.Connector)))
		} else {
			details = append(details, tr.T("msg.activite.source_stale", StringParam("source", source.Connector),
				IntParam("age", *source.AgeMinutes), StringParam("quand", *source.LastFinishedAt)))
		}
	}
	return &FreshnessReport{
		ThresholdMinutes: thresholdMinutes,
		Sources:          stale,
		Warning: tr.M(staleCollectAdvice(stale), StringParam("sources", strings.Join(details, ", ")),
			IntParam("seuil", int64(thresholdMinutes))),
	}
}
