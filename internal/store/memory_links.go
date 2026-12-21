// Finding everything linked to an external object (ported from `lien_chercher` of
// `assistant/services_memoire.py`): the links of a system and value, with the recent
// messages and log lines of a linked case, and the log lines of a ticket. Strictly
// read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// LinkHit is one link of a search.
type LinkHit struct {
	Link          int64   `json:"link"`
	Value         string  `json:"value"`
	Type          string  `json:"type"`
	Caption       *string `json:"caption"`
	Object        string  `json:"object"`
	ObjectCaption *string `json:"object_caption"`
}

// LinkMessageLine is one recent message of a linked case.
type LinkMessageLine struct {
	ID         int64   `json:"id"`
	ReceivedAt *string `json:"received_at_local"`
	Subject    *string `json:"subject"`
	Status     string  `json:"status"`
}

// LinkLogLine is one recent log line of a linked case or ticket.
type LinkLogLine struct {
	ID    int64   `json:"id"`
	At    *string `json:"at"`
	Title string  `json:"title"`
}

// LinkSearchResult is the answer of `link search`.
type LinkSearchResult struct {
	System   string            `json:"system"`
	Value    string            `json:"value"`
	Links    []LinkHit         `json:"links"`
	Messages []LinkMessageLine `json:"messages,omitempty"`
	Log      []LinkLogLine     `json:"log,omitempty"`
}

// objectCaptionFields is the readable column of each object table a link may name
// (`libelle_objet`): a table outside this list has no caption, and never reaches SQL.
var objectCaptionFields = map[string]string{
	"personne": "nom", "dossier": "titre", "sujet": "libelle", "message": "objet", "canal": "titre",
}

// objectCaption reads the readable name of a linked object, nil when it has none or is gone.
func objectCaption(ctx context.Context, c *sql.Conn, table string, id int64) (*string, error) {
	field, known := objectCaptionFields[table]
	if !known {
		return nil, nil
	}
	row, err := oneRow(ctx, c, fmt.Sprintf("SELECT %s AS l FROM %s WHERE id=?", field, table), id)
	if err != nil || row == nil {
		return nil, err
	}
	return textPtr(row, "l"), nil
}

// escapeLike escapes a value for a LIKE pattern with ESCAPE '\'.
func escapeLike(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, "%", `\%`)
	value = strings.ReplaceAll(value, "_", `\_`)
	return value
}

// linkUnsealedObjectSQL keeps links whose object names a sealed person, a sealed
// conversation, a sealed message or attachment, a sealed proposal or log entry, or a
// sealed-only case out of `link search`: their values (ticket keys, URLs) derive from the
// sealed exchange (links on purged messages and attachments go with the purge itself).
var linkUnsealedObjectSQL = "NOT ((" +
	"objet_table='personne' AND objet_id IN (" + sealedPersonIDsSQL + ")) " +
	"OR (objet_table='canal' AND objet_id IN (" + sealedChannelIDsSQL() + ")) " +
	"OR (objet_table='message' AND EXISTS (SELECT 1 FROM message lm WHERE lm.id=objet_id AND " +
	sealedMessageCondition("lm") + ")) " +
	"OR (objet_table='proposition' AND EXISTS (SELECT 1 FROM proposition lp WHERE lp.id=objet_id AND " +
	sealedProposalCondition("lp") + ")) " +
	"OR (objet_table='journal' AND EXISTS (SELECT 1 FROM journal lj WHERE lj.id=objet_id AND " +
	sealedJournalCondition("lj") + ")) " +
	"OR (objet_table='dossier' AND objet_id IN (" + sealedOnlyCaseIDsSQL() + ")) " +
	"OR (objet_table='piece' AND EXISTS (SELECT 1 FROM piece lpi JOIN message lpm ON lpm.id=lpi.message_id " +
	"WHERE lpi.id=objet_id AND " + sealedMessageCondition("lpm") + ")))"

