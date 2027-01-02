//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type PassWakeupOptions struct {
	Now                string
	Zone               *time.Location
	Family             string // "reel" or "ombre"
	DryRun             bool
	PassID             int64
	PassKind           string
	PassLabel          string
	AccountID          *int64
	WindowStartHour    int
	WindowEndHour      int
	WindowWeekdaysOnly bool
	SpacesBySlug       map[string]core.Espace
	Schedules          *core.ScheduleTable
	Rights             *core.ConnectorRights
	NewMessages        []core.WakeupMessage
	Translator         *core.Translator
}

// PendingSignals are delivered only after the pass transaction commits (DB.SignalWakeups).
type PassWakeupOutcome struct {
	Wakeups        []WakeupReportLine
	Postponed      []PostponedSummary
	PendingSignals []WakeupSignal
}

type openWakeupRow struct {
	ID     int64
	Reason string
}

type accountWindow struct {
	StartHour    int
	EndHour      int
	WeekdaysOnly bool
}

type wakeupContextInput struct {
	Now            string
	NowTime        time.Time
	Zone           *time.Location
	Family         string
	PassID         int64
	PassKind       string
	PassLabel      string
	AccountID      *int64
	DefaultWindow  accountWindow
	SpacesBySlug   map[string]core.Espace
	Schedules      *core.ScheduleTable
	Rights         *core.ConnectorRights
	NewMessages    []core.WakeupMessage
	InWindow       bool
	CheckpointOpen bool
	PassSchedule   core.Schedule
	Paths          wakeupPathSet
}

type builtWakeupInput struct {
	State          core.WakeupState
	Open           pathOpenWakeups // of the main path
	RepeatedAlerts []RepeatedWarningAlert
	ReadingIDs     []int64
	Held           []core.WakeupMessage
}

// Caller delivers outcome.PendingSignals strictly after commit via DB.SignalWakeups.
func (d *DB) PlanAndEmitPassWakeups(ctx context.Context, opts PassWakeupOptions) (PassWakeupOutcome, error) {
	if opts.Now == "" {
		opts.Now = d.nowISO()
	}
	var out PassWakeupOutcome
	err := d.tx(ctx, func(c *sql.Conn) error {
		var perr error
		out, perr = d.planAndEmitPassWakeupsOnConn(ctx, c, opts)
		if perr != nil {
			return perr
		}
		if opts.DryRun {
			return errIngestDryRun
		}
		return nil
	})
	if errors.Is(err, errIngestDryRun) {
		return out, nil
	}
	return out, err
}

