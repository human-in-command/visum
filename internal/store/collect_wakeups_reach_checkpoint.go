// The checkpoint of a client key with a reach (visum#912): inside the transaction of a pass, the point due at the
// hours of its accounts and what waits in its reach, counted from that reach alone. What it takes leaves the counts of
// the main path, unless a key without a reach takes the whole checkpoint.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"slices"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

func subscribesCheckpoint(subscriptions []core.WakeupSubscription, keyID int64) bool {
	return slices.ContainsFunc(subscriptions, func(s core.WakeupSubscription) bool {
		return s.KeyID == keyID && s.Axis == core.SubscriptionReason && s.Reason == core.WakeupCheckpoint
	})
}

// takenChannelsOnConn are the conversations whose checkpoint the keys with a reach take from the main path: none when a
// key without a reach takes the checkpoint, whose counts it shares with the main path.
func (p wakeupPathSet) takenChannelsOnConn(ctx context.Context, c *sql.Conn) (map[int64]bool, error) {
	taken := map[int64]bool{}
	for _, key := range p.keys {
		if !subscribesCheckpoint(p.subscriptions, key.ID) {
			continue
		}
		if key.Reach == nil {
			return nil, nil
		}
		for channel := range key.Reach.Channels {
			taken[channel] = true
		}
	}
	return taken, nil
}

// keyPointFamily is what the checkpoints of a key with a reach are recorded under: its own "already sent".
func keyPointFamily(family string, keyID int64) string {
	return family + "#" + strconv.FormatInt(keyID, 10)
}

func orFamily(own, family string) string {
	if own != "" {
		return own
	}
	return family
}

// ownCheckpointOnConn plans the checkpoint of one key with a reach: the latest point due among the schedules of its
// accounts whose space is open now, then what waits in its reach for the accounts that ring at it.
func (d *DB) ownCheckpointOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput,
	key core.WakeupKey) (*core.OwnCheckpoint, error) {
	own := &core.OwnCheckpoint{}
	family := keyPointFamily(in.Family, key.ID)
	emitted, err := emittedCheckpointsTodayOnConn(ctx, c, in.NowTime, in.Zone, family)
	if err != nil {
		return nil, err
	}
	examined, err := examinedCheckpointsTodayOnConn(ctx, c, in.NowTime, in.Zone, family)
	if err != nil {
		return nil, err
	}
	own.Done = emitted
	done := append(append([]string{}, emitted...), examined...)
	point, schedule, err := duePointOfReachOnConn(ctx, c, in, key.Reach, done)
	if err != nil || point == "" || containsString(emitted, point) {
		return own, err
	}
	own.Point = point
	if own.Backlog, err = d.reachBacklogOnConn(ctx, c, in, point, schedule, key); err != nil {
		return nil, err
	}
	if containsString(examined, point) {
		return own, nil
	}
	_, err = d.insertOnConn(ctx, c, "historique", "code", 0, false,
		Field{Name: "table_nom", Value: "passe"}, Field{Name: "ligne_id", Value: in.PassID},
		Field{Name: "champ", Value: "point"}, Field{Name: "avant", Value: family},
		Field{Name: "apres", Value: point}, Field{Name: "par", Value: "code"}, Field{Name: "le", Value: in.Now})
	return own, err
}

// duePointOfReachOnConn is the latest checkpoint due for a reach and the schedule that names it, "" for none.
func duePointOfReachOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, reach *core.Reach,
	done []string) (string, core.Schedule, error) {
	point, chosen, latest := "", core.Schedule{}, -1
	accounts := core.SortedIDs(reach.Accounts)
	if len(accounts) == 0 {
		accounts = []int64{0} // a space with no account follows the default schedule
	}
	for _, account := range accounts {
		schedule, window, err := passScheduleAndWindowOnConn(ctx, c, &account, in.Schedules, in.SpacesBySlug,
			in.DefaultWindow)
		if err != nil {
			return "", chosen, err
		}
		if !core.InWindow(in.NowTime, in.Zone, window.StartHour, window.EndHour, window.WeekdaysOnly) {
			continue
		}
		label := core.CheckpointToEmit(in.NowTime, in.Zone, schedule, done)
		for _, at := range schedule.Times {
			if at.Label() == label && at.Minutes() > latest {
				point, chosen, latest = label, schedule, at.Minutes()
			}
		}
	}
	return point, chosen, nil
}

// reachBacklogOnConn counts what waits at point in the reach of a key: nothing of another one, and no mandate.
func (d *DB) reachBacklogOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, point string,
	schedule core.Schedule, key core.WakeupKey) (core.CheckpointBacklog, error) {
	var none core.CheckpointBacklog
	days, _, _, err := ingestSettingsOnConn(ctx, c)
	if err != nil {
		return none, err
	}
	pairs, err := triageReadOnConn(ctx, c, days, triageOpenWhere("m"), triageOpenWhere("o"), nil, nil)
	if err != nil {
		return none, err
	}
	schedules, err := accountSchedulesOnConn(ctx, c, in.Schedules)
	if err != nil {
		return none, err
	}
	// the conversations of the reach whose account rings at this point today
	weekday := (int(core.ToLocal(in.NowTime, in.Zone).Weekday()) + 6) % 7
	channels, err := rowMap(ctx, c, "SELECT id, compte_id FROM main.canal")
	if err != nil {
		return none, err
	}
	rings := map[int64]bool{}
	for _, row := range channels {
		id := mustInt(row, "id")
		if !key.Reach.Channels[id] {
			continue
		}
		of := schedule
		if account := intPtr(row, "compte_id"); account != nil {
			of = schedules[*account]
		}
		rings[id] = core.RingsAtLabel(of, weekday, point)
	}
	keep := func(channel *int64) bool { return channel != nil && rings[*channel] }
	pairs = slices.DeleteFunc(pairs, func(p TriagePair) bool { return !keep(p.Message.ChannelID) })
	ofPoint := in
	ofPoint.PassSchedule = schedule // the weekly report is weighed at the hours of the key
	backlog, err := computeCheckpointBacklogOnConn(ctx, c, ofPoint, point, pairs, keep)
	if err != nil {
		return none, err
	}
	backlog.ProposedMandates = 0
	if backlog.Reports > 0 {
		backlog.Reports, err = reachReportsOnConn(ctx, c, key, keep)
	}
	return backlog, err
}

// reachReportsOnConn counts the unreported sends of a key with a reach, in the conversations kept.
func reachReportsOnConn(ctx context.Context, c *sql.Conn, key core.WakeupKey,
	keep func(*int64) bool) (int64, error) {
	holders, err := cursorHoldersOnConn(ctx, c)
	if err != nil {
		return 0, err
	}
	rows, err := rowMap(ctx, c, autoReportsSQL())
	if err != nil {
		return 0, err
	}
	var n int64
	for _, row := range keptRows(rows, keep) {
		creator, channel := sendOwnerAndChannel(row)
		if core.InWakeupReports(core.KeyCaller{ID: key.ID, Role: core.RoleDrafter}, creator, channel, holders) {
			n++
		}
	}
	return n, nil
}
