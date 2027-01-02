//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type WakeupReportLine struct {
	WakeupID       int64
	Reason         string
	Detail         string
	Messages       int
	MergedIntoOpen bool
	SignalStatus   string
}

// Counts and timestamps only.
type PostponedSummary struct {
	ChannelID      int64
	Messages       int
	PostponedAt    string
	LastReceivedAt string
}

type SignalOutcome struct {
	WakeupID int64
	OK       bool
}

// Notified only after the pass transaction commits.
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
			if err := postponeMessageOnConn(ctx, c, m, p.PostponedAt); err != nil {
				return nil, err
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

type wakeupEmission struct {
	Now, Family, Point string
	PointFamily        string // "" means Family
	PassID             int64
	Sign               bool
	ReadingIDs         []int64
}

// The groups to read of a checkpoint are recorded once, however many paths: they were shown at one
// checkpoint.
func (d *DB) emitWakeupPathsOnConn(ctx context.Context, c *sql.Conn, paths []core.WakeupPathPlan,
	open map[int64]pathOpenWakeups, em wakeupEmission, tr *core.Translator) (emitPlanOutcome, error) {
	out := emitPlanOutcome{Lines: []WakeupReportLine{}}
	recorded := map[int64]bool{}
	for _, path := range paths {
		of := em
		if path.Counts != nil {
			of.ReadingIDs = path.Counts.ReadingIDs
		}
		of.ReadingIDs = slices.DeleteFunc(slices.Clone(of.ReadingIDs), func(id int64) bool { return recorded[id] })
		if path.Point != "" {
			of.Point = path.Point
		}
		if path.OwnDay { // its point is told apart from the installation's, and records no group shown
			of.PointFamily, of.ReadingIDs = keyPointFamily(em.Family, path.KeyID), nil
		}
		emitted, err := d.emitWakeupPlanOnConn(ctx, c, path, open[path.KeyID], of, tr)
		if err != nil {
			return emitPlanOutcome{}, err
		}
		out.Lines = append(out.Lines, emitted.Lines...)
		out.ToSignal = append(out.ToSignal, emitted.ToSignal...)
		if slices.ContainsFunc(path.Wakeups, func(w core.PlannedWakeup) bool { return w.Reason == core.WakeupCheckpoint }) {
			for _, id := range of.ReadingIDs {
				recorded[id] = true
			}
		}
	}
	return out, nil
}

func (d *DB) emitWakeupPlanOnConn(ctx context.Context, c *sql.Conn, path core.WakeupPathPlan,
	open pathOpenWakeups, em wakeupEmission, tr *core.Translator) (emitPlanOutcome, error) {
	plan, openWakeup := path.Wakeups, open.any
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
		rid, merged, created, err := d.upsertOneWakeupOnConn(ctx, c, item, path.KeyID, open.owner,
			&targetID, &firstCreatedID, &mergedOwnerID, em.Now, em.Family, tr)
		if err != nil {
			return emitPlanOutcome{}, err
		}
		if created {
			creations = append(creations, WakeupSignal{ID: rid, Reason: item.Reason})
		}
		if err := d.linkWakeupMessagesAndPointOnConn(ctx, c, rid, item, em); err != nil {
			return emitPlanOutcome{}, err
		}
		if merged && len(item.MessageIDs) != 0 && em.Family != "ombre" {
			if err := d.refreshWakeupDetailOnConn(ctx, c, rid, item.Reason, tr); err != nil {
				return emitPlanOutcome{}, err
			}
		}
		lines = append(lines, WakeupReportLine{
			WakeupID:       rid,
			Reason:         item.Reason,
			Detail:         item.Detail,
			Messages:       len(item.MessageIDs),
			MergedIntoOpen: merged,
		})
	}
	if !em.Sign {
		key := "msg.collecte.sign_no_dry_run"
		if em.Family == "ombre" {
			key = "msg.collecte.sign_no_shadow"
		}
		label := tr.T(key)
		for i := range lines {
			lines[i].SignalStatus = label
		}
		return emitPlanOutcome{Lines: lines}, nil
	}
	toSignal, statuses, err := d.selectSignalsForPlanOnConn(ctx, c, ordered, creations,
		openWakeup, mergedOwnerID, em.Now, tr)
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

func (d *DB) upsertOneWakeupOnConn(ctx context.Context, c *sql.Conn, item core.PlannedWakeup, keyID int64,
	openOwner *openWakeupRow, targetID, firstCreatedID, mergedOwnerID **int64,
	nowISO, family string, tr *core.Translator) (int64, bool, bool, error) {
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
		rid, err := d.insertWakeupOnConn(ctx, c, keyID, core.WakeupOwner, detail, nowISO)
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
		rid, err := d.insertWakeupOnConn(ctx, c, keyID, item.Reason, detail, nowISO)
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
	switch {
	case family == "ombre":
	case item.Reason == core.WakeupCheckpoint: // named even in a wake-up opened before this pass (visum#924)
		if err := d.joinCheckpointDetailOnConn(ctx, c, rid, item.Detail, tr); err != nil {
			return 0, false, false, err
		}
	case *firstCreatedID != nil:
		if err := d.appendWakeupDetailOnConn(ctx, c, rid, item.Detail); err != nil {
			return 0, false, false, err
		}
	}
	return rid, merged, false, nil
}

func (d *DB) refreshWakeupDetailOnConn(ctx context.Context, c *sql.Conn, id int64, joining string, tr *core.Translator) error {
	row, err := oneRow(ctx, c, "SELECT r.motif, r.detail, COUNT(*) AS messages, COUNT(DISTINCT m.canal_id) AS channels "+
		"FROM reveil r JOIN reveil_message rm ON rm.reveil_id=r.id JOIN message m ON m.id=rm.message_id "+
		"WHERE r.id=? AND "+unsealedMessageCondition("m")+" GROUP BY r.id", id)
	if err != nil || row == nil {
		return err
	}
	previous := rowString(row, "detail")
	detail := core.RefreshWakeupDetail(previous, rowString(row, "motif"), joining,
		rowIntValue(row, "messages"), rowIntValue(row, "channels"), tr)
	if previous == detail {
		return nil
	}
	_, err = d.updateOnConn(ctx, c, "reveil", id, "code", 0, Field{Name: "detail", Value: detail})
	return err
}

func (d *DB) joinCheckpointDetailOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, checkpoint string,
	tr *core.Translator) error {
	row, err := oneRow(ctx, c, "SELECT detail FROM reveil WHERE id=?", wakeupID)
	if err != nil || row == nil {
		return err
	}
	_, err = d.updateOnConn(ctx, c, "reveil", wakeupID, "code", 0,
		Field{Name: "detail", Value: core.JoinCheckpointDetail(rowString(row, "detail"), checkpoint, tr)})
	return err
}

