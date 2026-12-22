// The native write of `message qualify` (ported from `message_qualifier` in `assistant/services_etat.py`
// and from `assistant/services_suite.py`): one transaction sets the topic, the case and the retry date
// of a message, writes its status (or the "no answer needed" closure), and declares the follow-up (the
// ticket link, the journal line of what is to be done, and the history line tying them). Every
// reference is already resolved and every refusal already given before the transaction opens.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// QualifyMessage is what `message qualify` reads of one message (the row it may change and the
// facts `required_actions` looks at).
type QualifyMessage struct {
	ID             int64
	ChannelID      int64
	ChannelType    string
	AuthorPersonID *int64
	TopicID        *int64
	CaseID         *int64
	Sender         *string
	Status         string
	RetryAt        *string
	HasAttachments bool
	// FollowUp is true when a follow-up is declared on the message (`services_suite.courante`).
	FollowUp bool
}

// Required is what `required_actions` reads of this message.
func (m QualifyMessage) Required() RequiredMessage {
	return RequiredMessage{ID: m.ID, ChannelID: m.ChannelID, ChannelType: m.ChannelType,
		AuthorPersonID: m.AuthorPersonID, TopicID: m.TopicID, Sender: m.Sender, Status: m.Status,
		HasAttachments: m.HasAttachments}
}

// QualifyRead reads one message for `message qualify`; ErrMessageNotFound names the absent id.
func (d *DB) QualifyRead(ctx context.Context, id int64) (QualifyMessage, error) {
	var out QualifyMessage
	found := false
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		out, found, rerr = qualifyReadOnConn(ctx, c, id)
		return rerr
	})
	if err != nil {
		return QualifyMessage{}, err
	}
	if !found {
		return QualifyMessage{}, fmt.Errorf("%w: #%d", ErrMessageNotFound, id)
	}
	return out, nil
}

func qualifyReadOnConn(ctx context.Context, c *sql.Conn, id int64) (QualifyMessage, bool, error) {
	row, err := oneRow(ctx, c, `SELECT m.id, m.canal_id, m.auteur_personne_id, m.sujet_id, m.dossier_id, m.emetteur,
        m.statut, m.echeance_relance, m.a_pieces, c.type AS canal_type
        FROM message m LEFT JOIN canal c ON c.id=m.canal_id WHERE m.id=?`, id)
	if err != nil || row == nil {
		return QualifyMessage{}, false, err
	}
	current, err := currentFollowUpOnConn(ctx, c, id)
	if err != nil {
		return QualifyMessage{}, false, err
	}
	return QualifyMessage{ID: mustInt(row, "id"), ChannelID: rowIntValue(row, "canal_id"),
		ChannelType: rowString(row, "canal_type"), AuthorPersonID: intPtr(row, "auteur_personne_id"),
		TopicID: intPtr(row, "sujet_id"), CaseID: intPtr(row, "dossier_id"), Sender: textPtr(row, "emetteur"),
		Status: rowString(row, "statut"), RetryAt: textPtr(row, "echeance_relance"),
		HasAttachments: rowIntValue(row, "a_pieces") != 0, FollowUp: current != ""}, true, nil
}

// currentFollowUpOnConn is the history value of the follow-up declared on a message: a journal id, "" when none
// (`services_suite.courante`).
func currentFollowUpOnConn(ctx context.Context, c *sql.Conn, messageID int64) (string, error) {
	row, err := oneRow(ctx, c, "SELECT apres FROM historique WHERE table_nom='message' AND ligne_id=? AND champ='suite' "+
		"ORDER BY id DESC LIMIT 1", messageID)
	if err != nil || row == nil {
		return "", err
	}
	return rowString(row, "apres"), nil
}

// GroupLinesFor is `lignes_groupes_lus` for these conversations: the line to say for each group still to decide.
func (d *DB) GroupLinesFor(ctx context.Context, channels []int64, tr *core.Translator) ([]string, error) {
	var lines []string
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var rerr error
		lines, rerr = newGroupLinesOnConn(ctx, c, 0, channels, d.nowISO(), tr)
		return rerr
	})
	return lines, err
}

// MessageQualifyInput is one resolved `message qualify` gesture.
type MessageQualifyInput struct {
	ID          int64
	Status      string  // "" leaves the status alone
	NoReply     bool    // closes the message with the coded reason, even when it is closed already
	Reason      *string // the agent's own words (`--reason`)
	SetTopic    bool
	TopicID     int64 // 0 clears the topic
	SetCase     bool
	CaseID      int64 // 0 clears the case
	SetRetry    bool
	RetryAt     string // UTC ISO; "" clears the date
	RetryClosed bool   // the date was cleared with `none`: the declared follow-up ends too
	Todo        string
	Ticket      string
	ParoleID    int64
	By          string
	Now         string
}

// MessageQualifyResult is the message as the write left it.
type MessageQualifyResult struct {
	Modified []string
	After    QualifyMessage
}

