// The mode is locked in the same transaction as the write of the entry.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

type RegisterNoteInput struct {
	MessageID   int64
	Text        *string
	Options     *string
	Judgment    string
	Reason      string
	By          string
	Now         string
	DefaultMark string
	// Set for a proposal only: empty, the action is "rien" and no tone check is stored.
	Action    string
	ToneCheck *string
}

type RegisterNoteResult struct {
	ProposalID int64
	Send       string
	Mark       string
	RuleID     *int64
}

func (d *DB) RegisterNote(ctx context.Context, in RegisterNoteInput) (RegisterNoteResult, error) {
	defaultMark, err := checkedDefaultMark(in.DefaultMark)
	if err != nil {
		return RegisterNoteResult{}, err
	}
	var out RegisterNoteResult
	err = d.tx(ctx, func(c *sql.Conn) error {
		message, err := oneRow(ctx, c, "SELECT * FROM message WHERE id=?", in.MessageID)
		if err != nil {
			return err
		}
		if message == nil {
			return fmt.Errorf("%w: #%d", ErrMessageNotFound, in.MessageID)
		}
		channel, err := oneRow(ctx, c, "SELECT * FROM canal WHERE id=?", mustInt(message, "canal_id"))
		if err != nil {
			return err
		}
		if channel == nil {
			return fmt.Errorf("%w: channel #%d of message #%d", ErrRowNotFound, mustInt(message, "canal_id"), in.MessageID)
		}
		mode, interlocutors, err := d.lockMessageMode(ctx, c, message, channel, in.Now, defaultMark)
		if err != nil {
			return err
		}
		out = RegisterNoteResult{Send: mode.Send, Mark: mode.Mark, RuleID: mode.ShownRuleID()}
		out.ProposalID, err = d.reuseOrCreateEntry(ctx, c, message, channel, mode, interlocutors, in)
		return err
	})
	return out, err
}

func (d *DB) lockMessageMode(ctx context.Context, c *sql.Conn, message, channel map[string]any, now,
	defaultMark string) (core.SendMode, []core.SendInterlocutor, error) {
	return d.lockMessageModeWith(ctx, c, message, channel, nil, now, defaultMark,
		func(mode core.SendMode, channelType string, msg core.MessageForAuto, answeredAfter bool) core.SendMode {
			return core.RegisterMessageMode(mode, channelType, msg, answeredAfter)
		})
}

type modeFinisher func(mode core.SendMode, channelType string, msg core.MessageForAuto, answeredAfter bool) core.SendMode

func (d *DB) lockMessageModeWith(ctx context.Context, c *sql.Conn, message, channel map[string]any, declared *int64,
	now, defaultMark string, finish modeFinisher) (core.SendMode, []core.SendInterlocutor, error) {
	if _, err := d.expireDueMandatesOnConn(ctx, c, now); err != nil {
		return core.SendMode{}, nil, err
	}
	rules, err := d.modeRulesOnConn(ctx, c, now)
	if err != nil {
		return core.SendMode{}, nil, err
	}
	interlocutors, err := governanceInterlocutors(ctx, c, channel, intPtr(message, "auteur_personne_id"))
	if err != nil {
		return core.SendMode{}, nil, err
	}
	channelID := mustInt(channel, "id")
	channelType := rowString(channel, "type")
	var topicID *int64
	if rowString(message, "sujet_source") == "explicite" { //nolint:misspell // stored topic source, shared with Python
		topicID = intPtr(message, "sujet_id")
	}
	sendCtx := core.SendContext{ChannelID: &channelID, ChannelType: &channelType, TopicID: topicID,
		Interlocutors: interlocutors}
	mode := core.WithDeclaredTopic(core.ResolveSendMode(rules, sendCtx, defaultMark), rules, sendCtx, declared, defaultMark)
	answeredAfter, err := answeredAfterRecu(ctx, c, channelID, rowString(message, "recu_le"))
	if err != nil {
		return core.SendMode{}, nil, err
	}
	fromOwner := mustInt(message, "de_titulaire") != 0
	if author, ok := mapInt(message, "auteur_personne_id"); ok && !fromOwner {
		person, err := oneRow(ctx, c, "SELECT est_titulaire FROM personne WHERE id=?", author)
		if err != nil {
			return core.SendMode{}, nil, err
		}
		fromOwner = person != nil && mustInt(person, "est_titulaire") != 0
	}
	mode = finish(mode, channelType, core.MessageForAuto{ID: mustInt(message, "id"),
		Status: rowString(message, "statut"), Sender: textPtr(message, "emetteur"), FromOwner: fromOwner}, answeredAfter)
	return mode, interlocutors, nil
}

