//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func checkpointsForPassOnConn(ctx context.Context, c *sql.Conn,
	in wakeupContextInput) ([]string, []string, string, error) {
	emitted, err := emittedCheckpointsTodayOnConn(ctx, c, in.NowTime, in.Zone, in.Family)
	if err != nil {
		return nil, nil, "", err
	}
	examined, err := examinedCheckpointsTodayOnConn(ctx, c, in.NowTime, in.Zone, in.Family)
	if err != nil {
		return nil, nil, "", err
	}
	done := append(append([]string{}, emitted...), examined...)
	point := core.CheckpointToEmit(in.NowTime, in.Zone, in.PassSchedule, done)
	return emitted, examined, point, nil
}

func emittedCheckpointsTodayOnConn(ctx context.Context, c *sql.Conn, now time.Time,
	loc *time.Location, family string) ([]string, error) {
	today := core.LocalDay(now, loc)
	rows, err := rowMap(ctx, c,
		"SELECT apres, le FROM historique WHERE table_nom='reveil' AND champ='point' AND avant=?", family)
	if err != nil {
		return nil, err
	}
	return filterHistoryToday(rows, today, loc), nil
}

func examinedCheckpointsTodayOnConn(ctx context.Context, c *sql.Conn, now time.Time,
	loc *time.Location, family string) ([]string, error) {
	today := core.LocalDay(now, loc)
	since := core.ToUTCISO(now.Add(-24 * time.Hour))
	rows, err := rowMap(ctx, c,
		"SELECT apres, le FROM historique WHERE table_nom='passe' AND champ='point' AND avant=? AND le>=?",
		family, since)
	if err != nil {
		return nil, err
	}
	return filterHistoryToday(rows, today, loc), nil
}

func filterHistoryToday(rows []map[string]any, today string, loc *time.Location) []string {
	out := []string{}
	for _, r := range rows {
		at, err := core.ParseUTC(rowString(r, "le"))
		if err != nil {
			continue
		}
		if core.LocalDay(at, loc) == today {
			out = append(out, rowString(r, "apres"))
		}
	}
	return out
}

func passScheduleAndWindowOnConn(ctx context.Context, c *sql.Conn, accountID *int64,
	schedules *core.ScheduleTable, spaces map[string]core.Espace, defWin accountWindow) (core.Schedule, accountWindow, error) {
	defSched := core.DefaultSchedule()
	if schedules != nil {
		defSched = schedules.ResolveSchedule("", "")
	}
	if accountID == nil || *accountID <= 0 {
		return defSched, defWin, nil
	}
	row, err := oneRow(ctx, c,
		"SELECT c.slug, e.slug AS espace FROM compte c LEFT JOIN espace e ON e.id=c.espace_id WHERE c.id=?", *accountID)
	if err != nil || row == nil {
		return defSched, defWin, err
	}
	acctSlug, spaceSlug := rowString(row, "slug"), rowString(row, "espace")
	sched := defSched
	if schedules != nil {
		sched = schedules.ResolveSchedule(acctSlug, spaceSlug)
	}
	win := defWin
	if sp, ok := spaces[spaceSlug]; ok {
		if sp.HourStart != nil {
			win.StartHour = *sp.HourStart
		}
		if sp.HourEnd != nil {
			win.EndHour = *sp.HourEnd
		}
		if sp.WeekdaysOnly != nil {
			win.WeekdaysOnly = *sp.WeekdaysOnly
		}
	}
	return sched, win, nil
}

func openChannelsOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput,
	channelIDs []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	openByAccount := map[int64]bool{}
	for _, cid := range channelIDs {
		row, err := oneRow(ctx, c, "SELECT compte_id FROM canal WHERE id=?", cid)
		if err != nil {
			return nil, err
		}
		var acctPtr *int64
		if row != nil {
			acctPtr = intPtr(row, "compte_id")
		}
		if acctPtr == nil {
			acctPtr = in.AccountID
		}
		acctKey := int64(0)
		if acctPtr != nil {
			acctKey = *acctPtr
		}
		open, cached := openByAccount[acctKey]
		if !cached {
			_, win, werr := passScheduleAndWindowOnConn(ctx, c, acctPtr, in.Schedules, in.SpacesBySlug, in.DefaultWindow)
			if werr != nil {
				return nil, werr
			}
			open = core.InWindow(in.NowTime, in.Zone, win.StartHour, win.EndHour, win.WeekdaysOnly)
			openByAccount[acctKey] = open
		}
		if open {
			out[cid] = true
		}
	}
	return out, nil
}

func (d *DB) populateCheckpointBacklogOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput,
	point string, emitted, examined []string, state *core.WakeupState) ([]int64, error) {
	if !in.CheckpointOpen || point == "" || containsString(emitted, point) {
		return nil, nil
	}
	claims, err := in.Paths.claimsOnConn(ctx, c)
	if err != nil {
		return nil, err
	}
	window, err := checkpointWindowOnConn(ctx, c, in, in.Family, point)
	if err != nil {
		return nil, err
	}
	back, err := silentForClaimantsOnConn(ctx, c, claims)
	if err != nil {
		return nil, err
	}
	backlog, readingIDs, err := pointBacklogOnConn(ctx, c, core.MainWakeupKey, in, point, keptByClaims(core.MainWakeupKey, claims), back, window)
	if err != nil {
		return nil, err
	}
	state.Backlog = backlog
	if !containsString(examined, point) {
		if _, err := d.insertOnConn(ctx, c, "historique", "code", 0, false,
			Field{Name: "table_nom", Value: "passe"},
			Field{Name: "ligne_id", Value: in.PassID},
			Field{Name: "champ", Value: "point"},
			Field{Name: "avant", Value: in.Family},
			Field{Name: "apres", Value: point},
			Field{Name: "par", Value: "code"},
			Field{Name: "le", Value: in.Now},
		); err != nil {
			return nil, err
		}
	}
	return readingIDs, nil
}

func pointBacklogOnConn(ctx context.Context, c *sql.Conn, keyID int64, in wakeupContextInput, point string,
	keep func(*int64) bool, back map[int64]bool, window *checkpointWindow) (core.CheckpointBacklog, []int64, error) {
	var none core.CheckpointBacklog
	days, _, _, err := ingestSettingsOnConn(ctx, c)
	if err != nil {
		return none, nil, err
	}
	allPairs, err := triageReadOnConn(ctx, c, keyID, days, triageOpenWhere("m"), triageOpenWhere("o"), &knownPeople{})
	if err != nil {
		return none, nil, err
	}
	accountSchedules, err := accountSchedulesOnConn(ctx, c, in.Schedules)
	if err != nil {
		return none, nil, err
	}
	meta := make([]core.CheckpointPairMeta, len(allPairs))
	for i, p := range allPairs {
		meta[i] = core.CheckpointPairMeta{AccountID: p.Message.AccountID, ChannelAccountID: p.Message.ChannelAccount}
	}
	defSched := core.DefaultSchedule()
	if in.Schedules != nil {
		defSched = in.Schedules.ResolveSchedule("", "")
	}
	keptIdx := core.FilterIndicesForCheckpoint(meta, point, in.NowTime, in.Zone, accountSchedules, defSched)
	filtered := make([]TriagePair, 0, len(keptIdx))
	for _, idx := range keptIdx {
		if keep == nil || keep(allPairs[idx].Message.ChannelID) || back[allPairs[idx].Message.ID] {
			filtered = append(filtered, allPairs[idx])
		}
	}
	backlog, err := computeCheckpointBacklogOnConn(ctx, c, in, point, filtered, keep)
	if err != nil {
		return none, nil, err
	}
	if backlog.New, err = window.newsOnConn(ctx, c, in, filtered, keep, backlog); err != nil {
		return none, nil, err
	}
	readingIDs, err := readingIDsToShowOnConn(ctx, c, filtered)
	return backlog, readingIDs, err
}

func accountSchedulesOnConn(ctx context.Context, c *sql.Conn, table *core.ScheduleTable) (map[int64]core.Schedule, error) {
	rows, err := rowMap(ctx, c,
		"SELECT c.id, c.slug, e.slug AS espace FROM compte c LEFT JOIN espace e ON e.id=c.espace_id")
	if err != nil {
		return nil, err
	}
	out := make(map[int64]core.Schedule, len(rows))
	for _, r := range rows {
		id := mustInt(r, "id")
		if table != nil {
			out[id] = table.ResolveSchedule(rowString(r, "slug"), rowString(r, "espace"))
		} else {
			out[id] = core.DefaultSchedule()
		}
	}
	return out, nil
}

func computeCheckpointBacklogOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput,
	point string, pairs []TriagePair,
	keep func(channel *int64) bool) (core.CheckpointBacklog, error) {
	notUrgent, err := checkpointNotUrgentCountOnConn(ctx, c, in.Family, pairs)
	if err != nil {
		return core.CheckpointBacklog{}, err
	}
	dueFU, err := checkpointFollowUpsDueOnConn(ctx, c, in.Now, keep, nil)
	if err != nil {
		return core.CheckpointBacklog{}, err
	}
	suites, err := checkpointNextStepsOnConn(ctx, c, in, keep, nil)
	if err != nil {
		return core.CheckpointBacklog{}, err
	}
	dueCases, err := checkpointCasesDueOnConn(ctx, c, in.Now, keep)
	if err != nil {
		return core.CheckpointBacklog{}, err
	}
	propRow, err := oneRow(ctx, c, "SELECT COUNT(*) AS n FROM mandat WHERE etat='propose'")
	if err != nil {
		return core.CheckpointBacklog{}, err
	}
	reports, err := checkpointReportsCountOnConn(ctx, c, in, point)
	if err != nil {
		return core.CheckpointBacklog{}, err
	}
	return core.CheckpointBacklog{
		NotUrgent:        notUrgent,
		FollowUpsDue:     dueFU,
		NextSteps:        suites,
		CasesDue:         dueCases,
		ProposedMandates: rowIntValue(propRow, "n"),
		Reports:          reports,
	}, nil
}

func scanInt64SetOnConn(ctx context.Context, c *sql.Conn, out map[int64]bool, query string, args ...any) error {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		out[id] = true
	}
	if err := rows.Close(); err != nil {
		return err
	}
	return rows.Err()
}