func (d *DB) planAndEmitPassWakeupsOnConn(ctx context.Context, c *sql.Conn,
	opts PassWakeupOptions) (PassWakeupOutcome, error) {
	tr := opts.Translator
	if tr == nil {
		tr = defaultPassTranslator()
	}
	nowTime, err := core.ParseUTC(opts.Now)
	if err != nil {
		return PassWakeupOutcome{}, fmt.Errorf("parse wake-up pass time: %w", err)
	}
	defWin := accountWindow{
		StartHour:    opts.WindowStartHour,
		EndHour:      opts.WindowEndHour,
		WeekdaysOnly: opts.WindowWeekdaysOnly,
	}
	if defWin.StartHour == 0 && defWin.EndHour == 0 {
		defWin.StartHour, defWin.EndHour = 7, 21
	}
	inWindow := core.InWindow(nowTime, opts.Zone, defWin.StartHour, defWin.EndHour, defWin.WeekdaysOnly)
	passSched, passWin, err := passScheduleAndWindowOnConn(ctx, c, opts.AccountID, opts.Schedules, opts.SpacesBySlug, defWin)
	if err != nil {
		return PassWakeupOutcome{}, err
	}
	checkpointOpen := core.InWindow(nowTime, opts.Zone, passWin.StartHour, passWin.EndHour, passWin.WeekdaysOnly)
	family := opts.Family
	if family != "ombre" {
		family = "reel"
	}
	wIn := wakeupContextInput{
		Now: opts.Now, NowTime: nowTime, Zone: opts.Zone, Family: family,
		PassID: opts.PassID, PassKind: opts.PassKind, PassLabel: opts.PassLabel, AccountID: opts.AccountID,
		DefaultWindow: defWin, SpacesBySlug: opts.SpacesBySlug, Schedules: opts.Schedules,
		Rights: opts.Rights, NewMessages: opts.NewMessages, InWindow: inWindow,
		CheckpointOpen: checkpointOpen, PassSchedule: passSched,
	}
	if wIn.Paths, err = wakeupPathsOnConn(ctx, c); err != nil {
		return PassWakeupOutcome{}, err
	}
	built, err := d.buildWakeupStateOnConn(ctx, c, wIn)
	if err != nil {
		return PassWakeupOutcome{}, err
	}
	plan, open, err := d.planPathsOnConn(ctx, c, wIn, built, tr)
	if err != nil {
		return PassWakeupOutcome{}, err
	}
	postponed, err := recordPostponedOnConn(ctx, c, plan.Postponed)
	if err != nil {
		return PassWakeupOutcome{}, err
	}
	if err := holdMessagesOnConn(ctx, c, built.Held, opts.Now); err != nil {
		return PassWakeupOutcome{}, err
	}
	sign := family == "reel" && !opts.DryRun
	emitted, err := d.emitWakeupPathsOnConn(ctx, c, plan.Paths, open, wakeupEmission{
		Now: opts.Now, Family: family, PassID: opts.PassID, Point: built.State.Checkpoint, Sign: sign, ReadingIDs: built.ReadingIDs}, tr)
	if err != nil {
		return PassWakeupOutcome{}, err
	}
	if err := d.recordRepeatedWarningHistoryOnConn(ctx, c, emitted.Lines, built.RepeatedAlerts, family, opts.Now); err != nil {
		return PassWakeupOutcome{}, err
	}
	if err := d.recordGapsToldOnConn(ctx, c, plan, emitted.Lines, built.RepeatedAlerts, opts.PassLabel, family, opts.Now); err != nil {
		return PassWakeupOutcome{}, err
	}
	lines, toSignal := emitted.Lines, emitted.ToSignal
	if sign {
		already := map[int64]bool{}
		for _, s := range toSignal {
			already[s.ID] = true
		}
		for _, keyID := range wIn.Paths.ids() {
			resignLines, resignSigs, rerr := selectResignsOnConn(ctx, c, wIn, keyID, already, tr)
			if rerr != nil {
				return PassWakeupOutcome{}, rerr
			}
			lines = append(lines, resignLines...)
			toSignal = append(toSignal, resignSigs...)
		}
	}
	if err := clearPostponedOnConn(ctx, c, plan.Done); err != nil {
		return PassWakeupOutcome{}, err
	}
	if err := d.showReportLinesOnConn(ctx, c, lines); err != nil {
		return PassWakeupOutcome{}, err
	}
	return PassWakeupOutcome{Wakeups: lines, Postponed: postponed, PendingSignals: toSignal}, nil
}

func wakeupFamilyFilter(family string) string {
	if family == "ombre" {
		return "COALESCE(detail,'')='ombre'"
	}
	return "COALESCE(detail,'')<>'ombre'"
}

func wakeupDeliveredFilter(family string) string {
	delivered := "(r.notify_ok=1 OR r.pris_en_compte_le IS NOT NULL)"
	if family == "ombre" {
		return "(" + delivered + " OR COALESCE(r.detail,'')='ombre')"
	}
	return delivered
}

