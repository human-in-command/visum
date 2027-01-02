//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

const (
	closedEventStampTable  = "temp.visum_closed_event_stamp"
	sealedChannelsTable    = "temp.visum_sealed_channel"
	sealedChannelsDDL      = "CREATE TEMP TABLE IF NOT EXISTS visum_sealed_channel (id INTEGER PRIMARY KEY)"
	closedEventSubsetLimit = 200
)

func resetClosedEventMessagesOnConn(ctx context.Context, c *sql.Conn) error {
	for _, stmt := range []string{
		"CREATE TEMP TABLE IF NOT EXISTS visum_closed_event_message (id INTEGER PRIMARY KEY)",
		"CREATE TEMP TABLE IF NOT EXISTS visum_closed_event_stamp (data_version INTEGER, changes INTEGER)",
		"DELETE FROM " + closedEventStampTable,
		"DELETE FROM " + closedEventMessagesTable,
		sealedChannelsDDL,
		"DELETE FROM " + sealedChannelsTable,
		shownTitleDDL,
		"DELETE FROM " + shownTitleTable,
	} {
		if _, err := c.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("reset the messages of closed events: %w", err)
		}
	}
	return nil
}

func closedEventStampVersion(ctx context.Context, c *sql.Conn) (int64, bool, error) {
	var version int64
	if err := c.QueryRowContext(ctx, "PRAGMA data_version").Scan(&version); err != nil {
		return 0, false, fmt.Errorf("read the version of the database: %w", err)
	}
	var found int
	if err := c.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM temp.sqlite_master WHERE name='visum_closed_event_stamp'").Scan(&found); err != nil {
		return 0, false, fmt.Errorf("check the messages of closed events: %w", err)
	}
	if found != 1 {
		return version, false, nil
	}
	if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+closedEventStampTable+
		" WHERE data_version=? AND changes=total_changes()", version).Scan(&found); err != nil {
		return 0, false, fmt.Errorf("check the messages of closed events: %w", err)
	}
	return version, found == 1, nil
}

func writeClosedEventStamp(ctx context.Context, c *sql.Conn, version int64) error {
	if _, err := c.ExecContext(ctx, "DELETE FROM "+closedEventStampTable); err != nil {
		return fmt.Errorf("keep the messages of closed events: %w", err)
	}
	if _, err := c.ExecContext(ctx,
		"INSERT INTO "+closedEventStampTable+" SELECT ?, total_changes()+1", version); err != nil {
		return fmt.Errorf("keep the messages of closed events: %w", err)
	}
	return nil
}

func refreshClosedEventMessagesOnConn(ctx context.Context, c *sql.Conn) error {
	version, valid, err := closedEventStampVersion(ctx, c)
	if err != nil || valid {
		return err
	}
	if err := resetClosedEventMessagesOnConn(ctx, c); err != nil {
		return err
	}
	sealable, err := canSeal(ctx, c)
	if err != nil {
		return err
	}
	if sealable {
		var hasSealed bool
		if err := c.QueryRowContext(ctx, "SELECT EXISTS ("+sealedPersonIDsSQL+")").Scan(&hasSealed); err != nil {
			return fmt.Errorf("check for sealed persons: %w", err)
		}
		if hasSealed {
			hasClosedEventMsgs, err := listClosedEventMessagesOnConn(ctx, c)
			if err != nil {
				return err
			}
			hasSealedChannels, err := fillSealedChannelsOnConn(ctx, c)
			if err != nil {
				return err
			}
			if err := listShownTitlesOnConn(ctx, c, hasClosedEventMsgs, hasSealedChannels); err != nil {
				return err
			}
		}
	}
	return writeClosedEventStamp(ctx, c, version)
}

func prepareStoredSealedOnConn(ctx context.Context, c *sql.Conn) error {
	if err := resetClosedEventMessagesOnConn(ctx, c); err != nil {
		return err
	}
	sealable, err := canSeal(ctx, c)
	if err != nil || !sealable {
		return err
	}
	var hasSealed bool
	if err := c.QueryRowContext(ctx, "SELECT EXISTS ("+sealedPersonIDsSQL+")").Scan(&hasSealed); err != nil {
		return fmt.Errorf("check for sealed persons: %w", err)
	}
	if !hasSealed {
		return nil
	}
	_, err = fillSealedChannelsOnConn(ctx, c)
	return err
}

type linkedEventMessage struct {
	messageID int64
	eventID   int64
}

func linkedEventMessagesSQL() string {
	return "SELECT DISTINCT m.id, el.objet_id FROM main.lien ml " +
		"JOIN main.lien el ON el.objet_table='evenement' AND el.systeme=ml.systeme " +
		"AND el.type=ml.type AND el.valeur=ml.valeur " +
		"JOIN main.message m ON m.id=ml.objet_id " +
		"WHERE ml.objet_table='message' AND ml.type='event_id' AND substr(m.ref_message,1,4)='evt:'"
}

