// Closing a wake-up (ported from `reveil_clore` in `assistant/services_etat.py`): marks the
// wake-up with its follow-up (and first acknowledgement if unset), optionally qualifies its open
// messages (`message_statut` + `message.statut`) in the same transaction, renders closing brief
// rules / missing-ticket notice / `rule_shown` trace, closes the checkpoint when the wake-up reason
// is `point` (reusing `CloseCheckpoint`), and attaches `memory_prompts`. `--dry-run` writes nothing.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// ErrWakeupNotFound is returned when the requested wake-up id does not exist.
var ErrWakeupNotFound = errors.New("wake-up not found")

// WakeupCloseInput carries the parameters of `wakeup close`.
type WakeupCloseInput struct {
	WakeupID      int64
	FollowUp      string // "agi" or "rien"
	MessageStatus string // "" or one of core.AllMessageStatuses
	DryRun        bool
	By            string
	Now           time.Time
	Location      *time.Location
	Schedule      *core.ScheduleTable
	Translator    *core.Translator
	// NoCheckpoint refuses the wake-up of a checkpoint, for a reader with no checkpoint cursor of its own: closing it
	// would move the cursor of the whole installation (#911).
	NoCheckpoint bool
}

// ErrWakeupMovesCheckpoint refuses, under NoCheckpoint, the close of a checkpoint wake-up.
var ErrWakeupMovesCheckpoint = errors.New("the wake-up of a checkpoint moves the checkpoint cursor")

// WakeupCloseResult carries the outcome of `wakeup close`.
type WakeupCloseResult struct {
	WakeupID          int64
	FollowUp          string
	DryRun            bool
	OpenMessages      int
	MessageStatus     string
	Reason            string
	QualifiedMessages int
	UnshownMessages   int // open messages this agent was not shown: left as they are
	Rules             []BriefRuleLine
	WhatIsLeft        string
	ClosedCheckpoint  *CloseCheckpointResult
	OpenCheckpoint    string // a checkpoint that joined this wake-up and stays to close
	MemoryPrompts     *core.OrderedObject
	Warnings          []string
}

type ruleTraceEntry struct {
	ruleID int64
	moment string
	// signalKey names the learning signal shown in the place of a rule, when moment is toCheckMoment.
	signalKey string
}

// WakeupClose executes `wakeup close` against the store.
func (d *DB) WakeupClose(ctx context.Context, in WakeupCloseInput) (WakeupCloseResult, error) {
	wakeup, msgs, shown, err := d.readWakeupForClose(ctx, in.WakeupID, d.shownAgent(in.By))
	if err != nil {
		return WakeupCloseResult{}, err
	}
	if in.NoCheckpoint && wakeup.Reason == core.WakeupCheckpoint {
		return WakeupCloseResult{}, ErrWakeupMovesCheckpoint
	}
	wakeupIDs := make([]int64, len(msgs))
	for i, m := range msgs {
		wakeupIDs[i] = m.ID
	}
	openMsgs := core.SelectOpenWakeupMessages(msgs, wakeupIDs, true, "")
	toQualify, err := d.selectMessagesToQualify(ctx, msgs, wakeupIDs, openMsgs, in.MessageStatus)
	if err != nil {
		return WakeupCloseResult{}, err
	}
	toQualify, _ = core.SplitShownWakeupMessages(toQualify, shown)
	seen, unshown := core.SplitShownWakeupMessages(openMsgs, shown)
	keepOpen := core.KeepWakeupOpen(len(unshown), len(shown), in.MessageStatus)
	nowISO := core.ToUTCISO(in.Now)
	if !in.DryRun {
		if err := d.applyWakeupCloseTx(ctx, wakeup, keepOpen, toQualify, in.FollowUp, in.MessageStatus, in.By, nowISO); err != nil {
			return WakeupCloseResult{}, err
		}
	}
	tr := ruleTranslator(in.Translator)
	res := WakeupCloseResult{
		WakeupID:          wakeup.ID,
		FollowUp:          in.FollowUp,
		DryRun:            in.DryRun,
		OpenMessages:      core.RemainingOpenWakeupCount(len(seen), in.MessageStatus) + len(unshown),
		MessageStatus:     in.MessageStatus,
		QualifiedMessages: len(toQualify),
	}
	if in.MessageStatus != "" {
		res.Reason = core.WakeupClosedReason
	}
	if keepOpen {
		res.UnshownMessages = len(unshown)
	}
	d.populateWakeupBriefParts(ctx, &res, wakeup, in, nowISO, tr)
	if !in.DryRun && wakeup.Reason == core.WakeupCheckpoint {
		cp, err := d.closeWakeupCheckpoint(ctx, wakeup, in)
		if err != nil {
			return WakeupCloseResult{}, err
		}
		res.ClosedCheckpoint = &cp
	}
	if res.OpenCheckpoint, err = d.joinedCheckpointStillOpen(ctx, wakeup); err != nil {
		return WakeupCloseResult{}, err
	}
	mp, hasMP, err := d.MemoryPromptsForWakeup(ctx, wakeup.ID, in.FollowUp, in.MessageStatus, in.DryRun, tr)
	if err != nil {
		res.Warnings = append(res.Warnings, briefPartMissingWarning(tr, "memory_prompts", err))
	} else if hasMP {
		res.MemoryPrompts = &mp
	}
	return res, nil
}

