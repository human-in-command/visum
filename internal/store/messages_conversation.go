// `exchanges --conversation` (#911): one whole conversation, oldest first, with the same entries as the exchanges with
// a person. Read-only. A sealed conversation answers as one that does not exist, and sealed messages are left out.

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/human-in-command/visum/internal/core"
)

// ExchangeConversation is the conversation of an exchanges answer.
type ExchangeConversation struct {
	ID    int64   `json:"id"`
	Title *string `json:"title,omitempty"`
	Type  string  `json:"type"`
}

// ConversationExchanges reads a conversation the caller has already resolved: every message, or those since the bound,
// the last N of them when N is given or above core.ExchangeConversationMax otherwise.
func (d *DB) ConversationExchanges(ctx context.Context, channelID int64, opts ExchangeOptions) (ExchangesResult, error) {
	sealed, err := d.ChannelTargetSealed(ctx, channelID)
	if err != nil {
		return ExchangesResult{}, err
	}
	if sealed {
		return ExchangesResult{}, ErrChannelNotFound
	}
	if opts.N != nil && *opts.N < 1 {
		return ExchangesResult{}, ErrInvalidExchangeCount
	}
	var sinceISO *string
	if opts.Since != nil && *opts.Since != "" {
		bound, err := core.ExchangeSinceBound(*opts.Since, d.governanceNow(opts.Now), opts.Location)
		if err != nil {
			return ExchangesResult{}, err
		}
		sinceISO = &bound
	}
	count := core.ConversationCount(opts.N)
	result := ExchangesResult{Period: ExchangePeriod{N: count}, Order: "chronological, oldest first",
		Exchanges: []core.ExchangeEntry{}}
	if sinceISO != nil {
		result.Period.SinceLocal = localPtr(*sinceISO, opts.Location)
	}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		channel, err := oneRow(ctx, c, "SELECT id, titre, type FROM canal WHERE id=?", channelID)
		if err != nil {
			return err
		}
		if channel == nil {
			return ErrChannelNotFound
		}
		result.Conversation = &ExchangeConversation{ID: channelID, Title: textPtr(channel, "titre"),
			Type: rowString(channel, "type")}
		rows, err := rowMap(ctx, c, "SELECT "+exchangeMetaColumns+" FROM message m JOIN canal c ON c.id=m.canal_id "+
			"WHERE m.canal_id=? AND "+unsealedMessageCondition("m")+" ORDER BY m.recu_le, m.id", channelID)
		if err != nil {
			return err
		}
		retained := core.FilterExchanges(exchangeCandidates(rows), sinceISO, nil, nil)
		result.TotalFound = len(retained)
		return d.fillExchangeEntries(ctx, c, &result, core.LastExchanges(retained, count), opts.Location)
	})
	if err != nil {
		return ExchangesResult{}, fmt.Errorf("read the conversation #%d: %w", channelID, err)
	}
	result.Returned = len(result.Exchanges)
	return result, nil
}
