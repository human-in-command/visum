// Reading the messages a follow rule is tried on (visum#809): the incoming ones of a period, each with
// the values its level is resolved from, as triage builds them. Nothing is written.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/human-in-command/visum/internal/core"
)

// followTestRows selects the messages others wrote since a moment, in the conversations a level applies
// to, the newest first. The notes chat and the calendars are not judged this way.
func followTestRows() string {
	ours := "COALESCE(" + strings.ReplaceAll(triageReplyNamed, "r.", "m.") + ", 0)"
	return fmt.Sprintf(triageMessagesSQL, "(m.recu_le>=? AND m.statut<>'ignore' AND NOT "+ours+
		" AND c.type NOT IN ('"+core.ChannelNotes+"','"+core.ChannelAgenda+"')) AND "+
		unsealedMessageCondition("m")) + " ORDER BY m.recu_le DESC, m.id DESC"
}

// FollowTest counts what the proposed rule would do to the messages received since sinceISO.
func (d *DB) FollowTest(ctx context.Context, proposed core.FollowConditionRule,
	sinceISO string) (core.FollowTestResult, error) {
	var out core.FollowTestResult
	err := d.readConn(ctx, func(c *sql.Conn) (err error) {
		// Nothing here writes; SQLite is told to refuse it anyway.
		if _, err := c.ExecContext(ctx, "PRAGMA query_only=1"); err != nil {
			return err
		}
		defer func() {
			_, rerr := c.ExecContext(context.WithoutCancel(ctx), "PRAGMA query_only=0")
			err = errors.Join(err, rerr)
		}()
		rules, messages, err := followTestMessages(ctx, c, sinceISO)
		if err != nil {
			return err
		}
		out = core.CountFollowTest(rules, proposed, messages)
		return nil
	})
	if err != nil {
		return core.FollowTestResult{}, fmt.Errorf("try the follow rule: %w", err)
	}
	return out, nil
}

func followTestMessages(ctx context.Context, c *sql.Conn,
	sinceISO string) ([]core.FollowRule, []core.FollowTestMessage, error) {
	common, err := triageCommon(ctx, c, 0) // the common rules: a rule being tried is one of them
	if err != nil {
		return nil, nil, err
	}
	rows, err := rowMap(ctx, c, followTestRows(), sinceISO)
	if err != nil {
		return nil, nil, err
	}
	mails := []int64{}
	for _, row := range rows {
		if rowString(row, "canal_type") == core.ChannelMail {
			mails = append(mails, mustInt(row, "id"))
		}
	}
	recipients := map[int64][]core.MessageRecipient{}
	if len(mails) > 0 {
		if recipients, err = triageRecipients(ctx, c, mails); err != nil {
			return nil, nil, err
		}
	}
	facts, err := triageFollowFacts(ctx, c, rows, common, recipients)
	if err != nil {
		return nil, nil, err
	}
	out := make([]core.FollowTestMessage, 0, len(rows))
	for _, row := range rows {
		out = append(out, followTestMessageOf(triageRowOf(row), common, recipients, facts))
	}
	return common.rules, out, nil
}

// followTestMessageOf is the input the collection resolves a level from, read back from a stored message.
func followTestMessageOf(m TriageRow, common triageCommonContext, recipients map[int64][]core.MessageRecipient,
	facts map[int64]core.FollowStoredFacts) core.FollowTestMessage {
	account := m.AccountID
	if account == nil {
		account = m.ChannelAccount
	}
	stored := facts[m.ID]
	known := m.AuthorPersonID != nil && common.known[*m.AuthorPersonID]
	return core.FollowTestMessage{
		ID: m.ID, HumanAuthor: stored.AuthorNature == core.PersonNatures[0],
		Input: core.IncomingFollowInput{
			AuthorPersonID: m.AuthorPersonID, AuthorName: textValue(m.AuthorName), AuthorMail: textValue(m.AuthorMail),
			AuthorNature: stored.AuthorNature, Known: known, ChannelID: m.ChannelID,
			ChannelType: textValue(m.ChannelType), ChannelExternalRef: textValue(m.ChannelRef), TopicID: m.TopicID,
			AccountID: account, SourceClass: textValue(m.SourceClass),
			SocialNetwork: socialNetworkOf(textValue(m.ChannelSystem)), Recipients: recipients[m.ID],
			OwnerAddresses: common.ownerMail, LastOwnerWriteISO: stored.LastOwnerWriteISO,
			ReceivedAt: stored.ReceivedAt, GroupActiveDays: stored.GroupActiveDays, Stored: stored,
		},
	}
}
