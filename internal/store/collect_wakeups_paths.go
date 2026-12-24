// The paths of a pass (visum#433): the main path and each subscribed client key, read inside the transaction of the
// pass. This file reads who is subscribed, which rows of `reveil` belong to each path, what each path holds of its own
// (open wake-ups, last wake-up of each conversation, messages seen or delivered) and the facts the routing goes by.
// With no subscription the main path holds every row, so each query answers as it did before.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// wakeupPathSet is who a pass may wake: the active keys with a subscription, by id, their reach resolved now.
type wakeupPathSet struct {
	keys          []core.WakeupKey
	subscriptions []core.WakeupSubscription
}

// wakeupPathsOnConn reads the subscribed keys and their subscriptions.
func wakeupPathsOnConn(ctx context.Context, c *sql.Conn) (wakeupPathSet, error) {
	subscriptions, err := wakeSubscriptionsOnConn(ctx, c, 0)
	if err != nil || len(subscriptions) == 0 {
		return wakeupPathSet{}, err
	}
	out := wakeupPathSet{subscriptions: subscriptions}
	rows, err := rowMap(ctx, c, "SELECT id, label, role FROM main.client_key WHERE revoked_at IS NULL "+
		"AND id IN (SELECT client_key_id FROM main.wake_subscription) ORDER BY id")
	if err != nil {
		return wakeupPathSet{}, fmt.Errorf("read the subscribed client keys: %w", err)
	}
	for _, row := range rows {
		key := core.WakeupKey{ID: mustInt(row, "id"), Label: rowString(row, "label"), Role: rowString(row, "role")}
		if key.Reach, err = resolveClientKeyReachOnConn(ctx, c, key.ID, false); err != nil {
			return wakeupPathSet{}, err
		}
		out.keys = append(out.keys, key)
	}
	return out, nil
}

// ids are the paths in order: the main one, then the keys.
func (p wakeupPathSet) ids() []int64 {
	out := []int64{core.MainWakeupKey}
	for _, key := range p.keys {
		out = append(out, key.ID)
	}
	return out
}

// owns is the condition that keeps the wake-ups of one path, alias naming `reveil` in the query. The main path holds
// what no subscribed key does: a wake-up of a key that no longer receives any is its own.
func (p wakeupPathSet) owns(alias string, keyID int64) string {
	switch {
	case keyID != core.MainWakeupKey:
		return alias + ".client_key_id=" + strconv.FormatInt(keyID, 10)
	case len(p.keys) == 0:
		return "1=1"
	}
	ids := make([]string, len(p.keys))
	for i, key := range p.keys {
		ids[i] = strconv.FormatInt(key.ID, 10)
	}
	return "COALESCE(" + alias + ".client_key_id,0) NOT IN (" + strings.Join(ids, ",") + ")"
}

// pathOpenWakeups are the wake-ups a path has open: the newest, and the newest of the owner's.
type pathOpenWakeups struct{ any, owner *openWakeupRow }

func openWakeupsOfPathOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, keyID int64) (pathOpenWakeups, error) {
	var out pathOpenWakeups
	var err error
	owns := in.Paths.owns("reveil", keyID)
	if out.any, err = openWakeupOnConn(ctx, c, in.NowTime, in.Family, "", owns); err != nil {
		return pathOpenWakeups{}, err
	}
	out.owner, err = openWakeupOnConn(ctx, c, in.NowTime, in.Family, core.WakeupOwner, owns)
	return out, err
}

// id is the id of an open wake-up, nil for none.
func (r *openWakeupRow) id() *int64 {
	if r == nil {
		return nil
	}
	id := r.ID
	return &id
}

