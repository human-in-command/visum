// The follow-up rules that belong to one client key, at collection and at wake-up time (visum#961). A message keeps
// the level of the common rules. When a rule of a key applies to it, what that rule decided is kept in
// message_key_follow, and the wake path of the key reads that instead.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// keyFollowSet is one active key that has rules of its own.
type keyFollowSet struct {
	keyID   int64
	limited bool
	rules   []core.FollowRule
}

// keyFollowRow is what the rules of one key decided for one message.
type keyFollowRow struct {
	keyID   int64
	ruleID  int64
	follows core.KeyFollow
}

func loadKeyFollowSets(ctx context.Context, c *sql.Conn) ([]keyFollowSet, error) {
	rows, err := rowMap(ctx, c, "SELECT DISTINCT k.id FROM follow_rule f JOIN main.client_key k ON k.id=f.client_key_id "+
		"WHERE f.valide_au IS NULL AND k.revoked_at IS NULL ORDER BY k.id")
	if err != nil {
		return nil, fmt.Errorf("read the keys with follow rules: %w", err)
	}
	sets := make([]keyFollowSet, 0, len(rows))
	for _, row := range rows {
		set := keyFollowSet{keyID: mustInt(row, "id")}
		if set.rules, err = loadKeyFollowRules(ctx, c, set.keyID); err != nil {
			return nil, err
		}
		reach, err := resolveClientKeyReachOnConn(ctx, c, set.keyID, false)
		if err != nil {
			return nil, err
		}
		set.limited = reach != nil
		sets = append(sets, set)
	}
	return sets, nil
}

// keysReaching are the sets of the keys that reach a conversation: no row is written on a message a key cannot read.
// The reach is read again for each new conversation of the batch, which may have just created it.
func (b *ingestBatch) keysReaching(ctx context.Context, c *sql.Conn, channelID int64) ([]keyFollowSet, error) {
	if len(b.keyFollows) == 0 {
		return nil, nil
	}
	if sets, known := b.keyFollowsOf[channelID]; known {
		return sets, nil
	}
	sets := []keyFollowSet{}
	for _, set := range b.keyFollows {
		if set.limited {
			reach, err := resolveClientKeyReachOnConn(ctx, c, set.keyID, false)
			if err != nil {
				return nil, err
			}
			if !reach.HoldsChannel(channelID) {
				continue
			}
		}
		sets = append(sets, set)
	}
	b.keyFollowsOf[channelID] = sets
	return sets, nil
}

func saveKeyFollows(ctx context.Context, c *sql.Conn, messageID int64, rows []keyFollowRow) error {
	for _, r := range rows {
		if _, err := c.ExecContext(ctx, "INSERT OR REPLACE INTO message_key_follow "+
			"(message_id, client_key_id, urgence, regle_suivi_id, silencieux, entrant, a_qualifier) VALUES (?,?,?,?,?,?,?)",
			messageID, r.keyID, r.follows.Urgency, r.ruleID, boolToInt(r.follows.Silent), boolToInt(r.follows.Incoming),
			boolToInt(r.follows.ToScope)); err != nil {
			return fmt.Errorf("keep the follow rule of client key #%d for message #%d: %w", r.keyID, messageID, err)
		}
	}
	return nil
}

// silentForClaimantsOnConn are the messages that every key counting their conversation is silent on: the checkpoint
// of the main path counts them.
func silentForClaimantsOnConn(ctx context.Context, c *sql.Conn,
	claims map[int64]map[int64]bool) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(claims) == 0 {
		return out, nil
	}
	rows, err := rowMap(ctx, c, "SELECT k.message_id, k.client_key_id, m.canal_id FROM message_key_follow k "+
		"JOIN main.message m ON m.id=k.message_id WHERE k.silencieux=1 AND m.statut NOT IN ('clos','ignore','envoye')")
	if err != nil {
		return nil, fmt.Errorf("read what the keys are silent on: %w", err)
	}
	silent, channels := map[int64]map[int64]bool{}, map[int64]int64{}
	for _, r := range rows {
		id := mustInt(r, "message_id")
		if silent[id] == nil {
			silent[id] = map[int64]bool{}
		}
		silent[id][mustInt(r, "client_key_id")], channels[id] = true, mustInt(r, "canal_id")
	}
	for id, keys := range silent {
		if core.SilentForEveryClaimant(channels[id], keys, claims) {
			out[id] = true
		}
	}
	return out, nil
}

// keyFollowsOnConn reads what the rules of a key decided for the messages of a pass.
func keyFollowsOnConn(ctx context.Context, c *sql.Conn, keyID int64,
	messages []core.WakeupMessage) (map[int64]core.KeyFollow, error) {
	out := map[int64]core.KeyFollow{}
	for start := 0; start < len(messages); start += 500 {
		args := []any{keyID}
		for _, m := range messages[start:min(start+500, len(messages))] {
			args = append(args, m.ID)
		}
		rows, err := rowMap(ctx, c, "SELECT message_id, urgence, silencieux, entrant, a_qualifier FROM message_key_follow "+
			"WHERE client_key_id=? AND message_id IN ("+placeHolders(len(args)-1)+")", args...)
		if err != nil {
			return nil, fmt.Errorf("read the follow rules of client key #%d: %w", keyID, err)
		}
		for _, r := range rows {
			out[mustInt(r, "message_id")] = core.KeyFollow{Urgency: rowString(r, "urgence"), Silent: mustInt(r, "silencieux") != 0,
				Incoming: mustInt(r, "entrant") != 0, ToScope: mustInt(r, "a_qualifier") != 0}
		}
	}
	return out, nil
}
