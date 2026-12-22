// Collection pass orchestration (ported from `_transaction_lot` and `une_passe` of
// `assistant/collecte.py`): runs connector reads, absent-event reread and metadata lookups outside
// any SQLite lock, writes channels/messages/events/reactions/cursors/pass/wake-ups inside one
// BEGIN IMMEDIATE transaction (rolled back on dry-run), records write failures in a fallback pass
// row for health alerts, and delivers wake-up signals strictly after commit.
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

// PassConfig configures one collection pass (`RunPass`) or full run with conversation loop
// (`RunCollection`). All external collaborators (notifier, clock, sleep, indexer) are injected so
// the store stays decoupled from CLI and bridge transports.
type PassConfig struct {
	Mode                   string // "reel" (default) or "ombre"
	DryRun                 bool
	Seed                   bool // initial seeding pass: ignore cursors, mark everything closed, no wake-ups
	Conversation           bool // run hot/notes conversation loop after the initial pass
	PassOptions            core.PassOptions
	ForceTeamChannels      bool
	MailLimit              int
	CalendarDays           int
	TeamChannelDays        int
	TeamChannelIntervalMin int
	Calendars              string
	NoteChatsRaw           string // comma-separated `collecte.chats_notes`
	ReactionLimit          int
	ReactionIntervalMin    int
	ReactionDays           int
	AccountID              *int64
	SpaceID                *int64
	WindowStartHour        int
	WindowEndHour          int
	WindowWeekdaysOnly     bool
	ConversationPauseSec   int
	LoopMaxSeconds         int
	SpacesBySlug           map[string]core.Espace
	Schedules              *core.ScheduleTable
	Location               *time.Location
	WorkingDays            []time.Weekday
	DefaultCountryCode     string
	DefaultMark            string
	WriteJournal           []core.WriteLogEntry
	Translator             *core.Translator
	Notifier               core.WakeupNotifier
	Now                    func() string
	Sleep                  func(ctx context.Context, pause time.Duration) error
	RateLimited            func() bool                                                              // optional 429 check to stop the conversation loop early
	Indexer                func(ctx context.Context, full bool, remSec float64) (core.Value, error) // optional end-of-pass search indexing hook; its answer is the report's `indexation`
	OnWarning              func(warning string)
}

// PassReport is the structured summary returned by RunPass and RunCollection (counts and ids only,
// never untrusted message text).
type PassReport struct {
	PassID            int64
	Mode              string
	Seed              bool
	Error             string
	WarningsCount     int
	InitialSections   []string
	Messages          IngestCounts
	Events            EventIngestCounts
	Reactions         ReactionIngestCounts
	NewToHandle       int
	PersonsCreated    int
	ChannelsCount     int
	HotChats          int
	Wakeups           []WakeupReportLine
	Postponed         []PostponedSummary
	Signals           []SignalOutcome
	ConversationTurns int
	Indexing          *core.Value // the answer of the end-of-pass indexing, nil when it did not run (`indexation`)
}

type batchTxInput struct {
	System          string
	PassKind        string
	PassLabel       string
	Family          string
	Mode            string
	StartISO        string
	PassID          *int64
	Collection      *core.Collection
	Owner           *core.SourceAccount
	Rights          *core.ConnectorRights
	PassError       string
	PassWarnings    []string
	InitialSections map[string]bool
	PlanActive      bool
	SocialNetwork   bool
}

type batchTxOutput struct {
	PassID         int64
	Counts         IngestCounts
	Events         EventIngestCounts
	Reactions      ReactionIngestCounts
	NewToHandle    int
	PersonsCreated int
	ChannelsCount  int
	HotChats       int
	Wakeups        []WakeupReportLine
	Postponed      []PostponedSummary
	ToSignal       []WakeupSignal
}