func linkedEventMessagesOnConn(ctx context.Context, c *sql.Conn) ([]linkedEventMessage, []int64, error) {
	var pairs []linkedEventMessage
	seen := map[int64]bool{}
	err := eachRow(ctx, c, linkedEventMessagesSQL(), func(scan scanFunc) error {
		var msgID, eventID int64
		if err := scan(&msgID, &eventID); err != nil {
			return err
		}
		pairs = append(pairs, linkedEventMessage{messageID: msgID, eventID: eventID})
		seen[eventID] = true
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("read the messages linked to events: %w", err)
	}
	return pairs, slices.Sorted(maps.Keys(seen)), nil
}

func joinInt64s(ids []int64) string {
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(list, ",")
}

func linkedBlockInvitationsOnConn(ctx context.Context, c *sql.Conn, wanted []int64) (map[int64][]int64, []int64, error) {
	invByBlock := map[int64][]int64{}
	toCheckSet := make(map[int64]bool, len(wanted))
	for _, id := range wanted {
		toCheckSet[id] = true
	}
	err := eachRow(ctx, c, closingLinksSQL+" AND bloc_evenement_id IN ("+joinInt64s(wanted)+")", func(scan scanFunc) error {
		var blockID, invID int64
		if err := scan(&blockID, &invID); err != nil {
			return err
		}
		invByBlock[blockID] = append(invByBlock[blockID], invID)
		toCheckSet[invID] = true
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("read the closed event links: %w", err)
	}
	return invByBlock, slices.Sorted(maps.Keys(toCheckSet)), nil
}

func propagateClosedBlocks(closed map[int64]bool, invByBlock map[int64][]int64) {
	for blockID, invIDs := range invByBlock {
		for _, invID := range invIDs {
			if closed[invID] {
				closed[blockID] = true
				break
			}
		}
	}
}

func closedEventSubsetOnConn(ctx context.Context, c *sql.Conn, seal *agendaSeal, eventIDs []int64) (map[int64]bool, error) {
	if seal == nil || len(eventIDs) == 0 {
		return map[int64]bool{}, nil
	}
	if seal.closed != nil {
		return seal.closed, nil
	}
	wanted := uniqueInt64s(eventIDs)
	if len(wanted) > closedEventSubsetLimit {
		if err := seal.loadOnConn(ctx, c); err != nil {
			return nil, fmt.Errorf("read the closed events: %w", err)
		}
		return seal.closed, nil
	}
	invByBlock, toCheck, err := linkedBlockInvitationsOnConn(ctx, c, wanted)
	if err != nil {
		return nil, err
	}
	if len(toCheck) > closedEventSubsetLimit {
		if err := seal.loadOnConn(ctx, c); err != nil {
			return nil, fmt.Errorf("read the closed events: %w", err)
		}
		return seal.closed, nil
	}
	among := " IN (" + joinInt64s(toCheck) + ")"
	events, err := rowMap(ctx, c, closingEventsSQL+" WHERE id"+among)
	if err != nil {
		return nil, fmt.Errorf("read the closed events: %w", err)
	}
	participants, err := partiesOnConn(ctx, c, " WHERE evenement_id"+among)
	if err != nil {
		return nil, fmt.Errorf("read the closed event participants: %w", err)
	}
	closed := map[int64]bool{}
	for _, row := range events {
		id := mustInt(row, "id")
		shut, err := seal.closedRowOnConn(ctx, c, row, participants[id])
		if err != nil {
			return nil, err
		}
		if shut {
			closed[id] = true
		}
	}
	propagateClosedBlocks(closed, invByBlock)
	return closed, nil
}

func listClosedEventMessagesOnConn(ctx context.Context, c *sql.Conn) (bool, error) {
	pairs, eventIDs, err := linkedEventMessagesOnConn(ctx, c)
	if err != nil || len(pairs) == 0 {
		return false, err
	}
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil || seal == nil {
		return false, err
	}
	closed, err := closedEventSubsetOnConn(ctx, c, seal, eventIDs)
	if err != nil || len(closed) == 0 {
		return false, err
	}
	msgSet := map[int64]bool{}
	for _, pair := range pairs {
		if closed[pair.eventID] {
			msgSet[pair.messageID] = true
		}
	}
	if len(msgSet) == 0 {
		return false, nil
	}
	msgIDs := slices.Sorted(maps.Keys(msgSet))
	for _, stmt := range idInserts("visum_closed_event_message", msgIDs) {
		if _, err := c.ExecContext(ctx, stmt); err != nil {
			return false, fmt.Errorf("list the messages of closed events: %w", err)
		}
	}
	return true, nil
}

func canSeal(ctx context.Context, c *sql.Conn) (bool, error) {
	var found bool
	if err := c.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM pragma_table_info('personne','main') WHERE name='scelle_le'").Scan(&found); err != nil {
		return false, fmt.Errorf("check that persons can be sealed: %w", err)
	}
	return found, nil
}

func closedEventMessagesOnConn(ctx context.Context, c *sql.Conn) (map[int64]bool, error) {
	ids := map[int64]bool{}
	err := eachRow(ctx, c, "SELECT id FROM "+closedEventMessagesTable, func(scan scanFunc) error {
		var id int64
		if err := scan(&id); err != nil {
			return err
		}
		ids[id] = true
		return nil
	})
	return ids, err
}

func holdMessagesOnConn(ctx context.Context, c *sql.Conn, held []core.WakeupMessage, now string) error {
	for _, m := range held {
		if err := postponeMessageOnConn(ctx, c, m, now); err != nil {
			return err
		}
	}
	return nil
}

func postponeMessageOnConn(ctx context.Context, c *sql.Conn, m core.WakeupMessage, at string) error {
	encoded, err := core.EncodePostponedMessage(m)
	if err != nil {
		return err
	}
	if _, err := c.ExecContext(ctx,
		"UPDATE message SET reveil_reporte_le=?, reveil_reporte_info=? WHERE id=?", at, encoded, m.ID); err != nil {
		return fmt.Errorf("record postponed message #%d: %w", m.ID, err)
	}
	return nil
}
