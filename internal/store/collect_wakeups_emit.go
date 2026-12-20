// Wake-up plan emission, postponement tracking, unacknowledged re-signaling and post-commit
// wake-up notification (ported from `_noter_reportes`, `_liberer_reportes`, `_emettre_plan`,
// `_resigner` and `_signer` of `assistant/collecte.py`).
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// WakeupReportLine summarizes one wake-up emitted or re-signaled during a pass.
type WakeupReportLine struct {
	WakeupID       int64
	Reason         string
	Detail         string
	Messages       int
	MergedIntoOpen bool
	SignalStatus   string
}

// PostponedSummary summarizes one conversation postponed during a pass (counts/timestamps only).
type PostponedSummary struct {
	ChannelID      int64
	Messages       int
	PostponedAt    string
	LastReceivedAt string
}

// SignalOutcome records one post-commit wake-up notification delivery attempt.
type SignalOutcome struct {
	WakeupID int64
	OK       bool
}

// WakeupSignal identifies one wake-up to notify after the pass transaction commits.
type WakeupSignal struct {
	ID     int64
	Reason string
}

type emitPlanOutcome struct {
	Lines    []WakeupReportLine
	ToSignal []WakeupSignal
}

func recordPostponedOnConn(ctx context.Context, c *sql.Conn,
	postponed []core.PostponedConversation) ([]PostponedSummary, error) {
	out := make([]PostponedSummary, 0, len(postponed))
	for _, p := range postponed {
		for _, m := range p.Messages {
			if m.PostponedAt != "" {
				continue
			}
			encoded, err := core.EncodePostponedMessage(m)
			if err != nil {
				return nil, err
			}
			if _, err := c.ExecContext(ctx,
				"UPDATE message SET reveil_reporte_le=?, reveil_reporte_info=? WHERE id=?",
				p.PostponedAt, encoded, m.ID); err != nil {
				return nil, fmt.Errorf("record postponed message #%d: %w", m.ID, err)
			}
		}
		out = append(out, PostponedSummary{
			ChannelID:      p.ChannelID,
			Messages:       len(p.MessageIDs),
			PostponedAt:    p.PostponedAt,
			LastReceivedAt: p.LastReceivedAt,
		})
	}
	return out, nil
}

func clearPostponedOnConn(ctx context.Context, c *sql.Conn, messageIDs []int64) error {
	for _, id := range uniqueInt64s(messageIDs) {
		if _, err := c.ExecContext(ctx,
			"UPDATE message SET reveil_reporte_info=NULL WHERE id=? AND reveil_reporte_info IS NOT NULL",
			id); err != nil {
			return fmt.Errorf("clear postponed message #%d: %w", id, err)
		}
	}
	return nil
}

func signalHistoryOnConn(ctx context.Context, c *sql.Conn, wakeupID int64) (string, int, error) {
	rows, err := rowMap(ctx, c,
		"SELECT le, apres FROM historique WHERE table_nom='reveil' AND ligne_id=? AND champ='signe' ORDER BY id DESC",
		wakeupID)
	if err != nil || len(rows) == 0 {
		return "", 0, err
	}
	fails := 0
	for _, r := range rows {
		if rowString(r, "apres") == "0" {
			fails++
		} else {
			break
		}
	}
	return rowString(rows[0], "le"), fails, nil
}

