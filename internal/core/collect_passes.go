package core

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	DefaultLoopMaxSeconds    = 285
	TeamsLoopMaxSeconds      = 50
	BackoffMinSeconds        = 120
	BackoffMaxSeconds        = 900
	PassHealthChatsThreshold = 5 // consecutive failures before health alert on 1-min Teams passes
	UnreadableChatThreshold  = 5 // consecutive passes with same unreadable chat
	RepeatedWarningThreshold = 5 // consecutive passes with same warning (visum#127)
	PassHistoryDays          = 7
	PassHistoryKeptPerReader = 10  // minimum passes kept per (connector, account)
	PassPurgeBatchLimit      = 500 // rows deleted per purge batch

	passWarningsPrefix = "avertissements : " //nolint:misspell // stored pass error format shared with Python
	passErrorPrefix    = "ECHEC : "          //nolint:misspell // stored pass error format shared with Python
	passErrorLead      = "ECHEC"             //nolint:misspell // stored pass error marker shared with Python

	UnreadableChatMark = "chat illisible"
)

var (
	unreadableChatPattern = regexp.MustCompile(UnreadableChatMark + " (" + guardNotSpace + "+)")
	warningDigitsPattern  = regexp.MustCompile(`\p{Nd}+`)
	chatWindowTypes       = []string{ChannelTypeChat1a1, ChannelTypeGroupChat}
)

// Never pauses less than ceil(retryAfterSec): the server's own wait is respected.
func BackoffAfter429(currentBackoffSec int, retryAfterSec float64) (int, int) {
	next := 2 * currentBackoffSec
	if next < BackoffMinSeconds {
		next = BackoffMinSeconds
	}
	if next > BackoffMaxSeconds {
		next = BackoffMaxSeconds
	}
	retryCeil := 0
	if retryAfterSec > 0 {
		retryCeil = int(math.Ceil(retryAfterSec))
	}
	pause := next
	if retryCeil > pause {
		pause = retryCeil
	}
	return next, pause
}

// 0 when no pause is active.
func PauseRemainingSeconds(pauseUntilISO, nowISO string) int {
	if strings.TrimSpace(pauseUntilISO) == "" {
		return 0
	}
	until, errU := ParseUTC(pauseUntilISO)
	now, errN := ParseUTC(nowISO)
	if errU != nil || errN != nil {
		return 0
	}
	rem := until.Sub(now).Seconds()
	if rem <= 0 {
		return 0
	}
	return int(rem) + 1
}

