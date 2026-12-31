//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"cmp"
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

type PreflightModeResult struct {
	Mode              core.SendMode
	CommitmentMandate bool
	MandateValue      core.Value
}

func (d *DB) PreflightModeFor(ctx context.Context, channel PreflightChannelFull, pids []int64, topicID *int64,
	msg *PreflightMessageRow, action string, isMail bool, defaultMark, now string, loc *time.Location,
	tr *core.Translator) (PreflightModeResult, error) {
	return d.preflightModeOf(ctx, channel, pids, topicID, msg, action, isMail, false, defaultMark, now, loc, tr)
}

func (d *DB) CalendarRulesModeFor(ctx context.Context, channel PreflightChannelFull, pids []int64, topicID *int64,
	msg *PreflightMessageRow, defaultMark, now string, loc *time.Location,
	tr *core.Translator) (PreflightModeResult, error) {
	return d.preflightModeOf(ctx, channel, pids, topicID, msg, core.PreflightActionAgenda, false, true,
		defaultMark, now, loc, tr)
}

func (d *DB) preflightModeOf(ctx context.Context, channel PreflightChannelFull, pids []int64, topicID *int64,
	msg *PreflightMessageRow, action string, isMail, calendarOnly bool, defaultMark, now string, loc *time.Location,
	tr *core.Translator) (PreflightModeResult, error) {
	rules, err := d.sendRules(ctx, now)
	if err != nil {
		return PreflightModeResult{}, err
	}
	filtered := sendRulesForChannel(rules, channel, isMail)
	if calendarOnly {
		filtered = core.CalendarRules(filtered, &channel.ID)
	}
	var inter, held []core.SendInterlocutor
	err = d.readConn(ctx, func(c *sql.Conn) error {
		if inter, err = interlocutorsOf(ctx, c, pids); err != nil {
			return err
		}
		held, err = d.interlocutorsHeldOnConn(ctx, c, pids)
		return err
	})
	if err != nil {
		return PreflightModeResult{}, err
	}
	resolve := sendModeResolver(filtered, channel, inter, held, defaultMark)
	if action == core.PreflightActionAgenda {
		resolve = calendarModeResolver(filtered, channel, inter, held, defaultMark, tr)
	}
	mode, byMessage := announcedMode(resolve, topicID, msg)
	mode = channelSendMode(mode, channel, isMail, tr)
	if cmp.Or(obeyedTopic(msg), topicID) != nil {
		mode.Explanation = append(mode.Explanation, tr.M("msg.services_preflight.topic_declared_note"))
	}
	if action == core.PreflightActionMessage && mode.Send == core.SendAuto {
		if mode, err = d.applyReplyAutoGuard(ctx, mode, channel, msg); err != nil {
			return PreflightModeResult{}, err
		}
	}
	if isMail && mode.Send == core.SendAuto {
		mode.Send = core.SendProposal
		mode.Explanation = append(mode.Explanation, tr.T("msg.services_preflight.mail_never_auto"))
	}
	return d.preflightModeResult(ctx, mode, byMessage, msg, loc, tr)
}

func sendRulesForChannel(rules []core.SendRule, channel PreflightChannelFull, isMail bool) []core.SendRule {
	filtered := make([]core.SendRule, 0, len(rules))
	for _, r := range rules {
		if (r.SpaceID == nil || channel.SpaceID == nil || *r.SpaceID == *channel.SpaceID) &&
			(r.AccountID == nil || channel.AccountID == nil || *r.AccountID == *channel.AccountID) &&
			(r.Tool == nil || *r.Tool == "" || channel.Tool == "" || *r.Tool == channel.Tool) {
			filtered = append(filtered, r)
		}
	}
	if isMail {
		filtered = core.WithoutMailDefault(filtered)
	}
	return filtered
}

func sendModeResolver(rules []core.SendRule, channel PreflightChannelFull, inter, held []core.SendInterlocutor,
	defaultMark string) func(topic *int64) core.SendMode {
	cid, ctype := channel.ID, channel.Type
	return func(topic *int64) core.SendMode {
		sendCtx := core.SendContext{ChannelID: &cid, ChannelType: &ctype, TopicID: topic, Interlocutors: inter}
		mode := core.ResolveSendMode(rules, sendCtx, defaultMark)
		if held != nil {
			sendCtx.Interlocutors = held
			mode = core.HeldByUnseen(mode, core.ResolveSendMode(rules, sendCtx, defaultMark))
		}
		return mode
	}
}

func calendarModeResolver(rules []core.SendRule, channel PreflightChannelFull, inter, held []core.SendInterlocutor,
	defaultMark string, tr *core.Translator) func(topic *int64) core.SendMode {
	cid, ctype := channel.ID, channel.Type
	return func(topic *int64) core.SendMode {
		sendCtx := core.SendContext{ChannelID: &cid, ChannelType: &ctype, TopicID: topic, Interlocutors: inter}
		mode := core.CalendarSendMode(rules, sendCtx, defaultMark, tr)
		if held != nil {
			sendCtx.Interlocutors = held
			mode = core.HeldByUnseen(mode, core.CalendarSendMode(rules, sendCtx, defaultMark, tr))
		}
		return mode
	}
}