func (d *DB) readWakeupForClose(ctx context.Context, wakeupID int64, agent string) (
	WakeupRow, []core.WakeupMessageStatus, map[int64]bool, error) {
	var wakeup WakeupRow
	var msgs []core.WakeupMessageStatus
	var shown map[int64]bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM reveil WHERE id=? AND "+d.wakeupView.readable("reveil"), wakeupID)
		if err != nil {
			return err
		}
		if row == nil {
			return ErrWakeupNotFound
		}
		if err := d.showWakeupsOnConn(ctx, c, row); err != nil {
			return err
		}
		wakeup = wakeupFromRow(row)
		rows, err := rowMap(ctx, c,
			"SELECT m.id, m.statut FROM reveil_message rm JOIN message m ON m.id=rm.message_id "+
				"WHERE rm.reveil_id=? AND "+unsealedMessageCondition("m")+" ORDER BY m.recu_le, m.id", wakeupID)
		if err != nil {
			return err
		}
		msgs = make([]core.WakeupMessageStatus, 0, len(rows))
		for _, r := range rows {
			msgs = append(msgs, core.WakeupMessageStatus{
				ID:     mustInt(r, "id"),
				Status: rowString(r, "statut"),
			})
		}
		shown, err = shownOnConn(ctx, c, wakeupID, agent)
		return err
	})
	return wakeup, msgs, shown, err
}

func (d *DB) selectMessagesToQualify(ctx context.Context, msgs []core.WakeupMessageStatus, wakeupIDs []int64,
	openMsgs []core.WakeupMessageStatus, targetStatus string) ([]core.WakeupMessageStatus, error) {
	if targetStatus == "" {
		return nil, nil
	}
	toQualify := core.SelectOpenWakeupMessages(msgs, wakeupIDs, true, targetStatus)
	chosen := make(map[int64]bool, len(toQualify))
	for _, m := range toQualify {
		chosen[m.ID] = true
	}
	remainingIDs := []int64{}
	remainingByID := map[int64]core.WakeupMessageStatus{}
	for _, m := range openMsgs {
		if !chosen[m.ID] {
			remainingIDs = append(remainingIDs, m.ID)
			remainingByID[m.ID] = m
		}
	}
	if len(remainingIDs) == 0 {
		return toQualify, nil
	}
	whys, err := d.TriageWhy(ctx, remainingIDs, TriageOptions{})
	if err != nil {
		return nil, err
	}
	for _, entry := range whys {
		if entry.State != nil && *entry.State == core.StateToConfirm {
			toQualify = append(toQualify, remainingByID[entry.ID])
		}
	}
	return toQualify, nil
}