// planPathsOnConn plans the pass for every path, and answers what each path has open, the main one included.
func (d *DB) planPathsOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, built builtWakeupInput,
	tr *core.Translator) (core.RoutedWakeupPlan, map[int64]pathOpenWakeups, error) {
	state := built.State
	open := map[int64]pathOpenWakeups{core.MainWakeupKey: built.Open}
	own := map[int64]core.WakeupPathState{}
	routing := core.WakeupRouting{Subscriptions: in.Paths.subscriptions}
	if len(in.Paths.keys) == 0 { // one path: the state holds all of it
		plan, err := core.PlanWakeupsByKey(state, own, routing, tr)
		return plan, open, err
	}
	combined := append(append([]core.WakeupMessage{}, state.NewMessages...), state.PostponedMessages...)
	owns := in.Paths.owns("r", core.MainWakeupKey)
	delivered, err := deliveredMessageIDsOnConn(ctx, c, in.Family, owns, state.PostponedMessages)
	if err != nil {
		return core.RoutedWakeupPlan{}, nil, err
	}
	own[core.MainWakeupKey] = core.WakeupPathState{Delivered: delivered}
	for _, key := range in.Paths.keys {
		mine, err := openWakeupsOfPathOnConn(ctx, c, in, key.ID)
		if err != nil {
			return core.RoutedWakeupPlan{}, nil, err
		}
		open[key.ID] = mine
		if own[key.ID], err = keyStateOnConn(ctx, c, in, key.ID, mine, combined, state.PostponedMessages); err != nil {
			return core.RoutedWakeupPlan{}, nil, err
		}
		if key.Reach == nil && subscribesCheckpoint(in.Paths.subscriptions, key.ID) && in.CheckpointOpen &&
			state.Checkpoint != "" && !containsString(state.CheckpointsDone, state.Checkpoint) {
			ofKey := own[key.ID]
			if ofKey.Counts, err = countsOfKeyOnConn(ctx, c, in, state.Checkpoint, key.ID); err != nil {
				return core.RoutedWakeupPlan{}, nil, err
			}
			own[key.ID] = ofKey
		}
		if key.Reach != nil && subscribesCheckpoint(in.Paths.subscriptions, key.ID) {
			ofKey := own[key.ID]
			if ofKey.Checkpoint, err = d.ownCheckpointOnConn(ctx, c, in, key); err != nil {
				return core.RoutedWakeupPlan{}, nil, err
			}
			own[key.ID] = ofKey
		}
		key.OpenWakeupID, key.OpenOwnerWakeupID = mine.any.id(), mine.owner.id()
		routing.Keys = append(routing.Keys, key)
	}
	bursts := []map[int64][]core.BurstMessage{state.Bursts}
	for _, path := range own {
		bursts = append(bursts, path.Bursts)
	}
	if routing.Messages, err = routeFactsOnConn(ctx, c, combined, bursts); err != nil {
		return core.RoutedWakeupPlan{}, nil, err
	}
	if err := markAutoForOthersOnConn(ctx, c, in.Now, in.Paths.keys, routing.Messages); err != nil {
		return core.RoutedWakeupPlan{}, nil, err
	}
	if err := countPathReportsOnConn(ctx, c, in, state, own); err != nil {
		return core.RoutedWakeupPlan{}, nil, err
	}
	plan, err := core.PlanWakeupsByKey(state, own, routing, tr)
	return plan, open, err
}

// countPathReportsOnConn writes in own what the checkpoint wake-up of each path counts (visum#912). The count of the
// state is over every send, 0 when no report is due at this checkpoint.
func countPathReportsOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, state core.WakeupState,
	own map[int64]core.WakeupPathState) error {
	keys := in.Paths.keys
	if state.Backlog.Reports == 0 {
		return nil
	}
	holders, err := cursorHoldersOnConn(ctx, c)
	if err != nil {
		return err
	}
	rows, err := rowMap(ctx, c, autoReportsSQL())
	if err != nil {
		return err
	}
	window, err := checkpointWindowOnConn(ctx, c, in, in.Family, state.Checkpoint)
	if err != nil {
		return err
	}
	readers := []core.KeyCaller{{ID: core.MainWakeupKey}}
	for _, key := range keys {
		readers = append(readers, core.KeyCaller{ID: key.ID, Role: key.Role})
	}
	for _, reader := range readers {
		path := own[reader.ID]
		for _, row := range rows {
			creator, channel := sendOwnerAndChannel(row)
			if core.InWakeupReports(reader, creator, channel, holders) {
				path.Reports++
				if window.holds(rowString(row, "le")) {
					path.NewReports++
				}
			}
		}
		own[reader.ID] = path
	}
	return nil
}

