// The `to-handle` views (ported from `a_traiter`, `vue_conversations`, `vue_a_traiter` and
// `vue_attente_reponse` of `assistant/services_etat.py`): conversations grouped by section, one
// line per message, the explained state of named messages, and the conversations awaiting a
// reply. Strictly read-only: every block is derived from the shared triage list and plain
// reads; nothing is written, whoever reads.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// ToHandleOptions is the reading of one `to-handle` view.
type ToHandleOptions struct {
	NowISO               string
	Location             *time.Location
	Translator           *core.Translator
	Limit                int
	All                  bool
	ParticipationDays    *int
	DefaultMark          string
	Schedule             *core.ScheduleTable
	LearningWindow       *int
	LearningLimit        *int
	LearningWindowDays   int
	LearningCap          int
	LearningIntervalDays int
	EmbeddingModel       string
	Space                *core.SpaceScope // --space: nil reads every space
}

// ToHandleConversation is one conversation of the grouped view (`_conversation_publique`),
// before its public rendering.
type ToHandleConversation struct {
	Conversation *int64
	Title        *string
	ChannelType  string
	State        string
	Cause        string
	Messages     int
	IDs          []int64
	LastReceived *string
	Urgency      string
	FirstContact bool
	ToValidate   []int64
	CoveredBy    *int64
	ToConfirm    []int64
	SourceUnread *bool
	Notes        []string
}

// ToHandleResult is the conversations view of `to-handle` with its side blocks.
type ToHandleResult struct {
	Total          int
	Counts         map[string]int
	States         map[string]int
	CasesWaiting   int
	Hidden         *string
	Sections       map[string][]ToHandleConversation
	Cases          []core.CaseSectionEntry
	Suites         []SuiteEntry
	Deferred       *DeferredQualification
	Onboarding     *core.OnboardingBlock
	OnboardingWarn string
	ClosedNoReply  []NoReplyEntry
	Channels       map[int64]ChannelRow
	Checkpoint     *CheckpointExtras
}

// ChannelRow is one channel row as the views read it.
type ChannelRow struct {
	ID    int64
	Title *string
	Type  string
	Ref   *string
}

// ToHandleConversations is `a_traiter` without a checkpoint: the grouped conversations, the
// cases, and the suites, deferred qualifications, onboarding and closed-without-reply blocks.
func (d *DB) ToHandleConversations(ctx context.Context, opts ToHandleOptions) (ToHandleResult, error) {
	return d.toHandle(ctx, opts, "")
}

// ToHandleCheckpoints is `a_traiter --checkpoint LABEL`: the conversations view plus the
// checkpoint blocks (since the previous checkpoint, today's agenda, reading summary, due
// retries, proposed mandates, auto-send reports, and the weekly learning review). The
// caller resolves LABEL from the schedule; an empty label is the default view.
func (d *DB) ToHandleCheckpoint(ctx context.Context, opts ToHandleOptions, label string) (ToHandleResult, error) {
	return d.toHandle(ctx, opts, label)
}

// toHandle assembles the conversations view and, when label is set, its checkpoint blocks.
func (d *DB) toHandle(ctx context.Context, opts ToHandleOptions, label string) (ToHandleResult, error) {
	pairs, err := d.TriageList(ctx, TriageOptions{ParticipationDays: opts.ParticipationDays})
	if err != nil {
		return ToHandleResult{}, err
	}
	pairs = scopedPairs(pairs, opts.Space)
	isPremier := label != "" && opts.Schedule != nil && label == opts.Schedule.FirstCheckpoint()
	result, err := d.conversationsView(ctx, pairs, opts, label == "" || isPremier)
	if err != nil {
		return ToHandleResult{}, err
	}
	block, warn := d.OnboardingBlockGuarded(ctx, opts.NowISO, opts.Location, opts.Translator)
	result.Onboarding = block
	result.OnboardingWarn = warn
	if label != "" {
		extras, err := d.checkpointExtras(ctx, pairs, opts, label, result.Channels)
		if err != nil {
			return ToHandleResult{}, err
		}
		result.Checkpoint = extras
	}
	return result, nil
}