func (d *DB) applyWakeupCloseTx(ctx context.Context, wakeup WakeupRow, keepOpen bool, toQualify []core.WakeupMessageStatus,
	followUp, msgStatus, by, nowISO string) error {
	if by == "" {
		by = "assistant"
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		changes := []Field{{Name: "suite", Value: followUp}}
		if wakeup.AcknowledgedAt == nil {
			changes = append(changes, Field{Name: "pris_en_compte_le", Value: nowISO})
		}
		if keepOpen {
			// open again, and told again: messages nobody read hang on it
			changes = []Field{{Name: "pris_en_compte_le", Value: nil}, {Name: "notify_ok", Value: nil}}
		}
		if _, err := d.updateTracedOnConn(ctx, c, "reveil", wakeup.ID, by, 0, changes...); err != nil {
			return err
		}
		if msgStatus == "" {
			return nil
		}
		for _, m := range toQualify {
			if err := d.AddStateOnConn(ctx, c, "message_statut", m.ID, msgStatus, by, core.WakeupClosedReason, 0, nowISO); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *DB) populateWakeupBriefParts(ctx context.Context, res *WakeupCloseResult, wakeup WakeupRow,
	in WakeupCloseInput, nowISO string, tr *core.Translator) {
	rules, trace, err := d.wakeupClosingRules(ctx, wakeup.ID, nowISO, in.Location)
	if err != nil {
		res.Warnings = append(res.Warnings, briefPartMissingWarning(tr, "regles", err))
	} else {
		res.Rules = rules
	}
	if in.MessageStatus != "ignore" {
		what, err := d.wakeupWhatIsLeft(ctx, wakeup.ID, tr)
		if err != nil {
			res.Warnings = append(res.Warnings, briefPartMissingWarning(tr, "reste_a_faire", err))
		} else {
			res.WhatIsLeft = what
		}
	}
	if !in.DryRun && len(trace) > 0 {
		if err := d.traceRulesShown(ctx, trace, nowISO); err != nil {
			res.Warnings = append(res.Warnings, briefPartMissingWarning(tr, "regles", err))
		}
	}
}

func briefPartMissingWarning(tr *core.Translator, partKey string, err error) string {
	msg := err.Error()
	if len(msg) > 120 {
		msg = msg[:120]
	}
	return tr.T("msg.services_brief.part_missing",
		core.StringParam("partie", tr.Name(core.CategoryKeys, partKey)), //nolint:misspell // catalogue parameter name, shared with Python
		core.StringParam("erreur", fmt.Sprintf("error: %s", msg)))       //nolint:misspell // catalogue parameter name, shared with Python
}

func (d *DB) wakeupClosingRules(ctx context.Context, wakeupID int64, nowISO string, loc *time.Location) ([]BriefRuleLine, []ruleTraceEntry, error) {
	var rules []BriefRuleLine
	var trace []ruleTraceEntry
	err := d.readConn(ctx, func(c *sql.Conn) error {
		loaded, err := loadRulesOnConn(ctx, c)
		if err != nil {
			return err
		}
		stored := storedRulesOf(loaded)
		channels, situations, err := wakeupSituationsOnConn(ctx, c, wakeupID)
		if err != nil {
			return err
		}
		seen := map[int64]bool{}
		for _, m := range situations {
			ctxSet, err := wakeupRuleContextOnConn(ctx, c, m, channels)
			if err != nil {
				return err
			}
			shown, _ := core.RulesToShow(stored, []string{"closing"}, ctxSet, nowISO, core.ToKnowMaxGeneral)
			for _, pair := range shown {
				if seen[pair.Rule.ID] {
					continue
				}
				seen[pair.Rule.ID] = true
				rules = append(rules, BriefRuleLine{
					ID: pair.Rule.ID, Text: pair.Rule.Text, ToSort: pair.Rule.ToSort,
					EndsAt: localPtr(pair.Rule.EndsAt, loc),
				})
				trace = append(trace, ruleTraceEntry{ruleID: pair.Rule.ID, moment: pair.Moment})
			}
		}
		return nil
	})
	return rules, trace, err
}

func wakeupSituationsOnConn(ctx context.Context, c *sql.Conn, wakeupID int64) (map[int64]map[string]any, []map[string]any, error) {
	channelRows, err := rowMap(ctx, c, "SELECT * FROM canal")
	if err != nil {
		return nil, nil, err
	}
	channels := make(map[int64]map[string]any, len(channelRows))
	for _, ch := range channelRows {
		channels[mustInt(ch, "id")] = ch
	}
	situations, err := rowMap(ctx, c,
		"SELECT m.* FROM reveil_message rm JOIN message m ON m.id=rm.message_id WHERE rm.reveil_id=? AND "+unsealedMessageCondition("m"), wakeupID)
	if err != nil {
		return nil, nil, err
	}
	return channels, situations, nil
}

func wakeupRuleContextOnConn(ctx context.Context, c *sql.Conn, m map[string]any, channels map[int64]map[string]any) (core.RuleTargetSet, error) {
	var set core.RuleTargetSet
	if authorID := intPtr(m, "auteur_personne_id"); authorID != nil {
		set.Person = []int64{*authorID}
		groupRows, err := rowMap(ctx, c,
			"SELECT DISTINCT groupe_id FROM groupe_membre WHERE valide_au IS NULL AND personne_id=?", *authorID)
		if err != nil {
			return set, err
		}
		for _, g := range groupRows {
			if gid, ok := mapInt(g, "groupe_id"); ok {
				set.Group = append(set.Group, gid)
			}
		}
	}
	if topicID := intPtr(m, "sujet_id"); topicID != nil {
		set.Topic = []int64{*topicID}
	}
	if caseID := intPtr(m, "dossier_id"); caseID != nil {
		set.Case = []int64{*caseID}
	}
	set.Message = []int64{mustInt(m, "id")}
	if channelID := intPtr(m, "canal_id"); channelID != nil {
		if ch := channels[*channelID]; ch != nil {
			set.Discussion = []int64{*channelID}
			if ctype := rowString(ch, "type"); ctype != "" {
				set.ConversationType = []string{ctype}
			}
			if accID := intPtr(ch, "compte_id"); accID != nil {
				set.Account = []int64{*accID}
			}
			if spaceID := intPtr(ch, "espace_id"); spaceID != nil {
				set.Space = []int64{*spaceID}
			}
		}
	}
	return set, nil
}

func (d *DB) wakeupWhatIsLeft(ctx context.Context, wakeupID int64, tr *core.Translator) (string, error) {
	var line string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		situations, err := rowMap(ctx, c,
			"SELECT m.* FROM reveil_message rm JOIN message m ON m.id=rm.message_id WHERE rm.reveil_id=? AND "+unsealedMessageCondition("m"), wakeupID)
		if err != nil {
			return err
		}
		line, err = whatIsLeftOnConn(ctx, c, situations, tr)
		return err
	})
	return line, err
}