// keyStateOnConn reads what one key holds of its own.
func keyStateOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput, keyID int64, open pathOpenWakeups,
	combined, postponed []core.WakeupMessage) (core.WakeupPathState, error) {
	own := core.WakeupPathState{OpenWakeupID: open.any.id(), OpenOwnerWakeupID: open.owner.id()}
	owns := in.Paths.owns("r", keyID)
	var err error
	if own.Delivered, err = deliveredMessageIDsOnConn(ctx, c, in.Family, owns, postponed); err != nil {
		return core.WakeupPathState{}, err
	}
	if own.Bursts, err = burstsOnConn(ctx, c, combined, owns); err != nil {
		return core.WakeupPathState{}, err
	}
	if own.Paces, err = pacesOnConn(ctx, c, in.Now, in.Family, combined, in.AccountID, owns); err != nil {
		return core.WakeupPathState{}, err
	}
	own.Follows, err = keyFollowsOnConn(ctx, c, keyID, combined)
	return own, err
}

// deliveredMessageIDsOnConn are the postponed messages already linked to a wake-up of a path.
func deliveredMessageIDsOnConn(ctx context.Context, c *sql.Conn, family, owns string,
	postponed []core.WakeupMessage) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(postponed) == 0 {
		return out, nil
	}
	args := make([]any, len(postponed))
	for i, m := range postponed {
		args[i] = m.ID
	}
	rows, err := rowMap(ctx, c, "SELECT DISTINCT rm.message_id FROM reveil_message rm JOIN reveil r ON r.id=rm.reveil_id "+
		"WHERE "+owns+" AND "+wakeupFamilyFilter(family)+" AND rm.message_id IN ("+placeHolders(len(args))+")", args...)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[mustInt(r, "message_id")] = true
	}
	return out, nil
}

// routeFactsOnConn places every message a plan may carry (new, waiting, or in the burst of one of those): its
// account, its space (the conversation's, else the account's) and its topic, its case's when it has none.
func routeFactsOnConn(ctx context.Context, c *sql.Conn, messages []core.WakeupMessage,
	bursts []map[int64][]core.BurstMessage) (map[int64]core.WakeupRouteMessage, error) {
	known := map[int64]core.WakeupMessage{}
	ids := []int64{}
	for _, m := range messages {
		known[m.ID] = m
		ids = append(ids, m.ID)
	}
	for _, byChannel := range bursts {
		for channelID, burst := range byChannel {
			for _, b := range burst {
				if _, have := known[b.ID]; !have {
					known[b.ID] = core.WakeupMessage{ID: b.ID, ChannelID: channelID, ReceivedAt: b.ReceivedAt}
					ids = append(ids, b.ID)
				}
			}
		}
	}
	out := make(map[int64]core.WakeupRouteMessage, len(ids))
	for start := 0; start < len(ids); start += 500 {
		args := []any{}
		for _, id := range ids[start:min(start+500, len(ids))] {
			args = append(args, id)
		}
		rows, err := rowMap(ctx, c, "SELECT m.id, c.compte_id, COALESCE(c.espace_id, a.espace_id) AS espace_id, "+
			"COALESCE(m.sujet_id, d.sujet_id) AS sujet_id FROM message m JOIN canal c ON c.id=m.canal_id "+
			"LEFT JOIN compte a ON a.id=c.compte_id LEFT JOIN main.dossier d ON d.id=m.dossier_id "+
			"WHERE m.id IN ("+placeHolders(len(args))+")", args...)
		if err != nil {
			return nil, fmt.Errorf("place the messages of the wake-ups: %w", err)
		}
		for _, r := range rows {
			fact := core.WakeupRouteMessage{WakeupMessage: known[mustInt(r, "id")], AccountID: intPtr(r, "compte_id"),
				SpaceID: intPtr(r, "espace_id")}
			if topic := intPtr(r, "sujet_id"); topic != nil {
				fact.TopicIDs = []int64{*topic}
			}
			out[fact.ID] = fact
		}
	}
	return out, nil
}

// signalRefusedOnConn says whether the last announcement of a path was refused, whichever the path: the wake command
// of a key that fails is told like the one of the main path.
func signalRefusedOnConn(ctx context.Context, c *sql.Conn, in wakeupContextInput) (bool, error) {
	for _, keyID := range in.Paths.ids() {
		last, err := oneRow(ctx, c, "SELECT notify_ok FROM reveil WHERE "+wakeupFamilyFilter(in.Family)+
			" AND notify_ok IS NOT NULL AND "+in.Paths.owns("reveil", keyID)+" ORDER BY id DESC LIMIT 1")
		if err != nil {
			return false, err
		}
		if last != nil && rowIntValue(last, "notify_ok") == 0 {
			return true, nil
		}
	}
	return false, nil
}