func (d *DB) emitWakeupPlanOnConn(ctx context.Context, c *sql.Conn, plan []core.PlannedWakeup,
	openWakeup, openOwner *openWakeupRow, nowISO, family, point string,
	sign bool, readingIDs []int64, tr *core.Translator) (emitPlanOutcome, error) {
	ordered := make([]core.PlannedWakeup, len(plan))
	copy(ordered, plan)
	sort.SliceStable(ordered, func(i, j int) bool {
		return core.WakeupReasonRank(ordered[i].Reason) < core.WakeupReasonRank(ordered[j].Reason)
	})
	lines := make([]WakeupReportLine, 0, len(ordered))
	var targetID, firstCreatedID, mergedOwnerID *int64
	if openWakeup != nil {
		id := openWakeup.ID
		targetID = &id
	}
	creations := []WakeupSignal{}
	for _, item := range ordered {
		rid, merged, created, err := d.upsertOneWakeupOnConn(ctx, c, item, openOwner,
			&targetID, &firstCreatedID, &mergedOwnerID, nowISO, family)
		if err != nil {
			return emitPlanOutcome{}, err
		}
		if created {
			creations = append(creations, WakeupSignal{ID: rid, Reason: item.Reason})
		}
		if err := d.linkWakeupMessagesAndPointOnConn(ctx, c, rid, item, nowISO, family, point, readingIDs); err != nil {
			return emitPlanOutcome{}, err
		}
		lines = append(lines, WakeupReportLine{
			WakeupID:       rid,
			Reason:         item.Reason,
			Detail:         item.Detail,
			Messages:       len(item.MessageIDs),
			MergedIntoOpen: merged,
		})
	}
	if !sign {
		key := "msg.collecte.sign_no_dry_run"
		if family == "ombre" {
			key = "msg.collecte.sign_no_shadow"
		}
		label := tr.T(key)
		for i := range lines {
			lines[i].SignalStatus = label
		}
		return emitPlanOutcome{Lines: lines}, nil
	}
	toSignal, statuses, err := d.selectSignalsForPlanOnConn(ctx, c, ordered, creations,
		openWakeup, mergedOwnerID, nowISO, tr)
	if err != nil {
		return emitPlanOutcome{}, err
	}
	for i := range lines {
		if st, ok := statuses[lines[i].WakeupID]; ok {
			lines[i].SignalStatus = st
		} else {
			lines[i].SignalStatus = "-"
		}
	}
	return emitPlanOutcome{Lines: lines, ToSignal: toSignal}, nil
}

func (d *DB) upsertOneWakeupOnConn(ctx context.Context, c *sql.Conn, item core.PlannedWakeup,
	openOwner *openWakeupRow, targetID, firstCreatedID, mergedOwnerID **int64,
	nowISO, family string) (int64, bool, bool, error) {
	detail := item.Detail
	if family == "ombre" {
		detail = "ombre"
	}
	if item.Reason == core.WakeupOwner {
		if openOwner != nil {
			id := openOwner.ID
			*mergedOwnerID = &id
			return id, true, false, nil
		}
		rid, err := d.insertOnConn(ctx, c, "reveil", "code", 0, false,
			Field{Name: "le", Value: nowISO},
			Field{Name: "agent", Value: "assistant"},
			Field{Name: "motif", Value: core.WakeupOwner},
			Field{Name: "detail", Value: detail},
		)
		if err != nil {
			return 0, false, false, err
		}
		if *targetID == nil {
			id := rid
			*firstCreatedID = &id
			*targetID = &id
		}
		return rid, false, true, nil
	}
	if *targetID == nil {
		rid, err := d.insertOnConn(ctx, c, "reveil", "code", 0, false,
			Field{Name: "le", Value: nowISO},
			Field{Name: "agent", Value: "assistant"},
			Field{Name: "motif", Value: item.Reason},
			Field{Name: "detail", Value: detail},
		)
		if err != nil {
			return 0, false, false, err
		}
		id := rid
		*firstCreatedID = &id
		*targetID = &id
		return rid, false, true, nil
	}
	rid := **targetID
	merged := *firstCreatedID == nil
	if *firstCreatedID != nil && family != "ombre" {
		if err := d.appendWakeupDetailOnConn(ctx, c, rid, item.Detail); err != nil {
			return 0, false, false, err
		}
	}
	return rid, merged, false, nil
}

func (d *DB) appendWakeupDetailOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, extra string) error {
	row, err := oneRow(ctx, c, "SELECT detail FROM reveil WHERE id=?", wakeupID)
	if err != nil || row == nil {
		return err
	}
	prev := rowString(row, "detail")
	joined := extra
	if prev != "" && extra != "" {
		joined = prev + " ; " + extra
	} else if prev != "" {
		joined = prev
	}
	_, err = d.updateOnConn(ctx, c, "reveil", wakeupID, "code", 0, Field{Name: "detail", Value: joined})
	return err
}

