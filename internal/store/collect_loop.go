// Collection conversation loop and request helpers (ported from `executer` and `_lot_conversation`
// of `assistant/collecte.py`): runs the initial pass, optional end-of-pass indexing hook, and the
// bounded hot/reactive/notes chat loop until quiet, off-hours, rate-limit (429), 3 consecutive
// all-error turns, or loop budget exhaustion.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type turnResult struct {
	Out     batchTxOutput
	Signals []SignalOutcome
}

// RunCollection executes RunPass, optional end-of-pass search indexing, and (when Conversation is
// enabled and the pass succeeded outside dry-run/seed) the hot/notes conversation loop (`executer`).
func (d *DB) RunCollection(ctx context.Context, connector core.ConnectorRead, cfg PassConfig) (PassReport, error) {
	if connector == nil {
		return PassReport{}, fmt.Errorf("run collection: connector is required")
	}
	nowFn := d.passClock(cfg)
	startISO := nowFn()
	report, err := d.RunPass(ctx, connector, cfg)
	if err != nil {
		return report, err
	}
	kind := core.PassKind(cfg.PassOptions)
	limitSec := cfg.LoopMaxSeconds
	if limitSec <= 0 {
		limitSec = core.DefaultLoopMaxSeconds
	}
	if cfg.Indexer != nil && !cfg.DryRun && !cfg.Seed && kind != core.PassKindTeams {
		remSec := float64(limitSec) - elapsedSeconds(startISO, nowFn())
		report.Indexing = indexingAnswer(cfg.Indexer(ctx, !cfg.PassOptions.NotesOnly, remSec))
	}
	if cfg.DryRun || cfg.Seed || !cfg.Conversation || report.Error != "" {
		return report, nil
	}
	if err := d.runConversationLoop(ctx, connector, cfg, startISO, limitSec, &report); err != nil {
		return report, err
	}
	return report, nil
}

// indexingAnswer is the `indexation` entry of the report. The collection never fails for the indexing: an
// error becomes a deferred answer carrying its reason (`indexer_fin_de_passe`).
func indexingAnswer(answer core.Value, err error) *core.Value {
	if err != nil {
		answer = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "reporte", Value: core.BoolValue(true)},                                        //nolint:misspell // report key shared with Python
			core.Field{Key: "raison", Value: core.StringValue(core.TruncateRunesPrefix(err.Error(), 200))}, //nolint:misspell // report key shared with Python
		))
	}
	return &answer
}

func (d *DB) runConversationLoop(ctx context.Context, connector core.ConnectorRead, cfg PassConfig,
	startISO string, limitSec int, report *PassReport) error {
	nowFn := d.passClock(cfg)
	system := connector.Capabilities().Source
	acctID := accountIDValue(cfg.AccountID)
	pauseSec := cfg.ConversationPauseSec
	if pauseSec <= 0 {
		pauseSec = 15
	}
	sleepFn := cfg.Sleep
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}
	consecutiveAllErr := 0
	for {
		nowISO := nowFn()
		refs, noteRefs, err := d.loopChatRefs(ctx, system, acctID, nowISO, cfg)
		if err != nil {
			return err
		}
		if !core.ShouldContinueLoop(elapsedSeconds(startISO, nowISO), refs, pauseSec, limitSec, isInDefaultWindow(nowISO, cfg)) {
			break
		}
		if err := sleepFn(ctx, time.Duration(pauseSec)*time.Second); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				break
			}
			return err
		}
		if cfg.RateLimited != nil && cfg.RateLimited() {
			report.WarningsCount++
			break
		}
		turnOut, readErrs, err := d.runConversationTurn(ctx, connector, cfg, report.PassID, refs, noteRefs)
		if err != nil {
			return err
		}
		mergeConversationTurn(report, turnOut)
		consecutiveAllErr = nextConsecutiveReadErrors(consecutiveAllErr, readErrs, len(refs))
		if consecutiveAllErr >= 3 {
			report.WarningsCount++
			break
		}
	}
	return nil
}

func (d *DB) loopChatRefs(ctx context.Context, system string, acctID int64,
	nowISO string, cfg PassConfig) ([]string, []string, error) {
	noteRefs, err := d.ConfiguredNoteChats(ctx, system, acctID, cfg.NoteChatsRaw)
	if err != nil {
		return nil, nil, err
	}
	hotRefs, err := d.ChatsToReread(ctx, nowISO, system, cfg.AccountID)
	if err != nil {
		return nil, nil, err
	}
	return core.LoopRefs(hotRefs, noteRefs), noteRefs, nil
}

func nextConsecutiveReadErrors(current, readErrs, totalRefs int) int {
	if readErrs > 0 && readErrs >= totalRefs {
		return current + 1
	}
	return 0
}