// whatIsLeftOnConn is `reste_a_faire`: the messages from someone else whose topic has a tracker project and no
// ticket noted, as the one line saying what is left; "" when nothing is.
func whatIsLeftOnConn(ctx context.Context, c *sql.Conn, situations []map[string]any, tr *core.Translator) (string, error) {
	var ids []int64
	for _, m := range situations {
		sender := textPtr(m, "emetteur")
		if sender != nil && *sender != "autrui" { //nolint:misspell // stored sender value, shared with Python
			continue
		}
		absent, err := isMessageTicketAbsent(ctx, c, m)
		if err != nil {
			return "", err
		}
		if absent {
			ids = append(ids, mustInt(m, "id"))
		}
	}
	if len(ids) == 0 {
		return "", nil
	}
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprintf("%d", id)
	}
	return tr.M("msg.services_brief.what_is_left",
		core.StringParam("ids", strings.Join(parts, ", ")),
		core.IntParam("id", ids[0])), nil
}

func isMessageTicketAbsent(ctx context.Context, c *sql.Conn, m map[string]any) (bool, error) {
	topicID := intPtr(m, "sujet_id")
	if topicID == nil {
		return false, nil
	}
	topic, err := oneRow(ctx, c, "SELECT projet_tracker FROM sujet WHERE id=?", *topicID)
	if err != nil {
		return false, err
	}
	hasProject := topic != nil && rowString(topic, "projet_tracker") != ""
	if !hasProject {
		return false, nil
	}
	mid := mustInt(m, "id")
	caseID := intPtr(m, "dossier_id")
	tickets, err := messageTicketsOnConn(ctx, c, mid, caseID)
	if err != nil {
		return false, err
	}
	return core.IsTicketAbsent(hasProject, tickets), nil
}

