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
	"slices"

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
				placeHolders(len(chunk))+")", stringArgs(chunk)...)
			for _, row := range rows {
				known[rowString(row, "ref_message")] = rowString(row, "cree_le")
			}
			return err
		})
	})
	return known, err
}

// AgentMessageRefs is, among the references, the ones the application or the agent wrote (`_ids_de_l_agent`).
func (d *DB) AgentMessageRefs(ctx context.Context, refs []string) ([]string, error) {
	var found []string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		return chunked(refs, func(chunk []string) error {
			marks := placeHolders(len(chunk))
			sent, err := rowMap(ctx, c, "SELECT ref_message FROM main.envoi WHERE ref_message IN ("+marks+")", stringArgs(chunk)...)
			if err != nil {
				return err
			}
			for _, row := range sent {
				found = append(found, rowString(row, "ref_message"))
			}
			stored, err := rowMap(ctx, c, "SELECT ref_message, emetteur FROM message WHERE ref_message IN ("+marks+")",
				stringArgs(chunk)...)
			for _, row := range stored {
				if slices.Contains(core.AgentSenders, rowString(row, "emetteur")) {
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
		if !slices.Contains(refs, ref) {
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
		_, err := c.ExecContext(ctx, "UPDATE main.preflight SET messages_vus=?, relu_le=?, a_reconfirmer=1 WHERE id=?", encoded, now, id)
		return err
	})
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

// ReadChatSource reads a chat again at its source (`relire_discussion`, chats). Only this read may become a warning:
// the caller turns its failure into "the conversation could not be read again".
func ReadChatSource(ctx context.Context, connector core.ConnectorRead, req RereadRequest) ([]core.RereadMessage, error) {
	read, err := connector.ReadChat(ctx, core.ChatQuery{Ref: req.Ref, After: req.Since, Limit: rereadLimit})
	if err != nil {
		return nil, err
	}
	return core.RereadFromSource(read), nil
}

// ReadConversationSource reads a mail conversation again at its source (`relire_discussion`, `lire_conversation`).
// When the connector does not implement ConnectorConversations, supported is false (`reread_unsupported`).
func ReadConversationSource(ctx context.Context, connector core.ConnectorRead, req RereadRequest) ([]core.RereadMessage, bool, error) {
	conv, ok := connector.(core.ConnectorConversations)
	if !ok {
		return nil, false, nil
	}
	read, err := conv.ReadConversation(ctx, core.ChatQuery{Ref: req.Ref, After: req.Since})
	if err != nil {
		return nil, true, err
	}
	filtered := make([]core.SourceMessage, 0, len(read))
	for _, m := range read {
		if m.ReceivedAt != "" && m.ReceivedAt > req.Since {
			filtered = append(filtered, m)
		}
	}
	return core.RereadFromSource(filtered), true, nil
}

// SplitRereadMessages sorts what was read again with the database: the messages already collected and the ones the
// application wrote. A failure here is a failure of the database and stops the command, never a warning.
func (d *DB) SplitRereadMessages(ctx context.Context, messages []core.RereadMessage, req RereadRequest) (core.RereadSplit, error) {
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

// HasExactMembersGuard reports whether an active `membres_exacts` guard covers this channel (`membres_a_confirmer`).
func (d *DB) HasExactMembersGuard(ctx context.Context, channelID int64) (bool, error) {
	guarded := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT 1 FROM canal_garde WHERE canal_id=? AND type='membres_exacts' AND valide_au IS NULL",
			channelID)
		if err != nil {
			return err
		}
		guarded = row != nil
		return nil
	})
	return guarded, err
}
