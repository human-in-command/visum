//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

type ModeShowInterlocutor struct {
	PersonID *int64  `json:"person_id"`
	Groups   []int64 `json:"groups"`
}

type ModeShowContext struct {
	ChannelID     *int64                 `json:"channel_id"`
	ChannelType   *string                `json:"channel_type"`
	TopicID       *int64                 `json:"topic_id"`
	Interlocutors []ModeShowInterlocutor `json:"interlocutors"`
}

type ModeShowResult struct {
	Mode    core.SendMode   `json:"mode"`
	Context ModeShowContext `json:"context"`
	Channel *string         `json:"channel"`
	Person  *string         `json:"person"`
	Topic   *string         `json:"topic"`
}

type ModeShowOptions struct {
	Channel     *string
	ChannelType *string
	Person      *string
	Topic       *string
	DefaultMark string
	Now         string
	Warn        func(string)
	Translator  *core.Translator
}

// An automatic mode without a topic becomes a proposal, with its reason.
func (d *DB) ModeShow(ctx context.Context, opts ModeShowOptions) (ModeShowResult, error) {
	if opts.ChannelType != nil && !containsString(validChannelTypes, *opts.ChannelType) {
		return ModeShowResult{}, fmt.Errorf("%w: %q", ErrInvalidChannelType, *opts.ChannelType)
	}
	defMark, err := checkedDefaultMark(opts.DefaultMark)
	if err != nil {
		return ModeShowResult{}, err
	}
	now := d.governanceNow(opts.Now)
	targets, err := d.readModeShowTargets(ctx, opts)
	if err != nil {
		return ModeShowResult{}, err
	}
	if targets.channel == nil && opts.ChannelType == nil && opts.Warn != nil {
		opts.Warn("no conversation given: only \"any conversation\" rules can match")
	}
	sendCtx := modeShowSendContext(targets, opts.ChannelType)
	rules, err := d.sendRules(ctx, now)
	if err != nil {
		return ModeShowResult{}, err
	}
	mode := withAutoConditions(core.ResolveSendMode(rules, sendCtx, defMark), sendCtx.ChannelType)
	if opts.Translator != nil && sendCtx.ChannelType != nil && *sendCtx.ChannelType == core.ChannelAgenda {
		if mode, err = d.meetingModeShown(ctx, rules, sendCtx, defMark, opts.Translator); err != nil {
			return ModeShowResult{}, err
		}
	}
	result := ModeShowResult{
		Mode: mode,
		Context: ModeShowContext{ChannelID: sendCtx.ChannelID, ChannelType: sendCtx.ChannelType,
			TopicID: sendCtx.TopicID, Interlocutors: shownInterlocutors(targets.interlocutors)},
	}
	if targets.channel != nil {
		result.Channel = textPtr(targets.channel, "titre")
	}
	if targets.person != nil {
		result.Person = textPtr(targets.person, "nom")
	}
	if targets.topic != nil {
		result.Topic = textPtr(targets.topic, "slug")
	}
	return result, nil
}

type modeShowTargets struct {
	channel, person, topic map[string]any
	interlocutors          []core.SendInterlocutor
}

func (d *DB) readModeShowTargets(ctx context.Context, opts ModeShowOptions) (modeShowTargets, error) {
	var targets modeShowTargets
	err := d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		targets.channel, err = findGovernanceChannel(ctx, c, opts.Channel)
		if err != nil {
			return err
		}
		targets.person, err = findGovernancePerson(ctx, c, opts.Person)
		if err != nil {
			return err
		}
		targets.topic, err = findGovernanceTopic(ctx, c, opts.Topic)
		if err != nil {
			return err
		}
		if err := d.requireModeShowTargetsOnConn(ctx, c, opts, targets.channel, targets.person, targets.topic); err != nil {
			return err
		}
		targets.interlocutors, err = modeShowInterlocutorsOnConn(ctx, c, targets.channel, targets.person)
		return err
	})
	return targets, err
}

func modeShowInterlocutorsOnConn(ctx context.Context, c *sql.Conn,
	channel, person map[string]any) ([]core.SendInterlocutor, error) {
	if person == nil {
		return governanceInterlocutors(ctx, c, channel, nil)
	}
	pid := mustInt(person, "id")
	groups, err := governanceGroupIDs(ctx, c, &pid)
	if err != nil {
		return nil, err
	}
	return []core.SendInterlocutor{{PersonID: &pid, Groups: groups}}, nil
}