func channelSendMode(mode core.SendMode, channel PreflightChannelFull, isMail bool, tr *core.Translator) core.SendMode {
	if isMail || channel.Type == core.ChannelMail {
		mode = core.WithoutMailMark(mode)
	}
	if channel.Type == core.ChannelNotes && mode.Mark != core.MarkMarquee {
		mode.Mark = core.MarkMarquee
		mode.MarkedText = nil
		mode.Explanation = append(mode.Explanation, tr.T("msg.services_preflight.notes_tag_enforced",
			core.StringParam("marque", core.DefaultMarkText)))
	}
	return mode
}

func (d *DB) preflightModeResult(ctx context.Context, mode core.SendMode, byMessage bool, msg *PreflightMessageRow,
	loc *time.Location, tr *core.Translator) (PreflightModeResult, error) {
	var commitMandate bool
	var err error
	if mode.Send != core.SendNever {
		commitMandate, err = d.ActiveCommitmentMandate(ctx, mode.CommitmentMandateID)
		if err != nil {
			return PreflightModeResult{}, err
		}
	}
	mandateVal := core.NullValue()
	if mode.MandateID != nil && !mode.HiddenRule {
		if mandateVal, err = d.preflightMandateValue(ctx, *mode.MandateID, loc); err != nil {
			return PreflightModeResult{}, err
		}
	}
	hidden, err := d.HiddenMessageTopic(ctx, msg)
	if err != nil {
		return PreflightModeResult{}, err
	}
	if hidden != nil && byMessage {
		var onTopic bool
		if mode, onTopic = core.WithoutHiddenTopic(mode, hidden.ID, tr.T("msg.services_preflight.hidden_topic_mode")); onTopic {
			mandateVal = core.NullValue()
		}
	}
	return PreflightModeResult{Mode: mode, CommitmentMandate: commitMandate, MandateValue: mandateVal}, nil
}

// An automatic mode only sends alone to answer an open message from someone else on an allowed topic.
func (d *DB) applyReplyAutoGuard(ctx context.Context, mode core.SendMode, channel PreflightChannelFull,
	msg *PreflightMessageRow) (core.SendMode, error) {
	if msg == nil {
		if obstacle := core.AutoObstacle(mode, channel.Type, nil, false, nil); obstacle != "" {
			return core.OnOwnerAgreement(mode, obstacle, nil), nil
		}
		return mode, nil
	}
	var fromOwner, answeredAfter bool
	err := d.readConn(ctx, func(c *sql.Conn) error {
		fromOwner = msg.FromOwner
		if !fromOwner && msg.AuthorPersonID != nil {
			row, err := oneRow(ctx, c, "SELECT est_titulaire FROM personne WHERE id=?", *msg.AuthorPersonID)
			if err != nil {
				return err
			}
			if row != nil && mustInt(row, "est_titulaire") != 0 {
				fromOwner = true
			}
		}
		row, err := oneRow(ctx, c,
			guardAnsweredAfterSQL,
			channel.ID, msg.ReceivedAt, channel.ID, msg.ReceivedAt)
		if err != nil {
			return err
		}
		answeredAfter = row != nil
		return nil
	})
	if err != nil {
		return mode, err
	}
	autoMsg := &core.MessageForAuto{ID: msg.ID, Status: msg.Status, Sender: msg.Sender, FromOwner: fromOwner}
	declaredTopics := []int64{0}
	if msg.TopicSource == "explicite" && msg.TopicID != nil {
		declaredTopics = []int64{*msg.TopicID}
	}
	if obstacle := core.AutoObstacle(mode, channel.Type, autoMsg, answeredAfter, declaredTopics); obstacle != "" {
		return core.OnOwnerAgreement(mode, obstacle, &msg.ID), nil
	}
	return mode, nil
}

func (d *DB) preflightMandateValue(ctx context.Context, mandateID int64, loc *time.Location) (core.Value, error) {
	val := core.NullValue()
	err := d.readConn(ctx, func(c *sql.Conn) error {
		row, err := oneRow(ctx, c, "SELECT id, titre, engagement, parole_id, expire_le, supervision FROM mandat WHERE id=?", mandateID)
		if err != nil || row == nil {
			return err
		}
		var approval *string
		if pid, ok := mapInt(row, "parole_id"); ok && pid != 0 {
			approval, err = approvalLabel(ctx, c, pid)
			if err != nil {
				return err
			}
		}
		val = core.ObjectValue(core.NewOrderedObject(
			core.Field{Key: "id", Value: core.IntValue(mustInt(row, "id"))},
			core.Field{Key: "titre", Value: nullableText(textPtr(row, "titre"))},
			core.Field{Key: "engagement", Value: core.BoolValue(mustInt(row, "engagement") != 0)},
			core.Field{Key: "expire_paris", Value: nullableText(localPtr(rowString(row, "expire_le"), loc))},
			core.Field{Key: "parole", Value: nullableText(approval)},
			core.Field{Key: "supervision", Value: nullableText(textPtr(row, "supervision"))},
		))
		return nil
	})
	return val, err
}