func (d *DB) buildWakeupStateOnConn(ctx context.Context, c *sql.Conn,
	in wakeupContextInput) (builtWakeupInput, error) {
	statuses, err := recentPassErrorsOnConn(ctx, c, in.PassID, in.PassLabel, 10)
	if err != nil {
		return builtWakeupInput{}, err
	}
	var repeated []RepeatedWarningAlert
	if in.InWindow {
		repeated, err = repeatedWarningsToAlertOnConn(ctx, c, in.Family, in.PassLabel, in.PassID, statuses)
		if err != nil {
			return builtWakeupInput{}, err
		}
	}
	postponed, err := loadAndMarkPostponedOnConn(ctx, c)
	if err != nil {
		return builtWakeupInput{}, err
	}
	hidden, err := closedEventMessagesOnConn(ctx, c)
	if err != nil {
		return builtWakeupInput{}, err
	}
	news, held := core.SplitHiddenMessages(in.NewMessages, hidden)
	postponed, _ = core.SplitHiddenMessages(postponed, hidden)
	open, err := openWakeupsOfPathOnConn(ctx, c, in, core.MainWakeupKey)
	if err != nil {
		return builtWakeupInput{}, err
	}
	emitted, examined, point, err := checkpointsForPassOnConn(ctx, c, in)
	if err != nil {
		return builtWakeupInput{}, err
	}
	calmMin := quietMinutesOnConn(ctx, c)
	maxPostpone := max(core.MaxPostponeMinutes, 2*calmMin)
	state := core.WakeupState{
		Now: in.Now, Zone: in.Zone, NewMessages: news, PostponedMessages: postponed,
		OutsideHours: !in.InWindow, CalmMinutes: calmMin, MaxPostponeMinutes: maxPostpone,
		Checkpoint: point, CheckpointsDone: emitted, CheckpointOutsideHours: in.CheckpointOpen && !in.InWindow,
		OpenWakeupID: open.any.id(), OpenOwnerWakeupID: open.owner.id(),
	}
	// computed in every hour: a dead collection is told outside the working window too (core.healthWakeup decides)
	state.Health, err = healthStateOnConn(ctx, c, in, statuses, repeated)
	if err != nil {
		return builtWakeupInput{}, err
	}
	readingIDs, err := d.populateCheckpointBacklogOnConn(ctx, c, in, point, emitted, examined, &state)
	if err != nil {
		return builtWakeupInput{}, err
	}
	if err := populateWakeupConversationsOnConn(ctx, c, in, &state); err != nil {
		return builtWakeupInput{}, err
	}
	return builtWakeupInput{State: state, Open: open, RepeatedAlerts: repeated, ReadingIDs: readingIDs, Held: held}, nil
}

func loadAndMarkPostponedOnConn(ctx context.Context, c *sql.Conn) ([]core.WakeupMessage, error) {
	postponed, err := loadPostponedMessagesOnConn(ctx, c)
	if err != nil || len(postponed) == 0 {
		return postponed, err
	}
	ids := make([]int64, len(postponed))
	for i, m := range postponed {
		ids[i] = m.ID
	}
	answered, err := answeredMessageIDsOnConn(ctx, c, ids)
	if err != nil {
		return nil, err
	}
	core.MarkAnsweredWakeups(postponed, answered)
	return postponed, nil
}

func populateWakeupConversationsOnConn(ctx context.Context, c *sql.Conn,
	in wakeupContextInput, state *core.WakeupState) error {
	combined := append(append([]core.WakeupMessage{}, state.NewMessages...), state.PostponedMessages...)
	var err error
	owns := in.Paths.owns("r", core.MainWakeupKey)
	state.Bursts, err = burstsOnConn(ctx, c, combined, owns)
	if err != nil {
		return err
	}
	if !in.InWindow {
		state.OpenChannels, err = openChannelsOnConn(ctx, c, in, urgentChannelIDs(combined))
		if err != nil {
			return err
		}
	}
	state.ReactiveUntil, err = reactiveMapOnConn(ctx, c, in.Now)
	if err != nil {
		return err
	}
	state.Paces, err = pacesOnConn(ctx, c, in.Now, in.Family, combined, in.AccountID, owns)
	return err
}

func quietMinutesOnConn(ctx context.Context, c *sql.Conn) int {
	val, err := settingOnConn(ctx, c, core.SettingPrefix+"quiet_minutes")
	if err != nil || val == nil {
		return core.CalmMinutes
	}
	return parseQuietMinutes(valueText(val))
}

func parseQuietMinutes(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 {
		return core.CalmMinutes
	}
	return n
}

