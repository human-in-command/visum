// The reason of a wake-up as a client key reads it (#797): the collection wakes for the automatic channels of every key,
// and a key never learns from a wake-up that a channel is automatic under the mandate of another. One rule
// (core.ShownWakeupReason) for the reads of a wake-up, for the report of the pass that raised it, for the line its wake
// command receives and for its subscriptions by reason (#433). These are guards: they read `main` (reach_guards.go).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"slices"

	"github.com/human-in-command/visum/internal/core"
)

const (
	guardWakeupMessagesSQL = "SELECT reveil_id, message_id FROM main.reveil_message " +
		"WHERE reveil_id IN (SELECT value FROM json_each(?))"
	guardWokenMessagesSQL = "SELECT m.id, m.canal_id, c.type AS canal_type, m.auteur_personne_id, " +
		"COALESCE(m.sujet_id, d.sujet_id) AS sujet_id FROM main.message m JOIN main.canal c ON c.id=m.canal_id " +
		"LEFT JOIN main.dossier d ON d.id=m.dossier_id WHERE m.id IN (SELECT value FROM json_each(?))"
	guardPersonGroupsSQL = "SELECT personne_id, groupe_id FROM main.groupe_membre WHERE valide_au IS NULL"
)

// wokenMessagesOnConn reads messages as the mode lines weigh them, by id.
func wokenMessagesOnConn(ctx context.Context, c *sql.Conn, ids []int64) (map[int64]core.WokenMessage, error) {
	groupRows, err := rowMap(ctx, c, guardPersonGroupsSQL)
	if err != nil {
		return nil, err
	}
	groups := map[int64][]int64{}
	for _, row := range groupRows {
		person := mustInt(row, "personne_id")
		groups[person] = append(groups[person], mustInt(row, "groupe_id"))
	}
	rows, err := rowMap(ctx, c, guardWokenMessagesSQL, idList(ids))
	if err != nil {
		return nil, fmt.Errorf("read the messages of the wake-ups: %w", err)
	}
	out := make(map[int64]core.WokenMessage, len(rows))
	for _, row := range rows {
		out[mustInt(row, "id")] = wokenMessageFrom(row, groups)
	}
	return out, nil
}

// wokenMessageFrom is one row of guardWokenMessagesSQL with the groups of its author. Pure.
func wokenMessageFrom(row map[string]any, groups map[int64][]int64) core.WokenMessage {
	author := core.SendInterlocutor{PersonID: intPtr(row, "auteur_personne_id")}
	if author.PersonID != nil {
		author.Groups = groups[*author.PersonID]
	}
	return core.WokenMessage{PresumedTopic: intPtr(row, "sujet_id"), Send: core.SendContext{
		ChannelID: intPtr(row, "canal_id"), ChannelType: textPtr(row, "canal_type"),
		Interlocutors: []core.SendInterlocutor{author}}}
}

// showWakeupsOnConn gives the rows of `reveil` the reason the caller reads.
func (d *DB) showWakeupsOnConn(ctx context.Context, c *sql.Conn, rows ...map[string]any) error {
	return d.showWakeupsToOnConn(ctx, c, d.keyCaller, rows...)
}

// showWakeupsToOnConn is showWakeupsOnConn for the caller given: the key a wake-up is delivered to, when it is the
// collection that tells it. A wake-up that reads as an incoming message loses the detail that says otherwise. The mode
// lines are read only when a row holds the automatic reason.
func (d *DB) showWakeupsToOnConn(ctx context.Context, c *sql.Conn, by core.KeyCaller, rows ...map[string]any) error {
	automatic := []int64{}
	for _, row := range rows {
		d.cutCheckpointOfOthers(row)
		if rowString(row, "motif") == core.WakeupAutoChannel {
			automatic = append(automatic, mustInt(row, "id"))
		}
	}
	if len(automatic) == 0 {
		return nil
	}
	rules, err := everyModeRuleOnConn(ctx, c, d.nowISO())
	if err != nil {
		return err
	}
	messages, err := messagesOfWakeupsOnConn(ctx, c, automatic)
	if err != nil {
		return err
	}
	for _, row := range rows {
		showWakeupRow(row, rules, by, messages[mustInt(row, "id")])
	}
	return nil
}

