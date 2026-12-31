//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	"github.com/human-in-command/visum/internal/core"
)

const organizerMailKey = "organisateur:"

func organizerMailSQL(eventID string) string {
	return "(SELECT valeur FROM main.curseur WHERE systeme='agenda' AND compte_id=0 AND cle='" +
		organizerMailKey + "'||" + eventID + ")"
}

func saveOrganizerMailOnConn(ctx context.Context, c *sql.Conn, eventID int64, mail, now string) error {
	address := core.OrganizerAddress(mail)
	if address == "" {
		return nil
	}
	return setCursorOnConn(ctx, c, "agenda", organizerMailKey+strconv.FormatInt(eventID, 10), address, 0, now)
}

func dropOrganizerMailOnConn(ctx context.Context, c *sql.Conn, eventID int64) error {
	if _, err := c.ExecContext(ctx, "DELETE FROM main.curseur WHERE systeme='agenda' AND compte_id=0 AND cle=?",
		organizerMailKey+strconv.FormatInt(eventID, 10)); err != nil {
		return fmt.Errorf("forget the organizer address of event #%d: %w", eventID, err)
	}
	return nil
}

func organizerMailOnConn(ctx context.Context, c *sql.Conn, eventID int64) (string, error) {
	row, err := oneRow(ctx, c, "SELECT valeur FROM main.curseur WHERE systeme='agenda' AND compte_id=0 AND cle=?",
		organizerMailKey+strconv.FormatInt(eventID, 10))
	if err != nil || row == nil {
		return "", err
	}
	return rowString(row, "valeur"), nil
}