func messageTicketsOnConn(ctx context.Context, c *sql.Conn, mid int64, caseID *int64) ([]string, error) {
	tickets := []string{}
	var jRows []map[string]any
	var err error
	if caseID != nil {
		jRows, err = rowMap(ctx, c, "SELECT ticket FROM journal WHERE message_id=? OR dossier_id=?", mid, *caseID)
	} else {
		jRows, err = rowMap(ctx, c, "SELECT ticket FROM journal WHERE message_id=?", mid)
	}
	if err != nil {
		return nil, err
	}
	for _, r := range jRows {
		if t := rowString(r, "ticket"); t != "" {
			tickets = append(tickets, t)
		}
	}
	linkQuery := "SELECT valeur FROM lien WHERE objet_table=? AND objet_id=? AND systeme IN ('tracker','forge')"
	mLinks, err := rowMap(ctx, c, linkQuery, "message", mid)
	if err != nil {
		return nil, err
	}
	for _, r := range mLinks {
		if v := rowString(r, "valeur"); v != "" {
			tickets = append(tickets, v)
		}
	}
	if caseID != nil {
		dLinks, err := rowMap(ctx, c, linkQuery, "dossier", *caseID)
		if err != nil {
			return nil, err
		}
		for _, r := range dLinks {
			if v := rowString(r, "valeur"); v != "" {
				tickets = append(tickets, v)
			}
		}
	}
	return tickets, nil
}

func (d *DB) traceRulesShown(ctx context.Context, trace []ruleTraceEntry, nowISO string) error {
	return d.tx(ctx, func(c *sql.Conn) error {
		for _, item := range trace {
			if _, err := c.ExecContext(ctx,
				"INSERT INTO rule_shown (rule_id, moment, proposition_id, cree_le) VALUES (?,?,NULL,?)",
				item.ruleID, item.moment, nowISO); err != nil {
				return fmt.Errorf("trace rule_shown #%d: %w", item.ruleID, err)
			}
		}
		return nil
	})
}

func (d *DB) closeWakeupCheckpoint(ctx context.Context, wakeup WakeupRow, in WakeupCloseInput) (CloseCheckpointResult, error) {
	wakeupAtStr := textValue(wakeup.At)
	wakeupAt, err := core.ParseUTC(wakeupAtStr)
	if err != nil {
		return CloseCheckpointResult{}, fmt.Errorf("parse wake-up time %q: %w", wakeupAtStr, err)
	}
	var point, joinedAt string
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		point, joinedAt, rerr = wakeupCheckpointOnConn(ctx, c, wakeup.ID)
		return rerr
	})
	if err != nil {
		return CloseCheckpointResult{}, err
	}
	// a later checkpoint may have joined the wake-up: it is that one, of its own day
	if latest, err := core.ParseUTC(joinedAt); err == nil {
		wakeupAt = latest
	}
	if point == "" {
		sched := in.Schedule
		if sched == nil {
			sched = &core.ScheduleTable{
				Default:  core.DefaultSchedule(),
				Spaces:   map[string]core.ScheduleOverride{},
				Accounts: map[string]core.AccountSchedule{},
			}
		}
		point = sched.CurrentCheckpointLabel(wakeupAt, in.Location)
	}
	return d.CloseCheckpoint(ctx, point, wakeupAt, in.Now, in.Location)
}
