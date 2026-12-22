// Pure collection pass rules (ported from `assistant/collecte.py` and `assistant/services_collecte.py`):
// rate-limit backoff (429), off-hours routing, conversation loop budget, hot/reactive chat
// selection, pass health/error/warning streaks, answered/new-to-handle counting and lock file
// naming. No database, no clock, no filesystem I/O.

package core

import (
	"math"
	"regexp"
	"sort"
	"strings"
)

// Collection pass constants shared with Python (`assistant/collecte.py`, `services_collecte.py`).
const (
	DefaultLoopMaxSeconds    = 285 // 4m45s: yields before the next 5-minute pass
	TeamsLoopMaxSeconds      = 50  // 50s: yields before the next 1-minute Teams pass
	BackoffMinSeconds        = 120 // first backoff after HTTP 429
	BackoffMaxSeconds        = 900 // cap (15 minutes)
	PassHealthTeamsThreshold = 5   // consecutive failures before health alert on 1-min Teams passes
	UnreadableChatThreshold  = 5   // consecutive passes with same unreadable chat
	RepeatedWarningThreshold = 5   // consecutive passes with same warning (visum#127)
	PassHistoryDays          = 7   // pass purge retention window (visum#136)
	PassHistoryKeptPerReader = 10  // minimum passes kept per (connector, account)
	PassPurgeBatchLimit      = 500 // rows deleted per purge batch

	passWarningsPrefix = "avertissements : " //nolint:misspell // stored pass error format shared with Python
	passErrorPrefix    = "ECHEC : "          //nolint:misspell // stored pass error format shared with Python
	passErrorLead      = "ECHEC"             //nolint:misspell // stored pass error marker shared with Python

	// UnreadableChatMark is what a connector writes in a warning before a chat it could not read: the health of the
	// collection counts the passes that say so (`MARQUE_ILLISIBLE`).
	UnreadableChatMark = "chat illisible"
)

var (
	unreadableChatPattern = regexp.MustCompile(UnreadableChatMark + " (" + guardNotSpace + "+)")
	warningDigitsPattern  = regexp.MustCompile(`\p{Nd}+`)
	chatWindowTypes       = []string{ChannelTypeChat1a1, ChannelTypeGroupChat}
)

// BackoffAfter429 computes (nextBackoffSeconds, pauseSeconds) after a 429 throttle (`recul_apres_429`):
// doubles the current backoff within [BackoffMinSeconds, BackoffMaxSeconds] and never pauses less
// than ceil(retryAfterSeconds).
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

// PauseRemainingSeconds returns how many whole seconds remain until pauseUntilISO at nowISO
// (`pause_en_cours`), or 0 when no pause is active.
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

// OffHoursMode decides what a standard pass does (`mode_hors_creneau`): "complete", "notes", or "rien".
func OffHoursMode(notesOffHours bool, noteRefs []string, inWindow, force bool) string {
	if inWindow || force {
		return PassKindComplete
	}
	if notesOffHours && len(noteRefs) > 0 {
		return PassKindNotes
	}
	return "rien" //nolint:misspell // route name shared with Python
}

// TeamsRoute decides what a 1-minute Teams pass does (`voie_teams`): "teams" in window/forced,
// "notes" every 5th local minute off-hours when notes-off-hours is enabled, else "rien".
func TeamsRoute(notesOffHours bool, noteRefs []string, inWindow, force bool, localMinute int) string {
	if inWindow || force {
		return PassKindTeams
	}
	if notesOffHours && len(noteRefs) > 0 {
		if localMinute%5 == 0 {
			return PassKindNotes
		}
		return "rien" //nolint:misspell // route name shared with Python
	}
	return "rien" //nolint:misspell // route name shared with Python
}