// conversationsView assembles `vue_conversations` and its side blocks. When checkPremier is
// possible the caller decides about the closed-without-reply block, which the default view
// and the first checkpoint carry.
func (d *DB) conversationsView(ctx context.Context, pairs []TriagePair, opts ToHandleOptions, withClosedNoReply bool) (ToHandleResult, error) {
	result := ToHandleResult{
		Sections: map[string][]ToHandleConversation{},
		Channels: map[int64]ChannelRow{},
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		channels, err := channelRows(ctx, c)
		if err != nil {
			return err
		}
		result.Channels = channels
		entries := groupTriageConversations(pairs, channels)
		counts := core.ConversationSectionCounts(entries)
		result.Counts = counts
		result.Total = counts[core.ConversationSectionToHandle] + counts[core.ConversationSectionFirstContacts]
		states := core.CountStates(triageStatesOf(pairs))
		result.States = states
		result.Hidden = hiddenLine(opts.Translator, states)
		caseRows, err := waitingCaseRows(ctx, c, opts.Space)
		if err != nil {
			return err
		}
		waitingOwner := core.WaitingCases(caseRows, core.CaseStateWaitingOwner, opts.NowISO, opts.Location)
		result.CasesWaiting = len(waitingOwner)
		section, err := core.CaseSection(caseRows, newMessagesByCase(pairs), opts.NowISO, opts.Location)
		if err != nil {
			return err
		}
		result.Cases = section
		bySection := core.ConversationsBySection(entries, opts.All)
		limit := opts.Limit
		if limit <= 0 {
			limit = 50
		}
		sectionNames := core.ConversationSections
		if opts.All {
			sectionNames = core.ConversationAllSections
		}
		tr := ruleTranslator(opts.Translator)
		for _, name := range sectionNames {
			list := bySection[name]
			if len(list) > limit {
				list = list[:limit]
			}
			converted := make([]ToHandleConversation, 0, len(list))
			for _, entry := range list {
				converted = append(converted, toHandleConversationOf(entry, opts.Location, tr))
			}
			result.Sections[name] = converted
		}
		return d.fillConversationSide(ctx, c, &result, pairs, opts, withClosedNoReply)
	})
	if err != nil {
		return ToHandleResult{}, fmt.Errorf("read to-handle: %w", err)
	}
	return result, nil
}

// fillConversationSide reads the per-conversation source flags and draft notes, then the
// suites, deferred qualifications, onboarding and closed-without-reply blocks.
func (d *DB) fillConversationSide(ctx context.Context, c *sql.Conn, result *ToHandleResult,
	pairs []TriagePair, opts ToHandleOptions, withClosedNoReply bool) error {
	ids := []int64{}
	for _, list := range result.Sections {
		for _, entry := range list {
			if entry.Conversation != nil {
				ids = append(ids, *entry.Conversation)
			}
		}
	}
	unread, err := sourceUnreadByChannel(ctx, c, ids)
	if err != nil {
		return err
	}
	for name, list := range result.Sections {
		for i := range list {
			entry := &result.Sections[name][i]
			if entry.Conversation == nil {
				continue
			}
			if flag, ok := unread[*entry.Conversation]; ok {
				entry.SourceUnread = &flag
			}
			if len(entry.ToValidate) > 0 {
				notes, err := draftNotes(ctx, c, *entry.Conversation, opts.Location, ruleTranslator(opts.Translator))
				if err != nil {
					return err
				}
				if len(notes) > 0 {
					entry.Notes = notes
				}
			}
		}
	}
	suites, err := suitesVue(ctx, c, opts.NowISO, opts.Location, ruleTranslator(opts.Translator), opts.Space)
	if err != nil {
		return err
	}
	result.Suites = suites
	deferred, err := deferredQualifications(ctx, c, opts.Translator)
	if err != nil {
		return err
	}
	result.Deferred = deferred
	if withClosedNoReply {
		closed, err := closedNoReplyVue(ctx, c, opts.NowISO, opts.Location, ruleTranslator(opts.Translator), opts.Space)
		if err != nil {
			return err
		}
		result.ClosedNoReply = closed
	}
	return nil
}

