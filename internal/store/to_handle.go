// Strictly read-only: nothing is written, whoever reads.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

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

type ChannelRow struct {
	ID    int64
	Title *string
	Type  string
	Ref   *string
}

func (d *DB) ToHandleConversations(ctx context.Context, opts ToHandleOptions) (ToHandleResult, error) {
	return d.toHandle(ctx, opts, "")
}

// An empty label is the default view; the caller resolves the label from the schedule.
func (d *DB) ToHandleCheckpoint(ctx context.Context, opts ToHandleOptions, label string) (ToHandleResult, error) {
	return d.toHandle(ctx, opts, label)
}

func (d *DB) toHandle(ctx context.Context, opts ToHandleOptions, label string) (ToHandleResult, error) {
	var people knownPeople
	pairs, err := d.triageList(ctx, TriageOptions{ParticipationDays: opts.ParticipationDays}, &people)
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
		extras, err := d.checkpointExtras(ctx, checkpointTriage{pairs, people}, opts, label, result.Channels)
		if err != nil {
			return ToHandleResult{}, err
		}
		result.Checkpoint = extras
		if err := d.markTakenBy(ctx, result.Sections); err != nil {
			return ToHandleResult{}, err
		}
	}
	return result, nil
}

func (d *DB) conversationsView(ctx context.Context, pairs []TriagePair, opts ToHandleOptions, withClosedNoReply bool) (ToHandleResult, error) {
	result := ToHandleResult{
		Sections: map[string][]ToHandleConversation{},
		Channels: map[int64]ChannelRow{},
	}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		channels, err := channelRowsForIDs(ctx, c, pairChannelIDs(pairs))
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

func (d *DB) fillConversationSide(ctx context.Context, c *sql.Conn, result *ToHandleResult,
	pairs []TriagePair, opts ToHandleOptions, withClosedNoReply bool) error {
	ids := fillConversationSideIDs(result)
	unread, err := sourceUnreadByChannel(ctx, c, ids)
	if err != nil {
		return err
	}
	if err := fillConversationSideEntries(ctx, c, result, unread, d.keyCaller, opts); err != nil {
		return err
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

func fillConversationSideIDs(result *ToHandleResult) []int64 {
	ids := []int64{}
	for _, list := range result.Sections {
		for _, entry := range list {
			if entry.Conversation != nil {
				ids = append(ids, *entry.Conversation)
			}
		}
	}
	return ids
}

func fillConversationSideEntries(ctx context.Context, c *sql.Conn, result *ToHandleResult,
	unread map[int64]bool, by core.KeyCaller, opts ToHandleOptions) error {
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
				notes, err := draftNotes(ctx, c, *entry.Conversation, by, opts.Location, ruleTranslator(opts.Translator))
				if err != nil {
					return err
				}
				if len(notes) > 0 {
					entry.Notes = notes
				}
			}
		}
	}
	return nil
}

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