// An empty reason takes any reason.
func openWakeupOnConn(ctx context.Context, c *sql.Conn, now time.Time, family, reason, owns string) (*openWakeupRow, error) {
	cutoff := core.ToUTCISO(now.Truncate(time.Second).Add(-time.Duration(core.OpenWakeupMaxMinutes) * time.Minute))
	query := "SELECT id, motif FROM reveil WHERE pris_en_compte_le IS NULL AND " + wakeupFamilyFilter(family) +
		" AND le>=? AND " + owns
	args := []any{cutoff}
	if reason != "" {
		query = "SELECT id, motif FROM reveil WHERE motif=? AND pris_en_compte_le IS NULL AND " +
			wakeupFamilyFilter(family) + " AND le>=? AND " + owns
		args = []any{reason, cutoff}
	}
	row, err := oneRow(ctx, c, query+" ORDER BY id DESC LIMIT 1", args...)
	if err != nil || row == nil {
		return nil, err
	}
	return &openWakeupRow{ID: mustInt(row, "id"), Reason: rowString(row, "motif")}, nil
}

func loadPostponedMessagesOnConn(ctx context.Context, c *sql.Conn) ([]core.WakeupMessage, error) {
	rows, err := rowMap(ctx, c,
		"SELECT id, statut, de_titulaire, reveil_reporte_le, reveil_reporte_info FROM message "+
			"WHERE reveil_reporte_info IS NOT NULL "+
			"AND (statut IN ('nouveau','a_lire','a_repondre') OR de_titulaire=1 "+
			"OR (statut='clos' AND json_extract(reveil_reporte_info, '$.reagi_apres_envoi')=1)) "+
			"ORDER BY recu_le, id")
	if err != nil {
		return nil, err
	}
	out := make([]core.WakeupMessage, 0, len(rows))
	for _, r := range rows {
		msg, err := core.DecodePostponedMessage(rowString(r, "reveil_reporte_info"), mustInt(r, "id"), rowString(r, "reveil_reporte_le"))
		if err != nil {
			return nil, err
		}
		if rowString(r, "statut") == "clos" && !rowBool(r, "de_titulaire") && !msg.ReactedAfterSend {
			continue
		}
		out = append(out, msg)
	}
	return out, nil
}

func seenMessageIDsSQL(before bool, owns string, n int) string {
	cond := "r.pris_en_compte_le IS NOT NULL AND "
	if strings.HasPrefix(owns, "r.client_key_id=") {
		if before {
			cond += "r.id<? AND "
		}
		return "SELECT DISTINCT rm.message_id FROM reveil r CROSS JOIN reveil_message rm ON rm.reveil_id=r.id " +
			"WHERE " + cond + owns + " AND +rm.message_id IN (" + placeHolders(n) + ")"
	}
	if before {
		cond += "rm.reveil_id<? AND "
	}
	return "SELECT DISTINCT rm.message_id FROM reveil_message rm CROSS JOIN reveil r ON r.id=rm.reveil_id " +
		"WHERE " + cond + owns + " AND rm.message_id IN (" + placeHolders(n) + ")"
}