func (d *DB) runConversationTurn(ctx context.Context, connector core.ConnectorRead, cfg PassConfig,
	passID int64, refs, noteRefs []string) (turnResult, int, error) {
	nowFn := d.passClock(cfg)
	tr := d.passTranslator(cfg)
	caps := connector.Capabilities()
	system := caps.Source
	acctID := accountIDValue(cfg.AccountID)
	noteSet := map[string]bool{}
	for _, r := range noteRefs {
		noteSet[r] = true
	}
	messages := []core.SourceMessage{}
	readErrs := 0
	for _, ref := range refs {
		after, err := d.afterBoundForChat(ctx, system, ref, noteSet[ref], cfg.AccountID, acctID)
		if err != nil {
			return turnResult{}, readErrs, err
		}
		batch, rerr := connector.ReadChat(ctx, core.ChatQuery{Ref: ref, After: after})
		if rerr != nil {
			readErrs++
			continue
		}
		messages = append(messages, batch...)
	}
	unknown, err := d.filterUnknownSourceMessages(ctx, messages)
	if err != nil {
		return turnResult{}, readErrs, err
	}
	nowISO := nowFn()
	owner, rights := fetchPassConnectorMeta(ctx, connector, true, true, nowISO, cfg)
	col := core.Collection{Messages: unknown}
	kind := core.PassKind(cfg.PassOptions)
	txIn := batchTxInput{
		System: system, PassKind: kind, PassLabel: core.PassLabel(system, kind),
		Family: passFamily(cfg.Mode), Mode: normalizedPassMode(cfg), StartISO: nowISO,
		PassID: &passID, Collection: &col, Owner: owner, Rights: rights,
		InitialSections: map[string]bool{}, PlanActive: true, SocialNetwork: caps.SocialNetwork,
	}
	out, err := d.runBatchTx(ctx, txIn, cfg, nowISO, tr)
	if err != nil {
		return turnResult{}, readErrs, err
	}
	signals, err := d.SignalWakeups(ctx, cfg.Notifier, out.ToSignal, tr, nowFn)
	if err != nil {
		return turnResult{}, readErrs, err
	}
	return turnResult{Out: out, Signals: signals}, readErrs, nil
}

func (d *DB) buildCollectRequest(ctx context.Context, system, startISO string,
	cfg PassConfig) (core.CollectRequest, error) {
	acctID := accountIDValue(cfg.AccountID)
	cursors := core.ConnectorCursors{}
	if !cfg.Seed {
		var err error
		cursors, _, err = d.ReadCursors(ctx, system, acctID)
		if err != nil {
			return core.CollectRequest{}, err
		}
	}
	hotChats, err := d.ChatsToReread(ctx, startISO, system, cfg.AccountID)
	if err != nil {
		return core.CollectRequest{}, err
	}
	var reactionChats []string
	if cfg.PassOptions.TeamsOnly && !cfg.Seed && cfg.ReactionLimit > 0 {
		reactionChats, err = d.ChatsForReactions(ctx, system, acctID, startISO, ReactionChatsConfig{
			MaxPerPass:      cfg.ReactionLimit,
			IntervalMinutes: cfg.ReactionIntervalMin,
			Days:            cfg.ReactionDays,
		})
		if err != nil {
			return core.CollectRequest{}, err
		}
	}
	teamInterval := cfg.TeamChannelIntervalMin
	if cfg.Seed {
		teamInterval = 0
	}
	return core.CollectRequest{
		Cursors:                cursors,
		Now:                    startISO,
		Scope:                  collectScopeFromPass(cfg.PassOptions, cfg.Seed),
		MailLimit:              cfg.MailLimit,
		CalendarDays:           cfg.CalendarDays,
		Calendars:              cfg.Calendars,
		HotChats:               hotChats,
		NoteChats:              core.ConfiguredNoteRefs(cfg.NoteChatsRaw),
		ReactionChats:          reactionChats,
		TeamChannelDays:        cfg.TeamChannelDays,
		TeamChannelIntervalMin: teamInterval,
		ForceTeamChannels:      cfg.ForceTeamChannels,
	}, nil
}

func (d *DB) afterBoundForChat(ctx context.Context, system, ref string, isNote bool,
	accountPtr *int64, acctID int64) (string, error) {
	var lastInDB string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, rerr := rowMap(ctx, c,
			"SELECT id, systeme, compte_id FROM canal WHERE systeme=? AND ref_externe=? ORDER BY compte_id IS NULL, id",
			system, ref)
		if rerr != nil {
			return rerr
		}
		channels := make([]core.ChannelWindowRow, 0, len(rows))
		for _, r := range rows {
			channels = append(channels, core.ChannelWindowRow{
				ID: mustInt(r, "id"), System: rowString(r, "systeme"), AccountID: intPtr(r, "compte_id"),
			})
		}
		mine := core.ChannelsOfAccount(channels, system, accountPtr)
		if len(mine) == 0 {
			return nil
		}
		row, merr := oneRow(ctx, c, "SELECT MAX(recu_le) AS r FROM message WHERE canal_id=?", mine[0].ID)
		if merr != nil || row == nil {
			return merr
		}
		lastInDB = rowString(row, "r")
		return nil
	})
	if err != nil {
		return "", err
	}
	if !isNote {
		return lastInDB, nil
	}
	cursors, _, err := d.ReadCursors(ctx, system, acctID)
	if err != nil {
		return "", err
	}
	return core.AfterForNoteRead(lastInDB, noteCursorEntry(cursors, ref)), nil
}

