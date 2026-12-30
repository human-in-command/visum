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

type LinkHit struct {
	Link          int64   `json:"link"`
	Value         string  `json:"value"`
	Type          string  `json:"type"`
	Caption       *string `json:"caption"`
	Object        string  `json:"object"`
	ObjectCaption *string `json:"object_caption"`
}

type LinkMessageLine struct {
	ID         int64   `json:"id"`
	ReceivedAt *string `json:"received_at_local"`
	Subject    *string `json:"subject"`
	Status     string  `json:"status"`
}

type LinkLogLine struct {
	ID    int64   `json:"id"`
	At    *string `json:"at"`
	Title string  `json:"title"`
}

type LinkSearchResult struct {
	System   string            `json:"system"`
	Value    string            `json:"value"`
	Links    []LinkHit         `json:"links"`
	Messages []LinkMessageLine `json:"messages,omitempty"`
	Log      []LinkLogLine     `json:"log,omitempty"`
}

// A table outside this list has no caption and never reaches SQL.
var objectCaptionFields = map[string]string{
	"personne": "nom", "dossier": "titre", "sujet": "libelle", "message": "objet", "canal": "titre",
}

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

func escapeLike(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, "%", `\%`)
	value = strings.ReplaceAll(value, "_", `\_`)
	return value
}

// Keeps links to anything sealed (person, conversation, message, attachment, proposal, log, sealed-only
// case) out of `link search`: their values (ticket keys, URLs) derive from the sealed exchange.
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
		found, err := appendLinkHitsOnConn(ctx, c, &result)
		if err != nil {
			return err
		}
		hasTicket, linkedCase, err := linkSearchCasesOnConn(ctx, c, found, loc, &result)
		if err != nil {
			return err
		}
		if system == "tracker" || hasTicket {
			if err := appendLinkLogOnConn(ctx, c, loc, &result,
				"SELECT id, le, titre FROM journal WHERE ticket=? AND "+unsealedJournalCondition("journal")+
					" ORDER BY le DESC LIMIT 10", value); err != nil {
				return err
			}
		}
		// The block stands even empty: the router must tell an empty block from an absent one.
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

func linkSearchCasesOnConn(ctx context.Context, c *sql.Conn, found []foundLink, loc *time.Location,
	result *LinkSearchResult) (bool, bool, error) {
	hasTicket, linkedCase := false, false
	for _, link := range found {
		if link.kind == "ticket" {
			hasTicket = true
		}
		if link.table != "dossier" {
			continue
		}
		linkedCase = true
		if err := appendCaseTrailOnConn(ctx, c, link.object, loc, result); err != nil {
			return false, false, err
		}
	}
	return hasTicket, linkedCase, nil
}

type foundLink struct {
	table  string
	object int64
	kind   string
}

func appendLinkHitsOnConn(ctx context.Context, c *sql.Conn, result *LinkSearchResult) ([]foundLink, error) {
	rows, err := rowMap(ctx, c,
		`SELECT * FROM lien WHERE systeme=? AND (valeur=? OR valeur LIKE ? ESCAPE '\') AND `+linkUnsealedObjectSQL+` ORDER BY id`,
		result.System, result.Value, "%"+escapeLike(result.Value)+"%")
	if err != nil {
		return nil, err
	}
	found := []foundLink{}
	for _, row := range rows {
		table := rowString(row, "objet_table")
		objectID := mustInt(row, "objet_id")
		caption, err := objectCaption(ctx, c, table, objectID)
		if err != nil {
			return nil, err
		}
		result.Links = append(result.Links, LinkHit{
			Link: mustInt(row, "id"), Value: rowString(row, "valeur"), Type: rowString(row, "type"),
			Caption: textPtr(row, "libelle"),
			Object:  fmt.Sprintf("%s:%d", table, objectID), ObjectCaption: caption,
		})
		found = append(found, foundLink{table: table, object: objectID, kind: rowString(row, "type")})
	}
	return found, nil
}

func appendCaseTrailOnConn(ctx context.Context, c *sql.Conn, caseID int64, loc *time.Location,
	result *LinkSearchResult) error {
	messageRows, err := rowMap(ctx, c,
		"SELECT id, recu_le, objet, statut FROM message WHERE dossier_id=? AND "+unsealedMessageCondition("message")+" ORDER BY recu_le DESC LIMIT 10", caseID)
	if err != nil {
		return err
	}
	for _, row := range messageRows {
		result.Messages = append(result.Messages, LinkMessageLine{
			ID: mustInt(row, "id"), ReceivedAt: localPtr(rowString(row, "recu_le"), loc),
			Subject: textPtr(row, "objet"), Status: rowString(row, "statut"),
		})
	}
	return appendLinkLogOnConn(ctx, c, loc, result,
		"SELECT id, le, titre FROM journal WHERE dossier_id=? AND "+unsealedJournalCondition("journal")+
			" ORDER BY le DESC LIMIT 10", caseID)
}

func appendLinkLogOnConn(ctx context.Context, c *sql.Conn, loc *time.Location, result *LinkSearchResult,
	query string, arg any) error {
	logRows, err := rowMap(ctx, c, query, arg)
	if err != nil {
		return err
	}
	for _, row := range logRows {
		result.Log = append(result.Log, LinkLogLine{
			ID: mustInt(row, "id"), At: localPtr(rowString(row, "le"), loc), Title: rowString(row, "titre"),
		})
	}
	return nil
}
