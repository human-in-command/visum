// `--dry-run` writes nothing.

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

var ErrWakeupNotFound = errors.New("wake-up not found")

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

var ErrWakeupMovesCheckpoint = errors.New("the wake-up of a checkpoint moves the checkpoint cursor")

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
	OpenCheckpoint    string
	MemoryPrompts     *core.OrderedObject
	Warnings          []string
}

type ruleTraceEntry struct {
	ruleID    int64
	moment    string
	signalKey string
}

func (d *DB) WakeupClose(ctx context.Context, in WakeupCloseInput) (WakeupCloseResult, error) {
	plan, err := d.closeWakeupMessages(ctx, in)
	if err != nil {
		return WakeupCloseResult{}, err
	}
	wakeup, seen, unshown := plan.wakeup, plan.seen, plan.unshown
	nowISO := core.ToUTCISO(in.Now)
	tr := ruleTranslator(in.Translator)
	res := WakeupCloseResult{
		WakeupID:          wakeup.ID,
		FollowUp:          in.FollowUp,
		DryRun:            in.DryRun,
		OpenMessages:      core.RemainingOpenWakeupCount(len(seen), in.MessageStatus) + len(unshown),
		MessageStatus:     in.MessageStatus,
		QualifiedMessages: len(plan.toQualify),
	}
	if in.MessageStatus != "" {
		res.Reason = core.WakeupClosedReason
	}
	if plan.keepOpen {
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

type wakeupClosePlan struct {
	wakeup                   WakeupRow
	toQualify, seen, unshown []core.WakeupMessageStatus
	keepOpen                 bool
}

func (d *DB) closeWakeupMessages(ctx context.Context, in WakeupCloseInput) (wakeupClosePlan, error) {
	var plan wakeupClosePlan
	days, err := d.triageParticipationDays(ctx, TriageOptions{})
	if err != nil {
		return plan, err
	}
	run := d.tx
	if in.DryRun {
		run = d.readConn
	}
	err = run(ctx, func(c *sql.Conn) error {
		var err error
		if plan, err = d.planWakeupCloseOnConn(ctx, c, in, days); err != nil || in.DryRun {
			return err
		}
		return d.applyWakeupCloseOnConn(ctx, c, plan, in)
	})
	return plan, err
}

func (d *DB) planWakeupCloseOnConn(ctx context.Context, c *sql.Conn, in WakeupCloseInput, days int) (wakeupClosePlan, error) {
	var plan wakeupClosePlan
	wakeup, msgs, shown, err := d.readWakeupForCloseOnConn(ctx, c, in.WakeupID, d.shownAgent(in.By))
	if err != nil {
		return plan, err
	}
	if in.NoCheckpoint && wakeup.Reason == core.WakeupCheckpoint {
		return plan, ErrWakeupMovesCheckpoint
	}
	wakeupIDs := make([]int64, len(msgs))
	for i, m := range msgs {
		wakeupIDs[i] = m.ID
	}
	openMsgs := core.SelectOpenWakeupMessages(msgs, wakeupIDs, true, "")
	toQualify, err := d.selectMessagesToQualifyOnConn(ctx, c, msgs, openMsgs, in.MessageStatus, days)
	if err != nil {
		return plan, err
	}
	plan.wakeup = wakeup
	plan.toQualify, _ = core.SplitShownWakeupMessages(toQualify, shown)
	plan.seen, plan.unshown = core.SplitShownWakeupMessages(openMsgs, shown)
	plan.keepOpen = core.KeepWakeupOpen(len(plan.unshown), len(shown), in.MessageStatus)
	return plan, nil
}

func (d *DB) readWakeupForCloseOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, agent string) (
	WakeupRow, []core.WakeupMessageStatus, map[int64]bool, error) {
	var wakeup WakeupRow
	row, err := oneRow(ctx, c, "SELECT * FROM reveil WHERE id=? AND "+d.wakeupView.readable("reveil"), wakeupID)
	if err != nil {
		return wakeup, nil, nil, err
	}
	if row == nil {
		return wakeup, nil, nil, ErrWakeupNotFound
	}
	if err := d.showWakeupsOnConn(ctx, c, row); err != nil {
		return wakeup, nil, nil, err
	}
	wakeup = wakeupFromRow(row)
	rows, err := rowMap(ctx, c,
		"SELECT m.id, m.statut FROM reveil_message rm JOIN message m ON m.id=rm.message_id "+
			"WHERE rm.reveil_id=? AND "+unsealedMessageCondition("m")+" ORDER BY m.recu_le, m.id", wakeupID)
	if err != nil {
		return wakeup, nil, nil, err
	}
	msgs := make([]core.WakeupMessageStatus, 0, len(rows))
	for _, r := range rows {
		msgs = append(msgs, core.WakeupMessageStatus{
			ID:     mustInt(r, "id"),
			Status: rowString(r, "statut"),
		})
	}
	shown, err := shownOnConn(ctx, c, wakeupID, agent)
	return wakeup, msgs, shown, err
}

func (d *DB) selectMessagesToQualifyOnConn(ctx context.Context, c *sql.Conn, msgs []core.WakeupMessageStatus,
	openMsgs []core.WakeupMessageStatus, targetStatus string, days int) ([]core.WakeupMessageStatus, error) {
	if targetStatus == "" {
		return nil, nil
	}
	toQualify := core.SelectOpenWakeupMessages(msgs, nil, false, targetStatus)
	chosen := make(map[int64]bool, len(toQualify))
	for _, m := range toQualify {
		chosen[m.ID] = true
	}
	remaining := []core.WakeupMessageStatus{}
	quoted := []string{}
	for _, m := range openMsgs {
		if !chosen[m.ID] {
			remaining = append(remaining, m)
			quoted = append(quoted, fmt.Sprintf("%d", m.ID))
		}
	}
	if len(remaining) == 0 {
		return toQualify, nil
	}
	inList := strings.Join(quoted, ",")
	pairs, err := triageReadOnConn(ctx, c, d.keyCaller.ID, days, "m.id IN ("+inList+")",
		"(o.id IN ("+inList+") AND "+triageOpenWhere("o")+")", &knownPeople{})
	if err != nil {
		return nil, fmt.Errorf("read the triage list: %w", err)
	}
	toConfirm := map[int64]bool{}
	for _, pair := range pairs {
		if pair.State.State == core.StateToConfirm {
			toConfirm[pair.Message.ID] = true
		}
	}
	for _, m := range remaining {
		if toConfirm[m.ID] {
			toQualify = append(toQualify, m)
		}
	}
	return toQualify, nil
}

func (d *DB) applyWakeupCloseOnConn(ctx context.Context, c *sql.Conn, plan wakeupClosePlan, in WakeupCloseInput) error {
	by := in.By
	if by == "" {
		by = "assistant"
	}
	nowISO := core.ToUTCISO(in.Now)
	changes := []Field{{Name: "suite", Value: in.FollowUp}}
	if plan.wakeup.AcknowledgedAt == nil {
		changes = append(changes, Field{Name: "pris_en_compte_le", Value: nowISO})
	}
	if plan.keepOpen {
		// open again, and told again: messages nobody read hang on it
		changes = []Field{{Name: "pris_en_compte_le", Value: nil}, {Name: "notify_ok", Value: nil}}
	}
	if _, err := d.updateTracedOnConn(ctx, c, "reveil", plan.wakeup.ID, by, 0, changes...); err != nil {
		return err
	}
	if in.MessageStatus == "" {
		return nil
	}
	for _, m := range plan.toQualify {
		if err := d.AddStateOnConn(ctx, c, "message_statut", m.ID, in.MessageStatus, by, core.WakeupClosedReason, 0, nowISO); err != nil {
			return err
		}
	}
	return nil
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
	if runes := []rune(msg); len(runes) > 120 {
		msg = string(runes[:120])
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
		channels, groupsByPerson, situations, err := wakeupSituationsOnConn(ctx, c, wakeupID)
		if err != nil {
			return err
		}
		seen := map[int64]bool{}
		for _, m := range situations {
			ctxSet := wakeupRuleContext(m, channels, groupsByPerson)
			shown, _ := core.RulesToShow(stored, []string{"closing"}, ctxSet, nowISO, core.ToKnowMaxGeneral)
			for _, pair := range shown {
				if seen[pair.Rule.ID] {
					continue
				}
				seen[pair.Rule.ID] = true
				rules = append(rules, briefRuleLineOf(pair.Rule, loc))
				trace = append(trace, ruleTraceEntry{ruleID: pair.Rule.ID, moment: pair.Moment})
			}
		}
		return nil
	})
	return rules, trace, err
}