func ConfiguredNoteRefs(raw string) []string {
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func LoopRefs(hotRefs, noteRefs []string) []string {
	return mergeUniqueStrings(hotRefs, noteRefs)
}

func ShouldContinueLoop(elapsedSec float64, refs []string, pauseSec, limitSec int, inWindow bool) bool {
	if limitSec <= 0 {
		limitSec = DefaultLoopMaxSeconds
	}
	return len(refs) > 0 && inWindow && elapsedSec+float64(pauseSec) < float64(limitSec)
}

type HotChatAuthorRow struct {
	FromOwner      bool
	AuthorPersonID *int64
}

// nil when the first non-owner message's author is unknown: never falls through to an older message.
func HotChatInterlocutor(recent []HotChatAuthorRow) *int64 {
	for _, m := range recent {
		if !m.FromOwner {
			return m.AuthorPersonID
		}
	}
	return nil
}

type ChannelWindowRow struct {
	ID            int64
	System        string
	AccountID     *int64
	Type          string
	ExternalRef   string
	HotUntil      string
	ReactiveUntil string
}

// nil or 0 keeps every channel of the system; otherwise only that account's or unattached ones.
func ChannelsOfAccount(channels []ChannelWindowRow, system string, accountID *int64) []ChannelWindowRow {
	out := []ChannelWindowRow{}
	for _, ch := range channels {
		if ch.System != system {
			continue
		}
		if accountID != nil && *accountID > 0 && ch.AccountID != nil && *ch.AccountID != *accountID {
			continue
		}
		out = append(out, ch)
	}
	return out
}

func HotChatRefs(channels []ChannelWindowRow, nowISO string) []string {
	return activeWindowChatRefs(channels, nowISO, func(c ChannelWindowRow) string { return c.HotUntil })
}

func ReactiveChatRefs(channels []ChannelWindowRow, nowISO string) []string {
	return activeWindowChatRefs(channels, nowISO, func(c ChannelWindowRow) string { return c.ReactiveUntil })
}

func activeWindowChatRefs(channels []ChannelWindowRow, nowISO string,
	untilOf func(ChannelWindowRow) string) []string {
	now, err := ParseUTC(nowISO)
	if err != nil {
		return []string{}
	}
	out := []string{}
	for _, ch := range channels {
		if !containsString(chatWindowTypes, ch.Type) {
			continue
		}
		raw := untilOf(ch)
		if raw == "" {
			continue
		}
		if until, err := ParseUTC(raw); err == nil && until.After(now) {
			out = append(out, ch.ExternalRef)
		}
	}
	return out
}

func LeadingFailures(statuses []string) int {
	n := 0
	for _, s := range statuses {
		if strings.HasPrefix(s, passErrorLead) {
			n++
		} else {
			break
		}
	}
	return n
}

func HealthFailureCount(kind string, statuses []string) int {
	n := LeadingFailures(statuses)
	if (kind == PassKindChats || kind == PassKindNotes) && n < PassHealthChatsThreshold {
		return 0
	}
	return n
}

func UnreadableChatsIn(errorText string) []string {
	matches := unreadableChatPattern.FindAllStringSubmatch(errorText, -1)
	seen := map[string]bool{}
	out := []string{}
	for _, m := range matches {
		if len(m) >= 2 && m[1] != "" && !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	sort.Strings(out)
	return out
}

// Empty when fewer than threshold passes exist.
func PersistentUnreadableChats(statuses []string, threshold int) []string {
	if threshold <= 0 {
		threshold = UnreadableChatThreshold
	}
	if len(statuses) < threshold {
		return []string{}
	}
	common := toStringSet(UnreadableChatsIn(statuses[0]))
	for _, s := range statuses[1:threshold] {
		if len(common) == 0 {
			return []string{}
		}
		present := toStringSet(UnreadableChatsIn(s))
		for ref := range common {
			if !present[ref] {
				delete(common, ref)
			}
		}
	}
	out := make([]string, 0, len(common))
	for ref := range common {
		out = append(out, ref)
	}
	sort.Strings(out)
	return out
}

type PassWarning struct {
	Key  string
	Text string
}

func WarningsIn(errorText string) []PassWarning {
	out := []PassWarning{}
	seen := map[string]bool{}
	for _, block := range strings.Split(errorText, " // ") {
		if !strings.HasPrefix(block, passWarningsPrefix) {
			continue
		}
		for _, item := range strings.Split(block[len(passWarningsPrefix):], " | ") {
			key := strings.TrimSpace(warningDigitsPattern.ReplaceAllString(item, "#"))
			if key == "" || unreadableChatPattern.MatchString(item) || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, PassWarning{Key: key, Text: strings.TrimSpace(item)})
		}
	}
	return out
}

// Empty when fewer than threshold passes exist.
func RepeatedWarnings(statuses []string, threshold int) []PassWarning {
	if threshold <= 0 {
		threshold = RepeatedWarningThreshold
	}
	if len(statuses) < threshold {
		return []PassWarning{}
	}
	common := WarningsIn(statuses[0])
	for _, s := range statuses[1:threshold] {
		if len(common) == 0 {
			return []PassWarning{}
		}
		present := warningKeySet(WarningsIn(s))
		kept := make([]PassWarning, 0, len(common))
		for _, w := range common {
			if present[w.Key] {
				kept = append(kept, w)
			}
		}
		common = kept
	}
	return common
}

func WarningStreakBroken(key string, statuses []string) bool {
	for _, s := range statuses {
		if !warningKeySet(WarningsIn(s))[key] {
			return true
		}
	}
	return false
}

func warningKeySet(warnings []PassWarning) map[string]bool {
	set := make(map[string]bool, len(warnings))
	for _, w := range warnings {
		set[w.Key] = true
	}
	return set
}

// Each warning capped at 120 runes, the whole text at 600.
func FormatPassWarnings(warnings []string) string {
	ordered := make([]string, len(warnings))
	copy(ordered, warnings)
	sort.SliceStable(ordered, func(i, j int) bool {
		ui := unreadableChatPattern.MatchString(truncateRunes(ordered[i], 120))
		uj := unreadableChatPattern.MatchString(truncateRunes(ordered[j], 120))
		return ui && !uj
	})
	parts := make([]string, len(ordered))
	for i, w := range ordered {
		parts[i] = truncateRunes(w, 120)
	}
	return truncateRunes(passWarningsPrefix+strings.Join(parts, " | "), 600)
}

// Keeps the first 400 runes of the error after the ECHEC prefix.
func FormatPassError(errText string) string {
	return passErrorPrefix + truncateRunes(errText, 400)
}

// Never the reason: it can quote the address of a local bridge. Unknown codes stand as external.
func PassFailureText(code string, status int) string {
	base, _ := SplitCode(code)
	entry, known := Lookup(base)
	if !known {
		entry, _ = Lookup(CodeExternal)
	}
	family, _ := familyNamed(entry.Family)
	text := entry.Public + " (" + family.Name + ", exit " + strconv.Itoa(family.Exit)
	if status > 0 {
		text += ", HTTP " + strconv.Itoa(status)
	}
	return text + ")"
}

func PassErrorClassLabel(class string, tr *Translator) string {
	switch class {
	case "ErreurAuth": //nolint:misspell // stored class name shared with Python
		return tr.T("msg.collecte.erreur_auth")
	case "ErreurConnecteur": //nolint:misspell // stored class name shared with Python
		return tr.T("msg.collecte.erreur_connecteur")
	case "ErreurEnvoiIncertain": //nolint:misspell // stored class name shared with Python
		return tr.T("msg.collecte.erreur_envoi_incertain")
	default:
		return class
	}
}

func MarkAnsweredWakeups(messages []WakeupMessage, answeredIDs map[int64]bool) {
	for i := range messages {
		if answeredIDs[messages[i].ID] {
			messages[i].Answered = true
		}
	}
}

func CountNewToHandle(messages []WakeupMessage) int {
	n := 0
	for _, m := range messages {
		if m.Answered || m.ReactedAfterSend || (m.Owner && !m.OwnerNotes) {
			continue
		}
		n++
	}
	return n
}

// "" when dbPath is empty or an in-memory SQLite path.
func CollectionLockPath(dbPath, lockName string) string {
	trimmed := strings.TrimSpace(dbPath)
	if trimmed == "" || trimmed == ":memory:" || strings.HasPrefix(trimmed, "file::memory:") {
		return ""
	}
	name := strings.TrimSpace(lockName)
	if name == "" {
		name = "collecte" //nolint:misspell // lock file suffix shared with Python
	}
	return trimmed + "." + name + ".lock"
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	n := 0
	for i := range s {
		if n == max {
			return s[:i]
		}
		n++
	}
	return s
}
