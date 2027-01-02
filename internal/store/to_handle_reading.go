// Strictly read-only: nothing is closed by reading.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

func readingBlock(ctx context.Context, c *sql.Conn, triage checkpointTriage, opts ToHandleOptions, label string) (ReadingBlock, error) {
	out := ReadingBlock{Groups: []ReadingGroupPublic{}}
	summary, err := triage.readingSummary(ctx, c)
	if err != nil {
		return out, err
	}
	for _, group := range summary.Groups {
		out.Groups = append(out.Groups, readingGroupPublic(group))
	}
	out.RemainingGroups = summary.Remaining.Groups
	out.RemainingMessages = summary.Remaining.Messages
	out.OldGroupsCount = summary.OldCount.Groups
	out.OldMessages = summary.OldCount.Messages
	tr := ruleTranslator(opts.Translator)
	if opts.Schedule != nil {
		now, err := core.ParseUTC(opts.NowISO)
		if err == nil {
			out.WeeklyReviewDate = opts.Schedule.NextWeeklyReviewDate(now, opts.Location)
		}
	}
	if summary.Remaining.Groups > 0 {
		line := tr.T("msg.services_lecture.more_groups",
			core.IntParam("groupes", int64(summary.Remaining.Groups)), core.IntParam("messages", int64(summary.Remaining.Messages))) //nolint:misspell // message parameter names, shared with Python
		out.MoreLine = &line
	}
	if summary.OldCount.Groups > 0 {
		line := tr.T("msg.services_lecture.old_unread",
			core.IntParam("groupes", int64(summary.OldCount.Groups)), core.IntParam("messages", int64(summary.OldCount.Messages)),
			core.StringParam("le", out.WeeklyReviewDate)) //nolint:misspell // message parameter names, shared with Python
		out.OldLine = &line
	}
	if opts.Schedule != nil && len(summary.Old) > 0 {
		now, err := core.ParseUTC(opts.NowISO)
		if err == nil && opts.Schedule.IsWeeklyReview(label, now, opts.Location) {
			weekly := &ReadingWeekly{Messages: summary.OldCount.Messages}
			for _, group := range summary.Old {
				weekly.Groups = append(weekly.Groups, readingGroupPublic(group))
			}
			weekly.Question = tr.T("msg.services_lecture.weekly_question",
				core.IntParam("messages", int64(summary.OldCount.Messages)), core.IntParam("groupes", int64(summary.OldCount.Groups))) //nolint:misspell // message parameter names, shared with Python
			seenDays, err := seenByConversation(ctx, c, readingConversationIDs(summary.Old), opts.Location)
			if err != nil {
				return out, err
			}
			weekly.MuteToSuggest = core.SuggestMute(summary.Old, seenDays)
			out.Weekly = weekly
		}
	}
	return out, nil
}

// Every reader of the summary goes through this one reading.
func readingSummaryOnConn(ctx context.Context, c *sql.Conn, pairs []TriagePair) (core.ReadingSummary, error) {
	return checkpointTriage{pairs: pairs}.readingSummary(ctx, c)
}

func (t checkpointTriage) readingSummary(ctx context.Context, c *sql.Conn) (core.ReadingSummary, error) {
	authorIDs, channelIDs := readingPairIDs(t.pairs)
	known, err := t.people.readFor(ctx, c, authorIDs)
	if err != nil {
		return core.ReadingSummary{}, err
	}
	chanRows, err := channelRowsForIDs(ctx, c, channelIDs)
	if err != nil {
		return core.ReadingSummary{}, err
	}
	channels := make(map[int64]core.ReadingChannel, len(chanRows))
	for id, ch := range chanRows {
		channels[id] = core.ReadingChannel{
			Title: ch.Title, Type: ch.Type, ExternalRef: textValue(ch.Ref),
		}
	}
	readingPairs := make([]core.ReadingPair, len(t.pairs))
	for i, pair := range t.pairs {
		readingPairs[i] = core.ReadingPair{
			Message: core.ReadingMessage{
				ID: pair.Message.ID, ConversationID: pair.Message.ChannelID,
				ReceivedAt: textValue(pair.Message.ReceivedAt), AuthorName: textValue(pair.Message.AuthorName),
				AuthorPersonID: pair.Message.AuthorPersonID, ChannelType: textValue(pair.Message.ChannelType),
			},
			State: pair.State.State,
		}
	}
	groups := core.GroupReading(readingPairs, channels, known)
	if len(groups) == 0 {
		return core.SummarizeReading(groups, nil, core.ReadingGroupsMax), nil
	}
	history, err := seenReadingsOnConn(ctx, c)
	if err != nil {
		return core.ReadingSummary{}, err
	}
	return core.SummarizeReading(groups, core.ReadingShownCounts(history, groups), core.ReadingGroupsMax), nil
}