func scanInt64NullStringsOnConn(ctx context.Context, c *sql.Conn, out map[int64]string, query string, args ...any) error {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var val sql.NullString
		if err := rows.Scan(&id, &val); err != nil {
			_ = rows.Close()
			return err
		}
		if val.Valid {
			out[id] = val.String
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	return rows.Err()
}

func scanInt64PairMaxOnConn(ctx context.Context, c *sql.Conn, out map[int64]int64, query string, args ...any) error {
	rows, err := c.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var k, v int64
		if err := rows.Scan(&k, &v); err != nil {
			_ = rows.Close()
			return err
		}
		if v > out[k] {
			out[k] = v
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	return rows.Err()
}

func checkpointSignaledIDsSQL(family string, n int) string {
	return "SELECT DISTINCT rm.message_id FROM reveil_message rm CROSS JOIN reveil r ON r.id=rm.reveil_id " +
		"WHERE rm.message_id IN (" + placeHolders(n) + ") AND r.motif<>'point' AND " + wakeupDeliveredFilter(family)
}

func checkpointSignaledIDsOnConn(ctx context.Context, c *sql.Conn, family string, waitingIDs []int64) (map[int64]bool, error) {
	signaled := map[int64]bool{}
	for _, chunk := range core.ChunkSlice(waitingIDs, 500) {
		if err := scanInt64SetOnConn(ctx, c, signaled, checkpointSignaledIDsSQL(family, len(chunk)), int64Args(chunk)...); err != nil {
			return nil, err
		}
	}
	return signaled, nil
}

func resignCandidateLinksSQL(n int) string {
	return "SELECT rm.reveil_id, rm.message_id, m.urgence, m.canal_id FROM reveil_message rm " +
		"CROSS JOIN message m ON m.id=rm.message_id " +
		"WHERE rm.reveil_id IN (" + placeHolders(n) + ") AND m.statut='nouveau'"
}

func resignLaterMaxWakeupSQL(owns string, n int) string {
	return "SELECT x.message_id, MAX(x.reveil_id) FROM reveil r " +
		"CROSS JOIN reveil_message x ON x.reveil_id=r.id " +
		"WHERE r.id>? AND " + owns + " AND +x.message_id IN (" + placeHolders(n) + ") GROUP BY x.message_id"
}

func resignLaterMaxWakeupsOnConn(ctx context.Context, c *sql.Conn, minWakeupID int64, owns string,
	msgIDs []int64) (map[int64]int64, error) {
	later := map[int64]int64{}
	for _, chunk := range core.ChunkSlice(uniqueInt64s(msgIDs), 500) {
		args := append([]any{minWakeupID}, int64Args(chunk)...)
		if err := scanInt64PairMaxOnConn(ctx, c, later, resignLaterMaxWakeupSQL(owns, len(chunk)), args...); err != nil {
			return nil, err
		}
	}
	return later, nil
}

func paceLastWakeupsSQL(family, owns string, n int) string {
	return "SELECT m.canal_id, MAX(r.le) AS le FROM reveil r " +
		"CROSS JOIN reveil_message rm ON rm.reveil_id=r.id " +
		"CROSS JOIN message m ON m.id=rm.message_id " +
		"WHERE " + wakeupFamilyFilter(family) + " AND " + wakeupDeliveredFilter(family) + " AND " + owns +
		" AND +rm.message_id IN (SELECT id FROM message WHERE canal_id IN (" + placeHolders(n) + ")) " +
		"GROUP BY m.canal_id"
}

func paceLastWakeupsOnConn(ctx context.Context, c *sql.Conn, family, owns string,
	channelIDs []int64) (map[int64]string, error) {
	lastByChan := map[int64]string{}
	for _, chunk := range core.ChunkSlice(channelIDs, 500) {
		if err := scanInt64NullStringsOnConn(ctx, c, lastByChan, paceLastWakeupsSQL(family, owns, len(chunk)), int64Args(chunk)...); err != nil {
			return nil, err
		}
	}
	return lastByChan, nil
}

func checkpointNotUrgentCountOnConn(ctx context.Context, c *sql.Conn, family string, pairs []TriagePair) (int64, error) {
	entries := make([]core.TriageStateEntry, 0, len(pairs))
	waiting := []int64{}
	seen := map[int64]bool{}
	for _, p := range pairs {
		entries = append(entries, core.TriageStateEntry{MessageID: p.Message.ID, State: p.State.State})
		if slices.Contains(core.TriageWaitingStates, p.State.State) && !seen[p.Message.ID] {
			seen[p.Message.ID] = true
			waiting = append(waiting, p.Message.ID)
		}
	}
	if len(waiting) == 0 {
		return 0, nil
	}
	signaled, err := checkpointSignaledIDsOnConn(ctx, c, family, waiting)
	if err != nil {
		return 0, err
	}
	return core.PendingCheckpointCount(entries, signaled), nil
}

func checkpointFollowUpsDueSQL() string {
	return "SELECT m.id, m.canal_id, m.statut, m.echeance_relance, COALESCE(d.ne_jamais_relancer,0) AS ne_jamais_relancer " +
		"FROM message m LEFT JOIN main.dossier d ON d.id=m.dossier_id " +
		"WHERE m.echeance_relance IS NOT NULL AND m.statut IN ('nouveau','a_lire','a_repondre','propose') AND " +
		unsealedMessageCondition("m")
}

func checkpointFollowUpsDueOnConn(ctx context.Context, c *sql.Conn, nowISO string,
	keep func(*int64) bool, window *checkpointWindow) (int64, error) {
	fuRows, err := rowMap(ctx, c, checkpointFollowUpsDueSQL())
	if err != nil {
		return 0, err
	}
	fuRows = slices.DeleteFunc(keptRows(fuRows, keep), func(r map[string]any) bool {
		return !window.holds(rowString(r, "echeance_relance"))
	})
	fuMsgs := make([]core.FollowUpMessage, len(fuRows))
	for i, r := range fuRows {
		fuMsgs[i] = core.FollowUpMessage{
			ID: mustInt(r, "id"), Status: rowString(r, "statut"),
			DueAt: rowString(r, "echeance_relance"), NeverChase: rowBool(r, "ne_jamais_relancer"),
		}
	}
	dueFU, err := core.DueFollowUps(fuMsgs, nowISO)
	if err != nil {
		return 0, err
	}
	return int64(len(dueFU)), nil
}

func checkpointCaseChannelsSQL(n int) string {
	return "SELECT DISTINCT m.dossier_id, m.canal_id FROM message m WHERE " +
		"m.dossier_id IS NOT NULL AND m.dossier_id IN (" + placeHolders(n) + ") AND " +
		unsealedMessageCondition("m")
}

func checkpointCaseChannelsOnConn(ctx context.Context, c *sql.Conn, caseIDs []int64) ([]map[string]any, error) {
	held := []map[string]any{}
	for _, chunk := range core.ChunkSlice(caseIDs, 500) {
		rows, err := rowMap(ctx, c, checkpointCaseChannelsSQL(len(chunk)), int64Args(chunk)...)
		if err != nil {
			return nil, err
		}
		held = append(held, rows...)
	}
	return held, nil
}

// A nil keep counts every case due.
func checkpointCasesDueOnConn(ctx context.Context, c *sql.Conn, nowISO string, keep func(*int64) bool) (int64, error) {
	caseRows, err := rowMap(ctx, c,
		"SELECT id, etat, echeance FROM dossier WHERE etat='attente_titulaire' AND echeance IS NOT NULL")
	if err != nil || len(caseRows) == 0 {
		return 0, err
	}
	if keep != nil {
		caseIDs := make([]int64, 0, len(caseRows))
		for _, row := range caseRows {
			caseIDs = append(caseIDs, mustInt(row, "id"))
		}
		held, err := checkpointCaseChannelsOnConn(ctx, c, caseIDs)
		if err != nil {
			return 0, err
		}
		// a case with no message has no conversation: keep says who counts it
		holds, cases := map[int64]bool{}, map[int64]bool{}
		for _, row := range held {
			holds[mustInt(row, "dossier_id")] = true
		}
		for _, row := range keptRows(held, keep) {
			cases[mustInt(row, "dossier_id")] = true
		}
		caseRows = slices.DeleteFunc(caseRows, func(r map[string]any) bool {
			id := mustInt(r, "id")
			return !cases[id] && (holds[id] || !keep(nil))
		})
	}
	cases := make([]core.CaseRow, len(caseRows))
	for i, r := range caseRows {
		cases[i] = core.CaseRow{ID: mustInt(r, "id"), State: rowString(r, "etat"), Deadline: rowString(r, "echeance")}
	}
	return int64(len(core.DueWaitingOwnerCases(cases, nowISO))), nil
}

func checkpointReportsCountOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, point string) (int64, error) {
	phase := "adoption"
	if pVal, perr := settingOnConn(ctx, c, "phase"); perr == nil && pVal != nil && strings.TrimSpace(valueText(pVal)) != "" {
		phase = strings.TrimSpace(valueText(pVal))
	}
	cr := core.PhaseReportsFor(phase, core.SupervisionPerPhase)
	weeklyDue := cr.Weekly && core.IsWeeklyMoment("weekly_report", point, in.NowTime, in.Zone, in.PassSchedule)
	if !cr.Daily && !weeklyDue {
		return 0, nil
	}
	repList, err := autoReports(ctx, c, in.Zone, nil, nil)
	if err != nil {
		return 0, err
	}
	return int64(len(repList)), nil
}

// A nil keep keeps every row.
func keptRows(rows []map[string]any, keep func(*int64) bool) []map[string]any {
	if keep == nil {
		return rows
	}
	return slices.DeleteFunc(rows, func(r map[string]any) bool { return !keep(intPtr(r, "canal_id")) })
}

func countFilteredSuites(suites []dueSuiteRow, keep func(*int64) bool, window *checkpointWindow) int64 {
	var n int64
	for _, suite := range suites {
		if (keep == nil || keep(suite.channel)) && window.holds(suite.dueISO) {
			n++
		}
	}
	return n
}

func checkpointNextStepsOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput,
	keep func(*int64) bool, window *checkpointWindow) (int64, error) {
	suites, err := dueSuiteRows(ctx, c, in.Now, in.Zone, defaultPassTranslator(), nil)
	if err != nil || len(suites) == 0 {
		return 0, err
	}
	return countFilteredSuites(suites, keep, window), nil
}

func readingIDsToShowOnConn(ctx context.Context, c *sql.Conn, pairs []TriagePair) ([]int64, error) {
	summary, err := readingSummaryOnConn(ctx, c, pairs)
	if err != nil {
		return nil, err
	}
	return core.ReadingShownIDs(summary), nil
}

func defaultPassTranslator() *core.Translator {
	tr, err := core.NewTranslator(core.DefaultLanguage)
	if err != nil {
		return &core.Translator{}
	}
	return tr
}