func seenMessageIDsOnConn(ctx context.Context, c *sql.Conn, ids []int64, beforeWakeupID *int64,
	owns string) (map[int64]bool, error) {
	if len(ids) == 0 {
		return map[int64]bool{}, nil
	}
	out, before := map[int64]bool{}, beforeWakeupID != nil
	for _, chunk := range core.ChunkSlice(uniqueInt64s(ids), 500) {
		args := int64Args(chunk)
		if before {
			args = append([]any{*beforeWakeupID}, args...)
		}
		if err := scanInt64SetOnConn(ctx, c, out, seenMessageIDsSQL(before, owns, len(chunk)), args...); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func burstsOnConn(ctx context.Context, c *sql.Conn, messages []core.WakeupMessage,
	owns string) (map[int64][]core.BurstMessage, error) {
	chanSet := map[int64]bool{}
	for _, m := range messages {
		if !m.OwnerNotes {
			chanSet[m.ChannelID] = true
		}
	}
	type chanBurst struct {
		ids      []int64
		received map[int64]string
	}
	byChan, allIDs := make(map[int64]chanBurst, len(chanSet)), []int64{}
	for cid := range chanSet {
		rows, err := rowMap(ctx, c,
			"SELECT id, recu_le, emetteur, de_titulaire, statut, auteur_personne_id FROM message "+
				"WHERE canal_id=? ORDER BY recu_le DESC, id DESC LIMIT 200", cid)
		if err != nil {
			return nil, err
		}
		triageMsgs, received := make([]core.TriageMessage, 0, len(rows)), make(map[int64]string, len(rows))
		for _, r := range rows {
			id, rec := mustInt(r, "id"), rowString(r, "recu_le")
			received[id] = rec
			triageMsgs = append(triageMsgs, core.TriageMessage{
				ID: id, ReceivedAt: rec, Sender: rowString(r, "emetteur"),
				HasSender: r["emetteur"] != nil, FromOwner: rowBool(r, "de_titulaire"),
				Status: rowString(r, "statut"), AuthorPersonID: intPtr(r, "auteur_personne_id"),
			})
		}
		ids, err := core.BurstMessageIDs(triageMsgs, core.ActiveBurstStatuses, nil)
		if err != nil {
			return nil, err
		}
		byChan[cid] = chanBurst{ids: ids, received: received}
		allIDs = append(allIDs, ids...)
	}
	seen, err := seenMessageIDsOnConn(ctx, c, allIDs, nil, owns)
	if err != nil {
		return nil, err
	}
	out := make(map[int64][]core.BurstMessage, len(chanSet))
	for cid, cb := range byChan {
		burst := make([]core.BurstMessage, 0, len(cb.ids))
		for _, id := range cb.ids {
			burst = append(burst, core.BurstMessage{ID: id, ReceivedAt: cb.received[id], Seen: seen[id]})
		}
		out[cid] = burst
	}
	return out, nil
}

func reactiveMapOnConn(ctx context.Context, c *sql.Conn, nowISO string) (map[int64]string, error) {
	rows, err := rowMap(ctx, c,
		"SELECT id, reactif_jusqu_a FROM canal WHERE reactif_jusqu_a IS NOT NULL AND reactif_jusqu_a>?", nowISO)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(rows))
	for _, r := range rows {
		out[mustInt(r, "id")] = rowString(r, "reactif_jusqu_a")
	}
	return out, nil
}

func pacesOnConn(ctx context.Context, c *sql.Conn, nowISO, family string,
	messages []core.WakeupMessage, passAccountID *int64, owns string) (map[int64]core.ConversationPace, error) {
	groupIDs := groupChannelIDsOf(messages)
	if len(groupIDs) == 0 {
		return map[int64]core.ConversationPace{}, nil
	}
	paceRows, err := rowMap(ctx, c,
		"SELECT id, axe, cible, canal_id, sujet_id, compte_id, minutes, raison, fin_le, arrete_le "+
			"FROM wake_pace WHERE arrete_le IS NULL AND fin_le>? ORDER BY id", nowISO)
	if err != nil || len(paceRows) == 0 {
		return map[int64]core.ConversationPace{}, err
	}
	paces := make([]core.WakePace, 0, len(paceRows))
	for _, r := range paceRows {
		paces = append(paces, core.WakePace{
			ID: mustInt(r, "id"), Axis: rowString(r, "axe"), Target: rowString(r, "cible"),
			ChannelID: intPtr(r, "canal_id"), TopicID: intPtr(r, "sujet_id"), AccountID: intPtr(r, "compte_id"),
			Minutes: int(mustInt(r, "minutes")), Reason: rowString(r, "raison"),
			EndsAt: rowString(r, "fin_le"), StoppedAt: rowString(r, "arrete_le"),
		})
	}
	groupRows, err := rowMap(ctx, c,
		"SELECT c.id AS canal_id, c.titre, c.type AS canal_type, c.ref_externe, c.compte_id, "+
			"(SELECT s.sujet_id FROM message s WHERE s.canal_id=c.id AND (s.sujet_id IS NOT NULL OR s.dossier_id IS NOT NULL) "+
			"ORDER BY s.recu_le DESC, s.id DESC LIMIT 1) AS sujet_id "+
			"FROM canal c WHERE c.type IN ('chat_groupe','canal_equipe') AND c.id IN ("+placeHolders(len(groupIDs))+")",
		int64Args(groupIDs)...)
	if err != nil {
		return nil, err
	}
	matchedMins := map[int64]int{}
	matchedIDs := []int64{}
	for _, g := range groupRows {
		cid := mustInt(g, "canal_id")
		acct := intPtr(g, "compte_id")
		if acct == nil {
			acct = passAccountID
		}
		matched := core.PaceForChannel(paces, core.FollowMessageFeatures{
			ChannelID: &cid, ChannelType: rowString(g, "canal_type"),
			ExternalRef: rowString(g, "ref_externe"), TopicID: intPtr(g, "sujet_id"), AccountID: acct,
		})
		if matched == nil {
			continue
		}
		matchedMins[cid] = matched.Minutes
		matchedIDs = append(matchedIDs, cid)
	}
	if len(matchedIDs) == 0 {
		return map[int64]core.ConversationPace{}, nil
	}
	lastByChan, err := paceLastWakeupsOnConn(ctx, c, family, owns, matchedIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]core.ConversationPace, len(matchedIDs))
	for _, cid := range matchedIDs {
		out[cid] = core.ConversationPace{Minutes: matchedMins[cid], LastWakeupAt: lastByChan[cid]}
	}
	return out, nil
}

