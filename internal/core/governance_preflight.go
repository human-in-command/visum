// Minting a confirmed binding and authorizing a send stay on the write path: this file
// authorizes nothing and reads no clock.

package core

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// In minutes: how long an opened pre-flight stays usable.
const PreflightDurationMinutes = 20

// Stored pre-flight states and actions, shared with the Python schema byte for byte.
const (
	PreflightStateOpen      = "ouvert"   //nolint:misspell // stored state shared with Python
	PreflightStateConfirmed = "confirme" //nolint:misspell // stored state shared with Python
	PreflightStateConsumed  = "consomme" //nolint:misspell // stored state shared with Python
	PreflightStateExpired   = "expire"
	PreflightStateCancelled = "annule" //nolint:misspell // stored state shared with Python
	PreflightActionMessage  = "message"
	PreflightActionMail     = "mail"
	PreflightActionAgenda   = "agenda"
	PreflightActionReaction = "reaction"
	// No pre-flight is opened for a mark: it is not one of PreflightActions.
	PreflightActionMark = "mark"
)

var PreflightStates = []string{PreflightStateOpen, PreflightStateConfirmed, PreflightStateConsumed, PreflightStateExpired, PreflightStateCancelled}

var PreflightActions = []string{PreflightActionMessage, PreflightActionMail, PreflightActionAgenda, PreflightActionReaction}

// Compares instants as text: the stored shape makes that order correct.
func EffectivePreflightState(state, expiresAt, nowISO string) string {
	if (state == PreflightStateOpen || state == PreflightStateConfirmed) && expiresAt <= nowISO {
		return PreflightStateExpired
	}
	return state
}

func PreflightExpiry(now time.Time, minutes int) string {
	return ToUTCISO(now.Add(time.Duration(minutes) * time.Minute))
}

var preflightReferencePattern = regexp.MustCompile(`^(?i)(?:pf-?)?([0-9]+)$`)

func ParsePreflightReference(text string) (int64, error) {
	m := preflightReferencePattern.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return 0, fmt.Errorf("unreadable preflight reference %q", text)
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("unreadable preflight reference %q: %w", text, err)
	}
	return id, nil
}

func FormatPreflightReference(id int64) string {
	return fmt.Sprintf("PF-%d", id)
}

func NormalizePreflightText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return pythonStrip(text)
}

func NormalizedMembers(addresses []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, a := range addresses {
		v := foldKey(a)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

type PreflightRecord struct {
	ID             int64
	State          string
	Action         string
	ChannelID      int64
	RecipientNames []string
	TopicText      string
	Commitment     string
	MessageID      *int64
	CreatedAt      string
	ExpiresAt      string
	ConfirmedAt    string
	ConsumedAt     string
	SendID         *int64
	By             string
	EventID        *int64
}

type PreflightSummary struct {
	Reference        string   `json:"reference"`
	State            string   `json:"state"`
	Action           string   `json:"action"`
	ChannelID        int64    `json:"channel"`
	Recipients       []string `json:"recipients"`
	TopicText        string   `json:"topic_text"`
	Commitment       string   `json:"commitment"`
	MessageID        *int64   `json:"message"`
	CreatedAtLocal   *string  `json:"created_at_local"`
	ExpiresLocal     *string  `json:"expires_local"`
	ConfirmedAtLocal *string  `json:"confirmed_at_local"`
	ConsumedAtLocal  *string  `json:"consumed_at_local"`
	SendID           *int64   `json:"send"`
	By               string   `json:"by"`
	EventID          *int64   `json:"event"`
}

// nil when absent; an unreadable stored instant is written as it is.
func localISOOrNil(iso string, loc *time.Location) *string {
	if iso == "" {
		return nil
	}
	parsed, err := ParseUTC(iso)
	if err != nil {
		out := iso
		return &out
	}
	out := LocalISO(parsed, loc)
	return &out
}

func SummarizePreflight(rec PreflightRecord, nowISO string, loc *time.Location) PreflightSummary {
	names := rec.RecipientNames
	if names == nil {
		names = []string{}
	}
	return PreflightSummary{
		Reference:        FormatPreflightReference(rec.ID),
		State:            EffectivePreflightState(rec.State, rec.ExpiresAt, nowISO),
		Action:           rec.Action,
		ChannelID:        rec.ChannelID,
		Recipients:       append([]string{}, names...),
		TopicText:        rec.TopicText,
		Commitment:       rec.Commitment,
		MessageID:        cloneInt64Ptr(rec.MessageID),
		CreatedAtLocal:   localISOOrNil(rec.CreatedAt, loc),
		ExpiresLocal:     localISOOrNil(rec.ExpiresAt, loc),
		ConfirmedAtLocal: localISOOrNil(rec.ConfirmedAt, loc),
		ConsumedAtLocal:  localISOOrNil(rec.ConsumedAt, loc),
		SendID:           cloneInt64Ptr(rec.SendID),
		By:               rec.By,
		EventID:          cloneInt64Ptr(rec.EventID),
	}
}
