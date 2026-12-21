// Reading the known conversations (ported from `canal_lister` and `canal_reactifs` of
// `assistant/services_canal.py`): the listing by type or title search, most recent first, cut by the
// shared list cutoff, and the conversations currently in reactive mode. Strictly read-only: listing and
// reading the reactive mode write nothing (setting it is a write command, not this layer).

//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/human-in-command/visum/internal/core"
)

// ChannelListOptions is the read of `channel list`.
type ChannelListOptions struct {
	Type     *string
	Search   *string
	Limit    *int
	Location *time.Location
	Now      string
	Warn     func(string)
}

// ChannelLine is one known conversation of the listing.
type ChannelLine struct {
	ID            int64   `json:"id"`
	System        string  `json:"system"`
	Type          string  `json:"type"`
	Title         *string `json:"title,omitempty"`
	ExternalRef   string  `json:"external_ref"`
	Hot           bool    `json:"hot"`
	Reactive      bool    `json:"reactive"`
	ReactiveUntil *string `json:"reactive_until,omitempty"`
	Messages      int64   `json:"messages"`
	LastLocal     *string `json:"last_local,omitempty"`
}

// ChannelListResult is the answer of `channel list`, with its cutoff summary.
type ChannelListResult struct {
	Channels  []ChannelLine `json:"channels"`
	Total     int           `json:"total"`
	Truncated bool          `json:"truncated"`
}

// ChannelTypes are the channel types the listing knows.
var ChannelTypes = []string{
	"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", "notes", "agenda", //nolint:misspell // stored channel types, shared with Python
}

// ChannelReactiveTypes are the types that may enter reactive mode.
var ChannelReactiveTypes = []string{
	"conversation_mail", "chat_1a1", "chat_groupe", "canal_equipe", //nolint:misspell // stored channel types, shared with Python
}

// isReactiveAt reports whether a reactive-until instant is still in the future at now.
func isReactiveAt(until, now string) bool {
	if until == "" {
		return false
	}
	untilTime, err := core.ParseUTC(until)
	if err != nil {
		return false
	}
	nowTime, err := core.ParseUTC(now)
	if err != nil {
		return false
	}
	return untilTime.After(nowTime)
}

// truncateRunes is the first n characters of a text, the way the reference cuts an external reference.
func truncateRunes(text string, n int) string {
	if n <= 0 || utf8.RuneCountInString(text) <= n {
		return text
	}
	count := 0
	for index := range text {
		if count == n {
			return text[:index]
		}
		count++
	}
	return text
}

// channelMessageCountSQL counts the messages of a channel the listing may show: sealed
// messages (a sealed author writing in an unsealed group) stay out of the count.
var channelMessageCountSQL = "(SELECT COUNT(*) FROM message m WHERE m.canal_id=c.id AND " +
	unsealedMessageCondition("m") + ") AS messages"

// channelLastMessageSQL is the latest visible message of a channel.
var channelLastMessageSQL = "(SELECT MAX(recu_le) FROM message m WHERE m.canal_id=c.id AND " +
	unsealedMessageCondition("m") + ") AS dernier"

// channelListConds builds the WHERE parts of `channel list` (type, title search, sealed
// exclusion): a sealed conversation and its title never reach the listing.
func channelListConds(channelType, search *string) ([]string, []any) {
	conditions := []string{unsealedChannelCondition("c")}
	args := []any{}
	if channelType != nil && *channelType != "" {
		conditions = append(conditions, "c.type=?")
		args = append(args, *channelType)
	}
	if search != nil && *search != "" {
		conditions = append(conditions, "(c.titre LIKE ? OR c.ref_externe LIKE ?)")
		like := "%" + *search + "%"
		args = append(args, like, like)
	}
	return conditions, args
}