// LinkSearch is `link search` (lien_chercher). connectorNames are the registered connector
// systems: with the fixed systems they are the documented link systems.
func (d *DB) LinkSearch(ctx context.Context, system, value string, connectorNames []string, loc *time.Location) (LinkSearchResult, error) {
	known := core.KnownLinkSystems(connectorNames)
	if !core.IsKnownLinkSystem(system, known) {
		return LinkSearchResult{}, fmt.Errorf("%w: %q (expected %s)", ErrUnknownLinkSystem, system, strings.Join(known, "|"))
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return LinkSearchResult{}, ErrEmptyLinkValue
	}
	result := LinkSearchResult{System: system, Value: value, Links: []LinkHit{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			`SELECT * FROM lien WHERE systeme=? AND (valeur=? OR valeur LIKE ? ESCAPE '\') AND `+linkUnsealedObjectSQL+` ORDER BY id`,
			system, value, "%"+escapeLike(value)+"%")
		if err != nil {
			return err
		}
		type rawLink struct {
			table  string
			object int64
			kind   string
		}
		raw := []rawLink{}
		for _, row := range rows {
			table := rowString(row, "objet_table")
			objectID := mustInt(row, "objet_id")
			caption, err := objectCaption(ctx, c, table, objectID)
			if err != nil {
				return err
			}
			result.Links = append(result.Links, LinkHit{
				Link: mustInt(row, "id"), Value: rowString(row, "valeur"), Type: rowString(row, "type"),
				Caption: textPtr(row, "libelle"),
				Object:  fmt.Sprintf("%s:%d", table, objectID), ObjectCaption: caption,
			})
			raw = append(raw, rawLink{table: table, object: objectID, kind: rowString(row, "type")})
		}
		// complements: per linked case, its recent messages and log lines, in link order
		for _, link := range raw {
			if link.table != "dossier" {
				continue
			}
			messageRows, err := rowMap(ctx, c,
				"SELECT id, recu_le, objet, statut FROM message WHERE dossier_id=? AND "+unsealedMessageCondition("message")+" ORDER BY recu_le DESC LIMIT 10", link.object)
			if err != nil {
				return err
			}
			for _, row := range messageRows {
				result.Messages = append(result.Messages, LinkMessageLine{
					ID: mustInt(row, "id"), ReceivedAt: localPtr(rowString(row, "recu_le"), loc),
					Subject: textPtr(row, "objet"), Status: rowString(row, "statut"),
				})
			}
			logRows, err := rowMap(ctx, c,
				"SELECT id, le, titre FROM journal WHERE dossier_id=? AND "+unsealedJournalCondition("journal")+
					" ORDER BY le DESC LIMIT 10", link.object)
			if err != nil {
				return err
			}
			for _, row := range logRows {
				result.Log = append(result.Log, LinkLogLine{
					ID: mustInt(row, "id"), At: localPtr(rowString(row, "le"), loc), Title: rowString(row, "titre"),
				})
			}
		}
		hasTicket := false
		for _, link := range raw {
			if link.kind == "ticket" {
				hasTicket = true
			}
		}
		if system == "tracker" || hasTicket {
			logRows, err := rowMap(ctx, c,
				"SELECT id, le, titre FROM journal WHERE ticket=? AND "+unsealedJournalCondition("journal")+
					" ORDER BY le DESC LIMIT 10", value)
			if err != nil {
				return err
			}
			for _, row := range logRows {
				result.Log = append(result.Log, LinkLogLine{
					ID: mustInt(row, "id"), At: localPtr(rowString(row, "le"), loc), Title: rowString(row, "titre"),
				})
			}
		}
		// a complement block stands as soon as it applies, even empty: `lien_chercher` sets the key
		// (`complements.setdefault(...)`), and the router must tell an empty block from an absent one
		linkedCase := false
		for _, link := range raw {
			if link.table == "dossier" {
				linkedCase = true
			}
		}
		if linkedCase && result.Messages == nil {
			result.Messages = []LinkMessageLine{}
		}
		if (linkedCase || system == "tracker" || hasTicket) && result.Log == nil {
			result.Log = []LinkLogLine{}
		}
		return nil
	})
	if err != nil {
		return LinkSearchResult{}, err
	}
	return result, nil
}