// ConfiguredNoteRefs parses a comma-separated `collecte.chats_notes` setting (`refs_notes_configurees`).
func ConfiguredNoteRefs(raw string) []string {
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// LoopRefs returns hot chat refs followed by note chat refs without duplicates (`refs_boucle`).
func LoopRefs(hotRefs, noteRefs []string) []string {
	return mergeUniqueStrings(hotRefs, noteRefs)
}

// ShouldContinueLoop reports whether the hot-chat conversation loop should sleep and run another
// turn (`continuer_boucle`).
func ShouldContinueLoop(elapsedSec float64, refs []string, pauseSec, limitSec int, inWindow bool) bool {
	if limitSec <= 0 {
		limitSec = DefaultLoopMaxSeconds
	}
	return len(refs) > 0 && inWindow && elapsedSec+float64(pauseSec) < float64(limitSec)
}

// HotChatAuthorRow is the minimal author metadata of one recent chat message (ordered most-recent
// first) needed to find the interlocutor for conversation-mode mandate coverage.
type HotChatAuthorRow struct {
	FromOwner      bool
	AuthorPersonID *int64
}

// HotChatInterlocutor returns the author person id of the FIRST non-owner message in recent
// (most-recent first), even when that author is nil — never falling through to an older message's
// author (matches Python's `next((m["auteur_personne_id"] for m in derniers if not m["de_titulaire"]), None)`).
func HotChatInterlocutor(recent []HotChatAuthorRow) *int64 {
	for _, m := range recent {
		if !m.FromOwner {
			return m.AuthorPersonID
		}
	}
	return nil
}

// ChannelWindowRow is the channel metadata needed to select hot/reactive chats for one account.
type ChannelWindowRow struct {
	ID            int64
	System        string
	AccountID     *int64
	Type          string
	ExternalRef   string
	HotUntil      string
	ReactiveUntil string
}

// ChannelsOfAccount keeps only channels belonging to system and (when accountID is non-nil and >0)
// to that account or unattached legacy channels (`canaux_du_compte`, visum#135).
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

// HotChatRefs returns external refs of chats whose HotUntil is strictly after nowISO (`chats_chauds`).
func HotChatRefs(channels []ChannelWindowRow, nowISO string) []string {
	return activeWindowChatRefs(channels, nowISO, func(c ChannelWindowRow) string { return c.HotUntil })
}

// ReactiveChatRefs returns external refs of chats whose ReactiveUntil is strictly after nowISO (`chats_reactifs`).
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

// LeadingFailures counts consecutive leading "ECHEC..." statuses, most recent first (`echecs_en_tete`).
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

// HealthFailureCount returns consecutive failures counted for health (`echecs_sante`): 1-minute
// Teams/notes passes require at least PassHealthTeamsThreshold failures in a row.
func HealthFailureCount(kind string, statuses []string) int {
	n := LeadingFailures(statuses)
	if (kind == PassKindTeams || kind == PassKindNotes) && n < PassHealthTeamsThreshold {
		return 0
	}
	return n
}

// UnreadableChatsIn extracts the sorted unique chat refs named in "chat illisible <ref>" warnings
// inside a pass error string (`chats_illisibles_dans`).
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

// PersistentUnreadableChats returns sorted chat refs unreadable in EVERY one of the last threshold
// passes (`chats_illisibles_persistants`). Empty when fewer than threshold passes exist.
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

// PassWarning is one normalized warning extracted from a pass error string, preserving appearance
// order from the most recent pass.
type PassWarning struct {
	Key  string
	Text string
}

// WarningsIn parses ordered normalized warnings from a pass error string (`avertissements_dans`):
// digit runs become "#" so count/time variations share one key; unreadable chats have their own
// alert. Duplicate normalized keys keep their first occurrence (order and text).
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

// RepeatedWarnings returns warnings present in EVERY one of the last threshold passes
// (`avertissements_repetes`, visum#127), preserving the exact appearance order from the most
// recent pass. Empty when fewer than threshold passes exist.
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

// WarningStreakBroken reports whether warning key was absent from at least one pass in statuses
// (`serie_interrompue`).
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

// FormatPassWarnings formats pass warnings (`texte_avertissements`): unreadable-chat warnings first,
// each capped at 120 runes, joined by " | ", prefixed by "avertissements : ", capped at 600 runes.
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

// FormatPassError formats a fatal pass error for `passe.erreurs` ("ECHEC : " + first 400 runes).
func FormatPassError(errText string) string {
	return passErrorPrefix + truncateRunes(errText, 400)
}

// PassErrorClassLabel is a stored pass error class (`ErreurAuth`, `ErreurConnecteur`,
// `ErreurEnvoiIncertain` — Python exception names kept in `passe.erreurs` and in report values for
// parity) as a sentence in the language in force shows it. Any other class stands as written.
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

// MarkAnsweredWakeups marks wake-up candidates already answered by the owner in place
// (`marquer_repondus`, visum#416).
func MarkAnsweredWakeups(messages []WakeupMessage, answeredIDs map[int64]bool) {
	for i := range messages {
		if answeredIDs[messages[i].ID] {
			messages[i].Answered = true
		}
	}
}

// CountNewToHandle counts genuine new items to handle in a pass (`compter_nouveaux`, visum#416):
// excludes already-answered items and closed owner-exchange candidates (keeping owner notes).
func CountNewToHandle(messages []WakeupMessage) int {
	n := 0
	for _, m := range messages {
		if m.Answered || (m.Owner && !m.OwnerNotes) {
			continue
		}
		n++
	}
	return n
}

// CollectionLockPath returns the lock file path next to dbPath (`<dbPath>.<lockName>.lock`), or ""
// when dbPath is empty or an in-memory SQLite path. Defaults an empty lockName to the standard
// collection lock suffix.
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
