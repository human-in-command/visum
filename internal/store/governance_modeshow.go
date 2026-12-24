// The explained resolution of `mode show` (ported from `assistant/services_regles.py`):
// the send mode for one contact and instant, with its context. Strictly read-only.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// ModeShowInterlocutor is one contact of a `mode show` context, as answered.
type ModeShowInterlocutor struct {
	PersonID *int64  `json:"person_id"`
	Groups   []int64 `json:"groups"`
}

// ModeShowContext is the context a `mode show` resolution ran on.
type ModeShowContext struct {
	ChannelID     *int64                 `json:"channel_id"`
	ChannelType   *string                `json:"channel_type"`
	TopicID       *int64                 `json:"topic_id"`
	Interlocutors []ModeShowInterlocutor `json:"interlocutors"`
}

// ModeShowResult is the answer of `mode show`.
type ModeShowResult struct {
	Mode    core.SendMode   `json:"mode"`
	Context ModeShowContext `json:"context"`
	Channel *string         `json:"channel"`
	Person  *string         `json:"person"`
	Topic   *string         `json:"topic"`
}

// ModeShowOptions is the read of `mode show`: channel, type, person and topic references.
type ModeShowOptions struct {
	Channel     *string
	ChannelType *string
	Person      *string
	Topic       *string
	DefaultMark string
	Now         string
	Warn        func(string)
}

// ModeShow is `mode show` (cmd_mode_voir): the explained resolution for a context. An
// automatic mode without a topic becomes a proposal with its reason, as in Python.
func (d *DB) ModeShow(ctx context.Context, opts ModeShowOptions) (ModeShowResult, error) {
	if opts.ChannelType != nil && !containsString(validChannelTypes, *opts.ChannelType) {
		return ModeShowResult{}, fmt.Errorf("%w: %q", ErrInvalidChannelType, *opts.ChannelType)
	}
	defMark, err := checkedDefaultMark(opts.DefaultMark)
	if err != nil {
		return ModeShowResult{}, err
	}
	now := d.governanceNow(opts.Now)
	var channelRow, personRow, topicRow map[string]any
	var interlocutors []core.SendInterlocutor
	err = d.readConn(ctx, func(c *sql.Conn) error {
		var err error
		channelRow, err = findGovernanceChannel(ctx, c, opts.Channel)
		if err != nil {
			return err
		}
		personRow, err = findGovernancePerson(ctx, c, opts.Person)
		if err != nil {
			return err
		}
		topicRow, err = findGovernanceTopic(ctx, c, opts.Topic)
		if err != nil {
			return err
		}
		if err := d.requireModeShowTargetsOnConn(ctx, c, opts, channelRow, personRow, topicRow); err != nil {
			return err
		}
		if personRow != nil {
			pid := mustInt(personRow, "id")
			groups, err := governanceGroupIDs(ctx, c, &pid)
			if err != nil {
				return err
			}
			interlocutors = []core.SendInterlocutor{{PersonID: &pid, Groups: groups}}
		} else {
			interlocutors, err = governanceInterlocutors(ctx, c, channelRow, nil)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return ModeShowResult{}, err
	}
	if channelRow == nil && opts.ChannelType == nil && opts.Warn != nil {
		opts.Warn("no conversation given: only \"any conversation\" rules can match")
	}
	var channelID, topicID *int64
	var channelType *string
	if channelRow != nil {
		id := mustInt(channelRow, "id")
		channelID = &id
		ctype := rowString(channelRow, "type")
		channelType = &ctype
	} else {
		channelType = opts.ChannelType
	}
	if topicRow != nil {
		id := mustInt(topicRow, "id")
		topicID = &id
	}
	rules, err := d.sendRules(ctx, now)
	if err != nil {
		return ModeShowResult{}, err
	}
	sendCtx := core.SendContext{ChannelID: channelID, ChannelType: channelType, TopicID: topicID, Interlocutors: interlocutors}
	mode := core.ResolveSendMode(rules, sendCtx, defMark)
	ctypeText := ""
	if channelType != nil {
		ctypeText = *channelType
	}
	if mode.Send == core.SendAuto && ctypeText != core.ChannelNotes && ctypeText != core.ChannelAgenda {
		if mode.WithoutTopic {
			mode = core.OnOwnerAgreement(mode, core.AutoObstacleNoTopic, nil)
		} else {
			mode.Explanation = append(mode.Explanation, core.AutoConditionsNote)
		}
	}
	shown := make([]ModeShowInterlocutor, 0, len(interlocutors))
	for _, who := range interlocutors {
		groups := who.Groups
		if groups == nil {
			groups = []int64{}
		}
		shown = append(shown, ModeShowInterlocutor{PersonID: who.PersonID, Groups: groups})
	}
	result := ModeShowResult{
		Mode:    mode,
		Context: ModeShowContext{ChannelID: channelID, ChannelType: channelType, TopicID: topicID, Interlocutors: shown},
	}
	if channelRow != nil {
		result.Channel = textPtr(channelRow, "titre")
	}
	if personRow != nil {
		result.Person = textPtr(personRow, "nom")
	}
	if topicRow != nil {
		result.Topic = textPtr(topicRow, "slug")
	}
	return result, nil
}

// requireModeShowTargetsOnConn refuses to a key with a reach, as unknown, a sealed conversation or person and a topic
// no message in reach carries (#911). The cut of the tables has already hidden what is out of reach.
func (d *DB) requireModeShowTargetsOnConn(ctx context.Context, c *sql.Conn, opts ModeShowOptions,
	channel, person, topic map[string]any) error {
	if d.reach == nil {
		return nil
	}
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