// cutCheckpointOfOthers leaves a limited key the checkpoint of its own wake-ups only (visum#924): the numbers of
// another are counted over conversations it may not reach.
func (d *DB) cutCheckpointOfOthers(row map[string]any) {
	detail, ok := row["detail"].(string)
	if own := intPtr(row, "client_key_id"); !ok || d.reach == nil || own != nil && *own == d.keyCaller.ID {
		return
	}
	if row["detail"] = core.WithoutCheckpointDetail(detail); row["detail"] == "" {
		row["detail"] = nil
	}
}

// showWakeupRow writes the reason a caller reads on one row of `reveil`. Pure.
func showWakeupRow(row map[string]any, rules []core.SendRule, by core.KeyCaller, messages []core.WokenMessage) {
	stored := rowString(row, "motif")
	shown := core.ShownWakeupReason(stored, rules, by, messages)
	if shown == stored {
		return
	}
	row["motif"] = shown
	if rowString(row, "detail") != "ombre" { // the mark of a dry wake-up stays
		row["detail"] = nil
	}
}

// showReportLinesOnConn gives the wake-up lines of a pass the reason that the key running the collection reads. What is
// stored, and what is told to each key, keep the reason of the plan.
func (d *DB) showReportLinesOnConn(ctx context.Context, c *sql.Conn, lines []WakeupReportLine) error {
	rows := make([]map[string]any, len(lines))
	for i, line := range lines {
		rows[i] = reportLineRow(line)
	}
	if err := d.showWakeupsOnConn(ctx, c, rows...); err != nil {
		return err
	}
	for i := range lines {
		lines[i].Reason, lines[i].Detail = rowString(rows[i], "motif"), rowString(rows[i], "detail")
	}
	return nil
}

// reportLineRow is a line of the report as a row of `reveil`. Pure.
func reportLineRow(line WakeupReportLine) map[string]any {
	return map[string]any{"id": line.WakeupID, "motif": line.Reason, "detail": line.Detail}
}

func messagesOfWakeupsOnConn(ctx context.Context, c *sql.Conn, wakeups []int64) (map[int64][]core.WokenMessage, error) {
	links, err := rowMap(ctx, c, guardWakeupMessagesSQL, idList(wakeups))
	if err != nil {
		return nil, fmt.Errorf("read what the wake-ups carry: %w", err)
	}
	ids := []int64{}
	for _, link := range links {
		ids = append(ids, mustInt(link, "message_id"))
	}
	messages, err := wokenMessagesOnConn(ctx, c, ids)
	if err != nil {
		return nil, err
	}
	out := map[int64][]core.WokenMessage{}
	for _, link := range links {
		if message, ok := messages[mustInt(link, "message_id")]; ok {
			wakeup := mustInt(link, "reveil_id")
			out[wakeup] = append(out[wakeup], message)
		}
	}
	return out, nil
}

// markAutoForOthersOnConn notes on each message to route the keys to which its automatic channel is another caller's.
func markAutoForOthersOnConn(ctx context.Context, c *sql.Conn, now string, keys []core.WakeupKey,
	facts map[int64]core.WakeupRouteMessage) error {
	ids := []int64{}
	for id := range facts {
		ids = append(ids, id)
	}
	if len(keys) == 0 || len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	rules, err := everyModeRuleOnConn(ctx, c, now)
	if err != nil {
		return err
	}
	messages, err := wokenMessagesOnConn(ctx, c, ids)
	if err != nil {
		return err
	}
	for _, id := range ids {
		fact := facts[id]
		fact.AutoForOthers = autoForOthers(rules, keys, messages[id])
		facts[id] = fact
	}
	return nil
}

// autoForOthers are the keys that read an automatic wake-up for this message as an incoming one. Pure.
func autoForOthers(rules []core.SendRule, keys []core.WakeupKey, message core.WokenMessage) []int64 {
	var out []int64
	for _, key := range keys {
		by := core.KeyCaller{ID: key.ID, Role: key.Role}
		if core.ShownWakeupReason(core.WakeupAutoChannel, rules, by, []core.WokenMessage{message}) != core.WakeupAutoChannel {
			out = append(out, key.ID)
		}
	}
	return out
}
