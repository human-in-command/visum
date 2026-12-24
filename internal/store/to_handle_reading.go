// The reading summary of the checkpoint (`vue_point` of `assistant/services_lecture.py`):
// the fresh to-read groups shown, the rest as one count, the old unread with the weekly
// review date, and on the weekly review the grouped question with the conversations to
// suggest for mute. Strictly read-only: nothing is closed by reading.
//
//nolint:misspell // the SQL names of the schema shared with Python are French, byte for byte
package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

// readingBlock is `services_lecture.vue_point`.
func readingBlock(ctx context.Context, c *sql.Conn, pairs []TriagePair, opts ToHandleOptions, label string) (ReadingBlock, error) {
	out := ReadingBlock{Groups: []ReadingGroupPublic{}}
	summary, err := readingSummaryOnConn(ctx, c, pairs)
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
			seenDays, err := seenByConversation(ctx, c, opts.Location)
			if err != nil {
				return out, err
			}
			weekly.MuteToSuggest = core.SuggestMute(summary.Old, seenDays)
			out.Weekly = weekly
		}
	}
	return out, nil
}

// readingSummaryOnConn builds the reading summary of the shared triage list (`services_lecture.synthese`,
// pure core over stored rows): the channels, the known people and the checkpoint history the grouping
// and the shown counts read. Every reader of the summary goes through this one reading.
func readingSummaryOnConn(ctx context.Context, c *sql.Conn, pairs []TriagePair) (core.ReadingSummary, error) {
	knownRows, err := rowMap(ctx, c, triageKnownSQL)
	if err != nil {
		return core.ReadingSummary{}, err
	}
	known := map[int64]bool{}
	for _, row := range knownRows {
		if id, ok := mapInt(row, "id"); ok {
			known[id] = true
		}
	}
	chanRows, err := rowMap(ctx, c, "SELECT id, titre, type, ref_externe FROM canal")
	if err != nil {
		return core.ReadingSummary{}, err
	}
	channels := make(map[int64]core.ReadingChannel, len(chanRows))
	for _, row := range chanRows {
		channels[mustInt(row, "id")] = core.ReadingChannel{
			Title: textPtr(row, "titre"), Type: rowString(row, "type"), ExternalRef: rowString(row, "ref_externe"),
		}
	}
	readingPairs := make([]core.ReadingPair, len(pairs))
	for i, pair := range pairs {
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
	history, err := seenReadingsOnConn(ctx, c)
	if err != nil {
		return core.ReadingSummary{}, err
	}
	return core.SummarizeReading(groups, core.ReadingShownCounts(history, groups), core.ReadingGroupsMax), nil
}

// seenReadingsOnConn are the showings of the checkpoints the agent saw (core.ReadingSeen, visum#926).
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

// readingGroupPublic is `_groupe_public`.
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

// seenByConversation is `revues_vues`: distinct local days of seen closures per conversation.
func seenByConversation(ctx context.Context, c *sql.Conn, loc *time.Location) (map[int64]int, error) {
	rows, err := rowMap(ctx, c,
		"SELECT m.canal_id, s.le FROM message_statut s JOIN message m ON m.id=s.message_id WHERE s.statut='clos' AND s.raison=?",
		core.ReadingSeenReason)
	if err != nil {
		return nil, err
	}
	days := map[int64]map[string]bool{}
	for _, row := range rows {
		channelID := mustInt(row, "canal_id")
		if days[channelID] == nil {
			days[channelID] = map[string]bool{}
		}
		if at, err := core.ParseUTC(rowString(row, "le")); err == nil {
			days[channelID][localDay(at, loc)] = true
		}
	}
	out := map[int64]int{}
	for id, set := range days {
		out[id] = len(set)
	}
	return out, nil
}