// groupTriageConversations maps the shared list to the pure conversation grouping.
func groupTriageConversations(pairs []TriagePair, channels map[int64]ChannelRow) []core.ConversationEntry {
	convPairs := make([]core.ConversationPair, 0, len(pairs))
	for _, pair := range pairs {
		convPairs = append(convPairs, core.ConversationPair{
			Message: core.ConversationMessage{
				ID: pair.Message.ID, ChannelID: pair.Message.ChannelID,
				ChannelType: textValue(pair.Message.ChannelType),
				ReceivedAt:  textValue(pair.Message.ReceivedAt), Urgency: pair.Message.Urgency,
			},
			State: pair.State.State, Cause: pair.State.Cause, CoveredBy: pair.State.CoveredBy,
		})
	}
	convChannels := make(map[int64]core.ConversationChannel, len(channels))
	for id, channel := range channels {
		convChannels[id] = core.ConversationChannel{Title: channel.Title, Type: channel.Type}
	}
	return core.GroupConversations(convPairs, convChannels)
}

// toHandleConversationOf renders one grouped entry as the view shows it (local last time, the
// confirm command when a reply may cover).
func toHandleConversationOf(entry core.ConversationEntry, loc *time.Location, tr *core.Translator) ToHandleConversation {
	out := ToHandleConversation{
		Conversation: entry.Conversation, Title: entry.Title, ChannelType: entry.ChannelType,
		State: entry.State, Cause: entry.Cause, Messages: entry.Messages, IDs: entry.IDs,
		LastReceived: localPtr(textValue(entry.LastReceived), loc), Urgency: entry.Urgency,
		FirstContact: entry.FirstContact, ToValidate: entry.ToValidateIDs,
		CoveredBy: entry.CoveredByReply, ToConfirm: entry.ToConfirmIDs,
	}
	return out
}

// channelRows reads every channel row by id (`_canaux`), sealed conversations hidden (#695).
func channelRows(ctx context.Context, c *sql.Conn) (map[int64]ChannelRow, error) {
	rows, err := rowMap(ctx, c, "SELECT id, titre, type, ref_externe FROM canal WHERE "+unsealedChannelCondition("canal"))
	if err != nil {
		return nil, err
	}
	out := make(map[int64]ChannelRow, len(rows))
	for _, row := range rows {
		id := mustInt(row, "id")
		out[id] = ChannelRow{ID: id, Title: textPtr(row, "titre"), Type: rowString(row, "type"), Ref: textPtr(row, "ref_externe")}
	}
	return out, nil
}

// waitingCasesSQL reads the cases that may wait (`SQL_DOSSIERS_ATTENTE`), sealed-only cases hidden (#695). Pure SQL text.
func waitingCasesSQL() string {
	return "SELECT id, titre, etat, echeance FROM dossier WHERE etat IN ('ouvert','attente_titulaire','attente_tiers') AND " + unsealedCaseCondition("dossier")
}

// waitingCaseRows reads the cases that may wait (`SQL_DOSSIERS_ATTENTE`), sealed-only cases hidden (#695).
func waitingCaseRows(ctx context.Context, c *sql.Conn, scope *core.SpaceScope) ([]core.CaseRow, error) {
	rows, err := rowMap(ctx, c, waitingCasesSQL())
	if err != nil {
		return nil, err
	}
	out := make([]core.CaseRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, core.CaseRow{
			ID: mustInt(row, "id"), Title: rowString(row, "titre"),
			State: rowString(row, "etat"), Deadline: rowString(row, "echeance"),
		})
	}
	return scopedCases(ctx, c, out, scope)
}