func (d *DB) insertWakeupOnConn(ctx context.Context, c *sql.Conn, keyID int64, reason, detail, nowISO string) (int64, error) {
	fields := []Field{
		{Name: "le", Value: nowISO}, {Name: "agent", Value: "assistant"},
		{Name: "motif", Value: reason}, {Name: "detail", Value: detail},
	}
	if keyID != core.MainWakeupKey {
		fields = append(fields, Field{Name: "client_key_id", Value: keyID})
	}
	return d.insertOnConn(ctx, c, "reveil", "code", 0, false, fields...)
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
	item core.PlannedWakeup, em wakeupEmission) error {
	nowISO, family, point, readingIDs := em.Now, orFamily(em.PointFamily, em.Family), em.Point, em.ReadingIDs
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
	// the pass that told it: what arrives after is new at the next checkpoint (visum#926)
	if _, err := d.insertOnConn(ctx, c, "historique", "code", 0, false,
		Field{Name: "table_nom", Value: "passe"}, Field{Name: "ligne_id", Value: em.PassID},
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

func selectResignsOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, keyID int64,
	alreadySignaled map[int64]bool, tr *core.Translator) ([]WakeupReportLine, []WakeupSignal, error) {
	since := core.ToUTCISO(in.NowTime.Add(-time.Duration(core.ResignWindowDays) * 24 * time.Hour))
	fam := wakeupFamilyFilter(in.Family)
	rows, err := rowMap(ctx, c,
		"SELECT r.id, r.motif, r.le, r.notify_ok, "+
			"(SELECT COUNT(*) FROM historique h WHERE h.table_nom='reveil' AND h.ligne_id=r.id "+
			"AND h.champ='signe' AND h.apres='1') AS reussites "+
			"FROM reveil r WHERE r.pris_en_compte_le IS NULL AND r.suite IS NULL AND r.le>=? AND "+fam+
			" AND "+in.Paths.owns("r", keyID)+" ORDER BY r.id",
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
	currentIDs, err := currentCheckpointAndHealthIDsOnConn(ctx, c, in, keyID)
	if err != nil {
		return nil, nil, err
	}
	links, answered, openChans, err := resignLinksContextOnConn(ctx, c, in, keyID, ids)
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

func currentCheckpointAndHealthIDsOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput,
	keyID int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	cp, err := oneRow(ctx, c,
		"SELECT MAX(h.ligne_id) AS n FROM historique h JOIN reveil r ON r.id=h.ligne_id "+
			"WHERE h.table_nom='reveil' AND h.champ='point' AND h.avant=? AND "+in.Paths.owns("r", keyID), in.Family)
	if err != nil {
		return nil, err
	}
	if id := intPtr(cp, "n"); id != nil {
		out[*id] = true
	}
	hp, err := oneRow(ctx, c,
		"SELECT MAX(r.id) AS n FROM reveil r WHERE r.motif='sante' AND "+wakeupFamilyFilter(in.Family)+
			" AND "+in.Paths.owns("r", keyID))
	if err != nil {
		return nil, err
	}
	if id := intPtr(hp, "n"); id != nil {
		out[*id] = true
	}
	return out, nil
}

func resignLinksContextOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, keyID int64,
	wakeupIDs []int64) ([]map[string]any, map[int64]bool, map[int64]bool, error) {
	if len(wakeupIDs) == 0 {
		return nil, map[int64]bool{}, map[int64]bool{}, nil
	}
	cands, err := rowMap(ctx, c, resignCandidateLinksSQL(len(wakeupIDs)), int64Args(wakeupIDs)...)
	if err != nil || len(cands) == 0 {
		return cands, map[int64]bool{}, map[int64]bool{}, err
	}
	minRID, candMsgIDs := mustInt(cands[0], "reveil_id"), make([]int64, len(cands))
	for i, l := range cands {
		minRID = min(minRID, mustInt(l, "reveil_id"))
		candMsgIDs[i] = mustInt(l, "message_id")
	}
	later, err := resignLaterMaxWakeupsOnConn(ctx, c, minRID, in.Paths.owns("r", keyID), candMsgIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	links, msgIDs := make([]map[string]any, 0, len(cands)), make([]int64, 0, len(cands))
	for _, l := range cands {
		mid := mustInt(l, "message_id")
		if later[mid] > mustInt(l, "reveil_id") {
			continue
		}
		links, msgIDs = append(links, l), append(msgIDs, mid)
	}
	if len(links) == 0 {
		return links, map[int64]bool{}, map[int64]bool{}, nil
	}
	answered, err := answeredMessageIDsOnConn(ctx, c, msgIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	urgentChans, seenChan := []int64{}, map[int64]bool{}
	for _, l := range links {
		if rowString(l, "urgence") == "immediate" && !answered[mustInt(l, "message_id")] {
			if cid := mustInt(l, "canal_id"); !seenChan[cid] {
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