func wakeupSituationsOnConn(ctx context.Context, c *sql.Conn, wakeupID int64) (
	map[int64]wakeupChannelInfo, map[int64][]int64, []map[string]any, error) {
	situations, err := rowMap(ctx, c,
		"SELECT m.* FROM reveil_message rm JOIN message m ON m.id=rm.message_id WHERE rm.reveil_id=? AND "+unsealedMessageCondition("m"), wakeupID)
	if err != nil {
		return nil, nil, nil, err
	}
	channels, err := wakeupChannelsByIDOnConn(ctx, c, distinctRowIntIDs(situations, "canal_id"))
	if err != nil {
		return nil, nil, nil, err
	}
	groupsByPerson, err := activePersonGroupsOnConn(ctx, c, distinctRowIntIDs(situations, "auteur_personne_id"))
	if err != nil {
		return nil, nil, nil, err
	}
	return channels, groupsByPerson, situations, nil
}

func wakeupChannelsByIDOnConn(ctx context.Context, c *sql.Conn, ids []int64) (map[int64]wakeupChannelInfo, error) {
	channels := make(map[int64]wakeupChannelInfo, len(ids))
	err := queryIntChunks(ctx, c, ids,
		"SELECT id, type, compte_id, espace_id FROM canal WHERE id IN (", ")",
		func(rows *sql.Rows) error {
			var id int64
			var ctype sql.NullString
			var accID, spaceID sql.NullInt64
			if err := rows.Scan(&id, &ctype, &accID, &spaceID); err != nil {
				return err
			}
			channels[id] = wakeupChannelInfoOf(ctype, accID, spaceID)
			return nil
		})
	return channels, err
}