// newMessagesByCase counts, per case, its open messages still waiting (`nouveaux_par_dossier`).
func newMessagesByCase(pairs []TriagePair) map[int64]int {
	out := map[int64]int{}
	for _, pair := range pairs {
		if pair.State.Cause == "case" && pair.Message.CaseID != nil {
			out[*pair.Message.CaseID]++
		}
	}
	return out
}

// triageStatesOf extracts the derived states of the pairs.
func triageStatesOf(pairs []TriagePair) []core.ProcessingState {
	states := make([]core.ProcessingState, len(pairs))
	for i, pair := range pairs {
		states[i] = pair.State
	}
	return states
}

// hiddenLine is `services_triage.ligne_masques`: what the view hides, or nil.
func hiddenLine(tr *core.Translator, counts map[string]int) *string {
	hidden := counts[core.StateInformational]
	handled := counts[core.StateHandledByOwner] + counts[core.StateHandledAuto]
	if hidden == 0 && handled == 0 {
		return nil
	}
	translator := ruleTranslator(tr)
	line := translator.T("msg.services_triage.hidden",
		core.IntParam("informatifs", int64(hidden)), core.IntParam("traites", int64(handled)),
		core.StringParam("prog", translator.Prog)) //nolint:misspell // message parameter names, shared with Python
	return &line
}

// ToHandleMessagesResult is the per-message view (`vue_a_traiter`).
type ToHandleMessagesResult struct {
	Total          int
	States         map[string]int
	Hidden         *string
	Messages       []TriageSummaryWithState
	Confirm        []TriageSummaryWithState
	ToRead         []TriageSummaryWithState
	Informational  []TriageSummaryWithState
	Handled        []TriageSummaryWithState
	HasAll         bool
	Suites         []SuiteEntry
	Deferred       *DeferredQualification
	Onboarding     *core.OnboardingBlock
	OnboardingWarn string
	ClosedNoReply  []NoReplyEntry
	Checkpoint     *CheckpointExtras
}

// TriageSummaryWithState is one summary with its derived state fields appended.
type TriageSummaryWithState struct {
	Summary   TriageSummary
	State     string
	Cause     string
	CoveredBy *int64
}

// ToHandleMessages is `--messages`: `messages` to handle and to validate, `a_confirmer` and
// `a_lire` sections, every count, and with `--all` the hidden sections.
func (d *DB) ToHandleMessages(ctx context.Context, opts ToHandleOptions) (ToHandleMessagesResult, error) {
	return d.toHandleMessages(ctx, opts, "")
}

// ToHandleMessagesCheckpoint is `--messages --checkpoint LABEL`: the per-message view plus
// the checkpoint blocks.
func (d *DB) ToHandleMessagesCheckpoint(ctx context.Context, opts ToHandleOptions, label string) (ToHandleMessagesResult, error) {
	return d.toHandleMessages(ctx, opts, label)
}