// Sealed conversations are hidden (#695).
func channelRowsForIDs(ctx context.Context, c *sql.Conn, ids []int64) (map[int64]ChannelRow, error) {
	out := make(map[int64]ChannelRow, len(ids))
	unique := uniqueUncheckedIDs(ids, nil)
	if len(unique) == 0 {
		return out, nil
	}
	for _, chunk := range core.ChunkSlice(unique, 500) {
		if err := collectChannelRowsChunk(ctx, c, chunk, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func collectChannelRowsChunk(ctx context.Context, c *sql.Conn, chunk []int64, out map[int64]ChannelRow) (err error) {
	rows, err := c.QueryContext(ctx,
		"SELECT id, titre, type, ref_externe FROM canal WHERE id IN ("+placeHolders(len(chunk))+") AND "+
			unsealedChannelCondition("canal"),
		intArgs(chunk)...)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		var id int64
		var title, ctype, ref sql.NullString
		if scanErr := rows.Scan(&id, &title, &ctype, &ref); scanErr != nil {
			return scanErr
		}
		out[id] = ChannelRow{ID: id, Title: scanTextPtr(title), Type: ctype.String, Ref: scanTextPtr(ref)}
	}
	return rows.Err()
}

func pairChannelIDs(pairs []TriagePair) []int64 {
	ids := make([]int64, 0, len(pairs))
	for _, pair := range pairs {
		if pair.Message.ChannelID != nil {
			ids = append(ids, *pair.Message.ChannelID)
		}
	}
	return ids
}

// Sealed-only cases are hidden (#695).
func waitingCasesSQL() string {
	return "SELECT id, titre, etat, echeance FROM dossier WHERE etat IN ('ouvert','attente_titulaire','attente_tiers') AND " + unsealedCaseCondition("dossier")
}

// Sealed-only cases are hidden (#695).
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

func newMessagesByCase(pairs []TriagePair) map[int64]int {
	out := map[int64]int{}
	for _, pair := range pairs {
		if pair.State.Cause == "case" && pair.Message.CaseID != nil {
			out[*pair.Message.CaseID]++
		}
	}
	return out
}

func triageStatesOf(pairs []TriagePair) []core.ProcessingState {
	states := make([]core.ProcessingState, len(pairs))
	for i, pair := range pairs {
		states[i] = pair.State
	}
	return states
}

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

type TriageSummaryWithState struct {
	Summary   TriageSummary
	State     string
	Cause     string
	CoveredBy *int64
}

func (d *DB) ToHandleMessages(ctx context.Context, opts ToHandleOptions) (ToHandleMessagesResult, error) {
	return d.toHandleMessages(ctx, opts, "")
}

func (d *DB) ToHandleMessagesCheckpoint(ctx context.Context, opts ToHandleOptions, label string) (ToHandleMessagesResult, error) {
	return d.toHandleMessages(ctx, opts, label)
}

func (d *DB) toHandleMessages(ctx context.Context, opts ToHandleOptions, label string) (ToHandleMessagesResult, error) {
	var people knownPeople
	pairs, err := d.triageList(ctx, TriageOptions{ParticipationDays: opts.ParticipationDays}, &people)
	if err != nil {
		return ToHandleMessagesResult{}, err
	}
	pairs = scopedPairs(pairs, opts.Space)
	result := ToHandleMessagesResult{States: core.CountStates(triageStatesOf(pairs)), HasAll: opts.All}
	result.Hidden = hiddenLine(opts.Translator, result.States)
	for _, state := range core.TriageVisibleStates {
		result.Total += result.States[state]
	}
	if err := d.fillMessageLists(ctx, &result, pairs, opts); err != nil {
		return ToHandleMessagesResult{}, err
	}
	if err := d.fillMessageSide(ctx, &result, opts, label); err != nil {
		return ToHandleMessagesResult{}, err
	}
	block, warn := d.OnboardingBlockGuarded(ctx, opts.NowISO, opts.Location, opts.Translator)
	result.Onboarding = block
	result.OnboardingWarn = warn
	if label != "" {
		extras, err := d.messagesCheckpointExtras(ctx, checkpointTriage{pairs, people}, opts, label)
		if err != nil {
			return ToHandleMessagesResult{}, err
		}
		result.Checkpoint = extras
	}
	return result, nil
}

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

type ToHandleAwaitingResult struct {
	SinceLocal string
	Total      int
	Entries    []core.LastWordEntry
	Cases      []core.WaitingCase
}

func (d *DB) ToHandleAwaiting(ctx context.Context, sinceISO string, opts ToHandleOptions) (ToHandleAwaitingResult, error) {
	var result ToHandleAwaitingResult
	err := d.readConn(ctx, func(c *sql.Conn) error {
		inputs, err := awaitingLastInputs(ctx, c, sinceISO, opts.Space)
		if err != nil {
			return err
		}
		var deadlines map[int64]core.CaseDeadline
		if len(inputs) > 0 {
			if deadlines, err = caseDeadlinesByChannel(ctx, c); err != nil {
				return err
			}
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

func awaitingLastInputs(ctx context.Context, c *sql.Conn, sinceISO string, scope *core.SpaceScope) (inputs []core.LastWordInput, err error) {
	rows, err := c.QueryContext(ctx, awaitingLastSQL, sinceISO)
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	inputs = []core.LastWordInput{}
	for rows.Next() {
		var channelID int64
		var sender, receivedAt, meetingResp, title, channelType, mode sql.NullString
		if scanErr := rows.Scan(&channelID, &sender, &receivedAt, &meetingResp, &title, &channelType, &mode); scanErr != nil {
			return nil, scanErr
		}
		if scope != nil && !scope.HoldsChannel(&channelID) {
			continue
		}
		inputs = append(inputs, core.LastWordInput{
			ChannelID: channelID, Title: scanTextPtr(title), ChannelType: channelType.String,
			Sender: scanTextPtr(sender), ReceivedAt: scanTextPtr(receivedAt),
			MeetingResponse: meetingResp.String != "", Mode: scanTextPtr(mode),
		})
	}
	return inputs, rows.Err()
}

var awaitingLastSQL = `WITH last_ids AS MATERIALIZED (
        SELECT c.id AS canal_id, c.titre, c.type AS canal_type,
            (SELECT id FROM message
             WHERE canal_id=c.id AND recu_le>=? AND ` + unsealedMessageCondition("message") + `
             ORDER BY recu_le DESC, id DESC LIMIT 1) AS last_id
        FROM canal c
    )
    SELECT l.canal_id, m.emetteur, m.recu_le, m.meeting_response, l.titre, l.canal_type,
        (SELECT e.mode FROM envoi e WHERE e.simule=0 AND e.ref_message=m.ref_message ORDER BY e.id DESC LIMIT 1) AS mode
    FROM last_ids l
    CROSS JOIN message m ON m.id=l.last_id
    WHERE l.last_id IS NOT NULL AND +m.emetteur IN ('titulaire','assistant','assistant_presume')
        AND ` + unsealedMessageCondition("m")

var awaitingDeadlinesSQL = `SELECT DISTINCT m.canal_id, d.id, d.echeance FROM dossier d CROSS JOIN message m ON m.dossier_id=d.id
    WHERE d.etat IN ('ouvert','attente_titulaire','attente_tiers') AND d.echeance IS NOT NULL AND m.dossier_id IS NOT NULL AND ` + unsealedMessageCondition("m") + ` AND ` + unsealedCaseCondition("d") + `
    ORDER BY d.echeance, d.id`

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
