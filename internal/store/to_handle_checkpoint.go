// The checkpoint blocks of `to-handle --checkpoint` (ported from the checkpoint branch of
// `a_traiter` in `assistant/services_etat.py` and `vue_point` of
// `assistant/services_lecture.py`): what arrived since the previous checkpoint and whether a
// wake-up already flagged it, today's agenda, the reading summary, the due retries, the
// proposed mandates, the unreported automatic sends and the weekly learning review. Strictly
// read-only: nothing is marked or advanced; `checkpoint close` closes the checkpoint.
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

// CheckpointExtras is the checkpoint-only part of `to-handle`.
type CheckpointExtras struct {
	Label            string
	Since            SinceCheckpoint
	TodayAgenda      []TodayAgendaEntry
	MorningPoint     *AgendaMorningPointResult
	Reading          ReadingBlock
	DueRetries       []TriageSummary
	ProposedMandates []ProposedMandate
	AutoReports      []AutoReportEntry
	WeeklyReview     *WeeklyReviewBlock
	Paces            []PaceLine
	FirstCheckpoint  bool
}

// SinceCheckpoint is `depuis_le_point_precedent`.
type SinceCheckpoint struct {
	SinceLocal string
	Already    int
	Never      int
	Messages   []ArrivalEntry
}

// ArrivalEntry is one message arrived since the previous checkpoint, with its signal state.
type ArrivalEntry struct {
	Summary         TriageSummary
	State           string
	Cause           string
	CoveredBy       *int64
	AlreadySignaled bool
	Signaled        *SignaledWakeup
}

// SignaledWakeup is the non-checkpoint wake-up that already flagged a message.
type SignaledWakeup struct {
	ID           int64
	Reason       string
	Acknowledged bool
}

// TodayAgendaEntry is one event of the local day (`agenda_du_jour`).
type TodayAgendaEntry struct {
	ID         int64
	StartLocal string
	EndLocal   string
	Subject    *string
	Organizer  *string
	Online     bool
}

// ReadingBlock is `synthese_lecture` (`vue_point`).
type ReadingBlock struct {
	Groups            []ReadingGroupPublic
	RemainingGroups   int
	RemainingMessages int
	OldGroupsCount    int
	OldMessages       int
	WeeklyReviewDate  string
	MoreLine          *string
	OldLine           *string
	Weekly            *ReadingWeekly
}

// ReadingGroupPublic is one reading group as shown (`_groupe_public`).
type ReadingGroupPublic struct {
	Conversation *int64
	Title        *string
	ChannelType  string
	IsTeam       bool
	Team         string
	Senders      []string
	Messages     int
	IDs          []int64
	Shown        int
	Known        bool
}

// ReadingWeekly is the weekly-review part of the reading block.
type ReadingWeekly struct {
	Groups        []ReadingGroupPublic
	Messages      int
	Question      string
	MuteToSuggest []int64
}

// ProposedMandate is one mandate in the proposed state.
type ProposedMandate struct {
	ID            int64
	Title         *string
	Origin        *string
	Justification *string
	ProposedLocal string
}

// AutoReportEntry is one automatic send not yet reported to the owner.
type AutoReportEntry struct {
	SendID    int64
	AtLocal   string
	Channel   *string
	Mark      *string
	Mandate   *string
	MessageID *int64
	Simulated bool
	Http      *int64
	Reports   core.PhaseReports
}

// WeeklyReviewBlock is the weekly learning review (`apprentissage`).
type WeeklyReviewBlock struct {
	SignalCount int
	Signals     []core.LearningSignal
	See         string
}