func wakeupRuleContext(m map[string]any, channels map[int64]wakeupChannelInfo, groupsByPerson map[int64][]int64) core.RuleTargetSet {
	var set core.RuleTargetSet
	if authorID := intPtr(m, "auteur_personne_id"); authorID != nil {
		set.Person = []int64{*authorID}
		if groups := groupsByPerson[*authorID]; len(groups) > 0 {
			set.Group = groups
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
		if ch, ok := channels[*channelID]; ok {
			set.Discussion = []int64{*channelID}
			if ch.channelType != "" {
				set.ConversationType = []string{ch.channelType}
			}
			if ch.accountID != nil {
				set.Account = []int64{*ch.accountID}
			}
			if ch.spaceID != nil {
				set.Space = []int64{*ch.spaceID}
			}
		}
	}
	return set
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
	return tr.AdviseText(tr.M("msg.services_brief.what_is_left",
		core.StringParam("ids", strings.Join(parts, ", ")),
		core.IntParam("id", ids[0]))), nil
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
		point = sched.LastDueCheckpointLabel(wakeupAt, in.Location)
		wakeupAt = core.NamedCheckpointMoment(point, wakeupAt, in.Location)
	}
	return d.CloseCheckpoint(ctx, point, wakeupAt, in.Now, in.Location)
}