func noteCursorEntry(cursors core.ConnectorCursors, ref string) json.RawMessage {
	raw, ok := cursors["notes"]
	if !ok || len(raw) == 0 {
		return nil
	}
	var notesMap map[string]json.RawMessage
	if err := json.Unmarshal(raw, &notesMap); err != nil {
		return nil
	}
	return notesMap[ref]
}

func (d *DB) filterUnknownSourceMessages(ctx context.Context, messages []core.SourceMessage) ([]core.SourceMessage, error) {
	if len(messages) == 0 {
		return []core.SourceMessage{}, nil
	}
	out := make([]core.SourceMessage, 0, len(messages))
	err := d.readConn(ctx, func(c *sql.Conn) error {
		for _, m := range messages {
			row, rerr := oneRow(ctx, c, "SELECT id FROM message WHERE ref_message=?", m.Ref)
			if rerr != nil {
				return rerr
			}
			if row == nil {
				out = append(out, m)
			}
		}
		return nil
	})
	return out, err
}

func fetchPassConnectorMeta(ctx context.Context, connector core.ConnectorRead,
	needOwner, needRights bool, nowISO string, cfg PassConfig) (*core.SourceAccount, *core.ConnectorRights) {
	var owner *core.SourceAccount
	if needOwner {
		if acc, err := connector.Owner(ctx); err == nil {
			owner = &acc
		}
	}
	var rights *core.ConnectorRights
	if needRights && isInDefaultWindow(nowISO, cfg) {
		if r, err := connector.Rights(ctx); err == nil {
			rights = &r
		}
	}
	return owner, rights
}

func collectScopeFromPass(opts core.PassOptions, seed bool) core.CollectScope {
	if seed {
		return core.CollectAll
	}
	switch core.PassKind(opts) {
	case core.PassKindTeams:
		return core.CollectTeams
	case core.PassKindNotes:
		return core.CollectNotes
	case core.PassKindMails:
		return core.CollectWithoutTeams
	default:
		return core.CollectAll
	}
}

func passFamily(mode string) string {
	if mode == "ombre" {
		return "ombre"
	}
	return "reel"
}

func normalizedPassMode(cfg PassConfig) string {
	if cfg.DryRun {
		return "a_sec"
	}
	return passFamily(cfg.Mode)
}

func defaultPassWindow(cfg PassConfig) accountWindow {
	start, end := cfg.WindowStartHour, cfg.WindowEndHour
	if start == 0 && end == 0 {
		start, end = 7, 21
	}
	return accountWindow{StartHour: start, EndHour: end, WeekdaysOnly: cfg.WindowWeekdaysOnly}
}

func isInDefaultWindow(nowISO string, cfg PassConfig) bool {
	nowTime, err := core.ParseUTC(nowISO)
	if err != nil {
		return true
	}
	win := defaultPassWindow(cfg)
	return core.InWindow(nowTime, cfg.Location, win.StartHour, win.EndHour, win.WeekdaysOnly)
}

func elapsedSeconds(startISO, nowISO string) float64 {
	start, errS := core.ParseUTC(startISO)
	now, errN := core.ParseUTC(nowISO)
	if errS != nil || errN != nil {
		return 0
	}
	return now.Sub(start).Seconds()
}

func accountIDValue(id *int64) int64 {
	if id == nil {
		return 0
	}
	return *id
}

func sleepWithContext(ctx context.Context, pause time.Duration) error {
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func mergeConversationTurn(report *PassReport, turn turnResult) {
	report.ConversationTurns++
	report.Messages.Inserted += turn.Out.Counts.Inserted
	report.Wakeups = append(report.Wakeups, turn.Out.Wakeups...)
	report.Postponed = turn.Out.Postponed
	report.Signals = append(report.Signals, turn.Signals...)
	report.HotChats = turn.Out.HotChats
}

func (d *DB) passClock(cfg PassConfig) func() string {
	if cfg.Now != nil {
		return cfg.Now
	}
	return d.nowISO
}

func (d *DB) passTranslator(cfg PassConfig) *core.Translator {
	if cfg.Translator != nil {
		return cfg.Translator
	}
	return defaultPassTranslator()
}