// checkpointExtras assembles the checkpoint blocks over the shared list.
func (d *DB) checkpointExtras(ctx context.Context, pairs []TriagePair, opts ToHandleOptions, label string, channels map[int64]ChannelRow) (*CheckpointExtras, error) {
	extras := &CheckpointExtras{Label: label}
	now, err := core.ParseUTC(opts.NowISO)
	if err != nil {
		return nil, err
	}
	if opts.Schedule != nil {
		extras.FirstCheckpoint = label == opts.Schedule.FirstCheckpoint()
	}
	var sinceChosen []TriagePair
	var signaled map[int64]*SignaledWakeup
	var dueRows []TriageRow
	err = d.readConn(ctx, func(c *sql.Conn) error {
		borne, err := checkpointBound(ctx, c, now, opts.Location)
		if err != nil {
			return err
		}
		extras.Since.SinceLocal = textValue(localPtr(borne, opts.Location))
		chosen, signals, err := sinceChosenPairs(ctx, c, d.wakeupView, pairs, opts.Limit, borne)
		if err != nil {
			return err
		}
		sinceChosen, signaled = chosen, signals
		agenda, err := todayAgenda(ctx, c, now, opts.Location, opts.Space)
		if err != nil {
			return err
		}
		extras.TodayAgenda = agenda
		reading, err := readingBlock(ctx, c, pairs, opts, label)
		if err != nil {
			return err
		}
		extras.Reading = reading
		rows, err := dueTriageRows(ctx, c, d, opts)
		if err != nil {
			return err
		}
		dueRows = rows
		proposed, err := proposedMandates(ctx, c)
		if err != nil {
			return err
		}
		extras.ProposedMandates = proposed
		reports, err := autoReports(ctx, c, opts.Location, opts.Space)
		if err != nil {
			return err
		}
		extras.AutoReports = reports
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the checkpoint blocks: %w", err)
	}
	if extras.FirstCheckpoint {
		morning, err := d.agendaMorningPoint(ctx, opts.NowISO, opts.Location, opts.Space)
		if err != nil {
			return nil, err
		}
		extras.MorningPoint = &morning
	}
	summaryOpts := TriageSummaryOptions{
		NowISO: opts.NowISO, DefaultMark: opts.DefaultMark, Location: opts.Location, Translator: opts.Translator,
	}
	sinceRows := make([]TriageRow, len(sinceChosen))
	for i, pair := range sinceChosen {
		sinceRows[i] = pair.Message
	}
	sinceSummaries, err := d.TriageSummaries(ctx, sinceRows, summaryOpts)
	if err != nil {
		return nil, err
	}
	extras.Since.Messages = []ArrivalEntry{}
	for i, pair := range sinceChosen {
		entry := ArrivalEntry{
			Summary: sinceSummaries[i], State: pair.State.State,
			Cause: pair.State.Cause, CoveredBy: pair.State.CoveredBy,
		}
		if signal, ok := signaled[pair.Message.ID]; ok && signal != nil {
			entry.AlreadySignaled = true
			entry.Signaled = signal
			extras.Since.Already++
		} else {
			extras.Since.Never++
		}
		extras.Since.Messages = append(extras.Since.Messages, entry)
	}
	dues, err := d.TriageSummaries(ctx, dueRows, summaryOpts)
	if err != nil {
		return nil, err
	}
	extras.DueRetries = dues
	paces, err := d.PaceList(ctx, opts.NowISO, opts.Location)
	if err != nil {
		return nil, err
	}
	extras.Paces = paces.Paces
	if opts.Schedule != nil && opts.Schedule.IsWeeklyReview(label, now, opts.Location) {
		review, err := d.weeklyLearningReview(ctx, opts)
		if err != nil {
			return nil, err
		}
		extras.WeeklyReview = review
	}
	return d.reachCheckpointExtras(extras), nil
}

// checkpointBound is `borne_point`: the previous checkpoint cursor, or the fallback bound.
func checkpointBound(ctx context.Context, c *sql.Conn, now time.Time, loc *time.Location) (string, error) {
	row, err := oneRow(ctx, c, "SELECT valeur FROM curseur WHERE systeme='assistant' AND cle='point_precedent'")
	if err != nil {
		return "", err
	}
	previous := ""
	if row != nil {
		previous = rowString(row, "valeur")
	}
	creationRow, err := oneRow(ctx, c,
		"SELECT MIN(cree_le) AS d FROM (SELECT cree_le FROM reglage UNION ALL SELECT cree_le FROM curseur UNION ALL SELECT cree_le FROM passe)")
	if err != nil {
		return "", err
	}
	creation := ""
	if creationRow != nil {
		creation = rowString(creationRow, "d")
	}
	return core.BoundSinceCheckpoint(previous, now, loc, creation)
}

// sinceChosenPairs is `arrives_depuis` with its already-flagged joins, on the held connection.
func sinceChosenPairs(ctx context.Context, c *sql.Conn, view WakeupView, pairs []TriagePair, limit int, borne string) ([]TriagePair, map[int64]*SignaledWakeup, error) {
	signaled := map[int64]*SignaledWakeup{}
	bound, err := core.ParseUTC(borne)
	if err != nil {
		return nil, nil, err
	}
	chosen := []TriagePair{}
	for _, pair := range pairs {
		if !containsString(append(append([]string{}, core.TriageVisibleStates...), core.TriageSectionStates...), pair.State.State) {
			continue
		}
		if pair.Message.CreatedAt == nil || *pair.Message.CreatedAt == "" {
			continue
		}
		created, err := core.ParseUTC(*pair.Message.CreatedAt)
		if err != nil || !created.After(bound) {
			continue
		}
		chosen = append(chosen, pair)
	}
	sort.SliceStable(chosen, func(i, j int) bool {
		ri, rj := textValue(chosen[i].Message.ReceivedAt), textValue(chosen[j].Message.ReceivedAt)
		if ri != rj {
			return ri < rj
		}
		return chosen[i].Message.ID < chosen[j].Message.ID
	})
	if limit <= 0 {
		limit = 50
	}
	if len(chosen) > limit {
		chosen = chosen[:limit]
	}
	for _, pair := range chosen {
		signalRow, err := oneRow(ctx, c,
			"SELECT r.id, r.motif, r.pris_en_compte_le FROM reveil_message rm JOIN reveil r ON r.id=rm.reveil_id "+
				"WHERE rm.message_id=? AND r.motif<>'point' AND (r.notify_ok=1 OR r.pris_en_compte_le IS NOT NULL) AND "+view.readable("r")+
				" ORDER BY r.id LIMIT 1",
			pair.Message.ID)
		if err != nil {
			return nil, nil, err
		}
		if signalRow != nil {
			signaled[pair.Message.ID] = &SignaledWakeup{
				ID: mustInt(signalRow, "id"), Reason: rowString(signalRow, "motif"),
				Acknowledged: textPtr(signalRow, "pris_en_compte_le") != nil,
			}
		}
	}
	return chosen, signaled, nil
}

// todayAgenda is `agenda_du_jour`: today's events in local bounds.
func todayAgenda(ctx context.Context, c *sql.Conn, now time.Time, loc *time.Location,
	scope *core.SpaceScope) ([]TodayAgendaEntry, error) {
	startISO, endISO, err := localDayBounds(now, loc)
	if err != nil {
		return nil, err
	}
	rows, err := rowMap(ctx, c,
		"SELECT * FROM evenement WHERE annule=0 AND debut>=? AND debut<? ORDER BY debut", startISO, endISO)
	if err != nil {
		return nil, err
	}
	out := make([]TodayAgendaEntry, 0, len(rows))
	for _, row := range rows {
		if !scope.HoldsSpace(intPtr(row, "espace_id")) {
			continue
		}
		out = append(out, TodayAgendaEntry{
			ID: mustInt(row, "id"), StartLocal: textValue(localPtr(rowString(row, "debut"), loc)),
			EndLocal: textValue(localPtr(rowString(row, "fin"), loc)), Subject: textPtr(row, "sujet"),
			Organizer: textPtr(row, "organisateur_nom"), Online: mustInt(row, "en_ligne") != 0,
		})
	}
	return out, nil
}

// localDayBounds is `bornes_jour_paris`.
func localDayBounds(now time.Time, loc *time.Location) (string, string, error) {
	zone := loc
	if zone == nil {
		zone = time.Local
	}
	local := now.In(zone)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	startLocal := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, zone)
	endLocal := startLocal.AddDate(0, 0, 1)
	return core.ToUTCISO(startLocal), core.ToUTCISO(endLocal), nil
}