// ChannelList is `channel list` (canal_lister).
func (d *DB) ChannelList(ctx context.Context, opts ChannelListOptions) (ChannelListResult, error) {
	conditions, args := channelListConds(opts.Type, opts.Search)
	where := strings.Join(conditions, " AND ")
	def := 30
	limit := core.ListLimit(opts.Limit, &def)
	now := d.governanceNow(opts.Now)
	result := ChannelListResult{Channels: []ChannelLine{}}
	err := d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT c.id, c.systeme, c.type, c.titre, c.ref_externe, c.chaud_jusqu_a, c.reactif_jusqu_a, "+
				channelMessageCountSQL+", "+channelLastMessageSQL+
				" FROM canal c WHERE "+where+" ORDER BY dernier DESC LIMIT ?",
			append(append([]any{}, args...), limit)...)
		if err != nil {
			return err
		}
		for _, row := range rows {
			until := rowString(row, "reactif_jusqu_a")
			line := ChannelLine{
				ID: mustInt(row, "id"), System: rowString(row, "systeme"), Type: rowString(row, "type"),
				Title: textPtr(row, "titre"), ExternalRef: truncateRunes(rowString(row, "ref_externe"), 40),
				Hot: textPtr(row, "chaud_jusqu_a") != nil, Reactive: isReactiveAt(until, now),
				Messages: mustInt(row, "messages"), LastLocal: localPtr(rowString(row, "dernier"), opts.Location),
			}
			if line.Reactive {
				line.ReactiveUntil = localPtr(until, opts.Location)
			}
			result.Channels = append(result.Channels, line)
		}
		return nil
	})
	if err != nil {
		return ChannelListResult{}, fmt.Errorf("list the channels: %w", err)
	}
	info, err := d.ListCutoff(ctx, len(result.Channels), "canal c WHERE "+where, args, opts.Warn)
	if err != nil {
		return ChannelListResult{}, err
	}
	result.Total = info.Total
	result.Truncated = info.Truncated
	return result, nil
}

// ReactiveChannelLine is one conversation in reactive mode, with what it still waits to release.
type ReactiveChannelLine struct {
	Channel          int64   `json:"channel_id"`
	Title            *string `json:"title,omitempty"`
	Type             string  `json:"type"`
	ExternalRef      string  `json:"external_ref"`
	ReactiveUntil    *string `json:"reactive_until,omitempty"`
	RemainingMin     int     `json:"remaining_min"`
	PostponedPending int64   `json:"pending_postponed"`
}

// ReactiveChannelListResult is the answer of `channel reactive` (canaux_reactifs: the read form).
type ReactiveChannelListResult struct {
	Channels []ReactiveChannelLine `json:"channels"`
}

// postponedPending is how many messages of a channel still wait for the calm (the count a reactive
// mode would release).
func postponedPending(ctx context.Context, c *sql.Conn, channelID int64) (int64, error) {
	var n int64
	err := c.QueryRowContext(ctx,
		"SELECT COUNT(*) AS n FROM message WHERE canal_id=? AND reveil_reporte_info IS NOT NULL "+
			"AND statut IN ('nouveau','a_lire','a_repondre') AND "+unsealedMessageCondition("message"),
		channelID).Scan(&n) //nolint:misspell // stored status values, shared with Python
	if err != nil {
		return 0, fmt.Errorf("count the postponed messages of channel %d: %w", channelID, err)
	}
	return n, nil
}

// ReactiveChannelList is `channel reactive` in its read form (canal_reactifs): the conversations whose
// reactive window is still open, with their remaining minutes.
func (d *DB) ReactiveChannelList(ctx context.Context, nowISO string, loc *time.Location) (ReactiveChannelListResult, error) {
	now := d.governanceNow(nowISO)
	nowTime, err := core.ParseUTC(now)
	if err != nil {
		return ReactiveChannelListResult{}, err
	}
	result := ReactiveChannelListResult{Channels: []ReactiveChannelLine{}}
	err = d.readConn(ctx, func(c *sql.Conn) error {
		rows, err := rowMap(ctx, c,
			"SELECT id, titre, type, ref_externe, reactif_jusqu_a FROM canal "+
				"WHERE reactif_jusqu_a IS NOT NULL AND reactif_jusqu_a>? AND "+unsealedChannelCondition("canal")+
				" ORDER BY reactif_jusqu_a", now)
		if err != nil {
			return err
		}
		for _, row := range rows {
			until := rowString(row, "reactif_jusqu_a")
			untilTime, perr := core.ParseUTC(until)
			remaining := 0
			if perr == nil {
				remaining = int(untilTime.Sub(nowTime).Seconds() / 60)
			}
			pending, err := postponedPending(ctx, c, mustInt(row, "id"))
			if err != nil {
				return err
			}
			result.Channels = append(result.Channels, ReactiveChannelLine{
				Channel: mustInt(row, "id"), Title: textPtr(row, "titre"), Type: rowString(row, "type"),
				ExternalRef:   truncateRunes(rowString(row, "ref_externe"), 40),
				ReactiveUntil: localPtr(until, loc), RemainingMin: remaining, PostponedPending: pending,
			})
		}
		return nil
	})
	if err != nil {
		return ReactiveChannelListResult{}, fmt.Errorf("list the reactive channels: %w", err)
	}
	return result, nil
}