func modeShowSendContext(targets modeShowTargets, requestedType *string) core.SendContext {
	sendCtx := core.SendContext{Interlocutors: targets.interlocutors}
	if targets.channel != nil {
		id := mustInt(targets.channel, "id")
		sendCtx.ChannelID = &id
		ctype := rowString(targets.channel, "type")
		sendCtx.ChannelType = &ctype
	} else {
		sendCtx.ChannelType = requestedType
	}
	if targets.topic != nil {
		id := mustInt(targets.topic, "id")
		sendCtx.TopicID = &id
	}
	return sendCtx
}

func withAutoConditions(mode core.SendMode, channelType *string) core.SendMode {
	ctypeText := ""
	if channelType != nil {
		ctypeText = *channelType
	}
	if mode.Send != core.SendAuto || ctypeText == core.ChannelNotes || ctypeText == core.ChannelAgenda {
		return mode
	}
	if mode.WithoutTopic {
		return core.OnOwnerAgreement(mode, core.AutoObstacleNoTopic, nil)
	}
	mode.Explanation = append(mode.Explanation, core.AutoConditionsNote)
	return mode
}

func (d *DB) meetingModeShown(ctx context.Context, rules []core.SendRule, sendCtx core.SendContext, defMark string,
	tr *core.Translator) (core.SendMode, error) {
	all := core.CalendarSendMode(rules, sendCtx, defMark, tr)
	aimed := core.CalendarSendMode(core.CalendarRules(rules, sendCtx.ChannelID), sendCtx, defMark, tr)
	meeting := core.MeetingContactMode(aimed, all, core.CommitmentYes, tr)
	reply := core.UnderCalendarRules(core.CalendarModeFor(all, core.CommitmentYes, core.CalendarReply, nil, tr),
		core.CalendarModeFor(aimed, core.CommitmentYes, core.CalendarReply, nil, tr), tr)
	for _, m := range []*core.SendMode{&meeting, &reply} {
		if m.Send != core.SendAuto {
			continue
		}
		covered, err := d.ActiveCommitmentMandate(ctx, m.CommitmentMandateID)
		if err != nil {
			return meeting, err
		}
		if !covered {
			m.Send, m.OnOwnerAgreement = core.SendProposal, tr.T("agenda.mode_sans_engagement")
			m.Explanation = append(m.Explanation, m.OnOwnerAgreement)
		}
	}
	if len(sendCtx.Interlocutors) > 0 && reply.Send != meeting.Send {
		meeting.Explanation = append(meeting.Explanation,
			tr.T("agenda.mode_reponse_differe", core.StringParam("mode", tr.Value(reply.Send))))
	}
	return meeting, nil
}

func shownInterlocutors(interlocutors []core.SendInterlocutor) []ModeShowInterlocutor {
	shown := make([]ModeShowInterlocutor, 0, len(interlocutors))
	for _, who := range interlocutors {
		groups := who.Groups
		if groups == nil {
			groups = []int64{}
		}
		shown = append(shown, ModeShowInterlocutor{PersonID: who.PersonID, Groups: groups})
	}
	return shown
}

// A sealed conversation is unknown to everyone; a key with a reach is also refused a sealed person and a
// topic no message in reach carries (#911).
func (d *DB) requireModeShowTargetsOnConn(ctx context.Context, c *sql.Conn, opts ModeShowOptions,
	channel, person, topic map[string]any) error {
	if channel != nil {
		sealed, err := oneRow(ctx, c, "SELECT id FROM canal WHERE id=? AND "+sealedChannelCondition("canal"),
			mustInt(channel, "id"))
		if err != nil {
			return err
		}
		if sealed != nil {
			return &GovernanceEntityError{Kind: "channel", Ref: *opts.Channel}
		}
	}
	if d.reach == nil {
		return nil
	}
	if person != nil {
		known, err := oneRow(ctx, c, "SELECT id FROM personne WHERE id=? AND "+d.reachPersonCondition("personne"),
			mustInt(person, "id"))
		if err != nil {
			return err
		}
		if known == nil {
			return &GovernanceEntityError{Kind: "person", Ref: *opts.Person}
		}
	}
	if topic != nil {
		known, err := oneRow(ctx, c, "SELECT id FROM sujet WHERE id=? AND "+d.reachTopicCondition("sujet"),
			mustInt(topic, "id"))
		if err != nil {
			return err
		}
		if known == nil {
			return &GovernanceEntityError{Kind: "topic", Ref: *opts.Topic}
		}
	}
	return nil
}