// dueTriageRows is `_relances`: the waiting messages whose retry deadline has passed.
func dueTriageRows(ctx context.Context, c *sql.Conn, d *DB, opts ToHandleOptions) ([]TriageRow, error) {
	days, err := replyLateDays(ctx, c)
	if err != nil {
		return nil, err
	}
	rows, err := rowMap(ctx, c,
		"SELECT m.*, d.ne_jamais_relancer AS ne_jamais_relancer, d.etat AS dossier_etat FROM message m "+
			"LEFT JOIN dossier d ON d.id=m.dossier_id WHERE m.statut IN ('a_repondre','propose','envoye') AND "+unsealedMessageCondition("m"))
	if err != nil {
		return nil, err
	}
	rows = scopedRows(rows, "canal_id", opts.Space)
	type dueRow struct {
		dueISO string
		rowT   TriageRow
	}
	dues := []dueRow{}
	for _, row := range rows {
		dueISO, due, err := retryDeadline(row, opts.NowISO, days, opts.Location)
		if err != nil {
			return nil, err
		}
		if !due {
			continue
		}
		triageRow := triageRowOf(row)
		if row["dossier_etat"] != nil {
			triageRow.CaseState = textPtr(row, "dossier_etat")
		}
		dueText := dueISO
		triageRow.FollowUpDue = &dueText
		dues = append(dues, dueRow{dueISO: dueISO, rowT: triageRow})
	}
	sort.SliceStable(dues, func(i, j int) bool { return dues[i].dueISO < dues[j].dueISO })
	out := make([]TriageRow, len(dues))
	for i, due := range dues {
		out[i] = due.rowT
	}
	return out, nil
}

