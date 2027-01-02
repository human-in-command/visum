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

const (
	closedEventStampTable = "temp.visum_closed_event_stamp"
	sealedChannelsTable   = "temp.visum_sealed_channel"
	sealedChannelsDDL     = "CREATE TEMP TABLE IF NOT EXISTS visum_sealed_channel (id INTEGER PRIMARY KEY)"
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
			if err := listClosedEventMessagesOnConn(ctx, c); err != nil {
				return err
			}
			if err := fillSealedChannelsOnConn(ctx, c); err != nil {
				return err
			}
			if err := listShownTitlesOnConn(ctx, c); err != nil {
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
	return fillSealedChannelsOnConn(ctx, c)
}

func listClosedEventMessagesOnConn(ctx context.Context, c *sql.Conn) error {
	seal, err := agendaSealOnConn(ctx, c)
	if err != nil || seal == nil {
		return err
	}
	if err := seal.loadOnConn(ctx, c); err != nil {
		return fmt.Errorf("read the closed events: %w", err)
	}
	if len(seal.closed) == 0 {
		return nil
	}
	ids := make([]string, 0, len(seal.closed))
	for id := range seal.closed {
		ids = append(ids, strconv.FormatInt(id, 10))
	}
	if _, err := c.ExecContext(ctx, "INSERT OR IGNORE INTO "+closedEventMessagesTable+
		" SELECT m.id FROM main.lien ml JOIN main.lien el ON el.objet_table='evenement' AND el.systeme=ml.systeme "+
		"AND el.type=ml.type AND el.valeur=ml.valeur JOIN main.message m ON m.id=ml.objet_id "+
		"WHERE ml.objet_table='message' AND ml.type='event_id' AND substr(m.ref_message,1,4)='evt:' "+
		"AND el.objet_id IN ("+strings.Join(ids, ",")+")"); err != nil {
		return fmt.Errorf("list the messages of closed events: %w", err)
	}
	return nil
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