// MessageQualify writes one gesture in one transaction (`message_qualifier`).
func (d *DB) MessageQualify(ctx context.Context, in MessageQualifyInput) (MessageQualifyResult, error) {
	before, err := d.QualifyRead(ctx, in.ID)
	if err != nil {
		return MessageQualifyResult{}, err
	}
	writeStatus, err := d.qualifyWritesStatus(ctx, in, before)
	if err != nil {
		return MessageQualifyResult{}, err
	}
	res := MessageQualifyResult{Modified: []string{}}
	err = d.tx(ctx, func(c *sql.Conn) error {
		changed, cerr := d.updateTracedOnConn(ctx, c, "message", in.ID, in.By, in.ParoleID, qualifyChanges(in)...)
		if cerr != nil {
			return cerr
		}
		for _, f := range changed {
			res.Modified = append(res.Modified, f.Name)
		}
		wrote, serr := d.qualifyStatusOnConn(ctx, c, in, writeStatus)
		if serr != nil {
			return serr
		}
		if wrote {
			res.Modified = append(res.Modified, "statut")
		}
		return d.qualifyFollowUpOnConn(ctx, c, in, before)
	})
	if err != nil {
		return MessageQualifyResult{}, err
	}
	res.After, err = d.QualifyRead(ctx, in.ID)
	return res, err
}

// qualifyChanges are the columns the gesture sets, in the order of the reference.
func qualifyChanges(in MessageQualifyInput) []Field {
	changes := []Field{}
	if in.SetTopic {
		changes = append(changes, Field{Name: "sujet_id", Value: optionalID(in.TopicID)},
			Field{Name: "sujet_source", Value: "explicite"}) //nolint:misspell // stored source value, shared with Python
	}
	if in.SetCase {
		changes = append(changes, Field{Name: "dossier_id", Value: optionalID(in.CaseID)})
	}
	if in.SetRetry {
		retry := any(nil)
		if in.RetryAt != "" {
			retry = in.RetryAt
		}
		changes = append(changes, Field{Name: "echeance_relance", Value: retry})
	}
	return changes
}

func optionalID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// qualifyWritesStatus decides whether the status line is written (`_qualifier_statut_message`): the same
// status is written again only to settle a `to_confirm` message (visum#132).
func (d *DB) qualifyWritesStatus(ctx context.Context, in MessageQualifyInput, before QualifyMessage) (bool, error) {
	if in.NoReply || in.Status == "" {
		return false, nil
	}
	if in.Status != before.Status {
		return true, nil
	}
	why, err := d.TriageWhy(ctx, []int64{in.ID}, TriageOptions{})
	if err != nil {
		return false, err
	}
	return len(why) > 0 && why[0].State != nil && *why[0].State == core.StateToConfirm, nil
}

// qualifyStatusOnConn writes the status line: the closure of "no answer needed", or the status asked for.
func (d *DB) qualifyStatusOnConn(ctx context.Context, c *sql.Conn, in MessageQualifyInput, writeStatus bool) (bool, error) {
	switch {
	case in.NoReply: // written even on a message already closed: it answers the checkpoint
		return true, d.AddStateOnConn(ctx, c, "message_statut", in.ID, "clos", in.By,
			core.NoReplyReasonText(in.Reason), in.ParoleID, in.Now)
	case writeStatus:
		reason := ""
		if in.Reason != nil {
			reason = *in.Reason
		}
		return true, d.AddStateOnConn(ctx, c, "message_statut", in.ID, in.Status, in.By, reason, in.ParoleID, in.Now)
	}
	return false, nil
}

// qualifyFollowUpOnConn declares what the gesture says of the follow-up (`services_suite.noter`): the ticket
// link, the journal line of what is to be done with its history line, or the end of the declared follow-up.
func (d *DB) qualifyFollowUpOnConn(ctx context.Context, c *sql.Conn, in MessageQualifyInput, before QualifyMessage) error {
	if in.Ticket != "" {
		if _, err := linkOnConn(ctx, c, "message", in.ID, "tracker", core.DefaultLinkTypes["tracker"], in.Ticket, ""); err != nil {
			return err
		}
	}
	previous, err := currentFollowUpOnConn(ctx, c, in.ID)
	if err != nil {
		return err
	}
	var prior any
	if previous != "" {
		prior = previous
	}
	switch {
	case in.Todo != "":
		topic, caseID := before.TopicID, before.CaseID
		if in.SetTopic {
			topic = idPtr(in.TopicID)
		}
		if in.SetCase {
			caseID = idPtr(in.CaseID)
		}
		journalID, err := d.insertTracedOnConn(ctx, c, "journal", in.By, 0, false,
			Field{Name: "le", Value: in.Now}, Field{Name: "type", Value: "operation"}, //nolint:misspell // stored journal type, shared with Python
			Field{Name: "titre", Value: in.Todo}, Field{Name: "message_id", Value: in.ID},
			Field{Name: "dossier_id", Value: ptrValue(caseID)}, Field{Name: "sujet_id", Value: ptrValue(topic)},
			Field{Name: "parole_id", Value: nullInt64(in.ParoleID)},
			Field{Name: "ticket", Value: nullString(in.Ticket)})
		if err != nil {
			return err
		}
		return d.historizeOnConn(ctx, c, "message", in.ID, "suite", prior, journalID, in.By, in.ParoleID)
	case in.RetryClosed && previous != "":
		return d.historizeOnConn(ctx, c, "message", in.ID, "suite", prior, nil, in.By, in.ParoleID)
	}
	return nil
}

func idPtr(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

func ptrValue(id *int64) any {
	if id == nil {
		return nil
	}
	return *id
}