// replyLateDays reads the `reply_late_days` setting on the held connection, default when unreadable.
func replyLateDays(ctx context.Context, c *sql.Conn) (int, error) {
	rows, err := rowMap(ctx, c,
		"SELECT cle, valeur FROM reglage WHERE substr(cle, 1, ?)=?", len(core.SettingPrefix), core.SettingPrefix)
	if err != nil {
		return 0, err
	}
	posed := map[string]string{}
	for _, row := range rows {
		posed[rowString(row, "cle")] = rowString(row, "valeur")
	}
	days, err := core.SettingInt(core.SettingsFromKeys(posed), "reply_late_days")
	if err == nil {
		return days, nil
	}
	return 2, nil
}

// retryDeadline is `regles.echeance_relance` plus the due check of `relances_dues`.
func retryDeadline(row map[string]any, nowISO string, lateDays int, loc *time.Location) (string, bool, error) {
	if mustInt(row, "ne_jamais_relancer") != 0 {
		return "", false, nil
	}
	if state := rowString(row, "dossier_etat"); state == "clos" || state == "abandonne" { //nolint:misspell // stored case states, shared with Python
		return "", false, nil
	}
	status := rowString(row, "statut")
	if containsString([]string{"clos", "ignore", "envoye"}, status) { //nolint:misspell // stored status values, shared with Python
		return "", false, nil
	}
	dueISO := rowString(row, "echeance_relance")
	if dueISO == "" {
		base := rowString(row, "recu_le")
		if base == "" {
			base = nowISO
		}
		computed, err := core.AddWorkingDays(base, lateDays, loc, nil)
		if err != nil {
			return "", false, fmt.Errorf("compute a retry deadline: %w", err)
		}
		dueISO = computed
	}
	dueAt, err := core.ParseUTC(dueISO)
	if err != nil {
		return "", false, err
	}
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return "", false, err
	}
	return dueISO, !dueAt.After(now), nil
}

// proposedMandates reads the mandates in the proposed state.
func proposedMandates(ctx context.Context, c *sql.Conn) ([]ProposedMandate, error) {
	rows, err := rowMap(ctx, c, "SELECT * FROM mandat WHERE etat='propose' ORDER BY id")
	if err != nil {
		return nil, err
	}
	out := make([]ProposedMandate, 0, len(rows))
	for _, row := range rows {
		out = append(out, ProposedMandate{
			ID: mustInt(row, "id"), Title: textPtr(row, "titre"), Origin: textPtr(row, "origine"),
			Justification: textPtr(row, "justification"), ProposedLocal: rowString(row, "cree_le"),
		})
	}
	return out, nil
}

// autoReportsSQL reads the unreported automatic sends of the checkpoint, sealed send records hidden (#695). Pure SQL text.
func autoReportsSQL() string {
	return "SELECT e.id, e.le, e.mandat_id, e.message_id, e.marque, e.simule, e.http, e.canal_id, c.titre AS canal, " +
		"m.titre AS mandat, m.supervision AS supervision FROM envoi e LEFT JOIN canal c ON c.id=e.canal_id " +
		"LEFT JOIN mandat m ON m.id=e.mandat_id LEFT JOIN proposition pr ON pr.id=e.proposition_id " +
		"WHERE e.mode='auto' AND e.simule=0 AND e.type='message' AND COALESCE(c.type,'')<>'notes' AND " +
		unsealedSendCondition("e") + " AND NOT EXISTS (SELECT 1 FROM lien l WHERE l.objet_table='envoi' AND l.objet_id=e.id AND l.type='compte_rendu') ORDER BY e.id"
}

