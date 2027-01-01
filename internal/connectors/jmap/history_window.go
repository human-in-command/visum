package jmap

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/human-in-command/visum/internal/core"
)

var _ core.ConnectorHistoryWindow = (*Connector)(nil)

func historyPosition(suite string) (int, error) {
	if suite == "" {
		return 0, nil
	}
	position, err := strconv.Atoi(suite)
	if err != nil || position <= 0 || position > int(^uint(0)>>1)-maxCollectLimit {
		return 0, fmt.Errorf("invalid JMAP history position %q", suite)
	}
	return position, nil
}

func (c *Connector) PageHistoryWindow(ctx context.Context, folder, fromISO, toISO, suite string) (core.HistoryMailPage, error) {
	if folder != mailGapChannel {
		return core.HistoryMailPage{}, fmt.Errorf("JMAP mail folder %q is not the one of its gaps", folder)
	}
	from, err := core.ParseUTC(fromISO)
	if err != nil {
		return core.HistoryMailPage{}, fmt.Errorf("window start: %w", err)
	}
	to, err := core.ParseUTC(toISO)
	if err != nil {
		return core.HistoryMailPage{}, fmt.Errorf("window end: %w", err)
	}
	if to.Before(from) {
		return core.HistoryMailPage{}, fmt.Errorf("window end precedes start")
	}
	position, err := historyPosition(suite)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	sess, err := c.discoverSession(ctx)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	mailboxes, err := c.fetchMailboxes(ctx, sess)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	ownerAddrs, err := c.requireOwnerAddresses(ctx)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	filter := map[string]any{"after": core.ToUTCISO(from), "before": core.ToUTCISO(to.Add(time.Second))}
	page, err := c.queryAndGetEmails(ctx, sess, filter, position, defaultCollectLimit)
	if err != nil {
		return core.HistoryMailPage{}, err
	}
	return makeHistoryPage(page, position, core.ToUTCISO(from), core.ToUTCISO(to), ownerAddrs, mailboxRolesMap(mailboxes))
}

func makeHistoryPage(page emailPage, position int, start, end string, ownerAddrs []string, roles map[string]string) (core.HistoryMailPage, error) {
	if page.ids == nil || len(page.ids) != len(page.emails) {
		return core.HistoryMailPage{}, fmt.Errorf("unreadable JMAP history query")
	}
	out := core.HistoryMailPage{Messages: []core.SourceMessage{}, Channels: []core.SourceChannel{}, Done: page.last}
	if !page.last {
		out.Next = strconv.Itoa(position + len(page.ids))
	}
	seenChannels := map[string]bool{}
	for _, em := range page.emails {
		received := normalizeTimestamp(em.ReceivedAt)
		if received == "" {
			return core.HistoryMailPage{}, fmt.Errorf("unreadable JMAP email date")
		}
		if out.Oldest == "" || received < out.Oldest {
			out.Oldest = received
		}
		if received < start || received > end || em.Keywords["$draft"] || hasRole(em.MailboxIDs, roles, "junk") {
			continue
		}
		msg := normalizeEmail(em, ownerAddrs, roles)
		out.Messages = append(out.Messages, msg)
		if !seenChannels[msg.ChannelRef] {
			seenChannels[msg.ChannelRef] = true
			out.Channels = append(out.Channels, core.SourceChannel{Ref: msg.ChannelRef, Type: core.ChannelMail, Title: msg.Subject})
		}
	}
	return out, nil
}