func (d *DB) linkWakeupMessagesAndPointOnConn(ctx context.Context, c *sql.Conn, rid int64,
	item core.PlannedWakeup, nowISO, family, point string, readingIDs []int64) error {
	for _, mid := range item.MessageIDs {
		if _, err := c.ExecContext(ctx,
			"INSERT OR IGNORE INTO reveil_message (reveil_id, message_id) VALUES (?,?)", rid, mid); err != nil {
			return fmt.Errorf("link message #%d to wakeup #%d: %w", mid, rid, err)
		}
	}
	if item.Reason != core.WakeupCheckpoint {
		return nil
	}
	if _, err := d.insertOnConn(ctx, c, "historique", "code", 0, false,
		Field{Name: "table_nom", Value: "reveil"}, Field{Name: "ligne_id", Value: rid},
		Field{Name: "champ", Value: "point"}, Field{Name: "avant", Value: family},
		Field{Name: "apres", Value: point}, Field{Name: "par", Value: "code"}, Field{Name: "le", Value: nowISO},
	); err != nil {
		return err
	}
	if len(readingIDs) == 0 {
		return nil
	}
	_, err := d.insertOnConn(ctx, c, "historique", "code", 0, false,
		Field{Name: "table_nom", Value: "reveil"}, Field{Name: "ligne_id", Value: rid},
		Field{Name: "champ", Value: core.ReadingHistoryField}, Field{Name: "avant", Value: family},
		Field{Name: "apres", Value: core.ReadingShownValue(readingIDs)}, Field{Name: "par", Value: "code"},
		Field{Name: "le", Value: nowISO},
	)
	return err
}

func (d *DB) selectSignalsForPlanOnConn(ctx context.Context, c *sql.Conn, ordered []core.PlannedWakeup,
	creations []WakeupSignal, openWakeup *openWakeupRow, mergedOwnerID *int64,
	nowISO string, tr *core.Translator) ([]WakeupSignal, map[int64]string, error) {
	toSignal := make([]WakeupSignal, 0, len(creations)+2)
	statuses := map[int64]string{}
	seen := map[int64]bool{}
	for _, cr := range creations {
		toSignal = append(toSignal, cr)
		statuses[cr.ID] = tr.T("msg.collecte.sign_yes")
		seen[cr.ID] = true
	}
	if mergedOwnerID != nil {
		id := *mergedOwnerID
		last, fails, err := signalHistoryOnConn(ctx, c, id)
		if err != nil {
			return nil, nil, err
		}
		delay := core.ResignDelayMinutes(core.WakeupOwner)
		ok, err := core.ShouldSignalWakeup(last, nowISO, fails, delay)
		if err != nil {
			return nil, nil, err
		}
		if ok {
			toSignal = append(toSignal, WakeupSignal{ID: id, Reason: core.WakeupOwner})
			statuses[id] = tr.T("msg.collecte.sign_yes_resign")
		} else {
			statuses[id] = tr.T("msg.collecte.sign_no_recent", core.IntParam("minutes", int64(delay)))
		}
		seen[id] = true
	}
	otherReasons := []string{}
	for _, item := range ordered {
		if item.Reason != core.WakeupOwner {
			otherReasons = append(otherReasons, item.Reason)
		}
	}
	if openWakeup != nil && len(otherReasons) > 0 && !seen[openWakeup.ID] {
		last, fails, err := signalHistoryOnConn(ctx, c, openWakeup.ID)
		if err != nil {
			return nil, nil, err
		}
		delay := core.ResignDelayMinutes(openWakeup.Reason)
		ok, err := core.ShouldSignalWakeup(last, nowISO, fails, delay)
		if err != nil {
			return nil, nil, err
		}
		if ok {
			toSignal = append(toSignal, WakeupSignal{
				ID:     openWakeup.ID,
				Reason: core.PrimaryWakeupReason(otherReasons),
			})
			statuses[openWakeup.ID] = tr.T("msg.collecte.sign_yes_resign")
		} else {
			statuses[openWakeup.ID] = tr.T("msg.collecte.sign_no_recent", core.IntParam("minutes", int64(delay)))
		}
	}
	return toSignal, statuses, nil
}

func (d *DB) recordRepeatedWarningHistoryOnConn(ctx context.Context, c *sql.Conn,
	lines []WakeupReportLine, alerts []RepeatedWarningAlert, family, nowISO string) error {
	if len(alerts) == 0 {
		return nil
	}
	for _, line := range lines {
		if line.Reason != core.WakeupHealth {
			continue
		}
		if line.MergedIntoOpen && family != "ombre" {
			if err := d.appendWakeupDetailOnConn(ctx, c, line.WakeupID, line.Detail); err != nil {
				return err
			}
		}
		for _, a := range alerts {
			if _, err := d.insertOnConn(ctx, c, "historique", "code", 0, false,
				Field{Name: "table_nom", Value: "reveil"}, Field{Name: "ligne_id", Value: line.WakeupID},
				Field{Name: "champ", Value: "avertissement"}, Field{Name: "avant", Value: family},
				Field{Name: "apres", Value: a.Key}, Field{Name: "par", Value: "code"}, Field{Name: "le", Value: nowISO},
			); err != nil {
				return err
			}
		}
	}
	return nil
}

func selectResignsOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput,
	alreadySignaled map[int64]bool, tr *core.Translator) ([]WakeupReportLine, []WakeupSignal, error) {
	since := core.ToUTCISO(in.NowTime.Add(-time.Duration(core.ResignWindowDays) * 24 * time.Hour))
	fam := wakeupFamilyFilter(in.Family)
	rows, err := rowMap(ctx, c,
		"SELECT r.id, r.motif, r.le, r.notify_ok, "+
			"(SELECT COUNT(*) FROM historique h WHERE h.table_nom='reveil' AND h.ligne_id=r.id "+
			"AND h.champ='signe' AND h.apres='1') AS reussites "+
			"FROM reveil r WHERE r.pris_en_compte_le IS NULL AND r.suite IS NULL AND r.le>=? AND "+fam+" ORDER BY r.id",
		since)
	if err != nil {
		return nil, nil, err
	}
	kept := make([]map[string]any, 0, len(rows))
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		id := mustInt(r, "id")
		if alreadySignaled[id] || core.WakeupReasonRank(rowString(r, "motif")) < 0 {
			continue
		}
		kept = append(kept, r)
		ids = append(ids, id)
	}
	if len(kept) == 0 {
		return nil, nil, nil
	}
	currentIDs, err := currentCheckpointAndHealthIDsOnConn(ctx, c, in.Family)
	if err != nil {
		return nil, nil, err
	}
	links, answered, openChans, err := resignLinksContextOnConn(ctx, c, in, ids)
	if err != nil {
		return nil, nil, err
	}
	candidates := make([]core.ResignCandidate, 0, len(kept))
	for _, r := range kept {
		id := mustInt(r, "id")
		last, fails, serr := signalHistoryOnConn(ctx, c, id)
		if serr != nil {
			return nil, nil, serr
		}
		newCount, urgentOpen := countResignLinks(id, links, answered, openChans)
		var notifyOK *int
		if r["notify_ok"] != nil {
			v := int(rowIntValue(r, "notify_ok"))
			notifyOK = &v
		}
		candidates = append(candidates, core.ResignCandidate{
			ID: id, Reason: rowString(r, "motif"), CreatedAt: rowString(r, "le"),
			NotifyOK: notifyOK, LastSignalAt: last, ConsecutiveFailures: fails,
			SuccessCount: int(rowIntValue(r, "reussites")),
			NewCount:     newCount, UrgentOpen: urgentOpen, Current: currentIDs[id],
		})
	}
	due, err := core.WakeupsToResign(candidates, in.Now, in.InWindow, in.CheckpointOpen, core.ResignsPerPass)
	if err != nil {
		return nil, nil, err
	}
	lines := make([]WakeupReportLine, 0, len(due))
	sigs := make([]WakeupSignal, 0, len(due))
	for _, r := range due {
		lines = append(lines, WakeupReportLine{
			WakeupID: r.ID, Reason: r.Reason, Detail: tr.T("msg.collecte.sign_retry_detail"),
			MergedIntoOpen: true, SignalStatus: tr.T("msg.collecte.sign_yes_retry"),
		})
		sigs = append(sigs, WakeupSignal{ID: r.ID, Reason: r.Reason})
	}
	return lines, sigs, nil
}

func currentCheckpointAndHealthIDsOnConn(ctx context.Context, c *sql.Conn, family string) (map[int64]bool, error) {
	out := map[int64]bool{}
	cp, err := oneRow(ctx, c,
		"SELECT MAX(ligne_id) AS n FROM historique WHERE table_nom='reveil' AND champ='point' AND avant=?", family)
	if err != nil {
		return nil, err
	}
	if id := intPtr(cp, "n"); id != nil {
		out[*id] = true
	}
	hp, err := oneRow(ctx, c,
		"SELECT MAX(id) AS n FROM reveil WHERE motif='sante' AND "+wakeupFamilyFilter(family))
	if err != nil {
		return nil, err
	}
	if id := intPtr(hp, "n"); id != nil {
		out[*id] = true
	}
	return out, nil
}

func resignLinksContextOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput,
	wakeupIDs []int64) ([]map[string]any, map[int64]bool, map[int64]bool, error) {
	args := make([]any, len(wakeupIDs))
	for i, id := range wakeupIDs {
		args[i] = id
	}
	links, err := rowMap(ctx, c,
		"SELECT rm.reveil_id, rm.message_id, m.urgence, m.canal_id FROM reveil_message rm "+
			"JOIN message m ON m.id=rm.message_id "+
			"WHERE rm.reveil_id IN ("+placeHolders(len(wakeupIDs))+") AND m.statut='nouveau' "+
			"AND NOT EXISTS (SELECT 1 FROM reveil_message x WHERE x.message_id=rm.message_id AND x.reveil_id>rm.reveil_id)",
		args...)
	if err != nil {
		return nil, nil, nil, err
	}
	msgIDs := make([]int64, len(links))
	for i, l := range links {
		msgIDs[i] = mustInt(l, "message_id")
	}
	answered, err := answeredMessageIDsOnConn(ctx, c, msgIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	urgentChans := []int64{}
	seenChan := map[int64]bool{}
	for _, l := range links {
		if rowString(l, "urgence") == "immediate" && !answered[mustInt(l, "message_id")] {
			cid := mustInt(l, "canal_id")
			if !seenChan[cid] {
				seenChan[cid] = true
				urgentChans = append(urgentChans, cid)
			}
		}
	}
	openChans, err := openChannelsOnConn(ctx, c, in, urgentChans)
	if err != nil {
		return nil, nil, nil, err
	}
	return links, answered, openChans, nil
}

func countResignLinks(wakeupID int64, links []map[string]any,
	answered, openChans map[int64]bool) (int, bool) {
	newCount := 0
	urgentOpen := false
	for _, l := range links {
		if mustInt(l, "reveil_id") != wakeupID || answered[mustInt(l, "message_id")] {
			continue
		}
		newCount++
		if rowString(l, "urgence") == "immediate" && openChans[mustInt(l, "canal_id")] {
			urgentOpen = true
		}
	}
	return newCount, urgentOpen
}

// SignalWakeups delivers wake-up notifications AFTER the pass transaction has committed (`_signer`)
// and records each delivery result in its own short transaction.
func (d *DB) SignalWakeups(ctx context.Context, notifier core.WakeupNotifier,
	toSignal []WakeupSignal, tr *core.Translator, nowFn func() string) ([]SignalOutcome, error) {
	if notifier == nil || len(toSignal) == 0 {
		return []SignalOutcome{}, nil
	}
	if tr == nil {
		tr = defaultPassTranslator()
	}
	if nowFn == nil {
		nowFn = d.nowISO
	}
	outcomes := make([]SignalOutcome, 0, len(toSignal))
	for _, sig := range toSignal {
		line := core.WakeupSignalLine(sig.ID, sig.Reason, tr)
		ok, detail, err := notifier.Wake(ctx, line)
		if err != nil {
			ok = false
			detail = fmt.Sprintf("error: %s", err.Error())
		}
		detail = core.TruncateRunesPrefix(strings.TrimSpace(detail), core.NotifyDetailMaxRunes)
		nowISO := nowFn()
		notifyOK := int64(0)
		signAfter := "0"
		if ok {
			notifyOK = 1
			signAfter = "1"
		}
		if txErr := d.tx(ctx, func(c *sql.Conn) error {
			if _, uerr := d.updateOnConn(ctx, c, "reveil", sig.ID, "code", 0,
				Field{Name: "notify_ok", Value: notifyOK},
				Field{Name: "notify_detail", Value: detail},
			); uerr != nil {
				return uerr
			}
			_, ierr := d.insertOnConn(ctx, c, "historique", "code", 0, false,
				Field{Name: "table_nom", Value: "reveil"}, Field{Name: "ligne_id", Value: sig.ID},
				Field{Name: "champ", Value: "signe"}, Field{Name: "avant", Value: nil},
				Field{Name: "apres", Value: signAfter}, Field{Name: "par", Value: "code"},
				Field{Name: "le", Value: nowISO},
			)
			return ierr
		}); txErr != nil {
			return outcomes, txErr
		}
		outcomes = append(outcomes, SignalOutcome{WakeupID: sig.ID, OK: ok})
	}
	return outcomes, nil
}