// RunPass executes one complete collection pass (`une_passe`): reads cursors and runs connector
// collection outside any transaction, writes all state and plans wake-ups inside one transaction,
// and delivers wake-up signals strictly after commit.
func (d *DB) RunPass(ctx context.Context, connector core.ConnectorRead, cfg PassConfig) (PassReport, error) {
	if connector == nil {
		return PassReport{}, fmt.Errorf("run pass: connector is required")
	}
	nowFn := d.passClock(cfg)
	tr := d.passTranslator(cfg)
	caps := connector.Capabilities()
	system := caps.Source
	startISO := nowFn()
	kind := core.PassKind(cfg.PassOptions)
	if cfg.Seed {
		kind = core.PassKindComplete
	}
	req, err := d.buildCollectRequest(ctx, system, startISO, cfg)
	if err != nil {
		return PassReport{}, err
	}
	col, passErr := d.collectFromSource(ctx, connector, caps, req, startISO, cfg, tr)
	owner, rights := fetchPassConnectorMeta(ctx, connector, col != nil, !cfg.Seed, startISO, cfg)
	warnings, initialSections := extractPassWarningsAndSections(col, cfg.Seed)

	txIn := batchTxInput{
		System: system, PassKind: kind, PassLabel: core.PassLabel(system, kind),
		Family: passFamily(cfg.Mode), Mode: normalizedPassMode(cfg),
		StartISO: startISO, Collection: col, Owner: owner, Rights: rights, PassError: passErr,
		PassWarnings: warnings, InitialSections: initialSections, PlanActive: true,
		SocialNetwork: caps.SocialNetwork,
	}
	out, finalErr, err := d.runPassBatchWithFallback(ctx, txIn, cfg, nowFn, tr)
	if err != nil {
		return PassReport{}, err
	}
	signals, err := d.SignalWakeups(ctx, cfg.Notifier, out.ToSignal, tr, nowFn)
	if err != nil {
		return PassReport{}, err
	}
	if cfg.OnWarning != nil {
		for _, w := range warnings {
			cfg.OnWarning(w)
		}
	}
	return buildPassReport(out, cfg, finalErr, warnings, col != nil, initialSections, signals), nil
}

func (d *DB) collectFromSource(ctx context.Context, connector core.ConnectorRead,
	caps core.ConnectorCapabilities, req core.CollectRequest, startISO string,
	cfg PassConfig, tr *core.Translator) (*core.Collection, string) {
	collected, err := connector.Collect(ctx, req)
	if err != nil {
		return nil, formatConnectorError(err)
	}
	col := &collected
	if !cfg.Seed {
		if calReader, ok := connector.(core.ConnectorCalendarRead); ok {
			d.RereadAbsentEventsSafe(ctx, calReader, col, RereadAbsentOptions{
				System:         caps.Source,
				AccountID:      cfg.AccountID,
				Now:            startISO,
				Calendars:      req.Calendars,
				CalendarFilter: caps.CalendarFilter,
				Translator:     tr,
			})
		}
	}
	return col, ""
}

func extractPassWarningsAndSections(col *core.Collection, seed bool) ([]string, map[string]bool) {
	if col == nil {
		return []string{}, map[string]bool{}
	}
	warnings := append([]string{}, col.Warnings...)
	return warnings, core.InitialSectionsForPass(*col, seed)
}

func (d *DB) runPassBatchWithFallback(ctx context.Context, txIn batchTxInput,
	cfg PassConfig, nowFn func() string, tr *core.Translator) (batchTxOutput, string, error) {
	out, err := d.runBatchTx(ctx, txIn, cfg, nowFn(), tr)
	if err == nil {
		return out, txIn.PassError, nil
	}
	failErr := tr.T("msg.collecte.write_failed",
		core.StringParam("erreur", "store"),
		core.StringParam("detail", core.TruncateRunesPrefix(err.Error(), 300)))
	fallback := txIn
	fallback.Collection = nil
	fallback.Owner = nil
	fallback.PassError = failErr
	fallback.PassWarnings = nil
	fallback.InitialSections = map[string]bool{}
	out, fbErr := d.runBatchTx(ctx, fallback, cfg, nowFn(), tr)
	if fbErr != nil {
		return batchTxOutput{}, failErr, fbErr
	}
	return out, failErr, nil
}

func (d *DB) runBatchTx(ctx context.Context, in batchTxInput, cfg PassConfig,
	nowISO string, tr *core.Translator) (batchTxOutput, error) {
	var out batchTxOutput
	err := d.tx(ctx, func(c *sql.Conn) error {
		var berr error
		out, berr = d.runBatchOnConn(ctx, c, in, cfg, nowISO, tr)
		if berr != nil {
			return berr
		}
		if cfg.DryRun {
			return errIngestDryRun
		}
		return nil
	})
	if errors.Is(err, errIngestDryRun) {
		return out, nil
	}
	return out, err
}