func (d *DB) reuseOrCreateEntry(ctx context.Context, c *sql.Conn, message, channel map[string]any, mode core.SendMode,
	interlocutors []core.SendInterlocutor, in RegisterNoteInput) (int64, error) {
	values := []Field{
		{Name: "texte", Value: textPtrValue(in.Text)},
		{Name: "options", Value: textPtrValue(in.Options)},
		{Name: "regle_mode_id", Value: nullableInt64Arg(mode.RuleID)},
		{Name: "envoi_calcule", Value: mode.Send},
		{Name: "marque_calculee", Value: mode.Mark},
		{Name: "jugement_auto", Value: in.Judgment},
		{Name: "jugement_raison", Value: in.Reason},
		{Name: "action", Value: entryAction(in.Action)},
	}
	if in.ToneCheck != nil {
		values = append(values, Field{Name: "tone_check", Value: *in.ToneCheck})
	}
	previous, err := oneRow(ctx, c, "SELECT id, client_key_id FROM proposition WHERE message_id=? AND action='rien' AND etat='ouverte' "+
		"ORDER BY id DESC LIMIT 1", in.MessageID)
	if err != nil {
		return 0, err
	}
	if previous != nil {
		id := mustInt(previous, "id")
		if creator, _ := mapInt(previous, creatorKeyColumn); !core.MayRewriteEntry(creator, d.keyCaller) {
			return 0, d.requireCreatorOnConn(ctx, c, core.Designation{Table: core.OwnedProposal, ID: id}, false, core.ApprovalDeclare)
		}
		if _, err := d.updateTracedOnConn(ctx, c, "proposition", id, in.By, 0, values...); err != nil {
			return id, err
		}
		// The creator is this caller's key, none without one. Not journaled.
		_, err := c.ExecContext(ctx, "UPDATE main.proposition SET client_key_id=? WHERE id=?", nullInt64(d.keyCaller.ID), id)
		return id, err
	}
	recipients, err := d.entryRecipients(ctx, c, interlocutors, rowString(message, "auteur_nom"))
	if err != nil {
		return 0, err
	}
	values = append(values, Field{Name: "message_id", Value: in.MessageID},
		Field{Name: "canal_id", Value: mustInt(channel, "id")}, Field{Name: "destinataires", Value: recipients})
	return d.insertTracedOnConn(ctx, c, "proposition", in.By, 0, false, values...)
}

func (d *DB) entryRecipients(ctx context.Context, c *sql.Conn, interlocutors []core.SendInterlocutor,
	authorName string) (string, error) {
	names := []string{}
	for _, who := range interlocutors {
		if who.PersonID == nil {
			continue
		}
		person, err := oneRow(ctx, c, "SELECT nom FROM personne WHERE id=?", *who.PersonID)
		if err != nil {
			return "", err
		}
		if person != nil {
			names = append(names, rowString(person, "nom"))
		}
	}
	return core.RegisterRecipients(names, authorName), nil
}

func entryAction(action string) string {
	if action == "" {
		return "rien" //nolint:misspell // stored action, shared with Python
	}
	return action
}