func (d *DB) toHandleMessages(ctx context.Context, opts ToHandleOptions, label string) (ToHandleMessagesResult, error) {
	pairs, err := d.TriageList(ctx, TriageOptions{ParticipationDays: opts.ParticipationDays})
	if err != nil {
		return ToHandleMessagesResult{}, err
	}
	pairs = scopedPairs(pairs, opts.Space)
	result := ToHandleMessagesResult{States: core.CountStates(triageStatesOf(pairs)), HasAll: opts.All}
	result.Hidden = hiddenLine(opts.Translator, result.States)
	for _, state := range core.TriageVisibleStates {
		result.Total += result.States[state]
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	summarize := func(wanted []string) ([]TriageSummaryWithState, error) {
		chosen := []TriagePair{}
		for _, pair := range pairs {
			if containsString(wanted, pair.State.State) {
				chosen = append(chosen, pair)
			}
		}
		sortTriageByUrgency(chosen)
		if len(chosen) > limit {
			chosen = chosen[:limit]
		}
		rows := make([]TriageRow, len(chosen))
		for i, pair := range chosen {
			rows[i] = pair.Message
		}
		summaries, err := d.TriageSummaries(ctx, rows, TriageSummaryOptions{
			NowISO: opts.NowISO, DefaultMark: opts.DefaultMark,
			Location: opts.Location, Translator: opts.Translator,
		})
		if err != nil {
			return nil, err
		}
		out := make([]TriageSummaryWithState, 0, len(chosen))
		for i, pair := range chosen {
			out = append(out, TriageSummaryWithState{
				Summary: summaries[i], State: pair.State.State,
				Cause: pair.State.Cause, CoveredBy: pair.State.CoveredBy,
			})
		}
		return out, nil
	}
	if result.Messages, err = summarize(core.TriageVisibleStates); err != nil {
		return ToHandleMessagesResult{}, err
	}
	if result.Confirm, err = summarize([]string{core.StateToConfirm}); err != nil {
		return ToHandleMessagesResult{}, err
	}
	if result.ToRead, err = summarize([]string{core.StateToRead}); err != nil {
		return ToHandleMessagesResult{}, err
	}
	if opts.All {
		if result.Informational, err = summarize([]string{core.StateInformational}); err != nil {
			return ToHandleMessagesResult{}, err
		}
		if result.Handled, err = summarize([]string{core.StateHandledByOwner, core.StateHandledAuto}); err != nil {
			return ToHandleMessagesResult{}, err
		}
	}
	isPremier := label != "" && opts.Schedule != nil && label == opts.Schedule.FirstCheckpoint()
	err = d.readConn(ctx, func(c *sql.Conn) error {
		suites, err := suitesVue(ctx, c, opts.NowISO, opts.Location, ruleTranslator(opts.Translator), opts.Space)
		if err != nil {
			return err
		}
		result.Suites = suites
		deferred, err := deferredQualifications(ctx, c, opts.Translator)
		if err != nil {
			return err
		}
		result.Deferred = deferred
		if label == "" || isPremier {
			closed, err := closedNoReplyVue(ctx, c, opts.NowISO, opts.Location, ruleTranslator(opts.Translator), opts.Space)
			if err != nil {
				return err
			}
			result.ClosedNoReply = closed
		}
		return nil
	})
	if err != nil {
		return ToHandleMessagesResult{}, err
	}
	block, warn := d.OnboardingBlockGuarded(ctx, opts.NowISO, opts.Location, opts.Translator)
	result.Onboarding = block
	result.OnboardingWarn = warn
	if label != "" {
		var channels map[int64]ChannelRow
		err := d.readConn(ctx, func(c *sql.Conn) error {
			var err error
			channels, err = channelRows(ctx, c)
			return err
		})
		if err != nil {
			return ToHandleMessagesResult{}, err
		}
		extras, err := d.checkpointExtras(ctx, pairs, opts, label, channels)
		if err != nil {
			return ToHandleMessagesResult{}, err
		}
		result.Checkpoint = extras
	}
	return result, nil
}

// sortTriageByUrgency orders pairs by urgency rank, then age, then id (`cle_tri_a_traiter`).
func sortTriageByUrgency(pairs []TriagePair) {
	rank := func(urgency string) int {
		switch urgency {
		case "immediate":
			return 0
		case "point":
			return 1
		case "aucune": //nolint:misspell // stored urgency value, shared with Python
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		if rank(pairs[i].Message.Urgency) != rank(pairs[j].Message.Urgency) {
			return rank(pairs[i].Message.Urgency) < rank(pairs[j].Message.Urgency)
		}
		ri, rj := textValue(pairs[i].Message.ReceivedAt), textValue(pairs[j].Message.ReceivedAt)
		if ri != rj {
			return ri < rj
		}
		return pairs[i].Message.ID < pairs[j].Message.ID
	})
}

// ToHandleAwaitingResult is `--awaiting-reply` (`vue_attente_reponse`).
type ToHandleAwaitingResult struct {
	SinceLocal string
	Total      int
	Entries    []core.LastWordEntry
	Cases      []core.WaitingCase
}

// ToHandleAwaiting is `a_traiter --awaiting-reply`: where the last word is the owner's or
// the assistant's since the given instant (default handled by the caller), and the cases
// waiting for a third party.
func (d *DB) ToHandleAwaiting(ctx context.Context, sinceISO string, opts ToHandleOptions) (ToHandleAwaitingResult, error) {
	var result ToHandleAwaitingResult
	err := d.readConn(ctx, func(c *sql.Conn) error {
		lastRows, err := rowMap(ctx, c, awaitingLastSQL, sinceISO)
		if err != nil {
			return err
		}
		byChannel := map[int64]map[string]any{}
		for _, row := range scopedRows(lastRows, "canal_id", opts.Space) {
			byChannel[mustInt(row, "canal_id")] = row
		}
		deadlines, err := caseDeadlinesByChannel(ctx, c)
		if err != nil {
			return err
		}
		inputs := make([]core.LastWordInput, 0, len(byChannel))
		for _, row := range byChannel {
			inputs = append(inputs, core.LastWordInput{
				ChannelID: mustInt(row, "canal_id"), Title: textPtr(row, "titre"),
				ChannelType: rowString(row, "canal_type"), Sender: textPtr(row, "emetteur"),
				ReceivedAt:      textPtr(row, "recu_le"),
				MeetingResponse: rowString(row, "meeting_response") != "",
				Mode:            textPtr(row, "mode"),
			})
		}
		result.Entries = core.LastWordEntries(inputs, sinceISO, opts.NowISO, opts.Location, deadlines)
		caseRows, err := waitingCaseRows(ctx, c, opts.Space)
		if err != nil {
			return err
		}
		result.Cases = core.WaitingCases(caseRows, "attente_tiers", opts.NowISO, opts.Location)
		return nil
	})
	if err != nil {
		return ToHandleAwaitingResult{}, fmt.Errorf("read the awaiting replies: %w", err)
	}
	result.Total = len(result.Entries)
	result.SinceLocal = textValue(localPtr(sinceISO, opts.Location))
	return result, nil
}

var awaitingLastSQL = `WITH d AS (SELECT canal_id, MAX(recu_le) AS r FROM message WHERE recu_le >= ?
        AND ` + unsealedMessageCondition("message") + ` GROUP BY canal_id)
    SELECT m.id, m.canal_id, m.emetteur, m.recu_le, m.meeting_response, c.titre, c.type AS canal_type,
        (SELECT e.mode FROM envoi e WHERE e.simule=0 AND e.ref_message=m.ref_message ORDER BY e.id DESC LIMIT 1) AS mode
    FROM d JOIN message m ON m.canal_id=d.canal_id AND m.recu_le=d.r JOIN canal c ON c.id=d.canal_id
    WHERE ` + unsealedMessageCondition("m") + ` ORDER BY m.id`

var awaitingDeadlinesSQL = `SELECT DISTINCT m.canal_id, d.id, d.echeance FROM message m JOIN dossier d ON d.id=m.dossier_id
    WHERE d.etat IN ('ouvert','attente_titulaire','attente_tiers') AND d.echeance IS NOT NULL AND ` + unsealedMessageCondition("m") + ` AND ` + unsealedCaseCondition("d") + `
    ORDER BY d.echeance, d.id`

// caseDeadlinesByChannel is `_echeances_par_conversation`: the nearest deadline per channel.
func caseDeadlinesByChannel(ctx context.Context, c *sql.Conn) (map[int64]core.CaseDeadline, error) {
	rows, err := rowMap(ctx, c, awaitingDeadlinesSQL)
	if err != nil {
		return nil, err
	}
	out := map[int64]core.CaseDeadline{}
	for _, row := range rows {
		channelID := mustInt(row, "canal_id")
		if _, seen := out[channelID]; seen {
			continue
		}
		caseID := mustInt(row, "id")
		out[channelID] = core.CaseDeadline{CaseID: &caseID, Deadline: textPtr(row, "echeance")}
	}
	return out, nil
}
