package slack

import (
	"context"
	"net/url"
	"slices"
	"strconv"
)

const threadWatchSeconds = 3 * 24 * 60 * 60

func (c *Connector) fetchChannel(
	ctx context.Context, channelID, since string,
) (newer, parents []slackMessage, truncated bool, err error) {
	if since == "" {
		newer, truncated, err = c.fetchHistory(ctx, channelID, since)
		return newer, newer, truncated, err
	}
	params := url.Values{
		"channel":   {channelID},
		"limit":     {strconv.Itoa(historyPageSize)},
		"oldest":    {watchStart(since)},
		"inclusive": {"false"},
	}
	var reply messagesReply
	if err := c.getJSON(ctx, conversationsHistoryMethod, params, &reply); err != nil {
		return nil, nil, false, err
	}
	if !reply.HasMore || reachesBack(reply.Messages, since) {
		return newerThan(reply.Messages, since), reply.Messages, false, nil
	}
	newer, truncated, err = c.fetchHistory(ctx, channelID, since)
	if err != nil {
		return nil, nil, false, err
	}
	return newer, mergeByTS(reply.Messages, newer), truncated, nil
}

func watchStart(since string) string {
	secs, _, ok := tsParts(since)
	if !ok {
		return since
	}
	return strconv.FormatInt(max(secs-threadWatchSeconds, 0), 10) + ".000000"
}

func reachesBack(page []slackMessage, since string) bool {
	if len(page) < 2 || compareTS(page[0].TS, page[len(page)-1].TS) <= 0 {
		return false
	}
	oldest := oldestTS(page)
	return oldest != "" && compareTS(oldest, since) <= 0
}

func newerThan(msgs []slackMessage, since string) []slackMessage {
	var out []slackMessage
	for _, msg := range msgs {
		if since == "" || (isValidTS(msg.TS) && compareTS(msg.TS, since) > 0) {
			out = append(out, msg)
		}
	}
	return out
}

func mergeByTS(a, b []slackMessage) []slackMessage {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]slackMessage, 0, len(a)+len(b))
	for _, msg := range slices.Concat(a, b) {
		if !seen[msg.TS] {
			seen[msg.TS] = true
			out = append(out, msg)
		}
	}
	return out
}

func threadWatermark(previous string, parents []slackMessage, failed bool) string {
	mark := previous
	if failed {
		return mark
	}
	for _, parent := range parents {
		if isValidTS(parent.LatestReply) && compareTS(parent.LatestReply, mark) > 0 {
			mark = parent.LatestReply
		}
	}
	return mark
}