func (d *DB) runBatchOnConn(ctx context.Context, c *sql.Conn, in batchTxInput,
	cfg PassConfig, nowISO string, tr *core.Translator) (batchTxOutput, error) {
	passID, err := d.ensurePassRowOnConn(ctx, c, in, cfg, nowISO)
	if err != nil {
		return batchTxOutput{}, err
	}
	if _, err := d.expireDueMandatesOnConn(ctx, c, nowISO); err != nil {
		return batchTxOutput{}, err
	}
	if in.Owner != nil {
		if err := d.syncOwnerSettingsOnConn(ctx, c, in.Owner.Addresses, in.Owner.Name); err != nil {
			return batchTxOutput{}, err
		}
	}
	ingestRes, allWarnings, err := d.ingestAndAdvanceCursorsOnConn(ctx, c, in, cfg, passID, nowISO, tr)
	if err != nil {
		return batchTxOutput{}, err
	}
	newToHandle := core.CountNewToHandle(ingestRes.Messages)
	errText := formatPassOutcomeError(in.PassError, allWarnings)
	if err := finishPassOnConn(ctx, c, passID, nowISO, newToHandle, errText); err != nil {
		return batchTxOutput{}, err
	}
	hotCount, err := d.refreshHotChatsOnConn(ctx, c, ingestRes.ChannelsTouched, nowISO)
	if err != nil {
		return batchTxOutput{}, err
	}
	out := batchTxOutput{
		PassID: passID, Counts: ingestRes.Counts, Events: ingestRes.Events, Reactions: ingestRes.Reactions,
		NewToHandle: newToHandle, PersonsCreated: ingestRes.PersonsCreated,
		ChannelsCount: ingestRes.ChannelsCount, HotChats: hotCount,
		Wakeups: []WakeupReportLine{}, Postponed: []PostponedSummary{}, ToSignal: []WakeupSignal{},
	}
	if in.PlanActive && !cfg.Seed {
		wOut, werr := d.planAndEmitPassWakeupsOnConn(ctx, c, PassWakeupOptions{
			Now: nowISO, Zone: cfg.Location, Family: in.Family, DryRun: cfg.DryRun,
			PassID: passID, PassKind: in.PassKind, PassLabel: in.PassLabel, AccountID: cfg.AccountID,
			WindowStartHour: cfg.WindowStartHour, WindowEndHour: cfg.WindowEndHour,
			WindowWeekdaysOnly: cfg.WindowWeekdaysOnly, SpacesBySlug: cfg.SpacesBySlug,
			Schedules: cfg.Schedules, Rights: in.Rights, NewMessages: ingestRes.Messages,
			Translator: tr,
		})
		if werr != nil {
			return batchTxOutput{}, werr
		}
		out.Wakeups = wOut.Wakeups
		out.Postponed = wOut.Postponed
		out.ToSignal = wOut.PendingSignals
	}
	return out, nil
}

func (d *DB) ensurePassRowOnConn(ctx context.Context, c *sql.Conn, in batchTxInput,
	cfg PassConfig, nowISO string) (int64, error) {
	if in.PassID != nil {
		return *in.PassID, nil
	}
	start := in.StartISO
	if start == "" {
		start = nowISO
	}
	storedMode := in.Mode
	if cfg.DryRun {
		storedMode = "a_sec"
	}
	return d.beginPassOnConn(ctx, c, start, in.PassLabel, cfg.AccountID, storedMode)
}

