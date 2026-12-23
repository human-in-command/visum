// What `wakeup show` rendered, kept in `historique` (one line per show that rendered something new, per agent), and
// read back by `wakeup close`.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
)

const shownHistoryField = "montres"

// shownAgent names who was shown: the client key when the call has one, the actor otherwise.
func (d *DB) shownAgent(by string) string {
	if d.keyCaller.ID != 0 {
		return "key:" + strconv.FormatInt(d.keyCaller.ID, 10)
	}
	if by == "" {
		return "assistant"
	}
	return by
}

// shownOnConn is the messages of a wake-up already rendered to the agent.
func shownOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, agent string) (map[int64]bool, error) {
	rows, err := rowMap(ctx, c,
		"SELECT apres FROM historique WHERE table_nom='reveil' AND ligne_id=? AND champ=? AND avant=?",
		wakeupID, shownHistoryField, agent)
	if err != nil {
		return nil, err
	}
	shown := map[int64]bool{}
	for _, row := range rows {
		var ids []int64
		if err := json.Unmarshal([]byte(rowString(row, "apres")), &ids); err != nil {
			return nil, fmt.Errorf("read the messages shown of wake-up %d: %w", wakeupID, err)
		}
		for _, id := range ids {
			shown[id] = true
		}
	}
	return shown, nil
}

// recordWakeupShown records what a show rendered and, in the same transaction, acknowledges the wake-up when asked
// and no message was linked to it that the show did not render.
func (d *DB) recordWakeupShown(ctx context.Context, in WakeupShowInput, rendered []int64, acknowledge bool) (
	acknowledged bool, err error) {
	agent := d.shownAgent(in.By)
	by := in.By
	if by == "" {
		by = "assistant"
	}
	err = d.tx(ctx, func(c *sql.Conn) error {
		if err := d.noteShownOnConn(ctx, c, in, agent, by, rendered); err != nil || !acknowledge {
			return err
		}
		complete, err := allRenderedOnConn(ctx, c, in.ID, rendered)
		if err != nil || !complete {
			return err
		}
		acknowledged = true
		_, err = d.updateTracedOnConn(ctx, c, "reveil", in.ID, by, 0, Field{Name: "pris_en_compte_le", Value: in.Now})
		return err
	})
	return acknowledged, err
}

// noteShownOnConn writes the line of the messages this agent is shown for the first time.
func (d *DB) noteShownOnConn(ctx context.Context, c *sql.Conn, in WakeupShowInput, agent, by string, rendered []int64) error {
	known, err := shownOnConn(ctx, c, in.ID, agent)
	if err != nil {
		return err
	}
	fresh := slices.DeleteFunc(slices.Clone(rendered), func(id int64) bool { return known[id] })
	if len(fresh) == 0 {
		return nil
	}
	encoded, err := json.Marshal(fresh)
	if err != nil {
		return err
	}
	_, err = d.insertOnConn(ctx, c, "historique", "code", 0, false,
		Field{Name: "table_nom", Value: "reveil"}, Field{Name: "ligne_id", Value: in.ID},
		Field{Name: "champ", Value: shownHistoryField}, Field{Name: "avant", Value: agent},
		Field{Name: "apres", Value: string(encoded)}, Field{Name: "par", Value: by},
		Field{Name: "le", Value: in.Now},
	)
	return err
}

// allRenderedOnConn says every message linked to the wake-up is among those rendered.
func allRenderedOnConn(ctx context.Context, c *sql.Conn, wakeupID int64, rendered []int64) (bool, error) {
	linked, err := rowMap(ctx, c,
		"SELECT m.id FROM reveil_message rm JOIN message m ON m.id=rm.message_id WHERE rm.reveil_id=? AND "+
			unsealedMessageCondition("m"), wakeupID)
	if err != nil {
		return false, err
	}
	return !slices.ContainsFunc(linked, func(row map[string]any) bool {
		return !slices.Contains(rendered, mustInt(row, "id"))
	}), nil
}