func groupChannelIDsOf(messages []core.WakeupMessage) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, m := range messages {
		if (m.ChannelType == core.ChannelTypeGroupChat || m.ChannelType == core.ChannelTypeTeam) && !seen[m.ChannelID] {
			seen[m.ChannelID] = true
			out = append(out, m.ChannelID)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func urgentChannelIDs(messages []core.WakeupMessage) []int64 {
	seen := map[int64]bool{}
	out := []int64{}
	for _, m := range messages {
		if m.Urgency == "immediate" && !seen[m.ChannelID] {
			seen[m.ChannelID] = true
			out = append(out, m.ChannelID)
		}
	}
	return out
}

func healthStateOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, statuses []string,
	repeated []RepeatedWarningAlert) (core.CollectionHealth, error) {
	family, passKind, rights := in.Family, in.PassKind, in.Rights
	fam := wakeupFamilyFilter(family)
	refused, err := signalRefusedOnConn(ctx, c, in)
	if err != nil {
		return core.CollectionHealth{}, err
	}
	lastAlert, err := oneRow(ctx, c,
		"SELECT le FROM reveil WHERE motif='sante' AND "+fam+
			" AND NOT EXISTS (SELECT 1 FROM historique h WHERE h.table_nom='reveil' AND h.ligne_id=reveil.id "+
			"AND h.champ='avertissement') ORDER BY id DESC LIMIT 1")
	if err != nil {
		return core.CollectionHealth{}, err
	}
	h := core.CollectionHealth{
		ConsecutiveFailures: int64(core.HealthFailureCount(passKind, statuses)),
		TokenInvalid:        rights != nil && !rights.Valid,
		SignalRefused:       refused,
		UnreadableChats:     core.PersistentUnreadableChats(statuses, core.UnreadableChatThreshold),
		Connector:           core.ConnectorOfPassLabel(in.PassLabel),
	}
	if len(statuses) > 0 {
		h.ErrorCode = core.PassErrorCode(statuses[0])
	}
	if in.AccountID != nil {
		account, aerr := oneRow(ctx, c, "SELECT slug FROM compte WHERE id=?", *in.AccountID)
		if aerr != nil {
			return core.CollectionHealth{}, aerr
		}
		if account != nil {
			h.Account = rowString(account, "slug")
		}
	}
	if lastAlert != nil {
		h.LastAlertAt = rowString(lastAlert, "le")
	}
	h.Gaps, err = unreportedGapsOnConn(ctx, c, h.Connector, in.AccountID)
	if err != nil {
		return core.CollectionHealth{}, err
	}
	if len(repeated) > 0 {
		h.RepeatedWarnings = make([]core.RepeatedWarning, len(repeated))
		for i, a := range repeated {
			h.RepeatedWarnings[i] = core.RepeatedWarning{Passes: int64(a.Count), Text: a.Text}
		}
	}
	return h, nil
}