func (d *DB) ingestAndAdvanceCursorsOnConn(ctx context.Context, c *sql.Conn, in batchTxInput,
	cfg PassConfig, passID int64, nowISO string, tr *core.Translator) (IngestResult, []string, error) {
	allWarnings := append([]string{}, in.PassWarnings...)
	if in.Collection == nil {
		if _, err := fixSentSendersOnConn(ctx, c); err != nil {
			return IngestResult{}, nil, err
		}
		return IngestResult{}, allWarnings, nil
	}
	var ownerAddrs, ownerPhones []string
	if in.Owner != nil {
		ownerAddrs = in.Owner.Addresses
		ownerPhones = in.Owner.Phones
	}
	pid := passID
	res, err := d.ingestCollectionOnConn(ctx, c, *in.Collection, IngestOptions{
		System: in.System, AccountID: cfg.AccountID, SpaceID: cfg.SpaceID, PassID: &pid,
		Now: nowISO, InitialSections: in.InitialSections, OwnerAddresses: ownerAddrs,
		OwnerPhones: ownerPhones, SocialNetwork: in.SocialNetwork,
		DefaultCountryCode: cfg.DefaultCountryCode, DefaultMark: cfg.DefaultMark,
		WriteJournal: cfg.WriteJournal, Location: cfg.Location, WorkingDays: cfg.WorkingDays,
		Translator: tr,
	})
	if err != nil {
		return IngestResult{}, nil, err
	}
	if len(res.Messages) > 0 {
		ids := make([]int64, len(res.Messages))
		for i, m := range res.Messages {
			ids[i] = m.ID
		}
		answered, aerr := answeredMessageIDsOnConn(ctx, c, ids)
		if aerr != nil {
			return IngestResult{}, nil, aerr
		}
		core.MarkAnsweredWakeups(res.Messages, answered)
	}
	gapWarnings, err := recordPassGapsOnConn(ctx, c, in, cfg.AccountID, nowISO)
	if err != nil {
		return IngestResult{}, nil, err
	}
	allWarnings = append(allWarnings, gapWarnings...)
	if in.Collection.Cursors != nil && core.CursorsMayAdvance(true, in.PassError) {
		if _, cerr := mergeAndWritePassCursorsOnConn(ctx, c, in.System, accountIDValue(cfg.AccountID),
			in.PassKind, in.Collection.Cursors, res.FailedChannels, res.FailedMails, res.FailedEvents, nowISO); cerr != nil {
			return IngestResult{}, nil, cerr
		}
	}
	allWarnings = append(allWarnings, res.Warnings...)
	return res, allWarnings, nil
}

func (d *DB) refreshHotChatsOnConn(ctx context.Context, c *sql.Conn, channelIDs []int64, nowISO string) (int, error) {
	matrix, err := collectionModeRulesOnConn(ctx, c, nowISO)
	if err != nil {
		return 0, fmt.Errorf("load send matrix: %w", err)
	}
	batch := &ingestBatch{db: d, now: nowISO, matrix: matrix, groups: map[int64][]int64{}}
	return batch.updateHotChatsOnConn(ctx, c, channelIDs)
}

func formatPassOutcomeError(passErr string, warnings []string) string {
	if passErr != "" {
		return core.FormatPassError(passErr)
	}
	if len(warnings) > 0 {
		return core.FormatPassWarnings(warnings)
	}
	return ""
}

// formatConnectorError is what a pass that failed on its source stores and reports: the public code, the family and
// the exit code of the failure (core.PassFailureText), never its reason, which can quote the address of a local bridge.
func formatConnectorError(err error) string {
	var failure *core.ConnectorError
	if errors.As(err, &failure) {
		return core.PassFailureText(failure.Code, failure.Status)
	}
	var app *core.AppError
	if errors.As(err, &app) && app.Code != "" {
		return core.PassFailureText(app.Code, 0)
	}
	return core.PassFailureText(core.CodeExternal, 0)
}

// connectorErrorClass maps a ConnectorError to the Python exception class name the history report keeps
// (`historique.executer`).
func connectorErrorClass(failure *core.ConnectorError) string {
	switch core.PublicCode(failure.Code) {
	case core.CodeAuthRequired:
		return "ErreurAuth" //nolint:misspell // Python exception class name shared for parity
	case core.CodeWriteUncertain:
		return "ErreurEnvoiIncertain" //nolint:misspell // Python exception class name shared for parity
	default:
		return "ErreurConnecteur" //nolint:misspell // Python exception class name shared for parity
	}
}

func buildPassReport(out batchTxOutput, cfg PassConfig, passErr string, warnings []string,
	hadResult bool, initialSections map[string]bool, signals []SignalOutcome) PassReport {
	sections := []string{}
	if hadResult {
		for s := range initialSections {
			sections = append(sections, s)
		}
		sort.Strings(sections)
	}
	return PassReport{
		PassID:          out.PassID,
		Mode:            normalizedPassMode(cfg),
		Seed:            cfg.Seed,
		Error:           passErr,
		WarningsCount:   len(warnings),
		InitialSections: sections,
		Messages:        out.Counts,
		Events:          out.Events,
		Reactions:       out.Reactions,
		NewToHandle:     out.NewToHandle,
		PersonsCreated:  out.PersonsCreated,
		ChannelsCount:   out.ChannelsCount,
		HotChats:        out.HotChats,
		Wakeups:         out.Wakeups,
		Postponed:       out.Postponed,
		Signals:         signals,
	}
}