// autoReports is `comptes_rendus_envois_auto`.
func autoReports(ctx context.Context, c *sql.Conn, loc *time.Location,
	scope *core.SpaceScope) ([]AutoReportEntry, error) {
	rows, err := rowMap(ctx, c, autoReportsSQL())
	if err != nil {
		return nil, err
	}
	phaseRow, err := oneRow(ctx, c, "SELECT valeur FROM reglage WHERE cle='phase'")
	if err != nil {
		return nil, err
	}
	phase := "adoption"
	if phaseRow != nil && rowString(phaseRow, "valeur") != "" {
		phase = rowString(phaseRow, "valeur")
	}
	out := make([]AutoReportEntry, 0, len(rows))
	for _, row := range scopedRows(rows, "canal_id", scope) {
		out = append(out, AutoReportEntry{
			SendID: mustInt(row, "id"), AtLocal: textValue(localPtr(rowString(row, "le"), loc)),
			Channel: textPtr(row, "canal"), Mark: textPtr(row, "marque"), Mandate: textPtr(row, "mandat"),
			MessageID: intPtr(row, "message_id"), Simulated: mustInt(row, "simule") != 0,
			Http:    intPtr(row, "http"),
			Reports: core.PhaseReportsFor(phase, rowString(row, "supervision")),
		})
	}
	return out, nil
}

// briefDecisionLineOf is `_decision`.
func briefDecisionLineOf(decision *core.AgendaDecision) *BriefDecisionLine {
	if decision == nil {
		return nil
	}
	return &BriefDecisionLine{
		Decision: decision.Decision, Label: core.AgendaDecisionLabel(decision.Decision),
		Source: decision.Source, Reason: decision.Reason,
	}
}

// briefAgendaOfDay is today's meetings, cancelled included (`_agenda`).
func briefAgendaOfDay(ctx context.Context, c *sql.Conn, nowISO string, loc *time.Location,
	scope *core.SpaceScope) ([]BriefAgendaLine, error) {
	now, err := core.ParseUTC(nowISO)
	if err != nil {
		return nil, err
	}
	day := core.LocalDay(now, loc)
	_, endISO, err := core.DatesWindow(day, day, loc)
	if err != nil {
		return nil, err
	}
	events, err := agendaEventsQuery(ctx, c, nowISO, endISO, nowISO, true, loc)
	if err != nil {
		return nil, err
	}
	events = scopedEvents(events, scope)
	decisions, err := agendaDecisionsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	linked, err := agendaLinkedPairsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	standingDecision := map[int64]*core.AgendaDecision{}
	counted := []core.AgendaEvent{}
	for _, ev := range events {
		decision := core.CurrentAgendaDecision(ev, decisions)
		standingDecision[ev.ID] = decision
		if !core.DecisionWithoutOwner(decision) {
			counted = append(counted, ev)
		}
	}
	pairs, err := core.FindConflicts(counted, linked, loc)
	if err != nil {
		return nil, err
	}
	conflictsWith := map[int64][]int64{}
	for _, pair := range pairs {
		conflictsWith[pair.A.ID] = append(conflictsWith[pair.A.ID], pair.B.ID)
		conflictsWith[pair.B.ID] = append(conflictsWith[pair.B.ID], pair.A.ID)
	}
	out := []BriefAgendaLine{}
	for _, ev := range events {
		line := BriefAgendaLine{
			ID: ev.ID, StartLocal: localPtr(ev.StartISO, loc), EndLocal: localPtr(ev.EndISO, loc),
			Subject: ev.Subject, Organizer: ev.OrganizerName, AllDay: ev.AllDay, Cancelled: ev.Cancelled,
		}
		if ev.Block {
			block := true
			line.Block = &block
		}
		if decision := briefDecisionLineOf(standingDecision[ev.ID]); decision != nil {
			line.Decision = decision
		}
		if others, ok := conflictsWith[ev.ID]; ok {
			line.ConflictsWith = others
		}
		out = append(out, line)
	}
	return out, nil
}

// weeklyLearningReview is `services_apprentissage.revue` over the learning signals read.
func (d *DB) weeklyLearningReview(ctx context.Context, opts ToHandleOptions) (*WeeklyReviewBlock, error) {
	result, err := d.LearningSignals(ctx, LearningSignalOptions{
		NowISO: opts.NowISO, WindowDays: opts.LearningWindow, Limit: opts.LearningLimit,
		DefaultWindowDays: opts.LearningWindowDays, DefaultCap: opts.LearningCap,
		IntervalDays: opts.LearningIntervalDays, EmbeddingModel: opts.EmbeddingModel,
		Location: opts.Location, Translator: opts.Translator,
	})
	if err != nil {
		return nil, err
	}
	if result.ActiveTotal == 0 {
		return nil, nil
	}
	signals := result.Signals
	tr := ruleTranslator(opts.Translator)
	return &WeeklyReviewBlock{
		SignalCount: result.ActiveTotal, Signals: signals,
		See: tr.M("msg.apprentissage.see_all_signals"),
	}, nil
}
