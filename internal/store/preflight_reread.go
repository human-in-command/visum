// Reading a pre-flight's conversation again before it is confirmed (ported from `relire_discussion` and `noter_montres`
// of `assistant/services_preflight.py`): the rows it reads in the database, the one read at the source, and the note
// that messages were shown. The decision is `core.EvaluateMoved`; nothing here decides.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// PreflightChannel is a channel as a pre-flight reads it.
type PreflightChannel struct {
	ID        int64
	Type      string
	Ref       string
	System    string
	AccountID *int64
	SpaceID   *int64
	Title     string
}

// PreflightChannelOf reads a channel by its id, nil when there is none.
func (d *DB) PreflightChannelOf(ctx context.Context, id int64) (*PreflightChannel, error) {
	var channel *PreflightChannel
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", id)
		if err != nil || row == nil {
			return err
		}
		channel = &PreflightChannel{ID: id, Type: rowString(row, "type"), Ref: rowString(row, "ref_externe"),
			System: rowString(row, "systeme"), AccountID: intPtr(row, "compte_id"), SpaceID: intPtr(row, "espace_id"),
			Title: rowString(row, "titre")}
		return nil
	})
	return channel, err
}

// AccountOfID reads the slug and the provider of a stored account; ok is false when there is none.
func (d *DB) AccountOfID(ctx context.Context, id int64) (slug, provider string, ok bool, err error) {
	err = d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT slug, provider FROM compte WHERE id=?", id)
		if err != nil || row == nil {
			return err
		}
		slug, provider, ok = rowString(row, "slug"), rowString(row, "provider"), true
		return nil
	})
	return slug, provider, ok, err
}

// refChunk is how many references a query takes at once, as Python does.
const refChunk = 200

// placeholders is n question marks, comma separated.
func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

// chunked runs a query for the references by chunks of refChunk.
func chunked(refs []string, run func(chunk []string) error) error {
	for start := 0; start < len(refs); start += refChunk {
		if err := run(refs[start:min(start+refChunk, len(refs))]); err != nil {
			return err
		}
	}
	return nil
}

// KnownMessageTimes is, for each reference already collected, the instant it entered the database.
func (d *DB) KnownMessageTimes(ctx context.Context, refs []string) (map[string]string, error) {
	known := map[string]string{}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return chunked(refs, func(chunk []string) error {
			rows, err := rowMap(ctx, c, "SELECT ref_message, cree_le FROM message WHERE ref_message IN ("+
				placeholders(len(chunk))+")", stringArgs(chunk)...)
			for _, row := range rows {
				known[rowString(row, "ref_message")] = rowString(row, "cree_le")
			}
			return err
		})
	})
	return known, err
}

// agentSenders are the senders that never count as the owner (`emetteur.DE_AGENT`).
var agentSenders = map[string]bool{"assistant": true, "assistant_presume": true}

// AgentMessageRefs is, among the references, the ones the application or the agent wrote (`_ids_de_l_agent`).
func (d *DB) AgentMessageRefs(ctx context.Context, refs []string) ([]string, error) {
	var found []string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return chunked(refs, func(chunk []string) error {
			marks := placeholders(len(chunk))
			sent, err := rowMap(ctx, c, "SELECT ref_message FROM envoi WHERE ref_message IN ("+marks+")", stringArgs(chunk)...)
			if err != nil {
				return err
			}
			for _, row := range sent {
				found = append(found, rowString(row, "ref_message"))
			}
			stored, err := rowMap(ctx, c, "SELECT ref_message, emetteur FROM message WHERE ref_message IN ("+marks+")",
				stringArgs(chunk)...)
			for _, row := range stored {
				if agentSenders[rowString(row, "emetteur")] {
					found = append(found, rowString(row, "ref_message"))
				}
			}
			return err
		})
	})
	return found, err
}

// ParseShownRefs reads the stored list of the references already shown; anything else is an empty list.
func ParseShownRefs(stored string) []string {
	var refs []string
	if json.Unmarshal([]byte(stored), &refs) != nil {
		return nil
	}
	return refs
}

// NoteShown records that these messages were shown and that the pre-flight is to be confirmed again (`noter_montres`).
// Seen are the references already noted; the new ones are added to them once each.
func (d *DB) NoteShown(ctx context.Context, id int64, seen, shown []string, now string) error {
	refs := append([]string{}, seen...)
	for _, ref := range shown {
		if !containsRef(refs, ref) {
			refs = append(refs, ref)
		}
	}
	items := make([]core.Value, len(refs))
	for i, ref := range refs {
		items[i] = core.StringValue(ref)
	}
	encoded, err := core.PythonJSON(core.ListValue(items))
	if err != nil {
		return fmt.Errorf("note shown messages of pre-flight #%d: %w", id, err)
	}
	return d.tx(ctx, func(c *sql.Conn) error {
		_, err := c.ExecContext(ctx, "UPDATE preflight SET messages_vus=?, relu_le=?, a_reconfirmer=1 WHERE id=?", encoded, now, id)
		return err
	})
}

func containsRef(refs []string, ref string) bool {
	for _, r := range refs {
		if r == ref {
			return true
		}
	}
	return false
}

// RereadRequest is the conversation to read again at its source.
type RereadRequest struct {
	Ref      string
	Since    string // the instant from which the source is read
	OpenedAt string // the opening of the pre-flight
	Seen     []string
}

// rereadLimit is how many messages a chat is read for, as Python does.
const rereadLimit = 50

// RereadChat reads a chat again at its source and sorts what it finds (`relire_discussion`, chats). The caller turns
// a failure into the warning.
func (d *DB) RereadChat(ctx context.Context, connector core.ConnectorRead, req RereadRequest) (core.RereadSplit, error) {
	read, err := connector.ReadChat(ctx, core.ChatQuery{Ref: req.Ref, After: req.Since, Limit: rereadLimit})
	if err != nil {
		return core.RereadSplit{}, err
	}
	messages := core.RereadFromSource(read)
	refs := make([]string, 0, len(messages))
	for _, m := range messages {
		if m.Ref != "" {
			refs = append(refs, m.Ref)
		}
	}
	known, err := d.KnownMessageTimes(ctx, refs)
	if err != nil {
		return core.RereadSplit{}, err
	}
	agent, err := d.AgentMessageRefs(ctx, refs)
	if err != nil {
		return core.RereadSplit{}, err
	}
	return core.SplitReread(messages, req.Since, req.OpenedAt, req.Seen, known, agent), nil
}
