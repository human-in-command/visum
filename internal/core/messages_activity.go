//nolint:misspell // the Python module name, kept as the reference
// Cross-channel and same-topic freshness (ported from `assistant/noyau/activite.py`), pure: strict
// certain-fact matching only — the same person by id on another channel, the same topic by id anywhere.
// Notes and calendar channels are always excluded, a display name or a subject resemblance never matches.
// Collection freshness warns visibly and never blocks a send.

package core

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// The freshness sizes of the reference.
const (
	RecentActivityDays        = 7
	CollectionStaleMinutes    = 60
	ActivityPreviewMax        = 5
	ActivityExcerptChars      = 160
	DefaultActivityWindowDays = RecentActivityDays
)

// The match reasons and selection modes.
const (
	ActivityReasonSamePerson = "same_person"
	ActivityReasonSameTopic  = "same_topic"
	ActivityModePreview      = "preview"
	ActivityModeAfterOpen    = "after_open"
)

// ActivityExcludedChannelTypes never match.
var ActivityExcludedChannelTypes = []string{"notes", "agenda"} //nolint:misspell // stored channel types, shared with Python

// RecentWindowStart is the lookback bound when there is no reference message: now minus days, as UTC ISO.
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

// TrackingKey is the stable identifier of a message for the seen set: its remote reference when present,
// else "msg:<id>".
func TrackingKey(refMessage *string, id int64) string {
	if refMessage != nil && strings.TrimSpace(*refMessage) != "" {
		return *refMessage
	}
	return "msg:" + strconv.FormatInt(id, 10)
}

// ActivityCandidate is one message as the freshness check reads it.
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

// ActivitySelection is one freshness selection question.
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

// MatchReasons is the deterministic match reasons of a candidate: a subset of same_person and
// same_topic. The owner ids are taken out of the person ids first, as the reference does.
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
	if len(people) > 0 && otherChannel {
		authorOK := m.AuthorPersonID != nil && people[*m.AuthorPersonID]
		destOK := false
		for _, id := range m.RecipientPersonIDs {
			if people[id] {
				destOK = true
			}
		}
		memberOK := false
		if m.ChannelType == "chat_1a1" { //nolint:misspell // stored channel type, shared with Python
			for _, id := range m.OneToOneMemberIDs {
				if people[id] {
					memberOK = true
				}
			}
		}
		if authorOK || destOK || memberOK {
			reasons = append(reasons, ActivityReasonSamePerson)
		}
	}
	if len(topics) > 0 && m.TopicID != nil && topics[*m.TopicID] {
		reasons = append(reasons, ActivityReasonSameTopic)
	}
	return reasons
}

// SelectActivity keeps the matching candidates, deduplicated by id. In preview mode the messages are
// strictly after the bound, newest first. After opening, unseen messages arrived after the opening
// (received after the bound, or id past the snapshot, else created after the bound), oldest first.
func SelectActivity(candidates []ActivityCandidate, opts ActivitySelection) []ActivityCandidate {
	mode := opts.Mode
	if mode == "" {
		mode = ActivityModePreview
	}
	excluded := idSet(opts.ExcludeIDs)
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
	kept := map[int64]ActivityCandidate{}
	for _, m := range candidates {
		if m.ChannelID == nil || m.ReceivedAt == "" || excluded[m.ID] {
			continue
		}
		if _, dup := kept[m.ID]; dup {
			continue
		}
		key := TrackingKey(m.RefMessage, m.ID)
		if mode == ActivityModeAfterOpen && (seen[key] || (m.RefMessage != nil && seen[*m.RefMessage])) {
			continue
		}
		reasons := MatchReasons(m, opts.PersonIDs, opts.TopicIDs, opts.ChannelID, opts.OwnerIDs)
		if len(reasons) == 0 {
			continue
		}
		received, err := ParseUTC(m.ReceivedAt)
		if err != nil {
			continue
		}
		if mode == ActivityModePreview {
			if since != nil && !received.After(*since) {
				continue
			}
		} else {
			afterReceived := since == nil || received.After(*since)
			afterBase := false
			if opts.MaxOpenID != nil {
				afterBase = m.ID > *opts.MaxOpenID
			} else if m.CreatedAt != nil && since != nil {
				if created, cerr := ParseUTC(*m.CreatedAt); cerr == nil {
					afterBase = created.After(*since)
				}
			}
			if !afterReceived && !afterBase {
				continue
			}
		}
		entry := m
		entry.Reasons = reasons
		entry.TrackingRef = key
		kept[m.ID] = entry
	}
	out := make([]ActivityCandidate, 0, len(kept))
	for _, entry := range kept {
		out = append(out, entry)
	}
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
	return out
}

// ActivityPreviewItem is one surfaced message of the preview block.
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

// ActivityPreview is the concise block surfaced before a send.
type ActivityPreview struct {
	Messages  []ActivityPreviewItem `json:"messages"`
	Total     int                   `json:"total"`
	Remaining int                   `json:"remaining,omitempty"`
}

// PreviewActivity builds the concise block: at most limit items, the excerpt masked and readable, never
// a qualification. Empty input answers nil.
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

// CollectionPass is one source's latest finished collection pass.
type CollectionPass struct {
	Connector  string
	FinishedAt *string
}

// StaleSource is one source past the freshness threshold, or never finished.
type StaleSource struct {
	Connector      string  `json:"connector"`
	LastFinishedAt *string `json:"last_finished_local,omitempty"`
	AgeMinutes     *int64  `json:"age_minutes,omitempty"`
}

// FreshnessReport is the collection freshness warning, structured.
type FreshnessReport struct {
	ThresholdMinutes int           `json:"threshold_minutes"`
	Sources          []StaleSource `json:"sources"`
	Warning          string        `json:"warning"`
}

// collectionTeamsSuffix marks a chat/Teams collection pass on a connector (`<provider>:teams`).
const collectionTeamsSuffix = ":teams"

// FilterRelevantCollectionPasses omits `<provider>:teams` passes for providers that do not support chats
// (`supportsChats(provider) == false`), while keeping bare `<provider>` passes and `:teams` passes for
// chat-capable or unknown providers. A nil supportsChats keeps every pass unchanged.
func FilterRelevantCollectionPasses(passes []CollectionPass, supportsChats func(provider string) bool) []CollectionPass {
	if supportsChats == nil || len(passes) == 0 {
		return passes
	}
	kept := make([]CollectionPass, 0, len(passes))
	for _, pass := range passes {
		if provider, isTeams := strings.CutSuffix(pass.Connector, collectionTeamsSuffix); isTeams && provider != "" {
			if !supportsChats(provider) {
				continue
			}
		}
		kept = append(kept, pass)
	}
	return kept
}

// EvaluateCollectionFreshness warns when the latest finished pass of a source is older than the
// threshold; a source that never finished is stale too. Fresh sources and no passes answer nil. This
// never blocks anything: it only reports.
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
		Warning: tr.M("msg.activite.collection_stale", StringParam("sources", strings.Join(details, ", ")),
			IntParam("seuil", int64(thresholdMinutes))),
	}
}