func readingPairIDs(pairs []TriagePair) ([]int64, []int64) {
	authors := make([]int64, 0, len(pairs))
	channels := make([]int64, 0, len(pairs))
	for _, pair := range pairs {
		if pair.State.State != core.StateToRead {
			continue
		}
		if pair.Message.AuthorPersonID != nil {
			authors = append(authors, *pair.Message.AuthorPersonID)
		}
		if pair.Message.ChannelID != nil {
			channels = append(channels, *pair.Message.ChannelID)
		}
	}
	return authors, channels
}

// Only the showings of checkpoints the agent saw (visum#926).
func seenReadingsOnConn(ctx context.Context, c *sql.Conn) ([]core.ReadingHistoryRow, error) {
	rows, err := rowMap(ctx, c,
		"SELECT h.id, h.ligne_id, h.apres, h.le, r.pris_en_compte_le, r.suite, "+
			// a key with its own cursor, even one it never moved, is not aged by the closes of another
			"CASE WHEN k.client_key_id IS NULL THEN (SELECT valeur FROM main.curseur WHERE systeme='assistant' "+
			"AND compte_id=0 AND cle='point_precedent') ELSE k.previous_at END AS clos "+
			"FROM historique h LEFT JOIN reveil r ON r.id=h.ligne_id "+
			"LEFT JOIN main.client_key_checkpoint k ON k.client_key_id=r.client_key_id "+
			"WHERE h.table_nom='reveil' AND h.champ='lecture' AND h.avant='reel'")
	if err != nil {
		return nil, err
	}
	history := []core.ReadingHistoryRow{}
	for _, row := range rows {
		at := rowString(row, "le")
		if core.ReadingSeen(at, rowString(row, "pris_en_compte_le"), rowString(row, "suite"), rowString(row, "clos")) {
			history = append(history, core.ReadingHistoryRow{
				ID: intPtr(row, "id"), LineID: intPtr(row, "ligne_id"), At: at, After: rowString(row, "apres")})
		}
	}
	return history, nil
}

func readingGroupPublic(group core.ReadingGroup) ReadingGroupPublic {
	out := ReadingGroupPublic{
		Conversation: group.ConversationID, Title: group.Title, ChannelType: group.ChannelType,
		Messages: group.Messages, IDs: group.IDs, Shown: group.Shown, Known: group.Known,
	}
	if group.Source.IsTeam {
		out.IsTeam = true
		out.Team = group.Source.Team
	} else {
		out.Senders = group.Source.Senders
	}
	return out
}

func readingConversationIDs(groups []core.ReadingGroup) []int64 {
	seen := make(map[int64]bool, len(groups))
	ids := make([]int64, 0, len(groups))
	for _, group := range groups {
		if group.ConversationID == nil || seen[*group.ConversationID] {
			continue
		}
		seen[*group.ConversationID] = true
		ids = append(ids, *group.ConversationID)
	}
	return ids
}

func seenByConversationSQL(count int) string {
	return "SELECT m.canal_id, s.le FROM message m CROSS JOIN message_statut s ON s.message_id=m.id " +
		"WHERE m.canal_id IN (" + placeHolders(count) + ") AND s.statut='clos' AND s.raison=?"
}

// Counts distinct local days of seen closures per conversation.
func seenByConversation(ctx context.Context, c *sql.Conn, channelIDs []int64, loc *time.Location) (map[int64]int, error) {
	unique := uniqueInt64s(channelIDs)
	if len(unique) == 0 {
		return map[int64]int{}, nil
	}
	days := make(map[int64]map[string]bool, len(unique))
	for _, chunk := range core.ChunkSlice(unique, 500) {
		if err := seenByConversationChunk(ctx, c, chunk, loc, days); err != nil {
			return nil, err
		}
	}
	out := make(map[int64]int, len(days))
	for id, set := range days {
		out[id] = len(set)
	}
	return out, nil
}

func seenByConversationChunk(ctx context.Context, c *sql.Conn, chunk []int64, loc *time.Location, days map[int64]map[string]bool) (err error) {
	args := make([]any, 0, len(chunk)+1)
	for _, id := range chunk {
		args = append(args, id)
	}
	args = append(args, core.ReadingSeenReason)
	rows, err := c.QueryContext(ctx, seenByConversationSQL(len(chunk)), args...)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			err = errors.Join(err, cerr)
		}
	}()
	for rows.Next() {
		var channelID int64
		var atText string
		if scanErr := rows.Scan(&channelID, &atText); scanErr != nil {
			return scanErr
		}
		if days[channelID] == nil {
			days[channelID] = map[string]bool{}
		}
		if at, parseErr := core.ParseUTC(atText); parseErr == nil {
			days[channelID][localDay(at, loc)] = true
		}
	}
	return rows.Err()
}
